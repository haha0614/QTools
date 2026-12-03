package mirror

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// publish 出来的状态是 /healthz 的全部依据：这里只验证「有待刷新表 → stale」「lag 按最后对账时刻算」。
func TestPublishStale(t *testing.T) {
	s := &Syncer{
		tables:   Catalog,
		interval: 5 * time.Second,
		dirty:    map[string]bool{"media_tag": true},
		checksum: map[string]string{},
		log:      slog.New(slog.NewTextHandler(os.Stderr, nil)),
	}
	s.lastPoll.Store(time.Now().Add(-20 * time.Second).UnixNano())
	s.publish()
	got := CurrentSync()
	if got == nil {
		t.Fatal("publish 之后 CurrentSync 仍是 nil")
	}
	if !got.Stale {
		t.Fatalf("20 秒没对账 + 有待刷新表，应当 stale：%+v", got)
	}
	if len(got.Pending) != 1 || got.Pending[0] != "media_tag" {
		t.Fatalf("pending 不对：%v", got.Pending)
	}
	if got.LagSeconds < 19 {
		t.Fatalf("lag 应当是 20 秒上下，得到 %d", got.LagSeconds)
	}

	// 刚对过账、没有待刷新表 → 不 stale
	s.dirty = map[string]bool{}
	s.lastPoll.Store(time.Now().UnixNano())
	s.publish()
	if got := CurrentSync(); got.Stale {
		t.Fatalf("刚对完账不该 stale：%+v", got)
	}
}

// 对着真实 MySQL 验证「整表刷新后镜像与 MySQL 逐行一致」。
// 默认跳过；设了 MIRROR_TEST_MYSQL_DSN 才跑（只读：不写任何表）：
//
//	MIRROR_TEST_MYSQL_DSN='root:***@tcp(127.0.0.1:3307)/qtools?charset=utf8mb4&loc=Local' go test ./internal/mirror -run TestSyncRefresh -v
func TestSyncRefresh(t *testing.T) {
	dsn := os.Getenv("MIRROR_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("没有 MIRROR_TEST_MYSQL_DSN，跳过")
	}
	my, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer my.Close()
	my.SetMaxOpenConns(3)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	file := filepath.Join(t.TempDir(), "catalog.sqlite")
	if _, err := Import(ctx, my, file, Catalog); err != nil {
		t.Fatal(err)
	}
	lite, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer lite.Close()

	s, err := NewSyncer(ctx, my, lite, time.Second, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Prime(ctx); err != nil {
		t.Fatal(err)
	}
	changed, err := s.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 0 {
		t.Fatalf("刚导入就报变化，说明基线没记对：%v", changed)
	}

	// 人为标脏三张表（大小各一档），刷新后逐行校验
	s.MarkDirty("media_tag", "media_person", "media_photo")
	n, err := s.Flush(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("应当刷新 3 张表，得到 %d", n)
	}
	diffs, err := Verify(ctx, my, lite, []string{"media_tag", "media_person", "media_photo"})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diffs {
		if !d.OK() {
			t.Fatalf("%s 刷新后仍不一致：%d/%d 行，首处 %s", d.Table, d.Diffs, d.Rows, d.First)
		}
	}
	if got := s.refreshes.Load(); got != 3 {
		t.Fatalf("refreshes 计数应当是 3，得到 %d", got)
	}
	if s.rowsCopied.Load() == 0 {
		t.Fatal("rowsCopied 没有累加")
	}
	_ = atomic.LoadInt64
}
