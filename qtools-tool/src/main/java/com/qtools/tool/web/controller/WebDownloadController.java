package com.qtools.tool.web.controller;

import java.io.IOException;
import java.io.InputStream;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Semaphore;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.core.io.FileSystemResource;
import org.springframework.core.io.Resource;
import org.springframework.http.HttpHeaders;
import org.springframework.http.HttpStatus;
import org.springframework.http.MediaType;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestHeader;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import com.qtools.common.annotation.Anonymous;
import com.qtools.tool.mapper.ToolWebPostMapper;

/**
 * 「保存到本地」与下载记录（P6.115）
 *
 * <p>服务端本来就有一份下载好的 mp4（{@code data/media/web/<源站id>/video.mp4}），
 * 「保存到本地」直接把它以附件形式吐给浏览器，不重复下载一遍；
 * 还没下载过的先入队准备，准备完前端再触发浏览器下载。</p>
 *
 * @author qtools
 */
@Anonymous
@RestController
@RequestMapping("/tool/web")
public class WebDownloadController
{
    private static final Logger log = LoggerFactory.getLogger(WebDownloadController.class);

    /** 服务端运行根，启动脚本以 -Dqtools.home 传入（缺省为便携布局） */
    private static final String HOME = System.getProperty("qtools.home", "E:/111/project/QTools");

    private static final String WEBROOT = HOME + "/data/media/web";

    /** tool_web_download.state 的合法取值（DDL 注释 + ToolWebPostMapper.xml / WebAutoImportService 里实际在用的） */
    private static final Set<String> DOWNLOAD_STATES = Set.of(
            "queued", "running", "preparing", "importing", "ready", "done", "error", "pending_import");

    /** 下载 sidecar（ffmpeg 拉 HLS 的活儿都交给它） */
    private static final String SIDECAR = "http://127.0.0.1:8765";

    /** 打包等待用的独立线程池：轮询等 sidecar 落盘不能占用 Tomcat 请求线程 */
    private static final ExecutorService ZIP_WAIT_POOL = Executors.newFixedThreadPool(4, r -> {
        Thread t = new Thread(r, "web-zip-wait");
        t.setDaemon(true);
        return t;
    });

    /** 同时在途的打包作业上限：超过直接 503，不让排队无限涨 */
    private static final Semaphore ZIP_SLOTS = new Semaphore(8);

