package com.qtools.tool.web.subtitle.support;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.math.BigDecimal;
import java.math.RoundingMode;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.TimeUnit;
import java.util.regex.Pattern;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

/**
 * 字幕链路的音视频工具：ffmpeg 抽 16k mono wav → whisper-cli 转写 → cue 清洗。
 *
 * <p>原媒体站 support 包里 MediaTranscribeMaterial 的字幕子集：
 * 媒体站下线（媒体站唯一实现是 QMedia / Go，8094）后，qtools-tool 的字幕生成仍然需要
 * 「抽音轨 + 分片 + 转写」这三步，所以把这一段搬过来，梗概 / 节选那一路随媒体站一起删掉。</p>
 *
 * <p>配置口径不变（沿用 application.yml 里已有的 qtools.media.* 键）：</p>
 *
 * <ul>
 *   <li>{@code qtools.media.ffmpeg} —— ffmpeg 可执行文件；</li>
 *   <li>{@code qtools.home} —— 便携 whisper 包与模型目录的根；</li>
 *   <li>{@code qtools.media.llm.transcribe.whisperPath} —— whisper-cli 的显式路径（空 = 按便携包 / PATH 找）。</li>
 * </ul>
 *
 * <h2>识别噪声的两道清洗</h2>
 *
 * <ol>
 *   <li><b>非语音标记</b>：{@code [cough]}、{@code (music)}、{@code （拍手）} 这类整段只有括号注释的片段丢掉；</li>
 *   <li><b>幻觉循环</b>：whisper 在音乐 / 空白上会死循环复读同一句，连续重复只留一条，
 *       同一句全文最多留 {@value #REPEAT_LIMIT} 次。</li>
 * </ol>
 */
@Component
public class MediaTranscribeMaterial
{
    /** 整体被一层括号包住的片段（whisper 会把声音标记和**真实对白**都这样包） */
    private static final Pattern BRACKETED = Pattern.compile("^[(（【\\[<](.*)[)）】\\]>]$");

    /** 括号里的**声音标记**关键词：只有命中关键词才当标记丢，其余剥掉括号保留 */
    private static final Pattern MARKER = Pattern.compile("(?i)music|cough|laugh|applause|clap|silence|silent"
            + "|noise|blank|tape of|paper rustl|door|footstep|sigh|breath|moan|cry|sob|scream|shout|whisper"
            + "|音楽|拍手|笑い|咳|沈黙|無音|ノイズ|足音|ドア|ため息|効果音|泣き声|叫び声"
            + "|音乐|拍手|笑声|掌声|沉默|噪音|门声|脚步|叹息|喘息|哭声|尖叫|叫声|音效|杂音");

    /** 同一句在全文里最多保留几次（whisper 幻觉复读的硬上限） */
    private static final int REPEAT_LIMIT = 2;

    private static final ObjectMapper JSON = new ObjectMapper();

    /** ffmpeg 可执行文件（原 qtools.media.ffmpeg） */
    @Value("${qtools.media.ffmpeg:}")
    private String ffmpegPath;

    /** 站点根（原 mediaProperties.getHome()，qtools.home） */
    @Value("${qtools.home:}")
    private String homeDir;

    /** whisper-cli 显式路径（原 qtools.media.llm.transcribe.whisperPath） */
    @Value("${qtools.media.llm.transcribe.whisperPath:}")
    private String whisperPath;

    // ------------------------------------------------------------------ 字幕链路

    /**
     * 抽 16k 单声道音轨（字幕链路）：源可以是 http(s)（HLS 清单）也可以是本地文件
     *
     * <p>失败返回可读原因而不是抛异常——调用方要把原因写进 {@code tool_web_subtitle.err}。</p>
     *
     * @return 成功返回空串
     */
    public String extractAudio(String source, Path out, long timeoutMs)
    {
        if (source == null || source.trim().isEmpty())
        {
            return "音频来源为空";
        }
        String ffmpeg = ffmpeg();
        if (ffmpeg.isEmpty())
        {
            return "未配置 ffmpeg（qtools.media.ffmpeg）";
        }
        if (out == null)
        {
            return "音频输出路径为空";
        }
        Path parent = out.toAbsolutePath().getParent();
        try
        {
            if (parent != null)
            {
                Files.createDirectories(parent);
            }
        }
        catch (IOException e)
        {
            return "无法创建临时目录";
        }
        Run run = exec(ffmpegCommand(ffmpeg, source.trim(), new Win(0, 0), out), timeoutMs, parent);
        if (run.timedOut)
        {
            return "音频抽取超时";
        }
        if (!run.ok || !Files.isRegularFile(out) || sizeOf(out) < 1000)
        {
            return "音频抽取失败（ffmpeg 返回 " + run.exit + " " + tail(run.err) + "）";
        }
        return "";
    }

