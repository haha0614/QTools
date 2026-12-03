package store

// 本文件实现 /api/media/index 的聚合，字段与 Java MediaIndexServiceImpl 逐项对齐。
//
// 口径（全部为「游客视角」，Go 版 phase 2 尚无登录态）：
//   1. 视频：hidden=0、review_state=approved、所属根 guest_visible=1、分级在游客可见集合内；
//   2. 相册：hidden=0、confirmed 为空或 1、review_state=approved；相册自己没有 root_id，
//      由它名下的图片反推（任一张落在收紧的根下 → 整册不输出）；
//   3. 图片：hidden=0、review_state 为空或 approved、生效档 = 图片自身档 ?? 相册档；
//   4. 人物：名下没有任何可见作品时整条不输出。
//
// 注意：/api/media/index 的 ETag 是响应体 MD5 前 12 位，60 秒快照缓存 —— 与 Java 同语义。

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// IndexStats 对应 stats 对象。
type IndexStats struct {
	Videos  int `json:"videos"`
	Albums  int `json:"albums"`
	Photos  int `json:"photos"`
	Posters int `json:"posters"`
	People  int `json:"people"`
}

// RatingNode 对应 ratings[]。
type RatingNode struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// PersonRef 是视频条目里的人物绑定 {id,name[,role]}。
type PersonRef struct {
	ID   int64   `json:"id"`
	Name string  `json:"name"`
	Role *string `json:"role,omitempty"`
}

// StudioRef 是视频条目里的工作室 {id,name}。
type StudioRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// VideoNode 对应 videos[]。
type VideoNode struct {
	ID            string      `json:"id"`
	Title         *string     `json:"title"`
	Folder        *string     `json:"folder"`
	Rel           *string     `json:"rel"`
	WorkID        string      `json:"workId,omitempty"`
	SegSeq        *int        `json:"segSeq,omitempty"`
	SegCount      *int        `json:"segCount,omitempty"`
	Size          *int64      `json:"size"`
	Dur           *float64    `json:"dur"`
	W             *int        `json:"w"`
	H             *int        `json:"h"`
	VCodec        *string     `json:"vcodec"`
	FPS           *float64    `json:"fps,omitempty"`
	BrowserOK     bool        `json:"browserOk"`
	Tags          []string    `json:"tags"`
	Actors        []string    `json:"actors"`
	DictTags      []string    `json:"dictTags,omitempty"`
	Rating        *int        `json:"rating,omitempty"`
	ContentRating string      `json:"contentRating"`
	Persons       []PersonRef `json:"persons,omitempty"`
	Studios       []StudioRef `json:"studios,omitempty"`
	Synopsis      string      `json:"synopsis,omitempty"`
	Poster        *string     `json:"poster"`
	Doc           *string     `json:"doc"`
	Sub           *string     `json:"sub"`
	HasSprite     bool        `json:"hasSprite"`
	HasPreview    bool        `json:"hasPreview"`
}

// PhotoNode 对应 albums[].photos[] 与相册详情里的 photos[]。
type PhotoNode struct {
	Rel           *string `json:"rel"`
	I             *int    `json:"i"`
	Big           bool    `json:"big"`
	ContentRating string  `json:"contentRating,omitempty"`
	Hash          string  `json:"hash,omitempty"`
}

// AlbumNode 对应 albums[] 与 /api/media/album/{id}。
type AlbumNode struct {
	ID            string      `json:"id"`
	Title         *string     `json:"title"`
	Folder        *string     `json:"folder"`
	Dir           *string     `json:"dir"`
	Person        *string     `json:"person"`
	Count         int         `json:"count"`
	Bytes         *int64      `json:"bytes"`
	Cover         *string     `json:"cover"`
	Note          *string     `json:"note"`
	ContentRating string      `json:"contentRating"`
	Persons       []string    `json:"persons,omitempty"`
	Photos        []PhotoNode `json:"photos"`
}

// RatingBucket 是人物节点 byRating 里的一档；nil 表示该键不输出（Java 只输出有内容的键）。
type RatingBucket struct {
	Albums *int `json:"albums,omitempty"`
	Photos *int `json:"photos,omitempty"`
	Videos *int `json:"videos,omitempty"`
}

