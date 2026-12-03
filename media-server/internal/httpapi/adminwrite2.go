package httpapi

// 管理端写接口（第二段）：工作室 / 人物 CRUD。

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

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

// personProfileText 读一个资料文本字段：出现即 present；显式 null / 空串 / "null" → 清空（同 Java stringValue）。
func personProfileText(body map[string]any, key string) (*string, bool) {
	raw, ok := body[key]
	if !ok {
		return nil, false
	}
	if raw == nil {
		return nil, true
	}
	text := strings.TrimSpace(fmt.Sprint(raw))
	if text == "" || strings.EqualFold(text, "null") {
		return nil, true
	}
	return &text, true
}

// personProfileInt 读整数字段：Number 直接取整、字符串按整数解析（非法 400，同 Java longValue）。
func personProfileInt(body map[string]any, key string) (*int, bool, error) {
	raw, ok := body[key]
	if !ok {
		return nil, false, nil
	}
	if raw == nil {
		return nil, true, nil
	}
	if number, isNum := raw.(float64); isNum {
		n := int(number)
		return &n, true, nil
	}
	text := strings.TrimSpace(fmt.Sprint(raw))
	if text == "" || strings.EqualFold(text, "null") {
		return nil, true, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return nil, true, store.NewError(400, "数值参数格式错误: "+text)
	}
	return &n, true, nil
}

// personProfileBool 读 fakeBoobs：true/1、false/0、数字按 !=0，其它 400（Java boolValue 口径）。
func personProfileBool(body map[string]any, key string) (*bool, bool, error) {
	raw, ok := body[key]
	if !ok {
		return nil, false, nil
	}
	switch v := raw.(type) {
	case nil:
		return nil, true, nil
	case bool:
		return &v, true, nil
	case float64:
		flag := v != 0
		return &flag, true, nil
	}
	text := strings.ToLower(strings.TrimSpace(fmt.Sprint(raw)))
	if text == "" || text == "null" {
		return nil, true, nil
	}
	if text == "true" || text == "1" {
		flag := true
		return &flag, true, nil
	}
	if text == "false" || text == "0" {
		flag := false
		return &flag, true, nil
	}
	return nil, true, store.NewError(400, "hidden 只能是 true / false")
}

func personPatch(body map[string]any) (store.PersonPatch, error) {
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
	p.Measurements, p.MeasurementsSet = personProfileText(body, "measurements")
	p.Tattoos, p.TattoosSet = personProfileText(body, "tattoos")
	p.Piercings, p.PiercingsSet = personProfileText(body, "piercings")
	p.Ethnicity, p.EthnicitySet = personProfileText(body, "ethnicity")
	p.HairColor, p.HairColorSet = personProfileText(body, "hairColor")
	p.EyeColor, p.EyeColorSet = personProfileText(body, "eyeColor")
	p.Nationality, p.NationalitySet = personProfileText(body, "nationality")
	p.Twitter, p.TwitterSet = personProfileText(body, "twitter")
	p.Instagram, p.InstagramSet = personProfileText(body, "instagram")
	var err error
	if p.CareerStart, p.CareerStartSet, err = personProfileInt(body, "careerStart"); err != nil {
		return p, err
	}
	if p.CareerEnd, p.CareerEndSet, err = personProfileInt(body, "careerEnd"); err != nil {
		return p, err
	}
	if p.HeightCm, p.HeightCmSet, err = personProfileInt(body, "heightCm"); err != nil {
		return p, err
	}
	if p.WeightKg, p.WeightKgSet, err = personProfileInt(body, "weightKg"); err != nil {
		return p, err
	}
	if p.FakeBoobs, p.FakeBoobsSet, err = personProfileBool(body, "fakeBoobs"); err != nil {
		return p, err
	}
	return p, nil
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
	patch, err := personPatch(body)
	if err != nil {
		s.fail(w, err)
		return
	}
	node, err := s.store.CreatePerson(r.Context(), patch)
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
	patch, err := personPatch(body)
	if err != nil {
		s.fail(w, err)
		return
	}
	node, err := s.store.UpdatePerson(r.Context(), id, patch)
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
