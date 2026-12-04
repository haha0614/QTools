// Package httpapi 暴露 /api/media 站端接口（phase 2：只读 + 文件流）。
package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"qtools/media-server/internal/auth"
	"qtools/media-server/internal/mirror"
	"qtools/media-server/internal/shadow"
	"qtools/media-server/internal/store"
)

// Server 持有依赖。
type Server struct {
	store      *store.Store
	auth       *auth.Verifier
	log        *slog.Logger
	expireDays int
	limiter    *loginLimiter
	scan       *scanRunner
	ffmpeg     string        // 实时取帧用的 ffmpeg（qtools.media.ffmpeg）
	frames     *frameLimiter // 取帧并发名额 + 同键去重
}

// New 构造 handler（Go 1.22 起的方法+路径模式）。
func New(st *store.Store, verifier *auth.Verifier, log *slog.Logger, expireDays int, scanCfg ScanConfig) http.Handler {
	s := &Server{store: st, auth: verifier, log: log, expireDays: expireDays, limiter: newLoginLimiter()}
	s.scan = &scanRunner{store: st, cfg: scanCfg, log: log}
	s.ffmpeg = scanCfg.FFmpeg
	s.frames = newFrameLimiter(scanCfg.MaxFrame)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)

	// 站端读接口
	mux.HandleFunc("GET /api/media/index", s.index)
	mux.HandleFunc("GET /api/media/persons", s.persons)
	mux.HandleFunc("GET /api/media/person/{id}", s.person)
	mux.HandleFunc("GET /api/media/person/{id}/videos", s.personVideos)
	mux.HandleFunc("GET /api/media/person/{id}/albums", s.personAlbums)
	mux.HandleFunc("GET /api/media/album/{id}", s.album)
	mux.HandleFunc("GET /api/media/video/{id}", s.video)

	// 账号态 / 用户数据
	mux.HandleFunc("GET /api/app/auth/me", s.appMe)
	mux.HandleFunc("POST /api/app/auth/register", s.register)
	mux.HandleFunc("POST /api/app/auth/login", s.login)
	mux.HandleFunc("POST /api/app/auth/logout", s.logout)
	mux.HandleFunc("POST /api/app/auth/claim", s.claim)
	mux.HandleFunc("GET /api/media/user", s.mediaUser)
	mux.HandleFunc("GET /api/media/me", s.mediaMe)
	mux.HandleFunc("POST /api/media/fav", s.addFavorite)
	mux.HandleFunc("DELETE /api/media/fav", s.removeFavorite)
	mux.HandleFunc("GET /api/media/fav/list", s.favoriteList)
	mux.HandleFunc("POST /api/media/recent", s.addRecent)
	mux.HandleFunc("GET /api/media/recent/list", s.recentList)
	mux.HandleFunc("POST /api/media/user/sync", s.syncUser)
	mux.HandleFunc("GET /api/media/edit-policy", s.editPolicy)

	// 站端编辑
	mux.HandleFunc("GET /api/media/tags", s.stationTags)
	mux.HandleFunc("GET /api/media/video/{id}/meta", s.stationVideoMeta)
	mux.HandleFunc("PUT /api/media/video/{id}/meta", s.stationUpdateVideoMeta)
	mux.HandleFunc("GET /api/media/video/{id}/synopsis", s.stationVideoSynopsis)
	mux.HandleFunc("PUT /api/media/video/{id}/synopsis", s.stationUpdateVideoSynopsis)
	mux.HandleFunc("PUT /api/media/album/{id}", s.stationUpdateAlbum)
	mux.HandleFunc("PUT /api/media/album/{id}/note", s.stationUpdateAlbumNote)

	// 站端只读补充：工作室 / 评级档 / 字幕 / 转码流
	mux.HandleFunc("GET /api/media/studios", s.stationStudios)
	mux.HandleFunc("GET /api/media/studio/{id}", s.stationStudio)
	mux.HandleFunc("GET /api/media/studio/{id}/videos", s.stationStudioVideos)
	mux.HandleFunc("GET /api/media/ratings", s.stationRatings)
	mux.HandleFunc("GET /api/media/sub", s.mediaSub)
	mux.HandleFunc("GET /api/media/stream", s.mediaStream)

	// 管理端只读（仅站长）
	mux.HandleFunc("GET /api/media/admin/roots", s.adminRoots)
	mux.HandleFunc("GET /api/media/admin/rating-policy", s.adminRatingPolicy)
	mux.HandleFunc("GET /api/media/admin/studios", s.adminStudios)
	mux.HandleFunc("GET /api/media/admin/persons", s.adminPersons)
	mux.HandleFunc("GET /api/media/admin/videos", s.adminVideos)
	mux.HandleFunc("GET /api/media/admin/review/summary", s.adminReviewSummary)
	mux.HandleFunc("GET /api/media/admin/review/list", s.adminReviewList)
	mux.HandleFunc("GET /api/media/admin/tags", s.adminTags)
	mux.HandleFunc("GET /api/media/admin/video/{id}/meta", s.adminVideoMeta)
	mux.HandleFunc("GET /api/media/admin/video/{id}/persons", s.adminVideoPersons)
	mux.HandleFunc("GET /api/media/admin/video/{id}/studios", s.adminVideoStudios)

	// 管理端写（第一段）
	mux.HandleFunc("PUT /api/media/admin/rating-policy", s.adminUpdateRatingPolicy)
	mux.HandleFunc("POST /api/media/admin/roots", s.adminCreateRoot)
	mux.HandleFunc("PUT /api/media/admin/roots/{id}", s.adminUpdateRoot)
	mux.HandleFunc("DELETE /api/media/admin/roots/{id}", s.adminDeleteRoot)
	mux.HandleFunc("PUT /api/media/admin/video/{id}/rating", s.adminVideoRating)
	mux.HandleFunc("PUT /api/media/admin/album/{id}/rating", s.adminAlbumRating)
	mux.HandleFunc("POST /api/media/admin/rating/batch", s.adminRatingBatch)
	mux.HandleFunc("POST /api/media/admin/review/state", s.adminReviewState)
	mux.HandleFunc("POST /api/media/admin/review/inbound/approve", s.adminReviewInboundApprove)
	mux.HandleFunc("POST /api/media/admin/studios", s.adminCreateStudio)
	mux.HandleFunc("PUT /api/media/admin/studios/{id}", s.adminUpdateStudio)
	mux.HandleFunc("DELETE /api/media/admin/studios/{id}", s.adminDeleteStudio)
	mux.HandleFunc("POST /api/media/admin/persons", s.adminCreatePerson)
	mux.HandleFunc("PUT /api/media/admin/persons/{id}", s.adminUpdatePerson)
	mux.HandleFunc("DELETE /api/media/admin/persons/{id}", s.adminDeletePerson)
	mux.HandleFunc("PUT /api/media/admin/video/{id}/meta", s.adminUpdateVideoMeta)
	mux.HandleFunc("PUT /api/media/admin/videos/{id}/persons", s.adminUpdateVideoPersons)
	mux.HandleFunc("PUT /api/media/admin/videos/{id}/studios", s.adminUpdateVideoStudios)

	// 回收站（仅站长）
	mux.HandleFunc("DELETE /api/media/admin/trash/{kind}/{id}", s.adminTrashPurge)
	mux.HandleFunc("POST /api/media/admin/trash/restore", s.adminTrashRestoreBody)
	mux.HandleFunc("GET /api/media/admin/trash/stats", s.adminTrashStats)
	mux.HandleFunc("GET /api/media/admin/trash", s.adminTrashPage)
	mux.HandleFunc("POST /api/media/admin/restore/{kind}/{id}", s.adminTrashRestore)
	mux.HandleFunc("DELETE /api/media/admin/{kind}/{id}", s.adminTrashDelete)

	// 扫描任务（仅站长；本期只接 scan 族，见合同 §7.14）
	mux.HandleFunc("POST /api/media/admin/scan", s.scanStart)
	mux.HandleFunc("GET /api/media/admin/scan/latest", s.scanLatest)
	mux.HandleFunc("GET /api/media/admin/scan/list", s.scanList)
	mux.HandleFunc("GET /api/media/admin/scan/{jobId}", s.scanGet)

	// 保存的筛选
	mux.HandleFunc("GET /api/media/filters", s.listFilters)
	mux.HandleFunc("POST /api/media/filters", s.saveFilter)
	mux.HandleFunc("DELETE /api/media/filters/{id}", s.deleteFilter)

	// 播放列表（复数规范 / 单数兼容）
	mux.HandleFunc("GET /api/media/playlists", s.listPlaylists)
	mux.HandleFunc("POST /api/media/playlists", s.createPlaylist)
	mux.HandleFunc("GET /api/media/playlists/{id}", s.playlistDetail)
	mux.HandleFunc("GET /api/media/playlist/{id}", s.playlistDetail)
	mux.HandleFunc("PUT /api/media/playlists/{id}", s.updatePlaylist)
	mux.HandleFunc("PUT /api/media/playlist/{id}", s.updatePlaylist)
	mux.HandleFunc("DELETE /api/media/playlists/{id}", s.deletePlaylist)
	mux.HandleFunc("DELETE /api/media/playlist/{id}", s.deletePlaylist)
	for _, prefix := range []string{"/api/media/playlists/", "/api/media/playlist/"} {
		mux.HandleFunc("POST "+prefix+"{id}/items", s.addPlaylistItems)
		mux.HandleFunc("POST "+prefix+"{id}/videos", s.addPlaylistItems)
		mux.HandleFunc("DELETE "+prefix+"{id}/items/{videoId}", s.removePlaylistItem)
		mux.HandleFunc("DELETE "+prefix+"{id}/videos/{videoId}", s.removePlaylistItem)
	}

	// 文件流
	mux.HandleFunc("GET /api/media/file", s.file)
	mux.HandleFunc("GET /api/media/thumb/v/{id}", s.thumbVideo)
	mux.HandleFunc("GET /api/media/thumb/p8/{i}", s.thumbPhotoBig)
	mux.HandleFunc("GET /api/media/thumb/p/{i}", s.thumbPhotoByHash)
	mux.HandleFunc("GET /api/media/thumb/p/{albumId}/{i}", s.thumbPhoto)
	mux.HandleFunc("GET /api/media/preview/{id}", s.previewClip)
	mux.HandleFunc("GET /api/media/preview/p/{i}", s.previewPhotoByHash)
	mux.HandleFunc("GET /api/media/preview/p/{albumId}/{i}", s.previewPhoto)
	mux.HandleFunc("GET /api/media/sprite/{id}", s.sprite)
	mux.HandleFunc("GET /api/media/frame/{id}", s.frame)

	return s.withCORS(s.withLogging(mux))
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	body := map[string]any{"ok": true, "service": "media-server"}
	// 影子双读开着时带上计数（requests / same / diffs / errors / nonJSON / skipped）
	if st := shadow.Snapshot(); st != nil {
		body["shadow"] = st
	}
	// read 模式（目录读走 SQLite）时带上同步新鲜度：pending / lagSeconds / stale / lastError
	if ms := mirror.CurrentSync(); ms != nil {
		body["mirror"] = ms
	}
	writeJSON(w, http.StatusOK, body)
}

