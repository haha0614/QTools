package store

// 管理端编辑弹层（phase 3c-3b-2）：视频 meta / 人物 / 工作室的读与全量替换。
// Java 侧 video id 是字符串：非法 id 走 404「视频不存在: <id>」，不是 400。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	personIDsMax = 50
	studioIDsMax = 50
	roleMax      = 32
	amateurName  = "素人"
)

// requireVideoAny 不过滤 hidden 取视频（Java selectVideoAnyById 同口径）。
func (s *Store) requireVideoAny(ctx context.Context, id string) (*videoMetaRow, error) {
	vid := strings.TrimSpace(id)
	if vid == "" {
		return nil, NewError(400, "missing video id")
	}
	r, err := s.videoMetaRow(ctx, vid, false)
	if errors.Is(err, ErrNotFound) {
		return nil, NewError(404, "视频不存在: "+vid)
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Store) metaNode(ctx context.Context, r *videoMetaRow) (map[string]any, error) {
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

// AdminVideoMeta 管理端视频 meta：{rating,tags,markers}（Java metaNode）。
func (s *Store) AdminVideoMeta(ctx context.Context, id string) (map[string]any, error) {
	r, err := s.requireVideoAny(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.metaNode(ctx, r)
}

// AdminUpdateVideoMeta 管理端写 meta：语义与站端一致，仅 404 文案按 Java 管理端。
func (s *Store) AdminUpdateVideoMeta(ctx context.Context, id string, patch MetaPatch) (map[string]any, error) {
	r, err := s.requireVideoAny(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.UpdateVideoMeta(ctx, r.id, patch)
}

// AdminVideoPersons 管理端读视频人物：[{id,name,alias,role}]（四键恒输出；不校验视频存在）。
func (s *Store) AdminVideoPersons(ctx context.Context, videoID string) ([]map[string]any, error) {
	vid := strings.TrimSpace(videoID)
	if vid == "" {
		return nil, NewError(400, "missing video id")
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT a.person_id, p.name, p.alias, a.role FROM media_video_actor a
		 JOIN media_person p ON p.id = a.person_id
		 WHERE a.video_id = ? ORDER BY a.role IS NULL, a.role ASC, p.name ASC`, vid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var pid int64
		var name string
		var alias, role sql.NullString
		if err := rows.Scan(&pid, &name, &alias, &role); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": pid, "name": name, "alias": strPtr(alias), "role": strPtr(role)})
	}
	return out, rows.Err()
}

// AdminVideoStudios 管理端读视频工作室：[{id,name}]（hidden=0，不校验视频存在）。
func (s *Store) AdminVideoStudios(ctx context.Context, videoID string) ([]map[string]any, error) {
	vid := strings.TrimSpace(videoID)
	if vid == "" {
		return nil, NewError(400, "missing video id")
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT s.id, s.name FROM media_video_studio vs
		 JOIN media_studio s ON s.id = vs.studio_id
		 WHERE vs.video_id = ? AND s.hidden = 0 ORDER BY s.name ASC, s.id ASC`, vid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name})
	}
	return out, rows.Err()
}

// adminPersonActors 写接口回包用：mapper 裸行键 personId（与 Java PUT 回包一致）。
func (s *Store) adminPersonActors(ctx context.Context, videoID string) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT a.person_id, p.name, p.alias, a.role FROM media_video_actor a
		 JOIN media_person p ON p.id = a.person_id
		 WHERE a.video_id = ? ORDER BY a.role IS NULL, a.role ASC, p.name ASC`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var pid int64
		var name string
		var alias, role sql.NullString
		if err := rows.Scan(&pid, &name, &alias, &role); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"personId": pid, "name": name, "alias": strPtr(alias), "role": strPtr(role)})
	}
	return out, rows.Err()
}

// adminStudioNodes 写接口回包用：[{id,name,alias}]（name asc, id asc，不过滤 hidden）。
func (s *Store) adminStudioNodes(ctx context.Context, videoID string) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT s.id, s.name, s.alias FROM media_video_studio vs
		 JOIN media_studio s ON s.id = vs.studio_id
		 WHERE vs.video_id = ? ORDER BY s.name ASC, s.id ASC`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var name string
		var alias sql.NullString
		if err := rows.Scan(&id, &name, &alias); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "name": name, "alias": strPtr(alias)})
	}
	return out, rows.Err()
}

