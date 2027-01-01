package com.qtools.tool.domain.vo;

/**
 * 「按工具」授权弹窗里的候选用户（app_user 的最小投影）
 *
 * @author qtools
 */
public class ToolGrantUserVO
{
    /** 用户端账号ID */
    private Long id;

    /** 用户名 */
    private String username;

    /** 昵称 */
    private String nickname;

    /** 角色：user / owner */
    private String role;

    /** 审核状态：pending/approved/rejected */
    private String status;

    /** 是否封禁：0 正常 / 1 已封禁 */
    private Integer banned;

    public Long getId()
    {
        return id;
    }

    public void setId(Long id)
    {
        this.id = id;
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

    public String getRole()
    {
        return role;
    }

    public void setRole(String role)
    {
        this.role = role;
    }

    public String getStatus()
    {
        return status;
    }

    public void setStatus(String status)
    {
        this.status = status;
    }

    public Integer getBanned()
    {
        return banned;
    }

    public void setBanned(Integer banned)
    {
        this.banned = banned;
    }
}
