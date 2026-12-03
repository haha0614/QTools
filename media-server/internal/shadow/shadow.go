// Package shadow 是 phase 4.2 的影子双读：目录类的 GET 请求先由正主（MySQL）正常处理并缓存应答，
// 再把同一个请求交给镜像实例（SQLite）重放一遍，比较两边的状态码与 JSON。
//
// 对外的应答始终来自正主，所以这个阶段不改变任何对外行为；差异只进日志和计数（GET /healthz 里带一份）。
// 比的是最终 JSON 而不是 SQL 行：MySQL 的 DECIMAL 是 "7551.60"、SQLite 读出来是 7551.6，
// 只有走到序列化这一步才看得出来输出有没有变。
package shadow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Stats 是影子比对的累计计数。
type Stats struct {
	Requests int64 // 重放过的请求数
	Same     int64 // 状态码与 JSON 都一致
	Diffs    int64 // 应答不一致
	Errors   int64 // 镜像那边出错（5xx 或状态码不同）
	NonJSON  int64 // 应答不是 JSON（没比）
	Skipped  int64 // 没重放的 GET（跳过名单）
}

// Handler 包住正主 handler。
type Handler struct {
	primary http.Handler
	mirror  http.Handler
	log     *slog.Logger
	timeout time.Duration
	stats   [6]atomic.Int64
	// 同一路径（去掉 id）的差异只告警一次，避免刷屏
	mu       sync.Mutex
	warned   map[string]bool
	ignore   func(path string, v any)
	skipPath func(path string) bool
}

var current atomic.Pointer[Handler]

// DefaultSkip 列出不做影子比对的 GET：二进制文件流（由 cmp-files 脚本对比）、
// 用户数据与账号（表不在镜像里，走了也是两边都读 MySQL）、扫描任务。
var DefaultSkip = []string{
	"/healthz",
	"/api/media/file", "/api/media/thumb/", "/api/media/preview/", "/api/media/sprite/",
	"/api/media/user", "/api/media/me", "/api/media/fav", "/api/media/recent", "/api/media/filters",
	"/api/media/playlists", "/api/media/playlist/", "/api/media/edit-policy",
	"/api/media/admin/scan",
}

// New 构造影子 handler。mirror 是「同一个 Server 换成镜像数据源」的另一个实例。
func New(primary, mirror http.Handler, log *slog.Logger) *Handler {
	h := &Handler{
		primary:  primary,
		mirror:   mirror,
		log:      log,
		timeout:  15 * time.Second,
		warned:   map[string]bool{},
		ignore:   func(path string, v any) {},
		skipPath: func(path string) bool { return hasAnyPrefix(path, DefaultSkip) },
	}
	current.Store(h)
	return h
}

// IgnoreKey 让比对忽略某个路径下 JSON 顶层的某个键（例如 /api/media/index 的 built：两边各自构建索引，时间必然不同）。
func (h *Handler) IgnoreKey(path, key string) {
	prev := h.ignore
	h.ignore = func(p string, v any) {
		prev(p, v)
		if p == path {
			if m, ok := v.(map[string]any); ok {
				delete(m, key)
			}
		}
	}
}

// Snapshot 返回当前影子计数（供 /healthz 输出）；没启用影子时返回 nil。
func Snapshot() *Stats {
	h := current.Load()
	if h == nil {
		return nil
	}
	return &Stats{Requests: h.stats[0].Load(), Same: h.stats[1].Load(), Diffs: h.stats[2].Load(), Errors: h.stats[3].Load(), NonJSON: h.stats[4].Load(), Skipped: h.stats[5].Load()}
}

func hasAnyPrefix(path string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// bufferWriter 收集正主的应答。
type bufferWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *bufferWriter) Header() http.Header { return w.header }
func (w *bufferWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}
func (w *bufferWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(b)
}

