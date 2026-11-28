package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	infoLogName  = "info.log"
	errorLogName = "error.log"
	batchLines   = 50000

	// clientBackfillMetaKey 标记旧数据库的「发起 IP」历史回填是否已完成。
	clientBackfillMetaKey = "client_backfill"
)

// FileResult 单个日志文件本轮的处理结果。
type FileResult struct {
	Path        string `json:"path"`
	ReadLines   int64  `json:"read_lines"`
	ReadBytes   int64  `json:"read_bytes"`
	Offset      int64  `json:"offset"`
	Proxy       int64  `json:"proxy"`
	Direct      int64  `json:"direct"`
	Block       int64  `json:"block"`
	Other       int64  `json:"other"`
	Errors      int64  `json:"errors"`
	PrunedBytes int64  `json:"pruned_bytes"`
	PrunedLines int64  `json:"pruned_lines"`
}

// Result 一次分析的总结果。
type Result struct {
	StartedAt   time.Time    `json:"started_at"`
	FinishedAt  time.Time    `json:"finished_at"`
	InfoLines   int64        `json:"info_lines"`
	ErrLines    int64        `json:"error_lines"`
	Requests    int64        `json:"requests"`
	Proxy       int64        `json:"proxy"`
	Direct      int64        `json:"direct"`
	Block       int64        `json:"block"`
	Other       int64        `json:"other"`
	Pruned      int64        `json:"pruned_bytes"`
	PrunedLines int64        `json:"pruned_lines"`
	Files       []FileResult `json:"files"`
}

// Analyzer 负责增量读取日志并写入数据库。
type Analyzer struct {
	store   *Store
	logDir  string
	loc     *time.Location
	verbose bool
}

func newAnalyzer(store *Store, logDir string, loc *time.Location, verbose bool) *Analyzer {
	return &Analyzer{store: store, logDir: logDir, loc: loc, verbose: verbose}
}

// Analyze 增量分析 info.log / error.log；prune 为 true 时在统计完成后清理过期日志。
func (a *Analyzer) Analyze(retention time.Duration, prune bool, now time.Time) (*Result, error) {
	res := &Result{StartedAt: now}
	cutoff := now.Add(-retention)

	infoPath := filepath.Join(a.logDir, infoLogName)
	errPath := filepath.Join(a.logDir, errorLogName)

	if err := a.ensureClientBackfill(infoPath); err != nil {
		return nil, err
	}

	infoFR, err := a.analyzeFile(infoPath, false)
	if err != nil {
		return nil, err
	}
	res.InfoLines = infoFR.ReadLines
	res.Proxy += infoFR.Proxy
	res.Direct += infoFR.Direct
	res.Block += infoFR.Block
	res.Other += infoFR.Other
	res.Files = append(res.Files, infoFR)

	errFR, err := a.analyzeFile(errPath, true)
	if err != nil {
		return nil, err
	}
	res.ErrLines = errFR.ReadLines
	res.Files = append(res.Files, errFR)

	res.Requests = res.Proxy + res.Direct + res.Block + res.Other

	if prune {
		for i := range res.Files {
			fr := &res.Files[i]
			if fi, err := os.Stat(fr.Path); err != nil || fi.Size() == 0 {
				continue
			}
			st, err := a.store.logState(fr.Path)
			if err != nil {
				return nil, err
			}
			if st.Offset == 0 {
				continue
			}
			removedBytes, removedLines, newOffset, newSize, err :=
				pruneFile(fr.Path, cutoff, a.loc, st.Offset)
			if err != nil {
				return nil, err
			}
			if removedBytes <= 0 {
				continue
			}
			fr.PrunedBytes = removedBytes
			fr.PrunedLines = removedLines
			res.Pruned += removedBytes
			res.PrunedLines += removedLines

			st.Offset = newOffset
			st.Size = newSize
			tx, err := a.store.db.Begin()
			if err != nil {
				return nil, err
			}
			if err := a.store.saveState(tx, st); err != nil {
				tx.Rollback()
				return nil, err
			}
			if err := tx.Commit(); err != nil {
				return nil, err
			}
		}
	}

	res.FinishedAt = time.Now()
	if err := a.store.addRun(RunRecord{
		StartedAt:   res.StartedAt.Unix(),
		FinishedAt:  res.FinishedAt.Unix(),
		InfoLines:   res.InfoLines,
		Requests:    res.Requests,
		Proxy:       res.Proxy,
		Direct:      res.Direct,
		Block:       res.Block,
		ErrLines:    res.ErrLines,
		PrunedBytes: res.Pruned,
		PrunedLines: res.PrunedLines,
	}); err != nil {
		return nil, err
	}
	return res, nil
}