    /**
     * 从本地 wav 切一段（毫秒）出来，给分片转写用：一次把整片喂给 whisper.cpp 会在中途收尾
     *
     * @return 成功返回空串
     */
    public String sliceWav(Path src, Path out, long startMs, long durMs, long timeoutMs)
    {
        String ffmpeg = ffmpeg();
        if (ffmpeg.isEmpty())
        {
            return "未配置 ffmpeg（qtools.media.ffmpeg）";
        }
        if (src == null || out == null)
        {
            return "切分音频参数为空";
        }
        Path parent = out.toAbsolutePath().getParent();
        Run run = exec(ffmpegCommand(ffmpeg, src, new Win(startMs / 1000.0, durMs / 1000.0), out), timeoutMs, parent);
        if (run.timedOut)
        {
            return "切分音频超时";
        }
        if (!run.ok || !Files.isRegularFile(out) || sizeOf(out) < 1000)
        {
            return "切分音频失败（ffmpeg 返回 " + run.exit + " " + tail(run.err) + "）";
        }
        return "";
    }

    /** 一段音频的转写结果：cue 已经清洗过 */
    public static final class Transcript
    {
        public final boolean ok;

        public final String language;

        public final List<SubtitleParser.Cue> cues;

        public final String reason;

        private Transcript(boolean ok, String language, List<SubtitleParser.Cue> cues, String reason)
        {
            this.ok = ok;
            this.language = language == null ? "" : language;
            this.cues = cues == null ? new ArrayList<>() : cues;
            this.reason = reason == null ? "" : reason;
        }

        static Transcript failed(String reason)
        {
            return new Transcript(false, "", null, reason);
        }
    }

    /** 对已抽好的 wav 跑一次 whisper 并解析成 cue（字幕链路） */
    public Transcript transcribeWav(Path wav, String model, String language, int threads, long timeoutMs)
    {
        if (wav == null || !Files.isRegularFile(wav))
        {
            return Transcript.failed("音频文件不存在");
        }
        String whisper = resolveWhisper();
        if (whisper.isEmpty())
        {
            return Transcript.failed("找不到 whisper-cli：qtools.media.llm.transcribe.whisperPath 为空，"
                    + "<home>/tools/whisper/ 下没有 " + whisperExeName() + "，PATH 里也没有");
        }
        String modelPath = resolveModelNamed(model);
        if (modelPath.isEmpty())
        {
            return Transcript.failed("找不到 whisper 模型 " + (model == null || model.trim().isEmpty() ? "(未配置)" : model)
                    + "：应为绝对路径，或放在 <home>/data/models/whisper/ 下");
        }
        String lang = language == null || language.trim().isEmpty() ? "auto" : language.trim();
        int worker = threads <= 0 ? 4 : threads;
        Path dir = wav.toAbsolutePath().getParent();
        Path outBase = dir == null ? Path.of(wav.toAbsolutePath() + "-out") : dir.resolve(stem(wav.getFileName().toString()) + "-out");
        Run run = exec(whisperCommand(whisper, modelPath, wav, outBase, lang, worker), timeoutMs, dir);
        if (run.timedOut)
        {
            return Transcript.failed("whisper 转写超时（" + timeoutMs + "ms）");
        }
        if (!run.ok)
        {
            return Transcript.failed("whisper 转写失败（exit " + run.exit + " " + tail(run.err) + "）");
        }
        Path json = Path.of(outBase + ".json");
        if (!Files.isRegularFile(json))
        {
            return Transcript.failed("whisper 没有产出 JSON（" + json.getFileName() + "）");
        }
        try
        {
            Parsed parsed = parse(Files.readString(json, StandardCharsets.UTF_8));
            String detected = parsed.language == null || parsed.language.trim().isEmpty() ? lang : parsed.language.trim();
            return new Transcript(true, detected, clean(parsed.cues), "");
        }
        catch (IOException | RuntimeException e)
        {
            return Transcript.failed("解析 whisper JSON 失败（" + e.getClass().getSimpleName() + "）");
        }
    }

