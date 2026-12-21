# -*- coding: utf-8 -*-
"""Layoff radar: fetch layoff events and write aijobrisk-go/data/layoffs/ (unattended).

Two kinds of source, kept apart in the data (src field) because they overlap
and differ in reliability:

  warn  Official US WARN Act notices (public records). P0 states:
          CA  EDD weekly xlsx (has NAICS industry)
          TX  data.texas.gov Socrata API
          WA  ESD search page (first page = newest notices)
        Rows of one company / state / notice date are merged into one event.

  news  Google News RSS headlines (several editions). Headlines are pre-filtered
        by keyword, then DeepSeek extracts {company, count, country, sector, ai}.
        Quality gate (no human review):
          - company must literally appear in the headline
          - count / pct must literally appear in the headline, else dropped to null
          - ai flag only kept when the headline mentions AI / automation
          - country must be ISO-2, sector must be a known sector id
        Same company within 10 days -> one event with several sources.
        We store only the headline, the publisher and the link (never article text).

Output (one event per line -> small git diffs):
  data/layoffs/YYYY-MM.json   [event, ...] newest-first
  data/layoffs/index.json     {"updated", "total", "months", "sources"}
State: scripts/.layoffs_seen.json (news links already judged, pruned after 45 days).

Exit codes: 0 ok | 1 some source failed (data still written; Actions goes red;
            a WARN source down <= WARN_STALE_DAYS is only logged as SKIPPED)
            | 3 every source failed (nothing written)

Usage:
  python -m scripts.layoffs_fetch                 # daily run
  python -m scripts.layoffs_fetch --news-days 7   # backfill a week of news
  python -m scripts.layoffs_fetch --no-llm        # WARN only (no DeepSeek key)
  python -m scripts.layoffs_fetch --since 2026-01-01   # deep backfill: WARN + news, week by week
"""
import argparse
import datetime as dt
import email.utils
import hashlib
import html
import io
import json
import os
import re
import sys
import time
import xml.etree.ElementTree as ET

import requests

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT_DIR = os.path.join(ROOT, "aijobrisk-go", "data", "layoffs")
SEEN_PATH = os.path.join(ROOT, "scripts", ".layoffs_seen.json")
INDUSTRIES = os.path.join(ROOT, "aijobrisk-go", "data", "industries_v2.json")

UA = {"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
                    "(KHTML, like Gecko) Chrome/130.0 Safari/537.36"}
WARN_WINDOW_DAYS = 120      # WARN rows older than this (by notice date) are not re-read
NEWS_MERGE_DAYS = 10
SEEN_KEEP_DAYS = 45
SINCE = None                # --since: backfill start date (overrides WARN_WINDOW_DAYS)


def window_start():
    """First notice date we keep: --since, else today - WARN_WINDOW_DAYS."""
    return SINCE or (today() - dt.timedelta(days=WARN_WINDOW_DAYS)).isoformat()

SECTORS = ["admin-support", "government", "education", "other-services", "professional",
           "manufacturing", "wholesale", "retail", "health", "construction", "management",
           "arts", "real-estate", "information", "transport", "hospitality", "finance",
           "utilities", "mining", "agriculture"]

# NAICS 2-digit -> site sector id (sector ids follow NAICS one-to-one).
NAICS = {"11": "agriculture", "21": "mining", "22": "utilities", "23": "construction",
         "31": "manufacturing", "32": "manufacturing", "33": "manufacturing",
         "42": "wholesale", "44": "retail", "45": "retail", "48": "transport", "49": "transport",
         "51": "information", "52": "finance", "53": "real-estate", "54": "professional",
         "55": "management", "56": "admin-support", "61": "education", "62": "health",
         "71": "arts", "72": "hospitality", "81": "other-services", "92": "government"}

# (query, hl, gl, ceid) Google News editions. Keep queries broad; the LLM filters.
NEWS_FEEDS = [
    ("layoffs", "en-US", "US", "US:en"),
    ("\"job cuts\"", "en-US", "US", "US:en"),
    ("layoffs AI", "en-US", "US", "US:en"),
    ("\"job cuts\" OR redundancies", "en-GB", "GB", "GB:en"),
    ("redundancies OR \"job cuts\"", "en-AU", "AU", "AU:en"),
    ("layoffs OR \"job cuts\"", "en-CA", "CA", "CA:en"),
    ("layoffs OR \"job cuts\"", "en-IE", "IE", "IE:en"),
    ("layoffs OR \"job cuts\"", "en-NZ", "NZ", "NZ:en"),
]
LAYOFF_RE = re.compile(
    r"\blay ?offs?\b|\blaid off\b|\blaying off\b|\bjob cuts?\b|\bcuts? .{0,30}\b(jobs|roles|staff|"
    r"employees|workers|positions|workforce|headcount)\b|\bredundanc|\bworkforce reduction|"
    r"\b(axe|axes|slash|slashes|shed|sheds|eliminat\w*) .{0,30}\b(jobs|roles|staff|positions)\b",
    re.I)
AI_RE = re.compile(r"\bA\.?I\b|artificial intelligence|automation|automat|chatbot|\bLLM", re.I)
CC_RE = re.compile(r"^[A-Z]{2}$")


