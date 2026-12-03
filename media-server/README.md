# media-server（Go 后端，phase 2）

媒体站的 Go 单文件后端。目标：一个 exe + 一份数据，不依赖 Java / 若依 / 外置服务。

**phase 2 已完成站端只读接口与文件流**，可与 8080 的 Java 版同 id 对照；尚未切流。

| 能力 | 状态 |
|---|---|
| `GET /healthz` | ✅ |
| `GET /api/media/index`（ETag/304、60s 快照、includeMissing） | ✅ 与 Java 逐字段一致 |
| `GET /api/media/persons` / `person/{id}` / `person/{id}/videos|albums` | ✅ 游客口径一致 |
| `GET /api/media/album/{id}` | ✅ |
| `GET /api/media/video/{id}` | ✅ phase 1 起对齐（19 个键） |
| `GET /api/media/file`（Range） | ✅ |
| `GET /api/media/thumb/v|p|p8`、`preview/{id}|p`、`sprite/{id}` | ✅ 支持 `?crop=`（头像裁剪） |
| 游客可见性（hidden / 库根 guestVisible / 分级策略） | ✅ 实时读库 |
| 收藏 / 播放列表 / 观看记录 / 登录态 / 管理端 | ⏳ phase 3 |
| SQLite 存储 | ⏳ phase 3（目前读现有 MySQL） |
| Vue `dist` 嵌入 exe | ⏳ phase 5 |

## 构建

Go 工具链放在仓库外（`tools/` 已 gitignore），本机解压在 `tools/go1.27.4`：

```bash
export PATH="/e/111/project/QTools/tools/go1.27.4/bin:$PATH"
export GOPROXY=https://goproxy.cn,direct   # 本机 proxy.golang.org 不通
cd QTools/media-server
go build -trimpath -ldflags "-s -w" -o media-server.exe ./cmd/media-server
```

产物约 8.0 MB（含 MySQL 驱动），`media-server.exe` 不入库。

## 运行

```bash
./media-server.exe -addr 127.0.0.1:8091
# 或
MEDIA_ADDR=127.0.0.1:8091 \
MEDIA_DSN='root:***@tcp(127.0.0.1:3307)/qtools?charset=utf8mb4&parseTime=true&loc=Local' \
MEDIA_ROOT='E:/111/视频' \
MEDIA_THUMBS='E:/111/project/QTools/data/media/thumbs' \
./media-server.exe
```

| 参数 | 环境变量 | 默认值 | 对应 Java 配置 |
|---|---|---|---|
| `-addr` | `MEDIA_ADDR` | `127.0.0.1:8091` | — |
| `-dsn` | `MEDIA_DSN` | 本机开发库 | `spring.datasource` |
| `-root` | `MEDIA_ROOT` | `E:/111/视频` | `qtools.media.rootPath` |
| `-thumbs` | `MEDIA_THUMBS` | `<repo>/data/media/thumbs` | `qtools.media.thumbsPath` |

- 默认端口 **8091**，不碰 8080 的 Java 站；切流前只做对照验证。
- DSN 里的密码是本地开发库默认值，正式部署用环境变量覆盖。

## 与 Java 版的已知差异

- **数字格式**：`fps` 输出 `60`、`dur` 输出 `23.57`，Java 输出 `60.000` / `23.570`（DECIMAL 标度）。
  JSON 数字语义相同，前端按 number 处理；因此同一份索引的字节长度会差几十字节。
- **可见性**：Go 每次请求实时读 `media_rating_policy` / `media_root`，Java 详情走索引快照——改策略后 Go 立即生效、Java 要等重建。
- **头像裁剪**：Go 用标准库解码 + 裁剪（优先原图，失败退回 `pv`/`p`），输出 JPEG q90；Java 用 `MediaAvatarCrop`（ImageIO/ffmpeg）。两者裁出的字节不同，裁切区域一致。
- **错误响应**：`{"error":"not found"}` / `{"error":"forbidden"}` 与 Java 同形；`Content-Type` 为 `application/json;charset=utf-8`。
- **未做鉴权**：当前等于「游客」视角；登录态、owner、管理端 phase 3 补。
- **`views`（人物四视图封面）**：本机没有 `media_person_cover` 表，Java 也不输出该键；Go 暂不实现，待表落地后补。

## 目录

```
cmd/media-server/main.go        启动 + 优雅退出 + 配置
internal/store/store.go         MySQL 连接、视频详情（phase 1）
internal/store/index.go         /api/media/index 聚合 + 60s 快照 + 可见性
internal/store/person.go        persons / person / videos / albums / 游客统计
internal/store/album.go         相册详情
internal/store/files.go         文件定位（多根、内容寻址、路径白名单）
internal/httpapi/server.go      路由、JSON、ETag/304、CORS
internal/httpapi/files.go       file/thumb/preview/sprite + Range + 头像裁剪
```

下一步按 `QTools-C/doc/媒体库v2-合同.md` §7 逐节补接口；每补一节，用同一 `id` 对比 8080 / 8091 的 JSON。
