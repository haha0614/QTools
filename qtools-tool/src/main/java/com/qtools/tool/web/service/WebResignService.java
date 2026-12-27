package com.qtools.tool.web.service;

import com.alibaba.fastjson2.JSON;
import com.alibaba.fastjson2.JSONObject;
import com.qtools.tool.mapper.ToolWebPostMapper;
import jakarta.annotation.PostConstruct;
import jakarta.annotation.PreDestroy;
import java.io.IOException;
import java.io.ByteArrayInputStream;
import java.net.InetSocketAddress;
import java.net.Proxy;
import java.net.ProxySelector;
import java.net.SocketAddress;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.time.Duration;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Deque;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicLong;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.zip.GZIPInputStream;
import java.util.zip.InflaterInputStream;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.stereotype.Service;

/**
 * 播放地址重签（原 resign-sidecar 的 `/resign` 搬进 Java，播放链路不再依赖 8765）。
 *
 * <p>源站详情页的播放地址藏在 HTML 的 `"video":{"url":"...m3u8?auth_key=..."}` 里。
 * 详情页有 403 JS 挑战（PoW），这里按 collect.mjs 的同一套算法纯 HTTP 解掉并提取，
 * 不启动浏览器；只有纯 HTTP 失败时才可选调用本机 sidecar（若它恰好活着）兜底。</p>
 *
 * <p>缓存有效期跟着 URL 里的 auth_key 走：阿里云 CDN 鉴权 A 的过期时间 =
 * auth_key 时间戳 + TTL（实测 60.6 分钟仍有效、166.7 分钟已 400，默认按 60 分钟留 3 分钟余量）；
 * 拿不到 auth_key 才退回 90 秒短缓存。
 * 重签返回的新地址与库里旧地址相同时不会命中「旧地址已失效」的强制刷新，保证能真正重抓。</p>
 */
@Service
public class WebResignService
{
    private static final Logger log = LoggerFactory.getLogger(WebResignService.class);

    private static final String UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36";

    private static final String ACCEPT = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8";

    private static final Pattern CHALLENGE_C = Pattern.compile("var c=\"([0-9a-f]+)\"");

    private static final Pattern CHALLENGE_JS = Pattern.compile("sha256\\(c\\+\":\"\\+n\\)");

    private static final Pattern M3U8_RE = Pattern
            .compile("\"video\"\\s*:\\s*\\{[^{}]*?\"url\"\\s*:\\s*\"([^\"]+?m3u8[^\"]*)\"");

    private static final Pattern AUTH_KEY_RE = Pattern.compile("[?&]auth_key=(\\d{9,12})-");

    private static final Pattern RATIO_OUT_RE = Pattern.compile("^(\\d+),(\\d+)", Pattern.MULTILINE);

    private static final int MAX_CHALLENGE_TRIES = 8;

    private static final int MAX_URLS = 50;

    private static final int MAX_POW = 50_000_000;

    private static final long SOURCE_BASE_TTL_MS = 10 * 60 * 1000L;

    private static final long FRESH_TTL_MS = 30 * 60 * 1000L;

    private static final int CACHE_MAX_ENTRIES = Integer.getInteger("qtools.resign.cacheMaxEntries", 2000);

    private static final long RESIGN_TIMEOUT_SEC = Long.getLong("qtools.resign.timeoutSec", 30L);

    private static final long HTTP_TIMEOUT_SEC = Long.getLong("qtools.resign.httpTimeoutSec", 10L);

    private static final long AUTH_TTL_SEC = Long.getLong("qtools.resign.authTtlSec", 3600L);

    private static final long CACHE_MARGIN_SEC = Long.getLong("qtools.resign.cacheMarginSec", 180L);

    private static final long CACHE_FALLBACK_MS = Long.getLong("qtools.resign.cacheFallbackSec", 90L) * 1000L;

    /** 空闲预热重签：一轮最多 warm 这么多条（收藏最新 favLimit 条 / 置顶精选全部 / 最近播放 seenLimit 条 / 剩余补最新入库） */
    private static final int WARM_BATCH_MAX = Integer.getInteger("qtools.resign.warm.batchMax", 100);

    private static final int WARM_FAV_LIMIT = Integer.getInteger("qtools.resign.warm.favLimit", 10);

    private static final int WARM_SEEN_LIMIT = Integer.getInteger("qtools.resign.warm.seenLimit", 10);

    /** 单轮时间预算：到点就收手，剩下的留给下一轮 */
    private static final long WARM_BUDGET_MS = Long.getLong("qtools.resign.warm.budgetMs", 8 * 60 * 1000L);

    private static final long WARM_FAIL_BACKOFF_MS = Long.getLong("qtools.resign.warm.failBackoffSec", 30 * 60L) * 1000L;

    private static final long WARM_FAIL_LONG_BACKOFF_MS = Long.getLong("qtools.resign.warm.failLongBackoffSec", 12 * 3600L) * 1000L;

    /** 同一帖预热连续失败到这么多次就停 12 小时，否则只停 30 分钟 */
    private static final int WARM_FAIL_STREAK = Integer.getInteger("qtools.resign.warm.failStreak", 3);

    /** 一轮里连续这么多条失败（多为网络/代理断了）就提前结束本轮 */
    private static final int WARM_ABORT_STREAK = Integer.getInteger("qtools.resign.warm.abortStreak", 5);

    private static final String SIDECAR = System.getProperty("qtools.resign.url", "http://127.0.0.1:8765");

    /** 重签纯 HTTP 的出口代理：系统属性优先（"direct" 强制直连），其次 HTTPS_PROXY/HTTP_PROXY，再其次 Windows 系统代理。
     *  源站在部分网络下直连是黑洞（连接超时），只有经本机代理才能拿到 403 挑战页并解 PoW；本机回环（sidecar 兜底）永远直连。 */
    private static final String PROXY_PROPERTY = System.getProperty("qtools.resign.proxy", "");

    private static final long PROXY_CACHE_TTL_MS = 5 * 60 * 1000L;

    private static final int LOCK_STRIPES = 64;

    private final ToolWebPostMapper postMapper;

