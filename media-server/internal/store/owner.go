package store

// 所有者键解析（与 Java MediaOwnerServiceImpl 同口径）：
//   - 登录态：owner_key = "u:<appUserId>"（数据跟账号走，跨设备）；
//   - 匿名态：owner_key = 设备键（X-Ms-Owner 请求头 > ms_owner cookie > 服务端新生成）；
//   - 设备键同时用于昵称 / 头像（profile），账号态也不例外。

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var ownerKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// OwnerSession 是一次请求的身份上下文。
type OwnerSession struct {
	DeviceKey string
	UserID    int64
	OwnerKey  string
	Nick      string
	Avatar    *string
	Fresh     bool
}

// Account 是否账号态。
func (o *OwnerSession) Account() bool { return o.UserID > 0 }

// ResolveOwner 解析设备键与账号键；headerKey 非法时返回 ErrBadRequest。
func (s *Store) ResolveOwner(ctx context.Context, headerKey, cookieKey string, userID int64) (*OwnerSession, error) {
	headerKey = strings.TrimSpace(headerKey)
	cookieKey = strings.TrimSpace(cookieKey)

	var deviceKey string
	fresh := false
	switch {
	case headerKey != "":
		// 账号态只能由 Authorization 决定，客户端自称 u:<id> 一律 400（防越权读写）
		if strings.HasPrefix(headerKey, "u:") {
			return nil, ErrBadRequest
		}
		if !validOwnerKey(headerKey) {
			return nil, ErrBadRequest
		}
		deviceKey = headerKey
	case cookieKey != "" && validOwnerKey(cookieKey):
		deviceKey = cookieKey
	default:
		deviceKey = newOwnerKey()
		fresh = true
	}

	if _, err := s.db.ExecContext(ctx, `INSERT IGNORE INTO media_owner (owner_key) VALUES (?)`, deviceKey); err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE media_owner SET last_seen = NOW() WHERE owner_key = ?`, deviceKey); err != nil {
		return nil, err
	}

	session := &OwnerSession{DeviceKey: deviceKey, UserID: userID, Fresh: fresh, Nick: "我"}
	if userID > 0 {
		session.OwnerKey = "u:" + strconv.FormatInt(userID, 10)
	} else {
		session.OwnerKey = deviceKey
	}
	var (
		nick   sql.NullString
		avatar sql.NullString
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT display_name, avatar FROM media_owner WHERE owner_key = ?`, deviceKey).Scan(&nick, &avatar)
	if err == nil {
		if strings.TrimSpace(nick.String) != "" {
			session.Nick = nick.String
		}
		if avatar.Valid && strings.HasPrefix(strings.ToLower(avatar.String), "data:image/") {
			a := avatar.String
			session.Avatar = &a
		}
	}
	return session, nil
}

func validOwnerKey(key string) bool {
	if key == "." || key == ".." {
		return false
	}
	return ownerKeyPattern.MatchString(key)
}

func newOwnerKey() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		// 极端情况下退化成时间派生的键也比空键安全（不会串到别人数据）
		return "dev" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return hex.EncodeToString(buf)
}
