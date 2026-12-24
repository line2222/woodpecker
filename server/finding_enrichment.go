package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/woodpecker/db"
	"github.com/Autumn-27/woodpecker/llmusage"
)

const enrichWorkerLane = "enrich"

// enrichJob is the in-memory state of one async AI enrichment run for a finding.
type enrichJob struct {
	Status    string                `json:"status"` // analyzing | done | failed
	Error     string                `json:"error,omitempty"`
	StartedAt time.Time             `json:"started_at"`
	Result    *db.FindingEnrichment `json:"enrichment,omitempty"`
}

func (s *Server) findingForPath(w http.ResponseWriter, r *http.Request) (*db.DBFinding, bool) {
	if s.m == nil || s.m.pg == nil {
		writeErr(w, 503, "数据库不可用")
		return nil, false
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "无效的漏洞 id")
		return nil, false
	}
	f, err := s.m.pg.GetFinding(id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return nil, false
	}
	if f == nil {
		writeErr(w, 404, "finding not found")
		return nil, false
	}
	if !canAccessFinding(currentUser(r.Context()), f) {
		writeErr(w, 403, "无权访问该漏洞")
		return nil, false
	}
	return f, true
}

// GET /api/exploration/findings/{id}/enrichment
func (s *Server) getFindingEnrichment(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	e, err := s.m.pg.GetFindingEnrichment(f.ID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"enrichment": e})
}

