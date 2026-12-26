package com.qtools.app.service.impl;

import java.time.LocalDateTime;
import java.time.format.DateTimeFormatter;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.regex.Pattern;
import jakarta.servlet.http.HttpServletRequest;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.dao.DuplicateKeyException;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.security.crypto.bcrypt.BCryptPasswordEncoder;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;
import com.qtools.app.config.AppProperties;
import com.qtools.app.domain.AppUser;
import com.qtools.app.domain.AppUserIdentity;
import com.qtools.app.domain.AppUserToken;
import com.qtools.app.domain.AppVerifyCode;
import com.qtools.app.exception.AppException;
import com.qtools.app.mapper.AppUserIdentityMapper;
import com.qtools.app.mapper.AppUserMapper;
import com.qtools.app.mapper.AppUserTokenMapper;
import com.qtools.app.mapper.AppVerifyCodeMapper;
import com.qtools.app.security.AppJwtService;
import com.qtools.app.security.AppUserGuard;
import com.qtools.app.security.ClientIpResolver;
import com.qtools.app.security.LoginAttemptGuard;
import com.qtools.app.service.IAppAuthService;
import com.qtools.common.security.IAppRoleResolver;

/**
 * 用户端账号 业务实现
 *
 * <p>密码哈希用 {@code org.springframework.security.crypto.bcrypt.BCryptPasswordEncoder}（cost=10，
 * 与 app_schema.sql 的注释一致）：spring-security-crypto 由 qtools-common 的
 * spring-boot-starter-security 传递提供，不新增依赖。</p>
 *
 * <p>刻意不复用若依的 {@code SysLoginService} / {@code TokenService} / {@code user.password.*}：
 * 后台与用户端是两套身份体系（表、密钥、过滤器、限流全部独立）。</p>
 *
 * @author qtools
 */
@Service
public class AppAuthServiceImpl implements IAppAuthService
{
    private static final Logger log = LoggerFactory.getLogger(AppAuthServiceImpl.class);

    /** 用户名：3-32 位字母、数字、下划线 */
    private static final Pattern USERNAME_PATTERN = Pattern.compile("^[A-Za-z0-9_]{3,32}$");

    private static final Pattern LETTER_PATTERN = Pattern.compile("[A-Za-z]");

    private static final Pattern DIGIT_PATTERN = Pattern.compile("[0-9]");

    private static final Pattern EMAIL_PATTERN = Pattern.compile("^[^@\\s]+@[^@\\s]+\\.[A-Za-z]{2,}$");

    private static final Pattern PHONE_PATTERN = Pattern.compile("^1[3-9]\\d{9}$");

    /** 设备归属键（匿名设备 UUID/随机串）；冒号开头（如 u:20）不属于可认领范围 */
    private static final Pattern DEVICE_OWNER_PATTERN = Pattern.compile("^[A-Za-z0-9._-]{4,64}$");

    private static final int PASSWORD_MIN = 8;

    /** BCrypt 只取前 72 字节，超长直接拒绝而不是悄悄截断 */
    private static final int PASSWORD_MAX = 64;

    private static final int NICKNAME_MAX = 64;

    private static final int IDENTIFIER_MAX = 128;

    private static final int USER_AGENT_MAX = 255;

    private static final int VERIFY_CODE_MAX_ATTEMPTS = 5;

    private static final DateTimeFormatter DATE_TIME = DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm:ss");

    /** 统一失败文案：不区分「用户不存在」与「密码错误」，避免枚举账号 */
    private static final String LOGIN_FAILED = "用户名或密码错误";

    /** 注册成功但待审核的提示（前端原样显示） */
    private static final String REGISTER_PENDING_MESSAGE = "注册成功，等待站长审核";

    /** cost=10，与 app_user.password_hash 的列注释一致 */
    private final BCryptPasswordEncoder passwordEncoder = new BCryptPasswordEncoder(10);

    @Autowired
    private AppProperties properties;

    @Autowired
    private AppUserMapper appUserMapper;

    @Autowired
    private AppUserIdentityMapper appUserIdentityMapper;

    @Autowired
    private AppUserTokenMapper appUserTokenMapper;

    @Autowired
    private AppVerifyCodeMapper appVerifyCodeMapper;

    @Autowired
    private AppJwtService appJwtService;

    @Autowired
    private LoginAttemptGuard loginAttemptGuard;

