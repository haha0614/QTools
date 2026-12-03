package store

// 播放列表（站端）：读 = 自己的 + 全局（owner_key IS NULL）；写 = 只碰自己的。
// 与 Java MediaPlaylistServiceImpl 同口径：同名同 owner 复用、顺序即语义、条目容许指向已消失的视频。

import (
	"context"
	"database/sql"
	"strings"
)

const (
	playlistNameMax = 64
	videoIDMax      = 16
	playlistMaxItem = 5000
)

type playlistRow struct {
	id        int64
	name      string
	owner     sql.NullString
	note      sql.NullString
	itemCount int64
	updateAt  sql.NullTime
}

func normalizePlaylistOwner(owner string) string {
	return strings.ToLower(strings.TrimSpace(owner))
}

func (s *Store) playlistByID(ctx context.Context, id int64) (*playlistRow, error) {
	var p playlistRow
	err := s.db.QueryRowContext(ctx,
		`SELECT p.id, p.name, p.owner_key, p.note, p.update_time,
		        (SELECT COUNT(*) FROM media_playlist_item i WHERE i.playlist_id = p.id) AS item_count
		 FROM media_playlist p WHERE p.id = ?`, id).
		Scan(&p.id, &p.name, &p.owner, &p.note, &p.updateAt, &p.itemCount)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (p *playlistRow) readable(owner string) bool {
	if !p.owner.Valid || strings.TrimSpace(p.owner.String) == "" {
		return true
	}
	return p.owner.String == owner
}

func (s *Store) requireReadablePlaylist(ctx context.Context, owner string, id int64) (*playlistRow, error) {
	if id <= 0 {
		return nil, ErrBadRequest
	}
	p, err := s.playlistByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !p.readable(normalizePlaylistOwner(owner)) {
		return nil, ErrNotFound
	}
	return p, nil
}

// ListPlaylists 返回当前 owner 可见的列表 [{id,name,count}]。
func (s *Store) ListPlaylists(ctx context.Context, owner string) ([]map[string]any, error) {
	owner = normalizePlaylistOwner(owner)
	rows, err := s.db.QueryContext(ctx,
		`SELECT p.id, p.name, p.owner_key, p.note, p.update_time,
		        (SELECT COUNT(*) FROM media_playlist_item i WHERE i.playlist_id = p.id) AS item_count
		 FROM media_playlist p
		 WHERE p.owner_key IS NULL OR p.owner_key = ?
		 ORDER BY p.update_time DESC, p.id DESC`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var p playlistRow
		if err := rows.Scan(&p.id, &p.name, &p.owner, &p.note, &p.updateAt, &p.itemCount); err != nil {
			return nil, err
		}
		out = append(out, playlistView(p))
	}
	return out, rows.Err()
}

// PlaylistDetail 返回 {id,name,count,items,videos}。
func (s *Store) PlaylistDetail(ctx context.Context, owner string, id int64) (map[string]any, error) {
	p, err := s.requireReadablePlaylist(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	return s.playlistDetailView(ctx, p)
}

func (s *Store) playlistDetailView(ctx context.Context, p *playlistRow) (map[string]any, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT i.video_id, i.seq, v.title, v.dur
		 FROM media_playlist_item i LEFT JOIN media_video v ON v.id = i.video_id
		 WHERE i.playlist_id = ? ORDER BY i.seq ASC`, p.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var (
			videoID string
			seq     sql.NullInt64
			title   sql.NullString
			dur     sql.NullFloat64
		)
		if err := rows.Scan(&videoID, &seq, &title, &dur); err != nil {
			return nil, err
		}
		items = append(items, map[string]any{
			"videoId": videoID,
			"title":   strPtr(title),
			"dur":     f64Ptr(dur),
			"seq":     intPtr(seq),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	node := playlistView(*p)
	node["items"] = items
	node["videos"] = items
	node["count"] = len(items)
	return node, nil
}

func playlistView(p playlistRow) map[string]any {
	return map[string]any{"id": p.id, "name": p.name, "count": p.itemCount}
}

func requirePlaylistName(name string) (string, error) {
	text := strings.TrimSpace(name)
	if text == "" || len([]rune(text)) > playlistNameMax {
		return "", ErrBadRequest
	}
	return text, nil
}

func requireVideoID(videoID string) (string, error) {
	text := strings.TrimSpace(videoID)
	if text == "" || len([]rune(text)) > videoIDMax {
		return "", ErrBadRequest
	}
	return text, nil
}

// CreatePlaylist 新建（同名同 owner 复用，created=false）。
func (s *Store) CreatePlaylist(ctx context.Context, owner, name string) (map[string]any, error) {
	owner = normalizePlaylistOwner(owner)
	if owner == "" {
		return nil, ErrBadRequest
	}
	nameText, err := requirePlaylistName(name)
	if err != nil {
		return nil, err
	}
	var existing playlistRow
	err = s.db.QueryRowContext(ctx,
		`SELECT p.id, p.name, p.owner_key, p.note, p.update_time,
		        (SELECT COUNT(*) FROM media_playlist_item i WHERE i.playlist_id = p.id) AS item_count
		 FROM media_playlist p WHERE p.name = ? AND p.owner_key = ? LIMIT 1`, nameText, owner).
		Scan(&existing.id, &existing.name, &existing.owner, &existing.note, &existing.updateAt, &existing.itemCount)
	if err == nil {
		view := playlistView(existing)
		view["created"] = false
		return view, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO media_playlist (name, owner_key, note, create_time, update_time)
		 VALUES (?, ?, NULL, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, nameText, owner)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	stored, err := s.playlistByID(ctx, id)
	if err != nil {
		return nil, err
	}
	view := playlistView(*stored)
	view["created"] = true
	return view, nil
}

// UpdatePlaylist 改名 / 全量替换条目（videoIDs 为 nil = 条目不动）。
func (s *Store) UpdatePlaylist(ctx context.Context, owner string, id int64, name *string, videoIDs *[]string) (map[string]any, error) {
	p, err := s.requireReadablePlaylist(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	if name != nil {
		nameText, err := requirePlaylistName(*name)
		if err != nil {
			return nil, err
		}
		if nameText != p.name {
			var sameID int64
			err := s.db.QueryRowContext(ctx,
				`SELECT id FROM media_playlist WHERE name = ? AND owner_key = ? LIMIT 1`,
				nameText, normalizePlaylistOwner(owner)).Scan(&sameID)
			if err == nil && sameID != p.id {
				return nil, NewError(409, "同名播放列表已存在："+nameText)
			}
			if err != nil && err != sql.ErrNoRows {
				return nil, err
			}
			if _, err := s.db.ExecContext(ctx,
				`UPDATE media_playlist SET name = ?, update_time = CURRENT_TIMESTAMP WHERE id = ?`,
				nameText, p.id); err != nil {
				return nil, err
			}
		}
	}
	if videoIDs != nil {
		ids, err := normalizeVideoIDs(*videoIDs)
		if err != nil {
			return nil, err
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM media_playlist_item WHERE playlist_id = ?`, p.id); err != nil {
			return nil, err
		}
		for seq, videoID := range ids {
			if err := s.insertPlaylistItem(ctx, p.id, videoID, seq); err != nil {
				return nil, err
			}
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE media_playlist SET update_time = CURRENT_TIMESTAMP WHERE id = ?`, p.id); err != nil {
			return nil, err
		}
	}
	return s.PlaylistDetail(ctx, owner, id)
}

// AddPlaylistItems 追加（幂等：已存在进 skippedIds）。
func (s *Store) AddPlaylistItems(ctx context.Context, owner string, id int64, videoIDs []string) (map[string]any, error) {
	p, err := s.requireReadablePlaylist(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	unique := make([]string, 0, len(videoIDs))
	for _, raw := range videoIDs {
		v, err := requireVideoID(raw)
		if err != nil {
			return nil, err
		}
		if !seen[v] {
			seen[v] = true
			unique = append(unique, v)
		}
	}
	added := []string{}
	skipped := []string{}
	for _, videoID := range unique {
		var n int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM media_playlist_item WHERE playlist_id = ? AND video_id = ?`,
			p.id, videoID).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			skipped = append(skipped, videoID)
			continue
		}
		var maxSeq sql.NullInt64
		if err := s.db.QueryRowContext(ctx,
			`SELECT MAX(seq) FROM media_playlist_item WHERE playlist_id = ?`, p.id).Scan(&maxSeq); err != nil {
			return nil, err
		}
		seq := 0
		if maxSeq.Valid {
			seq = int(maxSeq.Int64) + 1
		}
		if seq >= playlistMaxItem {
			return nil, NewError(409, "播放列表条目已达上限 5000")
		}
		if err := s.insertPlaylistItem(ctx, p.id, videoID, seq); err != nil {
			return nil, err
		}
		added = append(added, videoID)
	}
	if len(added) > 0 {
		if _, err := s.db.ExecContext(ctx,
			`UPDATE media_playlist SET update_time = CURRENT_TIMESTAMP WHERE id = ?`, p.id); err != nil {
			return nil, err
		}
	}
	view, err := s.playlistDetailView(ctx, p)
	if err != nil {
		return nil, err
	}
	view["added"] = len(added) > 0
	view["addedIds"] = added
	view["skippedIds"] = skipped
	return view, nil
}

