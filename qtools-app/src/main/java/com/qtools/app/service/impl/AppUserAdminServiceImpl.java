package com.qtools.app.service.impl;

import java.security.SecureRandom;
import java.time.LocalDateTime;
import java.time.format.DateTimeFormatter;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.security.crypto.bcrypt.BCryptPasswordEncoder;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;
import com.qtools.app.domain.AppUser;
import com.qtools.app.domain.AppUserIdentity;
import com.qtools.app.exception.AppException;
import com.qtools.app.mapper.AppUserIdentityMapper;
import com.qtools.app.mapper.AppUserMapper;
import com.qtools.app.mapper.AppUserTokenMapper;
import com.qtools.app.security.AppRoleResolver;
import com.qtools.app.security.AppUserGuard;
import com.qtools.app.service.IAppUserAdminService;
import com.qtools.common.core.page.TableDataInfo;
import com.qtools.common.security.IAppRoleResolver;

/**
 * 用户端账号 用户管理实现（P5.79 审核 → P5.81 完整用户管理）
 *
 * <p>不写 sys_user，也不复用若依的 SysUserService：用户端账号是独立表、独立身份体系。</p>
 *
 * <p>两处刻意的「一个真源」：</p>
 * <ul>
 *   <li>能不能进站只由 {@link AppUserGuard} 裁决（本类只负责写数据，不复制拦截逻辑）；</li>
 *   <li>密码哈希只在这里用 BCrypt(cost=10) 生成，与 {@code AppAuthServiceImpl} 同参数，
 *       重置后的密码走既有登录校验路径，不需要登录侧任何改动。</li>
 * </ul>
 *
 * @author qtools
 */
@Service
public class AppUserAdminServiceImpl implements IAppUserAdminService
{
    private static final Logger log = LoggerFactory.getLogger(AppUserAdminServiceImpl.class);

    /** 单页上限：防止 size=100000 拉全表 */
    private static final int SIZE_MAX = 100;

    private static final int SIZE_DEFAULT = 10;

    private static final int KEYWORD_MAX = 64;

    private static final int NOTE_MAX = 255;

    private static final int NICKNAME_MAX = 64;

    private static final int REASON_MAX = 255;

    /** 与 app_schema.sql 的 avatar 注释一致（512KB） */
    private static final int AVATAR_MAX = 512 * 1024;

    private static final int PASSWORD_MIN = 8;

    /** BCrypt 只取前 72 字节，超长直接拒绝（与注册同口径） */
    private static final int PASSWORD_MAX = 64;

    private static final int PASSWORD_GENERATED_LEN = 12;

    /** 去掉了 0/O/1/l/I 这类易混字符：生成出来的密码要能被人抄 */
    private static final String PASSWORD_CHARS = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789";

    private static final SecureRandom RANDOM = new SecureRandom();

    private static final DateTimeFormatter DATE_TIME = DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm:ss");

    @Autowired
    private AppUserMapper appUserMapper;

    @Autowired
    private AppUserTokenMapper appUserTokenMapper;

    @Autowired
    private AppUserIdentityMapper appUserIdentityMapper;

    /** 角色缓存（P5.89）：改完角色立刻失效，不让站长权限等 30s */
    @Autowired
    private AppRoleResolver appRoleResolver;

    /** 删除账号时同事务清理归属该账号的工具站数据（u:<id>）；这些表在工具站，无 app 模块 mapper */
    @Autowired
    private JdbcTemplate jdbcTemplate;

    private final BCryptPasswordEncoder passwordEncoder = new BCryptPasswordEncoder(10);

    @Override
    public TableDataInfo list(String status, String keyword, Integer page, Integer size)
    {
        String statusFilter = normalizeFilterStatus(status);
        String statusValue = AppUserGuard.FILTER_BANNED.equals(statusFilter) ? null : statusFilter;
        Integer bannedValue = bannedParamOf(statusFilter);
        String keywordValue = trim(keyword, KEYWORD_MAX);
        int pageValue = page == null || page < 1 ? 1 : page;
        int sizeValue = size == null || size < 1 ? SIZE_DEFAULT : Math.min(size, SIZE_MAX);

        int total = appUserMapper.countPage(statusValue, bannedValue, keywordValue);
        List<Map<String, Object>> rows = new ArrayList<>();
        if (total > 0)
        {
            int offset = (pageValue - 1) * sizeValue;
            if (offset < total)
            {
                List<AppUser> users = appUserMapper.selectPage(statusValue, bannedValue, keywordValue, offset, sizeValue);
                Map<Long, Map<String, Object>> toolAccessByUser = buildToolAccess(users);
                for (AppUser user : users)
                {
                    Map<String, Object> view = adminView(user);
                    view.put("toolAccess", toolAccessByUser.get(user.getId()));
                    rows.add(view);
                }
            }
        }
        return new TableDataInfo(rows, total);
    }