def log(*a):
    print(*a, flush=True)


def today():
    return dt.datetime.now(dt.timezone.utc).date()


def slugify(s, n=40):
    s = re.sub(r"[^a-z0-9]+", "-", s.lower()).strip("-")
    return s[:n].strip("-") or "x"


_SUFFIX = re.compile(r"\b(inc|llc|l\.l\.c|corp|corporation|co|company|ltd|limited|plc|group|holdings?|"
                     r"the|lp|llp|na|n\.a|usa|us|dba)\b\.?", re.I)


def norm_company(s):
    s = re.sub(r"\(.*?\)", " ", s or "")
    s = _SUFFIX.sub(" ", s.replace("&", " and "))
    return re.sub(r"[^a-z0-9]+", " ", s.lower()).strip()


def clean_company(s):
    s = re.sub(r"\s+", " ", (s or "").replace("“", '"').replace("”", '"')).strip(" ,.")
    return s[:120]


def to_date(v):
    """datetime / 'YYYY-MM-DD...' / 'M/D/YYYY' -> 'YYYY-MM-DD' or ''."""
    if v is None or v == "":
        return ""
    if isinstance(v, dt.datetime):
        return v.date().isoformat()
    if isinstance(v, dt.date):
        return v.isoformat()
    s = str(v).strip()
    m = re.match(r"^(\d{4})-(\d{2})-(\d{2})", s)
    if m:
        return "%s-%s-%s" % m.groups()
    m = re.match(r"^(\d{1,2})/(\d{1,2})/(\d{2,4})$", s)
    if m:
        mo, d, y = (int(x) for x in m.groups())
        if y < 100:
            y += 2000
        try:
            return dt.date(y, mo, d).isoformat()
        except ValueError:
            return ""
    return ""


def to_int(v):
    try:
        return int(float(str(v).replace(",", "").strip()))
    except (TypeError, ValueError):
        return 0


# ---------------------------------------------------------------- WARN sources

WARN_STALE_DAYS = 3          # a WARN source may fail this many days in a row before the run goes red
CA_PAGE = "https://edd.ca.gov/en/jobs_and_training/Layoff_Services_WARN"
CA_XLSX = "https://edd.ca.gov/siteassets/files/jobs_and_training/warn/warn_report1.xlsx"


def warn_ca_pdf(url):
    """Rows from an EDD past-year WARN report (PDF; only the current fiscal year is xlsx).
    Used by backfills reaching before the xlsx. The PDF has no industry column (sectors
    are classified like WA/TX) and its address has no reliable city split."""
    import pdfplumber
    r = requests.get(url, headers=UA, timeout=120)
    r.raise_for_status()
    rows, hdr = [], None
    with pdfplumber.open(io.BytesIO(r.content)) as pdf:
        for pg in pdf.pages:
            for tb in pg.extract_tables():
                for cells in tb:
                    cells = [re.sub(r"\s+", " ", c or "").strip() for c in cells]
                    low = [c.lower() for c in cells]
                    if "company" in low and any(x.startswith("no. of") for x in low):
                        hdr = low
                        continue
                    if hdr is None or len(cells) != len(hdr):
                        continue
                    rec = dict(zip(hdr, cells))
                    comp = clean_company(rec.get("company", ""))
                    if not comp or not re.match(r"\d{1,2}/\d{1,2}/\d{4}$", rec.get("notice date", "")):
                        continue
                    rows.append({
                        "region": "CA", "company": comp,
                        "date": to_date(rec.get("notice date")), "eff": to_date(rec.get("effective date")),
                        "count": to_int(rec.get("no. of employees")), "city": "",
                        "closure": "closure" in rec.get("layoff/closure type", "").lower(), "sector": "",
                    })
    if hdr is None:
        raise RuntimeError("CA: no WARN table in " + url)
    return rows