    /** 审核状态判定（P5.79）：注册写 pending、登录拦 pending/rejected 都走它，口径只一处 */
    @Autowired
    private AppUserGuard appUserGuard;

    /** 真实客户端 IP：只信任受信代理追加的 X-Forwarded-For，不信任客户端自造头 */
    @Autowired
    private ClientIpResolver clientIpResolver;

    /** 仅用于认领匿名设备数据时的跨表合并（tool_web_user_item 等属于工具站表，无 app 模块 mapper） */
    @Autowired
    private JdbcTemplate jdbcTemplate;

    // ------------------------------------------------------------------ 注册

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> register(Map<String, Object> body, HttpServletRequest request)
    {
        String username = text(body.get("username"));
        String password = text(body.get("password"));
        String nickname = text(body.get("nickname"));
        // 2026-11-30：注册不再需要邀请码（开放注册）；老客户端即使带了 inviteCode 也忽略

        // 预留通道：现在一律 501，避免"提交了邮箱看起来成功、其实没绑上"
        if (text(body.get("email")) != null || text(body.get("phone")) != null)
        {
            throw AppException.notImplemented("邮箱/手机号注册尚未启用，请使用用户名注册");
        }
        String ip = clientIpResolver.resolve(request);
        if (loginAttemptGuard.isRegistrationBlocked(ip))
        {
            throw AppException.tooManyRequests("注册过于频繁，请稍后再试");
        }
        if (username == null || !USERNAME_PATTERN.matcher(username).matches())
        {
            throw AppException.badRequest("用户名需为 3-32 位字母、数字或下划线");
        }
        checkPasswordStrength(password);
        if (nickname == null)
        {
            nickname = username;
        }
        else if (nickname.length() > NICKNAME_MAX)
        {
            throw AppException.badRequest("昵称最长 " + NICKNAME_MAX + " 个字符");
        }

        if (appUserMapper.selectByUsername(username) != null)
        {
            throw AppException.conflict("用户名已存在");
        }

        AppUser user = new AppUser();
        user.setUsername(username);
        user.setNickname(nickname);
        user.setPasswordHash(passwordEncoder.encode(password));
        // P5.79：注册一律先进待审核队列（邀请码已于 2026-11-30 取消，不再作为放行条件）
        user.setStatus(AppUserGuard.STATUS_PENDING);
        user.setRegisterIp(trim(ip, 64));
        try
        {
            appUserMapper.insert(user);
        }
        catch (DuplicateKeyException e)
        {
            // 并发注册同名：唯一键兜底
            throw AppException.conflict("用户名已存在");
        }

        AppUserIdentity identity = new AppUserIdentity();
        identity.setUserId(user.getId());
        identity.setType(AppUserIdentity.TYPE_USERNAME);
        identity.setIdentifier(username);
        identity.setVerified(1);
        appUserIdentityMapper.insert(identity);
        loginAttemptGuard.recordRegistration(ip);

        log.info("用户端注册成功（待审核） userId={} username={} ip={}", user.getId(), username,
                user.getRegisterIp());

        // 注册成功**不发 token**：账号还没通过审核，任何登录态都不该被创建（前端据此提示等待审核）
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("user", userView(user));
        result.put("pending", true);
        result.put("message", REGISTER_PENDING_MESSAGE);
        return result;
    }

    // ------------------------------------------------------------------ 登录

