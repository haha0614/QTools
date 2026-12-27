package com.qtools.web.service;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.io.RandomAccessFile;
import java.lang.management.ManagementFactory;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.Charset;
import java.nio.charset.StandardCharsets;
import java.nio.file.FileStore;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.time.Duration;
import java.time.Instant;
import java.time.LocalDateTime;
import java.time.LocalTime;
import java.time.OffsetDateTime;
import java.time.ZoneId;
import java.time.format.DateTimeFormatter;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.Deque;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.locks.ReentrantLock;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import jakarta.annotation.PreDestroy;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.stereotype.Service;
import com.alibaba.fastjson2.JSON;
import com.alibaba.fastjson2.JSONArray;
import com.alibaba.fastjson2.JSONObject;
import com.qtools.tool.web.service.WebResignService;
import com.sun.jna.Native;
import com.sun.jna.platform.win32.Kernel32;
import com.sun.jna.platform.win32.Tlhelp32;
import com.sun.jna.platform.win32.WinDef;
import com.sun.jna.platform.win32.WinNT;

/**
 * 管理端「运行状态」页的数据与操作：8765 重签 sidecar、QToolsWatchdog 计划任务。
 * 只做只读探测和白名单操作（启停/巡检/启禁用/注册），不提供通用命令执行。
 */
@Service
public class RuntimeMonitorService
{
    private static final Logger log = LoggerFactory.getLogger(RuntimeMonitorService.class);
    private static final String TASK_NAME = "QToolsWatchdog";
    private static final DateTimeFormatter FMT = DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm:ss");
    private static final long WATCHDOG_TTL_MS = 15000L;
    private static final long LOG_TAIL_MAX_BYTES = 2L * 1024 * 1024;
    private static final Pattern CSV_FIELD = Pattern.compile("\"([^\"]*)\"");

