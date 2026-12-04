package httpapi

// 扫描任务（phase 3c-3b-4）：POST /api/media/admin/scan + 三个查询接口。
//
// 本期只接 scan 族（mode=scan / backfill-hash / fix-poster，落库 type=full / backfill-hash /
// fix-poster）：其余 mode 与 ingest（body 带 rootId 或 mode=ingest）一律 400 说明未移植，
// 见合同 §7.14。任务本身不含扫描逻辑——扫盘、写库都在 doc/media-import/scan-media.js 里。

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"qtools/media-server/internal/store"
)

// ScanConfig 是 qtools.media.* 里扫盘相关的那几项（main.go 按 命令行 > 环境变量 > -config 的 yml > 内置默认 取好传进来）。
type ScanConfig struct {
	NodePath      string
	ScanScript    string
	ScanOutPath   string
	ScanArgs      string
	FFmpeg        string
	FFprobe       string
	MySQLClient   string
	CoverSuffixes string

	// 取帧并发名额（qtools.media.maxFrame）；0 = 没配，按 Java MediaProperties 缺省 4。
	MaxFrame int

	// MySQLPassword 交给扫描子进程的 MYSQL_PWD（scan-media.js 的口令优先级：MYSQL_PWD > --secret=）。
	// 有了它，scanArgs 不带 --secret 也能跑。
	MySQLPassword string

	// 超时档位（分钟），对应 qtools.media.scanTimeoutMinutes / maintainTimeoutMinutes / deriveTimeoutMinutes；
	// 0 = 没配，按 Java MediaProperties 的缺省值（见 timeoutMinutes）。
	ScanTimeoutMinutes     int
	MaintainTimeoutMinutes int
	DeriveTimeoutMinutes   int
}

type scanRunner struct {
	store   *store.Store
	cfg     ScanConfig
	log     *slog.Logger
	mu      sync.Mutex
	running atomic.Int64
}

const (
	scanDateFormat  = "2006-01-02 15:04:05"
	scanLogMaxLines = 200
	scanLogMaxChars = 60000
	scanMaxLimit    = 10000
	scanMaxVideoIDs = 200
	scanMaxExclude  = 200
)

var (
	scanModeAtoms = []string{"scan", "thumb", "sprite", "preview", "photo-preview", "gc", "enrich", "backfill-hash", "fix-poster", "export"}
	// 只能单独使用的 mode（sprite / preview 允许组合成 sprite,preview）
	scanSingleOnly = []string{"scan", "thumb", "photo-preview", "gc", "enrich", "backfill-hash", "fix-poster", "export"}
	// exclude 只接受目录名文本：会破坏命令行的字符一律 400（与 Java EXCLUDE_FORBIDDEN_CHARS 同集合）
	scanExcludeForbidden = []rune{
		' ', '\t', '\r', '\n', '"', '\'', '`', ';', '$', '&', '|', '<', '>', '(', ')', '\\', '*', '?', '!', '~', '{', '}', '[', ']', '=',
	}
	scanVideoIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

	scanSourceCounts = regexp.MustCompile(`videos=(\d+)\s+albums=(\d+)\s+photos=(\d+)\s+people=(\d+)`)
	scanLoadedCounts = regexp.MustCompile(`条数 videos=(\d+) albums=(\d+) photos=(\d+) people=(\d+)`)
)

// scanOptions 是后端按 mode 白名单拼进命令行的两个可选参数。
type scanOptions struct {
	albumMode string
	exclude   string
}

// ---------------- 四个接口 ----------------

func (s *Server) scanStart(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	body, err := readObjectOptionalJava(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	job, err := s.scan.start(r.Context(), body)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scanView(job))
}

func (s *Server) scanLatest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	job, err := s.store.LatestScan(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scanView(job))
}