    @Override
    public Map<String, Object> stats()
    {
        Map<String, Object> row = appUserMapper.selectStats();
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("total", count(row, "total"));
        result.put("pending", count(row, "pending"));
        result.put("approved", count(row, "approved"));
        result.put("rejected", count(row, "rejected"));
        result.put("banned", count(row, "banned"));
        result.put("newToday", count(row, "newToday"));
        result.put("activeRecently", count(row, "activeRecently"));
        // 卡片口径说明：approved = 审核通过且未封禁；banned 是独立维度，可能与 pending / rejected 重叠
        result.put("approvedExcludesBanned", true);
        result.put("activeRecentlyDays", 7);
        return result;
    }

    @Override
    public Map<String, Object> detail(Long id)
    {
        AppUser user = requireUser(id);
        Map<String, Object> view = adminView(user);
        // 2027-01-01：概览页给 QTools 当前真实可查的四项统计（旧 QMedia 的收藏/播放列表/视频已下线）
        Map<String, Object> userStats = jdbcTemplate.queryForMap(
                "select "
                        + "(select count(*) from tool_web_user_item where owner_key = ? and kind = 'fav') as content_fav, "
                        + "(select count(*) from tool_web_user_item where owner_key = ? and kind = 'seen') as content_seen, "
                        + "(select count(*) from tool_visit where owner_key = ?) as tool_visit, "
                        + "(select count(*) from tool_favorite where owner_key = ?) as tool_fav",
                "u:" + id, "u:" + id, "u:" + id, "u:" + id);
        view.put("contentFavoriteCount", count(userStats, "content_fav"));
        view.put("contentSeenCount", count(userStats, "content_seen"));
        view.put("toolVisitCount", count(userStats, "tool_visit"));
        view.put("toolFavoriteCount", count(userStats, "tool_fav"));
        // 审核人富信息（sys_user + 角色 + 部门）；sys_user 被删时 reviewer 为 null，前端按 reviewedBy 兜底
        view.put("reviewer", loadReviewer(user.getReviewedBy()));
        Map<Long, Map<String, Object>> toolAccessByUser = buildToolAccess(Collections.singletonList(user));
        view.put("toolAccess", toolAccessByUser.get(user.getId()));
        // 登录身份只保留有区分度的绑定方式：username 与基本信息里的用户名重复，不在详情里重复展示
        List<Map<String, Object>> identities = new ArrayList<>();
        for (AppUserIdentity identity : appUserIdentityMapper.selectByUserId(id))
        {
            String type = identity.getType();
            if (type == null || "username".equalsIgnoreCase(type))
            {
                continue;
            }
            Map<String, Object> item = new LinkedHashMap<>();
            item.put("type", identity.getType());
            item.put("identifier", identity.getIdentifier());
            item.put("verified", identity.getVerified());
            item.put("createdAt", format(identity.getCreatedAt()));
            identities.add(item);
        }
        view.put("identities", identities);
        return view;
    }

    @Override
    public Map<String, Object> review(Long id, String status, String note, Long operatorId)
    {
        AppUser user = requireUser(id);
        String target = requireStatus(status);
        // 只有「未通过」才保留原因；通过 / 撤销时清掉旧原因，避免表格里留着过期红字
        String noteValue = AppUserGuard.STATUS_REJECTED.equals(target) ? trim(note, NOTE_MAX) : null;

        boolean sameStatus = target.equals(user.getStatus());
        boolean sameNote = noteValue == null ? user.getReviewNote() == null : noteValue.equals(user.getReviewNote());
        if (sameStatus && sameNote)
        {
            Map<String, Object> unchanged = adminView(user);
            unchanged.put("changed", false);
            return unchanged;
        }
        appUserMapper.updateReviewStatus(id, target, noteValue, operatorId);
        Map<String, Object> changed = adminView(appUserMapper.selectById(id));
        changed.put("changed", true);
        return changed;
    }

