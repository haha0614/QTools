package store

// 回收站：软删 / 恢复 / 列表 / 统计 / 彻底删除。
//
// 与 Java MediaAdminServiceImpl + MediaTrashSupport 对齐：
//   - 磁盘才是事实来源：trash/<kind>/[<rootId>/]<id>__<原名>，重名追加时间戳，绝不覆盖；
//   - 只改 media_video / media_album / media_photo 的 hidden，没有 deleted_at 列；
//   - 条目旁注 .meta/<条目名>.path 存 rel= / hash= / deleted=，行没了也能按旁注恢复；
//   - 列表按「真正删除时刻」倒序（旁注 deleted= → 旁注 mtime → 文件 mtime）。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	trashSep = "__"
	metaDir  = ".meta"
)

var (
	trashRootBucketRe = regexp.MustCompile("^\\d{1,10}$")
	trashStampRe      = regexp.MustCompile("^\\d{14}(_\\d+)?$")
	photoIDRe         = regexp.MustCompile("^\\d{1,19}$")
	photoSeqRe        = regexp.MustCompile("^\\d{1,6}$")
	simplifiedHashRe  = regexp.MustCompile("^[0-9a-f]{16}$")
	coverSeqRe        = regexp.MustCompile("/(\\d+)\\.[A-Za-z0-9]+$")
)

// TrashEntry 是回收站里的一个磁盘条目。
type TrashEntry struct {
	Kind      string
	ID        string
	Name      string
	Path      string
	IsDir     bool
	Bytes     int64
	DeletedAt *time.Time
	RootID    *int64
}

type trashVideo struct {
	id         string
	relPath    string
	rootID     sql.NullInt64
	posterPath sql.NullString
	posterFile sql.NullString
}

type trashAlbum struct {
	id        string
	dir       string
	coverPath sql.NullString
}

type trashPhoto struct {
	id          int64
	albumID     string
	seq         int
	relPath     string
	rootID      sql.NullInt64
	contentHash sql.NullString
}

// ---------------------------------------------------------------- 路径

func (s *Store) trashRoot() (string, error) {
	root := s.displayRoot()
	station := filepath.Join(root, stationDir)
	configured := strings.TrimSpace(s.trashPath)
	var trash string
	if configured == "" {
		trash = filepath.Join(station, "trash")
	} else {
		abs, err := filepath.Abs(configured)
		if err != nil {
			return "", NewError(500, "qtools.media.trashPath 必须位于 "+station)
		}
		trash = filepath.Clean(abs)
	}
	rel, err := filepath.Rel(station, trash)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", NewError(500, "qtools.media.trashPath 必须位于 "+station)
	}
	return trash, nil
}

func (s *Store) resolveTrashDir(kind string, rootID *int64) (string, error) {
	switch kind {
	case "video", "album", "photo":
	default:
		return "", NewError(400, "kind 只能是 video / album / photo")
	}
	if rootID != nil && *rootID <= 0 {
		return "", NewError(400, "invalid rootId")
	}
	base, err := s.trashRoot()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, kind)
	if rootID != nil {
		dir = filepath.Join(dir, strconv.FormatInt(*rootID, 10))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", NewError(500, "回收站目录不可用: "+dir)
	}
	return filepath.Clean(dir), nil
}

func (s *Store) relativize(path string) (string, error) {
	root := s.displayRoot()
	rel, err := filepath.Rel(root, filepath.Clean(path))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", ErrForbidden
	}
	return filepath.ToSlash(rel), nil
}

// resolveWriteTarget：写回目标必须在库根内、不能落在 _媒体站，且 realpath 之后仍在根内。
func (s *Store) resolveWriteTarget(ctx context.Context, rel string, rootID *int64) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", NewError(400, "missing path")
	}
	root, err := s.rootDir(ctx, rootID)
	if err != nil {
		return "", err
	}
	target, err := resolveInside(root, rel)
	if err != nil {
		return "", err
	}
	inside, _ := filepath.Rel(root, target)
	if inside == stationDir || strings.HasPrefix(inside, stationDir+string(filepath.Separator)) {
		return "", ErrForbidden
	}
	if err := ensureRealInside(root, target); err != nil {
		return "", err
	}
	return target, nil
}

// ensureRealInside 取「最近存在的祖先」的 realpath，确认没有借符号链接逃出库根。
func ensureRealInside(root, target string) error {
	probe := target
	for {
		if _, err := os.Lstat(probe); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return ErrNotFound
		}
		probe = parent
	}
	realProbe, err := filepath.EvalSymlinks(probe)
	if err != nil {
		return ErrNotFound
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return ErrNotFound
	}
	rel, err := filepath.Rel(realRoot, realProbe)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ErrForbidden
	}
	return nil
}

