# doc/media-import —— 只剩图片分级脚本

> 2026-12-09 起，这里**只有一个脚本**：`classify-photos.js`（图片内容自动分级）。
> MySQL 时代的整条脚本链（`scan-media.js` / `build-thumbs.js` / `enrich-meta.js` / `import*.js` /
> `export-bundle.js` / `normalize-tags.js` / `probe-codec.js` / `*.mjs` 维护脚本与 `import.sql`）
> 已随 Java 媒体模块一起下线，见本文件末尾「历史」。

## classify-photos.js 是什么

给一批**已经入库**的照片打分，判定线上可见性。由媒体站（QMedia，8094）的后端起子进程调用，
不给人手跑：

- 调用方：`POST /api/media/admin/rating/classify-photos`（QMedia `internal/httpapi/admin_classify.go`），
  按册分批（默认 30 张）；配置项 `qmedia.media.classifyScript` 指向本文件。
- 输入：`--photos=<json 文件，[{id, hash, seq}]>` `--thumbs=<thumbs 根目录>`
- 输出（stdout，一行一个 JSON）：
  - `RESULT {"id":113391,"seq":0,"rating":"restricted","porn":0.89,"sexy":0.07,"neutral":0.02}`
  - `ERROR {"id":113392,"message":"thumb missing"}`
  - `DONE {"checked":30,"failed":0,"ms":21000}`
- 判定口径（只判画面硬线，不猜「擦边」）：
  - `Porn+Hentai >= 0.60` → `restricted`
  - `Sexy >= 0.45` 或 `Porn >= 0.30` → `guidance`
  - `Neutral >= 0.55` → `general`
  - 其余 → `review`（不写库，交人工）
- 脚本**自己不写库**：落库由 QMedia 调既有的 `/rating/batch` 完成。

## 依赖

本目录的 `node_modules` 由 `package.json` 装（`nsfwjs` + `@tensorflow/tfjs` + `sharp`，约 330 MB，
`@tensorflow` 占 264 MB）。换机器后需要：

```bash
cd QTools/doc/media-import
npm install          # 依赖不进 git，装完才有 node_modules
node classify-photos.js --photos=tmp/photos.json --thumbs=E:/111/视频/_thumbs
```

不装依赖时 QMedia 的分级接口会以「起不来 / ERROR」收场，其余功能不受影响。

## 历史（2026-12-09 之前）

这里曾是「媒体库导入」工具箱，服务于 Java + MySQL 版的媒体站。整套能力后来逐块搬进 QMedia 的 Go 代码，
两套实现的口径（落盘命名、GC 规则、帧计划、探测参数）刻意对齐，旧脚本文件名仍作为「规格出处」出现在
QMedia 的注释里，例如 `internal/mediajob/mediajob.go:4`、`internal/scanplan/fixposter.go:18`：

| 曾经在这里 | 现在在 QMedia |
| :--- | :--- |
| `scan-media.js`（扫盘建库、幂等 upsert、missing 标记） | `internal/scanplan`（`Scan` / `PlanImportDB` / `BuildSQLiteStmts` / `Apply`） |
| `build-thumbs.js`（视频封面、p8/pv 缩略图、精灵图、预览片、gc） | `internal/mediajob`（`mediajob.go` / `photos.go` / `gc.go` / `clip.go`） |
| `enrich-meta.js`（ffprobe 补 `dur/w/h/vcodec/fps`） | `internal/mediajob/probe.go` |
| `import.js` / `import-user.js` / `import.sql` / `export-bundle.js` / `import-bundle.js` | 无（一次性迁移工具，任务已完成；便携包改用 SQLite 文件本身） |
| `normalize-tags.js` / `probe-codec.js` / `audit-missing.mjs` / `backfill-orientation.mjs` / `fix-*.mjs` | 无（一次性数据修正，已执行完） |

原始内容都在 git 历史里（`git log -- doc/media-import`），需要口径时查提交而不是查文件。
