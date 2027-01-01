package com.qtools.tool.domain.vo;

import java.time.LocalDateTime;
import com.fasterxml.jackson.annotation.JsonFormat;

/**
 * 工具可见白名单行（管理端「按工具」与「按用户」两个弹窗共用）
 *
 * <p>按工具查时带用户信息（username / nickname / userRole / userStatus）；
 * 按用户查时带工具信息（toolName / toolRoute）。用不到的那半边为 null。</p>
 *
 * @author qtools
 */
public class ToolGrantRowVO
{
    /** 白名单行主键 */
    private Long id;

    /** 工具ID */
    private Long toolId;

    /** 用户端账号ID */
    private Long userId;

    /** 用户名（app_user.username） */
    private String username;

    /** 昵称（app_user.nickname） */
    private String nickname;

    /** 账号审核状态：pending/approved/rejected */
    private String userStatus;

    /** 账号角色：user / owner */
    private String userRole;

    /** 工具名称（tool_info.tool_name） */
    private String toolName;

    /** 工具路由（tool_info.tool_route） */
    private String toolRoute;

    /** 到期时间；null = 永久 */
    @JsonFormat(pattern = "yyyy-MM-dd HH:mm:ss")
    private LocalDateTime expireAt;

    /** 是否已过期（expire_at 非空且 <= now()）；过期行保留但不再生效 */
    private Boolean expired;

    /** 授权操作人（sys_user.user_name） */
    private String grantedBy;

    /** 授权时间 */
    @JsonFormat(pattern = "yyyy-MM-dd HH:mm:ss")
    private LocalDateTime createdAt;

    public Long getId()
    {
        return id;
    }

    public void setId(Long id)
    {
        this.id = id;
    }

    public Long getToolId()
    {
        return toolId;
    }

    public void setToolId(Long toolId)
    {
        this.toolId = toolId;
    }

    public Long getUserId()
    {
        return userId;
    }

    public void setUserId(Long userId)
    {
        this.userId = userId;
    }

    public String getUsername()
    {
        return username;
    }

    public void setUsername(String username)
    {
        this.username = username;
    }

    public String getNickname()
    {
        return nickname;
    }

    public void setNickname(String nickname)
    {
        this.nickname = nickname;
    }

    public String getUserStatus()
    {
        return userStatus;
    }

    public void setUserStatus(String userStatus)
    {
        this.userStatus = userStatus;
    }

    public String getUserRole()
    {
        return userRole;
    }

    public void setUserRole(String userRole)
    {
        this.userRole = userRole;
    }

    public String getToolName()
    {
        return toolName;
    }

    public void setToolName(String toolName)
    {
        this.toolName = toolName;
    }

    public String getToolRoute()
    {
        return toolRoute;
    }

    public void setToolRoute(String toolRoute)
    {
        this.toolRoute = toolRoute;
    }

    public LocalDateTime getExpireAt()
    {
        return expireAt;
    }

    public void setExpireAt(LocalDateTime expireAt)
    {
        this.expireAt = expireAt;
    }

    public Boolean getExpired()
    {
        return expired;
    }

    public void setExpired(Boolean expired)
    {
        this.expired = expired;
    }

    public String getGrantedBy()
    {
        return grantedBy;
    }

    public void setGrantedBy(String grantedBy)
    {
        this.grantedBy = grantedBy;
    }

    public LocalDateTime getCreatedAt()
    {
        return createdAt;
    }

    public void setCreatedAt(LocalDateTime createdAt)
    {
        this.createdAt = createdAt;
    }
}
