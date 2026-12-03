# media-server（Go 后端，phase 2 + 3a）

媒体站的 Go 单文件后端。目标：一个 exe + 一份数据，不依赖 Java / 若依 / 外置服务。

**phase 2（站端只读 + 文件流）与 phase 3a（账号态 / 收藏 / 最近浏览 / 播放列表 / 筛选 / 编辑策略）已完成**，
可与 8080 的 Java 版同 id 对照；尚未切流。

| 能力 | 状态 |
|---|---|
| `GET /healthz` | ✅ |
| `GET /api/media/index`（ETag/304、60s 快照、includeMissing） | ✅ 与 Java 逐字段一致 |
| `GET /api/media/persons` / `person/{id}` / `person/{id}/videos|albums` | ✅ 游客口径一致 |
| `GET /api/media/album/{id}` | ✅ |
| `GET /api/media/video/{id}` | ✅ phase 1 起对齐（19 个键） |
| `GET /api/media/file`（Range） | ✅ |
| `GET /api/media/thumb/v|p|p8`、`preview/{id}|p`、`sprite/{id}` | ✅ 支持 `?crop=`（头像裁剪） |
| app token 校验（HS256 / iss / scope / jti / 封禁） | ✅ 与 Java `AppJwtService` 同 claim |
| `GET /api/app/auth/me` | ✅ |
| `GET /api/media/user` / `me` | ✅ 账号态 `u:<id>`、匿名设备键、`ms_owner` cookie |
| `POST/DELETE /api/media/fav`、`GET /api/media/fav/list` | ✅ hash 优先、老字段回退、2000 条裁剪 |
| `POST /api/media/recent`、`GET /api/media/recent/list` | ✅ 每类 50 条、pos/dur |
| `POST /api/media/user/sync`（设备态→账号态） | ✅ 幂等 |
| `GET/POST /api/media/filters`、`DELETE /filters/{id}` | ✅ 同名覆盖、4KB 上限 |
| 播放列表（列表 / 详情 / 建 / 改 / 删 / 加条目 / 移出） | ✅ 复数与单数路径都认 |
| `GET /api/media/edit-policy` | ✅ 站长恒可写；写闸门同 Java |
| `POST /api/app/auth/register` / `login` / `logout` / `claim` | ✅ BCrypt(cost10)、限流 5 次/10 分钟、会话写入/撤销 |
| 管理端只读：`admin/roots`、`rating-policy`、`studios`、`persons`、`videos`、`review`、`tags` | ✅ 仅站长；失败体 `{code,msg}` |
| 管理端写：`PUT rating-policy`、库根 CRUD、视频/相册评级、批量评级、审核状态/采纳 | ✅ phase 3c-1 |
| 管理端写：工作室 / 人物 CRUD | ✅ phase 3c-2 |
| 站端编辑：`GET tags`、视频 meta 读写、简介读写、相册标题/备注 | ✅ phase 3c-3a |
| 管理端写：回收站恢复、扫描任务、编辑弹层（标签/人物/工作室替换） | ✅ phase 3c-3b（真实扫描已与 8080 对照，合同 §7.15） |
| SQLite 目录镜像：导入器 + 影子双读 | ✅ phase 4.1 / 4.2（`-sqlite-mode shadow`；对外的读仍走 MySQL，切读是 4.3） |
| Vue `dist` 嵌入 exe | ⏳ phase 5 |

## 构建

Go 工具链放在仓库外（`tools/` 已 gitignore），本机解压在 `tools/go1.27.4`：

```bash
export PATH="/e/111/project/QTools/tools/go1.27.4/bin:$PATH"
export GOPROXY=https://goproxy.cn,direct   # 本机 proxy.golang.org 不通
cd QTools/media-server
go build -trimpath -ldflags "-s -w" -o ../../tools/media-server.exe ./cmd/media-server
```

产物约 15.3 MB（含 MySQL 驱动、yaml.v3、纯 Go 的 SQLite 与排序规则表），`media-server.exe` 不入库。**产物要放在 `<ROOT>/tools/` 下再启动**：
回收站 / 扫描要写媒体根，放在别的目录运行时写库根会被拒（HANDOFF §37.39）。

## 运行

```bash
# 推荐：读与 8080 同一份配置（先 application.yml 再 secret.yml，后者覆盖前者）
./media-server.exe -addr 127.0.0.1:8091 \
  -config <ROOT>/config/application.yml \
  -config <ROOT>/QTools/qtools-admin/src/main/resources/secret.yml

# 或全部走 flag / 环境变量
MEDIA_ADDR=127.0.0.1:8091 \
MEDIA_DSN='root:***@tcp(127.0.0.1:3307)/qtools?charset=utf8mb4&parseTime=true&loc=Local' \
MEDIA_ROOT='E:/111/视频' \
MEDIA_THUMBS='E:/111/project/QTools/data/media/thumbs' \
./media-server.exe
```

