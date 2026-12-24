package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// RBAC resource scopes.
const (
	RBACScopeAll      = "all"
	RBACScopeAssigned = "assigned"
	RBACScopeOwn      = "own"

	RBACRoleAdmin    = "admin"
	RBACRoleOperator = "operator"
	RBACRoleViewer   = "viewer"
)

// ErrRBACRoleNotFound / ErrRBACSystemRole protect built-in system roles.
var (
	ErrRBACRoleNotFound = errors.New("角色不存在")
	ErrRBACSystemRole   = errors.New("系统内置角色不允许删除")
)

// RBACPermissionDef describes one permission key in the catalog.
type RBACPermissionDef struct {
	Key         string `json:"key"`
	Description string `json:"description"`
	Module      string `json:"module"`
}

// RBACPermissions is the permission catalog shown in the role matrix UI.
var RBACPermissions = []RBACPermissionDef{
	{"task:read", "查看任务、对话、探索数据", "task"},
	{"task:write", "创建/控制/删除任务与对话", "task"},
	{"finding:read", "查看漏洞发现、复现过程与证据", "finding"},
	{"finding:write", "修改/删除/复测/富化/补录漏洞", "finding"},
	{"asset:read", "查看资产与企业", "asset"},
	{"asset:write", "增删改资产与企业、资产同步", "asset"},
	{"chat:read", "查看对话", "task"},
	{"chat:write", "发送对话消息与上传附件", "task"},
	{"dashboard:read", "查看仪表盘与统计", "dashboard"},
	{"knowledge:read", "查看知识库", "knowledge"},
	{"knowledge:write", "管理知识库文档与配置", "knowledge"},
	{"report:read", "查看/下载报告", "report"},
	{"report:write", "生成/管理报告与报告设置", "report"},
	{"log:read", "查看审计日志", "log"},
	{"rbac:read", "查看角色与权限矩阵", "rbac"},
	{"rbac:write", "管理角色与用户授权", "rbac"},
	{"config:read", "查看系统配置", "config"},
	{"config:write", "修改系统配置、通知与资产拦截规则", "config"},
	{"llm:read", "查看 LLM 配置", "llm"},
	{"llm:write", "管理 LLM 配置", "llm"},
	{"agent:read", "查看 Agent 配置与提示词", "agent"},
	{"agent:write", "管理 Agent 配置与提示词", "agent"},
	{"mcp:read", "查看 MCP 服务器", "mcp"},
	{"mcp:write", "管理 MCP 服务器", "mcp"},
	{"skill:read", "查看 Skill", "skill"},
	{"skill:write", "管理 Skill", "skill"},
	{"tool:read", "查看工具", "tool"},
	{"tool:write", "管理工具", "tool"},
	{"intercept:read", "查看拦截规则与审批记录", "intercept"},
	{"intercept:write", "管理拦截规则与审批", "intercept"},
	{"update:read", "查看版本更新状态", "config"},
	{"update:write", "执行版本更新/回滚", "config"},
}

// ValidRBACPermission reports whether key is in the catalog.
func ValidRBACPermission(key string) bool {
	for _, p := range RBACPermissions {
		if p.Key == key {
			return true
		}
	}
	return false
}

// AllRBACPermissionKeys returns every catalog key.
func AllRBACPermissionKeys() []string {
	out := make([]string, 0, len(RBACPermissions))
	for _, p := range RBACPermissions {
		out = append(out, p.Key)
	}
	return out
}

