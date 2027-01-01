package com.qtools.tool.controller;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import com.qtools.common.annotation.Anonymous;
import com.qtools.common.annotation.CurrentAppUser;
import com.qtools.common.core.domain.AjaxResult;
import com.qtools.tool.access.ToolAccessResult;
import com.qtools.tool.access.ToolAccessService;
import com.qtools.tool.service.IToolInfoService;

/**
 * 工具列表 对外公开接口
 *
 * <p>类上标注 {@link Anonymous}，framework 的 PermitAllUrlProperties 会自动把本控制器下的
 * 全部接口加入 Security 的 permitAll 白名单，无需改动 SecurityConfig。</p>
 *
 * <p>2027-01-01 工具可见权限：列表与判定都按当前请求的 app token 过滤（可选登录态
 * {@code @CurrentAppUser(required = false)}，匿名注入 null；本路径不走 AppJwtFilter，
 * 解析器会回落用 IAppTokenVerifier 验一次 Bearer token）。</p>
 *
 * @author qtools
 */
@Anonymous
@RestController
@RequestMapping("/toolInfo")
public class ToolInfoController
{
    @Autowired
    private IToolInfoService toolInfoService;

    @Autowired
    private ToolAccessService toolAccessService;

    private final Logger log = LoggerFactory.getLogger(this.getClass());

    /**
     * 查询当前账号可见的工具列表（status = '0' 且过了可见性规则，按 sort 升序）
     *
     * <p>规则：公开工具人人可见（含未登录）；登录可见工具任意已登录账号可见；
     * 指定用户工具只有 owner 或白名单里未过期授权账号可见。</p>
     *
     * <p>响应结构：{"code":200,"msg":"操作成功","data":[{"id":..,"toolName":..,"toolDesc":..,
     * "toolRoute":..,"icon":..,"sort":..}]}</p>
     *
     * @param userId 当前用户端账号 id（可选，未登录为 null）
     * @return 当前账号可见的工具列表
     */
    @GetMapping("/list")
    public AjaxResult list(@CurrentAppUser(required = false) Long userId)
    {
        log.info("获取工具列表 userId={}", userId);
        return AjaxResult.success(toolInfoService.selectVisibleToolList(userId));
    }

    /**
     * 判定当前账号对某个工具路由是否可用（用户端路由守卫 / 直连提示用）
     *
     * <p>响应 data：{allowed:true} 或 {allowed:false, reason:"need_login|no_permission|disabled|not_found",
     * message:"中文提示", toolName:"工具名|null"}</p>
     *
     * @param route  前端访问路由，如 /tool/mrds
     * @param userId 当前用户端账号 id（可选，未登录为 null）
     * @return 判定结果
     */
    @GetMapping("/check")
    public AjaxResult check(@RequestParam("route") String route, @CurrentAppUser(required = false) Long userId)
    {
        ToolAccessResult result = toolAccessService.check(userId, route);
        return AjaxResult.success(result);
    }
}
