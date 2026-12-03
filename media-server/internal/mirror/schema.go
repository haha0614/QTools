package mirror

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// Column 是 information_schema.columns 里建表要用的那几项。
type Column struct {
	Name     string
	DataType string // varchar / bigint / datetime / decimal …
	NotNull  bool
	PK       bool
}

// Index 是 information_schema.statistics 聚合后的一条索引。
type Index struct {
	Name    string
	Unique  bool
	Columns []string
}

// ColumnsOf 读一张表的列（按建表顺序）。
func ColumnsOf(ctx context.Context, my *sql.DB, table string) ([]Column, error) {
	rs, err := my.QueryContext(ctx, `SELECT c.column_name, c.data_type, c.is_nullable, c.column_key
		FROM information_schema.columns c
		WHERE c.table_schema = DATABASE() AND c.table_name = ?
		ORDER BY c.ordinal_position`, table)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []Column
	for rs.Next() {
		var c Column
		var nullable, key string
		if err := rs.Scan(&c.Name, &c.DataType, &nullable, &key); err != nil {
			return nil, err
		}
		c.NotNull = nullable == "NO"
		c.PK = key == "PRI"
		out = append(out, c)
	}
	return out, rs.Err()
}

// IndexesOf 读一张表除主键以外的全部索引（主键已写进建表语句）。
func IndexesOf(ctx context.Context, my *sql.DB, table string) ([]Index, error) {
	rs, err := my.QueryContext(ctx, `SELECT i.index_name, i.non_unique, i.cols
		FROM (SELECT index_name, non_unique,
		             GROUP_CONCAT(column_name ORDER BY seq_in_index SEPARATOR ',') AS cols
	              FROM information_schema.statistics
	             WHERE table_schema = DATABASE() AND table_name = ? AND index_name <> 'PRIMARY'
	             GROUP BY index_name, non_unique) i
		ORDER BY i.index_name`, table)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []Index
	for rs.Next() {
		var ix Index
		var nonUnique int
		var cols string
		if err := rs.Scan(&ix.Name, &nonUnique, &cols); err != nil {
			return nil, err
		}
		ix.Unique = nonUnique == 0
		ix.Columns = strings.Split(cols, ",")
		out = append(out, ix)
	}
	return out, rs.Err()
}

// declaration 决定一列在 SQLite 里的声明类型，目标是「读出来与 MySQL 一致」：
//
//   - 文本类 → TEXT COLLATE uca_ai：排序、等值、DISTINCT 与 utf8mb4_0900_ai_ci 一致
//   - 整数类（含 tinyint / year）→ INTEGER
//   - decimal / float → NUMERIC：存 REAL，比较与求和才是数值语义（存 TEXT 会让 dur > 100 恒为真）
//   - datetime / timestamp / date → 保留原名：modernc 据此返回 time.Time（store 里这些列都按 sql.NullTime 扫）
//   - 其它 → BLOB：不加亲和性，原样存
func declaration(dataType string) string {
	switch dataType {
	case "varchar", "char", "text", "tinytext", "mediumtext", "longtext":
		return "TEXT COLLATE " + Collation
	case "tinyint", "smallint", "mediumint", "int", "bigint", "year":
		return "INTEGER"
	case "decimal", "float", "double":
		return "NUMERIC"
	case "datetime", "timestamp", "date":
		return dataType
	default:
		return "BLOB"
	}
}

// timeLike 表示这列读出来会是 time.Time（校验时按时间解析）。
func timeLike(dataType string) bool {
	switch dataType {
	case "datetime", "timestamp", "date":
		return true
	}
	return false
}

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// CreateTableSQL 生成建表语句。生成列（如 media_photo.path_key 的 md5(...)）当普通列建——
// 镜像只读，值由 MySQL 现算后照拷，不在 SQLite 里复刻表达式。
func CreateTableSQL(table string, cols []Column) string {
	defs := make([]string, 0, len(cols)+1)
	var pk []string
	for _, c := range cols {
		def := quoteIdent(c.Name) + " " + declaration(c.DataType)
		if c.NotNull && !c.PK {
			def += " NOT NULL"
		}
		if c.PK {
			pk = append(pk, quoteIdent(c.Name))
		}
		defs = append(defs, def)
	}
	if len(pk) > 0 {
		defs = append(defs, "PRIMARY KEY ("+strings.Join(pk, ", ")+")")
	}
	return fmt.Sprintf("CREATE TABLE %s (\n  %s\n)", quoteIdent(table), strings.Join(defs, ",\n  "))
}

// CreateIndexSQL 生成建索引语句；索引列两边都加引号，顺序照搬 MySQL。
func CreateIndexSQL(table string, ix Index) (string, error) {
	if len(ix.Columns) == 0 {
		return "", fmt.Errorf("索引 %s.%s 没有列", table, ix.Name)
	}
	cols := make([]string, 0, len(ix.Columns))
	for _, c := range ix.Columns {
		cols = append(cols, quoteIdent(c))
	}
	kind := "INDEX"
	if ix.Unique {
		kind = "UNIQUE INDEX"
	}
	return fmt.Sprintf("CREATE %s %s ON %s (%s)", kind, quoteIdent(ix.Name), quoteIdent(table), strings.Join(cols, ", ")), nil
}

// insertSQL 生成带显式列名的 INSERT（不依赖两边列顺序一致）。
func insertSQL(table string, cols []Column) string {
	names := make([]string, 0, len(cols))
	ph := make([]string, 0, len(cols))
	for _, c := range cols {
		names = append(names, quoteIdent(c.Name))
		ph = append(ph, "?")
	}
	return "INSERT INTO " + quoteIdent(table) + " (" + strings.Join(names, ",") + ") VALUES (" + strings.Join(ph, ",") + ")"
}

// requireColumns 读表的列，并确认表确实存在（列数为 0 视为不存在）。
func requireColumns(ctx context.Context, my *sql.DB, table string) ([]Column, error) {
	cols, err := ColumnsOf(ctx, my, table)
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("MySQL 里没有表 %s", table)
	}
	return cols, nil
}
