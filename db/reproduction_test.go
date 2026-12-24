package db

import (
	"context"
	"encoding/json"
	"testing"
)

func TestNormalizeReproduction(t *testing.T) {
	if got := NormalizeReproduction(json.RawMessage(`{}`)); got != nil {
		t.Fatalf("empty reproduction should be nil, got %s", got)
	}
	if got := NormalizeReproduction(json.RawMessage(`{`)); got != nil {
		t.Fatalf("invalid json should be nil, got %s", got)
	}
	raw := json.RawMessage(`{"entry_point":"POST /login","prerequisites":["注册普通账号"],"steps":[{"request":"POST /login","response":"HTTP/1.1 200","expected":"登录成功","proves":"可登录"}],"provenance":"intent #1"}`)
	norm := NormalizeReproduction(raw)
	if norm == nil {
		t.Fatal("valid reproduction normalized to nil")
	}
	rp, ok := ParseReproduction(norm)
	if !ok || rp.EntryPoint != "POST /login" || len(rp.Steps) != 1 || rp.Steps[0].Request != "POST /login" {
		t.Fatalf("round trip failed: %+v ok=%v", rp, ok)
	}
}

func TestRecordFindingPersistsReproduction(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	tk, err := d.CreateTask("复现过程测试", "目标", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(tk.ID)

	es := d.Exploration(tk.ExplorationID)
	repro := json.RawMessage(`{"entry_point":"POST /api/login","prerequisites":["测试账号 test/test123"],"steps":[{"request":"POST /api/login {\"u\":\"test\"}","response":"HTTP/1.1 200 {\"ok\":true}","expected":"登录成功","proves":"可绕过"}],"provenance":"意图 #2"}`)
	rec, err := es.RecordFinding(context.Background(), RecordFindingInput{
		TaskID: tk.ID, IntentID: 0, VulnClass: "认证绕过", Name: "测试认证绕过", Severity: "high",
		Summary: "summary", Evidence: "poc", Worker: "worker", Reproduction: repro,
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err := d.GetFinding(rec.FindingID)
	if err != nil {
		t.Fatal(err)
	}
	if f == nil {
		t.Fatal("finding not found")
	}
	rp, ok := ParseReproduction(f.Reproduction)
	if !ok || rp.EntryPoint != "POST /api/login" || len(rp.Steps) != 1 || rp.Steps[0].Response == "" {
		t.Fatalf("stored reproduction mismatch: %+v ok=%v", rp, ok)
	}
	// also carried in the exploration node payload so the per-task findings view shows it
	node, err := es.GetNode(rec.NodeID)
	if err != nil || node == nil {
		t.Fatalf("node: %v %v", node, err)
	}
	var payload struct {
		Reproduction json.RawMessage `json:"reproduction"`
	}
	if err := json.Unmarshal(node.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := ParseReproduction(payload.Reproduction); !ok {
		t.Fatalf("node payload missing reproduction: %s", node.Payload)
	}
}