def warn_ca():
    import openpyxl
    # The EDD page sometimes serves CI runners a page without the report links (bot
    # filtering); the file itself has kept the same address for years, so fall back to it.
    page, why = "", ""
    try:
        pr = requests.get(CA_PAGE, headers=UA, timeout=60)
        page = pr.text
        why = "page %d, %d bytes" % (pr.status_code, len(page))
    except requests.RequestException as e:
        why = "page error %s" % type(e).__name__
    links = re.findall(r'href="([^"]*warn/warn_report[^"]*\.xlsx)"', page, re.I)
    if links:
        url = links[0] if links[0].startswith("http") else "https://edd.ca.gov" + links[0]
    else:
        url = CA_XLSX
        log("  warn-CA: no xlsx link on EDD page (%s); trying %s" % (why, url))
    r = requests.get(url, headers=UA, timeout=120)
    r.raise_for_status()
    if not r.content.startswith(b"PK"):
        raise RuntimeError("CA: %s is not an xlsx (%s, %d bytes; %s)"
                           % (url, r.headers.get("content-type", "?"), len(r.content), why))
    wb = openpyxl.load_workbook(io.BytesIO(r.content), read_only=True, data_only=True)
    ws = next((w for w in wb.worksheets if w.title.strip().lower().startswith("detailed warn")), None)
    if ws is None:
        raise RuntimeError("CA: sheet 'Detailed WARN Report' not found")
    rows, hdr = [], None
    for row in ws.iter_rows(values_only=True):
        cells = [("" if c is None else c) for c in row]
        if hdr is None:
            low = [re.sub(r"\s+", " ", str(c)).strip().lower() for c in cells]
            if "company" in low and any(x.startswith("no. of") for x in low):
                hdr = low
            continue
        rec = dict(zip(hdr, cells))
        comp = clean_company(str(rec.get("company", "")))
        if not comp:
            continue
        ind = str(rec.get("related industry", "")).strip()
        addr = str(rec.get("address", ""))
        m = re.search(r"\s{2,}(.+?)\s+CA\s+\d{5}", addr)
        rows.append({
            "region": "CA", "company": comp,
            "date": to_date(rec.get("notice date")), "eff": to_date(rec.get("effective date")),
            "count": to_int(rec.get("no. of employees")),
            "city": (m.group(1).replace("City of ", "").strip() if m else ""),
            "closure": "closure" in str(rec.get("layoff/ closure", "")).lower(),
            "sector": NAICS.get(ind[:2], ""),
        })
    if hdr is None:
        raise RuntimeError("CA: header row not found")
    # Backfill before the current fiscal year (xlsx starts 1 July): add the past-year PDFs
    # whose period overlaps the window ("warn-report-for-7-1-25-to-6-30-26.pdf").
    # The xlsx is one fiscal year (1 July - 30 June) plus a few late stragglers; its start is
    # derived from the newest notice, not the oldest row (a 2023 straggler would hide the gap).
    last = max((x["date"] for x in rows if x["date"]), default="")
    first = ""
    if last:
        y, mo = int(last[:4]), int(last[5:7])
        first = "%d-07-01" % (y if mo >= 7 else y - 1)
    have = {(norm_company(x["company"]), x["date"]) for x in rows}
    if SINCE and first and SINCE < first:
        for href in sorted(set(re.findall(r'href="([^"]*warn-report-for-7-1-[^"]*\.pdf)"', page, re.I))):
            m = re.search(r"to-0?6-30-(\d{2,4})\.pdf$", href)
            if not m:
                continue
            end_year = int(m.group(1)) % 100 + 2000
            if "%d-06-30" % end_year < SINCE or "%d-07-01" % (end_year - 1) >= first:
                continue
            url = href if href.startswith("http") else "https://edd.ca.gov" + href
            extra = warn_ca_pdf(url)
            log("  warn-CA: +%d rows from %s" % (len(extra), url.rsplit("/", 1)[-1]))
            rows += [x for x in extra if x["date"] and x["date"] < first
                     and (norm_company(x["company"]), x["date"]) not in have]
    return rows


def warn_tx():
    since = window_start()
    r = requests.get("https://data.texas.gov/resource/8w53-c4f6.json", headers=UA, timeout=60,
                     params={"$where": "notice_date >= '%sT00:00:00'" % since, "$limit": 5000})
    r.raise_for_status()
    rows = []
    for rec in r.json():
        comp = re.sub(r"\s*\([^)]*\)\s*$", "", clean_company(rec.get("job_site_name", "")))
        if not comp:
            continue
        rows.append({
            "region": "TX", "company": comp, "date": to_date(rec.get("notice_date")),
            "eff": to_date(rec.get("layoff_date")), "count": to_int(rec.get("total_layoff_number")),
            "city": (rec.get("city_name") or "").strip().title(), "closure": False, "sector": "",
        })
    if not r.json():
        raise RuntimeError("TX: API returned no rows for the window")
    return rows


WA_URL = "https://fortress.wa.gov/esd/file/WARN/Public/SearchWARN.aspx"


def _wa_rows(page_html):
    rows, hdr = [], None
    for tr in re.findall(r"<tr[^>]*>(.*?)</tr>", page_html, re.S):
        cells = [html.unescape(re.sub(r"<[^>]+>", "", c)).strip()
                 for c in re.findall(r"<t[dh][^>]*>(.*?)</t[dh]>", tr, re.S)]
        if cells[:2] == ["Company", "Location"]:
            hdr = [c.lower() for c in cells]
            continue
        if hdr is None or len(cells) != len(hdr):
            continue
        rec = dict(zip(hdr, cells))
        comp = clean_company(rec.get("company", ""))
        if not comp:
            continue
        loc = rec.get("location", "")
        rows.append({
            "region": "WA", "company": comp, "date": to_date(rec.get("received date")),
            "eff": to_date(rec.get("layoff start date")), "count": to_int(rec.get("# of workers")),
            "city": "" if "telework" in loc.lower() else loc,
            "closure": rec.get("closure layoff", "").lower() == "closure", "sector": "",
        })
    return rows, hdr is not None


def _wa_form(page_html):
    return {m.group(1): html.unescape(m.group(2)) for m in re.finditer(
        r'<input type="hidden" name="([^"]+)" id="[^"]*" value="([^"]*)"', page_html)}