// PersonNode 对应 people[]（索引里的人物聚合，不是 /api/media/persons 的清单节点）。
type PersonNode struct {
	Name     string                  `json:"name"`
	Count    int                     `json:"count"`
	Videos   int                     `json:"videos"`
	ByRating map[string]RatingBucket `json:"byRating"`
	Photos   int64                   `json:"photos"`
	Albums   []string                `json:"albums"`
	Cover    *string                 `json:"cover"`
	Mtime    *int64                  `json:"mtime,omitempty"`
}

// Index 是 /api/media/index 的完整响应体。
type Index struct {
	Built      string       `json:"built"`
	Root       string       `json:"root"`
	Stats      IndexStats   `json:"stats"`
	Ratings    []RatingNode `json:"ratings"`
	FacetOrder []string     `json:"facetOrder"`
	Videos     []VideoNode  `json:"videos"`
	Albums     []AlbumNode  `json:"albums"`
	People     []PersonNode `json:"people"`
}

var baseFacetOrder = []string{"分类", "类型", "题材", "行为", "角色", "场景", "穿着", "审查", "质量", "部位", "动作", "演员"}

var ratingOrder = []string{"general", "guidance", "restricted"}

var ratingLabels = map[string]string{
	"general":    "大众级",
	"guidance":   "家长指导级",
	"restricted": "限制级",
}

// normalizeRating 与 Java MediaRating.normalize 同方向：null / 空白 / 非法值一律 general。
func normalizeRating(v string) string {
	clean := strings.ToLower(strings.TrimSpace(v))
	if _, ok := ratingLabels[clean]; ok {
		return clean
	}
	return "general"
}

func ratingLabel(v string) string {
	return ratingLabels[normalizeRating(v)]
}

func isApproved(state sql.NullString) bool {
	return state.Valid && strings.EqualFold(strings.TrimSpace(state.String), "approved")
}

func strPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func strPtrValue(v string) *string {
	return &v
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int64)
	return &n
}

func i64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

func f64Ptr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	n := v.Float64
	return &n
}

// ---- 缓存 ----

type cachedIndex struct {
	body    []byte
	etag    string
	builtAt time.Time
}

// IndexSnapshot 是一次索引构建的结果（已序列化）。
type IndexSnapshot struct {
	Body []byte
	ETag string
}

// indexCache 是 /api/media/index 的快照缓存。每个 Store 各一份（正主与影子副本的 built 时间不同），
// 创建时登记到 indexCaches，InvalidateIndex 一次清掉所有副本的。
type indexCache struct {
	sync.Mutex
	entries map[bool]cachedIndex
}

var (
	indexCachesMu sync.Mutex
	indexCaches   []*indexCache
)

func newIndexCache() *indexCache {
	c := &indexCache{entries: map[bool]cachedIndex{}}
	indexCachesMu.Lock()
	indexCaches = append(indexCaches, c)
	indexCachesMu.Unlock()
	return c
}

const indexTTL = 60 * time.Second

// IndexSnapshot 返回（可能命中缓存的）索引快照。
func (s *Store) IndexSnapshot(ctx context.Context, includeMissing bool) (*IndexSnapshot, error) {
	if s.index == nil {
		// 没有登记缓存的 Store（理论上只有零值 Store）：不缓存，每次现算
		idx, err := s.buildIndex(ctx, includeMissing)
		if err != nil {
			return nil, err
		}
		body, err := json.Marshal(idx)
		if err != nil {
			return nil, err
		}
		return &IndexSnapshot{Body: body, ETag: etagOf(body)}, nil
	}
	s.index.Lock()
	defer s.index.Unlock()
	if c, ok := s.index.entries[includeMissing]; ok && time.Since(c.builtAt) < indexTTL {
		return &IndexSnapshot{Body: c.body, ETag: c.etag}, nil
	}
	idx, err := s.buildIndex(ctx, includeMissing)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(idx)
	if err != nil {
		return nil, err
	}
	etag := etagOf(body)
	s.index.entries[includeMissing] = cachedIndex{body: body, etag: etag, builtAt: time.Now()}
	return &IndexSnapshot{Body: body, ETag: etag}, nil
}

func etagOf(body []byte) string {
	sum := md5.Sum(body)
	return `"idx-` + hex.EncodeToString(sum[:6]) + `"`
}

// InvalidateIndex 清空全部 Store 的索引快照（写接口落库后调用）。
func InvalidateIndex() {
	indexCachesMu.Lock()
	defer indexCachesMu.Unlock()
	for _, c := range indexCaches {
		c.Lock()
		c.entries = map[bool]cachedIndex{}
		c.Unlock()
	}
}

