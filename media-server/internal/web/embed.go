// Package web 托管媒体站前端（QTools-C/dist）。
//
// 默认把 dist 用 go:embed 打进单文件 exe（phase 5：Go 不依赖 Java 也能整站打开）；
// 也可以用 -web-dir 指向磁盘目录，改前端时不必重编。
//
// 目录叫 static 而不是 dist：仓库根 .gitignore 有一条 `dist/`（整目录排除），
// 父目录被排除后子目录里的 `.gitkeep` 没法再 include 回来，go:embed 就会因为没有匹配文件而编译失败。
// static/ 不在任何忽略规则里，`.gitkeep` 能正常入库，换机第一次 go build 也不会断。
//
// 路由口径照抄生产入口（nginx 的 tools/nginx/conf/site_locations.conf），不是 8080：
//   - 真实文件优先；目录带尾斜杠给目录里的 index.html，不带尾斜杠 301 补斜杠；
//   - /media 与 /media/ 一律回落到 SPA 根 index.html（nginx 里这两个 location 都是这么写的，
//     dist/media/*.html 是旧静态页，只能按确切文件名访问）；
//   - 其余未命中的路径回落 SPA 根 index.html（Vue Router 的 history 模式）；
//   - 带扩展名却没命中真实文件的一律 404，不回落 HTML —— nginx 会回落，
//     但那会把 HTML 当 JS 发给浏览器（解析报错），这里刻意不跟。
package web

import (
	"embed"
	"errors"
	"io/fs"
)

//go:embed all:static
var embedded embed.FS

// ErrNoDist：没有可服务的前端（dist 没同步进来，-web-dir 也没指对）。
var ErrNoDist = errors.New("web dist 不存在（先跑 scripts/sync-web.mjs）")

// embeddedFS 返回以 static 为根的文件系统；里面没有 index.html 时返回 nil。
func embeddedFS() fs.FS {
	sub, err := fs.Sub(embedded, "static")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil
	}
	return sub
}
