// Package mirror 维护一份 MySQL 媒体目录的 SQLite 镜像（phase 4）。
//
// 定位（2026-12-03 拍板，合同 §7.16）：SQLite 只是「目录类数据」的只读镜像，事实源仍是 MySQL。
// Java（管理端 / 旧站 / 自动扫描）和 Node 脚本都在写 MySQL，Go 若现在读写都走 SQLite，
// 账号 token、用户数据、脚本写库三条链会各有一份数据。
//
// 表结构不手写：导入时按 information_schema 生成，MySQL 加列 / 加索引后重新导入即生效。
// 排序规则必须与 MySQL 的 utf8mb4_0900_ai_ci 对齐——列表顺序、大小写不敏感等值、DISTINCT 都靠它：
// 文本列声明 COLLATE uca_ai，由 x/text 的 UCA 权重实现（真实数据上与 MySQL 排序逐行一致，见 yml 之外的实测记录）。
//
// SQLite 驱动用 modernc.org/sqlite（纯 Go）：便携 tools/ 里没有 C 编译器，cgo 的 mattn/go-sqlite3 走不通。
package mirror

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"net/url"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"modernc.org/sqlite"
)

// Collation 是镜像里文本列用的排序规则名。
const Collation = "uca_ai"

// Catalog 是镜像里的表：站端与管理端「目录类」接口读的那些。
//
// 用户数据（收藏 / 最近 / 播放列表 / 保存的筛选 / 设备 / 账号 / 扫描任务 / sys_config）刻意不在其中——
// 它们以 MySQL 为准。目录接口若误读了用户数据表，镜像上会直接报「没有这张表」，影子比对立刻暴露，
// 而不是悄悄读到一份过期的拷贝。
var Catalog = []string{
	"media_video", "media_album", "media_photo", "media_person", "media_studio", "media_tag",
	"media_video_tag", "media_video_actor", "media_video_studio", "media_album_person",
	"media_album_dir", "media_album_rule", "media_root", "media_rating_policy", "media_video_marker",
	"media_work", "media_work_segment", "media_video_alias", "media_photo_alias", "media_person_view",
}

var (
	registerOnce sync.Once
	registerErr  error
)

// collators 给每条 SQLite 连接/每次比较借一个 Collator。
//
// 为什么不能共用一个：golang.org/x/text/collate.Collator 内部带可变的迭代器状态，
// 并发调用 CompareString 会互相踩（实测：8 个并发目录读就 panic「index out of range [1] with length 0」
// 在 collate.(*iter).nextPrimary，随后该连接上的查询挂死）。sync.Pool 每条 goroutine 各借一个，
// 既安全又不用把比较串行化。
var collators = sync.Pool{New: func() any { return collate.New(language.Und, collate.Loose) }}

// compareCollate 是注册给 SQLite 的比较函数（utf8mb4_0900_ai_ci 的近似口径，见 Register 注释）。
func compareCollate(a, b string) int {
	c := collators.Get().(*collate.Collator)
	defer collators.Put(c)
	return c.CompareString(a, b)
}

// Register 注册排序规则与 now()。SQLite 要求在第一次打开连接之前注册，
// Open 与 Import 都会先调它；重复调用没有副作用。
func Register() error {
	registerOnce.Do(func() {
		// Loose = 忽略大小写 + 重音 + 全 / 半角，三项都与 utf8mb4_0900_ai_ci 一致（MySQL 实测：Ａ = A、ａ = a、１ = 1）
		if registerErr = sqlite.RegisterCollationUtf8(Collation, compareCollate); registerErr != nil {
			return
		}
		// store 里的 SQL 是 MySQL 方言：CURRENT_TIMESTAMP 在 MySQL 是会话时区的当前时间，
		// SQLite 原生的 CURRENT_TIMESTAMP 却是 UTC。rewrite() 会把它改写成 now()，这里给出与 MySQL 一致的那一个。
		registerErr = sqlite.RegisterScalarFunction("now", 0, func(ctx *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			return time.Now().Format("2006-01-02 15:04:05"), nil
		})
	})
	return registerErr
}

// Open 打开（或新建）一个 SQLite 文件。
//
//   - journal_mode=WAL：后台同步写的时候读不被阻塞（切读之后要靠它）
//   - temp_store=MEMORY：建索引排序不走临时文件。Windows 上服务/受限进程的 TEMP 可能不可写，
//     真机上踩过 "unable to open database file (14)"（建 media_photo 索引时溢出到临时文件）
//   - _timezone=Local：DATETIME 列读出来是 time.Time 并按本机时区解释（MySQL 存的就是本地时间）
//
// 并发由调用方按用途限制：只读用默认连接池；导入时 SetMaxOpenConns(1)。
func Open(file string) (*sql.DB, error) {
	if err := Register(); err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Opaque: filepath.ToSlash(file)}).String() +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=temp_store(2)" +
		"&_pragma=foreign_keys(OFF)&_timezone=Local"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxIdleConns(2)
	return db, nil
}

// Mode 是 media-server 对镜像的使用方式。
type Mode string

const (
	ModeOff    Mode = "off"    // 不碰镜像（默认）
	ModeShadow Mode = "shadow" // 目录读请求两边各跑一遍并比对，对外的答案仍来自 MySQL（phase 4.2）
	ModeRead   Mode = "read"   // 目录读由镜像提供（phase 4.3，切读前要单独确认）
)

// ParseMode 校验配置值；空串按 off（yml 里没配这一项时就是空）。
func ParseMode(v string) (Mode, error) {
	switch Mode(v) {
	case ModeOff, "":
		return ModeOff, nil
	case ModeShadow:
		return ModeShadow, nil
	case ModeRead:
		return ModeRead, nil
	}
	return ModeOff, fmt.Errorf("sqlite-mode 只接受 off / shadow / read（收到 %q）", v)
}
