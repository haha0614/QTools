package com.qtools.tool.access;

/**
 * 工具可见/可用判定的结果原因（2027-01-01 工具可见权限）
 *
 * <p>{@code code} 会原样下发给前端（/toolInfo/check 与 @RequiresTool 拦截器的 403 响应体），
 * 前端据此区分「登录后能用」和「没给你开」。</p>
 *
 * @author qtools
 */
public enum ToolAccessReason
{
    /** 允许使用 */
    ALLOWED("allowed", "可以使用"),
    /** tool_info 里没有这个路由 */
    NOT_FOUND("not_found", "工具不存在"),
    /** tool_info.status != '0'（后台已停用，与可见性无关） */
    DISABLED("disabled", "该工具已停用"),
    /** visibility=1 或 2，但请求未带有效登录态 */
    NEED_LOGIN("need_login", "该工具需登录后使用"),
    /** visibility=2，已登录但不是 owner 且不在白名单 / 授权已过期 */
    NO_PERMISSION("no_permission", "该工具暂未对你开放");

    private final String code;

    private final String message;

    ToolAccessReason(String code, String message)
    {
        this.code = code;
        this.message = message;
    }

    public String getCode()
    {
        return code;
    }

    public String getMessage()
    {
        return message;
    }
}
