package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const defaultConfigPath = "/root/xray/ana-proxy.conf"

// Config 持久化配置，存放在 /root/xray/ana-proxy.conf，重启后仍然生效。
type Config struct {
	Timezone  string // 显示时区，如 UTC+8、UTC、local、auto（auto 表示跟随日志时区）
	AutoPrune *bool  // 是否在每次统计后自动清理过期日志，nil 表示默认关闭
}

// autoPruneEnabled 返回是否开启自动清理，未配置时默认关闭。
func autoPruneEnabled(c Config) bool {
	if c.AutoPrune == nil {
		return false
	}
	return *c.AutoPrune
}

func parseConfigBool(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "on", "yes", "enable", "enabled":
		return true, true
	case "0", "false", "off", "no", "disable", "disabled":
		return false, true
	default:
		return false, false
	}
}

func loadConfig(path string) Config {
	var c Config
	f, err := os.Open(path)
	if err != nil {
		return c
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "timezone":
			c.Timezone = strings.TrimSpace(v)
		case "auto_prune":
			if b, ok := parseConfigBool(v); ok {
				c.AutoPrune = &b
			}
		}
	}
	return c
}

func saveConfig(path string, c Config) error {
	var b strings.Builder
	b.WriteString("# ana-proxy 配置\n")
	if c.Timezone != "" {
		b.WriteString("timezone=" + c.Timezone + "\n")
	}
	if c.AutoPrune != nil {
		v := "0"
		if *c.AutoPrune {
			v = "1"
		}
		b.WriteString("auto_prune=" + v + "\n")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// parseZoneSpec 解析 "UTC+8"、"UTC+8:30"、"UTC"、"local" 等时区配置。
func parseZoneSpec(s string) (*time.Location, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "auto") {
		return nil, false
	}
	switch strings.ToLower(s) {
	case "local":
		return time.Local, true
	case "utc", "gmt":
		return time.UTC, true
	}
	if loc, err := time.LoadLocation(s); err == nil {
		return loc, true
	}
	u := strings.ToUpper(s)
	u = strings.TrimPrefix(u, "UTC")
	u = strings.TrimPrefix(u, "GMT")
	if u == "" {
		return time.UTC, true
	}
	if u[0] != '+' && u[0] != '-' {
		return nil, false
	}
	sign := 1
	if u[0] == '-' {
		sign = -1
	}
	rest := u[1:]
	var hh, mm int
	if i := strings.IndexByte(rest, ':'); i >= 0 {
		hh, _ = strconv.Atoi(rest[:i])
		mm, _ = strconv.Atoi(rest[i+1:])
	} else if len(rest) == 4 {
		hh, _ = strconv.Atoi(rest[:2])
		mm, _ = strconv.Atoi(rest[2:])
	} else {
		hh, _ = strconv.Atoi(rest)
	}
	if hh < 0 || hh > 14 || mm < 0 || mm > 59 {
		return nil, false
	}
	return zoneFromOffset(sign * (hh*3600 + mm*60)), true
}

// displayZone 返回用于展示的时区：优先使用配置，未配置时跟随日志时区。
func displayZone(cfg Config, logZone *time.Location) *time.Location {
	if z, ok := parseZoneSpec(cfg.Timezone); ok {
		return z
	}
	return logZone
}
