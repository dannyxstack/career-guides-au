package web

import (
	"net/http"
	"sort"
	"strings"
	"sync"

	"aijobrisk/internal/data"
)

// DataUpdated sitemap lastmod 与页面「最后更新」展示用。
// 启动时由 main 从 data.Updated（data/ 关键数据源的最新 mtime）覆盖；
// 这里的字面量只是取不到 mtime 时的兜底，不要再手工维护它。
var DataUpdated = "2026-07-16"

var boardIDs = []string{"most-exposed", "least-exposed", "highest-paying", "largest-workforce", "strongest-demand", "deepest-moat", "ai-proof-high-paying"}

// sitemapMaxGlobalJobs 职业页进 sitemap 的上限（按英语市场就业人数排序后截断）。
//
// 背景：2026-10-24 已做过一轮缩表面积（country 职业页整体移出、全球 workforce>=10k
// 阈值），sitemap 从 ~27,500 降到 4,399，GSC 的「已发现」精确跟随到 4,402——说明
// Google 完整重读了新 sitemap。但 7 周后已编入索引仍然只有 19 个。结论是抓取预算
// （约 400 次/月，其中真正用于内容页的只有 100~150）远小于 4,399，必须再收一个量级，
// 让预算集中到真正可能排名的页面上。配额成长后再分批放开。
const sitemapMaxGlobalJobs = 300

// sitemapMinAngloWorkforce 入选职业页的英语市场就业人数下限。
// 与上面的上限是「与」关系：先过下限，再按排序截断到上限。
const sitemapMinAngloWorkforce = 50_000

// sitemapAngloCountry 决定职业页优先级的英语市场。
//
// 为什么不用全球就业人数：全球口径被印度/中国/印尼的农业人口主导，排序头部是
// field-crop-and-vegetable-grower（1.8 亿）、crop-farm-labourer（4,200 万）这类
// 英文世界几乎无人搜索的职业——而 Googlebot 实测唯一爬过的职业页正是前者，因为它
// 排在 sitemap 第一位。换成英语市场口径后头部变成 registered-nurse / software-developer /
// accountants-and-auditors，与站点的英文 SEO 目标一致。
var sitemapAngloCountry = map[string]bool{"US": true, "UK": true, "AU": true, "CA": true, "NZ": true, "IE": true}

// sitemapCountries 国家维度页面（rankings/industries/industry 的 /{cc} 变体）进 sitemap
// 的国家白名单。46 国全量会产生 ~600 个国家页，和职业页抢同一份抓取预算；
// 页面本身仍可访问、仍可由站内链接与 AI 爬虫到达，只是不再主动推给 Google。
func sitemapCountries() []string {
	out := make([]string, 0, len(sitemapAngloCountry))
	for _, cc := range data.COUNTRIES {
		if sitemapAngloCountry[cc] {
			out = append(out, cc)
		}
	}
	return out
}

// countrySEOUpdated 仅在国家维度页面的可见正文或 SEO 元数据实质更新时修改。
// 它与 DataUpdated（底层数据包日期）分开，避免模板更新仍谎报旧数据日期。
const countrySEOUpdated = "2026-11-01"

type sitemapURL struct {
	Path    string
	LastMod string
}

