# -*- coding: utf-8 -*-
"""把本会话 aijobrisk-go 新增英文文案（口径 B 全量：EU Blue Card 18 国各一条）
翻译到多语言（es/ja/fr/zh-CN），用 Azure Translator（en 为源），
写入 aijobrisk-go/data/translations-v2/{loc}.{md5(src)%8}.json（幂等合并）。

Blue Card 段落在 Go 运行时是 Tr(replaceCountry(tmpl, CountryName(cc,L)), L)，
故 TM key 内嵌该 locale 的本地化国名，须逐 locale 生成 key。
"""
import os, sys, json, hashlib
sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
from video_pipeline import azure_translate as az

GO = os.path.join(os.path.dirname(__file__), "..", "aijobrisk-go", "data")
TR_DIR = os.path.join(GO, "translations-v2")
N_SHARDS = 8
# 仅站点显示语言；de 已退役（/de/* 301 回英文），继续翻译是白付 Azure 费用。
LOCALES = ["es", "ja", "fr", "zh-CN"]
# 站点 locale -> Azure 目标语言码
AZ_TO = {"es": "es", "ja": "ja", "fr": "fr", "zh-CN": "zh-Hans"}

# ---- EU Blue Card 模板 + 18 国（对齐 migration.go） ----
BLUE_TMPL = ("As an EU member state, {C} admits skilled foreign professionals mainly through "
             "the EU Blue Card and national work-permit routes. Eligibility depends on your "
             "qualifications, a qualifying job offer and salary threshold — not on any single "
             "occupation. Rules and salary thresholds change yearly, so always check the official "
             "source before making plans.")
BLUE_CC = ["FR", "ES", "IT", "NL", "BE", "AT", "PL", "PT", "GR", "HU",
           "CZ", "RO", "LU", "SK", "SI", "HR", "FI", "SE", "EE", "LV", "LT"]

