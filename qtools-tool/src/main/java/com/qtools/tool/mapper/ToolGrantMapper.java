package com.qtools.tool.mapper;

import java.time.LocalDateTime;
import java.util.List;
import org.apache.ibatis.annotations.Param;
import com.qtools.tool.domain.vo.ToolGrantRowVO;
import com.qtools.tool.domain.vo.ToolGrantUserVO;

/**
 * 工具可见白名单（tool_user_grant）数据层
 *
 * <p>表结构与判定口径见 doc/migrations/2027-01-01-tool-visibility.sql 与 ToolAccessService。</p>
 *
 * @author qtools
 */
public interface ToolGrantMapper
{
    /** 某工具的白名单行（带用户信息；含已过期行，expired 标记由 SQL 算） */
    List<ToolGrantRowVO> selectRowsByToolId(@Param("toolId") Long toolId);

    /** 某用户的白名单行（带工具信息；含已过期行） */
    List<ToolGrantRowVO> selectRowsByUserId(@Param("userId") Long userId);

    /** 某用户当前生效（未过期）的授权工具 id 集合 —— 可见性判定用 */
    List<Long> selectActiveGrantedToolIds(@Param("userId") Long userId);

    /** 某用户对某工具是否有生效授权（1/0）—— 单工具判定用 */
    int countActiveGrant(@Param("userId") Long userId, @Param("toolId") Long toolId);

    /** 清空某工具的白名单（按工具全量覆盖的第一步） */
    int deleteByToolId(@Param("toolId") Long toolId);

    /** 工具被删除时清理其白名单行 */
    int deleteByToolIds(@Param("toolIds") Long[] toolIds);

    /** 清空某用户的白名单（按用户全量覆盖的第一步） */
    int deleteByUserId(@Param("userId") Long userId);

    /** 插入一行授权；expireAt 为 null 表示永久 */
    int insertGrant(@Param("toolId") Long toolId, @Param("userId") Long userId,
                    @Param("expireAt") LocalDateTime expireAt, @Param("grantedBy") String grantedBy);

    /** 授权弹窗的候选用户（app_user 最小投影，可按用户名/昵称过滤） */
    List<ToolGrantUserVO> selectCandidateUsers(@Param("keyword") String keyword);

    /** app_user 里真实存在的 id（校验入参，过滤脏 id） */
    List<Long> selectExistingUserIds(@Param("ids") List<Long> ids);

    /** tool_info 里真实存在的 id（校验入参，过滤脏 id） */
    List<Long> selectExistingToolIds(@Param("ids") List<Long> ids);

    /** 用户是否存在（1/0） */
    int countUserById(@Param("userId") Long userId);

    /** 工具是否存在（1/0） */
    int countToolById(@Param("toolId") Long toolId);
}
