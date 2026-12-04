package httpapi

// 视频实时取帧：GET /api/media/frame/{id}?t=<秒>[&w=<宽>][&crop=x,y,w,h]
//
// 口径对齐 Java 的 MediaFileController#frame + MediaFrameServiceImpl + MediaFrameCommand：
//   - 整秒 t：按 <thumbs>/frames/<content_hash>/<秒>.jpg 永久缓存（命中不启 ffmpeg），响应 immutable；
//   - 带小数 t（精确取帧）：不读不写缓存，响应 no-store；
//   - w 只影响 ffmpeg 的 scale，夹到 [480, 1280]，缺省/非法按 480；
//   - crop 是四个 0..1 比例，取到帧后在内存里裁一刀再按 0.9 质量重编码（不落盘）。
//
// 与 Java 唯一的字节差异在 crop 分支：Java 用 ImageIO 0.9 重编码，Go 用 image/jpeg 质量 90，
// 两者编码器不同，尺寸与画面一致、字节不同；不裁剪的分支直接透传 ffmpeg 输出，逐字节相同。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"qtools/media-server/internal/store"
)

const (
	frameWidth       = 480  // 默认输出宽度
	frameMinWidth    = 480  // 请求宽度下限
	frameMaxWidth    = 1280 // 请求宽度上限
	frameJPEGQuality = 5    // ffmpeg -q:v（2 最好 / 31 最差）
	frameCropWidth   = 960  // 裁头像时按 960 宽取（P6.07：480 裁出来再放大一样糊）
	frameCropQuality = 90   // 裁剪后重编码质量（对齐 Java 的 0.9f）

	frameTimeout   = 20 * time.Second // 单帧解码硬超时
	frameQueueWait = 2 * time.Second  // 等并发名额的时长，超时 429
)