func pageURLs() []sitemapURL {
	// 只有页面主体会随数据包变化时才发 lastmod。联系页、Insights 导航页没有
	// 可验证的修改日期，宁可省略，也不拿数据日期冒充页面更新时间。
	p := []sitemapURL{
		{"/", DataUpdated}, {"/about", DataUpdated}, {"/methodology", DataUpdated},
		{"/search", DataUpdated}, {"/compare", DataUpdated}, {"/industries", countrySEOUpdated},
		{"/rankings", countrySEOUpdated}, {"/job-risk-map", DataUpdated},
		{"/insights", ""}, {"/ai-job-loss-2030", DataUpdated},
		{"/career-outlook", DataUpdated}, {"/layoffs", layoffsLastmod()}, {"/data", DataUpdated}, {"/contact", ""}, {qdPath, DataUpdated},
	}
	// /ai-job-loss-2030/{cc} 与 /career-outlook/{cc} 已并入各自 hub（客户端 #CC 切换），
	// 旧 URL 301 到锚点，不再进 sitemap。
	// 风险地图是本站独有的可视化资产，46 国全量保留（只有 46 个 URL，很便宜）。
	for _, cc := range data.COUNTRIES {
		p = append(p, sitemapURL{"/job-risk-map/" + cc, DataUpdated})
	}
	// rankings / industries / industry 的国家变体只提交英语市场，见 sitemapCountries。
	for _, cc := range sitemapCountries() {
		// /rankings 与 /industries 的无后缀路由就是 US；显式 /US 会 301，不进 sitemap。
		if cc != "US" {
			p = append(p, sitemapURL{"/rankings/" + cc, countrySEOUpdated})
		}
		// 无行业映射的国家渲染出来是空页，不进 sitemap（见 data.HasIndustryData）。
		if cc != "US" && data.HasIndustryData(cc) {
			p = append(p, sitemapURL{"/industries/" + cc, countrySEOUpdated})
		}
	}
	for _, s := range data.Sectors {
		p = append(p, sitemapURL{"/industry/" + s.ID, countrySEOUpdated})
		for _, cc := range sitemapCountries() {
			if cc == "US" || !data.HasSectorData(cc, s.ID) {
				continue
			}
			p = append(p, sitemapURL{"/industry/" + s.ID + "/" + cc, countrySEOUpdated})
		}
	}
	for _, b := range boardIDs {
		p = append(p, sitemapURL{"/rankings/" + b, countrySEOUpdated})
		for _, cc := range sitemapCountries() {
			if cc != "US" {
				p = append(p, sitemapURL{"/rankings/" + b + "/" + cc, countrySEOUpdated})
			}
		}
	}
	return p
}

// jobGlobalURLs 职业页 sitemap，顺序与 PriorityJobSlugs 一致。
func jobGlobalURLs() []sitemapURL {
	slugs := PriorityJobSlugs()
	out := make([]sitemapURL, 0, len(slugs))
	for _, s := range slugs {
		out = append(out, sitemapURL{"/jobs/" + s, DataUpdated})
	}
	return out
}

// priorityJobsOnce 缓存优先级清单：职业数据在启动时一次性加载，之后不变，
// 而首页每次渲染都要用这份清单，不能每请求重算一遍 4,491 条的排序。
var priorityJobsOnce struct {
	sync.Once
	slugs []string
}

// PriorityJobSlugs 进 sitemap 的职业 slug，按英语市场就业人数降序、截断到
// sitemapMaxGlobalJobs。首页的「浏览全部职业」区复用同一份清单——sitemap 推荐什么，
// 首页就必须链到什么，否则 Google 从内链拿到的优先级和 sitemap 互相打架。
//
// 顺序本身有意义：Googlebot 实测是从 sitemap 开头往下爬、爬几十条就耗尽预算，
// 所以最值钱的页面必须排在最前面。
func PriorityJobSlugs() []string {
	priorityJobsOnce.Do(func() { priorityJobsOnce.slugs = computePriorityJobSlugs() })
	return priorityJobsOnce.slugs
}

func computePriorityJobSlugs() []string {
	type candidate struct {
		slug string
		wf   float64
	}
	cands := make([]candidate, 0, len(data.JobSlugs))
	for _, s := range data.JobSlugs {
		if data.IsNEC(s) { // C3：n.e.c. 不入 sitemap
			continue
		}
		wf := sitemapAngloWorkforce(data.JobBySlug(s))
		if wf < sitemapMinAngloWorkforce {
			continue
		}
		cands = append(cands, candidate{s, wf})
	}
	// 同分按 slug 升序，保证每次启动产出的 sitemap 完全一致——否则 Google 每次抓取
	// 看到的是一份顺序随机抖动的清单，既浪费预算也削弱 lastmod 的可信度。
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].wf != cands[j].wf {
			return cands[i].wf > cands[j].wf
		}
		return cands[i].slug < cands[j].slug
	})
	if len(cands) > sitemapMaxGlobalJobs {
		cands = cands[:sitemapMaxGlobalJobs]
	}
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		out = append(out, c.slug)
	}
	return out
}

// sitemapAngloWorkforce 该职业在英语市场的就业人数合计，见 sitemapAngloCountry 的说明。
func sitemapAngloWorkforce(g *data.JobGroup) float64 {
	if g == nil {
		return 0
	}
	sum := 0.0
	for _, o := range g.Countries {
		if o.WorkforceSize.Set && sitemapAngloCountry[o.Country] {
			sum += o.WorkforceSize.V
		}
	}
	return sum
}

