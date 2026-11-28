package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testLoc() *time.Location { return time.FixedZone("CST", 8*3600) }

func TestSplitDest(t *testing.T) {
	cases := []struct{ in, host, port string }{
		{"//www.google.com:443", "www.google.com", "443"},
		{"http://localhost:4533/ping", "localhost", "4533"},
		{"http://103.46.230.61/filestreamingservice/files/x?P1=1", "103.46.230.61", ""},
		{"tcp:mqtt-web.zhihu.com:443", "mqtt-web.zhihu.com", "443"},
		{"udp:223.5.5.5:53", "223.5.5.5", "53"},
		{"tcp:[2408:4001:f00::1f7]:443", "2408:4001:f00::1f7", "443"},
		{"//Example.COM:80", "example.com", "80"},
	}
	for _, c := range cases {
		h, p := splitDest(c.in)
		if h != c.host || p != c.port {
			t.Errorf("splitDest(%q) = (%q,%q), want (%q,%q)", c.in, h, p, c.host, c.port)
		}
	}
}

func TestParseInfoLine(t *testing.T) {
	loc := testLoc()
	lines := []struct {
		line     string
		client   string
		host     string
		kind     string
		inbound  string
		outbound string
	}{
		{"2026/08/05 08:35:42.584518 from 192.168.0.18:53314 accepted //www.google.com:443 [http -> proxy]", "192.168.0.18", "www.google.com", "domain", "http", "proxy"},
		{"2026/08/05 08:35:42.602530 from 192.168.0.18:53315 accepted //www.doubao.com:443 [http -> direct]", "192.168.0.18", "www.doubao.com", "domain", "http", "direct"},
		{"2026/08/05 08:35:44.479035 from 192.168.0.18:53317 accepted //zhihu-web-analytics.zhihu.com:443 [http -> block]", "192.168.0.18", "zhihu-web-analytics.zhihu.com", "domain", "http", "block"},
		{"2026/08/05 08:35:42.603734 from DNS accepted udp:223.5.5.5:53 [xray.system.9f5015d7 -> direct]", "", "223.5.5.5", "ip", "dns", "direct"},
		{"2026/08/05 08:36:10.820629 from tcp:192.168.0.18:53335 accepted tcp:mqtt-web.zhihu.com:443 [socks -> direct]", "192.168.0.18", "mqtt-web.zhihu.com", "domain", "socks", "direct"},
		{"2026/08/05 08:35:54.044211 from 192.168.0.102:49136 accepted http://localhost:4533/ping [http -> direct]", "192.168.0.102", "localhost", "domain", "http", "direct"},
	}
	for _, c := range lines {
		rec, ok := parseInfoLine(c.line, loc)
		if !ok {
			t.Fatalf("解析失败: %s", c.line)
		}
		if rec.Client != c.client || rec.Host != c.host || rec.Kind != c.kind || rec.Inbound != c.inbound || rec.Outbound != c.outbound {
			t.Errorf("解析 %q => %+v, want client=%s host=%s kind=%s inbound=%s outbound=%s",
				c.line, rec, c.client, c.host, c.kind, c.inbound, c.outbound)
		}
	}
	if _, ok := parseInfoLine("not a log line", loc); ok {
		t.Error("无效行不应解析成功")
	}
}

func TestParseErrLine(t *testing.T) {
	loc := testLoc()
	rec, ok := parseErrLine("2026/11/28 10:09:13.738641 [Warning] [591825484] app/proxyman/inbound: connection ends > proxy/http: connection ends > proxy/http: failed to write response > unexpected EOF", loc)
	if !ok {
		t.Fatal("解析失败")
	}
	if rec.Level != "Warning" {
		t.Errorf("level = %q", rec.Level)
	}
	if rec.Category != "write_response" {
		t.Errorf("category = %q", rec.Category)
	}
	if strings.Contains(rec.Message, "591825484") {
		t.Errorf("消息未去除连接编号: %q", rec.Message)
	}

	rec, ok = parseErrLine("2026/08/05 08:35:56.298845 [Warning] [1568050373] proxy/http: failed to read response from localhost:4533 > io: read/write on closed pipe", loc)
	if !ok || rec.Category != "read_response" {
		t.Fatalf("read_response 分类失败: %+v", rec)
	}
}

func TestPosixTZ(t *testing.T) {
	loc := parsePosixTZ("CST-8")
	if loc == nil {
		t.Fatal("解析 CST-8 失败")
	}
	if _, off := time.Now().In(loc).Zone(); off != 8*3600 {
		t.Errorf("CST-8 偏移 = %d, want %d", off, 8*3600)
	}
}