def warn_wa():
    """First page = newest notices (by received date). Older pages are GridView postbacks;
    follow them until a page is entirely older than the window (backfill), max 80 pages."""
    s = requests.Session()
    r = s.get(WA_URL, headers=UA, timeout=60)
    r.raise_for_status()
    rows, ok = _wa_rows(r.text)
    if not ok:
        raise RuntimeError("WA: results table header not found")
    since, page, cur = window_start(), 1, r.text
    while page < 80:
        dates = [x["date"] for x in rows[-20:] if x["date"]]
        if not dates or min(dates) < since:
            break
        page += 1
        if "Page$%d'" % page not in html.unescape(cur):
            break
        form = _wa_form(cur)
        form.update({"__EVENTTARGET": "ucPSW$gvMain", "__EVENTARGUMENT": "Page$%d" % page})
        time.sleep(1)
        r = s.post(WA_URL, data=form, headers=UA, timeout=60)
        r.raise_for_status()
        more, ok = _wa_rows(r.text)
        if not ok or not more:
            raise RuntimeError("WA: page %d has no results table" % page)
        rows += more
        cur = r.text
    return rows


WARN_SOURCES = {"warn-CA": warn_ca, "warn-TX": warn_tx, "warn-WA": warn_wa}


def warn_employer(name):
    """'Pacific Gas and Electric Company - Woodland' -> the employer: states file one row
    per site, some with the site appended to the name."""
    base = re.split(r"\s*[-\u2013\u2014]\s+|\s+[-\u2013\u2014]\s*", name, maxsplit=1)[0].strip()
    return base if len(norm_company(base)) >= 3 else name


def warn_events(rows):
    """Merge rows by (state, employer, notice date) -> events."""
    for r in rows:
        r["company"] = warn_employer(r["company"])
    since = window_start()
    out = {}
    for r in rows:
        if not r["date"] or r["date"] < since or r["date"] > today().isoformat() or r["count"] <= 0:
            continue
        key = (r["region"], norm_company(r["company"]), r["date"])
        eid = "warn-%s-%s-%s" % (r["region"].lower(), r["date"], slugify(norm_company(r["company"]) or r["company"]))
        e = out.get(key)
        if e is None:
            e = out[key] = {
                "id": eid, "src": "warn", "company": r["company"], "date": r["date"],
                "eff": r["eff"], "count": 0, "country": "US", "region": r["region"],
                "city": r["city"], "sites": 0, "closure": r["closure"], "sector": r["sector"],
                "ai": False,
            }
        e["count"] += r["count"]
        e["sites"] += 1
        e["closure"] = e["closure"] and r["closure"]
        if r["eff"] and (not e["eff"] or r["eff"] < e["eff"]):
            e["eff"] = r["eff"]
        e["sector"] = e["sector"] or r["sector"]
    for e in out.values():
        if e["sites"] > 1:
            e["city"] = ""  # several sites: a single city would mislead
    return list(out.values())


# ---------------------------------------------------------------- news source

def news_queries(days):
    """(query, hl, gl, ceid) per request: the daily run uses when:Nd; a backfill (--since)
    splits the window into 7-day after:/before: slices so each stays under Google's cap."""
    if not SINCE:
        return [("%s when:%dd" % (q, days), hl, gl, ceid) for q, hl, gl, ceid in NEWS_FEEDS]
    out, d, end = [], dt.date.fromisoformat(SINCE), today() + dt.timedelta(days=1)
    while d < end:
        nxt = min(d + dt.timedelta(days=7), end)
        out += [("%s after:%s before:%s" % (q, d - dt.timedelta(days=1), nxt), hl, gl, ceid)
                for q, hl, gl, ceid in NEWS_FEEDS]
        d = nxt
    return out


def fetch_news(days):
    items, failures = {}, []
    queries = news_queries(days)
    for n, (q, hl, gl, ceid) in enumerate(queries):
        url = "https://news.google.com/rss/search"
        if n and n % 40 == 0:
            log("  news: %d/%d queries, %d items so far" % (n, len(queries), len(items)))
        root, err = None, None
        for attempt in range(3):  # Google answers bursts with 429: pace and back off
            time.sleep(3 if n or attempt else 0)
            try:
                r = requests.get(url, headers=UA, timeout=30,
                                 params={"q": q, "hl": hl, "gl": gl, "ceid": ceid})
                if r.status_code == 429:
                    time.sleep(20 * (attempt + 1))
                r.raise_for_status()
                root = ET.fromstring(r.content)
                break
            except Exception as e:
                err = e
        if root is None:  # one edition failing is not fatal
            failures.append("%s/%s: %s" % (gl, q, err))
            continue
        for it in root.iter("item"):
            title = html.unescape(it.findtext("title") or "").strip()
            link = (it.findtext("link") or "").strip()
            src = it.find("source")
            pub = src.text.strip() if src is not None and src.text else ""
            pub_url = src.get("url", "") if src is not None else ""
            if pub and title.endswith(" - " + pub):
                title = title[: -len(" - " + pub)].strip()
            try:
                d = email.utils.parsedate_to_datetime(it.findtext("pubDate") or "").date().isoformat()
            except (TypeError, ValueError):
                d = today().isoformat()
            if not title or not link or (SINCE and not SINCE <= d <= today().isoformat()):
                continue
            nid = hashlib.sha1(link.encode()).hexdigest()[:16]
            items.setdefault(nid, {"nid": nid, "title": title, "url": link, "pub": pub,
                                   "pub_url": pub_url, "date": d, "edition": gl})
    if len(failures) == len(queries):
        raise RuntimeError("news: every feed failed: " + "; ".join(failures[:3]))
    for f in failures:
        log("  news feed failed:", f)
    return list(items.values())


