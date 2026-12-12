package com.qtools.tool.web.controller;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.LinkedHashSet;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.http.HttpHeaders;
import org.springframework.http.HttpStatus;
import org.springframework.http.MediaType;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import com.qtools.common.annotation.Anonymous;
import com.qtools.tool.mapper.ToolWebPostMapper;

/**
 * 「内容聚合」的播放代理（P6.111）
 *
 * <p>为什么必须代理：源站播放列表是签名 HLS（{@code auth_key} 带时效），分片是 AES-128 加密且放在
 * 另一个域名上，浏览器直连会同时踩到跨域、防盗链、签名过期三件事。这里把播放列表整份改写，
 * 把分片和密钥都换成 {@code /api/tool/web/hls/{id}/part?u=…}，前端 hls.js 只跟本站打交道。</p>
 *
 * <p>只做转发，不落盘：源站内容归属不变，本站不再分发静态副本。</p>
 *
 * @author qtools
 */
@Anonymous
@RestController
@RequestMapping("/tool/web")
public class WebPlayController
{
    private static final Logger log = LoggerFactory.getLogger(WebPlayController.class);

    /** 分片上限：单段通常 1–3 MB，超过这个说明取到了非分片内容（防止被当成任意文件下载通道） */
    private static final int PART_MAX_BYTES = 32 * 1024 * 1024;

    /** 允许代理的域名后缀（源站播放列表与分片所在的两家 CDN） */
    private static final String[] HOST_SUFFIXES = { "ohjzmm.cn", "doudou520.online", "hhjd.mobi" };

    /** 上次尝试自举 sidecar 的时间（30 秒节流，避免每次请求都 spawn） */
    private volatile long lastSpawnAttempt = 0L;

    /** 重签 sidecar（doc/watermark/resign-sidecar.mjs） */
    private static final String SIDECAR = System.getProperty("qtools.resign.url", "http://127.0.0.1:8765");

    /** 播放列表域名白名单的有效期：够一次播放用，过了就当没学到，避免只增不减 */
    private static final long PLAYLIST_TTL_MS = 10 * 60 * 1000L;

    /** 白名单条目数上限：超过就先清掉过期条目 */
    private static final int PLAYLIST_CACHE_MAX = 512;

    /** 每个条目最近一次播放列表里出现过的域名，用于校验 part 的 u 参数 */
    private final Map<Long, PlaylistCache> playlistCache = new ConcurrentHashMap<>();

    /**
     * 重签时顺带学到的「源站这一帖现在一共几段」。
     *
     * <p>用来把「第 N 段源站已下架」判成 410：库里数组还留着这一段，但源站页面只给 K 段（K&lt;=N），
     * 重签多少次都还是 K 段 —— 不给结论的话前端要白重试 9 次约 55 秒，而且用户会以为站点坏了。
     * 只信 30 分钟：源站会补段，一次判死会把能恢复的段封在 410 里。</p>
     */
    private static final long FRESH_TTL_MS = 30 * 60 * 1000L;
    private static final Map<Long, FreshSegments> FRESH_SEGMENTS = new ConcurrentHashMap<>();

    private static final class FreshSegments
    {
        final int count;
        final long at;

        FreshSegments(int count, long at)
        {
            this.count = count;
            this.at = at;
        }
    }
    /** 正在后台重签的帖子（避免同一帖子并发开多个浏览器） */
    private final java.util.Set<Long> resignInFlight = java.util.concurrent.ConcurrentHashMap.newKeySet();

    private final HttpClient http = HttpClient.newBuilder()
            .connectTimeout(Duration.ofSeconds(10))
            .followRedirects(HttpClient.Redirect.NORMAL)
            .build();

    @Autowired
    private ToolWebPostMapper toolWebPostMapper;

    /**
     * 触发一轮抓取：{@code POST /api/tool/web/refresh?quick=1}
     *
     * <p>quick=1 只抓最新一层（约 20 秒），前端在列表页打开/刷新时调用；quick=0 跑完整轮次（约 4 分钟）。
     * 立刻返回，抓取在 sidecar 里异步跑，前端过一会儿重新拉列表即可。</p>
     */
    @PostMapping("/refresh")
    public Map<String, Object> refresh(@RequestParam(value = "quick", required = false, defaultValue = "1") int quick)
    {
        Map<String, Object> out = new LinkedHashMap<>();
        ensureSidecar();
        try
        {
            HttpRequest req = HttpRequest.newBuilder(
                    URI.create(SIDECAR + "/refresh?quick=" + (quick > 0 ? 1 : 0)))
                    .timeout(Duration.ofSeconds(3))
                    .POST(HttpRequest.BodyPublishers.noBody())
                    .build();
            HttpResponse<String> resp = http.send(req, HttpResponse.BodyHandlers.ofString());
            out.put("started", resp.statusCode() == 202);
            out.put("quick", quick > 0);
        }
        catch (Exception e)
        {
            log.warn("触发抓取失败 quick={} err={}", quick, e.toString());
            out.put("started", false);
            out.put("error", "sidecar 不可用");
        }
        return out;
    }

