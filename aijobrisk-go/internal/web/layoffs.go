package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"time"

	"aijobrisk/internal/data"
)

// 裁员雷达 /layoffs（仅英文，同 blog）。数据见 internal/data/layoffs.go。
//
// 两类来源分开统计、不相加：WARN（美国 CA/TX/WA 官方预告，口径稳定，适合看趋势）
// 与新闻（全球，覆盖广但口径不一、和 WARN 有重叠）。

const (
	layoffListDays  = 90 // 列表与分布的统计窗口
	layoffKPIDays   = 30
	layoffWeeks     = 16
	layoffSSRRows   = 60 // 服务端直出的行数（无 JS / 爬虫可见）；其余由客户端筛选渲染
	layoffPathLabel = "/layoffs"
)

// WARN 各州官方来源页（事件链接指向这里：WARN 记录本身没有单条 URL）。
var warnSourcePage = map[string]struct{ Name, URL string }{
	"CA": {"California EDD WARN report", "https://edd.ca.gov/en/jobs_and_training/Layoff_Services_WARN"},
	"TX": {"Texas Workforce Commission WARN notices", "https://data.texas.gov/dataset/Worker-Adjustment-and-Retraining-Notification-WARN-/8w53-c4f6"},
	"WA": {"Washington ESD WARN database", "https://fortress.wa.gov/esd/file/WARN/Public/SearchWARN.aspx"},
}

var warnStateName = map[string]string{"CA": "California", "TX": "Texas", "WA": "Washington"}

type layoffKPI struct {
	Value, Prev int
	Up          bool // 比上一期多
	DeltaPct    int  // 与上一期相比的变化（绝对值 %）
	HasDelta    bool
}

func mkKPI(cur, prev int) layoffKPI {
	k := layoffKPI{Value: cur, Prev: prev, Up: cur > prev}
	if prev > 0 {
		d := (cur - prev) * 100 / prev
		if d < 0 {
			d = -d
		}
		k.DeltaPct, k.HasDelta = d, d > 0
	}
	return k
}

type layoffBar struct {
	Label  string // 周一日期 "Dec 8"
	Value  int
	Events int
	H      int // 柱高百分比 0-100
}

type layoffDistRow struct {
	Key, Name, Href string
	Events, Workers int
	W               int // 条形宽度百分比
}

// layoffRow 列表行（服务端直出与客户端 JSON 同源）。
type layoffRow struct {
	D    string `json:"d"`            // 日期
	C    string `json:"c"`            // 公司
	N    int    `json:"n"`            // 人数（0 = 未披露）
	P    string `json:"p,omitempty"`  // 占比文案，如 "5%"
	CC   string `json:"cc"`           // 国家代码
	CN   string `json:"cn"`           // 国家名
	Loc  string `json:"l,omitempty"`  // 地点：城市, 州
	S    string `json:"s,omitempty"`  // 行业 id
	SN   string `json:"sn,omitempty"` // 行业名
	SH   string `json:"sh,omitempty"` // 行业页链接
	AI   bool   `json:"a,omitempty"`  // 明确提到 AI / 自动化
	Src  string `json:"src"`          // warn | news
	Cl   bool   `json:"cl,omitempty"` // 关闭（WARN closure）
	T    string `json:"t,omitempty"`  // 新闻标题 / WARN 来源说明
	Pub  string `json:"pub,omitempty"`
	U    string `json:"u"`           // 来源链接
	More int    `json:"m,omitempty"` // 其余来源数
}

// layoffMonth 年度视图的一个月：WARN 人数与新闻公司数（其中明确提到 AI 的另计）。
type layoffMonth struct {
	Label                   string // "Jan"
	WarnWorkers, WarnEvents int
	News, NewsAI            int
	HW, HN, HAI             int // 柱高百分比（HAI 为柱内 AI 部分占比）
	Partial                 bool
}

