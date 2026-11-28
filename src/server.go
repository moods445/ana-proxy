package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	minPort = 20001 // 自动选择端口的下界（20000 以上）
	maxPort = 65535
)

// randomPort 返回 [minPort, maxPort] 内的随机端口。
func randomPort() int {
	return minPort + rand.IntN(maxPort-minPort+1)
}

// listenWithRetry 监听端口。自动选择端口时若被占用，最多重试 3 次随机端口。
func listenWithRetry(port int, explicit bool) (net.Listener, int, error) {
	const maxRetries = 3
	tryPort := port
	retries := 0
	var lastErr error
	for {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", tryPort))
		if err == nil {
			return ln, tryPort, nil
		}
		lastErr = err
		if explicit || retries >= maxRetries {
			break
		}
		retries++
		tryPort = randomPort()
	}
	return nil, tryPort, fmt.Errorf("端口 %d 监听失败（已重试 %d 次）: %w", tryPort, retries, lastErr)
}

// portAvailable 尝试监听端口，确认当前无人占用。
func portAvailable(port int) bool {
	if port <= 0 || port > 65535 {
		return false
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// freePort 在自动选端口范围内找出一个空闲端口。
func freePort() (int, bool) {
	for i := 0; i < 10; i++ {
		if p := randomPort(); portAvailable(p) {
			return p, true
		}
	}
	return 0, false
}

// lanIP 自动选择路由器的局域网 IPv4 地址。
func lanIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	fallback := ""
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipnet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() {
				continue
			}
			if ip4.IsPrivate() {
				return ip4.String()
			}
			if fallback == "" {
				fallback = ip4.String()
			}
		}
	}
	if fallback != "" {
		return fallback
	}
	return "127.0.0.1"
}

type reportServer struct {
	store     *Store
	logDir    string
	cfgPath   string
	logLoc    *time.Location
	xrayPath  string
	restart   func() error
	validate  func(string) error
	routeMu   sync.Mutex
	pruneMu   sync.Mutex
	retention int
	noPrune   bool
}

// autoPruneOn 返回当前是否应在统计后自动清理过期日志。
func (s *reportServer) autoPruneOn() bool {
	if s.noPrune {
		return false
	}
	return autoPruneEnabled(loadConfig(s.cfgPath))
}

func (s *reportServer) retentionDays() int {
	if s.retention <= 0 {
		return defaultRetention
	}
	return s.retention
}

func (s *reportServer) zone() *time.Location {
	return displayZone(loadConfig(s.cfgPath), s.logLoc)
}

