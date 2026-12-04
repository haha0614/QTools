package main

import (
	"strings"
	"testing"

	"qtools/media-server/internal/config"
)

func TestParseJDBC(t *testing.T) {
	cases := []struct {
		in   string
		host string
		port int
		name string
		ok   bool
	}{
		{"jdbc:mysql://localhost:3307/qtools?useUnicode=true&serverTimezone=GMT%2B8", "localhost", 3307, "qtools", true},
		{"jdbc:mysql://127.0.0.1/qtools", "127.0.0.1", 0, "qtools", true},
		{"jdbc:mysql://db.internal:3306/media", "db.internal", 3306, "media", true},
		{"", "", 0, "", false},
		{"jdbc:mysql://localhost:3307", "", 0, "", false}, // 没有库名
		{"mysql://localhost/qtools", "", 0, "", false},    // 不是 jdbc
	}
	for _, c := range cases {
		host, port, name, ok := parseJDBC(c.in)
		if ok != c.ok || host != c.host || port != c.port || name != c.name {
			t.Fatalf("parseJDBC(%q) = (%q,%d,%q,%v)，期望 (%q,%d,%q,%v)", c.in, host, port, name, ok, c.host, c.port, c.name, c.ok)
		}
	}
}

func TestBuildDSNExplicit(t *testing.T) {
	got, pw, err := buildDSN(true, "u:p@tcp(h:1)/d?x=1", nil, 3307)
	if err != nil || got != "u:p@tcp(h:1)/d?x=1" || pw != "p" {
		t.Fatalf("显式 DSN 应原样返回并取出口令：%q %q %v", got, pw, err)
	}
}

func TestBuildDSNFromConfig(t *testing.T) {
	t.Setenv("SPRING_DATASOURCE_DRUID_MASTER_PASSWORD", "")
	cfg := &config.File{DB: config.DB{Password: "pw", Username: "root", Port: 3307}}
	got, pw, err := buildDSN(false, "", cfg, 3307)
	if err != nil || pw != "pw" {
		t.Fatalf("应能拼出 DSN：%v", err)
	}
	want := "root:pw@tcp(127.0.0.1:3307)/qtools?charset=utf8mb4&parseTime=true&loc=Local"
	if got != want {
		t.Fatalf("DSN=%q，期望 %q", got, want)
	}
}

func TestBuildDSNUsesJDBCURL(t *testing.T) {
	t.Setenv("SPRING_DATASOURCE_DRUID_MASTER_PASSWORD", "")
	cfg := &config.File{DB: config.DB{
		Password: "pw",
		Username: "media",
		URL:      "jdbc:mysql://db.local:3310/media?useUnicode=true",
	}}
	got, _, err := buildDSN(false, "", cfg, 3307)
	if err != nil {
		t.Fatalf("应能拼出 DSN：%v", err)
	}
	if !strings.HasPrefix(got, "media:pw@tcp(db.local:3310)/media?") {
		t.Fatalf("没按 jdbc url 拼：%q", got)
	}
}

func TestBuildDSNPasswordFromEnv(t *testing.T) {
	t.Setenv("SPRING_DATASOURCE_DRUID_MASTER_PASSWORD", "from-env")
	got, _, err := buildDSN(false, "", &config.File{}, 3307)
	if err != nil || !strings.HasPrefix(got, "root:from-env@tcp(127.0.0.1:3307)/qtools?") {
		t.Fatalf("环境变量口令没生效：%q %v", got, err)
	}
}

func TestBuildDSNNoPasswordFails(t *testing.T) {
	t.Setenv("SPRING_DATASOURCE_DRUID_MASTER_PASSWORD", "")
	if _, _, err := buildDSN(false, "", &config.File{}, 3307); err == nil {
		t.Fatal("没有口令时必须报错，不能回落到任何字面量")
	}
	// 提示里要写清三条出路
	_, _, err := buildDSN(false, "", &config.File{}, 3307)
	for _, want := range []string{"-dsn", "MEDIA_DSN", "spring.datasource.druid.master.password"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误提示缺少 %q：%s", want, err)
		}
	}
}

func TestHomeDefaults(t *testing.T) {
	thumbs, node, script, out, ffmpeg, ffprobe, mysql := homeDefaults("E:/111/project/QTools")
	if thumbs != "E:/111/project/QTools/data/media/thumbs" || node != "E:/111/project/QTools/tools/node/node.exe" {
		t.Fatalf("推导不对：%q %q", thumbs, node)
	}
	if script != "E:/111/project/QTools/QTools/doc/media-import/scan-media.js" || out != "E:/111/project/QTools/uploadPath/media-scan" {
		t.Fatalf("推导不对：%q %q", script, out)
	}
	if ffmpeg == "" || ffprobe == "" || mysql == "" {
		t.Fatal("工具路径不该为空")
	}
	// 没有 home 就一律空串（不写死任何本机路径）
	for _, v := range mustAll(homeDefaults("")) {
		if v != "" {
			t.Fatalf("home 为空时应返回空串，得到 %q", v)
		}
	}
}

func mustAll(a, b, c, d, e, f, g string) []string {
	return []string{a, b, c, d, e, f, g}
}
