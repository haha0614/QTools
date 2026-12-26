package com.qtools.tool.web.service;

import java.util.ArrayList;
import java.util.Comparator;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Service;
import com.qtools.tool.mapper.ToolWebPostMapper;
import com.qtools.tool.web.support.WebPostRows;

/**
 * 标签全量统计缓存。
 *
 * <p>旧实现只取最新 5000 条再取前 40，长尾标签既进不了计数也搜不到。
 * 现在按 source + 黑名单集合全量统计（SQL 已排除含被屏蔽标签的帖子），
 * 结果缓存 60 秒；屏蔽集合变了缓存键就变，立即生效。</p>
 */
@Service
public class WebTagStatsService
{
    private static final long TTL_MS = 60_000L;
    private static final int MAX_KEYS = 64;

    @Autowired
    private ToolWebPostMapper toolWebPostMapper;

    private final Map<String, Entry> cache = new ConcurrentHashMap<>();

    public TagStats get(String source, List<String> blockTags)
    {
        String src = source == null || source.trim().isEmpty() ? "mrds" : source.trim();
        List<String> blocked = normalizeBlocked(blockTags);
        String key = src + "|" + String.join("\u0001", blocked);
        long now = System.currentTimeMillis();
        Entry hit = cache.get(key);
        if (hit != null && now - hit.at < TTL_MS)
        {
            return hit.stats;
        }
        synchronized (this)
        {
            hit = cache.get(key);
            if (hit != null && now - hit.at < TTL_MS)
            {
                return hit.stats;
            }
            TagStats stats = compute(src, blocked);
            if (cache.size() >= MAX_KEYS)
            {
                cache.clear();
            }
            cache.put(key, new Entry(now, stats));
            return stats;
        }
    }

    private TagStats compute(String source, List<String> blocked)
    {
        Set<String> blockedSet = new HashSet<>(blocked);
        Map<String, Integer> counter = new HashMap<>();
        List<String> rows = toolWebPostMapper.selectAllTags(source, blocked);
        if (rows != null)
        {
            for (String raw : rows)
            {
                for (String tag : WebPostRows.splitTags(raw))
                {
                    if (!blockedSet.contains(tag))
                    {
                        counter.merge(tag, Integer.valueOf(1), Integer::sum);
                    }
                }
            }
        }
        List<Map.Entry<String, Integer>> sorted = new ArrayList<>(counter.entrySet());
        sorted.sort(Comparator.<Map.Entry<String, Integer>, Integer>comparing(Map.Entry::getValue).reversed()
                .thenComparing(Map.Entry::getKey));
        List<Map<String, Object>> entries = new ArrayList<>(sorted.size());
        for (Map.Entry<String, Integer> e : sorted)
        {
            Map<String, Object> node = new LinkedHashMap<>();
            node.put("name", e.getKey());
            node.put("count", e.getValue());
            entries.add(node);
        }
        return new TagStats(entries);
    }

    private static List<String> normalizeBlocked(List<String> blockTags)
    {
        List<String> out = new ArrayList<>();
        if (blockTags != null)
        {
            for (String tag : blockTags)
            {
                if (tag != null && !tag.trim().isEmpty() && !out.contains(tag.trim()))
                {
                    out.add(tag.trim());
                }
            }
        }
        out.sort(Comparator.naturalOrder());
        return out;
    }

    private static final class Entry
    {
        final long at;
        final TagStats stats;

        Entry(long at, TagStats stats)
        {
            this.at = at;
            this.stats = stats;
        }
    }

    public static final class TagStats
    {
        private final List<Map<String, Object>> entries;

        TagStats(List<Map<String, Object>> entries)
        {
            this.entries = entries;
        }

        public List<Map<String, Object>> getEntries()
        {
            return entries;
        }

        public int size()
        {
            return entries.size();
        }

        public List<Map<String, Object>> top(int limit)
        {
            int n = Math.max(0, Math.min(limit, entries.size()));
            return new ArrayList<>(entries.subList(0, n));
        }

        /** 关键词包含匹配（不区分大小写），返回匹配总数 + 截断后的行 */
        public SearchResult search(String query, int limit)
        {
            String kw = query == null ? "" : query.trim().toLowerCase(Locale.ROOT);
            int safeLimit = Math.max(1, Math.min(limit, 200));
            List<Map<String, Object>> rows = new ArrayList<>();
            int total = 0;
            for (Map<String, Object> node : entries)
            {
                String name = String.valueOf(node.get("name"));
                if (kw.isEmpty() || name.toLowerCase(Locale.ROOT).contains(kw))
                {
                    total++;
                    if (rows.size() < safeLimit)
                    {
                        rows.add(node);
                    }
                }
            }
            return new SearchResult(total, rows);
        }
    }

    public static final class SearchResult
    {
        private final int total;
        private final List<Map<String, Object>> rows;

        SearchResult(int total, List<Map<String, Object>> rows)
        {
            this.total = total;
            this.rows = rows;
        }

        public int getTotal() { return total; }
        public List<Map<String, Object>> getRows() { return rows; }
    }
}