// LayoffsVM /layoffs。
type LayoffsVM struct {
	*Ctx
	HasData                     bool
	Updated                     string // "December 12, 2026"
	NewsEvents, NewsWorkers, AI layoffKPI
	WarnNotices, WarnWorkers    layoffKPI
	AIShare                     int // 近 30 天新闻事件里明确提到 AI 的占比 %
	WarnWeeks, NewsWeeks        []layoffBar
	Sectors, Countries          []layoffDistRow
	Rows                        []layoffRow // 服务端直出
	RowsJSON                    template.JS
	NRows                       int
	CountryOpts, SectorOpts     []layoffDistRow
	WarnStates                  string
	WindowDays, KPIDays         int
	// 年度视图（当年 1 月 1 日至今，按月）
	Year                              int
	Months                            []layoffMonth
	YearNews, YearNewsAI, YearAIShare int
	YearWarnEvents, YearWarnWorkers   int
}

func sectorName(id string) string {
	if s := data.SectorByID(id); s != nil {
		return s.Name
	}
	return ""
}

func toLayoffRow(ctx *Ctx, e *data.LayoffEvent) layoffRow {
	r := layoffRow{D: e.Date, C: e.Company, N: e.Count, CC: e.Country, CN: data.LayoffCountryName(e.Country),
		S: e.Sector, AI: e.AI, Src: e.Src, Cl: e.Closure}
	if e.Pct > 0 {
		r.P = strings.TrimSuffix(strings.TrimSuffix(trimFloat(e.Pct), ".0"), ".") + "%"
	}
	if e.Sector != "" {
		r.SN = sectorName(e.Sector)
		r.SH = ctx.WithL("/industry/" + e.Sector)
	}
	if e.Src == "warn" {
		loc := warnStateName[e.Region]
		if e.City != "" {
			loc = e.City + ", " + e.Region
		}
		r.Loc = loc
		sp := warnSourcePage[e.Region]
		r.T, r.U = sp.Name, sp.URL
		if e.Sites > 1 {
			r.T += " · " + itoa(e.Sites) + " sites"
		}
		return r
	}
	if len(e.Sources) > 0 {
		r.T, r.Pub, r.U = e.Sources[0].Title, e.Sources[0].Pub, e.Sources[0].URL
		r.More = len(e.Sources) - 1
	}
	return r
}