func (s *reportServer) query(r *http.Request) (int, int) {
	days, limit := defaultDays, defaultLimit
	if v := r.URL.Query().Get("d"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 90 {
			days = n
		}
	}
	if v := r.URL.Query().Get("l"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	return days, limit
}

func (s *reportServer) handleHTML(w http.ResponseWriter, r *http.Request) {
	days, limit := s.query(r)
	rd, err := buildReport(s.store, s.logDir, days, limit, time.Now())
	if err != nil {
		http.Error(w, "统计失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	rd.Retention = s.retentionDays()
	rd.AutoPrune = s.autoPruneOn()
	markHostRules(rd, s.xrayPath)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(renderHTML(rd, s.zone())))
}

func (s *reportServer) handleJSON(w http.ResponseWriter, r *http.Request) {
	days, limit := s.query(r)
	rd, err := buildReport(s.store, s.logDir, days, limit, time.Now())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	rd.Retention = s.retentionDays()
	rd.AutoPrune = s.autoPruneOn()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	b, err := json.MarshalIndent(rd, "", "  ")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(b)
}

type routeRequest struct {
	Target string `json:"target"`
	Tag    string `json:"tag"`
	Remove bool   `json:"remove"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// handleRoute 将页面提交的域名/IP 一键加入直连、代理或禁止连接规则。
func (s *reportServer) handleRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 POST"})
		return
	}
	var req routeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求解析失败: " + err.Error()})
		return
	}
	tag := strings.TrimSpace(req.Tag)
	if tag != "direct" && tag != "proxy" && tag != "block" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "tag 只能是 direct、proxy 或 block"})
		return
	}
	label := "直连"
	switch tag {
	case "proxy":
		label = "代理"
	case "block":
		label = "禁止连接"
	}

	path := s.xrayPath
	if path == "" {
		path = xrayConfigPath
	}

	s.routeMu.Lock()
	defer s.routeMu.Unlock()

	cfg, raw, err := loadXrayConfig(path)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	changed, err := applyDomainRule(cfg, req.Target, tag, req.Remove)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_, entry, _ := normalizeTarget(req.Target)
	name := strings.TrimPrefix(entry, "domain:")
	if !changed {
		msg := name + " 已在" + label + "规则中"
		if req.Remove {
			msg = name + " 不在" + label + "规则中"
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "changed": false, "message": msg})
		return
	}

	// 备份原配置后写入并校验，失败则回滚。
	if err := os.WriteFile(path+".ana-bak", raw, 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "备份配置失败: " + err.Error()})
		return
	}
	if err := writeXrayConfig(path, cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "写入配置失败: " + err.Error()})
		return
	}
	validate := s.validate
	if validate == nil {
		validate = testXrayConfig
	}
	if err := validate(path); err != nil {
		_ = os.WriteFile(path, raw, 0o644)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error() + "，已回滚"})
		return
	}

	action := "加入"
	if req.Remove {
		action = "移出"
	}
	warning := ""
	msg := "已将 " + name + " " + action + label + "规则"
	switch {
	case s.restart == nil:
	case !xrayBinaryExists():
		warning = "未找到 Xray 二进制，配置已写入，重启后生效"
	default:
		if err := s.restart(); err != nil {
			warning = "配置已写入，但 Xray 重启失败: " + err.Error()
		} else {
			msg += "，Xray 已重启"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "changed": true, "message": msg, "warning": warning,
	})
}

// handlePrune 立即统计并删除保留期以前的日志（手动清理）。
func (s *reportServer) handlePrune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 POST"})
		return
	}
	s.pruneMu.Lock()
	defer s.pruneMu.Unlock()

	lock, err := acquireLock(s.store.path)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "已有统计任务在运行，请稍后重试"})
		return
	}
	defer releaseLock(lock)

	retention := s.retentionDays()
	loc := resolveLogZone(s.store, s.logDir)
	res, err := newAnalyzer(s.store, s.logDir, loc, false).Analyze(
		time.Duration(retention)*24*time.Hour, true, time.Now())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "清理失败: " + err.Error()})
		return
	}

	files := make([]map[string]any, 0, len(res.Files))
	for _, f := range res.Files {
		if f.PrunedBytes > 0 {
			files = append(files, map[string]any{
				"name": filepath.Base(f.Path), "bytes": f.PrunedBytes, "lines": f.PrunedLines,
			})
		}
	}
	msg := fmt.Sprintf("没有需要删除的日志（保留近 %d 天）", retention)
	if res.Pruned > 0 {
		msg = fmt.Sprintf("已删除 %s 字节 / %s 行超过 %d 天的日志", fmtNum(res.Pruned), fmtNum(res.PrunedLines), retention)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "retention": retention, "removed_bytes": res.Pruned,
		"removed_lines": res.PrunedLines, "files": files, "message": msg,
	})
}

type autoPruneRequest struct {
	Enabled *bool `json:"enabled"`
}

// handleAutoPrune 开关“自动清理三天以前的日志”，配置持久化保存。
func (s *reportServer) handleAutoPrune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 POST"})
		return
	}
	var req autoPruneRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil || req.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求解析失败，需要 enabled 字段"})
		return
	}
	cfg := loadConfig(s.cfgPath)
	enabled := *req.Enabled
	cfg.AutoPrune = &enabled
	if err := saveConfig(s.cfgPath, cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "保存配置失败: " + err.Error()})
		return
	}
	msg := "已关闭自动清理"
	if enabled {
		msg = fmt.Sprintf("已开启自动清理：每次统计后删除 %d 天以前的日志", s.retentionDays())
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": enabled, "message": msg})
}

func analyzeWithLock(store *Store, logDir string, retention int, prune, quiet, verbose bool) {
	lock, err := acquireLock(store.path)
	if err != nil {
		return // 其它任务正在分析，跳过本轮
	}
	defer releaseLock(lock)
	loc := resolveLogZone(store, logDir)
	res, err := newAnalyzer(store, logDir, loc, verbose).Analyze(
		time.Duration(retention)*24*time.Hour, prune, time.Now())
	if err != nil {
		if !quiet {
			fmt.Fprintf(os.Stderr, "[%s] 分析失败: %v\n", time.Now().Format("2006-01-02 15:04:05"), err)
		}
		return
	}
	if !quiet {
		fmt.Printf("[%s] 分析完成: 请求 %s (proxy %s/direct %s/block %s), 清理 %s 字节\n",
			time.Now().Format("2006-01-02 15:04:05"), fmtNum(res.Requests), fmtNum(res.Proxy),
			fmtNum(res.Direct), fmtNum(res.Block), fmtNum(res.Pruned))
	}
}

const (
	daemonChildEnv = "ANA_PROXY_DAEMON_CHILD"
	daemonReadyEnv = "ANA_PROXY_READY_FD"
	daemonLogName  = "ana-proxy.log"
)

// startDaemon 以独立会话重启自身，成功后父进程打印访问地址并退出。
func startDaemon(o *opts) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取程序路径失败: %w", err)
	}
	logPath := filepath.Join(filepath.Dir(o.dbPath), daemonLogName)
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return fmt.Errorf("创建日志目录失败: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("打开日志文件失败: %w", err)
	}
	defer logFile.Close()
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer devNull.Close()

	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	defer pr.Close()

	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Env = append(os.Environ(), daemonChildEnv+"=1", daemonReadyEnv+"=3")
	cmd.Stdin = devNull
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.ExtraFiles = []*os.File{pw}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		return fmt.Errorf("启动后台服务失败: %w", err)
	}
	pid := cmd.Process.Pid
	_ = pw.Close()
	_ = cmd.Process.Release()

	// 子进程绑定端口后通过管道回传实际端口；管道异常时回退读取运行状态文件。
	_ = pr.SetReadDeadline(time.Now().Add(20 * time.Second))
	line, readErr := bufio.NewReader(pr).ReadString('\n')
	port, convErr := strconv.Atoi(strings.TrimSpace(line))
	if readErr != nil || convErr != nil || port <= 0 {
		if st, ok := liveRuntimeState(o.dbPath); ok && time.Since(time.Unix(st.StartedAt, 0)) < time.Minute {
			port, pid = st.Port, st.PID
		} else {
			return fmt.Errorf("后台服务启动失败，详见日志 %s", logPath)
		}
	}
	if !o.quiet {
		fmt.Printf("ana-proxy 已在后台运行: http://%s:%d/\n", lanIP(), port)
		fmt.Printf("后台日志: %s\n", logPath)
		fmt.Printf("停止服务: kill %d\n", pid)
	}
	return nil
}

// notifyDaemonReady 在子进程中把实际监听端口回传给父进程。
func notifyDaemonReady(port int) {
	if os.Getenv(daemonChildEnv) != "1" {
		return
	}
	fd, err := strconv.Atoi(os.Getenv(daemonReadyEnv))
	if err != nil || fd <= 0 {
		return
	}
	f := os.NewFile(uintptr(fd), "daemon-ready")
	if f == nil {
		return
	}
	fmt.Fprintf(f, "%d\n", port)
	_ = f.Close()
}

// runtimeState 记录当前运行实例的 PID 与实际监听端口，供 status 查询。
type runtimeState struct {
	PID       int   `json:"pid"`
	Port      int   `json:"port"`
	StartedAt int64 `json:"started_at"`
}

func runtimeStatePath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "ana-proxy.state")
}

func writeRuntimeState(dbPath string, port int) error {
	b, err := json.Marshal(runtimeState{PID: os.Getpid(), Port: port, StartedAt: time.Now().Unix()})
	if err != nil {
		return err
	}
	path := runtimeStatePath(dbPath)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readRuntimeState(dbPath string) (runtimeState, bool) {
	var st runtimeState
	b, err := os.ReadFile(runtimeStatePath(dbPath))
	if err != nil {
		return st, false
	}
	if err := json.Unmarshal(b, &st); err != nil || st.PID <= 0 || st.Port <= 0 {
		return runtimeState{}, false
	}
	return st, true
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// liveRuntimeState 返回仍在运行的实例状态，进程已退出或文件缺失时返回 false。
func liveRuntimeState(dbPath string) (runtimeState, bool) {
	st, ok := readRuntimeState(dbPath)
	if !ok || !processAlive(st.PID) {
		return runtimeState{}, false
	}
	return st, true
}

func removeRuntimeState(dbPath string) {
	st, ok := readRuntimeState(dbPath)
	if ok && st.PID != os.Getpid() {
		return // 已被其它实例接管，不删除
	}
	_ = os.Remove(runtimeStatePath(dbPath))
}

// portListening 检测本机端口是否已有服务监听（用于旧版本服务未写状态文件时）。
func portListening(port int) bool {
	if port <= 0 {
		return false
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// cmdServe 启动内建 HTTP 服务；默认转入后台运行，-f 保持前台。
func cmdServe(args []string, analyzeFirst bool) error {
	o, err := parseOpts("serve", args)
	if err != nil {
		return err
	}
	if !o.foreground && os.Getenv(daemonChildEnv) != "1" {
		return startDaemon(o)
	}
	return serve(o, analyzeFirst)
}

func serve(o *opts, analyzeFirst bool) error {
	store, err := openStore(o.dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	logLoc := resolveLogZone(store, o.logDir)

	s := &reportServer{
		store: store, logDir: o.logDir, cfgPath: o.config, logLoc: logLoc,
		xrayPath: xrayConfigPath, restart: restartXray,
		retention: o.retention, noPrune: o.noPrune,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleHTML)
	mux.HandleFunc("/api/report", s.handleJSON)
	mux.HandleFunc("/api/route", s.handleRoute)
	mux.HandleFunc("/api/prune", s.handlePrune)
	mux.HandleFunc("/api/autoprune", s.handleAutoPrune)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})

	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	// 先绑定端口，再打印访问地址并启动服务。
	ln, port, err := listenWithRetry(o.port, o.portSet)
	if err != nil {
		return err
	}
	if err := writeRuntimeState(o.dbPath, port); err != nil && !o.quiet {
		fmt.Fprintf(os.Stderr, "写入运行状态失败: %v\n", err)
	}
	defer removeRuntimeState(o.dbPath)
	notifyDaemonReady(port)
	url := fmt.Sprintf("http://%s:%d/", lanIP(), port)
	if !o.quiet {
		fmt.Printf("ana-proxy 网页服务已启动: %s\n", url)
		fmt.Printf("监听 %s，每 %d 分钟自动统计一次，Ctrl+C 退出\n", ln.Addr().String(), o.interval)
	}

	if analyzeFirst {
		analyzeWithLock(store, o.logDir, o.retention, s.autoPruneOn(), o.quiet, o.verbose)
	}

	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Duration(o.interval) * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				analyzeWithLock(store, o.logDir, o.retention, s.autoPruneOn(), true, o.verbose)
			case <-stop:
				return
			}
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		close(stop)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
	}()

	if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("HTTP 服务运行失败: %w", err)
	}
	return nil
}
