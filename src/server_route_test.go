package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newRouteTestServer(t *testing.T) (*reportServer, string) {
	t.Helper()
	cfg := sampleXrayConfig()
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return &reportServer{xrayPath: path, validate: func(string) error { return nil }}, path
}

func postRoute(t *testing.T, s *reportServer, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/route", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	s.handleRoute(rec, req)
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return rec.Code, resp
}

func TestHandleRouteAddDomain(t *testing.T) {
	s, path := newRouteTestServer(t)
	code, resp := postRoute(t, s, `{"target":"https://Example.com/path","tag":"proxy"}`)
	if code != http.StatusOK || resp["ok"] != true || resp["changed"] != true {
		t.Fatalf("添加失败: code=%d resp=%v", code, resp)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "domain:example.com") {
		t.Errorf("配置未写入域名: %s", raw)
	}

	// 重复添加返回未变更
	code, resp = postRoute(t, s, `{"target":"example.com","tag":"proxy"}`)
	if code != http.StatusOK || resp["changed"] != false {
		t.Errorf("重复添加: code=%d resp=%v", code, resp)
	}
}

func TestHandleRouteAddBlock(t *testing.T) {
	s, path := newRouteTestServer(t)
	code, resp := postRoute(t, s, `{"target":"ads.example.com","tag":"block"}`)
	if code != http.StatusOK || resp["ok"] != true || resp["changed"] != true {
		t.Fatalf("禁止连接失败: code=%d resp=%v", code, resp)
	}
	if msg, _ := resp["message"].(string); !strings.Contains(msg, "禁止连接") {
		t.Errorf("提示未包含禁止连接: %v", resp["message"])
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "domain:ads.example.com") {
		t.Errorf("配置未写入域名: %s", raw)
	}
	cfg, _, err := loadXrayConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	rules, _ := xrayRules(cfg)
	top, _ := rules[0].(map[string]any)
	if tag, _ := top["outboundTag"].(string); tag != "block" {
		t.Errorf("置顶规则 outboundTag = %v, want block", top["outboundTag"])
	}
}

func TestHandleRouteRejectsBadInput(t *testing.T) {
	s, _ := newRouteTestServer(t)
	if code, _ := postRoute(t, s, `{"target":"example.com","tag":"other"}`); code != http.StatusBadRequest {
		t.Errorf("非法 tag 应返回 400, 实际 %d", code)
	}
	if code, _ := postRoute(t, s, `not-json`); code != http.StatusBadRequest {
		t.Errorf("非法 JSON 应返回 400, 实际 %d", code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/route", nil)
	rec := httptest.NewRecorder()
	s.handleRoute(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET 应返回 405, 实际 %d", rec.Code)
	}
}
