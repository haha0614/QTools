package com.qtools.media.service.impl;

import java.math.BigDecimal;
import java.math.RoundingMode;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.regex.Pattern;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.dao.DuplicateKeyException;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;
import com.qtools.media.domain.MediaPerson;
import com.qtools.media.domain.dto.MediaPersonPatch;
import com.qtools.media.exception.MediaException;
import com.qtools.media.support.MediaAvatarCrop;
import com.qtools.media.support.MediaRating;
import com.qtools.media.mapper.MediaPersonMapper;
import com.qtools.media.service.IMediaFrameService;
import com.qtools.media.service.IMediaGuestAccessService;
import com.qtools.media.service.IMediaIndexService;
import com.qtools.media.service.IMediaPersonCardBgService;
import com.qtools.media.service.IMediaPersonCoverService;
import com.qtools.media.service.IMediaPersonService;

/**
 * 媒体人物 服务实现（P3-A）
 *
 * <p>数据落点（详见 {@code doc/media_person_tags.sql}）：</p>
 * <ul>
 *   <li>人物字典 → {@code media_person}（P3-A 补了 alias / note / avatar_path / gender / birthday / use_count）</li>
 *   <li>视频 ↔ 人物 → {@code media_video_actor}：{@code person_id} 指向字典、{@code name} 冗余人名、
 *       {@code role} 存角色；{@code person_id IS NULL} 的扫描历史行永远不动</li>
 *   <li>相册 ↔ 人物 → {@code media_album_person}（多对多）+ {@code media_album.person_id}
 *       （单选镜像列 = 多人物里的第一个）</li>
 * </ul>
 *
 * <p>use_count 一律按关联行数重算而不是 +1/-1：批量替换、删人物、重复绑定都会让增量漂移，
 * 而人物表只有几十行，重算代价可忽略（与标签 use_count 同一套理由）。</p>
 *
 * @author qtools
 */
@Service
public class MediaPersonServiceImpl implements IMediaPersonService
{
    private static final Logger log = LoggerFactory.getLogger(MediaPersonServiceImpl.class);

    /** 人物名去空格后长度上限（API 契约；DB 列宽 120 是余量） */
    private static final int NAME_MAX = 64;

    private static final int ALIAS_MAX = 128;

    private static final int NOTE_MAX = 512;

    private static final int GENDER_MAX = 16;

    // ---- P5-A 资料字段的长度 / 范围上限（与 doc/media_person_profile.sql 列宽对齐） ----

    private static final int MEASUREMENTS_MAX = 128;

    private static final int TATTOOS_MAX = 255;

    private static final int PIERCINGS_MAX = 255;

    private static final int ETHNICITY_MAX = 32;

    private static final int COLOR_MAX = 32;

    private static final int NATIONALITY_MAX = 64;

    private static final int SOCIAL_MAX = 128;

    private static final int HEIGHT_MIN = 100;

    private static final int HEIGHT_MAX = 250;

    private static final int WEIGHT_MIN = 30;

    private static final int WEIGHT_MAX = 200;

    private static final int CAREER_MIN = 1900;

    private static final int CAREER_MAX = 2100;

    /** 与 media_person.avatar_path VARCHAR(400) 对齐 */
    private static final int AVATAR_MAX = 400;

    // ---- P5.48 手动头像（doc/media_person_avatar.sql） ----

    /** 手动头像来源：人物名下相册里的一张图（ref = {@code "<albumId>:<seq>"}） */
    private static final String AVATAR_KIND_PHOTO = "photo";

    /** 手动头像来源：外部图片地址（ref = http(s) / data:image） */
    private static final String AVATAR_KIND_URL = "url";

    /**
     * 手动头像来源：**视频里的某一帧**（P5.64，ref = {@code "frame:<videoId>:<sec>[#crop=x,y,w,h]"}）
     *
     * <p>为什么单独一种 kind 而不是塞进 photo：photo 的 ref 语义是 {@code <albumId>:<seq>}
     * （相册里的第几张），帧的语义是 {@code <videoId>:<秒>} —— 同一个字符串位置上是两个不同的东西，
     * 混用只能靠猜。分开之后老行（photo / url）一字不动。</p>
     */
    private static final String AVATAR_KIND_FRAME = "frame";

    /** 帧头像 URL 前缀：与前端 useMediaApi.frameAvatarUrl 同一条规则（/api/media/frame/<videoId>?t=<sec>&w=480） */
    private static final String AVATAR_FRAME_PREFIX = "/api/media/frame/";

    /** 帧头像输出宽度（与 MediaFrameCommand.FRAME_WIDTH 一致：头像最大也就 56-120px） */
    private static final int AVATAR_FRAME_WIDTH = 480;

    /** 帧 ref 里的视频 id 白名单（与 MediaFrameServiceImpl 的 SAFE_ID 同一套：杜绝路径分隔符） */
    private static final Pattern FRAME_VIDEO_ID = Pattern.compile("^[A-Za-z0-9_-]{1,64}$");

    /** 与 media_person.avatar_ref VARCHAR(512) 对齐 */
    private static final int AVATAR_REF_MAX = 512;

    /** 与 media_album.id VARCHAR(16) 对齐 */
    private static final int ALBUM_ID_MAX = 16;

    /** 缩略图 URL 前缀：与前端 useMediaApi.photoThumbUrl 同一套规则（/api/media/thumb/p/<albumId>/<pad4(seq)>） */
    private static final String AVATAR_THUMB_PREFIX = "/api/media/thumb/p/";

    /** 与 media_video_actor.role VARCHAR(32) 对齐 */
    private static final int ROLE_MAX = 32;

    /** 单个视频 / 相册一次最多绑定的人物数 */
    private static final int PERSON_IDS_MAX = 50;

    /**
     * 「素人」人物名（无演员视频的承载体，真实存在于 media_person）
     *
     * <p>语义：{@code 素人} 与任何真实演员互斥。见
     * {@code doc/media_amateur_person.sql} 与 {@link #replaceVideoPersons(String, List, Map)}。</p>
     */
    private static final String AMATEUR_NAME = "素人";

    /**
     * 非真人「容器」人物名（P5.60）：**相册归档容器**，不是演员
     *
     * <p>{@code 未归类} 是相册没有归属人物时的兜底分组（用户端 PhotosPage 的 UNGROUPED、
     * 管理端相册人物下拉的「（未归类 / 清空）」都用它），名下挂着真实相册，所以既不能删、
     * 也不该被当成演员摆在人物墙上。与 {@link #AMATEUR_NAME}（兜底**人物**，有业务含义、要展示）
     * 是两类东西：这里只放「容器」。</p>
     */
    private static final Set<String> PLACEHOLDER_NAMES = Set.of("未归类");

    /** note 里的机器可读占位标记（P5.60）：名字被改掉之后仍认得出，与 {@link #PLACEHOLDER_NAMES} 同一判定 */
    private static final String PLACEHOLDER_NOTE_MARK = "[placeholder]";

    private static final int PAGE_SIZE_DEFAULT = 20;

    private static final int PAGE_SIZE_MAX = 200;

    private static final String DATE_PATTERN = "yyyy-MM-dd";

    @Autowired
    private MediaPersonMapper mediaPersonMapper;

    /** 人物写操作会改索引（videos[].persons / albums[].persons / people[]），写完必须失效快照 */
    @Autowired
    private IMediaIndexService mediaIndexService;

    /** 未登录可见性（P5.78）：站端人物页的视频 / 相册分页要按「仅登录可见」的根筛掉 */
    @Autowired
    private IMediaGuestAccessService mediaGuestAccessService;

    /** 帧头像（P5.64）校验 sec 是否落在 [0, dur] 内：时长只有取帧服务知道 */
    @Autowired
    private IMediaFrameService mediaFrameService;

    /**
     * 卡片背景预热（P5.92）
     *
     * <p>换头像 / 改背景调整都会换掉卡片背景图的缓存键 —— 用户下次打开人物页就该看到新图，
     * 而那张新图此刻还没人渲过。写库成功后立刻排一次后台预热，人物页 13 张卡就还是 HIT。</p>
     */
    @Autowired
    private IMediaPersonCardBgService mediaPersonCardBgService;

    /** 四个视图各自的封面设置（P6.101）：人物墙与人物详情都要带出去，否则前端只能拿默认头像 */
    @Autowired
    private IMediaPersonCoverService mediaPersonCoverService;

    /** 后台预热一个人（失败只记日志：预热永远不能影响保存结果） */
    private void warmCardBg(Long id)
    {
        if (id == null || mediaPersonCardBgService == null)
        {
            return;
        }
        try
        {
            mediaPersonCardBgService.warmAsync(java.util.Collections.singletonList(id));
        }
        catch (RuntimeException e)
        {
            log.debug("卡片背景预热排队失败 id={} err={}", id, e.getMessage());
        }
    }

