package com.qtools.tool.domain;

import com.fasterxml.jackson.annotation.JsonProperty;
import com.qtools.common.core.domain.BaseEntity;

/**
 * 工具信息对象 tool_info
 *
 * <p>注意：前端（QTools 前台工具列表页）已按 toolName / toolDesc / toolRoute / icon / sort
 * 这 6 个固定字段名做映射，因此这里用 {@link JsonProperty} 显式指定序列化名称，Java 字段保持驼峰。</p>
 *
 * @author qtools
 */
public class ToolInfo extends BaseEntity
{
    private static final long serialVersionUID = 1L;

    /** 工具ID */
    @JsonProperty("id")
    private Long id;

    /** 工具名称 */
    @JsonProperty("toolName")
    private String toolName;

    /** 工具描述 */
    @JsonProperty("toolDesc")
    private String toolDesc;

    /** 前端访问路由 */
    @JsonProperty("toolRoute")
    private String toolRoute;

    /** 图标名称（前端 Element Plus 图标组件名） */
    @JsonProperty("icon")
    private String icon;

    /** 分类：text / encode / generate / security / media（前端分类 chips 直接读它，不再按 id 硬编码） */
    private String category;

    /** 显示顺序（升序） */
    @JsonProperty("sort")
    private Integer sort;

    /** 状态（0正常 1停用） */
    @JsonProperty("status")
    private String status;

    /** 可见范围（0公开，含未登录 / 1登录可见 / 2指定用户——靠 tool_user_grant 白名单，owner 豁免） */
    @JsonProperty("visibility")
    private String visibility;

    /**
     * 累计访问次数：来自 tool_visit 的统计值，不是 tool_info 的列，
     * 仅在管理端列表/详情查询时由 SQL 子查询填充（用于工具维护页展示热度）。
     */
    @JsonProperty("visitCount")
    private Long visitCount;

    public Long getId()
    {
        return id;
    }

    public void setId(Long id)
    {
        this.id = id;
    }

    public String getToolName()
    {
        return toolName;
    }

    public void setToolName(String toolName)
    {
        this.toolName = toolName;
    }

    public String getToolDesc()
    {
        return toolDesc;
    }

    public void setToolDesc(String toolDesc)
    {
        this.toolDesc = toolDesc;
    }

    public String getToolRoute()
    {
        return toolRoute;
    }

    public void setToolRoute(String toolRoute)
    {
        this.toolRoute = toolRoute;
    }

    public String getIcon()
    {
        return icon;
    }

    public void setIcon(String icon)
    {
        this.icon = icon;
    }

    public String getCategory()
    {
        return category;
    }

    public void setCategory(String category)
    {
        this.category = category;
    }

    public Integer getSort()
    {
        return sort;
    }

    public void setSort(Integer sort)
    {
        this.sort = sort;
    }

    public String getStatus()
    {
        return status;
    }

    public void setStatus(String status)
    {
        this.status = status;
    }

    public String getVisibility()
    {
        return visibility;
    }

    public void setVisibility(String visibility)
    {
        this.visibility = visibility;
    }

    public Long getVisitCount()
    {
        return visitCount;
    }

    public void setVisitCount(Long visitCount)
    {
        this.visitCount = visitCount;
    }

    @Override
    public String toString()
    {
        return "ToolInfo [id=" + id + ", toolName=" + toolName + ", toolDesc=" + toolDesc + ", toolRoute=" + toolRoute
                + ", icon=" + icon + ", sort=" + sort + ", status=" + status + ", visibility=" + visibility + "]";
    }
}