    private final JdbcTemplate jdbc;

    private final HttpClient http = HttpClient.newBuilder()
            .connectTimeout(Duration.ofSeconds(6))
            .followRedirects(HttpClient.Redirect.NORMAL)
            .proxy(new ResignProxySelector())
            .build();

    private final Map<String, CachedUrls> cache = new ConcurrentHashMap<>();

    /** 运行状态页遥测：正在处理的重签请求 / 最近 12 条记录 / 累计成功失败（进程内存态，重启清零） */
    private final Map<Long, Map<String, Object>> resignInflight = new ConcurrentHashMap<>();

    private final Deque<Map<String, Object>> resignRecent = new ArrayDeque<>();

    private final Map<Long, Map<String, Object>> postMetaCache = new ConcurrentHashMap<>();

    private final AtomicLong resignSeq = new AtomicLong();

    private final AtomicLong resignOk = new AtomicLong();

    private final AtomicLong resignFailed = new AtomicLong();

    private volatile Map<String, Object> resignLast;

    /** 空闲预热重签的遥测与退避（与用户触发的重签分开记账，不冲掉运行状态页的用户重签记录） */
    private final Deque<Map<String, Object>> warmRecent = new ArrayDeque<>();

    private final Map<Long, Long> warmBackoff = new ConcurrentHashMap<>();

    private final Map<Long, Integer> warmFailStreak = new ConcurrentHashMap<>();

    private final AtomicLong warmFresh = new AtomicLong();

    private final AtomicLong warmCached = new AtomicLong();

    private final AtomicLong warmFailed = new AtomicLong();

    private final AtomicLong warmRounds = new AtomicLong();

    private volatile Map<String, Object> warmLastRun;

    private volatile boolean warmRunning;

    @Value("${qtools.resign.warm.enabled:true}")
    private boolean warmEnabled;

    @Value("${qtools.resign.warm.initialDelayMs:120000}")
    private long warmInitialDelayMs;

    @Value("${qtools.resign.warm.intervalMs:600000}")
    private long warmIntervalMs;

    private ScheduledExecutorService warmScheduler;

    private final Object[] locks = new Object[LOCK_STRIPES];

    private final Map<Long, FreshSegments> freshSegmentsMap = new ConcurrentHashMap<>();

    private final ExecutorService ratioPool = Executors.newFixedThreadPool(2, r -> {
        Thread t = new Thread(r, "web-resign-ratio");
        t.setDaemon(true);
        return t;
    });

    private volatile String cachedBase = "";

    private volatile long cachedBaseAt = 0L;

    public WebResignService(ToolWebPostMapper postMapper, JdbcTemplate jdbc)
    {
        this.postMapper = postMapper;
        this.jdbc = jdbc;
        for (int i = 0; i < LOCK_STRIPES; i++)
        {
            locks[i] = new Object();
        }
    }

    /** 源站这一帖现在一共几段；没学到过或已过期返回 -1 */
    public int freshSegments(Long id)
    {
        FreshSegments f = freshSegmentsMap.get(id);
        if (f == null)
        {
            return -1;
        }
        if (System.currentTimeMillis() - f.at > FRESH_TTL_MS)
        {
            freshSegmentsMap.remove(id, f);
            return -1;
        }
        return f.count;
    }

    /** 重签并返回第 index 段地址（index<=0 返回第 1 段） */
    public String resign(Long id, int index)
    {
        return resign(id, index, null);
    }

    /**
     * 重签并返回第 index 段地址。
     *
     * @param staleUrl
     *            刚被源站 CDN 拒绝的旧地址；若缓存里正好是它，则作废缓存强制重抓
     */
    public String resign(Long id, int index, String staleUrl)
    {
        return resignInternal(id, index, staleUrl, false, null);
    }

    /**
     * 重签主体。warm=true 时是空闲预热调用：不占用户重签队列、不记用户重签记录、不排队宽高比探测；
     * outRec 非空时把本次结果记录（ok/cached/ms/error/count）回填给调用方。
     */
    private String resignInternal(Long id, int index, String staleUrl, boolean warm, Map<String, Object> outRec)
    {
        if (id == null)
        {
            return null;
        }
        long t0 = System.currentTimeMillis();
        long seq = resignSeq.incrementAndGet();
        if (!warm)
        {
            Map<String, Object> inflight = new LinkedHashMap<>();
            inflight.put("seq", Long.valueOf(seq));
            inflight.put("id", id);
            inflight.put("index", Integer.valueOf(index));
            inflight.put("startedAt", Long.valueOf(t0));
            resignInflight.put(Long.valueOf(seq), inflight);
        }
        boolean ok = false;
        boolean cached = false;
        int count = 0;
        String error = null;
        try
        {
            String sourceUrl = postMapper.selectSourceUrl(id);
            if (sourceUrl == null || sourceUrl.isEmpty())
            {
                error = "无源站地址";
                return null;
            }
            Loaded loaded = loadUrls(sourceUrl, staleUrl);
            if (loaded == null || loaded.urls.isEmpty())
            {
                error = "未取到播放地址";
                return null;
            }
            cached = !loaded.fresh;
            List<String> list = loaded.urls;
            count = list.size();
            freshSegmentsMap.put(id, new FreshSegments(list.size(), System.currentTimeMillis()));
            Integer prevRaw = postMapper.countVideoUrls(id);
            int prevCount = prevRaw == null ? 0 : prevRaw;
            if (prevCount > list.size())
            {
                log.warn("重签段数变少，保留原数组只覆盖前{}段 id={} 库里={}", list.size(), id, prevCount);
                postMapper.patchVideoUrls(id, list);
            }
            else
            {
                postMapper.updateVideoUrls(id, list.get(0), JSON.toJSONString(list), list.size());
            }
            if (loaded.fresh && id > 0 && !warm)
            {
                probeAndSaveRatiosAsync(id, list);
            }
            if (index <= 0)
            {
                ok = true;
                return list.get(0);
            }
            if (index < list.size())
            {
                log.info("重签成功 id={} 共{}段 取第{}段", id, list.size(), index);
                ok = true;
                return list.get(index);
            }
            log.warn("重签结果里没有第{}段 id={} 共{}段 库里{}段", index, id, list.size(), prevCount);
            error = "重签结果里没有第" + index + "段（共" + list.size() + "段）";
            return null;
        }
        catch (Exception e)
        {
            error = e.toString();
            log.warn("重签失败 id={} err={}", id, e.toString());
            return null;
        }
        finally
        {
            if (!warm)
            {
                resignInflight.remove(Long.valueOf(seq));
            }
            Map<String, Object> rec = recordResign(id, index, t0, ok, cached, count, error, warm);
            if (outRec != null)
            {
                outRec.putAll(rec);
            }
        }
    }