// ---- 可见性 ----

type visibility struct {
	hiddenRoots   map[int64]bool
	hiddenRatings map[string]bool
}

func (v *visibility) anyRestriction() bool {
	return len(v.hiddenRoots) > 0 || len(v.hiddenRatings) > 0
}

func (v *visibility) rootHidden(rootID sql.NullInt64) bool {
	return rootID.Valid && v.hiddenRoots[rootID.Int64]
}

func (v *visibility) ratingHidden(rating string) bool {
	return len(v.hiddenRatings) > 0 && v.hiddenRatings[normalizeRating(rating)]
}

func (s *Store) loadVisibility(ctx context.Context) (*visibility, error) {
	v := &visibility{hiddenRoots: map[int64]bool{}, hiddenRatings: map[string]bool{}}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM media_root WHERE guest_visible = 0`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		v.hiddenRoots[id] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `SELECT rating FROM media_rating_policy WHERE guest_visible = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return nil, err
		}
		v.hiddenRatings[normalizeRating(r)] = true
	}
	return v, rows.Err()
}

// ---- 索引构建 ----

type indexVideoRow struct {
	id            string
	contentHash   sql.NullString
	rootID        sql.NullInt64
	folder        sql.NullString
	relPath       sql.NullString
	title         sql.NullString
	size          sql.NullInt64
	dur           sql.NullFloat64
	w             sql.NullInt64
	h             sql.NullInt64
	vcodec        sql.NullString
	fps           sql.NullFloat64
	browserOK     sql.NullInt64
	posterPath    sql.NullString
	docPath       sql.NullString
	subPath       sql.NullString
	mtime         sql.NullTime
	rating        sql.NullInt64
	contentRating sql.NullString
	reviewState   sql.NullString
}

type indexAlbumRow struct {
	id            string
	personID      sql.NullInt64
	title         sql.NullString
	dir           sql.NullString
	photoCount    sql.NullInt64
	bytes         sql.NullInt64
	coverPath     sql.NullString
	note          sql.NullString
	contentRating sql.NullString
	reviewState   sql.NullString
	mtime         sql.NullTime
}

type workSegment struct {
	seq      sql.NullInt64
	workID   sql.NullString
	segCount sql.NullInt64
}

