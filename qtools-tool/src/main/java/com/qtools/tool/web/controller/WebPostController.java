package com.qtools.tool.web.controller;

import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import jakarta.servlet.http.HttpServletRequest;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.RequestHeader;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import com.qtools.common.annotation.Anonymous;
import com.qtools.common.annotation.RequiresTool;
import com.qtools.tool.mapper.ToolWebPostMapper;
import com.qtools.tool.web.service.WebTagStatsService;
import com.qtools.tool.web.support.WebPostFilter;
import com.qtools.tool.web.support.WebPostFilterFactory;
import com.qtools.tool.web.support.WebPostRows;

/**
 * 「内容聚合」工具的后端只读接口（P6.110）
 *
 * <p>用途：把外部站点的条目索引到本站（{@code tool_web_post}），由我们自己的页面承载 ——
 * 去广告、按我们的分类/标签/搜索组织。内容归属仍是源站，本接口只回元数据。</p>
 *
 * <p>筛选契约：列表、facets、定位、日期定位、月历计数、收藏记录全部通过 {@link WebPostFilterFactory}
 * 解析成同一个 WebPostFilter，并复用 ToolWebPostMapper.xml 的 postConditions/blockTagFilter 片段，
 * 保证各接口的筛选口径、黑名单和排序一致。</p>
 *
 * @author qtools
 */
@Anonymous
@RequiresTool("/tool/mrds")
@RestController
@RequestMapping("/tool/web")
public class WebPostController
{
    private static final Logger log = LoggerFactory.getLogger(WebPostController.class);

    /** 单页上限：一次回 200 条已经够瀑布流首屏，再大只是白传 */
    private static final int SIZE_MAX = 200;

    /**
     * facets 整包缓存（2026-12-31）：facets 一次跑 6 条聚合（tags 全表回传 Java 计数 ~190ms、日期分组、两个 count…），
     * 每次刷新页面都会并发打它，冷算 ~400ms；整包结果按 source + 屏蔽标签集合缓存 60 秒
     * （与 WebTagStatsService 的标签统计同寿命）；屏蔽集合变化 key 变即重算。
     * 代价：新帖入库 / 删除最多晚 60 秒才反映到筛选计数（列表本身不缓存）。
     */
    private static final long FACETS_CACHE_TTL_MS = 60_000L;
    /**
     * stale-while-revalidate（2026-12-31 追加）：TTL 过期后**不阻塞**——先回旧值，后台单线程重算，旧值最多再用 10 分钟。
     * 原因：登录用户带 9 个屏蔽标签时 facets 冷算 ~2.7s（6 条聚合各自 find_in_set 全表扫 0.4–0.6s），
     * 缓存一过期就整块「全部 0」卡两秒多（用户截图反馈）；后台重算完下一轮请求自动拿到新值。
     */
    private static final long FACETS_STALE_GRACE_MS = 10 * 60_000L;
    private static final int FACETS_CACHE_MAX = 64;

    private final Map<String, FacetsCacheEntry> facetsCache = new ConcurrentHashMap<>();

