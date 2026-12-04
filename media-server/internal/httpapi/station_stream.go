package httpapi

// GET /api/media/sub 与 /api/media/stream：字幕转 VTT、源文件实时转码。
// 契约以 Java MediaFileController:359 / MediaStreamServiceImpl:140 实测为准。

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// streamFirstByteWait 是首字节超时（Java FIRST_BYTE_TIMEOUT_MS，504 转码超时）
	streamFirstByteWait = 15 * time.Second
	// streamCopyBuffer 与 Java COPY_BUFFER 一致
	streamCopyBuffer = 64 * 1024
	// streamSlotTotal：Java 用 qtools.media.maxTranscode（默认 2），Go 侧配置项还没接，
	// 先按默认值写死；容量与「一请求一进程」口径同 Java。
	streamSlotTotal = 2
)

// streamSlots 是转码名额：进程内单例，满额立刻 429（Java acquire 也是非阻塞）。
var streamSlots = make(chan struct{}, streamSlotTotal)

// mediaSub 是 GET /api/media/sub：整文件读入转 VTT。
func (s *Server) mediaSub(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("p")
	if strings.TrimSpace(p) == "" {
		writeError(w, http.StatusBadRequest, "missing p")
		return
	}
	var rootID *int64
	if raw := r.URL.Query().Get("r"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad request")
			return
		}
		rootID = &v
	}

	ctx := r.Context()
	path, err := s.store.ResolveMedia(ctx, p, rootID)
	if err != nil {
		s.fail(w, err)
		return
	}
	visible, err := s.store.GuestVisiblePath(ctx, p, rootID, path)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !visible {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		s.log.Error("读取字幕失败", "p", p, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	body := []byte(toVTT(string(raw), isSRTFilename(filepath.Base(path))))
	w.Header().Set("Content-Type", vttContentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}

// mediaStream 是 GET /api/media/stream：分片 MP4 实时转码，一请求一进程、不落缓存文件。
//
// 校验顺序照抄 Java：ffmpeg 可用(503) → p(400) → q(400) → t → 文件解析(403/404) →
// 访客收紧(404) → HEAD → 转码名额(429) → 首字节(504/500) → 200 流式拷贝。
func (s *Server) mediaStream(w http.ResponseWriter, r *http.Request) {
	ffmpeg := strings.TrimSpace(s.ffmpeg)
	if !ffmpegReady(ffmpeg) {
		writeError(w, http.StatusServiceUnavailable, streamFFmpegDown)
		return
	}

	query := r.URL.Query()
	p := query.Get("p")
	if strings.TrimSpace(p) == "" {
		writeError(w, http.StatusBadRequest, "missing p")
		return
	}
	// q 必须整串命中档位表：缺失 / 空串 / "1080" 都是 400 bad q
	profile, ok := streamProfileOf(query.Get("q"))
	if !ok {
		writeError(w, http.StatusBadRequest, "bad q")
		return
	}
	start := formatStart(parseStartSec(query.Get("t")))

	ctx := r.Context()
	path, err := s.store.ResolveMedia(ctx, p, nil)
	if err != nil {
		s.fail(w, err)
		return
	}
	visible, err := s.store.GuestVisiblePath(ctx, p, nil, path)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !visible {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	if r.Method == http.MethodHead {
		// HEAD 只回元信息：不占名额、不起进程、不给 Content-Length
		w.Header().Set("Content-Type", streamContentType)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		return
	}

	select {
	case streamSlots <- struct{}{}:
	default:
		writeError(w, http.StatusTooManyRequests, "转码忙，请稍后再试")
		return
	}
	defer func() { <-streamSlots }()

	cmd := exec.CommandContext(ctx, ffmpeg, streamArgs(path, profile, start)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		s.log.Error("转码管道创建失败", "p", p, "err", err)
		writeError(w, http.StatusInternalServerError, "转码失败")
		return
	}
	// 自己排空 stderr，避免管道写满把 ffmpeg 卡死；只留尾部做日志
	var errTail tailBuffer
	cmd.Stderr = &errTail
	begin := time.Now()
	if err := cmd.Start(); err != nil {
		s.log.Error("转码启动失败", "p", p, "err", err, "stderr", errTail.String())
		writeError(w, http.StatusInternalServerError, "转码失败")
		return
	}
	defer func() {
		// 客户端断开 / 正常结束 / 超时都必须杀掉进程，否则会漏出 ffmpeg 子进程
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	firstCh := make(chan byte, 1)
	errCh := make(chan error, 1)
	go func() {
		var buf [1]byte
		if _, err := io.ReadFull(stdout, buf[:]); err != nil {
			errCh <- err
			return
		}
		firstCh <- buf[0]
	}()

	timer := time.NewTimer(streamFirstByteWait)
	defer timer.Stop()

	var first byte
	select {
	case first = <-firstCh:
	case err := <-errCh:
		s.log.Warn("转码失败（首字节 EOF）", "p", p, "q", query.Get("q"), "err", err, "stderr", errTail.String())
		writeError(w, http.StatusInternalServerError, "转码失败")
		return
	case <-timer.C:
		s.log.Warn("转码超时（首字节）", "p", p, "q", query.Get("q"), "stderr", errTail.String())
		writeError(w, http.StatusGatewayTimeout, "转码超时")
		return
	case <-ctx.Done():
		// 客户端在首字节前就断开：没有可写的响应，直接收尾
		return
	}

	w.Header().Set("Content-Type", streamContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// 不设 Content-Length / Accept-Ranges：浏览器因此不会发 Range，也不会要 206
	w.WriteHeader(http.StatusOK)
	sent := int64(1)
	_, _ = w.Write([]byte{first})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	buf := make([]byte, streamCopyBuffer)
	for {
		n, readErr := stdout.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				break
			}
			sent += int64(n)
		}
		if readErr != nil {
			break
		}
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	s.log.Info("媒体转码结束", "q", query.Get("q"), "t", start, "p", p, "sent", sent,
		"cost", time.Since(begin).Milliseconds(), "stderr", errTail.String())
}

// ffmpegReady 与 Java isFfmpegAvailable 同口径：配置为空或不是普通文件都算不可用。
func ffmpegReady(ffmpeg string) bool {
	if ffmpeg == "" {
		return false
	}
	st, err := os.Stat(ffmpeg)
	return err == nil && !st.IsDir()
}
