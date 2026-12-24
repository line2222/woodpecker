package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Autumn-27/woodpecker/db"
)

// 自定义请求体(body)在 HTTP 这一层的行为：合法的 JSON 对象能存能读回，
// 非法/非对象的包体在保存时就被拒(400)，而不是等跑任务才炸。
func TestLLMProfileBodyAPI(t *testing.T) {
	if _, _, err := db.DSN(); err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	s, _, request := newTestServer(t)
	pg := s.m.pg
	if pg == nil {
		t.Skip("no pg")
	}

	payload := func(name, body string) string {
		b, err := json.Marshal(map[string]any{
			"name": name, "format": "openai", "model": "m", "api_key": "k", "body": body,
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// 新建：带上自定义包体
	const overlay = `{"top_k":40,"enable_thinking":false}`
	w := request("POST", "/api/llm/profiles", payload("t-body-api", overlay))
	if w.Code != http.StatusOK {
		t.Fatalf("create: code=%d body=%s", w.Code, w.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.ID == 0 {
		t.Fatalf("create: %v id=%d body=%s", err, created.ID, w.Body.String())
	}
	t.Cleanup(func() { pg.DeleteProfile(created.ID) }) //nolint:errcheck

	// 列表回读：DTO 必须把 body 带回去，否则编辑抽屉里看不到已存的包体。
	w = request("GET", "/api/llm/profiles", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list: code=%d body=%s", w.Code, w.Body.String())
	}
	var list struct {
		Profiles []struct {
			ID   string `json:"id"` // DTO 把 id 序列化成字符串
			Body string `json:"body"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("list decode: %v", err)
	}
	var found *string
	for i := range list.Profiles {
		if list.Profiles[i].ID == i64s(created.ID) {
			found = &list.Profiles[i].Body
		}
	}
	if found == nil {
		t.Fatal("新建的配置没有出现在列表里")
	}
	if *found != overlay {
		t.Fatalf("回读 body=%q want %q", *found, overlay)
	}

	// 坏包体：语法错、非对象，都在保存这一步拒掉。
	for _, bad := range []string{`{"top_k":`, `[1,2]`, `"text"`} {
		w = request("POST", "/api/llm/profiles", payload("t-body-api-bad", bad))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body %q: code=%d want 400 (%s)", bad, w.Code, w.Body.String())
		}
	}

	// 空串是合法的「不注入」。
	w = request("POST", "/api/llm/profiles", payload("t-body-api-empty", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("empty body: code=%d body=%s", w.Code, w.Body.String())
	}
	var empty struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &empty); err == nil && empty.ID != 0 {
		t.Cleanup(func() { pg.DeleteProfile(empty.ID) }) //nolint:errcheck
	}
}

// 连接测试也必须走同一份自定义包体：只支持特定参数的网关，「测试通、一跑就 400」
// 这种落差就是没对齐。这里用假上游验证测试请求确实带上了 overlay，并且仍能通过。
func TestLLMTestEndpointSendsCustomBody(t *testing.T) {
	if _, _, err := db.DSN(); err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	_, _, request := newTestServer(t)

	const sse = "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"m","usage":{"input_tokens":1,"output_tokens":1}}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"OK"}}` + "\n\n" +
		"event: message_stop\n" + `data: {"type":"message_stop"}` + "\n\n"

	var got string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = io.WriteString(w, sse)
	}))
	defer upstream.Close()

	payload, err := json.Marshal(map[string]any{
		"provider": "anthropic", "model": "m", "base_url": upstream.URL, "api_key": "k",
		"body": `{"top_k":40}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	w := request("POST", "/api/llm/test", string(payload))
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body.String())
	}
	if !res.OK {
		t.Fatalf("带上自定义包体的连接测试失败: %s", res.Error)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(got), &sent); err != nil {
		t.Fatalf("上游收到的不是 JSON: %v (%q)", err, got)
	}
	if sent["top_k"] != float64(40) {
		t.Fatalf("连接测试没有带上自定义包体: %v", sent)
	}
}
