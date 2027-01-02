-- 2027-01-02 每日大赛「上次看到 / 上次浏览位置」跨设备同步
-- 背景：这两个提示原先只存在浏览器 localStorage，换设备/换客户端看不到。
-- 存储：每个账号每类位置一行（kind = last_seen / anchor），post_id=0 表示已清除（墓碑），
--       用 at_ms 做最新覆盖：at 大的赢，清除也能压过另一台设备的旧位置。
-- 代码：WebUserItemController GET/POST /api/tool/web/position；前端 web/src/mrds/userPosition.js。
-- 幂等：CREATE TABLE IF NOT EXISTS。

use qtools;

CREATE TABLE IF NOT EXISTS tool_web_user_position (
  owner_key varchar(64) NOT NULL,
  kind varchar(16) NOT NULL,
  post_id bigint NOT NULL DEFAULT 0,
  title varchar(500) NOT NULL DEFAULT '',
  page_no int DEFAULT NULL,
  top_px int DEFAULT NULL,
  at_ms bigint NOT NULL DEFAULT 0,
  updated_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (owner_key, kind)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='每日大赛跨设备阅读位置（上次看到 / 上次浏览位置）';
