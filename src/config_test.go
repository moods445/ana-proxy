package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseZoneSpec(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"UTC+8", 8 * 3600, true},
		{"utc+8", 8 * 3600, true},
		{"UTC+8:30", 8*3600 + 1800, true},
		{"+0800", 8 * 3600, true},
		{"UTC-5", -5 * 3600, true},
		{"UTC", 0, true},
		{"auto", 0, false},
		{"", 0, false},
		{"bogus", 0, false},
	}
	for _, c := range cases {
		loc, ok := parseZoneSpec(c.in)
		if ok != c.ok {
			t.Errorf("parseZoneSpec(%q) ok=%v, want %v", c.in, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		_, off := time.Now().In(loc).Zone()
		if off != c.want {
			t.Errorf("parseZoneSpec(%q) offset=%d, want %d", c.in, off, c.want)
		}
	}
}

func TestConfigPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ana-proxy.conf")
	if err := saveConfig(path, Config{Timezone: "UTC+8"}); err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(path)
	if cfg.Timezone != "UTC+8" {
		t.Errorf("读取配置 = %q", cfg.Timezone)
	}
	logZone := time.UTC
	disp := displayZone(cfg, logZone)
	if _, off := time.Now().In(disp).Zone(); off != 8*3600 {
		t.Errorf("显示时区偏移 = %d, want %d", off, 8*3600)
	}
	// 未配置时跟随日志时区
	empty := displayZone(Config{}, logZone)
	if _, off := time.Now().In(empty).Zone(); off != 0 {
		t.Errorf("auto 偏移 = %d, want 0", off)
	}
}

func TestAutoPruneConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ana-proxy.conf")
	if autoPruneEnabled(loadConfig(path)) {
		t.Error("未配置时应默认关闭自动清理")
	}

	off := false
	if err := saveConfig(path, Config{Timezone: "UTC+8", AutoPrune: &off}); err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(path)
	if autoPruneEnabled(cfg) {
		t.Error("关闭后不应开启自动清理")
	}
	if cfg.Timezone != "UTC+8" {
		t.Errorf("自动清理开关不应影响时区配置: %q", cfg.Timezone)
	}

	on := true
	if err := saveConfig(path, Config{Timezone: cfg.Timezone, AutoPrune: &on}); err != nil {
		t.Fatal(err)
	}
	if !autoPruneEnabled(loadConfig(path)) {
		t.Error("开启后应返回开启")
	}
}