# ---- locale 无关的其余 27 条英文母本 ----
FLAT = [
    # 7 特殊国 body
    "Denmark does not take part in the EU Blue Card but runs its own skilled-migration schemes, such as the Pay Limit Scheme and the Positive List for occupations facing shortages. Eligibility depends on your job offer and salary, not on any single occupation.",
    "As an EEA country, Norway grants skilled-worker residence permits to qualified professionals who hold a concrete job offer meeting local pay and qualification rules; long-term residence can follow. Requirements are set nationally and change over time.",
    "As an EEA country, Iceland issues residence and work permits to qualified professionals with a job offer, subject to labour-market and qualification checks; permanent residence can follow after several years.",
    "Switzerland admits non-EU/EFTA professionals under an annually capped quota system for qualified specialists with a Swiss job offer, via bilateral agreements; settlement permits can follow after several years of residence.",
    "Singapore's main professional work pass is the Employment Pass, granted to qualifying professionals with a job offer above a salary threshold; long-term holders may apply for Permanent Residence. Criteria are set by the Ministry of Manpower and updated regularly.",
    "Japan issues status-of-residence work visas by field, and high-scoring professionals can use the Highly Skilled Professional route, which offers a faster path to permanent residence. Eligibility depends on your qualifications and employer, not on any single occupation.",
    "Korea's E-7 skilled-worker visa is granted to qualifying professionals with a local job offer, and long-term holders may move to F-2/F-5 residence. Requirements are set by the Korea Immigration Service and change over time.",
    # 7 link text
    "Danish Immigration Service (nyidanmark.dk)",
    "Norwegian Directorate of Immigration (UDI)",
    "Directorate of Immigration Iceland (utl.is)",
    "State Secretariat for Migration (SEM)",
    "Ministry of Manpower (MOM)",
    "Immigration Services Agency of Japan",
    "Korea Immigration Service",
    "EU Immigration Portal",
    # tier labels
    "National statistics office (self-collected / register / census)",
    "Eurostat EU-LFS (employment official; 4-digit modelled)",
    "ILOSTAT (UN ILO)",
    # static_pages
    "Official",
    "Data sources & authority by country",
    "We currently cover 43 countries. Occupation employment and pay come from each country's own official statistics, graded by a three-level authority scale.",
    # table headers
    "Country", "Data source", "Classification", "Authority", "Occupation pay",
    # job.html
    "Immigration pathways",
    # 新增国国名（es/pt/ja/fr 的 TM 缺，导致国名标题/标签回退英文；zh-CN 走 ZhCN 字段不受影响）
    "Estonia", "Latvia", "Lithuania", "Switzerland",
    # —— Career outlook 图表（从业人数 + 薪资）——
    "Projected employment", "Chart scale", "Indexed", "Absolute",
    "Historical", "Projected", "Source",
    "Trend shown for the ISCO 2-digit occupational group (shared by all occupations in the group), not measured for this occupation alone.",
    "Indexed view sets the base year to 100.",
    "Salary trend & forecast", "Forecast (estimate)", "monthly",
    "Trend shown for the ISCO 1-digit occupational major group (shared by all occupations in the group), not measured for this occupation alone.",
    "Future years are an estimate: IMF WEO inflation outlook plus the group's observed real-wage trend.",
    # —— SEO/GEO 批次：职业页答案优先 + Human Moat + /data 开放数据集 ——
    "AI risk score",
    "How we score the human moat",
    "Last updated",
    "Data",
    # methodology #human-moat
    "The Human Moat",
    "The human moat is the part of a job that stays hard for AI to do — the tasks that depend on physical presence, accountability, human trust, judgement under ambiguity, or tacit skill. The wider the moat, the more resilient the occupation, even when parts of it are automatable.",
    "We score every occupation on four dimensions that together shape its moat:",
    "How much of the day-to-day work generative AI can already do.",
    "How much of the role rests on skills AI cannot easily replicate.",
    "Whether AI is narrowing the entry-level and junior pathways.",
    "How much AI can augment the role and lift productivity rather than replace it.",
    "A wide human moat with low task exposure signals a resilient career; a narrow moat with high exposure signals a role to reshape early. Every occupation page reuses this same framework so scores are comparable across jobs and countries.",
    # /data page
    "AI Job Risk data",
    "An open ranking of occupations by generative-AI task exposure. Below are the 100 most-exposed and 100 safest jobs across all countries we cover; the full dataset is available as JSON.",
    "Covering", "occupations",
    "Top 100 most exposed to AI", "Top 100 safest from AI",
    "AI exposure",
    "Exposure is the generative-AI task-exposure percentile (ILO Working Paper 140, calibrated with Eloundou et al.). Figures are indicative estimates. Data is licensed CC BY 4.0.",
    # —— 行业 AI 采纳率图 + methodology 说明 ——
    "AI adoption across all industries", "AI adoption in",
    "Measured & to date",
    "AI-adoption rate = share of firms using AI in any business function.",
    "US trajectory shown as a benchmark; national data pending for this country.",
    "This sector is a proxy (not separately measured by the source).",
    "Values after 2026 are a modelled projection.",
    "AI adoption rate by industry",
    "The chart on each industry page tracks the AI adoption rate — the share of firms in a sector using AI in any of their business functions. This is different from AI exposure above: exposure measures how automatable the work is, while adoption measures how many firms have actually started using AI.",
    "Adoption levels come from the US Census Bureau's Business Trends and Outlook Survey (BTOS), the authoritative measured series of firm AI use by industry over time. Each sector is anchored to its latest measured BTOS reading (current use and firms' six-month expectation), and the national BTOS series is used to fit the timing of a logistic diffusion curve.",
    "The curve is shown from five years ago to five years ahead. Values through the present are measured or anchored to BTOS; values after 2026 are a modelled projection (shown as a dashed line), and the pre-2023 segment is a back-cast, since firm AI use was negligible before generative AI. Figures are indicative, not forecasts.",
    "Two limitations: a few sectors not separately measured by BTOS (for example management of companies and public administration) use a proxy value; and BTOS covers the United States only, so other countries currently display the US trajectory as a benchmark until national data is available.",
    # —— industry 页三段式 + 数据驱动 FAQ ——
    "Occupations by AI exposure",
    "which occupations are most exposed to AI?",
    "The most AI-exposed occupations in this industry are",
    "which occupations are most resilient to AI?",
    "The most AI-resilient occupations in this industry are",
    "what is the AI adoption rate?",
    "Around",
    "of firms in this sector currently use AI in a business function, projected to reach about",
    "by 2031.",
    "(US benchmark; national data pending.)",
    "is it a high-risk industry for AI?",
    "The median AI exposure across these occupations is",
    "A higher score means more day-to-day tasks are exposed to AI — it does not mean the jobs disappear.",
    "how many people work in these occupations?",
    "About",
    "people are employed across the tracked occupations in",
    "Occupations can belong to several industries, so this sums occupation employment rather than industry totals.",
    "low", "moderate", "high",
    # —— SEO 关键词对齐:榜单 SEO 标题 + 新榜 + 答案优先 FAQ + 内链锚点 + 统计枢纽 ——
    "Jobs That AI Will Replace",
    "Jobs Least Likely to Be Replaced by AI",
    "Jobs AI Can't Replace",
    "High-Paying AI-Proof Jobs",
    "High-paying AI-proof jobs",
    "Best-paid occupations with low AI exposure",
    "Ranked by generative-AI exposure from ILO research; figures are indicative estimates.",
    "What jobs are most likely to be replaced by AI?",
    "The occupations at the top of this list — where the largest share of day-to-day tasks can be automated or AI-assisted. Exposure reshapes the role and can shrink entry-level hiring; it is not a guarantee the job disappears.",
    "What jobs can AI not replace?",
    "Roles that depend on physical presence, licensed accountability, complex judgement, care and face-to-face trust — the human moat AI struggles to cross. The occupations ranked here have the lowest AI exposure or the deepest moat.",
    "What are the highest-paying AI-proof jobs?",
    "Well-paid occupations with low generative-AI exposure — they combine strong salaries with a wide human moat, so a smaller share of their tasks is automatable. This board ranks them by average pay.",
    # job 页 "Can AI replace {职业}?"
    "Can AI replace",
    "A large share of its day-to-day tasks can already be automated or AI-assisted, so parts of the role are at risk and entry-level hiring may shrink — but full replacement is unlikely in the near term, and the human moat still matters.",
    "AI can handle a meaningful share of its tasks, so the role is being reshaped rather than removed; workers who use AI well gain the advantage.",
    "Most of its work relies on skills AI cannot easily replicate — physical presence, judgement, accountability or human trust — so it is relatively resilient to automation.",
    # /data 统计枢纽 + 内链锚点
    "AI job replacement statistics",
    "countries",
    "highly exposed to AI",
    "moderately exposed",
    "low exposure (resilient)",
    "occupations scored",
    "See also",
    "Jobs that AI will replace",
    "Jobs AI can't replace",
    "How many jobs will AI replace by 2030?",
    # 页脚：资讯订阅 + 联系邮箱（订阅页本身只出英文，见 internal/web/subscribe.go）
    "Subscribe",
    "Contact us",
    # 联系页 /contact（templates/contact.html）
    "Questions, corrections or partnership enquiries? Email us and we'll get back to you.",
    "Found an error in our data? Tell us which page and what looks wrong — it helps us fix it faster.",
    "Email",
    # Ask AI 按钮（templates/_ask_ai.html；internal/web/askai.go）
    "Ask AI about AI Job Risk",
    "Ask AI about this occupation",
    "Opens your AI assistant with a prompt that points it to this page's data.",
]


