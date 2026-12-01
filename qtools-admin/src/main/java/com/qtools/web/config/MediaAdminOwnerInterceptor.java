package com.qtools.web.config;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.Set;

import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletResponse;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.ObjectProvider;
import org.springframework.http.HttpMethod;
import org.springframework.http.MediaType;
import org.springframework.security.authentication.UsernamePasswordAuthenticationToken;
import org.springframework.security.core.Authentication;
import org.springframework.security.core.context.SecurityContextHolder;
import org.springframework.security.web.authentication.WebAuthenticationDetailsSource;
import org.springframework.web.servlet.HandlerInterceptor;

import com.qtools.common.core.domain.entity.SysUser;
import com.qtools.common.core.domain.model.LoginUser;
import com.qtools.common.security.AppUserProfile;
import com.qtools.common.security.IAppTokenVerifier;

/**
 * {@code /api/media/admin/**} 的站长认证桥（自托管口径，P7.x）
 *
 * <p>【临时脚手架，随 Java 后端一起删除】这里只做「让 v2 页面可测」的最小认证适配，
 * 不得在此文件或其配置里叠加业务规则；Go 单文件版用自己的鉴权后整段删除。
 *
 * <p>为什么需要：这批接口原本只认若依后台 token（{@code @PreAuthorize("@ss.hasPermi('media:admin:*')")}），
 * 而 v2 管理端与站端共用<b>用户端账号</b>（app token）。自托管场景下站长只有一个账号，
 * 不该再让人记第二套后台账号，也不该把若依的菜单/角色体系搬进 v2。</p>
 *
 * <p>做法：请求到达 MVC 后，若 Spring Security 里<b>没有</b>已认证的后台用户，就用
 * {@link IAppTokenVerifier} 验一次 app token；通过且 {@link AppUserProfile#isOwner()} 为真时，
 * 往 SecurityContext 里放一个只带 {@code media:admin:list/edit/remove/scan} 四个权限的
 * {@link LoginUser}。这样既让 153 处既有 {@code @ss.hasPermi} 原样生效（不删注解、不破坏旧后台），
 * 又不会把 {@code /system/**}、{@code /monitor/**} 等其它后台前缀一起放开。</p>
 *
 * <p>时序：拦截器在 DispatcherServlet 的 preHandle 阶段执行，早于控制器方法上的
 * {@code @PreAuthorize} 方法级鉴权，所以权限校验能读到刚放进去的 LoginUser。</p>
 *
 * <p>旧后台不受影响：带有效若依 token 的请求在 SecurityContext 里已经有 LoginUser，直接放行。</p>
 *
 * @author qtools
 */
public class MediaAdminOwnerInterceptor implements HandlerInterceptor
{
    private static final Logger log = LoggerFactory.getLogger(MediaAdminOwnerInterceptor.class);

    /** 只授予媒体管理需要的四个权限；不要给 *:*:*，否则等于把整个若依后台送给 app 账号 */
    private static final Set<String> OWNER_PERMISSIONS = Set.of(
            "media:admin:list",
            "media:admin:edit",
            "media:admin:remove",
            "media:admin:scan");

    private static final String BEARER = "bearer ";

    private final ObjectProvider<IAppTokenVerifier> tokenVerifier;

    public MediaAdminOwnerInterceptor(ObjectProvider<IAppTokenVerifier> tokenVerifier)
    {
        this.tokenVerifier = tokenVerifier;
    }

    @Override
    public boolean preHandle(HttpServletRequest request, HttpServletResponse response, Object handler) throws IOException
    {
        if (HttpMethod.OPTIONS.matches(request.getMethod()))
        {
            return true;
        }
        // 旧管理端：若依 token 已被 JwtAuthenticationTokenFilter 还原成 LoginUser，原样放行。
        // 注意不能用 SecurityUtils.getLoginUser()：匿名请求里 principal 是 "anonymousUser"，
        // 那个方法会 catch 后抛 ServiceException("获取用户信息异常")，把桥变成 400。
        if (isRuoyiLogin())
        {
            return true;
        }

        IAppTokenVerifier verifier = tokenVerifier == null ? null : tokenVerifier.getIfAvailable();
        String token = bearerToken(request);
        Long userId = verifier == null || token == null ? null : verifier.verifyUserId(token);
        if (userId == null)
        {
            return reject(response, 401, "认证失败，无法访问系统资源");
        }
        AppUserProfile profile = verifier.profileOf(userId);
        if (profile == null || !profile.isOwner())
        {
            log.debug("拒绝非站长访问媒体管理接口 userId={} uri={}", userId, request.getRequestURI());
            return reject(response, 403, "需要站长权限");
        }

        SysUser user = new SysUser();
        user.setUserId(userId);
        user.setUserName("app-owner-" + userId);
        LoginUser loginUser = new LoginUser(userId, null, user, OWNER_PERMISSIONS);
        UsernamePasswordAuthenticationToken authentication =
                new UsernamePasswordAuthenticationToken(loginUser, null, loginUser.getAuthorities());
        authentication.setDetails(new WebAuthenticationDetailsSource().buildDetails(request));
        SecurityContextHolder.getContext().setAuthentication(authentication);
        return true;
    }

    /** 旧后台登录态：SecurityContext 里已经有若依的 {@link LoginUser}（匿名请求的 principal 是字符串） */
    private static boolean isRuoyiLogin()
    {
        Authentication authentication = SecurityContextHolder.getContext().getAuthentication();
        return authentication != null && authentication.getPrincipal() instanceof LoginUser;
    }

    /** 与 {@code BearerTokens} / 用户端过滤器同一口径：大小写不敏感、前后空白裁掉 */
    private static String bearerToken(HttpServletRequest request)
    {
        String header = request.getHeader("Authorization");
        if (header == null)
        {
            return null;
        }
        String value = header.trim();
        if (value.length() <= BEARER.length() || !value.substring(0, BEARER.length()).toLowerCase().startsWith(BEARER))
        {
            return null;
        }
        String token = value.substring(BEARER.length()).trim();
        return token.isEmpty() ? null : token;
    }

    private static boolean reject(HttpServletResponse response, int status, String message) throws IOException
    {
        response.setStatus(status);
        response.setCharacterEncoding(StandardCharsets.UTF_8.name());
        response.setContentType(MediaType.APPLICATION_JSON_VALUE);
        response.getWriter().write("{\"code\":" + status + ",\"msg\":\"" + message + "\"}");
        return false;
    }
}
