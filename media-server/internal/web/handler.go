package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Assets 是构建期算好的静态资源表：一次遍历拿到大小、类型与 ETag，
// 请求时只做 map 查表，不用每次 fs.Stat。
type Assets struct {
	fsys   fs.FS
	files  map[string]asset // 键是相对 dist 的路径（"assets/x.js"）
	source string           // "embedded" 或 -web-dir 的绝对路径
	log    *slog.Logger
}

type asset struct {
	size  int64
	etag  string
	ctype string
}

// New 准备静态资源。dir 为空用嵌入的 dist；否则读磁盘目录。
// 没有 index.html 时返回 ErrNoDist（调用方降级成只提供 API，不要直接退出）。
func New(dir string, log *slog.Logger) (*Assets, error) {
	var fsys fs.FS
	if dir == "" {
		if fsys = embeddedFS(); fsys == nil {
			return nil, ErrNoDist
		}
		return newFromFS(fsys, "embedded", log)
	}
	abs, err := absPath(dir)
	if err != nil {
		return nil, err
	}
	fsys = os.DirFS(abs)
	if _, err := fs.Stat(fsys, "index.html"); err != nil {
		return nil, fmt.Errorf("%w：%s 里没有 index.html", ErrNoDist, abs)
	}
	return newFromFS(fsys, abs, log)
}

// newFromFS 遍历一遍文件树，算好大小 / 类型 / ETag。
func newFromFS(fsys fs.FS, source string, log *slog.Logger) (*Assets, error) {
	a := &Assets{fsys: fsys, files: map[string]asset{}, source: source, log: log}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		a.files[p] = asset{size: int64(len(data)), etag: `"` + hex.EncodeToString(sum[:8]) + `"`, ctype: contentType(p)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return a, nil
}

// Source 报告资源来自哪里（日志用）。
func (a *Assets) Source() string { return a.source }

// Count 是文件数（日志用）。
func (a *Assets) Count() int { return len(a.files) }

// Paths 返回全部文件路径（升序；对账脚本 / 测试用）。
func (a *Assets) Paths() []string {
	out := make([]string, 0, len(a.files))
	for p := range a.files {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// ServeHTTP 的口径见包注释。
func (a *Assets) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	raw := r.URL.Path
	trailing := strings.HasSuffix(raw, "/")
	clean := path.Clean(raw)
	key := strings.TrimPrefix(clean, "/")

	// 根路径与 /media 族：一律 SPA 壳（nginx 里 /media 与 /media/ 都回落根 index.html）
	if clean == "/" || clean == "/media" || strings.HasPrefix(clean, "/media/") {
		if e, ok := a.files[key]; ok {
			a.serveFile(w, r, key, e)
			return
		}
		a.serveIndex(w, r)
		return
	}

	// 真实文件优先
	if e, ok := a.files[key]; ok {
		a.serveFile(w, r, key, e)
		return
	}
	// 目录：有尾斜杠给目录里的 index.html，没有就 301 补斜杠（与 nginx 一致）
	if e, ok := a.files[key+"/index.html"]; ok {
		if trailing {
			a.serveFile(w, r, key+"/index.html", e)
			return
		}
		target := raw + "/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusMovedPermanently)
		return
	}
	// 带扩展名却没命中：404，别把 HTML 当资源发出去
	if path.Ext(clean) != "" {
		http.NotFound(w, r)
		return
	}
	a.serveIndex(w, r)
}

func (a *Assets) serveIndex(w http.ResponseWriter, r *http.Request) {
	e, ok := a.files["index.html"]
	if !ok { // New 已经保证存在，这里只是兜底
		http.NotFound(w, r)
		return
	}
	a.serveFile(w, r, "index.html", e)
}

func (a *Assets) serveFile(w http.ResponseWriter, r *http.Request, name string, e asset) {
	data, err := fs.ReadFile(a.fsys, name)
	if err != nil {
		// -web-dir 模式下文件可能被前端构建清掉了
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", e.ctype)
	h.Set("Etag", e.etag)
	h.Set("Cache-Control", cacheControl(name))
	// modtime 传零值：嵌入的资源没有真实 mtime，别伪造 Last-Modified；
	// 条件请求走 ETag（ServeContent 会用上面设的 Etag 处理 If-None-Match）。
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

// cacheControl：带 hash 的构建产物长缓存，其余每次回源校验（命中 304 很便宜）。
func cacheControl(name string) string {
	if strings.HasPrefix(name, "assets/") {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
}

var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".htm":         "text/html; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".json":        "application/json; charset=utf-8",
	".map":         "application/json; charset=utf-8",
	".txt":         "text/plain; charset=utf-8",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".jpg":         "image/jpeg",
	".jpeg":        "image/jpeg",
	".webp":        "image/webp",
	".gif":         "image/gif",
	".ico":         "image/x-icon",
	".woff":        "font/woff",
	".woff2":       "font/woff2",
	".ttf":         "font/ttf",
	".otf":         "font/otf",
	".eot":         "application/vnd.ms-fontobject",
	".wasm":        "application/wasm",
	".webmanifest": "application/manifest+json",
}

func contentType(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if t, ok := contentTypes[ext]; ok {
		return t
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return "application/octet-stream"
}

// Front 把 API 与前端合成一个 handler：/api/ 与 /healthz 走 API，其余走静态。
// static 为 nil 时原样返回 api（没嵌入前端时行为与之前完全一致）。
func Front(api, static http.Handler) http.Handler {
	if static == nil {
		return api
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/healthz" || p == "/api" || strings.HasPrefix(p, "/api/") {
			api.ServeHTTP(w, r)
			return
		}
		static.ServeHTTP(w, r)
	})
}

func absPath(dir string) (string, error) {
	return filepath.Abs(dir)
}