// dedupeIDs 去重保序（Java distinctIds 的 LinkedHashSet 口径）。
func dedupeIDs(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func qMarks(n int) string {
	return "?" + strings.Repeat(",?", n-1)
}

func idArgs(ids []int64) []any {
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	return args
}

func (s *Store) countByIDs(ctx context.Context, table string, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM `+table+` WHERE id IN (`+qMarks(len(ids))+`)`, idArgs(ids)...).Scan(&n)
	return n, err
}

func (s *Store) requirePersonsExist(ctx context.Context, ids []int64) error {
	hit, err := s.countByIDs(ctx, "media_person", ids)
	if err != nil {
		return err
	}
	if hit != len(ids) {
		return NewError(400, fmt.Sprintf("personIds 里有不存在的人物 id（提交 %d 个，实际命中 %d 个）", len(ids), hit))
	}
	return nil
}

func (s *Store) requireStudiosExist(ctx context.Context, ids []int64) error {
	hit, err := s.countByIDs(ctx, "media_studio", ids)
	if err != nil {
		return err
	}
	if hit != len(ids) {
		return NewError(400, fmt.Sprintf("studioIds 里有不存在的工作室 id（提交 %d 个，实际命中 %d 个）", len(ids), hit))
	}
	return nil
}

func (s *Store) personIDByName(ctx context.Context, name string) (int64, bool, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM media_person WHERE name = ? ORDER BY id ASC LIMIT 1`, name).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func (s *Store) personIDsOfVideo(ctx context.Context, videoID string) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT person_id FROM media_video_actor WHERE video_id = ? AND person_id IS NOT NULL`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) studioIDsOfVideo(ctx context.Context, videoID string) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT studio_id FROM media_video_studio WHERE video_id = ?`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// recomputePersonUseCount 重算人物引用数（Java 同 SQL；不过滤 hidden）。
func (s *Store) recomputePersonUseCount(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE media_person p SET p.use_count = (SELECT COUNT(*) FROM media_video_actor a WHERE a.person_id = p.id) WHERE p.id IN (`+qMarks(len(ids))+`)`,
		idArgs(ids)...)
	return err
}

// recomputeStudioUseCount 重算工作室引用数。
func (s *Store) recomputeStudioUseCount(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE media_studio st SET st.use_count = (SELECT COUNT(*) FROM media_video_studio v WHERE v.studio_id = st.id) WHERE st.id IN (`+qMarks(len(ids))+`)`,
		idArgs(ids)...)
	return err
}

// AdminUpdateVideoPersons 全量替换视频人物（Java MediaPersonServiceImpl.updateVideoPersons 口径）。
// personIds 为空且存在「素人」行时绑定素人；目标里含素人且不止一个时剔除素人。
func (s *Store) AdminUpdateVideoPersons(ctx context.Context, videoID string, personIDs []int64, roles map[int64]*string) (map[string]any, error) {
	r, err := s.requireVideoAny(ctx, videoID)
	if err != nil {
		return nil, err
	}
	target := dedupeIDs(personIDs)
	if len(target) > personIDsMax {
		return nil, NewError(400, fmt.Sprintf("personIds 一次最多 %d 个", personIDsMax))
	}
	if err := s.requirePersonsExist(ctx, target); err != nil {
		return nil, err
	}

	amateurID, hasAmateur, err := s.personIDByName(ctx, amateurName)
	if err != nil {
		return nil, err
	}
	if hasAmateur {
		if len(target) == 0 {
			target = []int64{amateurID}
		} else if len(target) > 1 {
			kept := make([]int64, 0, len(target))
			for _, id := range target {
				if id == amateurID {
					continue
				}
				kept = append(kept, id)
			}
			if len(kept) != len(target) {
				target = kept
				delete(roles, amateurID)
			}
		}
	}

	clean := make(map[int64]*string, len(target))
	inTarget := make(map[int64]bool, len(target))
	for _, id := range target {
		inTarget[id] = true
	}
	for pid, role := range roles {
		if !inTarget[pid] {
			return nil, NewError(400, fmt.Sprintf("roles 里的 personId 不在本次 personIds 中: %d", pid))
		}
		if role == nil {
			continue
		}
		text := strings.TrimSpace(*role)
		if text == "" {
			continue
		}
		if utf8.RuneCountInString(text) > roleMax {
			return nil, NewError(400, fmt.Sprintf("角色最长 %d 个字符: %s", roleMax, text))
		}
		v := text
		clean[pid] = &v
	}

	old, err := s.personIDsOfVideo(ctx, r.id)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM media_video_actor WHERE video_id = ? AND person_id IS NOT NULL`, r.id); err != nil {
		return nil, err
	}
	for _, pid := range target {
		if _, err := s.db.ExecContext(ctx,
			`INSERT IGNORE INTO media_video_actor (video_id, name, person_id, role)
			 SELECT ?, p.name, p.id, ? FROM media_person p WHERE p.id = ?`, r.id, clean[pid], pid); err != nil {
			return nil, err
		}
	}
	touched := append(append([]int64{}, old...), target...)
	if err := s.recomputePersonUseCount(ctx, dedupeIDs(touched)); err != nil {
		return nil, err
	}
	InvalidateIndex()
	persons, err := s.adminPersonActors(ctx, r.id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"updated": len(target), "id": r.id, "persons": persons}, nil
}

// AdminUpdateVideoStudios 全量替换视频工作室（[] 就是清空，无占位规则）。
func (s *Store) AdminUpdateVideoStudios(ctx context.Context, videoID string, studioIDs []int64) (map[string]any, error) {
	r, err := s.requireVideoAny(ctx, videoID)
	if err != nil {
		return nil, err
	}
	target := dedupeIDs(studioIDs)
	if len(target) > studioIDsMax {
		return nil, NewError(400, fmt.Sprintf("studioIds 一次最多 %d 个", studioIDsMax))
	}
	if err := s.requireStudiosExist(ctx, target); err != nil {
		return nil, err
	}

	old, err := s.studioIDsOfVideo(ctx, r.id)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM media_video_studio WHERE video_id = ?`, r.id); err != nil {
		return nil, err
	}
	for _, sid := range target {
		if _, err := s.db.ExecContext(ctx,
			`INSERT IGNORE INTO media_video_studio (video_id, studio_id)
			 SELECT ?, s.id FROM media_studio s WHERE s.id = ?`, r.id, sid); err != nil {
			return nil, err
		}
	}
	touched := append(append([]int64{}, old...), target...)
	if err := s.recomputeStudioUseCount(ctx, dedupeIDs(touched)); err != nil {
		return nil, err
	}
	InvalidateIndex()
	studios, err := s.adminStudioNodes(ctx, r.id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"updated": len(target), "id": r.id, "studios": studios}, nil
}
