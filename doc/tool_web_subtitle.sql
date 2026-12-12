-- =====================================================================
-- 视频双语字幕表（tool_web_subtitle）
--
-- 2026-12-12 新增（代码审查 P0-05）：ToolWebSubtitleMapper.xml:13,19,25 直接查这张表，
--   而 docker/init 下此前 0 命中 —— 容器初始化的库一访问 /api/tool/web/** 就 Table doesn't exist。
--   结构与生产库 show create table 一致（同名迁移：2026-11-26-web-subtitle.sql）。
-- 幂等：create table if not exists。
-- =====================================================================
create table if not exists tool_web_subtitle
(
  id         bigint       not null auto_increment comment '主键',
  post_id    bigint       not null comment 'tool_web_post.id',
  seg        int          not null default 0 comment '第几段视频（多视频帖按段生成）',
  lang_src   varchar(16)  not null default 'ja' comment '源语言',
  lang_dst   varchar(16)  not null default 'zh' comment '目标语言',
  status     tinyint      not null default 0 comment '0 待生成 / 1 生成中 / 2 成功 / 3 失败',
  progress   tinyint      not null default 0 comment '进度百分比',
  dur_ms     bigint       not null default 0 comment '字幕覆盖时长（毫秒）',
  cue_count  int          not null default 0 comment 'cue 条数',
  engine     varchar(64)  not null default '' comment '引擎标识（whisper 模型 + 翻译模型）',
  file_path  varchar(255) not null default '' comment 'vtt 绝对路径（相对 qtools.home 可重定位）',
  err        varchar(500) not null default '' comment '失败原因（不含字幕原文）',
  started_at datetime     null comment '本次开跑时间（超 2 小时视为僵死）',
  created_at datetime     not null default current_timestamp comment '创建时间',
  updated_at datetime     not null default current_timestamp on update current_timestamp comment '更新时间',
  owner_key  varchar(64)  null comment '归属键：u:<userId> 或匿名设备键（X-Ms-Owner），删除/重建按它做归属校验',
  primary key (id),
  unique key uk_post_seg (post_id, seg),
  key idx_status (status),
  key idx_owner_key (owner_key)
) engine = InnoDB
  default charset = utf8mb4
  comment = '视频双语字幕';
