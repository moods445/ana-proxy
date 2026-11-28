package main

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// renderHTML 生成自包含 HTML 报告，可直接在浏览器打开，无外部依赖。
func renderHTML(rd *ReportData, loc *time.Location) string {
	var b strings.Builder
	nowT := time.Unix(rd.GeneratedAt, 0).In(loc)
	t := rd.Totals
	esc := html.EscapeString

	b.WriteString(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="60">
<title>Xray 实时统计</title>
<style>
:root{--bg:#0f172a;--panel:#1e293b;--line:#334155;--text:#e2e8f0;--muted:#94a3b8;--accent:#38bdf8;--ok:#34d399;--warn:#fbbf24;--bad:#f87171}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--text);font:14px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif}
a{color:var(--accent);text-decoration:none}
a:hover{text-decoration:underline}
.wrap{max-width:1180px;margin:0 auto;padding:28px 20px 60px}
h1{font-size:26px;margin:0 0 6px}
h2{font-size:18px;margin:32px 0 12px;border-left:4px solid var(--accent);padding-left:10px}
.meta{color:var(--muted);font-size:13px}
.meta span{margin-right:18px;white-space:nowrap}
.cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(160px,1fr));gap:12px;margin:20px 0}
.card{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:14px 16px}
.card .k{color:var(--muted);font-size:12px}
.card .v{font-size:24px;font-weight:700;margin-top:4px}
.card .s{color:var(--muted);font-size:12px;margin-top:2px}
.rate{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:14px 16px;margin-bottom:8px}
.bar{height:10px;background:#0b1220;border-radius:999px;overflow:hidden;margin-top:10px}
.bar > i{display:block;height:100%;background:linear-gradient(90deg,#38bdf8,#34d399);border-radius:999px}
table{width:100%;border-collapse:collapse;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden}
th,td{padding:9px 12px;border-bottom:1px solid var(--line);text-align:left;font-size:13px}
th{color:var(--muted);font-weight:600;background:#172033;white-space:nowrap}
tr:last-child td{border-bottom:none}
td.num,th.num{text-align:right;font-variant-numeric:tabular-nums}
.tag{display:inline-block;padding:0 7px;border-radius:999px;font-size:11px;border:1px solid var(--line);color:var(--muted)}
.tag.proxy{color:#7dd3fc;border-color:#0ea5e9}
.tag.direct{color:#6ee7b7;border-color:#10b981}
.tag.block{color:#fca5a5;border-color:#ef4444}
.empty{color:var(--muted);padding:12px 0}
.hbar{height:8px;background:#0b1220;border-radius:999px;overflow:hidden;min-width:60px}
.hbar > i{display:block;height:100%;background:#38bdf8}
.mono{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:12px;color:var(--muted);word-break:break-all}
footer{margin-top:44px;color:var(--muted);font-size:12px;border-top:1px solid var(--line);padding-top:14px}
</style>
</head>
<body><div class="wrap">
`)
	fmt.Fprintf(&b, "<h1>Xray 访问统计报告</h1>\n<div class=\"meta\"><span>生成时间：%s</span><span>统计范围：近 %d 天</span><span>时区：%s</span></div>\n",
		esc(nowT.Format("2006-01-02 15:04:05 MST")), rd.Days, esc(loc.String()))
	fmt.Fprintf(&b, "<div class=\"meta\"><span>范围：%s ~ %s</span><span>日志：%s</span></div>\n",
		esc(dayLabel(rd.StartHour, loc)), esc(nowT.Format("2006-01-02 15:04")), esc(rd.LogDir))
	fmt.Fprintf(&b, "<div class=\"meta\"><span>统计天数：<a href=\"?d=1&l=%d\">1天</a> / <a href=\"?d=3&l=%d\">3天</a> / <a href=\"?d=7&l=%d\">7天</a> / <a href=\"?d=30&l=%d\">30天</a></span><span>接口：<a href=\"/api/report\">/api/report</a></span><span>页面每 60 秒自动刷新</span></div>\n",
		rd.Limit, rd.Limit, rd.Limit, rd.Limit)

	b.WriteString("<div class=\"cards\">\n")
	card := func(k, v, s string) {
		fmt.Fprintf(&b, "<div class=\"card\"><div class=\"k\">%s</div><div class=\"v\">%s</div><div class=\"s\">%s</div></div>\n",
			esc(k), esc(v), esc(s))
	}
	card("请求总数", fmtNum(t.Requests), "info.log 访问记录")
	card("代理 proxy", fmtNum(t.Proxy), pct(t.Proxy, t.Requests))
	card("直连 direct", fmtNum(t.Direct), pct(t.Direct, t.Requests))
	card("拦截 block", fmtNum(t.Block), pct(t.Block, t.Requests))
	card("代理使用率", fmt.Sprintf("%.1f%%", rd.ProxyRate), "proxy/(proxy+direct)")
	b.WriteString("</div>\n")

	fmt.Fprintf(&b, "<div class=\"rate\"><div class=\"meta\">代理 %s / 直连 %s（代理使用率 %.1f%%）</div><div class=\"bar\"><i style=\"width:%.1f%%\"></i></div></div>\n",
		fmtNum(t.Proxy), fmtNum(t.Direct), rd.ProxyRate, clampPct(rd.ProxyRate))

	htmlHostTable(&b, "代理访问 Top（按代理次数）", rd.TopProxy, esc)
	htmlHostTable(&b, "直连访问 Top（按直连次数）", rd.TopDirect, esc)
	htmlHostTable(&b, "域名/主机总排行 Top（按总次数）", rd.TopHosts, esc)

	b.WriteString("<h2>错误统计</h2>\n")
	if len(rd.ErrorCategories) == 0 {
		b.WriteString("<div class=\"empty\">无错误记录</div>\n")
	} else {
		b.WriteString("<table><thead><tr><th>类别</th><th class=\"num\">次数</th></tr></thead><tbody>\n")
		for _, c := range rd.ErrorCategories {
			fmt.Fprintf(&b, "<tr><td>%s</td><td class=\"num\">%s</td></tr>\n", esc(c.Category), fmtNum(c.Count))
		}
		b.WriteString("</tbody></table>\n")
		if len(rd.TopErrors) > 0 {
			b.WriteString("<table style=\"margin-top:12px\"><thead><tr><th>级别</th><th>类别</th><th>错误信息</th><th class=\"num\">次数</th></tr></thead><tbody>\n")
			for _, e := range rd.TopErrors {
				fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td class=\"mono\">%s</td><td class=\"num\">%s</td></tr>\n",
					esc(e.Level), esc(e.Category), esc(e.Message), fmtNum(e.Count))
			}
			b.WriteString("</tbody></table>\n")
		}
	}

	b.WriteString("<h2>按小时趋势</h2>\n")
	if len(rd.Hourly) == 0 {
		b.WriteString("<div class=\"empty\">暂无数据</div>\n")
	} else {
		var max int64
		for _, h := range rd.Hourly {
			if h.Total > max {
				max = h.Total
			}
		}
		b.WriteString("<table><thead><tr><th>小时</th><th class=\"num\">请求</th><th class=\"num\">代理</th><th class=\"num\">直连</th><th class=\"num\">拦截</th><th>占比</th></tr></thead><tbody>\n")
		for _, h := range rd.Hourly {
			w := 0.0
			if max > 0 {
				w = float64(h.Total) / float64(max) * 100
			}
			fmt.Fprintf(&b, "<tr><td>%s</td><td class=\"num\">%s</td><td class=\"num\">%s</td><td class=\"num\">%s</td><td class=\"num\">%s</td><td><div class=\"hbar\"><i style=\"width:%.1f%%\"></i></div></td></tr>\n",
				esc(hourLabel(h.Hour, loc)), fmtNum(h.Total), fmtNum(h.Proxy), fmtNum(h.Direct),
				fmtNum(h.Block), w)
		}
		b.WriteString("</tbody></table>\n")
	}

	fmt.Fprintf(&b, "<footer>数据库：%s（%.1f MiB）<br>由 ana-proxy 生成</footer>\n</div></body></html>\n",
		esc(rd.DBPath), float64(rd.DBSize)/1024/1024)
	return b.String()
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func htmlHostTable(b *strings.Builder, title string, hosts []HostStat, esc func(string) string) {
	fmt.Fprintf(b, "<h2>%s</h2>\n", esc(title))
	if len(hosts) == 0 {
		b.WriteString("<div class=\"empty\">暂无数据</div>\n")
		return
	}
	b.WriteString("<table><thead><tr><th>#</th><th>域名/主机</th><th>类型</th><th class=\"num\">合计</th><th class=\"num\">代理</th><th class=\"num\">直连</th><th class=\"num\">拦截</th><th class=\"num\">代理率</th></tr></thead><tbody>\n")
	for i, h := range hosts {
		kindTag := "tag"
		if h.Kind == "ip" {
			kindTag = "tag direct"
		}
		fmt.Fprintf(b, "<tr><td>%d</td><td>%s</td><td><span class=\"%s\">%s</span></td><td class=\"num\">%s</td><td class=\"num\">%s</td><td class=\"num\">%s</td><td class=\"num\">%s</td><td class=\"num\">%s</td></tr>\n",
			i+1, esc(h.Host), kindTag, esc(h.Kind), fmtNum(h.Total), fmtNum(h.Proxy),
			fmtNum(h.Direct), fmtNum(h.Block), hostRate(h))
	}
	b.WriteString("</tbody></table>\n")
}
