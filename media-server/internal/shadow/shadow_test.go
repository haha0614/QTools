package shadow

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func jsonHandler(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json;charset=utf-8")
		_, _ = w.Write([]byte(body))
	})
}

func withStatus(next http.Handler, code int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		next.ServeHTTP(w, r)
	})
}

func TestFirstDiff(t *testing.T) {
	decode := func(s string) any {
		var v any
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if _, _, _, ok := firstDiff("", decode(`{"a":[1,2,{"x":"y"}],"b":null}`), decode(`{"b":null,"a":[1,2,{"x":"y"}]}`)); !ok {
		t.Fatal("键顺序不同不该算差异")
	}
	// 数字按字面比：7551.6 与 7551.60 是不同的输出（这正是要抓的 DECIMAL 格式变化）
	where, _, _, ok := firstDiff("", decode(`{"dur":7551.60}`), decode(`{"dur":7551.6}`))
	if ok || where != "/dur" {
		t.Fatalf("数字字面不同应报差异，got ok=%v where=%q", ok, where)
	}
	where, _, _, ok = firstDiff("", decode(`[1,2]`), decode(`[1,2,3]`))
	if ok || where != "" {
		t.Fatalf("数组长度不同应报差异，got %q", where)
	}
	where, _, _, ok = firstDiff("", decode(`{"a":1}`), decode(`{"a":1,"b":2}`))
	if ok || where != "" {
		t.Fatalf("键集合不同应报差异，got %q", where)
	}
	if _, _, _, ok := firstDiff("", decode(`"s"`), decode(`"s"`)); !ok {
		t.Fatal("相同字符串应一致")
	}
}

func TestServeHTTPComparesAndPassesPrimaryThrough(t *testing.T) {
	log := slog.New(slog.NewTextHandler(&strings.Builder{}, nil))
	calls := 0
	primary := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-From", "primary")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"a","n":1}`))
	})
	mirrorCalls := 0
	mirror := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mirrorCalls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"n":1,"id":"a"}`))
	})
	h := New(primary, mirror, log)
	defer resetForTest()
	req := httptest.NewRequest(http.MethodGet, "/api/media/video/a", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || rec.Body.String() != `{"id":"a","n":1}` || rec.Header().Get("X-From") != "primary" {
		t.Fatalf("对外应答必须原样来自正主，got %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	if calls != 1 || mirrorCalls != 1 {
		t.Fatalf("calls=%d mirrorCalls=%d", calls, mirrorCalls)
	}
	if st := Snapshot(); st.Requests != 1 || st.Same != 1 || st.Diffs != 0 || st.Errors != 0 {
		t.Fatalf("stats = %+v", st)
	}

	// 有差异：应答仍是正主的，计数 +1
	mirror2 := http.Handler(jsonHandler(`{"n":2}`))
	mirror2 = withStatus(mirror2, http.StatusCreated)
	h2 := New(primary, mirror2, log)
	h2.IgnoreKey("/api/media/index", "built")
	rec2 := httptest.NewRecorder()
	h2.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/media/video/a", nil))
	if rec2.Body.String() != `{"id":"a","n":1}` {
		t.Fatalf("有差异时对外应答仍应是正主的，got %q", rec2.Body.String())
	}
	if st := Snapshot(); st.Diffs != 1 {
		t.Fatalf("diffs = %d", st.Diffs)
	}

	// 跳过名单：不重放
	h3 := New(primary, mirror, log)
	rec3 := httptest.NewRecorder()
	h3.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/api/media/fav/list", nil))
	if st := Snapshot(); st.Skipped != 1 {
		t.Fatalf("skipped = %d", st.Skipped)
	}
	// 非 GET：不重放
	rec4 := httptest.NewRecorder()
	h3.ServeHTTP(rec4, httptest.NewRequest(http.MethodPost, "/api/media/fav", nil))
	if st := Snapshot(); st.Requests != 0 {
		t.Fatalf("POST 不应重放，requests=%d", st.Requests)
	}
}

func TestIgnoreKey(t *testing.T) {
	log := slog.New(slog.NewTextHandler(&strings.Builder{}, nil))
	defer resetForTest()
	primary := jsonHandler(`{"built":"10:00","videos":[1]}`)
	mirror := jsonHandler(`{"built":"10:01","videos":[1]}`)
	h := New(primary, mirror, log)
	h.IgnoreKey("/api/media/index", "built")
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/media/index", nil))
	if st := Snapshot(); st.Same != 1 || st.Diffs != 0 {
		t.Fatalf("built 应被忽略，stats=%+v", st)
	}
}

func resetForTest() { current.Store(nil) }
