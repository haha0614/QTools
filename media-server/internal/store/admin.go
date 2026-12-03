package store

// 管理端只读列表：库根 / 分级策略 / 工作室 / 人物 / 视频 / 审核 / 标签。
// 只读，不改任何数据；权限由 httpapi.requireOwner 统一把关。

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
)

// AdminRoots 返回库根清单（含文件系统状态与三类计数）。
func (s *Store) AdminRoots(ctx context.Context) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, path, kind, guest_visible, note FROM media_root ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	type rootRow struct {
		id           int64
		name         string
		path         string
		kind         string
		guestVisible sql.NullBool
		note         sql.NullString
	}
	var list []rootRow
	for rows.Next() {
		var r rootRow
		var guest sql.NullInt64
		if err := rows.Scan(&r.id, &r.name, &r.path, &r.kind, &guest, &r.note); err != nil {
			rows.Close()
			return nil, err
		}
		r.guestVisible = sql.NullBool{Bool: guest.Valid && guest.Int64 != 0, Valid: guest.Valid}
		list = append(list, r)
	}
	rows.Close()

	counts := func(query string) (map[int64]int64, int64) {
		out := map[int64]int64{}
		var nullCount int64
		rs, err := s.db.QueryContext(ctx, query)
		if err != nil {
			return out, 0
		}
		defer rs.Close()
		for rs.Next() {
			var id sql.NullInt64
			var n int64
			if err := rs.Scan(&id, &n); err != nil {
				break
			}
			if id.Valid {
				out[id.Int64] = n
			} else {
				nullCount = n
			}
		}
		return out, nullCount
	}
	videoCounts, nullVideos := counts(`SELECT root_id, COUNT(*) FROM media_video GROUP BY root_id`)
	photoCounts, nullPhotos := counts(`SELECT root_id, COUNT(*) FROM media_photo GROUP BY root_id`)
	albumCounts, nullAlbums := counts(`SELECT root_id, COUNT(DISTINCT album_id) FROM media_photo GROUP BY root_id`)

	var defaultID sql.NullInt64
	_ = s.db.QueryRowContext(ctx, `SELECT id FROM media_root WHERE kind = 'root' ORDER BY id ASC LIMIT 1`).Scan(&defaultID)

	out := make([]map[string]any, 0, len(list))
	for _, r := range list {
		path := filepath.Clean(r.path)
		_, statErr := os.Stat(path)
		exists := statErr == nil
		readable := false
		if exists {
			f, err := os.Open(path)
			if err == nil {
				readable = true
				f.Close()
			}
		}
		videos := videoCounts[r.id]
		photos := photoCounts[r.id]
		albums := albumCounts[r.id]
		if defaultID.Valid && r.id == defaultID.Int64 && strings.EqualFold(r.kind, "root") {
			videos += nullVideos
			photos += nullPhotos
			albums += nullAlbums
		}
		out = append(out, map[string]any{
			"id":           r.id,
			"name":         r.name,
			"path":         strings.ReplaceAll(r.path, "\\", "/"),
			"kind":         r.kind,
			"guestVisible": r.guestVisible.Valid && r.guestVisible.Bool,
			"note":         strPtr(r.note),
			"exists":       exists,
			"readable":     readable,
			"videoCount":   videos,
			"albumCount":   albums,
			"photoCount":   photos,
			"isDefault":    defaultID.Valid && r.id == defaultID.Int64,
		})
	}
	return out, nil
}

// AdminRatingPolicy 返回 {general,guidance,restricted,items}。
func (s *Store) AdminRatingPolicy(ctx context.Context) (map[string]any, error) {
	flags := map[string]bool{"general": false, "guidance": false, "restricted": false}
	rows, err := s.db.QueryContext(ctx, `SELECT rating, guest_visible FROM media_rating_policy`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var rating string
		var guest sql.NullInt64
		if err := rows.Scan(&rating, &guest); err != nil {
			rows.Close()
			return nil, err
		}
		flags[normalizeRating(rating)] = guest.Valid && guest.Int64 != 0
	}
	rows.Close()
	items := make([]map[string]any, 0, 3)
	for _, value := range ratingOrder {
		items = append(items, map[string]any{
			"value": value, "label": ratingLabel(value), "guestVisible": flags[value],
		})
	}
	return map[string]any{
		"general":    flags["general"],
		"guidance":   flags["guidance"],
		"restricted": flags["restricted"],
		"items":      items,
	}, nil
}

