package web

import (
	"fmt"
	"html/template"
	"net/url"
	"strings"
)

// 「Ask AI」：一排按钮，点开主流 AI 助手并预填一段提示词，让它去读本站页面再回答。
// 对 GEO（生成式引擎优化）的意义：用户用自己的 AI 工具问到本站时，答案以本页数据为准并带回链接。
//
// 两种用法：
//   - 页脚：全站通用，问「AI Job Risk 是什么、怎么用」。
//   - 职业页：在 FAQ 之后，问「AI 会不会取代这个职业」，并要求引用本页数据。
//     职业页设置 ctx.AskAIInline 后页脚就不再重复显示。
//
// 提示词用英文（各家模型最稳），末尾要求用当前页面的语言回答。

type askAIProvider struct {
	Key, Name, Base string // Base 是拼接 q 参数前的地址（含 ? 或 &）
	Icon            template.HTML
}

// AskAILink 模板用。
type AskAILink struct {
	Key, Name, Href string
	Icon            template.HTML
}

// AskAIBlock 一组 Ask AI 按钮。Intents 非空时显示一排问题选项（纯 CSS 单选切换，
// 无 JS 时固定第一项），每个选项对应一组按钮；此时 Links 不用。
type AskAIBlock struct {
	Heading, Hint string
	Links         []AskAILink
	Intents       []AskAIIntent
}

// AskAIIntent 同一页面上的一种问法。
type AskAIIntent struct {
	Key, Label string
	Links      []AskAILink
}

// JobAskFacts 写进职业页提示词的关键数据（英文）。助手打不开链接时（部分免费版、未开联网）
// 也能据此回答，而不是凭常识给出与本页矛盾的数字。
type JobAskFacts struct {
	Score          string // 如 "64% AI risk score (2030)" 或 "AI exposure 64/100"
	Salary         string // 如 "$148,100 average salary"
	Replaced, Moat []string
	Skills         []string
	Adjacent       []adjVM // 名称 + 站内链接
}

