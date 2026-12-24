package server

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/woodpecker/db"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

const (
	jwtKeyFilename = "jwt.key"
	authPassKey    = "auth.password_hash" // legacy single-admin setting (migrated into users)
	jwtTTL         = 7 * 24 * time.Hour
	keyChars       = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

	// 下限与 setup 页的前端校验一致——校验只放在前端等于没放，直接打 API 就能
	// 绕过。上限是 bcrypt 的硬限制：超过 72 字节 GenerateFromPassword 会返回
	// ErrPasswordTooLong，提前挡掉好过让用户收到一句含义不明的「密码加密失败」。
	minPasswordRunes = 8
	maxPasswordBytes = 72
)

// errDataSourceUnavailable 是密码相关读操作失败时统一的回复。这些 handler 绝不能
// 把"读不到"当成"没有设置"：authInit 曾因此在数据库报错时放行，让未认证请求覆盖
// 掉已有的管理员密码。
const errDataSourceUnavailable = "数据源暂时不可用，请稍后重试"

// validatePassword 返回空串表示通过，否则返回可直接展示给用户的中文原因。
func validatePassword(pw string) string {
	if utf8.RuneCountInString(pw) < minPasswordRunes {
		return fmt.Sprintf("密码长度至少 %d 位", minPasswordRunes)
	}
	if len(pw) > maxPasswordBytes {
		return fmt.Sprintf("密码长度不能超过 %d 字节", maxPasswordBytes)
	}
	return ""
}

// loadOrCreateJWTKey reads the 32-byte signing key from keyDir/jwt.key. keyDir is
// the project base dir (next to the executable), NOT the browsable workspace root
// (dataDir) — the signing key must never be listable/downloadable via the file
// manager. Legacy installs kept it at dataDir/jwt.key; if present there and not yet
// at the new location, it is migrated (key preserved, so sessions stay valid) and
// the old file removed so it disappears from the workspace. On first run a random
// key is generated and persisted.
func loadOrCreateJWTKey(keyDir, dataDir string) ([]byte, error) {
	path := filepath.Join(keyDir, jwtKeyFilename)
	// one-time migration out of the old in-workspace location.
	if legacy := filepath.Join(dataDir, jwtKeyFilename); legacy != path {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if data, rerr := os.ReadFile(legacy); rerr == nil {
				if werr := os.WriteFile(path, data, 0o600); werr == nil {
					_ = os.Remove(legacy)
					log.Printf("[auth] JWT key 已从 %s 迁移到 %s（移出可浏览工作区）", legacy, path)
				}
			}
		}
	}
	if data, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(data))) >= 32 {
		return []byte(strings.TrimSpace(string(data))), nil
	}
	buf := make([]byte, 32)
	for i := range buf {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(keyChars))))
		if err != nil {
			return nil, fmt.Errorf("generate jwt key: %w", err)
		}
		buf[i] = keyChars[n.Int64()]
	}
	if err := os.WriteFile(path, buf, 0600); err != nil {
		return nil, fmt.Errorf("write jwt key: %w", err)
	}
	log.Printf("[auth] 新 JWT key 已写入 %s", path)
	return buf, nil
}

// authClaims carries the authenticated user identity in the JWT. The subject is
// the username; uid/role/name are convenience claims for the UI (authorization
// is always re-checked against the users table on each request).
type authClaims struct {
	UID  int64  `json:"uid,omitempty"`
	Role string `json:"role,omitempty"`
	Name string `json:"name,omitempty"`
	TV   int    `json:"tv,omitempty"`
	jwt.RegisteredClaims
}

// signToken issues a 7-day HS256 token for user u.
func signToken(key []byte, u *db.User) (string, error) {
	tv := u.TokenVersion
	if tv <= 0 {
		tv = 1
	}
	claims := authClaims{
		UID:  u.ID,
		Role: u.Role,
		Name: u.DisplayName,
		TV:   tv,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   u.Username,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(jwtTTL)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
}

// signJWT issues a token for the built-in Woodpecker super admin. Kept for tests and
// internal callers that only need an authenticated admin token.
func signJWT(key []byte) (string, error) {
	return signToken(key, &db.User{
		Username:     db.SuperAdminUsername,
		DisplayName:  "超级管理员",
		Role:         db.RoleSuperAdmin,
		Enabled:      true,
		TokenVersion: 1,
	})
}

// parseAuthClaims validates the signature/expiry and returns the claims.
func parseAuthClaims(tokenStr string, key []byte) (*authClaims, error) {
	if strings.TrimSpace(tokenStr) == "" {
		return nil, errors.New("empty token")
	}
	claims := &authClaims{}
	t, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return key, nil
	})
	if err != nil || !t.Valid || strings.TrimSpace(claims.Subject) == "" {
		return nil, errors.New("invalid token")
	}
	return claims, nil
}

// verifyJWT returns true when tokenStr is a valid, non-expired HS256 token.
func verifyJWT(tokenStr string, key []byte) bool {
	_, err := parseAuthClaims(tokenStr, key)
	return err == nil
}

