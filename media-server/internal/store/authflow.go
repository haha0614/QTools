package store

// 账号写流程：注册 / 登录 / 登出 / 认领设备。
// 规则与 Java AppAuthServiceImpl / AppClaimServiceImpl 对齐：
//   - 用户名 3-32 位字母数字下划线；密码 8-64 位且同时含字母与数字；
//   - 注册一律 pending（不发 token）；登录密码正确后才看审核状态；
//   - 登出撤销当前 jti；认领只改 media_owner.user_id。

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"

	"qtools/media-server/internal/auth"
)

var (
	usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{3,32}$`)
	letterPattern   = regexp.MustCompile(`[A-Za-z]`)
	digitPattern    = regexp.MustCompile(`[0-9]`)
)

const (
	passwordMin     = 8
	passwordMax     = 64
	nicknameMax     = 64
	identifierMax   = 128
	userAgentMax    = 255
	registerPending = "注册成功，等待站长审核"
)

type appUserRow struct {
	id           int64
	username     string
	nickname     sql.NullString
	avatar       sql.NullString
	passwordHash sql.NullString
	status       sql.NullString
	role         sql.NullString
	banned       sql.NullBool
	bannedReason sql.NullString
	reviewNote   sql.NullString
}

func trimToNil(v string) *string {
	text := strings.TrimSpace(v)
	if text == "" {
		return nil
	}
	return &text
}

func checkPassword(password string) error {
	length := len([]rune(password))
	if length < passwordMin {
		return NewError(400, "密码至少 8 位")
	}
	if length > passwordMax {
		return NewError(400, "密码最长 64 位")
	}
	if !letterPattern.MatchString(password) || !digitPattern.MatchString(password) {
		return NewError(400, "密码需同时包含字母和数字")
	}
	return nil
}

func normalizeRole(role sql.NullString) string {
	clean := strings.ToLower(strings.TrimSpace(role.String))
	if clean == "owner" {
		return "owner"
	}
	return "user"
}

func userView(u appUserRow) map[string]any {
	return map[string]any{
		"id":       u.id,
		"username": u.username,
		"nickname": strPtr(u.nickname),
		"avatar":   strPtr(u.avatar),
		"role":     normalizeRole(u.role),
	}
}

func blockReason(u appUserRow) string {
	if u.banned.Valid && u.banned.Bool {
		reason := strings.TrimSpace(u.bannedReason.String)
		if reason == "" {
			return "账号已被封禁"
		}
		return "账号已被封禁：" + reason
	}
	status := strings.TrimSpace(u.status.String)
	if status == "" || strings.EqualFold(status, "approved") {
		return ""
	}
	if strings.EqualFold(status, "pending") {
		return "账号待审核，请联系站长"
	}
	if strings.EqualFold(status, "rejected") {
		note := strings.TrimSpace(u.reviewNote.String)
		if note == "" {
			return "注册未通过审核"
		}
		return "注册未通过审核：" + note
	}
	return "账号状态异常，请联系站长"
}

// Register 注册（status=pending，不发 token）。
func (s *Store) Register(ctx context.Context, username, password, nickname, ip string) (map[string]any, error) {
	username = strings.TrimSpace(username)
	if !usernamePattern.MatchString(username) {
		return nil, NewError(400, "用户名需为 3-32 位字母、数字或下划线")
	}
	if err := checkPassword(password); err != nil {
		return nil, err
	}
	nick := strings.TrimSpace(nickname)
	if nick == "" {
		nick = username
	} else if len([]rune(nick)) > nicknameMax {
		return nil, NewError(400, "昵称最长 64 个字符")
	}

	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_user WHERE username = ?`, username).Scan(&exists); err != nil {
		return nil, err
	}
	if exists > 0 {
		return nil, NewError(409, "用户名已存在")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), 10)
	if err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO app_user (username, nickname, avatar, password_hash, status, invite_code, register_ip)
		 VALUES (?, ?, NULL, ?, 'pending', NULL, ?)`, username, nick, string(hash), trimToNil(ip))
	if err != nil {
		var myErr *mysql.MySQLError
		if errors.As(err, &myErr) && myErr.Number == 1062 {
			return nil, NewError(409, "用户名已存在")
		}
		return nil, err
	}
	userID, _ := res.LastInsertId()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO app_user_identity (user_id, type, identifier, verified) VALUES (?, 'username', ?, 1)`,
		userID, username); err != nil {
		return nil, err
	}
	view := map[string]any{
		"id":       userID,
		"username": username,
		"nickname": nick,
		"avatar":   nil,
		"role":     "user",
	}
	return map[string]any{"user": view, "pending": true, "message": registerPending}, nil
}

