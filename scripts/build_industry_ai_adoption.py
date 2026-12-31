# -*- coding: utf-8 -*-
"""Bake the industry AI-adoption (penetration) time series for aijobrisk-go.

Metric = share of firms using AI in any business function — the US Census
Business Trends and Outlook Survey (BTOS) definition, the authoritative
measured series for AI adoption by industry over time.

Real anchors baked in below:
  * National biweekly series 2023-09 → 2025-10 (BTOS "AI in producing goods or
    services" question; via EIG-Research/ai-btos) — used to fit the diffusion
    TIMING (logistic k, t0).
  * Per-sector "currently use AI" (QID 7) and "will use in 6 months" (QID 24, now 28),
    latest BTOS period 202625 (QID 28 since the 2026 renumbering), from the
    official Sector.xlsx. These set each sector's LEVEL.

Method (transparent, documented): a logistic diffusion curve
    p(t) = L / (1 + exp(-k (t - t0)))
shares the nationally-fitted timing (k, t0); each sector's ceiling L is solved
so the curve passes through its real current level. Values are emitted for
BASE_YEAR±5 years; anything after BASE_YEAR is flagged projected (dashed). 2021–2023 is a
back-cast (AI adoption was negligible pre-ChatGPT). Non-US countries reuse the
US trajectory scaled by a per-country multiplier (default 1.0 = US-benchmarked,
pending national data).

Output: aijobrisk-go/data/industry_ai_adoption.json (deployed with data/).
"""
import json
import math
import os

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "..", "aijobrisk-go", "data", "industry_ai_adoption.json")

# ── Real BTOS national series (old-def), (decimal-year, percent) ──────────────
NATIONAL = [
    (2023.712, 3.7), (2023.788, 3.8), (2023.865, 4.4), (2023.942, 4.9),
    (2024.058, 5.3), (2024.135, 5.4), (2024.25, 4.2), (2024.365, 4.8),
    (2024.481, 4.7), (2024.596, 5.1), (2024.712, 5.9), (2024.827, 6.0),
    (2024.942, 6.1), (2025.058, 6.7), (2025.173, 7.4), (2025.288, 8.3),
    (2025.404, 9.2), (2025.519, 9.3), (2025.635, 9.7), (2025.75, 10.0),
]

# ── Real BTOS per-sector levels: id -> (current %, +6mo %) ────────────────────
# Source: official BTOS Sector.xlsx, QID7 ("currently use", any business function)
# and QID28 ("will use in the next six months"; was QID24), period 202625
# (reference 2026-11-16 → 11-29, released 2026-12-17). Census now labels the
# question "Super Intelligence or SI (formerly Artificial Intelligence or AI)";
# question ID and wording are otherwise unchanged, so the series is treated as
# continuous. Agriculture is suppressed ("S") in 202625 and keeps its 202525
# value (see ANCHOR_T). management/government are proxies (BTOS suppresses /
# excludes public administration), scaled by national growth since 202525.
SECTORS = {
    "information": (48.7, 55.6), "professional": (43.2, 47.0),
    "finance": (36.5, 42.4), "real-estate": (29.9, 35.1),
    "education": (35.4, 39.3), "health": (26.4, 32.3),
    "utilities": (18.4, 24.0), "arts": (21.7, 25.8),
    "admin-support": (22.5, 25.9), "wholesale": (20.7, 27.7),
    "retail": (20.2, 23.5), "manufacturing": (24.8, 28.4),
    "other-services": (16.2, 18.5), "construction": (15.6, 19.2),
    "mining": (9.5, 10.6), "agriculture": (7.9, 9.0),
    "hospitality": (12.0, 16.7), "transport": (11.8, 15.3),
    "management": (24.7, 29.0), "government": (15.7, 20.0),
}
PROXY = {"management", "government"}

