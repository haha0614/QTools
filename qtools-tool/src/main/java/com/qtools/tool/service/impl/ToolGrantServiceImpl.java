package com.qtools.tool.service.impl;

import java.time.LocalDateTime;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;
import com.qtools.common.exception.ServiceException;
import com.qtools.tool.domain.dto.ToolGrantSaveDTO;
import com.qtools.tool.domain.dto.ToolUserGrantSaveDTO;
import com.qtools.tool.domain.vo.ToolGrantRowVO;
import com.qtools.tool.domain.vo.ToolGrantUserVO;
import com.qtools.tool.mapper.ToolGrantMapper;
import com.qtools.tool.service.IToolGrantService;

/**
 * 工具可见白名单 业务层实现（2027-01-01 工具可见权限）
 *
 * <p>两个保存入口都是「全量覆盖」语义：按工具覆盖只动该工具的名单，按用户覆盖只动该用户的名单，
 * 两个维度互不打架（同一个 (tool,user) 单元格最终以最后一次保存为准）。</p>
 *
 * @author qtools
 */
@Service
public class ToolGrantServiceImpl implements IToolGrantService
{
    @Autowired
    private ToolGrantMapper toolGrantMapper;

    @Override
    public List<ToolGrantRowVO> listByTool(Long toolId)
    {
        return toolGrantMapper.selectRowsByToolId(toolId);
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public int saveByTool(ToolGrantSaveDTO dto, String operator)
    {
        if (dto == null || dto.getToolId() == null)
        {
            throw new ServiceException("toolId 不能为空");
        }
        Long toolId = dto.getToolId();
        if (toolGrantMapper.countToolById(toolId) == 0)
        {
            throw new ServiceException("工具不存在（id=" + toolId + "）");
        }
        checkExpire(dto.getExpireAt());

        // 先清空该工具全部授权（全量覆盖）
        toolGrantMapper.deleteByToolId(toolId);

        List<Long> wanted = distinct(dto.getUserIds());
        if (wanted.isEmpty())
        {
            return 0;
        }
        // 只认真实存在的 app_user，脏 id 直接丢掉（不让白名单里出现孤儿行）
        Set<Long> existing = new HashSet<>(toolGrantMapper.selectExistingUserIds(wanted));
        int saved = 0;
        for (Long userId : wanted)
        {
            if (existing.contains(userId))
            {
                toolGrantMapper.insertGrant(toolId, userId, dto.getExpireAt(), operator);
                saved++;
            }
        }
        return saved;
    }

    @Override
    public List<ToolGrantRowVO> listByUser(Long userId)
    {
        return toolGrantMapper.selectRowsByUserId(userId);
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public int saveByUser(ToolUserGrantSaveDTO dto, String operator)
    {
        if (dto == null || dto.getUserId() == null)
        {
            throw new ServiceException("userId 不能为空");
        }
        Long userId = dto.getUserId();
        if (toolGrantMapper.countUserById(userId) == 0)
        {
            throw new ServiceException("用户不存在（id=" + userId + "）");
        }
        checkExpire(dto.getExpireAt());

        // 先清空该用户全部授权（全量覆盖）
        toolGrantMapper.deleteByUserId(userId);

        List<Long> wanted = distinct(dto.getToolIds());
        if (wanted.isEmpty())
        {
            return 0;
        }
        Set<Long> existing = new HashSet<>(toolGrantMapper.selectExistingToolIds(wanted));
        int saved = 0;
        for (Long toolId : wanted)
        {
            if (existing.contains(toolId))
            {
                toolGrantMapper.insertGrant(toolId, userId, dto.getExpireAt(), operator);
                saved++;
            }
        }
        return saved;
    }

    @Override
    public List<ToolGrantUserVO> listUsers(String keyword)
    {
        String kw = keyword == null ? null : keyword.trim();
        return toolGrantMapper.selectCandidateUsers(kw == null || kw.isEmpty() ? null : kw);
    }

    /** 到期时间要么 null（永久），要么必须晚于当前时间——不给「保存即过期」的坑 */
    private void checkExpire(LocalDateTime expireAt)
    {
        if (expireAt != null && !expireAt.isAfter(LocalDateTime.now()))
        {
            throw new ServiceException("到期时间必须晚于当前时间");
        }
    }

    /** 去重 + 去 null，保持入参顺序 */
    private List<Long> distinct(List<Long> ids)
    {
        if (ids == null)
        {
            return new ArrayList<>();
        }
        LinkedHashSet<Long> set = new LinkedHashSet<>();
        for (Long id : ids)
        {
            if (id != null)
            {
                set.add(id);
            }
        }
        return new ArrayList<>(set);
    }
}
