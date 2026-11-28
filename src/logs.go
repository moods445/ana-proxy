package main

import (
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 日志时间形如 2026/08/05 08:35:42.584518（本地时间）。
const timePrefixLen = 19 // "2006/01/02 15:04:05"

var (
	reConnID = regexp.MustCompile(`\[\d+\]\s*`)
	reIPv4   = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`)
	reIPv6   = regexp.MustCompile(`\[[0-9a-fA-F:]+\](?::\d+)?`)
)

// parseTsSec 解析行首时间前缀，返回 Unix 秒。
func parseTsSec(line string, loc *time.Location) (int64, bool) {
	if len(line) < timePrefixLen {
		return 0, false
	}
	s := line[:timePrefixLen]
	if s[4] != '/' || s[7] != '/' || s[10] != ' ' || s[13] != ':' || s[16] != ':' {
		return 0, false
	}
	atoi2 := func(a, b int) (int, bool) {
		if a < 0 || b > len(s) {
			return 0, false
		}
		n, err := strconv.Atoi(s[a:b])
		return n, err == nil
	}
	y, ok1 := atoi2(0, 4)
	mo, ok2 := atoi2(5, 7)
	d, ok3 := atoi2(8, 10)
	h, ok4 := atoi2(11, 13)
	mi, ok5 := atoi2(14, 16)
	se, ok6 := atoi2(17, 19)
	if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6) {
		return 0, false
	}
	if mo < 1 || mo > 12 || d < 1 || d > 31 || h > 23 || mi > 59 || se > 60 {
		return 0, false
	}
	return time.Date(y, time.Month(mo), d, h, mi, se, 0, loc).Unix(), true
}

// splitDest 从 Xray 目标串中提取主机与端口。
// 支持 //host:port、http://host:port/path、udp:host:port、tcp:[v6]:port 等。
func splitDest(dest string) (host, port string) {
	d := strings.TrimSpace(dest)
	d = strings.TrimPrefix(d, "//")
	if i := strings.Index(d, "://"); i >= 0 {
		d = d[i+3:]
	}
	if strings.HasPrefix(d, "tcp:") {
		d = d[len("tcp:"):]
	} else if strings.HasPrefix(d, "udp:") {
		d = d[len("udp:"):]
	}
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	if strings.HasPrefix(d, "[") {
		if j := strings.IndexByte(d, ']'); j > 0 {
			host = d[1:j]
			rest := d[j+1:]
			if strings.HasPrefix(rest, ":") {
				port = rest[1:]
			}
			return strings.ToLower(host), port
		}
	}
	if i := strings.LastIndexByte(d, ':'); i > 0 && !strings.Contains(d[i+1:], ":") {
		return strings.ToLower(d[:i]), d[i+1:]
	}
	return strings.ToLower(d), ""
}

func hostKind(host string) string {
	if net.ParseIP(host) != nil {
		return "ip"
	}
	return "domain"
}

// InfoRec 一条访问日志的解析结果。
type InfoRec struct {
	Sec      int64
	Hour     int64
	Client   string // 发起请求的 IP，无法识别（如 DNS 查询）时为空
	Host     string
	Kind     string
	Inbound  string
	Outbound string
}

// parseInfoLine 解析 info.log（Xray access log）。
func parseInfoLine(line string, loc *time.Location) (InfoRec, bool) {
	sec, ok := parseTsSec(line, loc)
	if !ok {
		return InfoRec{}, false
	}
	const marker = " accepted "
	i := strings.Index(line, marker)
	if i < 0 {
		return InfoRec{}, false
	}
	client := parseClientIP(line[:i])
	rest := line[i+len(marker):]
	j := strings.LastIndexByte(rest, '[')
	if j < 0 || !strings.HasSuffix(rest, "]") {
		return InfoRec{}, false
	}
	dest := strings.TrimSpace(rest[:j])
	route := rest[j+1 : len(rest)-1]
	arrow := strings.Index(route, " -> ")
	if arrow < 0 {
		return InfoRec{}, false
	}
	inTag := strings.TrimSpace(route[:arrow])
	out := strings.TrimSpace(route[arrow+4:])
	host, _ := splitDest(dest)
	if host == "" {
		return InfoRec{}, false
	}
	switch out {
	case "proxy", "direct", "block":
	default:
		out = "other"
	}
	inbound := inTag
	switch {
	case strings.HasPrefix(inTag, "xray.system."):
		inbound = "dns"
	case inTag == "http" || inTag == "socks":
	default:
		inbound = "other"
	}
	return InfoRec{
		Sec:      sec,
		Hour:     sec - sec%3600,
		Client:   client,
		Host:     host,
		Kind:     hostKind(host),
		Inbound:  inbound,
		Outbound: out,
	}, true
}

// parseClientIP 从 "时间 from <来源> " 中提取发起请求的 IP。
// 来源可能为 192.168.0.18:53314、tcp:192.168.0.18:53335、[2001:db8::1]:443，DNS 查询则无法识别。
func parseClientIP(head string) string {
	const marker = " from "
	i := strings.LastIndex(head, marker)
	if i < 0 {
		return ""
	}
	host, _ := splitDest(strings.TrimSpace(head[i+len(marker):]))
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return ""
}

// ErrRec 一条错误日志的解析结果。
type ErrRec struct {
	Sec      int64
	Hour     int64
	Level    string
	Category string
	Message  string
}

// parseErrLine 解析 error.log。
func parseErrLine(line string, loc *time.Location) (ErrRec, bool) {
	sec, ok := parseTsSec(line, loc)
	if !ok {
		return ErrRec{}, false
	}
	rest := line[timePrefixLen:]
	if i := strings.IndexByte(rest, ' '); i >= 0 {
		rest = rest[i:] // 去掉毫秒部分
	}
	rest = strings.TrimLeft(rest, " ")
	if !strings.HasPrefix(rest, "[") {
		return ErrRec{}, false
	}
	end := strings.IndexByte(rest, ']')
	if end < 0 {
		return ErrRec{}, false
	}
	level := strings.TrimSpace(rest[1:end])
	msg := strings.TrimSpace(rest[end+1:])
	if level == "" {
		level = "Unknown"
	}
	msg = normalizeErrMessage(msg)
	if msg == "" {
		return ErrRec{}, false
	}
	return ErrRec{
		Sec:      sec,
		Hour:     sec - sec%3600,
		Level:    level,
		Category: errCategory(msg),
		Message:  msg,
	}, true
}

func normalizeErrMessage(msg string) string {
	msg = reConnID.ReplaceAllString(msg, "")
	msg = reIPv6.ReplaceAllString(msg, "IP6")
	msg = reIPv4.ReplaceAllString(msg, "IP")
	msg = strings.TrimSpace(msg)
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
}

func errCategory(msg string) string {
	switch {
	case strings.Contains(msg, "failed to read response"):
		return "read_response"
	case strings.Contains(msg, "failed to write response"):
		return "write_response"
	case strings.Contains(msg, "failed to write whole request"):
		return "write_request"
	case strings.Contains(msg, "failed to read http request"):
		return "read_request"
	case strings.Contains(msg, "failed to dial"), strings.Contains(msg, "dial tcp"):
		return "dial"
	case strings.Contains(msg, "failed to resolve"), strings.Contains(msg, "dns"):
		return "dns"
	case strings.Contains(msg, "tls"), strings.Contains(msg, "certificate"):
		return "tls"
	case strings.Contains(msg, "connection ends"):
		return "connection_ends"
	default:
		return "other"
	}
}

func zoneFromOffset(off int) *time.Location {
	return time.FixedZone(zoneName(off), off)
}

func zoneName(off int) string {
	if off == 0 {
		return "UTC"
	}
	sign := "+"
	if off < 0 {
		sign = "-"
		off = -off
	}
	h := off / 3600
	m := (off % 3600) / 60
	if m == 0 {
		return fmt.Sprintf("UTC%s%d", sign, h)
	}
	return fmt.Sprintf("UTC%s%d:%02d", sign, h, m)
}

// resolveLogZone 识别日志写入进程使用的时区。
// Xray 以进程本地时区写日志，可能与系统时区不同（例如日志为 UTC）。
// 通过文件最后一行时间与 mtime 的差值推断偏移；必要时回退到数据库缓存或系统时区。
func resolveLogZone(store *Store, logDir string) *time.Location {
	if off, ok := detectFreshLogZone(logDir); ok {
		if store != nil {
			_ = store.setMeta("log_zone", strconv.Itoa(off))
		}
		return zoneFromOffset(off)
	}
	if store != nil {
		if v, ok := store.metaValue("log_zone"); ok {
			if n, err := strconv.Atoi(v); err == nil {
				return zoneFromOffset(n)
			}
		}
	}
	return loadLogZone()
}

// detectFreshLogZone 仅在日志最近仍有写入时推断偏移，避免长时间空闲导致误判。
func detectFreshLogZone(logDir string) (int, bool) {
	for _, name := range []string{infoLogName, errorLogName} {
		path := filepath.Join(logDir, name)
		fi, err := os.Stat(path)
		if err != nil || fi.Size() == 0 {
			continue
		}
		if time.Since(fi.ModTime()) > 15*time.Minute {
			continue
		}
		if off, ok := detectZoneOffset(path, fi); ok {
			return off, true
		}
	}
	return 0, false
}

func detectZoneOffset(path string, fi os.FileInfo) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	const tail = 64 * 1024
	start := fi.Size() - tail
	if start < 0 {
		start = 0
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return 0, false
	}
	data, err := io.ReadAll(io.LimitReader(f, tail))
	if err != nil || len(data) == 0 {
		return 0, false
	}
	text := string(data)
	if text[len(text)-1] == '\n' {
		text = text[:len(text)-1]
	} else if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		text = text[:i] // 丢弃未写完的最后一行
	} else {
		return 0, false
	}
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		text = text[i+1:]
	}
	sec, ok := parseTsSec(text, time.UTC)
	if !ok {
		return 0, false
	}
	diff := sec - fi.ModTime().Unix()
	if diff < -18*3600 || diff > 18*3600 {
		return 0, false
	}
	// 对齐到 15 分钟，消除写入与 mtime 的秒级误差。
	off := int(math.Round(float64(diff)/900.0)) * 900
	return off, true
}

// loadLogZone 确定日志时间所在时区。OpenWrt 常以 /etc/TZ（如 CST-8）表示时区。
func loadLogZone() *time.Location {
	if tz := os.Getenv("TZ"); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	if b, err := os.ReadFile("/etc/TZ"); err == nil {
		if loc := parsePosixTZ(strings.TrimSpace(string(b))); loc != nil {
			return loc
		}
	}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		if loc, err := time.LoadLocation(strings.TrimSpace(string(b))); err == nil {
			return loc
		}
	}
	return time.Local
}

// parsePosixTZ 解析 "CST-8"、"UTC0"、"CST-8:30" 这类 POSIX 时区串。
func parsePosixTZ(s string) *time.Location {
	if s == "" {
		return nil
	}
	idx := strings.LastIndexAny(s, "+-")
	if idx <= 0 {
		if strings.EqualFold(s, "UTC") || strings.EqualFold(s, "GMT") {
			return time.UTC
		}
		return nil
	}
	name := s[:idx]
	num := s[idx:]
	sign := 1
	if num[0] == '-' {
		sign = -1
		num = num[1:]
	} else if num[0] == '+' {
		num = num[1:]
	}
	hh, mm := 0, 0
	parts := strings.SplitN(num, ":", 2)
	if len(parts) == 0 || parts[0] == "" {
		return nil
	}
	v, err := strconv.Atoi(parts[0])
	if err != nil {
		return nil
	}
	hh = v
	if len(parts) == 2 {
		m, err := strconv.Atoi(parts[1])
		if err != nil {
			return nil
		}
		mm = m
	}
	// POSIX: 本地时间 = UTC - offset，字段中的符号已包含在该 offset 中。
	offset := -(sign * (hh*3600 + mm*60))
	if name == "" {
		name = "LOCAL"
	}
	return time.FixedZone(name, offset)
}