    /** 记一条重签遥测（成功/失败/缓存命中都在内），最近 12 条给运行状态页用。 */
    private Map<String, Object> recordResign(Long id, int index, long t0, boolean ok, boolean cached, int count,
            String error, boolean warm)
    {
        long now = System.currentTimeMillis();
        Map<String, Object> rec = new LinkedHashMap<>();
        rec.put("at", Long.valueOf(now));
        rec.put("id", id);
        rec.put("index", Integer.valueOf(index));
        rec.put("ok", Boolean.valueOf(ok));
        rec.put("count", Integer.valueOf(count));
        rec.put("ms", Long.valueOf(now - t0));
        rec.put("cached", Boolean.valueOf(cached));
        rec.put("error", error);
        if (warm)
        {
            rec.put("warm", Boolean.TRUE);
            synchronized (warmRecent)
            {
                warmRecent.addFirst(rec);
                while (warmRecent.size() > 12)
                {
                    warmRecent.removeLast();
                }
            }
            if (!ok)
            {
                warmFailed.incrementAndGet();
            }
            else if (cached)
            {
                warmCached.incrementAndGet();
            }
            else
            {
                warmFresh.incrementAndGet();
            }
            return rec;
        }
        synchronized (resignRecent)
        {
            resignRecent.addFirst(rec);
            while (resignRecent.size() > 12)
            {
                resignRecent.removeLast();
            }
        }
        resignLast = rec;
        if (ok)
        {
            resignOk.incrementAndGet();
        }
        else
        {
            resignFailed.incrementAndGet();
        }
        return rec;
    }

    /** 运行状态页「重签队列」用的实时遥测（正在处理的请求、最近 12 条、缓存与累计计数）。 */
    public Map<String, Object> telemetry()
    {
        long now = System.currentTimeMillis();
        List<Map<String, Object>> inflight = new ArrayList<>();
        for (Map<String, Object> item : resignInflight.values())
        {
            Map<String, Object> row = new LinkedHashMap<>(item);
            Object startedAt = row.get("startedAt");
            row.put("waitMs", Long.valueOf(startedAt instanceof Number ? Math.max(0L, now - ((Number) startedAt).longValue()) : 0L));
            enrichMeta(row);
            inflight.add(row);
        }
        inflight.sort((x, y) -> Long.compare(((Number) x.get("startedAt")).longValue(), ((Number) y.get("startedAt")).longValue()));
        List<Map<String, Object>> recent = new ArrayList<>();
        synchronized (resignRecent)
        {
            for (Map<String, Object> rec : resignRecent)
            {
                Map<String, Object> row = new LinkedHashMap<>(rec);
                enrichMeta(row);
                recent.add(row);
            }
        }
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("source", "java");
        out.put("pending", Integer.valueOf(inflight.size()));
        out.put("inflight", inflight);
        out.put("recent", recent);
        Map<String, Object> lastRow = null;
        Map<String, Object> last = resignLast;
        if (last != null)
        {
            lastRow = new LinkedHashMap<>(last);
            enrichMeta(lastRow);
        }
        out.put("last", lastRow);
        out.put("done", Long.valueOf(resignOk.get()));
        out.put("failed", Long.valueOf(resignFailed.get()));
        out.put("cacheSize", Integer.valueOf(cache.size()));
        out.put("cacheMax", Integer.valueOf(CACHE_MAX_ENTRIES));
        out.put("warm", warmTelemetry());
        return out;
    }

    /** 给遥测记录补 title/cover（按 post id 查，查过的缓存住；查不到保持空串） */
    private void enrichMeta(Map<String, Object> row)
    {
        Object idObj = row.get("id");
        if (!(idObj instanceof Number))
        {
            return;
        }
        Long id = Long.valueOf(((Number) idObj).longValue());
        if (postMetaCache.size() > 2000)
        {
            postMetaCache.clear();
        }
        Map<String, Object> meta = postMetaCache.computeIfAbsent(id, this::loadPostMeta);
        row.put("title", meta.get("title"));
        row.put("cover", meta.get("cover"));
    }

    private Map<String, Object> loadPostMeta(Long id)
    {
        String title = "";
        String cover = "";
        try
        {
            Map<String, Object> m = postMapper.selectPostMeta(id);
            if (m != null)
            {
                if (m.get("title") != null)
                {
                    title = String.valueOf(m.get("title"));
                }
                if (m.get("cover") != null)
                {
                    cover = String.valueOf(m.get("cover"));
                }
            }
        }
        catch (Exception e)
        {
            log.debug("读取帖子标题/封面失败 id={} err={}", id, e.toString());
        }
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("title", title);
        out.put("cover", cover);
        return out;
    }

    private Loaded loadUrls(String sourceUrl, String staleUrl)
    {
        CachedUrls hit = cache.get(sourceUrl);
        if (usable(hit, staleUrl))
        {
            return new Loaded(hit.urls, false);
        }
        if (hit != null)
        {
            cache.remove(sourceUrl, hit);
        }
        Object lock = locks[(sourceUrl.hashCode() & 0x7fffffff) % LOCK_STRIPES];
        synchronized (lock)
        {
            hit = cache.get(sourceUrl);
            if (usable(hit, staleUrl))
            {
                return new Loaded(hit.urls, false);
            }
            if (hit != null)
            {
                cache.remove(sourceUrl, hit);
            }
            List<String> urls = fetchFresh(sourceUrl);
            if (urls == null || urls.isEmpty())
            {
                return null;
            }
            List<String> immutable = List.copyOf(urls);
            cache.put(sourceUrl, new CachedUrls(immutable, expireAt(immutable)));
            if (cache.size() > CACHE_MAX_ENTRIES)
            {
                pruneCache();
            }
            return new Loaded(immutable, true);
        }
    }

