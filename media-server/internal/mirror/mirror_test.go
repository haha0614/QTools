package mirror

import (
	"database/sql"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

type ranked struct {
	name string
	rank int
}

// 排序规则 uca_ai 的对照基准：顺序与等价类都取自 MySQL 8 的 utf8mb4_0900_ai_ci（dense_rank），
// 采集脚本 tmp/coll-fixture2.mjs（不入库）。MySQL 排序变了或 x/text 升级后，这个测试会先报警。
//
// MySQL 的几个关键行为（下面的样本都覆盖了）：忽略大小写、重音、全 / 半角；ß = ss；① = 1；
// 片假名 = 平假名；前导空格排在最前、尾随空格排在同组之后（NO PAD）。
var mysqlSynthetic = []ranked{
	{" a", 1},
	{"_x", 2}, {"-x", 3}, {"，", 4}, {",", 4}, {"!", 5}, {"！", 5}, {"·", 6}, {"(", 7}, {"（", 7}, {"×", 8},
	{"~x", 9}, {"♡", 10}, {"♥", 11}, {"❤", 12}, {"ー", 13},
	{"１", 14}, {"1", 14}, {"①", 14}, {"10", 15}, {"１０", 15}, {"1x", 16}, {"2", 17},
	{"ａ", 18}, {"Ａ", 18}, {"a", 18}, {"A", 18}, {"a ", 19},
	{"b", 20}, {"B", 20}, {"é", 21}, {"é", 21}, {"ｅ", 21}, {"e", 21},
	{"Ⅰ", 22}, {"I", 22}, {"ⅰ", 22}, {"ss", 23}, {"ß", 23}, {"Ⅹ", 24}, {"Ｘ", 24}, {"x", 24}, {"X", 24},
	{"ア", 25}, {"あ", 25}, {"中", 26}, {"中国", 27}, {"中文", 28},
}

// 真实数据的顺序（2026-12-03 的库）。
var (
	mysqlPersons = []ranked{
		{"FRAC", 1}, {"Machi马吉", 2}, {"Zhen祯", 3}, {"剪辑", 4}, {"占星猫", 5}, {"唐翩翩", 6},
		{"喵小吉 Aeolian-2", 7}, {"娜娜", 8}, {"小鱼", 9}, {"念念", 10}, {"是小逗逗", 11}, {"桜井宁宁", 12},
		{"梨霜儿", 13}, {"河北彩花", 14}, {"深田咏美", 15}, {"玥儿玥er", 16}, {"田曦薇", 17}, {"素人", 18}, {"菠萝煲", 19},
	}
	mysqlTagsHead = []ranked{
		{"18禁", 1}, {"2D", 2}, {"2K", 3}, {"3D", 4}, {"4K", 5}, {"AI", 6}, {"AI图", 7}, {"AI成人短剧", 8},
		{"AI短剧", 9}, {"ASMR", 10}, {"cos", 11}, {"EDMosaic", 12}, {"JAV", 13}, {"JK", 14}, {"Mira", 15},
		{"NTR", 16}, {"PMV", 17}, {"三月七", 18}, {"上司", 19}, {"下海", 20}, {"中出", 21}, {"中文", 22},
		{"乱伦", 23}, {"修女", 24}, {"健身房", 25}, {"兄妹乱伦", 26}, {"兔女郎", 27}, {"八重神子", 28},
		{"内衣", 29}, {"写真", 30},
	}
)

func openMemory(t *testing.T) *sql.DB {
	t.Helper()
	if err := Register(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file::memory:?_timezone=Local")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	return db
}

// checkOrder：按 uca_ai 排出来的 MySQL rank 必须单调不减（顺序一致）；
// MySQL 认为相等的（同 rank）在 SQLite 里也必须相等，不等的必须不等（等价类一致）。
func checkOrder(t *testing.T, fixture []ranked) {
	t.Helper()
	db := openMemory(t)
	if _, err := db.Exec(`CREATE TABLE names (id INTEGER PRIMARY KEY, name TEXT COLLATE uca_ai NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for i, r := range fixture {
		if _, err := db.Exec(`INSERT INTO names VALUES (?, ?)`, i+1, r.name); err != nil {
			t.Fatal(err)
		}
	}
	rs, err := db.Query(`SELECT name FROM names ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rs.Next() {
		var n string
		if err := rs.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	rs.Close()

	rankOf := map[string]int{}
	for _, r := range fixture {
		rankOf[r.name] = r.rank
	}
	prev := 0
	for _, n := range names {
		if r := rankOf[n]; r < prev {
			t.Fatalf("顺序与 MySQL 不一致：%q（MySQL rank %d）排到了 rank %d 之后\nSQLite: %q\nMySQL  : %v",
				n, r, prev, names, fixture)
		}
		prev = rankOf[n]
	}
	for i, a := range fixture {
		for _, b := range fixture[i+1:] {
			if a.name == b.name {
				continue
			}
			var same int
			q := `SELECT (SELECT id FROM names WHERE name = ? LIMIT 1) = (SELECT id FROM names WHERE name = ? LIMIT 1)`
			if err := db.QueryRow(q, a.name, b.name).Scan(&same); err != nil {
				t.Fatal(err)
			}
			if (same == 1) != (a.rank == b.rank) {
				t.Errorf("等价类与 MySQL 不一致：%q 与 %q：MySQL %s，SQLite %s", a.name, b.name, yes(a.rank == b.rank), yes(same == 1))
			}
		}
	}
}

func yes(b bool) string {
	if b {
		return "相等"
	}
	return "不等"
}

func TestCollationSynthetic(t *testing.T) { checkOrder(t, mysqlSynthetic) }
func TestCollationPersons(t *testing.T)   { checkOrder(t, mysqlPersons) }
func TestCollationTags(t *testing.T)      { checkOrder(t, mysqlTagsHead) }

func TestDeclaration(t *testing.T) {
	cases := map[string]string{
		"varchar": "TEXT COLLATE uca_ai", "char": "TEXT COLLATE uca_ai", "longtext": "TEXT COLLATE uca_ai",
		"tinyint": "INTEGER", "bigint": "INTEGER", "year": "INTEGER",
		"decimal": "NUMERIC", "double": "NUMERIC",
		"datetime": "datetime", "date": "date",
		"json": "BLOB",
	}
	for in, want := range cases {
		if got := declaration(in); got != want {
			t.Errorf("declaration(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCreateTableSQL(t *testing.T) {
	cols := []Column{
		{Name: "id", DataType: "varchar", NotNull: true, PK: true},
		{Name: "title", DataType: "varchar"},
		{Name: "size", DataType: "bigint"},
		{Name: "dur", DataType: "decimal"},
		{Name: "mtime", DataType: "datetime"},
		{Name: "note", DataType: "text"},
	}
	want := "CREATE TABLE \"media_video\" (\n" +
		"  \"id\" TEXT COLLATE uca_ai,\n" +
		"  \"title\" TEXT COLLATE uca_ai,\n" +
		"  \"size\" INTEGER,\n" +
		"  \"dur\" NUMERIC,\n" +
		"  \"mtime\" datetime,\n" +
		"  \"note\" TEXT COLLATE uca_ai,\n" +
		"  PRIMARY KEY (\"id\")\n" +
		")"
	if got := CreateTableSQL("media_video", cols); got != want {
		t.Fatalf("CreateTableSQL =\n%s\nwant\n%s", got, want)
	}
}

func TestCreateIndexAndInsertSQL(t *testing.T) {
	ix, err := CreateIndexSQL("media_tag", Index{Name: "uk_tag_name", Unique: true, Columns: []string{"name"}})
	if err != nil || ix != `CREATE UNIQUE INDEX "uk_tag_name" ON "media_tag" ("name")` {
		t.Fatalf("unique index = %q err=%v", ix, err)
	}
	if _, err := CreateIndexSQL("media_tag", Index{Name: "x"}); err == nil {
		t.Fatal("没有列的索引应该报错")
	}
	ins := insertSQL("t", []Column{{Name: "a", DataType: "int"}, {Name: "b", DataType: "varchar"}})
	if ins != `INSERT INTO "t" ("a","b") VALUES (?,?)` {
		t.Fatalf("insertSQL = %q", ins)
	}
}

func TestParseMode(t *testing.T) {
	for in, want := range map[string]Mode{"off": ModeOff, "shadow": ModeShadow, "read": ModeRead, "": ModeOff} {
		if got, err := ParseMode(in); err != nil || got != want {
			t.Errorf("ParseMode(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := ParseMode("read-write"); err == nil {
		t.Fatal("非法 mode 应该报错")
	}
}

func TestOrderKeys(t *testing.T) {
	withPK := []Column{{Name: "id", PK: true}, {Name: "name"}}
	noPK := []Column{{Name: "video_id"}, {Name: "tag_id"}}
	if got := orderKeys(withPK); !slices.Equal(got, []string{"id"}) {
		t.Fatalf("withPK = %v", got)
	}
	if got := orderKeys(noPK); !slices.Equal(got, []string{"video_id", "tag_id"}) {
		t.Fatalf("noPK = %v", got)
	}
}

func TestNorm(t *testing.T) {
	cases := []struct {
		v    any
		kind string
		want string
	}{
		{nil, "varchar", "<NULL>"},
		{[]byte("7551.60"), "decimal", "7551.6"},
		{float64(7551.6), "decimal", "7551.6"},
		{[]byte("30.000"), "decimal", "30"},
		{float64(30), "decimal", "30"},
		{[]byte("2930832989"), "bigint", "2930832989"},
		{int64(2930832989), "bigint", "2930832989"},
		{[]byte("2026-11-26 15:29:09"), "datetime", "2026-11-26 15:29:09"},
		{[]byte("2026-11-26 15:29:09.500"), "datetime", "2026-11-26 15:29:09.5"},
		{[]byte("2000-01-02"), "date", "2000-01-02 00:00:00"},
		{[]byte("a b"), "varchar", "a b"},
		{true, "tinyint", "1"},
	}
	for _, c := range cases {
		if got := norm(c.v, c.kind); got != c.want {
			t.Errorf("norm(%#v, %s) = %q, want %q", c.v, c.kind, got, c.want)
		}
	}
}

// 带中文与空格的路径也要能打开（DSN 里的 ? # 等字符不能把参数截断）。
func TestOpenPathWithSpecialChars(t *testing.T) {
	file := filepath.Join(t.TempDir(), "镜像 目录 ?# catalog.sqlite")
	db, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v string
	if err := db.QueryRow("SELECT 'ok'").Scan(&v); err != nil || v != "ok" {
		t.Fatalf("query = %q err=%v", v, err)
	}
}

// TestCollationConcurrent 回归：Collator 不能共用（phase 5 取帧带来并发读时踩到过 panic）。
// 用 -race 跑更有意义：go test -race ./internal/mirror/ -run TestCollationConcurrent
func TestCollationConcurrent(t *testing.T) {
	if err := Register(); err != nil {
		t.Fatalf("register: %v", err)
	}
	samples := []string{"念念", "剪辑", "田曦薇", "喵小吉 Aeolian-2", "素人", "小鱼", "Ａ", "a", "1", "１", ""}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 500; j++ {
				a := samples[(n+j)%len(samples)]
				b := samples[(n*j+3)%len(samples)]
				// 只要求不 panic、给出自洽结果
				if compareCollate(a, a) != 0 {
					t.Errorf("compareCollate(%q,%q) != 0", a, a)
					return
				}
				x, y := compareCollate(a, b), compareCollate(b, a)
				if x != -y {
					t.Errorf("compareCollate 不对称：%q vs %q → %d / %d", a, b, x, y)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}