    /**
     * 排队抓详情：{@code POST /api/tool/web/prefetch}，body {@code {"ids":[1,2,3],"priority":"view"}}
     *
     * <p>前端在列表加载完把"当前页里还没有详情的 id"丢进来，sidecar 的队列串行抓（并发 1），
     * 抓完前端重载当前页即可看到封面与正文。priority=open 表示用户已经点开，插队头。</p>
     */
    @PostMapping("/prefetch")
    public Map<String, Object> prefetch(@RequestBody(required = false) Map<String, Object> body)
    {
        Map<String, Object> out = new LinkedHashMap<>();
        Object rawIds = body == null ? null : body.get("ids");
        List<Object> ids = rawIds instanceof List ? (List<Object>) rawIds : List.of();
        String priority = body != null && "open".equals(body.get("priority")) ? "open" : "view";
        if (ids.isEmpty())
        {
            out.put("queued", 0);
            return out;
        }
        ensureSidecar();
        try
        {
            String json = "{\"ids\":" + new com.fasterxml.jackson.databind.ObjectMapper().writeValueAsString(ids)
                    + ",\"priority\":\"" + priority + "\"}";
            HttpRequest req = HttpRequest.newBuilder(URI.create(SIDECAR + "/prefetch"))
                    .timeout(Duration.ofSeconds(5))
                    .header("Content-Type", "application/json")
                    .POST(HttpRequest.BodyPublishers.ofString(json))
                    .build();
            HttpResponse<String> resp = http.send(req, HttpResponse.BodyHandlers.ofString());
            out.put("queued", resp.statusCode() == 200 ? ids.size() : 0);
            out.put("sidecar", resp.statusCode());
        }
        catch (Exception e)
        {
            log.warn("预取入队失败 ids={} err={}", ids.size(), e.toString());
            out.put("queued", 0);
            out.put("error", "sidecar 不可用");
        }
        return out;
    }

    /**
     * 视频入库：{@code POST /api/tool/web/download?postId=1}
     *
     * <p>交给 sidecar 的串行队列：ffmpeg 直接拉 HLS 再 -c copy 存 mp4（不转码），
     * 落盘到 {@code data/media/web/<源站id>/video.mp4}，之后详情页直接播本地文件、不再受签名过期影响。</p>
     */
    @PostMapping("/download")
    public Map<String, Object> download(@RequestParam("postId") Long postId,
            @RequestParam(value = "index", required = false, defaultValue = "0") int index)
    {
        Map<String, Object> out = new LinkedHashMap<>();
        ensureSidecar();
        try
        {
            // index>0 表示多段视频的第 N 段：sidecar 会存成 v2.mp4 / v3.mp4 …
            String body = "{\"id\":" + postId + ",\"index\":" + index + "}";
            HttpRequest req = HttpRequest.newBuilder(URI.create(SIDECAR + "/download"))
                    .timeout(Duration.ofSeconds(5))
                    .header("Content-Type", "application/json")
                    .POST(HttpRequest.BodyPublishers.ofString(body))
                    .build();
            HttpResponse<String> resp = http.send(req, HttpResponse.BodyHandlers.ofString());
            out.put("ok", resp.statusCode() == 200);
        }
        catch (Exception e)
        {
            log.warn("触发下载失败 postId={} err={}", postId, e.toString());
            out.put("ok", false);
            out.put("error", "sidecar 不可用");
        }
        return out;
    }

    /** 播放入口：{@code GET /api/tool/web/play/{id}} → 前端拿 src 交给 hls.js */
    @GetMapping("/play/{id}")
    public Map<String, Object> play(@PathVariable("id") Long id)
    {
        Map<String, Object> out = new LinkedHashMap<>();
        // 必须带 index：XML 里 selectVideoUrl 只有一份、且用到了 #{index}，一参重载会在运行期抛 BindingException
        String videoUrl = toolWebPostMapper.selectVideoUrl(id, 0);
        if (videoUrl == null || videoUrl.isEmpty())
        {
            out.put("error", "这条没有可播放的视频");
            return out;
        }
        out.put("src", "/api/tool/web/hls/" + id + "/playlist.m3u8");
        out.put("kind", "hls");
        return out;
    }

