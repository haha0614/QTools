package store

// 用户数据：收藏 / 最近浏览 / 设备态→账号态接管。
//
// 与 Java MediaUserServiceImpl 同口径：
//   - 身份按 content_hash 优先、老字段（target_id / album_id+seq）回退；
//   - 收藏保留 2000 条、返回 200 条；最近浏览每类保留/返回 50 条；
//   - 所有写操作返回完整 userNode（前端据此就地刷新）。

import (
	"context"
	"database/sql"
	"math"
	"strings"
)

const (
	kindVideo      = "video"
	kindPhoto      = "photo"
	recentMax      = 50
	favReturnMax   = 200
	favKeepMax     = 2000
	userTitleMax   = 200
	recentFieldMax = 50
)

type userItem struct {
	kind       string
	targetID   sql.NullString
	albumID    sql.NullString
	seq        sql.NullInt64
	title      sql.NullString
	pos        sql.NullFloat64
	dur        sql.NullFloat64
	happenedAt sql.NullTime
}

// UserNode 返回 {ownerKey,dataOwner,account,userId,role,profile,favorites,recentVideos,recentPhotos,recent}。
func (s *Store) UserNode(ctx context.Context, session *OwnerSession) (map[string]any, error) {
	favorites, err := s.favoriteNodes(ctx, session.OwnerKey)
	if err != nil {
		return nil, err
	}
	recentVideos, err := s.recentNodes(ctx, session.OwnerKey, kindVideo)
	if err != nil {
		return nil, err
	}
	recentPhotos, err := s.recentNodes(ctx, session.OwnerKey, kindPhoto)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"ownerKey":     session.DeviceKey,
		"dataOwner":    session.OwnerKey,
		"account":      session.Account(),
		"userId":       nullableUserID(session),
		"role":         nullableRole(s.RoleOf(ctx, session.UserID)),
		"profile":      map[string]any{"nick": session.Nick, "avatar": session.Avatar},
		"favorites":    favorites,
		"recentVideos": recentVideos,
		"recentPhotos": recentPhotos,
		"recent":       map[string]any{"videos": recentVideos, "photos": recentPhotos},
	}
	return out, nil
}

