package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const schemaVersion = "1"

const schemaSQL = `
CREATE TABLE IF NOT EXISTS meta (
	k TEXT PRIMARY KEY,
	v TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS log_state (
	path TEXT PRIMARY KEY,
	inode INTEGER NOT NULL DEFAULT 0,
	size INTEGER NOT NULL DEFAULT 0,
	offset INTEGER NOT NULL DEFAULT 0,
	last_sec INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS hour_host (
	hour INTEGER NOT NULL,
	host TEXT NOT NULL,
	kind TEXT NOT NULL,
	inbound TEXT NOT NULL,
	outbound TEXT NOT NULL,
	cnt INTEGER NOT NULL,
	PRIMARY KEY (hour, host, kind, inbound, outbound)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS hour_error (
	hour INTEGER NOT NULL,
	level TEXT NOT NULL,
	category TEXT NOT NULL,
	message TEXT NOT NULL,
	cnt INTEGER NOT NULL,
	PRIMARY KEY (hour, level, category, message)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS hour_host_client (
	hour INTEGER NOT NULL,
	host TEXT NOT NULL,
	client TEXT NOT NULL,
	outbound TEXT NOT NULL,
	cnt INTEGER NOT NULL,
	PRIMARY KEY (hour, host, client, outbound)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS runs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	started_at INTEGER NOT NULL,
	finished_at INTEGER NOT NULL,
	info_lines INTEGER NOT NULL DEFAULT 0,
	requests INTEGER NOT NULL DEFAULT 0,
	proxy INTEGER NOT NULL DEFAULT 0,
	direct INTEGER NOT NULL DEFAULT 0,
	block INTEGER NOT NULL DEFAULT 0,
	err_lines INTEGER NOT NULL DEFAULT 0,
	pruned_bytes INTEGER NOT NULL DEFAULT 0,
	pruned_lines INTEGER NOT NULL DEFAULT 0
);
`

// Store 封装 SQLite 存储。
type Store struct {
	db   *sql.DB
	path string
}