func (s *Server) scanList(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	limit, ok := queryInt(w, r, "limit", 10)
	if !ok {
		return
	}
	// Java recent()：limit<=0 当 10，上限 50
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	jobs, err := s.store.RecentScans(r.Context(), limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	views := make([]map[string]any, 0, len(jobs))
	for _, job := range jobs {
		views = append(views, scanView(job))
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) scanGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOwner(w, r); !ok {
		return
	}
	id, ok := pathInt(w, r, "jobId")
	if !ok {
		return
	}
	job, err := s.store.ScanJobByID(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if job == nil {
		s.fail(w, store.NewError(404, "scan job not found: "+strconv.FormatInt(id, 10)))
		return
	}
	writeJSON(w, http.StatusOK, scanView(job))
}

// ---------------- 启动 ----------------

// readObjectOptionalJava 与 Java parseObject(rawBody, false) 同口径：空 body = 空对象。
func readObjectOptionalJava(r *http.Request) (map[string]any, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, store.NewError(400, "invalid json body")
	}
	if strings.TrimSpace(string(raw)) == "" {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, store.NewError(400, "invalid json body")
	}
	return m, nil
}

func (r *scanRunner) start(ctx context.Context, body map[string]any) (*store.ScanJob, error) {
	// 控制器层的两个硬分支：body 带 rootId 或 mode=ingest 走「扫描入库」，Go 版还没接
	if _, ok := body["rootId"]; ok || scanString(body["mode"]) == "ingest" {
		return nil, store.NewError(400, "扫描入库（rootId / mode=ingest）还没移植到 Go 版（见合同 §7.14）")
	}
	// 先做控制器层的取值（limit / videoIds 的类型错误要先于 mode 报出来，与 Java 的解析顺序一致）
	limit, hasLimit, err := scanInteger(body["limit"])
	if err != nil {
		return nil, err
	}
	ids, err := scanVideoIDs(body["videoIds"])
	if err != nil {
		return nil, err
	}
	jobType, err := scanNormalizeMode(scanString(body["type"]), scanString(body["mode"]))
	if err != nil {
		return nil, err
	}
	// gc 的 confirm 门槛在 Java 里紧跟 normalizeMode，先照抄，保证校验文案逐字一致
	if jobType == "gc" && !scanLenientBool(body["confirm"]) {
		return nil, store.NewError(400, "mode=gc 需要显式 confirm=true（会真删 v/ s/ pv2/ 下的孤儿派生文件）")
	}
	opts, err := scanModeOptions(jobType, body, ids)
	if err != nil {
		return nil, err
	}
	if err := scanCheckLimit(jobType, limit, hasLimit); err != nil {
		return nil, err
	}
	// 走完 Java 的全部校验后，才是本期未移植的 mode：这样非法请求的文案与 Java 逐字一致
	switch jobType {
	case "full", "backfill-hash", "fix-poster":
	default:
		return nil, store.NewError(400, "mode="+scanDisplayMode(jobType)+" 还没移植到 Go 版（当前只支持 scan / backfill-hash / fix-poster，见合同 §7.14）")
	}
	if err := r.requireConfigured(); err != nil {
		return nil, err
	}

	// 互斥：内存标记挡同进程并发，DB 的 running 计数挡进程重启后残留的行
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running.Load() != 0 {
		return nil, store.NewError(409, "已有扫描任务在运行，请等待结束后再触发")
	}
	running, err := r.store.CountRunningScans(ctx)
	if err != nil {
		return nil, err
	}
	if running > 0 {
		return nil, store.NewError(409, "已有扫描任务在运行，请等待结束后再触发")
	}
	job, err := r.store.InsertScanJob(ctx, jobType)
	if err != nil {
		return nil, err
	}
	r.running.Store(job.ID)
	go r.run(job.ID, jobType, opts)
	return job, nil
}

// requireConfigured 对应 Java requireConfigured：空白即未配置，错误里带环境变量覆盖名。
func (r *scanRunner) requireConfigured() error {
	if strings.TrimSpace(r.cfg.NodePath) == "" {
		return store.NewError(500, "未配置 qtools.media.nodePath（请在 application.yml 或环境变量 QTOOLS_MEDIA_NODEPATH 中提供）")
	}
	if strings.TrimSpace(r.cfg.ScanOutPath) == "" {
		return store.NewError(500, "未配置 qtools.media.scanOutPath（请在 application.yml 或环境变量 QTOOLS_MEDIA_SCANOUTPATH 中提供）")
	}
	if strings.TrimSpace(r.cfg.ScanScript) == "" {
		return store.NewError(500, "未配置 qtools.media.scanScript（请在 application.yml 或环境变量 QTOOLS_MEDIA_SCANSCRIPT 中提供）")
	}
	return nil
}

// ---------------- mode / 参数校验（照抄 Java 的文案） ----------------

func scanNormalizeMode(typ, mode string) (string, error) {
	raw := mode
	if raw == "" {
		// 旧参数兜底：type=thumb → thumb，其余（含空）→ scan
		if strings.TrimSpace(typ) == "thumb" {
			raw = "thumb"
		} else {
			raw = "scan"
		}
	} else {
		raw = strings.ToLower(strings.TrimSpace(raw))
	}
	tokens := make([]string, 0, 2)
	for _, part := range strings.Split(raw, ",") {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		if !scanContains(scanModeAtoms, token) {
			return "", store.NewError(400, "mode 不支持："+token+"（可用 "+strings.Join(scanModeAtoms, " / ")+"，组合模式写成 sprite,preview）")
		}
		if !scanContains(tokens, token) {
			tokens = append(tokens, token)
		}
	}
	if len(tokens) == 0 {
		return "", store.NewError(400, "mode 不能为空（可用 "+strings.Join(scanModeAtoms, " / ")+" 或 sprite,preview）")
	}
	if len(tokens) > 1 {
		for _, single := range scanSingleOnly {
			if scanContains(tokens, single) {
				return "", store.NewError(400, "mode="+single+" 不能与其他 mode 组合（组合只允许 sprite,preview）")
			}
		}
	}
	for _, single := range []string{"enrich", "backfill-hash", "fix-poster", "export"} {
		if scanContains(tokens, single) {
			return single, nil
		}
	}
	if scanContains(tokens, "scan") {
		return "full", nil
	}
	if scanContains(tokens, "thumb") || scanContains(tokens, "photo-preview") {
		return "thumb", nil
	}
	if scanContains(tokens, "gc") {
		return "gc", nil
	}
	generate := make([]string, 0, 2)
	for _, name := range []string{"sprite", "preview"} {
		if scanContains(tokens, name) {
			generate = append(generate, name)
		}
	}
	return strings.Join(generate, ","), nil
}

// scanDisplayMode 对应 Java displayModeOf：落库值 full 对用户仍叫 scan。
func scanDisplayMode(jobType string) string {
	if jobType == "full" {
		return "scan"
	}
	return jobType
}

// scanIsGenerateMode 对应 Java isGenerateMode：本期支持的三个 mode 都不是生成类。
func scanIsGenerateMode(jobType string) bool {
	return jobType == "thumb" || jobType == "sprite" || jobType == "preview" || jobType == "sprite,preview"
}

func scanModeOptions(jobType string, body map[string]any, ids []string) (scanOptions, error) {
	var opts scanOptions
	if albumMode := scanString(body["albumMode"]); albumMode != "" {
		if jobType != "full" {
			return opts, store.NewError(400, "albumMode 只对 mode=scan 生效（当前 mode="+scanDisplayMode(jobType)+"）")
		}
		normalized := strings.ToLower(albumMode)
		if normalized != "dir" && normalized != "prefix" {
			return opts, store.NewError(400, "albumMode 只接受 dir 或 prefix（收到："+albumMode+"）")
		}
		opts.albumMode = normalized
	}
	if exclude := scanString(body["exclude"]); exclude != "" {
		if jobType != "full" {
			return opts, store.NewError(400, "exclude 只对 mode=scan 生效（当前 mode="+scanDisplayMode(jobType)+"）")
		}
		if err := scanValidateExclude(exclude); err != nil {
			return opts, err
		}
		opts.exclude = exclude
	}
	force := scanLenientBool(body["force"])
	noFresh := scanLenientBool(body["noFresh"])
	generate := scanIsGenerateMode(jobType)
	if force && !generate {
		return opts, store.NewError(400, "force 只对 mode=thumb / sprite / preview 生效（当前 mode="+
			scanDisplayMode(jobType)+"，该 mode 没有可重建的派生产物，请去掉 force）")
	}
	if noFresh && !generate {
		return opts, store.NewError(400, "noFresh 只对 mode=thumb / sprite / preview 生效（当前 mode="+scanDisplayMode(jobType)+"）")
	}
	if noFresh && force {
		return opts, store.NewError(400, "noFresh 与 force 互相矛盾：force 要重建全部，noFresh 是产物存在即跳过")
	}
	if len(ids) > 0 && !generate {
		return opts, store.NewError(400, "videoIds 只对 mode=thumb / sprite / preview 生效（当前 mode="+scanDisplayMode(jobType)+"）")
	}
	return opts, nil
}

// scanVideoIDs 对应 Java stringsValue + normalizeVideoIds 的形状部分。
func scanVideoIDs(value any) ([]string, error) {
	if value == nil {
		return nil, nil
	}
	list, ok := value.([]any)
	if !ok {
		return nil, store.NewError(400, "videoIds 必须是数组")
	}
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, item := range list {
		text := scanString(item)
		if text == "" {
			return nil, store.NewError(400, "videoIds 里含空值")
		}
		if seen[text] {
			continue
		}
		if !scanVideoIDPattern.MatchString(text) {
			return nil, store.NewError(400, "videoIds 含非法 id："+text+"（只允许字母数字与 _-，最长 32 字符）")
		}
		seen[text] = true
		out = append(out, text)
	}
	if len(out) > scanMaxVideoIDs {
		return nil, store.NewError(400, "videoIds 最多 "+strconv.Itoa(scanMaxVideoIDs)+" 个（收到 "+strconv.Itoa(len(out))+"）")
	}
	return out, nil
}

func scanValidateExclude(exclude string) error {
	if utf8.RuneCountInString(exclude) > scanMaxExclude {
		return store.NewError(400, "exclude 过长（最多 "+strconv.Itoa(scanMaxExclude)+" 字符）")
	}
	for _, c := range exclude {
		if strings.ContainsRune(string(scanExcludeForbidden), c) {
			return store.NewError(400, "exclude 含非法字符 '"+string(c)+"'（只允许目录名文本，逗号分隔多个）")
		}
	}
	return nil
}

func scanCheckLimit(jobType string, limit int, hasLimit bool) error {
	if !hasLimit || limit == 0 {
		return nil
	}
	if limit < 0 || limit > scanMaxLimit {
		return store.NewError(400, "limit 必须是 0 ~ "+strconv.Itoa(scanMaxLimit)+" 的整数（0 或留空 = 不限）")
	}
	if !scanIsGenerateMode(jobType) && jobType != "enrich" {
		return store.NewError(400, "mode="+scanDisplayMode(jobType)+" 不支持 limit")
	}
	return nil
}

// ---------------- 子进程执行 ----------------

func (r *scanRunner) run(jobID int64, jobType string, opts scanOptions) {
	defer r.running.Store(0)
	begin := time.Now()
	tail := make([]string, 0, scanLogMaxLines)
	var counters [2]int
	exit := -1

	timeout := r.timeoutMinutes(jobType)
	finish := func() {
		status := "failed"
		if exit == 0 {
			status = "done"
		}
		if status == "done" && counters[1] == 0 {
			counters[1] = counters[0]
		}
		cost := time.Since(begin).Milliseconds()
		scanAppendLine(&tail, fmt.Sprintf("== 结束 status=%s exit=%d total=%d done=%d 耗时=%dms", status, exit, counters[0], counters[1], cost))
		if err := r.store.FinishScanJob(context.Background(), jobID, status, counters[0], counters[1], scanJoinTail(tail), time.Now()); err != nil {
			r.log.Error("finish scan job failed", "job", jobID, "err", err)
		}
		store.InvalidateIndex()
		r.log.Info("scan job finished", "job", jobID, "type", jobType, "status", status,
			"total", counters[0], "done", counters[1], "costMs", cost)
	}

	// 子进程工作目录必须先存在（脚本会把 import.sql / report.md 之类写进去）
	if err := os.MkdirAll(r.cfg.ScanOutPath, 0o755); err != nil {
		scanAppendLine(&tail, "== 执行异常："+err.Error())
		finish()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Minute)
	defer cancel()

	argv := r.buildCommand(jobType, opts)
	cmd := exec.CommandContext(ctx, r.cfg.NodePath, argv...)
	cmd.Dir = r.cfg.ScanOutPath
	cmd.Env = r.environ()
	// 与 Java redirectErrorStream(true) 同效果：stdout / stderr 汇到同一条管道
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	scanAppendLine(&tail, "== 开始执行 "+r.cfg.NodePath+" "+strings.Join(argv, " "))

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		scanAppendLine(&tail, "== 执行异常："+err.Error())
		finish()
		return
	}

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		scanner := bufio.NewScanner(pr)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		n := 0
		for scanner.Scan() {
			line := scanner.Text()
			scanAppendLine(&tail, line)
			scanParseLine(line, &counters)
			n++
			if n%10 == 0 {
				_ = r.store.UpdateScanProgress(context.Background(), jobID, counters[0], counters[1])
			}
		}
	}()
	waitErr := cmd.Wait()
	_ = pw.Close()
	<-readDone

	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		// Java 的 waitFor 在读完 stdout 之后才等，超时形同虚设；Go 侧 ctx 到期会真的杀进程
		scanAppendLine(&tail, "== 超时（"+strconv.Itoa(timeout)+" 分钟），已强杀子进程")
		exit = -2
	case waitErr != nil:
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			exit = ee.ExitCode()
		} else {
			scanAppendLine(&tail, "== 执行异常："+waitErr.Error())
			exit = -1
		}
	default:
		exit = 0
	}
	finish()
}

