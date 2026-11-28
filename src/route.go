package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	xrayConfigPath = "/root/xray/config.json"
	xrayBinaryPath = "/root/xray/xray"
	xrayBackupPath = "/root/xray/config.json.ana-bak"
)

// loadXrayConfig 读取 Xray 配置，保留数字原始精度。
func loadXrayConfig(path string) (map[string]any, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var cfg map[string]any
	if err := dec.Decode(&cfg); err != nil {
		return nil, raw, fmt.Errorf("解析 Xray 配置失败: %w", err)
	}
	return cfg, raw, nil
}

func xrayRules(cfg map[string]any) ([]any, error) {
	routing, ok := cfg["routing"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("配置中缺少 routing")
	}
	rules, ok := routing["rules"].([]any)
	if !ok {
		return nil, fmt.Errorf("配置中缺少 routing.rules")
	}
	return rules, nil
}

func outboundExists(cfg map[string]any, tag string) bool {
	outbounds, _ := cfg["outbounds"].([]any)
	for _, o := range outbounds {
		m, ok := o.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := m["tag"].(string); t == tag {
			return true
		}
	}
	return false
}

// normalizeTarget 将用户输入规范为 Xray 规则条目，返回规则字段名（domain/ip）与条目值。
func normalizeTarget(s string) (field, entry string, err error) {
	d := strings.TrimSpace(strings.ToLower(s))
	if i := strings.Index(d, "://"); i >= 0 {
		d = d[i+3:]
	}
	d = strings.TrimPrefix(d, "//")
	if strings.HasPrefix(d, "[") {
		if j := strings.IndexByte(d, ']'); j > 0 {
			d = d[1:j]
		}
	}
	// CIDR 需要在去掉路径前判断，避免 "/24" 被当作路径截断。
	if _, ipnet, err := net.ParseCIDR(d); err == nil {
		return "ip", ipnet.String(), nil
	}
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	d = strings.TrimSuffix(d, ".")
	if ip := net.ParseIP(d); ip != nil {
		return "ip", ipEntry(ip), nil
	}
	// 兼容 host:port 形式；仅当端口为数字时才截断，避免误伤 domain: 前缀。
	if h, p, ok := strings.Cut(d, ":"); ok && p != "" {
		if n, err := strconv.Atoi(p); err == nil && n >= 0 && n <= 65535 {
			if ip := net.ParseIP(h); ip != nil {
				return "ip", ipEntry(ip), nil
			}
			d = h
		}
	}
	d = strings.TrimPrefix(d, "domain:")
	if d == "" {
		return "", "", fmt.Errorf("域名或 IP 不能为空")
	}
	for _, r := range d {
		if r <= ' ' || r == '"' || r == '\\' || r == '\'' || r == '|' || r == ':' {
			return "", "", fmt.Errorf("域名包含非法字符: %s", s)
		}
	}
	if !strings.Contains(d, ".") && d != "localhost" {
		return "", "", fmt.Errorf("不是有效域名或 IP: %s", s)
	}
	return "domain", "domain:" + d, nil
}

func ipEntry(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return v4.String() + "/32"
	}
	return ip.String() + "/128"
}

func isIPEntry(s string) bool {
	_, _, err := net.ParseCIDR(s)
	return err == nil
}

func isManagedRule(r map[string]any, tag, field string) bool {
	if len(r) != 3 {
		return false
	}
	if t, _ := r["type"].(string); t != "field" {
		return false
	}
	if ot, _ := r["outboundTag"].(string); ot != tag {
		return false
	}
	items, ok := r[field].([]any)
	if !ok || len(items) == 0 {
		return false
	}
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return false
		}
		if field == "domain" {
			if !strings.HasPrefix(s, "domain:") {
				return false
			}
		} else if !isIPEntry(s) {
			return false
		}
	}
	return true
}

