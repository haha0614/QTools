// Package auth 校验用户端 app token（与 Java AppJwtService 同一套 claim 约定）。
//
// claim：sub=<appUserId>、jti、iss=qtools-app、scope=app、exp。
// 本包只做「签名 + 标准声明」，会话是否已撤销 / 账号是否可用由 store.Authenticate 查库。
package auth

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// ErrDisabled 表示没有配置密钥（本部署不支持登录态，一切按游客处理）。
var ErrDisabled = errors.New("auth disabled")

// Claims 是校验通过后的最小上下文。
type Claims struct {
	UserID int64
	JTI    string
}

// Verifier 用 HS256 密钥校验 token。
type Verifier struct {
	secret []byte
	issuer string
}

// New 构造校验器；secret 为空时 Enabled()=false。
func New(secret, issuer string) *Verifier {
	if strings.TrimSpace(issuer) == "" {
		issuer = "qtools-app"
	}
	return &Verifier{secret: []byte(secret), issuer: strings.TrimSpace(issuer)}
}

// Enabled 与 Java 一致：密钥至少 32 字节才启用。
func (v *Verifier) Enabled() bool {
	return v != nil && len(v.secret) >= 32
}

// Verify 校验签名、过期、iss、scope、jti、sub；任何一项不满足都返回错误。
func (v *Verifier) Verify(token string) (*Claims, error) {
	if !v.Enabled() {
		return nil, ErrDisabled
	}
	parsed, err := jwt.Parse(token, func(t *jwt.Token) (any, error) {
		return v.secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !parsed.Valid {
		return nil, errors.New("invalid token")
	}
	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("invalid claims")
	}
	if iss, _ := claims["iss"].(string); iss != v.issuer {
		return nil, errors.New("invalid issuer")
	}
	if scope, _ := claims["scope"].(string); scope != "app" {
		return nil, errors.New("invalid scope")
	}
	jti, _ := claims["jti"].(string)
	if strings.TrimSpace(jti) == "" {
		return nil, errors.New("missing jti")
	}
	sub, _ := claims["sub"].(string)
	userID, err := strconv.ParseInt(strings.TrimSpace(sub), 10, 64)
	if err != nil || userID <= 0 {
		return nil, errors.New("invalid subject")
	}
	return &Claims{UserID: userID, JTI: jti}, nil
}

// BearerToken 从 Authorization 头取 token（大小写不敏感，与 Java BearerTokens 同口径）。
func BearerToken(header string) string {
	header = strings.TrimSpace(header)
	if len(header) < 7 || !strings.EqualFold(header[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(header[7:])
}

// Issue 签发 app token（HS256，claim 与 Java AppJwtService 一致）。
func (v *Verifier) Issue(userID int64, expireDays int) (token, jti string, expiresAt time.Time, expiresIn int64, err error) {
	if !v.Enabled() {
		return "", "", time.Time{}, 0, ErrDisabled
	}
	if expireDays <= 0 {
		expireDays = 7
	}
	now := time.Now()
	exp := now.Add(time.Duration(expireDays) * 24 * time.Hour)
	jti = newUUID()
	claims := jwt.MapClaims{
		"sub":   strconv.FormatInt(userID, 10),
		"jti":   jti,
		"iss":   v.issuer,
		"scope": "app",
		"iat":   now.Unix(),
		"exp":   exp.Unix(),
	}
	token, err = jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(v.secret)
	return token, jti, exp, int64(expireDays) * 86400, err
}

// newUUID 生成 v4 UUID（app_user_token.token_id 是 char(36)）。
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
