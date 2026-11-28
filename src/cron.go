package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const (
	cronFile       = "/etc/crontabs/root"
	initScriptPath = "/etc/init.d/ana-proxy"
)

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !strings.ContainsAny(s, " \t'\"$&|;<>()[]{}*?~\\") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// isOurCronLine 判断是否为旧版程序写入的定时任务行。
func isOurCronLine(line string) bool {
	return strings.Contains(line, "ana-proxy") && strings.Contains(line, " once")
}

func filterCrontab(content string) (string, int) {
	lines := strings.Split(content, "\n")
	out := make([]string, 0, len(lines))
	removed := 0
	for _, ln := range lines {
		if isOurCronLine(ln) {
			removed++
			continue
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n"), removed
}

func readCrontab() (string, error) {
	b, err := os.ReadFile(cronFile)
	if os.IsNotExist(err) {
		return "", nil
	}
	return string(b), err
}

func writeCrontab(content string) error {
	return os.WriteFile(cronFile, []byte(content), 0o600)
}

// reloadCron 让 cron 立即感知 crontab 变更（尽力而为）。
func reloadCron() {
	if _, err := os.Stat("/etc/init.d/cron"); err != nil {
		return
	}
	_, _ = exec.Command("/etc/init.d/cron", "restart").CombinedOutput()
}

func serviceInstalled() bool {
	_, err := os.Stat(initScriptPath)
	return err == nil
}

func runInit(action string) error {
	out, err := exec.Command(initScriptPath, action).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s 失败: %s", initScriptPath, action, strings.TrimSpace(string(out)))
	}
	return nil
}

// cmdInstall 安装 procd 自启动服务：开机运行内建 HTTP 服务并每小时统计。
func cmdInstall(args []string) error {
	o, err := parseOpts("install", args)
	if err != nil {
		return err
	}
	if _, err := os.Stat("/etc/rc.common"); err != nil {
		return fmt.Errorf("当前系统不支持 procd（缺少 /etc/rc.common）")
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取程序路径失败: %w", err)
	}
	// 未指定 -p 时沿用已安装服务的端口，保证重新部署后访问地址不变。
	port := o.port
	if !o.portSet {
		if p := servicePort(); p > 0 {
			port = p
		}
	}
	script := fmt.Sprintf(`#!/bin/sh /etc/rc.common

USE_PROCD=1
START=95

start_service() {
	procd_open_instance
	procd_set_param command %s serve -f -q -p %d -L %s -b %s -c %s -r %d -d %d -l %d -i %d
	procd_set_param respawn
	procd_set_param stdout 1
	procd_set_param stderr 1
	procd_close_instance
}
`, shellQuote(exe), port, shellQuote(o.logDir), shellQuote(o.dbPath), shellQuote(o.config),
		o.retention, o.days, o.limit, o.interval)
	if err := os.WriteFile(initScriptPath, []byte(script), 0o755); err != nil {
		return err
	}
	// 清理旧版本写入的 cron 任务，避免重复分析。
	if content, err := readCrontab(); err == nil {
		if nc, removed := filterCrontab(content); removed > 0 {
			if err := writeCrontab(nc); err == nil {
				reloadCron()
			}
		}
	}
	if err := runInit("enable"); err != nil {
		return err
	}
	_ = runInit("stop")
	if err := runInit("start"); err != nil {
		return err
	}
	if !o.quiet {
		fmt.Printf("已安装自启动服务: %s\n", initScriptPath)
		fmt.Printf("浏览器访问: http://%s:%d/\n", lanIP(), port)
		fmt.Printf("每 %d 分钟自动统计一次，重启后自动启动\n", o.interval)
	}
	return nil
}

func cmdUninstall(args []string) error {
	o, err := parseOpts("uninstall", args)
	if err != nil {
		return err
	}
	removed := false
	if serviceInstalled() {
		_ = runInit("stop")
		_ = runInit("disable")
		if err := os.Remove(initScriptPath); err == nil {
			removed = true
		}
	}
	if content, err := readCrontab(); err == nil {
		if nc, n := filterCrontab(content); n > 0 {
			if err := writeCrontab(nc); err == nil {
				reloadCron()
				removed = true
			}
		}
	}
	if !o.quiet {
		if removed {
			fmt.Println("已停止并删除自启动服务")
		} else {
			fmt.Println("未发现已安装的服务")
		}
	}
	return nil
}

// servicePort 从 init 脚本中解析端口，供 status 展示。
func servicePort() int {
	b, err := os.ReadFile(initScriptPath)
	if err != nil {
		return 0
	}
	return parseServicePort(string(b))
}

// parseServicePort 从服务脚本内容中解析 -p 端口。
func parseServicePort(content string) int {
	fields := strings.Fields(content)
	for i, f := range fields {
		if f == "-p" && i+1 < len(fields) {
			if n, err := strconv.Atoi(fields[i+1]); err == nil {
				return n
			}
		}
	}
	return 0
}

// serviceState 返回网页服务地址与运行状态：优先运行中实例的实际端口，其次 procd 脚本中的端口。
func serviceState(o *opts) (st runtimeState, running bool, url string) {
	if live, ok := liveRuntimeState(o.dbPath); ok {
		return live, true, fmt.Sprintf("http://%s:%d/", lanIP(), live.Port)
	}
	if p := servicePort(); p > 0 {
		url = fmt.Sprintf("http://%s:%d/", lanIP(), p)
		return runtimeState{Port: p}, portListening(p), url
	}
	return runtimeState{}, false, ""
}