    /** 去掉扩展名（whisper 的 {@code -of} 只接受前缀） */
    private static String stem(String name)
    {
        int dot = name.lastIndexOf('.');
        return dot > 0 ? name.substring(0, dot) : name;
    }

    // ------------------------------------------------------------------ 路径解析

    private String ffmpeg()
    {
        return ffmpegPath == null ? "" : ffmpegPath.trim();
    }

    private String home()
    {
        return homeDir == null ? "" : homeDir.replace('\\', '/').trim();
    }

    /**
     * 定位 whisper-cli：配置路径 → 便携包 {@code <home>/tools/whisper/} → PATH
     *
     * <p>配置了但文件不存在时<b>不回落到别处</b>：那说明用户想指定一个特定构建，
     * 静默换一个反而让人以为配置生效了。</p>
     */
    private String resolveWhisper()
    {
        String configured = whisperPath == null ? "" : whisperPath.trim();
        if (!configured.isEmpty())
        {
            Path path = Path.of(configured);
            return Files.isRegularFile(path) ? path.toString() : "";
        }
        String home = home();
        if (!home.isEmpty())
        {
            Path portable = Path.of(home, "tools", "whisper", whisperExeName());
            if (Files.isRegularFile(portable))
            {
                return portable.toAbsolutePath().toString();
            }
        }
        return fromPath(whisperExeName());
    }

    /** 按名字 / 绝对路径定位模型：绝对或带分隔符的直接判定，否则 {@code <home>/data/models/whisper/} → {@code <home>/tools/whisper/models/} */
    private String resolveModelNamed(String name)
    {
        String model = name == null ? "" : name.trim();
        if (model.isEmpty())
        {
            return "";
        }
        Path direct = Path.of(model);
        if (direct.isAbsolute() || model.indexOf('/') >= 0 || model.indexOf('\\') >= 0)
        {
            return Files.isRegularFile(direct) ? direct.toString() : "";
        }
        String home = home();
        if (home.isEmpty())
        {
            return "";
        }
        Path[] candidates = { Path.of(home, "data", "models", "whisper", model),
                Path.of(home, "tools", "whisper", "models", model) };
        for (Path candidate : candidates)
        {
            if (Files.isRegularFile(candidate))
            {
                return candidate.toAbsolutePath().toString();
            }
        }
        return "";
    }

    private static String whisperExeName()
    {
        return java.io.File.separatorChar == '\\' ? "whisper-cli.exe" : "whisper-cli";
    }

    /** PATH 里按名字找（Windows 上是 {@code whisper-cli.exe}） */
    private static String fromPath(String exeName)
    {
        String path = System.getenv("PATH");
        if (path == null || path.isEmpty())
        {
            return "";
        }
        for (String dir : path.split(java.io.File.pathSeparator))
        {
            String trimmed = dir == null ? "" : dir.trim();
            if (trimmed.isEmpty())
            {
                continue;
            }
            try
            {
                Path candidate = Path.of(trimmed, exeName);
                if (Files.isRegularFile(candidate))
                {
                    return candidate.toAbsolutePath().toString();
                }
            }
            catch (RuntimeException e)
            {
                // 非法 PATH 片段（含引号 / 变量）直接跳过，不影响其余目录
            }
        }
        return "";
    }

    // ------------------------------------------------------------------ 命令构造

