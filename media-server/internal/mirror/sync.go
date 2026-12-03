package mirror

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SyncState 是 /healthz 里 mirror 字段的形状：读镜像的人靠它判断"现在读到的是不是最新"。
type SyncState struct {
	Mode        string   `json:"mode"`
	Tables      int      `json:"tables"`
	IntervalMs  int64    `json:"intervalMs"`
	Pending     []string `json:"pending"`
	Polls       int64    `json:"polls"`
	Refreshes   int64    `json:"refreshes"`
	RowsCopied  int64    `json:"rowsCopied"`
	LastPollAt  string   `json:"lastPollAt,omitempty"`
	LastSyncAt  string   `json:"lastSyncAt,omitempty"`
	LagSeconds  int64    `json:"lagSeconds"`
	Stale       bool     `json:"stale"`
	LastError   string   `json:"lastError,omitempty"`
	LastErrorAt string   `json:"lastErrorAt,omitempty"`
}

var currentState atomic.Pointer[SyncState]

// CurrentSync 返回最近一次同步循环发布的状态；没启用同步时为 nil。
func CurrentSync() *SyncState { return currentState.Load() }

// Syncer 让 SQLite 镜像跟上 MySQL。
//
// 两条路径：
//   - 本进程里的目录表写（Router 落完 MySQL 后回调）→ 立刻按表 DELETE + INSERT 刷新，读完马上能看见；
//   - 本进程之外的写（Java / 扫描脚本）→ 每 interval 跑一次 CHECKSUM TABLE 比对，变化的表刷新。
//
// 刷新是"整表替换"而不是"换文件"：Windows 上正开着的镜像文件不能 rename，换文件就要停服。
// 表很小（最大的 media_photo 8472 行），整表刷新是 100ms 量级，比追增量简单得多，也不会漏。
type Syncer struct {
	my       *sql.DB
	lite     *sql.DB
	tables   []string
	cols     map[string][]Column
	log      *slog.Logger
	interval time.Duration

	mu       sync.Mutex // 保护 dirty / checksum
	dirty    map[string]bool
	checksum map[string]string

	refreshMu sync.Mutex // 同一时刻只让一个刷新动 SQLite

	startedAt  time.Time
	polls      atomic.Int64
	refreshes  atomic.Int64
	rowsCopied atomic.Int64
	lastPoll   atomic.Int64 // unix nano
	lastSync   atomic.Int64 // unix nano

	errMu     sync.Mutex
	lastErr   string
	lastErrAt time.Time
}

// NewSyncer 在启动时把每张目录表的列定义读一次并缓存：刷新时按同一份列清单整表拷，
// 列变了（DDL）要重启进程，不做运行期表结构跟随。
func NewSyncer(ctx context.Context, my, lite *sql.DB, interval time.Duration, log *slog.Logger) (*Syncer, error) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	s := &Syncer{
		my:        my,
		lite:      lite,
		tables:    append([]string(nil), Catalog...),
		cols:      map[string][]Column{},
		log:       log,
		interval:  interval,
		dirty:     map[string]bool{},
		checksum:  map[string]string{},
		startedAt: time.Now(),
	}
	for _, t := range s.tables {
		cols, err := requireColumns(ctx, my, t)
		if err != nil {
			return nil, fmt.Errorf("同步器读取 %s 的列定义: %w", t, err)
		}
		s.cols[t] = cols
	}
	return s, nil
}

// Close 关掉同步器自己的文本协议连接（store 那条连接不归它管）。
func (s *Syncer) Close() error { return s.my.Close() }

// MarkDirty 登记待刷新的表（未知表名忽略：只同步 Catalog 里的）。
func (s *Syncer) MarkDirty(tables ...string) {
	s.mu.Lock()
	for _, t := range tables {
		if _, ok := s.cols[t]; ok {
			s.dirty[t] = true
		}
	}
	s.mu.Unlock()
}

// SyncNow 是写路径的回调：本进程刚把 tables 写进 MySQL，立刻刷进镜像。
//
// 写已经提交成功，刷新失败不能反过来让请求失败——保留 dirty，下一个 tick 重试，
// 期间 /healthz 的 pending / stale 会把它暴露出来。
func (s *Syncer) SyncNow(ctx context.Context, tables []string) {
	s.MarkDirty(tables...)
	if _, err := s.Flush(ctx); err != nil {
		s.noteErr(err)
	}
	s.publish()
}

