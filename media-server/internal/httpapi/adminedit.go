package httpapi

// 管理端编辑弹层（phase 3c-3b-2）：视频 meta / 人物 / 工作室 6 个接口。
// 路径单复数照抄 Java（读 /video/{id}/…，写 persons|studios 用 /videos/{id}/…）。

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"qtools/media-server/internal/store"
)

// readObjectJava 与 Java parseObject(rawBody, true) 同口径：空 body 与非法 JSON 分开报。
func readObjectJava(r *http.Request) (map[string]any, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, store.NewError(400, "invalid json body")
	}
	if strings.TrimSpace(string(raw)) == "" {
		return nil, store.NewError(400, "missing request body")
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, store.NewError(400, "invalid json body")
	}
	return m, nil
}

// adminIDsOf 解析 id 数组（对应 Java longsValue）：非数组、空元素、非数字分别报错。
func adminIDsOf(raw any, key string) ([]int64, error) {
	list, ok := raw.([]any)
	if !ok {
		return nil, store.NewError(400, key+" 必须是数组")
	}
	out := make([]int64, 0, len(list))
	for _, item := range list {
		switch v := item.(type) {
		case nil:
			return nil, store.NewError(400, key+" 里含空 id")
		case float64:
			if v != math.Trunc(v) {
				return nil, store.NewError(400, "数值参数格式错误: "+strconv.FormatFloat(v, 'f', -1, 64))
			}
			out = append(out, int64(v))
		case string:
			text := strings.TrimSpace(v)
			if text == "" {
				return nil, store.NewError(400, key+" 里含空 id")
			}
			n, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return nil, store.NewError(400, "数值参数格式错误: "+text)
			}
			out = append(out, n)
		default:
			return nil, store.NewError(400, key+" 里含空 id")
		}
	}
	return out, nil
}

// adminIDList 必填 id 数组（缺键或显式 null → requiredMsg）。
func adminIDList(body map[string]any, key, requiredMsg string) ([]int64, error) {
	raw, ok := body[key]
	if !ok || raw == nil {
		return nil, store.NewError(400, requiredMsg)
	}
	return adminIDsOf(raw, key)
}

// adminRoles 解析 roles 对象（Java rolesValue）：键必须是数字 personId。
func adminRoles(body map[string]any) (map[int64]*string, error) {
	raw, ok := body["roles"]
	if !ok || raw == nil {
		return nil, nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, store.NewError(400, "roles 必须是对象 {personId: role}")
	}
	out := make(map[int64]*string, len(obj))
	for key, value := range obj {
		text := strings.TrimSpace(key)
		pid, err := strconv.ParseInt(text, 10, 64)
		if text == "" || err != nil {
			return nil, store.NewError(400, "roles 里含空 personId")
		}
		if value == nil {
			out[pid] = nil
			continue
		}
		role, ok := value.(string)
		if !ok {
			return nil, store.NewError(400, "roles 的值必须是字符串: "+text)
		}
		out[pid] = &role
	}
	return out, nil
}

// adminMetaPatch 解析 PUT /admin/video/{id}/meta 的 body（Java mediaPatch 键集与文案）。
// 键出现即视为"字段出现"，显式 null 等同清空（tagIds:null → 清空标签）。
func adminMetaPatch(body map[string]any) (store.MetaPatch, error) {
	patch := store.MetaPatch{}
	if raw, ok := body["rating"]; ok {
		patch.RatingSet = true
		if raw != nil {
			f, ok := raw.(float64)
			if !ok || f != math.Trunc(f) {
				return patch, store.NewError(400, "rating 必须是整数 0-100")
			}
			n := int(f)
			patch.Rating = &n
		}
	}
	if raw, ok := body["tagIds"]; ok {
		patch.TagIDsSet = true
		if raw != nil {
			ids, err := adminIDsOf(raw, "tagIds")
			if err != nil {
				return patch, err
			}
			patch.TagIDs = ids
		}
	}
	if raw, ok := body["addTagIds"]; ok && raw != nil {
		ids, err := adminIDsOf(raw, "addTagIds")
		if err != nil {
			return patch, err
		}
		patch.AddTagIDs = ids
	}
	if raw, ok := body["removeTagIds"]; ok && raw != nil {
		ids, err := adminIDsOf(raw, "removeTagIds")
		if err != nil {
			return patch, err
		}
		patch.RemoveTagIDs = ids
	}
	if raw, ok := body["markers"]; ok {
		patch.MarkersSet = true
		if raw != nil {
			list, ok := raw.([]any)
			if !ok {
				return patch, store.NewError(400, "markers 必须是数组")
			}
			markers := make([]store.MarkerInput, 0, len(list))
			for _, item := range list {
				m, ok := item.(map[string]any)
				if !ok {
					return patch, store.NewError(400, "markers 的每一项必须是对象 {pos,label,color}")
				}
				pos, ok := m["pos"].(float64)
				if !ok {
					return patch, store.NewError(400, "markers.pos 必填（秒，可为小数）")
				}
				marker := store.MarkerInput{Pos: pos}
				if v, ok := m["endPos"]; ok && v != nil {
					f, ok := v.(float64)
					if !ok {
						return patch, store.NewError(400, "markers.endPos 必须是数字（秒）: "+scalarText(v))
					}
					marker.EndPos = &f
				}
				marker.Label = stringPtrOf(m, "label")
				marker.Color = stringPtrOf(m, "color")
				markers = append(markers, marker)
			}
			patch.Markers = markers
		}
	}
	return patch, nil
}

func scalarText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

func stringPtrOf(m map[string]any, key string) *string {
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	text, ok := raw.(string)
	if !ok {
		return nil
	}
	return &text
}

func (s *Server) adminVideoMeta(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	node, err := s.store.AdminVideoMeta(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminVideoPersons(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	list, err := s.store.AdminVideoPersons(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) adminVideoStudios(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	list, err := s.store.AdminVideoStudios(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) adminUpdateVideoMeta(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObjectJava(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	patch, err := adminMetaPatch(body)
	if err != nil {
		s.fail(w, err)
		return
	}
	node, err := s.store.AdminUpdateVideoMeta(r.Context(), r.PathValue("id"), patch)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminUpdateVideoPersons(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObjectJava(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	ids, err := adminIDList(body, "personIds", "personIds 必填（[] = 解除全部绑定）")
	if err != nil {
		s.fail(w, err)
		return
	}
	roles, err := adminRoles(body)
	if err != nil {
		s.fail(w, err)
		return
	}
	node, err := s.store.AdminUpdateVideoPersons(r.Context(), r.PathValue("id"), ids, roles)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminUpdateVideoStudios(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObjectJava(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	ids, err := adminIDList(body, "studioIds", "studioIds 必填（[] = 解除全部绑定）")
	if err != nil {
		s.fail(w, err)
		return
	}
	node, err := s.store.AdminUpdateVideoStudios(r.Context(), r.PathValue("id"), ids)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}
