package store

// 媒体文件定位：/api/media/file、thumb、preview、sprite。
//
// 与 Java MediaFileServiceImpl 的规则一致：
//   - 路径白名单（拒 NUL / 绝对路径 / 盘符 / UNC / 越界），并禁止访问站内目录 `_媒体站`；
//   - 缩略图优先内容寻址（<content_hash>.jpg），回退老命名（<id>.jpg / <albumId>/<%04d>.jpg）；
//   - 多库根：显式 r 只在该根内找；不带 r 先默认根，再依次试其它 kind='root' 的根。

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	// ErrForbidden 路径越界 / 非法。
	ErrForbidden = errors.New("forbidden")
	// ErrBadRequest 参数缺失或非法。
	ErrBadRequest = errors.New("bad request")
)

var (
	safeID          = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	safeAlbumID     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)
	safeIndex       = regexp.MustCompile(`^\d{1,6}$`)
	safeContentHash = regexp.MustCompile(`^[0-9a-fA-F]{6,64}$`)
)

const stationDir = "_媒体站"

// Root 是 media_root 的一行。
type Root struct {
	ID   int64
	Name string
	Path string
	Kind string
}

// Roots 读取库根清单（表不存在时返回空，不影响默认根）。
func (s *Store) Roots(ctx context.Context) []Root {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, path, kind FROM media_root ORDER BY id ASC`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Root
	for rows.Next() {
		var r Root
		var name, path, kind sql.NullString
		if err := rows.Scan(&r.ID, &name, &path, &kind); err != nil {
			return out
		}
		r.Name = name.String
		r.Path = path.String
		r.Kind = kind.String
		out = append(out, r)
	}
	return out
}

func (s *Store) rootDir(ctx context.Context, rootID *int64) (string, error) {
	if rootID == nil {
		dir := strings.TrimSpace(s.rootPath)
		if dir == "" {
			return "", ErrNotFound
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", ErrNotFound
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			return "", ErrNotFound
		}
		return filepath.Clean(abs), nil
	}
	var path sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT path FROM media_root WHERE id = ?`, *rootID).Scan(&path)
	if err == sql.ErrNoRows || !path.Valid || strings.TrimSpace(path.String) == "" {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(path.String)
	if err != nil {
		return "", ErrNotFound
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", ErrNotFound
	}
	return filepath.Clean(abs), nil
}

func (s *Store) otherRoots(ctx context.Context, primary string) []string {
	var out []string
	for _, r := range s.Roots(ctx) {
		if !strings.EqualFold(strings.TrimSpace(r.Kind), "root") || strings.TrimSpace(r.Path) == "" {
			continue
		}
		abs, err := filepath.Abs(r.Path)
		if err != nil {
			continue
		}
		abs = filepath.Clean(abs)
		if strings.EqualFold(abs, primary) {
			continue
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			continue
		}
		dup := false
		for _, existing := range out {
			if strings.EqualFold(existing, abs) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, abs)
		}
	}
	return out
}

// ResolveMedia 解析 /api/media/file 的 p（可选 r）。
func (s *Store) ResolveMedia(ctx context.Context, rel string, rootID *int64) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", ErrBadRequest
	}
	if err := checkRelSyntax(rel); err != nil {
		return "", err
	}
	root, err := s.rootDir(ctx, rootID)
	if err != nil {
		return "", err
	}
	if rootID != nil {
		return fileIn(root, rel)
	}
	if path, err := fileIn(root, rel); err == nil {
		return path, nil
	} else if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	for _, other := range s.otherRoots(ctx, root) {
		if path, err := fileIn(other, rel); err == nil {
			return path, nil
		}
	}
	return "", ErrNotFound
}

func checkRelSyntax(rel string) error {
	if strings.ContainsRune(rel, 0) {
		return ErrForbidden
	}
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return ErrForbidden
	}
	if len(rel) >= 2 && rel[1] == ':' {
		return ErrForbidden
	}
	if strings.HasPrefix(rel, `\\`) || strings.HasPrefix(rel, "//") {
		return ErrForbidden
	}
	return nil
}

func resolveInside(root, rel string) (string, error) {
	path := filepath.Join(root, filepath.FromSlash(rel))
	relToRoot, err := filepath.Rel(root, path)
	if err != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) {
		return "", ErrForbidden
	}
	return path, nil
}

func fileIn(root, rel string) (string, error) {
	path, err := resolveInside(root, rel)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrNotFound
		}
		return "", ErrNotFound
	}
	inside, err := filepath.Rel(root, real)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return "", ErrForbidden
	}
	if strings.HasPrefix(inside, stationDir+string(filepath.Separator)) || inside == stationDir {
		return "", ErrForbidden
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() {
		return "", ErrNotFound
	}
	return real, nil
}

func (s *Store) thumbsRoot() string {
	if strings.TrimSpace(s.thumbsPath) == "" {
		return ""
	}
	abs, err := filepath.Abs(s.thumbsPath)
	if err != nil {
		return filepath.Clean(s.thumbsPath)
	}
	return filepath.Clean(abs)
}

func (s *Store) thumbFile(sub, name string) (string, error) {
	root := s.thumbsRoot()
	if root == "" {
		return "", ErrNotFound
	}
	path := filepath.Join(root, sub, name)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", ErrNotFound
	}
	return path, nil
}

