package data

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// —— Layoff radar（裁员雷达）——
// 由 scripts/layoffs_fetch.py（GitHub Actions 每天跑）写入：
//   data/layoffs/YYYY-MM.json  [event, …]
//   data/layoffs/index.json    {"updated", "total", "months", "sources"}
// 线上与博客同一个 git 稀疏镜像（ops/blog-pull.sh 同步），经 /internal/reload-blog 热重载。
// best-effort：目录缺失则雷达页显示「暂无数据」，不影响主站。

// LayoffSource 一条新闻来源（标题 + 媒体 + 链接；不存正文）。
type LayoffSource struct {
	Title string `json:"title"`
	Pub   string `json:"pub"`
	URL   string `json:"url"`
}

// LayoffEvent 一起裁员事件。Src=warn（美国 WARN 官方通知）| news（新闻报道）。
type LayoffEvent struct {
	ID      string         `json:"id"`
	Src     string         `json:"src"`
	Company string         `json:"company"`
	Date    string         `json:"date"` // WARN：通知日；新闻：最早报道日
	Eff     string         `json:"eff"`  // WARN：生效日
	Count   int            `json:"count"`
	Pct     float64        `json:"pct"`
	Country string         `json:"country"`
	Region  string         `json:"region"` // WARN：州
	City    string         `json:"city"`
	Sites   int            `json:"sites"`
	Closure bool           `json:"closure"`
	Sector  string         `json:"sector"`
	AI      bool           `json:"ai"`
	Sources []LayoffSource `json:"sources"`
}

// LayoffSourceStatus 各数据源最近一次成功抓取（运维展示用）。
type LayoffSourceStatus struct {
	LastOK string `json:"last_ok"`
	Error  string `json:"error"`
}

type layoffStore struct {
	events  []*LayoffEvent // newest-first
	updated string         // index.json updated（UTC ISO）
	sources map[string]LayoffSourceStatus
}

var (
	layoffCur atomic.Pointer[layoffStore]
	layoffMu  sync.Mutex
	monthFile = regexp.MustCompile(`^\d{4}-\d{2}\.json$`)
	// layoffNow 当前时间；测试替换。
	layoffNow = time.Now
)

// LayoffsDir 数据目录：AIJOBRISK_LAYOFFS_DIR；否则若博客指向镜像（AIJOBRISK_BLOG_DIR），
// 用镜像里的同级目录 data/layoffs——服务器无需新增配置；都没有则 data/layoffs。
func LayoffsDir() string {
	if d := os.Getenv("AIJOBRISK_LAYOFFS_DIR"); d != "" {
		return d
	}
	if b := os.Getenv("AIJOBRISK_BLOG_DIR"); b != "" {
		sib := filepath.Join(filepath.Dir(filepath.Clean(b)), "layoffs")
		if st, err := os.Stat(sib); err == nil && st.IsDir() {
			return sib
		}
	}
	return filepath.Join(dataDir, "layoffs")
}

