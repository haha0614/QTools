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

		// 扫描任务（对应 qtools.media.nodePath / scanScript / scanOutPath / scanArgs 与工具路径）
		node         = flag.String("node", envOr("MEDIA_NODE", "E:/111/project/QTools/tools/node/node.exe"), "node path (qtools.media.nodePath)")
		scanScript   = flag.String("scan-script", envOr("MEDIA_SCAN_SCRIPT", "E:/111/project/QTools/QTools/doc/media-import/scan-media.js"), "scan script (qtools.media.scanScript)")
		scanOut      = flag.String("scan-out", envOr("MEDIA_SCAN_OUT", "E:/111/project/QTools/uploadPath/media-scan"), "scan workdir (qtools.media.scanOutPath)")
		scanArgs     = flag.String("scan-args", envOr("MEDIA_SCAN_ARGS", "--root=E:/111/视频 --port=3307 --album-mode=prefix --secret=E:/111/project/QTools/QTools/qtools-admin/src/main/resources/secret.yml"), "extra scan args (qtools.media.scanArgs)")
		ffmpeg       = flag.String("ffmpeg", envOr("MEDIA_FFMPEG", "E:/111/project/QTools/data/media/runtime/ffmpeg.exe"), "ffmpeg path (MS_FFMPEG)")
		ffprobe      = flag.String("ffprobe", envOr("MEDIA_FFPROBE", "E:/111/project/QTools/data/media/runtime/ffprobe.exe"), "ffprobe path (MS_FFPROBE)")
		mysqlClient  = flag.String("mysql", envOr("MEDIA_MYSQL", "E:/111/project/QTools/tools/mysql/bin/mysql.exe"), "mysql client path (MS_MYSQL)")
		coverSuffix  = flag.String("cover-suffixes", envOr("MEDIA_COVER_SUFFIXES", "-封面,-cover,_cover,_封面"), "cover suffixes (MS_COVER_SUFFIXES)")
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

	// 与 Java 的 ApplicationReadyEvent 对齐：上次进程死在任务中间时，把遗留 running 行收尾
	if n, err := st.FailRunningScans(ctx); err != nil {
		log.Error("fail running scan jobs failed", "err", err)
	} else if n > 0 {
		log.Warn("回收遗留扫描任务", "count", n)
	}

	verifier := auth.New(*jwtSecret, *jwtIssuer)
	if !verifier.Enabled() {
		log.Warn("MEDIA_JWT_SECRET 未配置或不足 32 字节：登录态关闭，一切按游客处理")
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler: httpapi.New(st, verifier, log, *jwtDays, httpapi.ScanConfig{
			NodePath:      *node,
			ScanScript:    *scanScript,
			ScanOutPath:   *scanOut,
			ScanArgs:      *scanArgs,
			FFmpeg:        *ffmpeg,
			FFprobe:       *ffprobe,
			MySQLClient:   *mysqlClient,
			CoverSuffixes: *coverSuffix,
		}),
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
