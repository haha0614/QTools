package com.qtools.tool.mapper;

import java.util.List;
import java.util.Map;
import org.apache.ibatis.annotations.Param;

/**
 * 工具收藏 数据层（tool_favorite，归属键 owner_key：登录 u:<id> / 匿名设备键）。
 *
 * @author qtools
 */
public interface ToolFavoriteMapper
{
    /** 某归属键收藏的启用工具列表（按收藏时间倒序） */
    public List<Map<String, Object>> selectToolFavorites(@Param("owner") String owner, @Param("offset") int offset,
            @Param("limit") int limit);

    public int countToolFavorites(@Param("owner") String owner);

    public int addToolFavorite(@Param("owner") String owner, @Param("toolId") Long toolId);

    public int removeToolFavorite(@Param("owner") String owner, @Param("toolId") Long toolId);

    /** 工具是否存在且启用（status = '0'） */
    public int countEnabledTool(@Param("toolId") Long toolId);
}