// extractToken reads the JWT from Authorization: Bearer header,
// woodpecker_token cookie (legacy artex_token accepted), or ?token= query param (for SSE connections).
func extractToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	if c, err := r.Cookie("woodpecker_token"); err == nil && c.Value != "" {
		return c.Value
	}
	if c, err := r.Cookie("artex_token"); err == nil && c.Value != "" { // legacy cookie
		return c.Value
	}
	return r.URL.Query().Get("token")
}

type authUserContextKey struct{}

func withAuthUser(ctx context.Context, u *db.User) context.Context {
	return context.WithValue(ctx, authUserContextKey{}, u)
}

// currentUser returns the authenticated user attached by requireAuth.
func currentUser(ctx context.Context) *db.User {
	u, _ := ctx.Value(authUserContextKey{}).(*db.User)
	return u
}

// authUserForToken validates tok, loads the corresponding user row, and enforces
// enabled/role state. For legacy/test tokens signed for Woodpecker with no row yet, a
// synthetic super-admin identity is returned (the signing key already proves trust).
func (s *Server) authUserForToken(ctx context.Context, tok string) (*db.User, int, string) {
	claims, err := parseAuthClaims(tok, s.jwtKey)
	if err != nil {
		return nil, http.StatusUnauthorized, "token 无效或已过期"
	}
	if s.m == nil || s.m.pg == nil {
		return nil, http.StatusServiceUnavailable, errDataSourceUnavailable
	}
	u, err := s.m.pg.GetUserByUsername(ctx, claims.Subject)
	if err != nil {
		return nil, http.StatusServiceUnavailable, errDataSourceUnavailable
	}
	if u == nil {
		if strings.EqualFold(claims.Subject, db.SuperAdminUsername) && claims.TV == 1 {
			return &db.User{Username: db.SuperAdminUsername, DisplayName: "超级管理员", Role: db.RoleSuperAdmin, Enabled: true, TokenVersion: 1}, 0, ""
		}
		return nil, http.StatusUnauthorized, "用户不存在或已失效"
	}
	if !u.Enabled {
		return nil, http.StatusForbidden, "账号已被禁用"
	}
	if claims.TV != u.TokenVersion {
		return nil, http.StatusUnauthorized, "token 已失效，请重新登录"
	}
	return u, 0, ""
}

// authUserForRequest extracts + validates the request token and returns the user.
func (s *Server) authUserForRequest(r *http.Request) (*db.User, int, string) {
	tok := extractToken(r)
	if tok == "" {
		return nil, http.StatusUnauthorized, "未授权"
	}
	return s.authUserForToken(r.Context(), tok)
}

// requireAuth wraps h with JWT validation + user lookup.
// /api/auth/* and /api/health are exempt.
func (s *Server) requireAuth(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.HasPrefix(p, "/api/auth/") || p == "/api/health" {
			h.ServeHTTP(w, r)
			return
		}
		tok := extractToken(r)
		if tok == "" {
			writeErr(w, 401, "未授权")
			return
		}
		u, code, msg := s.authUserForToken(r.Context(), tok)
		if u == nil {
			writeErr(w, code, msg)
			return
		}
		h.ServeHTTP(w, r.WithContext(withAuthUser(r.Context(), u)))
	})
}

// requireSuperAdmin allows only super_admin users to reach next.
func (s *Server) requireSuperAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r.Context())
		if u == nil {
			writeErr(w, 401, "未授权")
			return
		}
		if u.Role != db.RoleSuperAdmin {
			writeErr(w, 403, "需要超级管理员权限")
			return
		}
		next(w, r)
	}
}

// GET /api/auth/status — reports whether the admin account has been initialised.
// 读失败必须回 503 而不是 initialized:false：前端在 initialized:false 时会把用户
// 送到 /setup 去设置密码（login/page.tsx），把数据库故障包装成 200 等于把用户往
// 覆盖已有密码的路上推。
func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	n, err := pg.CountUsers(r.Context())
	if err != nil {
		writeErr(w, 503, errDataSourceUnavailable)
		return
	}
	writeJSON(w, 200, map[string]any{"initialized": n > 0})
}

// POST /api/auth/init — creates the built-in Woodpecker super admin on first run;
// rejected if any user already exists.
func (s *Server) authInit(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	n, err := pg.CountUsers(r.Context())
	if err != nil {
		writeErr(w, 503, errDataSourceUnavailable)
		return
	}
	if n > 0 {
		writeErr(w, 403, "密码已设置")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil || req.Password == "" {
		writeErr(w, 400, "密码不能为空")
		return
	}
	if msg := validatePassword(req.Password); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "密码加密失败")
		return
	}
	u, inserted, err := pg.CreateFirstAdmin(r.Context(), db.SuperAdminUsername, "超级管理员", string(hash))
	if err != nil {
		writeErr(w, 500, "保存失败: "+err.Error())
		return
	}
	if !inserted {
		writeErr(w, 403, "密码已设置")
		return
	}
	// Keep the legacy setting in sync for older tooling; users table is authoritative.
	_ = pg.SetSetting(authPassKey, string(hash))
	tok, err := signToken(s.jwtKey, u)
	if err != nil {
		writeErr(w, 500, "token 生成失败")
		return
	}
	s.recordAudit(r, u.Username, "auth", "init", "success", "初始化超级管理员", map[string]any{"user_id": u.ID})
	writeJSON(w, 200, map[string]any{"token": tok, "user": userToDTO(u)})
}