    private static boolean usable(CachedUrls entry, String staleUrl)
    {
        if (entry == null || entry.expireAt <= System.currentTimeMillis())
        {
            return false;
        }
        return staleUrl == null || !entry.urls.contains(staleUrl);
    }

    private void pruneCache()
    {
        long now = System.currentTimeMillis();
        cache.entrySet().removeIf(e -> e.getValue().expireAt <= now);
        while (cache.size() > CACHE_MAX_ENTRIES)
        {
            String oldestKey = null;
            long oldest = Long.MAX_VALUE;
            for (Map.Entry<String, CachedUrls> e : cache.entrySet())
            {
                if (e.getValue().expireAt < oldest)
                {
                    oldest = e.getValue().expireAt;
                    oldestKey = e.getKey();
                }
            }
            if (oldestKey == null)
            {
                break;
            }
            cache.remove(oldestKey);
        }
    }

    /** 按 URL 里最早的 auth_key 时间戳算缓存到期（减余量）；没有 auth_key 退回短缓存 */
    private static long expireAt(List<String> urls)
    {
        long minTs = Long.MAX_VALUE;
        for (String u : urls)
        {
            Matcher m = AUTH_KEY_RE.matcher(u);
            while (m.find())
            {
                try
                {
                    long ts = Long.parseLong(m.group(1));
                    if (ts > 0 && ts < minTs)
                    {
                        minTs = ts;
                    }
                }
                catch (NumberFormatException ignored)
                {
                    // 不是合法时间戳就忽略
                }
            }
        }
        if (minTs != Long.MAX_VALUE)
        {
            return (minTs + AUTH_TTL_SEC) * 1000L - CACHE_MARGIN_SEC * 1000L;
        }
        return System.currentTimeMillis() + CACHE_FALLBACK_MS;
    }

    private List<String> fetchFresh(String sourceUrl)
    {
        String target = livePageUrl(sourceUrl);
        List<String> urls = fetchUrlsWithLog(target);
        if ((urls == null || urls.isEmpty()) && !target.equals(sourceUrl))
        {
            log.info("重签主域地址无结果，退回原地址重试 {}", shortUrl(sourceUrl));
            urls = fetchUrlsWithLog(sourceUrl);
        }
        if (urls == null || urls.isEmpty())
        {
            List<String> fallback = sidecarFallback(sourceUrl);
            if (fallback != null && !fallback.isEmpty())
            {
                log.info("重签纯 HTTP 无结果，sidecar 兜底成功 {}", shortUrl(sourceUrl));
                urls = fallback;
            }
        }
        if (urls == null || urls.isEmpty())
        {
            log.warn("重签抓取失败（纯 HTTP 与 sidecar 兜底均无结果） {}", shortUrl(sourceUrl));
            return null;
        }
        return urls;
    }

    private List<String> fetchUrlsWithLog(String pageUrl)
    {
        try
        {
            String html = fetchText(pageUrl);
            List<String> raw = pickAllM3u8(html);
            if (raw.isEmpty())
            {
                return null;
            }
            List<String> urls = new ArrayList<>(raw.size());
            int dropped = 0;
            for (String u : raw)
            {
                if (u.startsWith("http://") || u.startsWith("https://"))
                {
                    urls.add(u);
                }
                else
                {
                    dropped++;
                }
            }
            if (dropped > 0)
            {
                log.warn("重签结果里有非 URL 值，已丢弃 丢弃={} 保留={}", dropped, urls.size());
            }
            return urls;
        }
        catch (InterruptedException e)
        {
            Thread.currentThread().interrupt();
            log.warn("重签 HTTP 抓取被中断 {}", shortUrl(pageUrl));
            return null;
        }
        catch (Exception e)
        {
            log.warn("重签 HTTP 抓取失败 url={} err={}", shortUrl(pageUrl), e.toString());
            return null;
        }
    }

    /** 纯 HTTP 抓详情页：自动解源站 403 JS 挑战（PoW），与 collect.mjs fetchText 同一算法 */
    private String fetchText(String url) throws IOException, InterruptedException
    {
        long deadline = System.currentTimeMillis() + RESIGN_TIMEOUT_SEC * 1000L;
        String target = url;
        String cookie = "";
        int lastStatus = 0;
        for (int attempt = 0; attempt < MAX_CHALLENGE_TRIES; attempt++)
        {
            long remain = deadline - System.currentTimeMillis();
            if (remain < 500)
            {
                throw new IOException("重签超时 " + url);
            }
            long reqTimeout = Math.min(remain, HTTP_TIMEOUT_SEC * 1000L);
            HttpRequest.Builder builder = HttpRequest.newBuilder(URI.create(target))
                    .timeout(Duration.ofMillis(reqTimeout))
                    .header("User-Agent", UA)
                    .header("Accept", ACCEPT)
                    .header("Accept-Language", "zh-CN,zh;q=0.9")
                    .header("Accept-Encoding", "gzip, deflate")
                    .GET();
            if (!cookie.isEmpty())
            {
                builder.header("Cookie", cookie);
            }
            HttpResponse<byte[]> resp = http.send(builder.build(), HttpResponse.BodyHandlers.ofByteArray());
            int status = resp.statusCode();
            byte[] decoded = decodeBody(resp);
            if (status >= 200 && status < 300)
            {
                return new String(decoded, StandardCharsets.UTF_8);
            }
            lastStatus = status;
            if (status == 403)
            {
                String body = new String(decoded, StandardCharsets.UTF_8);
                Matcher cm = CHALLENGE_C.matcher(body);
                String c = cm.find() ? cm.group(1) : null;
                if (c != null && CHALLENGE_JS.matcher(body).find())
                {
                    long started = System.currentTimeMillis();
                    int n = solvePow(c);
                    if (n < 0)
                    {
                        throw new IOException("挑战求解失败 " + url);
                    }
                    cookie = "mdv=" + n;
                    target = resp.uri().toString();
                    log.info("重签 PoW 挑战已解 c={} n={} 耗时{}ms", c, n, System.currentTimeMillis() - started);
                    continue;
                }
            }
            throw new IOException("HTTP " + status + " " + url);
        }
        throw new IOException("HTTP " + lastStatus + " " + url + "（挑战重试次数用尽）");
    }

