package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// User roles. Woodpecker is the built-in super administrator and cannot be removed.
const (
	RoleSuperAdmin     = "super_admin"
	RoleUser           = "user"
	SuperAdminUsername = "Woodpecker"
)

// ErrUserNotFound / ErrUsernameTaken / ErrProtectedUser are returned by the user
// store so handlers can map them to HTTP status codes.
var (
	ErrUserNotFound  = errors.New("用户不存在")
	ErrUsernameTaken = errors.New("用户名已存在")
	ErrProtectedUser = errors.New("内置超级管理员 Woodpecker 不允许此操作")
)

// ValidRole reports whether role is a known user role.
func ValidRole(role string) bool {
	return role == RoleSuperAdmin || role == RoleUser
}

// User is the public view of a row in users (never carries the password hash).
type User struct {
	ID           int64      `json:"id"`
	Username     string     `json:"username"`
	DisplayName  string     `json:"display_name"`
	Role         string     `json:"role"`
	Enabled      bool       `json:"enabled"`
	TokenVersion int        `json:"-"`
	LLMProfileID *int64     `json:"llm_profile_id,omitempty"`
	RBACRoleID   *int64     `json:"rbac_role_id,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	LastLoginAt  *time.Time `json:"last_login_at,omitempty"`
}

const userSelectCols = `id, username, COALESCE(display_name,''), role, enabled, token_version, llm_profile_id, rbac_role_id, created_at, updated_at, last_login_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(sc rowScanner) (*User, error) {
	var u User
	var last sql.NullTime
	var rbacRoleID sql.NullInt64
	if err := sc.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.Enabled, &u.TokenVersion, &u.LLMProfileID, &rbacRoleID, &u.CreatedAt, &u.UpdatedAt, &last); err != nil {
		return nil, err
	}
	if rbacRoleID.Valid {
		v := rbacRoleID.Int64
		u.RBACRoleID = &v
	}
	if last.Valid {
		t := last.Time
		u.LastLoginAt = &t
	}
	return &u, nil
}

// CountUsers returns the number of user rows (used to decide whether init is allowed).
func (d *DB) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := d.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