func (s *Store) rootIDOf(ctx context.Context, path string) *int64 {
	if path == "" {
		return nil
	}
	real := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(real); err == nil {
		real = resolved
	}
	if underDir(s.displayRoot(), real) {
		return nil
	}
	for _, r := range s.Roots(ctx) {
		if !strings.EqualFold(strings.TrimSpace(r.Kind), "root") || strings.TrimSpace(r.Path) == "" {
			continue
		}
		abs, err := filepath.Abs(r.Path)
		if err != nil {
			continue
		}
		realRoot := filepath.Clean(abs)
		if resolved, err := filepath.EvalSymlinks(realRoot); err == nil {
			realRoot = resolved
		}
		if underDir(realRoot, real) {
			id := r.ID
			return &id
		}
	}
	return nil
}

func underDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (s *Store) hasPhotoArtifact(hash string, preview bool) bool {
	if !safeContentHash.MatchString(hash) {
		return false
	}
	dir := "p"
	if preview {
		dir = "pv"
	}
	_, err := s.thumbFile(dir, strings.ToLower(hash)+".jpg")
	return err == nil
}

// ---------------------------------------------------------------- 行查询

func (s *Store) trashVideoByID(ctx context.Context, id string) (*trashVideo, error) {
	if strings.TrimSpace(id) == "" {
		return nil, NewError(404, "video not found: "+id)
	}
	var v trashVideo
	err := s.db.QueryRowContext(ctx,
		"SELECT id, rel_path, root_id, poster_path, poster_file FROM media_video WHERE id = ?", id).
		Scan(&v.id, &v.relPath, &v.rootID, &v.posterPath, &v.posterFile)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, NewError(404, "video not found: "+id)
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (s *Store) trashAlbumByID(ctx context.Context, id string) (*trashAlbum, error) {
	if strings.TrimSpace(id) == "" {
		return nil, NewError(404, "album not found: "+id)
	}
	var a trashAlbum
	err := s.db.QueryRowContext(ctx, "SELECT id, dir, cover_path FROM media_album WHERE id = ?", id).
		Scan(&a.id, &a.dir, &a.coverPath)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, NewError(404, "album not found: "+id)
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) trashPhotoByID(ctx context.Context, id int64) (*trashPhoto, error) {
	var p trashPhoto
	err := s.db.QueryRowContext(ctx,
		"SELECT id, album_id, seq, rel_path, root_id, content_hash FROM media_photo WHERE id = ?", id).
		Scan(&p.id, &p.albumID, &p.seq, &p.relPath, &p.rootID, &p.contentHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, NewError(404, "photo not found: "+strconv.FormatInt(id, 10))
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Store) trashPhotoByAlbumSeq(ctx context.Context, albumID string, seq int, echo string) (*trashPhoto, error) {
	var p trashPhoto
	err := s.db.QueryRowContext(ctx,
		"SELECT id, album_id, seq, rel_path, root_id, content_hash FROM media_photo WHERE album_id = ? AND seq = ?",
		albumID, seq).
		Scan(&p.id, &p.albumID, &p.seq, &p.relPath, &p.rootID, &p.contentHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, NewError(404, "photo not found: "+echo)
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// resolveTrashPhoto 与 Java resolvePhoto 同序：albumId+seq → 纯数字 id → albumId:seq。
func (s *Store) resolveTrashPhoto(ctx context.Context, id, albumID string, seq *int) (*trashPhoto, error) {
	if strings.TrimSpace(albumID) != "" && seq != nil {
		return s.trashPhotoByAlbumSeq(ctx, albumID, *seq, albumID+":"+strconv.Itoa(*seq))
	}
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return nil, NewError(400, "missing photo id")
	}
	if photoIDRe.MatchString(trimmed) {
		n, _ := strconv.ParseInt(trimmed, 10, 64)
		return s.trashPhotoByID(ctx, n)
	}
	if cut := strings.Index(trimmed, ":"); cut > 0 {
		seqText := trimmed[cut+1:]
		if photoSeqRe.MatchString(seqText) {
			n, _ := strconv.Atoi(seqText)
			return s.trashPhotoByAlbumSeq(ctx, trimmed[:cut], n, trimmed)
		}
	}
	return nil, NewError(400, "photo 需要 photoId 或 albumId + seq")
}

func (s *Store) albumRootID(ctx context.Context, albumID string) *int64 {
	if strings.TrimSpace(albumID) == "" {
		return nil
	}
	var root sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		"SELECT root_id FROM media_photo WHERE album_id = ? AND root_id IS NOT NULL ORDER BY seq ASC LIMIT 1", albumID).
		Scan(&root)
	if err != nil || !root.Valid {
		return nil
	}
	id := root.Int64
	return &id
}

func (s *Store) setHidden(ctx context.Context, kind, id string, flag int) (int64, error) {
	var res sql.Result
	var err error
	switch kind {
	case "video":
		res, err = s.db.ExecContext(ctx, "UPDATE media_video SET hidden = ? WHERE id = ?", flag, id)
	case "album":
		res, err = s.db.ExecContext(ctx, "UPDATE media_album SET hidden = ? WHERE id = ?", flag, id)
	default:
		n, convErr := strconv.ParseInt(id, 10, 64)
		if convErr != nil {
			return 0, NewError(500, "photo id 不是数字: "+id)
		}
		res, err = s.db.ExecContext(ctx, "UPDATE media_photo SET hidden = ? WHERE id = ?", flag, n)
	}
	if err != nil {
		return 0, err
	}
	updated, _ := res.RowsAffected()
	return updated, nil
}

// ---------------------------------------------------------------- 搬移

func uniqueTrashTarget(dir, id, baseName string) string {
	target := filepath.Join(dir, id+trashSep+baseName)
	if !pathExists(target) {
		return target
	}
	stamp := time.Now().Format("20060102150405")
	target = filepath.Join(dir, id+trashSep+stamp+trashSep+baseName)
	for n := 1; pathExists(target); n++ {
		target = filepath.Join(dir, id+trashSep+stamp+"_"+strconv.Itoa(n)+trashSep+baseName)
	}
	return target
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// moveOrCopy：同卷改名；跨卷退化为复制 + 删源，复制失败先清残留，绝不先删源。
func moveOrCopy(source, target string) error {
	if err := os.Rename(source, target); err == nil {
		return nil
	}
	if err := copyRecursive(source, target); err != nil {
		_ = os.RemoveAll(target)
		return err
	}
	return os.RemoveAll(source)
}

func copyRecursive(source, target string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return copyFile(source, target, info)
	}
	if err := os.MkdirAll(target, info.Mode().Perm()); err != nil {
		return err
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := copyRecursive(filepath.Join(source, entry.Name()), filepath.Join(target, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(source, target string, info os.FileInfo) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	_ = os.Chtimes(target, info.ModTime(), info.ModTime())
	return nil
}

func dirBytes(path string) int64 {
	var total int64
	_ = filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func entryBytes(path string, isDir bool) int64 {
	if isDir {
		return dirBytes(path)
	}
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return info.Size()
	}
	return 0
}

// ---------------------------------------------------------------- 旁注

type trashMeta struct {
	relPath   *string
	hash      *string
	deletedAt *int64
}

func metaFileOf(entryPath string) string {
	return filepath.Join(filepath.Dir(entryPath), metaDir, filepath.Base(entryPath)+".path")
}

func readTrashMeta(entryPath string) *trashMeta {
	raw, err := os.ReadFile(metaFileOf(entryPath))
	if err != nil {
		return nil
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil
	}
	if !strings.Contains(text, "=") {
		return &trashMeta{relPath: &text}
	}
	meta := &trashMeta{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		eq := strings.Index(line, "=")
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		value := strings.TrimSpace(line[eq+1:])
		switch key {
		case "rel":
			if value != "" {
				v := value
				meta.relPath = &v
			}
		case "hash":
			if value != "" {
				v := value
				meta.hash = &v
			}
		case "deleted":
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				meta.deletedAt = &n
			}
		}
	}
	if meta.relPath == nil && meta.hash == nil {
		return nil
	}
	return meta
}

// ---------------------------------------------------------------- 枚举

func (s *Store) scanTrashKind(ctx context.Context, kind string) ([]TrashEntry, error) {
	dir, err := s.resolveTrashDir(kind, nil)
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, NewError(500, "回收站不可读: "+dir)
	}
	var found []TrashEntry
	for _, item := range items {
		name := item.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(dir, name)
		if item.IsDir() && trashRootBucketRe.MatchString(name) {
			bucket, _ := strconv.ParseInt(name, 10, 64)
			inner, err := os.ReadDir(full)
			if err != nil {
				continue
			}
			for _, child := range inner {
				if strings.HasPrefix(child.Name(), ".") {
					continue
				}
				bucketID := bucket
				found = append(found, parseTrashEntry(kind, filepath.Join(full, child.Name()), &bucketID))
			}
			continue
		}
		found = append(found, parseTrashEntry(kind, full, nil))
	}
	sortTrashEntries(found)
	return found, nil
}

func parseTrashEntry(kind, path string, rootID *int64) TrashEntry {
	fileName := filepath.Base(path)
	entry := TrashEntry{Kind: kind, Name: fileName, Path: path, RootID: rootID}
	if cut := strings.Index(fileName, trashSep); cut > 0 {
		entry.ID = fileName[:cut]
		rest := fileName[cut+len(trashSep):]
		head := rest
		if end := strings.Index(rest, trashSep); end >= 0 {
			head = rest[:end]
		}
		if trashStampRe.MatchString(head) {
			if end := strings.Index(rest, trashSep); end >= 0 {
				entry.Name = rest[end+len(trashSep):]
			} else {
				entry.Name = rest
			}
			entry.DeletedAt = parseTrashStamp(head)
		} else {
			entry.Name = rest
		}
	}
	if info, err := os.Stat(path); err == nil {
		entry.IsDir = info.IsDir()
	}
	entry.Bytes = entryBytes(path, entry.IsDir)
	if entry.DeletedAt == nil {
		entry.DeletedAt = deletionTimeOf(path)
	}
	return entry
}

func parseTrashStamp(stamp string) *time.Time {
	if len(stamp) < 14 {
		return nil
	}
	t, err := time.ParseInLocation("20060102150405", stamp[:14], time.Local)
	if err != nil {
		return nil
	}
	return &t
}

// deletionTimeOf：旁注 deleted= → 旁注文件 mtime → 条目 mtime（老条目近似）。
func deletionTimeOf(path string) *time.Time {
	if meta := readTrashMeta(path); meta != nil && meta.deletedAt != nil && *meta.deletedAt > 0 {
		t := time.UnixMilli(*meta.deletedAt).Local()
		return &t
	}
	if info, err := os.Stat(metaFileOf(path)); err == nil {
		t := info.ModTime()
		return &t
	}
	if info, err := os.Stat(path); err == nil {
		t := info.ModTime()
		return &t
	}
	return nil
}

func sortTrashEntries(entries []TrashEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i].DeletedAt, entries[j].DeletedAt
		if a == nil {
			return b != nil
		}
		if b == nil {
			return false
		}
		return a.Before(*b)
	})
}

