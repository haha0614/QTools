package store

// /api/media/sub 与 /api/media/stream 的访客收紧判定。
//
// 逐条对齐 Java MediaGuestAccessServiceImpl.pathBlocked（757-798）：
//   root 隐藏 → 照片审核未通过 → 分级隐藏（media_video.content_rating，其次
//   media_photo.content_rating ?? media_album.content_rating）。
// 查询只碰 mirror.Catalog 里的目录表（media_root / media_rating_policy / media_video /
// media_photo / media_album），-sqlite-mode read 下不会落到 MySQL。

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
)

// GuestVisiblePath 判定某条相对路径对访客是否可见。
//
// rel 是请求里的 p；rootID 是显式 r（/stream 没有 r，传 nil）；abs 是 ResolveMedia 解析出的
// 真实路径，只用于「按路径反查所属库根」。
func (s *Store) GuestVisiblePath(ctx context.Context, rel string, rootID *int64, abs string) (bool, error) {
	v, err := s.loadVisibility(ctx)
	if err != nil {
		return false, err
	}
	// 没有任何收紧时短路：不查 media_video / media_photo
	if !v.anyRestriction() {
		return true, nil
	}

	if rootID != nil {
		if v.hiddenRoots[*rootID] {
			return false, nil
		}
	} else if abs != "" && s.rootHiddenByPath(ctx, abs, v) {
		return false, nil
	}

	key := strings.TrimSpace(rel)
	key = strings.TrimLeft(key, "/\\")
	if key == "" {
		return true, nil
	}

	// 照片审核未通过：与分级无关，先判（Java photoReviewBlockedByRelPath）
	albumRating, ownRating, ownReview, ok, err := s.photoRatingsByRelPath(ctx, key)
	if err != nil {
		return false, err
	}
	if ok && ownReview != "" && !strings.EqualFold(ownReview, "approved") {
		return false, nil
	}

	// 视频行优先；字幕/文档本身不在 media_video 里，查不到行就继续看照片口径
	if len(v.hiddenRatings) > 0 {
		var videoRating sql.NullString
		err := s.db.QueryRowContext(ctx,
			"SELECT content_rating FROM media_video WHERE rel_path = ? LIMIT 1", key).Scan(&videoRating)
		switch {
		case err == sql.ErrNoRows:
			// 没有视频行：继续按照片口径判
		case err != nil:
			return false, err
		case videoRating.Valid:
			return !v.ratingHidden(videoRating.String), nil
		}
	}

	if !ok {
		return true, nil
	}
	// ownRating ?? albumRating
	effective := ownRating
	if strings.TrimSpace(effective) == "" {
		effective = albumRating
	}
	if strings.TrimSpace(effective) == "" {
		return true, nil
	}
	return !v.ratingHidden(effective), nil
}

// rootHiddenByPath 用真实路径前缀匹配 media_root，判断所属库根是否对访客隐藏。
// 匹配不到任何库根（比如配置里的默认根没登记在 media_root）时不算隐藏。
func (s *Store) rootHiddenByPath(ctx context.Context, abs string, v *visibility) bool {
	if len(v.hiddenRoots) == 0 {
		return false
	}
	target := filepath.Clean(abs)
	for _, r := range s.Roots(ctx) {
		if strings.TrimSpace(r.Path) == "" {
			continue
		}
		if !v.hiddenRoots[r.ID] {
			continue
		}
		if pathWithin(r.Path, target) {
			return true
		}
	}
	return false
}

// pathWithin 判断 target 是否落在 root 目录内（Windows 下大小写不敏感）。
func pathWithin(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if strings.EqualFold(root, target) {
		return true
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(strings.ToLower(target), strings.ToLower(prefix))
}

// photoRatingsByRelPath 取照片行（含所属相册）的分级与审核态；没有该行时 ok=false。
func (s *Store) photoRatingsByRelPath(ctx context.Context, rel string) (albumRating, ownRating, ownReview string, ok bool, err error) {
	var album, own, review sql.NullString
	err = s.db.QueryRowContext(ctx,
		"SELECT a.content_rating AS albumRating, p.content_rating AS ownRating, p.review_state AS ownReview "+
			"FROM media_photo p INNER JOIN media_album a ON a.id = p.album_id WHERE p.rel_path = ? LIMIT 1",
		rel).Scan(&album, &own, &review)
	if err == sql.ErrNoRows {
		return "", "", "", false, nil
	}
	if err != nil {
		return "", "", "", false, err
	}
	return album.String, own.String, review.String, true, nil
}