def numbers_in(text):
    """Head-counts a headline states, with k / thousand expanded. Money (after a currency
    sign or before billion/bn) and percentages are excluded so they can't pass as counts."""
    out = set()
    for m in re.finditer(r"(\d[\d,]*(?:\.\d+)?)\s*(k\b|thousand\b|million\b|m\b|bn\b|billion\b|%|per ?cent)?",
                         text, re.I):
        pre = text[max(0, m.start() - 1):m.start()]
        mult = (m.group(2) or "").lower()
        if pre in "$€£¥₹" and pre or mult in ("%", "percent", "per cent", "bn", "billion"):
            continue
        try:
            v = float(m.group(1).replace(",", ""))
        except ValueError:
            continue
        if mult in ("k", "thousand"):
            v *= 1000
        elif mult in ("million", "m"):
            v *= 1_000_000
        out.add(int(round(v)))
    return out


GENERIC_OK = {"of", "and", "the", "de", "du", "des", "la", "le", "for", "von", "van", "der", "y", "e", "et"}


def named_employer(company):
    """Reject descriptions ('UK bread company', 'Glasgow bakery'): every word of a real
    name is capitalised (bar connectors), so any other lowercase word means unnamed."""
    for w in re.findall(r"[A-Za-z][A-Za-z'\-]*", company):
        if w[0].islower() and w.lower() not in GENERIC_OK and not re.search(r"[A-Z]", w):
            return False
    return bool(re.search(r"[A-Z0-9]", company))


def pcts_in(text):
    return {float(x) for x in re.findall(r"(\d+(?:\.\d+)?)\s*(?:%|per ?cent)", text, re.I)}


NEWS_SYSTEM = """You classify news headlines for a layoff tracker. Output JSON only.
For each headline decide whether it reports that ONE specific named employer is cutting,
has cut, or plans to cut jobs (layoffs, redundancies, job cuts, closures with job losses).
NOT layoffs: opinion pieces, market/economy round-ups, lists of many companies, union
disputes without cuts, hiring news, rumours about unnamed firms, lawsuits, layoff "tips".

Return {"items":[{"i":<index>,"is_layoff":true|false,"company":"...","as_written":"...","count":<int or null>,
"pct":<number or null>,"country":"<ISO-2>","sector":"<sector id>","ai":true|false}]}
for EVERY index.
Rules:
- as_written: the employer's name exactly as it appears in the headline.
- company: the employer's full common name (Volkswagen, not VW; Legal & General, not L&G).
  If it is one of the KNOWN EMPLOYERS listed after the headlines, copy that name exactly.
  is_layoff must be false when the headline does not name the employer
  ("a UK bread company", "Glasgow bakery", "publisher").
- count: the number of jobs cut ONLY if the headline states it; otherwise null. Never guess.
- pct: share of workforce cut ONLY if the headline states a percentage; otherwise null.
- country: ISO-2 of where the cuts happen; if unclear, the employer's home country.
- sector: one of: %s
- ai: true ONLY if the headline links the cuts to AI or automation.""" % ", ".join(SECTORS)


def judge_news(items, known=(), batch=30, workers=1):
    """Returns ([(item, verdict)], [items whose batch failed twice -> retried next run])."""
    from concurrent.futures import ThreadPoolExecutor
    from scripts import _deepseek_rest
    known_txt = ("\n\nKNOWN EMPLOYERS: " + "; ".join(known)) if known else ""

    def one(chunk):
        prompt = "\n".join("%d. %s" % (i, it["title"]) for i, it in enumerate(chunk)) + known_txt
        for attempt in (1, 2):
            try:
                return chunk, _deepseek_rest.complete_json(NEWS_SYSTEM, prompt, timeout=180)
            except Exception as ex:
                log("  judge attempt %d: %s: %s" % (attempt, type(ex).__name__, str(ex)[:150]))
        return chunk, None

    chunks = [items[k:k + batch] for k in range(0, len(items), batch)]
    out, failed = [], []
    with ThreadPoolExecutor(max_workers=max(1, workers)) as ex:
        for n, (chunk, res) in enumerate(ex.map(one, chunks), 1):
            if n % 20 == 0:
                log("  judged %d/%d batches" % (n, len(chunks)))
            if res is None:
                failed.extend(chunk)
                continue
            by_i = {}
            for x in res.get("items") or []:
                try:
                    by_i[int(x.get("i"))] = x
                except (TypeError, ValueError):
                    pass
            for i, it in enumerate(chunk):
                out.append((it, by_i.get(i)))
    return out, failed


