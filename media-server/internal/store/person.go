package store

// 人物接口（站端只读）：/api/media/persons、/person/{id}、/person/{id}/videos|albums。
//
// 口径与 Java MediaPersonServiceImpl 的「游客分支」一致：
//   - 名下没有可见作品的人物整条不输出（详情 404，与不存在同口径）；
//   - 计数用可见口径（videoCount / albumCount / photoCount）；
//   - 头像来源不可见时整组头像字段回 null，并标 avatarHidden=true。

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

type personBriefRow struct {
	id         int64
	name       string
	alias      sql.NullString
	useCount   sql.NullInt64
	avatarPath sql.NullString
	avatarKind sql.NullString
	avatarRef  sql.NullString
	note       sql.NullString
	bgScale    sql.NullFloat64
	bgDx       sql.NullFloat64
	bgDy       sql.NullFloat64
}

type personDetailRow struct {
	id           int64
	name         string
	alias        sql.NullString
	note         sql.NullString
	avatarPath   sql.NullString
	avatarKind   sql.NullString
	avatarRef    sql.NullString
	bgScale      sql.NullFloat64
	bgDx         sql.NullFloat64
	bgDy         sql.NullFloat64
	gender       sql.NullString
	birthday     sql.NullTime
	useCount     sql.NullInt64
	measurements sql.NullString
	careerStart  sql.NullInt64
	careerEnd    sql.NullInt64
	tattoos      sql.NullString
	piercings    sql.NullString
	ethnicity    sql.NullString
	hairColor    sql.NullString
	eyeColor     sql.NullString
	heightCm     sql.NullInt64
	weightKg     sql.NullInt64
	fakeBoobs    sql.NullBool
	nationality  sql.NullString
	twitter      sql.NullString
	instagram    sql.NullString
}

type personStat struct {
	videoCount   int64
	albumCount   int64
	photoCount   int64
	coverPath    sql.NullString
	coverVideoID sql.NullString
}

