package com.qtools.tool.mapper;

import java.util.List;
import java.util.Map;
import org.apache.ibatis.annotations.Param;
import com.qtools.tool.web.support.WebPostFilter;

/**
 * 外部站点条目索引（P6.110）
 *
 * <p>只做「本站承载页」需要的那几列：标题 / 分类 / 标签 / 封面 / 日期 / 源站 URL。
 * 播放地址不放这里 —— 它是签名 HLS，存下来第二天就失效，播放时由代理现取。</p>
 */
public interface ToolWebPostMapper
{
    /** 分页查询（全部筛选条件统一放在 WebPostFilter，SQL 与计数/定位/日历共用同一段条件） */
    List<Map<String, Object>> selectPage(WebPostFilter filter);

    long countPage(WebPostFilter filter);

    /** 方向分布：{@code [{o:'l',c:2453},{o:'p',c:2403}]}（只统计已判定方向的） */
    List<Map<String, Object>> selectOrientationCounts(@Param("source") String source,
            @Param("blockTags") List<String> blockTags);

    /** 找"该日期（含）之前最新的一条"，用于按日期跳转时直接定位到那条真实帖子 */
    Long selectIdByDate(WebPostFilter filter);

    /** 每天有多少条（自定义月历用） */
    List<Map<String, Object>> selectDayCounts(WebPostFilter filter);

    Map<String, Object> selectOne(@Param("id") Long id);

    /** 只取标题/封面（运行状态页重签队列遥测用；不像 selectOne 那样带出正文） */
    Map<String, Object> selectPostMeta(@Param("id") Long id);

    /** 合集帖正文里指向其它帖子的链接：按源站 id 批量取目标帖摘要（link block 用） */
    List<Map<String, Object>> selectPostBriefBySourceIds(@Param("source") String source,
            @Param("sourceIds") List<String> sourceIds);

    /** 多视频：取第 index 个播放地址（video_urls 里没有就退回 video_url） */
    String selectVideoUrl(@Param("id") Long id, @Param("index") int index);

    /** 库里已有几段播放地址（重签结果变短时要靠它兜住） */
    Integer countVideoUrls(@Param("id") Long id);

    /** 源站详情页 URL（签名过期时交给重签 sidecar 用） */
    String selectSourceUrl(@Param("id") Long id);

    /**
     * 重签结果比库里短时的回写：只覆盖回来的前 N 段，数组尾部原样保留。
     *
     * <p>不能只写 video_url —— 播放第 1 段读的是 {@code video_urls[0]}（见 {@link #selectVideoUrl}），
     * 只更新缓存列等于新签名永远进不了播放路径：每次播放拿陈旧地址 → 源站 400 → 重签 →
     * 又只写 video_url，死循环（5906 每 10s 转一圈，前端重试 9 次全落空）。</p>
     *
     * <p>历史实现还会把 video_count 压成 1，段数就此和数组对不上，这里一并按数组长度校正。</p>
     */
    int patchVideoUrls(@Param("id") Long id, @Param("urls") java.util.List<String> urls);

    /**
     * 重签后整组回写（多视频）。
     *
     * videoUrl 单独传参，不再用 SQL 的 json_extract 从字符串里取第一段——
     * 那样只要传进来的是"字符串字面量"，取出来就是引号里的第一个字符，
     * 曾把 video_url 写成过一个逗号，播放器直接 manifestLoadError。
     */
    int updateVideoUrls(@Param("id") Long id, @Param("videoUrl") String videoUrl,
            @Param("videoUrls") String videoUrls, @Param("videoCount") int videoCount);

    /** 分类计数（只列有内容的分类） */
    List<Map<String, Object>> selectCategoryCounts(@Param("source") String source,
            @Param("blockTags") List<String> blockTags);

    /** 全部标签原文（逗号分隔，已排除含被屏蔽标签的条目），由调用方切分统计 —— 标签是逗号串，SQL 里拆不划算 */
    List<String> selectAllTags(@Param("source") String source,
            @Param("blockTags") List<String> blockTags);

    /** 有内容的日期（yyyy-MM-dd + 条数）：前端用它把没有内容的日期置灰 */
    List<Map<String, Object>> selectDateCounts(@Param("source") String source,
            @Param("blockTags") List<String> blockTags);