    @Override
    public Map<String, Object> batchApprove(List<Long> ids, Long operatorId)
    {
        List<Long> idList = requireIds(ids);
        List<Long> missing = new ArrayList<>();
        List<Long> unchanged = new ArrayList<>();
        int changed = 0;
        for (Long id : idList)
        {
            AppUser user = appUserMapper.selectById(id);
            if (user == null)
            {
                missing.add(id);
                continue;
            }
            if (AppUserGuard.STATUS_APPROVED.equals(user.getStatus()))
            {
                unchanged.add(id);
                continue;
            }
            appUserMapper.updateReviewStatus(id, AppUserGuard.STATUS_APPROVED, null, operatorId);
            changed++;
        }
        return batchResult(idList.size(), changed, unchanged, missing);
    }

    @Override
    public Map<String, Object> updateProfile(Long id, Map<String, Object> body, Long operatorId)
    {
        AppUser user = requireUser(id);
        Map<String, Object> patch = new HashMap<>();
        patch.put("id", id);

        boolean setNickname = body != null && body.containsKey("nickname");
        String nickname = null;
        if (setNickname)
        {
            nickname = trim(text(body.get("nickname")), NICKNAME_MAX);
            if (nickname == null)
            {
                // nickname 是 NOT NULL 列：清空没有意义，直接拒绝而不是写空串
                throw AppException.badRequest("昵称不能为空");
            }
            patch.put("setNickname", true);
            patch.put("nickname", nickname);
        }

        boolean setAvatar = body != null && body.containsKey("avatar");
        String avatar = null;
        if (setAvatar)
        {
            avatar = emptyToNull(text(body.get("avatar")));
            if (avatar != null && avatar.length() > AVATAR_MAX)
            {
                throw AppException.badRequest("头像过大（上限 512KB）");
            }
            patch.put("setAvatar", true);
            patch.put("avatar", avatar);
        }

        // 管理员备注单独一列 admin_note：不再写 review_note（后者是审核拒绝原因，会直接出现在被拒用户的登录提示里）
        boolean setNote = body != null && body.containsKey("adminNote");
        String adminNote = null;
        if (setNote)
        {
            adminNote = trim(text(body.get("adminNote")), NOTE_MAX);
            patch.put("setAdminNote", true);
            patch.put("adminNote", adminNote);
        }

        // P5.89：角色（user / owner）也走这条改资料接口 —— 管理端「角色」列行内切换就调它
        boolean setRole = body != null && body.containsKey("role");
        String role = null;
        if (setRole)
        {
            role = requireRole(text(body.get("role")));
            // 「不能把最后一个 owner 降级」：唯一依据是库里 owner 的行数（不是前端传的标志）
            if (IAppRoleResolver.ROLE_USER.equals(role) && IAppRoleResolver.ROLE_OWNER.equals(roleOf(user))
                    && appUserMapper.countByRole(IAppRoleResolver.ROLE_OWNER) <= 1)
            {
                throw AppException.badRequest("不能把最后一个站长降级：请先把另一个账号设为站长，再降级这个账号");
            }
        }

        if (!setNickname && !setAvatar && !setNote && !setRole)
        {
            throw AppException.badRequest("没有要修改的字段（支持 nickname / avatar / adminNote / role）");
        }

        boolean sameNickname = !setNickname || Objects.equals(nickname, user.getNickname());
        boolean sameAvatar = !setAvatar || Objects.equals(avatar, emptyToNull(user.getAvatar()));
        boolean sameNote = !setNote || Objects.equals(adminNote, user.getAdminNote());
        boolean sameRole = !setRole || Objects.equals(role, roleOf(user));
        if (sameNickname && sameAvatar && sameNote && sameRole)
        {
            Map<String, Object> unchanged = adminView(user);
            unchanged.put("changed", false);
            return unchanged;
        }
        if (setRole && !sameRole)
        {
            appUserMapper.updateRole(id, role);
            // 角色缓存立刻失效：owner 的站端 full 权限不能等 30s 才生效
            appRoleResolver.invalidate(id);
        }
        if (setNickname || setAvatar || setNote)
        {
            appUserMapper.updateProfile(patch);
        }
        Map<String, Object> changed = adminView(appUserMapper.selectById(id));
        changed.put("changed", true);
        changed.put("updatedBy", operatorId);
        return changed;
    }

