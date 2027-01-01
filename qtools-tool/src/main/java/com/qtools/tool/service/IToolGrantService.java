package com.qtools.tool.service;

import java.util.List;
import com.qtools.tool.domain.dto.ToolGrantSaveDTO;
import com.qtools.tool.domain.dto.ToolUserGrantSaveDTO;
import com.qtools.tool.domain.vo.ToolGrantRowVO;
import com.qtools.tool.domain.vo.ToolGrantUserVO;

/**
 * 工具可见白名单 业务层（2027-01-01 工具可见权限，管理端用）
 *
 * @author qtools
 */
public interface IToolGrantService
{
    /** 某工具的白名单（按工具维度；带用户信息，含过期行） */
    List<ToolGrantRowVO> listByTool(Long toolId);

    /** 按工具全量覆盖白名单（先清空该工具全部授权，再按 userIds 重建）；返回写入行数 */
    int saveByTool(ToolGrantSaveDTO dto, String operator);

    /** 某用户的白名单（按用户维度；带工具信息，含过期行） */
    List<ToolGrantRowVO> listByUser(Long userId);

    /** 按用户全量覆盖白名单（先清空该用户全部授权，再按 toolIds 重建）；返回写入行数 */
    int saveByUser(ToolUserGrantSaveDTO dto, String operator);

    /** 授权弹窗的候选用户（app_user 最小投影，可按用户名/昵称过滤） */
    List<ToolGrantUserVO> listUsers(String keyword);
}