// ListUsers returns every user, with Woodpecker first.
func (d *DB) ListUsers(ctx context.Context) ([]*User, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+userSelectCols+` FROM users
ORDER BY CASE WHEN lower(username) IN ('woodpecker','artex') THEN 0 ELSE 1 END, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// GetUserByID returns the user or nil when absent.
func (d *DB) GetUserByID(ctx context.Context, id int64) (*User, error) {
	u, err := scanUser(d.QueryRowContext(ctx, `SELECT `+userSelectCols+` FROM users WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

// GetUserByUsername looks up a user case-insensitively. Returns nil when absent.
func (d *DB) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	u, err := scanUser(d.QueryRowContext(ctx, `SELECT `+userSelectCols+` FROM users WHERE lower(username)=lower($1)`, strings.TrimSpace(username)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

// GetUserPasswordHash returns the stored bcrypt hash for id.
func (d *DB) GetUserPasswordHash(ctx context.Context, id int64) (string, error) {
	var hash string
	err := d.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id=$1`, id).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUserNotFound
	}
	return hash, err
}

// CreateFirstAdmin inserts the built-in Woodpecker super admin only when no users
// exist. inserted=false means initialization already happened (race-safe via a
// table lock).
func (d *DB) CreateFirstAdmin(ctx context.Context, username, displayName, passwordHash string) (*User, bool, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `LOCK TABLE users IN EXCLUSIVE MODE`); err != nil {
		return nil, false, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		return nil, false, err
	}
	if n > 0 {
		return nil, false, nil
	}
	u, err := scanUser(tx.QueryRowContext(ctx, `INSERT INTO users(username, display_name, password_hash, role, enabled)
VALUES($1,$2,$3,$4,true) RETURNING `+userSelectCols, username, displayName, passwordHash, RoleSuperAdmin))
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return u, true, nil
}

// CreateUserInput is the server-validated payload for creating a user.
type CreateUserInput struct {
	Username     string
	DisplayName  string
	PasswordHash string
	Role         string
	Enabled      bool
	LLMProfileID *int64
	RBACRoleID   *int64
}

// CreateUser inserts a new user. Returns ErrUsernameTaken on duplicate username.
func (d *DB) CreateUser(ctx context.Context, in CreateUserInput) (*User, error) {
	if in.Role == "" {
		in.Role = RoleUser
	}
	u, err := scanUser(d.QueryRowContext(ctx, `INSERT INTO users(username, display_name, password_hash, role, enabled, llm_profile_id, rbac_role_id)
VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING `+userSelectCols, in.Username, in.DisplayName, in.PasswordHash, in.Role, in.Enabled, in.LLMProfileID, in.RBACRoleID))
	if err != nil {
		if isDuplicateKeyError(err) {
			return nil, ErrUsernameTaken
		}
		return nil, err
	}
	return u, nil
}

// UpdateUserInput holds optional field changes. nil = leave untouched.
type UpdateUserInput struct {
	DisplayName     *string
	Role            *string
	Enabled         *bool
	PasswordHash    *string
	LLMProfileID    *int64
	ClearLLMProfile bool
	RBACRoleID      *int64
	ClearRBACRole   bool
}

// UpdateUser applies a partial update. The built-in ARTEX super admin may not be
// disabled or demoted.
func (d *DB) UpdateUser(ctx context.Context, id int64, in UpdateUserInput) (*User, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var username string
	if err := tx.QueryRowContext(ctx, `SELECT username FROM users WHERE id=$1 FOR UPDATE`, id).Scan(&username); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	isBuiltin := strings.EqualFold(username, SuperAdminUsername)
	if isBuiltin {
		if in.Enabled != nil && !*in.Enabled {
			return nil, ErrProtectedUser
		}
		if in.Role != nil && *in.Role != RoleSuperAdmin {
			return nil, ErrProtectedUser
		}
	}
	var displayName, role, passwordHash, llmProfileID, rbacRoleID any
	var enabled any
	if in.DisplayName != nil {
		displayName = *in.DisplayName
	}
	if in.Role != nil {
		role = *in.Role
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if in.PasswordHash != nil {
		passwordHash = *in.PasswordHash
	}
	if in.ClearLLMProfile {
		llmProfileID = nil
	} else if in.LLMProfileID != nil {
		llmProfileID = *in.LLMProfileID
	}
	if in.ClearRBACRole {
		rbacRoleID = nil
	} else if in.RBACRoleID != nil {
		rbacRoleID = *in.RBACRoleID
	}
	u, err := scanUser(tx.QueryRowContext(ctx, `UPDATE users SET
 display_name=COALESCE($2, display_name),
 role=COALESCE($3, role),
 enabled=COALESCE($4, enabled),
 password_hash=COALESCE($5, password_hash),
 token_version=CASE WHEN $5 IS NULL THEN token_version ELSE token_version + 1 END,
 llm_profile_id=CASE WHEN $6::boolean THEN NULL ELSE COALESCE($7, llm_profile_id) END,
 rbac_role_id=CASE WHEN $8::boolean THEN NULL ELSE COALESCE($9, rbac_role_id) END,
 updated_at=now()
WHERE id=$1 RETURNING `+userSelectCols, id, displayName, role, enabled, passwordHash, in.ClearLLMProfile, llmProfileID, in.ClearRBACRole, rbacRoleID))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return u, nil
}

// DeleteUser removes one user. Woodpecker cannot be deleted.
func (d *DB) DeleteUser(ctx context.Context, id int64) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var username string
	if err := tx.QueryRowContext(ctx, `SELECT username FROM users WHERE id=$1 FOR UPDATE`, id).Scan(&username); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUserNotFound
		}
		return err
	}
	if strings.EqualFold(username, SuperAdminUsername) {
		return ErrProtectedUser
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// TouchUserLogin stamps last_login_at after a successful login.
func (d *DB) TouchUserLogin(ctx context.Context, id int64) error {
	_, err := d.ExecContext(ctx, `UPDATE users SET last_login_at=now() WHERE id=$1`, id)
	return err
}

func isDuplicateKeyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate key") || strings.Contains(msg, "unique constraint")
}

// migrateLegacyAdmin copies the pre-users auth.password_hash setting into an
// Woodpecker super-admin row on first upgrade, so the existing password keeps working.
func (d *DB) migrateLegacyAdmin(ctx context.Context) error {
	hash, ok, err := d.GetSetting("auth.password_hash")
	if err != nil || !ok || strings.TrimSpace(hash) == "" {
		return err
	}
	_, _, err = d.CreateFirstAdmin(ctx, SuperAdminUsername, "超级管理员", hash)
	return err
}

// EnsureLegacyAdmin is kept for callers/tests that want the legacy-setting
// migration outside Open.
func (d *DB) EnsureLegacyAdmin(ctx context.Context) error {
	return d.migrateLegacyAdmin(ctx)
}

// GetTaskOwnerID returns the owning user id for a task (0 when unset/deleted row missing).
// Unlike GetTask it includes archived/deleted stubs so ownership checks work uniformly.
func (d *DB) GetTaskOwnerID(ctx context.Context, taskID int64) (int64, error) {
	var uid int64
	err := d.QueryRowContext(ctx, `SELECT COALESCE(user_id,0) FROM tasks WHERE id=$1`, taskID).Scan(&uid)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return uid, err
}

// BackfillLegacyTaskOwners assigns pre-user-management tasks (user_id NULL) to
// the built-in Woodpecker super admin once, so existing data stays visible.
func (d *DB) BackfillLegacyTaskOwners(ctx context.Context) error {
	const flag = "task_owner_backfill_v1"
	if v, _, _ := d.GetSetting(flag); v == "true" {
		return nil
	}
	var adminID int64
	err := d.QueryRowContext(ctx, `SELECT id FROM users WHERE lower(username) IN ('woodpecker','artex') ORDER BY CASE WHEN lower(username)='woodpecker' THEN 0 ELSE 1 END LIMIT 1`).Scan(&adminID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // Woodpecker not initialised yet; retry on next start
	}
	if err != nil {
		return err
	}
	if _, err := d.ExecContext(ctx, `UPDATE tasks SET user_id=$1 WHERE user_id IS NULL`, adminID); err != nil {
		return err
	}
	return d.SetSetting(flag, "true")
}
