package com.qtools.tool.access;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Service;
import com.qtools.common.security.AppUserProfile;
import com.qtools.common.security.IAppTokenVerifier;
import com.qtools.tool.domain.ToolInfo;
import com.qtools.tool.mapper.ToolGrantMapper;
import com.qtools.tool.mapper.ToolInfoMapper;

/**
 * 工具可见/可用权限的唯一裁决处（2027-01-01）
 *
 * <p>规则（与 HANDOFF §78 一致）：</p>
 * <ol>
 *   <li>{@code status = '0'} 才可能出现（停用工具一律不可见）；</li>
 *   <li>{@code visibility='0'} 公开：所有人，含未登录；</li>
 *   <li>{@code visibility='1'} 登录可见：任意已登录的 app_user；</li>
 *   <li>{@code visibility='2'} 指定用户：owner 豁免，否则要求 tool_user_grant 里有未过期的授权行；</li>
 *   <li>匿名请求（userId = null）只看得到公开工具。</li>
 * </ol>
 *
 * <p>调用方三处：{@code /toolInfo/list}（列表过滤，走 {@link #visibleTools(Long)}）、
 * {@code /toolInfo/check}（单工具判定）、{@code @RequiresTool} 拦截器（在线接口的真边界）。
 * 工具只有个位数，列表过滤直接内存里做，保证和单工具判定同一套逻辑、不写两份口径。</p>
 *
 * @author qtools
 */
@Service
public class ToolAccessService
{
    private static final Logger log = LoggerFactory.getLogger(ToolAccessService.class);

    /** 可见范围：公开（含未登录） */
    public static final String VISIBILITY_PUBLIC = "0";

    /** 可见范围：登录可见（任意 app_user） */
    public static final String VISIBILITY_LOGIN = "1";

    /** 可见范围：指定用户（白名单 + owner 豁免） */
    public static final String VISIBILITY_GRANT = "2";

    @Autowired
    private ToolInfoMapper toolInfoMapper;

    @Autowired
    private ToolGrantMapper toolGrantMapper;

    /** 站长身份与 app token 校验的 SPI（qtools-app 提供唯一实现；单模块测试时可能没有） */
    @Autowired(required = false)
    private IAppTokenVerifier appTokenVerifier;

    /**
     * 归一化前端访问路由：去空白、去 #hash / ?query、去尾斜杠、补前导斜杠。
     * 例：{@code "tool/mrds/?from=home"} → {@code "/tool/mrds"}
     */
    public String normalizeRoute(String route)
    {
        if (route == null)
        {
            return "";
        }
        String s = route.trim();
        int hash = s.indexOf('#');
        if (hash >= 0)
        {
            s = s.substring(0, hash);
        }
        int query = s.indexOf('?');
        if (query >= 0)
        {
            s = s.substring(0, query);
        }
        while (s.length() > 1 && s.endsWith("/"))
        {
            s = s.substring(0, s.length() - 1);
        }
        if (!s.isEmpty() && !s.startsWith("/"))
        {
            s = "/" + s;
        }
        return s;
    }

    /**
     * 当前账号可见的工具列表（status='0' 且过了可见性规则），按 sort 升序
     *
     * @param userId 当前 app_user.id；匿名传 null
     */
    public List<ToolInfo> visibleTools(Long userId)
    {
        List<ToolInfo> all = toolInfoMapper.selectEnabledToolList();
        List<ToolInfo> visible = new ArrayList<>();
        // 匿名：只看公开
        if (userId == null)
        {
            for (ToolInfo t : all)
            {
                if (isPublic(t))
                {
                    visible.add(t);
                }
            }
            return visible;
        }
        // 站长：全部正常工具都能看（不依赖白名单，防止把自己锁外面）
        if (isOwner(userId))
        {
            return all;
        }
        Set<Long> granted = new HashSet<>(toolGrantMapper.selectActiveGrantedToolIds(userId));
        for (ToolInfo t : all)
        {
            String v = t.getVisibility();
            if (isPublic(t) || VISIBILITY_LOGIN.equals(v) || (VISIBILITY_GRANT.equals(v) && granted.contains(t.getId())))
            {
                visible.add(t);
            }
            // 其余（含未知值）一律不可见
        }
        return visible;
    }

    /**
     * 判定当前账号对某个工具路由是否可用（/toolInfo/check 与 @RequiresTool 共用）
     *
     * @param userId 当前 app_user.id；匿名传 null
     * @param route  前端访问路由（会先归一化）
     */
    public ToolAccessResult check(Long userId, String route)
    {
        String norm = normalizeRoute(route);
        if (norm.isEmpty())
        {
            return ToolAccessResult.of(ToolAccessReason.NOT_FOUND, null);
        }
        ToolInfo tool = toolInfoMapper.selectToolByRoute(norm);
        if (tool == null)
        {
            return ToolAccessResult.of(ToolAccessReason.NOT_FOUND, null);
        }
        String name = tool.getToolName();
        if (!"0".equals(tool.getStatus()))
        {
            return ToolAccessResult.of(ToolAccessReason.DISABLED, name);
        }
        String v = tool.getVisibility();
        if (isPublic(tool))
        {
            return ToolAccessResult.of(ToolAccessReason.ALLOWED, name);
        }
        if (VISIBILITY_LOGIN.equals(v))
        {
            return userId != null ? ToolAccessResult.of(ToolAccessReason.ALLOWED, name)
                    : ToolAccessResult.of(ToolAccessReason.NEED_LOGIN, name);
        }
        if (VISIBILITY_GRANT.equals(v))
        {
            if (userId == null)
            {
                return ToolAccessResult.of(ToolAccessReason.NEED_LOGIN, name);
            }
            if (isOwner(userId))
            {
                return ToolAccessResult.of(ToolAccessReason.ALLOWED, name);
            }
            boolean granted = toolGrantMapper.countActiveGrant(userId, tool.getId()) > 0;
            return granted ? ToolAccessResult.of(ToolAccessReason.ALLOWED, name)
                    : ToolAccessResult.of(ToolAccessReason.NO_PERMISSION, name);
        }
        // 未知可见性取值：按不可见处理
        return userId != null ? ToolAccessResult.of(ToolAccessReason.NO_PERMISSION, name)
                : ToolAccessResult.of(ToolAccessReason.NEED_LOGIN, name);
    }

    /** 便捷布尔版（拦截器用） */
    public boolean canUse(Long userId, String route)
    {
        return check(userId, route).isAllowed();
    }

    /** visibility 为 '0'（或历史空值）即公开 */
    private boolean isPublic(ToolInfo tool)
    {
        String v = tool.getVisibility();
        return v == null || v.isEmpty() || VISIBILITY_PUBLIC.equals(v);
    }

    /** app_user.role == 'owner' 即站长；查不到/异常一律按非站长处理 */
    private boolean isOwner(Long userId)
    {
        if (userId == null || appTokenVerifier == null)
        {
            return false;
        }
        try
        {
            AppUserProfile profile = appTokenVerifier.profileOf(userId);
            return profile != null && profile.isOwner();
        }
        catch (RuntimeException e)
        {
            log.debug("查用户档案失败，按非站长处理 userId={}: {}", userId, e.toString());
            return false;
        }
    }
}