// PATCH /api/exploration/findings/{id}/enrichment — manual edit of structured fields.
func (s *Server) patchFindingEnrichment(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	var req struct {
		Name          string          `json:"name"`
		Target        string          `json:"target"`
		Module        string          `json:"module"`
		Severity      string          `json:"severity"`
		CVSSScore     float64         `json:"cvss_score"`
		CVSSVector    string          `json:"cvss_vector"`
		Description   json.RawMessage `json:"description"`
		RiskAnalysis  json.RawMessage `json:"risk_analysis"`
		Remediation   json.RawMessage `json:"remediation"`
		ExploitScript string          `json:"exploit_script"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if err := s.m.pg.UpdateFindingEnrichmentFields(f.ID, strings.TrimSpace(req.Name), strings.TrimSpace(req.Target),
		strings.TrimSpace(req.Module), strings.TrimSpace(req.Severity), strings.TrimSpace(req.CVSSVector),
		req.CVSSScore, req.Description, req.RiskAnalysis, req.Remediation, strings.TrimSpace(req.ExploitScript)); err != nil {
		writeErr(w, 500, "保存失败: "+err.Error())
		return
	}
	e, err := s.m.pg.GetFindingEnrichment(f.ID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"enrichment": e})
}

// POST /api/exploration/findings/{id}/enrich — start or re-attach to an async AI analysis.
func (s *Server) startFindingEnrich(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	profileID := s.enrichProfileID(r)
	if profileID <= 0 {
		writeErr(w, 503, "未配置可用的 LLM 配置，无法进行 AI 分析")
		return
	}
	s.enrichMu.Lock()
	if s.enrichJobs == nil {
		s.enrichJobs = map[int64]*enrichJob{}
	}
	if j := s.enrichJobs[f.ID]; j != nil && j.Status == "analyzing" {
		snap := *j
		s.enrichMu.Unlock()
		writeJSON(w, 202, snap)
		return
	}
	job := &enrichJob{Status: "analyzing", StartedAt: time.Now()}
	s.enrichJobs[f.ID] = job
	snap := *job
	s.enrichMu.Unlock()

	go s.runFindingEnrich(f, profileID)
	writeJSON(w, 202, snap)
}

// GET /api/exploration/findings/{id}/enrich/status — poll the async enrichment.
func (s *Server) findingEnrichStatus(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	s.enrichMu.Lock()
	j := s.enrichJobs[f.ID]
	s.enrichMu.Unlock()
	if j != nil {
		writeJSON(w, 200, *j)
		return
	}
	if saved, _ := s.m.pg.GetFindingEnrichment(f.ID); saved != nil {
		writeJSON(w, 200, enrichJob{Status: "done", Result: saved})
		return
	}
	writeJSON(w, 200, enrichJob{Status: "idle"})
}

// enrichProfileID chooses the LLM profile for AI analysis: ordinary users use their
// administrator-assigned profile; admins use the globally active profile.
func (s *Server) enrichProfileID(r *http.Request) int64 {
	u := currentUser(r.Context())
	if u != nil && !isSuperAdmin(u) && u.LLMProfileID != nil && *u.LLMProfileID > 0 {
		return *u.LLMProfileID
	}
	if s.m != nil && s.m.pg != nil {
		if p, err := s.m.pg.ActiveProfile(); err == nil && p != nil {
			return p.ID
		}
	}
	if u != nil && u.LLMProfileID != nil && *u.LLMProfileID > 0 {
		return *u.LLMProfileID
	}
	return 0
}

type aiFindingEnrichment struct {
	Title         string            `json:"title"`
	Target        string            `json:"target"`
	Module        string            `json:"module"`
	Description   []string          `json:"description"`
	RiskAnalysis  []string          `json:"risk_analysis"`
	Remediation   []string          `json:"remediation"`
	CVSSScore     float64           `json:"cvss_score"`
	CVSSVector    string            `json:"cvss_vector"`
	CVSSMetrics   map[string]string `json:"cvss_metrics"`
	ExploitScript string            `json:"exploit_script"`
}

const enrichSystemPrompt = "你是一名资深渗透测试报告撰写专家。把漏洞原始记录改写为交付级结构化漏洞描述——精炼、专业、就事论事。严格只输出 JSON，不要 markdown 代码块，不要客套话、免责声明或套话。HTTP 请求/命令/响应等原文必须真实保留，不得编造。"

func buildEnrichUserPrompt(f *db.DBFinding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "漏洞类型/原始名称：%s\n", nzStr(f.Name, nzStr(f.VulnClass, "-")))
	fmt.Fprintf(&b, "严重程度：%s\n", nzStr(f.Severity, "-"))
	fmt.Fprintf(&b, "原始摘要：\n%s\n", nzStr(f.Summary, "-"))
	if e := strings.TrimSpace(f.Evidence); e != "" {
		if len(e) > 8000 {
			e = e[:8000] + "…"
		}
		fmt.Fprintf(&b, "\n原始证据/PoC：\n%s\n", e)
	}
	if rp, ok := db.ParseReproduction(f.Reproduction); ok {
		if md := rp.Markdown(); md != "" {
			if len(md) > 12000 {
				md = md[:12000] + "…"
			}
			fmt.Fprintf(&b, "\n已就地记录的结构化复现过程（真实请求/响应，以此为准，不要改写/编造）：\n%s\n", md)
		}
	}
	if rep := strings.TrimSpace(f.Report); rep != "" {
		if len(rep) > 12000 {
			rep = rep[:12000] + "…"
		}
		fmt.Fprintf(&b, "\n已有详细报告（参考但不要臆造）：\n%s\n", rep)
	}
	b.WriteString(`
请输出 JSON：{"title":"规范专业漏洞名称","target":"受影响主机或URL","module":"所属功能模块","description":["2-3句说明这是什么漏洞、出在哪、成因"],"risk_analysis":["2-4条具体危害后果"],"remediation":["2-4条具体可落地修复建议"],"exploit_script":"可直接运行的一键利用脚本全文","cvss_score":0,"cvss_vector":"CVSS 3.1 向量","cvss_metrics":{"AV":"N","AC":"L","PR":"N","UI":"N","S":"U","C":"H","I":"H","A":"H"}}
要求：
1. description/risk_analysis/remediation 依据上方真实证据与复现过程，不得编造证据中没有的内容；不输出 test_process。
2. exploit_script 必须提供【一键利用脚本】全文（Markdown 代码块内不要写，纯脚本正文直接放进字符串）：默认 Python 3 + requests（仅用标准库也可），顶部用 TARGET 变量/命令行参数接收目标地址（默认取上方真实目标），把上方复现步骤中的真实请求/参数/响应校验串成可一键执行的完整流程（含必要登录/取 token/签名），运行后打印关键响应作为成功证据；不要留 TODO/占位符，不要省略接口 URL，不要虚构未验证的接口。脚本注释用目标报告语言。
3. 只输出 JSON。`)
	return b.String()
}

func (s *Server) runFindingEnrich(f *db.DBFinding, profileID int64) {
	fail := func(msg string) {
		s.enrichMu.Lock()
		if j := s.enrichJobs[f.ID]; j != nil {
			j.Status, j.Error = "failed", msg
		}
		s.enrichMu.Unlock()
	}
	defer func() {
		if rec := recover(); rec != nil {
			fail(fmt.Sprintf("AI 分析异常：%v", rec))
		}
	}()
	prov, _, ok := s.providerForProfile(profileID)
	if !ok {
		fail("LLM 配置不可用")
		return
	}
	ctx, cancel := context.WithTimeout(interceptBackgroundCtx(s), 4*time.Minute)
	defer cancel()
	ctx = llmusage.WithWorker(ctx, enrichWorkerLane)
	raw, err := enrichCompletion(ctx, prov, enrichSystemPrompt, buildEnrichUserPrompt(f))
	if err != nil {
		fail("AI 分析失败：" + err.Error())
		return
	}
	raw = cleanModelJSON(raw)
	var out aiFindingEnrichment
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		fail("AI 返回内容不是有效 JSON")
		return
	}
	if strings.TrimSpace(out.Title) == "" && len(out.Description) == 0 {
		fail("AI 分析失败（模型未返回有效内容）")
		return
	}
	marshal := func(v any) json.RawMessage {
		b, _ := json.Marshal(v)
		return b
	}
	row := &db.FindingEnrichment{
		FindingID:     f.ID,
		Name:          strings.TrimSpace(out.Title),
		Target:        strings.TrimSpace(out.Target),
		Module:        strings.TrimSpace(out.Module),
		Severity:      f.Severity,
		CVSSScore:     out.CVSSScore,
		CVSSVector:    strings.TrimSpace(out.CVSSVector),
		CVSSMetrics:   marshal(out.CVSSMetrics),
		Description:   marshal(out.Description),
		RiskAnalysis:  marshal(out.RiskAnalysis),
		Remediation:   marshal(out.Remediation),
		ExploitScript: strings.TrimSpace(out.ExploitScript),
		Source:        "ai",
	}
	if err := s.m.pg.UpsertFindingEnrichment(row); err != nil {
		fail("保存失败: " + err.Error())
		return
	}
	saved, _ := s.m.pg.GetFindingEnrichment(f.ID)
	s.enrichMu.Lock()
	if j := s.enrichJobs[f.ID]; j != nil {
		j.Status, j.Result = "done", saved
	}
	s.enrichMu.Unlock()
}

func interceptBackgroundCtx(s *Server) context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

func enrichCompletion(ctx context.Context, prov llm.Provider, system, user string) (string, error) {
	temp := 0.2
	req := llm.CompletionRequest{
		System:      []string{system},
		Messages:    []llm.Message{llm.UserText(user)},
		MaxTokens:   4096,
		Temperature: &temp,
		Thinking:    "disabled",
	}
	var sb strings.Builder
	for ev, err := range prov.Stream(ctx, req) {
		if err != nil {
			return "", err
		}
		if ev.Type == llm.SETextDelta {
			sb.WriteString(ev.Text)
		}
	}
	if strings.TrimSpace(sb.String()) == "" {
		return "", errors.New("模型未返回内容")
	}
	return sb.String(), nil
}

// cleanModelJSON strips markdown fences / leading-trailing prose around a JSON object.
func cleanModelJSON(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "{"); i >= 0 {
		if j := strings.LastIndex(s, "}"); j > i {
			s = s[i : j+1]
		}
	}
	return s
}

func nzStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
