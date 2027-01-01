package com.qtools.tool.access;

/**
 * 单个工具的可见/可用判定结果
 *
 * <p>序列化给前端时字段：allowed（是否可用）、reason（见 {@link ToolAccessReason#getReason()}）、
 * message（中文提示）、toolName（工具名称，查不到时为 null）。</p>
 *
 * @author qtools
 */
public class ToolAccessResult
{
    private final boolean allowed;

    private final String reason;

    private final String message;

    private final String toolName;

    private ToolAccessResult(boolean allowed, String reason, String message, String toolName)
    {
        this.allowed = allowed;
        this.reason = reason;
        this.message = message;
        this.toolName = toolName;
    }

    public static ToolAccessResult of(ToolAccessReason reason, String toolName)
    {
        return new ToolAccessResult(reason == ToolAccessReason.ALLOWED, reason.getCode(), reason.getMessage(),
                toolName);
    }

    public boolean isAllowed()
    {
        return allowed;
    }

    public String getReason()
    {
        return reason;
    }

    public String getMessage()
    {
        return message;
    }

    public String getToolName()
    {
        return toolName;
    }
}