    /** Java HttpClient 不会自己协商/解压，这里显式请求 gzip/deflate 并解码（HTML 176KB→40KB、m3u8 77KB→10KB） */
    private static byte[] decodeBody(HttpResponse<byte[]> resp) throws IOException
    {
        byte[] raw = resp.body();
        String enc = resp.headers().firstValue("Content-Encoding").orElse("").toLowerCase();
        if (raw == null || raw.length == 0 || enc.isEmpty() || "identity".equals(enc))
        {
            return raw == null ? new byte[0] : raw;
        }
        try
        {
            if (enc.contains("gzip"))
            {
                try (GZIPInputStream gz = new GZIPInputStream(new ByteArrayInputStream(raw)))
                {
                    return gz.readAllBytes();
                }
            }
            if (enc.contains("deflate"))
            {
                try (InflaterInputStream in = new InflaterInputStream(new ByteArrayInputStream(raw)))
                {
                    return in.readAllBytes();
                }
            }
        }
        catch (IOException e)
        {
            throw new IOException("解压响应失败 encoding=" + enc + " err=" + e.getMessage(), e);
        }
        return raw;
    }

    /** 找 sha256(c + ":" + n) 十六进制前 3 位为 000 的最小 n（平均几千次，上限 5000 万） */
    private static int solvePow(String c)
    {
        try
        {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            byte[] prefix = (c + ":").getBytes(StandardCharsets.US_ASCII);
            for (int n = 0; n < MAX_POW; n++)
            {
                md.update(prefix);
                md.update(Integer.toString(n).getBytes(StandardCharsets.US_ASCII));
                byte[] h = md.digest();
                if (h[0] == 0 && (h[1] & 0xF0) == 0)
                {
                    return n;
                }
            }
        }
        catch (NoSuchAlgorithmException e)
        {
            return -1;
        }
        return -1;
    }

    /** 从详情页 HTML 里提取所有 "video":{"url":"...m3u8..."} 地址（去重、最多 50 条） */
    static List<String> pickAllM3u8(String html)
    {
        List<String> out = new ArrayList<>();
        if (html == null || html.isEmpty())
        {
            return out;
        }
        LinkedHashSet<String> seen = new LinkedHashSet<>();
        Matcher m = M3U8_RE.matcher(html);
        while (m.find() && out.size() < MAX_URLS)
        {
            String url = m.group(1).replace("\\/", "/");
            if (seen.add(url))
            {
                out.add(url);
            }
        }
        return out;
    }

    /** 可选兜底：纯 HTTP 拿不到时，如果 8765 上恰好有 sidecar 就用它（不负责启动它） */
    private List<String> sidecarFallback(String sourceUrl)
    {
        try
        {
            String body = "{\"url\":\"" + sourceUrl.replace("\\", "\\\\").replace("\"", "\\\"") + "\"}";
            HttpRequest req = HttpRequest.newBuilder(URI.create(SIDECAR + "/resign"))
                    .timeout(Duration.ofSeconds(RESIGN_TIMEOUT_SEC))
                    .header("Content-Type", "application/json")
                    .POST(HttpRequest.BodyPublishers.ofString(body))
                    .build();
            HttpResponse<String> resp = http.send(req, HttpResponse.BodyHandlers.ofString());
            if (resp.statusCode() != 200)
            {
                return null;
            }
            JSONObject obj = JSON.parseObject(resp.body());
            if (obj == null)
            {
                return null;
            }
            List<String> list = new ArrayList<>();
            Object rawUrls = obj.get("urls");
            if (rawUrls instanceof List<?> arr)
            {
                for (Object o : arr)
                {
                    if (o != null)
                    {
                        list.add(String.valueOf(o));
                    }
                }
            }
            if (list.isEmpty() && obj.get("url") != null)
            {
                list.add(String.valueOf(obj.get("url")));
            }
            list.removeIf(u -> !(u.startsWith("http://") || u.startsWith("https://")));
            return list;
        }
        catch (InterruptedException e)
        {
            Thread.currentThread().interrupt();
            return null;
        }
        catch (Exception e)
        {
            log.debug("重签 sidecar 兜底不可用 err={}", e.toString());
            return null;
        }
    }

    /** 库里出现次数最多的源站主机（变化时重签换到新主域） */
    private String sourceBase()
    {
        long now = System.currentTimeMillis();
        String base = cachedBase;
        if (!base.isEmpty() && now - cachedBaseAt < SOURCE_BASE_TTL_MS)
        {
            return base;
        }
        try
        {
            String host = jdbc.queryForObject(
                    "select substring_index(substring_index(url,'//',-1),'/',1) from tool_web_post "
                            + "group by 1 order by count(*) desc limit 1",
                    String.class);
            if (host != null && !host.trim().isEmpty())
            {
                base = "https://" + host.trim();
                cachedBase = base;
                cachedBaseAt = now;
                return base;
            }
        }
        catch (Exception e)
        {
            log.warn("重签查源站主域失败 err={}", e.toString());
        }
        return base;
    }

    private String livePageUrl(String url)
    {
        if (url == null || url.isEmpty())
        {
            return url;
        }
        String base = sourceBase();
        if (base == null || base.isEmpty())
        {
            return url;
        }
        try
        {
            URI u = URI.create(url);
            URI live = URI.create(base);
            String host = u.getHost();
            String liveHost = live.getHost();
            if (host == null || liveHost == null || host.equalsIgnoreCase(liveHost))
            {
                return url;
            }
            log.info("源站主机已换 {} -> {} {}", host, liveHost, u.getRawPath());
            String path = u.getRawPath() == null || u.getRawPath().isEmpty() ? "/" : u.getRawPath();
            String query = u.getRawQuery() == null ? "" : "?" + u.getRawQuery();
            return live.getScheme() + "://" + liveHost + path + query;
        }
        catch (Exception e)
        {
            return url;
        }
    }

