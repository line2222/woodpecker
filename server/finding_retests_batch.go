package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/line2222/woodpecker/db"
)

// findingRetestReady validates the shared prerequisites for starting one or many
// retests: retester agent enabled + tools bound + a resolvable LLM chat agent.
func (s *Server) findingRetestReady() (int, string) {
	if s.m == nil || s.m.pg == nil {
		return 503, "数据库不可用"
	}
	a, err := s.m.pg.GetAgentByKey(db.FindingRetestAgentKey)
	if err != nil {
		return 500, err.Error()
	}
	if a == nil || !a.Enabled {
		return 409, "漏洞复测 Agent 不存在或未启用，请在 Agent 管理中配置 retester"
	}
	for _, key := range []string{"get_finding_retest_context", "record_finding_retest_result"} {
		t, err := s.m.pg.GetTool(key)
		if err != nil {
			return 500, err.Error()
		}
		if t == nil || !t.Enabled || !containsString(t.Agents, a.Key) {
			return 409, "请为复测 Agent 启用并绑定工具：" + key
		}
	}
	if s.resolveChatAgent(&db.Conversation{AgentKey: a.Key}) == nil {
		return 503, s.chatUnavailableReason()
	}
	if s.ctx.Err() != nil {
		return 503, "服务正在停止"
	}
	return 0, ""
}

func containsString(items []string, target string) bool {
	for _, it := range items {
		if it == target {
			return true
		}
	}
	return false
}

// launchFindingRetest creates (or reuses an active) retest conversation for one
// finding and starts the async conversation run. Returns an HTTP status + message
// when the finding cannot be retested.
func (s *Server) launchFindingRetest(ctx context.Context, f *db.DBFinding, notes string) (*db.FindingRetest, bool, int, string) {
	retest, conv, created, err := s.m.pg.CreateFindingRetest(ctx, f.ID, notes)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, 404, "finding not found"
	}
	if err != nil {
		return nil, false, 500, err.Error()
	}
	if created {
		busyKey := s.convBusyKey(conv.ID)
		s.chatMu.Lock()
		s.chatBusy[busyKey] = true
		s.chatMu.Unlock()
		s.runConversation(conv, retest.InitialMessage(), busyKey)
	}
	return retest, created, 0, ""
}

func parseRawID(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return v
	}
	return 0
}

type batchRetestItem struct {
	FindingID string            `json:"finding_id"`
	Retest    *db.FindingRetest `json:"retest,omitempty"`
	Created   bool              `json:"created"`
	Error     string            `json:"error,omitempty"`
}

// POST /api/exploration/findings/retests/batch — start retest conversations for
// multiple selected findings in one request.
func (s *Server) batchStartFindingRetest(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req struct {
		FindingIDs []json.RawMessage `json:"finding_ids"`
		Notes      string            `json:"notes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	req.Notes = strings.TrimSpace(req.Notes)
	if utf8.RuneCountInString(req.Notes) > 4000 {
		writeErr(w, 400, "复测补充说明最多 4000 个字符")
		return
	}
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(req.FindingIDs))
	for _, raw := range req.FindingIDs {
		id := parseRawID(raw)
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		writeErr(w, 400, "请选择要复测的漏洞")
		return
	}
	if len(ids) > 50 {
		writeErr(w, 400, "一次最多批量复测 50 个漏洞")
		return
	}
	if code, msg := s.findingRetestReady(); code != 0 {
		writeErr(w, code, msg)
		return
	}

	user := currentUser(r.Context())
	items := make([]batchRetestItem, 0, len(ids))
	started, existing, failed := 0, 0, 0
	for _, id := range ids {
		item := batchRetestItem{FindingID: i64s(id)}
		f, err := pg.GetFinding(id)
		if err != nil {
			item.Error = err.Error()
			failed++
			items = append(items, item)
			continue
		}
		if f == nil {
			item.Error = "finding not found"
			failed++
			items = append(items, item)
			continue
		}
		if !canAccessFinding(user, f) {
			item.Error = "无权访问该漏洞"
			failed++
			items = append(items, item)
			continue
		}
		retest, created, code, msg := s.launchFindingRetest(r.Context(), f, req.Notes)
		if code != 0 {
			item.Error = msg
			failed++
			items = append(items, item)
			continue
		}
		item.Retest = retest
		item.Created = created
		if created {
			started++
		} else {
			existing++
		}
		items = append(items, item)
	}
	writeJSON(w, 200, map[string]any{
		"items":    items,
		"started":  started,
		"existing": existing,
		"failed":   failed,
	})
}