    /** 定位：某条在当前筛选下排第几（0-based），用于"回到上次浏览位置"直接跳页 */
    long countBefore(WebPostFilter filter);

    /** 锚点是否仍在当前筛选结果集内 */
    long countAnchorMatch(WebPostFilter filter);

    /** 有真实日期的条数（日期筛选能覆盖到的部分） */
    long countDated(@Param("source") String source, @Param("blockTags") List<String> blockTags);

    long countAll(@Param("source") String source, @Param("blockTags") List<String> blockTags);

    /** 收藏 / 看过 写入（重复插入忽略） */
    int addUserItem(@Param("ownerKey") String ownerKey, @Param("postId") Long postId, @Param("kind") String kind);

    int removeUserItem(@Param("ownerKey") String ownerKey, @Param("postId") Long postId, @Param("kind") String kind);

    /** 下载记录 */
    int insertDownload(@Param("postId") Long postId, @Param("mode") String mode,
            @Param("state") String state, @Param("params") String params, @Param("kind") String kind);

    /** 上一条 insert 的自增 id（多参数 insert 无法用 keyProperty 回填） */
    long selectLastInsertId();

    int updateDownload(@Param("id") Long id, @Param("state") String state,
            @Param("percent") int percent, @Param("sizeBytes") Long sizeBytes, @Param("error") String error);

    Map<String, Object> selectDownload(@Param("id") Long id);

    List<Map<String, Object>> selectDownloads(@Param("limit") int limit, @Param("ownerKey") String ownerKey);

    /** 标签黑名单 */
    List<String> selectBlockedTags(@Param("ownerKey") String ownerKey);

    int addBlockedTag(@Param("ownerKey") String ownerKey, @Param("tag") String tag);

    int removeBlockedTag(@Param("ownerKey") String ownerKey, @Param("tag") String tag);

    /** 收藏 / 浏览记录的分页行（连主表，应用当前筛选与黑名单，结果与 /posts 同结构） */
    List<Map<String, Object>> selectUserItems(WebPostFilter filter);

    long countUserItems(WebPostFilter filter);

    /** 某个 owner 的收藏 / 看过 id 列表（新的在前） */
    List<Long> selectUserItemIds(@Param("ownerKey") String ownerKey, @Param("kind") String kind,
            @Param("limit") int limit);

    /** 批量写入用户条目（收藏 / 看过 / 已浏览），重复忽略；调用方负责控制 postIds 非空与批量大小 */
    int addUserItems(@Param("ownerKey") String ownerKey, @Param("kind") String kind,
            @Param("postIds") List<Long> postIds);

    /** 给定的帖子 id 里，该 owner 已有该 kind 记录的那些（每日大赛右侧竖线：只查当前已加载的帖子） */
    List<Long> selectUserItemIdsAmong(@Param("ownerKey") String ownerKey, @Param("kind") String kind,
            @Param("postIds") List<Long> postIds);

    /** 跨设备阅读位置：上次看到 last_seen / 上次浏览位置 anchor（post_id=0 为清除墓碑，at_ms 最新覆盖） */
    Map<String, Object> selectUserPosition(@Param("ownerKey") String ownerKey, @Param("kind") String kind);

    int upsertUserPosition(@Param("ownerKey") String ownerKey, @Param("kind") String kind,
            @Param("postId") Long postId, @Param("title") String title,
            @Param("pageNo") Integer pageNo, @Param("topPx") Integer topPx, @Param("atMs") Long atMs);

    /** 空闲预热重签候选：最近收藏的视频帖（按收藏时间倒序） */
    List<Long> selectWarmFavIds(@Param("limit") int limit);

    /** 空闲预热重签候选：置顶 / 精选的视频帖（置顶在前，再按首页排序） */
    List<Long> selectWarmFeaturedIds(@Param("limit") int limit);

    /** 空闲预热重签候选：最近看过的视频帖（按看过时间倒序） */
    List<Long> selectWarmSeenIds(@Param("limit") int limit);

    /** 空闲预热重签候选：最新入库的视频帖（按入库时间倒序） */
    List<Long> selectWarmLatestIds(@Param("limit") int limit);
}