func readLayoffStore() (*layoffStore, error) {
	dir := LayoffsDir()
	var idx struct {
		Updated string                        `json:"updated"`
		Sources map[string]LayoffSourceStatus `json:"sources"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &idx); err != nil {
		return nil, fmt.Errorf("parse %s: %w", filepath.Join(dir, "index.json"), err)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	s := &layoffStore{updated: idx.Updated, sources: idx.Sources}
	for _, e := range ents {
		if !monthFile.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var evs []*LayoffEvent
		if err := json.Unmarshal(b, &evs); err != nil {
			return nil, fmt.Errorf("parse %s: %w", e.Name(), err)
		}
		for _, ev := range evs {
			if ev != nil && ev.ID != "" && len(ev.Date) == 10 {
				s.events = append(s.events, ev)
			}
		}
	}
	sort.SliceStable(s.events, func(i, j int) bool {
		if s.events[i].Date != s.events[j].Date {
			return s.events[i].Date > s.events[j].Date
		}
		return s.events[i].Count > s.events[j].Count
	})
	return s, nil
}

// loadLayoffs 启动时 best-effort 载入。
func loadLayoffs() {
	s, err := readLayoffStore()
	if err != nil {
		s = &layoffStore{}
	}
	layoffCur.Store(s)
}

// LayoffStats 重载结果摘要。
type LayoffStats struct {
	Total   int    `json:"total"`
	Latest  string `json:"latest"`
	Updated string `json:"updated"`
}

// ReloadLayoffs 重读并原子替换；失败保留旧数据。
func ReloadLayoffs() (LayoffStats, error) {
	layoffMu.Lock()
	defer layoffMu.Unlock()
	s, err := readLayoffStore()
	if err != nil {
		return LayoffStatsNow(), fmt.Errorf("reload layoffs: %w (kept previous %d events)", err, len(Layoffs()))
	}
	layoffCur.Store(s)
	return LayoffStatsNow(), nil
}

// LayoffStatsNow 当前快照统计。
func LayoffStatsNow() LayoffStats {
	s := layoffCur.Load()
	if s == nil {
		return LayoffStats{}
	}
	st := LayoffStats{Total: len(s.events), Updated: s.updated}
	if len(s.events) > 0 {
		st.Latest = s.events[0].Date
	}
	return st
}

// Layoffs 全部事件（newest-first）。调用方不得修改。
func Layoffs() []*LayoffEvent {
	if s := layoffCur.Load(); s != nil {
		return s.events
	}
	return nil
}

// LayoffsUpdated 最近一次数据变化时间（UTC ISO，可能为空）。
func LayoffsUpdated() string {
	if s := layoffCur.Load(); s != nil {
		return s.updated
	}
	return ""
}

// LayoffsToday 统计窗口用的 UTC 日期。
func LayoffsToday() time.Time {
	t := layoffNow().UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// LayoffsSince 日期 >= since（YYYY-MM-DD）的事件。
func LayoffsSince(since string) []*LayoffEvent {
	all := Layoffs()
	i := sort.Search(len(all), func(i int) bool { return all[i].Date < since })
	return all[:i]
}

// LayoffsForSector 某行业近 days 天的事件（行业页嵌入用，P1）。
func LayoffsForSector(id string, days int) []*LayoffEvent {
	since := LayoffsToday().AddDate(0, 0, -days).Format("2006-01-02")
	var out []*LayoffEvent
	for _, e := range LayoffsSince(since) {
		if e.Sector == id {
			out = append(out, e)
		}
	}
	return out
}

// 站点国家表之外、新闻里常见的国家名（CountryName 不认识时兜底）。
var layoffCountryNames = map[string]string{
	"DE": "Germany", "FR": "France", "IN": "India", "CH": "Switzerland", "SE": "Sweden",
	"CN": "China", "SG": "Singapore", "IL": "Israel", "BR": "Brazil", "MX": "Mexico",
	"ZA": "South Africa", "BE": "Belgium", "AT": "Austria", "DK": "Denmark", "NO": "Norway",
	"FI": "Finland", "PL": "Poland", "PH": "Philippines", "HK": "Hong Kong", "TW": "Taiwan",
	"AE": "United Arab Emirates", "MY": "Malaysia", "ID": "Indonesia", "PT": "Portugal",
	"GB": "United Kingdom", "US": "United States", "AU": "Australia", "CA": "Canada",
	"NZ": "New Zealand", "IE": "Ireland", "JP": "Japan", "KR": "South Korea", "NL": "Netherlands",
	"ES": "Spain", "IT": "Italy",
}

// LayoffCountryName 国家名（英文）。站点国家用 UK 代码，新闻用 ISO 的 GB，两者都认。
func LayoffCountryName(cc string) string {
	if cc == "GB" {
		cc = "UK"
	}
	if n := CountryName(cc, "en"); n != "" && n != cc {
		return n
	}
	if cc == "UK" {
		return "United Kingdom"
	}
	if n, ok := layoffCountryNames[cc]; ok {
		return n
	}
	return cc
}