func (s *Store) listTrashEntries(ctx context.Context, kind, id string) ([]TrashEntry, error) {
	all, err := s.scanTrashKind(ctx, kind)
	if err != nil {
		return nil, err
	}
	var found []TrashEntry
	for _, entry := range all {
		if entry.ID == id {
			found = append(found, entry)
		}
	}
	return found, nil
}

func (s *Store) trashCount(ctx context.Context) int64 {
	trash, err := s.trashRoot()
	if err != nil {
		return 0
	}
	items, err := os.ReadDir(trash)
	if err != nil {
		return 0
	}
	var count int64
	for _, kindDir := range items {
		if !kindDir.IsDir() {
			continue
		}
		children, err := os.ReadDir(filepath.Join(trash, kindDir.Name()))
		if err != nil {
			continue
		}
		for _, child := range children {
			if child.IsDir() && trashRootBucketRe.MatchString(child.Name()) {
				inner, err := os.ReadDir(filepath.Join(trash, kindDir.Name(), child.Name()))
				if err == nil {
					count += int64(len(inner))
				}
				continue
			}
			count++
		}
	}
	return count
}

func (s *Store) trashBytes(ctx context.Context) int64 {
	trash, err := s.trashRoot()
	if err != nil {
		return 0
	}
	return dirBytes(trash)
}

