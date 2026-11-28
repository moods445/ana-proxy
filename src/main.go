package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const version = "1.0.0"

const (
	defaultLogDir    = "/tmp/xray"
	defaultDBPath    = "/root/xray/ana-proxy.db"
	defaultRetention = 3
	defaultDays      = 3
	defaultLimit     = 20
	defaultInterval  = 60 // 分钟
)

// opts 全部命令的短参数集合。
type opts struct {
	logDir     string
	dbPath     string
	config     string
	retention  int
	days       int
	limit      int
	interval   int
	port       int
	portSet    bool
	typ        string
	tzSpec     string
	domain     string
	noPrune    bool
	quiet      bool
	verbose    bool
	json       bool
	remove     bool
	keep       bool
	foreground bool
}

func (o *opts) register(fs *flag.FlagSet) {
	fs.StringVar(&o.logDir, "L", defaultLogDir, "日志目录")
	fs.StringVar(&o.dbPath, "b", defaultDBPath, "SQLite 数据库文件")
	fs.StringVar(&o.config, "c", defaultConfigPath, "配置文件")
	fs.IntVar(&o.retention, "r", defaultRetention, "日志保留天数")
	fs.IntVar(&o.days, "d", defaultDays, "统计天数")
	fs.IntVar(&o.limit, "l", defaultLimit, "排行/列表条数")
	fs.IntVar(&o.interval, "i", defaultInterval, "运行间隔（分钟）")
	fs.IntVar(&o.port, "p", 0, "HTTP 服务端口（默认 20000 以上随机端口）")
	fs.StringVar(&o.typ, "t", "all", "类型过滤: all|proxy|direct|block")
	fs.StringVar(&o.tzSpec, "z", "", "显示时区: UTC+8|UTC|local|auto")
	fs.StringVar(&o.domain, "u", "", "域名（direct/proxy 命令）")
	fs.BoolVar(&o.remove, "x", false, "移除域名规则（direct/proxy 命令）")
	fs.BoolVar(&o.keep, "k", false, "不重启 Xray（direct/proxy 命令）")
	fs.BoolVar(&o.noPrune, "n", false, "不清理日志（开发模式）")
	fs.BoolVar(&o.foreground, "f", false, "前台运行，不进入后台（serve）")
	fs.BoolVar(&o.quiet, "q", false, "安静模式，仅输出关键结果")
	fs.BoolVar(&o.verbose, "v", false, "详细输出")
	fs.BoolVar(&o.json, "j", false, "JSON 输出")
}

