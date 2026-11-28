package main

import (
	"encoding/json"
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
	rd := &ReportData{
		GeneratedAt: 1700000000,
		Days:        3,
		StartHour:   1699900000,
		LogDir:      "/tmp/xray",
		DBPath:      "/root/xray/ana-proxy.db",
		Totals:      Counts{Requests: 10, Proxy: 4, Direct: 5, Block: 1},
		ProxyRate:   44.4,
		TopHosts: []HostStat{
			{Host: "a.com", Kind: "domain", Total: 10, Proxy: 4, Direct: 5, Block: 1},
		},
		TopProxy:        []HostStat{{Host: "a.com", Kind: "domain", Total: 10, Proxy: 4, Direct: 5}},
		TopDirect:       []HostStat{{Host: "a<b>.com", Kind: "domain", Total: 1, Direct: 1}},
		ErrorCategories: []CatStat{{Category: "read_response", Count: 2}},
		TopErrors:       []ErrStat{{Level: "Warning", Category: "read_response", Message: "<x>", Count: 2}},
		Hourly:          []HourStat{{Hour: 1699900000, Total: 10, Proxy: 4, Direct: 5, Block: 1}},
	}
	out := renderHTML(rd, testLoc())
	if !strings.HasPrefix(out, "<!DOCTYPE html>") || !strings.Contains(out, "</html>") {
		t.Fatal("HTML 结构不完整")
	}
	if strings.Contains(out, "<script") {
		t.Error("HTML 不应包含脚本")
	}
	if strings.Contains(out, "<x>") || strings.Contains(out, "a<b>") {
		t.Error("HTML 未转义")
	}
	if !strings.Contains(out, "代理使用率") {
		t.Error("缺少代理使用率")
	}
}
