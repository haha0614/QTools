package com.qtools.tool.mapper;

import java.util.List;
import org.apache.ibatis.annotations.Param;
import com.qtools.tool.domain.ToolInfo;

/**
 * 工具信息 数据层
 *
 * <p>包名符合 framework 中 @MapperScan("com.qtools.**.mapper")，无需 @Mapper 注解。</p>
 *
 * @author qtools
 */
public interface ToolInfoMapper
{
    /**
     * 查询所有正常状态（status = '0'）的工具列表，按 sort 升序
     *
     * @return 工具信息集合
     */
    public List<ToolInfo> selectEnabledToolList();

    /**
     * 按前端访问路由查单个工具（不过滤 status，调用方自己判停用）
     *
     * @param route 归一化后的前端访问路由，例如 /tool/mrds
     * @return 工具信息；查不到返回 null
     */
    public ToolInfo selectToolByRoute(@Param("route") String route);
}