func containsEntry(list []any, entry string) bool {
	for _, item := range list {
		if s, ok := item.(string); ok && s == entry {
			return true
		}
	}
	return false
}

// countEntry 统计该条目在所有规则指定字段中出现的次数。
func countEntry(rules []any, field, entry string) int {
	n := 0
	for _, item := range rules {
		rule, ok := item.(map[string]any)
		if !ok {
			continue
		}
		list, _ := rule[field].([]any)
		for _, v := range list {
			if s, ok := v.(string); ok && s == entry {
				n++
			}
		}
	}
	return n
}

// removeEntryFromRules 删除所有规则指定字段中的条目，返回是否删除过。
func removeEntryFromRules(rules []any, field, entry string) ([]any, bool) {
	var out []any
	removed := false
	for _, item := range rules {
		rule, ok := item.(map[string]any)
		if !ok {
			out = append(out, item)
			continue
		}
		list, ok := rule[field].([]any)
		if !ok {
			out = append(out, item)
			continue
		}
		kept := make([]any, 0, len(list))
		for _, v := range list {
			if s, ok := v.(string); ok && s == entry {
				removed = true
				continue
			}
			kept = append(kept, v)
		}
		if len(kept) == len(list) {
			out = append(out, item)
			continue
		}
		if len(kept) == 0 {
			delete(rule, field)
			if onlyRouteKeys(rule) {
				removed = true
				continue // 空规则会导致所有流量命中，直接移除
			}
		} else {
			rule[field] = kept
		}
		out = append(out, rule)
	}
	return out, removed
}

// onlyRouteKeys 判断规则除 type/outboundTag 外是否已无任何匹配条件。
func onlyRouteKeys(rule map[string]any) bool {
	for k := range rule {
		if k != "type" && k != "outboundTag" {
			return false
		}
	}
	return true
}

// applyDomainRule 将域名或 IP 加入 direct/proxy 规则（remove=true 时移除）。
// 返回配置是否需要写回。
func applyDomainRule(cfg map[string]any, target, tag string, remove bool) (bool, error) {
	field, entry, err := normalizeTarget(target)
	if err != nil {
		return false, err
	}
	if !outboundExists(cfg, tag) {
		return false, fmt.Errorf("配置中不存在 outboundTag=%s", tag)
	}
	rules, err := xrayRules(cfg)
	if err != nil {
		return false, err
	}

	if remove {
		newRules, removed := removeEntryFromRules(rules, field, entry)
		if !removed {
			return false, nil
		}
		setRules(cfg, newRules)
		return true, nil
	}

	// 已在置顶的同类型规则中且无重复，无需修改。
	if len(rules) > 0 {
		if top, ok := rules[0].(map[string]any); ok && isManagedRule(top, tag, field) {
			if containsEntry(top[field].([]any), entry) && countEntry(rules, field, entry) == 1 {
				return false, nil
			}
		}
	}

	// 先清理其它规则中的同名条目，避免冲突。
	rules, _ = removeEntryFromRules(rules, field, entry)
	// 确保置顶规则（最高优先级）包含该条目。
	if len(rules) > 0 {
		if top, ok := rules[0].(map[string]any); ok && isManagedRule(top, tag, field) {
			list := top[field].([]any)
			list = append(list, entry)
			top[field] = list
			setRules(cfg, rules)
			return true, nil
		}
	}
	newRule := map[string]any{
		"type":        "field",
		field:         []any{entry},
		"outboundTag": tag,
	}
	setRules(cfg, append([]any{newRule}, rules...))
	return true, nil
}

func setRules(cfg map[string]any, rules []any) {
	routing, _ := cfg["routing"].(map[string]any)
	if routing == nil {
		routing = map[string]any{}
		cfg["routing"] = routing
	}
	routing["rules"] = rules
}

func writeXrayConfig(path string, cfg map[string]any) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".ana-tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func xrayBinaryExists() bool {
	_, err := os.Stat(xrayBinaryPath)
	return err == nil
}