    private final HttpClient http = HttpClient.newBuilder().connectTimeout(Duration.ofMillis(800)).build();
    private final ReentrantLock sidecarLock = new ReentrantLock();
    private final ExecutorService watchdogExecutor = Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "runtime-watchdog-probe");
        t.setDaemon(true);
        return t;
    });
    private final AtomicBoolean watchdogRefreshing = new AtomicBoolean(false);
    private volatile WatchdogTask cachedWatchdog;
    private volatile long cachedWatchdogAt;

    /** Java 后端重签服务（播放重签实际由它执行，8765 sidecar 只在纯 HTTP 失败时兜底） */
    private final WebResignService webResignService;

    public RuntimeMonitorService(WebResignService webResignService)
    {
        this.webResignService = webResignService;
    }

    @PreDestroy
    public void shutdown()
    {
        watchdogExecutor.shutdownNow();
    }

    // ───────────────────────── 概览 ─────────────────────────

    public Map<String, Object> overview()
    {
        Map<String, Object> data = new LinkedHashMap<>();
        data.put("serverTime", LocalDateTime.now().format(FMT));
        data.put("sidecar", sidecarOverview());
        data.put("watchdog", watchdogOverview());
        data.put("services", servicesOverview());
        data.put("system", systemOverview());
        data.put("resign", resignOverview());
        return data;
    }

    /** Java 后端重签（WebResignService）实时遥测：正在处理的请求 / 最近 12 条 / 缓存与累计计数。 */
    private Map<String, Object> resignOverview()
    {
        try
        {
            return webResignService.telemetry();
        }
        catch (Throwable t)
        {
            log.debug("读取重签遥测失败 {}", t.toString());
            Map<String, Object> empty = new LinkedHashMap<>();
            empty.put("source", "java");
            empty.put("pending", Integer.valueOf(0));
            empty.put("inflight", Collections.emptyList());
            empty.put("recent", Collections.emptyList());
            empty.put("last", null);
            empty.put("error", t.toString());
            return empty;
        }
    }

    /** 本机各项服务（watchdog 巡检对象）：端口监听、进程、内存，一次 netstat + 一次 tasklist 拿全。 */
    private Map<String, Object> servicesOverview()
    {
        Map<Integer, Long> listen = listenPids();
        Map<Long, String[]> procs = processTable();
        Object[][] defs = {
            { "mysql", "MySQL", Integer.valueOf(3307), "qtools 数据库", "127.0.0.1:3307" },
            { "redis", "Redis", Integer.valueOf(6379), "登录令牌 / 缓存", "127.0.0.1:6379" },
            { "backend", "后端 Spring Boot", Integer.valueOf(8080), "qtools-admin.jar", "http://127.0.0.1:8080" },
            { "nginx", "Nginx", Integer.valueOf(80), "80/443 反向代理与站点静态资源", "http://localhost/" },
            { "sidecar", "重签 sidecar", Integer.valueOf(sidecarPort()), "8765 重签 / 预取 / 下载队列", "http://127.0.0.1:" + sidecarPort() + "/ping" },
            { "ollama", "Ollama", Integer.valueOf(11434), "本地大模型服务", "http://127.0.0.1:11434" },
        };
        List<Map<String, Object>> list = new ArrayList<>();
        for (Object[] d : defs)
        {
            int port = ((Integer) d[2]).intValue();
            long pid = listen.getOrDefault(Integer.valueOf(port), 0L).longValue();
            if (pid <= 0 && "backend".equals(d[0]))
            {
                pid = ProcessHandle.current().pid();
            }
            boolean listening = pid > 0 || (listen.isEmpty() && tcpProbe(port));
            String[] pr = procs.get(pid);
            Map<String, Object> m = new LinkedHashMap<>();
            m.put("key", d[0]);
            m.put("name", d[1]);
            m.put("port", Integer.valueOf(port));
            m.put("listening", Boolean.valueOf(listening));
            m.put("pid", pid > 0 ? Long.valueOf(pid) : null);
            m.put("processName", pr != null ? pr[0] : null);
            m.put("memoryMb", pr != null && pr[1] != null ? Double.valueOf(pr[1]) : null);
            m.put("role", d[3]);
            m.put("url", d[4]);
            list.add(m);
        }
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("items", list);
        out.put("checkedAt", LocalDateTime.now().format(FMT));
        return out;
    }

    /** 宿主与 JVM 概况：方便在运行状态页直接看出内存/磁盘/CPU 是否吃紧。 */
    private Map<String, Object> systemOverview()
    {
        Map<String, Object> m = new LinkedHashMap<>();
        try
        {
            m.put("hostname", InetAddress.getLocalHost().getHostName());
        }
        catch (Exception e)
        {
            m.put("hostname", System.getenv("COMPUTERNAME"));
        }
        m.put("os", System.getProperty("os.name") + " " + System.getProperty("os.version") + " (" + System.getProperty("os.arch") + ")");
        m.put("javaVersion", System.getProperty("java.version"));
        m.put("home", home().toString());
        Runtime rt = Runtime.getRuntime();
        m.put("jvmPid", Long.valueOf(ProcessHandle.current().pid()));
        m.put("jvmUptimeSec", Long.valueOf(ManagementFactory.getRuntimeMXBean().getUptime() / 1000L));
        m.put("heapUsedMb", round1((rt.totalMemory() - rt.freeMemory()) / 1048576.0));
        m.put("heapTotalMb", round1(rt.totalMemory() / 1048576.0));
        m.put("heapMaxMb", round1(rt.maxMemory() / 1048576.0));
        m.put("cpuCount", Integer.valueOf(rt.availableProcessors()));
        try
        {
            java.lang.management.OperatingSystemMXBean os = ManagementFactory.getOperatingSystemMXBean();
            if (os instanceof com.sun.management.OperatingSystemMXBean sun)
            {
                double cpu = sun.getCpuLoad();
                m.put("cpuLoad", cpu >= 0 ? Double.valueOf(Math.round(cpu * 1000.0) / 10.0) : null);
                long total = sun.getTotalMemorySize();
                long free = sun.getFreeMemorySize();
                if (total > 0)
                {
                    m.put("memTotalMb", Long.valueOf(Math.round(total / 1048576.0)));
                    m.put("memUsedMb", Long.valueOf(Math.round((total - free) / 1048576.0)));
                    m.put("memUsedPercent", Double.valueOf(Math.round((total - free) * 1000.0 / total) / 10.0));
                }
            }
        }
        catch (Throwable t)
        {
            log.debug("读取系统负载失败 {}", t.toString());
        }
        try
        {
            Path root = home().getRoot();
            FileStore store = Files.getFileStore(root);
            long total = store.getTotalSpace();
            long usable = store.getUsableSpace();
            Map<String, Object> disk = new LinkedHashMap<>();
            disk.put("drive", root != null ? root.toString() : null);
            disk.put("totalGb", Double.valueOf(Math.round(total / 1073741824.0 * 10.0) / 10.0));
            disk.put("freeGb", Double.valueOf(Math.round(usable / 1073741824.0 * 10.0) / 10.0));
            disk.put("usedPercent", total > 0 ? Double.valueOf(Math.round((total - usable) * 1000.0 / total) / 10.0) : null);
            m.put("disk", disk);
        }
        catch (Exception e)
        {
            m.put("disk", null);
        }
        return m;
    }

    private static double round1(double v)
    {
        return Math.round(v * 10.0) / 10.0;
    }

    private Map<String, Object> sidecarOverview()
    {
        int port = sidecarPort();
        Probe probe = probeStatus();
        boolean listening = tcpProbe(port);
        boolean running = probe.ok || listening;
        JSONObject st = probe.ok ? probe.body : null;
        long pid = 0;
        if (st != null)
        {
            pid = st.getLongValue("pid");
        }
        if (pid <= 0 && running)
        {
            pid = netstatListenPid(port);
        }
        Map<String, Object> m = new LinkedHashMap<>();
        m.put("port", port);
        m.put("running", running);
        m.put("reachable", probe.ok);
        m.put("latencyMs", probe.ok ? Long.valueOf(probe.latencyMs) : null);
        m.put("pid", pid > 0 ? Long.valueOf(pid) : null);
        m.put("memoryMb", pid > 0 ? processMemoryMb(pid) : null);
        m.put("chromeCount", pid > 0 ? countChromeDescendants(pid) : 0);
        m.put("logFile", home().resolve("data/logs/resign-sidecar.log").toString());
        m.put("error", running ? probe.error : null);
        m.put("status", st);
        return m;
    }

    private Map<String, Object> watchdogOverview()
    {
        WatchdogTask t = watchdogTask();
        Path logFile = home().resolve("data/logs/watchdog.log");
        String[] tail = lastLog(logFile);
        Map<String, Object> m = new LinkedHashMap<>();
        m.put("taskName", TASK_NAME);
        m.put("registered", t.registered);
        m.put("enabled", t.enabled);
        m.put("state", t.state);
        m.put("lastRunTime", t.lastRunTime);
        m.put("lastTaskResult", t.lastTaskResult);
        m.put("nextRunTime", t.nextRunTime);
        m.put("actions", t.actions);
        m.put("guardStop", Files.exists(home().resolve("data/.guard-stop")));
        m.put("logFile", logFile.toString());
        m.put("logMtime", fileMtime(logFile));
        m.put("logSizeBytes", fileSize(logFile));
        m.put("lastLogAt", tail != null ? tail[0] : null);
        m.put("lastLogLine", tail != null ? tail[1] : null);
        m.put("error", t.error);
        return m;
    }

    // ───────────────────────── 日志尾部 ─────────────────────────

    public Map<String, Object> logs(String service, Integer lines)
    {
        int n = lines == null ? 100 : Math.max(10, Math.min(300, lines.intValue()));
        List<String> names;
        if ("sidecar".equals(service))
        {
            names = Arrays.asList("resign-sidecar.log", "resign-sidecar.out.log");
        }
        else if ("watchdog".equals(service))
        {
            names = Collections.singletonList("watchdog.log");
        }
        else
        {
            throw new IllegalArgumentException("service 只支持 sidecar 或 watchdog");
        }
        Path logDir = home().resolve("data/logs");
        List<Map<String, Object>> files = new ArrayList<>();
        for (String name : names)
        {
            Path f = logDir.resolve(name);
            if (!Files.isRegularFile(f))
            {
                continue;
            }
            Map<String, Object> fm = new LinkedHashMap<>();
            fm.put("name", name);
            fm.put("path", f.toString());
            fm.put("sizeBytes", fileSize(f));
            fm.put("mtime", fileMtime(f));
            try
            {
                fm.put("lines", tailLines(f, n));
            }
            catch (IOException e)
            {
                fm.put("lines", Collections.emptyList());
                fm.put("error", "读取日志失败: " + shortErr(e));
            }
            files.add(fm);
        }
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("service", service);
        out.put("files", files);
        return out;
    }

    private List<String> tailLines(Path f, int n) throws IOException
    {
        String text = readTail(f, LOG_TAIL_MAX_BYTES);
        if (text.isEmpty())
        {
            return Collections.emptyList();
        }
        String[] arr = text.split("\\r?\\n", -1);
        int end = arr.length;
        while (end > 0 && arr[end - 1].trim().isEmpty())
        {
            end--;
        }
        int start = Math.max(0, end - n);
        List<String> out = new ArrayList<>(Math.max(0, end - start));
        for (int i = start; i < end; i++)
        {
            out.add(arr[i]);
        }
        return out;
    }

    private String[] lastLog(Path f)
    {
        if (!Files.isRegularFile(f))
        {
            return null;
        }
        try
        {
            String text = readTail(f, LOG_TAIL_MAX_BYTES);
            String[] arr = text.split("\\r?\\n");
            String last = null;
            for (int i = arr.length - 1; i >= 0; i--)
            {
                if (!arr[i].trim().isEmpty())
                {
                    last = arr[i].trim();
                    break;
                }
            }
            if (last == null)
            {
                return null;
            }
            String at = parseLogTime(last);
            String line = last.length() > 500 ? last.substring(0, 500) + "…" : last;
            return new String[] { at, line };
        }
        catch (IOException e)
        {
            return null;
        }
    }

    private String parseLogTime(String line)
    {
        String first = line.split("\\s+", 2)[0];
        try
        {
            Instant inst = Instant.parse(first);
            return FMT.format(inst.atZone(ZoneId.systemDefault()));
        }
        catch (Exception ignored)
        {
            // 继续尝试带偏移量或本地时间
        }
        try
        {
            OffsetDateTime odt = OffsetDateTime.parse(first);
            return FMT.format(odt.atZoneSameInstant(ZoneId.systemDefault()));
        }
        catch (Exception ignored)
        {
            // 继续
        }
        try
        {
            return FMT.format(LocalDateTime.parse(first));
        }
        catch (Exception e)
        {
            return null;
        }
    }

    private String readTail(Path f, long maxBytes) throws IOException
    {
        long size = Files.size(f);
        if (size <= 0)
        {
            return "";
        }
        long start = Math.max(0, size - maxBytes);
        try (RandomAccessFile raf = new RandomAccessFile(f.toFile(), "r"))
        {
            raf.seek(start);
            byte[] buf = new byte[(int) (size - start)];
            raf.readFully(buf);
            String text = new String(buf, StandardCharsets.UTF_8);
            if (start > 0)
            {
                int nl = text.indexOf('\n');
                text = nl >= 0 ? text.substring(nl + 1) : "";
            }
            return text;
        }
    }

    // ───────────────────────── sidecar 操作 ─────────────────────────

    public String startSidecar()
    {
        sidecarLock.lock();
        try
        {
            return startSidecarInternal();
        }
        finally
        {
            sidecarLock.unlock();
        }
    }

    private String startSidecarInternal()
    {
        if (probeStatus().ok)
        {
            return "重签 sidecar 已在运行";
        }
        Path home = home();
        Path node = home.resolve("tools/node/node.exe");
        Path script = home.resolve("QTools/doc/watermark/resign-sidecar.mjs");
        Path playwright = home.resolve("QTools/doc/watermark/node_modules/playwright-core");
        if (!Files.isRegularFile(node))
        {
            throw new IllegalStateException("缺少 Node 可执行文件: " + node);
        }
        if (!Files.isRegularFile(script))
        {
            throw new IllegalStateException("缺少 sidecar 脚本: " + script);
        }
        if (!Files.isDirectory(playwright))
        {
            throw new IllegalStateException("缺少 playwright-core 依赖，请先在 QTools/doc/watermark 执行 npm i");
        }
        try
        {
            Path logDir = home.resolve("data/logs");
            Files.createDirectories(logDir);
            ProcessBuilder pb = new ProcessBuilder(node.toString(), script.toString());
            pb.directory(script.getParent().toFile());
            pb.redirectErrorStream(true);
            pb.redirectOutput(ProcessBuilder.Redirect.appendTo(logDir.resolve("resign-sidecar.log").toFile()));
            // 与 WebPlayController.ensureSidecar 保持一致：worker 继承同一套便携路径
            Map<String, String> env = pb.environment();
            env.put("QTOOLS_HOME", home.toString());
            env.put("QTOOLS_WEBROOT", home.resolve("data/media/web").toString());
            env.put("QTOOLS_MYSQL", home.resolve("tools/mysql/bin/mysql.exe").toString());
            env.put("FFMPEG", home.resolve("data/media/runtime/ffmpeg.exe").toString());
            env.put("FFPROBE", home.resolve("data/media/runtime/ffprobe.exe").toString());
            env.put("QTOOLS_LOG", home.resolve("data/logs/refresh-latest.log").toString());
            env.put("QTOOLS_NOISE", home.resolve("QTools/doc/watermark/noise-lines.json").toString());
            Process p = pb.start();
            long deadline = System.currentTimeMillis() + 12000L;
            while (System.currentTimeMillis() < deadline)
            {
                if (probeStatus().ok)
                {
                    log.info("运行状态页启动重签 sidecar 成功 pid={}", p.pid());
                    return "重签 sidecar 已启动";
                }
                if (!p.isAlive())
                {
                    throw new IllegalStateException("重签 sidecar 启动失败：进程已退出（退出码 " + p.exitValue() + "），请查看日志");
                }
                Thread.sleep(300);
            }
            throw new IllegalStateException("重签 sidecar 启动超时（12 秒内未监听），请查看日志");
        }
        catch (InterruptedException e)
        {
            Thread.currentThread().interrupt();
            throw new IllegalStateException("启动重签 sidecar 被中断");
        }
        catch (IOException e)
        {
            throw new IllegalStateException("启动重签 sidecar 失败: " + shortErr(e));
        }
    }

    public String stopSidecar()
    {
        sidecarLock.lock();
        try
        {
            return stopSidecarInternal();
        }
        finally
        {
            sidecarLock.unlock();
        }
    }

    private String stopSidecarInternal()
    {
        int port = sidecarPort();
        Probe probe = probeStatus();
        long pid = netstatListenPid(port);
        if (pid <= 0 && probe.ok)
        {
            pid = probe.body.getLongValue("pid");
        }
        if (pid <= 0)
        {
            if (!probe.ok && !tcpProbe(port))
            {
                return "重签 sidecar 未在运行";
            }
            throw new IllegalStateException("无法确定重签 sidecar 的进程号，未执行停止");
        }
        String cmd = queryProcessCommandLine(pid);
        if (cmd == null || !cmd.toLowerCase(Locale.ROOT).contains("resign-sidecar.mjs"))
        {
            throw new IllegalStateException("进程 " + pid + " 不是重签 sidecar（命令行不含 resign-sidecar.mjs），已拒绝停止");
        }
        CommandResult kill = runCommand(Arrays.asList("taskkill.exe", "/PID", String.valueOf(pid), "/T", "/F"), 10000L, nativeCharset());
        try
        {
            long deadline = System.currentTimeMillis() + 5000L;
            while (System.currentTimeMillis() < deadline && (tcpProbe(port) || probeStatus().ok))
            {
                Thread.sleep(150);
            }
        }
        catch (InterruptedException e)
        {
            Thread.currentThread().interrupt();
        }
        if (tcpProbe(port) || probeStatus().ok)
        {
            throw new IllegalStateException("停止失败：进程 " + pid + " 仍在监听（taskkill exit=" + kill.exit + "）");
        }
        log.info("运行状态页停止重签 sidecar pid={} taskkillExit={}", pid, kill.exit);
        return "已停止重签 sidecar（PID " + pid + "）";
    }

    public String restartSidecar()
    {
        sidecarLock.lock();
        try
        {
            String stopped = stopSidecarInternal();
            String started = startSidecarInternal();
            if (stopped.contains("未在运行"))
            {
                return started;
            }
            return "已重启重签 sidecar（" + stopped + "；" + started + "）";
        }
        finally
        {
            sidecarLock.unlock();
        }
    }

    // ───────────────────────── watchdog 操作 ─────────────────────────

    public String runWatchdog()
    {
        WatchdogTask t = queryWatchdogTask();
        requireRegistered(t);
        if (!t.enabled || "Disabled".equalsIgnoreCase(t.state))
        {
            throw new IllegalStateException("QToolsWatchdog 已禁用，请先启用");
        }
        CommandResult r = runCommand(Arrays.asList("schtasks.exe", "/Run", "/TN", TASK_NAME), 10000L, nativeCharset());
        if (r.exit != 0)
        {
            throw new IllegalStateException("触发巡检失败: " + brief(r.output));
        }
        invalidateWatchdog();
        return "已触发 QToolsWatchdog 立即巡检";
    }

    public String enableWatchdog()
    {
        WatchdogTask t = queryWatchdogTask();
        requireRegistered(t);
        if (t.enabled && !"Disabled".equalsIgnoreCase(t.state))
        {
            return "QToolsWatchdog 已是启用状态";
        }
        CommandResult r = runCommand(Arrays.asList("schtasks.exe", "/Change", "/TN", TASK_NAME, "/ENABLE"), 10000L, nativeCharset());
        if (r.exit != 0)
        {
            throw new IllegalStateException("启用计划任务失败: " + brief(r.output));
        }
        invalidateWatchdog();
        return "QToolsWatchdog 已启用";
    }

    public String disableWatchdog()
    {
        WatchdogTask t = queryWatchdogTask();
        requireRegistered(t);
        if (!t.enabled && "Disabled".equalsIgnoreCase(t.state))
        {
            return "QToolsWatchdog 已是禁用状态";
        }
        CommandResult r = runCommand(Arrays.asList("schtasks.exe", "/Change", "/TN", TASK_NAME, "/DISABLE"), 10000L, nativeCharset());
        if (r.exit != 0)
        {
            throw new IllegalStateException("禁用计划任务失败: " + brief(r.output));
        }
        invalidateWatchdog();
        return "QToolsWatchdog 已禁用";
    }

    public String registerWatchdog()
    {
        Path home = home();
        Path runHidden = home.resolve("scripts/run-hidden.vbs");
        Path node = home.resolve("tools/node/node.exe");
        Path script = home.resolve("scripts/watchdog.mjs");
        if (!Files.isRegularFile(runHidden))
        {
            throw new IllegalStateException("缺少脚本: " + runHidden);
        }
        if (!Files.isRegularFile(node))
        {
            throw new IllegalStateException("缺少 Node 可执行文件: " + node);
        }
        if (!Files.isRegularFile(script))
        {
            throw new IllegalStateException("缺少 watchdog 脚本: " + script);
        }
        String tr = "wscript.exe //nologo \"" + runHidden + "\" \"" + node + "\" \"" + script + "\"";
        String startTime = LocalTime.now().format(DateTimeFormatter.ofPattern("HH:mm"));
        CommandResult r = runCommand(Arrays.asList(
                "schtasks.exe", "/Create", "/TN", TASK_NAME, "/TR", tr, "/SC", "MINUTE", "/MO", "5",
                "/ST", startTime, "/RL", "LIMITED", "/F"), 15000L, nativeCharset());
        if (r.exit != 0)
        {
            throw new IllegalStateException("注册计划任务失败: " + brief(r.output));
        }
        invalidateWatchdog();
        log.info("运行状态页注册计划任务 {}: {}", TASK_NAME, tr);
        return "QToolsWatchdog 已注册（每 5 分钟巡检）";
    }

    private void requireRegistered(WatchdogTask t)
    {
        if (t.error != null)
        {
            throw new IllegalStateException("查询计划任务失败: " + t.error);
        }
        if (!t.registered)
        {
            throw new IllegalStateException("QToolsWatchdog 尚未注册，请先注册");
        }
    }

    // ───────────────────────── 计划任务查询 ─────────────────────────

    private WatchdogTask watchdogTask()
    {
        WatchdogTask c = cachedWatchdog;
        long age = System.currentTimeMillis() - cachedWatchdogAt;
        if (c != null && age < WATCHDOG_TTL_MS)
        {
            return c;
        }
        if (c != null)
        {
            refreshWatchdogAsync();
            return c;
        }
        WatchdogTask fresh = queryWatchdogTask();
        if (fresh.error == null)
        {
            cachedWatchdog = fresh;
            cachedWatchdogAt = System.currentTimeMillis();
            return fresh;
        }
        // 失败结果短暂缓存 3 秒，避免页面每次刷新都卡在 PowerShell 上
        cachedWatchdog = fresh;
        cachedWatchdogAt = System.currentTimeMillis() - WATCHDOG_TTL_MS + 3000L;
        return fresh;
    }

    private void refreshWatchdogAsync()
    {
        if (!watchdogRefreshing.compareAndSet(false, true))
        {
            return;
        }
        try
        {
            watchdogExecutor.submit(() -> {
                try
                {
                    WatchdogTask fresh = queryWatchdogTask();
                    if (fresh.error == null)
                    {
                        cachedWatchdog = fresh;
                        cachedWatchdogAt = System.currentTimeMillis();
                    }
                }
                catch (Throwable e)
                {
                    log.debug("后台刷新计划任务状态失败 {}", e.toString());
                }
                finally
                {
                    watchdogRefreshing.set(false);
                }
            });
        }
        catch (RuntimeException e)
        {
            watchdogRefreshing.set(false);
        }
    }

    private void invalidateWatchdog()
    {
        cachedWatchdog = null;
        cachedWatchdogAt = 0L;
    }

    private WatchdogTask queryWatchdogTask()
    {
        WatchdogTask t = new WatchdogTask();
        String[] psLines = {
            "[Console]::OutputEncoding=[Text.Encoding]::UTF8;",
            "$ErrorActionPreference='Stop';",
            "$name='QToolsWatchdog';",
            "try {",
            "  $t = Get-ScheduledTask -TaskName $name -ErrorAction Stop;",
            "  $i = $null; try { $i = Get-ScheduledTaskInfo -TaskName $name -ErrorAction SilentlyContinue } catch {};",
            "  $fmt = { param($d) if ($d -and ([datetime]$d).Year -ge 2000) { ([datetime]$d).ToString('yyyy-MM-dd HH:mm:ss') } else { $null } };",
            "  $last = $null; $next = $null; $res = $null;",
            "  if ($i) { $last = & $fmt $i.LastRunTime; $next = & $fmt $i.NextRunTime; $res = [int64]$i.LastTaskResult };",
            "  $acts = @(); foreach ($a in @($t.Actions)) { $line = [string]$a.Execute; if ($a.Arguments) { $line = $line + ' ' + [string]$a.Arguments }; $acts += $line };",
            "  $state = [string]$t.State;",
            "  $o = [pscustomobject]@{ exists=$true; state=$state; enabled=($state -ne 'Disabled'); lastRunTime=$last; lastTaskResult=$res; nextRunTime=$next; actions=$acts };",
            "  $o | ConvertTo-Json -Compress -Depth 5;",
            "} catch {",
            "  $o = [pscustomobject]@{ exists=$false; notFound=($_.CategoryInfo.Category -eq 'ObjectNotFound' -or [string]$_.FullyQualifiedErrorId -like '*NotFound*'); error=$_.Exception.Message };",
            "  $o | ConvertTo-Json -Compress;",
            "}"
        };
        CommandResult r = runPowerShell(String.join("\n", psLines), 15000L);
        if (r.timedOut)
        {
            t.error = "查询计划任务超时";
            return t;
        }
        String out = stripBom(r.output).trim();
        int s = out.indexOf('{');
        int e = out.lastIndexOf('}');
        if (s < 0 || e <= s)
        {
            t.error = "查询计划任务无有效输出" + (out.isEmpty() ? "" : ": " + brief(out));
            return t;
        }
        try
        {
            JSONObject obj = JSON.parseObject(out.substring(s, e + 1));
            if (obj == null)
            {
                t.error = "查询计划任务结果为空";
                return t;
            }
            if (!obj.getBooleanValue("exists"))
            {
                t.registered = false;
                t.enabled = false;
                t.state = "Unknown";
                if (!obj.getBooleanValue("notFound"))
                {
                    t.error = obj.getString("error");
                }
                return t;
            }
            t.registered = true;
            String state = obj.getString("state");
            t.state = state == null || state.isBlank() ? "Unknown" : state;
            t.enabled = obj.getBooleanValue("enabled") && !"Disabled".equalsIgnoreCase(t.state);
            t.lastRunTime = blankToNull(obj.getString("lastRunTime"));
            t.nextRunTime = blankToNull(obj.getString("nextRunTime"));
            Object res = obj.get("lastTaskResult");
            if (res instanceof Number)
            {
                t.lastTaskResult = Long.valueOf(((Number) res).longValue());
            }
            else if (res != null && !String.valueOf(res).isBlank())
            {
                try
                {
                    t.lastTaskResult = Long.valueOf(String.valueOf(res).trim());
                }
                catch (NumberFormatException ignored)
                {
                    // 非数字结果码就不展示
                }
            }
            Object acts = obj.get("actions");
            if (acts instanceof JSONArray)
            {
                for (Object a : (JSONArray) acts)
                {
                    if (a != null && !String.valueOf(a).isBlank())
                    {
                        t.actions.add(String.valueOf(a));
                    }
                }
            }
            else if (acts instanceof List)
            {
                for (Object a : (List<?>) acts)
                {
                    if (a != null && !String.valueOf(a).isBlank())
                    {
                        t.actions.add(String.valueOf(a));
                    }
                }
            }
            else if (acts != null && !String.valueOf(acts).isBlank())
            {
                t.actions.add(String.valueOf(acts));
            }
        }
        catch (Exception ex)
        {
            t.error = "解析计划任务结果失败: " + shortErr(ex);
        }
        return t;
    }

    // ───────────────────────── 探测辅助 ─────────────────────────

    private Probe probeStatus()
    {
        Probe p = new Probe();
        long t0 = System.nanoTime();
        try
        {
            HttpRequest req = HttpRequest.newBuilder(URI.create(sidecarBase() + "/status"))
                    .timeout(Duration.ofMillis(1200)).GET().build();
            HttpResponse<String> res = http.send(req, HttpResponse.BodyHandlers.ofString(StandardCharsets.UTF_8));
            p.latencyMs = (System.nanoTime() - t0) / 1_000_000L;
            if (res.statusCode() >= 200 && res.statusCode() < 300)
            {
                JSONObject obj = JSON.parseObject(res.body());
                if (obj != null && obj.getBooleanValue("ok"))
                {
                    p.ok = true;
                    p.body = obj;
                    return p;
                }
                p.error = "sidecar /status 返回异常";
            }
            else
            {
                p.error = "sidecar /status HTTP " + res.statusCode();
            }
        }
        catch (Exception e)
        {
            p.latencyMs = (System.nanoTime() - t0) / 1_000_000L;
            p.error = shortErr(e);
        }
        return p;
    }

    private boolean tcpProbe(int port)
    {
        try (Socket s = new Socket())
        {
            s.connect(new InetSocketAddress("127.0.0.1", port), 300);
            return true;
        }
        catch (Exception e)
        {
            return false;
        }
    }

    /** 一次 netstat 解析所有 IPv4 监听端口 → pid */
    private Map<Integer, Long> listenPids()
    {
        Map<Integer, Long> map = new HashMap<>();
        try
        {
            CommandResult r = runCommand(Arrays.asList("netstat.exe", "-ano", "-p", "tcp"), 3000L, nativeCharset());
            if (r.exit != 0)
            {
                return map;
            }
            Pattern pat = Pattern.compile("^\\s*TCP\\s+\\S+:(\\d+)\\s+\\S+\\s+LISTENING\\s+(\\d+)\\s*$");
            for (String line : r.output.split("\\r?\\n"))
            {
                Matcher m = pat.matcher(line);
                if (m.matches())
                {
                    map.putIfAbsent(Integer.valueOf(Integer.parseInt(m.group(1))), Long.valueOf(Long.parseLong(m.group(2))));
                }
            }
        }
        catch (Exception e)
        {
            log.debug("解析 netstat 失败 {}", e.toString());
        }
        return map;
    }

    /** 一次 tasklist 拿到 pid → {进程名, 内存MB} */
    private Map<Long, String[]> processTable()
    {
        Map<Long, String[]> map = new HashMap<>();
        try
        {
            CommandResult r = runCommand(Arrays.asList("tasklist.exe", "/FO", "CSV", "/NH"), 5000L, nativeCharset());
            if (r.exit != 0)
            {
                return map;
            }
            for (String line : r.output.split("\\r?\\n"))
            {
                List<String> fields = new ArrayList<>();
                Matcher m = CSV_FIELD.matcher(line);
                while (m.find())
                {
                    fields.add(m.group(1));
                }
                if (fields.size() < 5)
                {
                    continue;
                }
                long pid;
                try
                {
                    pid = Long.parseLong(fields.get(1).trim());
                }
                catch (NumberFormatException e)
                {
                    continue;
                }
                Double mb = null;
                try
                {
                    String num = fields.get(4).replace(",", "").replace("K", "").trim();
                    mb = Double.valueOf(Math.round(Double.parseDouble(num) / 1024.0 * 10.0) / 10.0);
                }
                catch (NumberFormatException e)
                {
                    mb = null;
                }
                map.put(Long.valueOf(pid), new String[] { fields.get(0), mb == null ? null : String.valueOf(mb) });
            }
        }
        catch (Exception e)
        {
            log.debug("读取进程表失败 {}", e.toString());
        }
        return map;
    }

    private long netstatListenPid(int port)
    {
        try
        {
            CommandResult r = runCommand(Arrays.asList("netstat.exe", "-ano", "-p", "tcp"), 3000L, nativeCharset());
            if (r.exit != 0)
            {
                return 0L;
            }
            Pattern pat = Pattern.compile("^\\s*TCP\\s+\\S+:" + port + "\\s+\\S+\\s+LISTENING\\s+(\\d+)\\s*$");
            for (String line : r.output.split("\\r?\\n"))
            {
                Matcher m = pat.matcher(line);
                if (m.matches())
                {
                    return Long.parseLong(m.group(1));
                }
            }
        }
        catch (Exception e)
        {
            log.debug("解析 netstat 失败 {}", e.toString());
        }
        return 0L;
    }

    private Double processMemoryMb(long pid)
    {
        try
        {
            CommandResult r = runCommand(Arrays.asList("tasklist.exe", "/FI", "PID eq " + pid, "/FO", "CSV", "/NH"), 3000L, nativeCharset());
            if (r.exit != 0)
            {
                return null;
            }
            for (String line : r.output.split("\\r?\\n"))
            {
                if (!line.contains("\"" + pid + "\""))
                {
                    continue;
                }
                Matcher m = CSV_FIELD.matcher(line);
                String last = null;
                while (m.find())
                {
                    last = m.group(1);
                }
                if (last == null)
                {
                    continue;
                }
                String num = last.replace(",", "").replace("K", "").trim();
                double kb = Double.parseDouble(num);
                return Double.valueOf(Math.round(kb / 1024.0 * 10.0) / 10.0);
            }
        }
        catch (Exception e)
        {
            log.debug("读取进程内存失败 pid={} {}", pid, e.toString());
        }
        return null;
    }

    private int countChromeDescendants(long rootPid)
    {
        WinNT.HANDLE snap = null;
        try
        {
            snap = Kernel32.INSTANCE.CreateToolhelp32Snapshot(Tlhelp32.TH32CS_SNAPPROCESS, new WinDef.DWORD(0));
            if (snap == null || WinNT.INVALID_HANDLE_VALUE.equals(snap))
            {
                return 0;
            }
            Map<Integer, List<Integer>> children = new HashMap<>();
            Map<Integer, String> names = new HashMap<>();
            Tlhelp32.PROCESSENTRY32.ByReference e = new Tlhelp32.PROCESSENTRY32.ByReference();
            if (Kernel32.INSTANCE.Process32First(snap, e))
            {
                do
                {
                    e.read();
                    int pid = e.th32ProcessID.intValue();
                    int ppid = e.th32ParentProcessID.intValue();
                    names.put(pid, Native.toString(e.szExeFile));
                    children.computeIfAbsent(ppid, k -> new ArrayList<>()).add(pid);
                }
                while (Kernel32.INSTANCE.Process32Next(snap, e));
            }
            int root = (int) rootPid;
            Set<Integer> seen = new HashSet<>();
            Deque<Integer> stack = new ArrayDeque<>();
            seen.add(root);
            stack.push(root);
            int count = 0;
            while (!stack.isEmpty())
            {
                int cur = stack.pop();
                for (Integer c : children.getOrDefault(cur, Collections.emptyList()))
                {
                    if (!seen.add(c))
                    {
                        continue;
                    }
                    if ("chrome.exe".equalsIgnoreCase(names.get(c)))
                    {
                        count++;
                    }
                    stack.push(c);
                }
            }
            return count;
        }
        catch (Throwable t)
        {
            log.debug("统计 Chrome 子进程失败 {}", t.toString());
            return 0;
        }
        finally
        {
            if (snap != null && !WinNT.INVALID_HANDLE_VALUE.equals(snap))
            {
                try
                {
                    Kernel32.INSTANCE.CloseHandle(snap);
                }
                catch (Throwable ignored)
                {
                    // 忽略关闭失败
                }
            }
        }
    }

    private String queryProcessCommandLine(long pid)
    {
        String[] psLines = {
            "[Console]::OutputEncoding=[Text.Encoding]::UTF8;",
            "$p = Get-CimInstance Win32_Process -Filter \"ProcessId=" + pid + "\" -ErrorAction SilentlyContinue;",
            "if ($p -and $p.CommandLine) { Write-Output $p.CommandLine }"
        };
        CommandResult r = runPowerShell(String.join("\n", psLines), 8000L);
        if (r.timedOut)
        {
            return null;
        }
        String out = stripBom(r.output).trim();
        return out.isEmpty() ? null : out;
    }

    // ───────────────────────── 进程/路径辅助 ─────────────────────────

    private Path home()
    {
        String h = System.getProperty("qtools.home");
        if (h == null || h.isBlank())
        {
            h = System.getenv("QTOOLS_HOME");
        }
        if (h == null || h.isBlank())
        {
            h = System.getProperty("user.dir", ".");
        }
        return Paths.get(h).toAbsolutePath().normalize();
    }

    private String sidecarBase()
    {
        String u = System.getProperty("qtools.resign.url");
        if (u != null && u.isBlank())
        {
            u = null;
        }
        if (u == null)
        {
            u = System.getenv("QTOOLS_RESIGN_URL");
            if (u != null && u.isBlank())
            {
                u = null;
            }
        }
        if (u != null)
        {
            return u.replaceAll("/+$", "");
        }
        int port = 8765;
        String envPort = System.getenv("SIDECAR_PORT");
        if (envPort != null && !envPort.isBlank())
        {
            try
            {
                int v = Integer.parseInt(envPort.trim());
                if (v > 0 && v < 65536)
                {
                    port = v;
                }
            }
            catch (NumberFormatException ignored)
            {
                // 用默认端口
            }
        }
        return "http://127.0.0.1:" + port;
    }

    private int sidecarPort()
    {
        try
        {
            URI u = URI.create(sidecarBase());
            return u.getPort() > 0 ? u.getPort() : 80;
        }
        catch (Exception e)
        {
            return 8765;
        }
    }

    private String fileMtime(Path f)
    {
        try
        {
            if (!Files.isRegularFile(f))
            {
                return null;
            }
            return FMT.format(Instant.ofEpochMilli(Files.getLastModifiedTime(f).toMillis()).atZone(ZoneId.systemDefault()));
        }
        catch (IOException e)
        {
            return null;
        }
    }

    private long fileSize(Path f)
    {
        try
        {
            return Files.isRegularFile(f) ? Files.size(f) : 0L;
        }
        catch (IOException e)
        {
            return 0L;
        }
    }

    private static String blankToNull(String s)
    {
        return s == null || s.isBlank() ? null : s;
    }

    private static String stripBom(String s)
    {
        if (s == null)
        {
            return "";
        }
        return s.startsWith("\uFEFF") ? s.substring(1) : s;
    }

    private static String brief(String s)
    {
        if (s == null)
        {
            return "";
        }
        String one = s.replaceAll("\\s+", " ").trim();
        return one.length() > 240 ? one.substring(0, 240) + "…" : one;
    }

    private static String shortErr(Throwable e)
    {
        if (e == null)
        {
            return "unknown";
        }
        String msg = e.getMessage();
        String name = e.getClass().getSimpleName();
        if (msg == null || msg.isBlank())
        {
            return name;
        }
        return msg.length() > 200 ? name + ": " + msg.substring(0, 200) + "…" : name + ": " + msg;
    }

    private static Charset nativeCharset()
    {
        String enc = System.getProperty("native.encoding");
        if (enc != null && !enc.isBlank())
        {
            try
            {
                return Charset.forName(enc);
            }
            catch (Exception ignored)
            {
                // 退回下面
            }
        }
        try
        {
            return Charset.forName("GBK");
        }
        catch (Exception e)
        {
            return Charset.defaultCharset();
        }
    }

    // ───────────────────────── 子进程执行 ─────────────────────────

    private CommandResult runPowerShell(String script, long timeoutMs)
    {
        String b64 = java.util.Base64.getEncoder().encodeToString(script.getBytes(StandardCharsets.UTF_16LE));
        // PowerShell 的进度流会以 CLIXML 写到 stderr，这里丢弃 stderr，只读 stdout，避免混入 JSON
        return runCommand(Arrays.asList("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
                "-EncodedCommand", b64), timeoutMs, StandardCharsets.UTF_8, false);
    }

    private CommandResult runCommand(List<String> cmd, long timeoutMs, Charset charset)
    {
        return runCommand(cmd, timeoutMs, charset, true);
    }

    private CommandResult runCommand(List<String> cmd, long timeoutMs, Charset charset, boolean mergeError)
    {
        CommandResult r = new CommandResult();
        Process proc = null;
        try
        {
            ProcessBuilder pb = new ProcessBuilder(cmd);
            pb.redirectErrorStream(mergeError);
            if (!mergeError)
            {
                pb.redirectError(ProcessBuilder.Redirect.DISCARD);
            }
            proc = pb.start();
            final Process p = proc;
            final ByteArrayOutputStream buf = new ByteArrayOutputStream();
            Thread reader = new Thread(() -> {
                try (InputStream in = p.getInputStream())
                {
                    byte[] b = new byte[4096];
                    int n;
                    while ((n = in.read(b)) > 0)
                    {
                        if (buf.size() < 512 * 1024)
                        {
                            buf.write(b, 0, Math.min(n, 512 * 1024 - buf.size()));
                        }
                    }
                }
                catch (IOException ignored)
                {
                    // 进程结束/销毁时流被关闭
                }
            }, "runtime-cmd-reader");
            reader.setDaemon(true);
            reader.start();
            boolean finished = p.waitFor(timeoutMs, TimeUnit.MILLISECONDS);
            if (!finished)
            {
                r.timedOut = true;
                p.destroyForcibly();
                p.waitFor(2, TimeUnit.SECONDS);
                r.exit = -1;
            }
            else
            {
                r.exit = p.exitValue();
            }
            reader.join(1000L);
            r.output = new String(buf.toByteArray(), charset);
        }
        catch (InterruptedException e)
        {
            Thread.currentThread().interrupt();
            r.exit = -1;
            r.timedOut = true;
            r.output = "执行被中断";
            if (proc != null)
            {
                proc.destroyForcibly();
            }
        }
        catch (Exception e)
        {
            r.exit = -1;
            r.output = shortErr(e);
        }
        return r;
    }

    // ───────────────────────── 内部数据结构 ─────────────────────────

    private static class Probe
    {
        boolean ok;
        long latencyMs;
        JSONObject body;
        String error;
    }

    private static class CommandResult
    {
        int exit;
        String output = "";
        boolean timedOut;
    }

    private static class WatchdogTask
    {
        boolean registered;
        boolean enabled;
        String state = "Unknown";
        String lastRunTime;
        String nextRunTime;
        Long lastTaskResult;
        List<String> actions = new ArrayList<>();
        String error;
    }
}
