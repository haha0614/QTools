// media-server：媒体站 Go 后端。
//
// phase 2：站端只读接口（index / persons / person / album / video）+ 文件流
// （file / thumb / preview / sprite）。数据先读现有 MySQL，SQLite 在 phase 4。
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"qtools/media-server/internal/auth"
	"qtools/media-server/internal/config"
	"qtools/media-server/internal/httpapi"
	"qtools/media-server/internal/mirror"
	"qtools/media-server/internal/shadow"
	"qtools/media-server/internal/store"
	"qtools/media-server/internal/web"
)

// 内置默认值只保留「与机器无关」的那部分：工具路径一律从 qtools.home 推导（便携布局），
// 媒体根与库口令没有通用缺省 —— 缺了就直接报错并说清怎么配，不再内置本机绝对路径。
//
// 为什么改（2026-12-04）：这个 exe 是单文件交付物（dist 都嵌进去了），以前把
// E:/111/... 七条路径和库口令明文写在源码里，等于把本机的目录结构与口令一起发出去。
const (
	defCover = "-封面,-cover,_cover,_封面"

	// 扫描超时档位（分钟），同 Java MediaProperties 的缺省值
	defScanTimeout     = 10  // type=full
	defMaintainTimeout = 120 // backfill-hash / fix-poster
	defDeriveTimeout   = 720 // 其余 mode
)

// homeDefaults 按便携布局从 qtools.home 推导工具路径（不写死任何本机绝对路径）。
// 返回空串表示「没配 home，也就推导不出来」，由调用方决定是报错还是留空。
func homeDefaults(home string) (thumbs, node, scanScript, scanOut, ffmpeg, ffprobe, mysql string) {
	h := filepath.ToSlash(strings.TrimSpace(home))
	if h == "" {
		return "", "", "", "", "", "", ""
	}
	return h + "/data/media/thumbs",
		h + "/tools/node/node.exe",
		h + "/QTools/doc/media-import/scan-media.js",
		h + "/uploadPath/media-scan",
		h + "/data/media/runtime/ffmpeg.exe",
		h + "/data/media/runtime/ffprobe.exe",
		h + "/tools/mysql/bin/mysql.exe"
}

// buildDSN 组装 MySQL DSN：命令行 / 环境变量给了就原样用，否则用 secret.yml 里的口令 +
// application.yml 里的 url/username（缺项按 127.0.0.1:3307/qtools、root 兜底）。
// 口令为空直接报错 —— 绝不回落到源码里的字面量。
func buildDSN(explicitDSN bool, dsnFlag string, cfg *config.File, port int) (string, string, error) {
	if explicitDSN {
		return dsnFlag, passwordOfDSN(dsnFlag), nil
	}
	pw := strings.TrimSpace(os.Getenv("SPRING_DATASOURCE_DRUID_MASTER_PASSWORD"))
	user, host, name := "root", "127.0.0.1", "qtools"
	if cfg != nil {
		if cfg.DB.Password != "" {
			pw = cfg.DB.Password
		}
		if cfg.DB.Username != "" {
			user = cfg.DB.Username
		}
		if h, p, d, ok := parseJDBC(cfg.DB.URL); ok {
			host, name = h, d
			if p > 0 {
				port = p
			}
		}
	}
	if pw == "" {
		return "", "", fmt.Errorf("没有数据库口令：用 -dsn 或 MEDIA_DSN 给完整 DSN，或在 -config 的 secret.yml 里配 spring.datasource.druid.master.password（部署可用环境变量 SPRING_DATASOURCE_DRUID_MASTER_PASSWORD）")
	}
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=true&loc=Local", user, pw, host, port, name), pw, nil
}

// passwordOfDSN 从 user:pass@tcp(...) 里取出口令（给扫描子进程的 MYSQL_PWD 用）。
func passwordOfDSN(dsn string) string {
	at := strings.LastIndex(dsn, "@tcp(")
	if at < 0 {
		return ""
	}
	cred := dsn[:at]
	if i := strings.IndexByte(cred, ':'); i >= 0 {
		return cred[i+1:]
	}
	return ""
}

