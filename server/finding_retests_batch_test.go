package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/line2222/woodpecker/db"
)

func batchRetestRequest(s *Server, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/exploration/findings/retests/batch", strings.NewReader(body))
	w := httptest.NewRecorder()
	s.batchStartFindingRetest(w, r)
	return w
}

func TestBatchRetestValidationAndStart(t *testing.T) {
	s, fid1 := newRetestServer(t)
	fid2, err := s.m.pg.AddFinding(0, 0, "retest-server", "复测测试2", "high", "summary", "proof", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM conversations WHERE id IN (SELECT conversation_id FROM finding_retests WHERE finding_id=$1)`, fid2)
		_, _ = s.m.pg.DeleteFinding(fid2)
	})

	if w := batchRetestRequest(s, `{"finding_ids":[]}`); w.Code != 400 {
		t.Fatalf("empty ids: code=%d %s", w.Code, w.Body)
	}
	if w := batchRetestRequest(s, `{"finding_ids":[1,2,3]}`); w.Code != 503 {
		t.Fatalf("no provider: code=%d %s", w.Code, w.Body)
	}

	setRetestProvider(s, retestProvider{complete: func(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockText, Text: "done"}}}, "stop", llm.Usage{}, nil
	}})
	body := fmt.Sprintf(`{"finding_ids":["%d",%d,%d],"notes":"批量复测"}`, fid1, fid2, fid1)
	w := batchRetestRequest(s, body)
	if w.Code != 200 {
		t.Fatalf("batch: code=%d %s", w.Code, w.Body)
	}
	var out struct {
		Items    []batchRetestItem `json:"items"`
		Started  int               `json:"started"`
		Existing int               `json:"existing"`
		Failed   int               `json:"failed"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Started != 2 || out.Failed != 0 || len(out.Items) != 2 {
		t.Fatalf("unexpected batch result: %+v", out)
	}
	for _, item := range out.Items {
		if item.Retest == nil || item.Retest.ConversationID == nil || !item.Created {
			t.Fatalf("batch item missing retest: %+v", item)
		}
	}
	rows, err := s.m.pg.ListFindingRetests(fid2)
	if err != nil || len(rows) != 1 {
		t.Fatalf("finding2 retests=%v err=%v", rows, err)
	}
}

var _ = db.FindingRetestAgentKey