def gate_news(it, x, known=frozenset()):
    """Apply the quality gate; returns an event or None (with reason logged)."""
    if not x or x.get("is_layoff") is not True:
        return None
    title = it["title"].replace("\u2019", "'")
    company = clean_company(str(x.get("company") or "").replace("\u2019", "'"))
    written = clean_company(str(x.get("as_written") or company).replace("\u2019", "'"))
    if not written or written.lower() not in title.lower():
        if not company or company.lower() not in title.lower():
            log("  gate: employer %r not in headline: %s" % (written or company, title[:90]))
            return None
        written = company
    # Canonical name is trusted only when grounded: an employer already on record (the
    # prompt lists them), the written form itself, or the expansion of an acronym (VW, L&G).
    # A longer name the model inferred ("Shasta" -> "Shasta County HHS Agency") is not.
    nw, nc = norm_company(written), norm_company(company)
    if not (company in known or nc == nw or re.fullmatch(r"[A-Z&.]{2,5}", written)):
        company = written
    if not named_employer(company) or not norm_company(company):
        log("  gate: not a named employer %r: %s" % (company, title[:90]))
        return None
    nc = norm_company(company)
    count = x.get("count")
    count = count if isinstance(count, int) and not isinstance(count, bool) and count > 0 else None
    if count is not None and count not in numbers_in(title):
        log("  gate: count %s not in headline -> null: %s" % (count, title[:90]))
        count = None
    pct = x.get("pct")
    pct = float(pct) if isinstance(pct, (int, float)) and not isinstance(pct, bool) and 0 < pct <= 100 else None
    if pct is not None and pct not in pcts_in(title):
        pct = None
    cc = str(x.get("country") or "").upper().replace("UK", "GB")
    if not CC_RE.match(cc):
        cc = it["edition"]
    sector = x.get("sector") if x.get("sector") in SECTORS else ""
    ai = x.get("ai") is True and bool(AI_RE.search(title))
    e = {"id": "news-%s-%s" % (it["date"], slugify(nc)), "src": "news", "company": company,
         "date": it["date"], "count": count or 0, "country": cc, "sector": sector, "ai": ai,
         "sources": [{"title": title, "pub": it["pub"], "url": it["url"]}]}
    if pct is not None:
        e["pct"] = pct
    return e


def days_apart(a, b):
    return abs((dt.date.fromisoformat(a) - dt.date.fromisoformat(b)).days)


def merge_news(events, new):
    """Fold a gated news event into an existing one (same employer name within N days).

    Only exact (normalised) names merge. Prefix matching was tried and merged different
    employers (Magic / Magic Leap); variant names are unified upstream instead, by giving
    the model the list of employers already on record.
    Evidence stays visible: the headline that states the count is kept first, and a
    headline that ties the cuts to AI is always kept, whatever the 5-source cap drops."""
    nc = norm_company(new["company"])
    for e in events.values():
        if e["src"] != "news" or norm_company(e["company"]) != nc:
            continue
        if days_apart(e["date"], new["date"]) > NEWS_MERGE_DAYS:
            continue
        src = new["sources"][0]
        srcs = [x for x in e.get("sources", []) if x["url"] != src["url"]]
        if (new.get("count") or 0) > (e.get("count") or 0):
            e["count"] = new["count"]
            srcs.insert(0, src)
        elif new["ai"] and not e.get("ai"):
            srcs.insert(1 if srcs else 0, src)
        else:
            srcs.append(src)
        keep = srcs[:5]
        if e.get("ai") or new["ai"]:  # make sure an AI-evidencing headline survives the cap
            if not any(AI_RE.search(x["title"]) for x in keep):
                ev = next((x for x in srcs if AI_RE.search(x["title"])), None)
                if ev:
                    keep = keep[:4] + [ev]
        e["sources"] = keep
        if new.get("pct") and not e.get("pct"):
            e["pct"] = new["pct"]
        e["ai"] = e.get("ai") or new["ai"]
        e["sector"] = e.get("sector") or new["sector"]
        e["date"] = min(e["date"], new["date"])
        return False
    events[new["id"]] = new
    return True


CONSOLIDATE_DAYS = 30        # same employer reported again within this many days -> one event
CONSOLIDATE_SAME_COUNT_DAYS = 365  # ...or the same head-count repeated within a year


