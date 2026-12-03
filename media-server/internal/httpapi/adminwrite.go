package httpapi

// 管理端写接口（第一段）：分级策略 / 库根 CRUD / 评级 / 审核状态。

import (
	"net/http"
	"strings"

	"qtools/media-server/internal/store"
)

func bodyBoolPtr(body map[string]any, key string) *bool {
	raw, ok := body[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case bool:
		return &v
	case float64:
		b := v != 0
		return &b
	case string:
		b := strings.EqualFold(v, "true") || v == "1"
		return &b
	}
	return nil
}

func bodyStrPtr(body map[string]any, key string) *string {
	raw, ok := body[key]
	if !ok || raw == nil {
		return nil
	}
	text, ok := raw.(string)
	if !ok {
		return nil
	}
	return &text
}

func (s *Server) adminUpdateRatingPolicy(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	node, err := s.store.UpdateRatingPolicy(r.Context(),
		bodyBoolPtr(body, "general"), bodyBoolPtr(body, "guidance"), bodyBoolPtr(body, "restricted"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminCreateRoot(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	name, _ := body["name"].(string)
	path, _ := body["path"].(string)
	kind, _ := body["kind"].(string)
	note, _ := body["note"].(string)
	node, err := s.store.CreateRoot(r.Context(), name, path, kind, note, bodyBoolPtr(body, "guestVisible"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminUpdateRoot(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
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
	var name, path, note *string
	if v := bodyStrPtr(body, "name"); v != nil && strings.TrimSpace(*v) != "" {
		name = v
	}
	if v := bodyStrPtr(body, "path"); v != nil && strings.TrimSpace(*v) != "" {
		path = v
	}
	if raw, exists := body["note"]; exists && raw != nil {
		note = bodyStrPtr(body, "note")
	}
	node, err := s.store.UpdateRoot(r.Context(), id, name, path, note, bodyBoolPtr(body, "guestVisible"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminDeleteRoot(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	node, err := s.store.DeleteRoot(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminVideoRating(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	rating, _ := body["rating"].(string)
	node, err := s.store.UpdateVideoRating(r.Context(), r.PathValue("id"), rating)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminAlbumRating(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	rating, _ := body["rating"].(string)
	node, err := s.store.UpdateAlbumRating(r.Context(), r.PathValue("id"), rating)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminRatingBatch(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	typ, _ := body["type"].(string)
	rating, _ := body["rating"].(string)
	ids, _, err := bodyStringSlice(body, "ids")
	if err != nil {
		s.fail(w, store.ErrBadRequest)
		return
	}
	node, err := s.store.BatchRating(r.Context(), typ, ids, rating)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminReviewState(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	typ, _ := body["type"].(string)
	state, _ := body["state"].(string)
	ids, _, err := bodyStringSlice(body, "ids")
	if err != nil {
		s.fail(w, store.ErrBadRequest)
		return
	}
	node, err := s.store.ReviewSetState(r.Context(), typ, ids, state)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminReviewInboundApprove(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	ids, _, err := bodyStringSlice(body, "ids")
	if err != nil {
		s.fail(w, store.ErrBadRequest)
		return
	}
	node, err := s.store.ReviewInboundApprove(r.Context(), ids)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}
