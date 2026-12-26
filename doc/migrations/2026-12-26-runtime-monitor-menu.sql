-- 2026-12-26 新增「运行状态」页面（顶层侧栏菜单，与「工具管理」并列）：
-- 监控并管理 8765 重签 sidecar 与 QToolsWatchdog 计划任务。
-- 幂等：按 menu_id 主键 upsert；角色授权用 INSERT IGNORE。
use qtools;

INSERT INTO sys_menu (menu_id, menu_name, parent_id, order_num, path, component, query, route_name, is_frame, is_cache, menu_type, visible, status, perms, icon, create_by, create_time, update_by, update_time, remark)
VALUES (2106, '运行状态', 0, 6, 'runtime', 'monitor/runtime/index', '', '', 1, 0, 'C', '0', '0', 'monitor:runtime:list', 'server', 'admin', sysdate(), '', NULL, '重签 sidecar 与 watchdog 运行状态')
ON DUPLICATE KEY UPDATE
  menu_name=VALUES(menu_name), parent_id=VALUES(parent_id), order_num=VALUES(order_num), path=VALUES(path),
  component=VALUES(component), query=VALUES(query), route_name=VALUES(route_name), is_frame=VALUES(is_frame),
  is_cache=VALUES(is_cache), menu_type=VALUES(menu_type), visible=VALUES(visible), status=VALUES(status),
  perms=VALUES(perms), icon=VALUES(icon), remark=VALUES(remark);

INSERT INTO sys_menu (menu_id, menu_name, parent_id, order_num, path, component, query, route_name, is_frame, is_cache, menu_type, visible, status, perms, icon, create_by, create_time, update_by, update_time, remark)
VALUES (2107, '运行操作', 2106, 1, '', NULL, '', '', 1, 0, 'F', '0', '0', 'monitor:runtime:operate', '#', 'admin', sysdate(), '', NULL, '运行状态页启停/巡检/注册按钮')
ON DUPLICATE KEY UPDATE
  menu_name=VALUES(menu_name), parent_id=VALUES(parent_id), order_num=VALUES(order_num), path=VALUES(path),
  component=VALUES(component), query=VALUES(query), route_name=VALUES(route_name), is_frame=VALUES(is_frame),
  is_cache=VALUES(is_cache), menu_type=VALUES(menu_type), visible=VALUES(visible), status=VALUES(status),
  perms=VALUES(perms), icon=VALUES(icon), remark=VALUES(remark);

INSERT IGNORE INTO sys_role_menu (role_id, menu_id)
SELECT 1, 2106 FROM DUAL WHERE EXISTS (SELECT 1 FROM sys_role WHERE role_id = 1);
INSERT IGNORE INTO sys_role_menu (role_id, menu_id)
SELECT 1, 2107 FROM DUAL WHERE EXISTS (SELECT 1 FROM sys_role WHERE role_id = 1);