    private static String shortUrl(String s)
    {
        if (s == null)
        {
            return "";
        }
        return s.length() <= 80 ? s : s.substring(0, 80) + "…";
    }

    // ------------------------------------------------------------------ 宽高比探测

    private void probeAndSaveRatiosAsync(Long id, List<String> urls)
    {
        try
        {
            ratioPool.submit(() -> probeAndSaveRatios(id, urls));
        }
        catch (Exception e)
        {
            log.warn("ratios 提交失败 id={} err={}", id, e.toString());
        }
    }

    private void probeAndSaveRatios(Long id, List<String> urls)
    {
        try
        {
            String ffprobe = resolveFfprobe();
            if (ffprobe.isEmpty())
            {
                return;
            }
            List<String> ratios = new ArrayList<>();
            for (String u : urls.subList(0, Math.min(20, urls.size())))
            {
                ratios.add(probeRatio(ffprobe, u));
            }
            if (ratios.stream().noneMatch(r -> !r.isEmpty()))
            {
                return;
            }
            jdbc.update("update tool_web_post set video_ratios = ? where id = ?", JSON.toJSONString(ratios), id);
            for (String ratio : ratios)
            {
                if (ratio.matches("^\\d+/\\d+$"))
                {
                    String[] parts = ratio.split("/");
                    int w = Integer.parseInt(parts[0]);
                    int h = Integer.parseInt(parts[1]);
                    jdbc.update("update tool_web_post set orientation = ? where id = ? and orientation is null",
                            w >= h ? "l" : "p", id);
                    break;
                }
            }
            log.info("ratios {} {}", id, String.join(" ", ratios));
        }
        catch (Exception e)
        {
            log.warn("ratios fail id={} err={}", id, e.toString());
        }
    }

    private static String resolveFfprobe()
    {
        String explicit = System.getProperty("qtools.ffprobe", "");
        if (!explicit.isEmpty() && Files.isRegularFile(Path.of(explicit)))
        {
            return explicit;
        }
        String env = System.getenv("FFPROBE");
        if (env != null && !env.isEmpty() && Files.isRegularFile(Path.of(env)))
        {
            return env;
        }
        String home = System.getProperty("qtools.home", "");
        if (!home.isEmpty())
        {
            Path p = Path.of(home, "data", "media", "runtime", "ffprobe.exe");
            if (Files.isRegularFile(p))
            {
                return p.toString();
            }
        }
        return "";
    }

    private static volatile InetSocketAddress cachedProxy;

    private static volatile boolean cachedProxyResolved;

    private static volatile long cachedProxyAt;

    private static InetSocketAddress currentProxy()
    {
        long now = System.currentTimeMillis();
        if (cachedProxyResolved && now - cachedProxyAt < PROXY_CACHE_TTL_MS)
        {
            return cachedProxy;
        }
        synchronized (WebResignService.class)
        {
            if (cachedProxyResolved && System.currentTimeMillis() - cachedProxyAt < PROXY_CACHE_TTL_MS)
            {
                return cachedProxy;
            }
            InetSocketAddress addr = null;
            try
            {
                String spec = PROXY_PROPERTY.trim();
                if (spec.isEmpty())
                {
                    spec = firstNonEmpty(System.getenv("HTTPS_PROXY"), System.getenv("https_proxy"),
                            System.getenv("HTTP_PROXY"), System.getenv("http_proxy"));
                }
                if (spec.isEmpty())
                {
                    spec = windowsSystemProxy();
                }
                addr = parseProxyAddress(spec);
            }
            catch (Exception e)
            {
                log.debug("解析重签出口代理失败 err={}", e.toString());
            }
            cachedProxy = addr;
            cachedProxyResolved = true;
            cachedProxyAt = System.currentTimeMillis();
            return addr;
        }
    }

    private static String firstNonEmpty(String... values)
    {
        for (String v : values)
        {
            if (v != null && !v.trim().isEmpty())
            {
                return v.trim();
            }
        }
        return "";
    }

    /** 读 Windows「Internet 选项」里的系统代理（HKCU Internet Settings）；没启用或非 Windows 返回空。 */
    private static String windowsSystemProxy()
    {
        if (!System.getProperty("os.name", "").toLowerCase(Locale.ROOT).contains("win"))
        {
            return "";
        }
        Process p = null;
        try
        {
            p = new ProcessBuilder("reg", "query", "HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings")
                    .redirectErrorStream(true).start();
            String out = new String(p.getInputStream().readAllBytes(), StandardCharsets.ISO_8859_1);
            if (!p.waitFor(3, TimeUnit.SECONDS))
            {
                p.destroyForcibly();
                return "";
            }
            Matcher en = Pattern.compile("ProxyEnable\\s+REG_DWORD\\s+(0x[0-9a-fA-F]+)").matcher(out);
            if (!en.find() || Integer.parseInt(en.group(1).substring(2), 16) == 0)
            {
                return "";
            }
            Matcher sv = Pattern.compile("ProxyServer\\s+REG_SZ\\s+(\\S+)").matcher(out);
            if (!sv.find())
            {
                return "";
            }
            // 形如 "host:port" 或 "http=host:port;https=host:port;socks=host:port"
            String chosen = "";
            for (String part : sv.group(1).split(";"))
            {
                int eq = part.indexOf('=');
                if (eq < 0)
                {
                    if (chosen.isEmpty())
                    {
                        chosen = part;
                    }
                    continue;
                }
                String key = part.substring(0, eq).trim().toLowerCase(Locale.ROOT);
                if ("https".equals(key))
                {
                    chosen = part.substring(eq + 1);
                    break;
                }
                if ("http".equals(key) && chosen.isEmpty())
                {
                    chosen = part.substring(eq + 1);
                }
            }
            return chosen.trim();
        }
        catch (Exception e)
        {
            return "";
        }
        finally
        {
            if (p != null)
            {
                p.destroy();
            }
        }
    }

