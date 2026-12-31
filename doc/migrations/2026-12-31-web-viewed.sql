-- 2026-12-31 每日大赛「已浏览」：帖子级停留状态，跟随账号
-- 背景：每日大赛右侧竖线按「行」着色 —— 该行已浏览帖子占比 > 50% 绿、否则灰。
--       「已浏览」= 帖子在视口内（露出面积 ≥ 50%）累计可见时间 ≥ 动态阈值（0.5s × 视口内帖子数，限幅 1.5s–12s）。
--       与「看过 seen（点开详情才标记）」是两套状态，互不影响；卡片上不显示任何已浏览角标。
-- 存储：复用 tool_web_user_item，kind='viewed'（唯一键 uk_web_user_item 已含 kind，无需新建表 / 加索引）。
--       owner_key 口径同收藏：登录态 u:<userId>；匿名前端走 localStorage 兜底，不写库。
-- 接口：WebUserItemController GET /api/tool/web/viewed-ids?ids=…（按已加载帖子反查）、POST /api/tool/web/viewed（批量上报）
-- 幂等：仅当 kind 列注释里还没有 viewed 时才 MODIFY。

use qtools;

set @has_viewed_comment := (
  select count(*) from information_schema.COLUMNS
  where TABLE_SCHEMA = database() and TABLE_NAME = 'tool_web_user_item'
    and COLUMN_NAME = 'kind' and COLUMN_COMMENT like '%viewed%'
);
set @ddl := if(@has_viewed_comment = 0,
  'alter table tool_web_user_item modify column kind varchar(8) not null comment ''fav 收藏 / seen 看过（点击）/ viewed 已浏览（停留）''',
  'select 1');
prepare stmt from @ddl;
execute stmt;
deallocate prepare stmt;
