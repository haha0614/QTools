package com.qtools.tool.web.support;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Component;
import com.qtools.common.security.IAppTokenVerifier;

/**
 * 「内容聚合」的归属键解析（P6.113）
 *
 * <p>归属键约定：{@code Authorization: Bearer <app token>} 有效时是账号态 {@code u:<userId>}，
 * 否则退回设备键（前端 {@code localStorage['ms.owner']}，通过 {@code X-Ms-Owner} 传）。
 * 收藏、浏览记录、标签黑名单都靠它归属同一个人。</p>
 *
 * @author qtools
 */
@Component
public class WebOwnerResolver
{
    private static final Logger log = LoggerFactory.getLogger(WebOwnerResolver.class);

    @Autowired(required = false)
    private IAppTokenVerifier appTokenVerifier;

    /** 解析归属键；无法确定时返回 null（调用方按匿名无数据/不拦截处理）——只用于公开读接口 */
    public String resolve(String authorization, String ownerHeader, String ownerParam)
    {
        if (authorization != null && authorization.startsWith("Bearer ") && appTokenVerifier != null)
        {
            try
            {
                Long userId = appTokenVerifier.verifyUserId(authorization.substring(7).trim());
                if (userId != null)
                {
                    return "u:" + userId;
                }
            }
            catch (RuntimeException e)
            {
                log.debug("token 校验异常，按匿名处理: {}", e.toString());
            }
        }
        String raw = ownerHeader != null && !ownerHeader.trim().isEmpty() ? ownerHeader.trim()
                : (ownerParam == null ? "" : ownerParam.trim());
        if (raw.isEmpty() || raw.startsWith("u:"))
        {
            return null;
        }
        return raw.matches("[A-Za-z0-9._-]{4,64}") ? raw : null;
    }

    /**
     * 严格解析归属键（用于归属决定读写的接口：收藏/浏览、标签黑名单、字幕、下载记录）。
     *
     * <p>请求带了 Authorization 就必须是<b>有效</b>的用户端 Bearer token：过期、撤销、伪造、格式错误
     * 一律抛 {@link WebAuthException}（控制器统一回 401「未登录或登录已过期」），
     * 绝不静默降级成匿名设备键——否则用户 token 过期后会看到一份空的（或别人的）收藏/历史。
     * 完全没带 Authorization 的请求仍是匿名设备态，按 X-Ms-Owner / owner 参数归属。</p>
     */
    public String resolveStrict(String authorization, String ownerHeader, String ownerParam)
    {
        if (authorization != null && !authorization.trim().isEmpty())
        {
            String header = authorization.trim();
            if (!header.regionMatches(true, 0, "Bearer ", 0, 7))
            {
                throw new WebAuthException();
            }
            String token = header.substring(7).trim();
            if (token.isEmpty() || appTokenVerifier == null)
            {
                throw new WebAuthException();
            }
            Long userId;
            try
            {
                userId = appTokenVerifier.verifyUserId(token);
            }
            catch (RuntimeException e)
            {
                log.debug("token 校验异常，严格模式下按未登录处理: {}", e.toString());
                throw new WebAuthException();
            }
            if (userId == null)
            {
                throw new WebAuthException();
            }
            return "u:" + userId;
        }
        String raw = ownerHeader != null && !ownerHeader.trim().isEmpty() ? ownerHeader.trim()
                : (ownerParam == null ? "" : ownerParam.trim());
        if (raw.isEmpty() || raw.startsWith("u:"))
        {
            return null;
        }
        return raw.matches("[A-Za-z0-9._-]{4,64}") ? raw : null;
    }
}