    @Override
    public Map<String, Object> resetPassword(Long id, String password, Long operatorId)
    {
        AppUser user = requireUser(id);
        String plain = text(password);
        boolean generated = false;
        if (plain == null)
        {
            plain = generatePassword();
            generated = true;
        }
        else
        {
            checkPasswordStrength(plain);
        }
        appUserMapper.updatePassword(id, passwordEncoder.encode(plain));
        // 旧密码立即失效的同时，旧会话也一起下线：否则「重置密码」对被踢下线前的人没有实际意义
        int revoked = appUserTokenMapper.revokeAllByUser(id);

        Map<String, Object> result = new LinkedHashMap<>();
        result.put("ok", true);
        result.put("id", id);
        result.put("username", user.getUsername());
        result.put("generated", generated);
        result.put("sessionsRevoked", revoked);
        // 只回传一次：不落库、不写日志；管理页展示后不再可见
        result.put("password", generated ? plain : null);
        result.put("updateTime", format(appUserMapper.selectById(id).getUpdatedAt()));
        result.put("updatedBy", operatorId);
        return result;
    }

    @Override
    public Map<String, Object> ban(Long id, String reason, Long operatorId)
    {
        AppUser user = requireUser(id);
        String reasonValue = trim(reason, REASON_MAX);
        boolean sameReason = reasonValue == null ? user.getBannedReason() == null : reasonValue.equals(user.getBannedReason());
        if (user.isBanned() && sameReason)
        {
            Map<String, Object> unchanged = adminView(user);
            unchanged.put("changed", false);
            return unchanged;
        }
        appUserMapper.updateBan(id, true, reasonValue, LocalDateTime.now());
        // 刻意**不**撤销会话：撤销会让 token 在校验阶段就变成 401「登录已过期」，
        // 把「你被封禁了：<原因>」这条信息吞掉。封禁统一由 AppUserGuard 在过滤器里回 403 + 原因。
        Map<String, Object> changed = adminView(appUserMapper.selectById(id));
        changed.put("changed", true);
        changed.put("updatedBy", operatorId);
        return changed;
    }

