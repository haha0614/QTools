package store

// 站端编辑（phase 3c-3 第一段）：标签字典 / 视频元信息 / 简介 / 相册标题备注。
// 写接口由调用方先过 RequireWritable（off/local 档 403）。

import (
	"context"
	"database/sql"
	"strings"
	"unicode/utf8"
)

// MarkerInput 是 markers 数组的一项。
type MarkerInput struct {
	Pos    float64
	EndPos *float64
	Label  *string
	Color  *string
}

// MetaPatch 是 PUT /api/media/video/{id}/meta 的入参（Set 标记字段出现过）。
type MetaPatch struct {
	Rating       *int
	RatingSet    bool
	TagIDs       []int64
	TagIDsSet    bool
	AddTagIDs    []int64
	RemoveTagIDs []int64
	Markers      []MarkerInput
	MarkersSet   bool
}

// StationTags 标签字典（站端匿名只读，与 /admin/tags 同一份数据）。
func (s *Store) StationTags(ctx context.Context) ([]map[string]any, error) {
	return s.AdminTags(ctx)
}

type videoMetaRow struct {
	id            string
	rootID        sql.NullInt64
	contentRating sql.NullString
	rating        sql.NullInt64
	dur           sql.NullFloat64
	fps           sql.NullFloat64
	synopsis      sql.NullString
}

func (s *Store) videoMetaRow(ctx context.Context, id string, visibleOnly bool) (*videoMetaRow, error) {
	q := `SELECT id, root_id, content_rating, rating, dur, fps, synopsis FROM media_video WHERE id = ?`
	if visibleOnly {
		q += ` AND hidden = 0`
	}
	var r videoMetaRow
	err := s.db.QueryRowContext(ctx, q, id).Scan(&r.id, &r.rootID, &r.contentRating, &r.rating, &r.dur, &r.fps, &r.synopsis)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) videoTagNodes(ctx context.Context, videoID string) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT t.id, t.name, t.color FROM media_video_tag v
		 JOIN media_tag t ON t.id = v.tag_id
		 WHERE v.video_id = ? ORDER BY t.name ASC`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var name string
		var color sql.NullString
		if err := rows.Scan(&id, &name, &color); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "color": strPtr(color)})
	}
	return out, rows.Err()
}

func (s *Store) markerNodes(ctx context.Context, videoID string) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, pos, end_pos, label, color FROM media_video_marker
		 WHERE video_id = ? ORDER BY pos ASC, id ASC`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var pos float64
		var end sql.NullFloat64
		var label, color sql.NullString
		if err := rows.Scan(&id, &pos, &end, &label, &color); err != nil {
			return nil, err
		}
		var endVal any
		if end.Valid {
			endVal = end.Float64
		}
		out = append(out, map[string]any{
			"id": id, "pos": pos, "endPos": endVal, "label": strPtr(label), "color": strPtr(color),
		})
	}
	return out, rows.Err()
}