def load_country_names():
    d = json.load(open(os.path.join(GO, "derived", "COUNTRY_NAME.json"), encoding="utf-8"))
    return d


def load_tm(loc):
    """载入某 locale 现有 TM（合并所有分片），用于解析本地化国名。"""
    tm = {}
    for i in range(N_SHARDS):
        p = os.path.join(TR_DIR, f"{loc}.{i}.json")
        if os.path.exists(p):
            tm.update(json.load(open(p, encoding="utf-8")))
    return tm


def country_name(cc, loc, cnames, tm):
    """复刻 Go CountryName(cc, loc)。"""
    v = cnames.get(cc)
    if not v or not v.get("en"):
        return cc
    if loc == "zh-CN":
        return v.get("zh-CN") or v["en"]
    return tm.get(v["en"], v["en"])  # 缺译回退英文名


def az_translate(texts, loc):
    return az.translate(texts, loc, src_lang="en", )  # 见下方 monkeypatch 说明


# 人工译文：界面短词机翻容易歧义（"Contact" 可能成「联系人」），直接给定，且不依赖 Azure。
# 命中这里的条目不送 Azure；其余照旧机翻。
MANUAL = {
    "es":    {"Subscribe": "Suscribirse", "Contact us": "Contáctanos"},
    "fr":    {"Subscribe": "S'abonner", "Contact us": "Nous contacter"},
    "ja":    {"Subscribe": "購読する", "Contact us": "お問い合わせ"},
    "zh-CN": {"Subscribe": "订阅", "Contact us": "联系我们"},
}

