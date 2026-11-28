package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ReportData 报告数据，可直接序列化为 JSON。
type ReportData struct {
	GeneratedAt     int64         `json:"generated_at"`
	Days            int           `json:"days"`
	Limit           int           `json:"limit"`
	StartHour       int64         `json:"start_hour"`
	LogDir          string        `json:"log_dir"`
	DBPath          string        `json:"db_path"`
	DBSize          int64         `json:"db_size"`
	LogFiles        []LogFileSize `json:"log_files"`
	Totals          Counts        `json:"totals"`
	ProxyRate       float64       `json:"proxy_rate"`
	TopHosts        []HostStat    `json:"top_hosts"`
	TopProxy        []HostStat    `json:"top_proxy"`
	TopDirect       []HostStat    `json:"top_direct"`
	TopBlock        []HostStat    `json:"top_block"`
	ErrorCategories []CatStat     `json:"error_categories"`
	TopErrors       []ErrStat     `json:"top_errors"`
	Hourly          []HourStat    `json:"hourly"`
	LastRun         *RunRecord    `json:"last_run,omitempty"`
	Retention       int           `json:"retention"`
	AutoPrune       bool          `json:"auto_prune"`
}

// LogFileSize 日志文件当前大小。
type LogFileSize struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func truncHour(t time.Time) int64 { return t.Unix() - t.Unix()%3600 }

func buildReport(s *Store, logDir string, days, limit int, now time.Time) (*ReportData, error) {
	if days <= 0 {
		days = 3
	}
	if limit <= 0 {
		limit = 20
	}
	startHour := truncHour(now.Add(-time.Duration(days) * 24 * time.Hour))
	rd := &ReportData{
		GeneratedAt: now.Unix(),
		Days:        days,
		Limit:       limit,
		StartHour:   startHour,
		LogDir:      logDir,
		DBPath:      s.path,
		DBSize:      s.SizeBytes(),
	}
	for _, name := range []string{infoLogName, errorLogName} {
		var size int64
		if fi, err := os.Stat(filepath.Join(logDir, name)); err == nil {
			size = fi.Size()
		}
		rd.LogFiles = append(rd.LogFiles, LogFileSize{Name: name, Size: size})
	}
	var err error
	if rd.Totals, err = s.Summary(startHour); err != nil {
		return nil, err
	}
	if rd.TopHosts, err = s.TopHosts(startHour, "total", limit); err != nil {
		return nil, err
	}
	// 直连/代理列表展示全部域名，页面默认折叠前 10 条。
	if rd.TopProxy, err = s.TopHosts(startHour, "proxy", 0); err != nil {
		return nil, err
	}
	rd.TopProxy = filterHosts(rd.TopProxy, func(h HostStat) bool { return h.Proxy > 0 })
	if rd.TopDirect, err = s.TopHosts(startHour, "direct", 0); err != nil {
		return nil, err
	}
	rd.TopDirect = filterHosts(rd.TopDirect, func(h HostStat) bool { return h.Direct > 0 })
	if clients, err := s.HostClients(startHour, "proxy"); err != nil {
		return nil, err
	} else {
		attachClients(rd.TopProxy, clients)
	}
	if clients, err := s.HostClients(startHour, "direct"); err != nil {
		return nil, err
	} else {
		attachClients(rd.TopDirect, clients)
	}
	if rd.TopBlock, err = s.TopHosts(startHour, "block", 0); err != nil {
		return nil, err
	}
	rd.TopBlock = filterHosts(rd.TopBlock, func(h HostStat) bool { return h.Block > 0 })
	if clients, err := s.HostClients(startHour, "block"); err != nil {
		return nil, err
	} else {
		attachClients(rd.TopBlock, clients)
	}
	if rd.ErrorCategories, err = s.ErrorCategories(startHour); err != nil {
		return nil, err
	}
	if rd.TopErrors, err = s.TopErrors(startHour, limit); err != nil {
		return nil, err
	}
	if rd.Hourly, err = s.Hourly(startHour); err != nil {
		return nil, err
	}
	if runs, err := s.LastRuns(1); err == nil && len(runs) > 0 {
		rd.LastRun = &runs[0]
	}
	base := rd.Totals.Proxy + rd.Totals.Direct
	if base > 0 {
		rd.ProxyRate = float64(rd.Totals.Proxy) / float64(base) * 100
	}
	return rd, nil
}

