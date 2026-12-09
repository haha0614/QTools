package com.qtools.tool.web.support;

import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.context.event.ApplicationReadyEvent;
import org.springframework.context.event.EventListener;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.stereotype.Service;

/**
 * 收藏记录的「自动入库」状态残留清理：<b>入库本身已下线</b>。
 *
 * <p>媒体站的唯一实现是 QMedia（Go，8094），本仓库的 qtools-media 模块与 media-server 旧副本都已删除，
 * 所以「收藏即保存到视频站」这条链（旧的扫描入库服务 + 后台泵）一起删掉了。这个类只保留两件
 * 仍被 controller 用到的事：</p>
 *
 * <ul>
 *   <li>{@link #describe(Long)} —— 详情页读「保存/入库」状态（只读 {@code tool_web_download}，
 *       不再回作品 {@code mediaWork}，因为已无任何代码写作品表）；</li>
 *   <li>{@link #enqueue(Long)} —— 兼容入口，不再插队、不再插行，只回该帖最近一条 auto 记录的 id（没有就 null）。</li>
 * </ul>
 *
 * <p>开机时把历史遗留的 queued / running 行一次性标成 error 并写明原因：否则界面上会永远停在
 * 「排队中 0%」「入库中 60%」，用户点删也删不掉旧状态。</p>
 *
 * @author qtools
 */
@Service
public class WebAutoImportService
{
    private static final Logger log = LoggerFactory.getLogger(WebAutoImportService.class);

    /** 自动入库下线后写进 error 列的原因文案（列表页直接展示） */
    private static final String RETIRED =
            "自动入库已下线（媒体站由 QMedia 提供），这条记录不会再推进";

    @Autowired
    private JdbcTemplate jdbc;

    /** 重启后把不可能再推进的记录标成 error：入库泵已删，没人会消费这些状态 */
    @EventListener(ApplicationReadyEvent.class)
    public void boot()
    {
        try
        {
            int retired = jdbc.update("update tool_web_download set state='error', percent=0, finished_at=now(), error=?"
                    + " where mode='auto' and state in ('queued','running','preparing','importing','pending_import')", RETIRED);
            if (retired > 0)
            {
                log.info("自动入库已下线：{} 条 auto 记录标记为不再推进", Integer.valueOf(retired));
            }
            // 其它模式（local / media）的进度只活在当时的线程里，进程一重启就是僵尸行，开机一次性标掉。
            int stale = jdbc.update("update tool_web_download set state='error', finished_at=now(),"
                    + " error='流程已中断（旧版本或后端重启前遗留），这条不会再推进，需要重新发起'"
                    + " where mode <> 'auto' and state in ('queued','preparing','importing','pending_import')");
            if (stale > 0)
            {
                log.info("下载记录：{} 条遗留记录标记为中断", Integer.valueOf(stale));
            }
        }
        catch (RuntimeException e)
        {
            log.warn("下载记录状态清理失败 {}", e.toString());
        }
    }

    /**
     * 兼容入口：以前这里会插一条 {@code mode='auto' state='queued'} 的作业交给后台泵。
     *
     * <p>入库泵已删（媒体站唯一的实现是 QMedia），所以现在<b>不插行、不排队</b>，
     * 只回该帖最近一条 auto 记录的 id，供调用方把「收藏」与历史记录对上；没有就回 {@code null}。</p>
     */
    public Long enqueue(Long postId)
    {
        if (postId == null)
        {
            return null;
        }
        try
        {
            List<Map<String, Object>> rows = jdbc.queryForList(
                    "select id from tool_web_download where post_id=? and mode='auto' order by id desc limit 1", postId);
            return rows.isEmpty() || rows.get(0).get("id") == null ? null : ((Number) rows.get(0).get("id")).longValue();
        }
        catch (RuntimeException e)
        {
            log.warn("读下载记录失败 post={} err={}", postId, e.toString());
            return null;
        }
    }

    /**
     * 详情页用：这条帖子的「保存/入库」状态。
     *
     * <p>返回结构保持不变（{@code mediaState} / {@code mediaPercent} / {@code mediaWork}），
     * 但 {@code mediaWork} 恒为 {@code null}：作品表以前由导入链写入，现在没有写入方了。</p>
     */
    public Map<String, Object> describe(Long postId)
    {
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("mediaState", "none");
        out.put("mediaPercent", 0);
        out.put("mediaWork", null);
        if (postId == null)
        {
            return out;
        }
        try
        {
            List<Map<String, Object>> rec = jdbc.queryForList(
                    "select state, percent from tool_web_download where post_id=? and mode in ('auto','media') order by id desc limit 1",
                    postId);
            if (!rec.isEmpty())
            {
                out.put("mediaState", rec.get(0).get("state") == null ? "none" : String.valueOf(rec.get(0).get("state")));
                out.put("mediaPercent", rec.get(0).get("percent") == null ? 0 : rec.get(0).get("percent"));
            }
        }
        catch (RuntimeException e)
        {
            log.warn("读下载状态失败 post={} err={}", postId, e.toString());
        }
        return out;
    }
}
