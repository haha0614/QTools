package store

// 实时取帧需要的最小视频信息（/api/media/frame/{id}）。
//
// 口径与 Java 的 MediaVideoMapper.selectVideoById 一致：**只滤 hidden**，
// 库根可见性与文件路径校验交给 ResolveMedia —— 它和 /api/media/file 走同一条路，
// 那一条已经对 8080 比对过（0 差异），不要在取帧这里再造一套判断。

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
)

// FrameSource 是一条可被取帧的视频。
type FrameSource struct {
	ID          string
	Rel         string
	RootID      *int64
	Dur         float64 // 秒；<= 0 表示未知（Java 用 -1）
	ContentHash string  // 帧缓存的分桶名（内容哈希优先，缺了退回 id）
}

// FrameSourceOf 读一条 hidden = 0 的视频。
func (s *Store) FrameSourceOf(ctx context.Context, id string) (*FrameSource, error) {
	if !safeID.MatchString(id) {
		return nil, ErrForbidden
	}
	var (
		v      FrameSource
		rel    sql.NullString
		rootID sql.NullInt64
		dur    sql.NullFloat64
		hash   sql.NullString
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, rel_path, root_id, dur, content_hash FROM media_video WHERE id = ? AND hidden = 0`, id).
		Scan(&v.ID, &rel, &rootID, &dur, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	v.Rel = rel.String
	if rootID.Valid {
		v.RootID = &rootID.Int64
	}
	v.Dur = dur.Float64
	v.ContentHash = hash.String
	return &v, nil
}

// FrameCachePath 是整秒取帧的落盘位置：<thumbs>/frames/<content_hash|id>/<秒>.jpg。
// 与 Java 的 MediaFrameServiceImpl#cacheFile 同一套命名，两边共用同一份缓存。
func (s *Store) FrameCachePath(id, contentHash string, sec int) string {
	bucket := id
	if h := strings.ToLower(strings.TrimSpace(contentHash)); safeContentHash.MatchString(h) {
		bucket = h
	}
	return filepath.Join(s.thumbsRoot(), "frames", bucket, strconv.Itoa(sec)+".jpg")
}
