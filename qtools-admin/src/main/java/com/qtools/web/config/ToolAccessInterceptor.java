package com.qtools.web.config;

import java.util.LinkedHashMap;
import java.util.Map;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletResponse;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.ObjectProvider;
import org.springframework.web.method.HandlerMethod;
import org.springframework.web.servlet.HandlerInterceptor;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.qtools.common.annotation.RequiresTool;
import com.qtools.common.security.IAppTokenVerifier;
import com.qtools.tool.access.ToolAccessResult;
import com.qtools.tool.access.ToolAccessService;

/**
 * {@link RequiresTool} 的拦截器：在线工具接口「可用」的真边界（2027-01-01 工具可见权限）
 *
 * <p>逻辑：只处理标注了 {@code @RequiresTool} 的控制器（类或方法）；按请求头
 * {@code Authorization: Bearer <app token>}（可无）解析当前 app_user.id，
 * 再交给 {@link ToolAccessService#check(Long, String)} 用与 {@code /toolInfo/list} 同一套规则判定。
 * 不通过时直接回 HTTP 403 JSON：{@code {"code":403,"msg":"...","reason":"need_login|no_permission|disabled|not_found"}}。</p>
 *
 * <p>为什么统一 403 而不是 need_login 给 401：401 在本项目的语义是「带了 token 但已失效」
 * （前端拦截器收到 401 会清本地登录态），匿名访问受限工具不是登录过期，不能误伤。</p>
 *
 * @author qtools
 */
public class ToolAccessInterceptor implements HandlerInterceptor
{
    private static final Logger log = LoggerFactory.getLogger(ToolAccessInterceptor.class);

    private static final String BEARER = "Bearer ";

    private final ToolAccessService toolAccessService;

    private final ObjectProvider<IAppTokenVerifier> appTokenVerifier;

    private final ObjectMapper objectMapper;

    public ToolAccessInterceptor(ToolAccessService toolAccessService,
                                 ObjectProvider<IAppTokenVerifier> appTokenVerifier,
                                 ObjectMapper objectMapper)
    {
        this.toolAccessService = toolAccessService;
        this.appTokenVerifier = appTokenVerifier;
        this.objectMapper = objectMapper;
    }

    @Override
    public boolean preHandle(HttpServletRequest request, HttpServletResponse response, Object handler) throws Exception
    {
        if (!(handler instanceof HandlerMethod))
        {
            return true;
        }
        HandlerMethod hm = (HandlerMethod) handler;
        RequiresTool ann = hm.getMethodAnnotation(RequiresTool.class);
        if (ann == null)
        {
            ann = hm.getBeanType().getAnnotation(RequiresTool.class);
        }
        if (ann == null)
        {
            return true;
        }

        Long userId = resolveUserId(request);
        ToolAccessResult result = toolAccessService.check(userId, ann.value());
        if (result.isAllowed())
        {
            return true;
        }

        log.info("工具访问被拒 route={} userId={} reason={} uri={}", ann.value(), userId, result.getReason(),
                request.getRequestURI());
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("code", HttpServletResponse.SC_FORBIDDEN);
        body.put("msg", result.getMessage());
        body.put("reason", result.getReason());
        response.setStatus(HttpServletResponse.SC_FORBIDDEN);
        response.setCharacterEncoding("UTF-8");
        response.setContentType("application/json;charset=UTF-8");
        response.setHeader("Cache-Control", "no-store");
        response.getWriter().write(objectMapper.writeValueAsString(body));
        return false;
    }

    /** 解析 Authorization: Bearer <token> 对应的 app_user.id；没带/无效/封禁/异常一律 null（按匿名） */
    private Long resolveUserId(HttpServletRequest request)
    {
        String header = request.getHeader("Authorization");
        if (header == null)
        {
            return null;
        }
        header = header.trim();
        if (header.length() <= BEARER.length() || !header.regionMatches(true, 0, BEARER, 0, BEARER.length()))
        {
            return null;
        }
        String token = header.substring(BEARER.length()).trim();
        if (token.isEmpty())
        {
            return null;
        }
        IAppTokenVerifier verifier = appTokenVerifier == null ? null : appTokenVerifier.getIfAvailable();
        if (verifier == null)
        {
            return null;
        }
        try
        {
            return verifier.verifyUserId(token);
        }
        catch (RuntimeException e)
        {
            log.debug("token 校验异常，按匿名处理: {}", e.toString());
            return null;
        }
    }
}
