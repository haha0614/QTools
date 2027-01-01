package com.qtools.tool.service;

import java.util.List;
import com.qtools.tool.domain.ToolInfo;

/**
 * 工具信息 业务层
 *
 * @author qtools
 */
public interface IToolInfoService
{
    /**
     * 查询所有正常状态（status = '0'）的工具列表，按 sort 升序（不过滤可见性）
     *
     * @return 工具信息集合
     */
    public List<ToolInfo> selectEnabledToolList();

    /**
     * 查询当前账号可见的工具列表（status = '0' 且过了可见性规则），按 sort 升序
     *
     * <p>2027-01-01：公开 / 登录可见 / 指定用户白名单 + owner 豁免，规则见 ToolAccessService。</p>
     *
     * @param userId 当前 app_user.id；匿名传 null
     * @return 可见工具集合
     */
    public List<ToolInfo> selectVisibleToolList(Long userId);
}