// parseJDBC 解析 jdbc:mysql://host:port/db?params 里的三段；缺项返回 ok=false。
func parseJDBC(raw string) (host string, port int, name string, ok bool) {
	raw = strings.TrimSpace(raw)
	const prefix = "jdbc:mysql://"
	if !strings.HasPrefix(raw, prefix) {
		return "", 0, "", false
	}
	raw = strings.TrimPrefix(raw, prefix)
	if raw == "" {
		return "", 0, "", false
	}
	hostPart, rest, found := strings.Cut(raw, "/")
	if !found {
		return "", 0, "", false
	}
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		rest = rest[:i]
	}
	name = strings.TrimSpace(rest)
	host = hostPart
	if h, p, found := strings.Cut(hostPart, ":"); found {
		host = h
		if n, err := strconv.Atoi(p); err == nil {
			port = n
		}
	}
	if host == "" || name == "" {
		return "", 0, "", false
	}
	return host, port, name, true
}

func main() {
	var (
		addr      = flag.String("addr", envOr("MEDIA_ADDR", "127.0.0.1:8091"), "listen address")
		dsn       = flag.String("dsn", envOr("MEDIA_DSN", ""), "mysql dsn (user:pass@tcp(host:port)/db)；空 = 用 -config 的 spring.datasource.* 拼（口令来自 secret.yml 或 SPRING_DATASOURCE_DRUID_MASTER_PASSWORD）")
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
		maxFrame    = flag.Int("max-frame", envIntOr("MEDIA_MAX_FRAME", 0), "max concurrent frame grabs (qtools.media.maxFrame; default 4)")

		// SQLite 镜像（phase 4）：文件位置、使用方式，以及两个一次性命令
		sqliteFile   = flag.String("sqlite", envOr("MEDIA_SQLITE", ""), "SQLite mirror file (qtools.media.sqlitePath; default <dir of -thumbs>/catalog.sqlite)")
		sqliteMode   = flag.String("sqlite-mode", envOr("MEDIA_SQLITE_MODE", ""), "off|shadow|read (qtools.media.sqliteMode; default off)")
		sqliteImport = flag.Bool("sqlite-import", false, "import the MySQL catalog into the SQLite mirror, then exit")
		sqliteVerify = flag.Bool("sqlite-verify", false, "import, then verify row by row and print a report, then exit")
		syncSeconds  = flag.Int("sqlite-sync-interval", envIntOr("MEDIA_SQLITE_SYNC_SECONDS", 0), "sqlite mirror poll interval in seconds (qtools.media.sqliteSyncSeconds; default 5)")

		// 与 Java 同源的配置：-config 可重复给出（先 application.yml 再 secret.yml，后者覆盖前者）
		home    = flag.String("home", os.Getenv("QTOOLS_HOME"), "qtools.home (overrides the yml value; expands ${qtools.home:...})")
		webDir  = flag.String("web-dir", envOr("MEDIA_WEB_DIR", ""), "serve the web UI from this directory instead of the embedded dist (empty = embedded)")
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

	// 数据库连接：命令行 / 环境变量给完整 DSN 就原样用；否则用 secret.yml 的口令拼（不再内置明文口令）
	dbPort := 3307
	if yml != nil && yml.DB.Port > 0 {
		dbPort = yml.DB.Port
	}
	finalDSN, dbPassword, err := buildDSN(explicit["dsn"] || os.Getenv("MEDIA_DSN") != "", *dsn, yml, dbPort)
	if err != nil {
		log.Error(err.Error())
		os.Exit(1)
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

	// 取帧并发名额：命令行 > 环境变量 > yml > 默认 4（同 Java MediaProperties.maxFrame）
	frameLimit := *maxFrame
	if !explicit["max-frame"] && os.Getenv("MEDIA_MAX_FRAME") == "" && media.MaxFrame > 0 {
		frameLimit = media.MaxFrame
	}
	if frameLimit <= 0 {
		frameLimit = 4
	}

	// 工具路径按 qtools.home 推导（便携布局），媒体根没有通用缺省。
	homeDir := strings.TrimSpace(*home)
	if homeDir == "" && yml != nil {
		homeDir = strings.TrimSpace(yml.Home)
	}
	if homeDir == "" {
		homeDir = strings.TrimSpace(os.Getenv("QTOOLS_HOME"))
	}
	defThumbs, defNode, defScanScript, defScanOut, defFFmpeg, defFFprobe, defMySQL := homeDefaults(homeDir)

	finalRoot := take(root, "root", "MEDIA_ROOT", "", func(m config.Media) string { return m.RootPath })
	finalThumbs := take(thumbs, "thumbs", "MEDIA_THUMBS", defThumbs, func(m config.Media) string { return m.ThumbsPath })
	finalTrash := take(trash, "trash", "MEDIA_TRASH", "", func(m config.Media) string { return m.TrashPath })
	if finalRoot == "" || finalThumbs == "" {
		log.Error("缺少媒体根 / 缩略图目录：在 -config 的 application.yml 里配 qtools.media.rootPath / thumbsPath，" +
			"或用 -root / -thumbs（环境变量 MEDIA_ROOT / MEDIA_THUMBS）。Go 版不再内置本机绝对路径。")
		os.Exit(1)
	}
	// 扫描参数缺省值按实际取到的值拼，不再写死 E:/111 的路径
	defScanArgs := ""
	if finalRoot != "" {
		defScanArgs = "--root=" + finalRoot + " --port=" + strconv.Itoa(dbPort) + " --album-mode=prefix --assign-by=rule"
		if yml != nil && yml.SecretFile != "" {
			defScanArgs += " --secret=" + yml.SecretFile
		}
	}
	scan := httpapi.ScanConfig{
		NodePath:               take(node, "node", "MEDIA_NODE", defNode, func(m config.Media) string { return m.NodePath }),
		ScanScript:             take(scanScript, "scan-script", "MEDIA_SCAN_SCRIPT", defScanScript, func(m config.Media) string { return m.ScanScript }),
		ScanOutPath:            take(scanOut, "scan-out", "MEDIA_SCAN_OUT", defScanOut, func(m config.Media) string { return m.ScanOutPath }),
		ScanArgs:               take(scanArgs, "scan-args", "MEDIA_SCAN_ARGS", defScanArgs, func(m config.Media) string { return m.ScanArgs }),
		FFmpeg:                 take(ffmpeg, "ffmpeg", "MEDIA_FFMPEG", defFFmpeg, func(m config.Media) string { return m.FFmpeg }),
		FFprobe:                take(ffprobe, "ffprobe", "MEDIA_FFPROBE", defFFprobe, func(m config.Media) string { return m.FFprobe }),
		MySQLClient:            take(mysqlClient, "mysql", "MEDIA_MYSQL", defMySQL, func(m config.Media) string { return m.MySQLClient }),
		CoverSuffixes:          take(coverSuffix, "cover-suffixes", "MEDIA_COVER_SUFFIXES", defCover, func(m config.Media) string { return strings.Join(m.CoverSuffixes, ",") }),
		MaxFrame:               frameLimit,
		MySQLPassword:          dbPassword,
		ScanTimeoutMinutes:     scanTimeout,
		MaintainTimeoutMinutes: maintainTimeout,
		DeriveTimeoutMinutes:   deriveTimeout,
	}
	// 启动时把「实际解析出来的」配置打一遍：单文件交付后排障第一眼看这里
	log.Info("media config", "root", finalRoot, "thumbs", finalThumbs, "scanArgs", scan.ScanArgs, "ffmpeg", scan.FFmpeg)

	finalSecret := take(jwtSecret, "jwt-secret", "MEDIA_JWT_SECRET", "", nil)
	if finalSecret == "" && yml != nil {
		finalSecret = yml.JWTSecret
	}

	// SQLite 镜像：没给路径就跟缩略图目录放一起（<qtools.home>/data/media/catalog.sqlite）
	sqlitePath := take(sqliteFile, "sqlite", "MEDIA_SQLITE", "", func(m config.Media) string { return m.SQLitePath })
	if sqlitePath == "" {
		sqlitePath = filepath.Join(filepath.Dir(finalThumbs), "catalog.sqlite")
	}
	sqliteModeVal, err := mirror.ParseMode(take(sqliteMode, "sqlite-mode", "MEDIA_SQLITE_MODE", "", func(m config.Media) string { return m.SQLiteMode }))
	if err != nil {
		log.Error(err.Error())
		os.Exit(1)
	}
	syncInterval := time.Duration(*syncSeconds) * time.Second
	if !explicit["sqlite-sync-interval"] && os.Getenv("MEDIA_SQLITE_SYNC_SECONDS") == "" && media.SQLiteSyncSeconds > 0 {
		syncInterval = time.Duration(media.SQLiteSyncSeconds) * time.Second
	}
	if syncInterval <= 0 {
		syncInterval = 5 * time.Second
	}
	if sqliteModeVal != mirror.ModeOff {
		log.Info("sqlite mirror", "mode", sqliteModeVal, "file", sqlitePath, "syncInterval", syncInterval)
	}
	if *sqliteImport || *sqliteVerify {
		os.Exit(sqliteOneShot(log, finalDSN, sqlitePath, *sqliteVerify))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, finalDSN, finalRoot, finalThumbs, finalTrash)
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

	lite, syncer := startMirror(ctx, log, finalDSN, sqlitePath, sqliteModeVal, syncInterval)
	if lite != nil {
		defer lite.Close()
	}
	if syncer != nil {
		defer syncer.Close()
	}

	var handler http.Handler
	switch {
	case syncer != nil:
		// read：目录读走镜像，目录写落 MySQL 后立刻刷镜像；其余语句（账号 / 用户数据 / 扫描任务）仍走 MySQL
		router := &mirror.Router{
			MySQL:  st.MySQL(),
			SQLite: lite,
			OnCatalogWrite: func(tables []string) {
				syncer.SyncNow(ctx, tables)
			},
		}
		handler = httpapi.New(st.Shadow(router), verifier, log, *jwtDays, scan)
		log.Info("sqlite mirror read mode", "file", sqlitePath)
	case lite != nil:
		// 影子实例：同一个 Server 换数据源——只涉及目录表的 SQL 走 SQLite，其余（账号 / 用户数据）仍走 MySQL
		mirrorStore := st.Shadow(&mirror.Router{MySQL: st.MySQL(), SQLite: lite, ReadOnly: true})
		mirrorHandler := httpapi.New(mirrorStore, verifier, log, *jwtDays, scan)
		sh := shadow.New(httpapi.New(st, verifier, log, *jwtDays, scan), mirrorHandler, log)
		// 两边各自构建索引，built（构建时刻）必然不同，不比
		sh.IgnoreKey("/api/media/index", "built")
		handler = sh
		log.Info("sqlite mirror shadow mode", "file", sqlitePath)
	default:
		handler = httpapi.New(st, verifier, log, *jwtDays, scan)
	}

	// 前端（phase 5）：默认用打进 exe 的 dist；-web-dir 指向磁盘目录则不重编也能改前端。
	// dist 没同步进来时只提供 API（8091 常用于接口对照），不阻止启动。
	staticUI, err := web.New(*webDir, log)
	switch {
	case errors.Is(err, web.ErrNoDist):
		log.Warn("web ui 未启用：dist 没同步进来", "hint", "node QTools/media-server/scripts/sync-web.mjs")
	case err != nil:
		log.Error("load web ui failed", "err", err)
		os.Exit(1)
	default:
		log.Info("web ui", "files", staticUI.Count(), "source", staticUI.Source())
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           web.Front(handler, staticUI),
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

// sqliteOneShot 是 -sqlite-import / -sqlite-verify：把 MySQL 的目录表导进镜像文件后退出。
// verify 多做一步逐行校验并打印报告；有任何一张表不一致就返回 1。
func sqliteOneShot(log *slog.Logger, dsn, file string, verify bool) int {
	// 导入要的是文本协议：store 的 DSN 带 parseTime=true，日期会先被解析成 time.Time，拷进去就不是 MySQL 原文
	my, err := sql.Open("mysql", withoutParseTime(dsn))
	if err != nil {
		log.Error("open mysql failed", "err", err)
		return 1
	}
	defer my.Close()
	my.SetMaxOpenConns(2)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	stats, err := mirror.Import(ctx, my, file, mirror.Catalog)
	if err != nil {
		log.Error("sqlite import failed", "err", err)
		return 1
	}
	log.Info("sqlite import done", "file", file, "tables", stats.Tables, "rows", stats.Rows,
		"bytes", stats.Bytes, "costMs", stats.Duration.Milliseconds())
	if !verify {
		return 0
	}
	lite, err := mirror.Open(file)
	if err != nil {
		log.Error("open sqlite failed", "err", err)
		return 1
	}
	defer lite.Close()
	diffs, err := mirror.Verify(ctx, my, lite, mirror.Catalog)
	if err != nil {
		log.Error("sqlite verify failed", "err", err)
		return 1
	}
	bad := 0
	for _, d := range diffs {
		if d.OK() {
			fmt.Printf("  OK    %-22s %6d 行\n", d.Table, d.Rows)
			continue
		}
		bad++
		fmt.Printf("  DIFF  %-22s %6d 行中 %d 行不一致：%s\n", d.Table, d.Rows, d.Diffs, d.First)
	}
	fmt.Printf("逐行比对：%d 张表，%d 张不一致\n", len(diffs), bad)
	if bad > 0 {
		return 1
	}
	return 0
}

// startMirror 按配置准备 SQLite 镜像。
//
//   - shadow：启动即整表重导一次（0.4 秒量级）再打开，影子比对从新鲜镜像开始；不做增量同步。
//   - read：重导 → 打开 → 起同步器（本进程写后立刻刷 + CHECKSUM 轮询外部写），返回 lite 与 syncer。
//
// 返回 (nil, nil) 表示没有启用镜像。事实源仍是 MySQL：镜像只负责读。
func startMirror(ctx context.Context, log *slog.Logger, dsn, sqlitePath string, mode mirror.Mode, interval time.Duration) (*sql.DB, *mirror.Syncer) {
	if mode == mirror.ModeOff {
		return nil, nil
	}
	// 导入要的是文本协议连接（不能带 parseTime），与 -sqlite-import 同一个口径。
	// read 模式下这条连接还要留给同步器做增量刷新，所以只有 shadow 在这里关它。
	my, err := sql.Open("mysql", withoutParseTime(dsn))
	if err != nil {
		log.Error("open mysql (text protocol) failed", "err", err)
		os.Exit(1)
	}
	my.SetMaxOpenConns(3)
	stats, err := mirror.Import(ctx, my, sqlitePath, mirror.Catalog)
	if err != nil {
		log.Error("sqlite import failed", "err", err)
		os.Exit(1)
	}
	lite, err := mirror.Open(sqlitePath)
	if err != nil {
		log.Error("open sqlite failed", "err", err)
		os.Exit(1)
	}
	lite.SetMaxOpenConns(4)
	log.Info("sqlite mirror imported", "file", sqlitePath, "tables", stats.Tables, "rows", stats.Rows, "costMs", stats.Duration.Milliseconds())
	if mode == mirror.ModeShadow {
		_ = my.Close()
		return lite, nil
	}

	syncer, err := mirror.NewSyncer(ctx, my, lite, interval, log)
	if err != nil {
		log.Error("start sqlite syncer failed", "err", err)
		os.Exit(1)
	}
	// 导入已完成，此刻记一次基线：之后比出来的差异才是「导入之后别人改的」
	if err := syncer.Prime(ctx); err != nil {
		log.Error("prime sqlite syncer failed", "err", err)
		os.Exit(1)
	}
	go syncer.Run(ctx)
	return lite, syncer
}

// withoutParseTime 从 MySQL DSN 里去掉 parseTime 参数（它可能在 ? 后的第一位，也可能在中间或最后）。
func withoutParseTime(dsn string) string {
	for _, v := range []string{"true", "false"} {
		dsn = strings.ReplaceAll(dsn, "&parseTime="+v, "")
		dsn = strings.ReplaceAll(dsn, "parseTime="+v+"&", "")
	}
	return dsn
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