var xmlEsc = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func abs(site, p string) string { return xmlEsc.Replace(site + p) }

func buildURLSet(urls []sitemapURL, site string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, u := range urls {
		b.WriteString("<url><loc>")
		b.WriteString(abs(site, u.Path))
		b.WriteString("</loc>")
		if u.LastMod != "" {
			b.WriteString("<lastmod>" + u.LastMod + "</lastmod>")
		}
		b.WriteString("</url>")
	}
	b.WriteString("</urlset>")
	return b.String()
}

func buildIndex(children []sitemapURL, site string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, c := range children {
		b.WriteString("<sitemap><loc>" + abs(site, c.Path) + "</loc>")
		if c.LastMod != "" {
			b.WriteString("<lastmod>" + c.LastMod + "</lastmod>")
		}
		b.WriteString("</sitemap>")
	}
	b.WriteString("</sitemapindex>")
	return b.String()
}

func latestBlogUpdate(posts []*data.BlogPost) string {
	latest := ""
	for _, p := range posts {
		if p.UpdatedAt > latest {
			latest = p.UpdatedAt
		}
	}
	return latest
}

func latestURLUpdate(urls []sitemapURL) string {
	latest := ""
	for _, u := range urls {
		if u.LastMod > latest {
			latest = u.LastMod
		}
	}
	return latest
}

func sitemapChildren() []sitemapURL {
	return []sitemapURL{
		{"/sitemap-pages.xml", latestURLUpdate(pageURLs())},
		{"/sitemap-jobs.xml", DataUpdated},
		{"/sitemap-blog.xml", latestBlogUpdate(data.BlogPosts())},
	}
}

// buildBlogSitemap blog 专属 sitemap：英文 only（无 hreflang），每篇用真实 updated_at 做 lastmod。
func buildBlogSitemap(site string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	last := latestBlogUpdate(data.BlogPosts())
	if last == "" {
		last = DataUpdated
	}
	b.WriteString("<url><loc>" + abs(site, "/blog") + "</loc><lastmod>" + last + "</lastmod></url>")
	for _, t := range data.BlogTags() {
		tagLast := latestBlogUpdate(data.BlogByTag(t))
		b.WriteString("<url><loc>" + abs(site, "/blog/tag/"+t) + "</loc><lastmod>" + tagLast + "</lastmod></url>")
	}
	for _, p := range data.BlogPosts() {
		b.WriteString("<url><loc>" + abs(site, "/blog/"+p.Slug) + "</loc><lastmod>" + p.UpdatedAt + "</lastmod></url>")
	}
	b.WriteString("</urlset>")
	return b.String()
}

func writeXML(w http.ResponseWriter, s string) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", DiscoveryCacheControl)
	w.Write([]byte(s))
}

// RegisterSitemap 注册 sitemap / robots 端点。
func RegisterSitemap(mux *http.ServeMux, site string) {
	mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) { writeXML(w, buildIndex(sitemapChildren(), site)) })
	mux.HandleFunc("/sitemap-pages.xml", func(w http.ResponseWriter, r *http.Request) { writeXML(w, buildURLSet(pageURLs(), site)) })
	mux.HandleFunc("/sitemap-jobs.xml", func(w http.ResponseWriter, r *http.Request) { writeXML(w, buildURLSet(jobGlobalURLs(), site)) })
	mux.HandleFunc("/sitemap-blog.xml", func(w http.ResponseWriter, r *http.Request) { writeXML(w, buildBlogSitemap(site)) })
	mux.HandleFunc("/llms.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", DiscoveryCacheControl)
		w.Write([]byte(llmsTxt(site)))
	})
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", DiscoveryCacheControl)
		w.Write([]byte("User-agent: *\nAllow: /\n\nSitemap: " + strings.TrimRight(site, "/") + "/sitemap.xml\n"))
	})
}

// layoffsLastmod 裁员雷达 lastmod：最近一次数据变化的日期（无数据则省略）。
func layoffsLastmod() string {
	if u := data.LayoffsUpdated(); len(u) >= 10 {
		return u[:10]
	}
	return ""
}