// ensureClientBackfill 为旧版本数据库补齐「发起 IP」聚合。
// 旧版本只写 hour_host，升级后增量读取不会重扫历史日志，直连/代理表格的来源列会为空。
// 仅在「已有访问统计但完全没有来源 IP」时执行一次，只写 hour_host_client，不改变读取进度与其它统计。
func (a *Analyzer) ensureClientBackfill(path string) error {
	if v, ok := a.store.metaValue(clientBackfillMetaKey); ok && v == "1" {
		return nil
	}
	clients, err := a.store.tableCount("hour_host_client")
	if err != nil {
		return err
	}
	hosts, err := a.store.tableCount("hour_host")
	if err != nil {
		return err
	}
	if clients > 0 || hosts == 0 {
		return a.store.setMeta(clientBackfillMetaKey, "1")
	}
	if _, err := os.Stat(path); err != nil {
		// 日志已被清理，暂不回填，下次分析再试。
		return nil
	}
	scanned, err := a.backfillClients(path)
	if err != nil {
		return err
	}
	if err := a.store.setMeta(clientBackfillMetaKey, "1"); err != nil {
		return err
	}
	if a.verbose {
		fmt.Printf("  info.log: 补齐发起 IP，扫描 %d 行\n", scanned)
	}
	return nil
}

// backfillClients 从日志开头扫描一遍，仅聚合「主机 + 发起 IP + 出口」。
func (a *Analyzer) backfillClients(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 1<<20)
	clients := make(map[hostClientKey]int64)
	var scanned, linesInBatch int64

	flush := func() error {
		if len(clients) == 0 {
			return nil
		}
		tx, err := a.store.db.Begin()
		if err != nil {
			return err
		}
		if err := a.store.upsertHostClients(tx, clients); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		clients = make(map[hostClientKey]int64)
		return nil
	}

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			scanned++
			linesInBatch++
			txt := string(bytes.TrimRight(line, "\r\n"))
			if rec, ok := parseInfoLine(txt, a.loc); ok && rec.Client != "" {
				clients[hostClientKey{Hour: rec.Hour, Host: rec.Host, Client: rec.Client, Outbound: rec.Outbound}]++
			}
			if linesInBatch >= batchLines || len(clients) > 50000 {
				if err := flush(); err != nil {
					return scanned, err
				}
				linesInBatch = 0
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return scanned, readErr
		}
	}
	if err := flush(); err != nil {
		return scanned, err
	}
	return scanned, nil
}

// analyzeFile 从上次偏移继续读取单个日志文件。
func (a *Analyzer) analyzeFile(path string, isError bool) (FileResult, error) {
	fr := FileResult{Path: path}
	st, err := a.store.logState(path)
	if err != nil {
		return fr, err
	}
	fi, err := os.Stat(path)
	if os.IsNotExist(err) {
		return fr, nil
	}
	if err != nil {
		return fr, err
	}
	inode := inodeOf(fi)
	offset := st.Offset
	skipUntil := int64(0)
	if st.Inode != 0 && st.Inode != inode {
		offset = 0
		skipUntil = st.LastSec
	}
	if fi.Size() < offset {
		offset = 0
		skipUntil = st.LastSec
	}
	if offset > fi.Size() {
		offset = fi.Size()
	}

	f, err := os.Open(path)
	if err != nil {
		return fr, err
	}
	defer f.Close()
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return fr, err
		}
	}

	reader := bufio.NewReaderSize(f, 1<<20)
	hosts := make(map[hostKey]int64)
	hostClients := make(map[hostClientKey]int64)
	errs := make(map[errKey]int64)
	var pending int64
	var lastSec int64
	var linesInBatch int

	flush := func() error {
		if len(hosts) == 0 && len(hostClients) == 0 && len(errs) == 0 && pending == 0 {
			return nil
		}
		tx, err := a.store.db.Begin()
		if err != nil {
			return err
		}
		if err := a.store.upsertHosts(tx, hosts); err != nil {
			tx.Rollback()
			return err
		}
		if err := a.store.upsertHostClients(tx, hostClients); err != nil {
			tx.Rollback()
			return err
		}
		if err := a.store.upsertErrors(tx, errs); err != nil {
			tx.Rollback()
			return err
		}
		st.Inode = inode
		if fi.Size() > st.Size {
			st.Size = fi.Size()
		}
		st.Offset = offset + pending
		if lastSec > st.LastSec {
			st.LastSec = lastSec
		}
		if err := a.store.saveState(tx, st); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		offset += pending
		fr.Offset = offset
		pending = 0
		linesInBatch = 0
		hosts = make(map[hostKey]int64)
		hostClients = make(map[hostClientKey]int64)
		errs = make(map[errKey]int64)
		return nil
	}

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			pending += int64(len(line))
			linesInBatch++
			fr.ReadLines++
			txt := string(bytes.TrimRight(line, "\r\n"))
			if !isError {
				if rec, ok := parseInfoLine(txt, a.loc); ok {
					if !(skipUntil > 0 && rec.Sec <= skipUntil) {
						fr.ReadBytes += int64(len(line))
						hosts[hostKey{Hour: rec.Hour, Host: rec.Host, Kind: rec.Kind, Inbound: rec.Inbound, Outbound: rec.Outbound}]++
						if rec.Client != "" {
							hostClients[hostClientKey{Hour: rec.Hour, Host: rec.Host, Client: rec.Client, Outbound: rec.Outbound}]++
						}
						switch rec.Outbound {
						case "proxy":
							fr.Proxy++
						case "direct":
							fr.Direct++
						case "block":
							fr.Block++
						default:
							fr.Other++
						}
						if rec.Sec > lastSec {
							lastSec = rec.Sec
						}
					}
				} else {
					fr.ReadBytes += int64(len(line))
				}
			} else {
				fr.ReadBytes += int64(len(line))
				if rec, ok := parseErrLine(txt, a.loc); ok {
					if !(skipUntil > 0 && rec.Sec <= skipUntil) {
						errs[errKey{Hour: rec.Hour, Level: rec.Level, Category: rec.Category, Message: rec.Message}]++
						fr.Errors++
						if rec.Sec > lastSec {
							lastSec = rec.Sec
						}
					}
				}
			}
			if linesInBatch >= batchLines || len(hosts)+len(hostClients)+len(errs) > 50000 {
				if err := flush(); err != nil {
					return fr, err
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return fr, readErr
		}
	}
	if err := flush(); err != nil {
		return fr, err
	}
	if a.verbose {
		fmt.Printf("  %s: 新增 %d 行, offset %d/%d, 错误 %d\n",
			filepath.Base(path), fr.ReadLines, fr.Offset, fi.Size(), fr.Errors)
	}
	return fr, nil
}

