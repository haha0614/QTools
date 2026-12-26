package com.qtools.app.security;

import java.util.ArrayDeque;
import java.util.Deque;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.atomic.AtomicInteger;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Component;
import com.qtools.app.config.AppProperties;

/**
 * 登录失败限流（三维度：IP+标识、仅标识、仅 IP）与注册成功次数限流
 *
 * <p>计数放在进程内：本站是单实例部署（8080 一个 JVM），够用且不引入额外依赖。
 * 若将来多实例，把这里换成 Redis 计数器即可，接口不变。</p>
 *
 * <p>维度说明（2026-12-26 加固）：</p>
 * <ul>
 *   <li><b>IP + 标识</b>：窗口内 5 次失败（原阈值）——同设备对同一账号的连续猜密码。</li>
 *   <li><b>仅标识</b>：窗口内 20 次失败——换 IP 撞同一账号；阈值高于 5，避免 5 次错密码就能锁死他人账号。</li>
 *   <li><b>仅 IP</b>：窗口内 30 次失败——单 IP 换不同标识撞库。</li>
 * </ul>
 * <p>IP 必须由 {@link ClientIpResolver} 解析：只信任受信代理追加的 X-Forwarded-For，客户端无法自造。</p>
 *
 * @author qtools
 */
@Component
public class LoginAttemptGuard
{
    private static final Logger log = LoggerFactory.getLogger(LoginAttemptGuard.class);

    /** 登录失败计数（key 带维度前缀） */
    private final Map<String, Counter> counters = new ConcurrentHashMap<>();

    /** 注册成功时间戳（按 IP；只保留最近 24 小时） */
    private final Map<String, Deque<Long>> registerTimes = new ConcurrentHashMap<>();

    @Autowired
    private AppProperties properties;

    /** 一次窗口内的计数：首次失败时间 + 失败次数 */
    private static class Counter
    {
        private final long windowStart;

        private final AtomicInteger failures = new AtomicInteger();

        Counter(long windowStart)
        {
            this.windowStart = windowStart;
        }
    }

    /** 一个限流维度的键、阈值与窗口 */
    private static class Dimension
    {
        private final String key;

        private final int maxAttempts;

        private final int windowMinutes;

        private final String label;

        Dimension(String key, int maxAttempts, int windowMinutes, String label)
        {
            this.key = key;
            this.maxAttempts = maxAttempts;
            this.windowMinutes = windowMinutes;
            this.label = label;
        }
    }

    /** 三维度定义；阈值 <= 0 表示该维度关闭 */
    private Dimension[] dimensions(String ip, String identifier)
    {
        AppProperties.Security security = properties.getSecurity();
        String safeIp = ip == null ? "" : ip.trim();
        String safeIdentifier = identifier == null ? "" : identifier.trim().toLowerCase();
        return new Dimension[] {
                new Dimension("pair:" + safeIp + '|' + safeIdentifier, security.getLoginMaxAttempts(),
                        security.getLoginWindowMinutes(), "IP+标识"),
                new Dimension("id:" + safeIdentifier, security.getLoginIdentifierMaxAttempts(),
                        security.getLoginIdentifierWindowMinutes(), "仅标识"),
                new Dimension("ip:" + safeIp, security.getLoginIpMaxAttempts(),
                        security.getLoginIpWindowMinutes(), "仅IP")
        };
    }

    /** 是否已达任一维度上限（达到即拒绝，不再校验密码） */
    public boolean isBlocked(String ip, String identifier)
    {
        long now = System.currentTimeMillis();
        for (Dimension dimension : dimensions(ip, identifier))
        {
            if (!enabled(dimension))
            {
                continue;
            }
            Counter counter = counters.get(dimension.key);
            if (counter == null)
            {
                continue;
            }
            if (expired(counter, dimension.windowMinutes, now))
            {
                counters.remove(dimension.key, counter);
                continue;
            }
            if (counter.failures.get() >= dimension.maxAttempts)
            {
                return true;
            }
        }
        return false;
    }

