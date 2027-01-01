package com.qtools.web.config;

import org.springframework.beans.factory.ObjectProvider;
import org.springframework.context.annotation.Configuration;
import org.springframework.web.servlet.config.annotation.InterceptorRegistry;
import org.springframework.web.servlet.config.annotation.WebMvcConfigurer;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.qtools.common.security.IAppTokenVerifier;
import com.qtools.tool.access.ToolAccessService;

/**
 * 注册 {@link ToolAccessInterceptor}（2027-01-01 工具可见权限）
 *
 * <p>为什么放 qtools-admin 而不是 qtools-tool：spring-webmvc（HandlerInterceptor /
 * WebMvcConfigurer）只在 framework 及其下游（admin）的 classpath 上，qtools-tool 只依赖
 * qtools-common（spring-web）。admin 是唯一的启动模块且依赖 qtools-tool，放这里刚刚好。</p>
 *
 * @author qtools
 */
@Configuration
public class ToolAccessWebConfig implements WebMvcConfigurer
{
    private final ToolAccessService toolAccessService;

    private final ObjectProvider<IAppTokenVerifier> appTokenVerifier;

    private final ObjectMapper objectMapper;

    public ToolAccessWebConfig(ToolAccessService toolAccessService,
                               ObjectProvider<IAppTokenVerifier> appTokenVerifier,
                               ObjectMapper objectMapper)
    {
        this.toolAccessService = toolAccessService;
        this.appTokenVerifier = appTokenVerifier;
        this.objectMapper = objectMapper;
    }

    @Override
    public void addInterceptors(InterceptorRegistry registry)
    {
        registry.addInterceptor(new ToolAccessInterceptor(toolAccessService, appTokenVerifier, objectMapper))
                .addPathPatterns("/**");
    }
}
