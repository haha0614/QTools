package com.qtools.media.mapper;

import java.util.Date;
import java.util.List;
import org.apache.ibatis.annotations.Param;
import com.qtools.media.domain.MediaAlbum;

/**
 * 媒体相册 数据层
 *
 * @author qtools
 */
public interface MediaAlbumMapper
{
    /** 查询全部未隐藏相册，按 sort/id 升序 */
    List<MediaAlbum> selectAlbumList();

    /** 按 id 查询单个未隐藏相册 */
    MediaAlbum selectAlbumById(String id);

    /** 未隐藏相册的最大修改时间 */
    Date selectMaxMtime();

    /** 改册名并置 title_pinned=1（重扫不覆盖） */
    int updateAlbumTitle(@Param("id") String id, @Param("title") String title);

    /** 改册备注（空串写 NULL） */
    int updateAlbumNote(@Param("id") String id, @Param("note") String note);
}
