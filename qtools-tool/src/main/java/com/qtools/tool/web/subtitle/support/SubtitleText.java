package com.qtools.tool.web.subtitle.support;

/**
 * 字幕链路用到的两个文本口径（原媒体站 {@code SynopsisText} 的子集）。
 *
 * <p>只保留 {@link SubtitleParser} 真正调用的两个方法：码点数与占位词归一化。</p>
 */
final class SubtitleText
{
    private static final String[] NOISE = { "无", "暂无", "未知", "未分类", "未标注", "无标签", "null", "NULL", "undefined" };

    private SubtitleText()
    {
    }

    /** 字符数（code point）：CJK / emoji 各算 1 */
    static int codePoints(String text)
    {
        return text == null ? 0 : text.codePointCount(0, text.length());
    }

    /** 去首尾空白 + 占位词归一化成空串（null / "无" / "暂无" → ""） */
    static String clean(String raw)
    {
        if (raw == null)
        {
            return "";
        }
        String text = raw.replace('\u00a0', ' ').replace('\u3000', ' ').trim();
        if (text.isEmpty())
        {
            return "";
        }
        for (String noise : NOISE)
        {
            if (noise.equals(text))
            {
                return "";
            }
        }
        return text;
    }
}
