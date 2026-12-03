// media-server：媒体站 Go 后端。
//
// phase 2：站端只读接口（index / persons / person / album / video）+ 文件流
// （file / thumb / preview / sprite）。数据先读现有 MySQL，SQLite 在 phase 3。
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"qtools/media-server/internal/auth"
	"qtools/media-server/internal/httpapi"
	"qtools/media-server/internal/store"
)

func main() {
	var (
		addr   = flag.String("addr", envOr("MEDIA_ADDR", "127.0.0.1:8091"), "listen address")
		dsn    = flag.String("dsn", envOr("MEDIA_DSN", "root:dqq1107.@tcp(127.0.0.1:3307)/qtools?charset=utf8mb4&parseTime=true&loc=Local"), "mysql dsn")
		root   = flag.String("root", envOr("MEDIA_ROOT", "E:/111/视频"), "media root path (qtools.media.rootPath)")
		thumbs = flag.String("thumbs", envOr("MEDIA_THUMBS", "E:/111/project/QTools/data/media/thumbs"), "thumbs path (qtools.media.thumbsPath)")
		trash  = flag.String("trash", envOr("MEDIA_TRASH", ""), "trash path (qtools.media.trashPath; empty = <root>/_媒体站/trash)")
		jwtSecret = flag.String("jwt-secret", envOr("MEDIA_JWT_SECRET", ""), "app token secret (qtools.app.jwt.secret)")
		jwtIssuer = flag.String("jwt-issuer", envOr("MEDIA_JWT_ISSUER", "qtools-app"), "app token issuer")
		jwtDays   = flag.Int("jwt-expire-days", envIntOr("MEDIA_JWT_EXPIRE_DAYS", 7), "app token lifetime (days)")
	)
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, *dsn, *root, *thumbs, *trash)
	if err != nil {
		log.Error("open store failed", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	verifier := auth.New(*jwtSecret, *jwtIssuer)
	if !verifier.Enabled() {
		log.Warn("MEDIA_JWT_SECRET 未配置或不足 32 字节：登录态关闭，一切按游客处理")
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           httpapi.New(st, verifier, log, *jwtDays),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		log.Info("media-server listening", "addr", *addr, "root", *root, "thumbs", *thumbs)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("listen failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envIntOr(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 {
			return n
		}
	}
	return def
}