// VideoMeta 站端读元信息：{id,rating,tags,persons,studios,markers,fps?,dur?}。
func (s *Store) VideoMeta(ctx context.Context, id string) (map[string]any, error) {
	r, err := s.videoMetaRow(ctx, strings.TrimSpace(id), true)
	if err != nil {
		return nil, err
	}
	// 与 /video/{id} 同口径：所属根收紧或分级对游客隐藏 → 404（Java 站端 meta 也会 404）
	vis, err := s.loadVisibility(ctx)
	if err != nil {
		return nil, err
	}
	if vis.rootHidden(r.rootID) || vis.ratingHidden(nullStringValue(r.contentRating)) {
		return nil, ErrNotFound
	}
	tags, err := s.videoTagNodes(ctx, r.id)
	if err != nil {
		return nil, err
	}
	persons := []map[string]any{}
	prows, err := s.db.QueryContext(ctx,
		`SELECT a.person_id, p.name, a.role FROM media_video_actor a
		 JOIN media_person p ON p.id = a.person_id
		 WHERE a.video_id = ? ORDER BY a.role IS NULL, a.role ASC, p.name ASC`, r.id)
	if err != nil {
		return nil, err
	}
	for prows.Next() {
		var pid int64
		var name string
		var role sql.NullString
		if err := prows.Scan(&pid, &name, &role); err != nil {
			prows.Close()
			return nil, err
		}
		node := map[string]any{"id": pid, "name": name}
		if role.Valid && strings.TrimSpace(role.String) != "" {
			node["role"] = role.String
		}
		persons = append(persons, node)
	}
	prows.Close()

	studios := []map[string]any{}
	srows, err := s.db.QueryContext(ctx,
		`SELECT s.id, s.name FROM media_video_studio vs
		 JOIN media_studio s ON s.id = vs.studio_id
		 WHERE vs.video_id = ? AND s.hidden = 0 ORDER BY s.name ASC`, r.id)
	if err != nil {
		return nil, err
	}
	for srows.Next() {
		var sid int64
		var name string
		if err := srows.Scan(&sid, &name); err != nil {
			srows.Close()
			return nil, err
		}
		studios = append(studios, map[string]any{"id": sid, "name": name})
	}
	srows.Close()

	markers, err := s.markerNodes(ctx, r.id)
	if err != nil {
		return nil, err
	}
	var rating any
	if r.rating.Valid {
		rating = r.rating.Int64
	}
	out := map[string]any{
		"id": r.id, "rating": rating, "tags": tags, "persons": persons,
		"studios": studios, "markers": markers,
	}
	if r.fps.Valid {
		out["fps"] = r.fps.Float64
	}
	if r.dur.Valid {
		out["dur"] = r.dur.Float64
	}
	return out, nil
}

func distinctPositiveIDs(ids []int64, field string) ([]int64, error) {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, NewError(400, field+" 里含非法 id")
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) > 100 {
		return nil, NewError(400, field+" 最多 100 个")
	}
	return out, nil
}

func (s *Store) requireTagsExist(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	ph := "?" + strings.Repeat(",?", len(ids)-1)
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	var found int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media_tag WHERE id IN (`+ph+`)`, args...).Scan(&found); err != nil {
		return err
	}
	if found != len(ids) {
		return NewError(400, "存在未知的标签 id（提供 "+itoaSmall(len(ids))+" 个，命中 "+itoaSmall(found)+" 个）")
	}
	return nil
}

func (s *Store) recomputeTagUseCount(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	ph := "?" + strings.Repeat(",?", len(ids)-1)
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE media_tag t SET t.use_count = (SELECT COUNT(*) FROM media_video_tag v WHERE v.tag_id = t.id)
		 WHERE t.id IN (`+ph+`)`, args...)
	return err
}