// buildCommand 对应 Java buildCommand：配置里的附加参数过白名单，开关只由后端按 mode 追加。
func (r *scanRunner) buildCommand(jobType string, opts scanOptions) []string {
	args := []string{r.cfg.ScanScript, "--out=" + r.cfg.ScanOutPath}
	// 受管开关：配置里写了也丢掉，避免「按钮点的是增量、实际跑的是全量重建」
	managed := []string{"--truncate", "--backfill-hash", "--fix-poster-path"}
	if opts.albumMode != "" {
		managed = append(managed, "--album-mode=")
	}
	if opts.exclude != "" {
		managed = append(managed, "--exclude=")
	}
	for _, token := range strings.Fields(r.cfg.ScanArgs) {
		drop := false
		for _, m := range managed {
			if token == m || strings.HasPrefix(token, m) {
				drop = true
				break
			}
		}
		if drop {
			continue
		}
		args = append(args, token)
	}
	switch jobType {
	case "backfill-hash":
		args = append(args, "--backfill-hash")
	case "fix-poster":
		args = append(args, "--fix-poster-path")
	}
	if opts.albumMode != "" {
		args = append(args, "--album-mode="+opts.albumMode)
	}
	if opts.exclude != "" {
		args = append(args, "--exclude="+opts.exclude)
	}
	return args
}