// ---------------------------------------------------------------- 对外动作

func requireTrashKind(kind string) error {
	switch kind {
	case "video", "album", "photo":
		return nil
	}
	return NewError(400, "kind 只能是 video / album / photo")
}

// DeleteTrash 软删：搬到回收站并置 hidden=1。
func (s *Store) DeleteTrash(ctx context.Context, kind, id, albumID string, seq *int) (map[string]any, error) {
	if err := requireTrashKind(kind); err != nil {
		return nil, err
	}
	var (
		rel, trashID string
		rootID       *int64
		source       string
	)
	switch kind {
	case "video":
		video, err := s.trashVideoByID(ctx, id)
		if err != nil {
			return nil, err
		}
		rel, trashID = video.relPath, video.id
		if video.rootID.Valid {
			n := video.rootID.Int64
			rootID = &n
		}
		source, err = s.ResolveMedia(ctx, rel, rootID)
		if err != nil {
			return nil, err
		}
	case "album":
		album, err := s.trashAlbumByID(ctx, id)
		if err != nil {
			return nil, err
		}
		var shared int
		if err := s.db.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM media_album WHERE dir = ? AND id <> ?", album.dir, album.id).Scan(&shared); err != nil {
			return nil, err
		}
		if shared > 0 {
			return nil, NewError(409, fmt.Sprintf("目录 %s 被 %d 本其它相册共用，不能单独软删；请先给这些相册分目录或改用隐藏", album.dir, shared))
		}
		rel, trashID = album.dir, album.id
		source, err = s.resolveMediaDir(ctx, rel)
		if err != nil {
			return nil, err
		}
		rootID = s.rootIDOf(ctx, source)
	case "photo":
		photo, err := s.resolveTrashPhoto(ctx, id, albumID, seq)
		if err != nil {
			return nil, err
		}
		rel, trashID = photo.relPath, strconv.FormatInt(photo.id, 10)
		if photo.rootID.Valid {
			n := photo.rootID.Int64
			rootID = &n
		}
		source, err = s.ResolveMedia(ctx, rel, rootID)
		if err != nil {
			return nil, err
		}
	}
	targetDir, err := s.resolveTrashDir(kind, rootID)
	if err != nil {
		return nil, err
	}
	target := uniqueTrashTarget(targetDir, trashID, filepath.Base(source))
	if err := moveOrCopy(source, target); err != nil {
		return nil, NewError(500, "移动失败（跨盘或文件被占用）："+err.Error())
	}
	updated, err := s.setHidden(ctx, kind, trashID, 1)
	if err != nil {
		return nil, err
	}
	to, _ := s.relativize(target)
	return map[string]any{
		"moved":   true,
		"kind":    kind,
		"id":      trashID,
		"from":    rel,
		"to":      to,
		"rootId":  rootID,
		"updated": updated,
		"hidden":  true,
	}, nil
}

