package server

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Autumn-27/woodpecker/db"
	"golang.org/x/crypto/bcrypt"
)

// UserDTO is the JSON shape exposed to the frontend (never includes password hash).
type UserDTO struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	DisplayName  string `json:"display_name"`
	Role         string `json:"role"`
	Enabled      bool   `json:"enabled"`
	LLMProfileID string `json:"llm_profile_id,omitempty"`
	RBACRoleID   string `json:"rbac_role_id,omitempty"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
	LastLoginAt  string `json:"last_login_at,omitempty"`
}

func userToDTO(u *db.User) UserDTO {
	d := UserDTO{
		ID:          i64s(u.ID),
		Username:    u.Username,
		DisplayName: u.DisplayName,
		Role:        u.Role,
		Enabled:     u.Enabled,
		CreatedAt:   rfc3339(u.CreatedAt),
		UpdatedAt:   rfc3339(u.UpdatedAt),
	}
	if u.LastLoginAt != nil {
		d.LastLoginAt = rfc3339(*u.LastLoginAt)
	}
	if u.LLMProfileID != nil && *u.LLMProfileID > 0 {
		d.LLMProfileID = i64s(*u.LLMProfileID)
	}
	if u.RBACRoleID != nil && *u.RBACRoleID > 0 {
		d.RBACRoleID = i64s(*u.RBACRoleID)
	}
	return d
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{2,32}$`)

func validateUsername(name string) string {
	if !usernamePattern.MatchString(name) {
		return "用户名需为 2～32 位，仅支持字母、数字、下划线、点和短横线"
	}
	return ""
}

func validateDisplayName(name string) string {
	if utf8.RuneCountInString(name) > 64 {
		return "显示名称不能超过 64 个字符"
	}
	return ""
}

// GET /api/users — list all users (super_admin only).
func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	users, err := pg.ListUsers(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]UserDTO, 0, len(users))
	for _, u := range users {
		out = append(out, userToDTO(u))
	}
	writeJSON(w, 200, map[string]any{"users": out})
}

