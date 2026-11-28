package main

import (
	"net"
	"testing"
)

func TestListenWithRetry(t *testing.T) {
	occupied, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	port := occupied.Addr().(*net.TCPAddr).Port

	ln, got, err := listenWithRetry(port, false)
	if err != nil {
		t.Fatalf("自动重试失败: %v", err)
	}
	defer ln.Close()
	if got == port {
		t.Fatalf("端口未切换: %d", got)
	}
	if got < minPort || got > maxPort {
		t.Fatalf("随机端口越界: %d", got)
	}

	if _, _, err := listenWithRetry(port, true); err == nil {
		t.Fatal("显式端口被占用时应报错")
	}
}

func TestPortAvailable(t *testing.T) {
	occupied, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	port := occupied.Addr().(*net.TCPAddr).Port
	if portAvailable(port) {
		t.Errorf("端口 %d 已占用，portAvailable 应返回 false", port)
	}
}
