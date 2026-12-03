package store

// 管理端写接口（第一段）：分级策略 / 库根 CRUD / 视频·相册评级 / 批量评级 / 审核状态。
// 回收站（文件移动）、工作室/人物 CRUD、扫描任务在后续段落。

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-sql-driver/mysql"
)

var rootKinds = map[string]bool{"root": true, "thumbs": true, "trash": true}

func parseRating(rating string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(rating))
	if _, ok := ratingLabels[clean]; !ok {
		return "", NewError(400, "rating 只能是 general / guidance / restricted，本次: "+rating)
	}
	return clean, nil
}

// UpdateRatingPolicy 逐项局部更新（nil = 不动）。
func (s *Store) UpdateRatingPolicy(ctx context.Context, general, guidance, restricted *bool) (map[string]any, error) {
	if general == nil && guidance == nil && restricted == nil {
		return nil, NewError(400, "至少要给一项：general / guidance / restricted（true=未登录可见）")
	}
	apply := func(rating string, v *bool) error {
		if v == nil {
			return nil
		}
		flag := 0
		if *v {
			flag = 1
		}
		res, err := s.db.ExecContext(ctx,
			`UPDATE media_rating_policy SET guest_visible = ? WHERE rating = ?`, flag, rating)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var count int
			if err := s.db.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM media_rating_policy WHERE rating = ?`, rating).Scan(&count); err != nil {
				return err
			}
			if count == 0 {
				if _, err := s.db.ExecContext(ctx,
					`INSERT INTO media_rating_policy (rating, guest_visible, label) VALUES (?, ?, ?)`,
					rating, flag, ratingLabel(rating)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, pair := range []struct {
		rating string
		v      *bool
	}{{"general", general}, {"guidance", guidance}, {"restricted", restricted}} {
		if err := apply(pair.rating, pair.v); err != nil {
			return nil, err
		}
	}
	InvalidateIndex()
	return s.AdminRatingPolicy(ctx)
}

// UpdateVideoRating 单条视频改分级。
func (s *Store) UpdateVideoRating(ctx context.Context, id, rating string) (map[string]any, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, NewError(400, "missing videoId")
	}
	value, err := parseRating(rating)
	if err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE media_video SET content_rating = ? WHERE id = ?`, value, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_video WHERE id = ?`, id).Scan(&count); err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, NewError(404, "视频不存在: "+id)
		}
	}
	InvalidateIndex()
	return map[string]any{"kind": "video", "id": id, "rating": value, "label": ratingLabel(value)}, nil
}

// UpdateAlbumRating 单本相册改分级。
func (s *Store) UpdateAlbumRating(ctx context.Context, id, rating string) (map[string]any, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, NewError(400, "missing albumId")
	}
	value, err := parseRating(rating)
	if err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE media_album SET content_rating = ? WHERE id = ?`, value, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_album WHERE id = ?`, id).Scan(&count); err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, NewError(404, "相册不存在: "+id)
		}
	}
	InvalidateIndex()
	return map[string]any{"kind": "album", "id": id, "rating": value, "label": ratingLabel(value)}, nil
}

func normalizeRatingType(typ string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "video", "videos":
		return "video", nil
	case "album", "albums":
		return "album", nil
	case "photo", "photos":
		return "photo", nil
	}
	return "", NewError(400, "type 只能是 video / album / photo，本次: "+typ)
}

// BatchRating 批量改分级；photo 允许 inherit（清空，回到继承相册）。
func (s *Store) BatchRating(ctx context.Context, typ string, ids []string, rating string) (map[string]any, error) {
	kind, err := normalizeRatingType(typ)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	targets := make([]string, 0, len(ids))
	for _, raw := range ids {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		targets = append(targets, v)
	}
	if len(targets) == 0 {
		return nil, NewError(400, "ids 不能为空（要改哪些条目）")
	}
	if len(targets) > 2000 {
		return nil, NewError(400, "ids 一次最多 2000 个")
	}
	placeholders := "?" + strings.Repeat(",?", len(targets)-1)
	args := make([]any, len(targets))
	for i, v := range targets {
		args[i] = v
	}

	if kind == "photo" {
		inherit := strings.EqualFold(strings.TrimSpace(rating), "inherit")
		var value any
		if !inherit {
			parsed, err := parseRating(rating)
			if err != nil {
				return nil, err
			}
			value = parsed
		}
		photoIDs := make([]any, 0, len(targets))
		for _, t := range targets {
			photoIDs = append(photoIDs, t)
		}
		res, err := s.db.ExecContext(ctx,
			`UPDATE media_photo SET content_rating = ?, auto_rating = ? WHERE id IN (`+placeholders+`)`,
			append([]any{value, value}, photoIDs...)...)
		if err != nil {
			// 老库没有 auto_rating 列（本机就是）：退回只写 content_rating
			var myErr *mysql.MySQLError
			if !errors.As(err, &myErr) || myErr.Number != 1054 {
				return nil, err
			}
			res, err = s.db.ExecContext(ctx,
				`UPDATE media_photo SET content_rating = ? WHERE id IN (`+placeholders+`)`,
				append([]any{value}, photoIDs...)...)
			if err != nil {
				return nil, err
			}
		}
		updated, _ := res.RowsAffected()
		InvalidateIndex()
		return map[string]any{"updated": updated}, nil
	}

	value, err := parseRating(rating)
	if err != nil {
		return nil, err
	}
	table := "media_video"
	if kind == "album" {
		table = "media_album"
	}
	var matched int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM `+table+` WHERE id IN (`+placeholders+`)`, args...).Scan(&matched); err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE `+table+` SET content_rating = ? WHERE id IN (`+placeholders+`)`,
		append([]any{value}, args...)...)
	if err != nil {
		return nil, err
	}
	updated, _ := res.RowsAffected()
	InvalidateIndex()
	return map[string]any{
		"kind": kind, "rating": value, "label": ratingLabel(value),
		"requested": len(targets), "matched": matched, "updated": updated,
	}, nil
}

// ReviewSetState 批量改审核状态（state 必须三选一）。
func (s *Store) ReviewSetState(ctx context.Context, typ string, ids []string, state string) (map[string]any, error) {
	kind, err := normalizeReviewType(typ)
	if err != nil {
		return nil, err
	}
	value := strings.ToLower(strings.TrimSpace(state))
	if value != "pending" && value != "approved" && value != "rejected" {
		return nil, NewError(400, "state 只能是 pending / approved / rejected / all")
	}
	targets := uniqueIDs(ids)
	if len(targets) == 0 {
		return nil, NewError(400, "缺少 ids")
	}
	placeholders := "?" + strings.Repeat(",?", len(targets)-1)
	args := make([]any, 0, len(targets)+1)
	args = append(args, value)
	for _, t := range targets {
		args = append(args, t)
	}
	table := "media_album"
	if kind == "video" {
		table = "media_video"
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE `+table+` SET review_state = ? WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	updated, _ := res.RowsAffected()
	InvalidateIndex()
	return map[string]any{"updated": updated, "type": kind, "state": value}, nil
}

// ReviewInboundApprove 通过并采纳（review_state=approved + confirmed=1）。
func (s *Store) ReviewInboundApprove(ctx context.Context, ids []string) (map[string]any, error) {
	targets := uniqueIDs(ids)
	if len(targets) == 0 {
		return nil, NewError(400, "缺少 ids")
	}
	placeholders := "?" + strings.Repeat(",?", len(targets)-1)
	args := make([]any, len(targets))
	for i, t := range targets {
		args[i] = t
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE media_album SET review_state = 'approved', confirmed = 1 WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	updated, _ := res.RowsAffected()
	InvalidateIndex()
	return map[string]any{"approved": updated, "ids": targets}, nil
}

func normalizeReviewType(typ string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "album":
		return "album", nil
	case "video":
		return "video", nil
	}
	return "", NewError(400, "type 只能是 album / video")
}

func uniqueIDs(ids []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// ---- 库根 CRUD ----

func normalizeRootPath(path string) string {
	text := strings.ReplaceAll(strings.TrimSpace(path), "\\", "/")
	for len(text) > 1 && strings.HasSuffix(text, "/") && !strings.HasSuffix(text, ":/") {
		text = text[:len(text)-1]
	}
	return text
}

func requireRootName(name string) (string, error) {
	text := strings.TrimSpace(name)
	if text == "" {
		return "", NewError(400, "missing name")
	}
	if len([]rune(text)) > 64 {
		return "", NewError(400, "name 过长（最多 64 字符）")
	}
	return text, nil
}

func requireRootPath(path string) (string, error) {
	text := normalizeRootPath(path)
	if text == "" {
		return "", NewError(400, "missing path")
	}
	if len(text) > 512 {
		return "", NewError(400, "path 过长（最多 512 字符）")
	}
	info, err := os.Stat(filepath.FromSlash(text))
	if err != nil {
		return "", NewError(400, "path 不存在: "+text+"（先把盘挂上 / 建好目录再配根）")
	}
	if !info.IsDir() {
		return "", NewError(400, "path 不是目录: "+text)
	}
	return text, nil
}

func normalizeRootNote(note string) (string, error) {
	text := strings.TrimSpace(note)
	if len([]rune(text)) > 255 {
		return "", NewError(400, "note 过长（最多 255 字符）")
	}
	return text, nil
}

func (s *Store) rootView(ctx context.Context, id int64) (map[string]any, error) {
	var (
		name, path, kind string
		guest            sql.NullInt64
		note             sql.NullString
		created          sql.NullTime
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT name, path, kind, guest_visible, note, created_at FROM media_root WHERE id = ?`, id).
		Scan(&name, &path, &kind, &guest, &note, &created)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	abs := filepath.FromSlash(normalizeRootPath(path))
	_, statErr := os.Stat(abs)
	view := map[string]any{
		"id":           id,
		"name":         name,
		"path":         normalizeRootPath(path),
		"kind":         kind,
		"guestVisible": guest.Valid && guest.Int64 != 0,
		"note":         strPtr(note),
		"exists":       statErr == nil,
		"readable":     false,
	}
	if f, err := os.Open(abs); err == nil {
		view["readable"] = true
		f.Close()
	}
	if created.Valid {
		view["createdAt"] = created.Time.Format("2006-01-02 15:04:05")
	}
	return view, nil
}

