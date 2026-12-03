package httpapi

// 站端编辑接口：标签字典 / 视频元信息 / 简介 / 相册标题备注。
// 写接口先过编辑策略（off/local 档 403）。

import (
	"net/http"
	"strings"

	"qtools/media-server/internal/auth"
	"qtools/media-server/internal/store"
)

func (s *Server) requireWritable(w http.ResponseWriter, r *http.Request) bool {
	userID := s.store.Authenticate(r.Context(), s.auth, auth.BearerToken(r.Header.Get("Authorization")))
	if err := s.store.RequireWritable(r.Context(), userID); err != nil {
		s.fail(w, err)
		return false
	}
	return true
}

func int64List(body map[string]any, key string) ([]int64, bool, error) {
	raw, ok := body[key]
	if !ok || raw == nil {
		return nil, ok, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, true, store.ErrBadRequest
	}
	out := make([]int64, 0, len(list))
	for _, item := range list {
		switch v := item.(type) {
		case float64:
			if v != float64(int64(v)) {
				return nil, true, store.ErrBadRequest
			}
			out = append(out, int64(v))
		case string:
			n, err := strconvParseInt(v)
			if err != nil {
				return nil, true, store.ErrBadRequest
			}
			out = append(out, n)
		default:
			return nil, true, store.ErrBadRequest
		}
	}
	return out, true, nil
}

func strconvParseInt(v string) (int64, error) {
	var n int64
	for _, c := range strings.TrimSpace(v) {
		if c < '0' || c > '9' {
			return 0, store.ErrBadRequest
		}
		n = n*10 + int64(c-'0')
	}
	return n, nil
}

func (s *Server) stationTags(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.StationTags(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) stationVideoMeta(w http.ResponseWriter, r *http.Request) {
	node, err := s.store.VideoMeta(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) stationUpdateVideoMeta(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	patch := store.MetaPatch{}
	if raw, ok := body["rating"]; ok {
		patch.RatingSet = true
		if raw != nil {
			patch.Rating = intOf(raw)
			if patch.Rating == nil {
				writeError(w, http.StatusBadRequest, "rating 必须是整数 0-100")
				return
			}
		}
	}
	if ids, ok, err := int64List(body, "tagIds"); err != nil {
		s.fail(w, store.ErrBadRequest)
		return
	} else if ok {
		patch.TagIDsSet = true
		patch.TagIDs = ids
	}
	if ids, _, err := int64List(body, "addTagIds"); err != nil {
		s.fail(w, store.ErrBadRequest)
		return
	} else {
		patch.AddTagIDs = ids
	}
	if ids, _, err := int64List(body, "removeTagIds"); err != nil {
		s.fail(w, store.ErrBadRequest)
		return
	} else {
		patch.RemoveTagIDs = ids
	}
	if raw, ok := body["markers"]; ok {
		patch.MarkersSet = true
		if raw != nil {
			list, ok := raw.([]any)
			if !ok {
				writeError(w, http.StatusBadRequest, "markers 必须是数组")
				return
			}
			markers := make([]store.MarkerInput, 0, len(list))
			for _, item := range list {
				m, ok := item.(map[string]any)
				if !ok {
					writeError(w, http.StatusBadRequest, "markers 的每一项必须是对象 {pos,label,color}")
					return
				}
				pos := bodyFloat(m, r, "pos")
				if pos == nil {
					writeError(w, http.StatusBadRequest, "markers 每项都必须带 pos（秒）")
					return
				}
				marker := store.MarkerInput{Pos: *pos}
				if v, ok := m["endPos"]; ok && v != nil {
					f := bodyFloat(m, r, "endPos")
					if f == nil {
						writeError(w, http.StatusBadRequest, "endPos 必须是数字（秒）")
						return
					}
					marker.EndPos = f
				}
				marker.Label = bodyStrPtr(m, "label")
				marker.Color = bodyStrPtr(m, "color")
				markers = append(markers, marker)
			}
			patch.Markers = markers
		}
	}
	node, err := s.store.UpdateVideoMeta(r.Context(), r.PathValue("id"), patch)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) stationVideoSynopsis(w http.ResponseWriter, r *http.Request) {
	node, err := s.store.VideoSynopsis(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) stationUpdateVideoSynopsis(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	var synopsis *string
	if raw, ok := body["synopsis"]; ok && raw != nil {
		text, isText := raw.(string)
		if !isText {
			writeError(w, http.StatusBadRequest, "synopsis 必须是字符串或 null")
			return
		}
		synopsis = &text
	}
	node, err := s.store.UpdateVideoSynopsis(r.Context(), r.PathValue("id"), synopsis)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) stationUpdateAlbum(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	title, _ := body["title"].(string)
	node, err := s.store.UpdateAlbumTitle(r.Context(), r.PathValue("id"), title)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) stationUpdateAlbumNote(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	var note *string
	if raw, ok := body["note"]; ok && raw != nil {
		text, isText := raw.(string)
		if !isText {
			writeError(w, http.StatusBadRequest, "note 必须是字符串或 null")
			return
		}
		note = &text
	}
	node, err := s.store.UpdateAlbumNote(r.Context(), r.PathValue("id"), note)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}
