package store

// 站端编辑策略（sys_config.media.userEditing）：off / local / full；非法值回退 full。
// 站长恒可写（不看档位），与 Java MediaEditPolicyServiceImpl 同口径。

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"time"
)

const editPolicyKey = "media.userEditing"

// blockedMessage 与 Java MediaEditPolicyServiceImpl.BLOCKED_MESSAGE 逐字一致（前端直接展示）。
const blockedMessage = "当前为演示/本地模式，站端不允许写入（管理员可在媒体库「编辑策略」中改为完全编辑）"

var editPolicyCache = struct {
	sync.Mutex
	level string
	at    time.Time
}{}

// EditLevel 返回当前档位（30 秒缓存）。
func (s *Store) EditLevel(ctx context.Context) string {
	editPolicyCache.Lock()
	defer editPolicyCache.Unlock()
	if editPolicyCache.level != "" && time.Since(editPolicyCache.at) < 30*time.Second {
		return editPolicyCache.level
	}
	var value sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT config_value FROM sys_config WHERE config_key = ? ORDER BY config_id ASC LIMIT 1`,
		editPolicyKey).Scan(&value)
	level := "full"
	if err == nil {
		switch strings.ToLower(strings.TrimSpace(value.String)) {
		case "off":
			level = "off"
		case "local":
			level = "local"
		case "full":
			level = "full"
		}
	}
	editPolicyCache.level = level
	editPolicyCache.at = time.Now()
	return level
}

// CanWrite 站长恒 true；其他人看档位是否 full。
func (s *Store) CanWrite(ctx context.Context, userID int64) bool {
	if s.RoleOf(ctx, userID) == "owner" {
		return true
	}
	return s.EditLevel(ctx) == "full"
}

// RequireWritable 站端写闸门；不可写返回 ErrForbidden。
func (s *Store) RequireWritable(ctx context.Context, userID int64) error {
	if s.CanWrite(ctx, userID) {
		return nil
	}
	return NewError(403, blockedMessage)
}

// InvalidateEditPolicy 清空档位缓存（管理端改档后调用）。
func InvalidateEditPolicy() {
	editPolicyCache.Lock()
	editPolicyCache.level = ""
	editPolicyCache.at = time.Time{}
	editPolicyCache.Unlock()
}
