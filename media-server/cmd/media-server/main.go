// media-server：媒体站 Go 后端。
//
// phase 2：站端只读接口（index / persons / person / album / video）+ 文件流
// （file / thumb / preview / sprite）。数据先读现有 MySQL，SQLite 在 phase 4。
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"qtools/media-server/internal/auth"
	"qtools/media-server/internal/config"
	"qtools/media-server/internal/httpapi"
	"qtools/media-server/internal/store"
)

// 内置默认值：便携布局的本机值，只在没有 -config、也没有对应 flag / 环境变量时才用到。
// 部署机应以 -config 指向 Java 加载的同一份 application.yml —— 第一版把这些值手抄在这里当默认值，
// 抄的是 jar 内的模板而不是部署机实际加载的那份，扫描参数因此差了一个 --assign-by=rule（HANDOFF §37.41）。
// 兜底默认值同步改成与部署机 config/application.yml 一致，避免无参启动时又按另一套规则归册。
const (
	defRoot       = "E:/111/视频"
	defThumbs     = "E:/111/project/QTools/data/media/thumbs"
	defNode       = "E:/111/project/QTools/tools/node/node.exe"
	defScanScript = "E:/111/project/QTools/QTools/doc/media-import/scan-media.js"
	defScanOut    = "E:/111/project/QTools/uploadPath/media-scan"
	defScanArgs   = "--root=E:/111/视频 --port=3307 --album-mode=prefix --assign-by=rule --secret=E:/111/project/QTools/QTools/qtools-admin/src/main/resources/secret.yml"
	defFFmpeg     = "E:/111/project/QTools/data/media/runtime/ffmpeg.exe"
	defFFprobe    = "E:/111/project/QTools/data/media/runtime/ffprobe.exe"
	defMySQL      = "E:/111/project/QTools/tools/mysql/bin/mysql.exe"
	defCover      = "-封面,-cover,_cover,_封面"

	// 扫描超时档位（分钟），同 Java MediaProperties 的缺省值
	defScanTimeout     = 10  // type=full
	defMaintainTimeout = 120 // backfill-hash / fix-poster
	defDeriveTimeout   = 720 // 其余 mode
)