// Me 返回 {ownerKey,dataOwner,account,userId,role,profile,counts}。
func (s *Store) Me(ctx context.Context, session *OwnerSession) (map[string]any, error) {
	counts := map[string]any{}
	for _, pair := range [][2]string{
		{"favVideo", "media_favorite"},
		{"favPhoto", "media_favorite"},
		{"recentVideo", "media_recent"},
		{"recentPhoto", "media_recent"},
	} {
		kind := kindVideo
		if strings.HasSuffix(pair[0], "Photo") {
			kind = kindPhoto
		}
		var n int64
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM `+pair[1]+` WHERE owner_key = ? AND kind = ?`,
			session.OwnerKey, kind).Scan(&n); err != nil {
			return nil, err
		}
		counts[pair[0]] = n
	}
	return map[string]any{
		"ownerKey":  session.DeviceKey,
		"dataOwner": session.OwnerKey,
		"account":   session.Account(),
		"userId":    nullableUserID(session),
		"role":      nullableRole(s.RoleOf(ctx, session.UserID)),
		"profile":   map[string]any{"nick": session.Nick, "avatar": session.Avatar},
		"counts":    counts,
	}, nil
}

// FavoriteList 返回收藏列表（最多 200 条）。
func (s *Store) FavoriteList(ctx context.Context, ownerKey string) ([]map[string]any, error) {
	return s.favoriteNodes(ctx, ownerKey)
}

// RecentList 返回最近浏览；kind 为空 = 两类都给。
func (s *Store) RecentList(ctx context.Context, ownerKey, kind string) (map[string]any, error) {
	videos := []map[string]any{}
	photos := []map[string]any{}
	var err error
	if kind == "" || kind == kindVideo {
		if videos, err = s.recentNodes(ctx, ownerKey, kindVideo); err != nil {
			return nil, err
		}
	}
	if kind == "" || kind == kindPhoto {
		if photos, err = s.recentNodes(ctx, ownerKey, kindPhoto); err != nil {
			return nil, err
		}
	}
	return map[string]any{"videos": videos, "photos": photos}, nil
}

// AddFavorite 幂等新增收藏，返回完整 userNode。
func (s *Store) AddFavorite(ctx context.Context, session *OwnerSession, kind, id, album string, seq *int) (map[string]any, error) {
	if kind != kindVideo && kind != kindPhoto {
		return nil, ErrBadRequest
	}
	if kind == kindVideo {
		videoID := strings.TrimSpace(id)
		if videoID == "" {
			return nil, ErrBadRequest
		}
		hash, err := s.videoHash(ctx, videoID, true)
		if err != nil {
			return nil, err
		}
		if hash == "" && !s.videoExists(ctx, videoID) {
			return nil, ErrNotFound
		}
		if err := s.writeFavorite(ctx, session.OwnerKey, kind, videoID, "", nil, hash); err != nil {
			return nil, err
		}
	} else {
		albumID := strings.TrimSpace(album)
		if albumID == "" || seq == nil || *seq < 0 {
			return nil, ErrBadRequest
		}
		if !s.photoExists(ctx, albumID, *seq) {
			return nil, ErrNotFound
		}
		hash := s.photoHash(ctx, albumID, *seq)
		if err := s.writeFavorite(ctx, session.OwnerKey, kind, "", albumID, seq, hash); err != nil {
			return nil, err
		}
	}
	return s.UserNode(ctx, session)
}

// RemoveFavorite 幂等取消收藏。
func (s *Store) RemoveFavorite(ctx context.Context, session *OwnerSession, kind, id, album string, seq *int) (map[string]any, error) {
	if kind != kindVideo && kind != kindPhoto {
		return nil, ErrBadRequest
	}
	if kind == kindVideo {
		videoID := strings.TrimSpace(id)
		if videoID == "" {
			return nil, ErrBadRequest
		}
		hash, _ := s.videoHash(ctx, videoID, false)
		where, args := exactWhere(kind, session.OwnerKey, videoID, "", nil, hash)
		if _, err := s.db.ExecContext(ctx, `DELETE FROM media_favorite WHERE `+where, args...); err != nil {
			return nil, err
		}
	} else {
		albumID := strings.TrimSpace(album)
		if albumID == "" || seq == nil || *seq < 0 {
			return nil, ErrBadRequest
		}
		hash := s.photoHash(ctx, albumID, *seq)
		where, args := exactWhere(kind, session.OwnerKey, "", albumID, seq, hash)
		if _, err := s.db.ExecContext(ctx, `DELETE FROM media_favorite WHERE `+where, args...); err != nil {
			return nil, err
		}
	}
	return s.UserNode(ctx, session)
}

// AddRecent 记录一次浏览（pos/dur 只对 video 有意义），返回最近浏览列表。
func (s *Store) AddRecent(ctx context.Context, session *OwnerSession, kind, id, album string, seq *int, pos, dur *float64) (map[string]any, error) {
	if kind != kindVideo && kind != kindPhoto {
		return nil, ErrBadRequest
	}
	if kind == kindVideo {
		videoID := strings.TrimSpace(id)
		if videoID == "" {
			return nil, ErrBadRequest
		}
		hash, err := s.videoHash(ctx, videoID, true)
		if err != nil {
			return nil, err
		}
		if hash == "" && !s.videoExists(ctx, videoID) {
			return nil, ErrNotFound
		}
		if err := s.writeRecent(ctx, session.OwnerKey, kind, videoID, "", nil, hash, pos, dur); err != nil {
			return nil, err
		}
	} else {
		albumID := strings.TrimSpace(album)
		if albumID == "" || seq == nil || *seq < 0 {
			return nil, ErrBadRequest
		}
		if !s.photoExists(ctx, albumID, *seq) {
			return nil, ErrNotFound
		}
		hash := s.photoHash(ctx, albumID, *seq)
		if err := s.writeRecent(ctx, session.OwnerKey, kind, "", albumID, seq, hash, nil, nil); err != nil {
			return nil, err
		}
	}
	return s.RecentList(ctx, session.OwnerKey, "")
}

// ---- 写入细节 ----

func (s *Store) writeFavorite(ctx context.Context, owner, kind, targetID, albumID string, seq *int, hash string) error {
	where, whereArgs := exactWhere(kind, owner, targetID, albumID, seq, hash)
	insert := `INSERT INTO media_favorite (owner_key, kind, target_id, album_id, seq, content_hash)
	           SELECT ?, ?, ?, ?, ?, ? FROM dual
	           WHERE NOT EXISTS (SELECT 1 FROM media_favorite WHERE ` + where + `)`
	args := []any{owner, kind, nullIfEmpty(targetID), nullIfEmpty(albumID), nullIntArg(seq), nullIfEmpty(hash)}
	args = append(args, whereArgs...)
	res, err := s.db.ExecContext(ctx, insert, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.db.ExecContext(ctx,
			`UPDATE media_favorite SET created_at = CURRENT_TIMESTAMP(3), content_hash = COALESCE(?, content_hash)
			  WHERE `+where, append([]any{nullIfEmpty(hash)}, whereArgs...)...); err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx,
		`DELETE FROM media_favorite WHERE owner_key = ? AND id NOT IN (
		   SELECT id FROM (SELECT id FROM media_favorite WHERE owner_key = ?
		                    ORDER BY created_at DESC, id DESC LIMIT ?) k)`,
		owner, owner, favKeepMax)
	return err
}

func (s *Store) writeRecent(ctx context.Context, owner, kind, targetID, albumID string, seq *int, hash string,
	pos, dur *float64) error {
	where, whereArgs := exactWhere(kind, owner, targetID, albumID, seq, hash)
	insert := `INSERT INTO media_recent (owner_key, kind, target_id, album_id, seq, content_hash, pos, dur)
	           SELECT ?, ?, ?, ?, ?, ?, ?, ? FROM dual
	           WHERE NOT EXISTS (SELECT 1 FROM media_recent WHERE ` + where + `)`
	args := []any{owner, kind, nullIfEmpty(targetID), nullIfEmpty(albumID), nullIntArg(seq),
		nullIfEmpty(hash), positiveOrZero(pos), positiveOrZero(dur)}
	args = append(args, whereArgs...)
	res, err := s.db.ExecContext(ctx, insert, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.db.ExecContext(ctx,
			`UPDATE media_recent SET pos = ?, dur = ?, content_hash = COALESCE(?, content_hash),
			        updated_at = CURRENT_TIMESTAMP(3)
			  WHERE `+where,
			append([]any{positiveOrZero(pos), positiveOrZero(dur), nullIfEmpty(hash)}, whereArgs...)...); err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx,
		`DELETE FROM media_recent WHERE owner_key = ? AND kind = ? AND id NOT IN (
		   SELECT id FROM (SELECT id FROM media_recent WHERE owner_key = ? AND kind = ?
		                    ORDER BY updated_at DESC, id DESC LIMIT ?) k)`,
		owner, kind, owner, kind, recentMax)
	return err
}

// exactWhere 生成「hash 优先、老字段回退」的匹配条件。
func exactWhere(kind, owner, targetID, albumID string, seq *int, hash string) (string, []any) {
	var b strings.Builder
	args := []any{owner, kind}
	b.WriteString("owner_key = ? AND kind = ? AND (")
	if strings.TrimSpace(hash) != "" {
		b.WriteString("content_hash = ? OR ")
		args = append(args, hash)
	}
	if kind == kindVideo {
		b.WriteString("target_id = ?")
		args = append(args, targetID)
	} else {
		b.WriteString("album_id = ? AND seq = ?")
		args = append(args, albumID)
		if seq != nil {
			args = append(args, *seq)
		} else {
			args = append(args, nil)
		}
	}
	b.WriteString(")")
	return b.String(), args
}

func nullIfEmpty(v string) any {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}

func nullIntArg(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func positiveOrZero(v *float64) any {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || *v <= 0 {
		return 0
	}
	return *v
}

// ---- 查询 ----

func (s *Store) favoriteNodes(ctx context.Context, ownerKey string) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT f.kind,
		        COALESCE(v.id, f.target_id)      AS target_id,
		        COALESCE(p.album_id, f.album_id) AS album_id,
		        COALESCE(p.seq, f.seq)           AS seq,
		        f.created_at                     AS happened_at,
		        COALESCE(v.title, a.title)       AS title
		 FROM media_favorite f
		 LEFT JOIN media_video v ON f.kind = 'video'
		      AND ((f.content_hash IS NOT NULL AND v.content_hash = f.content_hash)
		        OR (f.content_hash IS NULL AND v.id = f.target_id))
		 LEFT JOIN media_photo p ON f.kind = 'photo'
		      AND p.id = (SELECT p2.id FROM media_photo p2
		                   WHERE (f.content_hash IS NOT NULL AND p2.content_hash = f.content_hash)
		                      OR (f.content_hash IS NULL AND p2.album_id = f.album_id AND p2.seq = f.seq)
		                   ORDER BY p2.album_id ASC, p2.seq ASC, p2.id ASC LIMIT 1)
		 LEFT JOIN media_album a ON a.id = COALESCE(p.album_id, f.album_id)
		 WHERE f.owner_key = ?
		 ORDER BY f.created_at DESC, f.id DESC
		 LIMIT ?`, ownerKey, favReturnMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var it userItem
		if err := rows.Scan(&it.kind, &it.targetID, &it.albumID, &it.seq, &it.happenedAt, &it.title); err != nil {
			return nil, err
		}
		out = append(out, itemNode(it, false))
	}
	return out, rows.Err()
}

