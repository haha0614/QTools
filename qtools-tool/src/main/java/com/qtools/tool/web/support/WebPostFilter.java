package com.qtools.tool.web.support;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import jakarta.servlet.http.HttpServletRequest;
import com.qtools.common.exception.ServiceException;

/**
 * 「内容聚合」列表/计数/定位接口的统一筛选条件。
 *
 * <p>前端只维护一套筛选参数，/posts、/facets、/locate、/locate-date、/day-counts、
 * /user-items 都从请求解析成这个对象，再由 ToolWebPostMapper.xml 的 postConditions
 * 片段复用同一段 WHERE，避免各接口参数集合不一致。</p>
 */
public class WebPostFilter
{
    private String source = "mrds";
    private String qLike;
    private String ftQuery;
    private Boolean ftOr;
    private List<String> likeTokens = new ArrayList<>();
    private String category;
    private String tag;
    private List<String> tags = new ArrayList<>();
    private List<String> blockTags = new ArrayList<>();
    private String dateFrom;
    private String dateTo;
    private String featured;
    private String videoType;
    private Integer minVideos;
    private String orientation;
    private String ownerKey;
    private String kind;
    private int offset;
    private int limit;
    private Long postId;
    private String day;
    private String from;
    private String to;

    /** 从请求读取 source（facets/tags 只用这一项；筛选接口还调用 applySelection） */
    public static WebPostFilter parse(HttpServletRequest request)
    {
        WebPostFilter f = new WebPostFilter();
        String src = trimToNull(request.getParameter("source"));
        f.setSource(src == null ? "mrds" : src);
        return f;
    }

    /** 解析所有筛选参数；标签超过 20 个、minVideos 不是整数时返回明确 400 */
    public void applySelection(HttpServletRequest request)
    {
        String cleanQ = trimToNull(request.getParameter("q"));
        parseSearch(cleanQ);
        this.category = trimToNull(request.getParameter("category"));
        this.tag = trimToNull(request.getParameter("tag"));
        this.tags = parseTags(request.getParameter("tags"));
        this.dateFrom = trimToNull(request.getParameter("dateFrom"));
        this.dateTo = trimToNull(request.getParameter("dateTo"));
        this.featured = trimToNull(request.getParameter("featured"));
        this.videoType = trimToNull(request.getParameter("videoType"));
        this.orientation = trimToNull(request.getParameter("orientation"));
        String rawMin = trimToNull(request.getParameter("minVideos"));
        if (rawMin != null)
        {
            try
            {
                this.minVideos = Integer.valueOf(rawMin);
            }
            catch (NumberFormatException e)
            {
                throw new ServiceException("minVideos 必须是整数", Integer.valueOf(400));
            }
        }
    }

    private void parseSearch(String cleanQ)
    {
        if (cleanQ == null)
        {
            this.qLike = null;
            this.ftQuery = null;
            this.ftOr = Boolean.TRUE;
            this.likeTokens = new ArrayList<>();
            return;
        }
        // 搜索拆词：长度 ≥2 的词走 ngram 全文（多词 AND），单字词走 LIKE；单关键词时全文与标题/标签是「或」
        List<String> tokens = new ArrayList<>();
        for (String piece : cleanQ.split("\\s+"))
        {
            String t = piece.replaceAll("[+\\-<>()~*\"@]", "").trim();
            if (!t.isEmpty() && !tokens.contains(t))
            {
                tokens.add(t);
            }
        }
        List<String> ftTokens = new ArrayList<>();
        List<String> singles = new ArrayList<>();
        for (String t : tokens)
        {
            if (t.length() >= 2)
            {
                ftTokens.add(t);
            }
            else if (singles.size() < 3)
            {
                singles.add(t);
            }
        }
        StringBuilder ft = new StringBuilder();
        for (String t : ftTokens)
        {
            if (ft.length() > 0)
            {
                ft.append(' ');
            }
            ft.append('+').append(t);
        }
        this.ftQuery = ft.length() == 0 ? null : ft.toString();
        this.ftOr = tokens.size() <= 1 ? Boolean.TRUE : Boolean.FALSE;
        this.qLike = tokens.size() <= 1 ? cleanQ : null;
        this.likeTokens = singles;
    }

