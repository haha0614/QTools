package com.qtools.common.annotation;

import java.lang.annotation.Documented;
import java.lang.annotation.ElementType;
import java.lang.annotation.Retention;
import java.lang.annotation.RetentionPolicy;
import java.lang.annotation.Target;

/**
 * 工具可见/可用权限校验：标在控制器类或方法上，表示该接口属于某个工具（值为工具的前端访问路由，
 * 例如 {@code @RequiresTool("/tool/mrds")}）。
 *
 * <p>由 {@code qtools-admin} 的 {@code ToolAccessInterceptor} 统一拦截校验：
 * 按当前请求的 app token（{@code Authorization: Bearer}，可无）套用与 {@code /toolInfo/list} 同一套
 * 可见性规则（公开 / 登录可见 / 指定用户白名单 + owner 豁免），不通过直接回 HTTP 403 JSON。
 * 这是「可用」的真边界——前端隐藏入口和路由守卫只是体验层。</p>
 *
 * @author qtools
 */
@Target({ ElementType.TYPE, ElementType.METHOD })
@Retention(RetentionPolicy.RUNTIME)
@Documented
public @interface RequiresTool
{
    /** 工具的前端访问路由（对应 tool_info.tool_route），如 /tool/mrds、/tool/watermark */
    String value();
}