    /** 播放列表：取源站 m3u8 后把分片/密钥地址全部改写成代理地址 */
    @GetMapping("/hls/{id}/playlist.m3u8")
    public ResponseEntity<byte[]> playlist(@PathVariable("id") Long id,
            @RequestParam(value = "i", required = false, defaultValue = "0") int index,
            @RequestParam(value = "asr", required = false) String asr)
    {
        // 重签已经证明「源站这一帖只有 fresh 段」时，第 fresh 段以后的请求不该再走
        // 「过期 → 502 → 后台重签」：重签结果不会变，前端却要白等 9 次约 55 秒。
        // 给一个可识别的 410，前端据此立刻停重试并说清原因。
        if (index > 0)
        {
            int fresh = freshSegments(id);
            if (fresh >= 0 && index >= fresh)
            {
                log.info("该段源站已下架 id={} index={} 源站现共{}段", id, index, fresh);
                return jsonError(HttpStatus.GONE, "segment_gone", fresh);
            }
        }
        String videoUrl = toolWebPostMapper.selectVideoUrl(id, index);
        // 历史数据里出现过被写坏的地址（例如只剩 "]}")：这种直接重签，别丢给 HTTP 客户端抛异常
        if (videoUrl != null && (videoUrl.length() < 20 || !videoUrl.startsWith("http")))
        {
            log.info("播放地址异常 id={} index={} url={}", id, index, videoUrl);
            String fixed = resign(id, index);
            if (fixed != null)
            {
                videoUrl = fixed;
            }
        }
        if (videoUrl == null || videoUrl.isEmpty() || !videoUrl.startsWith("http"))
        {
            return ResponseEntity.status(HttpStatus.NOT_FOUND).body(new byte[0]);
        }
        try
        {
            HttpResponse<byte[]> resp = http.send(request(videoUrl), HttpResponse.BodyHandlers.ofByteArray());
            if (resp.statusCode() != 200)
            {
                // 签名多半过期了（源站 CDN 对 auth_key 有时间窗）。重签要真浏览器，
                // 由本地 sidecar 代劳，拿到新地址后回写并重试一次。
                log.info("播放列表失效 id={} status={}，后台重签并快速返回", id, resp.statusCode());
                // 重签要开真浏览器，慢且可能排队；播放器等不起。
                // 这里立刻返回 502（前端提示"源站地址过期，正在重新签名"），
                // 同时后台异步重签，用户等几秒再点播放就好了。
                resignAsync(id, index);
                return ResponseEntity.status(HttpStatus.BAD_GATEWAY).body(new byte[0]);
            }
            String text = new String(resp.body(), StandardCharsets.UTF_8);
            if ("1".equals(asr))
            {
                // 抽音频专用清单：分片必须带 .ts 后缀，否则 ffmpeg 按 URL 后缀判断容器会直接拒收
                // （docs/视频字幕-实施交接.md §4.3）。清单正文不进 playlistCache（那是给正常播放的），
                // 但域名必须并进去：源站换 CDN（2026-11-26 由 hls.ohjzmm.cn 换成 ts.zhixunkeji.xyz）后，
                // 只走 asr 这条路的帖子没人更新白名单，part.ts 就会 403（实测 Invalid data found）。
                Set<String> asrHosts = new LinkedHashSet<>();
                String asrPlaylist = rewriteAsr(text, id, asrHosts);
                rememberHosts(id, asrHosts);
                HttpHeaders asrHeaders = new HttpHeaders();
                asrHeaders.setContentType(MediaType.parseMediaType("application/vnd.apple.mpegurl"));
                asrHeaders.set(HttpHeaders.CACHE_CONTROL, "no-store");
                return new ResponseEntity<>(asrPlaylist.getBytes(StandardCharsets.UTF_8),
                        asrHeaders, HttpStatus.OK);
            }
            Set<String> hosts = new LinkedHashSet<>();
            String rewritten = rewrite(text, id, hosts);
            HttpHeaders headers = new HttpHeaders();
            headers.setContentType(MediaType.parseMediaType("application/vnd.apple.mpegurl"));
            headers.set(HttpHeaders.CACHE_CONTROL, "no-store");
            // 一条帖子可能有多段视频，各自的 CDN 域名不同。
            // 这里必须「合并」而不是覆盖：覆盖会让另一段的 key/分片域名从白名单里消失，
            // 表现为 keyLoadError（实测第 2 段播放失败就是这个原因）。
            rememberHosts(id, hosts);
            return new ResponseEntity<>(rewritten.getBytes(StandardCharsets.UTF_8), headers, HttpStatus.OK);
        }
        catch (Exception e)
        {
            // 源站连不上（域名失效/DNS 污染/被墙）时重签也没用：重签要先打开同一个域名。
            // 这里给出可识别的 503，前端据此立刻停止重试（原先要白等 9 次约 55 秒）。
            if (unreachable(e))
            {
                log.warn("源站不可达 id={} err={}", id, e.toString());
                HttpHeaders headers = new HttpHeaders();
                headers.setContentType(MediaType.APPLICATION_JSON);
                headers.set(HttpHeaders.CACHE_CONTROL, "no-store");
                return new ResponseEntity<>("{\"code\":503,\"msg\":\"source_unreachable\"}".getBytes(StandardCharsets.UTF_8),
                        headers, HttpStatus.SERVICE_UNAVAILABLE);
            }
            log.warn("播放列表异常 id={} err={}", id, e.toString());
            return ResponseEntity.status(HttpStatus.BAD_GATEWAY).body(new byte[0]);
        }
    }

