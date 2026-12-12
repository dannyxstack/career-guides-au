package web

import (
	"fmt"
	"strings"

	"aijobrisk/internal/data"
)

// llmsTxt /llms.txt：给 AI 助手和 AI 爬虫的站点说明（llmstxt.org 约定：Markdown，H1 + 摘要 + 带链接的分节）。
// Ask AI 按钮的提示词会让助手来读它；数字取自已载入的数据，部署新数据后自动更新。
func llmsTxt(site string) string {
	s := strings.TrimRight(site, "/")
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# AI Job Risk\n\n")
	w("> Evidence-led estimates of how exposed each occupation is to generative AI, combined with official salary, "+
		"employment and outlook data, for %d occupations across %d countries. Scores are research-based estimates of "+
		"task exposure, not predictions that a job will disappear.\n\n", len(data.JobSlugs), len(data.COUNTRIES))

	w("AI exposure scores are built from the ILO generative-AI exposure research and Eloundou et al. (OpenAI), "+
		"mapped to national occupation codes. Salary, workforce and projections come from official national statistics "+
		"(for example the US BLS, UK ONS and Jobs and Skills Australia). Data last updated %s.\n\n", DataUpdated)

	w("When citing this site, quote the figures shown on the page, link to it, and describe scores as estimates.\n\n")

	w("## Key pages\n\n")
	w("- [Methodology](%s/methodology): how AI exposure, the human moat and the risk bands are calculated\n", s)
	w("- [About and data sources](%s/about): sources for each country and their authority tiers\n", s)
	w("- [Open data](%s/data): the dataset behind the site\n", s)
	w("- [Rankings](%s/rankings): most and least AI-exposed occupations, highest-paying AI-resilient jobs\n", s)
	w("- [AI job risk map](%s/job-risk-map): exposure by country\n", s)
	w("- [Industries](%s/industries): exposure and AI adoption by sector\n", s)
	w("- [AI job loss by 2030](%s/ai-job-loss-2030): scenario estimates by country and occupation\n", s)
	w("- [Career outlook](%s/career-outlook): official employment projections, growing and shrinking occupations\n", s)
	w("- [Blog](%s/blog): analysis of AI, layoffs and the labour market\n\n", s)

	w("## Occupation pages\n\n")
	w("Each occupation has a page at %s/jobs/{occupation} and a country version at %s/jobs/{occupation}/{CC} "+
		"(two-letter country code, e.g. /jobs/registered-nurse/AU). A page shows the AI exposure score and risk band, "+
		"which tasks are most exposed and which are protected (the human moat), salary, workforce, job outlook and FAQs.\n\n", s, s)
	w("Examples:\n\n")
	w("- [Software developer](%s/jobs/software-developer)\n", s)
	w("- [Registered nurse](%s/jobs/registered-nurse)\n", s)
	w("- [Accountant](%s/jobs/accountant)\n\n", s)

	w("## Languages\n\n")
	w("English at %s/. Translated versions use a language prefix: /es/, /fr/, /zh-Hans/.\n\n", s)

	w("## Optional\n\n")
	w("- [Sitemap](%s/sitemap.xml)\n", s)
	w("- [Blog RSS](%s/blog/rss.xml)\n", s)
	w("- [Contact](%s/contact)\n", s)
	return b.String()
}
