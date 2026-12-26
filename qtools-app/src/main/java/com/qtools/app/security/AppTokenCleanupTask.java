package com.qtools.app.security;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.context.event.ApplicationReadyEvent;
import org.springframework.context.event.EventListener;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Component;
import com.qtools.app.mapper.AppUserTokenMapper;

/**
 * 用户端会话表清理：删除已过期会话、撤销过期的行以及所属账号已不存在的孤儿行。
 *
 * <p>启动完成先清一次，之后每天 04:30 清理；只删 app_user_token，不动 app_user。</p>
 *
 * @author qtools
 */
@Component
public class AppTokenCleanupTask
{
    private static final Logger log = LoggerFactory.getLogger(AppTokenCleanupTask.class);

    @Autowired
    private AppUserTokenMapper appUserTokenMapper;

    @EventListener(ApplicationReadyEvent.class)
    public void cleanupOnStartup()
    {
        cleanup("启动");
    }

    @Scheduled(cron = "0 30 4 * * ?")
    public void cleanupDaily()
    {
        cleanup("每日");
    }

    private void cleanup(String trigger)
    {
        try
        {
            int orphans = appUserTokenMapper.deleteOrphans();
            int expired = appUserTokenMapper.deleteExpired();
            if (orphans > 0 || expired > 0)
            {
                log.info("用户端会话清理（{}）：孤儿 {} 条，过期/已撤销过期 {} 条", trigger, orphans, expired);
            }
        }
        catch (Exception e)
        {
            log.warn("用户端会话清理失败（{}）：{}", trigger, e.toString());
        }
    }
}