// ContentHashOfVideo 取视频内容哈希（用于内容寻址产物）。
func (s *Store) ContentHashOfVideo(ctx context.Context, id string) string {
	var hash sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT content_hash FROM media_video WHERE id = ? LIMIT 1`, id).Scan(&hash); err != nil {
		return ""
	}
	return strings.TrimSpace(hash.String)
}

func (s *Store) photoHash(ctx context.Context, albumID string, seq int) string {
	var hash sql.NullString
	if err := s.db.QueryRowContext(ctx,
		`SELECT content_hash FROM media_photo WHERE album_id = ? AND seq = ? LIMIT 1`, albumID, seq).Scan(&hash); err != nil {
		return ""
	}
	return strings.TrimSpace(hash.String)
}

// ResolveThumbVideo：thumbs/v/<hash>.jpg，回退 thumbs/v/<id>.jpg。
func (s *Store) ResolveThumbVideo(ctx context.Context, id string) (string, error) {
	if !safeID.MatchString(id) {
		return "", ErrForbidden
	}
	if hash := s.ContentHashOfVideo(ctx, id); safeContentHash.MatchString(hash) {
		if path, err := s.thumbFile("v", strings.ToLower(hash)+".jpg"); err == nil {
			return path, nil
		}
	}
	return s.thumbFile("v", id+".jpg")
}

// ResolveSprite：thumbs/s/<hash>.jpg，回退 <id>.jpg。
func (s *Store) ResolveSprite(ctx context.Context, id string) (string, error) {
	if !safeID.MatchString(id) {
		return "", ErrForbidden
	}
	if hash := s.ContentHashOfVideo(ctx, id); safeContentHash.MatchString(hash) {
		if path, err := s.thumbFile("s", strings.ToLower(hash)+".jpg"); err == nil {
			return path, nil
		}
	}
	return s.thumbFile("s", id+".jpg")
}

// ResolvePreviewClip：thumbs/pv2/<hash>.mp4|webm，回退 <id>.mp4|webm。
func (s *Store) ResolvePreviewClip(ctx context.Context, id string) (string, error) {
	if !safeID.MatchString(id) {
		return "", ErrForbidden
	}
	stems := []string{id}
	if hash := s.ContentHashOfVideo(ctx, id); safeContentHash.MatchString(hash) {
		stems = []string{strings.ToLower(hash), id}
	}
	for _, stem := range stems {
		for _, ext := range []string{".mp4", ".webm"} {
			if path, err := s.thumbFile("pv2", stem+ext); err == nil {
				return path, nil
			}
		}
	}
	return "", ErrNotFound
}

// ResolveThumbPhotoByHash：thumbs/p|pv/<hash>.jpg（只认内容寻址）。
func (s *Store) ResolveThumbPhotoByHash(hash string, preview bool) (string, error) {
	if !safeContentHash.MatchString(hash) {
		return "", ErrForbidden
	}
	dir := "p"
	if preview {
		dir = "pv"
	}
	return s.thumbFile(dir, strings.ToLower(hash)+".jpg")
}

// ResolveThumbPhotoBig：thumbs/p8/<hash>.jpg，回退 400 宽的 p/<hash>.jpg。
func (s *Store) ResolveThumbPhotoBig(hash string) (string, error) {
	if !safeContentHash.MatchString(hash) {
		return "", ErrForbidden
	}
	h := strings.ToLower(hash)
	if path, err := s.thumbFile("p8", h+".jpg"); err == nil {
		return path, nil
	}
	return s.thumbFile("p", h+".jpg")
}

// ResolveThumbPhoto：thumbs/p|pv/<hash>.jpg，回退 <albumId>/<%04d>.jpg。
func (s *Store) ResolveThumbPhoto(ctx context.Context, albumID, index string, preview bool) (string, error) {
	if !safeAlbumID.MatchString(albumID) {
		return "", ErrForbidden
	}
	dir := "p"
	if preview {
		dir = "pv"
	}
	if safeContentHash.MatchString(index) && !safeIndex.MatchString(index) {
		return s.thumbFile(dir, strings.ToLower(index)+".jpg")
	}
	if !safeIndex.MatchString(index) {
		return "", ErrForbidden
	}
	seq, _ := strconv.Atoi(index)
	name := strings.Repeat("0", max(0, 4-len(index))) + index
	if hash := s.photoHash(ctx, albumID, seq); safeContentHash.MatchString(hash) {
		if path, err := s.thumbFile(dir, strings.ToLower(hash)+".jpg"); err == nil {
			return path, nil
		}
	}
	root := s.thumbsRoot()
	if root == "" {
		return "", ErrNotFound
	}
	path := filepath.Join(root, dir, albumID, name+".jpg")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", ErrNotFound
	}
	return path, nil
}

// HasPhotoArtifactBig 判断 800 宽缩略图是否存在（相册封面用）。
func (s *Store) hasPhotoArtifactBig(hash string) bool {
	if !safeContentHash.MatchString(hash) {
		return false
	}
	_, err := s.thumbFile("p8", strings.ToLower(hash)+".jpg")
	return err == nil
}

// ThumbsRoot 暴露缩略图根（裁剪缓存要落在它下面）。
func (s *Store) ThumbsRoot() string { return s.thumbsRoot() }

// ResolvePhotoOriginal 定位相册里第 seq 张的原图（头像裁剪优先用它）。
func (s *Store) ResolvePhotoOriginal(ctx context.Context, albumID, index string) (string, error) {
	if !safeAlbumID.MatchString(albumID) || !safeIndex.MatchString(index) {
		return "", ErrForbidden
	}
	seq, _ := strconv.Atoi(index)
	var (
		rel  sql.NullString
		root sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT rel_path, root_id FROM media_photo WHERE album_id = ? AND seq = ? LIMIT 1`, albumID, seq).
		Scan(&rel, &root)
	if err == sql.ErrNoRows || !rel.Valid || strings.TrimSpace(rel.String) == "" {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	var rootID *int64
	if root.Valid {
		v := root.Int64
		rootID = &v
	}
	return s.ResolveMedia(ctx, rel.String, rootID)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
