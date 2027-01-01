package com.qtools.tool.controller;

import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.security.access.prepost.PreAuthorize;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import com.qtools.common.annotation.Log;
import com.qtools.common.core.controller.BaseController;
import com.qtools.common.core.domain.AjaxResult;
import com.qtools.common.enums.BusinessType;
import com.qtools.common.utils.SecurityUtils;
import com.qtools.tool.domain.dto.ToolGrantSaveDTO;
import com.qtools.tool.domain.dto.ToolUserGrantSaveDTO;
import com.qtools.tool.service.IToolGrantService;

/**
 * 工具可见白名单 管理端接口（2027-01-01 工具可见权限）
 *
 * <p>双入口共用同一张 tool_user_grant 表：
 * <ul>
 *   <li>工具管理页（按工具选人）：GET /by-tool/{toolId} + POST /save-by-tool + GET /users（候选用户）</li>
 *   <li>用户管理页（按人选工具）：GET /by-user/{userId} + POST /save-by-user</li>
 * </ul>
 * 查询复用 {@code qtool:admin:list}，写复用 {@code qtool:admin:edit}（不新加若依菜单权限）。</p>
 *
 * @author qtools
 */
@RestController
@RequestMapping("/qtool/grant")
public class ToolGrantController extends BaseController
{
    @Autowired
    private IToolGrantService toolGrantService;

    /** 某工具已授权的用户名单（按工具维度；含过期行，过期行 expired=true） */
    @PreAuthorize("@ss.hasPermi('qtool:admin:list')")
    @GetMapping("/by-tool/{toolId}")
    public AjaxResult listByTool(@PathVariable("toolId") Long toolId)
    {
        return success(toolGrantService.listByTool(toolId));
    }

    /** 按工具全量覆盖白名单 */
    @PreAuthorize("@ss.hasPermi('qtool:admin:edit')")
    @Log(title = "工具授权", businessType = BusinessType.UPDATE)
    @PostMapping("/save-by-tool")
    public AjaxResult saveByTool(@RequestBody ToolGrantSaveDTO dto)
    {
        int saved = toolGrantService.saveByTool(dto, SecurityUtils.getUsername());
        return success(saved);
    }

    /** 某用户已获授权的工具名单（按用户维度；含过期行） */
    @PreAuthorize("@ss.hasPermi('qtool:admin:list')")
    @GetMapping("/by-user/{userId}")
    public AjaxResult listByUser(@PathVariable("userId") Long userId)
    {
        return success(toolGrantService.listByUser(userId));
    }

    /** 按用户全量覆盖白名单 */
    @PreAuthorize("@ss.hasPermi('qtool:admin:edit')")
    @Log(title = "工具授权", businessType = BusinessType.UPDATE)
    @PostMapping("/save-by-user")
    public AjaxResult saveByUser(@RequestBody ToolUserGrantSaveDTO dto)
    {
        int saved = toolGrantService.saveByUser(dto, SecurityUtils.getUsername());
        return success(saved);
    }

    /** 授权弹窗的候选用户（app_user 最小投影，可按用户名/昵称过滤） */
    @PreAuthorize("@ss.hasPermi('qtool:admin:list')")
    @GetMapping("/users")
    public AjaxResult users(@RequestParam(value = "keyword", required = false) String keyword)
    {
        return success(toolGrantService.listUsers(keyword));
    }
}
