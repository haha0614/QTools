-- =====================================================================
-- 「外部站点镜像」聚合表（P6.110）：把第三方站点的条目索引到本站
--
-- 目的：内容仍然是人家的（我们不做转存），但「承载页是我们自己的」——
-- 去广告、按我们自己的分类/标签/收藏/播放器来组织。
--
-- 为什么只存元数据：视频是 HLS 签名流（auth_key 带时效），URL 存下来第二天就失效；
-- 播放时由 sidecar 现取当次地址（见 qtools-tool/web 下的代理），这里只留定位信息。
--
-- 2026-12-12 修正（代码审查 P0-05）：本文件原来只建 20 列，而后来的 tags / content /
--   content_text / image_count / video_count / video_url / video_urls / video_ratios /
--   featured / published_full / featured_kind / date_inferred / home_rank / video_file /
--   download_state / download_percent / download_error / downloaded_at 全都没有 DDL，
--   只存在于生产库 → 新机器按本目录初始化后，mapper 一 select 就 Unknown column，
--   /api/tool/web/** 整片 500。现按生产库 show create table 原文回写为基线。
--
-- 幂等：create table if not exists，已有库重复执行不报错、不改结构。
-- 若你的库是「旧 init + 重放迁移」建起来的，用
--   QTools/doc/migrations/2026-12-12-web-post-columns-catchup.sql 补齐缺列。
-- =====================================================================
create table if not exists tool_web_post
(
  id                 bigint        not null auto_increment comment '主键',
  source              varchar(32)  not null default 'mrds' comment '来源标识（多站点聚合时区分）',
  source_id           varchar(32)  not null comment '源站条目 id（URL 里的 /archives/<id>/）',
  title               varchar(300) not null comment '标题',
  category            varchar(64)  null comment '源站分类（主题大赛 / 投稿原创 …）',
  tags                varchar(512) null comment '标签，逗号分隔',
  cover               varchar(512) null comment '封面图 URL',
  published_at        varchar(32)  null comment '源站发布日期（原文，含中文，先不解析）',
  url                 varchar(512) not null comment '源站详情页完整 URL',
  source_rank         int          not null default 0 comment '抓取时在源站列表里的位次（同日多条按它还原源站先后）',
  has_video           tinyint      not null default 0 comment '该条目是否带播放器',
  created_at          datetime     not null default current_timestamp,
  updated_at          datetime     not null default current_timestamp on update current_timestamp,
  content             json         null comment '正文块：文字/图片/视频，按源站顺序',
  content_text        text         null comment '正文纯文本（搜索用）',
  image_count         int          not null default 0 comment '正文图片数',
  video_count         int          not null default 0 comment '正文视频数',
  orientation         varchar(2)   null,
  video_url           varchar(1024) null comment '最近一次抓到的播放地址（带签名，会过期，仅供即时使用）',
  video_urls          text         null comment '全部播放地址（JSON 数组）；多视频帖子按顺序存放',
  video_ratios        text         null comment '每段宽高比（JSON 数组），resign-sidecar 跑 ffprobe 回写',
  -- 源站日期是中文原文（'2026 年 11 月 15 日'），排序用这个自动算出来的标准日期。
  -- 归档抓取会故意写「6 月 7 日」这种无年份写法（硬推年份会造假数据），
  -- 所以缺年份时必须解析成 NULL 而不是报 1411，见 2026-11-25-published-ts-tolerant.sql。
  published_ts        date         generated always as (
    case when regexp_like(published_at, '^[0-9]{4}-[0-9]{2}-[0-9]{2}')
         then str_to_date(published_at, '%Y-%m-%d')
         when published_at like '%年%'
         then str_to_date(replace(replace(replace(published_at, ' 年 ', '-'), ' 月 ', '-'), ' 日', ''), '%Y-%m-%d')
         else null end
  ) stored,
  featured            tinyint      not null default 0 comment '源站精选/置顶（首页精选位 + 分类页顶部非更新序的置顶条目）',
  published_full      datetime     null comment '源站详情页的完整发布时间（含时分秒），列表排序以它为准',
  featured_kind       varchar(16)  null comment 'home=首页精选 pinned=分类置顶 both=两者',
  date_inferred       tinyint      not null default 0 comment '日期是按归档顺序推算出来的（源站归档页没有年份），不是真数据',
  home_rank           int          null comment '源站首页精选里的位置（编辑排序，1=第一个）',
  video_file          varchar(512) null comment '入库后的本地视频路径（/web/<源站id>/video.mp4）',
  download_state      varchar(16)  null comment 'queued / running / done / error',
  download_percent    int          not null default 0 comment '下载进度百分比',
  download_error      varchar(255) null comment '失败原因',
  downloaded_at       datetime     null comment '入库完成时间',
  archive_state       varchar(16)  null comment '归档状态：pending/running/done/partial/failed',
  archive_percent     int          null comment '归档进度 0-100（按已下载段数算）',
  archive_error       varchar(255) null comment '归档失败原因',
  archived_at         datetime     null comment '整帖落地完成时间',
  source_etag         varchar(128) null comment '源站 ETag/Last-Modified，判断源站是否改过',
  source_len          bigint       null comment '源站 HTML 字节数',
  source_hash         char(64)     null comment '正文容器 sha256（十六进制）',
  source_checked_at   datetime     null comment '上次检查源站变更时间（12 小时内不重复检查）',
  primary key (id),
  unique key uk_web_post (source, source_id),
  key idx_web_post_cat (source, category),
  key idx_web_post_created (source, id),
  key idx_web_post_rank (source, source_rank),
  key idx_web_post_ts (source, published_ts),
  key idx_post_source_orientation (source, orientation),
  key idx_post_archive_state (archive_state, id),
  -- 中文搜索必须带 with parser ngram，否则 match 命中数会掉到 0
  fulltext key ft_web_text (title, content_text) with parser ngram
) engine = InnoDB
  default charset = utf8mb4
  comment = '外部站点条目索引（本站只做承载页）';
