package store

// 站端工作室三条只读的查询。
//
// 口径照抄 Java MediaStudioServiceImpl（studioBriefList / studioDetail / studioVideos）：
//   - 列表只出 hidden = 0，顺序 sort,name,id；videoCount 是 media_video_studio 的相关子查询（不过滤 media_video.hidden）；
//   - 详情与分页都先判存在性：不存在或 hidden = 1 都是 404「工作室不存在: <id>」；
//   - 分页顺序 folder,title,id；参数夹取与 Java 的 PAGE_SIZE_DEFAULT / PAGE_SIZE_MAX 一致。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
)

// StationStudioBrief 是 /api/media/studios 的元素（字段顺序照 Java 的 LinkedHashMap）。
type StationStudioBrief struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Alias      *string `json:"alias"`
	UseCount   int64   `json:"useCount"`
	VideoCount int64   `json:"videoCount"`
}

// StationStudioDetail 是 /api/media/studio/{id} 的响应（站端分支，不含 sort/hidden/createdAt）。
type StationStudioDetail struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Alias      *string `json:"alias"`
	Note       *string `json:"note"`
	AvatarPath *string `json:"avatarPath"`
	UseCount   int64   `json:"useCount"`
	VideoCount int64   `json:"videoCount"`
}

// StationStudioVideoRow 是工作室名下视频分页的一行；MyBatis 的 Map 结果不写 null 列，故用 omitempty 对齐。
type StationStudioVideoRow struct {
	ID     string       `json:"id"`
	Title  *string      `json:"title,omitempty"`
	Folder *string      `json:"folder,omitempty"`
	Rel    *string      `json:"rel,omitempty"`
	Size   *int64       `json:"size,omitempty"`
	Dur    *json.Number `json:"dur,omitempty"`
	W      *int         `json:"w,omitempty"`
	H      *int         `json:"h,omitempty"`
	Poster *string      `json:"poster,omitempty"`
}

// StationStudios 返回游客可见的工作室清单。
func (s *Store) StationStudios(ctx context.Context) ([]StationStudioBrief, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT s.id, s.name, s.alias, s.use_count,
		        (SELECT COUNT(DISTINCT vs.video_id) FROM media_video_studio vs WHERE vs.studio_id = s.id) AS video_count
		 FROM media_studio s
		 WHERE s.hidden = 0
		 ORDER BY s.sort ASC, s.name ASC, s.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StationStudioBrief{}
	for rows.Next() {
		var (
			node       StationStudioBrief
			alias      sql.NullString
			useCount   sql.NullInt64
			videoCount sql.NullInt64
		)
		if err := rows.Scan(&node.ID, &node.Name, &alias, &useCount, &videoCount); err != nil {
			return nil, err
		}
		node.Alias = strPtr(alias)
		node.UseCount = useCount.Int64
		node.VideoCount = videoCount.Int64
		out = append(out, node)
	}
	return out, rows.Err()
}

// StationStudio 返回工作室详情；不存在或 hidden = 1 都是 404（与 Java 同一条文案）。
func (s *Store) StationStudio(ctx context.Context, id int64) (*StationStudioDetail, error) {
	var (
		node                         StationStudioDetail
		alias, note, avatar          sql.NullString
		useCount, videoCount, hidden sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT s.id, s.name, s.alias, s.note, s.avatar_path, s.use_count, s.hidden,
		        (SELECT COUNT(DISTINCT vs.video_id) FROM media_video_studio vs WHERE vs.studio_id = s.id) AS video_count
		 FROM media_studio s
		 WHERE s.id = ?`, id).Scan(
		&node.ID, &node.Name, &alias, &note, &avatar, &useCount, &hidden, &videoCount)
	if err == sql.ErrNoRows {
		return nil, stationStudioNotFound(id)
	}
	if err != nil {
		return nil, err
	}
	if hidden.Valid && hidden.Int64 == 1 {
		return nil, stationStudioNotFound(id)
	}
	node.Alias = strPtr(alias)
	node.Note = strPtr(note)
	node.AvatarPath = strPtr(avatar)
	node.UseCount = useCount.Int64
	node.VideoCount = videoCount.Int64
	return &node, nil
}

// StationStudioVideos 返回工作室名下视频分页；存在性判定先于列表查询。
func (s *Store) StationStudioVideos(ctx context.Context, id int64, page, size int) (*Page[StationStudioVideoRow], error) {
	if _, err := s.stationStudioVisible(ctx, id); err != nil {
		return nil, err
	}
	page, size = safePage(page, size)
	const where = `v.hidden = 0
	   AND EXISTS (SELECT 1 FROM media_video_studio vs WHERE vs.video_id = v.id AND vs.studio_id = ?)`

	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_video v WHERE `+where, id).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT v.id, v.title, v.folder, v.rel_path, v.size, v.dur, v.w, v.h, v.poster_path
		 FROM media_video v
		 WHERE `+where+`
		 ORDER BY v.folder ASC, v.title ASC, v.id ASC
		 LIMIT ?, ?`, id, (page-1)*size, size)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := Page[StationStudioVideoRow]{Rows: []StationStudioVideoRow{}, Total: total, Page: page, Size: size}
	for rows.Next() {
		var (
			r                  StationStudioVideoRow
			title, rel, poster sql.NullString
			sizeBytes          sql.NullInt64
			dur                sql.NullFloat64
			w, h               sql.NullInt64
		)
		if err := rows.Scan(&r.ID, &title, &r.Folder, &rel, &sizeBytes, &dur, &w, &h, &poster); err != nil {
			return nil, err
		}
		r.Title = strPtr(title)
		r.Rel = strPtr(rel)
		r.Size = i64Ptr(sizeBytes)
		r.Dur = decimalNumber(dur, 2)
		r.W = intPtr(w)
		r.H = intPtr(h)
		r.Poster = strPtr(poster)
		out.Rows = append(out.Rows, r)
	}
	return &out, rows.Err()
}

// stationStudioVisible 只判存在性与可见性（分页前的 404 判定）。
func (s *Store) stationStudioVisible(ctx context.Context, id int64) (bool, error) {
	var hidden sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT s.hidden FROM media_studio s WHERE s.id = ?`, id).Scan(&hidden)
	if err == sql.ErrNoRows {
		return false, stationStudioNotFound(id)
	}
	if err != nil {
		return false, err
	}
	if hidden.Valid && hidden.Int64 == 1 {
		return false, stationStudioNotFound(id)
	}
	return true, nil
}

func stationStudioNotFound(id int64) error {
	return NewError(404, fmt.Sprintf("工作室不存在: %d", id))
}

// decimalNumber 保留 DECIMAL 的标度：MySQL 的 15.40 经 float 会变成 15.4，与 Java 的 BigDecimal 形态不一致。
func decimalNumber(v sql.NullFloat64, scale int) *json.Number {
	if !v.Valid {
		return nil
	}
	n := json.Number(strconv.FormatFloat(v.Float64, 'f', scale, 64))
	return &n
}