// AdminStudios 返回工作室清单（含视频引用数）。
func (s *Store) AdminStudios(ctx context.Context) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT st.id, st.name, st.alias, st.note, st.avatar_path, st.use_count, st.sort, st.hidden, st.created_at,
		        (SELECT COUNT(*) FROM media_video_studio vs WHERE vs.studio_id = st.id) AS video_count
		 FROM media_studio st ORDER BY st.sort ASC, st.name ASC, st.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var (
			id, useCount, sort, videoCount sql.NullInt64
			name                           string
			alias, note, avatar            sql.NullString
			hidden                         sql.NullInt64
			created                        sql.NullTime
		)
		if err := rows.Scan(&id, &name, &alias, &note, &avatar, &useCount, &sort, &hidden, &created, &videoCount); err != nil {
			return nil, err
		}
		var createdStr any
		if created.Valid {
			createdStr = created.Time.Format("2006-01-02")
		}
		out = append(out, map[string]any{
			"id":         id.Int64,
			"name":       name,
			"alias":      strPtr(alias),
			"note":       strPtr(note),
			"avatarPath": strPtr(avatar),
			"useCount":   useCount.Int64,
			"videoCount": videoCount.Int64,
			"sort":       sort.Int64,
			"hidden":     hidden.Valid && hidden.Int64 != 0,
			"createdAt":  createdStr,
		})
	}
	return out, rows.Err()
}

// AdminPersons 服务端分页人物清单：{rows,total,page,size}。
func (s *Store) AdminPersons(ctx context.Context, q string, page, size int) (map[string]any, error) {
	return s.adminPersonsQuery(ctx, q, page, size, nil)
}

// AdminPersonByID 返回单个人物（写接口的回包用，形状与列表行一致）。
func (s *Store) AdminPersonByID(ctx context.Context, id int64) (map[string]any, error) {
	res, err := s.adminPersonsQuery(ctx, "", 1, 1, &id)
	if err != nil {
		return nil, err
	}
	rows, _ := res["rows"].([]map[string]any)
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return rows[0], nil
}