// resolveMediaDir 解析相册目录（必须是已存在的目录，且 realpath 后仍在根内）。
func (s *Store) resolveMediaDir(ctx context.Context, rel string) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", NewError(400, "missing dir")
	}
	if err := checkRelSyntax(rel); err != nil {
		return "", err
	}
	root, err := s.rootDir(ctx, nil)
	if err != nil {
		return "", err
	}
	dir, err := resolveInside(root, rel)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", ErrNotFound
	}
	inside, relErr := filepath.Rel(root, real)
	if relErr != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return "", ErrForbidden
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() {
		return "", ErrNotFound
	}
	return real, nil
}

// RestoreTrash 从回收站恢复并置 hidden=0；trashRel 且行已删时按旁注恢复。
func (s *Store) RestoreTrash(ctx context.Context, kind, id, albumID string, seq *int, trashRel string) (map[string]any, error) {
	if err := requireTrashKind(kind); err != nil {
		return nil, err
	}
	if strings.TrimSpace(trashRel) != "" && !s.trashRowExists(ctx, kind, id) {
		return s.restoreOrphan(ctx, kind, id, trashRel)
	}
	var (
		storedID string
		rel      string
		rootID   *int64
	)
	switch kind {
	case "video":
		video, err := s.trashVideoByID(ctx, id)
		if err != nil {
			return nil, err
		}
		storedID, rel = video.id, video.relPath
		if video.rootID.Valid {
			n := video.rootID.Int64
			rootID = &n
		}
	case "album":
		album, err := s.trashAlbumByID(ctx, id)
		if err != nil {
			return nil, err
		}
		storedID, rel = album.id, album.dir
		rootID = s.albumRootID(ctx, album.id)
	case "photo":
		photo, err := s.resolveTrashPhoto(ctx, id, albumID, seq)
		if err != nil {
			return nil, err
		}
		storedID, rel = strconv.FormatInt(photo.id, 10), photo.relPath
		if photo.rootID.Valid {
			n := photo.rootID.Int64
			rootID = &n
		}
	}
	candidates, err := s.listTrashEntries(ctx, kind, storedID)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, NewError(404, "回收站中没有该对象（"+storedID+"）")
	}
	source := candidates[len(candidates)-1].Path
	destination, err := s.resolveWriteTarget(ctx, rel, rootID)
	if err != nil {
		return nil, err
	}
	if pathExists(destination) {
		return nil, NewError(409, "原路径已存在，未覆盖："+rel)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return nil, NewError(500, "移动失败（跨盘或文件被占用）："+err.Error())
	}
	if err := moveOrCopy(source, destination); err != nil {
		return nil, NewError(500, "移动失败（跨盘或文件被占用）："+err.Error())
	}
	updated, err := s.setHidden(ctx, kind, storedID, 0)
	if err != nil {
		return nil, err
	}
	from, _ := s.relativize(source)
	return map[string]any{
		"restored": true,
		"kind":     kind,
		"id":       storedID,
		"from":     from,
		"to":       rel,
		"rootId":   rootID,
		"updated":  updated,
		"hidden":   false,
	}, nil
}