func writeLines(t *testing.T, path string, lines []string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAnalyzePruneAndReport(t *testing.T) {
	loc := testLoc()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, loc)
	dir := t.TempDir()
	oldTs := now.Add(-10 * 24 * time.Hour).Format("2006/01/02 15:04:05.000000")
	newTs := now.Add(-2 * time.Hour).Format("2006/01/02 15:04:05.000000")

	writeLines(t, filepath.Join(dir, "info.log"), []string{
		oldTs + " from 192.168.0.2:111 accepted //old.example.com:443 [http -> proxy]",
		newTs + " from 192.168.0.2:112 accepted //new.example.com:443 [http -> direct]",
	})
	writeLines(t, filepath.Join(dir, "error.log"), []string{
		oldTs + " [Warning] [1] proxy/http: failed to read response from old.example.com > unexpected EOF",
		newTs + " [Warning] [2] proxy/http: failed to read response from new.example.com > unexpected EOF",
	})

	dbPath := filepath.Join(dir, "test.db")
	store, err := openStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	a := newAnalyzer(store, dir, loc, false)
	res, err := a.Analyze(3*24*time.Hour, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.InfoLines != 2 || res.Proxy != 1 || res.Direct != 1 {
		t.Errorf("首次分析结果异常: %+v", res)
	}
	if res.ErrLines != 2 {
		t.Errorf("错误行数 = %d, want 2", res.ErrLines)
	}
	if res.Pruned <= 0 {
		t.Errorf("应清理旧日志，实际 %d", res.Pruned)
	}

	// 旧数据已统计，清理后只保留近 3 天内容
	infoData, _ := os.ReadFile(filepath.Join(dir, "info.log"))
	if strings.Contains(string(infoData), "old.example.com") {
		t.Error("旧访问日志未被清理")
	}
	if !strings.Contains(string(infoData), "new.example.com") {
		t.Error("新访问日志不应被清理")
	}
	errData, _ := os.ReadFile(filepath.Join(dir, "error.log"))
	if strings.Contains(string(errData), "old.example.com") {
		t.Error("旧错误日志未被清理")
	}

	// 数据库保留全部统计（含三天前）
	var total int64
	if err := store.db.QueryRow(`SELECT COALESCE(SUM(cnt),0) FROM hour_host`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Errorf("数据库访问总数 = %d, want 2", total)
	}

	// 报告窗口只包含近 3 天
	rd, err := buildReport(store, dir, 3, 10, now)
	if err != nil {
		t.Fatal(err)
	}
	if rd.Totals.Requests != 1 || rd.Totals.Direct != 1 {
		t.Errorf("报告统计异常: %+v", rd.Totals)
	}
	if rd.Totals.Proxy != 0 {
		t.Errorf("三天前数据不应进入报告窗口")
	}

	// 再次分析应为增量且不重复计数
	res2, err := a.Analyze(3*24*time.Hour, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if res2.InfoLines != 0 || res2.ErrLines != 0 {
		t.Errorf("增量分析应无新行: %+v", res2)
	}
	if err := store.db.QueryRow(`SELECT COALESCE(SUM(cnt),0) FROM hour_host`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Errorf("重复分析导致重复计数: %d", total)
	}
}

func TestPruneAfterAppendNoDoubleCount(t *testing.T) {
	loc := testLoc()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, loc)
	dir := t.TempDir()
	path := filepath.Join(dir, "info.log")
	oldTs := now.Add(-10 * 24 * time.Hour).Format("2006/01/02 15:04:05.000000")
	writeLines(t, path, []string{
		oldTs + " from 192.168.0.2:1 accepted //old.example.com:443 [http -> proxy]",
		"2026/11/28 10:00:00.000000 from 192.168.0.2:2 accepted //a.example.com:443 [http -> direct]",
	})
	store, err := openStore(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	a := newAnalyzer(store, dir, loc, false)

	if _, err := a.Analyze(3*24*time.Hour, false, now); err != nil {
		t.Fatal(err)
	}
	// 模拟分析完成后 xray 继续写入
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString("2026/11/28 11:00:00.000000 from 192.168.0.2:3 accepted //b.example.com:443 [http -> direct]\n")
	f.Close()

	res, err := a.Analyze(3*24*time.Hour, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.InfoLines != 1 {
		t.Errorf("应只增量读取 1 行, 实际 %d", res.InfoLines)
	}
	var total int64
	if err := store.db.QueryRow(`SELECT COALESCE(SUM(cnt),0) FROM hour_host`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Errorf("访问总数 = %d, want 3", total)
	}
	res2, err := a.Analyze(3*24*time.Hour, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if res2.InfoLines != 0 {
		t.Errorf("清理后不应重复读取: %d", res2.InfoLines)
	}
	if err := store.db.QueryRow(`SELECT COALESCE(SUM(cnt),0) FROM hour_host`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Errorf("清理交界处出现重复计数: %d", total)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "old.example.com") {
		t.Error("旧日志未清理")
	}
}

func TestHostClientStats(t *testing.T) {
	loc := testLoc()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, loc)
	dir := t.TempDir()
	writeLines(t, filepath.Join(dir, "info.log"), []string{
		"2026/11/28 10:00:00.000000 from 192.168.0.18:1 accepted //a.example.com:443 [http -> proxy]",
		"2026/11/28 10:01:00.000000 from 192.168.0.18:2 accepted //a.example.com:443 [http -> proxy]",
		"2026/11/28 10:02:00.000000 from 192.168.0.102:3 accepted //a.example.com:443 [http -> proxy]",
		"2026/11/28 10:03:00.000000 from 192.168.0.18:4 accepted //b.example.com:443 [http -> direct]",
		"2026/11/28 10:04:00.000000 from DNS accepted udp:223.5.5.5:53 [xray.system.1 -> direct]",
	})
	store, err := openStore(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := newAnalyzer(store, dir, loc, false).Analyze(3*24*time.Hour, false, now); err != nil {
		t.Fatal(err)
	}

	proxyClients, err := store.HostClients(0, "proxy")
	if err != nil {
		t.Fatal(err)
	}
	got := proxyClients["a.example.com"]
	if len(got) != 2 || got[0].Client != "192.168.0.18" || got[0].Count != 2 || got[1].Client != "192.168.0.102" {
		t.Errorf("a.example.com 发起 IP 聚合异常: %+v", got)
	}
	directClients, err := store.HostClients(0, "direct")
	if err != nil {
		t.Fatal(err)
	}
	if got := directClients["b.example.com"]; len(got) != 1 || got[0].Client != "192.168.0.18" {
		t.Errorf("b.example.com 发起 IP 聚合异常: %+v", got)
	}
	all, err := store.HostClients(0, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := all["223.5.5.5"]; ok {
		t.Error("DNS 查询等无来源 IP 的记录不应计入发起 IP")
	}
}

func TestZoneDetection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "info.log")
	writeLines(t, path, []string{
		"2026/11/28 11:00:00.000000 from 1.2.3.4:1 accepted //a.com:443 [http -> proxy]",
	})
	mtime := time.Date(2026, 11, 28, 11, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	if off, ok := detectZoneOffset(path, fi); !ok || off != 0 {
		t.Errorf("UTC 日志偏移 = %d,%v, want 0", off, ok)
	}

	// 日志时间比真实写入时间快 8 小时 => 写入进程位于 UTC+8
	writeLines(t, path, []string{
		"2026/11/28 19:00:00.000000 from 1.2.3.4:1 accepted //a.com:443 [http -> proxy]",
	})
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	fi, _ = os.Stat(path)
	if off, ok := detectZoneOffset(path, fi); !ok || off != 8*3600 {
		t.Errorf("UTC+8 日志偏移 = %d,%v, want %d", off, ok, 8*3600)
	}
	if zoneName(8*3600) != "UTC+8" || zoneName(0) != "UTC" || zoneName(-18000) != "UTC-5" {
		t.Errorf("zoneName 异常: %s %s %s", zoneName(8*3600), zoneName(0), zoneName(-18000))
	}
}

func TestRewriteFrom(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.log")
	content := "0123456789\nabcdefghij\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := rewriteFrom(path, 11); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "abcdefghij\n" {
		t.Errorf("原地前移结果 = %q", got)
	}
	if err := rewriteFrom(path, int64(len(got))); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Size() != 0 {
		t.Errorf("边界等于大小时应清空, size=%d", fi.Size())
	}
}

func TestAppendIncremental(t *testing.T) {
	loc := testLoc()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, loc)
	dir := t.TempDir()
	path := filepath.Join(dir, "info.log")
	writeLines(t, path, []string{
		"2026/11/28 10:00:00.000000 from 1.2.3.4:1 accepted //a.com:443 [http -> proxy]",
	})
	store, err := openStore(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	a := newAnalyzer(store, dir, loc, false)
	if _, err := a.Analyze(3*24*time.Hour, false, now); err != nil {
		t.Fatal(err)
	}
	// 追加一行（模拟 xray 持续写入）
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString("2026/11/28 11:00:00.000000 from 1.2.3.4:2 accepted //b.com:443 [http -> direct]\n")
	f.Close()
	res, err := a.Analyze(3*24*time.Hour, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.InfoLines != 1 || res.Direct != 1 {
		t.Errorf("增量读取异常: %+v", res)
	}
	hosts, err := store.TopHosts(0, "total", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 {
		t.Errorf("主机数 = %d, want 2", len(hosts))
	}
}
