package com.qtools.framework.config.properties;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Optional;
import java.util.Set;
import java.util.regex.Pattern;
import org.apache.commons.lang3.RegExUtils;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.BeansException;
import org.springframework.beans.factory.InitializingBean;
import org.springframework.context.ApplicationContext;
import org.springframework.context.ApplicationContextAware;
import org.springframework.context.annotation.Configuration;
import org.springframework.core.annotation.AnnotationUtils;
import org.springframework.web.bind.annotation.RequestMethod;
import org.springframework.web.method.HandlerMethod;
import org.springframework.web.servlet.mvc.method.RequestMappingInfo;
import org.springframework.web.servlet.mvc.method.annotation.RequestMappingHandlerMapping;
import com.qtools.common.annotation.Anonymous;

/**
 * 设置Anonymous注解允许匿名访问的url
 * 
 * @author ruoyi
 */
@Configuration
public class PermitAllUrlProperties implements InitializingBean, ApplicationContextAware
{
    private static final Logger log = LoggerFactory.getLogger(PermitAllUrlProperties.class);

    private static final Pattern PATTERN = Pattern.compile("\\{(.*?)\\}");

    private ApplicationContext applicationContext;

    private List<String> urls = new ArrayList<>();

    public String ASTERISK = "*";

    @Override
    public void afterPropertiesSet()
    {
        RequestMappingHandlerMapping mapping = applicationContext.getBean("requestMappingHandlerMapping", RequestMappingHandlerMapping.class);
        Map<RequestMappingInfo, HandlerMethod> map = mapping.getHandlerMethods();

        map.keySet().forEach(info -> {
            HandlerMethod handlerMethod = map.get(info);

            // 获取方法上边的注解 替代path variable 为 *
            Anonymous method = AnnotationUtils.findAnnotation(handlerMethod.getMethod(), Anonymous.class);
            Optional.ofNullable(method).ifPresent(anonymous -> Objects.requireNonNull(info.getPathPatternsCondition().getPatternValues()) //
                    .forEach(url -> urls.add(RegExUtils.replaceAll(url, PATTERN, ASTERISK))));

            // 获取类上边的注解, 替代path variable 为 *
            Anonymous controller = AnnotationUtils.findAnnotation(handlerMethod.getBeanType(), Anonymous.class);
            Optional.ofNullable(controller).ifPresent(anonymous -> {
                Objects.requireNonNull(info.getPathPatternsCondition().getPatternValues())
                        .forEach(url -> urls.add(RegExUtils.replaceAll(url, PATTERN, ASTERISK)));
                warnIfExposesWrite(handlerMethod, info);
            });
        });
    }

    /**
     * 类级 {@link Anonymous} 一次放开整个 controller，写接口也被一起放开（2026-12-12 代码审查 P0-01：
     * 字幕 controller 的「删字幕 / 排队抽音轨」就是这样变成公开写的）。
     *
     * <p>这里只告警、不改展开行为：permitAll 是按 URL 匹配的，少展开一个方法并不能表达「只放开读」，
     * 该不该放开由各 controller 自己改成方法级来决定。</p>
     */
    private static void warnIfExposesWrite(HandlerMethod handlerMethod, RequestMappingInfo info)
    {
        Set<RequestMethod> methods = info.getMethodsCondition().getMethods();
        // 没写 method 的映射对所有 HTTP 方法生效，按写接口算
        boolean write = methods.isEmpty() || methods.stream().anyMatch(method -> method != RequestMethod.GET);
        if (!write)
        {
            return;
        }
        log.warn("类级 @Anonymous 把写接口暴露为匿名：{}#{}（{}），请拆成方法级 @Anonymous 并加归属校验",
                handlerMethod.getBeanType().getSimpleName(), handlerMethod.getMethod().getName(),
                methods.isEmpty() ? "任意 HTTP 方法" : methods);
    }

    @Override
    public void setApplicationContext(ApplicationContext context) throws BeansException
    {
        this.applicationContext = context;
    }

    public List<String> getUrls()
    {
        return urls;
    }

    public void setUrls(List<String> urls)
    {
        this.urls = urls;
    }
}