NATIONAL_NOW = 24.7   # BTOS national QID7 "Yes", period 202625
T_NOW = 2026.89       # anchor time for per-sector "current" (period 202625)
# Sectors whose latest value is suppressed keep an older anchor (value, time).
ANCHOR_T = {"agriculture": 2025.96}   # 202525
BASE_YEAR = 2027      # "now" on the charts: values after this are projected
YEARS = list(range(BASE_YEAR - 5, BASE_YEAR + 6))   # past 5y … future 5y
CEIL = 92.0           # logistic saturation ceiling (no sector reaches 100%)


def fit_logistic_timing(series):
    """Fit p=L/(1+e^-k(t-t0)) to the national series; return (k, t0).

    Small dependency-free Levenberg-ish grid + local refine (scipy not assumed).
    """
    ts = [t for t, _ in series]
    ys = [v for _, v in series]
    t_lo = ts[0]

    def sse(L, k, t0):
        s = 0.0
        for t, y in zip(ts, ys):
            p = L / (1 + math.exp(-k * (t - t0)))
            s += (p - y) ** 2
        return s

    best = None
    for L in [12, 15, 18, 22, 28, 35, 45, 60]:
        for k in [0.6, 0.9, 1.2, 1.6, 2.0, 2.6, 3.2]:
            for t0 in [t_lo + d for d in (0.5, 1.0, 1.5, 2.0, 2.5, 3.0, 3.5)]:
                e = sse(L, k, t0)
                if best is None or e < best[0]:
                    best = (e, L, k, t0)
    return best[2], best[3]


def logistic_L_from_current(current, k, t0, t_now=T_NOW):
    """Solve L so the curve hits `current` at t_now."""
    return current * (1 + math.exp(-k * (t_now - t0)))


def series_for(current, k, t0, t_now=T_NOW):
    L = logistic_L_from_current(current, k, t0, t_now)
    if L > CEIL:
        # High-adoption sector: capping L alone would make the curve undershoot
        # its measured value. Keep L at the ceiling and shift this sector's
        # timing instead, so the curve still passes through `current` at t_now.
        L = CEIL
        t0 = t_now + math.log(CEIL / current - 1) / k
    out = []
    for y in YEARS:
        p = L / (1 + math.exp(-k * (y - t0)))
        out.append([y, round(p, 1), 1 if y > BASE_YEAR else 0])
    return out


def main():
    k, t0 = fit_logistic_timing(NATIONAL)
    doc = {
        "source": "US Census Bureau, Business Trends and Outlook Survey (BTOS) — "
                  "AI use in any business function (QID7/QID28, period 202625); "
                  "early national series via EIG-Research/ai-btos.",
        "source_url": "https://www.census.gov/programs-surveys/btos.html",
        "definition": "Share of firms using AI in any of their business functions.",
        "measured_from": 2023.7,
        "measured_to": T_NOW,
        "base_year": BASE_YEAR,
        "note": "Metric is firm AI-adoption (BTOS), not task exposure. The curve is a "
                "logistic diffusion model sharing the nationally-fitted timing, scaled to "
                "each sector's measured current level; values after " + str(BASE_YEAR) + " are projected and "
                "pre-2023 values are back-cast. Non-US countries reuse the US trajectory (pending "
                "national data).",
        "fit": {"k": round(k, 3), "t0": round(t0, 3), "t_now": T_NOW, "ceiling": CEIL},
        "years": YEARS,
        "proxy_sectors": sorted(PROXY),
        "all": series_for(NATIONAL_NOW, k, t0),
        "sectors": {sid: series_for(cur, k, t0, ANCHOR_T.get(sid, T_NOW)) for sid, (cur, _exp) in SECTORS.items()},
        "sector_anchor": {sid: {"current": cur, "exp6mo": exp} for sid, (cur, exp) in SECTORS.items()},
        "country_mult": {"US": 1.0, "_default": 1.0},
    }
    os.makedirs(os.path.dirname(OUT), exist_ok=True)
    json.dump(doc, open(OUT, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
    print(f"fit k={k:.3f} t0={t0:.3f}")
    print("all-industries series:", doc["all"])
    print(f"wrote {OUT}  ({len(SECTORS)} sectors, years {YEARS[0]}–{YEARS[-1]})")


if __name__ == "__main__":
    main()
