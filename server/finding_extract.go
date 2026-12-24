package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Autumn-27/woodpecker/db"
)

// POST /api/tasks/{id}/extract-findings — back-fill confirmed findings that the
// agents described in their synthesis/transcript but never recorded via report_finding.
func (s *Server) extractFindings(w http.ResponseWriter, r *http.Request) {
	t, ok := s.m.Task(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	if u := currentUser(r.Context()); u != nil && !isSuperAdmin(u) && !taskVisible(u, t) {
		writeErr(w, 403, "无权访问该任务")
		return
	}
	transcript := s.m.pg.ExplorationSynthesis(t.Store.ID(), 48000)
	if strings.TrimSpace(transcript) == "" {
		writeErr(w, 400, "该任务暂无可分析的会话记录")
		return
	}
	// Include facts recorded in the exploration graph (exposures may never have been
	// promoted to findings).
	if facts, ferr := t.Store.ListByKind(db.KindFact, 200); ferr == nil && len(facts) > 0 {
		var fb strings.Builder
		fb.WriteString("\n\n【探索图已记录的事实（可能含未升级为发现的暴露/攻击面）】\n")
		for _, n := range facts {
			var p struct {
				Summary string `json:"summary"`
				Detail  string `json:"detail"`
			}
			_ = json.Unmarshal(n.Payload, &p)
			sm := strings.TrimSpace(p.Summary)
			if sm == "" {
				continue
			}
			fb.WriteString("- " + sm)
			if d := strings.TrimSpace(p.Detail); d != "" {
				if rr := []rune(d); len(rr) > 200 {
					d = string(rr[:200])
				}
				fb.WriteString("：" + d)
			}
			fb.WriteString("\n")
		}
		transcript += fb.String()
	}

	existingNodes, _ := t.Store.ListByKind(db.KindFinding, 500)
	labels := make([]string, 0, len(existingNodes))
	existingKeys := make([]string, 0, len(existingNodes))
	for _, n := range existingNodes {
		var p struct {
			VulnClass string `json:"vulnclass"`
			Name      string `json:"name"`
			Summary   string `json:"summary"`
		}
		_ = json.Unmarshal(n.Payload, &p)
		label := strings.TrimSpace(p.Name + " / " + p.VulnClass + " — " + p.Summary)
		labels = append(labels, label)
		existingKeys = append(existingKeys, normalizeVuln(p.Name+p.VulnClass+p.Summary))
	}

	profileID := s.enrichProfileID(r)
	if profileID <= 0 {
		writeErr(w, 503, "未配置可用的 LLM 配置，无法补录")
		return
	}
	prov, _, okProv := s.providerForProfile(profileID)
	if !okProv {
		writeErr(w, 503, "LLM 配置不可用")
		return
	}
	ctx, cancel := context.WithTimeout(interceptBackgroundCtx(s), 4*time.Minute)
	defer cancel()
	sys := "你是授权渗透测试任务的漏洞归档助手。只从给定的会话转录/事实中提取【已经真实确认但尚未登记】的漏洞；不得把版本匹配、猜测、未验证的嫌疑当成漏洞。严格只输出 JSON，不要 markdown。"
	var ub strings.Builder
	ub.WriteString("已有漏洞（不要重复）：\n")
	if len(labels) == 0 {
		ub.WriteString("（无）\n")
	} else {
		for _, l := range labels {
			ub.WriteString("- " + l + "\n")
		}
	}
	ub.WriteString("\n任务会话转录与已记录事实：\n")
	ub.WriteString(transcript)
	ub.WriteString(`

请输出 JSON：{"findings":[{"vulnclass":"漏洞类别","name":"漏洞名称","severity":"critical|high|medium|low","summary":"摘要","evidence":"证据/PoC 文本","reproduction":{"entry_point":"","prerequisites":[],"steps":[{"request":"","response":"","expected":"","proves":""}],"provenance":""}}]}
只保留确实已确认且不在已有列表中的漏洞；没有则返回 {"findings":[]}。只输出 JSON。`)
	raw, err := enrichCompletion(ctx, prov, sys, ub.String())
	if err != nil {
		writeErr(w, 502, "AI 提取失败："+err.Error())
		return
	}
	raw = cleanModelJSON(raw)
	var out struct {
		Findings []struct {
			VulnClass    string          `json:"vulnclass"`
			Name         string          `json:"name"`
			Severity     string          `json:"severity"`
			Summary      string          `json:"summary"`
			Evidence     string          `json:"evidence"`
			Reproduction json.RawMessage `json:"reproduction"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		writeErr(w, 502, "AI 返回内容不是有效 JSON")
		return
	}
	taskID, _ := parseTaskID(t.ID)
	begin := s.m.pg.ExplorationBeginNode(t.Store.ID())
	created := 0
	for _, e := range out.Findings {
		if strings.TrimSpace(e.Summary) == "" && strings.TrimSpace(e.VulnClass) == "" && strings.TrimSpace(e.Name) == "" {
			continue
		}
		key := normalizeVuln(e.Name + e.VulnClass + e.Summary)
		if containsSimilar(existingKeys, key) {
			continue
		}
		sev := normalizeSeverityKeepCritical(e.Severity)
		rec, rerr := t.Store.RecordFinding(context.Background(), db.RecordFindingInput{
			TaskID: taskID, ExplorationID: t.Store.ID(), IntentID: 0,
			VulnClass: e.VulnClass, Name: e.Name, Severity: sev, Summary: e.Summary,
			Evidence: e.Evidence, Worker: "补录", Reproduction: e.Reproduction,
		})
		if rerr != nil {
			continue
		}
		if begin > 0 {
			_ = t.Store.Link(begin, db.RelYields, rec.NodeID)
		}
		existingKeys = append(existingKeys, key)
		created++
	}
	writeJSON(w, 200, map[string]any{"extracted": len(out.Findings), "created": created})
}

func normalizeSeverityKeepCritical(s string) string {
	ls := strings.ToLower(strings.TrimSpace(s))
	switch {
	case strings.Contains(ls, "critical") || strings.Contains(s, "严重"):
		return "critical"
	case strings.Contains(ls, "high") || strings.Contains(s, "高危") || s == "高":
		return "high"
	case strings.Contains(ls, "low") || strings.Contains(s, "低危") || s == "低" || strings.Contains(ls, "info") || strings.Contains(s, "信息"):
		return "low"
	default:
		return "medium"
	}
}

func normalizeVuln(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func containsSimilar(existing []string, key string) bool {
	if key == "" {
		return false
	}
	for _, e := range existing {
		if e == "" {
			continue
		}
		if strings.Contains(e, key) || strings.Contains(key, e) {
			return true
		}
		const n = 12
		rk, re := []rune(key), []rune(e)
		if len(rk) >= n && len(re) >= n && string(rk[:n]) == string(re[:n]) {
			return true
		}
	}
	return false
}
