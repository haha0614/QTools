package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// testAssets 用内存 FS 造一个和 dist 同构的树（不依赖真实构建产物）。
func testAssets(t *testing.T) *Assets {
	t.Helper()
	fsys := fstest.MapFS{
		"index.html":              {Data: []byte("<html>spa</html>")},
		"favicon.svg":             {Data: []byte("<svg/>")},
		"assets/index-abc.js":     {Data: []byte("console.log(1)")},
		"assets/index-abc.css":    {Data: []byte("body{}")},
		"media/index.html":        {Data: []byte("<html>legacy</html>")},
		"media/photos.html":       {Data: []byte("<html>photos</html>")},
		"curation/index.html":     {Data: []byte("<html>curation</html>")},
		"curation/full-data.json": {Data: []byte(`{"total":1}`)},
	}
	a, err := newFromFS(fsys, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("newFromFS: %v", err)
	}
	return a
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestRootServesIndex(t *testing.T) {
	a := testAssets(t)
	for _, p := range []string{"/", "/v2", "/v2/photos", "/v2/persons/128", "/nope/xyz"} {
		rec := get(t, a, p)
		if rec.Code != 200 || rec.Body.String() != "<html>spa</html>" {
			t.Fatalf("%s → %d %q，期望 SPA 壳", p, rec.Code, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Fatalf("%s Cache-Control=%q，期望 no-cache", p, cc)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Fatalf("%s Content-Type=%q", p, ct)
		}
	}
}

func TestAssetsLongCache(t *testing.T) {
	a := testAssets(t)
	rec := get(t, a, "/assets/index-abc.js")
	if rec.Code != 200 || rec.Body.String() != "console.log(1)" {
		t.Fatalf("asset → %d %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("asset Cache-Control=%q", cc)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
		t.Fatalf("asset Content-Type=%q", ct)
	}
	if rec.Header().Get("Etag") == "" {
		t.Fatal("asset 没有 ETag")
	}
}

func TestETagRevalidation(t *testing.T) {
	a := testAssets(t)
	first := get(t, a, "/curation/full-data.json")
	etag := first.Header().Get("Etag")
	if etag == "" {
		t.Fatal("没有 ETag")
	}
	req := httptest.NewRequest(http.MethodGet, "/curation/full-data.json", nil)
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("带 If-None-Match → %d，期望 304", rec.Code)
	}
}

func TestDirectoryIndexAndRedirect(t *testing.T) {
	a := testAssets(t)
	// 带尾斜杠：给目录里的 index.html
	rec := get(t, a, "/curation/")
	if rec.Code != 200 || rec.Body.String() != "<html>curation</html>" {
		t.Fatalf("/curation/ → %d %q", rec.Code, rec.Body.String())
	}
	// 不带尾斜杠：301 补斜杠
	rec = get(t, a, "/curation")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/curation/" {
		t.Fatalf("/curation → %d Location=%q", rec.Code, rec.Header().Get("Location"))
	}
}

// /media 与 /media/ 必须回落 SPA 壳（nginx 两个 location 都这么写），
// 但 /media/photos.html 这种确切文件名仍给旧静态页。
func TestMediaFallsBackToSPA(t *testing.T) {
	a := testAssets(t)
	for _, p := range []string{"/media", "/media/", "/media/whatever"} {
		rec := get(t, a, p)
		if rec.Code != 200 || rec.Body.String() != "<html>spa</html>" {
			t.Fatalf("%s → %d %q，期望 SPA 壳", p, rec.Code, rec.Body.String())
		}
	}
	rec := get(t, a, "/media/photos.html")
	if rec.Code != 200 || rec.Body.String() != "<html>photos</html>" {
		t.Fatalf("/media/photos.html → %d %q", rec.Code, rec.Body.String())
	}
}

func TestMissingAssetIs404(t *testing.T) {
	a := testAssets(t)
	for _, p := range []string{"/assets/gone.js", "/x/y.css"} {
		if rec := get(t, a, p); rec.Code != http.StatusNotFound {
			t.Fatalf("%s → %d，期望 404（不能回落 HTML）", p, rec.Code)
		}
	}
}

func TestMethodNotAllowed(t *testing.T) {
	a := testAssets(t)
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v2", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /v2 → %d，期望 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("Allow=%q", allow)
	}
}

func TestFrontRoutes(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("api:" + r.URL.Path))
	})
	front := Front(api, testAssets(t))
	for _, p := range []string{"/api/media/index", "/api", "/healthz"} {
		if got := get(t, front, p).Body.String(); !strings.HasPrefix(got, "api:") {
			t.Fatalf("%s 走了静态：%q", p, got)
		}
	}
	for _, p := range []string{"/", "/v2", "/curation/"} {
		if got := get(t, front, p).Body.String(); strings.HasPrefix(got, "api:") {
			t.Fatalf("%s 走了 API", p)
		}
	}
	// 没前端时原样返回 API handler
	if Front(api, nil) == nil {
		t.Fatal("Front(api,nil) 返回 nil")
	}
}

func TestNoDist(t *testing.T) {
	dir := t.TempDir()
	if _, err := New(dir, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Fatal("空目录应当报 ErrNoDist")
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("有 index.html 仍报错：%v", err)
	}
}