func (s *Store) personRows(ctx context.Context) ([]personRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name FROM media_person WHERE hidden = 0 ORDER BY sort ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []personRow
	for rows.Next() {
		var p personRow
		if err := rows.Scan(&p.id, &p.name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

type personRow struct {
	id   int64
	name string
}

// PersonBrief 是 /api/media/persons 的清单节点。
type PersonBrief struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Alias         *string  `json:"alias"`
	UseCount      int      `json:"useCount"`
	AvatarKind    *string  `json:"avatarKind"`
	AvatarRef     *string  `json:"avatarRef"`
	AvatarURL     *string  `json:"avatarUrl"`
	AvatarHidden  bool     `json:"avatarHidden,omitempty"`
	BgScale       *float64 `json:"bgScale,omitempty"`
	BgDx          *float64 `json:"bgDx,omitempty"`
	BgDy          *float64 `json:"bgDy,omitempty"`
	IsPlaceholder bool     `json:"isPlaceholder"`
	VideoCount    *int64   `json:"videoCount,omitempty"`
	AlbumCount    *int64   `json:"albumCount,omitempty"`
	PhotoCount    *int64   `json:"photoCount,omitempty"`
}

// Persons 返回游客可见的人物清单。
func (s *Store) Persons(ctx context.Context) ([]PersonBrief, error) {
	vis, err := s.loadVisibility(ctx)
	if err != nil {
		return nil, err
	}
	stats, err := s.guestPersonStats(ctx, vis)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, alias, use_count, avatar_path, avatar_kind, avatar_ref, note,
		        bg_scale, bg_dx, bg_dy
		 FROM media_person WHERE hidden = 0
		 ORDER BY use_count DESC, sort ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PersonBrief{}
	for rows.Next() {
		var p personBriefRow
		if err := rows.Scan(&p.id, &p.name, &p.alias, &p.useCount, &p.avatarPath,
			&p.avatarKind, &p.avatarRef, &p.note, &p.bgScale, &p.bgDx, &p.bgDy); err != nil {
			return nil, err
		}
		stat := stats[p.id]
		if stat == nil || (stat.videoCount == 0 && stat.albumCount == 0) {
			continue
		}
		avatarOK := s.avatarVisible(ctx, vis, p.avatarKind, p.avatarRef)
		node := PersonBrief{
			ID:            p.id,
			Name:          p.name,
			Alias:         strPtr(p.alias),
			UseCount:      int(nullInt(p.useCount)),
			IsPlaceholder: isPlaceholder(p.name, nullStringValue(p.note)),
		}
		if avatarOK {
			node.AvatarKind = strPtr(p.avatarKind)
			node.AvatarRef = strPtr(p.avatarRef)
			node.AvatarURL = avatarURL(p.avatarKind, p.avatarRef, p.avatarPath)
		} else {
			node.AvatarHidden = true
		}
		if p.bgScale.Valid {
			v := p.bgScale.Float64
			node.BgScale = &v
		}
		if p.bgDx.Valid {
			v := p.bgDx.Float64
			node.BgDx = &v
		}
		if p.bgDy.Valid {
			v := p.bgDy.Float64
			node.BgDy = &v
		}
		vc, ac, pc := stat.videoCount, stat.albumCount, stat.photoCount
		node.VideoCount = &vc
		node.AlbumCount = &ac
		node.PhotoCount = &pc
		out = append(out, node)
	}
	return out, rows.Err()
}

// PersonDetail 是 /api/media/person/{id} 的响应。
type PersonDetail struct {
	ID            int64    `json:"id"`
	Name          string   `json:"name"`
	Alias         *string  `json:"alias"`
	Note          *string  `json:"note"`
	IsPlaceholder bool     `json:"isPlaceholder"`
	AvatarPath    *string  `json:"avatarPath"`
	AvatarKind    *string  `json:"avatarKind"`
	AvatarRef     *string  `json:"avatarRef"`
	AvatarURL     *string  `json:"avatarUrl"`
	AvatarHidden  bool     `json:"avatarHidden,omitempty"`
	BgScale       *float64 `json:"bgScale,omitempty"`
	BgDx          *float64 `json:"bgDx,omitempty"`
	BgDy          *float64 `json:"bgDy,omitempty"`
	Gender        *string  `json:"gender"`
	Birthday      *string  `json:"birthday"`
	UseCount      int      `json:"useCount"`
	VideoCount    int64    `json:"videoCount"`
	AlbumCount    int64    `json:"albumCount"`
	PhotoCount    int64    `json:"photoCount"`
	CoverPath     *string  `json:"coverPath,omitempty"`
	CoverVideoID  *string  `json:"coverVideoId,omitempty"`

	Measurements *string `json:"measurements,omitempty"`
	CareerStart  *int    `json:"careerStart,omitempty"`
	CareerEnd    *int    `json:"careerEnd,omitempty"`
	Tattoos      *string `json:"tattoos,omitempty"`
	Piercings    *string `json:"piercings,omitempty"`
	Ethnicity    *string `json:"ethnicity,omitempty"`
	HairColor    *string `json:"hairColor,omitempty"`
	EyeColor     *string `json:"eyeColor,omitempty"`
	HeightCm     *int    `json:"heightCm,omitempty"`
	WeightKg     *int    `json:"weightKg,omitempty"`
	FakeBoobs    *bool   `json:"fakeBoobs,omitempty"`
	Nationality  *string `json:"nationality,omitempty"`
	Twitter      *string `json:"twitter,omitempty"`
	Instagram    *string `json:"instagram,omitempty"`
}

// Person 返回人物详情；游客看不到任何可见作品时返回 ErrNotFound。
func (s *Store) Person(ctx context.Context, id int64) (*PersonDetail, error) {
	var p personDetailRow
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, alias, note, avatar_path, avatar_kind, avatar_ref,
		        bg_scale, bg_dx, bg_dy, gender, birthday, use_count,
		        measurements, career_start, career_end, tattoos, piercings, ethnicity,
		        hair_color, eye_color, height_cm, weight_kg, fake_boobs, nationality, twitter, instagram
		 FROM media_person WHERE id = ?`, id).Scan(
		&p.id, &p.name, &p.alias, &p.note, &p.avatarPath, &p.avatarKind, &p.avatarRef,
		&p.bgScale, &p.bgDx, &p.bgDy, &p.gender, &p.birthday, &p.useCount,
		&p.measurements, &p.careerStart, &p.careerEnd, &p.tattoos, &p.piercings, &p.ethnicity,
		&p.hairColor, &p.eyeColor, &p.heightCm, &p.weightKg, &p.fakeBoobs, &p.nationality,
		&p.twitter, &p.instagram)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	vis, err := s.loadVisibility(ctx)
	if err != nil {
		return nil, err
	}
	stats, err := s.guestPersonStats(ctx, vis)
	if err != nil {
		return nil, err
	}
	stat := stats[id]
	if stat == nil || (stat.videoCount == 0 && stat.albumCount == 0) {
		return nil, ErrNotFound
	}

	node := &PersonDetail{
		ID:            p.id,
		Name:          p.name,
		Alias:         strPtr(p.alias),
		Note:          strPtr(p.note),
		IsPlaceholder: isPlaceholder(p.name, nullStringValue(p.note)),
		AvatarPath:    strPtr(p.avatarPath),
		AvatarKind:    strPtr(p.avatarKind),
		AvatarRef:     strPtr(p.avatarRef),
		AvatarURL:     avatarURL(p.avatarKind, p.avatarRef, p.avatarPath),
		Gender:        strPtr(p.gender),
		UseCount:      int(nullInt(p.useCount)),
		VideoCount:    stat.videoCount,
		AlbumCount:    stat.albumCount,
		PhotoCount:    stat.photoCount,
	}
	if p.birthday.Valid {
		b := p.birthday.Time.Format("2006-01-02")
		node.Birthday = &b
	}
	if p.bgScale.Valid {
		v := p.bgScale.Float64
		node.BgScale = &v
	}
	if p.bgDx.Valid {
		v := p.bgDx.Float64
		node.BgDx = &v
	}
	if p.bgDy.Valid {
		v := p.bgDy.Float64
		node.BgDy = &v
	}
	if stat.coverPath.Valid {
		node.CoverPath = strPtr(stat.coverPath)
	}
	if stat.coverVideoID.Valid {
		node.CoverVideoID = strPtr(stat.coverVideoID)
	}
	node.Measurements = strPtr(p.measurements)
	node.CareerStart = intPtr(p.careerStart)
	node.CareerEnd = intPtr(p.careerEnd)
	node.Tattoos = strPtr(p.tattoos)
	node.Piercings = strPtr(p.piercings)
	node.Ethnicity = strPtr(p.ethnicity)
	node.HairColor = strPtr(p.hairColor)
	node.EyeColor = strPtr(p.eyeColor)
	node.HeightCm = intPtr(p.heightCm)
	node.WeightKg = intPtr(p.weightKg)
	if p.fakeBoobs.Valid {
		v := p.fakeBoobs.Bool
		node.FakeBoobs = &v
	}
	node.Nationality = strPtr(p.nationality)
	node.Twitter = strPtr(p.twitter)
	node.Instagram = strPtr(p.instagram)

	if !s.avatarVisible(ctx, vis, p.avatarKind, p.avatarRef) {
		node.AvatarURL = nil
		node.AvatarKind = nil
		node.AvatarRef = nil
		node.AvatarPath = nil
		node.AvatarHidden = true
	}
	return node, nil
}

// PersonVideoRow 是人物名下视频分页的一行。
type PersonVideoRow struct {
	ID     string   `json:"id"`
	Title  *string  `json:"title,omitempty"`
	Folder *string  `json:"folder,omitempty"`
	Rel    *string  `json:"rel,omitempty"`
	Size   *int64   `json:"size,omitempty"`
	Dur    *float64 `json:"dur,omitempty"`
	W      *int     `json:"w,omitempty"`
	H      *int     `json:"h,omitempty"`
	Poster *string  `json:"poster,omitempty"`
	Role   *string  `json:"role,omitempty"`
}

// PersonAlbumRow 是人物名下相册分页的一行。
type PersonAlbumRow struct {
	ID    string  `json:"id"`
	Title *string `json:"title,omitempty"`
	Dir   *string `json:"dir,omitempty"`
	Count *int64  `json:"count,omitempty"`
	Cover *string `json:"cover,omitempty"`
	Note  *string `json:"note,omitempty"`
}

// Page 是 {rows,total,page,size} 的统一形状。
type Page[T any] struct {
	Rows  []T   `json:"rows"`
	Total int64 `json:"total"`
	Page  int   `json:"page"`
	Size  int   `json:"size"`
}

func safePage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 200 {
		size = 200
	}
	return page, size
}

// PersonVideos 返回人物名下视频分页（rating 为空 / all / 非法值 = 不筛）。
func (s *Store) PersonVideos(ctx context.Context, id int64, page, size int, rating string) (*Page[PersonVideoRow], error) {
	if _, err := s.personExists(ctx, id); err != nil {
		return nil, err
	}
	page, size = safePage(page, size)
	vis, err := s.loadVisibility(ctx)
	if err != nil {
		return nil, err
	}
	rootCond, rootArgs := vis.videoRootCond("v")
	ratingCond, ratingArgs := "", []any(nil)
	if r := browseRating(rating); r != "" {
		ratingCond = " AND COALESCE(v.content_rating, 'general') = ?"
		ratingArgs = append(ratingArgs, r)
	}
	where := `v.hidden = 0 AND EXISTS (SELECT 1 FROM media_video_actor a WHERE a.video_id = v.id AND a.person_id = ?)` +
		rootCond + ratingCond
	baseArgs := []any{id}
	baseArgs = append(baseArgs, rootArgs...)
	baseArgs = append(baseArgs, ratingArgs...)

	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_video v WHERE `+where, baseArgs...).Scan(&total); err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT v.id, v.title, v.folder, v.rel_path, v.size, v.dur, v.w, v.h, v.poster_path,
		        (SELECT MAX(a2.role) FROM media_video_actor a2
		          WHERE a2.video_id = v.id AND a2.person_id = ?) AS role
		 FROM media_video v WHERE `+where+`
		 ORDER BY v.folder ASC, v.title ASC, v.id ASC LIMIT ?, ?`,
		append([]any{id}, append(baseArgs, (page-1)*size, size)...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := Page[PersonVideoRow]{Rows: []PersonVideoRow{}, Total: total, Page: page, Size: size}
	for rows.Next() {
		var (
			r     PersonVideoRow
			title sql.NullString
			rel   sql.NullString
			size  sql.NullInt64
			dur   sql.NullFloat64
			w, h  sql.NullInt64
			post  sql.NullString
			role  sql.NullString
		)
		if err := rows.Scan(&r.ID, &title, &r.Folder, &rel, &size, &dur, &w, &h, &post, &role); err != nil {
			return nil, err
		}
		r.Title = strPtr(title)
		r.Rel = strPtr(rel)
		r.Size = i64Ptr(size)
		r.Dur = f64Ptr(dur)
		r.W = intPtr(w)
		r.H = intPtr(h)
		r.Poster = strPtr(post)
		if role.Valid {
			r.Role = strPtr(role)
		}
		out.Rows = append(out.Rows, r)
	}
	return &out, rows.Err()
}

// PersonAlbums 返回人物名下相册分页（rating 口径同上）。
func (s *Store) PersonAlbums(ctx context.Context, id int64, page, size int, rating string) (*Page[PersonAlbumRow], error) {
	if _, err := s.personExists(ctx, id); err != nil {
		return nil, err
	}
	page, size = safePage(page, size)
	vis, err := s.loadVisibility(ctx)
	if err != nil {
		return nil, err
	}
	rootCond, rootArgs := vis.albumRootCond("al")
	ratingCond, ratingArgs := "", []any(nil)
	if r := browseRating(rating); r != "" {
		ratingCond = " AND COALESCE(al.content_rating, 'general') = ?"
		ratingArgs = append(ratingArgs, r)
	}
	where := `al.hidden = 0 AND (al.person_id = ? OR EXISTS (
		SELECT 1 FROM media_album_person ap WHERE ap.album_id = al.id AND ap.person_id = ?))` +
		rootCond + ratingCond
	baseArgs := []any{id, id}
	baseArgs = append(baseArgs, rootArgs...)
	baseArgs = append(baseArgs, ratingArgs...)

	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_album al WHERE `+where, baseArgs...).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT al.id, al.title, al.dir, al.photo_count, al.cover_path, al.note
		 FROM media_album al WHERE `+where+`
		 ORDER BY al.sort ASC, al.id ASC LIMIT ?, ?`,
		append(baseArgs, (page-1)*size, size)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := Page[PersonAlbumRow]{Rows: []PersonAlbumRow{}, Total: total, Page: page, Size: size}
	for rows.Next() {
		var (
			r     PersonAlbumRow
			title sql.NullString
			dir   sql.NullString
			count sql.NullInt64
			cover sql.NullString
			note  sql.NullString
		)
		if err := rows.Scan(&r.ID, &title, &dir, &count, &cover, &note); err != nil {
			return nil, err
		}
		r.Title = strPtr(title)
		r.Dir = strPtr(dir)
		r.Count = i64Ptr(count)
		r.Cover = strPtr(cover)
		r.Note = strPtr(note)
		out.Rows = append(out.Rows, r)
	}
	return &out, rows.Err()
}

func (s *Store) personExists(ctx context.Context, id int64) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_person WHERE id = ?`, id).Scan(&n); err != nil {
		return false, err
	}
	if n == 0 {
		return false, ErrNotFound
	}
	return true, nil
}