    /** 记一次失败（三维度各自计数） */
    public void recordFailure(String ip, String identifier)
    {
        long now = System.currentTimeMillis();
        for (Dimension dimension : dimensions(ip, identifier))
        {
            if (!enabled(dimension))
            {
                continue;
            }
            long windowMillis = dimension.windowMinutes * 60_000L;
            Counter counter = counters.compute(dimension.key, (k, existing) -> {
                if (existing == null || now - existing.windowStart > windowMillis)
                {
                    Counter fresh = new Counter(now);
                    fresh.failures.incrementAndGet();
                    return fresh;
                }
                existing.failures.incrementAndGet();
                return existing;
            });
            if (counter.failures.get() == dimension.maxAttempts)
            {
                // 只提示一次，避免把刷接口的日志灌满
                log.info("用户端登录失败次数达到上限 维度={} key={}（窗口 {} 分钟）", dimension.label, dimension.key,
                        dimension.windowMinutes);
            }
        }
        // 计数表不该无限长：窗口已过期的条目顺手清掉（n 只是活跃登录失败的键数）
        if (counters.size() > 2048)
        {
            pruneCounters(now);
        }
    }

    /** 登录成功后清空该 IP + 标识在三维度上的失败计数 */
    public void reset(String ip, String identifier)
    {
        for (Dimension dimension : dimensions(ip, identifier))
        {
            counters.remove(dimension.key);
        }
    }

    // ------------------------------------------------------------------ 注册限流

    /** 同 IP 注册是否已达上限（最近 1 小时 / 最近 24 小时的成功注册数） */
    public synchronized boolean isRegistrationBlocked(String ip)
    {
        String key = ip == null ? "" : ip.trim();
        Deque<Long> times = registerTimes.get(key);
        if (times == null)
        {
            return false;
        }
        pruneRegistration(times, System.currentTimeMillis());
        AppProperties.Security security = properties.getSecurity();
        int lastHour = 0;
        long hourAgo = System.currentTimeMillis() - 3_600_000L;
        for (Long at : times)
        {
            if (at != null && at >= hourAgo)
            {
                lastHour++;
            }
        }
        int perHour = security.getRegisterMaxPerHour();
        int perDay = security.getRegisterMaxPerDay();
        boolean blocked = (perHour > 0 && lastHour >= perHour) || (perDay > 0 && times.size() >= perDay);
        if (times.isEmpty())
        {
            registerTimes.remove(key);
        }
        return blocked;
    }

    /** 注册成功后记一次（只记成功，失败请求不计入） */
    public synchronized void recordRegistration(String ip)
    {
        String key = ip == null ? "" : ip.trim();
        long now = System.currentTimeMillis();
        Deque<Long> times = registerTimes.computeIfAbsent(key, k -> new ArrayDeque<>());
        pruneRegistration(times, now);
        times.addLast(now);
        if (registerTimes.size() > 1024)
        {
            for (Map.Entry<String, Deque<Long>> entry : registerTimes.entrySet())
            {
                pruneRegistration(entry.getValue(), now);
                if (entry.getValue().isEmpty())
                {
                    registerTimes.remove(entry.getKey(), entry.getValue());
                }
            }
        }
    }

    private static void pruneRegistration(Deque<Long> times, long now)
    {
        long dayAgo = now - 86_400_000L;
        while (!times.isEmpty() && times.peekFirst() != null && times.peekFirst() < dayAgo)
        {
            times.pollFirst();
        }
    }

    private static boolean enabled(Dimension dimension)
    {
        return dimension.maxAttempts > 0 && dimension.windowMinutes > 0;
    }

    private static boolean expired(Counter counter, int windowMinutes, long now)
    {
        return now - counter.windowStart > windowMinutes * 60_000L;
    }

    private void pruneCounters(long now)
    {
        AppProperties.Security security = properties.getSecurity();
        int pairWindow = security.getLoginWindowMinutes();
        int idWindow = security.getLoginIdentifierWindowMinutes();
        int ipWindow = security.getLoginIpWindowMinutes();
        counters.entrySet().removeIf(entry -> {
            String key = entry.getKey();
            int window = key.startsWith("id:") ? idWindow : key.startsWith("ip:") ? ipWindow : pairWindow;
            return window <= 0 || expired(entry.getValue(), window, now);
        });
    }
}
