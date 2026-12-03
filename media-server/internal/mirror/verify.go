package mirror

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// TableDiff 是一张表的校验结果。Diffs 为 0 表示两边逐行一致。
type TableDiff struct {
	Table string
	Rows  int64 // 两边行数的较大者
	Diffs int64
	First string // 第一处差异的样本
}

// OK 表示这张表逐行一致。
func (d TableDiff) OK() bool { return d.Diffs == 0 }

// Verify 逐行比对 MySQL 与镜像：每张表按稳定顺序（主键，无主键则全列）同时遍历两边，
// 每个值归一后比较。my 与 Import 用同一个文本协议连接。
//
// 归一口径：日期按解析后的时间比（MySQL 是文本，SQLite 是 time.Time）；带小数点的数字去掉末尾的 0
// （MySQL 的 decimal 是 "7551.60"，SQLite 存成 REAL 后是 7551.6）；其余原样。
func Verify(ctx context.Context, my, lite *sql.DB, tables []string) ([]TableDiff, error) {
	out := make([]TableDiff, 0, len(tables))
	for _, t := range tables {
		cols, err := requireColumns(ctx, my, t)
		if err != nil {
			return nil, err
		}
		d, err := verifyTable(ctx, my, lite, t, cols)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t, err)
		}
		out = append(out, d)
	}
	return out, nil
}

func verifyTable(ctx context.Context, my, lite *sql.DB, table string, cols []Column) (TableDiff, error) {
	d := TableDiff{Table: table}
	keys := orderKeys(cols)
	mysqlCols, liteCols := make([]string, 0, len(cols)), make([]string, 0, len(cols))
	for _, k := range keys {
		mysqlCols = append(mysqlCols, mysqlQuote(k))
		liteCols = append(liteCols, quoteIdent(k))
	}
	mysqlList, liteList := make([]string, 0, len(cols)), make([]string, 0, len(cols))
	for _, c := range cols {
		mysqlList = append(mysqlList, mysqlQuote(c.Name))
		liteList = append(liteList, quoteIdent(c.Name))
	}
	ra, err := my.QueryContext(ctx, "SELECT "+strings.Join(mysqlList, ",")+" FROM "+mysqlQuote(table)+" ORDER BY "+strings.Join(mysqlCols, ", "))
	if err != nil {
		return d, err
	}
	defer ra.Close()
	rb, err := lite.QueryContext(ctx, "SELECT "+strings.Join(liteList, ",")+" FROM "+quoteIdent(table)+" ORDER BY "+strings.Join(liteCols, ", "))
	if err != nil {
		return d, err
	}
	defer rb.Close()

	n := len(cols)
	va, pa := make([]any, n), make([]any, n)
	vb, pb := make([]any, n), make([]any, n)
	for i := 0; i < n; i++ {
		pa[i], pb[i] = &va[i], &vb[i]
	}
	note := func(row int64, format string, a ...any) {
		if d.First == "" {
			d.First = fmt.Sprintf("第 %d 行: ", row) + fmt.Sprintf(format, a...)
		}
	}
	var count int64
	for {
		hasA, hasB := ra.Next(), rb.Next()
		if !hasA && !hasB {
			break
		}
		count++
		if !hasA || !hasB {
			d.Diffs++
			note(count, "行数不一致（一边已经没有行了）")
			continue
		}
		if err := ra.Scan(pa...); err != nil {
			return d, err
		}
		if err := rb.Scan(pb...); err != nil {
			return d, err
		}
		for i, c := range cols {
			if x, y := norm(va[i], c.DataType), norm(vb[i], c.DataType); x != y {
				d.Diffs++
				note(count, "%s: mysql=%s sqlite=%s", c.Name, x, y)
				break
			}
		}
	}
	if err := ra.Err(); err != nil {
		return d, err
	}
	if err := rb.Err(); err != nil {
		return d, err
	}
	d.Rows = count
	return d, nil
}

// orderKeys：有主键按主键；没有主键的表（media_video_tag / media_video_actor）按全部列。
func orderKeys(cols []Column) []string {
	var keys []string
	for _, c := range cols {
		if c.PK {
			keys = append(keys, c.Name)
		}
	}
	if len(keys) == 0 {
		for _, c := range cols {
			keys = append(keys, c.Name)
		}
	}
	return keys
}

var (
	decimalText = regexp.MustCompile(`^-?\d+\.\d+$`)
	timeLayouts = []string{"2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05", "2006-01-02"}
)

// norm 把一个值归一成可比较的字符串。
func norm(v any, dataType string) string {
	switch x := v.(type) {
	case nil:
		return "<NULL>"
	case time.Time:
		return x.Format("2006-01-02 15:04:05.999999999")
	case []byte:
		return normText(string(x), dataType)
	case string:
		return normText(x, dataType)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "1"
		}
		return "0"
	default:
		return fmt.Sprint(x)
	}
}

func normText(s, dataType string) string {
	if timeLike(dataType) {
		for _, layout := range timeLayouts {
			if t, err := time.Parse(layout, s); err == nil {
				return t.Format("2006-01-02 15:04:05.999999999")
			}
		}
		return s
	}
	if decimalText.MatchString(s) {
		s = strings.TrimRight(s, "0")
		return strings.TrimSuffix(s, ".")
	}
	return s
}
