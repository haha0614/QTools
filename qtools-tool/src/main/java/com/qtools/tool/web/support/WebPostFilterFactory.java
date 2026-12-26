package com.qtools.tool.web.support;

import java.util.ArrayList;
import java.util.List;
import jakarta.servlet.http.HttpServletRequest;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Component;
import com.qtools.tool.mapper.ToolWebPostMapper;

/**
 * 把请求解析成 {@link WebPostFilter}，并统一注入归属键对应的标签黑名单。
 */
@Component
public class WebPostFilterFactory
{
    @Autowired
    private ToolWebPostMapper toolWebPostMapper;

    @Autowired
    private WebOwnerResolver webOwnerResolver;

    /** 只解析 source + 归属键/黑名单（facets、/tags 用；忽略当前选中筛选） */
    public WebPostFilter parseBase(HttpServletRequest request, String authorization, String ownerHeader, String ownerParam)
    {
        WebPostFilter f = WebPostFilter.parse(request);
        applyOwner(f, authorization, ownerHeader, ownerParam);
        return f;
    }

    /** 完整筛选条件（列表/定位/日历/收藏记录用） */
    public WebPostFilter parse(HttpServletRequest request, String authorization, String ownerHeader, String ownerParam)
    {
        WebPostFilter f = WebPostFilter.parse(request);
        f.applySelection(request);
        applyOwner(f, authorization, ownerHeader, ownerParam);
        return f;
    }

    private void applyOwner(WebPostFilter f, String authorization, String ownerHeader, String ownerParam)
    {
        String owner = webOwnerResolver.resolve(authorization, ownerHeader, ownerParam);
        f.setOwnerKey(owner);
        if (owner == null)
        {
            f.setBlockTags(new ArrayList<>());
            return;
        }
        List<String> blocked = toolWebPostMapper.selectBlockedTags(owner);
        f.setBlockTags(blocked == null ? new ArrayList<>() : new ArrayList<>(blocked));
    }
}