// includeMissing：缺省 true；显式 false/0/off/no 才筛掉 missing 行（与 Spring 的布尔转换同语义）。
func includeMissing(r *http.Request) bool {
	v, ok := r.URL.Query()["includeMissing"]
	if !ok || len(v) == 0 || strings.TrimSpace(v[0]) == "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(v[0])) {
	case "false", "0", "off", "no":
		return false
	}
	return true
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	snap, err := s.store.IndexSnapshot(r.Context(), includeMissing(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("ETag", snap.ETag)
	w.Header().Set("Cache-Control", "no-cache")
	if notModified(r.Header.Get("If-None-Match"), snap.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(snap.Body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(snap.Body)
	}
}

// notModified 与 Java isNotModified 一致：支持 *、逗号列表、弱比较前缀。
func notModified(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	if header == "*" {
		return true
	}
	for _, token := range strings.Split(header, ",") {
		candidate := strings.TrimSpace(token)
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == etag {
			return true
		}
	}
	return false
}

func (s *Server) persons(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.Persons(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) person(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	node, err := s.store.Person(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) personVideos(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	page, ok := queryInt(w, r, "page", 1)
	if !ok {
		return
	}
	size, ok := queryInt(w, r, "size", 20)
	if !ok {
		return
	}
	out, err := s.store.PersonVideos(r.Context(), id, page, size, r.URL.Query().Get("rating"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) personAlbums(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	page, ok := queryInt(w, r, "page", 1)
	if !ok {
		return
	}
	size, ok := queryInt(w, r, "size", 20)
	if !ok {
		return
	}
	out, err := s.store.PersonAlbums(r.Context(), id, page, size, r.URL.Query().Get("rating"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) album(w http.ResponseWriter, r *http.Request) {
	node, err := s.store.AlbumDetail(r.Context(), r.PathValue("id"), includeMissing(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) video(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.Video(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func pathInt(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	v, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad request")
		return 0, false
	}
	return v, true
}

func queryInt(w http.ResponseWriter, r *http.Request, name string, def int) (int, bool) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def, true
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad request")
		return 0, false
	}
	return v, true
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	var apiErr *store.Error
	if errors.As(err, &apiErr) {
		writeError(w, apiErr.Status, apiErr.Msg)
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, store.ErrBadRequest):
		writeError(w, http.StatusBadRequest, "bad request")
	default:
		s.log.Error("request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeError(w http.ResponseWriter, code int, msg string) {
	body, _ := json.Marshal(map[string]string{"error": msg})
	w.Header().Set("Content-Type", "application/json;charset=utf-8")
	w.Header().Set("Cache-Control", "no-store") // Java MediaExceptionHandler 对所有错误响应都加这一条
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		body = []byte(`{"error":"internal error"}`)
		code = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Expose-Headers", "Accept-Ranges, Content-Range, Content-Length, ETag")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, X-Ms-Owner, If-None-Match, Range")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		s.log.Debug("request", "method", r.Method, "path", r.URL.Path)
	})
}