func filterHosts(in []HostStat, keep func(HostStat) bool) []HostStat {
	out := in[:0]
	for _, h := range in {
		if keep(h) {
			out = append(out, h)
		}
	}
	return out
}

func attachClients(hosts []HostStat, byHost map[string][]ClientCount) {
	for i := range hosts {
		hosts[i].Clients = byHost[hosts[i].Host]
	}
}

// clientLabel 把主机对应的发起 IP 列表压缩为表格展示文本。
func clientLabel(clients []ClientCount) string {
	if len(clients) == 0 {
		return "-"
	}
	const maxShow = 3
	parts := make([]string, 0, maxShow)
	for i, c := range clients {
		if i >= maxShow {
			break
		}
		parts = append(parts, c.Client)
	}
	s := strings.Join(parts, "、")
	if len(clients) > maxShow {
		s += fmt.Sprintf(" 等 %d 个", len(clients))
	}
	return s
}

// humanBytes 把字节数格式化为人类可读大小（1024 进制）。
func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	v := float64(n)
	for _, u := range units {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%.1f PiB", v/1024)
}

// logSizeText 汇总日志文件大小，如 "info.log 26.8 MiB · error.log 54.4 KiB · 合计 26.9 MiB"。
func logSizeText(files []LogFileSize) string {
	if len(files) == 0 {
		return "无日志文件"
	}
	var total int64
	parts := make([]string, 0, len(files)+1)
	for _, f := range files {
		total += f.Size
		parts = append(parts, f.Name+" "+humanBytes(f.Size))
	}
	if len(files) > 1 {
		parts = append(parts, "合计 "+humanBytes(total))
	}
	return strings.Join(parts, " · ")
}