// POST /api/auth/change-password — changes the current user's password. Requires a
// valid token (this route is under /api/auth/* which requireAuth exempts, so the token
// is validated here) AND the current password.
func (s *Server) authChangePassword(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	u, code, msg := s.authUserForRequest(r)
	if u == nil {
		writeErr(w, code, msg)
		return
	}
	if u.ID == 0 {
		writeErr(w, 403, "密码未初始化，请先设置密码")
		return
	}
	chpwKeys := []string{"chpw:" + strconv.FormatInt(u.ID, 10)}
	if ok, retry := s.authLimit.allow(chpwKeys...); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
		writeErr(w, http.StatusTooManyRequests, "尝试次数过多，请稍后再试")
		return
	}
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if req.NewPassword == "" {
		writeErr(w, 400, "新密码不能为空")
		return
	}
	if msg := validatePassword(req.NewPassword); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	hash, err := pg.GetUserPasswordHash(r.Context(), u.ID)
	if err != nil {
		if errors.Is(err, db.ErrUserNotFound) {
			writeErr(w, 403, "密码未初始化，请先设置密码")
			return
		}
		writeErr(w, 503, errDataSourceUnavailable)
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.OldPassword)); err != nil {
		s.authLimit.fail(chpwKeys...)
		writeErr(w, 401, "当前密码错误")
		return
	}
	s.authLimit.success(chpwKeys...)
	newHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "密码加密失败")
		return
	}
	newHashStr := string(newHash)
	updated, err := pg.UpdateUser(r.Context(), u.ID, db.UpdateUserInput{PasswordHash: &newHashStr})
	if err != nil {
		writeErr(w, 500, "保存失败: "+err.Error())
		return
	}
	if strings.EqualFold(u.Username, db.SuperAdminUsername) {
		_ = pg.SetSetting(authPassKey, newHashStr)
	}
	// Bumping token_version invalidates every previously issued token; return a
	// fresh token so the caller's current session stays logged in.
	tok, err := signToken(s.jwtKey, updated)
	if err != nil {
		writeErr(w, 500, "token 生成失败")
		return
	}
	s.recordAudit(r, u.Username, "auth", "change_password", "success", "修改密码", map[string]any{"user_id": u.ID})
	writeJSON(w, 200, map[string]any{"ok": true, "token": tok})
}

// POST /api/auth/login — validates username/password and returns a JWT.
func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" || req.Password == "" {
		writeErr(w, 401, "用户名或密码错误")
		return
	}
	keys := s.authLimitKeys(r, username)
	if ok, retry := s.authLimit.allow(keys...); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
		writeErr(w, http.StatusTooManyRequests, "尝试次数过多，请稍后再试")
		return
	}
	u, err := pg.GetUserByUsername(r.Context(), username)
	if err != nil {
		writeErr(w, 503, errDataSourceUnavailable)
		return
	}
	if u == nil {
		s.authLimit.fail(keys...)
		s.recordAudit(r, username, "auth", "login", "fail", "登录失败：用户名或密码错误", nil)
		writeErr(w, 401, "用户名或密码错误")
		return
	}
	if !u.Enabled {
		s.recordAudit(r, username, "auth", "login", "fail", "登录失败：账号已被禁用", nil)
		writeErr(w, 403, "账号已被禁用")
		return
	}
	hash, err := pg.GetUserPasswordHash(r.Context(), u.ID)
	if err != nil {
		writeErr(w, 503, errDataSourceUnavailable)
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)); err != nil {
		s.authLimit.fail(keys...)
		s.recordAudit(r, username, "auth", "login", "fail", "登录失败：用户名或密码错误", nil)
		writeErr(w, 401, "用户名或密码错误")
		return
	}
	s.authLimit.success(keys...)
	s.recordAudit(r, u.Username, "auth", "login", "success", "登录成功", map[string]any{"user_id": u.ID})
	_ = pg.TouchUserLogin(r.Context(), u.ID)
	if fresh, err := pg.GetUserByID(r.Context(), u.ID); err == nil && fresh != nil {
		u = fresh
	}
	tok, err := signToken(s.jwtKey, u)
	if err != nil {
		writeErr(w, 500, "token 生成失败")
		return
	}
	writeJSON(w, 200, map[string]any{"token": tok, "user": userToDTO(u)})
}

// GET /api/auth/me — returns the current authenticated user.
func (s *Server) authMe(w http.ResponseWriter, r *http.Request) {
	u, code, msg := s.authUserForRequest(r)
	if u == nil {
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, 200, map[string]any{"user": userToDTO(u)})
}