func (s *Store) trashRowExists(ctx context.Context, kind, id string) bool {
	switch kind {
	case "video":
		var one int
		return s.db.QueryRowContext(ctx, "SELECT 1 FROM media_video WHERE id = ?", id).Scan(&one) == nil
	case "album":
		var one int
		return s.db.QueryRowContext(ctx, "SELECT 1 FROM media_album WHERE id = ?", id).Scan(&one) == nil
	default:
		if !photoIDRe.MatchString(id) {
			return false
		}
		var one int
		return s.db.QueryRowContext(ctx, "SELECT 1 FROM media_photo WHERE id = ?", id).Scan(&one) == nil
	}
}

func (s *Store) restoreOrphan(ctx context.Context, kind, id, trashRel string) (map[string]any, error) {
	entry, err := s.resolveTrashTarget(ctx, kind, trashRel)
	if err != nil {
		return nil, err
	}
	meta := readTrashMeta(entry)
	if meta == nil || meta.relPath == nil {
		return nil, NewError(400, "这条回收站记录没有原路径（删除时未落盘），无法自动恢复："+trashRel)
	}
	var rootID *int64
	if bucket := filepath.Base(filepath.Dir(entry)); trashRootBucketRe.MatchString(bucket) {
		if n, err := strconv.ParseInt(bucket, 10, 64); err == nil {
			rootID = &n
		}
	}
	destination, err := s.resolveWriteTarget(ctx, *meta.relPath, rootID)
	if err != nil {
		return nil, err
	}
	if pathExists(destination) {
		destination = uniqueSuffix(destination)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return nil, NewError(500, "移回失败（跨盘或文件被占用）："+err.Error())
	}
	if err := moveOrCopy(entry, destination); err != nil {
		return nil, NewError(500, "移回失败（跨盘或文件被占用）："+err.Error())
	}
	to, _ := s.relativize(destination)
	return map[string]any{
		"restored": true,
		"kind":     kind,
		"id":       id,
		"from":     trashRel,
		"to":       to,
		"rootId":   rootID,
		"orphan":   true,
		"note":     "记录已不存在，文件已搬回原目录；下次扫描会重新入库",
	}, nil
}

func uniqueSuffix(target string) string {
	dir := filepath.Dir(target)
	name := filepath.Base(target)
	dot := strings.LastIndex(name, ".")
	base, ext := name, ""
	if dot > 0 {
		base, ext = name[:dot], name[dot:]
	}
	for i := 1; i < 1000; i++ {
		candidate := filepath.Join(dir, base+"_"+strconv.Itoa(i)+ext)
		if !pathExists(candidate) {
			return candidate
		}
	}
	return filepath.Join(dir, base+"_"+strconv.FormatInt(time.Now().UnixMilli(), 10)+ext)
}

// resolveTrashTarget 把 trashRel 解析为真实路径，并保证落在 trash/<kind> 之下。
func (s *Store) resolveTrashTarget(ctx context.Context, kind, rel string) (string, error) {
	if err := requireTrashKind(kind); err != nil {
		return "", err
	}
	rel = strings.TrimSpace(rel)
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", ErrForbidden
	}
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") {
		return "", ErrForbidden
	}
	if len(rel) > 1 && rel[1] == ':' {
		return "", ErrForbidden
	}
	root, err := s.rootDir(ctx, nil)
	if err != nil {
		return "", err
	}
	target, err := resolveInside(root, rel)
	if err != nil {
		return "", err
	}
	trash, err := s.trashRoot()
	if err != nil {
		return "", err
	}
	if !underDir(trash, target) {
		return "", ErrForbidden
	}
	return s.requireTrashObject(kind, target)
}

func (s *Store) requireTrashObject(kind, target string) (string, error) {
	trash, err := s.trashRoot()
	if err != nil {
		return "", err
	}
	kindDir := filepath.Join(trash, kind)
	realKind, err := filepath.EvalSymlinks(kindDir)
	if err != nil {
		realKind = kindDir
	}
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", NewError(404, "回收站中没有该对象: "+filepath.Base(target))
	}
	if !underDir(realKind, real) || strings.EqualFold(real, realKind) {
		return "", ErrForbidden
	}
	if info, err := os.Stat(real); err == nil && info.IsDir() && trashRootBucketRe.MatchString(filepath.Base(real)) {
		return "", ErrForbidden
	}
	return real, nil
}

