package store

// 相册详情（站端只读）：/api/media/album/{id}。
//
// 与索引里的相册节点同一套字段与封面规则；差别只在「这是单册」——
// 图片按 seq 升序全量返回，游客只按分级筛（Java 的详情接口不按根筛，保持同口径）。

import (
	"context"
	"database/sql"
	"strings"
)

// AlbumDetail 返回单册详情（含 photos）。
func (s *Store) AlbumDetail(ctx context.Context, id string, includeMissing bool) (*AlbumNode, error) {
	var a indexAlbumRow
	err := s.db.QueryRowContext(ctx,
		`SELECT id, person_id, title, dir, photo_count, bytes, cover_path, note, content_rating, review_state, mtime
		 FROM media_album WHERE id = ? AND hidden = 0 AND (confirmed IS NULL OR confirmed = 1)`, id).Scan(
		&a.id, &a.personID, &a.title, &a.dir, &a.photoCount, &a.bytes, &a.coverPath, &a.note,
		&a.contentRating, &a.reviewState, &a.mtime)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !isApproved(a.reviewState) {
		return nil, ErrNotFound
	}

	vis, err := s.loadVisibility(ctx)
	if err != nil {
		return nil, err
	}

	photoSQL := `SELECT p.seq, p.rel_path, p.is_big, p.content_hash, p.content_rating
	FROM media_photo p JOIN media_album al ON al.id = p.album_id AND al.hidden = 0
	WHERE p.hidden = 0 AND p.album_id = ?
	  AND (p.review_state IS NULL OR p.review_state = 'approved')`
	if !includeMissing {
		photoSQL += ` AND p.missing = 0`
	}
	// seq 在同一相册里会重复，按主键 id 定序（见 index.go loadPhotosForIndex）
	photoSQL += ` ORDER BY p.seq ASC, p.id ASC`
	rows, err := s.db.QueryContext(ctx, photoSQL, id)
	if err != nil {
		return nil, err
	}
	photos := []PhotoNode{}
	for rows.Next() {
		var (
			seq  sql.NullInt64
			rel  sql.NullString
			big  sql.NullInt64
			hash sql.NullString
			own  sql.NullString
		)
		if err := rows.Scan(&seq, &rel, &big, &hash, &own); err != nil {
			rows.Close()
			return nil, err
		}
		effective := own.String
		if strings.TrimSpace(effective) == "" {
			effective = nullStringValue(a.contentRating)
		}
		if vis.ratingHidden(effective) {
			continue
		}
		photos = append(photos, toPhotoNode(seq, rel, big, own, hash))
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	personNames, err := s.personNames(ctx)
	if err != nil {
		return nil, err
	}
	persons, err := s.albumPersonNames(ctx, id)
	if err != nil {
		return nil, err
	}
	node := toAlbumNode(a, personNames, photos, persons, s)
	return &node, nil
}

func (s *Store) personNames(ctx context.Context) (map[int64]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name FROM media_person WHERE hidden = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

func (s *Store) albumPersonNames(ctx context.Context, albumID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT p.name FROM media_person p
		 WHERE p.id IN (
		   SELECT ap.person_id FROM media_album_person ap WHERE ap.album_id = ?
		   UNION
		   SELECT al.person_id FROM media_album al WHERE al.id = ? AND al.person_id IS NOT NULL)
		 ORDER BY p.name ASC`, albumID, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1] != name {
			out = append(out, name)
		}
	}
	return out, rows.Err()
}