func main() {
	if len(os.Args) < 2 {
		// 默认：未安装服务则提示安装，已安装则显示访问地址
		if err := cmdDefault(); err != nil {
			fmt.Fprintf(os.Stderr, "错误: %v\n", err)
			os.Exit(1)
		}
		return
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	var err error
	switch cmd {
	case "serve":
		err = cmdServe(args, true)
	case "once":
		err = cmdOnce(args)
	case "run":
		err = cmdRun(args)
	case "report":
		err = cmdReport(args)
	case "domains":
		err = cmdDomains(args)
	case "direct":
		err = cmdRoute("direct", "direct", args)
	case "proxy":
		err = cmdRoute("proxy", "proxy", args)
	case "errors":
		err = cmdErrors(args)
	case "prune":
		err = cmdPrune(args)
	case "status":
		err = cmdStatus(args)
	case "tz":
		err = cmdTz(args)
	case "install":
		err = cmdInstall(args)
	case "uninstall":
		err = cmdUninstall(args)
	case "version", "-V", "--version":
		fmt.Printf("ana-proxy %s\n", version)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		os.Exit(1)
	}
}

// cmdDefault 无参数时的默认操作：未安装服务提示安装，已安装则显示访问地址。
func cmdDefault() error {
	o, err := parseOpts("ana-proxy", nil)
	if err != nil {
		return err
	}
	if !serviceInstalled() {
		fmt.Println("ana-proxy 服务尚未安装。")
		fmt.Println("请执行 ana-proxy install 安装并启动（开机自动运行网页服务）。")
		return nil
	}
	runtime, running, url := serviceState(o)
	if url == "" {
		fmt.Println("ana-proxy 服务已安装，但未找到服务端口配置，可重新执行 ana-proxy install。")
		return nil
	}
	if running {
		fmt.Printf("ana-proxy 服务运行中，访问地址: %s\n", url)
		if runtime.PID > 0 {
			fmt.Printf("PID %d\n", runtime.PID)
		}
		return nil
	}
	fmt.Printf("ana-proxy 服务已安装但未运行，访问地址: %s\n", url)
	fmt.Println("可执行 ana-proxy install 重新启动服务。")
	return nil
}

func usage() {
	fmt.Print(`ana-proxy ` + version + ` — Xray 日志统计分析

用法:
  ana-proxy                      默认：已安装服务则显示访问地址，未安装则提示安装
  ana-proxy <命令> [短参数]

命令:
  serve    启动内建 HTTP 服务（动态网页报告，默认转入后台）
  once     立即分析一次
  run      常驻运行，按间隔分析（不启动网页）
  report   终端查看统计报告
  domains  查看域名/主机排行
  direct   将域名加入直连规则
  proxy    将域名加入代理规则
  errors   查看错误统计
  prune    统计后清理超过保留天数的日志
  status   查看运行状态与读取进度
  tz       查看或设置显示时区
  install  安装开机自启动服务（procd）
  uninstall 停止并删除自启动服务
  version  显示版本
  help     显示帮助

通用短参数:
  -L 日志目录         默认 /tmp/xray
  -b SQLite 数据库    默认 /root/xray/ana-proxy.db
  -c 配置文件         默认 /root/xray/ana-proxy.conf
  -p HTTP 端口        默认 20000 以上随机端口（serve）
  -r 日志保留天数     默认 3
  -d 统计天数         默认 3
  -l 排行条数         默认 20
  -t 类型过滤         all|proxy|direct|block（domains）
  -z 显示时区         UTC+8|UTC|local|auto（tz）
  -u 域名             配合 direct/proxy 使用
  -x 移除域名规则     配合 direct/proxy 使用
  -k 不重启 Xray      配合 direct/proxy 使用
  -i 分析间隔分钟     默认 60
  -n 不清理日志       开发模式
  -f 前台运行         不进入后台（serve）
  -j JSON 输出
  -q 安静模式
  -v 详细输出

示例:
  ana-proxy                      # 未安装提示安装；已安装显示访问地址
  ana-proxy install              # 安装开机自启服务
  ana-proxy serve -p 9000        # 指定端口，后台启动
  ana-proxy serve -f             # 前台运行（调试或 procd 托管）
  ana-proxy once -n              # 只统计，不删日志
  ana-proxy report -d 3 -l 30    # 终端查看最近三天 Top30
  ana-proxy domains -t proxy     # 代理域名排行
  ana-proxy direct -u example.com   # example.com 走直连
  ana-proxy proxy  -u example.com   # example.com 走代理
  ana-proxy direct -u example.com -x  # 移除直连规则
  ana-proxy errors -l 10         # 错误 Top10
  ana-proxy status
  ana-proxy tz -z UTC+8          # 显示时区设为 UTC+8（持久化）
  ana-proxy install              # 开机自动启动网页服务
  ana-proxy uninstall            # 停止并删除自启动服务
`)
}

func parseOpts(name string, args []string) (*opts, error) {
	o := &opts{}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	o.register(fs)
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("多余的参数: %v", fs.Args())
	}
	if o.retention <= 0 {
		o.retention = defaultRetention
	}
	if o.days <= 0 {
		o.days = defaultDays
	}
	if o.limit <= 0 {
		o.limit = defaultLimit
	}
	if o.interval <= 0 {
		o.interval = defaultInterval
	}
	if o.port < 0 || o.port > 65535 {
		return nil, fmt.Errorf("无效端口: %d", o.port)
	}
	if o.port == 0 {
		o.port = randomPort()
	} else {
		o.portSet = true
	}
	return o, nil
}

