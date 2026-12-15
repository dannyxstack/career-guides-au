package web

import (
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"aijobrisk/internal/data"
)

// /ai-proof-jobs-chart —— 「薪资 × AI 暴露」四象限图。
//
// 一个页面、默认美国；?cc=XX 切换国家（服务端渲染同一模板）。带 cc 的版本 noindex 且 canonical
// 指回裸地址：不生成几十个国家变体 URL（参见 career-outlook 的教训）。
// 图由页面脚本按嵌入的 JSON 画（SVG，按容器宽度重绘、标签避让）；四象限职业列表、FAQ 等文字
// 内容全部服务端输出，搜索引擎和无 JS 访客都能看到。
//
// 分界线：横向取 AI 暴露第 50 百分位，纵向取该国这些职业的年薪中位数。

const qdPath = "/ai-proof-jobs-chart"

// 一个国家要提供图，需满足：
//   - 至少 qdMinOccs 个职业既有暴露分又有薪资；
//   - 至少 qdMinDistinct 个不同的薪资值。有些国家的薪资是按职业大类给的平均值
//     （CN 424 个职业只有 5 个薪资值，AU 8 个，LT/LV 3 个），画出来是几条横线，没有意义。
const (
	qdMinOccs     = 50
	qdMinDistinct = 50
)

// qdLabels 招牌职业的短标签（英文 / 简中）。slug 在多国共用（ISCO 归一后），其它国家命中的也用。
// 顺序即手机上放标签的优先级。
var qdLabels = []struct{ Slug, En, Zh string }{
	{"airline-pilots-copilots-and-flight-engineers", "Airline pilot", "飞行员"},
	{"family-medicine-physician", "Doctor", "医生"},
	{"dentists-general", "Dentist", "牙医"},
	{"chief-executives", "CEO", "首席执行官"},
	{"lawyer", "Lawyer", "律师"},
	{"software-developer", "Software developer", "软件工程师"},
	{"registered-nurse", "Nurse", "护士"},
	{"electrician", "Electrician", "电工"},
	{"plumbers-pipefitters-and-steamfitters", "Plumber", "水管工"},
	{"accountants-and-auditors", "Accountant", "会计师"},
	{"cashier", "Cashier", "收银员"},
	{"customer-service-representative", "Customer service", "客服"},
	{"telemarketer", "Telemarketer", "电话销售"},
	{"interpreter-and-translator", "Translator", "翻译"},
	{"chefs-and-head-cooks", "Chef", "厨师"},
	{"construction-laborers", "Construction worker", "建筑工人"},
	{"janitors-and-cleaners-except-maids-and-housekeeping-cleaners", "Cleaner", "清洁工"},
	{"waiters-and-waitresses", "Waiter", "服务员"},
	{"heavy-and-tractortrailer-truck-drivers", "Truck driver", "卡车司机"},
	{"nursing-assistant", "Nursing assistant", "护理员"},
	{"elementary-school-teachers-except-special-education", "Teacher", "小学教师"},
	{"security-guard", "Security guard", "保安"},
	{"landscaping-and-groundskeeping-workers", "Landscaper", "园艺工"},
	{"carpenter", "Carpenter", "木匠"},
	{"project-management-specialists", "Project manager", "项目经理"},
	{"automotive-service-technicians-and-mechanics", "Auto mechanic", "汽修工"},
	{"police-and-sheriffs-patrol-officers", "Police officer", "警察"},
	{"hairdressers-hairstylists-and-cosmetologists", "Hairdresser", "美发师"},
	{"bartender", "Bartender", "调酒师"},
	{"real-estate-sales-agents", "Real estate agent", "房产经纪"},
	{"welders-cutters-solderers-and-brazers", "Welder", "电焊工"},
	{"marketing-manager", "Marketing manager", "市场经理"},
	{"firefighter", "Firefighter", "消防员"},
	{"financial-and-investment-analysts", "Financial analyst", "金融分析师"},
	{"pharmacist", "Pharmacist", "药剂师"},
	{"civil-engineer", "Civil engineer", "土木工程师"},
	{"mechanical-engineer", "Mechanical engineer", "机械工程师"},
	{"paramedic", "Paramedic", "急救员"},
	{"graphic-designer", "Graphic designer", "平面设计师"},
	{"taxi-driver", "Taxi driver", "出租车司机"},
	{"dental-hygienist", "Dental hygienist", "口腔卫生师"},
	{"data-scientist", "Data scientist", "数据科学家"},
	{"web-developer", "Web developer", "网页开发"},
	{"writers-and-authors", "Writer", "作家"},
	{"photographer", "Photographer", "摄影师"},
	{"architects-except-landscape-and-naval", "Architect", "建筑师"},
	{"flight-attendant", "Flight attendant", "空乘"},
	{"massage-therapist", "Massage therapist", "按摩师"},
	{"editors", "Editor", "编辑"},
	{"barber", "Barber", "理发师"},
	{"clinical-and-counseling-psychologists", "Psychologist", "心理学家"},
	{"news-analysts-reporters-and-journalists", "Journalist", "记者"},
	{"broadcast-announcers-and-radio-disc-jockeys", "Radio host", "电台主播"},
	{"political-scientist", "Political scientist", "政治学家"},
	{"historian", "Historian", "历史学家"},
	{"mathematician", "Mathematician", "数学家"},
	{"model", "Model", "模特"},
	{"veterinarian", "Veterinarian", "兽医"},
}

