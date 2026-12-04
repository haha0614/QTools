package httpapi

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"strings"
	"testing"
)

func TestParseFrameSecond(t *testing.T) {
	cases := []struct {
		in      string
		want    float64
		wantErr string
	}{
		{"", 0, "missing t"},
		{"   ", 0, "missing t"},
		{"abc", 0, "bad t"},
		{"-1", 0, "bad t"},
		{"NaN", 0, "bad t"},
		{"Inf", 0, "bad t"},
		{"0", 0, ""},
		{"3", 3, ""},
		{"3.4", 3.4, ""},
		{" 12 ", 12, ""},
	}
	for _, c := range cases {
		got, err := parseFrameSecond(c.in)
		if c.wantErr != "" {
			if err == nil || err.Error() != c.wantErr {
				t.Fatalf("%q → err=%v，期望 %q", c.in, err, c.wantErr)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("%q → %v,%v，期望 %v", c.in, got, err, c.want)
		}
	}
}

func TestIsPrecise(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want bool
	}{{0, false}, {3, false}, {3.0000001, false}, {3.4, true}, {15.999, true}} {
		if got := isPrecise(c.in); got != c.want {
			t.Fatalf("isPrecise(%v)=%v，期望 %v", c.in, got, c.want)
		}
	}
}

func TestSecondOf(t *testing.T) {
	cases := []struct {
		t    float64
		dur  int
		want int
	}{
		{0, 16, 0},
		{5.9, 16, 5},
		{16, 16, 15}, // t == dur 夹到 dur-1
		{16, -1, 16}, // 片长未知不修正
		{-3, 16, 0},
		{1e6, 16, 15},
	}
	for _, c := range cases {
		if got := secondOf(c.t, c.dur); got != c.want {
			t.Fatalf("secondOf(%v,%d)=%d，期望 %d", c.t, c.dur, got, c.want)
		}
	}
}

