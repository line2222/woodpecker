package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/line2222/woodpecker/db"
)

func TestTaskSpecHTTPCRUD(t *testing.T) {
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()
	s := New(context.Background(), m, t.TempDir(), t.TempDir(), t.TempDir())
	h := s.Handler()
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}

	do := func(method, path string, body any) (int, map[string]any) {
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	name := fmt.Sprintf("http-spec-%d", time.Now().UnixNano())
	code, created := do(http.MethodPost, "/api/task-specs", map[string]any{
		"name": name, "description": "规范描述", "content": "第一条：先判范围\n第二条：不挖 CORS",
	})
	if code != http.StatusCreated {
		t.Fatalf("create status=%d body=%v", code, created)
	}
	id := int64(created["id"].(float64))
	t.Cleanup(func() { _, _ = m.pg.DeleteTaskSpec(id) })
	if created["name"] != name || created["content"] == "" {
		t.Fatalf("created spec = %v", created)
	}

	code, duplicate := do(http.MethodPost, "/api/task-specs", map[string]any{
		"name": "  " + strings.ToUpper(name) + "  ", "content": "other",
	})
	if code != http.StatusConflict {
		t.Fatalf("duplicate status=%d body=%v", code, duplicate)
	}

	code, listed := do(http.MethodGet, "/api/task-specs", nil)
	if code != http.StatusOK || listed["specs"] == nil {
		t.Fatalf("list status=%d body=%v", code, listed)
	}
	code, detail := do(http.MethodGet, fmt.Sprintf("/api/task-specs/%d", id), nil)
	if code != http.StatusOK || detail["content"] == nil || !strings.Contains(fmt.Sprint(detail["content"]), "第一条") {
		t.Fatalf("get status=%d body=%v", code, detail)
	}

	code, patched := do(http.MethodPatch, fmt.Sprintf("/api/task-specs/%d", id), map[string]any{"content": "更新后的正文"})
	if code != http.StatusOK || patched["content"] != "更新后的正文" || patched["description"] != "规范描述" {
		t.Fatalf("patch status=%d body=%v", code, patched)
	}
	code, _ = do(http.MethodPatch, fmt.Sprintf("/api/task-specs/%d", id), map[string]any{})
	if code != http.StatusBadRequest {
		t.Fatalf("empty patch status=%d, want %d", code, http.StatusBadRequest)
	}
	code, _ = do(http.MethodPatch, fmt.Sprintf("/api/task-specs/%d", id), map[string]any{
		"content": strings.Repeat("规", db.MaxTaskSpecContentRunes+1),
	})
	if code != http.StatusBadRequest {
		t.Fatalf("overlong patch status=%d, want %d", code, http.StatusBadRequest)
	}
	code, _ = do(http.MethodPost, "/api/task-specs", map[string]any{
		"name": "oversized", "content": strings.Repeat("x", maxTaskSpecRequestBytes+1),
	})
	if code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized create status=%d, want %d", code, http.StatusRequestEntityTooLarge)
	}

	code, deleted := do(http.MethodDelete, fmt.Sprintf("/api/task-specs/%d", id), nil)
	if code != http.StatusOK || int64(deleted["deleted"].(float64)) != id {
		t.Fatalf("delete status=%d body=%v", code, deleted)
	}
	code, _ = do(http.MethodGet, fmt.Sprintf("/api/task-specs/%d", id), nil)
	if code != http.StatusNotFound {
		t.Fatalf("get deleted status=%d, want %d", code, http.StatusNotFound)
	}
}

func TestCreateTaskWithSpecEndpoint(t *testing.T) {
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()

	spec, err := m.pg.CreateTaskSpec(db.TaskSpecInput{
		Name:    fmt.Sprintf("task-spec-%d", time.Now().UnixNano()),
		Content: "任务规范正文：遵守范围约束。",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = m.pg.DeleteTaskSpec(spec.ID) })

	task, err := m.CreateTaskWithOptions("with spec", "goal", db.TaskCreateOptions{SpecID: &spec.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if id, err := strconv.ParseInt(task.ID, 10, 64); err == nil {
			_ = m.pg.DeleteTask(id)
		}
	})
	if task.SpecID == nil || *task.SpecID != spec.ID || task.SpecName != spec.Name {
		t.Fatalf("manager task spec = %v / %q", task.SpecID, task.SpecName)
	}

	s := New(context.Background(), m, t.TempDir(), t.TempDir(), t.TempDir())
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	post := func(body any) *httptest.ResponseRecorder {
		data, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/tasks", bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}

	// Unknown spec id is rejected with 400 before any task is created.
	rec := post(map[string]any{
		"description": "bad spec task", "goal": "goal", "spec_id": 1 << 60,
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "规范") {
		t.Fatalf("missing spec status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Valid spec id snapshots the spec onto the task and returns it in the DTO.
	rec = post(map[string]any{
		"description": "spec task", "goal": "goal", "spec_id": spec.ID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create task status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID       string `json:"id"`
		SpecID   *int64 `json:"spec_id"`
		SpecName string `json:"spec_name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.ID == "" || out.SpecID == nil || *out.SpecID != spec.ID || out.SpecName != spec.Name {
		t.Fatalf("task dto spec fields = %+v", out)
	}
	if out.ID != "" {
		t.Cleanup(func() { _, _ = m.DeleteTask(out.ID, DeleteTaskOptions{}) })
	}
}
