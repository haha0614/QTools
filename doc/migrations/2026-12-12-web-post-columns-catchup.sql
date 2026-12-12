-- 2026-12-12 tool_web_post 缺列补齐（代码审查 P0-05）
--
-- 背景：docker/init/14-tool-web-post.sql 曾只建 20 列，下面这些列从来没有 DDL 文件，
--   只存在于生产库（本文档来自生产库 show create table）。凡是「旧 init 建库 + 按
--   QTools/doc/migrations/README.md 重放迁移」的机器都会缺列，ToolWebPostMapper.xml 一
--   select 就 Unknown column，/api/tool/web/** 整片 500（同一类事故已踩过两回：
--   video_ratios 让详情 500、orientation 让 facets 整包失效）。
--
-- 幂等：只加 information_schema 里查不到的列，全齐时整段 no-op（生产库走这条路径，
--   不会触发任何 ALTER）。故意不写 after <列>：跨列依赖会让「同一条 ALTER 里后加的列」
--   变成失败源，列顺序对功能没有影响。
-- 风险：真正缺列时这是一次整表重建。tool_web_post 有 STORED 生成列 + 全文索引，
--   大表上要跑几十分钟（见 README「特例」）——缺两三列以上的大表请先停写再跑。
use qtools;

set @cols := (
  select group_concat(concat('add column ', w.n, ' ', w.d, ' comment ''', w.c, '''') separator ', ')
    from (
    select 'tags' as n, 'varchar(512) null' as d, '标签，逗号分隔' as c union all
    select 'content' as n, 'json null' as d, '正文块：文字/图片/视频，按源站顺序' as c union all
    select 'content_text' as n, 'text null' as d, '正文纯文本（搜索用）' as c union all
    select 'image_count' as n, 'int not null default 0' as d, '正文图片数' as c union all
    select 'video_count' as n, 'int not null default 0' as d, '正文视频数' as c union all
    select 'orientation' as n, 'varchar(2) null' as d, 'l 横屏 / p 竖屏 / null 未判定' as c union all
    select 'video_url' as n, 'varchar(1024) null' as d, '最近一次抓到的播放地址（带签名，会过期）' as c union all
    select 'video_urls' as n, 'text null' as d, '全部播放地址（JSON 数组）' as c union all
    select 'video_ratios' as n, 'text null' as d, '每段宽高比（JSON 数组）' as c union all
    select 'featured' as n, 'tinyint not null default 0' as d, '源站精选/置顶' as c union all
    select 'published_full' as n, 'datetime null' as d, '源站完整发布时间（含时分秒）' as c union all
    select 'featured_kind' as n, 'varchar(16) null' as d, 'home/pinned/both' as c union all
    select 'date_inferred' as n, 'tinyint not null default 0' as d, '日期是按归档顺序推算的' as c union all
    select 'home_rank' as n, 'int null' as d, '源站首页精选位次' as c union all
    select 'video_file' as n, 'varchar(512) null' as d, '入库后的本地视频路径' as c union all
    select 'download_state' as n, 'varchar(16) null' as d, 'queued/running/done/error' as c union all
    select 'download_percent' as n, 'int not null default 0' as d, '下载进度百分比' as c union all
    select 'download_error' as n, 'varchar(255) null' as d, '失败原因' as c union all
    select 'downloaded_at' as n, 'datetime null' as d, '入库完成时间' as c
    ) w
   where not exists (select 1 from information_schema.columns c
                      where c.table_schema = 'qtools' and c.table_name = 'tool_web_post'
                        and c.column_name = w.n)
);
set @ddl := if(@cols is null, 'do 0', concat('alter table tool_web_post ', @cols));
prepare s from @ddl; execute s; deallocate prepare s;

-- 自检：必须返回 0
select count(*) as missing_columns_after_catchup
  from (
    select 'tags' as n, 'varchar(512) null' as d, '标签，逗号分隔' as c union all
    select 'content' as n, 'json null' as d, '正文块：文字/图片/视频，按源站顺序' as c union all
    select 'content_text' as n, 'text null' as d, '正文纯文本（搜索用）' as c union all
    select 'image_count' as n, 'int not null default 0' as d, '正文图片数' as c union all
    select 'video_count' as n, 'int not null default 0' as d, '正文视频数' as c union all
    select 'orientation' as n, 'varchar(2) null' as d, 'l 横屏 / p 竖屏 / null 未判定' as c union all
    select 'video_url' as n, 'varchar(1024) null' as d, '最近一次抓到的播放地址（带签名，会过期）' as c union all
    select 'video_urls' as n, 'text null' as d, '全部播放地址（JSON 数组）' as c union all
    select 'video_ratios' as n, 'text null' as d, '每段宽高比（JSON 数组）' as c union all
    select 'featured' as n, 'tinyint not null default 0' as d, '源站精选/置顶' as c union all
    select 'published_full' as n, 'datetime null' as d, '源站完整发布时间（含时分秒）' as c union all
    select 'featured_kind' as n, 'varchar(16) null' as d, 'home/pinned/both' as c union all
    select 'date_inferred' as n, 'tinyint not null default 0' as d, '日期是按归档顺序推算的' as c union all
    select 'home_rank' as n, 'int null' as d, '源站首页精选位次' as c union all
    select 'video_file' as n, 'varchar(512) null' as d, '入库后的本地视频路径' as c union all
    select 'download_state' as n, 'varchar(16) null' as d, 'queued/running/done/error' as c union all
    select 'download_percent' as n, 'int not null default 0' as d, '下载进度百分比' as c union all
    select 'download_error' as n, 'varchar(255) null' as d, '失败原因' as c union all
    select 'downloaded_at' as n, 'datetime null' as d, '入库完成时间' as c
  ) w
 where not exists (select 1 from information_schema.columns c
                    where c.table_schema = 'qtools' and c.table_name = 'tool_web_post'
                      and c.column_name = w.n);
-- ---------------------------------------------------------------------------
-- 二、tool_web_download.kind（2026-12-12 补，同类缺列）
--   ToolWebPostMapper.xml 的 insertDownload 会写 kind，而 docker/init/15 与
--   QTools/doc/tool_web_download.sql 建表都没有这一列 → 从零建库的机器
--   POST /api/tool/web/download-record 直接 Unknown column 'kind'。
--   幂等：列已存在就 do 0。
-- ---------------------------------------------------------------------------
set @need_kind := (select count(*) = 0 from information_schema.columns
                    where table_schema = 'qtools' and table_name = 'tool_web_download'
                      and column_name = 'kind');
set @kind_ddl := if(@need_kind,
  'alter table tool_web_download add column kind varchar(16) null comment ''video=视频 / images=图片集'' after mode',
  'do 0');
prepare s from @kind_ddl; execute s; deallocate prepare s;

-- 自检：必须返回 0
select count(*) as kind_missing_after_catchup
  from (select 1 as one) x
 where not exists (select 1 from information_schema.columns
                    where table_schema = 'qtools' and table_name = 'tool_web_download'
                      and column_name = 'kind');
