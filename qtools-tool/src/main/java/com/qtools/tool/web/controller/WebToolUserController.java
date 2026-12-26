package com.qtools.tool.web.controller;

import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestHeader;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import com.qtools.common.annotation.Anonymous;
import com.qtools.tool.mapper.ToolFavoriteMapper;
import com.qtools.tool.mapper.ToolVisitMapper;
import com.qtools.tool.web.support.WebOwnerResolver;

/**
 * 工具站用户数据：工具收藏与工具使用记录（与每日大赛收藏/浏览记录同样走归属键）。
 *
 * <p>归属键：有效 Bearer → u:<id>；没带 Authorization → X-Ms-Owner 设备键；
 * 带了 Authorization 但无效 → {@link com.qtools.tool.web.support.WebAuthException}（401）。
 * 放在 com.qtools.tool.web.controller 下，由 WebAuthExceptionHandler 统一返回 401 JSON。</p>
 *
 * @author qtools
 */
@Anonymous
@RestController
@RequestMapping("/tool/web")
public class WebToolUserController
{
    private static final int SIZE_DEFAULT = 24;
    private static final int SIZE_MAX = 100;

    @Autowired
    private WebOwnerResolver webOwnerResolver;

    @Autowired
    private ToolFavoriteMapper toolFavoriteMapper;

    @Autowired
    private ToolVisitMapper toolVisitMapper;

    /** 我的工具收藏（分页） */
    @GetMapping("/tool-favorites")
    public Map<String, Object> toolFavorites(
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam,
            @RequestParam(value = "page", defaultValue = "1") int page,
            @RequestParam(value = "size", defaultValue = "24") int size)
    {
        String owner = webOwnerResolver.resolveStrict(authorization, ownerHeader, ownerParam);
        int safePage = Math.max(page, 1);
        int safeSize = size < 1 ? SIZE_DEFAULT : Math.min(size, SIZE_MAX);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("page", safePage);
        out.put("size", safeSize);
        if (owner == null)
        {
            out.put("total", 0);
            out.put("rows", Collections.emptyList());
            return out;
        }
        int total = toolFavoriteMapper.countToolFavorites(owner);
        List<Map<String, Object>> rows = total == 0 ? Collections.emptyList()
                : toolFavoriteMapper.selectToolFavorites(owner, (safePage - 1) * safeSize, safeSize);
        out.put("total", total);
        out.put("rows", rows == null ? Collections.emptyList() : rows);
        return out;
    }

    /** 收藏 / 取消收藏工具；on=1 收藏，on=0 取消 */
    @PostMapping("/tool-favorite")
    public Map<String, Object> toggleToolFavorite(
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam,
            @RequestParam(value = "toolId", required = false) Long toolId,
            @RequestParam(value = "on", defaultValue = "1") int on)
    {
        String owner = webOwnerResolver.resolveStrict(authorization, ownerHeader, ownerParam);
        Map<String, Object> out = new LinkedHashMap<>();
        if (owner == null)
        {
            out.put("ok", false);
            out.put("error", "缺少归属键");
            return out;
        }
        if (toolId == null)
        {
            out.put("ok", false);
            out.put("error", "缺少工具 ID");
            return out;
        }
        boolean favorite = on != 0;
        if (favorite)
        {
            if (toolFavoriteMapper.countEnabledTool(toolId) <= 0)
            {
                out.put("ok", false);
                out.put("error", "工具不存在");
                return out;
            }
            toolFavoriteMapper.addToolFavorite(owner, toolId);
        }
        else
        {
            toolFavoriteMapper.removeToolFavorite(owner, toolId);
        }
        out.put("ok", true);
        out.put("fav", favorite);
        out.put("toolId", toolId);
        return out;
    }

    /** 我的工具使用记录（按工具去重：最近使用时间 + 使用次数） */
    @GetMapping("/tool-history")
    public Map<String, Object> toolHistory(
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam,
            @RequestParam(value = "page", defaultValue = "1") int page,
            @RequestParam(value = "size", defaultValue = "24") int size)
    {
        String owner = webOwnerResolver.resolveStrict(authorization, ownerHeader, ownerParam);
        int safePage = Math.max(page, 1);
        int safeSize = size < 1 ? SIZE_DEFAULT : Math.min(size, SIZE_MAX);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("page", safePage);
        out.put("size", safeSize);
        if (owner == null)
        {
            out.put("total", 0);
            out.put("rows", Collections.emptyList());
            return out;
        }
        int total = toolVisitMapper.countToolHistory(owner);
        List<Map<String, Object>> rows = total == 0 ? Collections.emptyList()
                : toolVisitMapper.selectToolHistory(owner, (safePage - 1) * safeSize, safeSize);
        out.put("total", total);
        out.put("rows", rows == null ? Collections.emptyList() : rows);
        return out;
    }
}
