package com.qtools.tool.domain.dto;

import java.time.LocalDateTime;
import java.util.List;
import com.fasterxml.jackson.annotation.JsonFormat;

/**
 * 「按用户」保存可见白名单入参（管理端用户管理页 → 工具权限抽屉）
 *
 * <p>语义：<b>全量覆盖</b>该用户的授权名单——先删该用户全部白名单行，再按 toolIds 重新插入。
 * toolIds 为空数组表示收回该用户全部专属工具权限。</p>
 *
 * <p>请求体形如：{"userId": 21, "toolIds": [9, 10], "expireAt": "2027-02-01 00:00:00"}；
 * expireAt 为 null 表示永久有效。</p>
 *
 * @author qtools
 */
public class ToolUserGrantSaveDTO
{
    /** 用户端账号ID（app_user.id） */
    private Long userId;

    /** 被授权的工具ID列表（tool_info.id）；空 = 清空该用户的白名单 */
    private List<Long> toolIds;

    /** 统一到期时间；null = 永久 */
    @JsonFormat(pattern = "yyyy-MM-dd HH:mm:ss")
    private LocalDateTime expireAt;

    public Long getUserId()
    {
        return userId;
    }

    public void setUserId(Long userId)
    {
        this.userId = userId;
    }

    public List<Long> getToolIds()
    {
        return toolIds;
    }

    public void setToolIds(List<Long> toolIds)
    {
        this.toolIds = toolIds;
    }

    public LocalDateTime getExpireAt()
    {
        return expireAt;
    }

    public void setExpireAt(LocalDateTime expireAt)
    {
        this.expireAt = expireAt;
    }
}
