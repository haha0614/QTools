package mirror

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// TestImportAndVerify 对着真实 MySQL 做一次「导入 → 逐行校验」。
// 默认跳过；设了 MIRROR_TEST_MYSQL_DSN（文本协议，不能带 parseTime=true）才跑：
//
//	MIRROR_TEST_MYSQL_DSN='root:***@tcp(127.0.0.1:3307)/qtools?charset=utf8mb4&loc=Local' go test ./internal/mirror -run TestImportAndVerify -v
func TestImportAndVerify(t *testing.T) {
	dsn := os.Getenv("MIRROR_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("没有 MIRROR_TEST_MYSQL_DSN，跳过")
	}
	my, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer my.Close()
	my.SetMaxOpenConns(2)

	// 路径故意带中文和空格，顺便验证 DSN 拼法
	file := filepath.Join(t.TempDir(), "镜像 目录", "catalog.sqlite")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	stats, err := Import(ctx, my, file, Catalog)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Tables != len(Catalog) {
		t.Fatalf("导入了 %d 张表，期望 %d", stats.Tables, len(Catalog))
	}
	t.Logf("导入 %d 张表 %d 行，%.1f MB，%v", stats.Tables, stats.Rows, float64(stats.Bytes)/1048576, stats.Duration)

	lite, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer lite.Close()
	meta, err := Meta(ctx, lite)
	if err != nil || meta["source"] != "mysql" || meta["tables"] == "" {
		t.Fatalf("meta = %v err=%v", meta, err)
	}
	diffs, err := Verify(ctx, my, lite, Catalog)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diffs {
		if !d.OK() {
			t.Errorf("%s: %d/%d 行不一致，首处差异 %s", d.Table, d.Diffs, d.Rows, d.First)
		}
	}
}
