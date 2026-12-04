package httpapi

// 站端工作室三条只读：/api/media/studios、/api/media/studio/{id}、/api/media/studio/{id}/videos。
// 契约以 Java MediaStudioController / MediaStudioServiceImpl 实测为准。

import "net/http"

func (s *Server) stationStudios(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.StationStudios(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) stationStudio(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	node, err := s.store.StationStudio(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) stationStudioVideos(w http.ResponseWriter, r *http.Request) {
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
	p, err := s.store.StationStudioVideos(r.Context(), id, page, size)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}