// TrashPage 回收站分页（磁盘枚举后内存分页）。
func (s *Store) TrashPage(ctx context.Context, kind, keyword string, pageNum, pageSize int) (map[string]any, error) {
	kindFilter := "all"
	if value := strings.TrimSpace(kind); value != "" {
		lower := strings.ToLower(value)
		if lower != "all" && lower != "*" {
			if err := requireTrashKind(lower); err != nil {
				return nil, err
			}
			kindFilter = lower
		}
	}
	kinds := []string{"video", "album", "photo"}
	if kindFilter != "all" {
		kinds = []string{kindFilter}
	}
	var entries []TrashEntry
	for _, k := range kinds {
		found, err := s.scanTrashKind(ctx, k)
		if err != nil {
			return nil, err
		}
		entries = append(entries, found...)
	}
	// 列表按删除时刻倒序（null 仍在最后）
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i].DeletedAt, entries[j].DeletedAt
		if a == nil {
			return false
		}
		if b == nil {
			return true
		}
		return a.After(*b)
	})
	needle := strings.ToLower(strings.TrimSpace(keyword))
	rows := make([]map[string]any, 0)
	for _, entry := range entries {
		row, err := s.trashRow(ctx, entry)
		if err != nil {
			return nil, err
		}
		if needle != "" {
			matched := false
			for _, key := range []string{"name", "originalRel", "id", "kind"} {
				if value, ok := row[key].(string); ok && strings.Contains(strings.ToLower(value), needle) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		rows = append(rows, row)
	}
	total := int64(len(rows))
	size := pageSize
	if size <= 0 {
		size = 20
	}
	if size > 200 {
		size = 200
	}
	page := pageNum
	if page < 1 {
		page = 1
	}
	from := (page - 1) * size
	if from > len(rows) {
		from = len(rows)
	}
	to := from + size
	if to > len(rows) {
		to = len(rows)
	}
	return map[string]any{
		"total": total,
		"rows":  rows[from:to],
		"code":  200,
		"msg":   "查询成功",
	}, nil
}

func (s *Store) trashRow(ctx context.Context, entry TrashEntry) (map[string]any, error) {
	var originalRel, thumbURL, previewURL *string
	var hash string
	switch entry.Kind {
	case "video":
		if video, err := s.trashVideoByID(ctx, entry.ID); err == nil {
			rel := video.relPath
			originalRel = &rel
			ver := ""
			if video.posterPath.Valid && video.posterPath.String != "" {
				ver = video.posterPath.String
			} else if video.posterFile.Valid {
				ver = video.posterFile.String
			}
			url := "/api/media/thumb/v/" + video.id
			if ver != "" {
				url += "?v=" + strconv.FormatInt(int64(uint32(javaStringHash(ver))), 16)
			}
			thumbURL = &url
		}
	case "album":
		if album, err := s.trashAlbumByID(ctx, entry.ID); err == nil {
			dir := album.dir
			originalRel = &dir
			if album.coverPath.Valid && album.coverPath.String != "" {
				seqText := coverSeq(album.coverPath.String)
				coverHash := ""
				if n, err := strconv.Atoi(seqText); err == nil {
					coverHash = s.photoHash(ctx, album.id, n)
				}
				var seqValue *int
				if n, err := strconv.Atoi(seqText); err == nil {
					seqValue = &n
				}
				thumbURL = s.photoURL("/api/media/thumb/p/", album.id, seqValue, validContentHashString(coverHash), false)
			}
		}
	case "photo":
		if entry.ID != "" && photoIDRe.MatchString(entry.ID) {
			if n, err := strconv.ParseInt(entry.ID, 10, 64); err == nil {
				if photo, err := s.trashPhotoByID(ctx, n); err == nil {
					rel := photo.relPath
					originalRel = &rel
					hash = strings.ToLower(strings.TrimSpace(photo.contentHash.String))
					thumbURL = s.photoURL("/api/media/thumb/p/", photo.albumID, &photo.seq, validContentHashString(hash), false)
				}
			}
		}
	}
	if originalRel == nil {
		if meta := readTrashMeta(entry.Path); meta != nil {
			if meta.relPath != nil {
				originalRel = meta.relPath
			}
			if hash == "" && meta.hash != nil {
				hash = strings.ToLower(strings.TrimSpace(*meta.hash))
			}
		}
	}
	if entry.Kind == "photo" && hash != "" {
		if thumbURL == nil {
			thumbURL = s.photoURL("/api/media/thumb/p/", "", nil, validContentHashString(hash), false)
		}
		previewURL = s.photoURL("/api/media/preview/p/", "", nil, validContentHashString(hash), true)
		if previewURL == nil {
			previewURL = thumbURL
		}
	}
	trashRel, err := s.relativize(entry.Path)
	if err != nil {
		return nil, err
	}
	row := map[string]any{
		"kind":        entry.Kind,
		"id":          entry.ID,
		"rootId":      entry.RootID,
		"name":        entry.Name,
		"originalRel": originalRel,
		"orphan":      originalRel == nil,
		"trashRel":    trashRel,
		"bytes":       entry.Bytes,
		"deletedAt":   nil,
		"isDir":       entry.IsDir,
		"thumbUrl":    thumbURL,
		"previewUrl":  previewURL,
	}
	if entry.DeletedAt != nil {
		row["deletedAt"] = entry.DeletedAt.Format("2006-01-02 15:04:05")
	}
	return row, nil
}

func validContentHashString(raw string) *string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if !simplifiedHashRe.MatchString(value) {
		return nil
	}
	return &value
}