    private static List<String> parseTags(String raw)
    {
        List<String> out = new ArrayList<>();
        if (raw == null)
        {
            return out;
        }
        List<String> seen = new ArrayList<>();
        for (String piece : raw.split(","))
        {
            String t = piece.trim();
            if (!t.isEmpty() && !seen.contains(t))
            {
                seen.add(t);
            }
        }
        if (seen.size() > 20)
        {
            throw new ServiceException("最多选择 20 个标签（当前 " + seen.size() + " 个）", Integer.valueOf(400));
        }
        out.addAll(seen);
        return out;
    }

    public static String trimToNull(String s)
    {
        return s == null || s.trim().isEmpty() ? null : s.trim();
    }

    /** 筛选摘要，便于排查时打印 */
    public Map<String, Object> summary()
    {
        Map<String, Object> m = new LinkedHashMap<>();
        m.put("source", source);
        m.put("qLike", qLike);
        m.put("ftQuery", ftQuery);
        m.put("category", category);
        m.put("tag", tag);
        m.put("tags", tags);
        m.put("blockTags", blockTags);
        m.put("dateFrom", dateFrom);
        m.put("dateTo", dateTo);
        m.put("featured", featured);
        m.put("videoType", videoType);
        m.put("minVideos", minVideos);
        m.put("orientation", orientation);
        return m;
    }

    public String getSource() { return source; }
    public void setSource(String source) { this.source = source; }
    public String getqLike() { return qLike; }
    public void setqLike(String qLike) { this.qLike = qLike; }
    public String getQ() { return qLike; }
    public String getFtQuery() { return ftQuery; }
    public void setFtQuery(String ftQuery) { this.ftQuery = ftQuery; }
    public Boolean getFtOr() { return ftOr; }
    public void setFtOr(Boolean ftOr) { this.ftOr = ftOr; }
    public List<String> getLikeTokens() { return likeTokens; }
    public void setLikeTokens(List<String> likeTokens) { this.likeTokens = likeTokens == null ? new ArrayList<>() : likeTokens; }
    public String getCategory() { return category; }
    public void setCategory(String category) { this.category = category; }
    public String getTag() { return tag; }
    public void setTag(String tag) { this.tag = tag; }
    public List<String> getTags() { return tags; }
    public void setTags(List<String> tags) { this.tags = tags == null ? new ArrayList<>() : tags; }
    public List<String> getBlockTags() { return blockTags; }
    public void setBlockTags(List<String> blockTags) { this.blockTags = blockTags == null ? new ArrayList<>() : blockTags; }
    public String getDateFrom() { return dateFrom; }
    public void setDateFrom(String dateFrom) { this.dateFrom = dateFrom; }
    public String getDateTo() { return dateTo; }
    public void setDateTo(String dateTo) { this.dateTo = dateTo; }
    public String getFeatured() { return featured; }
    public void setFeatured(String featured) { this.featured = featured; }
    public String getVideoType() { return videoType; }
    public void setVideoType(String videoType) { this.videoType = videoType; }
    public Integer getMinVideos() { return minVideos; }
    public void setMinVideos(Integer minVideos) { this.minVideos = minVideos; }
    public String getOrientation() { return orientation; }
    public void setOrientation(String orientation) { this.orientation = orientation; }
    public String getOwnerKey() { return ownerKey; }
    public void setOwnerKey(String ownerKey) { this.ownerKey = ownerKey; }
    public String getKind() { return kind; }
    public void setKind(String kind) { this.kind = kind; }
    public int getOffset() { return offset; }
    public void setOffset(int offset) { this.offset = offset; }
    public int getLimit() { return limit; }
    public void setLimit(int limit) { this.limit = limit; }
    public Long getPostId() { return postId; }
    public void setPostId(Long postId) { this.postId = postId; }
    public String getDay() { return day; }
    public void setDay(String day) { this.day = day; }
    public String getFrom() { return from; }
    public void setFrom(String from) { this.from = from; }
    public String getTo() { return to; }
    public void setTo(String to) { this.to = to; }
}
