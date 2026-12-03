package httpapi

// 账号写接口：注册 / 登录 / 登出 / 认领设备。
// 登录失败限流与 Java LoginAttemptGuard 同口径（同 IP + 标识，5 次 / 10 分钟，进程内计数）。

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"qtools/media-server/internal/auth"
	"qtools/media-server/internal/store"
)

type loginAttempt struct {
	start    time.Time
	failures int
}

type loginLimiter struct {
	mu      sync.Mutex
	entries map[string]*loginAttempt
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{entries: map[string]*loginAttempt{}}
}

func (l *loginLimiter) blocked(key string, max int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e == nil {
		return false
	}
	if time.Since(e.start) > window {
		delete(l.entries, key)
		return false
	}
	return e.failures >= max
}

func (l *loginLimiter) fail(key string, window time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e == nil || time.Since(e.start) > window {
		l.entries[key] = &loginAttempt{start: time.Now(), failures: 1}
	} else {
		e.failures++
	}
	if len(l.entries) > 1024 {
		for k, v := range l.entries {
			if time.Since(v.start) > window {
				delete(l.entries, k)
			}
		}
	}
}

func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}

const (
	loginMaxAttempts = 5
	loginWindow      = 10 * time.Minute
)

func clientIP(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	if v := strings.TrimSpace(r.Header.Get("X-Real-IP")); v != "" {
		return v
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	username, _ := body["username"].(string)
	password, _ := body["password"].(string)
	nickname, _ := body["nickname"].(string)
	if raw, ok := body["email"]; ok && raw != nil {
		writeError(w, http.StatusNotImplemented, "邮箱/手机号注册尚未启用，请使用用户名注册")
		return
	}
	if raw, ok := body["phone"]; ok && raw != nil {
		writeError(w, http.StatusNotImplemented, "邮箱/手机号注册尚未启用，请使用用户名注册")
		return
	}
	node, err := s.store.Register(r.Context(), username, strings.TrimSpace(password), nickname, clientIP(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	identifier, _ := body["identifier"].(string)
	password, _ := body["password"].(string)
	identifier = strings.TrimSpace(identifier)
	password = strings.TrimSpace(password)
	if identifier == "" || password == "" {
		writeError(w, http.StatusBadRequest, "用户名和密码不能为空")
		return
	}
	if len([]rune(identifier)) > 128 || len([]rune(password)) > 64 {
		writeError(w, http.StatusBadRequest, "用户名或密码不合法")
		return
	}
	ip := clientIP(r)
	key := ip + "|" + strings.ToLower(identifier)
	if s.limiter.blocked(key, loginMaxAttempts, loginWindow) {
		writeError(w, http.StatusTooManyRequests, "登录失败次数过多，请稍后再试")
		return
	}
	node, err := s.store.Login(r.Context(), s.auth, identifier, password, ip, r.Header.Get("User-Agent"), s.expireDays)
	if err != nil {
		var apiErr *store.Error
		if errors.As(err, &apiErr) {
			if apiErr.Status == http.StatusUnauthorized {
				s.limiter.fail(key, loginWindow)
			}
			if apiErr.Status == http.StatusForbidden {
				// 密码正确、只是没过审核：不计失败，避免 429 盖住真正的原因
				s.limiter.reset(key)
			}
		}
		s.fail(w, err)
		return
	}
	s.limiter.reset(key)
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	token := auth.BearerToken(r.Header.Get("Authorization"))
	userID, jti := s.store.AuthenticateSession(r.Context(), s.auth, token)
	if userID <= 0 {
		writeError(w, http.StatusUnauthorized, "未登录或登录已过期")
		return
	}
	node, err := s.store.Logout(r.Context(), jti)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) claim(w http.ResponseWriter, r *http.Request) {
	token := auth.BearerToken(r.Header.Get("Authorization"))
	userID := s.store.Authenticate(r.Context(), s.auth, token)
	if userID <= 0 {
		writeError(w, http.StatusUnauthorized, "未登录或登录已过期")
		return
	}
	body, err := readObject(r, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	ownerKey, _ := body["ownerKey"].(string)
	node, err := s.store.ClaimOwner(r.Context(), userID, ownerKey)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}