    @Override
    public Map<String, Object> login(Map<String, Object> body, HttpServletRequest request)
    {
        String identifier = text(body.get("identifier"));
        String password = text(body.get("password"));
        if (identifier == null || password == null)
        {
            throw AppException.badRequest("用户名和密码不能为空");
        }
        if (identifier.length() > IDENTIFIER_MAX || password.length() > PASSWORD_MAX)
        {
            throw AppException.badRequest("用户名或密码不合法");
        }
        String ip = clientIpResolver.resolve(request);
        if (loginAttemptGuard.isBlocked(ip, identifier))
        {
            throw AppException.tooManyRequests("登录失败次数过多，请稍后再试");
        }
        if (!properties.getLogin().isPassword())
        {
            throw AppException.notImplemented("密码登录未启用");
        }

        AppUser user = appUserMapper.selectByUsername(identifier);
        if (user == null)
        {
            // 依次尝试 email / phone 身份；对应开关关闭时视作登录失败（不泄露该标识是否被绑定）
            AppUser byEmail = appUserMapper.selectByIdentity(AppUserIdentity.TYPE_EMAIL, identifier);
            if (byEmail != null && properties.getLogin().isEmailPassword())
            {
                user = byEmail;
            }
            else if (byEmail == null)
            {
                AppUser byPhone = appUserMapper.selectByIdentity(AppUserIdentity.TYPE_PHONE, identifier);
                if (byPhone != null && properties.getLogin().isPhoneCode())
                {
                    user = byPhone;
                }
            }
        }
        if (user == null || user.getPasswordHash() == null
                || !passwordEncoder.matches(password, user.getPasswordHash()))
        {
            loginAttemptGuard.recordFailure(ip, identifier);
            log.warn("用户端登录失败 identifier={} ip={}", identifier, ip);
            throw AppException.unauthorized(LOGIN_FAILED);
        }
        // P5.79：密码正确之后才看审核状态——顺序不能反，否则等于向未持密码的人泄露账号状态
        String blocked = appUserGuard.blockReason(user);
        if (blocked != null)
        {
            // 不算一次「密码错误」：密码是对的，只是账号没过审核。记失败会让待审核用户
            // 反复尝试后被 429「登录失败次数过多」盖住真正的「待审核」文案。
            loginAttemptGuard.reset(ip, identifier);
            log.info("用户端登录被审核状态拒绝 userId={} status={} ip={}", user.getId(), user.getStatus(), ip);
            throw new AppException(403, blocked);
        }

        AppJwtService.Issued issued = appJwtService.issue(user.getId());
        AppUserToken token = new AppUserToken();
        token.setUserId(user.getId());
        token.setTokenId(issued.getJti());
        token.setUserAgent(trim(request.getHeader("User-Agent"), USER_AGENT_MAX));
        token.setIp(trim(ip, 64));
        token.setExpiresAt(issued.getExpiresAt());
        appUserTokenMapper.insert(token);
        appUserMapper.updateLastLogin(user.getId());
        loginAttemptGuard.reset(ip, identifier);

        log.info("用户端登录成功 userId={} username={} ip={}", user.getId(), user.getUsername(), ip);

        Map<String, Object> result = new LinkedHashMap<>();
        result.put("token", issued.getToken());
        result.put("expiresIn", issued.getExpiresInSeconds());
        result.put("user", userView(user));
        return result;
    }

    // ------------------------------------------------------------------ 登出

    @Override
    public Map<String, Object> logout(Long userId, String jti)
    {
        int revoked = appUserTokenMapper.revoke(jti);
        log.info("用户端登出 userId={} revoked={}", userId, revoked);
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("ok", true);
        return result;
    }

    // ------------------------------------------------------------------ 当前用户

    @Override
    public Map<String, Object> me(Long userId)
    {
        AppUser user = appUserMapper.selectById(userId);
        if (user == null)
        {
            throw AppException.unauthorized("账号不存在或已停用");
        }
        List<Map<String, Object>> identities = new ArrayList<>();
        for (AppUserIdentity identity : appUserIdentityMapper.selectByUserId(userId))
        {
            Map<String, Object> row = new LinkedHashMap<>();
            row.put("type", identity.getType());
            row.put("identifier", identity.getIdentifier());
            row.put("verified", identity.getVerified() != null && identity.getVerified() == 1);
            identities.add(row);
        }

        Map<String, Object> result = new LinkedHashMap<>();
        result.put("id", user.getId());
        result.put("username", user.getUsername());
        result.put("nickname", user.getNickname());
        result.put("avatar", user.getAvatar());
        // P5.89：两档角色（user / owner）—— 用户端据它决定「管理后台」入口是否渲染
        result.put("role", roleOf(user));
        result.put("identities", identities);
        result.put("createdAt", format(user.getCreatedAt()));
        result.put("lastLoginAt", format(user.getLastLoginAt()));
        return result;
    }

    // ------------------------------------------------------------------ 个人资料 / 修改密码 / 认领设备数据

    @Override
    public Map<String, Object> updateProfile(Long userId, Map<String, Object> body)
    {
        AppUser user = appUserMapper.selectById(userId);
        if (user == null)
        {
            throw AppException.unauthorized("账号不存在或已停用");
        }
        String nickname = text(body.get("nickname"));
        if (nickname == null)
        {
            throw AppException.badRequest("昵称不能为空");
        }
        if (nickname.length() > NICKNAME_MAX)
        {
            throw AppException.badRequest("昵称最长 " + NICKNAME_MAX + " 个字符");
        }
        Map<String, Object> patch = new LinkedHashMap<>();
        patch.put("id", userId);
        patch.put("setNickname", true);
        patch.put("nickname", nickname);
        appUserMapper.updateProfile(patch);
        log.info("用户端修改昵称 userId={}", userId);
        return me(userId);
    }

