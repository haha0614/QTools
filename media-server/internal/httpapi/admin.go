package httpapi

// 管理端只读接口：仅站长（app token + role=owner）。
// 失败形状与 Java 站长桥一致：{"code":401|403,"msg":"..."}。

import (
	"net/http"
	"strings"

	"qtools/media-server/internal/auth"
)

func (s *Server) requireOwner(w http.ResponseWriter, r *http.Request) (int64, bool) {
	token := auth.BearerToken(r.Header.Get("Authorization"))
	userID := s.store.Authenticate(r.Context(), s.auth, token)
	if userID <= 0 {
		writeAdminError(w, http.StatusUnauthorized, "认证失败，无法访问系统资源")
		return 0, false
	}
	if s.store.RoleOf(r.Context(), userID) != "owner" {
		writeAdminError(w, http.StatusForbidden, "需要站长权限")
		return 0, false
	}
	return userID, true
}

func writeAdminError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"code": code, "msg": msg})
}

func (s *Server) adminRoots(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	list, err := s.store.AdminRoots(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) adminRatingPolicy(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	node, err := s.store.AdminRatingPolicy(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminStudios(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	list, err := s.store.AdminStudios(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) adminPersons(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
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
	node, err := s.store.AdminPersons(r.Context(), r.URL.Query().Get("q"), page, size)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminVideos(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	page, ok := queryInt(w, r, "pageNum", 1)
	if !ok {
		return
	}
	size, ok := queryInt(w, r, "pageSize", 10)
	if !ok {
		return
	}
	noTag := false
	if raw := strings.TrimSpace(r.URL.Query().Get("noTag")); raw != "" {
		noTag = strings.EqualFold(raw, "true") || raw == "1"
	}
	node, err := s.store.AdminVideos(r.Context(),
		r.URL.Query().Get("keyword"), r.URL.Query().Get("hidden"), r.URL.Query().Get("sort"),
		r.URL.Query().Get("rating"), noTag, page, size)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminReviewSummary(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	node, err := s.store.ReviewSummary(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminReviewList(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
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
	// Java 的 @RequestParam(defaultValue = "pending") 在参数缺失或为空串时都落到 pending；
	// 「全部」只能靠 state=all 表达（见 MediaReviewController.normalizeState）。
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if state == "" {
		state = "pending"
	}
	node, err := s.store.ReviewList(r.Context(), r.URL.Query().Get("type"),
		state, r.URL.Query().Get("keyword"), page, size)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminTags(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	list, err := s.store.AdminTags(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
