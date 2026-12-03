package httpapi

// 回收站：软删 / 恢复 / 列表 / 统计 / 彻底删除（仅站长）。
// 与 Java MediaAdminController 的 trash 组同路径同语义，见合同 §7.13。

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) adminTrashDelete(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	kind := r.PathValue("kind")
	id := r.PathValue("id")
	albumID := strings.TrimSpace(r.URL.Query().Get("albumId"))
	seq, hasSeq, ok := queryOptInt(w, r, "seq")
	if !ok {
		return
	}
	if albumID != "" && hasSeq {
		id = albumID + ":" + strconv.Itoa(seq)
		albumID, hasSeq = "", false
	}
	var seqPtr *int
	if hasSeq {
		value := seq
		seqPtr = &value
	}
	node, err := s.store.DeleteTrash(r.Context(), kind, id, albumID, seqPtr)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminTrashRestore(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	kind := r.PathValue("kind")
	id := r.PathValue("id")
	albumID := strings.TrimSpace(r.URL.Query().Get("albumId"))
	seq, hasSeq, ok := queryOptInt(w, r, "seq")
	if !ok {
		return
	}
	if albumID != "" && hasSeq {
		id = albumID + ":" + strconv.Itoa(seq)
		albumID, hasSeq = "", false
	}
	var seqPtr *int
	if hasSeq {
		value := seq
		seqPtr = &value
	}
	trashRel := strings.TrimSpace(r.URL.Query().Get("trashRel"))
	node, err := s.store.RestoreTrash(r.Context(), kind, id, albumID, seqPtr, trashRel)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminTrashPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	pageNum, ok := queryInt(w, r, "pageNum", 1)
	if !ok {
		return
	}
	pageSize, ok := queryInt(w, r, "pageSize", 20)
	if !ok {
		return
	}
	node, err := s.store.TrashPage(r.Context(), r.URL.Query().Get("kind"), r.URL.Query().Get("keyword"), pageNum, pageSize)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminTrashStats(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	node, err := s.store.TrashStats(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminTrashRestoreBody(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing request body")
		return
	}
	var body map[string]any
	if len(strings.TrimSpace(string(raw))) == 0 {
		writeError(w, http.StatusBadRequest, "missing request body")
		return
	}
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	kind := trashBodyString(body, "kind")
	id := trashBodyString(body, "id")
	if kind == "" || id == "" {
		writeError(w, http.StatusBadRequest, "missing kind / id")
		return
	}
	trashRel := trashBodyString(body, "trashRel")
	node, err := s.store.RestoreTrash(r.Context(), kind, id, "", nil, trashRel)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) adminTrashPurge(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	node, err := s.store.PurgeTrash(r.Context(), r.PathValue("kind"), r.PathValue("id"), strings.TrimSpace(r.URL.Query().Get("trashRel")))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

// queryOptInt 读可选整数：缺省或空串返回 has=false；非法值 400。
func queryOptInt(w http.ResponseWriter, r *http.Request, name string) (int, bool, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return 0, false, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad request")
		return 0, false, false
	}
	return value, true, true
}

// trashBodyString 接受字符串与数字，其它类型按空串处理。
func trashBodyString(body map[string]any, key string) string {
	switch value := body[key].(type) {
	case string:
		return strings.TrimSpace(value)
	case float64:
		return strconv.FormatInt(int64(value), 10)
	case json.Number:
		return value.String()
	}
	return ""
}
