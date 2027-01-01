-- 2027-01-01 工具可见/可用权限：tool_info.visibility + tool_user_grant 白名单表
--
-- 背景：有些工具不是所有用户都能用，需要在管理端（QTools-M）开启可见权限。
-- 方案（见 HANDOFF §78）：
--   1) tool_info.visibility 三档：0 公开（默认，含未登录）/ 1 登录可见（任意 app_user）/ 2 指定用户（白名单）
--      默认 0 → 存量 9 个工具行为与改动前完全一致，零回归。
--   2) tool_user_grant：visibility=2 的白名单，(tool_id, user_id) 唯一；expire_at NULL = 永久，
--      过期后自动失效（查询口径：expire_at is null or expire_at > now()）。
--   3) owner（app_user.role='owner'）永远全可见，不写白名单也不受影响。
-- 谁在用：
--   - QTools/qtools-tool/.../access/ToolAccessService.java（列表过滤 / 单工具判定 / @RequiresTool 拦截）
--   - QTools/qtools-tool/src/main/resources/mapper/tool/ToolGrantMapper.xml（白名单 CRUD）
--   - QTools/qtools-tool/src/main/resources/mapper/tool/ToolInfoMapper.xml（公共列表带 visibility）
-- 幂等：列已存在则跳过 ALTER；表用 create table if not exists。
use qtools;

-- 1) tool_info 加 visibility（幂等：靠 information_schema 判断，已存在就 no-op）
set @need_col := (select count(*) = 0 from information_schema.columns
                  where table_schema = 'qtools' and table_name = 'tool_info' and column_name = 'visibility');
set @s := if(@need_col,
  'alter table tool_info add column visibility char(1) not null default ''0'' comment ''可见范围：0公开（含未登录） 1登录可见 2指定用户'' after status',
  'select ''skip''');
prepare st from @s; execute st; deallocate prepare st;

-- 2) 工具可见白名单（visibility=2 时生效）
create table if not exists tool_user_grant (
  id          bigint       not null auto_increment comment '主键',
  tool_id     bigint       not null comment '工具 id（tool_info.id）',
  user_id     bigint       not null comment '用户端账号 id（app_user.id）',
  expire_at   datetime     null comment '到期时间；NULL = 永久。过期后授权自动失效（不删行，后台标灰）',
  remark      varchar(255) null comment '备注（预留）',
  granted_by  varchar(64)  null comment '后台操作人（sys_user.user_name）',
  created_at  datetime     not null default current_timestamp comment '授权时间',
  primary key (id),
  unique key uk_tool_user (tool_id, user_id),
  key idx_grant_user (user_id)
) engine=InnoDB default charset=utf8mb4 collate=utf8mb4_general_ci comment='工具可见白名单（tool_info.visibility=2 时生效）';
