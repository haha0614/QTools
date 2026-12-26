package com.qtools.tool.mapper;

import java.util.List;
import java.util.Map;
import org.apache.ibatis.annotations.Param;
import com.qtools.tool.domain.ToolVisit;

/**
 * 工具访问埋点 数据层
 *
 * <p>包名符合 framework 中 @MapperScan("com.qtools.**.mapper")，无需 @Mapper 注解。</p>
 *
 * @author qtools
 */
public interface ToolVisitMapper
{
    /**
     * 新增一条工具访问埋点记录
     *
     * @param toolVisit 访问埋点信息
     * @return 结果
     */
    public int insertToolVisit(ToolVisit toolVisit);

    /** 某归属键的工具使用记录：按工具去重，按最近使用时间倒序 */
    public List<Map<String, Object>> selectToolHistory(@Param("owner") String owner, @Param("offset") int offset,
            @Param("limit") int limit);

    /** 某归属键使用过的启用工具数 */
    public int countToolHistory(@Param("owner") String owner);
}
