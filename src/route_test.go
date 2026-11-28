package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleXrayConfig() map[string]any {
	return map[string]any{
		"outbounds": []any{
			map[string]any{"tag": "proxy"},
			map[string]any{"tag": "direct"},
			map[string]any{"tag": "block"},
		},
		"routing": map[string]any{"rules": []any{
			map[string]any{"type": "field", "outboundTag": "block", "domain": []any{"geosite:category-ads-all"}},
			map[string]any{"type": "field", "outboundTag": "direct", "domain": []any{"domain:existing.com"}},
			map[string]any{"outboundTag": "proxy", "port": "0-65535", "type": "field"},
		}},
	}
}

func ruleDomains(t *testing.T, cfg map[string]any, idx int) []string {
	t.Helper()
	rules, err := xrayRules(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if idx >= len(rules) {
		t.Fatalf("规则数不足: %d", len(rules))
	}
	rule := rules[idx].(map[string]any)
	var out []string
	for _, d := range rule["domain"].([]any) {
		out = append(out, d.(string))
	}
	return out
}

func TestApplyDomainRule(t *testing.T) {
	cfg := sampleXrayConfig()

	changed, err := applyDomainRule(cfg, "https://Example.com/path", "direct", false)
	if err != nil || !changed {
		t.Fatalf("添加直连失败: changed=%v err=%v", changed, err)
	}
	if got := ruleDomains(t, cfg, 0); len(got) != 1 || got[0] != "domain:example.com" {
		t.Errorf("置顶规则 = %v", got)
	}
	// 切换到代理：应从直连规则移除并在置顶新增代理规则
	changed, err = applyDomainRule(cfg, "example.com", "proxy", false)
	if err != nil || !changed {
		t.Fatalf("切换代理失败: %v", err)
	}
	if got := ruleDomains(t, cfg, 0); len(got) != 1 || got[0] != "domain:example.com" {
		t.Errorf("代理置顶规则 = %v", got)
	}
	rules, _ := xrayRules(cfg)
	for i, r := range rules {
		rule := r.(map[string]any)
		if tag, _ := rule["outboundTag"].(string); tag == "direct" {
			if ds, ok := rule["domain"].([]any); ok {
				for _, d := range ds {
					if d == "domain:example.com" {
						t.Errorf("规则 %d 仍包含直连条目", i)
					}
				}
			}
		}
	}

	// 移除
	changed, err = applyDomainRule(cfg, "example.com", "proxy", true)
	if err != nil || !changed {
		t.Fatalf("移除失败: %v", err)
	}
	data, _ := json.Marshal(cfg)
	if strings.Contains(string(data), "example.com") {
		t.Errorf("移除后仍存在条目: %s", data)
	}

	// 重复移除不报错
	changed, err = applyDomainRule(cfg, "example.com", "proxy", true)
	if err != nil || changed {
		t.Errorf("重复移除 changed=%v err=%v", changed, err)
	}

	if _, err := applyDomainRule(cfg, "a.com", "unknown", false); err == nil {
		t.Error("不存在的 outboundTag 应报错")
	}
	if _, err := applyDomainRule(cfg, "bad domain", "direct", false); err == nil {
		t.Error("非法域名应报错")
	}
}

func TestNormalizeTarget(t *testing.T) {
	cases := []struct{ in, field, entry string }{
		{"https://Example.com/path", "domain", "domain:example.com"},
		{"domain:example.com", "domain", "domain:example.com"},
		{"example.com:443", "domain", "domain:example.com"},
		{"1.2.3.4", "ip", "1.2.3.4/32"},
		{"1.2.3.4:443", "ip", "1.2.3.4/32"},
		{"1.2.3.0/24", "ip", "1.2.3.0/24"},
		{"[2001:db8::1]:443", "ip", "2001:db8::1/128"},
		{"2001:db8::1", "ip", "2001:db8::1/128"},
	}
	for _, c := range cases {
		field, entry, err := normalizeTarget(c.in)
		if err != nil || field != c.field || entry != c.entry {
			t.Errorf("normalizeTarget(%q) = (%q,%q,%v), 期望 (%q,%q)", c.in, field, entry, err, c.field, c.entry)
		}
	}
	for _, in := range []string{"", "bad domain", "notdomain"} {
		if _, _, err := normalizeTarget(in); err == nil {
			t.Errorf("normalizeTarget(%q) 应报错", in)
		}
	}
}

func TestApplyIPRule(t *testing.T) {
	cfg := sampleXrayConfig()
	changed, err := applyDomainRule(cfg, "1.2.3.4", "proxy", false)
	if err != nil || !changed {
		t.Fatalf("添加 IP 代理失败: changed=%v err=%v", changed, err)
	}
	rules, _ := xrayRules(cfg)
	top := rules[0].(map[string]any)
	if ip, _ := top["ip"].([]any); len(ip) != 1 || ip[0] != "1.2.3.4/32" {
		t.Errorf("IP 置顶规则 = %v", top["ip"])
	}

	// 重复添加不产生变更
	changed, err = applyDomainRule(cfg, "1.2.3.4", "proxy", false)
	if err != nil || changed {
		t.Errorf("重复添加 changed=%v err=%v", changed, err)
	}

	changed, err = applyDomainRule(cfg, "https://[2001:db8::1]/path", "direct", false)
	if err != nil || !changed {
		t.Fatalf("添加 IPv6 失败: %v", err)
	}
	rules, _ = xrayRules(cfg)
	top = rules[0].(map[string]any)
	if ip, _ := top["ip"].([]any); len(ip) != 1 || ip[0] != "2001:db8::1/128" {
		t.Errorf("IPv6 置顶规则 = %v", top["ip"])
	}

	changed, err = applyDomainRule(cfg, "1.2.3.4", "proxy", true)
	if err != nil || !changed {
		t.Fatalf("移除 IP 失败: %v", err)
	}
	data, _ := json.Marshal(cfg)
	if strings.Contains(string(data), "1.2.3.4") {
		t.Errorf("移除后仍存在 IP: %s", data)
	}
}

func TestOnlyRouteKeysRuleRemoved(t *testing.T) {
	cfg := map[string]any{
		"outbounds": []any{map[string]any{"tag": "direct"}},
		"routing": map[string]any{"rules": []any{
			map[string]any{"type": "field", "outboundTag": "direct", "domain": []any{"domain:a.com"}},
		}},
	}
	if _, err := applyDomainRule(cfg, "a.com", "direct", true); err != nil {
		t.Fatal(err)
	}
	rules, _ := xrayRules(cfg)
	if len(rules) != 0 {
		t.Errorf("空规则应被删除, 剩余 %d", len(rules))
	}
}

func TestRenderHTML(t *testing.T) {
	var proxy []HostStat
	for i := 0; i < 12; i++ {
		proxy = append(proxy, HostStat{Host: fmt.Sprintf("p%d.com", i), Kind: "domain", Total: 12 - int64(i), Proxy: 12 - int64(i),
			Clients: []ClientCount{{Client: "192.168.0.18", Count: int64(12 - i)}}})
	}
	rd := &ReportData{
		GeneratedAt: 1700000000,
		Days:        3,
		StartHour:   1699900000,
		LogDir:      "/tmp/xray",
		DBPath:      "/root/xray/ana-proxy.db",
		LogFiles: []LogFileSize{
			{Name: "info.log", Size: 28 << 20},
			{Name: "error.log", Size: 54 << 10},
		},
		Totals:    Counts{Requests: 10, Proxy: 4, Direct: 5, Block: 1},
		ProxyRate: 44.4,
		TopHosts: []HostStat{
			{Host: "a.com", Kind: "domain", Total: 10, Proxy: 4, Direct: 5, Block: 1},
		},
		TopProxy:        proxy,
		TopDirect:       []HostStat{{Host: "a<b>.com", Kind: "domain", Total: 1, Direct: 1}},
		TopBlock:        []HostStat{{Host: "banned.com", Kind: "domain", Total: 5, Block: 5}},
		ErrorCategories: []CatStat{{Category: "read_response", Count: 2}},
		TopErrors:       []ErrStat{{Level: "Warning", Category: "read_response", Message: "<x>", Count: 2}},
		Hourly:          []HourStat{{Hour: 1699900000, Total: 10, Proxy: 4, Direct: 5, Block: 1}},
	}
	out := renderHTML(rd, testLoc())
	if !strings.HasPrefix(out, "<!DOCTYPE html>") || !strings.Contains(out, "</html>") {
		t.Fatal("HTML 结构不完整")
	}
	if strings.Contains(out, "<x>") || strings.Contains(out, "a<b>") {
		t.Error("HTML 未转义")
	}
	if !strings.Contains(out, "代理使用率") {
		t.Error("缺少代理使用率")
	}
	if !strings.Contains(out, "id=\"toc\"") && !strings.Contains(out, "class=\"toc\"") {
		t.Error("缺少右侧浮动目录")
	}
	if !strings.Contains(out, "/api/route") || !strings.Contains(out, "data-tag=\"direct\"") {
		t.Error("缺少一键路由按钮")
	}
	if !strings.Contains(out, "data-tag=\"block\"") || !strings.Contains(out, "禁止连接") {
		t.Error("缺少禁止连接按钮")
	}
	if !strings.Contains(out, "禁止访问（按拦截次数）") || !strings.Contains(out, "banned.com") {
		t.Error("缺少禁止访问列表")
	}
	// 12 条代理记录默认折叠后 2 条
	if got := strings.Count(out, "class=\"extra\""); got != 2 {
		t.Errorf("折叠行数 = %d, 期望 2", got)
	}
	if !strings.Contains(out, "展开全部（12）") {
		t.Error("缺少展开按钮")
	}
	if !strings.Contains(out, "发起 IP") || !strings.Contains(out, "192.168.0.18") {
		t.Error("直连/代理表格缺少发起 IP 列")
	}
	if !strings.Contains(out, "当前日志大小") || !strings.Contains(out, "info.log 28.0 MiB") || !strings.Contains(out, "合计 28.1 MiB") {
		t.Error("日志清理区块缺少人类可读的日志大小")
	}
}

func TestMarkHostRulesAndDisabledButtons(t *testing.T) {
	cfg := map[string]any{
		"outbounds": []any{
			map[string]any{"tag": "proxy"},
			map[string]any{"tag": "direct"},
			map[string]any{"tag": "block"},
		},
		"routing": map[string]any{"rules": []any{
			map[string]any{"type": "field", "outboundTag": "direct", "domain": []any{"domain:existing.com"}},
			map[string]any{"type": "field", "outboundTag": "block", "ip": []any{"1.2.3.4/32"}},
		}},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}

	rd := &ReportData{
		TopProxy:  []HostStat{{Host: "existing.com", Kind: "domain"}},
		TopDirect: []HostStat{{Host: "sub.existing.com", Kind: "domain"}},
		TopBlock:  []HostStat{{Host: "1.2.3.4", Kind: "ip"}},
	}
	markHostRules(rd, path)
	if !hasTag(rd.TopProxy[0].Tags, "direct") {
		t.Errorf("existing.com 应命中直连规则: %v", rd.TopProxy[0].Tags)
	}
	if !hasTag(rd.TopDirect[0].Tags, "direct") {
		t.Errorf("子域名应命中直连规则: %v", rd.TopDirect[0].Tags)
	}
	if !hasTag(rd.TopBlock[0].Tags, "block") {
		t.Errorf("1.2.3.4 应命中禁止规则: %v", rd.TopBlock[0].Tags)
	}

	out := renderHTML(rd, testLoc())
	if !strings.Contains(out, `data-tag="direct" title="加入直连规则（已在规则中）" disabled`) {
		t.Error("已在直连规则中的按钮未置灰")
	}
	if !strings.Contains(out, `data-tag="block" title="禁止连接该域名/IP（已在规则中）" disabled`) {
		t.Error("已在禁止规则中的按钮未置灰")
	}
	if !strings.Contains(out, `data-tag="proxy" title="加入代理规则">代理`) {
		t.Error("未命中的代理按钮不应置灰")
	}
}

func TestHumanBytes(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{28 << 20, "28.0 MiB"},
		{3 << 30, "3.0 GiB"},
	}
	for _, c := range cases {
		if got := humanBytes(c.in); got != c.want {
			t.Errorf("humanBytes(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}