func testXrayConfig(cfgPath string) error {
	if _, err := os.Stat(xrayBinaryPath); err != nil {
		return nil // 没有二进制时跳过校验
	}
	cmd := exec.Command(xrayBinaryPath, "run", "-test", "-c", cfgPath)
	cmd.Dir = filepath.Dir(cfgPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("配置校验失败: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// xrayPIDs 查找正在运行的 Xray 进程。
func xrayPIDs() []int {
	var pids []int
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil || len(b) == 0 {
			continue
		}
		parts := strings.Split(string(b), "\x00")
		if len(parts) < 2 || filepath.Base(parts[0]) != "xray" {
			continue
		}
		for _, p := range parts[1:] {
			if p == "run" {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}

func stopXray() error {
	for _, pid := range xrayPIDs() {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(xrayPIDs()) == 0 {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, pid := range xrayPIDs() {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(xrayPIDs()); n > 0 {
		return fmt.Errorf("无法停止旧的 Xray 进程（剩余 %d 个）", n)
	}
	return nil
}

// startXray 以独立会话启动 Xray，避免 SSH/父进程退出时被信号终止。
func startXray() error {
	if _, err := os.Stat(xrayBinaryPath); err != nil {
		return fmt.Errorf("未找到 Xray: %s", xrayBinaryPath)
	}
	logPath := filepath.Join(filepath.Dir(xrayConfigPath), "nohup.out")
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command(xrayBinaryPath, "run", xrayConfigPath)
	cmd.Dir = filepath.Dir(xrayConfigPath)
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	time.Sleep(600 * time.Millisecond)
	if err := syscall.Kill(pid, 0); err != nil {
		return fmt.Errorf("Xray 启动后退出，请查看 %s", logPath)
	}
	return nil
}

func restartXray() error {
	if err := stopXray(); err != nil {
		return err
	}
	return startXray()
}

func cmdRoute(tag, cmdName string, args []string) error {
	o, err := parseOpts(cmdName, args)
	if err != nil {
		return err
	}
	if strings.TrimSpace(o.domain) == "" {
		return fmt.Errorf("请用 -u 指定域名，例如: ana-proxy %s -u example.com", cmdName)
	}
	cfg, raw, err := loadXrayConfig(xrayConfigPath)
	if err != nil {
		return err
	}
	changed, err := applyDomainRule(cfg, o.domain, tag, o.remove)
	if err != nil {
		return err
	}
	label := "直连"
	if tag == "proxy" {
		label = "代理"
	}
	_, entry, _ := normalizeTarget(o.domain)
	name := strings.TrimPrefix(entry, "domain:")
	if !changed {
		if o.remove {
			fmt.Printf("%s 不在%s规则中，未做修改\n", name, label)
		} else {
			fmt.Printf("%s 已在%s规则中，未做修改\n", name, label)
		}
		return nil
	}

	// 备份原配置后写入，并做配置校验；失败则回滚。
	if err := os.WriteFile(xrayBackupPath, raw, 0o644); err != nil {
		return fmt.Errorf("备份配置失败: %w", err)
	}
	if err := writeXrayConfig(xrayConfigPath, cfg); err != nil {
		return err
	}
	if err := testXrayConfig(xrayConfigPath); err != nil {
		_ = os.WriteFile(xrayConfigPath, raw, 0o644)
		return err
	}

	action := "加入"
	if o.remove {
		action = "移出"
	}
	if !o.keep {
		if err := restartXray(); err != nil {
			return err
		}
	}
	if !o.quiet {
		fmt.Printf("已将 %s %s%s规则（%s）\n", name, action, label, xrayConfigPath)
		if o.keep {
			fmt.Println("已跳过重启（-k），配置将在下次重启 Xray 后生效")
		} else {
			fmt.Println("Xray 已重启，规则立即生效")
		}
	}
	return nil
}
