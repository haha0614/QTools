package com.qtools.tool.web.controller;

import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import jakarta.servlet.http.HttpServletRequest;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestHeader;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import com.qtools.common.annotation.Anonymous;
import com.qtools.tool.mapper.ToolWebPostMapper;
import com.qtools.tool.web.support.WebPostFilter;
import com.qtools.tool.web.support.WebPostFilterFactory;
import com.qtools.tool.web.support.WebPostRows;
import com.qtools.tool.web.support.WebOwnerResolver;

/**
 * 内容聚合的收藏 / 观看状态（P6.112）
 *
 * <p>归属键约定：登录态 {@code u:<appUserId>}，匿名态是设备键
 * （前端 {@code localStorage['ms.owner']}），通过请求头 {@code X-Ms-Owner} 传。客户端不允许自称账号态。</p>
 *
 * <p>为什么不存"看过时间+进度"：这里的内容是整篇图文/视频，用户关心的是"看过没有"，
 * 进度记在浏览器就够；后台只保存有跨设备价值的两件事——收藏、看过。</p>
 *
 * @author qtools
 */
@Anonymous
@RestController
@RequestMapping("/tool/web")
public class WebUserItemController
{
    private static final Logger log = LoggerFactory.getLogger(WebUserItemController.class);

    /** 单次回传上限：收藏/看过都是"回 id 让前端打标记"，几万条没有意义 */
    private static final int IDS_MAX = 5000;

    private static final String KIND_FAV = "fav";

    private static final String KIND_SEEN = "seen";

    @Autowired
    private ToolWebPostMapper toolWebPostMapper;

    @Autowired
    private WebPostFilterFactory filterFactory;

    /** 归属键解析：带 Authorization 时必须有效（否则 401），不带时按设备键；不再静默降级匿名 */
    @Autowired
    private WebOwnerResolver webOwnerResolver;

    /** 收藏 / 看过的 id 列表：{@code GET /api/tool/web/user-flags} */
    @GetMapping("/user-flags")
    public Map<String, Object> flags(@RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam)
    {
        String owner = webOwnerResolver.resolveStrict(authorization, ownerHeader, ownerParam);
        Map<String, Object> out = new LinkedHashMap<>();
        if (owner == null)
        {
            out.put("fav", List.of());
            out.put("seen", List.of());
            out.put("owner", "");
            return out;
        }
        out.put("fav", toolWebPostMapper.selectUserItemIds(owner, KIND_FAV, IDS_MAX));
        out.put("seen", toolWebPostMapper.selectUserItemIds(owner, KIND_SEEN, IDS_MAX));
        out.put("owner", owner);
        return out;
    }

    /**
     * 我的收藏 / 浏览记录：{@code GET /api/tool/web/user-items?kind=fav&page=1&size=60&…全部筛选参数}
     *
     * <p>kind=fav 收藏，kind=seen 浏览记录；结果结构和 /posts 一致（tags 数组、封面版本号），
     * 并应用与列表相同的分类/标签/搜索/类型/段数/方向/日期/黑名单筛选。按收藏/浏览时间倒序。</p>
     */
    @GetMapping("/user-items")
    public Map<String, Object> userItems(HttpServletRequest request,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam,
            @RequestParam(value = "kind", required = false, defaultValue = "fav") String kind,
            @RequestParam(value = "page", required = false, defaultValue = "1") int page,
            @RequestParam(value = "size", required = false, defaultValue = "24") int size)
    {
        // 先严格校验：带了失效 Bearer 时直接 401，而不是把旧收藏/浏览记录显示成空或匿名数据
        webOwnerResolver.resolveStrict(authorization, ownerHeader, ownerParam);
        String cleanKind = KIND_SEEN.equals(kind) ? KIND_SEEN : KIND_FAV;
        int safePage = page < 1 ? 1 : page;
        int safeSize = size < 1 ? 24 : Math.min(size, 100);
        WebPostFilter filter = filterFactory.parse(request, authorization, ownerHeader, ownerParam);
        String owner = filter.getOwnerKey();
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("kind", cleanKind);
        out.put("page", safePage);
        out.put("size", safeSize);
        if (owner == null)
        {
            out.put("rows", List.of());
            out.put("total", 0);
            return out;
        }
        filter.setKind(cleanKind);
        filter.setOffset((safePage - 1) * safeSize);
        filter.setLimit(safeSize);
        List<Map<String, Object>> rows = toolWebPostMapper.selectUserItems(filter);
        WebPostRows.normalize(rows);
        out.put("rows", rows);
        out.put("total", toolWebPostMapper.countUserItems(filter));
        return out;
    }

    /** 切换收藏：{@code POST /api/tool/web/fav?postId=1&on=1} */
    @PostMapping("/fav")
    public Map<String, Object> fav(@RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam,
            @RequestParam("postId") Long postId,
            @RequestParam(value = "on", required = false, defaultValue = "1") int on)
    {
        String owner = webOwnerResolver.resolveStrict(authorization, ownerHeader, ownerParam);
        Map<String, Object> out = new LinkedHashMap<>();
        if (owner == null || postId == null)
        {
            out.put("ok", false);
            out.put("error", "缺少归属键");
            return out;
        }
        if (on > 0)
        {
            toolWebPostMapper.addUserItem(owner, postId, KIND_FAV);
        }
        else
        {
            toolWebPostMapper.removeUserItem(owner, postId, KIND_FAV);
        }
        out.put("ok", true);
        out.put("fav", on > 0);
        return out;
    }

    /** 标记看过：{@code POST /api/tool/web/seen?postId=1} */
    @PostMapping("/seen")
    public Map<String, Object> seen(@RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader,
            @RequestParam(value = "owner", required = false) String ownerParam,
            @RequestParam("postId") Long postId)
    {
        String owner = webOwnerResolver.resolveStrict(authorization, ownerHeader, ownerParam);
        if (owner != null && postId != null)
        {
            toolWebPostMapper.addUserItem(owner, postId, KIND_SEEN);
        }
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("ok", owner != null);
        return out;
    }

}
