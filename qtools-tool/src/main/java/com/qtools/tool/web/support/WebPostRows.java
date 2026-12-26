package com.qtools.tool.web.support;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;

/** 内容聚合列表行统一加工：tags 逗号串拆成数组、封面带文件版本号。 */
public final class WebPostRows
{
    private WebPostRows()
    {
    }

    public static void normalize(List<Map<String, Object>> rows)
    {
        if (rows == null)
        {
            return;
        }
        for (Map<String, Object> row : rows)
        {
            row.put("tags", splitTags(row.get("tags")));
            row.put("cover", versionedCover(row.get("cover")));
        }
    }

    /** 逗号串 → 列表（去空白、去重、保序） */
    public static List<String> splitTags(Object raw)
    {
        List<String> out = new ArrayList<>();
        if (raw == null)
        {
            return out;
        }
        for (String piece : String.valueOf(raw).split(","))
        {
            String tag = piece.trim();
            if (!tag.isEmpty() && !out.contains(tag))
            {
                out.add(tag);
            }
        }
        return out;
    }

    /** 封面 URL 带文件版本（?v=<mtime 秒>），让重抓/修复后的封面立刻可见 */
    public static String versionedCover(Object cover)
    {
        if (cover == null)
        {
            return null;
        }
        String url = String.valueOf(cover);
        if (!url.startsWith("/web/") || url.indexOf('?') >= 0 || url.contains(".."))
        {
            return url;
        }
        String home = System.getProperty("qtools.home", "E:/Work/QTools");
        java.io.File file = java.nio.file.Paths
                .get(home, "data", "media", "web", url.substring("/web/".length())).toFile();
        long mtime = file.isFile() ? file.lastModified() : 0L;
        return mtime > 0L ? url + "?v=" + (mtime / 1000L) : url;
    }
}
