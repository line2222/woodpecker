package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/line2222/woodpecker/db"
)

type rbacAccessKey struct{}

type rbacAccess struct {
	User  *db.User
	Role  *db.RBACRole
	Perms map[string]bool
}

func currentAccess(ctx context.Context) *rbacAccess {
	acc, _ := ctx.Value(rbacAccessKey{}).(*rbacAccess)
	return acc
}

// crudPerm maps an HTTP method to module:read / module:write (delete falls back to write).
func crudPerm(method, module string) string {
	switch method {
	case http.MethodGet, http.MethodHead:
		return module + ":read"
	case http.MethodDelete:
		return module + ":write"
	default:
		return module + ":write"
	}
}

// permissionForRequest maps a request to the permission required for it. An empty
// result means the route is allowed for any authenticated user (then existing
// ownership/admin checks still apply).
func permissionForRequest(method, fullPath string) string {
	p := strings.TrimPrefix(fullPath, "/api")
	switch {
	case p == "/rbac/me":
		return "auth:self"
	case strings.HasPrefix(p, "/rbac"):
		return crudPerm(method, "rbac")
	case strings.HasPrefix(p, "/users"):
		return crudPerm(method, "rbac")
	case strings.HasPrefix(p, "/audit/logs"):
		return "log:read"
	case p == "/audit":
		return "" // legacy task guard audit (task ownership checked elsewhere)
	case strings.HasPrefix(p, "/logs"):
		return "log:read"
	case strings.HasPrefix(p, "/update"):
		return crudPerm(method, "update")
	case p == "/stats" || strings.HasPrefix(p, "/tokens"):
		return "dashboard:read"
	case strings.HasPrefix(p, "/exploration/findings"):
		return crudPerm(method, "finding")
	case strings.HasPrefix(p, "/task-categories"), strings.HasPrefix(p, "/task-templates"),
		strings.HasPrefix(p, "/task-specs"):
		if method == http.MethodGet || method == http.MethodHead {
			return "task:read"
		}
		return "config:write"
	case strings.HasPrefix(p, "/exploration"), strings.HasPrefix(p, "/tasks"),
		p == "/active", strings.HasPrefix(p, "/task-archives"),
		p == "/report-compat":
		return crudPerm(method, "task")
	case strings.HasPrefix(p, "/conversations"):
		// send/stop are writes; reads/history read
		if method == http.MethodGet || method == http.MethodHead {
			return "chat:read"
		}
		return "chat:write"
	case strings.HasPrefix(p, "/chat"):
		if method == http.MethodGet || method == http.MethodHead {
			return "chat:read"
		}
		return "chat:write"
	case strings.HasPrefix(p, "/findings"):
		return crudPerm(method, "finding")
	case strings.HasPrefix(p, "/knowledge"):
		if p == "/knowledge/search" || p == "/knowledge/categories" || p == "/knowledge/logs" {
			return "knowledge:read"
		}
		return crudPerm(method, "knowledge")
	case strings.HasPrefix(p, "/assets"), strings.HasPrefix(p, "/companies"), strings.HasPrefix(p, "/sync"):
		return crudPerm(method, "asset")
	case strings.HasPrefix(p, "/llm"):
		if p == "/llm/profiles" && (method == http.MethodGet || method == http.MethodHead) {
			return "llm:read"
		}
		if p == "/llm/retry-policy" || p == "/llm/pool" {
			return "llm:write"
		}
		return crudPerm(method, "llm")
	case p == "/agents" || p == "/triggers":
		return crudPerm(method, "agent")
	case strings.HasPrefix(p, "/agents/"), strings.HasPrefix(p, "/triggers/"), strings.HasPrefix(p, "/visibility"):
		// 详情/提示词/触发器管理属于系统配置面；列表（/api/agents）才是只读公开面。
		if p == "/agents" {
			return crudPerm(method, "agent")
		}
		return "agent:write"
	case p == "/mcp":
		return crudPerm(method, "mcp")
	case strings.HasPrefix(p, "/mcp/"):
		return "mcp:write"
	case p == "/skills":
		return crudPerm(method, "skill")
	case strings.HasPrefix(p, "/skills/"):
		return "skill:write"
	case p == "/tools":
		return crudPerm(method, "tool")
	case strings.HasPrefix(p, "/tools"):
		return crudPerm(method, "tool")
	case strings.HasPrefix(p, "/intercept/rules"), strings.HasPrefix(p, "/intercept/tool-config"),
		strings.HasPrefix(p, "/intercept/judge"), strings.HasPrefix(p, "/asset-intercept"):
		return "intercept:write"
	case strings.HasPrefix(p, "/intercept"):
		return crudPerm(method, "intercept")
	case strings.HasPrefix(p, "/notify"):
		return "config:write"
	case strings.HasPrefix(p, "/settings"), p == "/gc":
		return crudPerm(method, "config")
	case strings.HasPrefix(p, "/report"), strings.HasPrefix(p, "/reports"):
		return crudPerm(method, "report")
	case strings.HasPrefix(p, "/commands"):
		return "task:read"
	case strings.HasPrefix(p, "/repeater"):
		return "task:write"
	case strings.HasPrefix(p, "/traffic"):
		return "task:read"
	default:
		return ""
	}
}