func TestSSArg(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{{0, "0"}, {3, "3"}, {3.4, "3.4"}, {6.266666666666667, "6.267"}, {15.9999, "16"}} {
		if got := ssArg(c.in); got != c.want {
			t.Fatalf("ssArg(%v)=%q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestClampFrameWidth(t *testing.T) {
	for _, c := range []struct{ in, want int }{{0, 480}, {-5, 480}, {100, 480}, {480, 480}, {960, 960}, {1280, 1280}, {4000, 1280}} {
		if got := clampFrameWidth(c.in); got != c.want {
			t.Fatalf("clampFrameWidth(%d)=%d，期望 %d", c.in, got, c.want)
		}
	}
}

func TestNormalizeCrop(t *testing.T) {
	ok := map[string]string{
		"":                              "",
		"0.1,0.2,0.3,0.4":               "0.1000,0.2000,0.3000,0.4000",
		"crop=0,0.2281,1,0.5625":        "0.0000,0.2281,1.0000,0.5625",
		"#crop=0.2100,0.1300,0.56,0.56": "0.2100,0.1300,0.5600,0.5600",
	}
	for in, want := range ok {
		got, err := normalizeCrop(in)
		if err != nil || got != want {
			t.Fatalf("normalizeCrop(%q)=%q,%v，期望 %q", in, got, err, want)
		}
	}
	bad := []string{
		"0.1,0.2,0.3",       // 个数不对
		"0.1,0.2,0.3,abc",   // 不是数字
		"0.1,0.2,0.3,1.2",   // 超 0..1
		"0.1,0.1,0.01,0.01", // 宽高小于 2%
		"0.5,0.5,0.6,0.6",   // x+w > 1
		"0.6,0.1,0.5,0.5",   // x+w > 1
	}
	for _, in := range bad {
		if _, err := normalizeCrop(in); err == nil {
			t.Fatalf("normalizeCrop(%q) 应当报错", in)
		}
	}
}

func TestCropJPEGDims(t *testing.T) {
	src := makeJPEG(t, 200, 100)
	out := cropJPEG(src, "0.5000,0.0000,0.5000,1.0000")
	if bytes.Equal(out, src) {
		t.Fatal("裁剪后应当重新编码，不应等于原字节")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("裁剪结果不是合法 jpeg：%v", err)
	}
	if cfg.Width != 100 || cfg.Height != 100 {
		t.Fatalf("裁剪尺寸 %dx%d，期望 100x100", cfg.Width, cfg.Height)
	}
	// 空 crop / 坏字节都要原样返回（降级，不 404）
	if got := cropJPEG(src, ""); !bytes.Equal(got, src) {
		t.Fatal("空 crop 应原样返回")
	}
	if got := cropJPEG([]byte("not a jpeg"), "0,0,1,1"); string(got) != "not a jpeg" {
		t.Fatal("解不开的源应原样返回")
	}
}

func TestFrameArgsMatchJava(t *testing.T) {
	got := strings.Join(frameArgs("/v/x.mp4", "3.4", 960), " ")
	want := "-hide_banner -loglevel error -nostdin -ss 3.4 -i /v/x.mp4 -frames:v 1 -an -sn -vf scale=960:-2 -q:v 5 -f mjpeg pipe:1"
	if got != want {
		t.Fatalf("命令与 Java 不一致：\n got=%s\nwant=%s", got, want)
	}
	// 空 ss 按 0（Java 的 build 也这么兜底）
	if !strings.Contains(strings.Join(frameArgs("/v/x.mp4", "", 480), " "), "-ss 0 ") {
		t.Fatal("空 ss 应按 0")
	}
}

func TestCutImageBounds(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 80))
	sub := cutImage(img, "0.0000,0.0000,1.0000,1.0000")
	if sub == nil || sub.Bounds().Dx() != 100 || sub.Bounds().Dy() != 80 {
		t.Fatalf("整图裁剪尺寸不对：%v", sub.Bounds())
	}
	// x+w=1 时 round 可能溢出 1 像素，必须夹紧
	sub = cutImage(img, "0.9000,0.9000,0.1000,0.1000")
	if sub == nil {
		t.Fatal("右下角裁剪返回 nil")
	}
	if b := sub.Bounds(); b.Dx() < 1 || b.Dy() < 1 {
		t.Fatalf("裁剪尺寸非法：%v", b)
	}
}

func TestFrameLimiter(t *testing.T) {
	l := newFrameLimiter(1)
	if !l.acquire(t.Context()) {
		t.Fatal("第一个名额应当拿到")
	}
	if l.acquire(t.Context()) {
		t.Fatal("名额已满时不应拿到（2 秒后超时）")
	}
	l.release()
	if !l.acquire(t.Context()) {
		t.Fatal("释放后应当能再拿到")
	}
	l.release()

	// 同键去重：refs 归零后从表里消失
	fl := l.lock("k")
	fl.mu.Lock()
	if got := l.lock("k"); got != fl {
		t.Fatal("同键应返回同一把锁")
	}
	fl.mu.Unlock()
	l.unlock("k")
	l.unlock("k")
	if len(l.locks) != 0 {
		t.Fatalf("refs 归零后应清理，实际 %d", len(l.locks))
	}
}

func makeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var _ = math.Round

// 扫描子进程必须拿到 MYSQL_PWD（scan-media.js 的口令优先级：MYSQL_PWD > --secret=），
// 否则 scanArgs 不带 --secret 时会直接报「没给密码」。
func TestScanEnvCarriesMySQLPassword(t *testing.T) {
	r := &scanRunner{cfg: ScanConfig{MySQLPassword: "pw-test", FFmpeg: "ff", FFprobe: "fp", MySQLClient: "my"}}
	env := r.environ()
	want := map[string]bool{"MYSQL_PWD=pw-test": false, "MS_FFMPEG=ff": false, "MS_FFPROBE=fp": false, "MS_MYSQL=my": false}
	for _, kv := range env {
		if _, ok := want[kv]; ok {
			want[kv] = true
		}
	}
	for k, seen := range want {
		if !seen {
			t.Fatalf("子进程环境缺少 %s", k)
		}
	}
	// 没配口令时不要塞一个空的 MYSQL_PWD（会把外部环境里的值覆盖掉）
	r2 := &scanRunner{}
	for _, kv := range r2.environ() {
		if strings.HasPrefix(kv, "MYSQL_PWD=") && kv == "MYSQL_PWD=" {
			t.Fatal("不应写入空的 MYSQL_PWD")
		}
	}
}