func (s *Store) recentNodes(ctx context.Context, ownerKey, kind string) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT r.kind,
		        COALESCE(v.id, r.target_id)      AS target_id,
		        COALESCE(p.album_id, r.album_id) AS album_id,
		        COALESCE(p.seq, r.seq)           AS seq,
		        r.pos, r.dur,
		        r.updated_at                     AS happened_at,
		        COALESCE(v.title, a.title)       AS title
		 FROM media_recent r
		 LEFT JOIN media_video v ON r.kind = 'video'
		      AND ((r.content_hash IS NOT NULL AND v.content_hash = r.content_hash)
		        OR (r.content_hash IS NULL AND v.id = r.target_id))
		 LEFT JOIN media_photo p ON r.kind = 'photo'
		      AND p.id = (SELECT p2.id FROM media_photo p2
		                   WHERE (r.content_hash IS NOT NULL AND p2.content_hash = r.content_hash)
		                      OR (r.content_hash IS NULL AND p2.album_id = r.album_id AND p2.seq = r.seq)
		                   ORDER BY p2.album_id ASC, p2.seq ASC, p2.id ASC LIMIT 1)
		 LEFT JOIN media_album a ON a.id = COALESCE(p.album_id, r.album_id)
		 WHERE r.owner_key = ? AND r.kind = ?
		 ORDER BY r.updated_at DESC, r.id DESC
		 LIMIT ?`, ownerKey, kind, recentMax)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var it userItem
		if err := rows.Scan(&it.kind, &it.targetID, &it.albumID, &it.seq, &it.pos, &it.dur,
			&it.happenedAt, &it.title); err != nil {
			return nil, err
		}
		out = append(out, itemNode(it, kind == kindVideo))
	}
	return out, rows.Err()
}

func itemNode(it userItem, withPos bool) map[string]any {
	node := map[string]any{"kind": it.kind}
	if it.kind == kindPhoto {
		seq := 0
		if it.seq.Valid {
			seq = int(it.seq.Int64)
		}
		albumID := it.albumID.String
		node["album"] = albumID
		node["i"] = seq
		node["seq"] = seq
		node["title"] = photoTitle(it.title.String, albumID, seq)
		node["thumb"] = "thumbs/p/" + albumID + "/" + pad4(seq) + ".jpg"
	} else {
		id := it.targetID.String
		title := strings.TrimSpace(it.title.String)
		if title == "" {
			title = id
		}
		node["id"] = id
		node["title"] = clipRunes(title, userTitleMax)
		node["thumb"] = "thumbs/v/" + id + ".jpg"
	}
	if it.happenedAt.Valid {
		node["t"] = it.happenedAt.Time.UnixMilli()
	} else {
		node["t"] = int64(0)
	}
	if withPos {
		node["pos"] = floatOrZero(it.pos)
		node["dur"] = floatOrZero(it.dur)
	}
	return node
}

func photoTitle(albumTitle, albumID string, seq int) string {
	base := strings.TrimSpace(albumTitle)
	if base == "" {
		base = albumID
	}
	return clipRunes(base+" #"+itoaSmall(seq+1), userTitleMax)
}

func floatOrZero(v sql.NullFloat64) float64 {
	if !v.Valid {
		return 0
	}
	return v.Float64
}

func clipRunes(v string, max int) string {
	runes := []rune(v)
	if len(runes) <= max {
		return v
	}
	return string(runes[:max])
}

func pad4(v int) string {
	s := itoaSmall(v)
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

func itoaSmall(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func nullableUserID(session *OwnerSession) any {
	if session.UserID > 0 {
		return session.UserID
	}
	return nil
}

func nullableRole(role string) any {
	if role == "" {
		return nil
	}
	return role
}

// ---- 内容身份 ----

// videoHash 取视频内容哈希；visibleOnly=true 时只认 hidden=0 的行（新增收藏用）。
func (s *Store) videoHash(ctx context.Context, id string, visibleOnly bool) (string, error) {
	q := `SELECT content_hash FROM media_video WHERE id = ?`
	if visibleOnly {
		q += ` AND hidden = 0`
	}
	var hash sql.NullString
	err := s.db.QueryRowContext(ctx, q, id).Scan(&hash)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(hash.String), nil
}

func (s *Store) videoExists(ctx context.Context, id string) bool {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_video WHERE id = ? AND hidden = 0`, id).Scan(&n); err != nil {
		return false
	}
	return n > 0
}

func (s *Store) photoExists(ctx context.Context, albumID string, seq int) bool {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media_photo p JOIN media_album a ON a.id = p.album_id AND a.hidden = 0
		  WHERE p.album_id = ? AND p.seq = ? AND p.hidden = 0`, albumID, seq).Scan(&n)
	return err == nil && n > 0
}