// qdFill 招牌职业不足时，按就业人数补到这么多个标签（非美国国家主要靠它）。
const qdFill = 40

type qdPoint struct {
	S string  `json:"s"`           // slug
	N string  `json:"n"`           // 显示名（当前语言）
	L string  `json:"l,omitempty"` // 图上短标签；空 = 不标注
	X float64 `json:"x"`           // AI 暴露百分位
	Y float64 `json:"y"`           // 年薪
	W float64 `json:"w"`           // 从业人数
	Q string  `json:"q"`           // 象限 safe|shift|low|risk
	P int     `json:"p"`           // 标签优先级（小 = 先放）
}

type qdQuad struct {
	Key, Name, Desc string
	SharePct, NOccs int
	Jobs            []qdJob
}

type qdJob struct {
	Name, Href, Pay string
}

type qdCountry struct {
	CC, Name, Href string
	On             bool
}

// QuadrantVM 页面。
type QuadrantVM struct {
	*Ctx
	CC, CountryName, Median, Lead, Note string
	N                                   int
	Quads                               []qdQuad // safe, shift, low, risk
	Countries                           []qdCountry
	FAQ                                 []faqRow
	DataJSON, TextJSON                  template.JS
}

var (
	qdOnce      sync.Once
	qdCountries []string // 数据足够的国家，按 data.COUNTRIES 顺序
)

func qdAvailable() []string {
	qdOnce.Do(func() {
		for _, cc := range data.COUNTRIES {
			n, distinct := 0, map[int]bool{}
			for _, o := range data.OccByCountry(cc) {
				if o.AI != nil && o.AI.AioePct.Ptr() != nil && o.AvgSalary.Ptr() != nil && *o.AvgSalary.Ptr() > 0 {
					n++
					distinct[int(*o.AvgSalary.Ptr()+0.5)] = true
				}
			}
			if n >= qdMinOccs && len(distinct) >= qdMinDistinct {
				qdCountries = append(qdCountries, cc)
			}
		}
	})
	return qdCountries
}

func qdQuadOf(x, y, median float64) string {
	switch {
	case y >= median && x < 50:
		return "safe"
	case y >= median:
		return "shift"
	case x < 50:
		return "low"
	}
	return "risk"
}

func truncRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// AIProofChart 处理器。
func AIProofChart(w http.ResponseWriter, r *http.Request, ctx *Ctx) {
	avail := qdAvailable()
	cc := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("cc")))
	if r.URL.Query().Has("cc") {
		ctx.Noindex = true // 国家变体不进索引，canonical 指回裸地址
	}
	ok := false
	for _, c := range avail {
		if c == cc {
			ok = true
		}
	}
	if !ok {
		cc = "US"
	}
	CL := ctx.CL
	zh := ctx.Loc == "zh-Hans"

	short := map[string][2]string{}
	prio := map[string]int{}
	for i, l := range qdLabels {
		short[l.Slug] = [2]string{l.En, l.Zh}
		prio[l.Slug] = i
	}

	var pts []qdPoint
	for _, o := range data.OccByCountry(cc) {
		if o.AI == nil || o.AI.AioePct.Ptr() == nil || o.AvgSalary.Ptr() == nil || *o.AvgSalary.Ptr() <= 0 {
			continue
		}
		p := qdPoint{S: o.Slug, N: data.Name(o, CL), X: *o.AI.AioePct.Ptr(), Y: *o.AvgSalary.Ptr(), P: 1 << 30}
		if v := o.WorkforceSize.Ptr(); v != nil {
			p.W = *v
		}
		if s, has := short[o.Slug]; has {
			p.P = prio[o.Slug]
			switch {
			case ctx.Loc == "en":
				p.L = s[0]
			case zh:
				p.L = s[1]
			default:
				p.L = truncRunes(p.N, 22)
			}
		}
		pts = append(pts, p)
	}
	ys := make([]float64, len(pts))
	for i, p := range pts {
		ys[i] = p.Y
	}
	sort.Float64s(ys)
	median := ys[len(ys)/2]
	if len(ys)%2 == 0 {
		median = (ys[len(ys)/2-1] + ys[len(ys)/2]) / 2
	}

	// 招牌职业不足 qdFill 个时，按就业人数补标签。
	nLab := 0
	for _, p := range pts {
		if p.L != "" {
			nLab++
		}
	}
	if nLab < qdFill {
		idx := make([]int, len(pts))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(a, b int) bool { return pts[idx[a]].W > pts[idx[b]].W })
		for rank, i := range idx {
			if nLab >= qdFill {
				break
			}
			if pts[i].L == "" && pts[i].W > 0 {
				pts[i].L = truncRunes(pts[i].N, 22)
				pts[i].P = 1000 + rank
				nLab++
			}
		}
	}

	var totalW float64
	agg := map[string]*qdQuad{}
	order := []string{"safe", "shift", "low", "risk"}
	names := map[string][2]string{
		"safe":  {ctx.Tr("High pay, low exposure"), ctx.Tr("Well paid and hard to automate: physical, licensed or hands-on work.")},
		"shift": {ctx.Tr("High pay, high exposure"), ctx.Tr("Well paid, but much of the work is writing, analysis or code that AI can assist: expect the job to change.")},
		"low":   {ctx.Tr("Lower pay, low exposure"), ctx.Tr("Hard to automate, but pay is below the median.")},
		"risk":  {ctx.Tr("Lower pay, high exposure"), ctx.Tr("Routine desk and phone work: the most pressure from AI.")},
	}
	for _, k := range order {
		agg[k] = &qdQuad{Key: k, Name: names[k][0], Desc: names[k][1]}
	}
	wByQ := map[string]float64{}
	for i := range pts {
		p := &pts[i]
		p.Q = qdQuadOf(p.X, p.Y, median)
		totalW += p.W
		wByQ[p.Q] += p.W
		agg[p.Q].NOccs++
	}
	// 象限列表：有标签的职业，按薪资降序。
	byPay := make([]qdPoint, len(pts))
	copy(byPay, pts)
	sort.SliceStable(byPay, func(a, b int) bool { return byPay[a].Y > byPay[b].Y })
	for _, p := range byPay {
		if p.L == "" {
			continue
		}
		v := p.Y
		agg[p.Q].Jobs = append(agg[p.Q].Jobs, qdJob{Name: p.L, Href: ctx.WithL("/jobs/" + p.S + "/" + cc), Pay: data.FmtSalary(&v, cc)})
	}
	var quads []qdQuad
	for _, k := range order {
		q := agg[k]
		if totalW > 0 {
			q.SharePct = int(wByQ[k]/totalW*100 + 0.5)
		}
		quads = append(quads, *q)
	}

	var countries []qdCountry
	for _, c := range avail {
		href := ctx.WithL(qdPath)
		if c != "US" {
			href += "?cc=" + c
		}
		countries = append(countries, qdCountry{CC: c, Name: data.CountryName(c, CL), Href: href, On: c == cc})
	}

	country := data.CountryName(cc, CL)
	med := data.FmtSalary(&median, cc)
	safeTop := []string{}
	for _, j := range agg["safe"].Jobs {
		if len(safeTop) == 5 {
			break
		}
		safeTop = append(safeTop, j.Name)
	}
	faq := []faqRow{
		{Q: ctx.Tr("Why are doctors, lawyers and nurses in the high-exposure half?"), Open: true,
			A: ctx.Tr("Exposure counts how many of a job's tasks overlap with what generative AI can do: writing notes, summarising records, drafting documents, answering routine questions. Doctors, lawyers and nurses spend a large share of their time on exactly that kind of work, so they score high. It does not mean AI can do the job: diagnosis, examination, legal judgement, licensed accountability and hands-on care stay with people. High exposure usually means the job changes, not that it disappears.")},
		{Q: ctx.Tr("Which well-paid jobs are least exposed to AI?"),
			A: fmt.Sprintf("%s %s: %s.", ctx.Tr("In"), country, strings.Join(safeTop, ", ")) + " " +
				ctx.Tr("They pay above the median and depend on physical presence, licensed responsibility or hands-on skill.")},
		{Q: ctx.Tr("How many workers are in each quadrant?"),
			A: fmt.Sprintf("%s: %d%% · %s: %d%% · %s: %d%% · %s: %d%%.",
				quads[0].Name, quads[0].SharePct, quads[1].Name, quads[1].SharePct,
				quads[2].Name, quads[2].SharePct, quads[3].Name, quads[3].SharePct)},
		{Q: ctx.Tr("What does the AI exposure score mean?"),
			A: ctx.Tr("It is a percentile (0–100) of how much of an occupation's work overlaps with generative AI, based on ILO research and Eloundou et al. (OpenAI). 50 is the middle of all occupations. It is a research-based estimate, not a forecast of job losses.")},
	}

	ctx.Active = "insights"
	ctx.Title = ctx.Tr("AI-proof jobs chart") + " — " + ctx.Tr("salary vs AI exposure") + " (" + country + ") | " + SiteName
	ctx.Description = fmt.Sprintf("%d %s · %s: %s. %s", len(pts), ctx.Tr("occupations"), country, med,
		ctx.Tr("Find which jobs are well paid and least exposed to AI, and where yours sits."))
	ctx.JSONLD = jsonLD(
		datasetLDObj(ctx.Site, ctx.CanonicalURL(), "Salary vs AI exposure by occupation", ctx.Description),
		faqPageLD(faq),
	)
	ctx.SetAskAI(ctx.Tr("Ask AI about this chart"),
		"Visit "+ctx.CanonicalURL()+" and read the page.\n\n"+
			"Explain the chart of salary against AI exposure: what each quadrant means, which well-paid jobs are least exposed, "+
			"and why some professional jobs such as doctors and lawyers score high on exposure. "+
			"Then help me work out where my own job sits and what that means for me.\n\n"+
			"Quote the page's numbers and link to it. The scores are research-based estimates, not predictions: say so, "+
			"and do not invent figures that are not on the page.")

	// 无符号货币（SEK、NOK、CHF…）：刻度只写数字，币种写进纵轴标题，避免长前缀被左边距截断。
	sym, yTitle := data.SalarySymbol(cc), ctx.Tr("Median salary")
	axisSym := sym
	if strings.HasSuffix(sym, " ") {
		axisSym = ""
		yTitle += " (" + strings.TrimSpace(sym) + ")"
	}
	t := map[string]any{
		"exp": ctx.Tr("AI exposure"), "pay": ctx.Tr("Median salary"), "wf": ctx.Tr("Workers"),
		"view": ctx.Tr("View full analysis →"), "x": ctx.Tr("AI exposure percentile"),
		"xl": ctx.Tr("← Less exposed"), "xr": ctx.Tr("More exposed →"), "y": yTitle,
		"sym": sym, "axisSym": axisSym, "median": median, "cc": cc, "jobBase": ctx.WithL("/jobs/"),
		"q": map[string]string{"safe": names["safe"][0], "shift": names["shift"][0], "low": names["low"][0], "risk": names["risk"][0]},
	}
	renderPage(w, "ai_proof_jobs.html", &QuadrantVM{
		Ctx: ctx, CC: cc, CountryName: country, Median: med, N: len(pts),
		Note:  strings.ReplaceAll(ctx.Tr("Dividing lines: the 50th exposure percentile and the median salary across these occupations ({median}). Salary axis is logarithmic. Tap or hover a dot for details."), "{median}", med),
		Lead:  strings.NewReplacer("{n}", fmt.Sprint(len(pts)), "{country}", country).Replace(ctx.Tr("{n} occupations in {country}, plotted by AI exposure and median pay. Jobs to the left share few tasks with generative AI; jobs to the right share many. Higher means better paid.")),
		Quads: quads, Countries: countries, FAQ: faq,
		DataJSON: jsonJS(pts), TextJSON: jsonJS(t),
	})
}