// CreateRoot 新建库根。
func (s *Store) CreateRoot(ctx context.Context, name, path, kind, note string, guestVisible *bool) (map[string]any, error) {
	nameText, err := requireRootName(name)
	if err != nil {
		return nil, err
	}
	pathText, err := requireRootPath(path)
	if err != nil {
		return nil, err
	}
	kindText := strings.ToLower(strings.TrimSpace(kind))
	if kindText == "" {
		kindText = "root"
	}
	if !rootKinds[kindText] {
		return nil, NewError(400, "kind 只接受 root / thumbs / trash（收到："+kind+"）")
	}
	noteText, err := normalizeRootNote(note)
	if err != nil {
		return nil, err
	}
	var dupID int64
	var dupName string
	err = s.db.QueryRowContext(ctx, `SELECT id, name FROM media_root WHERE path = ? LIMIT 1`, pathText).
		Scan(&dupID, &dupName)
	if err == nil {
		return nil, NewError(409, "库根路径已存在：id="+itoaSmall(int(dupID))+" name="+dupName+" path="+pathText)
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	visible := true
	if guestVisible != nil {
		visible = *guestVisible
	}
	flag := 0
	if visible {
		flag = 1
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO media_root (name, path, kind, guest_visible, note) VALUES (?, ?, ?, ?, ?)`,
		nameText, pathText, kindText, flag, noteText)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	view, err := s.rootView(ctx, id)
	if err != nil {
		return nil, err
	}
	view["created"] = true
	view["hint"] = "新根还没有媒体行：跑一次 mode=scan（带 --root-id=" + itoaSmall(int(id)) +
		"）或 --root= 指向它，才能让 media_video/media_photo 的 root_id 落到这一行"
	InvalidateIndex()
	return view, nil
}

// UpdateRoot 局部更新库根（nil = 不改）。
func (s *Store) UpdateRoot(ctx context.Context, id int64, name, path, note *string, guestVisible *bool) (map[string]any, error) {
	var currentPath string
	err := s.db.QueryRowContext(ctx, `SELECT path FROM media_root WHERE id = ?`, id).Scan(&currentPath)
	if err == sql.ErrNoRows {
		return nil, NewError(404, "库根不存在: id="+itoaSmall(int(id)))
	}
	if err != nil {
		return nil, err
	}
	sets := []string{}
	args := []any{}
	pathChanged := false
	if name != nil {
		text, err := requireRootName(*name)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "name = ?")
		args = append(args, text)
	}
	if path != nil && strings.TrimSpace(*path) != "" {
		text, err := requireRootPath(*path)
		if err != nil {
			return nil, err
		}
		var dupID int64
		err = s.db.QueryRowContext(ctx, `SELECT id FROM media_root WHERE path = ? LIMIT 1`, text).Scan(&dupID)
		if err == nil && dupID != id {
			return nil, NewError(409, "库根路径已存在：id="+itoaSmall(int(dupID))+" path="+text)
		}
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		pathChanged = text != normalizeRootPath(currentPath)
		sets = append(sets, "path = ?")
		args = append(args, text)
	}
	if note != nil {
		text, err := normalizeRootNote(*note)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "note = ?")
		args = append(args, text)
	}
	if guestVisible != nil {
		flag := 0
		if *guestVisible {
			flag = 1
		}
		sets = append(sets, "guest_visible = ?")
		args = append(args, flag)
	}
	if len(sets) == 0 {
		return nil, NewError(400, "没有要修改的字段（name / path / note / guestVisible 至少给一个）")
	}
	args = append(args, id)
	if _, err := s.db.ExecContext(ctx,
		`UPDATE media_root SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		return nil, err
	}
	view, err := s.rootView(ctx, id)
	if err != nil {
		return nil, err
	}
	view["updated"] = true
	view["pathChanged"] = pathChanged
	if pathChanged {
		view["hint"] = "已改 path 但不会自动重扫：rel_path / root_id 仍指向旧布局，需要再跑一次 mode=scan 重新对齐"
	}
	InvalidateIndex()
	return view, nil
}

// DeleteRoot 删除库根（仍有引用时 400）。
func (s *Store) DeleteRoot(ctx context.Context, id int64) (map[string]any, error) {
	var name, path string
	err := s.db.QueryRowContext(ctx, `SELECT name, path FROM media_root WHERE id = ?`, id).Scan(&name, &path)
	if err == sql.ErrNoRows {
		return nil, NewError(404, "库根不存在: id="+itoaSmall(int(id)))
	}
	if err != nil {
		return nil, err
	}
	var videos, photos int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_video WHERE root_id = ?`, id).Scan(&videos); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_photo WHERE root_id = ?`, id).Scan(&photos); err != nil {
		return nil, err
	}
	if videos+photos > 0 {
		return nil, NewError(400, "库根仍被引用：root_id="+itoaSmall(int(id))+" 上还有 videos="+
			itoaSmall(int(videos))+" photos="+itoaSmall(int(photos))+"（先把这些行的 root_id 迁到别的根或置 NULL 再删）")
	}
	var defaultID sql.NullInt64
	_ = s.db.QueryRowContext(ctx, `SELECT id FROM media_root WHERE kind = 'root' ORDER BY id ASC LIMIT 1`).Scan(&defaultID)
	wasDefault := defaultID.Valid && defaultID.Int64 == id
	if _, err := s.db.ExecContext(ctx, `DELETE FROM media_root WHERE id = ?`, id); err != nil {
		return nil, err
	}
	out := map[string]any{"deleted": 1, "id": id, "name": name, "path": normalizeRootPath(path)}
	if wasDefault {
		out["warning"] = "删掉的是默认媒体根（kind='root' 的第一行）：扫描器 --root-id 缺省值会顺延到下一条"
	}
	InvalidateIndex()
	return out, nil
}
