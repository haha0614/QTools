package com.qtools.app.domain;

import java.time.LocalDateTime;

/**
 * 用户端账号（表 app_user）
 *
 * <p>与 {@code sys_user} 无任何关联：两套身份互不承认。</p>
 *
 * @author qtools
 */
public class AppUser
{
    private Long id;

    private String username;

    private String nickname;

    private String avatar;

    /** BCrypt(cost=10)；仅验证码登录的账号可为空 */
    private String passwordHash;

    /** 审核状态：pending 待审核 / approved 已通过 / rejected 未通过（P5.79 起取代旧的 0 正常 / 1 停用） */
    private String status;

    /**
     * 角色（P5.89，两档）：{@code user} 普通用户 / {@code owner} 站长
     *
     * <p>站长拿站端 full 权限（闸门只认这一列）。列 NOT NULL DEFAULT 'user'，
     * 因此这里理论上不会为 null；迁移前的老行由 DDL 默认值兜住。</p>
     */
    private String role;

    /** P6.26：可见内容上限（general/guidance/restricted）；owner 不受限 */
    private String maxRating;

    /** 审核备注（拒绝原因等） */
    private String reviewNote;

    /** 管理员备注（仅后台可见，不参与登录拦截，也不作为拒绝原因） */
    private String adminNote;

    /** 最近一次审核时间 */
    private LocalDateTime reviewedAt;

    /** 审核人（sys_user.user_id） */
    private Long reviewedBy;

    private String inviteCode;

    private String registerIp;

    private LocalDateTime createdAt;

    private LocalDateTime lastLoginAt;

    /** 是否封禁：0/null 正常 / true 已封禁（P5.81，独立于审核状态 status） */
    private Boolean banned;

    /** 封禁原因（管理员填写，被拒时回显） */
    private String bannedReason;

    /** 封禁时间（解封时清空） */
    private LocalDateTime bannedAt;

    /** 最近一次管理端写操作时间（资料 / 密码 / 封禁 / 审核，P5.81） */
    private LocalDateTime updatedAt;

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

    public String getAvatar()
    {
        return avatar;
    }

    public void setAvatar(String avatar)
    {
        this.avatar = avatar;
    }

    public String getPasswordHash()
    {
        return passwordHash;
    }

    public void setPasswordHash(String passwordHash)
    {
        this.passwordHash = passwordHash;
    }

    public String getStatus()
    {
        return status;
    }

    public void setStatus(String status)
    {
        this.status = status;
    }

    public String getRole()
    {
        return role;
    }

    public String getMaxRating()
    {
        return maxRating;
    }

    public void setMaxRating(String maxRating)
    {
        this.maxRating = maxRating;
    }

    public void setRole(String role)
    {
        this.role = role;
    }

    /** 是否站长（null / 脏值一律 false：不认识的角色不当站长） */
    public boolean isOwner()
    {
        return com.qtools.common.security.IAppRoleResolver.ROLE_OWNER.equals(role);
    }

    public String getReviewNote()
    {
        return reviewNote;
    }

    public void setReviewNote(String reviewNote)
    {
        this.reviewNote = reviewNote;
    }

    public String getAdminNote()
    {
        return adminNote;
    }

    public void setAdminNote(String adminNote)
    {
        this.adminNote = adminNote;
    }

    public LocalDateTime getReviewedAt()
    {
        return reviewedAt;
    }

    public void setReviewedAt(LocalDateTime reviewedAt)
    {
        this.reviewedAt = reviewedAt;
    }

    public Long getReviewedBy()
    {
        return reviewedBy;
    }

    public void setReviewedBy(Long reviewedBy)
    {
        this.reviewedBy = reviewedBy;
    }

    public String getInviteCode()
    {
        return inviteCode;
    }

    public void setInviteCode(String inviteCode)
    {
        this.inviteCode = inviteCode;
    }

    public String getRegisterIp()
    {
        return registerIp;
    }

    public void setRegisterIp(String registerIp)
    {
        this.registerIp = registerIp;
    }

    public LocalDateTime getCreatedAt()
    {
        return createdAt;
    }

    public void setCreatedAt(LocalDateTime createdAt)
    {
        this.createdAt = createdAt;
    }

    public LocalDateTime getLastLoginAt()
    {
        return lastLoginAt;
    }

    public void setLastLoginAt(LocalDateTime lastLoginAt)
    {
        this.lastLoginAt = lastLoginAt;
    }

    public Boolean getBanned()
    {
        return banned;
    }

    public void setBanned(Boolean banned)
    {
        this.banned = banned;
    }

    /** 是否处于封禁态（null 视为未封禁：迁移前的老行没有这一列的值） */
    public boolean isBanned()
    {
        return Boolean.TRUE.equals(banned);
    }

    public String getBannedReason()
    {
        return bannedReason;
    }

    public void setBannedReason(String bannedReason)
    {
        this.bannedReason = bannedReason;
    }

    public LocalDateTime getBannedAt()
    {
        return bannedAt;
    }

    public void setBannedAt(LocalDateTime bannedAt)
    {
        this.bannedAt = bannedAt;
    }

    public LocalDateTime getUpdatedAt()
    {
        return updatedAt;
    }

    public void setUpdatedAt(LocalDateTime updatedAt)
    {
        this.updatedAt = updatedAt;
    }
}
