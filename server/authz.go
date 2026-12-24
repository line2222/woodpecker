package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Autumn-27/woodpecker/db"
)

// isSuperAdmin reports whether u is the super administrator role.
func isSuperAdmin(u *db.User) bool {
	return u != nil && u.Role == db.RoleSuperAdmin
}

// taskVisible reports whether u is allowed to see/control task t.
func taskVisible(u *db.User, t *Task) bool {
	if u == nil || t == nil {
		return false
	}
	if isSuperAdmin(u) {
		return true
	}
	return t.UserID > 0 && t.UserID == u.ID
}

// canAccessTaskID checks ownership against the database (covers archived/deleted
// task stubs too, where the live Manager map may no longer have an entry).
func (s *Server) canAccessTaskID(r *http.Request, u *db.User, taskID int64) bool {
	if u == nil || taskID <= 0 {
		return false
	}
	if isSuperAdmin(u) {
		return true
	}
	if s.m == nil || s.m.pg == nil {
		return false
	}
	uid, err := s.m.pg.GetTaskOwnerID(r.Context(), taskID)
	if err != nil {
		return false
	}
	return uid > 0 && uid == u.ID
}

// taskForRequest resolves the ?task= parameter for the current user. Empty /
// "active" resolves to the user's own last-active task (normal user) or the
// global active task (super admin); explicit numeric ids are ownership-checked.
func (s *Server) taskForRequest(r *http.Request, taskParam string) *Task {
	u := currentUser(r.Context())
	taskParam = strings.TrimSpace(taskParam)
	if taskParam != "" && taskParam != "active" {
		t := s.m.ResolveTask(taskParam)
		if t == nil || !taskVisible(u, t) {
			return nil
		}
		return t
	}
	if u == nil || isSuperAdmin(u) {
		t := s.m.ResolveTask(taskParam)
		if t != nil && !taskVisible(u, t) {
			return nil
		}
		return t
	}
	if id := s.getUserActiveTask(u.ID); id != "" {
		if t, ok := s.m.Task(id); ok && taskVisible(u, t) {
			return t
		}
	}
	for _, t := range s.m.List() {
		if taskVisible(u, t) {
			return t
		}
	}
	return nil
}