// RemovePlaylistItem 删除一条并把后面的 seq 前移；不在列表里返回 removed=0。
func (s *Store) RemovePlaylistItem(ctx context.Context, owner string, id int64, videoID string) (map[string]any, error) {
	p, err := s.requireReadablePlaylist(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	video, err := requireVideoID(videoID)
	if err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM media_playlist_item WHERE playlist_id = ? AND video_id = ?`, p.id, video)
	if err != nil {
		return nil, err
	}
	removed, _ := res.RowsAffected()
	if removed > 0 {
		if err := s.renumberPlaylist(ctx, p.id); err != nil {
			return nil, err
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE media_playlist SET update_time = CURRENT_TIMESTAMP WHERE id = ?`, p.id); err != nil {
			return nil, err
		}
	}
	view, err := s.playlistDetailView(ctx, p)
	if err != nil {
		return nil, err
	}
	view["removed"] = removed
	return view, nil
}

// DeletePlaylist 删除整个列表（不存在 / 不是自己的 404）。
func (s *Store) DeletePlaylist(ctx context.Context, owner string, id int64) (map[string]any, error) {
	p, err := s.requireReadablePlaylist(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM media_playlist_item WHERE playlist_id = ?`, p.id); err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM media_playlist WHERE id = ? AND owner_key = ?`, p.id, normalizePlaylistOwner(owner))
	if err != nil {
		return nil, err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return nil, ErrNotFound
	}
	return map[string]any{"id": p.id, "name": p.name, "deleted": rows}, nil
}