func fmtNum(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func pct(part, total int64) string {
	if total <= 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", float64(part)/float64(total)*100)
}

func hostRate(h HostStat) string {
	base := h.Proxy + h.Direct
	if base == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", float64(h.Proxy)/float64(base)*100)
}

func mdEscape(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

func hourLabel(h int64, loc *time.Location) string {
	return time.Unix(h, 0).In(loc).Format("2006-01-02 15:00")
}

func dayLabel(t int64, loc *time.Location) string {
	return time.Unix(t, 0).In(loc).Format("2006-01-02 15:04")
}

func renderMarkdown(rd *ReportData, loc *time.Location) string {
	var b strings.Builder
	nowT := time.Unix(rd.GeneratedAt, 0).In(loc)
	fmt.Fprintf(&b, "# Xray 访问统计报告\n\n")
	fmt.Fprintf(&b, "- 生成时间：%s\n", nowT.Format("2006-01-02 15:04:05 MST"))
	fmt.Fprintf(&b, "- 统计范围：近 %d 天（%s ~ %s）\n", rd.Days,
		dayLabel(rd.StartHour, loc), nowT.Format("2006-01-02 15:04"))
	fmt.Fprintf(&b, "- 时区：%s（显示时区）\n", loc.String())
	fmt.Fprintf(&b, "- 日志目录：`%s`\n", rd.LogDir)
	fmt.Fprintf(&b, "- 数据库：`%s`（%.1f MiB）\n\n", rd.DBPath, float64(rd.DBSize)/1024/1024)

	t := rd.Totals
	fmt.Fprintf(&b, "## 总览\n\n")
	fmt.Fprintf(&b, "| 指标 | 次数 | 占比 |\n|---|---:|---:|\n")
	fmt.Fprintf(&b, "| 请求总数 | %s | 100%% |\n", fmtNum(t.Requests))
	fmt.Fprintf(&b, "| 代理 proxy | %s | %s |\n", fmtNum(t.Proxy), pct(t.Proxy, t.Requests))
	fmt.Fprintf(&b, "| 直连 direct | %s | %s |\n", fmtNum(t.Direct), pct(t.Direct, t.Requests))
	fmt.Fprintf(&b, "| 拦截 block | %s | %s |\n", fmtNum(t.Block), pct(t.Block, t.Requests))
	if t.Other > 0 {
		fmt.Fprintf(&b, "| 其他 | %s | %s |\n", fmtNum(t.Other), pct(t.Other, t.Requests))
	}
	fmt.Fprintf(&b, "| **代理使用率** | **%s / %s** | **%.1f%%** |\n\n",
		fmtNum(t.Proxy), fmtNum(t.Proxy+t.Direct), rd.ProxyRate)

	writeHostTable(&b, "代理访问 Top（按代理次数）", rd.TopProxy, loc)
	writeHostTable(&b, "直连访问 Top（按直连次数）", rd.TopDirect, loc)
	writeHostTable(&b, "禁止访问 Top（按拦截次数）", rd.TopBlock, loc)
	writeHostTable(&b, "域名/主机总排行 Top（按总次数）", rd.TopHosts, loc)

	fmt.Fprintf(&b, "## 错误统计\n\n")
	if len(rd.ErrorCategories) == 0 {
		fmt.Fprintf(&b, "无错误记录。\n\n")
	} else {
		fmt.Fprintf(&b, "| 类别 | 次数 |\n|---|---:|\n")
		for _, c := range rd.ErrorCategories {
			fmt.Fprintf(&b, "| %s | %s |\n", c.Category, fmtNum(c.Count))
		}
		fmt.Fprintf(&b, "\n")
		if len(rd.TopErrors) > 0 {
			fmt.Fprintf(&b, "| 级别 | 类别 | 错误信息 | 次数 |\n|---|---|---|---:|\n")
			for _, e := range rd.TopErrors {
				fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", e.Level, e.Category, mdEscape(e.Message), fmtNum(e.Count))
			}
			fmt.Fprintf(&b, "\n")
		}
	}

	fmt.Fprintf(&b, "## 按小时趋势\n\n")
	if len(rd.Hourly) == 0 {
		fmt.Fprintf(&b, "暂无数据。\n")
	} else {
		fmt.Fprintf(&b, "| 小时 | 请求 | 代理 | 直连 | 拦截 |\n|---|---:|---:|---:|---:|\n")
		for _, h := range rd.Hourly {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", hourLabel(h.Hour, loc),
				fmtNum(h.Total), fmtNum(h.Proxy), fmtNum(h.Direct), fmtNum(h.Block))
		}
		fmt.Fprintf(&b, "\n")
	}
	return b.String()
}

func writeHostTable(b *strings.Builder, title string, hosts []HostStat, loc *time.Location) {
	fmt.Fprintf(b, "## %s\n\n", title)
	if len(hosts) == 0 {
		fmt.Fprintf(b, "暂无数据。\n\n")
		return
	}
	fmt.Fprintf(b, "| # | 域名/主机 | 类型 | 发起 IP | 合计 | 代理 | 直连 | 拦截 | 代理率 |\n")
	fmt.Fprintf(b, "|---:|---|---|---|---:|---:|---:|---:|---:|\n")
	for i, h := range hosts {
		fmt.Fprintf(b, "| %d | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			i+1, mdEscape(h.Host), h.Kind, mdEscape(clientLabel(h.Clients)), fmtNum(h.Total), fmtNum(h.Proxy),
			fmtNum(h.Direct), fmtNum(h.Block), hostRate(h))
	}
	fmt.Fprintf(b, "\n")
}

func reportJSON(rd *ReportData) ([]byte, error) {
	return json.MarshalIndent(rd, "", "  ")
}

// printHosts 以纯文本表格输出主机统计。
func printHosts(hosts []HostStat) {
	if len(hosts) == 0 {
		fmt.Println("暂无数据")
		return
	}
	fmt.Printf("%4s  %-46s %-8s %10s %10s %10s %10s %8s\n", "#", "域名/主机", "类型", "合计", "代理", "直连", "拦截", "代理率")
	for i, h := range hosts {
		name := h.Host
		if len(name) > 46 {
			name = name[:45] + "…"
		}
		fmt.Printf("%4d  %-46s %-8s %10s %10s %10s %10s %8s\n",
			i+1, name, h.Kind, fmtNum(h.Total), fmtNum(h.Proxy), fmtNum(h.Direct), fmtNum(h.Block), hostRate(h))
	}
}

func printErrors(cats []CatStat, errs []ErrStat) {
	if len(cats) == 0 {
		fmt.Println("暂无错误记录")
		return
	}
	fmt.Println("按类别：")
	fmt.Printf("%-18s %12s\n", "类别", "次数")
	for _, c := range cats {
		fmt.Printf("%-18s %12s\n", c.Category, fmtNum(c.Count))
	}
	fmt.Println()
	fmt.Println("Top 错误信息：")
	fmt.Printf("%-8s %-15s %10s  %s\n", "级别", "类别", "次数", "信息")
	for _, e := range errs {
		fmt.Printf("%-8s %-15s %10s  %s\n", e.Level, e.Category, fmtNum(e.Count), e.Message)
	}
}
