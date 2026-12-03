package mirror

import (
	"context"
	"errors"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		q            string
		catalog, oth bool
	}{
		{"SELECT id FROM media_video WHERE hidden = 0", true, false},
		{"select p.id from media_photo p join media_album a on a.id = p.album_id", true, false},
		{"SELECT COUNT(*) FROM app_user_token WHERE token_id = ?", false, true},
		{"SELECT v.id FROM media_video v LEFT JOIN media_favorite f ON f.target_id = v.id", true, true},
		{"INSERT IGNORE INTO media_owner (owner_key) VALUES (?)", false, true},
		{"UPDATE media_video SET rating = 80 WHERE id = ?", true, false},
		{"select config_value from sys_config where config_key = ?", false, true},
		{"select * from media_unknown_table", false, true},
		{"SELECT 1", false, false},
		// 列名 / 别名恰好以 media_ 开头：宁可当成「其它表」走 MySQL，也不误判
		{"SELECT media_count FROM media_video", true, true},
	}
	for _, c := range cases {
		cat, oth := classify(c.q)
		if cat != c.catalog || oth != c.oth {
			t.Errorf("classify(%q) = (%v, %v), want (%v, %v)", c.q, cat, oth, c.catalog, c.oth)
		}
	}
}

func TestRewrite(t *testing.T) {
	cases := map[string]string{
		"INSERT IGNORE INTO media_video_tag (video_id, name) VALUES (?, ?)":                    "INSERT OR IGNORE INTO media_video_tag (video_id, name) VALUES (?, ?)",
		"insert ignore into t values (1)":                                                      "INSERT OR IGNORE into t values (1)",
		"SELECT GROUP_CONCAT(a.name ORDER BY a.name SEPARATOR ' / ') FROM media_video_actor a": "SELECT GROUP_CONCAT(a.name, ' / ' ORDER BY a.name) FROM media_video_actor a",
		"GROUP_CONCAT(DISTINCT p2.name ORDER BY p2.id SEPARATOR '、')":                          "GROUP_CONCAT(DISTINCT p2.name, '、' ORDER BY p2.id)",
		"UPDATE media_playlist SET update_time = CURRENT_TIMESTAMP WHERE id = ?":               "UPDATE media_playlist SET update_time = now() WHERE id = ?",
		"UPDATE t SET updated_at = CURRENT_TIMESTAMP(3)":                                       "UPDATE t SET updated_at = now()",
		"SELECT NOW(), CONCAT(COALESCE(log, ''), ?), col FROM `t` LIMIT ?, ?":                  "SELECT NOW(), CONCAT(COALESCE(log, ''), ?), col FROM `t` LIMIT ?, ?",
	}
	for in, want := range cases {
		if got := Rewrite(in); got != want {
			t.Errorf("Rewrite(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestRouterReadOnlyWrites(t *testing.T) {
	r := &Router{ReadOnly: true}
	ctx := context.Background()
	// 影子里：目录表的写报只读；其它表的写不执行但成功（不能真的去写第二遍）
	if _, err := r.ExecContext(ctx, "UPDATE media_video SET hidden = 1"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("catalog write: err = %v, want ErrReadOnly", err)
	}
	res, err := r.ExecContext(ctx, "INSERT IGNORE INTO media_owner (owner_key) VALUES ('x')")
	if err != nil {
		t.Fatalf("non-catalog write should be a no-op success, got %v", err)
	}
	if n, _ := res.RowsAffected(); n != 0 {
		t.Fatalf("no-op RowsAffected = %d", n)
	}
	// 目录表与其它表混在一起的写：同样是 no-op 成功
	if _, err := r.ExecContext(ctx, "DELETE v FROM media_video v LEFT JOIN media_favorite f ON f.target_id = v.id"); err != nil {
		t.Fatalf("mixed write should be a no-op success, got %v", err)
	}
}

func TestCatalogTables(t *testing.T) {
	got := catalogTables("UPDATE media_video v JOIN media_video_tag t ON t.video_id = v.id SET v.rating = ? WHERE t.tag_id = ?")
	want := []string{"media_video", "media_video_tag"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("catalogTables = %v, 期望 %v", got, want)
	}
	if got := catalogTables("UPDATE app_user SET name = 'media_tag', note = 'media_video'"); len(got) != 0 {
		t.Fatalf("字符串字面量里的表名不算：%v", got)
	}
	if got := catalogTables("DELETE FROM media_scan_job"); len(got) != 0 {
		t.Fatalf("非目录表不该命中：%v", got)
	}
}
