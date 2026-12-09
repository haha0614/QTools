-- 2026-12-09 下线「媒体管理」菜单（QTools-M 媒体页已整体删除）
--
-- 背景：Java 侧 qtools-media 模块被删，管理端 src/views/media（53 个文件）、src/api/media.js
--       一并移除，首页的「媒体站数据」看板也随 /api/media/admin/stats/* 一起下线。
-- 来源：这些菜单行历史上由 doc/media_menu_merge.sql、doc/media_studio_menu.sql、
--       doc/media_root_menu.sql 写入，本次不再新增菜单，只把已有行清掉。
--
-- 幂等：仅按 menu_id 定点 DELETE，不依赖存在性；重复执行第二次影响 0 行。
-- 状态：未执行。由 dispatcher 在库备份后自行执行。
--
use qtools;

-- 1) 先清角色授权引用（sys_role_menu.menu_id 指向 sys_menu.menu_id）
DELETE FROM sys_role_menu
 WHERE menu_id IN (2015, 2001, 2002, 2003, 2004, 2005, 2006, 2013, 2014, 2016, 2105);

-- 2) 再删菜单行：2015 目录 + 2001 媒体库 + 2002~2006 按钮 + 2013/2014/2016/2105 四个子页
DELETE FROM sys_menu
 WHERE menu_id IN (2015, 2001, 2002, 2003, 2004, 2005, 2006, 2013, 2014, 2016, 2105);

-- 3) 自检（可选，执行后可跑）：应返回 0
-- SELECT COUNT(*) AS leftover FROM sys_menu
--  WHERE menu_id IN (2015, 2001, 2002, 2003, 2004, 2005, 2006, 2013, 2014, 2016, 2105);
