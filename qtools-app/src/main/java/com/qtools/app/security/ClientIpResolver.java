package com.qtools.app.security;

import java.net.InetAddress;
import java.util.List;
import jakarta.servlet.http.HttpServletRequest;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Component;
import com.qtools.app.config.AppProperties;

/**
 * 客户端真实 IP 解析（供登录/注册限流与审计落库使用）
 *
 * <p>安全前提：只有 TCP 直连来源（{@code RemoteAddr}）是受信反向代理（默认仅本机 nginx）时，
 * 才读取 {@code X-Forwarded-For}，并取<b>最后一个</b>地址 —— nginx 的
 * {@code $proxy_add_x_forwarded_for} 会把真实客户端追加在末尾，前面的内容客户端可以任意伪造。
 * 非受信来源直连（例如局域网直接访问 8080）一律使用 RemoteAddr，完全忽略转发头。</p>
 *
 * @author qtools
 */
@Component
public class ClientIpResolver
{
    /** 转发头里单个地址的最大长度，超长视为非法并回退 RemoteAddr */
    private static final int IP_MAX_LENGTH = 64;

    @Autowired
    private AppProperties properties;

    /** 取当前请求的客户端 IP（永不为 null，兜底 remoteAddr） */
    public String resolve(HttpServletRequest request)
    {
        String remote = normalize(request.getRemoteAddr());
        if (!isTrustedProxy(remote))
        {
            return remote.isEmpty() ? "unknown" : remote;
        }
        String forwarded = request.getHeader("X-Forwarded-For");
        if (forwarded != null && !forwarded.isBlank())
        {
            String last = null;
            for (String part : forwarded.split(","))
            {
                String candidate = part.trim();
                if (!candidate.isEmpty())
                {
                    last = candidate;
                }
            }
            if (last != null && isIpLiteral(last))
            {
                return normalize(last);
            }
        }
        return remote.isEmpty() ? "unknown" : remote;
    }

    private boolean isTrustedProxy(String remote)
    {
        if (remote.isEmpty())
        {
            return false;
        }
        List<String> trusted = properties.getSecurity().getTrustedProxies();
        if (trusted == null || trusted.isEmpty())
        {
            return false;
        }
        for (String item : trusted)
        {
            if (item != null && remote.equalsIgnoreCase(item.trim()))
            {
                return true;
            }
        }
        return false;
    }

    /** 只接受 IPv4 / IPv6 字面量（解析不触发 DNS） */
    private static boolean isIpLiteral(String value)
    {
        if (value == null || value.isEmpty() || value.length() > IP_MAX_LENGTH)
        {
            return false;
        }
        // 去掉可能的 IPv6 zone id（如 fe80::1%eth0）与方括号
        String v = value;
        if (v.startsWith("[") && v.endsWith("]"))
        {
            v = v.substring(1, v.length() - 1);
        }
        int zone = v.indexOf('%');
        if (zone >= 0)
        {
            v = v.substring(0, zone);
        }
        if (v.isEmpty())
        {
            return false;
        }
        boolean hasColon = v.indexOf(':') >= 0;
        boolean hasDot = v.indexOf('.') >= 0;
        for (int i = 0; i < v.length(); i++)
        {
            char c = v.charAt(i);
            boolean allowed = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
                    || c == ':' || c == '.';
            if (!allowed)
            {
                return false;
            }
        }
        if (!hasColon && !hasDot)
        {
            return false;
        }
        try
        {
            // 仅字面量会走到解析；IPv4/IPv6 字面量不会触发 DNS 查询
            return InetAddress.getByName(v).getHostAddress() != null;
        }
        catch (Exception e)
        {
            return false;
        }
    }

    private static String normalize(String value)
    {
        return value == null ? "" : value.trim();
    }
}
