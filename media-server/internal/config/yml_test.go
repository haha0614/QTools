package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadMergesAndResolvesPlaceholders(t *testing.T) {
	app := writeFile(t, "application.yml", strings.Join([]string{
		"server:",
		"  port: 8080",
		"qtools:",
		"  home: E:/111/project/QTools",
		"  media:",
		"    rootPath: 'E:/111/视频'",
		"    thumbsPath: '${qtools.home}/data/media/thumbs'",
		"    scanArgs: '--root=E:/111/视频 --port=${db.port:3307} --assign-by=rule'",
		"    scanTimeoutMinutes: 10",
		"    scan:",
		"      coverSuffixes:",
		"        - '-封面'",
		"        - '_cover'",
		"  app:",
		"    jwt:",
		"      secret: from-app",
	}, "\n"))
	secret := writeFile(t, "secret.yml", strings.Join([]string{
		"qtools:",
		"  media:",
		"    scanArgs: '--root=E:/111/视频 --port=3307 --assign-by=rule --secret=x.yml'",
		"    sqlitePath: 'E:/111/project/QTools/data/media/catalog.sqlite'",
		"    sqliteMode: 'shadow'",
		"  app:",
		"    jwt:",
		"      secret: from-secret",
	}, "\n"))

	f, err := Load([]string{app, secret}, "")
	if err != nil {
		t.Fatal(err)
	}
	if f.Home != "E:/111/project/QTools" {
		t.Fatalf("home = %q", f.Home)
	}
	if got, want := f.Media.ThumbsPath, "E:/111/project/QTools/data/media/thumbs"; got != want {
		t.Fatalf("thumbsPath = %q, want %q", got, want)
	}
	// 后一份文件覆盖前一份（同 Spring additional-location 的顺序语义）
	if got, want := f.Media.ScanArgs, "--root=E:/111/视频 --port=3307 --assign-by=rule --secret=x.yml"; got != want {
		t.Fatalf("scanArgs = %q, want %q", got, want)
	}
	if f.JWTSecret != "from-secret" {
		t.Fatalf("jwt secret = %q", f.JWTSecret)
	}
	if f.Media.SQLitePath != "E:/111/project/QTools/data/media/catalog.sqlite" || f.Media.SQLiteMode != "shadow" {
		t.Fatalf("sqlite keys = %q / %q", f.Media.SQLitePath, f.Media.SQLiteMode)
	}
	if f.Media.ScanTimeoutMinutes != 10 || f.Media.MaintainTimeoutMinutes != 0 {
		t.Fatalf("timeouts = %+v", f.Media)
	}
	if strings.Join(f.Media.CoverSuffixes, "|") != "-封面|_cover" {
		t.Fatalf("coverSuffixes = %v", f.Media.CoverSuffixes)
	}
}

func TestLoadHomeFlagOverridesYmlAndPlaceholderDefault(t *testing.T) {
	yml := writeFile(t, "application.yml", strings.Join([]string{
		"qtools:",
		"  home: E:/from-yml",
		"  media:",
		"    scanOutPath: '${qtools.home}/uploadPath/media-scan'",
	}, "\n"))

	f, err := Load([]string{yml}, " D:/elsewhere ")
	if err != nil {
		t.Fatal(err)
	}
	if f.Home != "D:/elsewhere" || f.Media.ScanOutPath != "D:/elsewhere/uploadPath/media-scan" {
		t.Fatalf("-home 没有覆盖 yml：home=%q out=%q", f.Home, f.Media.ScanOutPath)
	}

	// yml 的 home 自己写成占位符：只取缺省值，不递归
	selfRef := writeFile(t, "self.yml", strings.Join([]string{
		"qtools:",
		"  home: '${qtools.home:F:/default-home}'",
		"  media:",
		"    nodePath: '${qtools.home}/tools/node/node.exe'",
	}, "\n"))
	t.Setenv("QTOOLS_HOME", "")
	f2, err := Load([]string{selfRef}, "")
	if err != nil {
		t.Fatal(err)
	}
	if f2.Home != "F:/default-home" || f2.Media.NodePath != "F:/default-home/tools/node/node.exe" {
		t.Fatalf("self-ref home=%q node=%q", f2.Home, f2.Media.NodePath)
	}
}

func TestLoadUnresolvablePlaceholderFails(t *testing.T) {
	yml := writeFile(t, "application.yml", "qtools:\n  media:\n    scanArgs: '--port=${db.port}'\n")
	if _, err := Load([]string{yml}, ""); err == nil || !strings.Contains(err.Error(), "db.port") {
		t.Fatalf("want error mentioning db.port, got %v", err)
	}
}

func TestLoadMissingFileFails(t *testing.T) {
	if _, err := Load([]string{filepath.Join(t.TempDir(), "nope.yml")}, ""); err == nil {
		t.Fatal("want error for missing file")
	}
}