    /** 源站这一帖现在一共几段；没学到过或已过期返回 -1 */
    private static int freshSegments(Long id)
    {
        FreshSegments f = FRESH_SEGMENTS.get(id);
        if (f == null)
        {
            return -1;
        }
        if (System.currentTimeMillis() - f.at > FRESH_TTL_MS)
        {
            FRESH_SEGMENTS.remove(id, f);
            return -1;
        }
        return f.count;
    }

    /** 给前端的可识别错误：前端按 code 决定「立刻停重试」还是「继续等重签」 */
    private static ResponseEntity<byte[]> jsonError(HttpStatus status, String msg, int segments)
    {
        HttpHeaders headers = new HttpHeaders();
        headers.setContentType(MediaType.APPLICATION_JSON);
        headers.set(HttpHeaders.CACHE_CONTROL, "no-store");
        String body = "{\"code\":" + status.value() + ",\"msg\":\"" + msg + "\",\"segments\":" + segments + "}";
        return new ResponseEntity<>(body.getBytes(StandardCharsets.UTF_8), headers, status);
    }

    /** 连接级失败（连不上/解析不出/握手失败），与"源站返回 4xx/5xx"区分开 */
    private static boolean unreachable(Throwable e)
    {
        for (Throwable t = e; t != null && t != t.getCause(); t = t.getCause())
        {
            if (t instanceof java.net.ConnectException || t instanceof java.net.UnknownHostException
                    || t instanceof java.net.NoRouteToHostException || t instanceof java.net.SocketTimeoutException
                    || t instanceof java.net.http.HttpConnectTimeoutException)
            {
                return true;
            }
            if (t instanceof javax.net.ssl.SSLException)
            {
                return true;
            }
            String m = String.valueOf(t.getMessage()).toLowerCase();
            if (m.contains("timed out") || m.contains("connect") && m.contains("refused")
                    || m.contains("no route to host") || m.contains("unknown host") || m.contains("nodename nor servname"))
            {
                return true;
            }
        }
        return false;
    }

    /** 分片 / 密钥转发：{@code GET /api/tool/web/hls/{id}/part?u=<源地址>} */
    @GetMapping("/hls/{id}/part")
    public ResponseEntity<byte[]> part(@PathVariable("id") Long id, @RequestParam("u") String u)
    {
        String target = u == null ? "" : u.trim();
        if (!isAllowed(id, target))
        {
            log.warn("拒绝代理未知地址 id={} u={}", id, abbreviate(target));
            return ResponseEntity.status(HttpStatus.FORBIDDEN).body(new byte[0]);
        }
        try
        {
            PartResult part = fetchPart(id, target);
            if (part.status != 200)
            {
                return ResponseEntity.status(HttpStatus.BAD_GATEWAY).body(new byte[0]);
            }
            byte[] body = part.body;
            if (body.length == 0)
            {
                return ResponseEntity.status(HttpStatus.BAD_GATEWAY).body(new byte[0]);
            }
            if (body.length > PART_MAX_BYTES)
            {
                log.warn("分片过大 id={} size={}", id, body.length);
                return ResponseEntity.status(HttpStatus.BAD_GATEWAY).body(new byte[0]);
            }
            HttpHeaders headers = new HttpHeaders();
            headers.setContentType(MediaType.parseMediaType(
                    part.contentType.isEmpty() ? MediaType.APPLICATION_OCTET_STREAM_VALUE : part.contentType));
            // 截断的分片不进退避缓存：等源站把对象补全后，下次还能拿到完整的那一份
            headers.set(HttpHeaders.CACHE_CONTROL,
                    part.truncated || target.contains("crypt.key") ? "no-store" : "public, max-age=1800");
            return new ResponseEntity<>(body, headers, HttpStatus.OK);
        }
        catch (Exception e)
        {
            log.warn("分片转发异常 id={} err={}", id, e.toString());
            return ResponseEntity.status(HttpStatus.BAD_GATEWAY).body(new byte[0]);
        }
    }

