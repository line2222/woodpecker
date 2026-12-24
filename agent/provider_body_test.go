package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
)

// Config.Body has to survive norma's own body builder for EVERY format: the
// overlay is merged into the generated JSON, so the extra keys arrive on the wire
// while the generated ones (messages / stream …) stay. The transport-level test
// pins the merge semantics; this one pins that the field is actually wired from
// Config through NewProvider to the request.
func TestProviderBodyOverlayReachesWire(t *testing.T) {
	cases := []struct {
		name   string
		format llm.Format
		sse    string
	}{
		{
			name:   "openai",
			format: llm.FormatOpenAI,
			sse:    "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n",
		},
		{
			name:   "anthropic",
			format: llm.FormatAnthropic,
			sse: "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n" +
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		},
	}
	const overlay = `{"top_k":40,"model":"overridden"}`
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				got = string(b)
				w.Header().Set("content-type", "text/event-stream")
				_, _ = io.WriteString(w, tc.sse)
			}))
			defer srv.Close()

			cfg := Config{
				Format: tc.format, BaseURL: srv.URL, APIKey: "k", Model: "generated-model",
				Stream: true, Body: overlay,
			}
			prov, err := cfg.NewProvider()
			if err != nil {
				t.Fatalf("NewProvider: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// 只要请求发出去了就够；SSE 解析成功与否与本用例无关。
			for _, err := range prov.Stream(ctx, llm.CompletionRequest{Messages: []llm.Message{llm.UserText("hi")}}) {
				if err != nil {
					break
				}
			}

			if got == "" {
				t.Fatal("请求没有发到测试服务端")
			}
			var sent map[string]any
			if err := json.Unmarshal([]byte(got), &sent); err != nil {
				t.Fatalf("线上包体不是 JSON: %v (%q)", err, got)
			}
			// 覆盖生效：用户值优先
			if sent["top_k"] != float64(40) || sent["model"] != "overridden" {
				t.Fatalf("自定义包体没有到线上: %v", sent)
			}
			// 程序生成的键仍在
			if sent["stream"] != true || sent["messages"] == nil {
				t.Fatalf("生成的键被弄丢了: %v", sent)
			}
		})
	}
}

// 非法包体在构建 provider 时就报错，不会带着坏配置跑起来（UI 保存时另有一道校验）。
func TestProviderRejectsInvalidBody(t *testing.T) {
	if _, err := (Config{Format: llm.FormatOpenAI, Model: "m", APIKey: "k", Body: `{"top_k":`}).NewProvider(); err == nil {
		t.Fatal("非法 JSON 包体应当构建失败")
	}
	if _, err := (Config{Format: llm.FormatOpenAI, Model: "m", APIKey: "k", Body: `[1,2]`}).NewProvider(); err == nil {
		t.Fatal("非对象包体应当构建失败")
	}
}