# 联系页文案（人工译文，与 templates/contact.html 中的英文逐字对应）
_CONTACT = {
    "es": {
        "Questions, corrections or partnership enquiries? Email us and we'll get back to you.": "¿Preguntas, correcciones o propuestas de colaboración? Escríbenos y te responderemos.",
        "Found an error in our data? Tell us which page and what looks wrong — it helps us fix it faster.": "¿Has encontrado un error en nuestros datos? Indícanos la página y qué parece incorrecto; así podremos corregirlo antes.",
        "Email": "Correo electrónico",
    },
    "fr": {
        "Questions, corrections or partnership enquiries? Email us and we'll get back to you.": "Des questions, des corrections ou une proposition de partenariat ? Écrivez-nous et nous vous répondrons.",
        "Found an error in our data? Tell us which page and what looks wrong — it helps us fix it faster.": "Vous avez repéré une erreur dans nos données ? Indiquez-nous la page et ce qui semble incorrect : cela nous aide à la corriger plus vite.",
        "Email": "E-mail",
    },
    "ja": {
        "Questions, corrections or partnership enquiries? Email us and we'll get back to you.": "ご質問、データの訂正、提携のご相談はメールでお寄せください。折り返しご連絡します。",
        "Found an error in our data? Tell us which page and what looks wrong — it helps us fix it faster.": "データの誤りを見つけた場合は、該当ページと気になる点をお知らせください。修正が早くなります。",
        "Email": "メール",
    },
    "zh-CN": {
        "Questions, corrections or partnership enquiries? Email us and we'll get back to you.": "有问题、需要更正数据，或想洽谈合作？请给我们发邮件，我们会尽快回复。",
        "Found an error in our data? Tell us which page and what looks wrong — it helps us fix it faster.": "发现数据有误？请告诉我们具体页面和哪里不对，这能帮助我们更快修正。",
        "Email": "邮箱",
    },
}
_CONTACT_ASKAI = {
    "es": {"Ask AI about AI Job Risk": "Pregunta a una IA sobre AI Job Risk", "Ask AI about this occupation": "Pregunta a una IA sobre esta ocupación",
           "Opens your AI assistant with a prompt that points it to this page's data.": "Abre tu asistente de IA con una instrucción que lo dirige a los datos de esta página."},
    "fr": {"Ask AI about AI Job Risk": "Interroger une IA sur AI Job Risk", "Ask AI about this occupation": "Interroger une IA sur ce métier",
           "Opens your AI assistant with a prompt that points it to this page's data.": "Ouvre votre assistant IA avec une consigne qui le renvoie aux données de cette page."},
    "ja": {"Ask AI about AI Job Risk": "AI Job Risk について AI に聞く", "Ask AI about this occupation": "この職業について AI に聞く",
           "Opens your AI assistant with a prompt that points it to this page's data.": "このページのデータを参照するよう指示した状態で AI アシスタントを開きます。"},
    "zh-CN": {"Ask AI about AI Job Risk": "问 AI：AI Job Risk 是什么", "Ask AI about this occupation": "就这个职业问 AI",
              "Opens your AI assistant with a prompt that points it to this page's data.": "打开你的 AI 助手，并预填好提示词，让它以本页数据为依据回答。"},
}
for _loc, _m in _CONTACT_ASKAI.items():
    MANUAL.setdefault(_loc, {}).update(_m)
