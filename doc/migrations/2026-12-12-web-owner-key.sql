-- =====================================================================
-- 2026-12-12 匿名写接口收紧：给 tool_web_download / tool_web_subtitle 加归属键 owner_key
-- （代码审查 P0-01）
--
-- 背景：PermitAllUrlProperties 把类级 @Anonymous 展开成该 controller 的**全部**方法，
--   于是 WebSubtitleController 的 DELETE /api/tool/web/subtitle/{postId}、
--   POST /api/tool/web/subtitle/{postId}/build 与下载记录接口都是**匿名可写**。
--   QTools-C 是匿名公开前台，没有 Authorization，所以不能改回「要求登录」——
--   改为给匿名访客一个稳定的自标识（前端 localStorage['ms.owner']，走 X-Ms-Owner），
--   落到这两张表的 owner_key 上做归属校验：
--     * tool_web_subtitle：WebSubtitleController（删除 / 重建）按 owner_key 过滤，
--       缺失或不一致返回 403，且不触发 whisper；
--     * tool_web_download：WebDownloadController（下载记录三接口）同规则。
--   没有这一列，两个 controller 的 where owner_key = ? 会直接 Unknown column。
--
-- 幂等：列与索引都先查 information_schema，全齐时整段 no-op（生产库走这条路径，
--   重跑两次不改结构）。故意不写 after <列>：列顺序对功能没有影响，
--   却能让「同一条 ALTER 里后加的列」不再变成失败源。
-- =====================================================================
use qtools;

-- ---------------------------------------------------------------------------
-- 一、tool_web_download.owner_key + idx_owner_key
-- ---------------------------------------------------------------------------
set @need_col := (select count(*) = 0 from information_schema.columns
                   where table_schema = 'qtools' and table_name = 'tool_web_download'
                     and column_name = 'owner_key');
set @col_ddl := if(@need_col,
  'alter table tool_web_download add column owner_key varchar(64) null comment ''归属键：u:<userId> 或匿名设备键（X-Ms-Owner），下载记录三接口按它做归属校验''',
  'do 0');
prepare s from @col_ddl; execute s; deallocate prepare s;

set @need_idx := (select count(*) = 0 from information_schema.statistics
                   where table_schema = 'qtools' and table_name = 'tool_web_download'
                     and index_name = 'idx_owner_key');
set @idx_ddl := if(@need_idx,
  'alter table tool_web_download add index idx_owner_key (owner_key)',
  'do 0');
prepare s from @idx_ddl; execute s; deallocate prepare s;

-- ---------------------------------------------------------------------------
-- 二、tool_web_subtitle.owner_key + idx_owner_key
-- ---------------------------------------------------------------------------
set @need_col := (select count(*) = 0 from information_schema.columns
                   where table_schema = 'qtools' and table_name = 'tool_web_subtitle'
                     and column_name = 'owner_key');
set @col_ddl := if(@need_col,
  'alter table tool_web_subtitle add column owner_key varchar(64) null comment ''归属键：u:<userId> 或匿名设备键（X-Ms-Owner），删除/重建按它做归属校验''',
  'do 0');
prepare s from @col_ddl; execute s; deallocate prepare s;

set @need_idx := (select count(*) = 0 from information_schema.statistics
                   where table_schema = 'qtools' and table_name = 'tool_web_subtitle'
                     and index_name = 'idx_owner_key');
set @idx_ddl := if(@need_idx,
  'alter table tool_web_subtitle add index idx_owner_key (owner_key)',
  'do 0');
prepare s from @idx_ddl; execute s; deallocate prepare s;

-- ---------------------------------------------------------------------------
-- 自检：必须返回 0（列齐 + 索引齐）
-- ---------------------------------------------------------------------------
select
  (select count(*) from information_schema.columns    where table_schema = 'qtools' and table_name = 'tool_web_download' and column_name = 'owner_key') as dl_column,
  (select count(*) from information_schema.statistics where table_schema = 'qtools' and table_name = 'tool_web_download' and index_name = 'idx_owner_key') as dl_index,
  (select count(*) from information_schema.columns    where table_schema = 'qtools' and table_name = 'tool_web_subtitle' and column_name = 'owner_key') as sub_column,
  (select count(*) from information_schema.statistics where table_schema = 'qtools' and table_name = 'tool_web_subtitle' and index_name = 'idx_owner_key') as sub_index;
