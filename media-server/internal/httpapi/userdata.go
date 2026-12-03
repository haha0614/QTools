package httpapi

// 站端用户数据接口：/api/media/user|me|fav|recent|filters|playlists|edit-policy，
// 以及 /api/app/auth/me。身份统一由 resolveSession 解析（账号态 / 匿名设备态）。

import (
	"encoding/json"
	"net/http"
	"strings"

	"qtools/media-server/internal/auth"
	"qtools/media-server/internal/store"
)

func (s *Server) mediaUser(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	node, err := s.store.UserNode(r.Context(), session)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) mediaMe(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	node, err := s.store.Me(r.Context(), session)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) addFavorite(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	body, err := readObject(r, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	node, err := s.store.AddFavorite(r.Context(), session,
		bodyString(body, r, "kind"), bodyString(body, r, "id"), bodyString(body, r, "album"), bodySeq(body, r))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) removeFavorite(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	node, err := s.store.RemoveFavorite(r.Context(), session,
		strings.TrimSpace(r.URL.Query().Get("kind")),
		strings.TrimSpace(r.URL.Query().Get("id")),
		strings.TrimSpace(r.URL.Query().Get("album")),
		bodySeq(nil, r))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) favoriteList(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	list, err := s.store.FavoriteList(r.Context(), session.OwnerKey)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) addRecent(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	body, err := readObject(r, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	node, err := s.store.AddRecent(r.Context(), session,
		bodyString(body, r, "kind"), bodyString(body, r, "id"), bodyString(body, r, "album"), bodySeq(body, r),
		bodyFloat(body, r, "pos"), bodyFloat(body, r, "dur"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) recentList(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	node, err := s.store.RecentList(r.Context(), session.OwnerKey, strings.TrimSpace(r.URL.Query().Get("kind")))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) syncUser(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	node, err := s.store.SyncDeviceToAccount(r.Context(), session)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

// ---- 保存的筛选 ----

func (s *Server) listFilters(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	list, err := s.store.ListFilters(r.Context(), session.OwnerKey)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) saveFilter(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	if err := s.store.RequireWritable(r.Context(), session.UserID); err != nil {
		s.fail(w, err)
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	name, _ := body["name"].(string)
	params := ""
	if raw, exists := body["params"]; exists && raw != nil {
		if text, isText := raw.(string); isText {
			params = text
		} else {
			buf, err := json.Marshal(raw)
			if err != nil {
				s.fail(w, store.ErrBadRequest)
				return
			}
			params = string(buf)
		}
	}
	node, err := s.store.SaveFilter(r.Context(), session.OwnerKey, name, params)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) deleteFilter(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	if err := s.store.RequireWritable(r.Context(), session.UserID); err != nil {
		s.fail(w, err)
		return
	}
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	node, err := s.store.DeleteFilter(r.Context(), session.OwnerKey, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

// ---- 播放列表 ----

func (s *Server) listPlaylists(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	list, err := s.store.ListPlaylists(r.Context(), session.OwnerKey)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) playlistDetail(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	node, err := s.store.PlaylistDetail(r.Context(), session.OwnerKey, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) createPlaylist(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	if err := s.store.RequireWritable(r.Context(), session.UserID); err != nil {
		s.fail(w, err)
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	name, _ := body["name"].(string)
	node, err := s.store.CreatePlaylist(r.Context(), session.OwnerKey, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) updatePlaylist(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	if err := s.store.RequireWritable(r.Context(), session.UserID); err != nil {
		s.fail(w, err)
		return
	}
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	var name *string
	if raw, exists := body["name"]; exists && raw != nil {
		text, isText := raw.(string)
		if !isText {
			s.fail(w, store.ErrBadRequest)
			return
		}
		name = &text
	}
	videoIDs, present, err := bodyStringSlice(body, "videoIds")
	if err != nil {
		s.fail(w, err)
		return
	}
	var idsPtr *[]string
	if present {
		idsPtr = &videoIDs
	}
	node, err := s.store.UpdatePlaylist(r.Context(), session.OwnerKey, id, name, idsPtr)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) addPlaylistItems(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	if err := s.store.RequireWritable(r.Context(), session.UserID); err != nil {
		s.fail(w, err)
		return
	}
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	ids, present, err := bodyStringSlice(body, "videoIds")
	if err != nil {
		s.fail(w, err)
		return
	}
	if !present || len(ids) == 0 {
		single, isText := body["videoId"].(string)
		if !isText || strings.TrimSpace(single) == "" {
			s.fail(w, store.ErrBadRequest)
			return
		}
		ids = []string{single}
	}
	node, err := s.store.AddPlaylistItems(r.Context(), session.OwnerKey, id, ids)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) removePlaylistItem(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	if err := s.store.RequireWritable(r.Context(), session.UserID); err != nil {
		s.fail(w, err)
		return
	}
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	node, err := s.store.RemovePlaylistItem(r.Context(), session.OwnerKey, id, r.PathValue("videoId"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	if err := s.store.RequireWritable(r.Context(), session.UserID); err != nil {
		s.fail(w, err)
		return
	}
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	node, err := s.store.DeletePlaylist(r.Context(), session.OwnerKey, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

// ---- 策略 / 账号 ----

func (s *Server) editPolicy(w http.ResponseWriter, r *http.Request) {
	session, ok := s.resolveSession(w, r)
	if !ok {
		return
	}
	level := s.store.EditLevel(r.Context())
	role := s.store.RoleOf(r.Context(), session.UserID)
	var roleValue any
	if role != "" {
		roleValue = role
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"level":    level,
		"role":     roleValue,
		"canWrite": s.store.CanWrite(r.Context(), session.UserID),
	})
}

func (s *Server) appMe(w http.ResponseWriter, r *http.Request) {
	// 与 Java 一致：未登录直接 401，不建 media_owner 设备行
	userID := s.store.Authenticate(r.Context(), s.auth, auth.BearerToken(r.Header.Get("Authorization")))
	if userID <= 0 {
		writeError(w, http.StatusUnauthorized, "未登录或登录已过期")
		return
	}
	node, err := s.store.AppUser(r.Context(), userID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}
