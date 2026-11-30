package com.qtools.app.mapper;

import org.apache.ibatis.annotations.Param;
import com.qtools.app.domain.AppInviteCode;

/**
 * 邀请码 数据层（表 app_invite_code）
 *
 * 2026-11-30 起注册改为开放，注册流程不再调用这里；保留本接口仅为历史数据查询/后台排查。
 *
 * @author qtools
 */
public interface AppInviteCodeMapper
{
    /** 按邀请码查询 */
    AppInviteCode selectByCode(@Param("code") String code);

    /**
     * 原子占用一次：只有「存在 / 未过期 / 未用尽」时才 +1
     *
     * @return 1 占用成功，0 表示邀请码无效、已过期或已用尽（并发下不会超发）
     */
    int increaseUsedCount(@Param("code") String code);
}
