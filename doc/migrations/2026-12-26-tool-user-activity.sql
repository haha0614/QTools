-- 2026-12-26 工具收藏 + 工具使用记录归属（账号/匿名设备）
-- 背景：个人中心新增「收藏 → 收藏的工具」与「历史 → 工具使用记录」。
--       tool_visit 原来只存 ip/ua，无法按人查；也没有工具收藏表。
--       归属键口径与 tool_web_user_item 一致：登录态 u:<userId>，匿名态为浏览器设备键（X-Ms-Owner）。
-- 谁在用：QTools/qtools-tool/.../WebToolUserController.java（/api/tool/web/tool-favorites、tool-favorite、tool-history）、
--         ToolFavoriteMapper.java+xml、ToolVisitMapper.java+xml、ToolVisitServiceImpl.java（埋点写 owner_key）、
--         AppAuthServiceImpl.claim（登录后把设备键数据并入账号）、AppUserAdminServiceImpl.delete（删除账号清理归属数据）。
-- 幂等：表使用 create table if not exists；列/索引先查 information_schema 再决定是否 alter。

use qtools;

create table if not exists tool_favorite (
  id bigint not null auto_increment comment '主键',
  owner_key varchar(64) not null comment '归属键：登录 u:<id> / 匿名设备键',
  tool_id bigint not null comment '工具 ID（tool_info.id）',
  created_at datetime not null default current_timestamp comment '收藏时间',
  primary key (id),
  unique key uk_tool_favorite_owner_tool (owner_key, tool_id),
  key idx_tool_favorite_owner_time (owner_key, created_at)
) engine=innodb default charset=utf8mb4 comment='工具收藏';

set @col_exists := (
  select count(*) from information_schema.COLUMNS
  where TABLE_SCHEMA = database() and TABLE_NAME = 'tool_visit' and COLUMN_NAME = 'owner_key'
);
set @ddl := if(@col_exists = 0,
  'alter table tool_visit add column owner_key varchar(64) null comment ''归属键：登录 u:<id> / 匿名设备键'' after user_agent',
  'select 1');
prepare stmt from @ddl;
execute stmt;
deallocate prepare stmt;

set @idx_exists := (
  select count(*) from information_schema.STATISTICS
  where TABLE_SCHEMA = database() and TABLE_NAME = 'tool_visit' and INDEX_NAME = 'idx_tool_visit_owner'
);
set @ddl := if(@idx_exists = 0,
  'alter table tool_visit add index idx_tool_visit_owner (owner_key, tool_id, create_time)',
  'select 1');
prepare stmt from @ddl;
execute stmt;
deallocate prepare stmt;
