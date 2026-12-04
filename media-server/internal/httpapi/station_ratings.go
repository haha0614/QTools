package httpapi

// GET /api/media/ratings：按 media_rating_policy.guest_visible 过滤后的评级档清单。
// 契约以 Java MediaIndexController:88 / MediaIndexServiceImpl:505-519 实测为准。

import "net/http"

func (s *Server) stationRatings(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.StationRatings(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