func (s *Server) frame(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	raw, err := parseFrameSecond(q.Get("t"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	crop, err := normalizeCrop(q.Get("crop"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	src, err := s.store.FrameSourceOf(r.Context(), r.PathValue("id"))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if src.Rel == "" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	dur := int(math.Floor(src.Dur))
	if dur > 0 && raw > float64(dur) {
		writeError(w, http.StatusBadRequest, "t 越界：应在 [0, "+strconv.Itoa(dur)+"] 秒内")
		return
	}

	// 精确取帧：不落缓存
	if isPrecise(raw) {
		data, err := s.grabFrame(r.Context(), src, ssArg(raw), clampFrameWidth(parseFrameWidth(q.Get("w"))))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeFrame(w, cropJPEG(data, crop), "no-store")
		return
	}

	sec := secondOf(raw, dur)
	var data []byte
	if crop != "" {
		// 裁头像：先按 960 宽取一张（不落盘），再在内存里裁
		data, err = s.grabFrame(r.Context(), src, strconv.Itoa(sec), frameCropWidth)
	} else {
		data, err = s.cachedFrame(r.Context(), src, sec)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeFrame(w, cropJPEG(data, crop), "public, max-age=31536000, immutable")
}

// cachedFrame 整秒取帧：先看 <thumbs>/frames/<bucket>/<秒>.jpg，命中直接返回（不启 ffmpeg、不校验源文件）。
func (s *Server) cachedFrame(ctx context.Context, src *store.FrameSource, sec int) ([]byte, error) {
	cache := s.store.FrameCachePath(src.ID, src.ContentHash, sec)
	if data, err := os.ReadFile(cache); err == nil && len(data) > 0 {
		return data, nil
	}

	fl := s.frames.lock(cache)
	fl.mu.Lock()
	defer func() {
		fl.mu.Unlock()
		s.frames.unlock(cache)
	}()
	// 双检：等锁期间别人可能已经把这帧生成好了
	if data, err := os.ReadFile(cache); err == nil && len(data) > 0 {
		return data, nil
	}

	data, err := s.grabFrame(ctx, src, strconv.Itoa(sec), frameWidth)
	if err != nil {
		return nil, err
	}
	writeFrameCache(cache, data)
	return data, nil
}

// grabFrame 调 ffmpeg 解一帧。失败口径同 Java：环境问题 503，解码不出片 404。
func (s *Server) grabFrame(ctx context.Context, src *store.FrameSource, ssArg string, width int) ([]byte, error) {
	ffmpeg := strings.TrimSpace(s.ffmpeg)
	if ffmpeg == "" {
		return nil, &store.Error{Status: http.StatusServiceUnavailable, Msg: "ffmpeg 不可用，无法取帧（请配置 qtools.media.ffmpeg / QTOOLS_MEDIA_FFMPEG）"}
	}
	if st, err := os.Stat(ffmpeg); err != nil || st.IsDir() {
		return nil, &store.Error{Status: http.StatusServiceUnavailable, Msg: "ffmpeg 不可用，无法取帧（请配置 qtools.media.ffmpeg / QTOOLS_MEDIA_FFMPEG）"}
	}

	source, err := s.store.ResolveMedia(ctx, src.Rel, src.RootID)
	if err != nil {
		return nil, err
	}

	if !s.frames.acquire(ctx) {
		return nil, &store.Error{Status: http.StatusTooManyRequests, Msg: "取帧忙，请稍后再试"}
	}
	defer s.frames.release()

	runCtx, cancel := context.WithTimeout(ctx, frameTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, ffmpeg, frameArgs(source, ssArg, width)...)
	var out bytes.Buffer
	var errTail tailBuffer
	cmd.Stdout = &out
	cmd.Stderr = &errTail

	err = cmd.Run()
	if runCtx.Err() == context.DeadlineExceeded {
		s.log.Warn("取帧超时", "id", src.ID, "t", ssArg)
		return nil, &store.Error{Status: http.StatusNotFound, Msg: "frame timeout"}
	}
	if err != nil || out.Len() == 0 {
		s.log.Warn("取帧失败", "id", src.ID, "t", ssArg, "err", err, "bytes", out.Len(), "stderr", errTail.String())
		return nil, &store.Error{Status: http.StatusNotFound, Msg: "no frame at " + ssArg + "s"}
	}
	return out.Bytes(), nil
}

// frameArgs 与 MediaFrameCommand.build 逐字对齐（顺序也一样，便于拿两边命令行直接 diff）。
func frameArgs(source, ssArg string, width int) []string {
	if strings.TrimSpace(ssArg) == "" {
		ssArg = "0"
	}
	return []string{
		"-hide_banner",
		"-loglevel", "error",
		// 服务端进程的 stdin 不是终端：不加 -nostdin 时 ffmpeg 可能读走字节并卡住
		"-nostdin",
		// 输入定位：-ss 必须在 -i 之前，否则整片从头解码
		"-ss", strings.TrimSpace(ssArg),
		"-i", source,
		"-frames:v", "1",
		"-an", "-sn",
		"-vf", "scale=" + strconv.Itoa(width) + ":-2",
		"-q:v", strconv.Itoa(frameJPEGQuality),
		"-f", "mjpeg",
		"pipe:1",
	}
}

// writeFrameCache 先写同目录临时文件再改名，避免并发读到半张图；写不进去只影响下次命中。
func writeFrameCache(path string, data []byte) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".frame-*.jpg")
	if err != nil {
		return
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
	}
}

func writeFrame(w http.ResponseWriter, data []byte, cacheControl string) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// ---------- 参数解析（与 Java 的 parseSecond / parseWidth / isPrecise / secondOf / ssArgOf 对齐） ----------

func parseFrameSecond(t string) (float64, error) {
	if strings.TrimSpace(t) == "" {
		return 0, errors.New("missing t")
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, errors.New("bad t")
	}
	return v, nil
}

func parseFrameWidth(w string) int {
	if strings.TrimSpace(w) == "" {
		return 0
	}
	v, err := strconv.Atoi(strings.TrimSpace(w))
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

func clampFrameWidth(width int) int {
	if width <= 0 {
		return frameWidth
	}
	if width < frameMinWidth {
		return frameMinWidth
	}
	if width > frameMaxWidth {
		return frameMaxWidth
	}
	return width
}

// isPrecise：t 带小数 = 精确取帧；1e-6 以下是浮点噪声，仍按整秒口径走缓存。
func isPrecise(t float64) bool {
	return math.Abs(t-math.Round(t)) > 1e-6
}

// secondOf：请求时刻 → 缓存键整秒；t == dur 时夹到 dur-1（-ss dur 已越过最后一帧）。
func secondOf(t float64, dur int) int {
	sec := int(math.Floor(math.Max(0, t)))
	if dur > 0 && sec >= dur {
		sec = dur - 1
	}
	if sec < 0 {
		sec = 0
	}
	return sec
}

// ssArg：-ss 实参，保留到毫秒；整数形态与 Java 的 Long.toString 一致。
func ssArg(t float64) string {
	s := math.Max(0, math.Round(t*1000)/1000)
	if s == math.Round(s) {
		return strconv.FormatInt(int64(s), 10)
	}
	return strconv.FormatFloat(s, 'f', -1, 64)
}

// ---------- 裁剪（MediaAvatarCrop.normalize / cropJpeg 的 Go 版） ----------

const (
	cropMinRatio = 0.02
	cropParts    = 4
)

func normalizeCrop(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", nil
	}
	if strings.HasPrefix(text, "#") {
		text = strings.TrimSpace(text[1:])
	}
	if len(text) >= 5 && strings.EqualFold(text[:5], "crop=") {
		text = strings.TrimSpace(text[5:])
	}
	parts := strings.Split(text, ",")
	if len(parts) != cropParts {
		return "", fmt.Errorf("crop 必须是 x,y,w,h 四个 0..1 的比例，本次: %s", raw)
	}
	var v [cropParts]float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", fmt.Errorf("crop 第 %d 个值不是数字: %s", i+1, p)
		}
		if !(f >= 0 && f <= 1) {
			return "", fmt.Errorf("crop 每个值都必须在 0..1 之间，本次第 %d 个是 %s", i+1, p)
		}
		v[i] = f
	}
	if v[2] < cropMinRatio || v[3] < cropMinRatio {
		return "", fmt.Errorf("crop 的宽高至少要占 %d%%", int(cropMinRatio*100))
	}
	if v[0]+v[2] > 1.0001 || v[1]+v[3] > 1.0001 {
		return "", fmt.Errorf("crop 超出图片边界（x+w 或 y+h 大于 1）: %s", raw)
	}
	return fmt.Sprintf("%.4f,%.4f,%.4f,%.4f", v[0], v[1], v[2], v[3]), nil
}

// cropJPEG 按归一化比例裁一刀再重编码；裁不了就退回原图（与 Java 的降级一致）。
func cropJPEG(src []byte, crop string) []byte {
	if len(src) == 0 || crop == "" {
		return src
	}
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return src
	}
	sub := cutImage(img, crop)
	if sub == nil {
		return src
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, sub, &jpeg.Options{Quality: frameCropQuality}); err != nil {
		return src
	}
	return buf.Bytes()
}

