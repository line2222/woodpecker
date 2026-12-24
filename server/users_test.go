package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestInvalidUsernameAndDisplayName(t *testing.T) {
	for _, bad := range []string{"", "a", "has space", "中文名", "a/b", string(make([]byte, 33))} {
		if validateUsername(bad) == "" {
			t.Fatalf("validateUsername(%q) should reject", bad)
		}
	}
	for _, good := range []string{"alice", "user_1", "ops.team-2", "Woodpecker"} {
		if msg := validateUsername(good); msg != "" {
			t.Fatalf("validateUsername(%q)=%q, want ok", good, msg)
		}
	}
	if validateDisplayName("正常的名字") != "" {
		t.Fatal("valid display name rejected")
	}
	if validateDisplayName(string(make([]byte, 65))) == "" {
		t.Fatal("overlong display name accepted")
	}
}

func TestUserManagementFlow(t *testing.T) {
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	td := t.TempDir()
	s := New(context.Background(), m, td, td, td)
	adminTok, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, tok string, body any) *httptest.ResponseRecorder {
		var r *http.Request
		if body != nil {
			b, _ := json.Marshal(body)
			r = httptest.NewRequest(method, path, bytes.NewReader(b))
			r.Header.Set("Content-Type", "application/json")
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		if tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, r)
		return rec
	}

	username := fmt.Sprintf("tuser_%d", time.Now().UnixNano())
	rec := do("POST", "/api/users", adminTok, map[string]any{
		"username": username, "display_name": "测试用户", "password": "TestPass123!", "role": "user",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create user: %d %s", rec.Code, rec.Body.String())
	}
	var created UserDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = m.pg.Exec(`DELETE FROM users WHERE username=$1`, username)
	})

	// login as the new user → gets a token
	rec = do("POST", "/api/auth/login", "", map[string]any{"username": username, "password": "TestPass123!"})
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &login); err != nil || login.Token == "" {
		t.Fatalf("login token: %v %s", err, rec.Body.String())
	}

	// ordinary user cannot manage users
	if rec = do("GET", "/api/users", login.Token, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("normal user list users: %d", rec.Code)
	}
	// ordinary user can read own profile
	if rec = do("GET", "/api/auth/me", login.Token, nil); rec.Code != http.StatusOK {
		t.Fatalf("me: %d %s", rec.Code, rec.Body.String())
	}
	// duplicate username (case-insensitive) is rejected
	if rec = do("POST", "/api/users", adminTok, map[string]any{
		"username": strings.ToUpper(username), "password": "TestPass123!", "role": "user",
	}); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate create: %d %s", rec.Code, rec.Body.String())
	}
	// resetting the password invalidates old tokens and the old password
	if rec = do("PATCH", "/api/users/"+created.ID, adminTok, map[string]any{"password": "NewPass123!"}); rec.Code != http.StatusOK {
		t.Fatalf("reset password: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do("GET", "/api/auth/me", login.Token, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old token should be revoked, got %d %s", rec.Code, rec.Body.String())
	}
	if rec = do("POST", "/api/auth/login", "", map[string]any{"username": username, "password": "TestPass123!"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old password should fail, got %d", rec.Code)
	}
	rec = do("POST", "/api/auth/login", "", map[string]any{"username": username, "password": "NewPass123!"})
	if rec.Code != http.StatusOK {
		t.Fatalf("new password login: %d %s", rec.Code, rec.Body.String())
	}

	// Woodpecker cannot be disabled/deleted
	rec = do("GET", "/api/users", adminTok, nil)
	var list struct {
		Users []UserDTO `json:"users"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var adminID string
	for _, u := range list.Users {
		if u.Username == "Woodpecker" {
			adminID = u.ID
		}
	}
	if adminID == "" {
		t.Fatal("Woodpecker user missing")
	}
	if rec = do("PATCH", "/api/users/"+adminID, adminTok, map[string]any{"enabled": false}); rec.Code != http.StatusBadRequest {
		t.Fatalf("disable Woodpecker: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do("DELETE", "/api/users/"+adminID, adminTok, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("delete Woodpecker: %d %s", rec.Code, rec.Body.String())
	}

	// disable then delete the test user
	if rec = do("PATCH", "/api/users/"+created.ID, adminTok, map[string]any{"enabled": false}); rec.Code != http.StatusOK {
		t.Fatalf("disable user: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do("POST", "/api/auth/login", "", map[string]any{"username": username, "password": "TestPass123!"}); rec.Code != http.StatusForbidden {
		t.Fatalf("disabled user login: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do("DELETE", "/api/users/"+created.ID, adminTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete user: %d %s", rec.Code, rec.Body.String())
	}

	// another super admin cannot reset built-in Woodpecker's password
	superName := fmt.Sprintf("tadmin_%d", time.Now().UnixNano())
	rec = do("POST", "/api/users", adminTok, map[string]any{
		"username": superName, "password": "AdminPass123!", "role": "super_admin",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create super admin: %d %s", rec.Code, rec.Body.String())
	}
	var superUser UserDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &superUser); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = m.pg.Exec(`DELETE FROM users WHERE username=$1`, superName)
	})
	rec = do("POST", "/api/auth/login", "", map[string]any{"username": superName, "password": "AdminPass123!"})
	if rec.Code != http.StatusOK {
		t.Fatalf("super admin login: %d %s", rec.Code, rec.Body.String())
	}
	var superLogin struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &superLogin); err != nil {
		t.Fatal(err)
	}
	if rec = do("PATCH", "/api/users/"+adminID, superLogin.Token, map[string]any{"password": "Hijack123!"}); rec.Code != http.StatusForbidden {
		t.Fatalf("non-Woodpecker reset Woodpecker password: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do("DELETE", "/api/users/"+superUser.ID, adminTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("cleanup super admin: %d %s", rec.Code, rec.Body.String())
	}
}