    private final HttpClient http = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(3)).build();

    @Autowired
    private javax.sql.DataSource dataSource;

    @Autowired
    private ToolWebPostMapper toolWebPostMapper;

    /** 匿名归属键解析：账号态 u:<userId>，否则退回 X-Ms-Owner 设备键 */
    @Autowired
    private com.qtools.tool.web.support.WebOwnerResolver webOwnerResolver;

    /** 用户端 token 校验（qtools-common 接口，实现在 qtools-app）；用来判断是不是站长 */
    @Autowired(required = false)
    private com.qtools.common.security.IAppTokenVerifier appTokenVerifier;

    /**
     * 当前身份能力：{@code GET /tool/web/capabilities}
     *
     * <p>{@code canSaveToMedia} 现在恒为 false：「保存到媒体站」已随媒体站一起下线
     * （媒体站唯一实现是 QMedia），弹窗里的那一路不会再出现。</p>
     */
    @GetMapping("/capabilities")
    public Map<String, Object> capabilities(@RequestHeader(value = "Authorization", required = false) String authorization)
    {
        Map<String, Object> out = new LinkedHashMap<>();
        boolean owner = false;
        if (authorization != null && authorization.startsWith("Bearer ") && appTokenVerifier != null)
        {
            try
            {
                Long uid = appTokenVerifier.verifyUserId(authorization.substring(7).trim());
                if (uid != null)
                {
                    com.qtools.common.security.AppUserProfile profile = appTokenVerifier.profileOf(uid);
                    owner = profile != null && profile.isOwner();
                }
            }
            catch (RuntimeException e)
            {
                owner = false;
            }
        }
        out.put("owner", owner);
        out.put("loggedIn", ownerUserId(authorization) != null);
        out.put("canSaveToMedia", false);
        return out;
    }

    /** 有效 token 的 userId；没登录或 token 失效返回 null */
    private Long ownerUserId(String authorization)
    {
        if (authorization == null || !authorization.startsWith("Bearer ") || appTokenVerifier == null)
        {
            return null;
        }
        try
        {
            return appTokenVerifier.verifyUserId(authorization.substring(7).trim());
        }
        catch (RuntimeException e)
        {
            return null;
        }
    }

    /** 删除下载记录：{@code DELETE /tool/web/download-record/{id}}（只能删本设备/本账号那条） */
    @org.springframework.web.bind.annotation.DeleteMapping("/download-record/{id}")
    public Map<String, Object> deleteRecord(@org.springframework.web.bind.annotation.PathVariable("id") Long id,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader)
    {
        Map<String, Object> out = new LinkedHashMap<>();
        String ownerKey = webOwnerResolver.resolve(authorization, ownerHeader, null);
        if (ownerKey == null)
        {
            out.put("ok", false);
            out.put("error", "缺少归属标识，无法删除");
            return out;
        }
        int rows = new org.springframework.jdbc.core.JdbcTemplate(dataSource)
                .update("delete from tool_web_download where id = ? and owner_key = ?", id, ownerKey);
        out.put("ok", rows > 0);
        if (rows == 0)
        {
            out.put("error", "记录不存在，或不属于当前设备/账号");
        }
        return out;
    }

    /** 记录一条下载：{@code POST /tool/web/download-record}  body: {postId, mode, params} */
    @PostMapping("/download-record")
    public Map<String, Object> createRecord(@RequestBody Map<String, Object> body,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader)
    {
        Map<String, Object> out = new LinkedHashMap<>();
        Long postId = toLong(body.get("postId"));
        String mode = body.get("mode") == null ? "local" : String.valueOf(body.get("mode"));
        String params = body.get("params") == null ? null
                : String.valueOf(body.get("params"));
        if (postId == null)
        {
            out.put("ok", false);
            out.put("error", "缺少 postId");
            return out;
        }
        String kind = body.get("kind") == null ? ("media".equals(mode) ? "video" : "local") : String.valueOf(body.get("kind"));
        toolWebPostMapper.insertDownload(postId, mode, "queued", params, kind);
        long id = toolWebPostMapper.selectLastInsertId();
        String ownerKey = webOwnerResolver.resolve(authorization, ownerHeader, null);
        if (ownerKey != null)
        {
            // 归属键随行落库：匿名前台只能动自己那条（P0-01）
            new org.springframework.jdbc.core.JdbcTemplate(dataSource)
                    .update("update tool_web_download set owner_key = ? where id = ?", ownerKey, id);
        }
        out.put("ok", true);
        out.put("id", id);
        out.put("record", toolWebPostMapper.selectDownload(id));
        return out;
    }

    /** 更新进度 / 结果：{@code POST /tool/web/download-record-update} */
    @PostMapping("/download-record-update")
    public Map<String, Object> updateRecord(@RequestBody Map<String, Object> body,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader)
    {
        Long id = toLong(body.get("id"));
        Map<String, Object> out = new LinkedHashMap<>();
        if (id == null)
        {
            out.put("ok", false);
            return out;
        }
        Map<String, Object> row = toolWebPostMapper.selectDownload(id);
        if (row == null)
        {
            out.put("ok", false);
            out.put("error", "记录不存在");
            return out;
        }
        Object rowOwner = row.get("ownerKey");
        String ownerKey = webOwnerResolver.resolve(authorization, ownerHeader, null);
        // 迁移前的老记录 owner_key 为空，放行以免部署瞬间打断在途下载；新记录一律按归属校验
        if (rowOwner != null && !String.valueOf(rowOwner).isEmpty()
                && (ownerKey == null || !ownerKey.equals(String.valueOf(rowOwner))))
        {
            out.put("ok", false);
            out.put("error", "无权更新该记录");
            return out;
        }
        String state = body.get("state") == null ? "done" : String.valueOf(body.get("state"));
        if (!DOWNLOAD_STATES.contains(state))
        {
            out.put("ok", false);
            out.put("error", "非法 state");
            return out;
        }
        Integer rawPercent = toInt(body.get("percent"));
        int percent = rawPercent == null ? 100 : Math.min(100, Math.max(0, rawPercent));
        Long size = toLong(body.get("sizeBytes"));
        String error = body.get("error") == null ? null : String.valueOf(body.get("error"));
        if (error != null && error.length() > 255)
        {
            error = error.substring(0, 255);
        }
        toolWebPostMapper.updateDownload(id, state, percent, size, error);
        out.put("ok", true);
        out.put("record", toolWebPostMapper.selectDownload(id));
        return out;
    }

    /** 下载记录列表：{@code GET /tool/web/download-records?limit=20}（只列本设备/本账号的） */
    @GetMapping("/download-records")
    public Map<String, Object> records(@RequestParam(value = "limit", required = false, defaultValue = "20") int limit,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader)
    {
        Map<String, Object> out = new LinkedHashMap<>();
        String ownerKey = webOwnerResolver.resolve(authorization, ownerHeader, null);
        // 没有归属标识就看不到任何记录：列表里有 params/error，不能全站共看（P0-01 同一条缝）
        List<Map<String, Object>> rows = ownerKey == null ? List.of()
                : toolWebPostMapper.selectDownloads(Math.min(Math.max(limit, 1), 100), ownerKey);
        out.put("rows", rows);
        return out;
    }

    /** 单条记录（前端轮询准备进度用）：{@code GET /tool/web/download-record/1}（只能看本设备/本账号那条） */
    @GetMapping("/download-record")
    public ResponseEntity<Map<String, Object>> record(@RequestParam("id") Long id,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader)
    {
        Map<String, Object> row = toolWebPostMapper.selectDownload(id);
        if (row == null)
        {
            return ResponseEntity.status(HttpStatus.NOT_FOUND).body(Map.of("ok", false, "error", "记录不存在"));
        }
        Object rowOwner = row.get("ownerKey");
        String ownerKey = webOwnerResolver.resolve(authorization, ownerHeader, null);
        if (rowOwner != null && !String.valueOf(rowOwner).isEmpty()
                && (ownerKey == null || !ownerKey.equals(String.valueOf(rowOwner))))
        {
            return ResponseEntity.status(HttpStatus.FORBIDDEN).body(Map.of("ok", false, "error", "无权查看该记录"));
        }
        return ResponseEntity.ok(row);
    }

    /**
     * 图片打包下载：{@code GET /tool/web/images/zip/{postId}}
     *
     * <p>把该条目在服务端的图集打成一个 zip 返回；只读磁盘，不落临时文件。</p>
     */
    @GetMapping("/images/zip/{postId}")
    public void zipImages(@org.springframework.web.bind.annotation.PathVariable("postId") Long postId,
            jakarta.servlet.http.HttpServletResponse response) throws IOException
    {
        Map<String, Object> row = toolWebPostMapper.selectOne(postId);
        if (row == null)
        {
            response.setStatus(404);
            return;
        }
        Path dir = Paths.get(WEBROOT, String.valueOf(row.get("sourceId")));
        if (!Files.isDirectory(dir))
        {
            response.setStatus(404);
            return;
        }
        java.util.List<Path> pics;
        try (var stream = Files.list(dir))
        {
            pics = stream.filter(Files::isRegularFile)
                    .filter(p -> p.getFileName().toString().toLowerCase().endsWith(".jpg"))
                    .sorted()
                    .toList();
        }
        if (pics.isEmpty())
        {
            response.setStatus(404);
            return;
        }
        String name = "mrds-" + row.get("sourceId") + "-images.zip";
        response.setContentType("application/zip");
        response.setHeader(HttpHeaders.CONTENT_DISPOSITION, "attachment; filename=\"" + name + "\"");
        try (java.util.zip.ZipOutputStream zos = new java.util.zip.ZipOutputStream(response.getOutputStream()))
        {
            for (Path p : pics)
            {
                zos.putNextEntry(new java.util.zip.ZipEntry(p.getFileName().toString()));
                Files.copy(p, zos);
                zos.closeEntry();
            }
        }
    }

    /**
     * 批量下载：{@code GET /tool/web/local-zip/{postId}}
     *
     * <p>多段视频逐段 ffmpeg 落盘（video.mp4 / v2.mp4 / v3.mp4…），打成 zip 一次性返回。
     * 单视频也用这个接口（zip 里就一个文件），前端不必区分。</p>
     */
    @GetMapping("/local-zip/{postId}")
    public void localZip(@org.springframework.web.bind.annotation.PathVariable("postId") Long postId,
            jakarta.servlet.http.HttpServletRequest request,
            jakarta.servlet.http.HttpServletResponse response) throws IOException
    {
        Map<String, Object> row = toolWebPostMapper.selectOne(postId);
        if (row == null)
        {
            response.sendError(404);
            return;
        }
        if (!ZIP_SLOTS.tryAcquire())
        {
            response.setStatus(503);
            response.setHeader("Retry-After", "10");
            response.setContentType(MediaType.APPLICATION_JSON_VALUE);
            response.setCharacterEncoding("utf-8");
            response.getWriter().write("{\"error\":\"打包任务已满，请稍后重试\"}");
            return;
        }
        String sid = String.valueOf(row.get("sourceId"));
        int count = row.get("videoCount") == null ? 1 : Math.max(1, Integer.parseInt(String.valueOf(row.get("videoCount"))));
        // 请求线程立刻返回：等待落盘与打包丢给 ZIP_WAIT_POOL。
        // 原来在 Tomcat 线程里最多 sleep 180s，并发几个就把线程池占满（P1-01）。
        jakarta.servlet.AsyncContext ctx = request.startAsync();
        ctx.setTimeout(200_000L);
        try
        {
            ZIP_WAIT_POOL.submit(() -> writeLocalZip(ctx, response, postId, sid, count));
        }
        catch (RuntimeException e)
        {
            ZIP_SLOTS.release();
            throw e;
        }
    }

    /** 等 sidecar 逐段落盘再打 zip；跑在 ZIP_WAIT_POOL 线程上，结束必须 complete() 并释放槽位 */
    private void writeLocalZip(jakarta.servlet.AsyncContext ctx, jakarta.servlet.http.HttpServletResponse response,
            Long postId, String sid, int count)
    {
        try
        {
            Path dir = Paths.get(WEBROOT, sid);
            List<Path> files = new ArrayList<>();
            long deadline = System.currentTimeMillis() + 180_000L;
            for (int i = 0; i < count; i++)
            {
                Path f = dir.resolve(i == 0 ? "video.mp4" : ("v" + (i + 1) + ".mp4"));
                if (!Files.exists(f))
                {
                    // 请 sidecar 用 ffmpeg 拉这一段，然后等它出现
                    triggerSidecarDownload(postId, i);
                    long until = Math.min(deadline, System.currentTimeMillis() + 90_000L);
                    while (!Files.exists(f) && System.currentTimeMillis() < until)
                    {
                        Thread.sleep(1500);
                    }
                }
                if (Files.exists(f))
                {
                    files.add(f);
                }
            }
            if (files.isEmpty())
            {
                fail(response, 404);
                return;
            }
            response.setContentType("application/zip");
            response.setHeader(HttpHeaders.CONTENT_DISPOSITION,
                    "attachment; filename=\"mrds-" + sid + "-videos.zip\"");
            try (java.util.zip.ZipOutputStream zos = new java.util.zip.ZipOutputStream(response.getOutputStream()))
            {
                int seq = 1;
                for (Path f : files)
                {
                    zos.putNextEntry(new java.util.zip.ZipEntry(
                            String.format("%s-%02d.mp4", sid, seq++)));
                    Files.copy(f, zos);
                    zos.closeEntry();
                }
            }
        }
        catch (InterruptedException e)
        {
            Thread.currentThread().interrupt();
            fail(response, 503);
        }
        catch (IOException e)
        {
            log.warn("打包下载中断 postId={} err={}", postId, e.toString());
            // 客户端断开后 response 上还挂着 application/zip：容器做错误分发时会把
            // 错误 Map 按 zip 序列化，抛 HttpMessageNotWritableException（日志里一条 ERROR）。
            // 这里先把头清掉，错误分发就会走正常的 JSON。
            clearIfUncommitted(response);
        }
        catch (RuntimeException e)
        {
            log.warn("打包下载失败 postId={} err={}", postId, e.toString());
            fail(response, 500);
        }
        finally
        {
            ZIP_SLOTS.release();
            try
            {
                ctx.complete();
            }
            catch (IllegalStateException ignored)
            {
                // 客户端已断开或 async 已超时，容器自己回收
            }
        }
    }

    /** 异步线程里改状态码：先清掉可能已设的 Content-Type/头，再交给容器出错误页 */
    private void fail(jakarta.servlet.http.HttpServletResponse response, int status)
    {
        if (response.isCommitted())
        {
            return;
        }
        try
        {
            response.reset();
            response.sendError(status);
        }
        catch (IOException e)
        {
            log.warn("回写状态码 {} 失败 err={}", status, e.toString());
        }
        catch (IllegalStateException e)
        {
            log.warn("回写状态码 {} 失败（async 已结束）err={}", status, e.toString());
        }
    }

    /** 响应未提交时把头和缓冲清干净（已提交就只能记日志，容器自己回收） */
    private void clearIfUncommitted(jakarta.servlet.http.HttpServletResponse response)
    {
        if (response.isCommitted())
        {
            return;
        }
        try
        {
            response.reset();
        }
        catch (IllegalStateException ignored)
        {
            // 已被容器接管
        }
    }

    /** 通知 sidecar 用 ffmpeg 下载第 index 段（异步，失败只记日志） */
    private void triggerSidecarDownload(Long postId, int index)
    {
        try
        {
            HttpRequest req = HttpRequest.newBuilder(URI.create(SIDECAR + "/download"))
                    .timeout(Duration.ofSeconds(10))
                    .header("Content-Type", "application/json")
                    .POST(HttpRequest.BodyPublishers.ofString("{\"id\":" + postId + ",\"index\":" + index + "}"))
                    .build();
            http.send(req, HttpResponse.BodyHandlers.discarding());
        }
        catch (Exception e)
        {
            log.warn("触发分段下载失败 postId={} index={} err={}", postId, index, e.toString());
        }
    }

    /** 入参里的数字：缺失、空串、非数字都当成「没传」，不让匿名入参把接口打成 500 */
    private static Long toLong(Object raw)
    {
        try
        {
            return raw == null ? null : Long.valueOf(String.valueOf(raw).trim());
        }
        catch (NumberFormatException e)
        {
            return null;
        }
    }

    private static Integer toInt(Object raw)
    {
        try
        {
            return raw == null ? null : Integer.valueOf(String.valueOf(raw).trim());
        }
        catch (NumberFormatException e)
        {
            return null;
        }
    }

    @GetMapping("/local/{postId}")
    public ResponseEntity<Resource> local(@org.springframework.web.bind.annotation.PathVariable("postId") Long postId)
    {
        Map<String, Object> row = toolWebPostMapper.selectOne(postId);
        if (row == null)
        {
            return ResponseEntity.notFound().build();
        }
        String file = row.get("videoFile") == null ? null : String.valueOf(row.get("videoFile"));
        if (file == null || file.isEmpty())
        {
            return ResponseEntity.notFound().build();
        }
        // videoFile 形如 /web/<源站id>/video.mp4，映射到磁盘目录
        String rel = file.startsWith("/web/") ? file.substring(5) : file;
        Path path = Paths.get(WEBROOT, rel);
        if (!Files.isReadable(path))
        {
            return ResponseEntity.notFound().build();
        }
        long size = 0;
        try (InputStream in = Files.newInputStream(path))
        {
            size = Files.size(path);
        }
        catch (IOException e)
        {
            log.warn("读取本地视频失败 {}", path);
            return ResponseEntity.notFound().build();
        }
        String name = "mrds-" + row.get("sourceId") + ".mp4";
        return ResponseEntity.ok()
                .contentType(MediaType.parseMediaType("video/mp4"))
                .header(HttpHeaders.CONTENT_DISPOSITION, "attachment; filename=\"" + name + "\"")
                .contentLength(size)
                .body(new FileSystemResource(path));
    }
}
