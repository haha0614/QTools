package com.qtools.tool.domain.dto;

import java.time.LocalDateTime;
import java.util.List;
import com.fasterxml.jackson.annotation.JsonFormat;

/**
 * 「按工具」保存可见白名单入参（管理端工具管理页 → 授权用户弹窗）
 *
 * <p>语义：<b>全量覆盖</b>该工具的授权名单——先删该工具全部白名单行，再按 userIds 重新插入。
 * userIds 为空数组表示清空该工具白名单。</p>
 *
 * <p>请求体形如：{"toolId": 10, "userIds": [21, 22], "expireAt": "2027-02-01 00:00:00"}；
 * expireAt 为 null 表示永久有效。</p>
 *
 * @author qtools
 */
public class ToolGrantSaveDTO
{
    /** 工具ID（tool_info.id） */
    private Long toolId;

    /** 被授权的用户端账号ID列表（app_user.id）；空 = 清空白名单 */
    private List<Long> userIds;

    /** 统一到期时间；null = 永久 */
    @JsonFormat(pattern = "yyyy-MM-dd HH:mm:ss")
    private LocalDateTime expireAt;

    public Long getToolId()
    {
        return toolId;
    }

    public void setToolId(Long toolId)
    {
        this.toolId = toolId;
    }

    public List<Long> getUserIds()
    {
        return userIds;
    }

    public void setUserIds(List<Long> userIds)
    {
        this.userIds = userIds;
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