    /** 背景缩放 / 偏移改完：预热必须用「库里刚存的那组」，不能沿用上次访问的旧值 */
    private void warmCardBgAfterEdit(Long id)
    {
        if (id == null || mediaPersonCardBgService == null)
        {
            return;
        }
        try
        {
            mediaPersonCardBgService.warmAfterEdit(java.util.Collections.singletonList(id));
        }
        catch (RuntimeException e)
        {
            log.debug("卡片背景预热排队失败 id={} err={}", id, e.getMessage());
        }
    }

    // ------------------------------------------------------------------ 管理端：人物字典

    @Override
    public Map<String, Object> personPage(String q, int page, int size)
    {
        String keyword = trimToNull(q);
        int safePage = page < 1 ? 1 : page;
        int safeSize = size < 1 ? PAGE_SIZE_DEFAULT : Math.min(size, PAGE_SIZE_MAX);
        int offset = (safePage - 1) * safeSize;

        List<Map<String, Object>> rows = new ArrayList<>();
        for (MediaPerson person : mediaPersonMapper.selectPersonPage(keyword, offset, safeSize))
        {
            rows.add(personNode(person));
        }
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("rows", rows);
        out.put("total", mediaPersonMapper.countPersonPage(keyword));
        out.put("page", safePage);
        out.put("size", safeSize);
        return out;
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> createPerson(MediaPersonPatch patch)
    {
        if (patch == null || !patch.isNamePresent())
        {
            throw MediaException.badRequest("name 必填（去首尾空格后 1-" + NAME_MAX + " 字符）");
        }
        String name = requireName(patch.getName());
        MediaPerson existing = mediaPersonMapper.selectPersonByName(name);
        if (existing != null)
        {
            throw MediaException.conflict("人物名已存在: " + name);
        }
        MediaPerson fresh = new MediaPerson();
        fresh.setName(name);
        fresh.setAlias(limit(patch.getAlias(), ALIAS_MAX, "alias"));
        fresh.setNote(limit(patch.getNote(), NOTE_MAX, "note"));
        fresh.setGender(limit(patch.getGender(), GENDER_MAX, "gender"));
        fresh.setBirthday(patch.getBirthday());
        if (patch.isAvatarPresent())
        {
            fresh.setAvatarPath(checkAvatar(patch.getAvatarPath()));
        }
        applyProfile(fresh, patch);
        mediaPersonMapper.insertPerson(fresh);
        invalidateIndex();
        log.info("新建媒体人物 id={} name={}", fresh.getId(), name);
        return personNode(mediaPersonMapper.selectPersonDetail(fresh.getId()));
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> updatePerson(Long id, MediaPersonPatch patch)
    {
        MediaPerson current = requirePerson(id);
        if (patch == null || !(patch.isNamePresent() || patch.isAliasPresent() || patch.isNotePresent()
                || patch.isGenderPresent() || patch.isBirthdayPresent() || patch.isAvatarPresent()
                || patch.isProfilePresent()))
        {
            throw MediaException.badRequest("body 里没有任何可改字段（name / alias / note / gender / birthday / avatarPath"
                    + " / measurements / careerStart / careerEnd / tattoos / piercings / ethnicity / hairColor"
                    + " / eyeColor / heightCm / weightKg / fakeBoobs / nationality / twitter / instagram）");
        }

        if (patch.isNamePresent())
        {
            String name = requireName(patch.getName());
            if (!name.equals(current.getName()))
            {
                MediaPerson other = mediaPersonMapper.selectPersonByName(name);
                if (other != null && !other.getId().equals(id))
                {
                    throw MediaException.conflict("人物名已存在: " + name);
                }
                mediaPersonMapper.updatePersonName(id, name);
                log.info("媒体人物改名 id={} {} -> {}", id, current.getName(), name);
            }
        }
        if (patch.isAliasPresent())
        {
            mediaPersonMapper.updatePersonAlias(id, limit(patch.getAlias(), ALIAS_MAX, "alias"));
        }
        if (patch.isNotePresent())
        {
            mediaPersonMapper.updatePersonNote(id, limit(patch.getNote(), NOTE_MAX, "note"));
        }
        if (patch.isGenderPresent())
        {
            mediaPersonMapper.updatePersonGender(id, limit(patch.getGender(), GENDER_MAX, "gender"));
        }
        if (patch.isBirthdayPresent())
        {
            mediaPersonMapper.updatePersonBirthday(id, patch.getBirthday());
        }
        if (patch.isAvatarPresent())
        {
            mediaPersonMapper.updatePersonAvatar(id, checkAvatar(patch.getAvatarPath()));
        }
        if (patch.isProfilePresent())
        {
            // 未出现在 body 里的资料字段沿用库里的现值，出现的（含 null）覆盖成新值，
            // 然后一次 UPDATE 写全 14 列：不会出现「只写了一半字段」的半成品行
            MediaPerson target = profileOf(current);
            applyProfile(target, patch);
            mediaPersonMapper.updatePersonProfile(id, target);
        }
        invalidateIndex();
        return personNode(mediaPersonMapper.selectPersonDetail(id));
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> deletePerson(Long id)
    {
        requirePerson(id);
        long videoRefs = mediaPersonMapper.countVideoRefsByPerson(id);
        long albumRefs = mediaPersonMapper.countAlbumRefsByPerson(id);
        if (videoRefs > 0 || albumRefs > 0)
        {
            throw MediaException.badRequest("人物仍被引用，不能删除：videoCount=" + videoRefs
                    + ", albumCount=" + albumRefs + "（先解绑再删）");
        }
        mediaPersonMapper.deletePerson(id);
        invalidateIndex();
        log.info("删除媒体人物 id={}", id);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("deleted", 1);
        out.put("id", id);
        return out;
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> updateAvatar(Long id, String path)
    {
        requirePerson(id);
        String clean = checkAvatar(path);
        mediaPersonMapper.updatePersonAvatar(id, clean);
        invalidateIndex();
        warmCardBg(id);
        log.info("设置媒体人物头像 id={} path={}", id, clean);
        return personNode(mediaPersonMapper.selectPersonDetail(id));
    }

    // ------------------------------------------------------------------ 站端：背景调整持久化（P5.89）

    /** 背景缩放值域（与 P5.88 前端 personBgAdjust.js 的 SCALE_MIN / SCALE_MAX 逐值一致） */
    private static final BigDecimal BG_SCALE_MIN = new BigDecimal("0.5");

    private static final BigDecimal BG_SCALE_MAX = new BigDecimal("3");

    /** 偏移值域：卡片宽高的比例，±2 = ±200%（前端 OFFSET_LIMIT） */
    private static final BigDecimal BG_OFFSET_LIMIT = new BigDecimal("2");

    private static final BigDecimal BG_SCALE_AUTO = BigDecimal.ONE;

    private static final BigDecimal BG_ZERO = BigDecimal.ZERO;

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> setBg(Long id, BigDecimal scale, BigDecimal dx, BigDecimal dy)
    {
        requirePerson(id);
        BigDecimal cleanScale = clampBg(scale, BG_SCALE_AUTO, BG_SCALE_MIN, BG_SCALE_MAX, 3);
        BigDecimal cleanDx = clampBg(dx, BG_ZERO, BG_OFFSET_LIMIT.negate(), BG_OFFSET_LIMIT, 4);
        BigDecimal cleanDy = clampBg(dy, BG_ZERO, BG_OFFSET_LIMIT.negate(), BG_OFFSET_LIMIT, 4);
        // 等于自动几何就不留垃圾行：清空三列（与前端 setAdjust「等于自动就删掉这条」同一口径）
        if (isAutoBg(cleanScale, cleanDx, cleanDy))
        {
            mediaPersonMapper.clearPersonBg(id);
            log.info("站端背景调整回到自动几何，已清空 id={}", id);
            return personNode(mediaPersonMapper.selectPersonDetail(id));
        }
        mediaPersonMapper.updatePersonBg(id, cleanScale, cleanDx, cleanDy);
        invalidateIndex();
        warmCardBgAfterEdit(id);
        log.info("站端保存人物背景调整 id={} scale={} dx={} dy={}", id, cleanScale, cleanDx, cleanDy);
        return personNode(mediaPersonMapper.selectPersonDetail(id));
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> clearBg(Long id)
    {
        requirePerson(id);
        mediaPersonMapper.clearPersonBg(id);
        invalidateIndex();
        warmCardBgAfterEdit(id);
        log.info("站端重置人物背景调整 id={}", id);
        return personNode(mediaPersonMapper.selectPersonDetail(id));
    }

    /** 夹到值域并定标度：null / 非数字走默认值（服务层最后一道，前端滑块本身也夹） */
    private static BigDecimal clampBg(BigDecimal value, BigDecimal fallback, BigDecimal min, BigDecimal max, int scale)
    {
        BigDecimal v = value == null ? fallback : value;
        if (v.compareTo(min) < 0)
        {
            v = min;
        }
        else if (v.compareTo(max) > 0)
        {
            v = max;
        }
        return v.setScale(scale, RoundingMode.HALF_UP);
    }

    private static boolean isAutoBg(BigDecimal scale, BigDecimal dx, BigDecimal dy)
    {
        return scale.compareTo(BG_SCALE_AUTO) == 0 && dx.signum() == 0 && dy.signum() == 0;
    }

    // ------------------------------------------------------------------ 站端：手动头像（P5.48）

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> setAvatar(Long id, String kind, String ref)
    {
        requirePerson(id);
        String cleanKind = checkAvatarKind(kind);
        String cleanRef = checkAvatarRef(cleanKind, ref);
        if (AVATAR_KIND_PHOTO.equals(cleanKind))
        {
            // 「从该人物名下的图片里挑」要在服务端兜住：前端给的 albumId 是可见值，
            // 但匿名接口不能相信它 —— 换成别人相册里的一张图，头像就挂上去了。
            //
            // P5.61：归属校验只看 <albumId>:<seq>，必须先把 "#crop=x,y,w,h" 尾巴切掉。
            // 之前直接拿整条 ref 去 indexOf(':') + parseInt，遇到带裁剪的 ref
            // （a164:4#crop=...）就 NumberFormatException —— 那就是「选完裁剪框提交必 500」
            // 的真根因（logs/sys-error.log: java.lang.NumberFormatException: For input string:
            // "0#crop=0.2917,0.2625,0.4208,0.3156" @ MediaPersonServiceImpl.java:292）。
            String body = MediaAvatarCrop.bodyOf(cleanRef);
            int colon = body == null ? -1 : body.indexOf(':');
            if (colon <= 0 || colon == body.length() - 1)
            {
                // checkAvatarRef 已经保证成形；能走到这里说明归一化被改坏了，
                // 但那也只是「参数不合法」，不许变成 500。
                throw MediaException.badRequest("photo 型 ref 格式为 <albumId>:<seq>[#crop=x,y,w,h]，本次: " + cleanRef);
            }
            String albumId = body.substring(0, colon);
            int seq;
            try
            {
                seq = Integer.parseInt(body.substring(colon + 1));
            }
            catch (NumberFormatException e)
            {
                throw MediaException.badRequest("ref 里的 seq 必须是整数: " + cleanRef);
            }
            if (mediaPersonMapper.countPersonPhotoOwned(id, albumId, seq) == 0)
            {
                throw MediaException.badRequest("该图片不在这个人物名下: " + cleanRef);
            }
        }
        else if (AVATAR_KIND_FRAME.equals(cleanKind))
        {
            // P5.64：帧头像的两道业务兜底 —— 视频必须存在、秒必须落在 [0, dur]。
            // 成形判断已经由 checkAvatarRef 做完；这里再解一次是防御（归一化被改坏也只能 400，
            // 绝不让 parseInt 抛出去变成 500 —— P5.61 的 500 就是这么来的）。
            String[] parts = frameBodyOf(MediaAvatarCrop.bodyOf(cleanRef));
            if (parts == null)
            {
                throw MediaException.badRequest("frame 型 ref 格式为 frame:<videoId>:<sec>，本次: " + cleanRef);
            }
            String videoId = parts[0];
            int sec;
            try
            {
                sec = Integer.parseInt(parts[1]);
            }
            catch (NumberFormatException e)
            {
                throw MediaException.badRequest("ref 里的秒数必须是整数: " + cleanRef);
            }
            if (mediaPersonMapper.countVideoById(videoId) == 0)
            {
                throw MediaException.badRequest("视频不存在: " + videoId);
            }
            int dur = mediaFrameService.durationOf(videoId);
            if (dur >= 0 && sec > dur)
            {
                throw MediaException.badRequest("sec 越界：应在 [0, " + dur + "] 秒内，本次: " + sec);
            }
        }
        mediaPersonMapper.updatePersonAvatarRef(id, cleanKind, cleanRef);
        invalidateIndex();
        warmCardBg(id);
        log.info("设置人物手动头像 id={} kind={} ref={}", id, cleanKind, cleanRef);
        return personNode(mediaPersonMapper.selectPersonDetail(id));
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> clearAvatar(Long id)
    {
        requirePerson(id);
        mediaPersonMapper.updatePersonAvatarRef(id, null, null);
        invalidateIndex();
        warmCardBg(id);
        log.info("清除人物手动头像 id={}（回退三级自动）", id);
        return personNode(mediaPersonMapper.selectPersonDetail(id));
    }

    // ------------------------------------------------------------------ 管理端：绑定

    @Override
    public List<Map<String, Object>> videoPersonBindings(String videoId)
    {
        if (videoId == null || videoId.trim().isEmpty())
        {
            throw MediaException.badRequest("missing video id");
        }
        List<Map<String, Object>> rows = mediaPersonMapper.selectPersonActorsByVideoId(videoId);
        List<Map<String, Object>> out = new ArrayList<>();
        if (rows != null)
        {
            for (Map<String, Object> row : rows)
            {
                Map<String, Object> node = new LinkedHashMap<>();
                node.put("id", row.get("personId"));
                node.put("name", row.get("name"));
                node.put("alias", row.get("alias"));
                node.put("role", row.get("role"));
                out.add(node);
            }
        }
        return out;
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> replaceVideoPersons(String videoId, List<Long> personIds, Map<Long, String> roles)
    {
        if (videoId == null || videoId.trim().isEmpty())
        {
            throw MediaException.badRequest("missing video id");
        }
        if (mediaPersonMapper.countVideoById(videoId) == 0)
        {
            throw MediaException.notFound("视频不存在: " + videoId);
        }
        List<Long> target = distinctIds(personIds);
        requirePersonsExist(target);

        // 「素人」占位规则（P5.3-A）：有真实演员就没有素人；空 / 全被剔除 → 落素人。
        // 必须排在 checkRoles 之前：因规则被剔除的素人 id，其 roles 键也要一起丢掉，
        // 否则「只提交 {主演素人: 群演}」这种 payload 会因为键不在 personIds 里而 400。
        Set<Long> dropped = new LinkedHashSet<>();
        Map<Long, String> submittedRoles = roles;
        Long amateurId = resolveAmateurId();
        if (amateurId != null)
        {
            if (target.isEmpty())
            {
                // 解绑全部 = 回到素人（而不是变成「一个演员都没有」）：站端「清理演员」的语义
                // 就是「这是一部没有署名的片子」，用一个真实的素人行承载才不会在人物页里消失
                target = new ArrayList<>();
                target.add(amateurId);
            }
            else if (target.size() > 1 && target.contains(amateurId))
            {
                // 多人物出演：素人与真实演员互斥，真实演员优先
                target = new ArrayList<>(target);
                target.remove(amateurId);
                dropped.add(amateurId);
            }
        }
        if (!dropped.isEmpty() && submittedRoles != null)
        {
            submittedRoles = new LinkedHashMap<>(submittedRoles);
            submittedRoles.keySet().removeAll(dropped);
        }
        Map<Long, String> cleanRoles = checkRoles(target, submittedRoles);

        // 旧绑定要在删除前记下来，否则 use_count 漏算「刚被换成别人」的那几个人
        Set<Long> touched = new LinkedHashSet<>(mediaPersonMapper.selectPersonIdsByVideoIds(List.of(videoId)));
        mediaPersonMapper.deleteVideoActorPersons(videoId);
        for (Long personId : target)
        {
            mediaPersonMapper.insertVideoActorPerson(videoId, personId, cleanRoles.get(personId));
            touched.add(personId);
        }
        if (!touched.isEmpty())
        {
            mediaPersonMapper.recomputePersonUseCount(new ArrayList<>(touched));
        }
        invalidateIndex();
        log.info("视频 {} 人物全量替换为 {} role={} 剔除素人={}", videoId, target, cleanRoles, dropped);

        Map<String, Object> out = new LinkedHashMap<>();
        out.put("updated", target.size());
        out.put("id", videoId);
        out.put("persons", mediaPersonMapper.selectPersonActorsByVideoId(videoId));
        return out;
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> replaceAlbumPersons(String albumId, List<Long> personIds)
    {
        if (albumId == null || albumId.trim().isEmpty())
        {
            throw MediaException.badRequest("missing album id");
        }
        if (mediaPersonMapper.countAlbumById(albumId) == 0)
        {
            throw MediaException.notFound("相册不存在: " + albumId);
        }
        List<Long> target = distinctIds(personIds);
        requirePersonsExist(target);

        // P6.28：与视频同一条「素人」规则 —— 清空人物 = 回到素人，不允许把册留成「未归类」。
        // 原来相册这条路径没有兜底：清空后 person_id 变 NULL，相册列表就多出一个「未归类」分组。
        Long amateurId = resolveAmateurId();
        if (amateurId != null)
        {
            if (target.isEmpty())
            {
                target = new ArrayList<>();
                target.add(amateurId);
            }
            else if (target.size() > 1 && target.contains(amateurId))
            {
                target = new ArrayList<>(target);
                target.remove(amateurId);
            }
        }

        Set<Long> touched = new LinkedHashSet<>(mediaPersonMapper.selectPersonIdsByAlbumIds(List.of(albumId)));
        mediaPersonMapper.deleteAlbumPersons(albumId);
        for (Long personId : target)
        {
            mediaPersonMapper.insertAlbumPerson(albumId, personId);
            touched.add(personId);
        }
        // 单选镜像列：第一个人物（无人物 = NULL），老读路径（索引 people[] / admin?personId=）照旧正确
        mediaPersonMapper.updateAlbumPrimaryPerson(albumId, target.isEmpty() ? null : target.get(0));
        if (!touched.isEmpty())
        {
            mediaPersonMapper.recomputePersonUseCount(new ArrayList<>(touched));
        }
        invalidateIndex();
        log.info("相册 {} 人物全量替换为 {}", albumId, target);

        Map<String, Object> out = new LinkedHashMap<>();
        out.put("updated", target.size());
        out.put("id", albumId);
        out.put("persons", mediaPersonMapper.selectAlbumPersons(albumId));
        return out;
    }

    // ------------------------------------------------------------------ 站端（写）

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> ensurePerson(String name, String alias)
    {
        // 名字校验 / 写入与 createPerson 共用同一段（requireName + insertPerson），
        // 只有「撞名怎么办」不一样：这里复用，那里 409
        String cleanName = requireName(name);
        MediaPerson person = mediaPersonMapper.selectPersonByName(cleanName);
        boolean created = false;
        if (person == null)
        {
            MediaPerson fresh = new MediaPerson();
            fresh.setName(cleanName);
            fresh.setAlias(limit(alias, ALIAS_MAX, "alias"));
            try
            {
                mediaPersonMapper.insertPerson(fresh);
            }
            catch (DuplicateKeyException e)
            {
                // uk_person_name 兜住并发同名：两个请求同时到，一个插入成功、另一个回滚成复用
                person = mediaPersonMapper.selectPersonByName(cleanName);
                if (person == null)
                {
                    throw e;
                }
                log.info("站端新建人物并发撞名，复用既有 id={} name={}", person.getId(), cleanName);
                return personCreatedNode(person, false);
            }
            person = mediaPersonMapper.selectPersonDetail(fresh.getId());
            created = true;
            invalidateIndex();
            log.info("站端新建人物 id={} name={}", fresh.getId(), cleanName);
        }
        return personCreatedNode(person, created);
    }

    /** 站端新建人物的最小回包：{@code {id,name,created}}（不带整行，前端只要 id 去绑定） */
    private static Map<String, Object> personCreatedNode(MediaPerson person, boolean created)
    {
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("id", person.getId());
        out.put("name", person.getName());
        out.put("created", created);
        return out;
    }

    // ------------------------------------------------------------------ 站端（只读）

    /**
     * 人物清单（站端 /person 列表）
     *
     * <p>P5.99：未登录访客（且确有收紧）时口径改成「只列有名下可见作品的人物」，
     * 并把计数与头像换成<b>可见口径</b>（全量计数本身就是信息泄露：一个只出现在限制级内容里的人物，
     * 名字 + 作品数都在告诉访客「这里有东西」）。</p>
     */
    @Override
    public List<Map<String, Object>> personBriefList()
    {
        Map<Long, Map<String, Object>> stats = guestPersonStats();
        List<Map<String, Object>> out = new ArrayList<>();
        for (MediaPerson person : mediaPersonMapper.selectPersonBriefList())
        {
            Map<String, Object> stat = stats == null ? null : stats.get(person.getId());
            if (stats != null && !hasVisibleWorks(stat))
            {
                // 名下没有任何可见作品：整条不出现（列表里消失，与详情 404 同口径）
                continue;
            }
            Map<String, Object> node = new LinkedHashMap<>();
            node.put("id", person.getId());
            node.put("name", person.getName());
            node.put("alias", person.getAlias());
            node.put("useCount", person.getUseCount() == null ? 0 : person.getUseCount());
            // P5.48：人物墙首屏就要头像，清单里直接把解析好的 URL 带上（否则 N 个人物 N 个详情请求）
            // P5.99：头像来源（相册里的图 / 视频的帧）不可见时整组头像字段回 null，
            // 前端自动回落到索引封面 → 视频帧 → 首字占位（那两级也已经按可见性筛过）
            boolean avatarOk = avatarVisible(person);
            node.put("avatarKind", avatarOk ? person.getAvatarKind() : null);
            node.put("avatarRef", avatarOk ? person.getAvatarRef() : null);
            node.put("avatarUrl", avatarOk ? avatarUrlOf(person.getAvatarKind(), person.getAvatarRef(),
                    person.getAvatarPath()) : null);
            if (stats != null && !avatarOk)
            {
                // 明确告诉前端「头像是被可见性挡掉的」，而不是「这个人物没设头像」——
                // 两者的前端行为不同：前者必须显示默认头像（首字占位），后者才是逐级回退。
                node.put("avatarHidden", Boolean.TRUE);
            }
            // P5.89：人物墙的卡片背景按服务端值优先渲染（清单里一次带出，避免每人一次详情请求）
            putIfNotEmpty(node, "bgScale", person.getBgScale());
            putIfNotEmpty(node, "bgDx", person.getBgDx());
            putIfNotEmpty(node, "bgDy", person.getBgDy());
            // P5.60：人物墙要能认出「不是人」的条目（如「未归类」相册容器）并过滤掉；
            // 只加键、不改既有键，老前端忽略它就等于行为不变
            node.put("isPlaceholder", isPlaceholderPerson(person));
            if (stats != null)
            {
                // 未登录：这三个计数给**可见口径**（登录用户不出现这三个键，行为与改动前一致 ——
                // 他的计数来自逐人详情接口，这里多给一份只会让排序口径与详情不一致）
                node.put("videoCount", longOf(stat, "videoCount"));
                node.put("albumCount", longOf(stat, "albumCount"));
                node.put("photoCount", longOf(stat, "photoCount"));
            }
            out.add(node);
        }
        attachCovers(out);
        return out;
    }

    /**
     * 批量补 {@code views}（P6.101）：一次查询，把每个人物「四个视图各自的封面设置」挂上去
     *
     * <p>没设置过的视图不会出现在 {@code views} 里 —— 前端据此回落到自动头像，
     * 回包也不会被「4 × 15 个空节点」撑胖。</p>
     */
    private void attachCovers(List<Map<String, Object>> nodes)
    {
        if (nodes == null || nodes.isEmpty() || mediaPersonCoverService == null)
        {
            return;
        }
        List<Long> ids = new ArrayList<>(nodes.size());
        for (Map<String, Object> node : nodes)
        {
            if (node.get("id") instanceof Number num)
            {
                ids.add(Long.valueOf(num.longValue()));
            }
        }
        if (ids.isEmpty())
        {
            return;
        }
        Map<Long, Map<String, Object>> covers = mediaPersonCoverService.effectiveMapByPersonIds(ids);
        for (Map<String, Object> node : nodes)
        {
            if (!(node.get("id") instanceof Number num))
            {
                continue;
            }
            Map<String, Object> own = covers.get(Long.valueOf(num.longValue()));
            if (own != null && !own.isEmpty())
            {
                node.put("views", own);
            }
        }
    }

    /**
     * 人物详情（站端）
     *
     * <p>P5.99：未登录访客请求一个「名下没有任何可见作品」的人物 → 404（与不存在同口径）。
     * 有可见作品时计数换成可见口径，封面换成「可见首册的封面 / 可见首视频」，
     * 头像来源不可见时 {@code avatarUrl} 回 null（前端自动回落首字占位）。</p>
     */
    @Override
    public Map<String, Object> personDetail(Long id)
    {
        MediaPerson person = requirePerson(id);
        Map<Long, Map<String, Object>> stats = guestPersonStats();
        if (stats == null)
        {
            return personNode(person);
        }
        Map<String, Object> stat = stats.get(id);
        if (!hasVisibleWorks(stat))
        {
            // 未登录 + 名下没有任何可见作品：与不存在不可区分
            throw MediaException.notFound("人物不存在: " + id);
        }
        Map<String, Object> node = personNode(person);
        node.put("videoCount", longOf(stat, "videoCount"));
        node.put("albumCount", longOf(stat, "albumCount"));
        node.put("photoCount", longOf(stat, "photoCount"));
        String coverPath = textOf(stat, "coverPath");
        if (coverPath == null)
        {
            node.remove("coverPath");
        }
        else
        {
            node.put("coverPath", coverPath);
        }
        String coverVideoId = textOf(stat, "coverVideoId");
        if (coverVideoId == null)
        {
            node.remove("coverVideoId");
        }
        else
        {
            node.put("coverVideoId", coverVideoId);
        }
        if (!avatarVisible(person))
        {
            // 头像来自不可见内容：整组头像字段回 null/移除，并明确标记 avatarHidden=true ——
            // 前端据此**直接显示默认头像（首字占位）**，不再拿相册封面 / 视频帧顶上：
            // 站长给这个人物挑的就是这张图，它不可见时该退回默认头像，而不是换一张无关的图。
            node.put("avatarUrl", null);
            node.put("avatarKind", null);
            node.put("avatarRef", null);
            node.put("avatarPath", null);
            node.put("avatarHidden", Boolean.TRUE);
        }
        return node;
    }

    @Override
    public Map<String, Object> personVideos(Long id, int page, int size, String rating)
    {
        requirePerson(id);
        int safePage = page < 1 ? 1 : page;
        int safeSize = size < 1 ? PAGE_SIZE_DEFAULT : Math.min(size, PAGE_SIZE_MAX);
        Map<String, Object> out = new LinkedHashMap<>();
        List<Integer> guestHidden = guestHiddenRootIds();
        List<String> guestRatings = guestHiddenRatings();
        String filter = browseRating(rating);
        out.put("rows", mediaPersonMapper.selectPersonVideoPage(id, (safePage - 1) * safeSize, safeSize,
                guestHidden, guestRatings, filter));
        out.put("total", mediaPersonMapper.countPersonVideos(id, guestHidden, guestRatings, filter));
        out.put("page", safePage);
        out.put("size", safeSize);
        return out;
    }

    @Override
    public Map<String, Object> personAlbums(Long id, int page, int size, String rating)
    {
        requirePerson(id);
        int safePage = page < 1 ? 1 : page;
        int safeSize = size < 1 ? PAGE_SIZE_DEFAULT : Math.min(size, PAGE_SIZE_MAX);
        Map<String, Object> out = new LinkedHashMap<>();
        List<Integer> guestHidden = guestHiddenRootIds();
        List<String> guestRatings = guestHiddenRatings();
        String filter = browseRating(rating);
        out.put("rows", mediaPersonMapper.selectPersonAlbumPage(id, (safePage - 1) * safeSize, safeSize,
                guestHidden, guestRatings, filter));
        out.put("total", mediaPersonMapper.countPersonAlbums(id, guestHidden, guestRatings, filter));
        out.put("page", safePage);
        out.put("size", safeSize);
        return out;
    }

    /**
     * 浏览筛选用的分级值（P6.99）
     *
     * <p>{@code null / 空白 / all / 非法值} 一律返回 {@code null} = 不筛：这是**浏览**筛选，
     * 不是权限（权限那条路是 {@link #guestHiddenRatings()}），脏值落到「不筛」比落到「只看大众级」
     * 更不容易让人以为内容丢了。</p>
     */
    private static String browseRating(String rating)
    {
        if (rating == null)
        {
            return null;
        }
        String clean = rating.trim().toLowerCase(java.util.Locale.ROOT);
        if (clean.isEmpty() || "all".equals(clean) || !MediaRating.isValid(clean))
        {
            return null;
        }
        return clean;
    }

    /**
     * 未登录访客要排除的根（P5.78）
     *
     * <p>只有「当前请求确实是未登录」且「有根被设成仅登录可见」时才返回非空列表；
     * 其余情况返回 {@code null}，SQL 里对应的 {@code <if>} 整段不出现 —— 登录用户与改动前的
     * SQL 逐字相同（不多一次条件、不多一次索引判断）。</p>
     */
    private List<Integer> guestHiddenRootIds()
    {
        if (!mediaGuestAccessService.isStationGuest())
        {
            return null;
        }
        Set<Integer> hidden = mediaGuestAccessService.hiddenRootIds();
        return hidden.isEmpty() ? null : new ArrayList<>(hidden);
    }

    /** 未登录访客要排除的分级值（P5.99，口径同 {@link #guestHiddenRootIds()}：登录用户恒 null） */
    private List<String> guestHiddenRatings()
    {
        // P6.29：站端口径 —— 访客按策略表、登录用户按账号上限；owner 为空集（不筛）
        Set<String> hidden = mediaGuestAccessService.stationHiddenRatings();
        return hidden.isEmpty() ? null : new ArrayList<>(hidden);
    }

    /**
     * 未登录访客的人物可见口径（P5.99）
     *
     * @return 人物 id → {@code {videoCount, albumCount, photoCount, coverPath, coverVideoId}}；
     *         <b>null</b> = 当前不是「有收紧的未登录访客」，所有调用方都该走改动前的全量逻辑
     */
    private Map<Long, Map<String, Object>> guestPersonStats()
    {
        // P6.29：站端身份（不看 Admin-Token）；owner 无上限且无根收紧时才跳过统计
        if (!mediaGuestAccessService.isStationGuest()
                && mediaGuestAccessService.stationHiddenRatings().isEmpty())
        {
            return null;
        }
        try
        {
            Map<Long, Map<String, Object>> out = new LinkedHashMap<>();
            for (Map<String, Object> row : mediaPersonMapper.selectGuestPersonStats(guestHiddenRootIds(),
                    guestHiddenRatings()))
            {
                Long personId = row.get("personId") instanceof Number num ? Long.valueOf(num.longValue()) : null;
                if (personId != null)
                {
                    out.put(personId, row);
                }
            }
            return out;
        }
        catch (RuntimeException e)
        {
            // 分级列 / 策略表还没迁移：退回全量逻辑（宁可多显示，也不让人物页整页 500）
            log.warn("读取人物可见口径失败（按全量处理）: {}", e.getMessage());
            return null;
        }
    }

    /** 名下是否还有可见作品：视频与相册任一侧 > 0 */
    private static boolean hasVisibleWorks(Map<String, Object> stat)
    {
        if (stat == null)
        {
            return false;
        }
        return longOf(stat, "videoCount") > 0 || longOf(stat, "albumCount") > 0;
    }

    private static long longOf(Map<String, Object> row, String key)
    {
        if (row == null)
        {
            return 0L;
        }
        return longOfObject(row.get(key));
    }

    private static long longOfObject(Object value)
    {
        if (value instanceof Number number)
        {
            return number.longValue();
        }
        if (value == null)
        {
            return 0L;
        }
        try
        {
            return Long.parseLong(String.valueOf(value).trim());
        }
        catch (NumberFormatException e)
        {
            return 0L;
        }
    }

    private static String textOf(Map<String, Object> row, String key)
    {
        if (row == null)
        {
            return null;
        }
        Object value = row.get(key);
        if (value == null)
        {
            return null;
        }
        String text = String.valueOf(value).trim();
        return text.isEmpty() ? null : text;
    }

    /**
     * 未登录访客能不能看到这个人物的头像来源（P5.99）
     *
     * <p>三种来源：{@code photo} 指向某本相册里的第几张（判那本相册）、{@code frame} 指向某个视频的某一秒
     * （判那个视频）、{@code url} 是外部 / 内联图片（恒可见）。没有手动头像（只有历史 avatarPath）时不拦 ——
     * 那不是媒体内容，是一个已经落盘的站内图片。</p>
     */
    private boolean avatarVisible(MediaPerson person)
    {
        if (person == null || !mediaGuestAccessService.hasGuestRestriction())
        {
            return true;
        }
        String kind = person.getAvatarKind() == null ? "" : person.getAvatarKind().trim().toLowerCase(java.util.Locale.ROOT);
        String ref = person.getAvatarRef() == null ? "" : person.getAvatarRef().trim();
        int hash = ref.indexOf('#');
        String body = hash < 0 ? ref : ref.substring(0, hash).trim();
        if (AVATAR_KIND_PHOTO.equals(kind) && !body.isEmpty())
        {
            int colon = body.indexOf(':');
            if (colon <= 0)
            {
                return true;
            }
            return !mediaGuestAccessService.isAlbumHidden(body.substring(0, colon).trim());
        }
        if (AVATAR_KIND_FRAME.equals(kind))
        {
            String[] parts = frameBodyOf(body);
            return parts == null || !mediaGuestAccessService.isVideoHidden(parts[0]);
        }
        return true;
    }

    // ------------------------------------------------------------------ 输出 / 校验 / 工具

    private Map<String, Object> personNode(MediaPerson person)
    {
        Map<String, Object> node = new LinkedHashMap<>();
        node.put("id", person.getId());
        node.put("name", person.getName());
        node.put("alias", person.getAlias());
        node.put("note", person.getNote());
        // P5.60：详情页 / 管理端也能看出这一条是不是非真人容器（与清单同一份判定）
        node.put("isPlaceholder", isPlaceholderPerson(person));
        node.put("avatarPath", person.getAvatarPath());
        // P5.48：手动头像三件套 —— kind / ref 是「存了什么」，avatarUrl 是「后端解析好的最终地址」
        node.put("avatarKind", person.getAvatarKind());
        node.put("avatarRef", person.getAvatarRef());
        node.put("avatarUrl", avatarUrlOf(person.getAvatarKind(), person.getAvatarRef(), person.getAvatarPath()));
        // P5.89：人物卡背景调整（站长持久化）。三键都缺 = 自动几何；前端按
        // 「服务端值 > localStorage > 自动几何」取值，所以这里必须是「非空才输出」而不是回 null。
        putIfNotEmpty(node, "bgScale", person.getBgScale());
        putIfNotEmpty(node, "bgDx", person.getBgDx());
        putIfNotEmpty(node, "bgDy", person.getBgDy());
        node.put("gender", person.getGender());
        node.put("birthday", formatDate(person.getBirthday()));
        node.put("useCount", person.getUseCount() == null ? 0 : person.getUseCount());
        node.put("videoCount", person.getVideoCount() == null ? 0L : person.getVideoCount());
        node.put("albumCount", person.getAlbumCount() == null ? 0L : person.getAlbumCount());
        // P5.65：卡片「Z 张照片」与相册封面随人物行一次带出（口径见 MediaPersonMapper.personColumns）。
        // 改前管理端是每张卡各发一次 /person/{id}/albums?size=200 再求和 —— 一页 100 张卡 100+ 请求。
        // photoCount 恒输出（含 0）：改前「名下没有可见相册」时前端显示的就是「0 张照片」，
        // 缺键会让文案变成「X 部视频 · Y 本相册」，属于可见变化。
        node.put("photoCount", person.getPhotoCount() == null ? 0L : person.getPhotoCount());
        // coverPath / coverVideoId 沿用既有「非空才输出」口径：没有就整键不输出，前端据此降级到下一级头像。
        putIfNotEmpty(node, "coverPath", person.getCoverPath());
        putIfNotEmpty(node, "coverVideoId", person.getCoverVideoId());
        // P5-A 资料字段：空值不输出（库里有 13 个人物、绝大多数没填这些字段，
        // 全量回 null 只会让站端 payload 变胖、前端还得逐个判空）
        putIfNotEmpty(node, "measurements", person.getMeasurements());
        putIfNotEmpty(node, "careerStart", person.getCareerStart());
        putIfNotEmpty(node, "careerEnd", person.getCareerEnd());
        putIfNotEmpty(node, "tattoos", person.getTattoos());
        putIfNotEmpty(node, "piercings", person.getPiercings());
        putIfNotEmpty(node, "ethnicity", person.getEthnicity());
        putIfNotEmpty(node, "hairColor", person.getHairColor());
        putIfNotEmpty(node, "eyeColor", person.getEyeColor());
        putIfNotEmpty(node, "heightCm", person.getHeightCm());
        putIfNotEmpty(node, "weightKg", person.getWeightKg());
        putIfNotEmpty(node, "fakeBoobs", person.getFakeBoobs());
        putIfNotEmpty(node, "nationality", person.getNationality());
        putIfNotEmpty(node, "twitter", person.getTwitter());
        putIfNotEmpty(node, "instagram", person.getInstagram());
        // P6.101：四个视图各自的封面设置（没有设置过的视图不出现）
        if (mediaPersonCoverService != null && person.getId() != null)
        {
            Map<String, Object> views = mediaPersonCoverService.effectiveMap(person.getId());
            if (views != null && !views.isEmpty())
            {
                node.put("views", views);
            }
        }
        return node;
    }

    /**
     * 这条人物记录是不是**非真人占位实体**（P5.60）
     *
     * <p>两条规则取或：名字在 {@link #PLACEHOLDER_NAMES} 里，或 note 带 {@link #PLACEHOLDER_NOTE_MARK}。
     * note 标记的意义是「改个名字它也别冒出来」，名字清单的意义是「历史数据没打标记也认」。
     * 前端 {@code personWall.isPlaceholderPerson} 是同一套规则的镜像（老后端时它按名字兜底）。</p>
     */
    static boolean isPlaceholderPerson(MediaPerson person)
    {
        if (person == null)
        {
            return false;
        }
        String note = person.getNote();
        if (note != null && note.contains(PLACEHOLDER_NOTE_MARK))
        {
            return true;
        }
        String name = person.getName() == null ? "" : person.getName().trim();
        return PLACEHOLDER_NAMES.contains(name);
    }

    /** 只在有值时才写键（null / 空白字符串都算「未填写」） */
    private static void putIfNotEmpty(Map<String, Object> node, String key, Object value)
    {
        if (value == null)
        {
            return;
        }
        if (value instanceof String text && text.trim().isEmpty())
        {
            return;
        }
        node.put(key, value);
    }

    /**
     * 把库里现存的 14 个资料字段复制进一个临时对象（更新时作为「未出现字段」的兜底值）
     *
     * <p>只复制资料字段，不复制 name / alias 等既有列：它们各自有单列 UPDATE，
     * 混在一起写会让「只改别名」也去覆盖 name，平白多一次重名判断。</p>
     */
    private static MediaPerson profileOf(MediaPerson source)
    {
        MediaPerson target = new MediaPerson();
        target.setMeasurements(source.getMeasurements());
        target.setCareerStart(source.getCareerStart());
        target.setCareerEnd(source.getCareerEnd());
        target.setTattoos(source.getTattoos());
        target.setPiercings(source.getPiercings());
        target.setEthnicity(source.getEthnicity());
        target.setHairColor(source.getHairColor());
        target.setEyeColor(source.getEyeColor());
        target.setHeightCm(source.getHeightCm());
        target.setWeightKg(source.getWeightKg());
        target.setFakeBoobs(source.getFakeBoobs());
        target.setNationality(source.getNationality());
        target.setTwitter(source.getTwitter());
        target.setInstagram(source.getInstagram());
        return target;
    }

    /**
     * 把补丁里的资料字段写进目标对象并校验（新建与更新共用一段实现）
     *
     * <p>校验顺序：长度上限（与列宽对齐）→ 数值范围（身高 100-250 / 体重 30-200 /
     * 年份 1900-2100）→ 跨字段（careerEnd >= careerStart）。跨字段比较用的是「合并后的有效值」，
     * 因此只提交 careerEnd 时也会拿库里的 careerStart 做比较。</p>
     */
    private static void applyProfile(MediaPerson target, MediaPersonPatch patch)
    {
        if (patch.isMeasurementsPresent())
        {
            target.setMeasurements(limit(patch.getMeasurements(), MEASUREMENTS_MAX, "measurements"));
        }
        if (patch.isCareerStartPresent())
        {
            target.setCareerStart(checkRange(patch.getCareerStart(), CAREER_MIN, CAREER_MAX, "careerStart"));
        }
        if (patch.isCareerEndPresent())
        {
            target.setCareerEnd(checkRange(patch.getCareerEnd(), CAREER_MIN, CAREER_MAX, "careerEnd"));
        }
        if (patch.isTattoosPresent())
        {
            target.setTattoos(limit(patch.getTattoos(), TATTOOS_MAX, "tattoos"));
        }
        if (patch.isPiercingsPresent())
        {
            target.setPiercings(limit(patch.getPiercings(), PIERCINGS_MAX, "piercings"));
        }
        if (patch.isEthnicityPresent())
        {
            target.setEthnicity(limit(patch.getEthnicity(), ETHNICITY_MAX, "ethnicity"));
        }
        if (patch.isHairColorPresent())
        {
            target.setHairColor(limit(patch.getHairColor(), COLOR_MAX, "hairColor"));
        }
        if (patch.isEyeColorPresent())
        {
            target.setEyeColor(limit(patch.getEyeColor(), COLOR_MAX, "eyeColor"));
        }
        if (patch.isHeightCmPresent())
        {
            target.setHeightCm(checkRange(patch.getHeightCm(), HEIGHT_MIN, HEIGHT_MAX, "heightCm"));
        }
        if (patch.isWeightKgPresent())
        {
            target.setWeightKg(checkRange(patch.getWeightKg(), WEIGHT_MIN, WEIGHT_MAX, "weightKg"));
        }
        if (patch.isFakeBoobsPresent())
        {
            target.setFakeBoobs(patch.getFakeBoobs());
        }
        if (patch.isNationalityPresent())
        {
            target.setNationality(limit(patch.getNationality(), NATIONALITY_MAX, "nationality"));
        }
        if (patch.isTwitterPresent())
        {
            target.setTwitter(limit(patch.getTwitter(), SOCIAL_MAX, "twitter"));
        }
        if (patch.isInstagramPresent())
        {
            target.setInstagram(limit(patch.getInstagram(), SOCIAL_MAX, "instagram"));
        }
        checkCareer(target.getCareerStart(), target.getCareerEnd());
    }

    /** 数值范围：null = 清空，合法；越界 400 */
    private static Integer checkRange(Integer value, int min, int max, String field)
    {
        if (value == null)
        {
            return null;
        }
        if (value < min || value > max)
        {
            throw MediaException.badRequest(field + " 必须在 " + min + "-" + max + " 之间（null 表示清空）");
        }
        return value;
    }

    /** 出道年份 <= 退役年份；任一侧为空时只校验另一侧（各自的范围已在 checkRange 里校验过） */
    private static void checkCareer(Integer start, Integer end)
    {
        if (start != null && end != null && end < start)
        {
            throw MediaException.badRequest("careerEnd 必须 >= careerStart（" + end + " < " + start + "）");
        }
    }

    private MediaPerson requirePerson(Long id)
    {
        if (id == null)
        {
            throw MediaException.badRequest("missing id");
        }
        MediaPerson person = mediaPersonMapper.selectPersonDetail(id);
        if (person == null)
        {
            throw MediaException.notFound("人物不存在: " + id);
        }
        return person;
    }

    /**
     * 素人 id（{@code media_person.name = '素人'} 那一行，由 {@code doc/media_amateur_person.sql} 保证存在）
     *
     * <p>返回 {@code null} 表示库里还没有素人（迁移没执行过 / 被人删了）：此时占位规则整体跳过，
     * 写入行为退回 P3-A 的原始语义（空表 = 无人物）。这样「没跑迁移的老库」不会因为这个规则
     * 突然多出一条 {@code person_id} 指向不存在 id 的绑定行。</p>
     *
     * <p>按名字查而不是硬编码 id：素人行的 id 由自增决定，不同实例各不相同；查询走
     * {@code uk_person_name} 唯一索引，每次视频写入多一次主键查询，可忽略。</p>
     */
    private Long resolveAmateurId()
    {
        MediaPerson amateur = mediaPersonMapper.selectPersonByName(AMATEUR_NAME);
        return amateur == null ? null : amateur.getId();
    }

    private void requirePersonsExist(List<Long> personIds)
    {
        if (personIds.isEmpty())
        {
            return;
        }
        long found = mediaPersonMapper.countPersonsByIds(personIds);
        if (found != personIds.size())
        {
            throw MediaException.badRequest("personIds 里有不存在的人物 id（提交 " + personIds.size()
                    + " 个，实际命中 " + found + " 个）");
        }
    }

    /** 角色只能给本次提交的人物；长度 <= 32；空白视同未指定 */
    private static Map<Long, String> checkRoles(List<Long> personIds, Map<Long, String> roles)
    {
        Map<Long, String> out = new LinkedHashMap<>();
        if (roles == null || roles.isEmpty())
        {
            return out;
        }
        Set<Long> allowed = new LinkedHashSet<>(personIds);
        for (Map.Entry<Long, String> entry : roles.entrySet())
        {
            Long personId = entry.getKey();
            if (personId == null || !allowed.contains(personId))
            {
                throw MediaException.badRequest("roles 里的 personId 不在本次 personIds 中: " + personId);
            }
            String role = trimToNull(entry.getValue());
            if (role != null)
            {
                if (role.length() > ROLE_MAX)
                {
                    throw MediaException.badRequest("角色最长 " + ROLE_MAX + " 个字符: " + role);
                }
                out.put(personId, role);
            }
        }
        return out;
    }

    private static String requireName(String raw)
    {
        String name = trimToNull(raw);
        if (name == null)
        {
            throw MediaException.badRequest("name 必填（去首尾空格后 1-" + NAME_MAX + " 字符）");
        }
        if (name.length() > NAME_MAX)
        {
            throw MediaException.badRequest("name 最长 " + NAME_MAX + " 个字符");
        }
        return name;
    }

    /** 头像只存路径：允许站内相对路径（/profile/upload/...）与 http(s) URL，其余一律 400 */
    private static String checkAvatar(String raw)
    {
        String path = trimToNull(raw);
        if (path == null)
        {
            return null;
        }
        if (path.length() > AVATAR_MAX)
        {
            throw MediaException.badRequest("path 最长 " + AVATAR_MAX + " 个字符");
        }
        String lower = path.toLowerCase();
        boolean ok = lower.startsWith("http://") || lower.startsWith("https://")
                || (path.startsWith("/") && !lower.startsWith("//"));
        if (!ok)
        {
            throw MediaException.badRequest("path 必须是 http(s) URL 或站内绝对路径（以 / 开头）: " + path);
        }
        return path;
    }

    // ------------------------------------------------------------------ P5.48 手动头像：校验 / 解析

    /** 只接受 photo / url / frame（大小写不敏感）；其它一律 400 —— 不猜、不静默改写成 url */
    private static String checkAvatarKind(String raw)
    {
        String kind = raw == null ? "" : raw.trim().toLowerCase(java.util.Locale.ROOT);
        if (!AVATAR_KIND_PHOTO.equals(kind) && !AVATAR_KIND_URL.equals(kind) && !AVATAR_KIND_FRAME.equals(kind))
        {
            throw MediaException.badRequest("kind 只接受 " + AVATAR_KIND_PHOTO + " / " + AVATAR_KIND_URL
                    + " / " + AVATAR_KIND_FRAME + "，本次: " + (raw == null ? "null" : raw));
        }
        return kind;
    }

    /**
     * 归一 avatar ref（photo → {@code "<albumId>:<seq>"}，url → 原串）
     *
     * <p>photo 型这次只做<b>格式</b>校验（albumId 1-16 字符、seq 非负整数），
     * 「这张图在不在该人物名下」由调用方查库确认 —— 那是业务判断，不是格式判断。</p>
     */
    private static String checkAvatarRef(String kind, String raw)
    {
        String ref = raw == null ? "" : raw.trim();
        if (ref.isEmpty())
        {
            throw MediaException.badRequest("ref 必填（清除手动头像请用 DELETE /api/media/person/{id}/avatar）");
        }
        if (AVATAR_KIND_URL.equals(kind))
        {
            String lower = ref.toLowerCase(java.util.Locale.ROOT);
            // 只放 http / https / data:image：javascript: 与 file: 会被 <img src> 或后续展示场景当真，
            // 一个匿名写接口不该把它存进库再原样吐给所有人。
            boolean ok = lower.startsWith("http://") || lower.startsWith("https://")
                    || lower.startsWith("data:image/");
            if (!ok)
            {
                throw MediaException.badRequest("ref 只接受 http:// / https:// / data:image/ 开头的地址: " + ref);
            }
            if (ref.length() > AVATAR_REF_MAX)
            {
                throw MediaException.badRequest("ref 最长 " + AVATAR_REF_MAX + " 个字符（data: 内联图片请改用图片地址）");
            }
            return ref;
        }
        // P5.55：可选裁剪尾巴 "#crop=x,y,w,h"（比例）—— 没有尾巴就是整图，老行零改动
        String body = ref;
        String crop = null;
        int hash = ref.indexOf('#');
        if (hash >= 0)
        {
            body = ref.substring(0, hash).trim();
            try
            {
                crop = MediaAvatarCrop.normalize(ref.substring(hash));
            }
            catch (IllegalArgumentException e)
            {
                throw MediaException.badRequest(e.getMessage());
            }
            if (crop == null)
            {
                throw MediaException.badRequest("photo / frame 型 ref 的 # 之后必须是 #crop=x,y,w,h，本次: " + ref);
            }
        }
        if (AVATAR_KIND_FRAME.equals(kind))
        {
            // P5.64：帧专用形状 frame:<videoId>:<sec>[#crop=…] —— 位置语义与 photo 的 <albumId>:<seq> 不同，
            // 所以各走各的解析。「视频存不存在 / 秒在不在片长内」是业务判断，留给 setAvatar 查库。
            String[] parts = frameBodyOf(body);
            if (parts == null)
            {
                throw MediaException.badRequest("frame 型 ref 格式为 frame:<videoId>:<sec>[#crop=x,y,w,h]"
                        + "（如 frame:3f2a9c1b7d4e:562），本次: " + ref);
            }
            String normalized = AVATAR_KIND_FRAME + ":" + parts[0] + ":" + parts[1];
            return crop == null ? normalized : normalized + MediaAvatarCrop.MARK + crop;
        }
        int colon = body.indexOf(':');
        if (colon <= 0 || colon == body.length() - 1)
        {
            throw MediaException.badRequest("photo 型 ref 格式为 <albumId>:<seq>（如 a164:0），本次: " + ref);
        }
        String albumId = body.substring(0, colon).trim();
        if (albumId.isEmpty() || albumId.length() > ALBUM_ID_MAX)
        {
            throw MediaException.badRequest("ref 里的 albumId 长度必须是 1-" + ALBUM_ID_MAX + ": " + albumId);
        }
        int seq;
        try
        {
            seq = Integer.parseInt(body.substring(colon + 1).trim());
        }
        catch (NumberFormatException e)
        {
            throw MediaException.badRequest("ref 里的 seq 必须是整数: " + ref);
        }
        if (seq < 0)
        {
            throw MediaException.badRequest("ref 里的 seq 不能为负: " + ref);
        }
        String normalized = albumId + ":" + seq;
        return crop == null ? normalized : normalized + MediaAvatarCrop.MARK + crop;
    }

    /**
     * frame 型 ref 的主体段解析：{@code frame:<videoId>:<sec>} → {@code [videoId, sec]}（{@code #crop} 已由调用方切掉）
     *
     * <p><b>不抛异常</b>：{@code null} = 不成形。校验路径见到 null 要 400，读路径（{@link #avatarUrlOf}）
     * 见到 null 只能降级 —— 一个坏行不该让整个人物列表读不出来。视频 id 走白名单
     * （{@code [A-Za-z0-9_-]{1,64}}），秒只吃纯数字：{@code parseInt} 因此不可能抛。</p>
     */
    private static String[] frameBodyOf(String body)
    {
        if (body == null)
        {
            return null;
        }
        String text = body.trim();
        int head = AVATAR_KIND_FRAME.length();
        if (text.length() <= head + 1 || !text.regionMatches(true, 0, AVATAR_KIND_FRAME + ":", 0, head + 1))
        {
            return null;
        }
        String rest = text.substring(head + 1);
        int colon = rest.lastIndexOf(':');
        if (colon <= 0 || colon == rest.length() - 1)
        {
            return null;
        }
        String videoId = rest.substring(0, colon).trim();
        String secText = rest.substring(colon + 1).trim();
        if (!FRAME_VIDEO_ID.matcher(videoId).matches() || !secText.matches("\\d{1,9}"))
        {
            return null;
        }
        return new String[] { videoId, secText };
    }

    /**
     * 解析「最终头像 URL」——<b>后端解析，前端不拼</b>（P5.48 契约）
     *
     * <p>顺序：手动（avatar_kind + avatar_ref）→ 历史 avatar_path → {@code null}。
     * {@code null} 的语义是「没有显式头像」，前端继续三级自动回退（相册首图 → 视频封面 → 首字占位）。
     * 库里若有脏值（kind 非法 / photo 型 ref 不成形），这里一律当「没设手动头像」处理，
     * 不抛异常 —— 一个坏行不该让整个人物列表读不出来。</p>
     */
    private static String avatarUrlOf(String kind, String ref, String avatarPath)
    {
        String cleanKind = kind == null ? "" : kind.trim().toLowerCase(java.util.Locale.ROOT);
        String cleanRef = ref == null ? "" : ref.trim();
        if (!cleanRef.isEmpty())
        {
            if (AVATAR_KIND_URL.equals(cleanKind))
            {
                return cleanRef;
            }
            if (AVATAR_KIND_FRAME.equals(cleanKind))
            {
                // P5.64：/api/media/frame/<videoId>?t=<sec>&w=480[&crop=x,y,w,h]
                // 脏行（videoId 不是白名单形状 / 秒不是数字 / crop 坏了）→ 落回 avatar_path，
                // 与 photo 型同一条降级策略。
                String crop = null;
                String tail = MediaAvatarCrop.tailOf(cleanRef);
                if (tail != null)
                {
                    try
                    {
                        crop = MediaAvatarCrop.normalize(tail);
                    }
                    catch (IllegalArgumentException ignored)
                    {
                        crop = null;
                    }
                }
                String[] parts = frameBodyOf(MediaAvatarCrop.bodyOf(cleanRef));
                if (parts != null)
                {
                    StringBuilder url = new StringBuilder(AVATAR_FRAME_PREFIX).append(parts[0])
                            .append("?t=").append(parts[1]).append("&w=").append(AVATAR_FRAME_WIDTH);
                    if (crop != null)
                    {
                        url.append("&crop=").append(crop);
                    }
                    return url.toString();
                }
            }
            if (AVATAR_KIND_PHOTO.equals(cleanKind))
            {
                // P5.55：裁剪尾巴在 '#' 之后；取不到（或脏了）就当整图，绝不因为裁剪参数把头像整条丢掉
                String body = cleanRef;
                String crop = null;
                int hash = cleanRef.indexOf('#');
                if (hash >= 0)
                {
                    body = cleanRef.substring(0, hash).trim();
                    try
                    {
                        crop = MediaAvatarCrop.normalize(cleanRef.substring(hash));
                    }
                    catch (IllegalArgumentException ignored)
                    {
                        crop = null;
                    }
                }
                int colon = body.indexOf(':');
                if (colon > 0 && colon < body.length() - 1)
                {
                    String albumId = body.substring(0, colon).trim();
                    try
                    {
                        int seq = Integer.parseInt(body.substring(colon + 1).trim());
                        if (!albumId.isEmpty() && seq >= 0)
                        {
                            String url = photoThumbUrl(albumId, seq);
                            return crop == null ? url : url + "?crop=" + crop;
                        }
                    }
                    catch (NumberFormatException ignored)
                    {
                        // 脏行：当没设手动头像，落到 avatar_path
                    }
                }
            }
        }
        return siteUrl(avatarPath);
    }

    /** 站内缩略图 URL：{@code /api/media/thumb/p/<albumId>/<pad4(seq)>}（与前端 photoThumbUrl 完全同一条规则） */
    private static String photoThumbUrl(String albumId, int seq)
    {
        StringBuilder url = new StringBuilder(AVATAR_THUMB_PREFIX).append(albumId).append('/');
        String digits = String.valueOf(seq);
        for (int i = digits.length(); i < 4; i++)
        {
            url.append('0');
        }
        return url.append(digits).toString();
    }

    /** 历史 avatar_path 归一：http(s) / '//' / 已带 '/' 原样用，其余当成站点根相对（与前端 normalizeAvatarPath 同规则） */
    private static String siteUrl(String raw)
    {
        String path = trimToNull(raw);
        if (path == null)
        {
            return null;
        }
        String lower = path.toLowerCase(java.util.Locale.ROOT);
        if (lower.startsWith("http://") || lower.startsWith("https://") || path.startsWith("//")
                || path.startsWith("/"))
        {
            return path;
        }
        return "/" + path;
    }

    private static String limit(String value, int max, String field)
    {
        String clean = trimToNull(value);
        if (clean != null && clean.length() > max)
        {
            throw MediaException.badRequest(field + " 最长 " + max + " 个字符");
        }
        return clean;
    }

    private static List<Long> distinctIds(List<Long> ids)
    {
        if (ids == null || ids.isEmpty())
        {
            return List.of();
        }
        Set<Long> set = new LinkedHashSet<>();
        for (Long id : ids)
        {
            if (id == null)
            {
                throw MediaException.badRequest("personIds 里含空 id");
            }
            set.add(id);
        }
        if (set.size() > PERSON_IDS_MAX)
        {
            throw MediaException.badRequest("personIds 一次最多 " + PERSON_IDS_MAX + " 个");
        }
        return new ArrayList<>(set);
    }

    private static String formatDate(java.util.Date date)
    {
        return date == null ? null : new SimpleDateFormat(DATE_PATTERN).format(date);
    }

    private void invalidateIndex()
    {
        try
        {
            mediaIndexService.invalidateSnapshot();
        }
        catch (RuntimeException e)
        {
            // 索引失效失败不能回滚已经写好的人物绑定：最多让用户端晚 60s 看到
            log.warn("索引快照失效失败: {}", e.getMessage());
        }
    }

    private static String trimToNull(String value)
    {
        if (value == null)
        {
            return null;
        }
        String text = value.trim();
        return text.isEmpty() ? null : text;
    }
}