// POST /api/users — create a user (super_admin only).
func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req struct {
		Username     string `json:"username"`
		DisplayName  string `json:"display_name"`
		Password     string `json:"password"`
		Role         string `json:"role"`
		Enabled      *bool  `json:"enabled"`
		LLMProfileID *int64 `json:"llm_profile_id,omitempty"`
		RBACRoleID   *int64 `json:"rbac_role_id,omitempty"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	username := strings.TrimSpace(req.Username)
	if msg := validateUsername(username); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if strings.EqualFold(username, db.SuperAdminUsername) {
		writeErr(w, 400, "用户名 Woodpecker 为内置超级管理员，不可重新创建")
		return
	}
	if req.Password == "" {
		writeErr(w, 400, "密码不能为空")
		return
	}
	if msg := validatePassword(req.Password); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = db.RoleUser
	}
	if !db.ValidRole(role) {
		writeErr(w, 400, "无效的角色")
		return
	}
	display := strings.TrimSpace(req.DisplayName)
	if display == "" {
		display = username
	}
	if msg := validateDisplayName(display); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	var profileID *int64
	if req.LLMProfileID != nil && *req.LLMProfileID > 0 {
		p, err := pg.ProfileByID(*req.LLMProfileID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if p == nil {
			writeErr(w, 400, "LLM 配置不存在")
			return
		}
		v := *req.LLMProfileID
		profileID = &v
	}
	var rbacRoleID *int64
	if req.RBACRoleID != nil && *req.RBACRoleID > 0 {
		r, err := pg.GetRBACRole(*req.RBACRoleID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if r == nil {
			writeErr(w, 400, "权限角色不存在")
			return
		}
		v := *req.RBACRoleID
		rbacRoleID = &v
	} else if role != db.RoleSuperAdmin {
		if r, _ := pg.GetRBACRoleByName(db.RBACRoleOperator); r != nil {
			v := r.ID
			rbacRoleID = &v
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "密码加密失败")
		return
	}
	u, err := pg.CreateUser(r.Context(), db.CreateUserInput{
		Username:     username,
		DisplayName:  display,
		PasswordHash: string(hash),
		Role:         role,
		Enabled:      enabled,
		LLMProfileID: profileID,
		RBACRoleID:   rbacRoleID,
	})
	if err != nil {
		if errors.Is(err, db.ErrUsernameTaken) {
			writeErr(w, 409, "用户名已存在")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	s.recordAudit(r, "", "rbac", "create_user", "success", "创建用户 "+username, map[string]any{"user_id": u.ID, "role": u.Role})
	writeJSON(w, 201, userToDTO(u))
}

// PATCH /api/users/{id} — update display name / role / enabled / password (super_admin only).
func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "无效的用户 ID")
		return
	}
	var req struct {
		DisplayName  *string `json:"display_name"`
		Role         *string `json:"role"`
		Enabled      *bool   `json:"enabled"`
		Password     *string `json:"password"`
		LLMProfileID *int64  `json:"llm_profile_id,omitempty"`
		RBACRoleID   *int64  `json:"rbac_role_id,omitempty"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	var in db.UpdateUserInput
	if req.DisplayName != nil {
		v := strings.TrimSpace(*req.DisplayName)
		if msg := validateDisplayName(v); msg != "" {
			writeErr(w, 400, msg)
			return
		}
		in.DisplayName = &v
	}
	if req.Role != nil {
		role := strings.TrimSpace(*req.Role)
		if !db.ValidRole(role) {
			writeErr(w, 400, "无效的角色")
			return
		}
		in.Role = &role
	}
	if req.Enabled != nil {
		if me := currentUser(r.Context()); me != nil && me.ID == id && !*req.Enabled {
			writeErr(w, 400, "不能禁用当前登录用户")
			return
		}
		in.Enabled = req.Enabled
	}
	if req.RBACRoleID != nil {
		if *req.RBACRoleID <= 0 {
			in.ClearRBACRole = true
		} else {
			r, err := pg.GetRBACRole(*req.RBACRoleID)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
			if r == nil {
				writeErr(w, 400, "权限角色不存在")
				return
			}
			v := *req.RBACRoleID
			in.RBACRoleID = &v
		}
	}
	if req.LLMProfileID != nil {
		if *req.LLMProfileID <= 0 {
			in.ClearLLMProfile = true
		} else {
			p, err := pg.ProfileByID(*req.LLMProfileID)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
			if p == nil {
				writeErr(w, 400, "LLM 配置不存在")
				return
			}
			v := *req.LLMProfileID
			in.LLMProfileID = &v
		}
	}
	if req.Password != nil && *req.Password != "" {
		target, err := pg.GetUserByID(r.Context(), id)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if target == nil {
			writeErr(w, 404, "用户不存在")
			return
		}
		if strings.EqualFold(target.Username, db.SuperAdminUsername) {
			me := currentUser(r.Context())
			if me == nil || !strings.EqualFold(me.Username, db.SuperAdminUsername) {
				writeErr(w, 403, "只有 Woodpecker 本人可以修改该账号的密码")
				return
			}
		}
		if msg := validatePassword(*req.Password); msg != "" {
			writeErr(w, 400, msg)
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(*req.Password), bcrypt.DefaultCost)
		if err != nil {
			writeErr(w, 500, "密码加密失败")
			return
		}
		h := string(hash)
		in.PasswordHash = &h
	}
	u, err := pg.UpdateUser(r.Context(), id, in)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrUserNotFound):
			writeErr(w, 404, "用户不存在")
		case errors.Is(err, db.ErrProtectedUser):
			writeErr(w, 400, err.Error())
		default:
			writeErr(w, 500, err.Error())
		}
		return
	}
	s.recordAudit(r, "", "rbac", "update_user", "success", "更新用户 #"+i64s(u.ID), map[string]any{"user_id": u.ID})
	writeJSON(w, 200, userToDTO(u))
}

// DELETE /api/users/{id} — delete a user (super_admin only).
func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "无效的用户 ID")
		return
	}
	if me := currentUser(r.Context()); me != nil && me.ID == id {
		writeErr(w, 400, "不能删除当前登录用户")
		return
	}
	if err := pg.DeleteUser(r.Context(), id); err != nil {
		switch {
		case errors.Is(err, db.ErrUserNotFound):
			writeErr(w, 404, "用户不存在")
		case errors.Is(err, db.ErrProtectedUser):
			writeErr(w, 400, err.Error())
		default:
			writeErr(w, 500, err.Error())
		}
		return
	}
	s.recordAudit(r, "", "rbac", "delete_user", "success", "删除用户 #"+i64s(id), map[string]any{"user_id": id})
	writeJSON(w, 200, map[string]any{"ok": true})
}
