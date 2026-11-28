package main

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// collapseLimit 直连/代理列表默认展示的行数，其余行折叠。
const collapseLimit = 10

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
html{scroll-behavior:smooth}
body{margin:0;background:var(--bg);color:var(--text);font:14px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif}
a{color:var(--accent);text-decoration:none}
a:hover{text-decoration:underline}
.wrap{max-width:1180px;margin:0 auto;padding:28px 20px 60px}
h1{font-size:26px;margin:0 0 6px}
h2{font-size:18px;margin:32px 0 12px;border-left:4px solid var(--accent);padding-left:10px}
section{scroll-margin-top:16px}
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
.tbl-head{display:flex;align-items:center;justify-content:space-between;gap:12px;margin:32px 0 12px}
.tbl-head h2{margin:0}
.toggle{font:inherit;cursor:pointer;border:1px solid var(--line);background:#172033;color:var(--text);border-radius:8px;padding:4px 12px;font-size:12px;white-space:nowrap}
.toggle:hover{border-color:var(--accent);color:var(--accent)}
table{width:100%;border-collapse:collapse;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden}
th,td{padding:9px 12px;border-bottom:1px solid var(--line);text-align:left;font-size:13px}
th{color:var(--muted);font-weight:600;background:#172033;white-space:nowrap}
tr:last-child td{border-bottom:none}
td.num,th.num{text-align:right;font-variant-numeric:tabular-nums}
td.ops,th.ops{text-align:right;white-space:nowrap}
.collapsed tr.extra{display:none}
.tag{display:inline-block;padding:0 7px;border-radius:999px;font-size:11px;border:1px solid var(--line);color:var(--muted)}
.tag.proxy{color:#7dd3fc;border-color:#0ea5e9}
.tag.direct{color:#6ee7b7;border-color:#10b981}
.tag.block{color:#fca5a5;border-color:#ef4444}
.act{font:inherit;cursor:pointer;border:1px solid var(--line);background:#172033;border-radius:8px;padding:2px 10px;font-size:12px}
.act+.act{margin-left:6px}
.act.direct{color:#6ee7b7;border-color:#10b981}
.act.proxy{color:#7dd3fc;border-color:#0ea5e9}
.act.block{color:#fca5a5;border-color:#ef4444}
.act:hover{filter:brightness(1.15)}
.act:disabled{opacity:.5;cursor:not-allowed}
.empty{color:var(--muted);padding:12px 0}
.hbar{height:8px;background:#0b1220;border-radius:999px;overflow:hidden;min-width:60px}
.hbar > i{display:block;height:100%;background:#38bdf8}
.mono{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:12px;color:var(--muted);word-break:break-all}
footer{margin-top:44px;color:var(--muted);font-size:12px;border-top:1px solid var(--line);padding-top:14px}
.toc{position:fixed;right:14px;top:96px;width:132px;background:rgba(30,41,59,.92);backdrop-filter:blur(6px);border:1px solid var(--line);border-radius:12px;padding:10px 12px;z-index:50}
.toc .toc-t{display:block;background:none;border:0;padding:0;margin:0 0 6px;color:var(--muted);font:inherit;font-size:12px;cursor:pointer}
.toc a{display:block;padding:3px 0;font-size:13px;color:var(--muted)}
.toc a:hover{color:var(--accent)}
.toast{position:fixed;left:50%;bottom:28px;transform:translate(-50%,20px);opacity:0;pointer-events:none;background:#172033;border:1px solid var(--line);border-radius:10px;padding:10px 16px;font-size:13px;transition:.2s;z-index:100;max-width:80vw}
.toast.show{opacity:1;transform:translate(-50%,0)}
.toast.ok{border-color:#10b981;color:#6ee7b7}
.toast.err{border-color:#ef4444;color:#fca5a5}
.prune{background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden}
.prune-row{display:flex;align-items:center;justify-content:space-between;gap:16px;padding:14px 16px}
.prune-row+.prune-row{border-top:1px solid var(--line)}
.prune-t{font-weight:600}
.prune-s{color:var(--muted);font-size:12px;margin-top:2px}
.prune-size{color:var(--muted);font-size:12px;margin:-4px 0 10px}
.act.danger{color:#fca5a5;border-color:#ef4444}
.switch{position:relative;display:inline-block;width:44px;height:24px;flex:none}
.switch input{opacity:0;width:0;height:0}
.switch .slider{position:absolute;inset:0;background:#0b1220;border:1px solid var(--line);border-radius:999px;transition:.2s;cursor:pointer}
.switch .slider:before{content:"";position:absolute;width:16px;height:16px;left:3px;top:3px;background:var(--muted);border-radius:50%;transition:.2s}
.switch input:checked+.slider{border-color:#10b981;background:rgba(16,185,129,.22)}
.switch input:checked+.slider:before{transform:translateX(20px);background:#34d399}
.switch input:disabled+.slider{opacity:.6;cursor:wait}
@media (max-width:1460px){
.toc{top:auto;bottom:20px;width:auto;padding:8px 12px}
.toc .toc-t{margin:0}
.toc a{display:none}
.toc.open a{display:block}
.toc.open .toc-t{margin-bottom:6px}
}
</style>
</head>
<body>
<nav class="toc" id="toc" aria-label="页面目录">
<button type="button" class="toc-t" id="toc-toggle" aria-expanded="false">目录</button>
<a href="#overview">总览</a>
<a href="#prune">日志清理</a>
<a href="#proxy">代理访问</a>
<a href="#direct">直连访问</a>
<a href="#blocked">禁止访问</a>
<a href="#hosts">总排行</a>
<a href="#errors">错误统计</a>
<a href="#hourly">按小时趋势</a>
</nav>
<div id="toast" class="toast" role="status"></div>
<div class="wrap">
`)
	fmt.Fprintf(&b, "<h1>Xray 访问统计报告</h1>\n<div class=\"meta\"><span>生成时间：%s</span><span>统计范围：近 %d 天</span><span>时区：%s</span></div>\n",
		esc(nowT.Format("2006-01-02 15:04:05 MST")), rd.Days, esc(loc.String()))
	fmt.Fprintf(&b, "<div class=\"meta\"><span>范围：%s ~ %s</span><span>日志：%s</span></div>\n",
		esc(dayLabel(rd.StartHour, loc)), esc(nowT.Format("2006-01-02 15:04")), esc(rd.LogDir))
	fmt.Fprintf(&b, "<div class=\"meta\"><span>统计天数：<a href=\"?d=1&l=%d\">1天</a> / <a href=\"?d=3&l=%d\">3天</a> / <a href=\"?d=7&l=%d\">7天</a> / <a href=\"?d=30&l=%d\">30天</a></span><span>接口：<a href=\"/api/report\">/api/report</a></span><span>页面每 60 秒自动刷新</span></div>\n",
		rd.Limit, rd.Limit, rd.Limit, rd.Limit)

	b.WriteString("<div class=\"cards\" id=\"overview\">\n")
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

	retention := rd.Retention
	if retention <= 0 {
		retention = defaultRetention
	}
	checked := ""
	autoLabel := "已关闭"
	if rd.AutoPrune {
		checked = " checked"
		autoLabel = "已开启"
	}
	fmt.Fprintf(&b, `<section id="prune">
<h2>日志清理</h2>
<div class="prune-size">当前日志大小：%s</div>
<div class="prune">
<div class="prune-row">
<div class="prune-info"><div class="prune-t">删除三天以前的日志</div><div class="prune-s">先完成增量统计，再删除超过 %d 天的完整日志行，数据库统计不受影响</div></div>
<button type="button" class="act danger" id="prune-btn">立即删除</button>
</div>
<div class="prune-row">
<div class="prune-info"><div class="prune-t">自动清理三天以前的日志</div><div class="prune-s">当前%s，每次自动统计后执行，设置会保存到配置文件</div></div>
<label class="switch"><input type="checkbox" id="autoprune-toggle"%s><span class="slider"></span></label>
</div>
</div>
</section>
`, esc(logSizeText(rd.LogFiles)), retention, autoLabel, checked)

	htmlHostTable(&b, "proxy", "代理访问（按代理次数）", rd.TopProxy, true, true, esc)
	htmlHostTable(&b, "direct", "直连访问（按直连次数）", rd.TopDirect, true, true, esc)
	htmlHostTable(&b, "blocked", "禁止访问（按拦截次数）", rd.TopBlock, true, true, esc)
	htmlHostTable(&b, "hosts", "域名/主机总排行 Top（按总次数）", rd.TopHosts, false, false, esc)

	b.WriteString("<section id=\"errors\">\n")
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
	b.WriteString("</section>\n")

	b.WriteString("<section id=\"hourly\">\n")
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
	b.WriteString("</section>\n")

	fmt.Fprintf(&b, "<footer>数据库：%s（%.1f MiB）<br>点击列表中「直连」「代理」可将域名/IP 一键写入 Xray 路由规则；由 ana-proxy 生成</footer>\n</div>\n", esc(rd.DBPath), float64(rd.DBSize)/1024/1024)
	b.WriteString(`<script>
(function () {
  var toc = document.getElementById('toc');
  var tocBtn = document.getElementById('toc-toggle');
  if (toc && tocBtn) {
    tocBtn.addEventListener('click', function () {
      var open = toc.classList.toggle('open');
      tocBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
    });
    Array.prototype.forEach.call(toc.querySelectorAll('a'), function (a) {
      a.addEventListener('click', function () {
        toc.classList.remove('open');
        tocBtn.setAttribute('aria-expanded', 'false');
      });
    });
  }

  var KEY = 'ana-proxy-expand';
  function readState() {
    try { return JSON.parse(sessionStorage.getItem(KEY) || '{}'); } catch (e) { return {}; }
  }
  function writeState(s) {
    try { sessionStorage.setItem(KEY, JSON.stringify(s)); } catch (e) {}
  }
  function toggleButton(tbl) {
    return document.querySelector('.toggle[data-table="' + tbl.id + '"]');
  }
  function applyTable(tbl, open) {
    tbl.classList.toggle('collapsed', !open);
    var btn = toggleButton(tbl);
    if (btn) btn.textContent = open ? '收起' : '展开全部（' + btn.dataset.total + '）';
  }
  var state = readState();
  Array.prototype.forEach.call(document.querySelectorAll('table.collapsible'), function (tbl) {
    applyTable(tbl, !!state[tbl.id]);
    var btn = toggleButton(tbl);
    if (!btn) return;
    btn.addEventListener('click', function () {
      var open = tbl.classList.contains('collapsed');
      applyTable(tbl, open);
      state[tbl.id] = open;
      writeState(state);
    });
  });

  var toastEl = document.getElementById('toast');
  function toast(msg, ok) {
    toastEl.textContent = msg;
    toastEl.className = 'toast show ' + (ok ? 'ok' : 'err');
    clearTimeout(toastEl._timer);
    toastEl._timer = setTimeout(function () { toastEl.className = 'toast'; }, 3600);
  }
  document.addEventListener('click', function (e) {
    var btn = e.target.closest ? e.target.closest('button.act') : null;
    if (!btn || !btn.dataset.host) return;
    if (btn.dataset.tag === 'block' && !confirm('确定禁止 ' + btn.dataset.host + ' 连接吗？')) return;
    btn.disabled = true;
    fetch('/api/route', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ target: btn.dataset.host, tag: btn.dataset.tag })
    }).then(function (r) {
      return r.json().catch(function () { return { ok: false, error: 'HTTP ' + r.status }; });
    }).then(function (d) {
      var msg = d.message || d.error || '操作完成';
      if (d.warning) msg += '（' + d.warning + '）';
      toast(msg, !!d.ok);
    }).catch(function (err) {
      toast('请求失败: ' + err, false);
    }).then(function () { btn.disabled = false; });
  });

  var pruneBtn = document.getElementById('prune-btn');
  if (pruneBtn) {
    pruneBtn.addEventListener('click', function () {
      if (!confirm('确定删除三天以前的日志吗？旧日志已统计入库，删除后不可恢复。')) return;
      pruneBtn.disabled = true;
      fetch('/api/prune', { method: 'POST' }).then(function (r) {
        return r.json().catch(function () { return { ok: false, error: 'HTTP ' + r.status }; });
      }).then(function (d) {
        toast(d.message || d.error || '操作完成', !!d.ok);
        if (d.ok) setTimeout(function () { location.reload(); }, 1500);
      }).catch(function (err) {
        toast('请求失败: ' + err, false);
      }).then(function () { pruneBtn.disabled = false; });
    });
  }

  var autoToggle = document.getElementById('autoprune-toggle');
  if (autoToggle) {
    autoToggle.addEventListener('change', function () {
      var enabled = autoToggle.checked;
      autoToggle.disabled = true;
      fetch('/api/autoprune', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ enabled: enabled })
      }).then(function (r) {
        return r.json().catch(function () { return { ok: false, error: 'HTTP ' + r.status }; });
      }).then(function (d) {
        toast(d.message || d.error || '操作完成', !!d.ok);
        if (!d.ok) autoToggle.checked = !enabled;
      }).catch(function (err) {
        toast('请求失败: ' + err, false);
        autoToggle.checked = !enabled;
      }).then(function () { autoToggle.disabled = false; });
    });
  }
})();
</script>
</body></html>
`)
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

func htmlHostTable(b *strings.Builder, id, title string, hosts []HostStat, collapsible, showClients bool, esc func(string) string) {
	fmt.Fprintf(b, "<section id=\"%s\">\n", esc(id))
	b.WriteString("<div class=\"tbl-head\">")
	fmt.Fprintf(b, "<h2>%s</h2>", esc(title))
	if collapsible && len(hosts) > collapseLimit {
		fmt.Fprintf(b, "<button type=\"button\" class=\"toggle\" data-table=\"%s-tbl\" data-total=\"%d\">展开全部（%d）</button>",
			esc(id), len(hosts), len(hosts))
	}
	b.WriteString("</div>\n")
	if len(hosts) == 0 {
		b.WriteString("<div class=\"empty\">暂无数据</div>\n</section>\n")
		return
	}
	cls := ""
	if collapsible {
		cls = " class=\"collapsible collapsed\""
	}
	clientHead := ""
	if showClients {
		clientHead = "<th>发起 IP</th>"
	}
	fmt.Fprintf(b, "<table id=\"%s-tbl\"%s>\n<thead><tr><th>#</th><th>域名/主机</th><th>类型</th>%s<th class=\"num\">合计</th><th class=\"num\">代理</th><th class=\"num\">直连</th><th class=\"num\">拦截</th><th class=\"num\">代理率</th><th class=\"ops\">操作</th></tr></thead><tbody>\n", esc(id), cls, clientHead)
	for i, h := range hosts {
		rowCls := ""
		if collapsible && i >= collapseLimit {
			rowCls = " class=\"extra\""
		}
		kindTag := "tag"
		if h.Kind == "ip" {
			kindTag = "tag direct"
		}
		hostAttr := esc(h.Host)
		clientCell := ""
		if showClients {
			clientCell = "<td class=\"mono\">" + esc(clientLabel(h.Clients)) + "</td>"
		}
		ops := routeButtons(h.Tags, hostAttr, esc)
		fmt.Fprintf(b, "<tr%s><td>%d</td><td>%s</td><td><span class=\"%s\">%s</span></td>%s<td class=\"num\">%s</td><td class=\"num\">%s</td><td class=\"num\">%s</td><td class=\"num\">%s</td><td class=\"num\">%s</td><td class=\"ops\">%s</td></tr>\n",
			rowCls, i+1, esc(h.Host), kindTag, esc(h.Kind), clientCell, fmtNum(h.Total), fmtNum(h.Proxy),
			fmtNum(h.Direct), fmtNum(h.Block), hostRate(h), ops)
	}
	b.WriteString("</tbody></table>\n</section>\n")
}

// routeButtons 渲染一键路由按钮；主机已在对应规则中时置灰。
func routeButtons(tags []string, hostAttr string, esc func(string) string) string {
	buttons := []struct{ cls, tag, label, title string }{
		{"direct", "direct", "直连", "加入直连规则"},
		{"proxy", "proxy", "代理", "加入代理规则"},
		{"block", "block", "禁止连接", "禁止连接该域名/IP"},
	}
	var b strings.Builder
	for i, btn := range buttons {
		disabled := ""
		title := btn.title
		if hasTag(tags, btn.tag) {
			disabled = " disabled"
			title += "（已在规则中）"
		}
		if i > 0 {
			b.WriteString(" ")
		}
		fmt.Fprintf(&b, "<button type=\"button\" class=\"act %s\" data-host=\"%s\" data-tag=\"%s\" title=\"%s\"%s>%s</button>",
			btn.cls, hostAttr, btn.tag, esc(title), disabled, btn.label)
	}
	return b.String()
}
