package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRuntimeState(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "ana-proxy.db")
	if _, ok := liveRuntimeState(dbPath); ok {
		t.Fatal("初始不应有运行状态")
	}

	if err := writeRuntimeState(dbPath, 23456); err != nil {
		t.Fatal(err)
	}
	st, ok := liveRuntimeState(dbPath)
	if !ok || st.PID != os.Getpid() || st.Port != 23456 {
		t.Fatalf("运行状态读取异常: %+v, ok=%v", st, ok)
	}
	want := fmt.Sprintf("http://%s:23456/", lanIP())
	if _, running, url := serviceState(&opts{dbPath: dbPath}); !running || url != want {
		t.Errorf("serviceState = (%v, %q), want (true, %q)", running, url, want)
	}

	removeRuntimeState(dbPath)
	if _, ok := liveRuntimeState(dbPath); ok {
		t.Error("移除后仍读到运行状态")
	}

	// 进程已退出的陈旧状态应被忽略
	dead := exec.Command("sh", "-c", "exit 0")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(runtimeState{PID: dead.Process.Pid, Port: 1234, StartedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtimeStatePath(dbPath), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := liveRuntimeState(dbPath); ok {
		t.Error("已退出进程的状态不应视为运行中")
	}
	if _, running, _ := serviceState(&opts{dbPath: dbPath}); running {
		t.Error("陈旧状态不应报告运行中")
	}
}

func TestPortListening(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if !portListening(port) {
		t.Errorf("端口 %d 应在监听", port)
	}
	_ = ln.Close()
	if portListening(port) {
		t.Errorf("端口 %d 关闭后不应在监听", port)
	}
	if portListening(0) {
		t.Error("端口 0 不应在监听")
	}
}