// askAIProviders 顺序即展示顺序。各家的预填参数形式取自其公开的分享/搜索链接；
// 若某家改了参数，只会打开空对话，不会出错。图标路径为各品牌 logo（与 Two Strangers 所用相同）。
var askAIProviders = []askAIProvider{
	{"chatgpt", "ChatGPT", "https://chatgpt.com/?hints=search&q=", `<path d="M9.205 8.658v-2.26c0-.19.072-.333.238-.428l4.543-2.616c.619-.357 1.356-.523 2.117-.523 2.854 0 4.662 2.212 4.662 4.566 0 .167 0 .357-.024.547l-4.71-2.759a.797.797 0 00-.856 0l-5.97 3.473zm10.609 8.8V12.06c0-.333-.143-.57-.429-.737l-5.97-3.473 1.95-1.118a.433.433 0 01.476 0l4.543 2.617c1.309.76 2.189 2.378 2.189 3.948 0 1.808-1.07 3.473-2.76 4.163zM7.802 12.703l-1.95-1.142c-.167-.095-.239-.238-.239-.428V5.899c0-2.545 1.95-4.472 4.591-4.472 1 0 1.927.333 2.712.928L8.23 5.067c-.285.166-.428.404-.428.737v6.898zM12 15.128l-2.795-1.57v-3.33L12 8.658l2.795 1.57v3.33L12 15.128zm1.796 7.23c-1 0-1.927-.332-2.712-.927l4.686-2.712c.285-.166.428-.404.428-.737v-6.898l1.974 1.142c.167.095.238.238.238.428v5.233c0 2.545-1.974 4.472-4.614 4.472zm-5.637-5.303l-4.544-2.617c-1.308-.761-2.188-2.378-2.188-3.948A4.482 4.482 0 014.21 6.327v5.423c0 .333.143.571.428.738l5.947 3.449-1.95 1.118a.432.432 0 01-.476 0zm-.262 3.9c-2.688 0-4.662-2.021-4.662-4.519 0-.19.024-.38.047-.57l4.686 2.71c.286.167.571.167.856 0l5.97-3.448v2.26c0 .19-.07.333-.237.428l-4.543 2.616c-.619.357-1.356.523-2.117.523zm5.899 2.83a5.947 5.947 0 005.827-4.756C22.287 18.339 24 15.84 24 13.296c0-1.665-.713-3.282-1.998-4.448.119-.5.19-.999.19-1.498 0-3.401-2.759-5.947-5.946-5.947-.642 0-1.26.095-1.88.31A5.962 5.962 0 0010.205 0a5.947 5.947 0 00-5.827 4.757C1.713 5.447 0 7.945 0 10.49c0 1.666.713 3.283 1.998 4.448-.119.5-.19 1-.19 1.499 0 3.401 2.759 5.946 5.946 5.946.642 0 1.26-.095 1.88-.309a5.96 5.96 0 004.162 1.713z"/>`},
	{"claude", "Claude", "https://claude.ai/new?q=", `<path d="M4.709 15.955l4.72-2.647.08-.23-.08-.128H9.2l-.79-.048-2.698-.073-2.339-.097-2.266-.122-.571-.121L0 11.784l.055-.352.48-.321.686.06 1.52.103 2.278.158 1.652.097 2.449.255h.389l.055-.157-.134-.098-.103-.097-2.358-1.596-2.552-1.688-1.336-.972-.724-.491-.364-.462-.158-1.008.656-.722.881.06.225.061.893.686 1.908 1.476 2.491 1.833.365.304.145-.103.019-.073-.164-.274-1.355-2.446-1.446-2.49-.644-1.032-.17-.619a2.97 2.97 0 01-.104-.729L6.283.134 6.696 0l.996.134.42.364.62 1.414 1.002 2.229 1.555 3.03.456.898.243.832.091.255h.158V9.01l.128-1.706.237-2.095.23-2.695.08-.76.376-.91.747-.492.584.28.48.685-.067.444-.286 1.851-.559 2.903-.364 1.942h.212l.243-.242.985-1.306 1.652-2.064.73-.82.85-.904.547-.431h1.033l.76 1.129-.34 1.166-1.064 1.347-.881 1.142-1.264 1.7-.79 1.36.073.11.188-.02 2.856-.606 1.543-.28 1.841-.315.833.388.091.395-.328.807-1.969.486-2.309.462-3.439.813-.042.03.049.061 1.549.146.662.036h1.622l3.02.225.79.522.474.638-.079.485-1.215.62-1.64-.389-3.829-.91-1.312-.329h-.182v.11l1.093 1.068 2.006 1.81 2.509 2.33.127.578-.322.455-.34-.049-2.205-1.657-.851-.747-1.926-1.62h-.128v.17l.444.649 2.345 3.521.122 1.08-.17.353-.608.213-.668-.122-1.374-1.925-1.415-2.167-1.143-1.943-.14.08-.674 7.254-.316.37-.729.28-.607-.461-.322-.747.322-1.476.389-1.924.315-1.53.286-1.9.17-.632-.012-.042-.14.018-1.434 1.967-2.18 2.945-1.726 1.845-.414.164-.717-.37.067-.662.401-.589 2.388-3.036 1.44-1.882.93-1.086-.006-.158h-.055L4.132 18.56l-1.13.146-.487-.456.061-.746.231-.243 1.908-1.312-.006.006z"/>`},
	{"perplexity", "Perplexity", "https://www.perplexity.ai/search?q=", `<path d="M19.785 0v7.272H22.5V17.62h-2.935V24l-7.037-6.194v6.145h-1.091v-6.152L4.392 24v-6.465H1.5V7.188h2.884V0l7.053 6.494V.19h1.09v6.49L19.786 0zm-7.257 9.044v7.319l5.946 5.234V14.44l-5.946-5.397zm-1.099-.08l-5.946 5.398v7.235l5.946-5.234V8.965zm8.136 7.58h1.844V8.349H13.46l6.105 5.54v2.655zm-8.982-8.28H2.59v8.195h1.8v-2.576l6.192-5.62zM5.475 2.476v4.71h5.115l-5.115-4.71zm13.219 0l-5.115 4.71h5.115v-4.71z"/>`},
	{"google", "Google AI Mode", "https://www.google.com/search?udm=50&q=", `<path d="M23 12.245c0-.905-.075-1.565-.236-2.25h-10.54v4.083h6.186c-.124 1.014-.797 2.542-2.294 3.569l-.021.136 3.332 2.53.23.022C21.779 18.417 23 15.593 23 12.245z"/><path d="M12.225 23c3.03 0 5.574-.978 7.433-2.665l-3.542-2.688c-.948.648-2.22 1.1-3.891 1.1a6.745 6.745 0 01-6.386-4.572l-.132.011-3.465 2.628-.045.124C4.043 20.531 7.835 23 12.225 23z"/><path d="M5.84 14.175A6.65 6.65 0 015.463 12c0-.758.138-1.491.361-2.175l-.006-.147-3.508-2.67-.115.054A10.831 10.831 0 001 12c0 1.772.436 3.447 1.197 4.938l3.642-2.763z"/><path d="M12.225 5.253c2.108 0 3.529.892 4.34 1.638l3.167-3.031C17.787 2.088 15.255 1 12.225 1 7.834 1 4.043 3.469 2.197 7.062l3.63 2.763a6.77 6.77 0 016.398-4.572z"/>`},
	{"grok", "Grok", "https://grok.com/?q=", `<path d="M9.27 15.29l7.978-5.897c.391-.29.95-.177 1.137.272.98 2.369.542 5.215-1.41 7.169-1.951 1.954-4.667 2.382-7.149 1.406l-2.711 1.257c3.889 2.661 8.611 2.003 11.562-.953 2.341-2.344 3.066-5.539 2.388-8.42l.006.007c-.983-4.232.242-5.924 2.75-9.383.06-.082.12-.164.179-.248l-3.301 3.305v-.01L9.267 15.292M7.623 16.723c-2.792-2.67-2.31-6.801.071-9.184 1.761-1.763 4.647-2.483 7.166-1.425l2.705-1.25a7.808 7.808 0 00-1.829-1A8.975 8.975 0 005.984 5.83c-2.533 2.536-3.33 6.436-1.962 9.764 1.022 2.487-.653 4.246-2.34 6.022-.599.63-1.199 1.259-1.682 1.925l7.62-6.815"/>`},
	{"mistral", "Mistral", "https://chat.mistral.ai/chat?q=", `<path d="M3.428 3.4h3.429v3.428h3.429v3.429h-.002 3.431V6.828h3.427V3.4h3.43v13.714H24v3.429H13.714v-3.428h-3.428v-3.429h-3.43v3.428h3.43v3.429H0v-3.429h3.428V3.4zm10.286 13.715h3.428v-3.429h-3.427v3.429z"/>`},
}

