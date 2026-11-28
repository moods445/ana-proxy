package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestClientBackfillLegacyDB 验证旧数据库（有访问统计、无发起 IP）升级后会从日志回填一次。
func TestClientBackfillLegacyDB(t *testing.T) {
	loc := testLoc()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, loc)
	dir := t.TempDir()
	path := filepath.Join(dir, "info.log")
	writeLines(t, path, []string{
		"2026/11/28 10:00:00.000000 from 192.168.0.18:1 accepted //a.example.com:443 [http -> proxy]",
		"2026/11/28 10:01:00.000000 from 192.168.0.18:2 accepted //a.example.com:443 [http -> proxy]",
		"2026/11/28 10:03:00.000000 from 192.168.0.18:4 accepted //b.example.com:443 [http -> direct]",
	})
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	store, err := openStore(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// 模拟旧版本：日志已读到末尾，只有 hour_host 没有 hour_host_client。
	hour := time.Date(2026, 11, 28, 10, 0, 0, 0, loc).Unix()
	tx, err := store.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.saveState(tx, LogState{Path: path, Inode: inodeOf(fi), Size: fi.Size(), Offset: fi.Size()}); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := store.upsertHosts(tx, map[hostKey]int64{
		{Hour: hour, Host: "a.example.com", Kind: "domain", Inbound: "http", Outbound: "proxy"}:  2,
		{Hour: hour, Host: "b.example.com", Kind: "domain", Inbound: "http", Outbound: "direct"}: 1,
	}); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	if _, err := newAnalyzer(store, dir, loc, false).Analyze(3*24*time.Hour, false, now); err != nil {
		t.Fatal(err)
	}
	clients, err := store.HostClients(0, "proxy")
	if err != nil {
		t.Fatal(err)
	}
	if got := clients["a.example.com"]; len(got) != 1 || got[0].Client != "192.168.0.18" || got[0].Count != 2 {
		t.Errorf("回填后 a.example.com 发起 IP 异常: %+v", got)
	}
	if v, ok := store.metaValue(clientBackfillMetaKey); !ok || v != "1" {
		t.Errorf("回填标记未写入: %q %v", v, ok)
	}

	// 再次分析不应重复回填，访问计数也不应被改写。
	if _, err := newAnalyzer(store, dir, loc, false).Analyze(3*24*time.Hour, false, now); err != nil {
		t.Fatal(err)
	}
	again, err := store.HostClients(0, "proxy")
	if err != nil {
		t.Fatal(err)
	}
	if got := again["a.example.com"]; len(got) != 1 || got[0].Count != 2 {
		t.Errorf("重复回填: %+v", got)
	}
	hosts, err := store.TopHosts(0, "total", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hosts {
		if h.Host == "a.example.com" && h.Total != 2 {
			t.Errorf("回填不应改变访问计数: %+v", h)
		}
	}
}
