package com.qtools.tool.web.support;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.context.event.ApplicationReadyEvent;
import org.springframework.context.event.EventListener;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.stereotype.Service;

/**
 * 启动时把 {@code tool_web_download} 里不可能再推进的遗留状态标成 error。
 *
 * <p>入库泵与媒体站都已下线：queued / running 等状态没有消费者，开机一次性收尾，
 * 否则界面上会永远停在「排队中 0%」「入库中 60%」。之后本类不再被任何业务代码调用。</p>
 *
 * @author qtools
 */
@Service
public class WebDownloadStateCleaner
{
    private static final Logger log = LoggerFactory.getLogger(WebDownloadStateCleaner.class);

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
}