func (s *Store) insertVideoTags(ctx context.Context, videoID string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	ph := "?" + strings.Repeat(",?", len(ids)-1)
	args := make([]any, 0, len(ids)+1)
	args = append(args, videoID)
	for _, id := range ids {
		args = append(args, id)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT IGNORE INTO media_video_tag (video_id, facet, name, tag_id)
		 SELECT ?, '标签', t.name, t.id FROM media_tag t WHERE t.id IN (`+ph+`)`, args...)
	return err
}

func checkMarkerFields(m MarkerInput) error {
	if m.Pos < 0 {
		return NewError(400, "标记时间点不能为负")
	}
	if m.EndPos != nil {
		if *m.EndPos < 0 {
			return NewError(400, "标记结束时间不能为负")
		}
		if *m.EndPos <= m.Pos {
			return NewError(400, "标记结束时间必须大于起始时间")
		}
	}
	if m.Label != nil && utf8.RuneCountInString(*m.Label) > 64 {
		return NewError(400, "标记名最长 64 个字符")
	}
	if m.Color != nil && utf8.RuneCountInString(*m.Color) > 16 {
		return NewError(400, "标记颜色最长 16 个字符（建议 #RRGGBB）")
	}
	return nil
}

// UpdateVideoMeta 站端写元信息；返回 {rating,tags,markers}（与 Java metaNode 同形）。
func (s *Store) UpdateVideoMeta(ctx context.Context, id string, patch MetaPatch) (map[string]any, error) {
	r, err := s.videoMetaRow(ctx, strings.TrimSpace(id), false)
	if err != nil {
		return nil, err
	}
	anything := patch.RatingSet || patch.TagIDsSet || len(patch.AddTagIDs) > 0 ||
		len(patch.RemoveTagIDs) > 0 || patch.MarkersSet
	if !anything {
		return nil, NewError(400, "body 里没有任何可写字段（rating / tagIds / addTagIds / removeTagIds / markers）")
	}

	if patch.RatingSet {
		if patch.Rating != nil && (*patch.Rating < 0 || *patch.Rating > 100) {
			return nil, NewError(400, "rating 必须在 0-100 之间（null 表示清空）")
		}
		var v any
		if patch.Rating != nil {
			v = *patch.Rating
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE media_video SET rating = ? WHERE id = ?`, v, r.id); err != nil {
			return nil, err
		}
		if patch.Rating != nil {
			r.rating = sql.NullInt64{Int64: int64(*patch.Rating), Valid: true}
		} else {
			r.rating = sql.NullInt64{}
		}
	}

	touched := map[int64]bool{}
	if patch.TagIDsSet {
		full, err := distinctPositiveIDs(patch.TagIDs, "tagIds")
		if err != nil {
			return nil, err
		}
		// Java 是先删后校验（靠 @Transactional 回滚）；Go 没有事务，必须先校验再删，
		// 否则未知标签 id 会把整片标签删空（与 Java 的最终结果一致，且不会丢数据）。
		if len(full) > 0 {
			if err := s.requireTagsExist(ctx, full); err != nil {
				return nil, err
			}
		}
		if _, err := s.db.ExecContext(ctx,
			`DELETE FROM media_video_tag WHERE video_id = ? AND tag_id IS NOT NULL`, r.id); err != nil {
			return nil, err
		}
		if len(full) > 0 {
			if err := s.insertVideoTags(ctx, r.id, full); err != nil {
				return nil, err
			}
		}
		for _, id := range full {
			touched[id] = true
		}
	}
	if len(patch.RemoveTagIDs) > 0 {
		remove, err := distinctPositiveIDs(patch.RemoveTagIDs, "removeTagIds")
		if err != nil {
			return nil, err
		}
		ph := "?" + strings.Repeat(",?", len(remove)-1)
		args := []any{r.id}
		for _, id := range remove {
			args = append(args, id)
		}
		if _, err := s.db.ExecContext(ctx,
			`DELETE FROM media_video_tag WHERE video_id = ? AND tag_id IN (`+ph+`)`, args...); err != nil {
			return nil, err
		}
		for _, id := range remove {
			touched[id] = true
		}
	}
	if len(patch.AddTagIDs) > 0 {
		add, err := distinctPositiveIDs(patch.AddTagIDs, "addTagIds")
		if err != nil {
			return nil, err
		}
		if err := s.requireTagsExist(ctx, add); err != nil {
			return nil, err
		}
		if err := s.insertVideoTags(ctx, r.id, add); err != nil {
			return nil, err
		}
		for _, id := range add {
			touched[id] = true
		}
	}
	if patch.TagIDsSet || len(touched) > 0 {
		ids := make([]int64, 0, len(touched))
		for id := range touched {
			ids = append(ids, id)
		}
		if err := s.recomputeTagUseCount(ctx, ids); err != nil {
			return nil, err
		}
	}

	if patch.MarkersSet {
		if len(patch.Markers) > 100 {
			return nil, NewError(400, "单个视频标记最多 100 条")
		}
		for _, m := range patch.Markers {
			if err := checkMarkerFields(m); err != nil {
				return nil, err
			}
			if r.dur.Valid && m.Pos > r.dur.Float64 {
				return nil, NewError(400, "标记时间点超过视频时长")
			}
			if r.dur.Valid && m.EndPos != nil && *m.EndPos > r.dur.Float64 {
				return nil, NewError(400, "标记结束时间超过视频时长")
			}
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM media_video_marker WHERE video_id = ?`, r.id); err != nil {
			return nil, err
		}
		for _, m := range patch.Markers {
			if _, err := s.db.ExecContext(ctx,
				`INSERT INTO media_video_marker (video_id, pos, end_pos, label, color) VALUES (?, ?, ?, ?, ?)`,
				r.id, m.Pos, m.EndPos, m.Label, m.Color); err != nil {
				return nil, err
			}
		}
	}

	InvalidateIndex()
	tags, err := s.videoTagNodes(ctx, r.id)
	if err != nil {
		return nil, err
	}
	markers, err := s.markerNodes(ctx, r.id)
	if err != nil {
		return nil, err
	}
	var rating any
	if r.rating.Valid {
		rating = r.rating.Int64
	}
	return map[string]any{"rating": rating, "tags": tags, "markers": markers}, nil
}

// VideoSynopsis 读简介（不过滤 hidden，与 Java requireVideo 同口径）。
func (s *Store) VideoSynopsis(ctx context.Context, id string) (map[string]any, error) {
	r, err := s.videoMetaRow(ctx, strings.TrimSpace(id), false)
	if err != nil {
		return nil, err
	}
	var synopsis any
	if text := strings.TrimSpace(r.synopsis.String); text != "" {
		synopsis = text
	}
	return map[string]any{"id": r.id, "synopsis": synopsis}, nil
}

// UpdateVideoSynopsis 写简介（trim 后纯空白 = 清空；≤8000 字符）。
func (s *Store) UpdateVideoSynopsis(ctx context.Context, id string, synopsis *string) (map[string]any, error) {
	r, err := s.videoMetaRow(ctx, strings.TrimSpace(id), false)
	if err != nil {
		return nil, err
	}
	var clean any
	if synopsis != nil {
		text := strings.TrimSpace(*synopsis)
		if text != "" {
			if utf8.RuneCountInString(text) > 8000 {
				return nil, NewError(400, "简介最多 8000 字符")
			}
			clean = text
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE media_video SET synopsis = ? WHERE id = ?`, clean, r.id); err != nil {
		return nil, err
	}
	InvalidateIndex()
	return map[string]any{"id": r.id, "synopsis": clean}, nil
}