// taskPathID extracts {id} from /api/tasks/{id}[/...] when numeric.
func taskPathID(path string) (int64, bool) {
	const prefix = "/api/tasks/"
	if !strings.HasPrefix(path, prefix) {
		return 0, false
	}
	rest := strings.TrimPrefix(path, prefix)
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// adminOnlyWrite reports whether a non-super-admin must not perform this request.
// Read endpoints stay available so dashboards/agent pages keep working; every
// global/system configuration mutation is restricted to super admins.
func adminOnlyWrite(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	p := r.URL.Path
	if strings.HasPrefix(p, "/api/tasks/") && strings.HasSuffix(p, "/llm") {
		return true // task-level LLM chain selection is admin-managed
	}
	for _, prefix := range []string{
		"/api/users",
		"/api/settings",
		"/api/gc",
		"/api/update",
		"/api/llm",
		"/api/notify",
		"/api/agents",
		"/api/triggers",
		"/api/tools",
		"/api/mcp",
		"/api/skills",
		"/api/visibility",
		"/api/intercept/rules",
		"/api/asset-intercept/rules",
		"/api/intercept/tool-config",
		"/api/intercept/judge",
		"/api/task-categories",
		"/api/task-templates",
		"/api/intercept/pending",
		"/api/sync/scopesentry",
	} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

// adminOnlyRead reports whether a non-super-admin must not read this endpoint.
// Agent details (prompts/bindings), backend logs, notification channels and the
// updater expose cross-user or system-level data, so they stay admin-only. List
// endpoints the dashboards need (/api/agents, /api/mcp, /api/tools, /api/skills)
// remain available but are sanitized in their handlers.
func adminOnlyRead(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		return false
	}
	p := r.URL.Path
	for _, prefix := range []string{
		"/api/logs", "/api/notify", "/api/update",
		"/api/intercept/rules", "/api/intercept/tool-config", "/api/intercept/judge",
		"/api/asset-intercept/rules",
		"/api/llm/retry-policy", "/api/llm/pool",
	} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	if strings.HasPrefix(p, "/api/agents/") || strings.HasPrefix(p, "/api/mcp/") || strings.HasPrefix(p, "/api/skills/") {
		return true
	}
	return false
}

// userScopeID returns the current user's id for per-user data scoping, or nil
// for super admins and internal/test calls without an authenticated user.
func userScopeID(r *http.Request) *int64 {
	u := currentUser(r.Context())
	if u == nil || isSuperAdmin(u) || u.ID <= 0 {
		return nil
	}
	id := u.ID
	return &id
}

// canAccessConversation reports whether u may view/control conversation c.
// A nil user (direct handler tests) is treated as trusted.
func canAccessConversation(u *db.User, c *db.Conversation) bool {
	if u == nil || c == nil {
		return u == nil
	}
	if isSuperAdmin(u) {
		return true
	}
	return c.UserID != nil && *c.UserID == u.ID
}

// canAccessFinding reports whether u may view/mutate finding f.
func canAccessFinding(u *db.User, f *db.DBFinding) bool {
	if u == nil || f == nil {
		return u == nil
	}
	if isSuperAdmin(u) {
		return true
	}
	return f.UserID != nil && *f.UserID == u.ID
}

// authorizeRequests enforces task ownership + super-admin-only mutations. It
// must run after requireAuth (which attaches the authenticated user to ctx).
func (s *Server) authorizeRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r.Context())
		if u == nil {
			// Auth-exempt routes (/api/auth/*, /api/health) carry no user.
			next.ServeHTTP(w, r)
			return
		}
		if isSuperAdmin(u) {
			next.ServeHTTP(w, r)
			return
		}
		if adminOnlyWrite(r) || adminOnlyRead(r) {
			perm := permissionForRequest(r.Method, r.URL.Path)
			if perm == "" || !s.requestHasPermission(r, perm) {
				writeErr(w, http.StatusForbidden, "需要超级管理员权限")
				return
			}
		}
		// /api/tasks/{id}/...
		if id, ok := taskPathID(r.URL.Path); ok && !s.canAccessTaskID(r, u, id) {
			writeErr(w, http.StatusForbidden, "无权访问该任务")
			return
		}
		// /api/intercept/task/{taskID}
		if strings.HasPrefix(r.URL.Path, "/api/intercept/task/") {
			rest := strings.TrimPrefix(r.URL.Path, "/api/intercept/task/")
			if id, err := strconv.ParseInt(strings.TrimPrefix(rest, "task/"), 10, 64); err == nil && id > 0 {
				if !s.canAccessTaskID(r, u, id) {
					writeErr(w, http.StatusForbidden, "无权访问该任务")
					return
				}
			}
		}
		// /api/task-archives/{id}[/...] → resolve owning task
		if strings.HasPrefix(r.URL.Path, "/api/task-archives/") {
			rest := strings.TrimPrefix(r.URL.Path, "/api/task-archives/")
			seg := rest
			if i := strings.IndexByte(rest, '/'); i >= 0 {
				seg = rest[:i]
			}
			if aid, err := strconv.ParseInt(seg, 10, 64); err == nil && aid > 0 {
				item, err := s.m.pg.GetTaskArchive(aid)
				if err != nil || item == nil || !s.canAccessTaskID(r, u, item.TaskID) {
					writeErr(w, http.StatusForbidden, "无权访问该归档")
					return
				}
			}
		}
		// query task references: ?task= / ?task_id= / ?context_task=
		for _, key := range []string{"task", "task_id", "context_task"} {
			raw := strings.TrimSpace(r.URL.Query().Get(key))
			if raw == "" || raw == "active" {
				continue
			}
			if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
				if !s.canAccessTaskID(r, u, id) {
					writeErr(w, http.StatusForbidden, "无权访问该任务")
					return
				}
			}
		}
		next.ServeHTTP(w, r.WithContext(r.Context()))
	})
}

// getUserActiveTask returns the per-user active task id (normal users only).
func (s *Server) getUserActiveTask(userID int64) string {
	s.userActiveMu.Lock()
	defer s.userActiveMu.Unlock()
	if s.userActive == nil {
		return ""
	}
	return s.userActive[userID]
}

// setUserActiveTask records the per-user active task id.
func (s *Server) setUserActiveTask(userID int64, taskID string) {
	s.userActiveMu.Lock()
	defer s.userActiveMu.Unlock()
	if s.userActive == nil {
		s.userActive = map[int64]string{}
	}
	if taskID == "" {
		delete(s.userActive, userID)
		return
	}
	s.userActive[userID] = taskID
}