// environ 对应 Java applyToolEnv / applyMysqlEnv / MediaToolEnv.applyScan：配了才注入。
func (r *scanRunner) environ() []string {
	env := os.Environ()
	if r.cfg.FFmpeg != "" {
		env = append(env, "MS_FFMPEG="+r.cfg.FFmpeg)
	}
	if r.cfg.FFprobe != "" {
		env = append(env, "MS_FFPROBE="+r.cfg.FFprobe)
	}
	if r.cfg.MySQLClient != "" {
		env = append(env, "MS_MYSQL="+r.cfg.MySQLClient)
	}
	if r.cfg.CoverSuffixes != "" {
		env = append(env, "MS_COVER_SUFFIXES="+r.cfg.CoverSuffixes)
	}
	if r.cfg.MySQLPassword != "" {
		env = append(env, "MYSQL_PWD="+r.cfg.MySQLPassword)
	}
	return env
}

// timeoutMinutes 对应 Java timeoutMinutesOf：full → scanTimeoutMinutes，
// backfill-hash / fix-poster → maintainTimeoutMinutes，其余 → deriveTimeoutMinutes。
// 没配时按 Java MediaProperties 的字段缺省值（10 / 120 / 720）。
func (r *scanRunner) timeoutMinutes(jobType string) int {
	switch jobType {
	case "full":
		return scanOr(r.cfg.ScanTimeoutMinutes, 10)
	case "backfill-hash", "fix-poster":
		return scanOr(r.cfg.MaintainTimeoutMinutes, 120)
	default:
		return scanOr(r.cfg.DeriveTimeoutMinutes, 720)
	}
}