// pruneFile 删除文件中早于 cutoff 的完整行。
// processed 为已统计到的字节位置；只清理该位置之前的行。
// 返回删除字节数、删除行数、清理后的读取偏移与文件大小。
func pruneFile(path string, cutoff time.Time, loc *time.Location, processed int64) (int64, int64, int64, int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, 0, processed, 0, err
	}
	size := fi.Size()
	if size == 0 {
		return 0, 0, 0, 0, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, processed, size, err
	}
	r := bufio.NewReaderSize(f, 1<<20)
	cutoffSec := cutoff.Unix()
	var pos, removedLines int64
	boundary := size
	for {
		line, readErr := r.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			txt := string(bytes.TrimRight(line, "\r\n"))
			if sec, ok := parseTsSec(txt, loc); ok && sec >= cutoffSec {
				boundary = pos
				break
			}
			removedLines++
			pos += int64(len(line))
		}
		if readErr != nil {
			break
		}
	}
	f.Close()

	if boundary <= 0 {
		return 0, 0, processed, size, nil
	}
	if boundary > processed {
		// 清理边界尚未被统计，本轮不清理，避免丢失数据。
		return 0, 0, processed, size, nil
	}
	if boundary > size {
		boundary = size
	}
	if err := rewriteFrom(path, boundary); err != nil {
		return 0, 0, processed, size, err
	}
	newSize := size - boundary
	if nfi, err := os.Stat(path); err == nil {
		newSize = nfi.Size()
	}
	removedBytes := size - newSize
	if removedBytes < 0 {
		removedBytes = 0
	}
	newOffset := processed - boundary
	if newOffset > newSize {
		newOffset = newSize
	}
	if newOffset < 0 {
		newOffset = 0
	}
	return removedBytes, removedLines, newOffset, newSize, nil
}

// rewriteFrom 将 path 中 [boundary:] 的内容原地前移到文件开头。
// 原地移动不需要额外磁盘空间，适合 /tmp 这类空间紧张的分区。
func rewriteFrom(path string, boundary int64) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	size := fi.Size()
	if boundary <= 0 || boundary >= size {
		if boundary >= size {
			return f.Truncate(0)
		}
		return nil
	}
	const bufSize = 1 << 20
	buf := make([]byte, bufSize)
	readPos := boundary
	var writePos int64
	for readPos < size {
		n := int64(bufSize)
		if size-readPos < n {
			n = size - readPos
		}
		rn, rerr := f.ReadAt(buf[:n], readPos)
		if rn > 0 {
			if _, werr := f.WriteAt(buf[:rn], writePos); werr != nil {
				return werr
			}
			readPos += int64(rn)
			writePos += int64(rn)
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			return rerr
		}
	}
	if err := f.Truncate(writePos); err != nil {
		return err
	}
	return f.Sync()
}

func inodeOf(fi os.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int64(st.Ino)
	}
	return 0
}

// acquireLock 使用 flock 防止多个实例同时分析。
func acquireLock(dbPath string) (*os.File, error) {
	lockPath := dbPath + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("打开锁文件失败: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("已有分析任务在运行")
	}
	return f, nil
}

func releaseLock(f *os.File) {
	if f == nil {
		return
	}
	syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	f.Close()
}