func (s *Store) buildIndex(ctx context.Context, includeMissing bool) (*Index, error) {
	vis, err := s.loadVisibility(ctx)
	if err != nil {
		return nil, err
	}

	// ---- 视频 ----
	videoSQL := `SELECT id, content_hash, root_id, folder, rel_path, title, size, dur, w, h, vcodec, fps,
	       browser_ok, poster_path, doc_path, sub_path, mtime, rating, content_rating, review_state
	FROM media_video WHERE hidden = 0`
	if !includeMissing {
		videoSQL += ` AND missing = 0`
	}
	videoSQL += ` ORDER BY folder ASC, title ASC, id ASC`

	rows, err := s.db.QueryContext(ctx, videoSQL)
	if err != nil {
		return nil, err
	}
	var videoRows []indexVideoRow
	for rows.Next() {
		var r indexVideoRow
		if err := rows.Scan(&r.id, &r.contentHash, &r.rootID, &r.folder, &r.relPath, &r.title,
			&r.size, &r.dur, &r.w, &r.h, &r.vcodec, &r.fps, &r.browserOK, &r.posterPath,
			&r.docPath, &r.subPath, &r.mtime, &r.rating, &r.contentRating, &r.reviewState); err != nil {
			rows.Close()
			return nil, err
		}
		videoRows = append(videoRows, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	videos := make([]indexVideoRow, 0, len(videoRows))
	for _, r := range videoRows {
		if !isApproved(r.reviewState) {
			continue
		}
		if vis.rootHidden(r.rootID) || vis.ratingHidden(nullStringValue(r.contentRating)) {
			continue
		}
		videos = append(videos, r)
	}

	// 作品标注（media_work 表缺失时整段跳过）
	workOf := map[string]workSegment{}
	if wrows, err := s.db.QueryContext(ctx,
		`SELECT s.video_id, s.seq, w.id, w.seg_count
		 FROM media_work_segment s JOIN media_work w ON w.id = s.work_id`); err == nil {
		for wrows.Next() {
			var vid string
			var seg workSegment
			if err := wrows.Scan(&vid, &seg.seq, &seg.workID, &seg.segCount); err != nil {
				break
			}
			workOf[vid] = seg
		}
		wrows.Close()
	}

	// 标签 / 演员 / 人物绑定 / 工作室：整表一次取（与 Java 同口径）
	tagsByVideo := map[string][][2]string{}
	var facets []string
	facetSeen := map[string]bool{}
	if trows, err := s.db.QueryContext(ctx,
		`SELECT t.video_id, t.facet, t.name FROM media_video_tag t
		 JOIN media_video v ON v.id = t.video_id AND v.hidden = 0
		 ORDER BY t.video_id ASC, t.facet ASC, t.name ASC`); err != nil {
		return nil, err
	} else {
		for trows.Next() {
			var vid, facet, name string
			if err := trows.Scan(&vid, &facet, &name); err != nil {
				trows.Close()
				return nil, err
			}
			tagsByVideo[vid] = append(tagsByVideo[vid], [2]string{facet, name})
			if !facetSeen[facet] {
				facetSeen[facet] = true
				facets = append(facets, facet)
			}
		}
		trows.Close()
	}

	actorsByVideo := map[string][]string{}
	if arows, err := s.db.QueryContext(ctx,
		`SELECT a.video_id, a.name FROM media_video_actor a
		 JOIN media_video v ON v.id = a.video_id AND v.hidden = 0
		 ORDER BY a.video_id ASC, a.name ASC`); err != nil {
		return nil, err
	} else {
		for arows.Next() {
			var vid, name string
			if err := arows.Scan(&vid, &name); err != nil {
				arows.Close()
				return nil, err
			}
			actorsByVideo[vid] = append(actorsByVideo[vid], name)
		}
		arows.Close()
	}

	personsByVideo := map[string][]PersonRef{}
	if prows, err := s.db.QueryContext(ctx,
		`SELECT a.video_id, a.person_id, p.name, a.role
		 FROM media_video_actor a JOIN media_person p ON p.id = a.person_id
		 ORDER BY a.video_id ASC, a.role IS NULL, a.role ASC, p.name ASC`); err != nil {
		return nil, err
	} else {
		for prows.Next() {
			var (
				vid  string
				pid  int64
				name string
				role sql.NullString
			)
			if err := prows.Scan(&vid, &pid, &name, &role); err != nil {
				prows.Close()
				return nil, err
			}
			ref := PersonRef{ID: pid, Name: name}
			if role.Valid {
				r := role.String
				ref.Role = &r
			}
			personsByVideo[vid] = append(personsByVideo[vid], ref)
		}
		prows.Close()
	}

	studiosByVideo := map[string][]StudioRef{}
	if srows, err := s.db.QueryContext(ctx,
		`SELECT vs.video_id, s.id, s.name FROM media_video_studio vs
		 JOIN media_studio s ON s.id = vs.studio_id
		 WHERE s.hidden = 0 ORDER BY vs.video_id ASC, s.name ASC`); err != nil {
		return nil, err
	} else {
		for srows.Next() {
			var vid, name string
			var sid int64
			if err := srows.Scan(&vid, &sid, &name); err != nil {
				srows.Close()
				return nil, err
			}
			studiosByVideo[vid] = append(studiosByVideo[vid], StudioRef{ID: sid, Name: name})
		}
		srows.Close()
	}

	personNamesByAlbum := map[string][]string{}
	if arows, err := s.db.QueryContext(ctx,
		`SELECT ap.album_id AS albumId, ap.person_id AS personId, p.name AS name
		 FROM media_album_person ap JOIN media_person p ON p.id = ap.person_id
		 UNION
		 SELECT al.id AS albumId, al.person_id AS personId, p.name AS name
		 FROM media_album al JOIN media_person p ON p.id = al.person_id
		 WHERE al.person_id IS NOT NULL
		 ORDER BY albumId ASC, name ASC`); err != nil {
		return nil, err
	} else {
		for arows.Next() {
			var albumID string
			var pid sql.NullInt64
			var name sql.NullString
			if err := arows.Scan(&albumID, &pid, &name); err != nil {
				arows.Close()
				return nil, err
			}
			if !name.Valid {
				continue
			}
			names := personNamesByAlbum[albumID]
			found := false
			for _, n := range names {
				if n == name.String {
					found = true
					break
				}
			}
			if !found {
				personNamesByAlbum[albumID] = append(names, name.String)
			}
		}
		arows.Close()
	}

	spriteKeys := s.derivedKeys("s")
	previewKeys := s.derivedKeys("pv2")

	videoMtimeByPerson := map[string]time.Time{}
	albumMtimeByPerson := map[int64]time.Time{}
	visibleVideosByPerson := map[string]int{}
	videoRatingsByPerson := map[string]map[string]int{}

	videoNodes := make([]VideoNode, 0, len(videos))
	posterCount := 0
	for _, r := range videos {
		if r.posterPath.Valid && strings.TrimSpace(r.posterPath.String) != "" {
			posterCount++
		}
		node := toVideoNode(r, tagsByVideo[r.id], actorsByVideo[r.id], personsByVideo[r.id],
			studiosByVideo[r.id], spriteKeys, previewKeys)
		if work, ok := workOf[r.id]; ok && work.workID.Valid {
			node.WorkID = work.workID.String
			node.SegSeq = intPtr(work.seq)
			node.SegCount = intPtr(work.segCount)
		}
		videoNodes = append(videoNodes, node)

		for _, bound := range personsByVideo[r.id] {
			if r.mtime.Valid {
				if prev, ok := videoMtimeByPerson[bound.Name]; !ok || r.mtime.Time.After(prev) {
					videoMtimeByPerson[bound.Name] = r.mtime.Time
				}
			}
			visibleVideosByPerson[bound.Name]++
			bucket := videoRatingsByPerson[bound.Name]
			if bucket == nil {
				bucket = map[string]int{}
				videoRatingsByPerson[bound.Name] = bucket
			}
			bucket[normalizeRating(nullStringValue(r.contentRating))]++
		}
	}

	// ---- 相册 / 图片 ----
	arows, err := s.db.QueryContext(ctx,
		`SELECT id, person_id, title, dir, photo_count, bytes, cover_path, note, content_rating, review_state, mtime
		 FROM media_album WHERE hidden = 0 AND (confirmed IS NULL OR confirmed = 1)
		 ORDER BY sort ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	var albums []indexAlbumRow
	for arows.Next() {
		var r indexAlbumRow
		if err := arows.Scan(&r.id, &r.personID, &r.title, &r.dir, &r.photoCount, &r.bytes,
			&r.coverPath, &r.note, &r.contentRating, &r.reviewState, &r.mtime); err != nil {
			arows.Close()
			return nil, err
		}
		albums = append(albums, r)
	}
	if err := arows.Err(); err != nil {
		arows.Close()
		return nil, err
	}
	arows.Close()

	approvedAlbums := make([]indexAlbumRow, 0, len(albums))
	albumRatingByID := map[string]string{}
	approvedIDs := map[string]bool{}
	for _, a := range albums {
		if !isApproved(a.reviewState) {
			continue
		}
		approvedAlbums = append(approvedAlbums, a)
		albumRatingByID[a.id] = nullStringValue(a.contentRating)
		approvedIDs[a.id] = true
	}

	photosByAlbum, hiddenAlbums, photoCount, err := s.loadPhotosForIndex(ctx, includeMissing, vis, albumRatingByID, approvedIDs)
	if err != nil {
		return nil, err
	}

	personRows, err := s.personRows(ctx)
	if err != nil {
		return nil, err
	}
	personNames := map[int64]string{}
	for _, p := range personRows {
		personNames[p.id] = p.name
	}

	albumNodes := make([]AlbumNode, 0, len(approvedAlbums))
	albumCoverByID := map[string]*string{}
	albumsByPerson := map[int64][]indexAlbumRow{}
	for _, a := range approvedAlbums {
		if hiddenAlbums[a.id] {
			continue
		}
		visiblePhotos := photosByAlbum[a.id]
		totalPhotos := 0
		if a.photoCount.Valid {
			totalPhotos = int(a.photoCount.Int64)
		}
		if vis.anyRestriction() && totalPhotos > 0 && len(visiblePhotos) == 0 {
			continue
		}
		node := toAlbumNode(a, personNames, visiblePhotos, personNamesByAlbum[a.id], s)
		albumNodes = append(albumNodes, node)
		albumCoverByID[a.id] = node.Cover
		if a.personID.Valid {
			pid := a.personID.Int64
			albumsByPerson[pid] = append(albumsByPerson[pid], a)
			if a.mtime.Valid {
				if prev, ok := albumMtimeByPerson[pid]; !ok || a.mtime.Time.After(prev) {
					albumMtimeByPerson[pid] = a.mtime.Time
				}
			}
		}
	}

	// ---- 人物 ----
	people := make([]PersonNode, 0, len(personRows))
	personCount := 0
	anyRestriction := vis.anyRestriction()
	for _, p := range personRows {
		own := albumsByPerson[p.id]
		albumIDs := make([]string, 0, len(own))
		var photos int64
		albumBuckets := map[string]map[string]int{}
		for _, a := range own {
			albumIDs = append(albumIDs, a.id)
			visible := len(photosByAlbum[a.id])
			photos += int64(visible)
			rating := normalizeRating(nullStringValue(a.contentRating))
			bucket := albumBuckets[rating]
			if bucket == nil {
				bucket = map[string]int{}
				albumBuckets[rating] = bucket
			}
			bucket["albums"]++
			bucket["photos"] += visible
		}
		ownVideos := visibleVideosByPerson[p.name]
		if anyRestriction && len(albumIDs) == 0 && ownVideos == 0 {
			continue
		}
		node := PersonNode{
			Name:     p.name,
			Count:    len(own),
			Videos:   ownVideos,
			ByRating: personRatingBuckets(albumBuckets, videoRatingsByPerson[p.name]),
			Photos:   photos,
			Albums:   albumIDs,
		}
		if len(own) > 0 {
			if cover, ok := albumCoverByID[own[0].id]; ok {
				node.Cover = cover
			} else {
				node.Cover = strPtr(own[0].coverPath)
			}
		}
		latest := laterTime(albumMtimeByPerson[p.id], videoMtimeByPerson[p.name])
		if !latest.IsZero() {
			ms := latest.UnixMilli()
			node.Mtime = &ms
		}
		people = append(people, node)
		personCount++
	}

	// ---- ratings / facetOrder / stats ----
	ratingCounts := map[string]int{}
	for _, v := range videoNodes {
		ratingCounts[v.ContentRating]++
	}
	for _, a := range albumNodes {
		ratingCounts[a.ContentRating]++
	}
	ratings := make([]RatingNode, 0, len(ratingOrder))
	for _, value := range ratingOrder {
		if vis.hiddenRatings[value] || ratingCounts[value] <= 0 {
			continue
		}
		ratings = append(ratings, RatingNode{Value: value, Label: ratingLabel(value), Count: ratingCounts[value]})
	}

	facetOrder := make([]string, 0, len(baseFacetOrder)+len(facets))
	facetOrder = append(facetOrder, baseFacetOrder...)
	for _, f := range facets {
		dup := false
		for _, existing := range facetOrder {
			if existing == f {
				dup = true
				break
			}
		}
		if !dup {
			facetOrder = append(facetOrder, f)
		}
	}

	built := ""
	if max, err := s.maxMtime(ctx); err == nil && !max.IsZero() {
		built = max.Format("2006年1月2日 15:04:05")
	}

	return &Index{
		Built: built,
		Root:  s.displayRoot(),
		Stats: IndexStats{
			Videos:  len(videoNodes),
			Albums:  len(albumNodes),
			Photos:  photoCount,
			Posters: posterCount,
			People:  personCount,
		},
		Ratings:    ratings,
		FacetOrder: facetOrder,
		Videos:     videoNodes,
		Albums:     albumNodes,
		People:     people,
	}, nil
}

// loadPhotosForIndex 读取可见图片并分组；返回（相册 → 图片、整册被根收紧的相册、可见图片总数）。
func (s *Store) loadPhotosForIndex(ctx context.Context, includeMissing bool, vis *visibility,
	albumRating map[string]string, approved map[string]bool) (map[string][]PhotoNode, map[string]bool, int, error) {
	query := `SELECT p.album_id, p.seq, p.rel_path, p.is_big, p.content_hash, p.content_rating, p.root_id
	FROM media_photo p JOIN media_album a ON a.id = p.album_id AND a.hidden = 0
	WHERE p.hidden = 0 AND (p.review_state IS NULL OR p.review_state = 'approved')`
	if !includeMissing {
		query += ` AND p.missing = 0`
	}
	// 同一相册里 seq 会重复（本库 43 组）：并列时 MySQL 与 SQLite 各按各的存储顺序吐，同一份数据两边输出不同，
	// 而且 MySQL 自己也不保证稳定。统一按主键 id 定序；rel_path 在 SQLite 里带自定义排序规则，排序代价更高。
	query += ` ORDER BY p.album_id ASC, p.seq ASC, p.id ASC`
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()
	photos := map[string][]PhotoNode{}
	hidden := map[string]bool{}
	total := 0
	for rows.Next() {
		var (
			albumID string
			seq     sql.NullInt64
			rel     sql.NullString
			big     sql.NullInt64
			hash    sql.NullString
			own     sql.NullString
			rootID  sql.NullInt64
		)
		if err := rows.Scan(&albumID, &seq, &rel, &big, &hash, &own, &rootID); err != nil {
			return nil, nil, 0, err
		}
		if !approved[albumID] {
			continue
		}
		if vis.rootHidden(rootID) {
			hidden[albumID] = true
			continue
		}
		effective := own.String
		if strings.TrimSpace(effective) == "" {
			effective = albumRating[albumID]
		}
		if vis.ratingHidden(effective) {
			continue
		}
		photos[albumID] = append(photos[albumID], toPhotoNode(seq, rel, big, own, hash))
		total++
	}
	return photos, hidden, total, rows.Err()
}

func toVideoNode(r indexVideoRow, tags [][2]string, actors []string, persons []PersonRef,
	studios []StudioRef, spriteKeys, previewKeys map[string]bool) VideoNode {
	node := VideoNode{
		ID:            r.id,
		Title:         strPtr(r.title),
		Folder:        strPtr(r.folder),
		Rel:           strPtr(r.relPath),
		Size:          i64Ptr(r.size),
		Dur:           f64Ptr(r.dur),
		W:             intPtr(r.w),
		H:             intPtr(r.h),
		VCodec:        strPtr(r.vcodec),
		FPS:           f64Ptr(r.fps),
		BrowserOK:     r.browserOK.Valid && r.browserOK.Int64 != 0,
		ContentRating: normalizeRating(nullStringValue(r.contentRating)),
		Poster:        strPtr(r.posterPath),
		Doc:           strPtr(r.docPath),
		Sub:           strPtr(r.subPath),
	}
	node.Tags = []string{}
	if tags != nil {
		dict := make([]string, 0)
		for _, pair := range tags {
			node.Tags = append(node.Tags, pair[1])
			if pair[0] == "标签" {
				dict = append(dict, pair[1])
			}
		}
		if len(dict) > 0 {
			node.DictTags = dict
		}
	}
	node.Actors = actors
	if node.Actors == nil {
		node.Actors = []string{}
	}
	if len(persons) > 0 {
		node.Persons = persons
	}
	if len(studios) > 0 {
		node.Studios = studios
	}
	if r.rating.Valid {
		v := int(r.rating.Int64)
		node.Rating = &v
	}
	hash := ""
	if r.contentHash.Valid {
		hash = strings.TrimSpace(r.contentHash.String)
	}
	node.HasSprite = hasDerivedKey(spriteKeys, hash, r.id)
	node.HasPreview = hasDerivedKey(previewKeys, hash, r.id)
	return node
}

func toPhotoNode(seq sql.NullInt64, rel sql.NullString, big sql.NullInt64, own, hash sql.NullString) PhotoNode {
	node := PhotoNode{
		Rel: strPtr(rel),
		I:   intPtr(seq),
		Big: big.Valid && big.Int64 != 0,
	}
	if own.Valid && strings.TrimSpace(own.String) != "" {
		node.ContentRating = own.String
	}
	if hash.Valid && strings.TrimSpace(hash.String) != "" {
		node.Hash = strings.TrimSpace(hash.String)
	}
	return node
}

func toAlbumNode(a indexAlbumRow, personNames map[int64]string, photos []PhotoNode, persons []string, s *Store) AlbumNode {
	node := AlbumNode{
		ID:            a.id,
		Title:         strPtr(a.title),
		Dir:           strPtr(a.dir),
		Count:         len(photos),
		Bytes:         i64Ptr(a.bytes),
		Cover:         s.coverOf(a, photos),
		Note:          strPtr(a.note),
		ContentRating: normalizeRating(nullStringValue(a.contentRating)),
		Photos:        photos,
	}
	if folder := parentOf(nullStringValue(a.dir)); folder != "" {
		node.Folder = &folder
	}
	if a.personID.Valid {
		if name, ok := personNames[a.personID.Int64]; ok {
			node.Person = &name
		}
	}
	if len(persons) > 0 {
		node.Persons = persons
	}
	if node.Photos == nil {
		node.Photos = []PhotoNode{}
	}
	return node
}

// coverOf 与 Java 一致：本次可见第一张图的内容寻址缩略图，拿不到哈希才回退 cover_path。
func (s *Store) coverOf(a indexAlbumRow, photos []PhotoNode) *string {
	if len(photos) > 0 && photos[0].Hash != "" {
		h := photos[0].Hash
		if s.hasPhotoArtifactBig(h) {
			return strPtrValue("thumbs/p8/" + h + ".jpg")
		}
		return strPtrValue("thumbs/p/" + h + ".jpg")
	}
	return strPtr(a.coverPath)
}

func personRatingBuckets(albumBuckets map[string]map[string]int, videoCounts map[string]int) map[string]RatingBucket {
	merged := map[string]*RatingBucket{}
	get := func(value string) *RatingBucket {
		b := merged[value]
		if b == nil {
			b = &RatingBucket{}
			merged[value] = b
		}
		return b
	}
	for value, source := range albumBuckets {
		b := get(normalizeRating(value))
		if n, ok := source["albums"]; ok {
			v := n
			if b.Albums != nil {
				v += *b.Albums
			}
			b.Albums = &v
		}
		if n, ok := source["photos"]; ok {
			v := n
			if b.Photos != nil {
				v += *b.Photos
			}
			b.Photos = &v
		}
	}
	for value, n := range videoCounts {
		if n <= 0 {
			continue
		}
		b := get(normalizeRating(value))
		v := n
		if b.Videos != nil {
			v += *b.Videos
		}
		b.Videos = &v
	}
	out := map[string]RatingBucket{}
	for _, value := range ratingOrder {
		b := merged[value]
		if b == nil {
			continue
		}
		albums, videos := 0, 0
		if b.Albums != nil {
			albums = *b.Albums
		}
		if b.Videos != nil {
			videos = *b.Videos
		}
		if albums+videos <= 0 {
			continue
		}
		out[value] = *b
	}
	return out
}

func laterTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	if b.IsZero() {
		return a
	}
	if b.After(a) {
		return b
	}
	return a
}

func hasDerivedKey(keys map[string]bool, hash, id string) bool {
	if hash != "" && keys[hash] {
		return true
	}
	return id != "" && keys[id]
}

// derivedKeys 扫描 thumbs/<sub> 下的文件名（去掉扩展名），一次目录扫描代替逐条 stat。
func (s *Store) derivedKeys(sub string) map[string]bool {
	out := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(s.thumbsRoot(), sub))
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if dot := strings.LastIndexByte(name, '.'); dot > 0 {
			name = name[:dot]
		}
		out[name] = true
	}
	return out
}

func (s *Store) maxMtime(ctx context.Context) (time.Time, error) {
	var videoMax, albumMax sql.NullTime
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(mtime) FROM media_video WHERE hidden = 0`).Scan(&videoMax); err != nil {
		return time.Time{}, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(mtime) FROM media_album WHERE hidden = 0`).Scan(&albumMax); err != nil {
		return time.Time{}, err
	}
	if !videoMax.Valid {
		return albumMax.Time, nil
	}
	if !albumMax.Valid {
		return videoMax.Time, nil
	}
	if albumMax.Time.After(videoMax.Time) {
		return albumMax.Time, nil
	}
	return videoMax.Time, nil
}

func (s *Store) displayRoot() string {
	if s.rootPath == "" {
		return ""
	}
	abs, err := filepath.Abs(s.rootPath)
	if err != nil {
		return s.rootPath
	}
	return filepath.Clean(abs)
}

// parentOf：dir 的首段即分类（写真/xxx -> 写真）。
func parentOf(dir string) string {
	if dir == "" {
		return ""
	}
	cut := strings.IndexAny(dir, `/\`)
	if cut < 0 {
		return dir
	}
	return dir[:cut]
}

func nullStringValue(v sql.NullString) string {
	if !v.Valid {
		return ""
	}
	return v.String
}