def consolidate_news(events):
    """Fold follow-up coverage into the first report of the same layoff.

    merge_news only joins headlines within NEWS_MERGE_DAYS as they arrive. Stories are
    re-reported for months ("Volkswagen weighs 100,000 job cuts" ran from June to
    December), which would count one layoff many times in monthly totals. Here, oldest
    first, a news event folds into an earlier one of the same employer when it is within
    CONSOLIDATE_DAYS, or repeats the same non-zero count within CONSOLIDATE_SAME_COUNT_DAYS.
    The larger count wins and its headline goes first (audit_news checks that). Returns the
    number of events folded."""
    keep, by_co, n = {}, {}, 0
    for e in sorted(events.values(), key=lambda e: (e["date"], e["id"])):
        if e["src"] != "news":
            keep[e["id"]] = e
            continue
        nc = norm_company(e["company"])
        host = None
        for h in by_co.get(nc, []):
            gap = days_apart(h["date"], e["date"])
            if gap <= CONSOLIDATE_DAYS or (e.get("count") and e["count"] == h.get("count")
                                           and gap <= CONSOLIDATE_SAME_COUNT_DAYS):
                host = h
        if host is None:
            keep[e["id"]] = e
            by_co.setdefault(nc, []).append(e)
            continue
        n += 1
        hs, es = host.get("sources") or [], e.get("sources") or []
        if (e.get("count") or 0) > (host.get("count") or 0):
            host["count"] = e["count"]
            srcs = es[:1] + hs + es[1:]
        else:
            srcs = hs + es
        seen, merged = set(), []
        for s in srcs:
            if s["url"] not in seen:
                seen.add(s["url"])
                merged.append(s)
        top = merged[:5]
        if (host.get("ai") or e.get("ai")) and not any(AI_RE.search(s["title"]) for s in top):
            ev = next((s for s in merged if AI_RE.search(s["title"])), None)
            if ev:
                top = top[:4] + [ev]
        host["sources"] = top
        host["ai"] = bool(host.get("ai") or e.get("ai"))
        host["sector"] = host.get("sector") or e.get("sector", "")
        if e.get("pct") and not host.get("pct"):
            host["pct"] = e["pct"]
    events.clear()
    events.update(keep)
    return n


def audit_news(events):
    """Last line of defence before writing: every count and AI flag shown on the site must be
    backed by a headline we link to. Clears what isn't; returns how many were cleared."""
    n = 0
    for e in events.values():
        if e["src"] != "news":
            continue
        srcs = e.get("sources") or []
        if e.get("count") and not (srcs and e["count"] in numbers_in(srcs[0]["title"])):
            e["count"] = 0
            n += 1
        if e.get("ai") and not any(AI_RE.search(x["title"]) for x in srcs):
            e["ai"] = False
            n += 1
    return n


# ---------------------------------------------------------------- WARN sector classification

def classify_sectors(events):
    """WARN states without industry codes: ask DeepSeek, keep only valid ids."""
    from scripts import _deepseek_rest
    todo = [e for e in events if not e.get("sector")]
    sysmsg = ("Classify each employer into one industry sector id. Output JSON "
              '{"items":[{"i":<index>,"sector":"<id or empty>"}]}. Use "" if you cannot tell. '
              "Sector ids: " + ", ".join(SECTORS))
    for k in range(0, len(todo), 60):
        chunk = todo[k:k + 60]
        prompt = "\n".join("%d. %s (%s, %s)" % (i, e["company"], e.get("city") or "-", e["region"])
                           for i, e in enumerate(chunk))
        try:
            res = _deepseek_rest.complete_json(sysmsg, prompt, timeout=180)
        except Exception as ex:
            log("  sector classify failed:", type(ex).__name__, ex)
            return
        for x in res.get("items") or []:
            try:
                e = chunk[int(x.get("i"))]
            except (TypeError, ValueError, IndexError):
                continue
            if x.get("sector") in SECTORS:
                e["sector"] = x["sector"]


# ---------------------------------------------------------------- store

def load_store():
    events, index = {}, {}
    if not os.path.isdir(OUT_DIR):
        return events, index
    for fn in sorted(os.listdir(OUT_DIR)):
        p = os.path.join(OUT_DIR, fn)
        if re.match(r"^\d{4}-\d{2}\.json$", fn):
            with open(p, encoding="utf-8") as f:
                for e in json.load(f):
                    events[e["id"]] = e
        elif fn == "index.json":
            with open(p, encoding="utf-8") as f:
                index = json.load(f)
    return events, index


def dump_events(evs):
    evs = sorted(evs, key=lambda e: (e["date"], e["id"]), reverse=True)
    return "[\n" + ",\n".join(json.dumps(e, ensure_ascii=False, sort_keys=True) for e in evs) + "\n]\n"


def write_store(events, index):
    os.makedirs(OUT_DIR, exist_ok=True)
    by_month = {}
    for e in events.values():
        by_month.setdefault(e["date"][:7], []).append(e)
    changed = False
    for m, evs in by_month.items():
        p = os.path.join(OUT_DIR, m + ".json")
        txt = dump_events(evs)
        old = open(p, encoding="utf-8").read() if os.path.exists(p) else None
        if old != txt:
            with open(p, "w", encoding="utf-8", newline="\n") as f:
                f.write(txt)
            changed = True
    index["months"] = sorted(by_month, reverse=True)
    index["total"] = len(events)
    if changed or not index.get("updated"):
        index["updated"] = dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    with open(os.path.join(OUT_DIR, "index.json"), "w", encoding="utf-8", newline="\n") as f:
        json.dump(index, f, ensure_ascii=False, indent=1, sort_keys=True)
        f.write("\n")
    return changed


def load_seen():
    try:
        with open(SEEN_PATH, encoding="utf-8") as f:
            return json.load(f)
    except (OSError, ValueError):
        return {}