    /** ffmpeg：{@code -ss/-t} 输入定位 → 16k 单声道 pcm_s16le wav（whisper.cpp 只吃 wav/flac/mp3/ogg） */
    private static List<String> ffmpegCommand(String ffmpeg, String src, Win win, Path out)
    {
        List<String> cmd = new ArrayList<>(24);
        cmd.add(ffmpeg);
        cmd.add("-hide_banner");
        cmd.add("-loglevel");
        cmd.add("error");
        cmd.add("-nostdin");
        if (win.start > 0)
        {
            cmd.add("-ss");
            cmd.add(ssArgOf(win.start));
        }
        if (win.dur > 0)
        {
            cmd.add("-t");
            cmd.add(ssArgOf(win.dur));
        }
        cmd.add("-i");
        cmd.add(src);
        cmd.add("-vn");
        cmd.add("-sn");
        cmd.add("-dn");
        cmd.add("-ac");
        cmd.add("1");
        cmd.add("-ar");
        cmd.add("16000");
        cmd.add("-c:a");
        cmd.add("pcm_s16le");
        cmd.add("-f");
        cmd.add("wav");
        cmd.add("-y");
        cmd.add(out.toString());
        return cmd;
    }

    private static List<String> ffmpegCommand(String ffmpeg, Path src, Win win, Path out)
    {
        return ffmpegCommand(ffmpeg, src.toString(), win, out);
    }

    /** 秒数文案（{@code -ss/-t} 用）：最多三位小数，去掉尾随零 */
    private static String ssArgOf(double seconds)
    {
        return BigDecimal.valueOf(seconds).setScale(3, RoundingMode.HALF_UP).stripTrailingZeros().toPlainString();
    }

    /** whisper-cli：{@code -oj} 产 JSON（{@code -of} 给前缀），{@code -np} 只留结果 */
    private static List<String> whisperCommand(String whisper, String model, Path wav, Path outBase, String language,
            int threads)
    {
        List<String> cmd = new ArrayList<>(16);
        cmd.add(whisper);
        cmd.add("-m");
        cmd.add(model);
        cmd.add("-f");
        cmd.add(wav.toString());
        cmd.add("-l");
        cmd.add(language == null || language.trim().isEmpty() ? "auto" : language.trim());
        cmd.add("-t");
        cmd.add(Integer.toString(threads));
        cmd.add("-oj");
        cmd.add("-of");
        cmd.add(outBase.toString());
        cmd.add("-np");
        return cmd;
    }

    // ------------------------------------------------------------------ 子进程

    /** 一次子进程执行的结果 */
    private static final class Run
    {
        boolean ok;

        boolean timedOut;

        int exit = -1;

        String out = "";

        String err = "";
    }

    /**
     * 同步执行子进程（stdout / stderr 都读干净，避免管道写满阻塞子进程）
     *
     * <p>超时一律 {@code destroyForcibly}：whisper 卡住时不会自己退，留着就是占满 CPU。</p>
     */
    private static Run exec(List<String> cmd, long timeoutMs, Path workDir)
    {
        Run run = new Run();
        if (cmd == null || cmd.isEmpty() || timeoutMs <= 0)
        {
            return run;
        }
        Process process = null;
        try
        {
            ProcessBuilder builder = new ProcessBuilder(cmd);
            if (workDir != null)
            {
                builder.directory(workDir.toFile());
            }
            process = builder.start();
            final Process started = process;
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            ByteArrayOutputStream err = new ByteArrayOutputStream();
            Thread outReader = drain(started.getInputStream(), out, "qtools-whisper-out");
            Thread errReader = drain(started.getErrorStream(), err, "qtools-whisper-err");
            boolean done = process.waitFor(Math.max(1, timeoutMs), TimeUnit.MILLISECONDS);
            if (!done)
            {
                run.timedOut = true;
                process.destroyForcibly();
                process.waitFor(3000, TimeUnit.MILLISECONDS);
            }
            outReader.join(2000);
            errReader.join(2000);
            run.exit = done ? process.exitValue() : -1;
            run.out = out.toString(StandardCharsets.UTF_8);
            run.err = err.toString(StandardCharsets.UTF_8);
            run.ok = done && run.exit == 0;
            return run;
        }
        catch (IOException e)
        {
            run.err = e.getMessage() == null ? "" : e.getMessage();
            return run;
        }
        catch (InterruptedException e)
        {
            Thread.currentThread().interrupt();
            return run;
        }
        finally
        {
            if (process != null && process.isAlive())
            {
                process.destroyForcibly();
            }
        }
    }