func cmdOnce(args []string) error {
	o, err := parseOpts("once", args)
	if err != nil {
		return err
	}
	store, err := openStore(o.dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	lock, err := acquireLock(o.dbPath)
	if err != nil {
		return err
	}
	defer releaseLock(lock)

	logLoc := resolveLogZone(store, o.logDir)
	a := newAnalyzer(store, o.logDir, logLoc, o.verbose)
	res, err := a.Analyze(time.Duration(o.retention)*24*time.Hour, !o.noPrune, time.Now())
	if err != nil {
		return err
	}
	if o.json {
		b, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	if !o.quiet {
		fmt.Printf("分析完成: info %s 行, error %s 行, 请求 %s (proxy %s, direct %s, block %s)\n",
			fmtNum(res.InfoLines), fmtNum(res.ErrLines), fmtNum(res.Requests),
			fmtNum(res.Proxy), fmtNum(res.Direct), fmtNum(res.Block))
		if o.noPrune {
			fmt.Println("已跳过日志清理（-n）")
		} else {
			fmt.Printf("清理过期日志: %s 字节\n", fmtNum(res.Pruned))
		}
		fmt.Printf("网页报告: 运行 ana-proxy serve 启动网页服务，地址 http://%s:<端口>/\n", lanIP())
	}
	return nil
}

func cmdPrune(args []string) error {
	o, err := parseOpts("prune", args)
	if err != nil {
		return err
	}
	store, err := openStore(o.dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	lock, err := acquireLock(o.dbPath)
	if err != nil {
		return err
	}
	defer releaseLock(lock)

	logLoc := resolveLogZone(store, o.logDir)
	a := newAnalyzer(store, o.logDir, logLoc, o.verbose)
	res, err := a.Analyze(time.Duration(o.retention)*24*time.Hour, true, time.Now())
	if err != nil {
		return err
	}
	if !o.quiet {
		fmt.Printf("统计完成: info %s 行, error %s 行, 请求 %s\n",
			fmtNum(res.InfoLines), fmtNum(res.ErrLines), fmtNum(res.Requests))
		fmt.Printf("清理过期日志: %s 字节\n", fmtNum(res.Pruned))
		for _, f := range res.Files {
			if f.PrunedBytes > 0 {
				fmt.Printf("  %s: 删除 %s 行 / %s 字节\n", filepath.Base(f.Path),
					fmtNum(f.PrunedLines), fmtNum(f.PrunedBytes))
			}
		}
	}
	return nil
}

func cmdReport(args []string) error {
	o, err := parseOpts("report", args)
	if err != nil {
		return err
	}
	store, err := openStore(o.dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	logLoc := resolveLogZone(store, o.logDir)
	dispLoc := displayZone(loadConfig(o.config), logLoc)
	rd, err := buildReport(store, o.logDir, o.days, o.limit, time.Now())
	if err != nil {
		return err
	}
	if o.json {
		b, err := reportJSON(rd)
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	md := renderMarkdown(rd, dispLoc)
	fmt.Print(md)
	return nil
}

func cmdDomains(args []string) error {
	o, err := parseOpts("domains", args)
	if err != nil {
		return err
	}
	sortBy := "total"
	switch o.typ {
	case "all", "":
		sortBy = "total"
	case "proxy", "direct", "block":
		sortBy = o.typ
	default:
		return fmt.Errorf("无效的 -t 值: %s（可选 all|proxy|direct|block）", o.typ)
	}
	store, err := openStore(o.dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	startHour := truncHour(time.Now().Add(-time.Duration(o.days) * 24 * time.Hour))
	hosts, err := store.TopHosts(startHour, sortBy, o.limit)
	if err != nil {
		return err
	}
	switch o.typ {
	case "proxy":
		hosts = filterHosts(hosts, func(h HostStat) bool { return h.Proxy > 0 })
	case "direct":
		hosts = filterHosts(hosts, func(h HostStat) bool { return h.Direct > 0 })
	case "block":
		hosts = filterHosts(hosts, func(h HostStat) bool { return h.Block > 0 })
	}
	if o.json {
		b, err := json.MarshalIndent(hosts, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	printHosts(hosts)
	return nil
}

func cmdErrors(args []string) error {
	o, err := parseOpts("errors", args)
	if err != nil {
		return err
	}
	store, err := openStore(o.dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	startHour := truncHour(time.Now().Add(-time.Duration(o.days) * 24 * time.Hour))
	cats, err := store.ErrorCategories(startHour)
	if err != nil {
		return err
	}
	errs, err := store.TopErrors(startHour, o.limit)
	if err != nil {
		return err
	}
	if o.json {
		b, err := json.MarshalIndent(map[string]any{"categories": cats, "errors": errs}, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	printErrors(cats, errs)
	return nil
}

func cmdStatus(args []string) error {
	o, err := parseOpts("status", args)
	if err != nil {
		return err
	}
	store, err := openStore(o.dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	logLoc := resolveLogZone(store, o.logDir)
	dispLoc := displayZone(loadConfig(o.config), logLoc)
	states, err := store.AllLogStates()
	if err != nil {
		return err
	}
	runs, err := store.LastRuns(5)
	if err != nil {
		return err
	}
	hostRows, errRows, err := store.RowCounts()
	if err != nil {
		return err
	}
	runtime, running, url := serviceState(o)
	if o.json {
		payload := map[string]any{
			"db_path":    o.dbPath,
			"db_size":    store.SizeBytes(),
			"log_dir":    o.logDir,
			"service":    serviceInstalled(),
			"running":    running,
			"pid":        runtime.PID,
			"port":       runtime.Port,
			"url":        url,
			"host_rows":  hostRows,
			"error_rows": errRows,
			"logs":       states,
			"runs":       runs,
		}
		b, _ := json.MarshalIndent(payload, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("数据库: %s (%.1f MiB)\n", o.dbPath, float64(store.SizeBytes())/1024/1024)
	fmt.Printf("日志目录: %s\n", o.logDir)
	fmt.Printf("显示时区: %s（日志时区 %s，配置 %s）\n", dispLoc.String(), logLoc.String(), o.config)
	switch {
	case running && runtime.PID > 0:
		fmt.Printf("网页服务: 运行中（PID %d，启动于 %s）%s\n", runtime.PID,
			time.Unix(runtime.StartedAt, 0).In(dispLoc).Format("2006-01-02 15:04:05"), url)
	case running:
		fmt.Printf("网页服务: 运行中 %s（端口来自服务脚本，重启服务后可显示进程信息）\n", url)
	case serviceInstalled():
		fmt.Printf("网页服务: 已安装但未检测到运行中的进程（端口 %d），可重新执行 ana-proxy install\n", servicePort())
	default:
		fmt.Printf("网页服务: 未运行（ana-proxy serve 后台启动，ana-proxy install 开机自启）\n")
	}
	fmt.Printf("聚合记录: 访问 %s 条, 错误 %s 条\n", fmtNum(hostRows), fmtNum(errRows))
	fmt.Println("读取进度:")
	if len(states) == 0 {
		fmt.Println("  (尚未分析)")
	}
	for _, st := range states {
		size := st.Size
		behind := int64(0)
		if fi, err := os.Stat(st.Path); err == nil {
			size = fi.Size()
			behind = size - st.Offset
			if behind < 0 {
				behind = 0
			}
		}
		fmt.Printf("  %s: offset %s / size %s, 待分析 %s 字节, 更新于 %s\n",
			filepath.Base(st.Path), fmtNum(st.Offset), fmtNum(size), fmtNum(behind),
			time.Unix(st.Updated, 0).In(dispLoc).Format("2006-01-02 15:04:05"))
	}
	fmt.Println("最近分析:")
	for _, r := range runs {
		fmt.Printf("  #%d %s 完成, info %s 行, 请求 %s (proxy %s/direct %s/block %s), 清理 %s 字节\n",
			r.ID, time.Unix(r.FinishedAt, 0).In(dispLoc).Format("2006-01-02 15:04:05"),
			fmtNum(r.InfoLines), fmtNum(r.Requests), fmtNum(r.Proxy), fmtNum(r.Direct),
			fmtNum(r.Block), fmtNum(r.PrunedBytes))
	}
	return nil
}

func cmdTz(args []string) error {
	o, err := parseOpts("tz", args)
	if err != nil {
		return err
	}
	cfg := loadConfig(o.config)
	if o.tzSpec == "" {
		spec := cfg.Timezone
		if spec == "" {
			spec = "auto"
		}
		logLoc := resolveLogZone(nil, o.logDir)
		dispLoc := displayZone(cfg, logLoc)
		fmt.Printf("配置文件: %s\n配置: %s\n显示时区: %s\n", o.config, spec, dispLoc.String())
		return nil
	}
	if strings.EqualFold(o.tzSpec, "auto") {
		cfg.Timezone = ""
	} else {
		if _, ok := parseZoneSpec(o.tzSpec); !ok {
			return fmt.Errorf("无效的时区: %s（示例: UTC+8、UTC、local、auto）", o.tzSpec)
		}
		cfg.Timezone = o.tzSpec
	}
	if err := saveConfig(o.config, cfg); err != nil {
		return err
	}
	spec := cfg.Timezone
	if spec == "" {
		spec = "auto"
	}
	fmt.Printf("显示时区已设置为 %s，配置写入 %s（重启后仍然生效）\n", spec, o.config)
	return nil
}

func cmdRun(args []string) error {
	o, err := parseOpts("run", args)
	if err != nil {
		return err
	}
	store, err := openStore(o.dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	interval := time.Duration(o.interval) * time.Minute
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	if !o.quiet {
		fmt.Printf("ana-proxy 已启动: 每 %d 分钟分析一次, 日志 %s, 数据库 %s\n", o.interval, o.logDir, o.dbPath)
	}

	for {
		analyzeWithLock(store, o.logDir, o.retention, !o.noPrune, o.quiet, o.verbose)
		next := time.Now().Truncate(interval).Add(interval)
		wait := time.Until(next)
		if wait < time.Second {
			wait = time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-sig:
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}
