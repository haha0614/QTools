package store

// 扫描任务（phase 3c-3b-4）：media_scan_job 的读写。
// 任务生命周期按 Java MediaScanServiceImpl 的 SQL 逐条复刻（含启动自愈的日志后缀）。

import (
	"context"
	"database/sql"
	"strconv"
	"time"
)

// ScanJob 是 media_scan_job 的一行。Log 只在按 id 查询时装载
// （Java 的 selectRecentJobs 不取 log 列，列表里的 logTail 因此恒为空数组）。
type ScanJob struct {
	ID         int64
	Type       string
	Status     string
	Total      int
	Done       int
	StartedAt  time.Time
	FinishedAt sql.NullTime
	Log        sql.NullString
}

const scanJobColumns = "id, type, status, total, done, started_at, finished_at"

// InsertScanJob 对应 Java insertJob：status=running、total/done 归零、started_at=now()。
func (s *Store) InsertScanJob(ctx context.Context, jobType string) (*ScanJob, error) {
	res, err := s.db.ExecContext(ctx,
		"insert into media_scan_job (type, status, total, done, started_at) values (?, 'running', 0, 0, now())", jobType)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.ScanJobByID(ctx, id)
}

// UpdateScanProgress 对应 Java updateProgress（每 10 行刷一次）。
func (s *Store) UpdateScanProgress(ctx context.Context, id int64, total, done int) error {
	_, err := s.db.ExecContext(ctx,
		"update media_scan_job set total = ?, done = ? where id = ?", total, done, id)
	return err
}

// FinishScanJob 对应 Java finishJob：落终态、计数、日志尾部与结束时间。
func (s *Store) FinishScanJob(ctx context.Context, id int64, status string, total, done int, logText string, finishedAt time.Time) error {
	_, err := s.db.ExecContext(ctx,
		"update media_scan_job set status = ?, total = ?, done = ?, log = ?, finished_at = ? where id = ?",
		status, total, done, logText, finishedAt, id)
	return err
}

// CountRunningScans 对应 Java countRunning：DB 侧残留的 running 行也算「有任务在跑」。
func (s *Store) CountRunningScans(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		"select count(*) from media_scan_job where status = 'running'").Scan(&n)
	return n, err
}

// FailRunningScans 对应 Java 启动自愈：进程重启时把遗留 running 置 failed 并追加说明。
func (s *Store) FailRunningScans(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		"update media_scan_job set status = 'failed', finished_at = now(), log = concat(coalesce(log, ''), ?) where status = 'running'",
		"\n== 后端重启：上次任务被中断，已自动收尾 ==\n")
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// LatestScan 对应 Java selectLatest；表为空返回 (nil, nil)，视图层输出 {"id":null,"status":null}。
func (s *Store) LatestScan(ctx context.Context) (*ScanJob, error) {
	row := s.db.QueryRowContext(ctx,
		"select "+scanJobColumns+", log from media_scan_job order by id desc limit 1")
	return scanJobFrom(row, true)
}

// ScanJobByID 对应 Java selectJobById；不存在返回 (nil, nil)。
func (s *Store) ScanJobByID(ctx context.Context, id int64) (*ScanJob, error) {
	row := s.db.QueryRowContext(ctx,
		"select "+scanJobColumns+", log from media_scan_job where id = ?", id)
	return scanJobFrom(row, true)
}

// RecentScans 对应 Java selectRecentJobs：不取 log 列，按 id desc。
func (s *Store) RecentScans(ctx context.Context, limit int) ([]*ScanJob, error) {
	rows, err := s.db.QueryContext(ctx,
		"select "+scanJobColumns+" from media_scan_job order by id desc limit "+strconv.Itoa(limit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*ScanJob, 0, limit)
	for rows.Next() {
		var job ScanJob
		if err := rows.Scan(&job.ID, &job.Type, &job.Status, &job.Total, &job.Done, &job.StartedAt, &job.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, &job)
	}
	return out, rows.Err()
}

type scanJobScanner interface {
	Scan(dest ...any) error
}

func scanJobFrom(row scanJobScanner, withLog bool) (*ScanJob, error) {
	var job ScanJob
	if withLog {
		err := row.Scan(&job.ID, &job.Type, &job.Status, &job.Total, &job.Done, &job.StartedAt, &job.FinishedAt, &job.Log)
		if err == sql.ErrNoRows {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &job, nil
	}
	err := row.Scan(&job.ID, &job.Type, &job.Status, &job.Total, &job.Done, &job.StartedAt, &job.FinishedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &job, nil
}
