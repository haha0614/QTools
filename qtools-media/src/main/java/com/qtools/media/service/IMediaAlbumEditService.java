package com.qtools.media.service;

import java.util.Map;

/**
 * 站端相册编辑（改名 / 备注）服务
 *
 * <p>与管理端 {@code PUT /api/media/admin/album/{id}} 的区别只在入口与闸门：本服务由
 * {@code MediaEditController} 调用，写之前统一过 {@code requireWritable()}；
 * SQL 与管理端同语义（改名置 {@code title_pinned=1}），备注列 {@code note} 扫描端不覆盖，
 * 因此两处编辑都能扛住重扫。</p>
 *
 * <p><b>不做的事</b>：自定义封面。{@code cover_path} 每次重扫都会被扫描脚本覆盖，
 * 要支持得先加 {@code cover_pinned} 列并改 {@code scan-media.js}，不在本期范围。</p>
 *
 * @author qtools
 */
public interface IMediaAlbumEditService
{
    /**
     * 改册名：trim 后非空、≤200 字；成功返回 {@code {id,title,titlePinned:true}}
     *
     * @param id    相册 id
     * @param title 新册名
     * @return 更新后的相册摘要
     */
    Map<String, Object> renameAlbum(String id, String title);

    /**
     * 改册备注：null / 空串 = 清空；≤1000 字；成功返回 {@code {id,note}}
     *
     * @param id   相册 id
     * @param note 新备注
     * @return 更新后的备注
     */
    Map<String, Object> updateNote(String id, String note);
}
