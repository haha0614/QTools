package httpapi

// 管理端写接口（第二段）：工作室 / 人物 CRUD。

import (
	"net/http"

	"qtools/media-server/internal/store"
)

func studioPatch(body map[string]any) store.StudioPatch {
	p := store.StudioPatch{}
	if raw, ok := body["name"]; ok {
		p.NameSet = true
		p.Name = bodyStrPtr(map[string]any{"v": raw}, "v")
	}
	if raw, ok := body["alias"]; ok {
		p.AliasSet = true
		p.Alias = bodyStrPtr(map[string]any{"v": raw}, "v")
	}
	if raw, ok := body["note"]; ok {
		p.NoteSet = true
		p.Note = bodyStrPtr(map[string]any{"v": raw}, "v")
	}
	if raw, ok := body["avatarPath"]; ok {
		p.AvatarSet = true
		p.AvatarPath = bodyStrPtr(map[string]any{"v": raw}, "v")
	}
	if raw, ok := body["sort"]; ok {
		p.SortSet = true
		p.Sort = intOf(raw)
	}
	if raw, ok := body["hidden"]; ok {
		p.HiddenSet = true
		p.Hidden = bodyBoolPtr(map[string]any{"v": raw}, "v")
	}
	return p
}

func personPatch(body map[string]any) store.PersonPatch {
	p := store.PersonPatch{}
	if raw, ok := body["name"]; ok {
		p.NameSet = true
		p.Name = bodyStrPtr(map[string]any{"v": raw}, "v")
	}
	if raw, ok := body["alias"]; ok {
		p.AliasSet = true
		p.Alias = bodyStrPtr(map[string]any{"v": raw}, "v")
	}
	if raw, ok := body["note"]; ok {
		p.NoteSet = true
		p.Note = bodyStrPtr(map[string]any{"v": raw}, "v")
	}
	if raw, ok := body["gender"]; ok {
		p.GenderSet = true
		p.Gender = bodyStrPtr(map[string]any{"v": raw}, "v")
	}
	if raw, ok := body["birthday"]; ok {
		p.BirthdaySet = true
		p.Birthday = bodyStrPtr(map[string]any{"v": raw}, "v")
	}
	if raw, ok := body["avatarPath"]; ok {
		p.AvatarSet = true
		p.AvatarPath = bodyStrPtr(map[string]any{"v": raw}, "v")
	}
	return p
}

func (s *Server) adminCreateStudio(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	node, err := s.store.CreateStudio(r.Context(), studioPatch(body))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminUpdateStudio(w http.ResponseWriter, r *http.Request) {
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
	node, err := s.store.UpdateStudio(r.Context(), id, studioPatch(body))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminDeleteStudio(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	node, err := s.store.DeleteStudio(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminCreatePerson(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	node, err := s.store.CreatePerson(r.Context(), personPatch(body))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminUpdatePerson(w http.ResponseWriter, r *http.Request) {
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
	node, err := s.store.UpdatePerson(r.Context(), id, personPatch(body))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminDeletePerson(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	node, err := s.store.DeletePerson(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}