// UpdateAlbumTitle 站端改册名（置 title_pinned=1，重扫不覆盖）。
func (s *Store) UpdateAlbumTitle(ctx context.Context, id, title string) (map[string]any, error) {
	albumID := strings.TrimSpace(id)
	var exists int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media_album WHERE id = ? AND hidden = 0 AND (confirmed IS NULL OR confirmed = 1)`,
		albumID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, NewError(404, "相册不存在："+albumID)
	}
	name := strings.TrimSpace(title)
	if name == "" {
		return nil, NewError(400, "册名不能为空")
	}
	if utf8.RuneCountInString(name) > 200 {
		return nil, NewError(400, "册名最长 200 个字符")
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE media_album SET title = ?, title_pinned = 1 WHERE id = ?`, name, albumID); err != nil {
		return nil, err
	}
	InvalidateIndex()
	return map[string]any{"id": albumID, "title": name, "titlePinned": true}, nil
}

// UpdateAlbumNote 站端改册备注（纯空白 = 清空；≤1000 字符）。
func (s *Store) UpdateAlbumNote(ctx context.Context, id string, note *string) (map[string]any, error) {
	albumID := strings.TrimSpace(id)
	var exists int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media_album WHERE id = ? AND hidden = 0 AND (confirmed IS NULL OR confirmed = 1)`,
		albumID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, NewError(404, "相册不存在："+albumID)
	}
	text := ""
	if note != nil {
		text = *note
	}
	if utf8.RuneCountInString(text) > 1000 {
		return nil, NewError(400, "备注最长 1000 个字符")
	}
	var stored any
	if strings.TrimSpace(text) != "" {
		stored = text
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE media_album SET note = ? WHERE id = ?`, stored, albumID); err != nil {
		return nil, err
	}
	InvalidateIndex()
	return map[string]any{"id": albumID, "note": stored}, nil
}
