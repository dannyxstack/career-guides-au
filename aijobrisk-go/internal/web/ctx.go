package web

import (
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"os"
	"path/filepath"

	"aijobrisk/internal/data"
	"aijobrisk/internal/i18n"
)

// SiteName 站名。
const SiteName = "AI Job Risk"

// LocaleURL 语言下拉 / hreflang 用。
type LocaleURL struct {
	Code, Label, Hreflang, Href string
}

// NavItem 顶部导航项。
type NavItem struct {
	Key, Label, Href string
	On               bool
}

// Ctx 每个页面共享的渲染上下文（页面 VM 内嵌 *Ctx）。
type Ctx struct {
	Loc         string // 显示语言
	CL          string // 内容层 locale
	Site        string // 站点绝对根，如 https://aijobrisk.com
	Active      string // 当前导航高亮 key
	Title       string
	Description string
	Bare        string // 去语言前缀的英文裸路径
	Query       string // 原始 query（含 ? 或空）
	JSONLD      template.JS
	Noindex     bool        // 方案 C3：n.e.c. 兜底桶页面 noindex,follow
	EnglishOnly bool        // blog 等仅英文板块：不发多语 hreflang（其余语言前缀 301 回英文）
	OGType      string      // og:type（默认 website；文章页设 article）
	OGImage     string      // og:image 绝对 URL（空则不发）
	AskAIInline *AskAIBlock // 页面正文内的 Ask AI 块（职业页）；设置后页脚不再重复显示
	AskAITopic  *AskAIBlock // 页脚 Ask AI 改为问本页（SetAskAITopic）；未设置时问整个网站
}

// OGTypeOr og:type，默认 website。
func (c *Ctx) OGTypeOr() string {
	if c.OGType != "" {
		return c.OGType
	}
	return "website"
}

func (c *Ctx) Tr(s string) string { return data.Tr(s, c.CL) }

// TrAdopt 翻译并代入采纳率图年份（{year} 现在、{from}/{to} 首末年）。
func (c *Ctx) TrAdopt(s string) string { return data.TrAdoptYears(s, c.CL) }
func (c *Ctx) WithL(p string) string   { return i18n.WithL(c.Loc, p) }

// RobotsNoindex 是否输出 noindex：n.e.c. 降权页（Noindex）或翻译未完整的显示语言。
func (c *Ctx) RobotsNoindex() bool { return c.Noindex || !i18n.IsIndexable(c.Loc) }

func (c *Ctx) HrefHome() string                { return i18n.HrefHome(c.Loc) }
func (c *Ctx) HrefJob(slug string) string      { return i18n.HrefJob(c.Loc, slug, "") }
func (c *Ctx) HrefJobC(slug, cc string) string { return i18n.HrefJob(c.Loc, slug, cc) }
func (c *Ctx) HrefIndustries() string          { return i18n.HrefIndustries(c.Loc, "") }
func (c *Ctx) HrefRankings() string            { return i18n.HrefRankings(c.Loc, "") }
func (c *Ctx) HrefCompare() string             { return i18n.HrefCompare(c.Loc, "") }
func (c *Ctx) HrefSearch() string              { return i18n.HrefSearch(c.Loc) }
func (c *Ctx) HrefMethodology() string         { return i18n.HrefMethodology(c.Loc) }
func (c *Ctx) HrefAbout() string               { return i18n.HrefAbout(c.Loc) }
func (c *Ctx) HrefBlog() string                { return i18n.HrefBlog(c.Loc) }
func (c *Ctx) HrefBlogPost(slug string) string { return i18n.HrefBlogPost(c.Loc, slug) }
func (c *Ctx) HrefBlogTag(tag string) string   { return i18n.HrefBlogTag(c.Loc, tag) }

// SiteName 供模板使用。
func (c *Ctx) SiteName() string { return SiteName }

// CanonicalURL 当前页 canonical（语言前缀 + 裸路径）。
func (c *Ctx) CanonicalURL() string {
	return c.Site + i18n.WithL(c.Loc, c.Bare)
}

// Nav 顶部导航项（已本地化 + 高亮）。
func (c *Ctx) Nav() []NavItem {
	defs := []struct{ key, label, href string }{
		{"occupations", "Occupations", "/"},
		{"rankings", "Rankings", "/rankings"},
		{"industries", "Industries", "/industries"},
		{"map", "Risk map", "/job-risk-map"},
		{"insights", "Insights", "/insights"},
		{"blog", "Blog", "/blog"},
		{"compare", "Compare", "/compare"},
		{"about", "About", "/about"},
	}
	out := make([]NavItem, len(defs))
	for i, d := range defs {
		out[i] = NavItem{Key: d.key, Label: c.Tr(d.label), Href: i18n.WithL(c.Loc, d.href), On: c.Active == d.key}
	}
	return out
}

// LangOptions 语言下拉；隐藏入口的语言（i18n.hiddenDisplay）不列出。
func (c *Ctx) LangOptions() []LocaleURL {
	var out []LocaleURL
	for _, d := range i18n.PublicDisplayLocales() {
		out = append(out, LocaleURL{Code: d.Code, Label: d.Label, Hreflang: d.Hreflang,
			Href: i18n.WithL(d.Code, c.Bare) + c.Query})
	}
	return out
}

// Alternates hreflang 备用链接（对外暴露的显示语言 + x-default）；仅英文板块不发。
// 隐藏入口的语言不发 hreflang——它们整页 noindex，指过去只会制造重复内容信号。
func (c *Ctx) Alternates() []LocaleURL {
	if c.EnglishOnly {
		return nil
	}
	var out []LocaleURL
	for _, d := range i18n.PublicDisplayLocales() {
		out = append(out, LocaleURL{Code: d.Code, Hreflang: d.Hreflang,
			Href: c.Site + i18n.WithL(d.Code, c.Bare)})
	}
	return out
}

// assetVersion app.css 内容的短哈希，启动时由 SetAssetVersion 设置。
var assetVersion string

// SetAssetVersion 按 app.css 内容计算版本号，拼进样式表地址。
// 线上 Cloudflare 给 /static/* 设了 4 小时浏览器缓存：地址不变时，改了 CSS 访客最多要等 4 小时才看得到；
// 地址带内容哈希后，内容一变地址就变，缓存自然失效，内容不变则照常命中缓存。
func SetAssetVersion(staticDir string) {
	b, err := os.ReadFile(filepath.Join(staticDir, "app.css"))
	if err != nil {
		return
	}
	sum := sha256.Sum256(b)
	assetVersion = hex.EncodeToString(sum[:])[:10]
}

// AssetVer 模板用：/static/app.css?v={{ .AssetVer }}
func (c *Ctx) AssetVer() string { return assetVersion }

// XDefault hreflang x-default（英文裸 URL）。
func (c *Ctx) XDefault() string { return c.Site + c.Bare }

// CurLoc 当前显示语言码（下拉 selected 判断用）。
func (c *Ctx) CurLoc() string { return c.Loc }