    @Override
    public Map<String, Object> unban(Long id, Long operatorId)
    {
        AppUser user = requireUser(id);
        if (!user.isBanned())
        {
            Map<String, Object> unchanged = adminView(user);
            unchanged.put("changed", false);
            return unchanged;
        }
        appUserMapper.updateBan(id, false, null, null);
        Map<String, Object> changed = adminView(appUserMapper.selectById(id));
        changed.put("changed", true);
        changed.put("updatedBy", operatorId);
        return changed;
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> delete(Long id, String confirm, Long operatorId)
    {
        // 防误删：必须显式带 confirm=1（或 true），否则不删
        String confirmValue = text(confirm);
        if (!"1".equals(confirmValue) && !"true".equalsIgnoreCase(confirmValue))
        {
            throw AppException.badRequest("删除需要二次确认：请带 ?confirm=1");
        }
        AppUser user = requireUser(id);
        if (operatorId != null && operatorId.equals(id))
        {
            throw AppException.badRequest("不能删除当前登录账号");
        }
        if (IAppRoleResolver.ROLE_OWNER.equals(roleOf(user))
                && appUserMapper.countByRole(IAppRoleResolver.ROLE_OWNER) <= 1)
        {
            throw AppException.badRequest("不能删除最后一个站长");
        }
        int tokens = appUserTokenMapper.deleteByUser(id);
        int identities = appUserIdentityMapper.deleteByUserId(id);
        appUserMapper.deleteById(id);
        // 同事务清理该账号在工具站的归属数据（登录态 owner_key = u:<id>），避免留下看不见也删不掉的孤儿行
        String ownerKey = "u:" + id;
        int userItems = jdbcTemplate.update("delete from tool_web_user_item where owner_key = ?", ownerKey);
        int tagBlocks = jdbcTemplate.update("delete from tool_web_tag_block where owner_key = ?", ownerKey);
        int downloads = jdbcTemplate.update("delete from tool_web_download where owner_key = ?", ownerKey);
        int subtitles = jdbcTemplate.update("delete from tool_web_subtitle where owner_key = ?", ownerKey);
        int toolFavorites = jdbcTemplate.update("delete from tool_favorite where owner_key = ?", ownerKey);
        int toolVisits = jdbcTemplate.update("delete from tool_visit where owner_key = ?", ownerKey);
        // 2027-01-01 工具可见权限：删账号时同步清掉工具白名单行，避免留下指向不存在用户的孤儿授权
        int toolGrants = jdbcTemplate.update("delete from tool_user_grant where user_id = ?", id);

        Map<String, Object> result = new LinkedHashMap<>();
        result.put("ok", true);
        result.put("id", id);
        // 返回里带被删除的用户名：事后对账 / 审计日志能直接看到删的是谁
        result.put("username", user.getUsername());
        result.put("nickname", user.getNickname());
        Map<String, Object> cascaded = new LinkedHashMap<>();
        cascaded.put("tokens", tokens);
        cascaded.put("identities", identities);
        cascaded.put("userItems", userItems);
        cascaded.put("tagBlocks", tagBlocks);
        cascaded.put("downloads", downloads);
        cascaded.put("subtitles", subtitles);
        cascaded.put("toolFavorites", toolFavorites);
        cascaded.put("toolVisits", toolVisits);
        cascaded.put("toolGrants", toolGrants);
        result.put("cascaded", cascaded);
        result.put("updatedBy", operatorId);
        return result;
    }

    @Override
    public Map<String, Object> batchBan(List<Long> ids, String reason, Long operatorId)
    {
        List<Long> idList = requireIds(ids);
        String reasonValue = trim(reason, REASON_MAX);
        List<Long> missing = new ArrayList<>();
        List<Long> unchanged = new ArrayList<>();
        int changed = 0;
        for (Long id : idList)
        {
            AppUser user = appUserMapper.selectById(id);
            if (user == null)
            {
                missing.add(id);
                continue;
            }
            if (user.isBanned())
            {
                unchanged.add(id);
                continue;
            }
            appUserMapper.updateBan(id, true, reasonValue, LocalDateTime.now());
            // 同 ban()：不撤销会话，封禁文案由 AppUserGuard 在过滤器里给出
            changed++;
        }
        return batchResult(idList.size(), changed, unchanged, missing);
    }

    @Override
    public Map<String, Object> batchUnban(List<Long> ids, Long operatorId)
    {
        List<Long> idList = requireIds(ids);
        List<Long> missing = new ArrayList<>();
        List<Long> unchanged = new ArrayList<>();
        int changed = 0;
        for (Long id : idList)
        {
            AppUser user = appUserMapper.selectById(id);
            if (user == null)
            {
                missing.add(id);
                continue;
            }
            if (!user.isBanned())
            {
                unchanged.add(id);
                continue;
            }
            appUserMapper.updateBan(id, false, null, null);
            changed++;
        }
        return batchResult(idList.size(), changed, unchanged, missing);
    }

    // ------------------------------------------------------------------ 内部

    private AppUser requireUser(Long id)
    {
        AppUser user = id == null ? null : appUserMapper.selectById(id);
        if (user == null)
        {
            throw new AppException(404, "账号不存在");
        }
        return user;
    }

    /** 批量接口共用：ids 非空 + 上限校验 */
    private static List<Long> requireIds(List<Long> ids)
    {
        if (ids == null || ids.isEmpty())
        {
            throw AppException.badRequest("ids 不能为空");
        }
        if (ids.size() > SIZE_MAX)
        {
            throw AppException.badRequest("一次最多处理 " + SIZE_MAX + " 个账号");
        }
        List<Long> idList = new ArrayList<>();
        for (Long id : ids)
        {
            if (id != null)
            {
                idList.add(id);
            }
        }
        if (idList.isEmpty())
        {
            throw AppException.badRequest("ids 不能为空");
        }
        return idList;
    }

    private static Map<String, Object> batchResult(int requested, int changed, List<Long> unchanged, List<Long> missing)
    {
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("ok", true);
        result.put("requested", requested);
        result.put("changed", changed);
        result.put("unchanged", unchanged);
        result.put("missing", missing);
        return result;
    }

    /** query 参数里的 status：空 = 全部；approved 表示「正常」（不含已封禁）；banned 表示「已封禁」 */
    private static String normalizeFilterStatus(String status)
    {
        String value = trim(status, 16);
        if (value == null)
        {
            return null;
        }
        if (AppUserGuard.FILTER_BANNED.equals(value))
        {
            return AppUserGuard.FILTER_BANNED;
        }
        if (!AppUserGuard.isKnownStatus(value))
        {
            throw AppException.badRequest("status 只能是 pending / approved / rejected / banned");
        }
        return value;
    }

    /** 「正常」= 审核通过且未封禁；「已封禁」= banned=1（与审核态无关，两者都不重叠） */
    private static Integer bannedParamOf(String statusFilter)
    {
        if (AppUserGuard.FILTER_BANNED.equals(statusFilter))
        {
            return 1;
        }
        if (AppUserGuard.STATUS_APPROVED.equals(statusFilter))
        {
            return 0;
        }
        return null;
    }

    /** 角色值域校验（P5.89）：只接受 user / owner，其它一律 400 */
    private static String requireRole(String role)
    {
        if (role == null)
        {
            throw AppException.badRequest("role 只能是 user / owner");
        }
        String clean = role.trim().toLowerCase();
        if (!IAppRoleResolver.ROLE_USER.equals(clean) && !IAppRoleResolver.ROLE_OWNER.equals(clean))
        {
            throw AppException.badRequest("role 只能是 user / owner，本次: " + role);
        }
        return clean;
    }

    private static String requireStatus(String status)
    {
        String value = trim(status, 16);
        if (value == null || !AppUserGuard.isKnownStatus(value))
        {
            throw AppException.badRequest("status 只能是 pending / approved / rejected");
        }
        return value;
    }

    /** 管理端视图：给管理看管理需要的字段；绝不带 passwordHash */
    static Map<String, Object> adminView(AppUser user)
    {
        Map<String, Object> view = new LinkedHashMap<>();
        view.put("id", user.getId());
        view.put("username", user.getUsername());
        view.put("nickname", user.getNickname());
        // 列表「用户」列要显示头像（上传控件保存的是 /profile/upload/... 短路径，不是旧 base64）
        view.put("avatar", user.getAvatar());
        view.put("status", user.getStatus());
        view.put("statusText", statusText(user.getStatus()));
        // P5.89：两档角色（user 普通用户 / owner 站长）—— 管理端列表「角色」列与行内切换读它
        view.put("role", roleOf(user));
        view.put("roleText", roleText(roleOf(user)));
        // P6.26：可见内容上限（owner 不受限，前端据此禁用下拉）
        view.put("maxRating", user.getMaxRating());
        view.put("banned", user.isBanned());
        view.put("bannedReason", user.getBannedReason());
        view.put("bannedAt", format(user.getBannedAt()));
        // 徽标文案的唯一来源：封禁优先于审核态（与 AppUserGuard 的拦截口径一致）
        view.put("badgeText", user.isBanned() ? "已封禁" : statusText(user.getStatus()));
        view.put("inviteCode", user.getInviteCode());
        view.put("registerIp", user.getRegisterIp());
        view.put("createdAt", format(user.getCreatedAt()));
        view.put("lastLoginAt", format(user.getLastLoginAt()));
        // 别名：接口契约里叫 lastLoginTime，库里列名叫 last_login_at（同一份数据，两个键都给，避免前端猜）
        view.put("lastLoginTime", format(user.getLastLoginAt()));
        view.put("updateTime", format(user.getUpdatedAt()));
        view.put("reviewNote", user.getReviewNote());
        view.put("adminNote", user.getAdminNote());
        view.put("reviewedAt", format(user.getReviewedAt()));
        view.put("reviewedBy", user.getReviewedBy());
        view.put("hasPassword", user.getPasswordHash() != null && !user.getPasswordHash().isEmpty());
        return view;
    }

    /** 审核人信息：sys_user + sys_role + sys_dept；找不到时返回 null（前端按 reviewedBy 兜底） */
    private Map<String, Object> loadReviewer(Long reviewedBy)
    {
        if (reviewedBy == null)
        {
            return null;
        }
        List<Map<String, Object>> users = jdbcTemplate.queryForList(
                "select u.user_id as id, u.user_name as user_name, u.nick_name as nick_name, u.avatar as avatar, "
                        + "d.dept_name as dept_name from sys_user u "
                        + "left join sys_dept d on d.dept_id = u.dept_id where u.user_id = ?",
                reviewedBy);
        if (users.isEmpty())
        {
            return null;
        }
        Map<String, Object> row = users.get(0);
        List<String> roleNames = jdbcTemplate.queryForList(
                "select r.role_name from sys_user_role ur join sys_role r on r.role_id = ur.role_id "
                        + "where ur.user_id = ? order by r.role_sort asc, r.role_id asc",
                String.class, reviewedBy);
        Map<String, Object> reviewer = new LinkedHashMap<>();
        reviewer.put("id", toLong(row.get("id")));
        reviewer.put("userName", row.get("user_name"));
        reviewer.put("nickName", row.get("nick_name"));
        reviewer.put("avatar", row.get("avatar"));
        reviewer.put("roleNames", roleNames);
        reviewer.put("roleText", String.join("、", roleNames));
        reviewer.put("deptName", row.get("dept_name"));
        return reviewer;
    }

    /**
     * 用户列表 / 详情共用的工具可见权限摘要（一次查工具汇总 + 一次查本页用户的专属授权，避免逐行 N+1）。
     * 站长：totalCount 即全部可用工具数；普通用户：公开/登录可见计数 + visibility=2 的专属授权明细（含过期）。
     */
    private Map<Long, Map<String, Object>> buildToolAccess(List<AppUser> users)
    {
        Map<Long, Map<String, Object>> result = new HashMap<>();
        if (users == null || users.isEmpty())
        {
            return result;
        }
        long totalCount = 0L;
        long publicCount = 0L;
        long loginCount = 0L;
        long grantCount = 0L;
        try
        {
            Map<String, Object> summary = jdbcTemplate.queryForMap(
                    "select count(*) as total_count, "
                            + "ifnull(sum(case when visibility is null or visibility = '' or visibility = '0' then 1 else 0 end), 0) as public_count, "
                            + "ifnull(sum(case when visibility = '1' then 1 else 0 end), 0) as login_count, "
                            + "ifnull(sum(case when visibility = '2' then 1 else 0 end), 0) as grant_count "
                            + "from tool_info where status = '0'");
            totalCount = toLong(summary.get("total_count"));
            publicCount = toLong(summary.get("public_count"));
            loginCount = toLong(summary.get("login_count"));
            grantCount = toLong(summary.get("grant_count"));
        }
        catch (RuntimeException e)
        {
            log.warn("查询工具可见权限汇总失败，列表按 0 兜底: {}", e.toString());
        }

        List<Long> userIds = new ArrayList<>();
        for (AppUser user : users)
        {
            if (user != null && user.getId() != null)
            {
                userIds.add(user.getId());
            }
        }
        Map<Long, List<Map<String, Object>>> specificByUser = new HashMap<>();
        if (!userIds.isEmpty())
        {
            try
            {
                StringBuilder placeholders = new StringBuilder();
                for (int i = 0; i < userIds.size(); i++)
                {
                    if (i > 0)
                    {
                        placeholders.append(',');
                    }
                    placeholders.append('?');
                }
                List<Object> args = new ArrayList<>(userIds);
                List<Map<String, Object>> grantRows = jdbcTemplate.queryForList(
                        "select g.user_id as user_id, t.id as tool_id, t.tool_name as tool_name, "
                                + "t.tool_route as tool_route, date_format(g.expire_at, '%Y-%m-%d %H:%i:%s') as expire_at, "
                                + "case when g.expire_at is not null and g.expire_at <= now() then 1 else 0 end as expired "
                                + "from tool_user_grant g inner join tool_info t on t.id = g.tool_id "
                                + "where g.user_id in (" + placeholders + ") and t.visibility = '2' and t.status = '0' "
                                + "order by t.sort asc, g.id asc",
                        args.toArray());
                for (Map<String, Object> row : grantRows)
                {
                    Long uid = toLong(row.get("user_id"));
                    if (uid == null)
                    {
                        continue;
                    }
                    Map<String, Object> item = new LinkedHashMap<>();
                    item.put("toolId", toLong(row.get("tool_id")));
                    item.put("toolName", row.get("tool_name"));
                    item.put("toolRoute", row.get("tool_route"));
                    item.put("expireAt", row.get("expire_at"));
                    item.put("expired", toFlag(row.get("expired")));
                    specificByUser.computeIfAbsent(uid, k -> new ArrayList<>()).add(item);
                }
            }
            catch (RuntimeException e)
            {
                log.warn("查询用户专属工具授权失败，按空明细兜底: {}", e.toString());
            }
        }

        for (AppUser user : users)
        {
            if (user == null || user.getId() == null)
            {
                continue;
            }
            boolean owner = IAppRoleResolver.ROLE_OWNER.equals(roleOf(user));
            Map<String, Object> access = new LinkedHashMap<>();
            access.put("owner", owner);
            access.put("totalCount", totalCount);
            access.put("publicCount", publicCount);
            access.put("loginCount", loginCount);
            access.put("grantCount", grantCount);
            List<Map<String, Object>> specific = owner
                    ? new ArrayList<Map<String, Object>>()
                    : specificByUser.getOrDefault(user.getId(), new ArrayList<Map<String, Object>>());
            access.put("specific", specific);
            result.put(user.getId(), access);
        }
        return result;
    }

    private static long toLong(Object value)
    {
        if (value instanceof Number)
        {
            return ((Number) value).longValue();
        }
        if (value == null)
        {
            return 0L;
        }
        try
        {
            return Long.parseLong(String.valueOf(value).trim());
        }
        catch (NumberFormatException e)
        {
            return 0L;
        }
    }

    private static boolean toFlag(Object value)
    {
        if (value instanceof Boolean)
        {
            return (Boolean) value;
        }
        if (value instanceof Number)
        {
            return ((Number) value).intValue() != 0;
        }
        if (value == null)
        {
            return false;
        }
        String text = String.valueOf(value).trim();
        return "1".equals(text) || "true".equalsIgnoreCase(text);
    }

    /** 角色归一化（P5.89）：空 / 脏值一律普通用户 */
    static String roleOf(AppUser user)
    {
        if (user == null || user.getRole() == null)
        {
            return IAppRoleResolver.ROLE_USER;
        }
        String clean = user.getRole().trim().toLowerCase();
        return IAppRoleResolver.ROLE_OWNER.equals(clean) ? IAppRoleResolver.ROLE_OWNER
                : IAppRoleResolver.ROLE_USER;
    }

    /** 角色文案（管理端表格「角色」列） */
    static String roleText(String role)
    {
        return IAppRoleResolver.ROLE_OWNER.equals(role) ? "站长" : "普通用户";
    }

    static String statusText(String status)
    {
        if (AppUserGuard.STATUS_PENDING.equals(status))
        {
            return "待审核";
        }
        if (AppUserGuard.STATUS_REJECTED.equals(status))
        {
            return "已拒绝";
        }
        if (AppUserGuard.STATUS_APPROVED.equals(status))
        {
            return "正常";
        }
        return "未知";
    }

    private static long count(Map<String, Object> row, String key)
    {
        Object value = row == null ? null : row.get(key);
        return value instanceof Number ? ((Number) value).longValue() : 0L;
    }

    private static String generatePassword()
    {
        while (true)
        {
            StringBuilder sb = new StringBuilder(PASSWORD_GENERATED_LEN);
            for (int i = 0; i < PASSWORD_GENERATED_LEN; i++)
            {
                sb.append(PASSWORD_CHARS.charAt(RANDOM.nextInt(PASSWORD_CHARS.length())));
            }
            String password = sb.toString();
            boolean letter = false;
            boolean digit = false;
            for (int i = 0; i < password.length(); i++)
            {
                char c = password.charAt(i);
                letter |= Character.isLetter(c);
                digit |= Character.isDigit(c);
            }
            if (letter && digit)
            {
                return password;
            }
        }
    }

    /** 与 AppAuthServiceImpl 同口径：8~64 位且必须同时含字母与数字 */
    private static void checkPasswordStrength(String password)
    {
        if (password.length() < PASSWORD_MIN || password.length() > PASSWORD_MAX)
        {
            throw AppException.badRequest("密码长度必须是 " + PASSWORD_MIN + "~" + PASSWORD_MAX + " 位");
        }
        boolean letter = false;
        boolean digit = false;
        for (int i = 0; i < password.length(); i++)
        {
            char c = password.charAt(i);
            letter |= Character.isLetter(c);
            digit |= Character.isDigit(c);
        }
        if (!letter || !digit)
        {
            throw AppException.badRequest("密码必须同时包含字母和数字");
        }
    }

    private static String emptyToNull(String value)
    {
        return value == null || value.isEmpty() ? null : value;
    }

    private static String format(LocalDateTime value)
    {
        return value == null ? null : value.format(DATE_TIME);
    }

    private static String text(Object value)
    {
        if (value == null)
        {
            return null;
        }
        return String.valueOf(value);
    }

    private static String trim(String value, int max)
    {
        if (value == null)
        {
            return null;
        }
        String trimmed = value.trim();
        if (trimmed.isEmpty())
        {
            return null;
        }
        return trimmed.length() <= max ? trimmed : trimmed.substring(0, max);
    }
    @Override
    public Map<String, Object> updateMaxRating(Long id, String maxRating, Long operatorId)
    {
        if (id == null)
        {
            throw AppException.badRequest("缺少账号 id");
        }
        String value = maxRating == null ? "" : maxRating.trim().toLowerCase(java.util.Locale.ROOT);
        if (!"general".equals(value) && !"guidance".equals(value) && !"restricted".equals(value))
        {
            throw AppException.badRequest("maxRating 只能是 general / guidance / restricted");
        }
        AppUser user = appUserMapper.selectById(id);
        if (user == null)
        {
            throw new AppException(404, "账号不存在: " + id);
        }
        appUserMapper.updateMaxRating(id, value);
        Map<String, Object> view = adminView(appUserMapper.selectById(id));
        view.put("changed", true);
        return view;
    }
}
