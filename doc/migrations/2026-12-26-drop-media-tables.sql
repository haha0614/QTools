-- 2026-12-26 清理历史媒体站（Java qtools-media 模块）残留：31 张 media_* 表 + tool_info 的 /media 行
--
-- 背景：2026-12-09 Java 媒体模块整体删除，媒体站独立为 QMedia（Go + SQLite，E:/Work/QMedia）。
--       本库这些 media_* 表已无任何代码读写（QTools/QTools-C/QTools-M 均已去除引用）。
-- 备份：data/backups/qtools-media-tables-20261226.sql（31 表 31721 行，mysqldump 原始输出）
--       data/backups/qtools-tool_info-id4-20261226.sql（被删的 tool_info 行）
-- 幂等：DROP TABLE IF EXISTS / 定点 DELETE，重复执行影响 0 行。
use qtools;

DROP TABLE IF EXISTS media_album;
DROP TABLE IF EXISTS media_album_dir;
DROP TABLE IF EXISTS media_album_person;
DROP TABLE IF EXISTS media_album_rule;
DROP TABLE IF EXISTS media_event;
DROP TABLE IF EXISTS media_event_archive;
DROP TABLE IF EXISTS media_favorite;
DROP TABLE IF EXISTS media_owner;
DROP TABLE IF EXISTS media_person;
DROP TABLE IF EXISTS media_person_view;
DROP TABLE IF EXISTS media_photo;
DROP TABLE IF EXISTS media_photo_alias;
DROP TABLE IF EXISTS media_photo_bak_20261030;
DROP TABLE IF EXISTS media_playlist;
DROP TABLE IF EXISTS media_playlist_item;
DROP TABLE IF EXISTS media_rating_policy;
DROP TABLE IF EXISTS media_recent;
DROP TABLE IF EXISTS media_root;
DROP TABLE IF EXISTS media_saved_filter;
DROP TABLE IF EXISTS media_scan_job;
DROP TABLE IF EXISTS media_stats_daily;
DROP TABLE IF EXISTS media_studio;
DROP TABLE IF EXISTS media_tag;
DROP TABLE IF EXISTS media_video;
DROP TABLE IF EXISTS media_video_actor;
DROP TABLE IF EXISTS media_video_alias;
DROP TABLE IF EXISTS media_video_marker;
DROP TABLE IF EXISTS media_video_studio;
DROP TABLE IF EXISTS media_video_tag;
DROP TABLE IF EXISTS media_work;
DROP TABLE IF EXISTS media_work_segment;

-- 首页工具索引里的 /media 行（媒体站已不在用户端 SPA 路由里）
DELETE FROM tool_info WHERE id = 4 AND tool_route = '/media';

-- 自检（执行后应返回 0 / 0）：
-- SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='qtools' AND table_name LIKE 'media\_%';
-- SELECT COUNT(*) FROM tool_info WHERE tool_route LIKE '/media%';