    /**
     * 抓一个分片 / 密钥，源站 5xx 时重试一次。
     *
     * <p>必须用 {@code ofInputStream()} 而不是 {@code ofByteArray()}：CDN 上有个别对象
     * 「声明 Content-Length 比实际内容长」，例如 post 18374 第 1 段声明 1,865,904 实发 1,040,384，
     * JDK 的 byteArray 处理器遇到这种提前关闭会整段抛 IOException → 转发 502 → hls.js 认为分片失败、
     * 整帖播不了。流式读能保住已经收到的那些字节，截断的 TS 只是丢了尾部几个包。</p>
     */
    private PartResult fetchPart(Long id, String target) throws Exception
    {
        PartResult last = null;
        for (int attempt = 0; attempt < 2; attempt++)
        {
            HttpResponse<InputStream> resp = http.send(request(target), HttpResponse.BodyHandlers.ofInputStream());
            String contentType = resp.headers().firstValue("content-type").orElse("");
            long declared = resp.headers().firstValueAsLong("content-length").orElse(-1L);
            ByteArrayOutputStream buf = new ByteArrayOutputStream(
                    declared > 0 && declared < PART_MAX_BYTES ? (int) declared : 64 * 1024);
            boolean cut = false;
            try (InputStream in = resp.body())
            {
                byte[] chunk = new byte[64 * 1024];
                int n;
                while ((n = in.read(chunk)) > 0 && buf.size() < PART_MAX_BYTES)
                {
                    buf.write(chunk, 0, n);
                }
            }
            catch (IOException e)
            {
                if (buf.size() == 0)
                {
                    throw e;
                }
                cut = true;
            }
            byte[] body = buf.toByteArray();
            boolean shortOfDeclared = declared > 0 && body.length < declared;
            last = new PartResult(resp.statusCode(), body, contentType, cut || shortOfDeclared, declared);
            if (last.truncated)
            {
                log.warn("分片被截断，按实收下发 id={} 声明={} 实收={} u={}",
                        id, declared, body.length, abbreviate(target));
            }
            if (resp.statusCode() == 200)
            {
                return last;
            }
            log.warn("分片源站返回 {} id={} u={}", resp.statusCode(), id, abbreviate(target));
        }
        return last;
    }

    /** 一次分片抓取的结果 */
    private static final class PartResult
    {
        private final int status;
        private final byte[] body;
        private final String contentType;
        private final boolean truncated;
        private final long declared;

        private PartResult(int status, byte[] body, String contentType, boolean truncated, long declared)
        {
            this.status = status;
            this.body = body;
            this.contentType = contentType;
            this.truncated = truncated;
            this.declared = declared;
        }
    }

    /**
     * 调本机重签 sidecar 拿一份新签名地址（sidecar 用真浏览器打开源站详情页，
     * 普通 HTTP 请求拿不到那段配置 JSON）。sidecar 没起时返回 null，播放降级为 502。
     */
    private String resign(Long id)
    {
        return resign(id, 0);
    }

    /** 后台重签：不阻塞播放请求；同一帖子同一时刻只跑一个 */
    private void resignAsync(Long id, int index)
    {
        if (!resignInFlight.add(id))
        {
            return;
        }
        Thread t = new Thread(() -> {
            try
            {
                String fresh = resign(id, index);
                log.info("后台重签完成 id={} ok={}", id, fresh != null);
            }
            catch (Exception e)
            {
                log.warn("后台重签失败 id={} err={}", id, e.toString());
            }
            finally
            {
                resignInFlight.remove(id);
            }
        }, "resign-" + id);
        t.setDaemon(true);
        t.start();
    }