func (s *Store) insertPlaylistItem(ctx context.Context, playlistID int64, videoID string, seq int) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO media_playlist_item (playlist_id, video_id, seq, create_time)
		 VALUES (?, ?, ?, CURRENT_TIMESTAMP)`, playlistID, videoID, seq)
	return err
}

func (s *Store) renumberPlaylist(ctx context.Context, playlistID int64) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT video_id FROM media_playlist_item WHERE playlist_id = ? ORDER BY seq ASC`, playlistID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for seq, id := range ids {
		if _, err := s.db.ExecContext(ctx,
			`UPDATE media_playlist_item SET seq = ? WHERE playlist_id = ? AND video_id = ?`,
			seq, playlistID, id); err != nil {
			return err
		}
	}
	return nil
}

func normalizeVideoIDs(videoIDs []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(videoIDs))
	for _, raw := range videoIDs {
		v, err := requireVideoID(raw)
		if err != nil {
			return nil, err
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) > playlistMaxItem {
		return nil, ErrBadRequest
	}
	return out, nil
}

// ---- 设备态 → 账号态接管 ----

// SyncDeviceToAccount 把设备键名下的数据并入账号键（幂等，不删设备数据）。
func (s *Store) SyncDeviceToAccount(ctx context.Context, session *OwnerSession) (map[string]any, error) {
	if !session.Account() {
		return nil, ErrBadRequest
	}
	from := session.DeviceKey
	to := session.OwnerKey

	listsAdded, listsMerged, itemsAdded := 0, 0, 0
	rows, err := s.db.QueryContext(ctx,
		`SELECT p.id, p.name, p.owner_key, p.note, p.update_time,
		        (SELECT COUNT(*) FROM media_playlist_item i WHERE i.playlist_id = p.id) AS item_count
		 FROM media_playlist p WHERE p.owner_key = ?
		 ORDER BY p.update_time DESC, p.id DESC`, from)
	if err != nil {
		return nil, err
	}
	var sources []playlistRow
	for rows.Next() {
		var p playlistRow
		if err := rows.Scan(&p.id, &p.name, &p.owner, &p.note, &p.updateAt, &p.itemCount); err != nil {
			rows.Close()
			return nil, err
		}
		sources = append(sources, p)
	}
	rows.Close()

	for _, source := range sources {
		var targetID int64
		err := s.db.QueryRowContext(ctx,
			`SELECT id FROM media_playlist WHERE name = ? AND owner_key = ? LIMIT 1`, source.name, to).Scan(&targetID)
		if err == sql.ErrNoRows {
			res, err := s.db.ExecContext(ctx,
				`INSERT INTO media_playlist (name, owner_key, note, create_time, update_time)
				 VALUES (?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, source.name, to, source.note)
			if err != nil {
				return nil, err
			}
			targetID, _ = res.LastInsertId()
			listsAdded++
			n, err := s.copyPlaylistItems(ctx, source.id, targetID)
			if err != nil {
				return nil, err
			}
			itemsAdded += n
			continue
		}
		if err != nil {
			return nil, err
		}
		n, err := s.copyPlaylistItems(ctx, source.id, targetID)
		if err != nil {
			return nil, err
		}
		itemsAdded += n
		if n > 0 {
			if _, err := s.db.ExecContext(ctx,
				`UPDATE media_playlist SET update_time = CURRENT_TIMESTAMP WHERE id = ?`, targetID); err != nil {
				return nil, err
			}
			listsMerged++
		}
	}

	favAdded, err := s.copyFavoritesToOwner(ctx, from, to)
	if err != nil {
		return nil, err
	}
	recentAdded, err := s.copyRecentsToOwner(ctx, from, to)
	if err != nil {
		return nil, err
	}
	filterAdded, err := s.copyFiltersToOwner(ctx, from, to)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"synced":             true,
		"deviceOwner":        from,
		"accountOwner":       to,
		"userId":             session.UserID,
		"playlistsAdded":     listsAdded,
		"playlistsMerged":    listsMerged,
		"playlistItemsAdded": itemsAdded,
		"favoritesAdded":     favAdded,
		"recentsAdded":       recentAdded,
		"filtersAdded":       filterAdded,
	}, nil
}

func (s *Store) copyPlaylistItems(ctx context.Context, sourceID, targetID int64) (int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT video_id FROM media_playlist_item WHERE playlist_id = ? ORDER BY seq ASC`, sourceID)
	if err != nil {
		return 0, err
	}
	var sourceIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		sourceIDs = append(sourceIDs, id)
	}
	rows.Close()

	existing := map[string]bool{}
	rows, err = s.db.QueryContext(ctx,
		`SELECT video_id FROM media_playlist_item WHERE playlist_id = ?`, targetID)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		existing[id] = true
	}
	rows.Close()

	var maxSeq sql.NullInt64
	if err := s.db.QueryRowContext(ctx,
		`SELECT MAX(seq) FROM media_playlist_item WHERE playlist_id = ?`, targetID).Scan(&maxSeq); err != nil {
		return 0, err
	}
	seq := 0
	if maxSeq.Valid {
		seq = int(maxSeq.Int64) + 1
	}
	added := 0
	for _, videoID := range sourceIDs {
		if existing[videoID] {
			continue
		}
		if err := s.insertPlaylistItem(ctx, targetID, videoID, seq+added); err != nil {
			return added, err
		}
		existing[videoID] = true
		added++
	}
	return added, nil
}