for _loc, _m in _CONTACT.items():
    MANUAL.setdefault(_loc, {}).update(_m)


def main():
    cnames = load_country_names()
    # 给 azure 模块补 fr / zh-CN 目标映射
    az.LOCALE_TO_AZURE.update(AZ_TO)

    for loc in LOCALES:
        tm = load_tm(loc)
        pairs = {}  # src_key(runtime) -> english_to_translate

        # 1) flat：key == english
        for s in FLAT:
            pairs[s] = s
        # 2) blue card：key 用本地化国名，翻译源用英文名版本
        for cc in BLUE_CC:
            en_name = cnames[cc]["en"]
            loc_name = country_name(cc, loc, cnames, tm)
            key = BLUE_TMPL.replace("{C}", loc_name)      # 运行时 Tr 的 key
            en_src = BLUE_TMPL.replace("{C}", en_name)    # 送 Azure 的英文
            pairs[key] = en_src

        # 已存在译文则跳过（幂等）
        todo = {k: v for k, v in pairs.items() if not tm.get(k)}
        manual = MANUAL.get(loc, {})
        out = {k: manual[k] for k in todo if k in manual}
        todo = {k: v for k, v in todo.items() if k not in manual}
        print(f"[{loc}] 待翻 {len(todo)}/{len(pairs)}（人工译文 {len(out)} 条）")
        if not todo and not out:
            continue

        keys = list(todo.keys())
        srcs = [todo[k] for k in keys]
        B = 25
        try:
            for i in range(0, len(srcs), B):
                res = az.translate(srcs[i:i+B], loc, src_lang="en")
                for k, t in zip(keys[i:i+B], res):
                    out[k] = t
                print(f"  {min(i+B,len(srcs))}/{len(srcs)}")
        except Exception as e:  # 机翻失败不连累其它语种，也不丢已拿到的人工译文
            print(f"  [{loc}] Azure 机翻失败，本语种跳过机翻：{str(e)[:120]}")
        if not out:
            continue

        # 合并写回分片
        shard_new = {}
        for k, t in out.items():
            h = int(hashlib.md5(k.encode("utf-8")).hexdigest(), 16) % N_SHARDS
            shard_new.setdefault(h, {})[k] = t
        for h, kv in shard_new.items():
            p = os.path.join(TR_DIR, f"{loc}.{h}.json")
            cur = json.load(open(p, encoding="utf-8")) if os.path.exists(p) else {}
            cur.update(kv)  # 新键追加到末尾，保持原有顺序与紧凑单行格式
            json.dump(cur, open(p, "w", encoding="utf-8"), ensure_ascii=False, separators=(",", ":"))
        print(f"[{loc}] 写入 {len(out)} 条，覆盖分片 {sorted(shard_new)}")


if __name__ == "__main__":
    main()
