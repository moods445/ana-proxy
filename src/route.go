package main

import (
	"bytes"
	"encoding/json"
	"fmt"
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

// normalizeDomain 将用户输入规范为域名，返回用于 Xray 的 domain: 条目。
func normalizeDomain(s string) (string, error) {
	d := strings.TrimSpace(strings.ToLower(s))
	if i := strings.Index(d, "://"); i >= 0 {
		d = d[i+3:]
	}
	d = strings.TrimPrefix(d, "//")
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	d = strings.TrimSuffix(d, ".")
	d = strings.TrimPrefix(d, "domain:")
	if d == "" {
		return "", fmt.Errorf("域名不能为空")
	}
	for _, r := range d {
		if r <= ' ' || r == '"' || r == '\\' || r == '\'' || r == '|' {
			return "", fmt.Errorf("域名包含非法字符: %s", s)
		}
	}
	if !strings.Contains(d, ".") && d != "localhost" {
		return "", fmt.Errorf("不是有效域名: %s", s)
	}
	return "domain:" + d, nil
}

func isManagedRule(r map[string]any, tag string) bool {
	if len(r) != 3 {
		return false
	}
	if t, _ := r["type"].(string); t != "field" {
		return false
	}
	if ot, _ := r["outboundTag"].(string); ot != tag {
		return false
	}
	domains, ok := r["domain"].([]any)
	if !ok || len(domains) == 0 {
		return false
	}
	for _, d := range domains {
		s, ok := d.(string)
		if !ok || !strings.HasPrefix(s, "domain:") {
			return false
		}
	}
	return true
}

// removeDomainFromRules 删除所有规则中的指定域名，返回是否删除过。
func removeDomainFromRules(rules []any, entry string) ([]any, bool) {
	var out []any
	removed := false
	for _, item := range rules {
		rule, ok := item.(map[string]any)
		if !ok {
			out = append(out, item)
			continue
		}
		domains, ok := rule["domain"].([]any)
		if !ok {
			out = append(out, item)
			continue
		}
		kept := make([]any, 0, len(domains))
		for _, d := range domains {
			if s, ok := d.(string); ok && s == entry {
				removed = true
				continue
			}
			kept = append(kept, d)
		}
		if len(kept) == len(domains) {
			out = append(out, item)
			continue
		}
		if len(kept) == 0 {
			delete(rule, "domain")
			if onlyRouteKeys(rule) {
				removed = true
				continue // 空规则会导致所有流量命中，直接移除
			}
		} else {
			rule["domain"] = kept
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

// applyDomainRule 将域名加入 direct/proxy 规则（remove=true 时移除）。
// 返回配置是否需要写回。
func applyDomainRule(cfg map[string]any, domain, tag string, remove bool) (bool, error) {
	if !outboundExists(cfg, tag) {
		return false, fmt.Errorf("配置中不存在 outboundTag=%s", tag)
	}
	entry, err := normalizeDomain(domain)
	if err != nil {
		return false, err
	}
	rules, err := xrayRules(cfg)
	if err != nil {
		return false, err
	}

	if remove {
		newRules, removed := removeDomainFromRules(rules, entry)
		if !removed {
			return false, nil
		}
		setRules(cfg, newRules)
		return true, nil
	}

	// 先清理其它规则中的同名条目，避免冲突。
	rules, _ = removeDomainFromRules(rules, entry)
	// 确保置顶规则（最高优先级）包含该域名。
	if len(rules) > 0 {
		if top, ok := rules[0].(map[string]any); ok && isManagedRule(top, tag) {
			domains := top["domain"].([]any)
			domains = append(domains, entry)
			top["domain"] = domains
			setRules(cfg, rules)
			return true, nil
		}
	}
	newRule := map[string]any{
		"type":        "field",
		"domain":      []any{entry},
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
	entry, _ := normalizeDomain(o.domain)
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
