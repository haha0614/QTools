package com.qtools.tool.web.controller;

import com.qtools.common.annotation.Anonymous;
import com.qtools.common.annotation.RequiresTool;
import com.qtools.tool.mapper.ToolWebSubtitleMapper;
import com.qtools.tool.web.subtitle.WebSubtitleService;
import com.qtools.tool.web.support.WebOwnerResolver;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.TimeUnit;
import org.springframework.http.CacheControl;
import org.springframework.http.HttpStatus;
import org.springframework.http.MediaType;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.DeleteMapping;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestHeader;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;

/**
 * 视频双语字幕接口（docs/视频字幕-实施交接.md §T7）
 *
 * <p>前端约定：JSON 接口一律 HTTP 200 + {@code {code:200,data}}，失败原因在 {@code data.status/err}；
 * 只有成品 {@code .vtt} 走真正的 404（还没生成好），因为它要直接喂给 {@code <track>}。</p>
 *
 * <p>归属（P0-01，代码审查）：本 controller 原来挂类级 {@link Anonymous}，而
 * {@code PermitAllUrlProperties} 会把类级注解展开成这个类的**每一个**方法，于是
 * 「删字幕」「排队抽音轨 + whisper」都能被任何人匿名调用。现在改成方法级：两个读接口
 * （状态、vtt）继续匿名，两个写接口按 {@code owner_key} 做归属校验，缺失或不一致一律 403。</p>
 *
 * <p>写接口仍然标方法级 {@link Anonymous} 是**故意**的：{@code SecurityConfig} 里
 * {@code /api/**} 要求 {@code authenticated()}，不标就落到 401「请登录」，永远走不到这里的 403；
 * 而匿名公开前台（QTools-C）本来就没有账号。真正的门是下面的归属校验，不是登录态。</p>
 *
 * @author qtools
 */
@RequiresTool("/tool/mrds")
@RestController
@RequestMapping("/tool/web/subtitle")
public class WebSubtitleController
{
    private final WebSubtitleService service;

    private final ToolWebSubtitleMapper subtitleMapper;

    private final WebOwnerResolver ownerResolver;

    public WebSubtitleController(WebSubtitleService service, ToolWebSubtitleMapper subtitleMapper,
            WebOwnerResolver ownerResolver)
    {
        this.service = service;
        this.subtitleMapper = subtitleMapper;
        this.ownerResolver = ownerResolver;
    }

    /** 当前状态（只读：{@code <track>} 与轮询进度都要能匿名取） */
    @Anonymous
    @GetMapping("/{postId}")
    public Map<String, Object> get(@PathVariable("postId") Long postId,
            @RequestParam(value = "seg", defaultValue = "0") int seg)
    {
        return ok(service.get(postId, seg));
    }

    /**
     * 触发构建（force=1 强制重建）
     *
     * <p>先过归属闸门再排队：归属键缺失或不一致直接 403，**不会**触发抽音轨与 whisper，
     * 否则任何人都能拿一条 postId 让机器白转几十分钟。</p>
     */
    @Anonymous
    @PostMapping("/{postId}/build")
    public ResponseEntity<Map<String, Object>> build(@PathVariable("postId") Long postId,
            @RequestParam(value = "seg", defaultValue = "0") int seg,
            @RequestParam(value = "force", defaultValue = "0") int force,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader)
    {
        String ownerKey = ownerResolver.resolveStrict(authorization, ownerHeader, null);
        if (ownerKey == null)
        {
            return forbid("缺少归属标识（X-Ms-Owner），无法确认这条字幕属于你");
        }
        if (!claim(postId, seg, ownerKey))
        {
            return forbid("这条字幕属于其他访客，不能重建");
        }
        return ResponseEntity.ok(ok(service.build(postId, seg, force == 1)));
    }

    /** 成品 VTT：生成中给 404，生成好缓存一天 */
    @Anonymous
    @GetMapping("/{postId}/{seg}.vtt")
    public ResponseEntity<String> vtt(@PathVariable("postId") Long postId, @PathVariable("seg") int seg)
    {
        String text = service.vtt(postId, seg);
        if (text == null)
        {
            return ResponseEntity.status(HttpStatus.NOT_FOUND).build();
        }
        return ResponseEntity.ok()
                .contentType(MediaType.parseMediaType("text/vtt;charset=utf-8"))
                .cacheControl(CacheControl.maxAge(86400, TimeUnit.SECONDS).cachePublic())
                .body(text);
    }

    /**
     * 删掉这条帖子的字幕
     *
     * <p>整帖字幕（含文件）一次删净，所以闸门看的是「这条帖子里有没有别人的行」：
     * 有就 403；一条行都没有给 404；{@code owner_key} 为空的历史行按无主放行，
     * 免得部署瞬间把在途任务卡死（与 WebDownloadController 的下载记录同一口径）。</p>
     */
    @Anonymous
    @DeleteMapping("/{postId}")
    public ResponseEntity<Map<String, Object>> delete(@PathVariable("postId") Long postId,
            @RequestParam(value = "seg", defaultValue = "0") int seg,
            @RequestHeader(value = "Authorization", required = false) String authorization,
            @RequestHeader(value = "X-Ms-Owner", required = false) String ownerHeader)
    {
        String ownerKey = ownerResolver.resolveStrict(authorization, ownerHeader, null);
        if (ownerKey == null)
        {
            return forbid("缺少归属标识（X-Ms-Owner），无法确认这条字幕属于你");
        }
        if (subtitleMapper.countByPost(postId) == 0)
        {
            return ResponseEntity.status(HttpStatus.NOT_FOUND).body(error(404, "没有可删除的字幕记录"));
        }
        if (subtitleMapper.countByPostOtherOwner(postId, ownerKey) > 0)
        {
            return forbid("这条字幕属于其他访客，不能删除");
        }
        return ResponseEntity.ok(ok(service.remove(postId, seg)));
    }

    /**
     * 让 {@code (postId, seg)} 这一行归调用者：行不存在就带着归属键建出来，
     * 历史行（{@code owner_key} 为空）认领，已有别人的归属则失败。
     *
     * <p>返回 true 才能继续排队；这样「先建行、再让 service 复用这一行」的顺序下，
     * service 内部的 {@code insertIfAbsent} 只做空更新，不会把 owner_key 冲掉。</p>
     */
    private boolean claim(Long postId, int seg, String ownerKey)
    {
        Map<String, Object> row = subtitleMapper.selectOne(postId, seg);
        if (row == null)
        {
            subtitleMapper.insertIfAbsentOwned(postId, seg, ownerKey);
            return true;
        }
        Object current = row.get("ownerKey");
        if (current == null || String.valueOf(current).isEmpty())
        {
            subtitleMapper.claimOwner(postId, seg, ownerKey);
            return true;
        }
        return ownerKey.equals(String.valueOf(current));
    }

    private static Map<String, Object> ok(Map<String, Object> data)
    {
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("code", 200);
        body.put("data", data);
        return body;
    }

    private static ResponseEntity<Map<String, Object>> forbid(String msg)
    {
        return ResponseEntity.status(HttpStatus.FORBIDDEN).body(error(403, msg));
    }

    private static Map<String, Object> error(int code, String msg)
    {
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("code", code);
        body.put("msg", msg);
        return body;
    }
}