// Prime 记录一次 CHECKSUM 基线但不刷新。启动时的整表导入已经是最新，
// 从这里开始比出来的差异才是"导入之后别人改的"。
func (s *Syncer) Prime(ctx context.Context) error {
	sums, err := s.checksums(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	for t, v := range sums {
		s.checksum[t] = v
	}
	s.mu.Unlock()
	s.lastPoll.Store(time.Now().UnixNano())
	return nil
}

// Run 是后台循环：先补本进程写的表，再轮询外部写。ctx 结束即退出。
func (s *Syncer) Run(ctx context.Context) {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick 跑一轮：Flush（本进程脏表）→ Poll（外部写）→ Flush（外部写变化的表）。
func (s *Syncer) Tick(ctx context.Context) {
	if _, err := s.Flush(ctx); err != nil {
		s.noteErr(err)
	}
	changed, err := s.Poll(ctx)
	if err != nil {
		s.noteErr(err)
	} else if len(changed) > 0 {
		s.MarkDirty(changed...)
		if _, err := s.Flush(ctx); err != nil {
			s.noteErr(err)
		}
	}
	s.publish()
}

// Flush 刷新当前所有脏表，返回刷新的表数。单表失败保留 dirty、继续刷别的。
func (s *Syncer) Flush(ctx context.Context) (int, error) {
	s.mu.Lock()
	names := make([]string, 0, len(s.dirty))
	for t := range s.dirty {
		names = append(names, t)
	}
	// 先清 dirty 再刷新：刷新过程中又有写进来会重新标脏，下一轮再刷，不会漏
	for _, t := range names {
		delete(s.dirty, t)
	}
	s.mu.Unlock()
	if len(names) == 0 {
		return 0, nil
	}
	sort.Strings(names)

	var firstErr error
	done := 0
	for _, t := range names {
		n, err := s.refreshTable(ctx, t)
		if err != nil {
			s.MarkDirty(t)
			if firstErr == nil {
				firstErr = fmt.Errorf("刷新 %s: %w", t, err)
			}
			continue
		}
		done++
		s.refreshes.Add(1)
		s.rowsCopied.Add(n)
	}
	if done > 0 {
		s.lastSync.Store(time.Now().UnixNano())
	}
	return done, firstErr
}

// Poll 用一条 CHECKSUM TABLE 比对全部目录表，返回校验和变了的表。
// 第一次（没有基线）只记基线、不报变化；media_person_view 是视图，校验和恒为 0，
// 它的内容来自 media_person 等基表，基表变化会连带把依赖它的查询刷新到位。
func (s *Syncer) Poll(ctx context.Context) ([]string, error) {
	sums, err := s.checksums(ctx)
	if err != nil {
		return nil, err
	}
	s.polls.Add(1)
	s.lastPoll.Store(time.Now().UnixNano())

	var changed []string
	s.mu.Lock()
	for t, v := range sums {
		prev, ok := s.checksum[t]
		if !ok {
			s.checksum[t] = v
			continue
		}
		if prev != v {
			s.checksum[t] = v
			changed = append(changed, t)
		}
	}
	s.mu.Unlock()
	sort.Strings(changed)
	return changed, nil
}

// checksums 读全部目录表的 CHECKSUM TABLE（一次往返）。表名回的是 db.table，取 table 部分。
func (s *Syncer) checksums(ctx context.Context) (map[string]string, error) {
	quoted := make([]string, 0, len(s.tables))
	for _, t := range s.tables {
		quoted = append(quoted, mysqlQuote(t))
	}
	rs, err := s.my.QueryContext(ctx, "CHECKSUM TABLE "+strings.Join(quoted, ","))
	if err != nil {
		return nil, fmt.Errorf("CHECKSUM TABLE: %w", err)
	}
	defer rs.Close()
	out := make(map[string]string, len(s.tables))
	for rs.Next() {
		var name string
		var sum sql.NullInt64
		if err := rs.Scan(&name, &sum); err != nil {
			return nil, err
		}
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[i+1:]
		}
		if sum.Valid {
			out[name] = fmt.Sprint(sum.Int64)
		} else {
			out[name] = ""
		}
	}
	return out, rs.Err()
}

// refreshTable 在 SQLite 事务里整表替换一张表：DELETE + 逐行 INSERT 同事务，读不到半张表。
func (s *Syncer) refreshTable(ctx context.Context, table string) (int64, error) {
	cols, ok := s.cols[table]
	if !ok {
		return 0, fmt.Errorf("未知目录表 %s", table)
	}
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	tx, err := s.lite.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+quoteIdent(table)); err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	n, err := copyInto(ctx, s.my, tx, table, cols)
	if err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

func (s *Syncer) noteErr(err error) {
	s.errMu.Lock()
	s.lastErr = err.Error()
	s.lastErrAt = time.Now()
	s.errMu.Unlock()
	s.log.Warn("sqlite mirror sync failed", "err", err)
}

// publish 把当前状态挂到包级变量，供 /healthz 读。
func (s *Syncer) publish() {
	s.mu.Lock()
	pending := make([]string, 0, len(s.dirty))
	for t := range s.dirty {
		pending = append(pending, t)
	}
	s.mu.Unlock()
	sort.Strings(pending)

	st := &SyncState{
		Mode:       "read",
		Tables:     len(s.tables),
		IntervalMs: s.interval.Milliseconds(),
		Pending:    pending,
		Polls:      s.polls.Load(),
		Refreshes:  s.refreshes.Load(),
		RowsCopied: s.rowsCopied.Load(),
	}
	if v := s.lastPoll.Load(); v > 0 {
		t := time.Unix(0, v)
		st.LastPollAt = t.Format(time.RFC3339)
		st.LagSeconds = int64(time.Since(t).Seconds())
	}
	if v := s.lastSync.Load(); v > 0 {
		st.LastSyncAt = time.Unix(0, v).Format(time.RFC3339)
	}
	s.errMu.Lock()
	st.LastError = s.lastErr
	if !s.lastErrAt.IsZero() {
		st.LastErrorAt = s.lastErrAt.Format(time.RFC3339)
	}
	s.errMu.Unlock()
	// 超过三个轮询周期没成功对账，或者还有待刷新表，就算"过期"：读是能读，但要让人知道不是最新
	st.Stale = len(pending) > 0 || st.LagSeconds > int64(3*s.interval.Seconds())
	currentState.Store(st)
}