func (s *Store) adminPersonsQuery(ctx context.Context, q string, page, size int, id *int64) (map[string]any, error) {
	page, size = safePage(page, size)
	q = strings.TrimSpace(q)
	where := `p.hidden = 0`
	args := []any{}
	if id != nil {
		where += ` AND p.id = ?`
		args = append(args, *id)
	}
	if q != "" {
		where += ` AND (p.name LIKE ? OR p.alias LIKE ?)`
		like := "%" + q + "%"
		args = append(args, like, like)
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_person p WHERE `+where, args...).Scan(&total); err != nil {
		return nil, err
	}
	query := `SELECT p.id, p.name, p.alias, p.note, p.avatar_path, p.avatar_kind, p.avatar_ref,
	       p.bg_scale, p.bg_dx, p.bg_dy, p.gender, p.birthday, p.use_count, p.sort,
	       p.measurements, p.career_start, p.career_end, p.tattoos, p.piercings, p.ethnicity,
	       p.hair_color, p.eye_color, p.height_cm, p.weight_kg, p.fake_boobs, p.nationality,
	       p.twitter, p.instagram,
	       (SELECT COUNT(DISTINCT v.id) FROM media_video_actor a JOIN media_video v ON v.id = a.video_id
	         WHERE a.person_id = p.id AND v.hidden = 0) AS video_count,
	       (SELECT COUNT(*) FROM (
	           SELECT ap.album_id FROM media_album_person ap
	             JOIN media_album al0 ON al0.id = ap.album_id AND al0.hidden = 0
	            WHERE ap.person_id = p.id
	           UNION
	           SELECT al.id FROM media_album al WHERE al.person_id = p.id AND al.hidden = 0) alb) AS album_count,
	       ((SELECT COALESCE(SUM(al.photo_count), 0) FROM media_album al
	           JOIN media_album_person apl ON apl.album_id = al.id AND apl.person_id = p.id
	          WHERE al.hidden = 0)
	        + (SELECT COALESCE(SUM(al2.photo_count), 0) FROM media_album al2
	            WHERE al2.hidden = 0 AND al2.person_id = p.id
	              AND NOT EXISTS (SELECT 1 FROM media_album_person x
	                               WHERE x.album_id = al2.id AND x.person_id = p.id))) AS photo_count,
	       (SELECT al.cover_path FROM (
	           SELECT apl.album_id AS aid FROM media_album_person apl WHERE apl.person_id = p.id
	           UNION
	           SELECT a2.id FROM media_album a2 WHERE a2.person_id = p.id) t
	         JOIN media_album al ON al.id = t.aid
	        WHERE al.hidden = 0 ORDER BY al.sort ASC, al.id ASC LIMIT 1) AS cover_path,
	       (SELECT v.id FROM media_video v
	         WHERE v.hidden = 0
	           AND EXISTS (SELECT 1 FROM media_video_actor a WHERE a.video_id = v.id AND a.person_id = p.id)
	         ORDER BY v.folder ASC, v.title ASC, v.id ASC LIMIT 1) AS cover_video_id
	FROM media_person p WHERE ` + where + `
	ORDER BY p.use_count DESC, p.sort ASC, p.id ASC LIMIT ?, ?`
	args = append(args, (page-1)*size, size)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var (
			id, useCount, sort                             sql.NullInt64
			name                                           string
			alias, note, avatarPath, avatarKind, avatarRef sql.NullString
			bgScale, bgDx, bgDy                            sql.NullFloat64
			gender                                         sql.NullString
			birthday                                       sql.NullTime
			measurements, tattoos, piercings, ethnicity    sql.NullString
			hairColor, eyeColor                            sql.NullString
			careerStart, careerEnd, heightCm, weightKg     sql.NullInt64
			fakeBoobs                                      sql.NullBool
			nationality, twitter, instagram                sql.NullString
			videoCount, albumCount, photoCount             sql.NullInt64
			coverPath, coverVideoID                        sql.NullString
		)
		if err := rows.Scan(&id, &name, &alias, &note, &avatarPath, &avatarKind, &avatarRef,
			&bgScale, &bgDx, &bgDy, &gender, &birthday, &useCount, &sort,
			&measurements, &careerStart, &careerEnd, &tattoos, &piercings, &ethnicity,
			&hairColor, &eyeColor, &heightCm, &weightKg, &fakeBoobs, &nationality,
			&twitter, &instagram, &videoCount, &albumCount, &photoCount, &coverPath, &coverVideoID); err != nil {
			return nil, err
		}
		node := map[string]any{
			"id":            id.Int64,
			"name":          name,
			"alias":         strPtr(alias),
			"note":          strPtr(note),
			"isPlaceholder": isPlaceholder(name, nullStringValue(note)),
			"avatarPath":    strPtr(avatarPath),
			"avatarKind":    strPtr(avatarKind),
			"avatarRef":     strPtr(avatarRef),
			"avatarUrl":     avatarURL(avatarKind, avatarRef, avatarPath),
			"gender":        strPtr(gender),
			"useCount":      useCount.Int64,
			"videoCount":    videoCount.Int64,
			"albumCount":    albumCount.Int64,
			"photoCount":    photoCount.Int64,
		}
		if birthday.Valid {
			node["birthday"] = birthday.Time.Format("2006-01-02")
		} else {
			node["birthday"] = nil
		}
		putFloat(node, "bgScale", bgScale)
		putFloat(node, "bgDx", bgDx)
		putFloat(node, "bgDy", bgDy)
		putOptional(node, "measurements", measurements)
		putOptionalInt(node, "careerStart", careerStart)
		putOptionalInt(node, "careerEnd", careerEnd)
		putOptional(node, "tattoos", tattoos)
		putOptional(node, "piercings", piercings)
		putOptional(node, "ethnicity", ethnicity)
		putOptional(node, "hairColor", hairColor)
		putOptional(node, "eyeColor", eyeColor)
		putOptionalInt(node, "heightCm", heightCm)
		putOptionalInt(node, "weightKg", weightKg)
		if fakeBoobs.Valid {
			node["fakeBoobs"] = fakeBoobs.Bool
		}
		putOptional(node, "nationality", nationality)
		putOptional(node, "twitter", twitter)
		putOptional(node, "instagram", instagram)
		putOptional(node, "coverPath", coverPath)
		putOptional(node, "coverVideoId", coverVideoID)
		out = append(out, node)
	}
	return map[string]any{"rows": out, "total": total, "page": page, "size": size}, rows.Err()
}

func putFloat(node map[string]any, key string, v sql.NullFloat64) {
	if v.Valid {
		node[key] = v.Float64
	}
}

func putOptionalInt(node map[string]any, key string, v sql.NullInt64) {
	if v.Valid {
		node[key] = v.Int64
	}
}

func putOptional(node map[string]any, key string, v sql.NullString) {
	if v.Valid && strings.TrimSpace(v.String) != "" {
		node[key] = v.String
	}
}

// AdminVideos 管理端视频分页：{total,rows,code,msg}。
func (s *Store) AdminVideos(ctx context.Context, keyword, hidden, sort, rating string, noTag bool, page, size int) (map[string]any, error) {
	page, size = safePage(page, size)
	where := `1 = 1`
	args := []any{}
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		where += ` AND (v.title LIKE ? OR v.rel_path LIKE ?)`
		like := "%" + keyword + "%"
		args = append(args, like, like)
	}
	if h := strings.TrimSpace(hidden); h != "" {
		switch strings.ToLower(h) {
		case "1", "true", "yes", "on":
			where += ` AND v.hidden = 1`
		case "0", "false", "no", "off":
			where += ` AND v.hidden = 0`
		}
	}
	if r := strings.TrimSpace(rating); r != "" {
		where += ` AND v.content_rating = ?`
		args = append(args, r)
	}
	if noTag {
		where += ` AND NOT EXISTS (SELECT 1 FROM media_video_tag vt WHERE vt.video_id = v.id)`
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_video v WHERE `+where, args...).Scan(&total); err != nil {
		return nil, err
	}
	order := `v.folder ASC, v.title ASC, v.id ASC`
	switch strings.TrimSpace(sort) {
	case "size-desc":
		order = `v.size DESC, v.id ASC`
	case "dur-desc":
		order = `v.dur DESC, v.id ASC`
	case "mtime-desc":
		order = `v.mtime DESC, v.id ASC`
	case "title":
		order = `v.title ASC, v.id ASC`
	}
	query := `SELECT v.id, v.title, v.folder, v.rel_path, v.size, v.dur, v.w, v.h, v.vcodec,
	       v.browser_ok, v.poster_path, v.hidden, v.content_rating, v.review_state, v.mtime, v.missing,
	       v.last_seen,
	       (SELECT GROUP_CONCAT(a.name ORDER BY a.name SEPARATOR '、') FROM media_video_actor a
	         WHERE a.video_id = v.id) AS person_text,
	       (SELECT GROUP_CONCAT(s.name ORDER BY s.name SEPARATOR '、') FROM media_video_studio vs
	         JOIN media_studio s ON s.id = vs.studio_id WHERE vs.video_id = v.id) AS studio_text
	FROM media_video v WHERE ` + where + ` ORDER BY ` + order + ` LIMIT ?, ?`
	args = append(args, (page-1)*size, size)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rowsOut := []map[string]any{}
	var ids []string
	for rows.Next() {
		var (
			id, title, folder, rel, vcodec, poster     sql.NullString
			contentRating, reviewState                 sql.NullString
			size, w, h, browserOK, hiddenFlag, missing sql.NullInt64
			mtime, lastSeen                            sql.NullTime
			personText, studioText                     sql.NullString
		)
		var durF sql.NullFloat64
		if err := rows.Scan(&id, &title, &folder, &rel, &size, &durF, &w, &h, &vcodec,
			&browserOK, &poster, &hiddenFlag, &contentRating, &reviewState, &mtime, &missing,
			&lastSeen, &personText, &studioText); err != nil {
			return nil, err
		}
		node := map[string]any{
			"id":            id.String,
			"title":         strPtr(title),
			"folder":        strPtr(folder),
			"relPath":       strPtr(rel),
			"size":          i64Ptr(size),
			"dur":           f64Ptr(durF),
			"w":             intPtr(w),
			"h":             intPtr(h),
			"vcodec":        strPtr(vcodec),
			"browserOk":     browserOK.Valid && browserOK.Int64 != 0,
			"poster":        strPtr(poster),
			"hidden":        hiddenFlag.Valid && hiddenFlag.Int64 != 0,
			"contentRating": normalizeRating(nullStringValue(contentRating)),
			"reviewState":   strPtr(reviewState),
			"mtime":         formatDateTime(mtime),
			"missing":       missing.Valid && missing.Int64 != 0,
			"lastSeen":      formatDateTime(lastSeen),
			"personText":    strPtr(personText),
			"studioText":    strPtr(studioText),
			"persons":       []map[string]any{},
			"tags":          []map[string]any{},
		}
		rowsOut = append(rowsOut, node)
		ids = append(ids, id.String)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.fillAdminVideoRefs(ctx, ids, rowsOut); err != nil {
		return nil, err
	}
	return map[string]any{"total": total, "rows": rowsOut, "code": 200, "msg": "查询成功"}, nil
}

func (s *Store) fillAdminVideoRefs(ctx context.Context, ids []string, nodes []map[string]any) error {
	if len(ids) == 0 {
		return nil
	}
	ph := "?" + strings.Repeat(",?", len(ids)-1)
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	byVideo := map[string][]map[string]any{}
	rows, err := s.db.QueryContext(ctx,
		`SELECT a.video_id, a.person_id, p.name, a.role FROM media_video_actor a
		 JOIN media_person p ON p.id = a.person_id
		 WHERE a.video_id IN (`+ph+`) ORDER BY a.video_id ASC, a.role IS NULL, a.role ASC, p.name ASC`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var vid string
		var pid int64
		var name string
		var role sql.NullString
		if err := rows.Scan(&vid, &pid, &name, &role); err != nil {
			rows.Close()
			return err
		}
		node := map[string]any{"id": pid, "name": name}
		if role.Valid {
			node["role"] = role.String
		}
		byVideo[vid] = append(byVideo[vid], node)
	}
	rows.Close()

	tagsByVideo := map[string][]map[string]any{}
	rows, err = s.db.QueryContext(ctx,
		`SELECT vt.video_id, t.id, t.name, t.color FROM media_video_tag vt
		 JOIN media_tag t ON t.id = vt.tag_id
		 WHERE vt.video_id IN (`+ph+`) ORDER BY vt.video_id ASC, t.name ASC`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var vid string
		var tid int64
		var name string
		var color sql.NullString
		if err := rows.Scan(&vid, &tid, &name, &color); err != nil {
			rows.Close()
			return err
		}
		tagsByVideo[vid] = append(tagsByVideo[vid], map[string]any{"id": tid, "name": name, "color": strPtr(color)})
	}
	rows.Close()

	for _, node := range nodes {
		id, _ := node["id"].(string)
		if v := byVideo[id]; v != nil {
			node["persons"] = v
		}
		if v := tagsByVideo[id]; v != nil {
			node["tags"] = v
		}
	}
	return nil
}

// ReviewSummary 返回 {album:{pending,approved,rejected},video:{...}}。
func (s *Store) ReviewSummary(ctx context.Context) (map[string]any, error) {
	count := func(table string) (map[string]int64, error) {
		out := map[string]int64{"pending": 0, "approved": 0, "rejected": 0}
		rows, err := s.db.QueryContext(ctx,
			`SELECT review_state, COUNT(*) FROM `+table+` GROUP BY review_state`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var state sql.NullString
			var n int64
			if err := rows.Scan(&state, &n); err != nil {
				return nil, err
			}
			if state.Valid {
				out[strings.ToLower(state.String)] = n
			}
		}
		return out, rows.Err()
	}
	album, err := count("media_album")
	if err != nil {
		return nil, err
	}
	video, err := count("media_video")
	if err != nil {
		return nil, err
	}
	return map[string]any{"album": album, "video": video}, nil
}

// ReviewList 审核队列：type=album|video，state=pending|approved|rejected|all。
func (s *Store) ReviewList(ctx context.Context, typ, state, keyword string, page, size int) (map[string]any, error) {
	page, size = safePage(page, size)
	if size > 100 {
		size = 100
	}
	typ = strings.ToLower(strings.TrimSpace(typ))
	if typ != "album" && typ != "video" {
		return nil, ErrBadRequest
	}
	state = strings.ToLower(strings.TrimSpace(state))
	stateFilter := state
	if state == "" || state == "all" {
		stateFilter = ""
	}
	if stateFilter != "" && stateFilter != "pending" && stateFilter != "approved" && stateFilter != "rejected" {
		return nil, ErrBadRequest
	}
	where := `1 = 1`
	args := []any{}
	if stateFilter != "" {
		where += ` AND review_state = ?`
		args = append(args, stateFilter)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		if typ == "album" {
			where += ` AND (title LIKE ? OR dir LIKE ?)`
		} else {
			where += ` AND (title LIKE ? OR rel_path LIKE ?)`
		}
		like := "%" + kw + "%"
		args = append(args, like, like)
	}
	var total int64
	table := "media_album"
	if typ == "video" {
		table = "media_video"
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE `+where, args...).Scan(&total); err != nil {
		return nil, err
	}
	var query string
	if typ == "album" {
		query = `SELECT a.id, a.title, a.dir, a.photo_count, a.bytes, a.cover_path, a.content_rating,
		       a.review_state, a.confirmed, a.mtime,
		       (SELECT GROUP_CONCAT(p.name ORDER BY p.id SEPARATOR ' / ') FROM media_album_person ap
		         JOIN media_person p ON p.id = ap.person_id WHERE ap.album_id = a.id) AS persons,
		       (SELECT GROUP_CONCAT(ap.person_id ORDER BY ap.person_id) FROM media_album_person ap
		         WHERE ap.album_id = a.id) AS person_ids,
		       (SELECT GROUP_CONCAT(DISTINCT p2.name) FROM media_person p2 WHERE p2.id = a.person_id) AS primary_person
		FROM media_album a WHERE ` + where + ` ORDER BY a.mtime DESC, a.id ASC LIMIT ?, ?`
	} else {
		query = `SELECT v.id, v.title, v.folder, v.size, v.poster_path, v.rel_path, v.dur, v.w, v.h,
		       v.content_rating, v.review_state, v.mtime,
		       (SELECT GROUP_CONCAT(a.name ORDER BY a.name SEPARATOR ' / ') FROM media_video_actor a
		         WHERE a.video_id = v.id) AS persons,
		       (SELECT GROUP_CONCAT(a.person_id ORDER BY a.person_id) FROM media_video_actor a
		         WHERE a.video_id = v.id) AS person_ids
		FROM media_video v WHERE ` + where + ` ORDER BY v.mtime DESC, v.id ASC LIMIT ?, ?`
	}
	args = append(args, (page-1)*size, size)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		if typ == "album" {
			var (
				id, title, dir, cover, contentRating, reviewState sql.NullString
				photoCount, bytes                                 sql.NullInt64
				confirmed                                         sql.NullInt64
				mtime                                             sql.NullTime
				persons, personIDs, primaryPerson                 sql.NullString
			)
			if err := rows.Scan(&id, &title, &dir, &photoCount, &bytes, &cover, &contentRating,
				&reviewState, &confirmed, &mtime, &persons, &personIDs, &primaryPerson); err != nil {
				return nil, err
			}
			var confirmedVal any
			if confirmed.Valid {
				confirmedVal = confirmed.Int64 == 1
			}
			out = append(out, map[string]any{
				"id":            id.String,
				"title":         strPtr(title),
				"dir":           strPtr(dir),
				"count":         i64Ptr(photoCount),
				"bytes":         i64Ptr(bytes),
				"cover":         strPtr(cover),
				"contentRating": normalizeRating(nullStringValue(contentRating)),
				"reviewState":   strPtr(reviewState),
				"confirmed":     confirmedVal,
				"mtime":         formatISOTime(mtime),
				"persons":       strPtr(persons),
				"personIds":     strPtr(personIDs),
				"primaryPerson": strPtr(primaryPerson),
			})
		} else {
			var (
				id, title, folder, poster, rel, contentRating, reviewState sql.NullString
				bytes, w, h                                                sql.NullInt64
				dur                                                        sql.NullFloat64
				mtime                                                      sql.NullTime
				persons, personIDs                                         sql.NullString
			)
			if err := rows.Scan(&id, &title, &folder, &bytes, &poster, &rel, &dur, &w, &h,
				&contentRating, &reviewState, &mtime, &persons, &personIDs); err != nil {
				return nil, err
			}
			out = append(out, map[string]any{
				"id":            id.String,
				"title":         strPtr(title),
				"dir":           strPtr(folder),
				"bytes":         i64Ptr(bytes),
				"poster":        strPtr(poster),
				"relPath":       strPtr(rel),
				"dur":           f64Ptr(dur),
				"w":             intPtr(w),
				"h":             intPtr(h),
				"contentRating": normalizeRating(nullStringValue(contentRating)),
				"reviewState":   strPtr(reviewState),
				"mtime":         formatISOTime(mtime),
				"persons":       strPtr(persons),
				"personIds":     strPtr(personIDs),
			})
		}
	}
	var stateOut any
	if stateFilter != "" {
		stateOut = stateFilter
	}
	return map[string]any{
		"rows": out, "total": total, "page": page, "size": size, "type": typ, "state": stateOut,
	}, rows.Err()
}

// AdminTags 标签字典：[{id,name,parentId,color,useCount,path}]。
func (s *Store) AdminTags(ctx context.Context) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, parent_id, color, use_count FROM media_tag ORDER BY use_count DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type tagRow struct {
		id       int64
		name     string
		parentID sql.NullInt64
		color    sql.NullString
		useCount sql.NullInt64
	}
	var list []tagRow
	byID := map[int64]tagRow{}
	for rows.Next() {
		var t tagRow
		if err := rows.Scan(&t.id, &t.name, &t.parentID, &t.color, &t.useCount); err != nil {
			return nil, err
		}
		list = append(list, t)
		byID[t.id] = t
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	pathOf := func(t tagRow) string {
		parts := []string{t.name}
		seen := map[int64]bool{t.id: true}
		cur := t
		for cur.parentID.Valid {
			pid := cur.parentID.Int64
			if seen[pid] {
				break
			}
			seen[pid] = true
			parent, ok := byID[pid]
			if !ok {
				break
			}
			parts = append([]string{parent.name}, parts...)
			cur = parent
		}
		return strings.Join(parts, "/")
	}
	out := make([]map[string]any, 0, len(list))
	for _, t := range list {
		var parent any
		if t.parentID.Valid {
			parent = t.parentID.Int64
		}
		out = append(out, map[string]any{
			"id":       t.id,
			"name":     t.name,
			"parentId": parent,
			"color":    strPtr(t.color),
			"useCount": t.useCount.Int64,
			"path":     pathOf(t),
		})
	}
	return out, nil
}

func formatDateTime(v sql.NullTime) any {
	if !v.Valid {
		return nil
	}
	return v.Time.Format("2006-01-02 15:04:05")
}

func formatISOTime(v sql.NullTime) any {
	if !v.Valid {
		return nil
	}
	return v.Time.Format("2006-01-02T15:04:05")
}