    private static InetSocketAddress parseProxyAddress(String spec)
    {
        if (spec == null)
        {
            return null;
        }
        String s = spec.trim();
        if (s.isEmpty() || "direct".equalsIgnoreCase(s) || "none".equalsIgnoreCase(s) || "off".equalsIgnoreCase(s))
        {
            return null;
        }
        int sep = s.indexOf("://");
        if (sep >= 0)
        {
            String scheme = s.substring(0, sep).toLowerCase(Locale.ROOT);
            if (!"http".equals(scheme) && !"https".equals(scheme))
            {
                return null;
            }
            s = s.substring(sep + 3);
        }
        int slash = s.indexOf('/');
        if (slash >= 0)
        {
            s = s.substring(0, slash);
        }
        int at = s.lastIndexOf('@');
        if (at >= 0)
        {
            s = s.substring(at + 1);
        }
        int colon = s.lastIndexOf(':');
        if (colon <= 0 || colon == s.length() - 1)
        {
            return null;
        }
        String host = s.substring(0, colon).replace("[", "").replace("]", "");
        try
        {
            int port = Integer.parseInt(s.substring(colon + 1));
            if (host.isEmpty() || port <= 0 || port > 65535)
            {
                return null;
            }
            return InetSocketAddress.createUnresolved(host, port);
        }
        catch (NumberFormatException e)
        {
            return null;
        }
    }

    /** 重签专用：外网走 currentProxy()，本机回环（sidecar 兜底）永远直连。 */
    private static final class ResignProxySelector extends ProxySelector
    {
        @Override
        public List<Proxy> select(URI uri)
        {
            String host = uri == null ? null : uri.getHost();
            if (host == null || "localhost".equalsIgnoreCase(host) || "127.0.0.1".equals(host)
                    || "::1".equals(host) || "[::1]".equals(host))
            {
                return List.of(Proxy.NO_PROXY);
            }
            InetSocketAddress addr = currentProxy();
            if (addr == null)
            {
                return List.of(Proxy.NO_PROXY);
            }
            return List.of(new Proxy(Proxy.Type.HTTP, addr));
        }

        @Override
        public void connectFailed(URI uri, SocketAddress sa, IOException ioe)
        {
            log.warn("重签代理连接失败 host={} via={} err={}", uri == null ? "" : uri.getHost(), sa,
                    ioe == null ? "" : ioe.toString());
        }
    }

    private static String probeRatio(String ffprobe, String url)
    {
        Process p = null;
        try
        {
            ProcessBuilder pb = new ProcessBuilder(ffprobe, "-v", "error", "-select_streams", "v:0",
                    "-show_entries", "stream=width,height", "-of", "csv=p=0", url);
            pb.redirectError(ProcessBuilder.Redirect.DISCARD);
            p = pb.start();
            if (!p.waitFor(25, TimeUnit.SECONDS))
            {
                p.destroyForcibly();
                return "";
            }
            if (p.exitValue() != 0)
            {
                return "";
            }
            String out = new String(p.getInputStream().readAllBytes(), StandardCharsets.UTF_8).trim();
            Matcher m = RATIO_OUT_RE.matcher(out);
            if (!m.find())
            {
                return "";
            }
            int w = Integer.parseInt(m.group(1));
            int h = Integer.parseInt(m.group(2));
            return w > 0 && h > 0 ? w + "/" + h : "";
        }
        catch (InterruptedException e)
        {
            Thread.currentThread().interrupt();
            if (p != null)
            {
                p.destroyForcibly();
            }
            return "";
        }
        catch (Exception e)
        {
            if (p != null)
            {
                p.destroyForcibly();
            }
            return "";
        }
    }

    private static final class CachedUrls
    {
        final List<String> urls;
        final long expireAt;

        CachedUrls(List<String> urls, long expireAt)
        {
            this.urls = urls;
            this.expireAt = expireAt;
        }
    }

    private static final class Loaded
    {
        final List<String> urls;
        final boolean fresh;

        Loaded(List<String> urls, boolean fresh)
        {
            this.urls = urls;
            this.fresh = fresh;
        }
    }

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
    // ------------------------------------------------------------------ 空闲预热重签

    @PostConstruct
    public void startWarmLoop()
    {
        if (!warmEnabled || warmIntervalMs <= 0)
        {
            log.info("warm resign 空闲预热未开启");
            return;
        }
        long delay = Math.max(5000L, warmInitialDelayMs);
        warmScheduler = Executors.newSingleThreadScheduledExecutor(r -> {
            Thread t = new Thread(r, "web-resign-warm");
            t.setDaemon(true);
            return t;
        });
        warmScheduler.scheduleWithFixedDelay(() -> {
            try
            {
                warmOnce();
            }
            catch (Throwable e)
            {
                log.warn("warm resign 调度异常 err={}", e.toString());
            }
        }, delay, warmIntervalMs, TimeUnit.MILLISECONDS);
        log.info("warm resign 空闲预热已开启 initialDelay={}ms interval={}ms 每轮上限={} 收藏最新={} 最近播放={}",
                Long.valueOf(delay), Long.valueOf(warmIntervalMs), Integer.valueOf(WARM_BATCH_MAX),
                Integer.valueOf(WARM_FAV_LIMIT), Integer.valueOf(WARM_SEEN_LIMIT));
    }

    @PreDestroy
    public void stopWarmLoop()
    {
        if (warmScheduler != null)
        {
            warmScheduler.shutdownNow();
        }
    }

