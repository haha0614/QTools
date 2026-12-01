package com.qtools.media.service.impl;

import java.util.LinkedHashMap;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;
import com.qtools.media.domain.MediaAlbum;
import com.qtools.media.exception.MediaException;
import com.qtools.media.mapper.MediaAlbumMapper;
import com.qtools.media.service.IMediaAlbumEditService;
import com.qtools.media.service.IMediaIndexService;

/**
 * 站端相册编辑（改名 / 备注）实现
 *
 * <p>两条写路径都先取一次相册（不存在 404），再落库并让索引快照失效；
 * 校验口径与管理端 renameAlbum 保持一致（空名 400、超长 400）。</p>
 *
 * @author qtools
 */
@Service
public class MediaAlbumEditServiceImpl implements IMediaAlbumEditService
{
    private static final Logger log = LoggerFactory.getLogger(MediaAlbumEditServiceImpl.class);

    /** 与管理端 renameAlbum 相同的上限（列宽 300，留出余量） */
    private static final int TITLE_MAX = 200;

    /** media_album.note 列宽 1000 */
    private static final int NOTE_MAX = 1000;

    @Autowired
    private MediaAlbumMapper mediaAlbumMapper;

    @Autowired
    private IMediaIndexService mediaIndexService;

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> renameAlbum(String id, String title)
    {
        String albumId = id == null ? "" : id.trim();
        MediaAlbum album = requireAlbum(albumId);
        String name = title == null ? "" : title.trim();
        if (name.isEmpty())
        {
            throw MediaException.badRequest("册名不能为空");
        }
        if (name.length() > TITLE_MAX)
        {
            throw MediaException.badRequest("册名最长 200 个字符");
        }
        mediaAlbumMapper.updateAlbumTitle(album.getId(), name);
        mediaIndexService.invalidateSnapshot();
        log.info("站端改册名 id={} title={}", album.getId(), name);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("id", album.getId());
        out.put("title", name);
        out.put("titlePinned", true);
        return out;
    }

    @Override
    @Transactional(rollbackFor = Exception.class)
    public Map<String, Object> updateNote(String id, String note)
    {
        String albumId = id == null ? "" : id.trim();
        MediaAlbum album = requireAlbum(albumId);
        String text = note == null ? "" : note;
        if (text.length() > NOTE_MAX)
        {
            throw MediaException.badRequest("备注最长 1000 个字符");
        }
        String stored = text.trim().isEmpty() ? null : text;
        mediaAlbumMapper.updateAlbumNote(album.getId(), stored);
        mediaIndexService.invalidateSnapshot();
        log.info("站端改册备注 id={} len={}", album.getId(), stored == null ? 0 : stored.length());
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("id", album.getId());
        out.put("note", stored);
        return out;
    }

    /** 站端只编辑可见相册：隐藏 / 未采纳的册不在这里开放 */
    private MediaAlbum requireAlbum(String id)
    {
        MediaAlbum album = id.isEmpty() ? null : mediaAlbumMapper.selectAlbumById(id);
        if (album == null)
        {
            throw MediaException.notFound("相册不存在：" + id);
        }
        return album;
    }
}
