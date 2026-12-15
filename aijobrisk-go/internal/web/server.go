package web

import (
	"log"
	"net/http"
	"sort"
	"strings"

	"aijobrisk/internal/i18n"
)

// sortStable 稳定排序泛型助手。
func sortStable[T any](s []T, less func(a, b T) bool) {
	sort.SliceStable(s, func(i, j int) bool { return less(s[i], s[j]) })
}

// renderPage 渲染并处理错误。
func renderPage(w http.ResponseWriter, page string, vm any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := Render(w, page, vm); err != nil {
		log.Printf("render %s: %v", page, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

// NewCtx 从请求构造渲染上下文（剥语言前缀）。
func NewCtx(r *http.Request, site string) *Ctx {
	loc, bare := i18n.SplitLocale(r.URL.Path)
	q := ""
	if r.URL.RawQuery != "" {
		q = "?" + r.URL.RawQuery
	}
	return &Ctx{Loc: loc, CL: i18n.ContentLocale(loc), Site: site, Bare: bare, Query: q}
}

// Router 页面路由：剥语言前缀后按裸路径分发（对齐 Astro middleware + 文件路由）。
func Router(site string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// SSR 页面允许浏览器每次验证、边缘短缓存；敏感页面可在处理器内覆写为 no-store。
		w.Header().Set("Cache-Control", PageCacheControl)
		ctx := NewCtx(r, site)
		if ctx.Bare == "/" {
			Home(w, ctx)
			return
		}
		seg := strings.Split(strings.Trim(ctx.Bare, "/"), "/")
		// 退役显示语言（de 等）：/xx[/...] 301 → 英文对应页，合并信号、消除半英文重复页。
		if i18n.RetiredLocales[seg[0]] {
			dest := "/" + strings.Join(seg[1:], "/")
			http.Redirect(w, r, dest+ctx.Query, http.StatusMovedPermanently)
			return
		}
		switch seg[0] {
		case "jobs":
			switch len(seg) {
			case 2:
				Job(w, ctx, seg[1], "")
				return
			case 3:
				Job(w, ctx, seg[1], seg[2])
				return
			}
		case "industries":
			if len(seg) == 1 {
				Industries(w, ctx, "")
				return
			}
			if len(seg) == 2 {
				Industries(w, ctx, seg[1])
				return
			}
		case "industry":
			if len(seg) == 2 {
				Industry(w, ctx, seg[1], "")
				return
			}
			if len(seg) == 3 {
				Industry(w, ctx, seg[1], seg[2])
				return
			}
		case "rankings":
			Rankings(w, ctx, seg[1:])
			return
		case "search":
			if len(seg) == 1 {
				Search(w, ctx, r.URL.Query().Get("q"))
				return
			}
		case "suggest":
			if len(seg) == 1 {
				Suggest(w, ctx, r.URL.Query().Get("q"))
				return
			}
		case "about":
			if len(seg) == 1 {
				About(w, ctx)
				return
			}
		case "ai-proof-jobs-chart":
			if len(seg) == 1 {
				AIProofChart(w, r, ctx)
				return
			}
		case "contact":
			if len(seg) == 1 {
				Contact(w, ctx)
				return
			}
		case "methodology":
			if len(seg) == 1 {
				Methodology(w, ctx)
				return
			}
		case "compare":
			if len(seg) == 1 {
				CompareIndex(w, ctx)
				return
			}
			if len(seg) == 2 {
				ComparePair(w, ctx, seg[1])
				return
			}
		case "job-risk-map":
			if len(seg) == 1 {
				RiskMap(w, ctx, "")
				return
			}
			if len(seg) == 2 {
				RiskMap(w, ctx, seg[1])
				return
			}
		case "ai-job-loss-2030":
			if len(seg) == 1 {
				JobLossHub(w, ctx)
				return
			}
			if len(seg) == 2 {
				JobLossCountry(w, ctx, seg[1])
				return
			}
		case "career-outlook":
			if len(seg) == 1 {
				OutlookHub(w, ctx)
				return
			}
			if len(seg) == 2 {
				OutlookCountry(w, ctx, seg[1])
				return
			}
		case "layoffs":
			// 裁员雷达仅英文（同 blog）：带语言前缀 301 回 /layoffs。
			if ctx.Loc != "en" {
				http.Redirect(w, r, ctx.Bare+ctx.Query, http.StatusMovedPermanently)
				return
			}
			if len(seg) == 1 {
				Layoffs(w, ctx)
				return
			}
		case "insights":
			if len(seg) == 1 {
				Insights(w, ctx)
				return
			}
		case "subscribe":
			// 订阅页与博客一样只出英文：带语言前缀 301 回 /subscribe。
			if ctx.Loc != "en" {
				http.Redirect(w, r, ctx.Bare+ctx.Query, http.StatusMovedPermanently)
				return
			}
			if len(seg) == 1 {
				Subscribe(w, r, ctx)
				return
			}
		case "blog":
			// blog 仅英文：带语言前缀（ctx.Loc != en）301 回英文对应页，避免半英文重复页。
			if ctx.Loc != "en" {
				http.Redirect(w, r, ctx.Bare+ctx.Query, http.StatusMovedPermanently)
				return
			}
			switch {
			case len(seg) == 1:
				BlogIndex(w, ctx)
				return
			case len(seg) == 2 && seg[1] == "rss.xml":
				BlogRSS(w, ctx)
				return
			case len(seg) == 3 && seg[1] == "tag":
				BlogTag(w, ctx, seg[2])
				return
			case len(seg) == 2:
				BlogPost(w, ctx, seg[1])
				return
			}
		case "data":
			if len(seg) == 1 {
				DataPage(w, ctx)
				return
			}
			if len(seg) == 2 && seg[1] == "occupations.json" {
				DataJSON(w, ctx)
				return
			}
		}
		notFound(w, ctx)
	})
}

// permanentRedirect 用于处理器内部的规范 URL 合并。只写 Location/状态，避免生成
// 带请求 Host 的目标地址；调用方必须传站内绝对路径。
func permanentRedirect(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusMovedPermanently)
}

func notFound(w http.ResponseWriter, ctx *Ctx) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	ctx.Active = ""
	ctx.Title = ctx.Tr("Page not found") + " | AI Job Risk"
	renderPage(w, "404.html", &struct{ *Ctx }{ctx})
}