    /** facets 后台刷新专用（单线程就够：一个 key 同时只允许一个刷新在跑） */
    private final java.util.concurrent.ExecutorService facetsRefreshPool = java.util.concurrent.Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "facets-refresh");
        t.setDaemon(true);
        return t;
    });

    private static final class FacetsCacheEntry
    {
        volatile long at;
        volatile Map<String, Object> payload;
        final java.util.concurrent.atomic.AtomicBoolean refreshing = new java.util.concurrent.atomic.AtomicBoolean(false);

        FacetsCacheEntry(long at, Map<String, Object> payload)
        {
            this.at = at;
            this.payload = payload;
        }
    }

    private static String facetsCacheKey(String source, List<String> blockedTags)
    {
        String src = source == null ? "" : source;
        if (blockedTags == null || blockedTags.isEmpty())
        {
            return src + "|";
        }
        List<String> sorted = new ArrayList<>(blockedTags);
        Collections.sort(sorted);
        return src + "|" + String.join("\u0001", sorted);
    }

    @Autowired
    private ToolWebPostMapper toolWebPostMapper;

    @Autowired
    private WebPostFilterFactory filterFactory;

    @Autowired
    private WebTagStatsService tagStatsService;

    /** 列表：{@code GET /api/tool/web/posts?source=mrds&page=1&size=24&q=&category=&tags=&…} */
    @GetMapping("/posts")
    public Map<String, Object> posts(HttpServletRequest request,
            @RequestParam(value = "page", required = false, defaultValue = "1") int page,
            @RequestParam(value = "size", required = false, defaultValue = "24") int size,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam)
    {
        int safePage = page < 1 ? 1 : page;
        int safeSize = size < 1 ? 24 : Math.min(size, SIZE_MAX);
        WebPostFilter filter = filterFactory.parse(request, authorization, ownerHeader, ownerParam);
        filter.setOffset((safePage - 1) * safeSize);
        filter.setLimit(safeSize);
        List<Map<String, Object>> rows = toolWebPostMapper.selectPage(filter);
        WebPostRows.normalize(rows);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("rows", rows);
        out.put("total", toolWebPostMapper.countPage(filter));
        out.put("page", safePage);
        out.put("size", safeSize);
        return out;
    }

    /** 资源根目录（-Dqtools.home），与抓取 sidecar 的 WEBROOT 保持一致 */
    private String home()
    {
        return System.getProperty("qtools.home", "E:/Work/QTools");
    }

    /** 详情：{@code GET /api/tool/web/post/{id}}（id = 本站主键，不是源站 id） */
    @GetMapping("/post/{id}")
    public Map<String, Object> post(@PathVariable("id") Long id)
    {
        Map<String, Object> row = toolWebPostMapper.selectOne(id);
        if (row == null)
        {
            return Map.of("id", id, "error", "条目不存在");
        }
        row.put("tags", WebPostRows.splitTags(row.get("tags")));
        row.put("cover", WebPostRows.versionedCover(row.get("cover")));
        // content 存的是 JSON 字符串：直接回给前端让 Vant/Vue 自己解析，避免后端再序列化一次
        List<Map<String, Object>> blocks = parseBlocks(row.get("content"));
        row.put("blocks", blocks);
        row.remove("content");
        enrichLinkBlocks(row, blocks);
        // 多视频：把 video_urls（JSON 数组）展开成列表给前端；老数据只有 video_url 时退回单元素
        List<String> videos = new ArrayList<>();
        Object rawUrls = row.remove("videoUrls");
        if (rawUrls != null)
        {
            try
            {
                videos = new com.fasterxml.jackson.databind.ObjectMapper().readValue(String.valueOf(rawUrls),
                        new com.fasterxml.jackson.core.type.TypeReference<List<String>>()
                        {
                        });
            }
            catch (Exception ignored)
            {
                videos = new ArrayList<>();
            }
        }
        if (videos.isEmpty())
        {
            Object single = row.get("videoUrl");
            if (single != null && !String.valueOf(single).isEmpty())
            {
                videos.add(String.valueOf(single));
            }
        }
        row.put("videos", videos);
        // 播放器尺寸兜底：库里没有 ffprobe 比例时，用图集第一张的比例
        Object sourceId = row.get("sourceId");
        if (sourceId != null && row.get("imageRatio") == null)
        {
            String ratio = com.qtools.tool.web.support.WebImageRatio.of(
                    java.nio.file.Paths.get(home(), "data", "media", "web", String.valueOf(sourceId), "p1.jpg"));
            if (ratio != null)
            {
                row.put("imageRatio", ratio);
            }
        }
        return row;
    }

    /**
     * 筛选面板数据：{@code GET /api/tool/web/facets?source=mrds}
     *
     * <p>分类/标签/日期/方向/总数全部按该归属键的标签黑名单过滤；标签统计扫描全库（60 秒缓存），
     * top40 只用于默认展示，抽屉里按关键词走 /tags 搜索全部标签。</p>
     */
    @GetMapping("/facets")
    public Map<String, Object> facets(HttpServletRequest request,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam)
    {
        WebPostFilter filter = filterFactory.parseBase(request, authorization, ownerHeader, ownerParam);
        String source = filter.getSource();
        List<String> blockedTags = filter.getBlockTags();
        String cacheKey = facetsCacheKey(source, blockedTags);
        long now = System.currentTimeMillis();
        FacetsCacheEntry hit = facetsCache.get(cacheKey);
        if (hit != null)
        {
            long age = now - hit.at;
            if (age < FACETS_CACHE_TTL_MS)
            {
                return hit.payload;
            }
            if (age < FACETS_CACHE_TTL_MS + FACETS_STALE_GRACE_MS)
            {
                // 过期但在宽限期内：先把旧值还给页面（不等），后台重算完下一轮自动生效
                refreshFacetsAsync(cacheKey, hit, source, blockedTags);
                return hit.payload;
            }
        }
        Map<String, Object> out = computeFacets(source, blockedTags);
        if (hit == null)
        {
            if (facetsCache.size() >= FACETS_CACHE_MAX)
            {
                facetsCache.clear();
            }
            facetsCache.put(cacheKey, new FacetsCacheEntry(System.currentTimeMillis(), out));
        }
        else
        {
            hit.payload = out;
            hit.at = System.currentTimeMillis();
        }
        return out;
    }

    /** 真正跑 6 条聚合组装 facets 整包（冷算：匿名 ~0.35s；带 9 个屏蔽标签 ~2.7s） */
    private Map<String, Object> computeFacets(String source, List<String> blockedTags)
    {
        WebTagStatsService.TagStats stats = tagStatsService.get(source, blockedTags);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("categories", toolWebPostMapper.selectCategoryCounts(source, blockedTags));
        out.put("tags", stats.top(40));
        out.put("tagTotal", stats.size());
        // 日期选择器用：可用日期清单（没有内容的日期置灰）+ 已补进度
        out.put("dates", toolWebPostMapper.selectDateCounts(source, blockedTags));
        // 方向筛选的计数（只有已判定的才计入，前端在选项上显示）
        out.put("orientations", toolWebPostMapper.selectOrientationCounts(source, blockedTags));
        out.put("blockedTags", blockedTags);
        out.put("dated", toolWebPostMapper.countDated(source, blockedTags));
        out.put("total", toolWebPostMapper.countAll(source, blockedTags));
        log.debug("内容聚合 facets source={} categories={} tags={} tagTotal={}", source,
                ((List<?>) out.get("categories")).size(), ((List<?>) out.get("tags")).size(), stats.size());
        return out;
    }

    /** 后台刷新 facets（单飞：同一个 entry 同时只跑一个任务） */
    private void refreshFacetsAsync(String cacheKey, FacetsCacheEntry entry, String source, List<String> blockedTags)
    {
        if (!entry.refreshing.compareAndSet(false, true))
        {
            return;
        }
        try
        {
            facetsRefreshPool.submit(() -> {
                try
                {
                    Map<String, Object> fresh = computeFacets(source, blockedTags);
                    entry.payload = fresh;
                    entry.at = System.currentTimeMillis();
                }
                catch (Exception e)
                {
                    log.warn("facets 后台刷新失败 key={} err={}", cacheKey, e.toString());
                }
                finally
                {
                    entry.refreshing.set(false);
                }
            });
        }
        catch (Exception e)
        {
            entry.refreshing.set(false);
            log.warn("facets 后台刷新提交失败 key={} err={}", cacheKey, e.toString());
        }
    }

    /**
     * 全部标签搜索：{@code GET /api/tool/web/tags?source=mrds&q=黑丝&limit=60}
     *
     * <p>在全量标签（已排除被屏蔽标签及含被屏蔽标签的帖子）中做不区分大小写的包含搜索，
     * 解决旧版抽屉只能搜 top40 的问题。</p>
     */
    @GetMapping("/tags")
    public Map<String, Object> tags(HttpServletRequest request,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam,
            @RequestParam(value = "q", required = false) String q,
            @RequestParam(value = "limit", required = false, defaultValue = "60") int limit)
    {
        WebPostFilter filter = filterFactory.parseBase(request, authorization, ownerHeader, ownerParam);
        WebTagStatsService.TagStats stats = tagStatsService.get(filter.getSource(), filter.getBlockTags());
        String kw = q == null ? "" : q.trim();
        WebTagStatsService.SearchResult sr = stats.search(kw, limit);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("q", kw);
        out.put("total", sr.getTotal());
        out.put("tagTotal", stats.size());
        out.put("rows", sr.getRows());
        return out;
    }

    /**
     * 按日期定位：{@code GET /api/tool/web/locate-date?source=mrds&date=2026-11-01&size=24&…全部筛选参数}
     *
     * <p>找到当天、在当前完整筛选下按列表排序最靠前的一条，再用 countBefore 算偏移。
     * 该筛选下当天没有内容时返回 found=false / anchorId=null，前端不跳页。</p>
     */
    @GetMapping("/locate-date")
    public Map<String, Object> locateDate(@RequestParam("date") String date,
            @RequestParam(value = "size", required = false, defaultValue = "24") int size,
            HttpServletRequest request,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam)
    {
        int safeSize = size < 1 ? 24 : Math.min(size, SIZE_MAX);
        String day = date == null ? "" : date.trim();
        WebPostFilter filter = filterFactory.parse(request, authorization, ownerHeader, ownerParam);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("date", day);
        if (!day.matches("\\d{4}-\\d{2}-\\d{2}"))
        {
            out.put("found", false);
            out.put("page", 1);
            out.put("before", 0);
            out.put("anchorId", null);
            out.put("size", safeSize);
            return out;
        }
        filter.setDay(day);
        Long anchorId = toolWebPostMapper.selectIdByDate(filter);
        if (anchorId == null)
        {
            out.put("found", false);
            out.put("page", 1);
            out.put("before", 0);
            out.put("anchorId", null);
            out.put("size", safeSize);
            return out;
        }
        filter.setPostId(anchorId);
        long before = toolWebPostMapper.countBefore(filter);
        out.put("found", true);
        out.put("page", (int) (before / safeSize) + 1);
        out.put("before", before);
        out.put("anchorId", anchorId);
        out.put("size", safeSize);
        return out;
    }

    /**
     * 每天有多少条：{@code GET /api/tool/web/day-counts?from=2026-11-01&to=2026-12-31&…全部筛选参数}
     *
     * <p>自定义月历的"每格显示当天数量"用，返回 {@code [{day:'2026-11-01', c:12}, …]}。
     * 与列表应用完全相同的筛选与黑名单，切换分类/标签/类型/方向后日历数字同步变化。</p>
     */
    @GetMapping("/day-counts")
    public Map<String, Object> dayCounts(@RequestParam("from") String from,
            @RequestParam("to") String to,
            HttpServletRequest request,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam)
    {
        WebPostFilter filter = filterFactory.parse(request, authorization, ownerHeader, ownerParam);
        filter.setFrom(from);
        filter.setTo(to);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("rows", toolWebPostMapper.selectDayCounts(filter));
        return out;
    }

    /**
     * 定位某条在列表里排第几：{@code GET /api/tool/web/locate?postId=123&…全部筛选参数}
     *
     * <p>锚点不在当前筛选结果集内时返回 found=false / offset=0 / page=1，前端回到列表顶部，
     * 不再用一个假页号跳错页。</p>
     */
    @GetMapping("/locate")
    public Map<String, Object> locate(@RequestParam("postId") Long postId,
            @RequestParam(value = "size", required = false, defaultValue = "24") int size,
            HttpServletRequest request,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam)
    {
        int safeSize = size < 1 ? 24 : Math.min(size, SIZE_MAX);
        WebPostFilter filter = filterFactory.parse(request, authorization, ownerHeader, ownerParam);
        filter.setPostId(postId);
        Map<String, Object> out = new LinkedHashMap<>();
        if (toolWebPostMapper.countAnchorMatch(filter) == 0)
        {
            out.put("found", false);
            out.put("offset", 0);
            out.put("page", 1);
            out.put("size", safeSize);
            return out;
        }
        long offset = toolWebPostMapper.countBefore(filter);
        out.put("found", true);
        out.put("offset", offset);
        out.put("page", (int) (offset / safeSize) + 1);
        out.put("size", safeSize);
        return out;
    }

    /**
     * 合集帖正文里的 link 块（源站 /archives/N/ 链接）：按 (source, source_id) 反查本站帖子，
     * 补上 postId / title / cover / videoCount / imageCount —— 前端据此渲染可点击的卡片。
     * 库里还没有的目标帖留 postId=null，前端退回源站外链。
     */
    private void enrichLinkBlocks(Map<String, Object> row, List<Map<String, Object>> blocks)
    {
        if (blocks == null || blocks.isEmpty())
        {
            return;
        }
        List<String> sids = new ArrayList<>();
        for (Map<String, Object> b : blocks)
        {
            if (b == null || !"link".equals(String.valueOf(b.get("type"))))
            {
                continue;
            }
            Object sid = b.get("sourceId");
            String s = sid == null ? "" : String.valueOf(sid).trim();
            if (!s.isEmpty() && !sids.contains(s))
            {
                sids.add(s);
            }
        }
        if (sids.isEmpty())
        {
            return;
        }
        if (sids.size() > 200)
        {
            sids = new ArrayList<>(sids.subList(0, 200));
        }
        String source = row.get("source") == null ? "mrds" : String.valueOf(row.get("source"));
        Map<String, Map<String, Object>> bySid = new LinkedHashMap<>();
        for (Map<String, Object> brief : toolWebPostMapper.selectPostBriefBySourceIds(source, sids))
        {
            Object sid = brief.get("sourceId");
            if (sid != null)
            {
                bySid.put(String.valueOf(sid), brief);
            }
        }
        for (Map<String, Object> b : blocks)
        {
            if (b == null || !"link".equals(String.valueOf(b.get("type"))))
            {
                continue;
            }
            Map<String, Object> brief = bySid.get(String.valueOf(b.get("sourceId")));
            if (brief == null)
            {
                b.put("postId", null);
                continue;
            }
            b.put("postId", brief.get("id"));
            b.put("title", brief.get("title"));
            b.put("cover", WebPostRows.versionedCover(brief.get("cover")));
            b.put("videoCount", brief.get("videoCount"));
            b.put("imageCount", brief.get("imageCount"));
        }
    }

    /** 正文块 JSON 字符串 → List（坏数据返回空列表，绝不让详情 500） */
    private static List<Map<String, Object>> parseBlocks(Object raw)
    {
        if (raw == null)
        {
            return List.of();
        }
        try
        {
            return new com.fasterxml.jackson.databind.ObjectMapper().readValue(String.valueOf(raw),
                    new com.fasterxml.jackson.core.type.TypeReference<List<Map<String, Object>>>()
                    {
                    });
        }
        catch (Exception e)
        {
            return List.of();
        }
    }
}
