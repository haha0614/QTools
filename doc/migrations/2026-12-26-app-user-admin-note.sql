-- 2026-12-26 用户端账号：管理员备注独立成列
-- 背景：此前管理端「备注」直接写 app_user.review_note，而该列同时是审核拒绝原因（被拒用户登录 403 文案），
--       管理员改备注会悄悄改掉登录提示。现拆为 admin_note：review_note 只由审核接口写，admin_note 仅后台可见。
-- 谁在用：QTools/qtools-app/.../AppUserAdminServiceImpl.java（updateProfile 只写 adminNote、adminView 返回 adminNote/reviewNote）、
--         QTools/qtools-app/src/main/resources/mapper/app/AppUserMapper.xml（admin_note 映射与 setAdminNote）、
--         QTools-M/src/views/app/user/index.vue（编辑弹窗/详情使用 adminNote，审核备注仍显示 reviewNote）。
-- 幂等：列已存在则跳过。

use qtools;

set @col_exists := (
  select count(*) from information_schema.COLUMNS
  where TABLE_SCHEMA = database() and TABLE_NAME = 'app_user' and COLUMN_NAME = 'admin_note'
);
set @ddl := if(@col_exists = 0,
  'alter table app_user add column admin_note varchar(255) null comment ''管理员备注（仅后台可见，不参与登录拦截）'' after review_note',
  'select 1');
prepare stmt from @ddl;
execute stmt;
deallocate prepare stmt;