// langName 回答语言（写进提示词）。显示语言码 -> 英文语言名。
var langName = map[string]string{
	"en": "English", "es": "Spanish", "fr": "French", "ja": "Japanese", "zh-Hans": "Simplified Chinese",
}

// escapeQ 查询参数编码：空格用 %20 而不是 +（部分助手会把 + 原样显示在输入框里）。
func escapeQ(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

func (c *Ctx) askAILinks(prompt string) []AskAILink {
	ln := langName[c.Loc]
	if ln == "" {
		ln = "English"
	}
	prompt += "\n\nRespond in " + ln + ", the language of the current page."
	q := escapeQ(prompt)
	out := make([]AskAILink, 0, len(askAIProviders))
	for _, p := range askAIProviders {
		out = append(out, AskAILink{Key: p.Key, Name: p.Name, Href: p.Base + q, Icon: template.HTML(p.Icon)})
	}
	return out
}

// llmsTxtURL 提示词里给 AI 的补充上下文。
func (c *Ctx) llmsTxtURL() string { return strings.TrimRight(c.Site, "/") + "/llms.txt" }

// AskAIFooter 页脚块：页面设置了主题（SetAskAITopic）就问本页，否则问整个网站。
// 页面已有内嵌块（职业页、四象限图页）时返回 nil，不重复显示。
func (c *Ctx) AskAIFooter() *AskAIBlock {
	if c.AskAIInline != nil {
		return nil
	}
	if c.AskAITopic != nil {
		return c.AskAITopic
	}
	site := strings.TrimRight(c.Site, "/") + "/"
	prompt := "Visit " + site + " and read its publicly available content.\n\n" +
		"Explain what AI Job Risk is, what it measures, where its data comes from and how the AI exposure scores are calculated. " +
		"Cover the main sections (occupation pages, rankings, the risk map, industries, career outlook, the blog) and how someone worried about AI and their job can use it.\n\n" +
		"Base your answer on the actual website content and include links to the relevant pages. " +
		"Do not invent figures, data sources or claims that the site does not support, and make clear that the scores are estimates.\n\n" +
		"For additional context about this website, also read:\n" + c.llmsTxtURL()
	return &AskAIBlock{
		Heading: c.Tr("Ask AI about AI Job Risk"),
		Links:   c.askAILinks(prompt),
	}
}

// askAITopics 各类页面的页脚问题；%s 为页面主题（行业名、两个职业、文章标题、国家……）。
var askAITopics = map[string]string{
	"industry": "How exposed is %s to AI? Using this page, explain the exposure level, which occupations in it are most and least exposed, typical salaries, and what people working in it should watch for.",
	"compare":  "Compare %s. Using this page, explain how their AI exposure, the tasks most at risk, salaries and outlook differ, and which is the safer choice for the next five years and why.",
	"blog":     "Summarise the article \"%s\" in plain language, then explain how its findings could apply to someone's own job and which practical steps it suggests.",
	"riskmap":  "Using this page, explain how exposed jobs in %s are to AI, which occupations face the highest and lowest exposure, and how it compares with other countries.",
	"rankings": "Using this ranking (%s), explain how to read it, which jobs are most and least exposed to AI, the limits of the scores, and how to use it when choosing a career.",
	"outlook":  "Using this page (%s), explain which jobs are growing or shrinking, how AI exposure relates to that outlook, and what it means for career choices.",
	"jobloss":  "Using this page (%s), explain the estimate of how many jobs AI could replace by 2030, how it was calculated, how uncertain it is, and which occupations drive it.",
	"layoffs":  "Using this page (%s), summarise who is cutting jobs right now, how many recent layoffs are explicitly linked to AI or automation, which industries are most affected, and what it means for workers. Treat news reports and US WARN notices as separate sources and do not add them together.",
}

// SetAskAITopic 页脚的 Ask AI 改为问本页（kind 见 askAITopics）。未知 kind 忽略，保持全站通用块。
func (c *Ctx) SetAskAITopic(kind, subject string) {
	q, ok := askAITopics[kind]
	if !ok {
		return
	}
	prompt := "Visit " + c.CanonicalURL() + " and read the page.\n\n" + fmt.Sprintf(q, subject) + "\n\n" +
		"Quote the page's numbers and link to it. They are research-based estimates and reported data, not predictions: " +
		"say so, and do not invent figures that are not on the page.\n\n" +
		"For how the scores are calculated, also read:\n" +
		strings.TrimRight(c.Site, "/") + c.WithL("/methodology") + "\n" + c.llmsTxtURL()
	c.AskAITopic = &AskAIBlock{
		Heading: c.Tr("Ask AI about this page"),
		Hint:    c.Tr("Opens your AI assistant with a prompt that points it to this page's data."),
		Links:   c.askAILinks(prompt),
	}
}

// factsText 职业页关键数据段落；每类最多 3 条，控制提示词长度（部分助手会截断过长的 URL）。
func (f JobAskFacts) text(withSkills bool) string {
	var b strings.Builder
	line := func(label string, xs []string) {
		if len(xs) == 0 {
			return
		}
		if len(xs) > 3 {
			xs = xs[:3]
		}
		short := make([]string, len(xs))
		for i, x := range xs {
			if r := []rune(x); len(r) > 90 {
				x = strings.TrimSpace(string(r[:87])) + "..."
			}
			short[i] = x
		}
		b.WriteString("- " + label + ": " + strings.Join(short, "; ") + "\n")
	}
	if f.Score != "" {
		b.WriteString("- " + f.Score + "\n")
	}
	if f.Salary != "" {
		b.WriteString("- " + f.Salary + "\n")
	}
	line("Tasks AI will take over", f.Replaced)
	line("Human moat (hard for AI)", f.Moat)
	if withSkills {
		line("Skills to build", f.Skills)
	}
	if b.Len() == 0 {
		return ""
	}
	return "Key figures from the page (use them if you cannot open it):\n" + b.String() + "\n"
}

// SetAskAIForJob 职业页：在 FAQ 之后放一组以本职业为题的按钮（3 种问法），页脚通用块随之隐藏。
func (c *Ctx) SetAskAIForJob(dispName, countryName string, f JobAskFacts) {
	subject := dispName
	if countryName != "" {
		subject += " in " + countryName
	}
	head := "Visit " + c.CanonicalURL() + " and read the page.\n\n"
	tail := "\nQuote the page's numbers and link to it. These are research-based estimates, not predictions: say so, " +
		"and do not invent figures that are not on the page.\n\n" +
		"For how the scores are calculated, also read:\n" +
		strings.TrimRight(c.Site, "/") + c.WithL("/methodology") + "\n" + c.llmsTxtURL()
	facts, factsLearn := f.text(false), f.text(true)

	intents := []AskAIIntent{{
		Key: "replace", Label: c.Tr("Will AI replace this job?"),
		Links: c.askAILinks(head + facts + "Will AI replace " + subject + "? Using the figures on this page, explain the AI exposure score and what it means, " +
			"which tasks are most exposed and which are protected (the human moat), the salary and job outlook shown, " +
			"and practical steps someone in this occupation can take to stay employable.\n" + tail),
	}, {
		Key: "learn", Label: c.Tr("What should I learn?"),
		Links: c.askAILinks(head + factsLearn + "My occupation: " + subject + ". Based on the protected tasks and skills on this page, give me a realistic " +
			"6-month learning plan: what to learn first, how to practise it at work, and how to show it to an employer. " +
			"Prioritise what makes me harder to replace, not generic AI courses.\n" + tail),
	}}
	if len(f.Adjacent) > 0 {
		var adj []string
		for i, a := range f.Adjacent {
			if i == 4 {
				break
			}
			adj = append(adj, a.Name+" ("+strings.TrimRight(c.Site, "/")+a.Href+")")
		}
		intents = append(intents, AskAIIntent{
			Key: "switch", Label: c.Tr("Safer jobs nearby"),
			Links: c.askAILinks(head + facts + "My occupation: " + subject + ". I want a move that uses my experience but is less exposed to AI. " +
				"Read the related occupations on this site and compare their AI exposure, pay and outlook with mine, " +
				"then say which move looks most realistic and what it would take:\n- " + strings.Join(adj, "\n- ") + "\n" + tail),
		})
	}
	c.AskAIInline = &AskAIBlock{
		Heading: c.Tr("Ask AI about this occupation"),
		Hint:    c.Tr("Opens your AI assistant with a prompt that points it to this page's data."),
		Intents: intents,
	}
}

// SetAskAI 页面正文内的通用 Ask AI 块（如四象限图页）；页脚通用块随之隐藏。
func (c *Ctx) SetAskAI(heading, prompt string) {
	c.AskAIInline = &AskAIBlock{
		Heading: heading,
		Hint:    c.Tr("Opens your AI assistant with a prompt that points it to this page's data."),
		Links:   c.askAILinks(prompt + "\n\nFor how the scores are calculated, also read:\n" + c.llmsTxtURL()),
	}
}

// pageSubject 页面标题去掉「 | 站名」后缀，作为 Ask AI 问题里的主题。
func pageSubject(c *Ctx) string {
	s := c.Title
	if i := strings.LastIndex(s, " | "); i > 0 {
		s = s[:i]
	}
	return s
}