    @Override
    public Map<String, Object> changePassword(Long userId, String jti, Map<String, Object> body)
    {
        String oldPassword = text(body.get("oldPassword"));
        String newPassword = text(body.get("newPassword"));
        if (oldPassword == null || newPassword == null)
        {
            throw AppException.badRequest("当前密码和新密码不能为空");
        }
        AppUser user = appUserMapper.selectById(userId);
        if (user == null)
        {
            throw AppException.unauthorized("账号不存在或已停用");
        }
        if (user.getPasswordHash() == null || !passwordEncoder.matches(oldPassword, user.getPasswordHash()))
        {
            throw AppException.badRequest("当前密码不正确");
        }
        if (oldPassword.equals(newPassword))
        {
            throw AppException.badRequest("新密码不能与当前密码相同");
        }
        checkPasswordStrength(newPassword);
        appUserMapper.updatePassword(userId, passwordEncoder.encode(newPassword));
        int revoked = appUserTokenMapper.revokeOthersByUser(userId, jti);
        log.info("用户端修改密码 userId={} 撤销其它会话={}", userId, revoked);
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("ok", true);
        result.put("sessionsRevoked", revoked);
        return result;
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> claim(Long userId, String ownerKey)
    {
        String device = trim(ownerKey, 256);
        if (device == null || !DEVICE_OWNER_PATTERN.matcher(device).matches())
        {
            throw AppException.badRequest("设备标识不合法");
        }
        String target = "u:" + userId;
        int userItems = jdbcTemplate.update(
                "insert ignore into tool_web_user_item (owner_key, post_id, kind, created_at) "
                        + "select ?, post_id, kind, created_at from tool_web_user_item where owner_key = ?",
                target, device);
        jdbcTemplate.update("delete from tool_web_user_item where owner_key = ?", device);

        int tagBlocks = jdbcTemplate.update(
                "insert ignore into tool_web_tag_block (owner_key, tag, created_at) "
                        + "select ?, tag, created_at from tool_web_tag_block where owner_key = ?",
                target, device);
        jdbcTemplate.update("delete from tool_web_tag_block where owner_key = ?", device);

        int downloads = jdbcTemplate.update("update tool_web_download set owner_key = ? where owner_key = ?", target,
                device);
        int subtitles = jdbcTemplate.update("update tool_web_subtitle set owner_key = ? where owner_key = ?", target,
                device);
        int toolFavorites = jdbcTemplate.update(
                "insert ignore into tool_favorite (owner_key, tool_id, created_at) "
                        + "select ?, tool_id, created_at from tool_favorite where owner_key = ?",
                target, device);
        jdbcTemplate.update("delete from tool_favorite where owner_key = ?", device);
        int toolVisits = jdbcTemplate.update("update tool_visit set owner_key = ? where owner_key = ?", target, device);
        log.info("用户端认领设备数据 userId={} 合并 收藏/浏览={} 标签屏蔽={} 下载={} 字幕={} 工具收藏={} 工具访问={}",
                userId, userItems, tagBlocks, downloads, subtitles, toolFavorites, toolVisits);

        Map<String, Object> merged = new LinkedHashMap<>();
        merged.put("userItems", userItems);
        merged.put("tagBlocks", tagBlocks);
        merged.put("downloads", downloads);
        merged.put("subtitles", subtitles);
        merged.put("toolFavorites", toolFavorites);
        merged.put("toolVisits", toolVisits);
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("claimed", true);
        result.put("ownerKey", target);
        result.put("userId", userId);
        result.put("merged", merged);
        return result;
    }

    /** 角色归一化（P5.89）：空 / 脏值一律普通用户，与 IAppRoleResolver 同一口径 */
    private static String roleOf(AppUser user)
    {
        if (user == null || user.getRole() == null)
        {
            return IAppRoleResolver.ROLE_USER;
        }
        String clean = user.getRole().trim().toLowerCase();
        return IAppRoleResolver.ROLE_OWNER.equals(clean) ? IAppRoleResolver.ROLE_OWNER
                : IAppRoleResolver.ROLE_USER;
    }

    // ------------------------------------------------------------------ 绑定 / 验证码

    @Override
    public Map<String, Object> bind(Long userId, String type, Map<String, Object> body)
    {
        if (!properties.getCode().isEnabled())
        {
            throw AppException.notImplemented("验证码通道未启用");
        }
        boolean email = AppUserIdentity.TYPE_EMAIL.equals(type);
        String channel = email ? AppVerifyCode.CHANNEL_EMAIL : AppVerifyCode.CHANNEL_SMS;
        String identifier = text(body.get("identifier"));
        String code = text(body.get("code"));
        if (identifier == null || !(email ? EMAIL_PATTERN : PHONE_PATTERN).matcher(identifier).matches())
        {
            throw AppException.badRequest(email ? "邮箱格式不正确" : "手机号格式不正确");
        }
        if (code == null)
        {
            throw AppException.badRequest("验证码不能为空");
        }
        AppVerifyCode verifyCode = appVerifyCodeMapper.selectLatest(channel, identifier,
                AppVerifyCode.PURPOSE_BIND);
        if (verifyCode == null || verifyCode.getExpiresAt() == null
                || verifyCode.getExpiresAt().isBefore(LocalDateTime.now())
                || (verifyCode.getAttempts() != null && verifyCode.getAttempts() >= VERIFY_CODE_MAX_ATTEMPTS)
                || !passwordEncoder.matches(code, verifyCode.getCodeHash()))
        {
            if (verifyCode != null)
            {
                appVerifyCodeMapper.increaseAttempts(verifyCode.getId());
            }
            throw AppException.badRequest("验证码无效或已过期");
        }
        appVerifyCodeMapper.markUsed(verifyCode.getId());

        AppUserIdentity identity = new AppUserIdentity();
        identity.setUserId(userId);
        identity.setType(type);
        identity.setIdentifier(identifier);
        identity.setVerified(1);
        try
        {
            appUserIdentityMapper.insert(identity);
        }
        catch (DuplicateKeyException e)
        {
            throw AppException.conflict(email ? "该邮箱已被其他账号绑定" : "该手机号已被其他账号绑定");
        }
        log.info("用户端绑定身份成功 userId={} type={}", userId, type);

        Map<String, Object> result = new LinkedHashMap<>();
        result.put("ok", true);
        result.put("type", type);
        result.put("identifier", identifier);
        return result;
    }

    @Override
    public Map<String, Object> sendCode(Map<String, Object> body)
    {
        if (!properties.getCode().isEnabled())
        {
            throw AppException.notImplemented("验证码通道未启用");
        }
        // 开关打开但还没有短信/邮件服务商：M6 接。
        log.warn("验证码通道已开启但尚未接入服务商，/api/app/auth/code 仍返回 501");
        throw AppException.notImplemented("验证码通道已开启但尚未接入服务商（M6）");
    }

    // ------------------------------------------------------------------ 内部工具

    /** 密码策略：≥8 位且同时包含字母和数字 */
    private static void checkPasswordStrength(String password)
    {
        if (password == null || password.length() < PASSWORD_MIN)
        {
            throw AppException.badRequest("密码至少 " + PASSWORD_MIN + " 位");
        }
        if (password.length() > PASSWORD_MAX)
        {
            throw AppException.badRequest("密码最长 " + PASSWORD_MAX + " 位");
        }
        if (!LETTER_PATTERN.matcher(password).find() || !DIGIT_PATTERN.matcher(password).find())
        {
            throw AppException.badRequest("密码需同时包含字母和数字");
        }
    }

    /** 对外的用户视图：绝不包含 passwordHash / registerIp / status */
    static Map<String, Object> userView(AppUser user)
    {
        Map<String, Object> view = new LinkedHashMap<>();
        view.put("id", user.getId());
        view.put("username", user.getUsername());
        view.put("nickname", user.getNickname());
        view.put("avatar", user.getAvatar());
        // P5.89：登录 / 注册回包直接带 role —— 前端（侧栏「管理后台」入口）收到即可用，
        // 不必再等一次 GET /api/app/me
        view.put("role", roleOf(user));
        return view;
    }

    private static String format(LocalDateTime value)
    {
        return value == null ? null : value.format(DATE_TIME);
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

    /** 去空白；空串视为未提供 */
    private static String text(Object value)
    {
        if (value == null)
        {
            return null;
        }
        String trimmed = String.valueOf(value).trim();
        return trimmed.isEmpty() ? null : trimmed;
    }
}