    /** 重签，并返回第 index 段视频的地址（多视频必须按段取，否则第 2 段会播成第 1 段） */
    private String resign(Long id, int index)
    {
        ensureSidecar();
        String sourceUrl = toolWebPostMapper.selectSourceUrl(id);
        if (sourceUrl == null || sourceUrl.isEmpty())
        {
            return null;
        }
        try
        {
            // 带 id：sidecar 重签成功后要按段跑 ffprobe，把宽高比写回 video_ratios
            String body = "{\"id\":" + id + ",\"url\":\"" + sourceUrl.replace("\\", "\\\\").replace("\"", "\\\"") + "\"}";
            // 重签是真浏览器去开源站页面，忙的时候（sidecar 正在跑自动刷新）可能很久；
            // 但播放器等不起：给 12 秒上限，超时就返回失败让前端提示，而不是让请求挂着
            // 实测 sidecar 单次重签 8.8~12.8 秒（真浏览器开源站页面），旧的 12 秒上限
            // 会掐掉一半以上的重签，导致日志里 ok=false、地址永远不回写、播放一直 502。
            long resignTimeoutSec = Long.getLong("qtools.resign.timeoutSec", 30L);
            HttpRequest req = HttpRequest.newBuilder(URI.create(SIDECAR + "/resign"))
                    .timeout(Duration.ofSeconds(resignTimeoutSec))
                    .header("Content-Type", "application/json")
                    .POST(HttpRequest.BodyPublishers.ofString(body))
                    .build();
            HttpResponse<String> resp = http.send(req, HttpResponse.BodyHandlers.ofString());
            if (resp.statusCode() != 200)
            {
                log.warn("重签 sidecar 返回 {} id={}", resp.statusCode(), id);
                return null;
            }
            String json = resp.body();
            // sidecar 现在回 { url, urls:[…] }：多视频必须按段取，
            // 只取 url[0] 会让"第 2 段过期"的时候错播成第 1 段（实测过）。
            // 用 fastjson2 解析：原来手搓的 indexOf 扫描曾因 +9/+8 偏移把 "]}"
            // 这类碎片写进 video_url（HANDOFF §10.2 的"脏数据"），结构化解析不会再出这种事；
            // 下面还留一条 warn，真出现非 URL 值时带 id 留证据。
            java.util.List<String> list = new java.util.ArrayList<>();
            try
            {
                com.alibaba.fastjson2.JSONObject obj = com.alibaba.fastjson2.JSON.parseObject(json);
                Object rawUrls = obj == null ? null : obj.get("urls");
                if (rawUrls instanceof java.util.List<?> arrList)
                {
                    for (Object o : arrList)
                    {
                        if (o != null)
                        {
                            list.add(String.valueOf(o));
                        }
                    }
                }
                if (list.isEmpty() && obj != null && obj.get("url") != null)
                {
                    list.add(String.valueOf(obj.get("url")));
                }
            }
            catch (Exception e)
            {
                log.warn("重签结果不是合法 JSON id={} body={}", id, head(json));
                return null;
            }
            int beforeFilter = list.size();
            list.removeIf(u -> !(u.startsWith("http://") || u.startsWith("https://")));
            if (list.size() != beforeFilter)
            {
                log.warn("重签结果里有非 URL 值，已丢弃 id={} 丢弃={} 保留={}", id, beforeFilter - list.size(), list.size());
            }
            if (list.isEmpty())
            {
                return null;
            }
            // 顺手记下源站这次真正返回了几段：index >= 这个数就是「源站已下架」，
            // 播放端据此直接 410，不再空转重签。
            FRESH_SEGMENTS.put(id, new FreshSegments(list.size(), System.currentTimeMillis()));
            // 重签有时只解析到部分播放器，数组会变短（实测把 12 段写成 10 段，
            // 后两段就此 404 且再也补不回来）。库里的段数更长时保留原数组，只覆盖回来的前几段。
            // 注意必须写进数组：第 1 段是从 video_urls[0] 读的，只写 video_url 会让新签名永远用不上。
            Integer prevRaw = toolWebPostMapper.countVideoUrls(id);
            int prevCount = prevRaw == null ? 0 : prevRaw;
            if (prevCount > list.size())
            {
                log.warn("重签段数变少，保留原数组只覆盖前{}段 id={} 库里={}", list.size(), id, prevCount);
                toolWebPostMapper.patchVideoUrls(id, list);
            }
            else
            {
                // 整组回写，下次播放就不用再重签
                toolWebPostMapper.updateVideoUrls(id, list.get(0), com.alibaba.fastjson2.JSON.toJSONString(list),
                        list.size());
            }
            if (index <= 0)
            {
                return list.get(0);
            }
            if (index < list.size())
            {
                log.info("重签成功 id={} 共{}段 取第{}段", id, list.size(), index);
                return list.get(index);
            }
            // 这一段源站已经没有了：不能退回第 1 段，否则会拿第 1 段冒充第 N 段
            log.warn("重签结果里没有第{}段 id={} 共{}段 库里{}段", index, id, list.size(), prevCount);
            return null;
        }
        catch (Exception e)
        {
            log.warn("重签 sidecar 调用失败 id={} err={}", id, e.toString());
            return null;
        }
    }

    /** 日志用：截断长文本，避免把整段 JSON 打进日志 */
    private static String head(String s)
    {
        if (s == null)
        {
            return "";
        }
        return s.length() <= 160 ? s : s.substring(0, 160) + "…";
    }