func cutImage(img image.Image, crop string) image.Image {
	parts := strings.Split(crop, ",")
	if len(parts) != cropParts {
		return nil
	}
	var v [cropParts]float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return nil
		}
		v[i] = f
	}
	b := img.Bounds()
	maxW, maxH := b.Dx(), b.Dy()
	if maxW <= 0 || maxH <= 0 {
		return nil
	}
	sx := clampInt(int(math.Round(v[0]*float64(maxW))), 0, maxW-1)
	sy := clampInt(int(math.Round(v[1]*float64(maxH))), 0, maxH-1)
	sw := clampInt(int(math.Round(v[2]*float64(maxW))), 1, maxW-sx)
	sh := clampInt(int(math.Round(v[3]*float64(maxH))), 1, maxH-sy)
	rect := image.Rect(b.Min.X+sx, b.Min.Y+sy, b.Min.X+sx+sw, b.Min.Y+sy+sh)

	// 大多数解码结果是 *image.YCbCr，SubImage 不复制像素
	if si, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	}); ok {
		return si.SubImage(rect)
	}
	dst := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(dst, dst.Bounds(), img, image.Pt(b.Min.X+sx, b.Min.Y+sy), draw.Src)
	return dst
}

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

// ---------- 并发控制：同键去重 + 全局名额（qtools.media.maxFrame，默认 4） ----------

type frameLimiter struct {
	permits chan struct{}
	mu      sync.Mutex
	locks   map[string]*frameLock
}

type frameLock struct {
	mu   sync.Mutex
	refs int
}

func newFrameLimiter(n int) *frameLimiter {
	if n <= 0 {
		n = 4
	}
	return &frameLimiter{permits: make(chan struct{}, n), locks: map[string]*frameLock{}}
}

func (l *frameLimiter) acquire(ctx context.Context) bool {
	timer := time.NewTimer(frameQueueWait)
	defer timer.Stop()
	select {
	case l.permits <- struct{}{}:
		return true
	case <-timer.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func (l *frameLimiter) release() { <-l.permits }

func (l *frameLimiter) lock(key string) *frameLock {
	l.mu.Lock()
	defer l.mu.Unlock()
	fl, ok := l.locks[key]
	if !ok {
		fl = &frameLock{}
		l.locks[key] = fl
	}
	fl.refs++
	return fl
}

func (l *frameLimiter) unlock(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if fl, ok := l.locks[key]; ok {
		fl.refs--
		if fl.refs <= 0 {
			delete(l.locks, key)
		}
	}
}

// tailBuffer 只留尾部若干字节（ffmpeg 的 stderr 用于 WARN 诊断，不占内存）。
type tailBuffer struct {
	data []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if len(b.data) > 4000 {
		b.data = b.data[len(b.data)-4000:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string { return string(b.data) }