func trimFloat(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func itoa(n int) string { return comma(n) }

// weekStart 该日期所在周的周一（UTC）。
func weekStart(t time.Time) time.Time {
	wd := (int(t.Weekday()) + 6) % 7
	return t.AddDate(0, 0, -wd)
}

func sumWindow(evs []*data.LayoffEvent, src string, from, to string) (events, workers int) {
	for _, e := range evs {
		if e.Src == src && e.Date >= from && e.Date < to {
			events++
			workers += e.Count
		}
	}
	return
}

// Layoffs /layoffs。
func Layoffs(w http.ResponseWriter, ctx *Ctx) {
	ctx.Active = "insights"
	ctx.EnglishOnly = true
	ctx.Title = "Layoff Tracker: Latest Layoffs & Job Cuts, Updated Daily | " + SiteName
	ctx.Description = "Daily layoff radar: company job cuts reported worldwide plus official US WARN notices, " +
		"by industry and country — and which layoffs are explicitly linked to AI."

	today := data.LayoffsToday()
	day := func(t time.Time) string { return t.Format("2006-01-02") }
	tomorrow := day(today.AddDate(0, 0, 1))
	k0 := day(today.AddDate(0, 0, -layoffKPIDays+1))
	kPrev := day(today.AddDate(0, 0, -2*layoffKPIDays+1))
	firstWeek := weekStart(today).AddDate(0, 0, -7*(layoffWeeks-1))
	listFrom := day(today.AddDate(0, 0, -layoffListDays+1))
	earliest := listFrom
	if d := day(firstWeek); d < earliest {
		earliest = d
	}
	if kPrev < earliest {
		earliest = kPrev
	}
	evs := data.LayoffsSince(earliest)

	vm := &LayoffsVM{Ctx: ctx, HasData: len(data.Layoffs()) > 0, WindowDays: layoffListDays, KPIDays: layoffKPIDays,
		WarnStates: "California, Texas and Washington"}
	if u := data.LayoffsUpdated(); len(u) >= 10 {
		vm.Updated = fmtdate(u[:10])
	}

	// KPI：近 30 天 vs 前 30 天
	ne, nw := sumWindow(evs, "news", k0, tomorrow)
	pe, pw := sumWindow(evs, "news", kPrev, k0)
	vm.NewsEvents, vm.NewsWorkers = mkKPI(ne, pe), mkKPI(nw, pw)
	we, ww := sumWindow(evs, "warn", k0, tomorrow)
	pwe, pww := sumWindow(evs, "warn", kPrev, k0)
	vm.WarnNotices, vm.WarnWorkers = mkKPI(we, pwe), mkKPI(ww, pww)
	ai, aiPrev := 0, 0
	for _, e := range evs {
		if e.Src == "news" && e.AI {
			if e.Date >= k0 {
				ai++
			} else if e.Date >= kPrev {
				aiPrev++
			}
		}
	}
	vm.AI = mkKPI(ai, aiPrev)
	if ne > 0 {
		vm.AIShare = (ai*100 + ne/2) / ne
	}

	// 周柱状图
	idx := map[string]int{}
	for i := 0; i < layoffWeeks; i++ {
		ws := firstWeek.AddDate(0, 0, 7*i)
		lab := ws.Format("Jan 2")
		vm.WarnWeeks = append(vm.WarnWeeks, layoffBar{Label: lab})
		vm.NewsWeeks = append(vm.NewsWeeks, layoffBar{Label: lab})
		idx[day(ws)] = i
	}
	for _, e := range evs {
		t, err := time.Parse("2006-01-02", e.Date)
		if err != nil {
			continue
		}
		i, ok := idx[day(weekStart(t))]
		if !ok {
			continue
		}
		if e.Src == "warn" {
			vm.WarnWeeks[i].Value += e.Count
			vm.WarnWeeks[i].Events++
		} else {
			vm.NewsWeeks[i].Value++
			vm.NewsWeeks[i].Events++
		}
	}
	scale := func(bs []layoffBar) {
		mx := 0
		for _, b := range bs {
			mx = max(mx, b.Value)
		}
		for i := range bs {
			if mx > 0 {
				bs[i].H = bs[i].Value * 100 / mx
			}
		}
	}
	scale(vm.WarnWeeks)
	scale(vm.NewsWeeks)

	// 年度视图：当年 1 月起逐月。新闻按公司计数（同一裁员的后续报道已在数据侧合并），不加总人数：
	// 新闻里的人数口径不一（全球计划、多年目标），加总会误导。
	vm.Year = today.Year()
	mi := map[string]int{}
	for m := time.January; m <= today.Month(); m++ {
		mt := time.Date(vm.Year, m, 1, 0, 0, 0, 0, time.UTC)
		mi[mt.Format("2006-01")] = len(vm.Months)
		vm.Months = append(vm.Months, layoffMonth{Label: mt.Format("Jan"), Partial: m == today.Month()})
	}
	for _, e := range data.LayoffsSince(fmt.Sprintf("%d-01-01", vm.Year)) {
		if len(e.Date) < 7 || e.Date >= tomorrow {
			continue
		}
		i, ok := mi[e.Date[:7]]
		if !ok {
			continue
		}
		if e.Src == "warn" {
			vm.Months[i].WarnWorkers += e.Count
			vm.Months[i].WarnEvents++
			vm.YearWarnWorkers += e.Count
			vm.YearWarnEvents++
		} else {
			vm.Months[i].News++
			vm.YearNews++
			if e.AI {
				vm.Months[i].NewsAI++
				vm.YearNewsAI++
			}
		}
	}
	if vm.YearNews > 0 {
		vm.YearAIShare = (vm.YearNewsAI*100 + vm.YearNews/2) / vm.YearNews
	}
	mxW, mxN := 0, 0
	for _, m := range vm.Months {
		mxW, mxN = max(mxW, m.WarnWorkers), max(mxN, m.News)
	}
	for i := range vm.Months {
		m := &vm.Months[i]
		if mxW > 0 {
			m.HW = m.WarnWorkers * 100 / mxW
		}
		if mxN > 0 {
			m.HN = m.News * 100 / mxN
		}
		if m.News > 0 {
			m.HAI = m.NewsAI * 100 / m.News // 柱内占比：AI 部分画在该月柱子的底部
		}
	}

	// 列表与分布（近 90 天）
	secAgg := map[string]*layoffDistRow{}
	ccAgg := map[string]*layoffDistRow{}
	for _, e := range evs {
		if e.Date < listFrom {
			continue
		}
		r := toLayoffRow(ctx, e)
		vm.Rows = append(vm.Rows, r)
		if e.Sector != "" {
			a := secAgg[e.Sector]
			if a == nil {
				a = &layoffDistRow{Key: e.Sector, Name: r.SN, Href: r.SH}
				secAgg[e.Sector] = a
			}
			a.Events++
			a.Workers += e.Count
		}
		cc := e.Country
		a := ccAgg[cc]
		if a == nil {
			a = &layoffDistRow{Key: cc, Name: r.CN}
			ccAgg[cc] = a
		}
		a.Events++
		a.Workers += e.Count
	}
	dist := func(m map[string]*layoffDistRow, top int) (all, shown []layoffDistRow) {
		for _, v := range m {
			all = append(all, *v)
		}
		sort.SliceStable(all, func(i, j int) bool {
			if all[i].Events != all[j].Events {
				return all[i].Events > all[j].Events
			}
			return all[i].Name < all[j].Name
		})
		shown = all
		if len(shown) > top {
			shown = shown[:top]
		}
		if len(shown) > 0 {
			mx := shown[0].Events
			out := make([]layoffDistRow, len(shown))
			for i, v := range shown {
				v.W = v.Events * 100 / mx
				out[i] = v
			}
			shown = out
		}
		return
	}
	var sAll, cAll []layoffDistRow
	sAll, vm.Sectors = dist(secAgg, 12)
	cAll, vm.Countries = dist(ccAgg, 12)
	vm.SectorOpts = sortByName(sAll)
	vm.CountryOpts = sortByName(cAll)

	vm.NRows = len(vm.Rows)
	b, _ := json.Marshal(vm.Rows)
	vm.RowsJSON = template.JS(b)
	if len(vm.Rows) > layoffSSRRows {
		vm.Rows = vm.Rows[:layoffSSRRows]
	}

	ld := datasetLDObj(ctx.Site, ctx.CanonicalURL(), "Layoff tracker — company job cuts and US WARN notices", ctx.Description)
	delete(ld, "isBasedOn")
	ld["citation"] = []any{
		map[string]any{"@type": "CreativeWork", "name": warnSourcePage["CA"].Name, "url": warnSourcePage["CA"].URL},
		map[string]any{"@type": "CreativeWork", "name": warnSourcePage["TX"].Name, "url": warnSourcePage["TX"].URL},
		map[string]any{"@type": "CreativeWork", "name": warnSourcePage["WA"].Name, "url": warnSourcePage["WA"].URL},
	}
	if u := data.LayoffsUpdated(); u != "" {
		ld["dateModified"] = u
	}
	ld["temporalCoverage"] = listFrom + "/" + day(today)
	ctx.JSONLD = jsonLD(ld)
	ctx.SetAskAITopic("layoffs", "the layoff tracker")
	renderPage(w, "layoffs.html", vm)
}

func sortByName(rows []layoffDistRow) []layoffDistRow {
	out := append([]layoffDistRow(nil), rows...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