def save_seen(seen):
    cut = (today() - dt.timedelta(days=SEEN_KEEP_DAYS)).isoformat()
    seen = {k: v for k, v in seen.items() if v >= cut}
    with open(SEEN_PATH, "w", encoding="utf-8", newline="\n") as f:
        json.dump(seen, f, sort_keys=True, indent=0)
        f.write("\n")


# ---------------------------------------------------------------- main

def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--news-days", type=int, default=2, help="news look-back window (days)")
    ap.add_argument("--no-llm", action="store_true", help="skip news + sector classification")
    ap.add_argument("--model", default=os.environ.get("LAYOFFS_MODEL", "deepseek-chat"),
                    help="DeepSeek model. Default deepseek-chat: reasoning models can spend the whole "
                         "token budget thinking and return empty JSON.")
    ap.add_argument("--dry-run", action="store_true", help="fetch and judge, write nothing")
    ap.add_argument("--since", help="backfill from this date (YYYY-MM-DD): WARN window and news, "
                                    "week by week; DeepSeek judged in parallel")
    a = ap.parse_args()
    global SINCE
    if a.since:
        SINCE = dt.date.fromisoformat(a.since).isoformat()

    if not a.no_llm:
        from video_pipeline import config
        config.DEEPSEEK_MODEL = a.model
    events, index = load_store()
    sources = index.setdefault("sources", {})
    n_before = len(events)
    failed, ok = [], 0
    new_warn = []
    stamp = today().isoformat()

    # WARN
    for name, fn in WARN_SOURCES.items():
        try:
            rows = fn()
        except Exception as ex:
            src = sources.setdefault(name, {})
            src["error"] = "%s: %s" % (type(ex).__name__, str(ex)[:200])
            # State sites block some CI runner IPs on some days (CA EDD: 403). Every run
            # re-reads the whole window, so one missed day heals itself; only go red when
            # the source has been down for longer than WARN_STALE_DAYS.
            last = src.get("last_ok", "")
            age = (today() - dt.date.fromisoformat(last)).days if last else 999
            if age <= WARN_STALE_DAYS:
                log("SKIPPED %s (last ok %s, %d days ago): %s: %s"
                    % (name, last, age, type(ex).__name__, ex))
            else:
                log("FAILED %s: %s: %s" % (name, type(ex).__name__, ex))
                failed.append(name)
            continue
        evs = warn_events(rows)
        for e in evs:
            prev = events.get(e["id"])
            if prev is None:
                new_warn.append(e)
            elif prev.get("sector") and not e["sector"]:
                e["sector"] = prev["sector"]  # keep earlier classification
            events[e["id"]] = e
        ok += 1
        sources[name] = {"last_ok": stamp, "rows": len(rows), "events_in_window": len(evs)}
        log("%s: %d rows -> %d events in window" % (name, len(rows), len(evs)))

    # News
    if not a.no_llm:
        seen = load_seen()
        try:
            items = fetch_news(a.news_days)
            fresh = [it for it in items if it["nid"] not in seen]
            cand = [it for it in fresh if LAYOFF_RE.search(it["title"])]
            log("news: %d items, %d unseen, %d pass keyword filter" % (len(items), len(fresh), len(cand)))
            added = merged = 0
            cut = SINCE or (today() - dt.timedelta(days=30)).isoformat()
            known = sorted({e["company"] for e in events.values() if e["src"] == "news" and e["date"] >= cut})
            judged, jfail = judge_news(cand, known[-300:], workers=6 if SINCE else 1)
            if cand and len(jfail) == len(cand):
                raise RuntimeError("DeepSeek failed on every batch")
            for it, x in judged:
                e = gate_news(it, x, frozenset(known))
                if e:
                    if merge_news(events, e):
                        added += 1
                    else:
                        merged += 1
            retry = {it["nid"] for it in jfail}
            for it in fresh:
                if it["nid"] not in retry:
                    seen[it["nid"]] = it["date"]
            ok += 1
            sources["news"] = {"last_ok": stamp, "items": len(items), "judged": len(cand),
                               "added": added, "merged": merged, "judge_failed": len(jfail)}
            log("news: +%d events, %d merged into existing" % (added, merged))
            if not a.dry_run:
                save_seen(seen)
        except Exception as ex:
            log("FAILED news: %s: %s" % (type(ex).__name__, ex))
            failed.append("news")
            sources.setdefault("news", {})["error"] = "%s: %s" % (type(ex).__name__, str(ex)[:200])
        classify_sectors(new_warn)  # only events not seen before: no daily re-asking

    if ok == 0:
        log("ERROR: every source failed; nothing written")
        return 3
    for s in sources.values():
        if s.get("last_ok") == stamp:
            s.pop("error", None)
    folded = consolidate_news(events)
    if folded:
        log("consolidate: folded %d repeat news reports into earlier events" % folded)
    cleared = audit_news(events)
    if cleared:
        log("audit: cleared %d unsupported count/AI flags" % cleared)
    if a.dry_run:
        log("dry-run: %d events (was %d); not writing" % (len(events), n_before))
    else:
        changed = write_store(events, index)
        log("wrote %d events (was %d), changed=%s" % (len(events), n_before, changed))
    if failed:
        log("ERROR: failed sources: " + ", ".join(failed))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
