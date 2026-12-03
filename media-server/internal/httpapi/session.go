package httpapi

// 请求级身份：Authorization（app token）→ userId；X-Ms-Owner / ms_owner → 设备键；
// 两者合成 owner_key（登录态 u:<id>，匿名态设备键）。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"qtools/media-server/internal/auth"
	"qtools/media-server/internal/store"
)

func (s *Server) resolveSession(w http.ResponseWriter, r *http.Request) (*store.OwnerSession, bool) {
	token := auth.BearerToken(r.Header.Get("Authorization"))
	userID := s.store.Authenticate(r.Context(), s.auth, token)
	cookieKey := ""
	if c, err := r.Cookie("ms_owner"); err == nil {
		cookieKey = c.Value
	}
	session, err := s.store.ResolveOwner(r.Context(), r.Header.Get("X-Ms-Owner"), cookieKey, userID)
	if err != nil {
		s.fail(w, err)
		return nil, false
	}
	if session.DeviceKey != cookieKey {
		http.SetCookie(w, &http.Cookie{
			Name:     "ms_owner",
			Value:    session.DeviceKey,
			Path:     "/",
			MaxAge:   365 * 24 * 3600,
			SameSite: http.SameSiteLaxMode,
		})
	}
	return session, true
}

// readObject 解析 JSON 对象；bodyRequired=false 时缺 body 返回空 map（与 Java 的 fav/recent 同口径）。
func readObject(r *http.Request, bodyRequired bool) (map[string]any, error) {
	var m map[string]any
	err := json.NewDecoder(r.Body).Decode(&m)
	if errors.Is(err, io.EOF) {
		if bodyRequired {
			return nil, store.ErrBadRequest
		}
		return map[string]any{}, nil
	}
	if err != nil || m == nil {
		return nil, store.ErrBadRequest
	}
	return m, nil
}

// bodyString：body 优先，其次 query 参数（与 Java MediaUserController.param 同口径）。
func bodyString(body map[string]any, r *http.Request, name string) string {
	if body != nil {
		if v, ok := body[name]; ok && v != nil {
			text := strings.TrimSpace(fmt.Sprint(v))
			if text != "" {
				return text
			}
		}
	}
	return strings.TrimSpace(r.URL.Query().Get(name))
}

// bodySeq：body 的 seq / i 优先，其次 query；非整数返回 nil。
func bodySeq(body map[string]any, r *http.Request) *int {
	var raw any
	if body != nil {
		if v, ok := body["seq"]; ok {
			raw = v
		} else if v, ok := body["i"]; ok {
			raw = v
		}
	}
	if raw == nil {
		for _, name := range []string{"seq", "i"} {
			if text := strings.TrimSpace(r.URL.Query().Get(name)); text != "" {
				raw = text
				break
			}
		}
	}
	return intOf(raw)
}

func bodyFloat(body map[string]any, r *http.Request, name string) *float64 {
	var raw any
	if body != nil {
		raw = body[name]
	}
	if raw == nil {
		text := strings.TrimSpace(r.URL.Query().Get(name))
		if text == "" {
			return nil
		}
		raw = text
	}
	switch v := raw.(type) {
	case float64:
		return &v
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return &f
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return &f
		}
	}
	return nil
}

func intOf(value any) *int {
	switch v := value.(type) {
	case nil:
		return nil
	case float64:
		if v != float64(int(v)) {
			return nil
		}
		n := int(v)
		return &n
	case json.Number:
		if n, err := v.Int64(); err == nil {
			i := int(n)
			return &i
		}
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return nil
		}
		return &n
	}
	return nil
}

// bodyStringSlice：接受数组或单值；缺失返回 (nil,false)。
func bodyStringSlice(body map[string]any, name string) ([]string, bool, error) {
	raw, ok := body[name]
	if !ok || raw == nil {
		return nil, false, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, true, store.ErrBadRequest
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		text, ok := item.(string)
		if !ok {
			return nil, true, store.ErrBadRequest
		}
		out = append(out, text)
	}
	return out, true, nil
}
