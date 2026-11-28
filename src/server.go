package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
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
	store   *Store
	logDir  string
	cfgPath string
	logLoc  *time.Location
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
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	b, err := json.MarshalIndent(rd, "", "  ")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(b)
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

// cmdServe 启动内建 HTTP 服务，默认首页为动态统计报告。
func cmdServe(args []string, analyzeFirst bool) error {
	o, err := parseOpts("serve", args)
	if err != nil {
		return err
	}
	store, err := openStore(o.dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	logLoc := resolveLogZone(store, o.logDir)

	if analyzeFirst {
		analyzeWithLock(store, o.logDir, o.retention, !o.noPrune, o.quiet, o.verbose)
	}

	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Duration(o.interval) * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				analyzeWithLock(store, o.logDir, o.retention, !o.noPrune, true, o.verbose)
			case <-stop:
				return
			}
		}
	}()

	s := &reportServer{store: store, logDir: o.logDir, cfgPath: o.config, logLoc: logLoc}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleHTML)
	mux.HandleFunc("/api/report", s.handleJSON)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})

	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	ln, port, err := listenWithRetry(o.port, o.portSet)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("http://%s:%d/", lanIP(), port)
	if !o.quiet {
		fmt.Printf("ana-proxy 网页服务已启动: %s\n", url)
		fmt.Printf("监听 %s，每 %d 分钟自动统计一次，Ctrl+C 退出\n", ln.Addr().String(), o.interval)
	}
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