// browseRating 与 Java 一致：null / 空白 / all / 非法值 = 不筛。
func browseRating(rating string) string {
	clean := strings.ToLower(strings.TrimSpace(rating))
	if clean == "" || clean == "all" {
		return ""
	}
	if _, ok := ratingLabels[clean]; !ok {
		return ""
	}
	return clean
}

// ---- 可见性条件（SQL 片段） ----

func (v *visibility) intPlaceholders(ids []int64) (string, []any) {
	if len(ids) == 0 {
		return "", nil
	}
	parts := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		parts[i] = "?"
		args[i] = id
	}
	return strings.Join(parts, ","), args
}

func (v *visibility) strPlaceholders(values []string) (string, []any) {
	if len(values) == 0 {
		return "", nil
	}
	parts := make([]string, len(values))
	args := make([]any, len(values))
	for i, s := range values {
		parts[i] = "?"
		args[i] = s
	}
	return strings.Join(parts, ","), args
}

func (v *visibility) sortedRoots() []int64 {
	out := make([]int64, 0, len(v.hiddenRoots))
	for id := range v.hiddenRoots {
		out = append(out, id)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func (v *visibility) sortedRatings() []string {
	out := make([]string, 0, len(v.hiddenRatings))
	for r := range v.hiddenRatings {
		out = append(out, r)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// videoRootCond 是「视频行」的可见条件（根 + 分级），与 Java guestRootFilter 一致。
func (v *visibility) videoRootCond(alias string) (string, []any) {
	var b strings.Builder
	var args []any
	if ph, a := v.intPlaceholders(v.sortedRoots()); ph != "" {
		b.WriteString(" AND (" + alias + ".root_id IS NULL OR " + alias + ".root_id NOT IN (" + ph + "))")
		args = append(args, a...)
	}
	if ph, a := v.strPlaceholders(v.sortedRatings()); ph != "" {
		b.WriteString(" AND (" + alias + ".content_rating IS NULL OR " + alias + ".content_rating NOT IN (" + ph + "))")
		args = append(args, a...)
	}
	return b.String(), args
}

// albumRootCond 是「相册行」的可见条件：根由名下图片反推，分级看是否还有一张可见图。
func (v *visibility) albumRootCond(alias string) (string, []any) {
	var b strings.Builder
	var args []any
	if ph, a := v.intPlaceholders(v.sortedRoots()); ph != "" {
		b.WriteString(" AND NOT EXISTS (SELECT 1 FROM media_photo gp WHERE gp.album_id = " + alias +
			".id AND gp.root_id IN (" + ph + "))")
		args = append(args, a...)
	}
	if ph, a := v.strPlaceholders(v.sortedRatings()); ph != "" {
		b.WriteString(" AND EXISTS (SELECT 1 FROM media_photo vp WHERE vp.album_id = " + alias +
			".id AND COALESCE(vp.missing,0) = 0 AND COALESCE(vp.hidden,0) = 0" +
			" AND COALESCE(vp.content_rating, " + alias + ".content_rating) NOT IN (" + ph + "))")
		args = append(args, a...)
	}
	return b.String(), args
}

func (v *visibility) photoRatingCond(alias string) (string, []any) {
	ph, args := v.strPlaceholders(v.sortedRatings())
	if ph == "" {
		return "", nil
	}
	return " AND COALESCE(vp.content_rating, " + alias + ".content_rating) NOT IN (" + ph + ")", args
}

// ---- 游客人物统计 ----

func (s *Store) guestPersonStats(ctx context.Context, vis *visibility) (map[int64]*personStat, error) {
	vc, vcArgs := vis.videoRootCond("v")
	ac, acArgs := vis.albumRootCond("al")
	rc, rcArgs := vis.photoRatingCond("al")

	q := `SELECT p.id AS personId,
	  (SELECT COUNT(DISTINCT a.video_id)
	     FROM media_video_actor a JOIN media_video v ON v.id = a.video_id
	    WHERE a.person_id = p.id AND v.hidden = 0 AND v.review_state = 'approved'` + vc + `) AS videoCount,
	  (SELECT COUNT(*)
	     FROM media_album al
	    WHERE al.hidden = 0 AND al.review_state = 'approved'
	      AND (al.person_id = p.id OR EXISTS (SELECT 1 FROM media_album_person ap
	                                           WHERE ap.album_id = al.id AND ap.person_id = p.id))` + ac + `) AS albumCount,
	  (SELECT COUNT(*)
	     FROM media_album al JOIN media_photo vp ON vp.album_id = al.id
	    WHERE al.hidden = 0 AND al.review_state = 'approved'
	      AND COALESCE(vp.missing,0) = 0 AND COALESCE(vp.hidden,0) = 0
	      AND (al.person_id = p.id OR EXISTS (SELECT 1 FROM media_album_person ap
	                                           WHERE ap.album_id = al.id AND ap.person_id = p.id))` + ac + rc + `) AS photoCount,
	  (SELECT al.cover_path
	     FROM media_album al
	    WHERE al.hidden = 0 AND al.review_state = 'approved'
	      AND (al.person_id = p.id OR EXISTS (SELECT 1 FROM media_album_person ap
	                                           WHERE ap.album_id = al.id AND ap.person_id = p.id))` + ac + `
	    ORDER BY al.sort ASC, al.id ASC LIMIT 1) AS coverPath,
	  (SELECT v.id
	     FROM media_video v
	    WHERE v.hidden = 0 AND v.review_state = 'approved'
	      AND EXISTS (SELECT 1 FROM media_video_actor a WHERE a.video_id = v.id AND a.person_id = p.id)` + vc + `
	    ORDER BY v.folder ASC, v.title ASC, v.id ASC LIMIT 1) AS coverVideoId
	FROM media_person p WHERE p.hidden = 0`

	args := []any{}
	args = append(args, vcArgs...)
	args = append(args, acArgs...)
	args = append(args, acArgs...)
	args = append(args, rcArgs...)
	args = append(args, acArgs...)
	args = append(args, vcArgs...)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*personStat{}
	for rows.Next() {
		var (
			pid  int64
			st   personStat
			vcN  sql.NullInt64
			acN  sql.NullInt64
			pcN  sql.NullInt64
			cp   sql.NullString
			cv   sql.NullString
		)
		if err := rows.Scan(&pid, &vcN, &acN, &pcN, &cp, &cv); err != nil {
			return nil, err
		}
		st.videoCount = nullInt(vcN)
		st.albumCount = nullInt(acN)
		st.photoCount = nullInt(pcN)
		st.coverPath = cp
		st.coverVideoID = cv
		out[pid] = &st
	}
	return out, rows.Err()
}

// ---- 头像 / 可见性判定 ----

func isPlaceholder(name, note string) bool {
	if strings.Contains(note, "[placeholder]") {
		return true
	}
	return strings.TrimSpace(name) == "未归类"
}

func nullInt(v sql.NullInt64) int64 {
	if !v.Valid {
		return 0
	}
	return v.Int64
}

// avatarVisible 判断头像来源对游客是否可见（与 Java avatarVisible 同口径）。
func (s *Store) avatarVisible(ctx context.Context, vis *visibility, kind, ref sql.NullString) bool {
	if !vis.anyRestriction() {
		return true
	}
	k := strings.ToLower(strings.TrimSpace(nullStringValue(kind)))
	r := strings.TrimSpace(nullStringValue(ref))
	if r == "" {
		return true
	}
	body := r
	if i := strings.IndexByte(body, '#'); i >= 0 {
		body = strings.TrimSpace(body[:i])
	}
	switch k {
	case "photo":
		if body == "" {
			return true
		}
		colon := strings.IndexByte(body, ':')
		if colon <= 0 {
			return true
		}
		hidden, err := s.albumBlocked(ctx, vis, strings.TrimSpace(body[:colon]))
		if err != nil {
			return true
		}
		return !hidden
	case "frame":
		parts := frameBodyOf(body)
		if parts == nil {
			return true
		}
		hidden, err := s.videoBlocked(ctx, vis, parts[0])
		if err != nil {
			return true
		}
		return !hidden
	}
	return true
}

// frameBodyOf 解析 frame:<videoId>:<sec>；格式不成立返回 nil。
func frameBodyOf(body string) []string {
	body = strings.TrimSpace(body)
	if len(body) < 6 || !strings.EqualFold(body[:6], "frame:") {
		return nil
	}
	rest := body[6:]
	parts := strings.Split(rest, ":")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
		return nil
	}
	if _, err := strconv.Atoi(strings.TrimSpace(parts[1])); err != nil {
		return nil
	}
	return []string{strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])}
}

func (s *Store) videoBlocked(ctx context.Context, vis *visibility, videoID string) (bool, error) {
	if strings.TrimSpace(videoID) == "" {
		return false, nil
	}
	var (
		review sql.NullString
		root   sql.NullInt64
		rating sql.NullString
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT review_state, root_id, content_rating FROM media_video WHERE id = ? LIMIT 1`, videoID).
		Scan(&review, &root, &rating)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if review.Valid && !strings.EqualFold(strings.TrimSpace(review.String), "approved") {
		return true, nil
	}
	if vis.rootHidden(root) {
		return true, nil
	}
	return vis.ratingHidden(nullStringValue(rating)), nil
}

func (s *Store) albumBlocked(ctx context.Context, vis *visibility, albumID string) (bool, error) {
	if strings.TrimSpace(albumID) == "" {
		return false, nil
	}
	var review sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT review_state FROM media_album WHERE id = ?`, albumID).Scan(&review)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if review.Valid && !strings.EqualFold(strings.TrimSpace(review.String), "approved") {
		return true, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT root_id FROM media_photo WHERE album_id = ?`, albumID)
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var root sql.NullInt64
		if err := rows.Scan(&root); err != nil {
			rows.Close()
			return false, err
		}
		if vis.rootHidden(root) {
			rows.Close()
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, err
	}
	rows.Close()
	if len(vis.hiddenRatings) == 0 {
		return false, nil
	}
	ph, args := vis.strPlaceholders(vis.sortedRatings())
	var visible int
	err = s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media_photo p JOIN media_album a ON a.id = p.album_id
		 WHERE p.album_id = ? AND COALESCE(p.missing,0) = 0 AND COALESCE(p.hidden,0) = 0
		   AND (p.review_state IS NULL OR p.review_state = 'approved')
		   AND COALESCE(p.content_rating, a.content_rating) NOT IN (`+ph+`)`,
		append([]any{albumID}, args...)...).Scan(&visible)
	if err != nil {
		return false, err
	}
	return visible <= 0, nil
}

// ---- 头像 URL ----

func avatarURL(kind, ref, avatarPath sql.NullString) *string {
	k := strings.ToLower(strings.TrimSpace(nullStringValue(kind)))
	r := strings.TrimSpace(nullStringValue(ref))
	if r != "" {
		switch k {
		case "url":
			return &r
		case "frame":
			body := r
			var crop string
			if i := strings.IndexByte(body, '#'); i >= 0 {
				crop = normalizeCrop(body[i:])
				body = strings.TrimSpace(body[:i])
			}
			if parts := frameBodyOf(body); parts != nil {
				u := "/api/media/frame/" + parts[0] + "?t=" + parts[1] + "&w=480"
				if crop != "" {
					u += "&crop=" + crop
				}
				return &u
			}
		case "photo":
			body := r
			var crop string
			if i := strings.IndexByte(body, '#'); i >= 0 {
				crop = normalizeCrop(body[i:])
				body = strings.TrimSpace(body[:i])
			}
			if colon := strings.IndexByte(body, ':'); colon > 0 && colon < len(body)-1 {
				albumID := strings.TrimSpace(body[:colon])
				seq, err := strconv.Atoi(strings.TrimSpace(body[colon+1:]))
				if err == nil && albumID != "" && seq >= 0 {
					u := fmt.Sprintf("/api/media/thumb/p/%s/%04d", albumID, seq)
					if crop != "" {
						u += "?crop=" + crop
					}
					return &u
				}
			}
		}
	}
	return siteURL(avatarPath)
}

// normalizeCrop 与 Java MediaAvatarCrop.normalize 同口径：x,y,w,h 四个 0..1，输出 4 位小数。
func normalizeCrop(raw string) string {
	text := strings.TrimSpace(raw)
	text = strings.TrimPrefix(text, "#")
	text = strings.TrimSpace(text)
	if len(text) >= 5 && strings.EqualFold(text[:5], "crop=") {
		text = strings.TrimSpace(text[5:])
	}
	if text == "" {
		return ""
	}
	parts := strings.Split(text, ",")
	if len(parts) != 4 {
		return ""
	}
	var v [4]float64
	for i, part := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || f < 0 || f > 1 {
			return ""
		}
		v[i] = f
	}
	if v[2] < 0.02 || v[3] < 0.02 {
		return ""
	}
	if v[0]+v[2] > 1.0001 || v[1]+v[3] > 1.0001 {
		return ""
	}
	return fmt.Sprintf("%.4f,%.4f,%.4f,%.4f", v[0], v[1], v[2], v[3])
}

func siteURL(raw sql.NullString) *string {
	path := strings.TrimSpace(nullStringValue(raw))
	if path == "" {
		return nil
	}
	lower := strings.ToLower(path)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(path, "//") || strings.HasPrefix(path, "/") {
		return &path
	}
	u := "/" + path
	return &u
}