    /**
     * sidecar 没起就自己拉起来（只尝试一次/JVM）。启动脚本是 GBK 的 bat，不适合用文本工具改，
     * 让后端自带这层自举更省事：node 和脚本都在 qtools.home 下，路径可推导。
     */
    private void ensureSidecar()
    {
        // 先探活：sidecar 可能被外部重启/杀掉，用一次性标志会误判"已启动过就不再管"
        if (probeSidecar())
        {
            return;
        }
        long now = System.currentTimeMillis();
        if (now - lastSpawnAttempt < 30000L)
        {
            return;
        }
        lastSpawnAttempt = now;
        try
        {
            String home = System.getProperty("qtools.home", "E:/111/project/QTools");
            File node = new File(home, "tools/node/node.exe");
            File script = new File(home, "QTools/doc/watermark/resign-sidecar.mjs");
            if (!node.isFile() || !script.isFile())
            {
                log.warn("重签 sidecar 无法自举：node={} script={}", node, script);
                return;
            }
            ProcessBuilder pb = new ProcessBuilder(node.getAbsolutePath(), script.getAbsolutePath());
            pb.directory(script.getParentFile());
            pb.redirectErrorStream(true);
            pb.redirectOutput(ProcessBuilder.Redirect.appendTo(new File(home, "data/logs/resign-sidecar.log")));
            // 侧车再派生的 worker（refresh-latest / crawl-feeds / refetch-images）继承这份环境，
            // 免得各脚本里的便携路径把产物写到别的机器/别的盘上
            var env = pb.environment();
            env.put("QTOOLS_HOME", new File(home).getAbsolutePath());
            env.put("QTOOLS_WEBROOT", new File(home, "data/media/web").getAbsolutePath());
            env.put("QTOOLS_MYSQL", new File(home, "tools/mysql/bin/mysql.exe").getAbsolutePath());
            env.put("FFMPEG", new File(home, "data/media/runtime/ffmpeg.exe").getAbsolutePath());
            env.put("FFPROBE", new File(home, "data/media/runtime/ffprobe.exe").getAbsolutePath());
            env.put("QTOOLS_LOG", new File(home, "data/logs/refresh-latest.log").getAbsolutePath());
            env.put("QTOOLS_NOISE", new File(home, "QTools/doc/watermark/noise-lines.json").getAbsolutePath());
            pb.start();
            for (int i = 0; i < 10 && !probeSidecar(); i++)
            {
                Thread.sleep(600);
            }
            log.info("重签 sidecar 启动完成 reachable={}", probeSidecar());
        }
        catch (Exception e)
        {
            log.warn("重签 sidecar 自举失败 {}", e.toString());
        }
    }

    /** 探活：sidecar 只认 POST /resign，GET 会 404，但能连上就说明进程在 */
    private boolean probeSidecar()
    {
        try
        {
            HttpRequest req = HttpRequest.newBuilder(URI.create(SIDECAR + "/ping"))
                    .timeout(Duration.ofSeconds(2)).GET().build();
            http.send(req, HttpResponse.BodyHandlers.discarding());
            return true;
        }
        catch (Exception e)
        {
            return false;
        }
    }

    /** 把播放列表里的绝对地址换成代理地址；同时记下出现过的域名 */
    private String rewrite(String playlist, Long id, Set<String> hosts)
    {
        StringBuilder out = new StringBuilder(playlist.length() + 512);
        for (String line : playlist.split("\r?\n"))
        {
            String trimmed = line.trim();
            if (trimmed.isEmpty())
            {
                continue;
            }
            if (trimmed.startsWith("#"))
            {
                // 只处理 #EXT-X-KEY 里的 URI="…"（AES 密钥也走代理，否则跨域拿不到）
                int at = trimmed.indexOf("URI=\"");
                if (at >= 0)
                {
                    int end = trimmed.indexOf('"', at + 5);
                    if (end > at)
                    {
                        String keyUrl = trimmed.substring(at + 5, end);
                        record(hosts, keyUrl);
                        trimmed = trimmed.substring(0, at + 5) + proxyUrl(id, keyUrl) + trimmed.substring(end);
                    }
                }
                out.append(trimmed).append('\n');
                continue;
            }
            record(hosts, trimmed);
            out.append(proxyUrl(id, trimmed)).append('\n');
        }
        return out.toString();
    }

    private static String proxyUrl(Long id, String absoluteUrl)
    {
        return "/api/tool/web/hls/" + id + "/part?u="
                + URLEncoder.encode(absoluteUrl, StandardCharsets.UTF_8);
    }

    /**
     * 给 ffmpeg 抽音频的清单：分片地址改成 {@code /part.ts?u=…}。
     *
     * <p>ffmpeg 9 按 URL 路径后缀判断容器，{@code /part?u=} 没有后缀会被
     * {@code allowed_segment_extensions} 挡掉；KEY 行不需要后缀，保持原方式代理。</p>
     */
    private static String rewriteAsr(String playlist, Long id, Set<String> hosts)
    {
        StringBuilder out = new StringBuilder(playlist.length() + 512);
        int n = 0;
        for (String line : playlist.split("\r?\n"))
        {
            String trimmed = line.trim();
            if (trimmed.isEmpty())
            {
                continue;
            }
            if (trimmed.startsWith("#"))
            {
                int at = trimmed.indexOf("URI=\"");
                if (at >= 0)
                {
                    int end = trimmed.indexOf('"', at + 5);
                    if (end > at)
                    {
                        String keyUrl = trimmed.substring(at + 5, end);
                        if (keyUrl.startsWith("http"))
                        {
                            record(hosts, keyUrl);
                            trimmed = trimmed.substring(0, at + 5) + proxyUrl(id, keyUrl) + trimmed.substring(end);
                        }
                    }
                }
                out.append(trimmed).append('\n');
                continue;
            }
            out.append("/api/tool/web/hls/").append(id).append("/part.ts?n=").append(n++);
            if (trimmed.startsWith("http"))
            {
                record(hosts, trimmed);
                out.append("&u=").append(URLEncoder.encode(trimmed, StandardCharsets.UTF_8));
            }
            out.append('\n');
        }
        return out.toString();
    }