每一项的优先级：**命令行 > 环境变量 > `-config` 的 yml > 内置默认值**。`-config` 读 `qtools.home`、
`qtools.media.*`（rootPath / thumbsPath / trashPath / nodePath / scanScript / scanOutPath / scanArgs / ffmpeg / ffprobe /
mysqlClient / scan.coverSuffixes / scanTimeoutMinutes / maintainTimeoutMinutes / deriveTimeoutMinutes）与 `qtools.app.jwt.secret`；
`${qtools.home:…}` 占位符按 `-home` > `QTOOLS_HOME` > yml 解析，解析不了直接退出。

| 参数 | 环境变量 | 内置默认值 | 对应配置 |
|---|---|---|---|
| `-config`（可重复） | `MEDIA_CONFIG`（逗号分隔） | 空 = 不读 yml | 与 Java `spring.config.additional-location` 同一批文件 |
| `-home` | `QTOOLS_HOME` | yml 里的 `qtools.home` | `qtools.home` |
| `-addr` | `MEDIA_ADDR` | `127.0.0.1:8091` | — |
| `-dsn` | `MEDIA_DSN` | 本机开发库 | `spring.datasource` |
| `-root` | `MEDIA_ROOT` | `E:/111/视频` | `qtools.media.rootPath` |
| `-thumbs` | `MEDIA_THUMBS` | `<repo>/data/media/thumbs` | `qtools.media.thumbsPath` |
| `-trash` | `MEDIA_TRASH` | `<root>/_媒体站/trash` | `qtools.media.trashPath` |
| `-node` / `-scan-script` / `-scan-out` / `-scan-args` | `MEDIA_NODE` / `MEDIA_SCAN_SCRIPT` / `MEDIA_SCAN_OUT` / `MEDIA_SCAN_ARGS` | 便携布局本机值 | `qtools.media.nodePath / scanScript / scanOutPath / scanArgs` |
| `-ffmpeg` / `-ffprobe` / `-mysql` | `MEDIA_FFMPEG` / `MEDIA_FFPROBE` / `MEDIA_MYSQL` | 便携布局本机值 | `qtools.media.ffmpeg / ffprobe / mysqlClient` |
| `-cover-suffixes` | `MEDIA_COVER_SUFFIXES` | `-封面,-cover,_cover,_封面` | `qtools.media.scan.coverSuffixes` |
| `-jwt-secret` | `MEDIA_JWT_SECRET` | 空（有 `-config` 时取 secret.yml） | `qtools.app.jwt.secret` |
| `-jwt-issuer` | `MEDIA_JWT_ISSUER` | `qtools-app` | `qtools.app.jwt.issuer` |
| `-jwt-expire-days` | `MEDIA_JWT_EXPIRE_DAYS` | `7` | `qtools.app.jwt.expireDays` |
| `-sqlite` | `MEDIA_SQLITE` | 缩略图目录旁的 `catalog.sqlite` | `qtools.media.sqlitePath`（SQLite 目录镜像文件） |
| `-sqlite-mode` | `MEDIA_SQLITE_MODE` | `off` | `qtools.media.sqliteMode`：`off` / `shadow` / `read`（`read` 尚未开放） |
| `-sqlite-import` / `-sqlite-verify` | — | `false` | 一次性：导入 / 导入并逐行校验后退出 |

## SQLite 目录镜像（phase 4）

定位：SQLite 是**媒体目录的只读镜像**，事实源仍是 MySQL——Java 与 Node 脚本还在写 MySQL，镜像只负责读、不可写。
用户数据（收藏 / 最近 / 播放列表 / 账号）不在镜像里。详见合同 §7.16。

- 导入按 MySQL 的 `information_schema` 现生成表结构，文本列带自定义排序规则 `uca_ai`（与 `utf8mb4_0900_ai_ci` 的顺序和等价类一致）。
- `shadow`：目录类 GET 在 MySQL 与 SQLite 各跑一遍并比对 JSON，对外应答仍来自 MySQL；计数看 `GET /healthz` 的 `shadow` 字段。
  启动即整表重导一次（约 0.4 秒），之后 MySQL 被改不会跟——长跑后出现差异是预期的，先 `-sqlite-import` 再比。