func scanOr(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

// scanParseLine 对应 Java parseFullLine：total 取源条数行，done 取落库回读行。
func scanParseLine(line string, counters *[2]int) {
	if m := scanSourceCounts.FindStringSubmatch(line); m != nil {
		counters[0] = scanSumGroups(m)
	}
	if m := scanLoadedCounts.FindStringSubmatch(line); m != nil {
		counters[1] = scanSumGroups(m)
	}
}

func scanSumGroups(m []string) int {
	sum := 0
	for _, g := range m[1:] {
		n, _ := strconv.Atoi(g)
		sum += n
	}
	return sum
}

// scanAppendLine 对应 Java appendLine：日志尾部只留最后 200 行。
func scanAppendLine(tail *[]string, line string) {
	*tail = append(*tail, line)
	if len(*tail) > scanLogMaxLines {
		*tail = (*tail)[len(*tail)-scanLogMaxLines:]
	}
}

// scanJoinTail 对应 Java joinTail：按字符数截到 60000，避免 TEXT 列被 MySQL 截断。
func scanJoinTail(tail []string) string {
	var sb strings.Builder
	for _, line := range tail {
		if utf8.RuneCountInString(sb.String())+utf8.RuneCountInString(line)+1 > scanLogMaxChars {
			break
		}
		sb.WriteString(line)
		sb.WriteString("\n")
	}
	return sb.String()
}

// ---------------- 视图 ----------------

func scanView(job *store.ScanJob) map[string]any {
	if job == nil {
		return map[string]any{"id": nil, "status": nil}
	}
	view := map[string]any{
		"id":         job.ID,
		"jobId":      job.ID,
		"type":       job.Type,
		"status":     job.Status,
		"total":      job.Total,
		"done":       job.Done,
		"startedAt":  job.StartedAt.Format(scanDateFormat),
		"finishedAt": nil,
	}
	if job.FinishedAt.Valid {
		view["finishedAt"] = job.FinishedAt.Time.Format(scanDateFormat)
		view["costMs"] = job.FinishedAt.Time.Sub(job.StartedAt).Milliseconds()
	}
	view["logTail"] = scanTailLines(job.Log.String)
	return view
}

// scanTailLines 对应 Java tailLines：按换行切开取最后 200 段、跳过空串。
func scanTailLines(logText string) []string {
	lines := make([]string, 0)
	if logText == "" {
		return lines
	}
	all := strings.Split(logText, "\n")
	from := len(all) - scanLogMaxLines
	if from < 0 {
		from = 0
	}
	for _, line := range all[from:] {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// ---------------- 取值（Java MediaBodyParser 口径） ----------------

// scanString 对应 stringValue：trim 后空串 / "null" 都算没有。
func scanString(v any) string {
	if v == nil {
		return ""
	}
	text := strings.TrimSpace(fmt.Sprint(v))
	if text == "" || text == "null" {
		return ""
	}
	return text
}

// scanLenientBool 对应 booleanValue：只认 true / "true" / 1 / "1"，其余一律 false。
func scanLenientBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		lower := strings.ToLower(strings.TrimSpace(x))
		return lower == "true" || lower == "1"
	default:
		return false
	}
}

// scanInteger 对应 integerValue：非整数给 400（而不是落到 500）。
func scanInteger(v any) (int, bool, error) {
	if v == nil {
		return 0, false, nil
	}
	switch x := v.(type) {
	case float64:
		return int(x), true, nil
	case string:
		text := scanString(x)
		if text == "" {
			return 0, false, nil
		}
		n, err := strconv.Atoi(text)
		if err != nil {
			return 0, true, store.NewError(400, "limit 必须是整数")
		}
		return n, true, nil
	default:
		return 0, true, store.NewError(400, "limit 必须是整数")
	}
}

func scanContains(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
