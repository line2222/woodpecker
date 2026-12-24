package db

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// ReproStep is one ordered step of a structured reproduction recipe: the verbatim
// request/response the agent actually observed, plus what it expected and proves.
type ReproStep struct {
	Request    string `json:"request"`
	Response   string `json:"response"`
	Expected   string `json:"expected"`
	Proves     string `json:"proves"`
	ExchangeID string `json:"exchange_id,omitempty"` // 自动关联到的录制流量包 id
}

// Reproduction is the structured evidence-driven delivery payload recorded inline
// by the agent's report_finding tool (or attached when a finding is created).
type Reproduction struct {
	EntryPoint    string      `json:"entry_point"`
	Prerequisites []string    `json:"prerequisites"`
	Steps         []ReproStep `json:"steps"`
	Provenance    string      `json:"provenance"`
}

// PrettyReproduction renders a reproduction recipe as readable Markdown (used by
// markdown exports and the task-level report).
func (r Reproduction) Markdown() string {
	var b strings.Builder
	if s := strings.TrimSpace(r.EntryPoint); s != "" {
		b.WriteString("- **入口点**：" + s + "\n")
	}
	if len(r.Prerequisites) > 0 {
		b.WriteString("- **前置条件**：\n")
		for _, p := range r.Prerequisites {
			if p = strings.TrimSpace(p); p != "" {
				b.WriteString("  - " + p + "\n")
			}
		}
	}
	if s := strings.TrimSpace(r.Provenance); s != "" {
		b.WriteString("- **来源/依赖**：" + s + "\n")
	}
	for i, st := range r.Steps {
		b.WriteString("\n")
		head := "**步骤 " + strconv.Itoa(i+1) + "**"
		var meta []string
		if e := strings.TrimSpace(st.Expected); e != "" {
			meta = append(meta, "预期："+e)
		}
		if p := strings.TrimSpace(st.Proves); p != "" {
			meta = append(meta, "证明："+p)
		}
		if len(meta) > 0 {
			head += " — " + strings.Join(meta, "；")
		}
		b.WriteString(head + "\n\n")
		if req := strings.TrimSpace(st.Request); req != "" {
			b.WriteString("```http\n" + req + "\n```\n\n")
		}
		if resp := strings.TrimSpace(st.Response); resp != "" {
			b.WriteString("响应：\n\n```http\n" + resp + "\n```\n\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// NormalizeReproduction trims/validates the raw JSON passed by an agent tool.
// Empty/null/{} returns nil (no recipe). Oversized payloads are clipped at 256 KiB
// to keep findings rows and list payloads bounded.
func NormalizeReproduction(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("{}")) {
		return nil
	}
	if len(trimmed) > 256<<10 {
		trimmed = trimmed[:256<<10]
	}
	var r Reproduction
	if err := json.Unmarshal(trimmed, &r); err != nil {
		return nil
	}
	if r.EntryPoint == "" && len(r.Prerequisites) == 0 && len(r.Steps) == 0 && r.Provenance == "" {
		return nil
	}
	out, err := json.Marshal(r)
	if err != nil {
		return nil
	}
	return out
}

// ParseReproduction unmarshals a stored reproduction JSON blob; ok=false when
// empty or invalid.
func ParseReproduction(raw json.RawMessage) (Reproduction, bool) {
	if len(raw) == 0 {
		return Reproduction{}, false
	}
	var r Reproduction
	if err := json.Unmarshal(raw, &r); err != nil {
		return Reproduction{}, false
	}
	return r, true
}