// rbacMiddleware attaches the user's RBAC role/permissions to the request context
// and enforces permissionForRequest for non-super-admins.
func (s *Server) rbacMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r.Context())
		if u == nil || isSuperAdmin(u) {
			next.ServeHTTP(w, r)
			return
		}
		var role *db.RBACRole
		if s.m != nil && s.m.pg != nil {
			if u.RBACRoleID != nil && *u.RBACRoleID > 0 {
				role, _ = s.m.pg.GetRBACRole(*u.RBACRoleID)
			}
			if role == nil {
				role, _ = s.m.pg.GetRBACRoleByName(db.RBACRoleOperator)
			}
			if role == nil {
				role, _ = s.m.pg.GetUserRBACRole(r.Context(), u.ID)
			}
		}
		perms := map[string]bool{}
		if role != nil {
			for _, p := range role.Permissions {
				perms[p] = true
			}
		}
		acc := &rbacAccess{User: u, Role: role, Perms: perms}
		r = r.WithContext(context.WithValue(r.Context(), rbacAccessKey{}, acc))
		if perm := permissionForRequest(r.Method, r.URL.Path); perm != "" && perm != "auth:self" && !perms[perm] {
			writeErr(w, http.StatusForbidden, "权限不足："+perm)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requestHasPermission reports whether the current request's user has perm.
// Super admins and unattached internal calls are allowed.
func (s *Server) requestHasPermission(r *http.Request, perm string) bool {
	u := currentUser(r.Context())
	if u == nil || isSuperAdmin(u) {
		return true
	}
	acc := currentAccess(r.Context())
	if acc == nil {
		return false
	}
	return acc.Perms[perm]
}

// recordAudit appends one platform audit row (best-effort).
func (s *Server) recordAudit(r *http.Request, actor, category, action, result, message string, detail map[string]any) {
	if s.m == nil || s.m.pg == nil {
		return
	}
	if actor == "" {
		if u := currentUser(r.Context()); u != nil {
			actor = u.Username
		}
	}
	_ = s.m.pg.RecordAudit(context.Background(), actor, category, action, result, requestClientIP(r), message, detail)
}

// ---------- handlers ----------

// GET /api/rbac/me
func (s *Server) rbacMe(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	if u == nil {
		writeErr(w, 401, "未授权")
		return
	}
	role, _ := s.m.pg.GetUserRBACRole(r.Context(), u.ID)
	if role == nil && !isSuperAdmin(u) {
		role, _ = s.m.pg.GetRBACRoleByName(db.RBACRoleOperator)
	}
	perms := []string{}
	scope := db.RBACScopeAll
	if role != nil {
		perms = role.Permissions
		scope = role.Scope
	}
	if isSuperAdmin(u) {
		perms = db.AllRBACPermissionKeys()
		scope = db.RBACScopeAll
	}
	writeJSON(w, 200, map[string]any{
		"user":        userToDTO(u),
		"role":        role,
		"permissions": perms,
		"scope":       scope,
	})
}

// GET /api/rbac/metadata
func (s *Server) rbacMetadata(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	roles, err := pg.ListRBACRoles()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"permissions": db.RBACPermissions,
		"roles":       roles,
		"scopes":      []string{db.RBACScopeAll, db.RBACScopeAssigned, db.RBACScopeOwn},
	})
}

type rbacRoleRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Scope       string   `json:"scope"`
	Permissions []string `json:"permissions"`
}

// POST /api/rbac/roles
func (s *Server) rbacCreateRole(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req rbacRoleRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeErr(w, 400, "角色名称不能为空")
		return
	}
	if req.Scope != "" && !db.ValidateRBACScope(req.Scope) {
		writeErr(w, 400, "无效的资源范围")
		return
	}
	role, err := pg.CreateRBACRole(req.Name, req.Description, req.Scope, req.Permissions)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") || strings.Contains(err.Error(), "duplicate") {
			writeErr(w, 409, "角色名称已存在")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	s.recordAudit(r, "", "rbac", "create_role", "success", "创建角色 "+req.Name, map[string]any{"role_id": role.ID})
	writeJSON(w, 200, role)
}

// PUT /api/rbac/roles/{id}
func (s *Server) rbacUpdateRole(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "无效的角色 ID")
		return
	}
	var req rbacRoleRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if req.Scope != "" && !db.ValidateRBACScope(req.Scope) {
		writeErr(w, 400, "无效的资源范围")
		return
	}
	role, err := pg.UpdateRBACRole(id, req.Name, req.Description, req.Scope, req.Permissions)
	if err != nil {
		if errors.Is(err, db.ErrRBACRoleNotFound) {
			writeErr(w, 404, err.Error())
			return
		}
		if strings.Contains(strings.ToLower(err.Error()), "unique") || strings.Contains(err.Error(), "duplicate") {
			writeErr(w, 409, "角色名称已存在")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	s.recordAudit(r, "", "rbac", "update_role", "success", "更新角色 "+role.Name, map[string]any{"role_id": role.ID})
	writeJSON(w, 200, role)
}

// DELETE /api/rbac/roles/{id}
func (s *Server) rbacDeleteRole(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "无效的角色 ID")
		return
	}
	if err := pg.DeleteRBACRole(id); err != nil {
		switch {
		case errors.Is(err, db.ErrRBACRoleNotFound):
			writeErr(w, 404, err.Error())
		case errors.Is(err, db.ErrRBACSystemRole):
			writeErr(w, 400, err.Error())
		default:
			writeErr(w, 500, err.Error())
		}
		return
	}
	s.recordAudit(r, "", "rbac", "delete_role", "success", "删除角色 #"+strconv.FormatInt(id, 10), map[string]any{"role_id": id})
	writeJSON(w, 200, map[string]any{"deleted": id})
}

// GET /api/audit/logs
func (s *Server) listPlatformAuditLogs(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("size"))
	logs, total, err := pg.ListAuditLogs(db.AuditFilter{
		Actor: q.Get("actor"), Category: q.Get("category"), Action: q.Get("action"),
		Result: q.Get("result"), Query: q.Get("q"),
	}, page, size)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if page < 1 {
		page = 1
	}
	if size <= 0 {
		size = 50
	}
	writeJSON(w, 200, map[string]any{"items": logs, "total": total, "page": page, "page_size": size})
}
