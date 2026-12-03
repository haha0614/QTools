package mirror

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Stats 是一次导入的结果。
type Stats struct {
	Tables   int
	Rows     int64
	Bytes    int64
	Duration time.Duration
}

// metaTable 记录镜像自身的元信息（来源、导入时间、表清单），healthz 与校验会读。
const metaTable = "_mirror_meta"

// Import 把 tables 从 MySQL 整表拷进 file。
//
// my 必须是「文本协议」连接：DSN 不能带 parseTime=true，否则日期列会先被解析成 time.Time，
// 拷进 SQLite 的就不是 MySQL 的原文。store 的连接带 parseTime，调用方要另开一个。
//
// 写法：先写 file+".tmp"，全部成功后再原子替换 file，中途失败不会留下半截镜像。
// 生成列（media_photo.path_key 的 md5(...)）由 MySQL 现算后照拷，不在 SQLite 里复刻表达式。
func Import(ctx context.Context, my *sql.DB, file string, tables []string) (*Stats, error) {
	if len(tables) == 0 {
		return nil, fmt.Errorf("没有要导入的表")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	tmp := file + ".tmp"
	for _, f := range []string{tmp, tmp + "-wal", tmp + "-shm", tmp + "-journal"} {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	lite, err := Open(tmp)
	if err != nil {
		return nil, err
	}
	defer lite.Close()
	lite.SetMaxOpenConns(1)

	start := time.Now()
	stats := &Stats{}
	tx, err := lite.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	type pending struct {
		table string
		index []Index
	}
	var indexes []pending
	for _, t := range tables {
		cols, err := requireColumns(ctx, my, t)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		ix, err := IndexesOf(ctx, my, t)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, CreateTableSQL(t, cols)); err != nil {
			_ = tx.Rollback()
			return nil, fmt.Errorf("建表 %s: %w", t, err)
		}
		n, err := copyInto(ctx, my, tx, t, cols)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		stats.Tables++
		stats.Rows += n
		indexes = append(indexes, pending{table: t, index: ix})
	}
	if _, err := tx.ExecContext(ctx, "CREATE TABLE "+quoteIdent(metaTable)+" (key TEXT PRIMARY KEY, value TEXT NOT NULL)"); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+quoteIdent(metaTable)+" (key, value) VALUES ('source','mysql'),('imported_at',?),('tables',?),('schema_version','1')",
		time.Now().Format(time.RFC3339), strings.Join(tables, ",")); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	// 索引放在灌完数据之后建：比边插边维护索引快得多
	itx, err := lite.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	for _, p := range indexes {
		for _, ix := range p.index {
			q, err := CreateIndexSQL(p.table, ix)
			if err == nil {
				_, err = itx.ExecContext(ctx, q)
			}
			if err != nil {
				_ = itx.Rollback()
				return nil, fmt.Errorf("建索引 %s: %w", p.table, err)
			}
		}
	}
	if err := itx.Commit(); err != nil {
		return nil, err
	}
	if err := lite.Close(); err != nil {
		return nil, err
	}

	fi, err := os.Stat(tmp)
	if err != nil {
		return nil, err
	}
	stats.Bytes = fi.Size()
	if err := os.Rename(tmp, file); err != nil {
		return nil, fmt.Errorf("替换镜像文件失败（是否有 media-server 正开着 %s？先停掉再导入）: %w", file, err)
	}
	stats.Duration = time.Since(start)
	return stats, nil
}

// Meta 读镜像里的元信息（source / imported_at / tables）。
func Meta(ctx context.Context, lite *sql.DB) (map[string]string, error) {
	rs, err := lite.QueryContext(ctx, "SELECT key, value FROM "+quoteIdent(metaTable))
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := map[string]string{}
	for rs.Next() {
		var k, v string
		if err := rs.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rs.Err()
}

func mysqlQuote(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }

// copyInto 整表拷贝。值一律按 MySQL 文本协议的原文写入，由列的声明类型决定亲和性：
// INTEGER 列拿到 "105909" 会存成整数，NUMERIC 列拿到 "7551.60" 存成 REAL，文本列原样存。
func copyInto(ctx context.Context, my *sql.DB, tx *sql.Tx, table string, cols []Column) (int64, error) {
	names := make([]string, 0, len(cols))
	for _, c := range cols {
		names = append(names, mysqlQuote(c.Name))
	}
	rs, err := my.QueryContext(ctx, "SELECT "+strings.Join(names, ",")+" FROM "+mysqlQuote(table))
	if err != nil {
		return 0, fmt.Errorf("读 %s: %w", table, err)
	}
	defer rs.Close()

	n := len(cols)
	raw := make([]sql.RawBytes, n)
	ptrs := make([]any, n)
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	args := make([]any, n)
	stmt, err := tx.PrepareContext(ctx, insertSQL(table, cols))
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	var count int64
	for rs.Next() {
		if err := rs.Scan(ptrs...); err != nil {
			return 0, fmt.Errorf("%s: %w", table, err)
		}
		for i := range raw {
			if raw[i] == nil {
				args[i] = nil
			} else {
				args[i] = string(raw[i])
			}
		}
		count++
		if _, err := stmt.ExecContext(ctx, args...); err != nil {
			return 0, fmt.Errorf("%s 第 %d 行: %w", table, count, err)
		}
	}
	return count, rs.Err()
}