// ServeHTTP 见包注释。
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || h.skipPath(r.URL.Path) {
		if r.Method == http.MethodGet {
			h.stats[5].Add(1)
		}
		h.primary.ServeHTTP(w, r)
		return
	}
	cap := &bufferWriter{header: http.Header{}}
	h.primary.ServeHTTP(cap, r)
	if cap.status == 0 {
		cap.status = http.StatusOK
	}
	// 正主（ServeMux）已经给这个请求标上了匹配到的路由模式；同类请求（同一个模式）的差异只告警一次
	pattern := r.Pattern
	if pattern == "" {
		pattern = r.URL.Path
	}
	defer func() {
		for k, vv := range cap.header {
			w.Header()[k] = vv
		}
		w.WriteHeader(cap.status)
		_, _ = w.Write(cap.body.Bytes())
	}()

	// ---- 影子重放：出任何问题都只计数，不影响上面的应答 ----
	h.stats[0].Add(1)
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	req := r.Clone(ctx)
	req.Body = http.NoBody
	req.ContentLength = 0
	rec := httptest.NewRecorder()
	func() {
		defer func() {
			if p := recover(); p != nil {
				h.stats[3].Add(1)
				h.warn(pattern, r.URL.Path, fmt.Sprintf("镜像实例 panic：%v", p), "", "")
			}
		}()
		h.mirror.ServeHTTP(rec, req)
	}()
	mirrorBody := rec.Body.Bytes()
	if rec.Code != cap.status {
		h.stats[3].Add(1)
		h.warn(pattern, r.URL.Path, "状态码不同", statusLine(cap.status, cap.body.Bytes()), statusLine(rec.Code, mirrorBody))
		return
	}
	if !isJSON(cap.header.Get("Content-Type")) {
		h.stats[4].Add(1)
		return
	}
	var a, b any
	decA := json.NewDecoder(bytes.NewReader(cap.body.Bytes()))
	decA.UseNumber()
	if err := decA.Decode(&a); err != nil {
		h.stats[4].Add(1)
		return
	}
	decB := json.NewDecoder(bytes.NewReader(mirrorBody))
	decB.UseNumber()
	if err := decB.Decode(&b); err != nil {
		h.stats[2].Add(1)
		h.warn(pattern, r.URL.Path, "镜像应答不是合法 JSON", statusLine(cap.status, cap.body.Bytes()), statusLine(rec.Code, mirrorBody))
		return
	}
	h.ignore(r.URL.Path, a)
	h.ignore(r.URL.Path, b)
	if where, av, bv, ok := firstDiff("", a, b); !ok {
		h.stats[2].Add(1)
		h.warn(pattern, r.URL.Path, "JSON 不同 @ "+where, fmt.Sprint(av), fmt.Sprint(bv))
		return
	}
	h.stats[1].Add(1)
}

func isJSON(contentType string) bool {
	return strings.Contains(strings.ToLower(contentType), "json")
}

func statusLine(code int, body []byte) string {
	s := strconv.Itoa(code) + " " + truncate(strings.ReplaceAll(string(body), "\n", " "), 300)
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// warn：同一个路由模式 + 同一种差异只告警一次，避免刷屏（计数不受影响）。
func (h *Handler) warn(pattern, path, msg, primary, mirror string) {
	key := pattern + " " + msg
	h.mu.Lock()
	fresh := !h.warned[key]
	if fresh {
		h.warned[key] = true
	}
	h.mu.Unlock()
	if fresh {
		h.log.Warn("shadow diff", "pattern", pattern, "path", path, "why", msg, "mysql", primary, "sqlite", mirror)
	}
}

// firstDiff 深比较两个 JSON 值，返回第一处差异的路径与两边的值；ok=true 表示完全一致。
func firstDiff(path string, a, b any) (where string, av, bv any, ok bool) {
	switch x := a.(type) {
	case map[string]any:
		y, fine := b.(map[string]any)
		if !fine {
			return path, a, b, false
		}
		if len(x) != len(y) {
			return path, "keys " + strings.Join(sortedKeys(x), ","), "keys " + strings.Join(sortedKeys(y), ","), false
		}
		for _, k := range sortedKeys(x) {
			bv, has := y[k]
			if !has {
				return path + "/" + k, x[k], "<missing>", false
			}
			if where, av, bv, ok := firstDiff(path+"/"+k, x[k], bv); !ok {
				return where, av, bv, false
			}
		}
		return "", nil, nil, true
	case []any:
		y, fine := b.([]any)
		if !fine || len(x) != len(y) {
			return path, lengthOf(a), lengthOf(b), false
		}
		for i := range x {
			if where, av, bv, ok := firstDiff(path+"["+strconv.Itoa(i)+"]", x[i], y[i]); !ok {
				return where, av, bv, false
			}
		}
		return "", nil, nil, true
	case json.Number, string, bool, nil:
		if fmt.Sprint(a) == fmt.Sprint(b) {
			return "", nil, nil, true
		}
		return path, a, b, false
	default:
		if fmt.Sprint(a) == fmt.Sprint(b) {
			return "", nil, nil, true
		}
		return path, a, b, false
	}
}

func lengthOf(v any) any {
	if l, ok := v.([]any); ok {
		return "len " + strconv.Itoa(len(l))
	}
	return v
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
