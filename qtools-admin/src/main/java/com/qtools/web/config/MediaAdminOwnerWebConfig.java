package com.qtools.web.config;

import org.springframework.beans.factory.ObjectProvider;
import org.springframework.context.annotation.Configuration;
import org.springframework.web.servlet.config.annotation.InterceptorRegistry;
import org.springframework.web.servlet.config.annotation.WebMvcConfigurer;

import com.qtools.common.security.IAppTokenVerifier;

/**
 * 站长桥的注册（与 {@link MediaGuestWebConfig} 相邻：同一个 {@code /api/media} 前缀下的另一种身份体系）
 *
 * <p>【临时脚手架，随 Java 后端一起删除】只为让 v2 管理端页面可测；Go 单文件版落地后
 * 与 {@link MediaAdminOwnerInterceptor} 一并删除，不得在这里叠加业务。</p>
 *
 * <p>路径必须带 {@code /api}：{@link ApiPrefixConfig} 用 {@code addPathPrefix} 给自研模块加前缀，
 * 拦截器匹配的是请求路径而不是路由模板，漏了前缀就等于没注册。</p>
 *
 * <p>为什么在 {@code qtools-admin} 而不是 {@code qtools-media}：{@link MediaAdminOwnerInterceptor}
 * 需要 {@code HandlerInterceptor} / {@code SecurityUtils} / {@code LoginUser}，而 media 模块只依赖
 * common（没有 spring-webmvc / framework），放进去编不过。</p>
 *
 * @author qtools
 */
@Configuration
public class MediaAdminOwnerWebConfig implements WebMvcConfigurer
{
    private final ObjectProvider<IAppTokenVerifier> tokenVerifier;

    public MediaAdminOwnerWebConfig(ObjectProvider<IAppTokenVerifier> tokenVerifier)
    {
        this.tokenVerifier = tokenVerifier;
    }

    @Override
    public void addInterceptors(InterceptorRegistry registry)
    {
        registry.addInterceptor(new MediaAdminOwnerInterceptor(tokenVerifier))
                .addPathPatterns("/api/media/admin/**");
    }
}