- `read`（目录读改由镜像提供）**尚未开放**：要先做同步，且是用户可见的变化，需单独确认。

- 默认端口 **8091**，不碰 8080 的 Java 站；切流前只做对照验证。
- **触发扫描前必须带 `-config`**（或显式 `-scan-args`）：内置默认的 `scanArgs` 只是应急兜底，部署机的 `config/application.yml`
  才是 8080 实际用的那份（2026-12-03 两份差一个 `--assign-by=rule`，直接真扫会按目录归册，见合同 §7.15）。
- DSN 里的密码是本地开发库默认值，正式部署用环境变量覆盖。
- `MEDIA_JWT_SECRET` 缺失或不足 32 字节时**登录态关闭**（一切按游客），启动日志会 WARN；带 `-config` 时自动取 secret.yml。

## 与 Java 版的已知差异

- **数字格式**：`fps` 输出 `60`、`dur` 输出 `23.57`，Java 输出 `60.000` / `23.570`（DECIMAL 标度）。
  JSON 数字语义相同，前端按 number 处理；因此同一份索引的字节长度会差几十字节。
- **可见性**：Go 每次请求实时读 `media_rating_policy` / `media_root`，Java 详情走索引快照——改策略后 Go 立即生效、Java 要等重建。
- **同相册重复 seq 的并列顺序**：Go 按主键 id 定序（稳定）；Java/MySQL 并列顺序不保证稳定。本库相册 a182 有一对照片（seq=461）两边先后互换，
  `/api/media/index` 因此差 2 个位置（2026-12-03 拍板，合同 §7.16.5）。
- **头像裁剪**：Go 用标准库解码 + 裁剪（优先原图，失败退回 `pv`/`p`），输出 JPEG q90；Java 用 `MediaAvatarCrop`（ImageIO/ffmpeg）。两者裁出的字节不同，裁切区域一致。
- **错误响应**：`{"error":"not found"}` / `{"error":"forbidden"}` 与 Java 同形；`Content-Type` 为 `application/json;charset=utf-8`。
- **鉴权只做校验**：有效 token → 账号态（数据键 `u:<id>`）；无 token / 无效 token → 游客（站端匿名必须可用，不报 401）。
- **账号写流程已实现**：注册（pending）/ 登录（BCrypt + 限流）/ 登出（撤销 jti）/ 认领设备。
  Go 与 Java 的 bcrypt 哈希、token 双向互通（互测通过）；邮箱/手机号注册与登录仍 501（与 Java 一致）。
- **`views`（人物四视图封面）**：本机没有 `media_person_cover` 表，Java 也不输出该键；Go 暂不实现，待表落地后补。
- **`POST /api/media/user`（合并式批量写）**：v2 页面不用，暂未实现；单条收藏 / 最近浏览已覆盖。

## 目录

```
cmd/media-server/main.go        启动 + 优雅退出 + 配置（命令行 > 环境变量 > -config 的 yml > 内置默认）
internal/config/yml.go         读与 Java 同源的 application.yml / secret.yml（qtools.media.*、占位符解析）
internal/mirror/                SQLite 目录镜像：排序规则、按 information_schema 生成表结构、导入、逐行校验、SQL 分流与改写
internal/shadow/shadow.go       影子双读：目录读请求在两个数据源各跑一遍并比对，对外应答来自 MySQL
internal/auth/jwt.go            app token 校验（HS256 / iss / scope / jti / sub）
internal/store/store.go         MySQL 连接、视频详情（phase 1）
internal/store/auth.go          token → 账号、角色、/api/app/auth/me
internal/store/owner.go         设备键 / 账号键解析（u:<id>）+ media_owner 资料
internal/store/index.go         /api/media/index 聚合 + 60s 快照 + 可见性
internal/store/person.go        persons / person / videos / albums / 游客统计
internal/store/album.go         相册详情
internal/store/files.go         文件定位（多根、内容寻址、路径白名单）
internal/store/userdata.go      收藏 / 最近浏览 / 设备态→账号态
internal/store/playlist.go      播放列表
internal/store/filter.go        保存的筛选
internal/store/editpolicy.go    站端编辑策略（off/local/full）
internal/httpapi/server.go      路由、JSON、ETag/304、CORS
internal/httpapi/session.go     请求级身份（token + X-Ms-Owner / cookie）
internal/httpapi/userdata.go    用户数据接口
internal/httpapi/files.go       file/thumb/preview/sprite + Range + 头像裁剪
```

下一步按 `QTools-C/doc/媒体库v2-合同.md` §7 逐节补接口；每补一节，用同一 `id` 对比 8080 / 8091 的 JSON。