func (s *Store) copyFavoritesToOwner(ctx context.Context, from, to string) (int, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO media_favorite (owner_key, kind, target_id, album_id, seq, content_hash, created_at)
		 SELECT ?, f.kind, f.target_id, f.album_id, f.seq, f.content_hash, f.created_at
		   FROM media_favorite f
		  WHERE f.owner_key = ?
		    AND NOT EXISTS (SELECT 1 FROM media_favorite x
		                     WHERE x.owner_key = ? AND x.kind = f.kind
		                       AND ((f.content_hash IS NOT NULL AND x.content_hash = f.content_hash)
		                         OR (f.content_hash IS NULL AND (
		                              (f.kind = 'video' AND x.target_id = f.target_id)
		                           OR (f.kind = 'photo' AND x.album_id = f.album_id AND x.seq = f.seq)))))`,
		to, from, to)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *Store) copyRecentsToOwner(ctx context.Context, from, to string) (int, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO media_recent (owner_key, kind, target_id, album_id, seq, content_hash, pos, dur, updated_at)
		 SELECT ?, r.kind, r.target_id, r.album_id, r.seq, r.content_hash, r.pos, r.dur, r.updated_at
		   FROM media_recent r
		  WHERE r.owner_key = ?
		    AND NOT EXISTS (SELECT 1 FROM media_recent x
		                     WHERE x.owner_key = ? AND x.kind = r.kind
		                       AND ((r.content_hash IS NOT NULL AND x.content_hash = r.content_hash)
		                         OR (r.content_hash IS NULL AND (
		                              (r.kind = 'video' AND x.target_id = r.target_id)
		                           OR (r.kind = 'photo' AND x.album_id = r.album_id AND x.seq = r.seq)))))`,
		to, from, to)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *Store) copyFiltersToOwner(ctx context.Context, from, to string) (int, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO media_saved_filter (name, params, owner_key, create_time, update_time)
		 SELECT f.name, f.params, ?, f.create_time, f.update_time
		   FROM media_saved_filter f
		  WHERE f.owner_key = ?
		    AND NOT EXISTS (SELECT 1 FROM media_saved_filter x WHERE x.owner_key = ? AND x.name = f.name)`,
		to, from, to)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

