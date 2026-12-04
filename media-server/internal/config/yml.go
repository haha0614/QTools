// Package config 读取与 Java 同源的 Spring 配置（application.yml，可再叠加 secret.yml）。
//
// 为什么要有它：8080 的 Java 用 --spring.config.additional-location=file:config/ 加载部署机上的
// application.yml，而 Go 版第一版把 qtools.media.* 手抄成 main.go 的内置默认值 —— 抄的是 jar 里
// 那份模板，不是部署机实际加载的那份。本机两份只差一个 --assign-by=rule，真跑扫描就会按另一套
// 规则归册（HANDOFF §37.41）。有了 -config，部署机改 yml 两边一起生效，不再有第二份真相。
//
// 只取 media-server 用得到的键；其余键原样忽略（包括它们的占位符，不做校验）。
package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Media 对应 qtools.media.* 里 Go 版用到的键。缺项保持零值，由 main.go 回落到内置默认值。
type Media struct {
	RootPath      string
	ThumbsPath    string
	FFmpeg        string
	FFprobe       string
	MySQLClient   string
	TrashPath     string
	NodePath      string
	ScanScript    string
	ScanOutPath   string
	ScanArgs      string
	CoverSuffixes []string
	SQLitePath    string // qtools.media.sqlitePath：SQLite 镜像文件
	SQLiteMode    string // qtools.media.sqliteMode：off / shadow / read

	SQLiteSyncSeconds int // qtools.media.sqliteSyncSeconds：read 模式轮询外部写的间隔（秒）

	MaxFrame int // qtools.media.maxFrame：实时取帧的并发上限（缺省 4）

	ScanTimeoutMinutes     int // type=full
	MaintainTimeoutMinutes int // backfill-hash / fix-poster
	DeriveTimeoutMinutes   int // 其余 mode（thumb / sprite / preview / gc）
}

// DB 是数据库连接信息（Go 版不再内置口令，全部从这里 / 环境变量来）。
type DB struct {
	URL      string // spring.datasource.druid.master.url（jdbc:mysql://…，可缺省）
	Username string // spring.datasource.druid.master.username（缺省 root）
	Password string // spring.datasource.druid.master.password（secret.yml 或环境变量）
	Port     int    // qtools.db.port（缺省 3307）
}

// File 是一次加载的结果。Home 是 qtools.home 的解析值（占位符 ${qtools.home:...} 用它展开）。
type File struct {
	Home       string
	Media      Media
	DB         DB
	JWTSecret  string // qtools.app.jwt.secret（部署时在 secret.yml 里）
	SecretFile string // 提供库口令的那个文件（扫描脚本的 --secret= 用它）
}

