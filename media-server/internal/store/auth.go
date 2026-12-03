package store

// 账号态：app token → app_user.id，以及 /api/app/auth/me 的用户对象。

import (
	"context"
	"database/sql"
	"strings"

	"qtools/media-server/internal/auth"
)

// Authenticate 校验 token 并返回账号 id；任何一项不满足返回 0（= 未登录）。
//
// 与 Java AppTokenVerifier 同口径：签名/iss/scope/exp（auth 包）+ 会话未撤销未过期
// （app_user_token）+ 账号未封禁且审核通过（app_user）。
func (s *Store) Authenticate(ctx context.Context, verifier *auth.Verifier, token string) int64 {
	userID, _ := s.AuthenticateSession(ctx, verifier, token)
	return userID
}

// AuthenticateSession 同 Authenticate，但把 jti 一起返回（登出要撤销当前会话）。
func (s *Store) AuthenticateSession(ctx context.Context, verifier *auth.Verifier, token string) (int64, string) {
	if token == "" || verifier == nil || !verifier.Enabled() {
		return 0, ""
	}
	claims, err := verifier.Verify(token)
	if err != nil {
		return 0, ""
	}
	var valid int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM app_user_token
		  WHERE token_id = ? AND revoked = 0 AND expires_at > NOW()`, claims.JTI).Scan(&valid); err != nil || valid <= 0 {
		return 0, ""
	}
	var (
		status sql.NullString
		banned sql.NullBool
	)
	err = s.db.QueryRowContext(ctx, `SELECT status, banned FROM app_user WHERE id = ?`, claims.UserID).
		Scan(&status, &banned)
	if err == sql.ErrNoRows || err != nil {
		return 0, ""
	}
	if banned.Valid && banned.Bool {
		return 0, ""
	}
	st := strings.TrimSpace(status.String)
	if st != "" && !strings.EqualFold(st, "approved") {
		return 0, ""
	}
	return claims.UserID, claims.JTI
}

// RoleOf 返回归一化角色：owner / user；未登录返回空串。
func (s *Store) RoleOf(ctx context.Context, userID int64) string {
	if userID <= 0 {
		return ""
	}
	var role sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT role FROM app_user WHERE id = ?`, userID).Scan(&role); err != nil {
		return "user"
	}
	clean := strings.ToLower(strings.TrimSpace(role.String))
	if clean == "owner" || clean == "user" {
		return clean
	}
	return "user"
}

// AppUserMe 是 GET /api/app/auth/me 的响应体。
type AppUserMe struct {
	ID          int64            `json:"id"`
	Username    string           `json:"username"`
	Nickname    *string          `json:"nickname"`
	Avatar      *string          `json:"avatar"`
	Role        string           `json:"role"`
	Identities  []map[string]any `json:"identities"`
	CreatedAt   *string          `json:"createdAt"`
	LastLoginAt *string          `json:"lastLoginAt"`
}

// AppUser 读取当前登录用户；不存在返回 ErrNotFound。
func (s *Store) AppUser(ctx context.Context, userID int64) (*AppUserMe, error) {
	var (
		username string
		nickname sql.NullString
		avatar   sql.NullString
		created  sql.NullTime
		last     sql.NullTime
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT username, nickname, avatar, created_at, last_login_at FROM app_user WHERE id = ?`, userID).
		Scan(&username, &nickname, &avatar, &created, &last)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := &AppUserMe{
		ID:         userID,
		Username:   username,
		Nickname:   strPtr(nickname),
		Avatar:     strPtr(avatar),
		Role:       s.RoleOf(ctx, userID),
		Identities: []map[string]any{},
	}
	if created.Valid {
		v := created.Time.Format("2006-01-02 15:04:05")
		out.CreatedAt = &v
	}
	if last.Valid {
		v := last.Time.Format("2006-01-02 15:04:05")
		out.LastLoginAt = &v
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT type, identifier, verified FROM app_user_identity WHERE user_id = ? ORDER BY id ASC`, userID)
	if err != nil {
		return out, nil
	}
	defer rows.Close()
	for rows.Next() {
		var (
			typ, identifier string
			verified        sql.NullBool
		)
		if err := rows.Scan(&typ, &identifier, &verified); err != nil {
			return out, nil
		}
		out.Identities = append(out.Identities, map[string]any{
			"type":       typ,
			"identifier": identifier,
			"verified":   verified.Valid && verified.Bool,
		})
	}
	return out, nil
}

