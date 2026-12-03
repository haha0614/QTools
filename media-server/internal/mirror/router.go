package mirror

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Router 把 Store 的 SQL 按涉及的表分流：
//
//   - 只涉及目录表（Catalog）的语句 → SQLite，并改写成 SQLite 方言（见 Rewrite）
//   - 同时涉及目录表与其它表（账号 / 用户数据）的语句 → MySQL 原样执行：两边没法 join，
//     而且这些表以 MySQL 为准，镜像里根本没有
//   - 不涉及目录表的语句 → MySQL 原样执行
//
// 写语句：ReadOnly（影子模式）下，纯目录表的写报 ErrReadOnly（GET 里不该出现，出现就是 bug），
// 其它写不执行、静默成功——真正的请求已经在正主那边写过一次，影子不能写第二遍。
// 非 ReadOnly 时写全部落回 MySQL：事实源仍是 MySQL，镜像只负责读。
type Router struct {
	MySQL    *sql.DB
	SQLite   *sql.DB
	ReadOnly bool

	// OnCatalogWrite 在目录表写落 MySQL 成功之后回调，参数是这条语句涉及的目录表。
	// 同步器拿它做"写后立刻刷镜像"；为 nil 时不通知。
	OnCatalogWrite func(tables []string)
}

// ErrReadOnly：影子里的目录表不可写。
var ErrReadOnly = errors.New("mirror: SQLite 镜像是只读的，目录表要写回 MySQL")

// ExecContext 见 Router 的说明。
func (r *Router) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	catalog, other := classify(query)
	if r.ReadOnly {
		if catalog && !other {
			return nil, ErrReadOnly
		}
		return noopResult{}, nil
	}
	res, err := r.MySQL.ExecContext(ctx, query, args...)
	if err == nil && catalog && r.OnCatalogWrite != nil {
		if ts := catalogTables(query); len(ts) > 0 {
			r.OnCatalogWrite(ts)
		}
	}
	return res, err
}

var reStringLit = regexp.MustCompile(`'(?:[^']|'')*'|"(?:[^"]|"")*"`)

// catalogTables 列出这条语句里出现的目录表（去重，保持出现顺序）。
// 先去掉字符串字面量，免得把 'media_tag' 这种值当成表名去刷一遍。
func catalogTables(query string) []string {
	var out []string
	for _, tok := range identRe.FindAllString(reStringLit.ReplaceAllString(query, "''"), -1) {
		l := strings.ToLower(tok)
		if slices.Contains(Catalog, l) && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// QueryContext 见 Router 的说明。
func (r *Router) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if r.useSQLite(query) {
		return r.SQLite.QueryContext(ctx, Rewrite(query), args...)
	}
	return r.MySQL.QueryContext(ctx, query, args...)
}

// QueryRowContext 见 Router 的说明。
func (r *Router) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if r.useSQLite(query) {
		return r.SQLite.QueryRowContext(ctx, Rewrite(query), args...)
	}
	return r.MySQL.QueryRowContext(ctx, query, args...)
}

func (r *Router) useSQLite(query string) bool {
	catalog, other := classify(query)
	return r.SQLite != nil && catalog && !other
}

// noopResult 是影子里「没执行但当作成功」的写结果。
type noopResult struct{}

func (noopResult) LastInsertId() (int64, error) { return 0, nil }
func (noopResult) RowsAffected() (int64, error) { return 0, nil }

// NonCatalog 是 Store 会碰到、但不进镜像的表：用户数据、账号、扫描任务、编辑策略。
var NonCatalog = []string{
	"media_favorite", "media_recent", "media_playlist", "media_playlist_item", "media_saved_filter",
	"media_owner", "media_scan_job", "media_event", "media_event_archive", "media_stats_daily",
	"app_user", "app_user_token", "app_user_identity", "sys_config",
}

var identRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// classify 判断一条 SQL 涉及哪些表。认不出来的 media_* / app_* / sys_* 名字一律当「其它表」：
// 宁可少走 SQLite，也不要把读了用户数据的语句错判成纯目录语句。
func classify(query string) (catalog, other bool) {
	for _, tok := range identRe.FindAllString(query, -1) {
		l := strings.ToLower(tok)
		switch {
		case slices.Contains(Catalog, l):
			catalog = true
		case slices.Contains(NonCatalog, l):
			other = true
		case strings.HasPrefix(l, "media_") || strings.HasPrefix(l, "app_") || strings.HasPrefix(l, "sys_"):
			other = true
		}
	}
	return catalog, other
}

var (
	reInsertIgnore = regexp.MustCompile(`(?i)\bINSERT\s+IGNORE\b`)
	reGroupConcat  = regexp.MustCompile(`(?is)\bGROUP_CONCAT\(\s*(.+?)\s+ORDER\s+BY\s+(.+?)\s+SEPARATOR\s+('(?:[^']|'')*')\s*\)`)
	reCurrentTS    = regexp.MustCompile(`(?i)\bCURRENT_TIMESTAMP(?:\(\d\))?`)
)

// Rewrite 把 store 里的 MySQL 方言改写成 SQLite 能跑的。store 的 SQL 只有这三种写法两边不同
// （2026-12-03 盘点：INSERT IGNORE 4 处、GROUP_CONCAT … SEPARATOR 6 处、CURRENT_TIMESTAMP 2 处）：
//
//	INSERT IGNORE …                         → INSERT OR IGNORE …
//	GROUP_CONCAT(x ORDER BY y SEPARATOR 's') → GROUP_CONCAT(x, 's' ORDER BY y)   （SQLite 3.44+）
//	CURRENT_TIMESTAMP / CURRENT_TIMESTAMP(3) → now()                              （SQLite 原生的是 UTC）
//
// 其它写法（CONCAT / COALESCE / IFNULL / LIMIT ?,? / 反引号标识符）两边一致，不动。
func Rewrite(query string) string {
	q := reInsertIgnore.ReplaceAllString(query, "INSERT OR IGNORE")
	q = reGroupConcat.ReplaceAllString(q, "GROUP_CONCAT($1, $3 ORDER BY $2)")
	return reCurrentTS.ReplaceAllString(q, "now()")
}