// Load 依次读取 paths 并按「后者覆盖前者」合并（同 Spring additional-location 的顺序语义）。
// homeFlag 是 -home 传入的值；为空时依次看环境变量 QTOOLS_HOME、yml 里的 qtools.home。
func Load(paths []string, homeFlag string) (*File, error) {
	root := map[string]any{}
	var secretFile string
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("读取配置 %s：%w", p, err)
		}
		var doc map[string]any
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("解析配置 %s：%w", p, err)
		}
		merge(root, doc)
		if pw, _ := dig(doc, "spring", "datasource", "druid", "master", "password").(string); strings.TrimSpace(pw) != "" {
			secretFile = p
		}
	}

	res := &resolver{env: os.Getenv}
	home := strings.TrimSpace(homeFlag)
	if home == "" {
		home = strings.TrimSpace(res.env("QTOOLS_HOME"))
	}
	if home == "" {
		// yml 里的 qtools.home 自身也写成了 ${qtools.home:缺省} 时只取缺省部分，不递归（Java 禁止这种自引用）
		rawHome, _ := dig(root, "qtools", "home").(string)
		home = strings.TrimSpace(res.defaultsOnly(rawHome))
	}
	res.home = home

	var m Media
	strKeys := []struct {
		keys []string
		dst  *string
	}{
		{[]string{"qtools", "media", "rootPath"}, &m.RootPath},
		{[]string{"qtools", "media", "thumbsPath"}, &m.ThumbsPath},
		{[]string{"qtools", "media", "ffmpeg"}, &m.FFmpeg},
		{[]string{"qtools", "media", "ffprobe"}, &m.FFprobe},
		{[]string{"qtools", "media", "mysqlClient"}, &m.MySQLClient},
		{[]string{"qtools", "media", "trashPath"}, &m.TrashPath},
		{[]string{"qtools", "media", "nodePath"}, &m.NodePath},
		{[]string{"qtools", "media", "scanScript"}, &m.ScanScript},
		{[]string{"qtools", "media", "scanOutPath"}, &m.ScanOutPath},
		{[]string{"qtools", "media", "scanArgs"}, &m.ScanArgs},
		{[]string{"qtools", "media", "sqlitePath"}, &m.SQLitePath},
		{[]string{"qtools", "media", "sqliteMode"}, &m.SQLiteMode},
	}
	for _, k := range strKeys {
		s, _ := dig(root, k.keys...).(string)
		v, err := res.resolve(s, strings.Join(k.keys, "."))
		if err != nil {
			return nil, err
		}
		*k.dst = strings.TrimSpace(v)
	}

	var secret string
	if s, _ := dig(root, "qtools", "app", "jwt", "secret").(string); s != "" {
		v, err := res.resolve(s, "qtools.app.jwt.secret")
		if err != nil {
			return nil, err
		}
		secret = strings.TrimSpace(v)
	}

	var db DB
	for _, k := range []struct {
		keys []string
		dst  *string
	}{
		{[]string{"spring", "datasource", "druid", "master", "url"}, &db.URL},
		{[]string{"spring", "datasource", "druid", "master", "username"}, &db.Username},
		{[]string{"spring", "datasource", "druid", "master", "password"}, &db.Password},
	} {
		s, _ := dig(root, k.keys...).(string)
		v, err := res.resolve(s, strings.Join(k.keys, "."))
		if err != nil {
			return nil, err
		}
		*k.dst = strings.TrimSpace(v)
	}
	db.Port = intOf(root, "qtools", "db", "port")

	m.CoverSuffixes = listOf(root, "qtools", "media", "scan", "coverSuffixes")
	m.SQLiteSyncSeconds = intOf(root, "qtools", "media", "sqliteSyncSeconds")
	m.MaxFrame = intOf(root, "qtools", "media", "maxFrame")
	m.ScanTimeoutMinutes = intOf(root, "qtools", "media", "scanTimeoutMinutes")
	m.MaintainTimeoutMinutes = intOf(root, "qtools", "media", "maintainTimeoutMinutes")
	m.DeriveTimeoutMinutes = intOf(root, "qtools", "media", "deriveTimeoutMinutes")

	return &File{Home: home, Media: m, DB: db, JWTSecret: secret, SecretFile: secretFile}, nil
}

// ---------------- 解析辅助 ----------------

var placeholder = regexp.MustCompile(`\$\{([^}:]+)(?::([^}]*))?\}`)

type resolver struct {
	home string
	env  func(string) string
}

// resolve 展开 ${name} / ${name:缺省}：qtools.home 取 -home > QTOOLS_HOME > yml；
// 其它 name 按环境变量找（原名，再去掉点号全大写），都没有就用缺省，缺省也没有才报错（同 Spring 的
// Could not resolve placeholder —— 宁可启动失败，也不要带着未展开的占位符去跑）。
func (r *resolver) resolve(s, where string) (string, error) {
	if !strings.Contains(s, "${") {
		return s, nil
	}
	var firstErr error
	out := placeholder.ReplaceAllStringFunc(s, func(tok string) string {
		m := placeholder.FindStringSubmatch(tok)
		name := m[1]
		if name == "qtools.home" && r.home != "" {
			return r.home
		}
		if v := r.env(name); v != "" {
			return v
		}
		if v := r.env(relaxedEnvName(name)); v != "" {
			return v
		}
		// 有冒号才有缺省值（缺省可以是空串）；没冒号又找不到环境变量才是错误
		if strings.Contains(tok, ":") {
			return m[2]
		}
		if firstErr == nil {
			firstErr = fmt.Errorf("配置 %s 的占位符 ${%s} 无法解析（没有环境变量也没有缺省值）", where, name)
		}
		return tok
	})
	return out, firstErr
}

// defaultsOnly 只展开成占位符自带的缺省值（给 qtools.home 自己用，避免自引用）。
func (r *resolver) defaultsOnly(s string) string {
	return placeholder.ReplaceAllStringFunc(s, func(tok string) string {
		return placeholder.FindStringSubmatch(tok)[2]
	})
}

func relaxedEnvName(name string) string {
	return strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(name))
}

// dig 按路径取嵌套 map 里的值；中途不是 map 或键不存在返回 nil。
func dig(m map[string]any, keys ...string) any {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		if cur, ok = mm[k]; !ok {
			return nil
		}
	}
	return cur
}

func listOf(m map[string]any, keys ...string) []string {
	raw, ok := dig(m, keys...).([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func intOf(m map[string]any, keys ...string) int {
	switch v := dig(m, keys...).(type) {
	case int:
		return v
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	}
	return 0
}

// merge 把 src 深合并进 dst：嵌套 map 递归，其它值整体覆盖（列表不拼接）。
func merge(dst, src map[string]any) {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				merge(dm, sm)
				continue
			}
		}
		dst[k] = v
	}
}
