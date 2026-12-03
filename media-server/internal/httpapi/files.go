package httpapi

// 文件流：/media/file、thumb、preview、sprite。
//
// 复用 net/http 的 ServeContent：Range（206/416）、If-Range、If-Modified-Since 都由它处理；
// ETag 与 Cache-Control 由本文件按「是否内容寻址」设置，与 Java 版语义一致。

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("p")
	var rootID *int64
	if raw := r.URL.Query().Get("r"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad request")
			return
		}
		rootID = &v
	}
	path, err := s.store.ResolveMedia(r.Context(), p, rootID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.serveFile(w, r, path, "public, max-age=86400")
}

func (s *Server) thumbVideo(w http.ResponseWriter, r *http.Request) {
	path, err := s.store.ResolveThumbVideo(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.serveImage(w, r, path, contentAddressed(path))
}

func (s *Server) sprite(w http.ResponseWriter, r *http.Request) {
	path, err := s.store.ResolveSprite(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.serveImage(w, r, path, contentAddressed(path))
}

func (s *Server) thumbPhotoBig(w http.ResponseWriter, r *http.Request) {
	path, err := s.store.ResolveThumbPhotoBig(r.PathValue("i"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.serveImage(w, r, path, true)
}

func (s *Server) thumbPhotoByHash(w http.ResponseWriter, r *http.Request) {
	i := r.PathValue("i")
	path, err := s.store.ResolveThumbPhotoByHash(i, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	if crop := r.URL.Query().Get("crop"); crop != "" {
		source := path
		if pv, err := s.store.ResolveThumbPhotoByHash(i, true); err == nil {
			source = pv
		}
		path = s.cropOrSource(w, source, crop, "h_"+i)
	}
	s.serveImage(w, r, path, contentAddressed(path))
}

func (s *Server) thumbPhoto(w http.ResponseWriter, r *http.Request) {
	albumID := r.PathValue("albumId")
	index := r.PathValue("i")
	path, err := s.store.ResolveThumbPhoto(r.Context(), albumID, index, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	if crop := r.URL.Query().Get("crop"); crop != "" {
		source := path
		if original, err := s.store.ResolvePhotoOriginal(r.Context(), albumID, index); err == nil {
			source = original
		} else if pv, err := s.store.ResolveThumbPhoto(r.Context(), albumID, index, true); err == nil {
			source = pv
		}
		path = s.cropOrSource(w, source, crop, "a_"+albumID+"_"+index)
	}
	s.serveImage(w, r, path, contentAddressed(path))
}

func (s *Server) previewClip(w http.ResponseWriter, r *http.Request) {
	path, err := s.store.ResolvePreviewClip(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.serveFile(w, r, path, cacheFor(path))
}

func (s *Server) previewPhotoByHash(w http.ResponseWriter, r *http.Request) {
	i := r.PathValue("i")
	path, err := s.store.ResolveThumbPhotoByHash(i, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.serveImage(w, r, path, true)
}

func (s *Server) previewPhoto(w http.ResponseWriter, r *http.Request) {
	path, err := s.store.ResolveThumbPhoto(r.Context(), r.PathValue("albumId"), r.PathValue("i"), true)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.serveImage(w, r, path, contentAddressed(path))
}

// ---- 响应 ----

func contentAddressed(path string) bool {
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if len(stem) < 6 || len(stem) > 64 {
		return false
	}
	for _, c := range stem {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func cacheFor(path string) string {
	if contentAddressed(path) {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache, must-revalidate"
}

func (s *Server) serveImage(w http.ResponseWriter, r *http.Request, path string, immutable bool) {
	cache := "no-cache, must-revalidate"
	if immutable {
		cache = "public, max-age=31536000, immutable"
	}
	s.serveFile(w, r, path, cache)
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, path, cacheControl string) {
	f, err := os.Open(path)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		s.fail(w, err)
		return
	}
	etag := fmt.Sprintf(`"%x-%x"`, info.Size(), info.ModTime().UnixNano())
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ct := contentTypeOf(path); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if notModified(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}

func contentTypeOf(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".vtt":
		return "text/vtt; charset=utf-8"
	case ".srt":
		return "text/plain; charset=utf-8"
	}
	return ""
}

// ---- 头像裁剪（?crop=x,y,w,h，四个 0..1 的比例） ----

// cropOrSource 裁剪并落盘缓存；参数非法时直接 400，解码失败则回退原图（不把头像打成 500）。
func (s *Server) cropOrSource(w http.ResponseWriter, source, crop, cacheKey string) string {
	norm := normalizeCropParam(crop)
	if norm == "" {
		writeError(w, http.StatusBadRequest, "bad crop")
		return ""
	}
	info, err := os.Stat(source)
	if err != nil {
		return source
	}
	sum := sha1.Sum([]byte(cacheKey + "|" + norm + "|" + strconv.FormatInt(info.Size(), 10) + "|" +
		strconv.FormatInt(info.ModTime().UnixNano(), 10)))
	name := "go-" + hex.EncodeToString(sum[:8]) + ".jpg"
	dir := filepath.Join(s.store.ThumbsRoot(), "avcrop")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return source
	}
	out := filepath.Join(dir, name)
	if _, err := os.Stat(out); err == nil {
		return out
	}
	if err := cropToFile(source, out, norm); err != nil {
		s.log.Debug("crop failed", "src", source, "err", err)
		return source
	}
	return out
}

func cropToFile(source, out, norm string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	img, _, err := image.Decode(in)
	if err != nil {
		return err
	}
	parts := strings.Split(norm, ",")
	var v [4]float64
	for i, p := range parts {
		v[i], _ = strconv.ParseFloat(p, 64)
	}
	b := img.Bounds()
	x0 := b.Min.X + int(v[0]*float64(b.Dx()))
	y0 := b.Min.Y + int(v[1]*float64(b.Dy()))
	x1 := x0 + int(v[2]*float64(b.Dx()))
	y1 := y0 + int(v[3]*float64(b.Dy()))
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	if x1 <= x0 || y1 <= y0 {
		return fmt.Errorf("empty crop")
	}
	rect := image.Rect(x0, y0, x1, y1)
	dst := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(dst, dst.Bounds(), img, rect.Min, draw.Src)
	tmp := out + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, dst, &jpeg.Options{Quality: 90}); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, out)
}

// normalizeCropParam 与 Java MediaAvatarCrop.normalize 同口径（4 位小数输出）。
func normalizeCropParam(raw string) string {
	text := strings.TrimSpace(raw)
	text = strings.TrimPrefix(text, "#")
	text = strings.TrimSpace(text)
	if len(text) >= 5 && strings.EqualFold(text[:5], "crop=") {
		text = strings.TrimSpace(text[5:])
	}
	parts := strings.Split(text, ",")
	if len(parts) != 4 {
		return ""
	}
	var v [4]float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || f < 0 || f > 1 {
			return ""
		}
		v[i] = f
	}
	if v[2] < 0.02 || v[3] < 0.02 || v[0]+v[2] > 1.0001 || v[1]+v[3] > 1.0001 {
		return ""
	}
	return fmt.Sprintf("%.4f,%.4f,%.4f,%.4f", v[0], v[1], v[2], v[3])
}
