# media-server（Go 骨架，第一阶段）

媒体站的 Go 单文件后端。目标：一个 exe + 一份数据，不依赖 Java / 若依 / 外置服务。

**当前只完成骨架**，不是可替换后端：

| 能力 | 状态 |
|---|---|
| `GET /healthz` | ✅ |
| `GET /api/media/video/{id}` | ✅ 与 Java 版逐字段对齐（19 个键） |
| 游客可见性（hidden / 库根 guestVisible / 分级策略） | ✅ 实时读库 |
| 其余站端接口（index / persons / albums / photos / 收藏 / 播放列表…） | ⏳ |
| 管理端接口（`/api/media/admin/**`） | ⏳ |
| SQLite 存储 | ⏳ 目前读现有 MySQL（`qtools` 库） |

## 构建

Go 工具链放在仓库外（`tools/` 已 gitignore），本机解压在 `tools/go1.27.4`：

```bash
export PATH="/e/111/project/QTools/tools/go1.27.4/bin:$PATH"
export GOPROXY=https://goproxy.cn,direct   # 本机 proxy.golang.org 不通
cd QTools/media-server
go build -trimpath -ldflags "-s -w" -o media-server.exe ./cmd/media-server
```

产物约 7.6 MB（含 MySQL 驱动），`media-server.exe` 不入库。

## 运行

```bash
./media-server.exe -addr 127.0.0.1:8091
# 或
MEDIA_ADDR=127.0.0.1:8091 \
MEDIA_DSN='root:***@tcp(127.0.0.1:3307)/qtools?charset=utf8mb4&parseTime=true&loc=Local' \
./media-server.exe
```

- 默认端口 **8091**，不碰 8080 的 Java 站；切流前只做对照验证。
- DSN 里的密码是本地开发库默认值，正式部署用环境变量覆盖。

## 与 Java 版的已知差异

- `fps` 输出 `60`，Java 输出 `60.000`：JSON 数字语义相同，前端按 number 处理。
- 可见性：Go 每次请求实时读 `media_rating_policy` / `media_root`，Java 详情页走索引快照——改策略后 Go 立即生效、Java 要等重建。这是 Go 侧更正确的行为，切换时按此写测试。
- 未做鉴权：当前等于「游客」视角；登录态、owner、管理端后续按合同补。

## 目录

```
cmd/media-server/main.go      启动 + 优雅退出
internal/store/store.go       MySQL 数据访问（Video）
internal/store/policy.go      游客可见分级
internal/httpapi/server.go    路由与 JSON 输出
```

下一步按 `QTools-C/doc/媒体库v2-合同.md` 逐节补接口；每补一节，用同一 `id` 对比 8080 / 8091 的 JSON。
