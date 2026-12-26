package com.qtools.tool.web.support;

import java.util.LinkedHashMap;
import java.util.Map;
import org.springframework.core.Ordered;
import org.springframework.core.annotation.Order;
import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.ExceptionHandler;
import org.springframework.web.bind.annotation.RestControllerAdvice;

/**
 * 把 {@link WebAuthException} 转成与用户端过滤器一致的 401 JSON。
 */
@RestControllerAdvice(basePackages = "com.qtools.tool.web.controller")
@Order(Ordered.HIGHEST_PRECEDENCE)
public class WebAuthExceptionHandler
{
    @ExceptionHandler(WebAuthException.class)
    public ResponseEntity<Map<String, Object>> handle(WebAuthException e)
    {
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("error", WebAuthException.MESSAGE);
        return ResponseEntity.status(HttpStatus.UNAUTHORIZED)
                .header("Cache-Control", "no-store")
                .header("X-Content-Type-Options", "nosniff")
                .body(body);
    }
}