// Login 登录：返回 {token,expiresIn,user}。
func (s *Store) Login(ctx context.Context, verifier *auth.Verifier, identifier, password, ip, userAgent string,
	expireDays int) (map[string]any, error) {
	if strings.TrimSpace(identifier) == "" || password == "" {
		return nil, NewError(400, "用户名和密码不能为空")
	}
	if len([]rune(identifier)) > identifierMax || len([]rune(password)) > passwordMax {
		return nil, NewError(400, "用户名或密码不合法")
	}
	identifier = strings.TrimSpace(identifier)

	var u appUserRow
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, nickname, avatar, password_hash, status, role, banned, banned_reason, review_note
		 FROM app_user WHERE username = ?`, identifier).
		Scan(&u.id, &u.username, &u.nickname, &u.avatar, &u.passwordHash, &u.status, &u.role,
			&u.banned, &u.bannedReason, &u.reviewNote)
	if err == sql.ErrNoRows {
		return nil, NewError(401, "用户名或密码错误")
	}
	if err != nil {
		return nil, err
	}
	if !u.passwordHash.Valid || bcrypt.CompareHashAndPassword([]byte(u.passwordHash.String), []byte(password)) != nil {
		return nil, NewError(401, "用户名或密码错误")
	}
	if reason := blockReason(u); reason != "" {
		return nil, NewError(403, reason)
	}

	token, jti, expiresAt, expiresIn, err := verifier.Issue(u.id, expireDays)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO app_user_token (user_id, token_id, user_agent, ip, expires_at)
		 VALUES (?, ?, ?, ?, ?)`, u.id, jti, trimToNil(cutRunes(userAgent, userAgentMax)), trimToNil(ip), expiresAt); err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE app_user SET last_login_at = NOW() WHERE id = ?`, u.id); err != nil {
		return nil, err
	}
	return map[string]any{"token": token, "expiresIn": expiresIn, "user": userView(u)}, nil
}

// Logout 撤销当前会话。
func (s *Store) Logout(ctx context.Context, jti string) (map[string]any, error) {
	if strings.TrimSpace(jti) == "" {
		return map[string]any{"ok": true}, nil
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE app_user_token SET revoked = 1 WHERE token_id = ? AND revoked = 0`, jti); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

// ClaimOwner 认领匿名设备（只改 media_owner.user_id）。
func (s *Store) ClaimOwner(ctx context.Context, userID int64, ownerKey string) (map[string]any, error) {
	ownerKey = strings.TrimSpace(ownerKey)
	if !validOwnerKey(ownerKey) {
		return nil, NewError(400, "设备标识不合法")
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE media_owner SET user_id = ? WHERE owner_key = ? AND (user_id IS NULL OR user_id = ?)`,
		userID, ownerKey, userID)
	if err != nil {
		return nil, err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_owner WHERE owner_key = ?`, ownerKey).Scan(&count); err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, NewError(404, "设备标识不存在")
		}
		var current sql.NullInt64
		if err := s.db.QueryRowContext(ctx, `SELECT user_id FROM media_owner WHERE owner_key = ?`, ownerKey).Scan(&current); err != nil {
			return nil, err
		}
		if current.Valid && current.Int64 != userID {
			return nil, NewError(409, "该设备已绑定到其他账号")
		}
	}
	return map[string]any{"claimed": true, "ownerKey": ownerKey, "userId": userID}, nil
}

func cutRunes(v string, max int) string {
	runes := []rune(v)
	if len(runes) <= max {
		return v
	}
	return string(runes[:max])
}

