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
	"time"
)

func newPruneTestServer(t *testing.T) (*reportServer, string) {
	t.Helper()
	dir := t.TempDir()
	now := time.Now().UTC()
	oldTs := now.Add(-10 * 24 * time.Hour).Format("2006/01/02 15:04:05.000000")
	newTs := now.Add(-time.Hour).Format("2006/01/02 15:04:05.000000")
	writeLines(t, filepath.Join(dir, "info.log"), []string{
		oldTs + " from 192.168.0.2:111 accepted //old.example.com:443 [http -> proxy]",
		newTs + " from 192.168.0.2:112 accepted //new.example.com:443 [http -> direct]",
	})
	writeLines(t, filepath.Join(dir, "error.log"), []string{
		oldTs + " [Warning] [1] proxy/http: failed to read response from old.example.com > unexpected EOF",
		newTs + " [Warning] [2] proxy/http: failed to read response from new.example.com > unexpected EOF",
	})
	store, err := openStore(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return &reportServer{
		store:     store,
		logDir:    dir,
		cfgPath:   filepath.Join(dir, "ana-proxy.conf"),
		retention: 3,
	}, dir
}

func TestHandlePrune(t *testing.T) {
	s, dir := newPruneTestServer(t)
	rec := httptest.NewRecorder()
	s.handlePrune(rec, httptest.NewRequest(http.MethodPost, "/api/prune", nil))

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应解析失败: %v（%s）", err, rec.Body.String())
	}
	if rec.Code != http.StatusOK || resp["ok"] != true {
		t.Fatalf("清理失败: code=%d resp=%v", rec.Code, resp)
	}
	if n, _ := resp["removed_bytes"].(float64); n <= 0 {
		t.Errorf("应删除旧日志字节，resp=%v", resp)
	}

	info, _ := os.ReadFile(filepath.Join(dir, "info.log"))
	if strings.Contains(string(info), "old.example.com") {
		t.Error("旧访问日志未被删除")
	}
	if !strings.Contains(string(info), "new.example.com") {
		t.Error("近期访问日志不应被删除")
	}
	errLog, _ := os.ReadFile(filepath.Join(dir, "error.log"))
	if strings.Contains(string(errLog), "old.example.com") {
		t.Error("旧错误日志未被删除")
	}

	// 再次清理应无数据可删
	rec = httptest.NewRecorder()
	s.handlePrune(rec, httptest.NewRequest(http.MethodPost, "/api/prune", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != http.StatusOK || resp["ok"] != true {
		t.Errorf("重复清理失败: code=%d resp=%v", rec.Code, resp)
	}

	// 仅支持 POST
	rec = httptest.NewRecorder()
	s.handlePrune(rec, httptest.NewRequest(http.MethodGet, "/api/prune", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET 应返回 405, 实际 %d", rec.Code)
	}
}

func TestHandleAutoPrune(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "ana-proxy.conf")
	s := &reportServer{cfgPath: cfgPath, retention: 3}

	post := func(body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		s.handleAutoPrune(rec, httptest.NewRequest(http.MethodPost, "/api/autoprune", bytes.NewBufferString(body)))
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		return rec.Code, resp
	}

	code, resp := post(`{"enabled":false}`)
	if code != http.StatusOK || resp["ok"] != true || resp["enabled"] != false {
		t.Fatalf("关闭自动清理失败: code=%d resp=%v", code, resp)
	}
	if autoPruneEnabled(loadConfig(cfgPath)) {
		t.Error("配置未保存为关闭")
	}

	code, resp = post(`{"enabled":true}`)
	if code != http.StatusOK || resp["enabled"] != true {
		t.Fatalf("开启自动清理失败: code=%d resp=%v", code, resp)
	}
	if !autoPruneEnabled(loadConfig(cfgPath)) {
		t.Error("配置未保存为开启")
	}
	raw, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(raw), "auto_prune=1") {
		t.Errorf("配置内容缺少 auto_prune=1: %s", raw)
	}

	if code, _ := post(`{}`); code != http.StatusBadRequest {
		t.Errorf("缺少 enabled 应返回 400, 实际 %d", code)
	}
	rec := httptest.NewRecorder()
	s.handleAutoPrune(rec, httptest.NewRequest(http.MethodGet, "/api/autoprune", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET 应返回 405, 实际 %d", rec.Code)
	}
}
