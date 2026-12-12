create table if not exists tool_web_download (
  id          bigint      not null auto_increment,
  post_id     bigint      not null comment 'tool_web_post.id',
  mode        varchar(16) not null comment 'local=保存到本地 / media=保存到媒体站',
  kind        varchar(16) null comment 'video=视频 / images=图片集（2026-12-12 补：mapper 会 insert kind，缺这列新库必定 Unknown column）',
  state       varchar(16) not null comment 'queued/preparing/ready/done/error/pending_import',
  percent     int         not null default 0,
  size_bytes  bigint      null,
  params      text        null comment '存入媒体站时的参数（分级/人物/相册）JSON',
  error       varchar(255) null,
  created_at  datetime    not null default current_timestamp,
  finished_at datetime    null,
  owner_key   varchar(64) null comment '归属键：u:<userId> 或匿名设备键（X-Ms-Owner），下载记录三接口按它做归属校验',
  primary key (id),
  key idx_web_dl_post (post_id),
  key idx_web_dl_created (created_at),
  key idx_owner_key (owner_key)
) engine = InnoDB default charset = utf8mb4 comment = '内容聚合-下载记录';