    /** 只给 ffmpeg 用：与 {@link #part} 同一份转发，仅路径带 .ts 让 HLS 解复用器认出 mpegts */
    @GetMapping("/hls/{id}/part.ts")
    public ResponseEntity<byte[]> partTs(@PathVariable("id") Long id, @RequestParam("u") String u)
    {
        return part(id, u);
    }

    private static void record(Set<String> hosts, String url)
    {
        try
        {
            String host = URI.create(url).getHost();
            if (host != null)
            {
                hosts.add(host.toLowerCase(Locale.ROOT));
            }
        }
        catch (Exception ignored)
        {
            // 坏地址不记录，part 环节会自然拒绝
        }
    }

    /**
     * 记住这一帖播放列表里出现过的域名。
     *
     * <p>{@code compute} 内整体替换成不可变集合：另一个线程在 {@code isAllowed} 里做 {@code contains}
     * 时要么看到旧集合、要么看到新集合，不会踩到 {@code addAll} 的中间态（分片被误判不在白名单 → 403）。</p>
     */
    private void rememberHosts(Long id, Set<String> hosts)
    {
        long now = System.currentTimeMillis();
        playlistCache.compute(id, (k, old) -> old == null ? new PlaylistCache(hosts, now) : old.merge(hosts, now));
        if (playlistCache.size() > PLAYLIST_CACHE_MAX)
        {
            playlistCache.entrySet().removeIf(e -> e.getValue().expired(now));
        }
    }

    /** u 参数校验：只放行 http(s) + 已知域名（含本次播放列表里出现过的域名），并挡掉内网地址 */
    private boolean isAllowed(Long id, String url)
    {
        URI uri;
        try
        {
            uri = URI.create(url);
        }
        catch (Exception e)
        {
            return false;
        }
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase(Locale.ROOT);
        if (!"http".equals(scheme) && !"https".equals(scheme))
        {
            return false;
        }
        String host = uri.getHost();
        if (host == null || host.isEmpty())
        {
            return false;
        }
        String lower = host.toLowerCase(Locale.ROOT);
        if ("localhost".equals(lower) || lower.startsWith("127.") || lower.startsWith("10.")
                || lower.startsWith("192.168.") || lower.startsWith("169.254.") || lower.startsWith("[") )
        {
            return false;
        }
        if (lower.startsWith("172."))
        {
            String[] seg = lower.split("\\.");
            if (seg.length > 1)
            {
                try
                {
                    int second = Integer.parseInt(seg[1]);
                    if (second >= 16 && second <= 31)
                    {
                        return false;
                    }
                }
                catch (NumberFormatException ignored)
                {
                    // 不是数字就不是内网段
                }
            }
        }
        long now = System.currentTimeMillis();
        PlaylistCache cached = playlistCache.get(id);
        if (cached != null)
        {
            if (cached.expired(now))
            {
                playlistCache.remove(id, cached);
            }
            else if (cached.hosts.contains(lower))
            {
                return true;
            }
        }
        for (String suffix : HOST_SUFFIXES)
        {
            if (lower.equals(suffix) || lower.endsWith("." + suffix))
            {
                return true;
            }
        }
        return false;
    }

    private static HttpRequest request(String url)
    {
        return HttpRequest.newBuilder(URI.create(url))
                .timeout(Duration.ofSeconds(30))
                .header("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
                        + "(KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36")
                .header("Referer", "https://www.mrds66.com/")
                .GET()
                .build();
    }

    private static String abbreviate(String text)
    {
        if (text == null)
        {
            return "";
        }
        return text.length() <= 90 ? text : text.substring(0, 90) + "…";
    }

    /** 播放列表里出现过的域名（{@link #PLAYLIST_TTL_MS} 内有效，够一次播放用） */
    private static final class PlaylistCache
    {
        /** 不可变：读线程只做 contains，不会看到半更新的集合 */
        private final Set<String> hosts;

        private final long expireAt;

        private PlaylistCache(Set<String> hosts, long now)
        {
            this.hosts = Set.copyOf(hosts);
            this.expireAt = now + PLAYLIST_TTL_MS;
        }

        private boolean expired(long now)
        {
            return now >= expireAt;
        }

        /** 把另一段视频的域名并进来（同一 id 的所有段共享一份白名单）；返回新对象，由 compute 原子替换 */
        private PlaylistCache merge(Set<String> more, long now)
        {
            Set<String> merged = new LinkedHashSet<>(hosts);
            merged.addAll(more);
            return new PlaylistCache(merged, now);
        }
    }
}
