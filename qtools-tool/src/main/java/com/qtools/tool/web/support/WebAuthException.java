package com.qtools.tool.web.support;

/**
 * 工具站归属接口的「未登录或登录已过期」信号。
 *
 * <p>只在请求带了 Authorization 但 token 无效（过期 / 撤销 / 伪造 / 被封禁审核拦截）时抛出；
 * 由 {@link WebAuthExceptionHandler} 统一转成 HTTP 401 {@code {"error":"未登录或登录已过期"}}。
 * 不依赖 qtools-app 的异常类型（qtools-tool 不依赖 qtools-app）。</p>
 */
public class WebAuthException extends RuntimeException
{
    private static final long serialVersionUID = 1L;

    public static final String MESSAGE = "未登录或登录已过期";

    public WebAuthException()
    {
        super(MESSAGE);
    }
}