// TrashStats 统计：顶层 count/bytes 是整棵 trash 树，byKind 只数条目。
func (s *Store) TrashStats(ctx context.Context) (map[string]any, error) {
	byKind := map[string]any{}
	for _, kind := range []string{"video", "album", "photo"} {
		entries, err := s.scanTrashKind(ctx, kind)
		if err != nil {
			return nil, err
		}
		var bytes int64
		for _, entry := range entries {
			bytes += entry.Bytes
		}
		byKind[kind] = map[string]any{"count": len(entries), "bytes": bytes}
	}
	return map[string]any{
		"count":  s.trashCount(ctx),
		"bytes":  s.trashBytes(ctx),
		"byKind": byKind,
	}, nil
}

// PurgeTrash 彻底删除：只允许 trash/<kind> 下的对象。
func (s *Store) PurgeTrash(ctx context.Context, kind, id, trashRel string) (map[string]any, error) {
	if err := requireTrashKind(kind); err != nil {
		return nil, err
	}
	var target string
	if strings.TrimSpace(trashRel) != "" {
		resolved, err := s.resolveTrashTarget(ctx, kind, trashRel)
		if err != nil {
			return nil, err
		}
		target = resolved
	} else {
		if strings.TrimSpace(id) == "" {
			return nil, NewError(400, "missing id")
		}
		entries, err := s.listTrashEntries(ctx, kind, id)
		if err != nil {
			return nil, err
		}
		if len(entries) == 0 {
			return nil, NewError(404, "回收站中没有该对象（"+id+"）")
		}
		resolved, err := s.requireTrashObject(kind, entries[len(entries)-1].Path)
		if err != nil {
			return nil, err
		}
		target = resolved
	}
	bytes := entryBytes(target, true)
	info, err := os.Stat(target)
	isDir := err == nil && info.IsDir()
	if err := os.RemoveAll(target); err != nil {
		return nil, NewError(500, "彻底删除失败："+err.Error())
	}
	rel, _ := s.relativize(target)
	return map[string]any{
		"purged":   true,
		"kind":     kind,
		"id":       id,
		"isDir":    isDir,
		"trashRel": rel,
		"bytes":    bytes,
		"freed":    bytes,
	}, nil
}

// ---------------------------------------------------------------- 工具

// javaStringHash 复刻 Java String.hashCode（UTF-16 码元，32 位溢出）。
func javaStringHash(s string) int32 {
	var h int32
	for _, r := range s {
		if r <= 0xFFFF {
			h = 31*h + int32(r)
			continue
		}
		r -= 0x10000
		h = 31*h + int32(0xD800+(r>>10))
		h = 31*h + int32(0xDC00+(r&0x3FF))
	}
	return h
}

func coverSeq(coverPath string) string {
	normalized := strings.ReplaceAll(coverPath, "\\", "/")
	m := coverSeqRe.FindStringSubmatch(normalized)
	if m == nil {
		return "0000"
	}
	return m[1]
}

// photoURL 拼缩略图 / 预览图 URL：能命中产物走内容寻址，否则回退 <albumId>/<%04d>。
func (s *Store) photoURL(prefix, albumID string, seq *int, contentHash *string, preview bool) *string {
	if !preview && contentHash != nil && s.hasPhotoArtifactBig(*contentHash) {
		url := "/api/media/thumb/p8/" + *contentHash
		return &url
	}
	if contentHash != nil && s.hasPhotoArtifact(*contentHash, preview) {
		url := prefix + *contentHash
		return &url
	}
	if albumID == "" || seq == nil {
		return nil
	}
	url := fmt.Sprintf("%s%s/%04d", prefix, albumID, *seq)
	return &url
}