    private static Thread drain(InputStream in, ByteArrayOutputStream out, String name)
    {
        Thread thread = new Thread(() -> {
            byte[] buffer = new byte[8192];
            try
            {
                int read;
                while ((read = in.read(buffer)) >= 0)
                {
                    out.write(buffer, 0, read);
                }
            }
            catch (IOException e)
            {
                // 子进程被杀 / 管道断开：已读到的字节仍然有效
            }
        }, name);
        thread.setDaemon(true);
        thread.start();
        return thread;
    }

    // ------------------------------------------------------------------ JSON / 清洗

    /** whisper {@code -oj} 的产物：{@code {result:{language}, transcription:[{offsets:{from,to},text}]}} */
    private static final class Parsed
    {
        String language = "";

        final List<SubtitleParser.Cue> cues = new ArrayList<>();
    }

    private static Parsed parse(String json) throws IOException
    {
        Parsed parsed = new Parsed();
        JsonNode root = JSON.readTree(json);
        parsed.language = root.path("result").path("language").asText("");
        for (JsonNode segment : root.path("transcription"))
        {
            String text = segment.path("text").asText("");
            long from = segment.path("offsets").path("from").asLong(0);
            long to = segment.path("offsets").path("to").asLong(0);
            parsed.cues.add(new SubtitleParser.Cue(from, to, text));
        }
        return parsed;
    }

    /** 丢非语音标记 / 连续重复 / 复读超过 {@link #REPEAT_LIMIT} 次的句子 */
    private static List<SubtitleParser.Cue> clean(List<SubtitleParser.Cue> raw)
    {
        List<SubtitleParser.Cue> out = new ArrayList<>();
        Map<String, Integer> seen = new HashMap<>();
        for (SubtitleParser.Cue cue : raw)
        {
            String text = SubtitleText.clean(cue.text);
            if (text.isEmpty())
            {
                continue;
            }
            java.util.regex.Matcher bracketed = BRACKETED.matcher(text);
            if (bracketed.matches())
            {
                String inner = bracketed.group(1).trim();
                if (inner.isEmpty() || MARKER.matcher(inner).find() || !hasReadableChars(inner))
                {
                    continue;
                }
                // 括号里是真对白：剥掉括号保留，别把内容一起丢了
                text = SubtitleText.clean(inner);
                if (text.isEmpty())
                {
                    continue;
                }
            }
            else if (!hasReadableChars(text))
            {
                continue;
            }
            if (!out.isEmpty() && out.get(out.size() - 1).text.equals(text))
            {
                continue;
            }
            Integer count = seen.get(text);
            int next = count == null ? 1 : count + 1;
            if (next > REPEAT_LIMIT)
            {
                continue;
            }
            seen.put(text, next);
            out.add(new SubtitleParser.Cue(cue.startMs, cue.endMs, text));
        }
        return out;
    }

    /** 有没有「人类可读」的字符（字母 / 假名 / 汉字 / 数字）：只剩符号或 ♪ 的片段不算正文 */
    private static boolean hasReadableChars(String text)
    {
        if (text == null)
        {
            return false;
        }
        for (int i = 0; i < text.length(); i++)
        {
            if (Character.isLetterOrDigit(text.charAt(i)))
            {
                return true;
            }
        }
        return false;
    }

    private static long sizeOf(Path file)
    {
        try
        {
            return Files.size(file);
        }
        catch (IOException e)
        {
            return 0;
        }
    }

    /** 子进程 stderr 尾部（日志与文案用；太长没用，whisper 只是把进度刷屏） */
    private static String tail(String text)
    {
        if (text == null)
        {
            return "";
        }
        String flat = text.replace('\n', ' ').replace('\r', ' ').trim();
        return flat.length() <= 160 ? flat : flat.substring(flat.length() - 160);
    }

    /** 一个取音窗口：从 start 秒起取 dur 秒（dur <= 0 = 一直取到结尾） */
    private static final class Win
    {
        final double start;

        final double dur;

        Win(double start, double dur)
        {
            this.start = start;
            this.dur = dur;
        }
    }
}
