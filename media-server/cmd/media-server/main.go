// media-server：媒体站 Go 骨架。
//
// 第一阶段只读：/healthz 与 /api/media/video/{id}，数据先读现有 MySQL。
// 目标是验证「单文件可执行 + 契约形状」；跑通后再逐页扩接口并切 SQLite。
package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"qtools/media-server/internal/httpapi"
	"qtools/media-server/internal/store"
)

func main() {
	var (
		addr = flag.String("addr", envOr("MEDIA_ADDR", "127.0.0.1:8091"), "listen address")
		dsn  = flag.String("dsn", envOr("MEDIA_DSN", "root:dqq1107.@tcp(127.0.0.1:3307)/qtools?charset=utf8mb4&parseTime=true&loc=Local"), "mysql dsn")
	)
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, *dsn)
	if err != nil {
		log.Error("open store failed", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	srv := &http.Server{
		Addr:              *addr,
		Handler:           httpapi.New(st, log),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		log.Info("media-server listening", "addr", *addr)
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