func main() {
	var (
		addr      = flag.String("addr", envOr("MEDIA_ADDR", "127.0.0.1:8091"), "listen address")
		dsn       = flag.String("dsn", envOr("MEDIA_DSN", "root:dqq1107.@tcp(127.0.0.1:3307)/qtools?charset=utf8mb4&parseTime=true&loc=Local"), "mysql dsn")
		root      = flag.String("root", envOr("MEDIA_ROOT", ""), "media root path (qtools.media.rootPath)")
		thumbs    = flag.String("thumbs", envOr("MEDIA_THUMBS", ""), "thumbs path (qtools.media.thumbsPath)")
		trash     = flag.String("trash", envOr("MEDIA_TRASH", ""), "trash path (qtools.media.trashPath; empty = <root>/_媒体站/trash)")
		jwtSecret = flag.String("jwt-secret", envOr("MEDIA_JWT_SECRET", ""), "app token secret (qtools.app.jwt.secret)")
		jwtIssuer = flag.String("jwt-issuer", envOr("MEDIA_JWT_ISSUER", "qtools-app"), "app token issuer")
		jwtDays   = flag.Int("jwt-expire-days", envIntOr("MEDIA_JWT_EXPIRE_DAYS", 7), "app token lifetime (days)")

		// 扫描任务（对应 qtools.media.nodePath / scanScript / scanOutPath / scanArgs 与工具路径）
		node        = flag.String("node", envOr("MEDIA_NODE", ""), "node path (qtools.media.nodePath)")
		scanScript  = flag.String("scan-script", envOr("MEDIA_SCAN_SCRIPT", ""), "scan script (qtools.media.scanScript)")
		scanOut     = flag.String("scan-out", envOr("MEDIA_SCAN_OUT", ""), "scan workdir (qtools.media.scanOutPath)")
		scanArgs    = flag.String("scan-args", envOr("MEDIA_SCAN_ARGS", ""), "extra scan args (qtools.media.scanArgs)")
		ffmpeg      = flag.String("ffmpeg", envOr("MEDIA_FFMPEG", ""), "ffmpeg path (qtools.media.ffmpeg → MS_FFMPEG)")
		ffprobe     = flag.String("ffprobe", envOr("MEDIA_FFPROBE", ""), "ffprobe path (qtools.media.ffprobe → MS_FFPROBE)")
		mysqlClient = flag.String("mysql", envOr("MEDIA_MYSQL", ""), "mysql client path (qtools.media.mysqlClient → MS_MYSQL)")
		coverSuffix = flag.String("cover-suffixes", envOr("MEDIA_COVER_SUFFIXES", ""), "cover suffix list, comma separated (qtools.media.scan.coverSuffixes → MS_COVER_SUFFIXES)")

		// 与 Java 同源的配置：-config 可重复给出（先 application.yml 再 secret.yml，后者覆盖前者）
		home    = flag.String("home", os.Getenv("QTOOLS_HOME"), "qtools.home (overrides the yml value; expands ${qtools.home:...})")
		configs configList
	)
	for _, p := range strings.Split(os.Getenv("MEDIA_CONFIG"), ",") {
		_ = configs.Set(p)
	}
	flag.Var(&configs, "config", "application.yml to load qtools.media.* / qtools.app.jwt.secret from (repeatable, later wins); env MEDIA_CONFIG")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// 配置优先级：命令行 > 环境变量 > -config 的 yml > 内置默认值。
	// yml 加载失败直接退出：宁可起不来，也不要带着另一套参数去扫盘。
	var yml *config.File
	if len(configs) > 0 {
		var err error
		if yml, err = config.Load(configs, *home); err != nil {
			log.Error("load config failed", "err", err)
			os.Exit(1)
		}
		log.Info("loaded config", "files", strings.Join(configs, ","), "home", yml.Home, "scanArgs", yml.Media.ScanArgs)
	}

	explicit := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	// take：命令行 / 环境变量给了就用 flag 的当前值；否则取 yml 的非空值；都没有才回落内置默认值。
	take := func(p *string, name, env, def string, from func(config.Media) string) string {
		if explicit[name] || os.Getenv(env) != "" {
			return *p
		}
		if yml != nil && from != nil {
			if v := from(yml.Media); v != "" {
				return v
			}
		}
		return def
	}
	media := config.Media{}
	if yml != nil {
		media = yml.Media
	}
	scanTimeout, maintainTimeout, deriveTimeout := defScanTimeout, defMaintainTimeout, defDeriveTimeout
	if n := media.ScanTimeoutMinutes; n > 0 {
		scanTimeout = n
	}
	if n := media.MaintainTimeoutMinutes; n > 0 {
		maintainTimeout = n
	}
	if n := media.DeriveTimeoutMinutes; n > 0 {
		deriveTimeout = n
	}

	finalRoot := take(root, "root", "MEDIA_ROOT", defRoot, func(m config.Media) string { return m.RootPath })
	finalThumbs := take(thumbs, "thumbs", "MEDIA_THUMBS", defThumbs, func(m config.Media) string { return m.ThumbsPath })
	finalTrash := take(trash, "trash", "MEDIA_TRASH", "", func(m config.Media) string { return m.TrashPath })
	scan := httpapi.ScanConfig{
		NodePath:               take(node, "node", "MEDIA_NODE", defNode, func(m config.Media) string { return m.NodePath }),
		ScanScript:             take(scanScript, "scan-script", "MEDIA_SCAN_SCRIPT", defScanScript, func(m config.Media) string { return m.ScanScript }),
		ScanOutPath:            take(scanOut, "scan-out", "MEDIA_SCAN_OUT", defScanOut, func(m config.Media) string { return m.ScanOutPath }),
		ScanArgs:               take(scanArgs, "scan-args", "MEDIA_SCAN_ARGS", defScanArgs, func(m config.Media) string { return m.ScanArgs }),
		FFmpeg:                 take(ffmpeg, "ffmpeg", "MEDIA_FFMPEG", defFFmpeg, func(m config.Media) string { return m.FFmpeg }),
		FFprobe:                take(ffprobe, "ffprobe", "MEDIA_FFPROBE", defFFprobe, func(m config.Media) string { return m.FFprobe }),
		MySQLClient:            take(mysqlClient, "mysql", "MEDIA_MYSQL", defMySQL, func(m config.Media) string { return m.MySQLClient }),
		CoverSuffixes:          take(coverSuffix, "cover-suffixes", "MEDIA_COVER_SUFFIXES", defCover, func(m config.Media) string { return strings.Join(m.CoverSuffixes, ",") }),
		ScanTimeoutMinutes:     scanTimeout,
		MaintainTimeoutMinutes: maintainTimeout,
		DeriveTimeoutMinutes:   deriveTimeout,
	}
	finalSecret := take(jwtSecret, "jwt-secret", "MEDIA_JWT_SECRET", "", nil)
	if finalSecret == "" && yml != nil {
		finalSecret = yml.JWTSecret
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, *dsn, finalRoot, finalThumbs, finalTrash)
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

	verifier := auth.New(finalSecret, *jwtIssuer)
	if !verifier.Enabled() {
		log.Warn("MEDIA_JWT_SECRET 未配置或不足 32 字节：登录态关闭，一切按游客处理")
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           httpapi.New(st, verifier, log, *jwtDays, scan),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		log.Info("media-server listening", "addr", *addr, "root", finalRoot, "thumbs", finalThumbs)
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

// configList 让 -config 可以重复给出（也可用逗号分隔）。
type configList []string

func (c *configList) String() string { return strings.Join(*c, ",") }

func (c *configList) Set(v string) error {
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			*c = append(*c, p)
		}
	}
	return nil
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
