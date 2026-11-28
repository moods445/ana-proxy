package main

import (
	"strings"
	"testing"
)

func TestFilterCrontab(t *testing.T) {
	orig := "*/5 * * * * /usr/bin/other\n0 3 * * * /root/xray/ana-proxy once -q -L /tmp/xray\n# comment\n"
	clean, removed := filterCrontab(orig)
	if removed != 1 {
		t.Errorf("删除行数 = %d, want 1", removed)
	}
	if strings.Contains(clean, "ana-proxy once") {
		t.Errorf("未删除 ana-proxy 任务:\n%s", clean)
	}
	if !strings.Contains(clean, "*/5 * * * * /usr/bin/other") || !strings.Contains(clean, "# comment") {
		t.Errorf("误删其它行:\n%s", clean)
	}
}

func TestIsOurCronLine(t *testing.T) {
	if isOurCronLine("# ana-proxy hourly") {
		t.Error("注释行不应识别为任务")
	}
	if !isOurCronLine("0 * * * * /root/xray/ana-proxy once -q") {
		t.Error("任务行应被识别")
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote("/root/xray/ana-proxy"); got != "/root/xray/ana-proxy" {
		t.Errorf("普通路径不应加引号: %s", got)
	}
	if got := shellQuote("/tmp/a b"); got != "'/tmp/a b'" {
		t.Errorf("含空格路径应加引号: %s", got)
	}
}