// RBACRole is a named permission set assigned to users.
type RBACRole struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Scope       string    `json:"scope"`
	IsSystem    bool      `json:"is_system"`
	Permissions []string  `json:"permissions"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (r *RBACRole) HasPermission(perm string) bool {
	for _, p := range r.Permissions {
		if p == "*" || p == perm {
			return true
		}
	}
	return false
}

const rbacRoleCols = `id, name, description, scope, is_system, permissions::text, created_at, updated_at`

func scanRBACRole(sc interface{ Scan(...any) error }) (*RBACRole, error) {
	r := &RBACRole{}
	var perms string
	if err := sc.Scan(&r.ID, &r.Name, &r.Description, &r.Scope, &r.IsSystem, &perms, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(perms), &r.Permissions)
	if r.Permissions == nil {
		r.Permissions = []string{}
	}
	return r, nil
}

func systemRoleSeeds() []*RBACRole {
	all := AllRBACPermissionKeys()
	operator := []string{
		"task:read", "task:write", "finding:read", "finding:write",
		"asset:read", "asset:write", "chat:read", "chat:write",
		"dashboard:read", "knowledge:read", "knowledge:write",
		"report:read", "report:write",
		// 仪表盘/任务页只读系统元数据（列表接口已做脱敏）
		"llm:read", "agent:read", "mcp:read", "skill:read", "tool:read",
		"intercept:read", "config:read",
	}
	viewer := []string{
		"task:read", "finding:read", "asset:read", "dashboard:read",
		"knowledge:read", "report:read",
		"llm:read", "agent:read", "mcp:read", "skill:read", "tool:read",
		"intercept:read", "config:read",
	}
	return []*RBACRole{
		{Name: RBACRoleAdmin, Description: "超级管理员（全部权限）", Scope: RBACScopeAll, IsSystem: true, Permissions: all},
		{Name: RBACRoleOperator, Description: "操作员（可执行日常安全任务）", Scope: RBACScopeOwn, IsSystem: true, Permissions: operator},
		{Name: RBACRoleViewer, Description: "只读用户（仅查看）", Scope: RBACScopeOwn, IsSystem: true, Permissions: viewer},
	}
}

// SeedRBACRoles inserts built-in roles if absent and assigns existing normal users
// the operator role when they have no RBAC role yet.
func (d *DB) SeedRBACRoles() error {
	for _, r := range systemRoleSeeds() {
		perms, _ := json.Marshal(r.Permissions)
		if _, err := d.Exec(`INSERT INTO rbac_roles(name, description, scope, is_system, permissions)
			VALUES ($1,$2,$3,true,$4::jsonb)
			ON CONFLICT (name) DO NOTHING`, r.Name, r.Description, r.Scope, string(perms)); err != nil {
			return err
		}
	}
	if v, _, _ := d.GetSetting("rbac_roles_seed_v2"); v != "true" {
		for _, r := range systemRoleSeeds() {
			if r.Name == RBACRoleAdmin {
				continue
			}
			perms, _ := json.Marshal(r.Permissions)
			_, _ = d.Exec(`UPDATE rbac_roles SET permissions=$2::jsonb, updated_at=now() WHERE name=$1 AND is_system=true`, r.Name, string(perms))
		}
		_ = d.SetSetting("rbac_roles_seed_v2", "true")
	}
	_, err := d.Exec(`UPDATE users SET rbac_role_id = (SELECT id FROM rbac_roles WHERE name=$1)
		WHERE rbac_role_id IS NULL AND role <> $2`, RBACRoleOperator, RoleSuperAdmin)
	return err
}

func (d *DB) ListRBACRoles() ([]*RBACRole, error) {
	rows, err := d.Query(`SELECT ` + rbacRoleCols + ` FROM rbac_roles ORDER BY is_system DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*RBACRole{}
	for rows.Next() {
		r, err := scanRBACRole(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) GetRBACRole(id int64) (*RBACRole, error) {
	r, err := scanRBACRole(d.QueryRow(`SELECT `+rbacRoleCols+` FROM rbac_roles WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

func (d *DB) GetRBACRoleByName(name string) (*RBACRole, error) {
	r, err := scanRBACRole(d.QueryRow(`SELECT `+rbacRoleCols+` FROM rbac_roles WHERE name=$1`, strings.TrimSpace(name)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// GetUserRBACRole returns the RBAC role assigned to user id (nil when none).
func (d *DB) GetUserRBACRole(ctx context.Context, userID int64) (*RBACRole, error) {
	r, err := scanRBACRole(d.QueryRowContext(ctx,
		`SELECT r.id, r.name, r.description, r.scope, r.is_system, r.permissions::text, r.created_at, r.updated_at
		 FROM users u JOIN rbac_roles r ON r.id=u.rbac_role_id WHERE u.id=$1`, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

func ValidateRBACScope(scope string) bool {
	return scope == RBACScopeAll || scope == RBACScopeAssigned || scope == RBACScopeOwn
}

func sanitizePermissions(perms []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range perms {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] || !ValidRBACPermission(p) {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func (d *DB) CreateRBACRole(name, description, scope string, permissions []string) (*RBACRole, error) {
	if scope == "" {
		scope = RBACScopeOwn
	}
	raw, _ := json.Marshal(sanitizePermissions(permissions))
	r, err := scanRBACRole(d.QueryRow(`INSERT INTO rbac_roles(name, description, scope, is_system, permissions)
		VALUES ($1,$2,$3,false,$4::jsonb) RETURNING `+rbacRoleCols,
		strings.TrimSpace(name), strings.TrimSpace(description), scope, string(raw)))
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (d *DB) UpdateRBACRole(id int64, name, description, scope string, permissions []string) (*RBACRole, error) {
	cur, err := d.GetRBACRole(id)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		return nil, ErrRBACRoleNotFound
	}
	if cur.IsSystem {
		// Built-in roles keep their name; permissions/description/scope stay editable
		// except for the admin role which must remain full-permission.
		if cur.Name == RBACRoleAdmin {
			name = cur.Name
			permissions = cur.Permissions
			scope = RBACScopeAll
		}
	}
	if strings.TrimSpace(name) == "" {
		name = cur.Name
	}
	if scope == "" {
		scope = cur.Scope
	}
	if !ValidateRBACScope(scope) {
		scope = cur.Scope
	}
	raw, _ := json.Marshal(sanitizePermissions(permissions))
	r, err := scanRBACRole(d.QueryRow(`UPDATE rbac_roles SET name=$2, description=$3, scope=$4, permissions=$5::jsonb, updated_at=now()
		WHERE id=$1 RETURNING `+rbacRoleCols, id, strings.TrimSpace(name), strings.TrimSpace(description), scope, string(raw)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRBACRoleNotFound
	}
	return r, err
}

func (d *DB) DeleteRBACRole(id int64) error {
	cur, err := d.GetRBACRole(id)
	if err != nil {
		return err
	}
	if cur == nil {
		return ErrRBACRoleNotFound
	}
	if cur.IsSystem {
		return ErrRBACSystemRole
	}
	_, err = d.Exec(`DELETE FROM rbac_roles WHERE id=$1`, id)
	return err
}