    /**
     * 空闲预热一轮：收藏按时间倒序最新 WARM_FAV_LIMIT 条 → 置顶/精选全部 → 最近播放最新 WARM_SEEN_LIMIT 条 →
     * 剩余名额按最新入库补齐；同一帖只算一次，总量 ≤ WARM_BATCH_MAX。缓存仍有效的直接命中，失败的按帖退避。
     * 预热不占用户重签队列、不写用户重签记录（遥测单独记在 warm 下），也不排队宽高比探测。
     */
    public synchronized Map<String, Object> warmOnce()
    {
        if (warmRunning)
        {
            return warmLastRun;
        }
        warmRunning = true;
        long t0 = System.currentTimeMillis();
        LinkedHashSet<Long> ids = new LinkedHashSet<>();
        int executed = 0;
        int fresh = 0;
        int cached = 0;
        int failed = 0;
        String aborted = null;
        String error = null;
        try
        {
            addWarmCandidates(ids, postMapper.selectWarmFavIds(WARM_FAV_LIMIT), t0);
            addWarmCandidates(ids, postMapper.selectWarmFeaturedIds(WARM_BATCH_MAX), t0);
            addWarmCandidates(ids, postMapper.selectWarmSeenIds(WARM_SEEN_LIMIT), t0);
            if (ids.size() < WARM_BATCH_MAX)
            {
                addWarmCandidates(ids, postMapper.selectWarmLatestIds(WARM_BATCH_MAX + ids.size() + 50), t0);
            }
            int consecutiveFail = 0;
            for (Long id : ids)
            {
                if (System.currentTimeMillis() - t0 > WARM_BUDGET_MS)
                {
                    aborted = "超出本轮时间预算";
                    break;
                }
                Map<String, Object> rec = new LinkedHashMap<>();
                String url = resignInternal(id, 0, null, true, rec);
                executed++;
                if (url != null && !url.isEmpty())
                {
                    consecutiveFail = 0;
                    warmBackoff.remove(id);
                    warmFailStreak.remove(id);
                    if (Boolean.TRUE.equals(rec.get("cached")))
                    {
                        cached++;
                    }
                    else
                    {
                        fresh++;
                    }
                }
                else
                {
                    failed++;
                    consecutiveFail++;
                    int streak = warmFailStreak.merge(id, Integer.valueOf(1),
                            (a, b) -> Integer.valueOf(a.intValue() + b.intValue())).intValue();
                    long until;
                    if (streak >= WARM_FAIL_STREAK)
                    {
                        warmFailStreak.remove(id);
                        until = System.currentTimeMillis() + WARM_FAIL_LONG_BACKOFF_MS;
                    }
                    else
                    {
                        until = System.currentTimeMillis() + WARM_FAIL_BACKOFF_MS;
                    }
                    warmBackoff.put(id, Long.valueOf(until));
                    if (consecutiveFail >= WARM_ABORT_STREAK)
                    {
                        aborted = "连续失败 " + consecutiveFail + " 条，提前结束本轮";
                        break;
                    }
                }
            }
        }
        catch (Exception e)
        {
            error = e.toString();
            log.warn("warm resign 预热异常 err={}", e.toString());
        }
        finally
        {
            long ended = System.currentTimeMillis();
            Map<String, Object> run = new LinkedHashMap<>();
            run.put("startedAt", Long.valueOf(t0));
            run.put("endedAt", Long.valueOf(ended));
            run.put("ms", Long.valueOf(ended - t0));
            run.put("selected", Integer.valueOf(ids.size()));
            run.put("executed", Integer.valueOf(executed));
            run.put("fresh", Integer.valueOf(fresh));
            run.put("cached", Integer.valueOf(cached));
            run.put("failed", Integer.valueOf(failed));
            run.put("aborted", aborted);
            run.put("error", error);
            warmLastRun = run;
            warmRounds.incrementAndGet();
            warmRunning = false;
            log.info("warm resign 本轮候选={} 执行={} 新签={} 缓存命中={} 失败={} 耗时={}ms{}", Integer.valueOf(ids.size()),
                    Integer.valueOf(executed), Integer.valueOf(fresh), Integer.valueOf(cached), Integer.valueOf(failed),
                    Long.valueOf(ended - t0), aborted == null ? "" : " (" + aborted + ")");
        }
        return warmLastRun;
    }

    private void addWarmCandidates(LinkedHashSet<Long> ids, List<Long> candidates, long now)
    {
        if (candidates == null)
        {
            return;
        }
        for (Long id : candidates)
        {
            if (id == null || ids.size() >= WARM_BATCH_MAX || ids.contains(id) || inWarmBackoff(id, now))
            {
                continue;
            }
            ids.add(id);
        }
    }

    private boolean inWarmBackoff(Long id, long now)
    {
        Long until = warmBackoff.get(id);
        if (until == null)
        {
            return false;
        }
        if (until.longValue() <= now)
        {
            warmBackoff.remove(id, until);
            return false;
        }
        return true;
    }

    private Map<String, Object> warmTelemetry()
    {
        List<Map<String, Object>> recent = new ArrayList<>();
        synchronized (warmRecent)
        {
            for (Map<String, Object> rec : warmRecent)
            {
                Map<String, Object> row = new LinkedHashMap<>(rec);
                enrichMeta(row);
                recent.add(row);
            }
        }
        Map<String, Object> run = warmLastRun;
        Map<String, Object> warm = new LinkedHashMap<>();
        warm.put("running", Boolean.valueOf(warmRunning));
        warm.put("enabled", Boolean.valueOf(warmEnabled && warmIntervalMs > 0));
        warm.put("intervalMs", Long.valueOf(warmIntervalMs));
        warm.put("budgetMs", Long.valueOf(WARM_BUDGET_MS));
        warm.put("batchMax", Integer.valueOf(WARM_BATCH_MAX));
        warm.put("favLimit", Integer.valueOf(WARM_FAV_LIMIT));
        warm.put("seenLimit", Integer.valueOf(WARM_SEEN_LIMIT));
        warm.put("fresh", Long.valueOf(warmFresh.get()));
        warm.put("cached", Long.valueOf(warmCached.get()));
        warm.put("failed", Long.valueOf(warmFailed.get()));
        warm.put("rounds", Long.valueOf(warmRounds.get()));
        warm.put("backoff", Integer.valueOf(warmBackoff.size()));
        warm.put("lastRun", run == null ? null : new LinkedHashMap<>(run));
        warm.put("recent", recent);
        return warm;
    }

}
