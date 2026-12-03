// Package store 是媒体站的数据访问层。
//
// 第一阶段（当前）复用现有 MySQL（qtools 库），先把接口形状和契约跑通；
// 后续切 SQLite 时只需新增一个实现，httpapi 不变。
package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	_ "github.com/go-sql-driver/mysql"
)

// ErrNotFound 表示记录不存在（或对当前访问者不可见）。
var ErrNotFound = errors.New("not found")

// Ref 是人物 / 工作室的最小引用。
type Ref struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Video 是站端视频详情，键名与 Java 版 /api/media/video/{id} 对齐。
type Video struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Folder        string   `json:"folder"`
	Rel           string   `json:"rel"`
	Size          int64    `json:"size"`
	Dur           float64  `json:"dur"`
	W             int      `json:"w"`
	H             int      `json:"h"`
	VCodec        string   `json:"vcodec"`
	FPS           float64  `json:"fps"`
	BrowserOK     bool     `json:"browserOk"`
	Tags          []string `json:"tags"`
	Actors        []string `json:"actors"`
	ContentRating string   `json:"contentRating"`
	Persons       []Ref    `json:"persons"`
	Studios       []Ref    `json:"studios"`
	Poster        string   `json:"poster"`
	Doc           *string  `json:"doc"`
	Sub           *string  `json:"sub"`
}

// Store 用 MySQL 读媒体索引。
type Store struct {
	db         *sql.DB
	rootPath   string
	thumbsPath string
	trashPath  string
}

// Open 打开连接池并做一次 ping。
func Open(ctx context.Context, dsn, rootPath, thumbsPath, trashPath string) (*Store, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, rootPath: rootPath, thumbsPath: thumbsPath, trashPath: trashPath}, nil
}

// Close 关闭连接池。
func (s *Store) Close() error { return s.db.Close() }

// Video 读一条游客可见的视频。
//
// 可见性三层（与 Java 站端一致）：hidden=0、所属库根 guest_visible=1、分级在游客可见集合内。
func (s *Store) Video(ctx context.Context, id string) (*Video, error) {
	ratings, err := s.guestRatings(ctx)
	if err != nil {
		return nil, err
	}
	if len(ratings) == 0 {
		return nil, ErrNotFound
	}
	ph := "?" + strings.Repeat(",?", len(ratings)-1)
	q := `
SELECT v.id, v.title, v.folder, v.rel_path, v.size, v.dur, v.w, v.h, v.vcodec, v.fps,
       v.browser_ok, v.poster_path, v.doc_path, v.sub_path, v.content_rating
FROM media_video v
LEFT JOIN media_root r ON r.id = v.root_id
WHERE v.id = ? AND v.hidden = 0
  AND (r.id IS NULL OR r.guest_visible = 1)
  AND v.content_rating IN (` + ph + `)`
	args := make([]any, 0, len(ratings)+1)
	args = append(args, id)
	for _, r := range ratings {
		args = append(args, r)
	}
	var (
		v   Video
		doc sql.NullString
		sub sql.NullString
	)
	err = s.db.QueryRowContext(ctx, q, args...).Scan(
		&v.ID, &v.Title, &v.Folder, &v.Rel, &v.Size, &v.Dur, &v.W, &v.H,
		&v.VCodec, &v.FPS, &v.BrowserOK, &v.Poster, &doc, &sub, &v.ContentRating,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if doc.Valid && doc.String != "" {
		v.Doc = &doc.String
	}
	if sub.Valid && sub.String != "" {
		v.Sub = &sub.String
	}

	v.Tags = []string{}
	if v.Persons, err = s.refs(ctx,
		`SELECT p.id, p.name FROM media_video_actor a
		 JOIN media_person p ON p.id = a.person_id
		 WHERE a.video_id = ? ORDER BY p.id`, id); err != nil {
		return nil, err
	}
	for _, p := range v.Persons {
		v.Actors = append(v.Actors, p.Name)
	}
	if v.Actors == nil {
		v.Actors = []string{}
	}
	if v.Studios, err = s.refs(ctx,
		`SELECT st.id, st.name FROM media_video_studio vs
		 JOIN media_studio st ON st.id = vs.studio_id
		 WHERE vs.video_id = ? AND st.hidden = 0 ORDER BY st.id`, id); err != nil {
		return nil, err
	}
	return &v, nil
}

func (s *Store) refs(ctx context.Context, q, id string) ([]Ref, error) {
	rows, err := s.db.QueryContext(ctx, q, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Ref{}
	for rows.Next() {
		var r Ref
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