func openStore(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建数据库目录失败: %w", err)
		}
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)
	s := &Store{db: db, path: path}
	if err := s.init(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) init() error {
	if _, err := s.db.Exec(schemaSQL); err != nil {
		return fmt.Errorf("初始化数据库失败: %w", err)
	}
	var v string
	err := s.db.QueryRow(`SELECT v FROM meta WHERE k='schema'`).Scan(&v)
	if err == sql.ErrNoRows {
		if _, err := s.db.Exec(`INSERT INTO meta(k,v) VALUES('schema',?)`, schemaVersion); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if v != schemaVersion {
		return fmt.Errorf("数据库结构版本不匹配: 当前 %s, 程序需要 %s", v, schemaVersion)
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) metaValue(k string) (string, bool) {
	var v string
	if err := s.db.QueryRow(`SELECT v FROM meta WHERE k=?`, k).Scan(&v); err != nil {
		return "", false
	}
	return v, true
}

func (s *Store) setMeta(k, v string) error {
	_, err := s.db.Exec(`INSERT INTO meta(k,v) VALUES(?,?)
		ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
	return err
}

// tableCount 返回内置表的行数，表名仅由内部常量传入。
func (s *Store) tableCount(table string) (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n)
	return n, err
}

// LogState 记录单个日志文件的读取进度。
type LogState struct {
	Path    string
	Inode   int64
	Size    int64
	Offset  int64
	LastSec int64
	Updated int64
}

func (s *Store) logState(path string) (LogState, error) {
	st := LogState{Path: path}
	row := s.db.QueryRow(`SELECT inode,size,offset,last_sec,updated_at FROM log_state WHERE path=?`, path)
	err := row.Scan(&st.Inode, &st.Size, &st.Offset, &st.LastSec, &st.Updated)
	if err == sql.ErrNoRows {
		return st, nil
	}
	return st, err
}

func (s *Store) saveState(tx *sql.Tx, st LogState) error {
	_, err := tx.Exec(`INSERT INTO log_state(path,inode,size,offset,last_sec,updated_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET
			inode=excluded.inode, size=excluded.size, offset=excluded.offset,
			last_sec=excluded.last_sec, updated_at=excluded.updated_at`,
		st.Path, st.Inode, st.Size, st.Offset, st.LastSec, time.Now().Unix())
	return err
}

func (s *Store) AllLogStates() ([]LogState, error) {
	rows, err := s.db.Query(`SELECT path,inode,size,offset,last_sec,updated_at FROM log_state ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogState
	for rows.Next() {
		var st LogState
		if err := rows.Scan(&st.Path, &st.Inode, &st.Size, &st.Offset, &st.LastSec, &st.Updated); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

type hostKey struct {
	Hour     int64
	Host     string
	Kind     string
	Inbound  string
	Outbound string
}

type errKey struct {
	Hour     int64
	Level    string
	Category string
	Message  string
}

type hostClientKey struct {
	Hour     int64
	Host     string
	Client   string
	Outbound string
}

func (s *Store) upsertHosts(tx *sql.Tx, rows map[hostKey]int64) error {
	if len(rows) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(`INSERT INTO hour_host(hour,host,kind,inbound,outbound,cnt)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(hour,host,kind,inbound,outbound) DO UPDATE SET cnt=cnt+excluded.cnt`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, n := range rows {
		if _, err := stmt.Exec(k.Hour, k.Host, k.Kind, k.Inbound, k.Outbound, n); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) upsertErrors(tx *sql.Tx, rows map[errKey]int64) error {
	if len(rows) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(`INSERT INTO hour_error(hour,level,category,message,cnt)
		VALUES(?,?,?,?,?)
		ON CONFLICT(hour,level,category,message) DO UPDATE SET cnt=cnt+excluded.cnt`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, n := range rows {
		if _, err := stmt.Exec(k.Hour, k.Level, k.Category, k.Message, n); err != nil {
			return err
		}
	}
	return nil
}

// upsertHostClients 写入「主机 + 发起请求 IP」的聚合。
func (s *Store) upsertHostClients(tx *sql.Tx, rows map[hostClientKey]int64) error {
	if len(rows) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(`INSERT INTO hour_host_client(hour,host,client,outbound,cnt)
		VALUES(?,?,?,?,?)
		ON CONFLICT(hour,host,client,outbound) DO UPDATE SET cnt=cnt+excluded.cnt`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, n := range rows {
		if _, err := stmt.Exec(k.Hour, k.Host, k.Client, k.Outbound, n); err != nil {
			return err
		}
	}
	return nil
}

// RunRecord 每次分析的记录。
type RunRecord struct {
	ID          int64
	StartedAt   int64
	FinishedAt  int64
	InfoLines   int64
	Requests    int64
	Proxy       int64
	Direct      int64
	Block       int64
	ErrLines    int64
	PrunedBytes int64
	PrunedLines int64
}

func (s *Store) addRun(r RunRecord) error {
	_, err := s.db.Exec(`INSERT INTO runs(started_at,finished_at,info_lines,requests,proxy,direct,block,err_lines,pruned_bytes,pruned_lines)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		r.StartedAt, r.FinishedAt, r.InfoLines, r.Requests, r.Proxy, r.Direct, r.Block, r.ErrLines, r.PrunedBytes, r.PrunedLines)
	return err
}

func (s *Store) LastRuns(limit int) ([]RunRecord, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := s.db.Query(`SELECT id,started_at,finished_at,info_lines,requests,proxy,direct,block,err_lines,pruned_bytes,pruned_lines
		FROM runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunRecord
	for rows.Next() {
		var r RunRecord
		if err := rows.Scan(&r.ID, &r.StartedAt, &r.FinishedAt, &r.InfoLines, &r.Requests, &r.Proxy,
			&r.Direct, &r.Block, &r.ErrLines, &r.PrunedBytes, &r.PrunedLines); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Counts 请求分类计数。
type Counts struct {
	Requests int64 `json:"requests"`
	Proxy    int64 `json:"proxy"`
	Direct   int64 `json:"direct"`
	Block    int64 `json:"block"`
	Other    int64 `json:"other"`
}

// HostStat 单个主机的统计。
type HostStat struct {
	Host    string        `json:"host"`
	Kind    string        `json:"kind"`
	Total   int64         `json:"total"`
	Proxy   int64         `json:"proxy"`
	Direct  int64         `json:"direct"`
	Block   int64         `json:"block"`
	Clients []ClientCount `json:"clients,omitempty"`
	Tags    []string      `json:"tags,omitempty"`
}

// ClientCount 单个发起请求 IP 的次数。
type ClientCount struct {
	Client string `json:"client"`
	Count  int64  `json:"count"`
}

// ErrStat 错误消息统计。
type ErrStat struct {
	Level    string `json:"level"`
	Category string `json:"category"`
	Message  string `json:"message"`
	Count    int64  `json:"count"`
}

// CatStat 错误类别统计。
type CatStat struct {
	Category string `json:"category"`
	Count    int64  `json:"count"`
}

// HourStat 按小时统计。
type HourStat struct {
	Hour   int64 `json:"hour"`
	Total  int64 `json:"total"`
	Proxy  int64 `json:"proxy"`
	Direct int64 `json:"direct"`
	Block  int64 `json:"block"`
}

func (s *Store) Summary(startHour int64) (Counts, error) {
	var c Counts
	err := s.db.QueryRow(`SELECT
		COALESCE(SUM(cnt),0),
		COALESCE(SUM(CASE WHEN outbound='proxy'  THEN cnt ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN outbound='direct' THEN cnt ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN outbound='block'  THEN cnt ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN outbound NOT IN ('proxy','direct','block') THEN cnt ELSE 0 END),0)
		FROM hour_host WHERE hour>=?`, startHour).
		Scan(&c.Requests, &c.Proxy, &c.Direct, &c.Block, &c.Other)
	return c, err
}

// TopHosts 返回排序后的主机统计，sortBy 可选 total/proxy/direct/block；limit<=0 表示不限制条数。
func (s *Store) TopHosts(startHour int64, sortBy string, limit int) ([]HostStat, error) {
	order := "total"
	switch sortBy {
	case "proxy", "direct", "block", "total":
		order = sortBy
	}
	// 列名只来自白名单，可安全拼接。
	q := fmt.Sprintf(`SELECT host, kind,
		SUM(cnt) AS total,
		SUM(CASE WHEN outbound='proxy'  THEN cnt ELSE 0 END) AS proxy,
		SUM(CASE WHEN outbound='direct' THEN cnt ELSE 0 END) AS direct,
		SUM(CASE WHEN outbound='block'  THEN cnt ELSE 0 END) AS block
		FROM hour_host WHERE hour>=?
		GROUP BY host, kind
		ORDER BY %s DESC, total DESC`, order)
	args := []any{startHour}
	if limit > 0 {
		q += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HostStat
	for rows.Next() {
		var h HostStat
		if err := rows.Scan(&h.Host, &h.Kind, &h.Total, &h.Proxy, &h.Direct, &h.Block); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// HostClients 返回每个主机的发起请求 IP 列表（按次数降序）。
// outbound 为空表示不区分出口，否则只统计 proxy/direct/block 中对应的一种。
func (s *Store) HostClients(startHour int64, outbound string) (map[string][]ClientCount, error) {
	q := `SELECT host, client, SUM(cnt) AS n FROM hour_host_client WHERE hour>=?`
	args := []any{startHour}
	if outbound != "" {
		q += " AND outbound=?"
		args = append(args, outbound)
	}
	q += " GROUP BY host, client ORDER BY host, n DESC, client ASC"
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]ClientCount)
	for rows.Next() {
		var host string
		var c ClientCount
		if err := rows.Scan(&host, &c.Client, &c.Count); err != nil {
			return nil, err
		}
		out[host] = append(out[host], c)
	}
	return out, rows.Err()
}

func (s *Store) TopErrors(startHour int64, limit int) ([]ErrStat, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT level, category, message, SUM(cnt) AS n
		FROM hour_error WHERE hour>=?
		GROUP BY level, category, message
		ORDER BY n DESC LIMIT ?`, startHour, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ErrStat
	for rows.Next() {
		var e ErrStat
		if err := rows.Scan(&e.Level, &e.Category, &e.Message, &e.Count); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) ErrorCategories(startHour int64) ([]CatStat, error) {
	rows, err := s.db.Query(`SELECT category, SUM(cnt) AS n FROM hour_error
		WHERE hour>=? GROUP BY category ORDER BY n DESC`, startHour)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CatStat
	for rows.Next() {
		var c CatStat
		if err := rows.Scan(&c.Category, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) Hourly(startHour int64) ([]HourStat, error) {
	rows, err := s.db.Query(`SELECT hour,
		SUM(cnt),
		SUM(CASE WHEN outbound='proxy'  THEN cnt ELSE 0 END),
		SUM(CASE WHEN outbound='direct' THEN cnt ELSE 0 END),
		SUM(CASE WHEN outbound='block'  THEN cnt ELSE 0 END)
		FROM hour_host WHERE hour>=? GROUP BY hour ORDER BY hour`, startHour)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HourStat
	for rows.Next() {
		var h HourStat
		if err := rows.Scan(&h.Hour, &h.Total, &h.Proxy, &h.Direct, &h.Block); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) ErrorHourly(startHour int64) (map[int64]int64, error) {
	rows, err := s.db.Query(`SELECT hour, SUM(cnt) FROM hour_error WHERE hour>=? GROUP BY hour`, startHour)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var h, n int64
		if err := rows.Scan(&h, &n); err != nil {
			return nil, err
		}
		out[h] = n
	}
	return out, rows.Err()
}

func (s *Store) RowCounts() (hostRows, errRows int64, err error) {
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM hour_host`).Scan(&hostRows); err != nil {
		return
	}
	err = s.db.QueryRow(`SELECT COUNT(*) FROM hour_error`).Scan(&errRows)
	return
}

func (s *Store) SizeBytes() int64 {
	var n int64
	for _, p := range []string{s.path, s.path + "-wal", s.path + "-shm"} {
		if fi, err := os.Stat(p); err == nil {
			n += fi.Size()
		}
	}
	return n
}
