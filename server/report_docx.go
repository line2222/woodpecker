package server

// Human-grade .docx report: async pipeline (AI narrative + python-docx) layered
// on top of the existing Markdown quick-view. POST /generate kicks off generation,
// GET /status polls, GET /download serves the finished file. All per-task, in-memory.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/line2222/woodpecker/db"
	"github.com/line2222/woodpecker/report"
)

type reportJob struct {
	Status    string    `json:"status"` // generating | done | failed
	Filename  string    `json:"filename,omitempty"`
	Error     string    `json:"error,omitempty"`
	StartedAt time.Time `json:"started_at"`
	path      string    // absolute path (not serialized)
}

// POST /api/report/generate?task=&company=&client=&title= — start async docx build.
func (s *Server) generateReport(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no active task")
		return
	}
	s.reportMu.Lock()
	if j := s.reportJobs[t.ID]; j != nil && j.Status == "generating" {
		snap := *j // copy under lock; the goroutine mutates *j concurrently
		s.reportMu.Unlock()
		writeJSON(w, 200, snap)
		return
	}
	job := &reportJob{Status: "generating", StartedAt: time.Now()}
	s.reportJobs[t.ID] = job
	snap := *job
	s.reportMu.Unlock()

	in := s.buildReportInput(t, r.URL.Query())
	taskID := t.ID
	taskDesc := t.Description
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format"))) // ""/docx | md
	go func() {
		// A panic in the builder must not leave the job stuck in "generating" forever.
		defer func() {
			if rec := recover(); rec != nil {
				s.reportMu.Lock()
				job.Status = "failed"
				job.Error = fmt.Sprintf("报告生成异常：%v", rec)
				s.reportMu.Unlock()
			}
		}()
		var outPath string
		var err error
		if format == "md" || format == "markdown" {
			outPath, err = report.GenerateMarkdownFile(s.ctx, s.m.pg, in, filepath.Join(s.m.dir, "reports"), taskID)
		} else {
			outPath, err = report.GenerateDocx(s.ctx, s.m.pg, in, filepath.Join(s.m.dir, "reports"), taskID)
		}
		s.reportMu.Lock()
		if err != nil {
			job.Status = "failed"
			job.Error = err.Error()
			s.reportMu.Unlock()
			return
		}
		job.Status = "done"
		job.path = outPath
		job.Filename = filepath.Base(outPath)
		s.reportMu.Unlock()
		// persist to the reports list (report management page)
		var size int64
		if fi, e := os.Stat(outPath); e == nil {
			size = fi.Size()
		}
		tid, _ := strconv.ParseInt(taskID, 10, 64)
		_, _ = s.m.pg.AddReport(tid, taskDesc, filepath.Base(outPath), outPath, size, in.CompanyName)
	}()
	writeJSON(w, 202, snap)
}

// GET /api/report/status?task= — poll async generation state.
func (s *Server) reportStatus(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no active task")
		return
	}
	s.reportMu.Lock()
	job := s.reportJobs[t.ID]
	if job == nil {
		s.reportMu.Unlock()
		writeJSON(w, 200, map[string]any{"status": "idle"})
		return
	}
	snap := *job // copy under lock; the goroutine may be mutating *job
	s.reportMu.Unlock()
	writeJSON(w, 200, snap)
}

// GET /api/report/download?task= — stream the finished .docx.
func (s *Server) downloadReport(w http.ResponseWriter, r *http.Request) {
	t := s.m.ResolveTask(r.URL.Query().Get("task"))
	if t == nil {
		writeErr(w, 404, "no active task")
		return
	}
	s.reportMu.Lock()
	job := s.reportJobs[t.ID]
	var status, path, filename string
	if job != nil {
		status, path, filename = job.Status, job.path, job.Filename
	}
	s.reportMu.Unlock()
	if job == nil || status != "done" || path == "" {
		writeErr(w, 404, "报告尚未生成")
		return
	}
	w.Header().Set("Content-Type", reportContentType(path))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	http.ServeFile(w, r, path)
}

// reportContentType 按扩展名给出报告下载的 MIME（支持 .docx / .md / .zip[MD 交付包]）。
func reportContentType(path string) string {
	switch {
	case strings.HasSuffix(strings.ToLower(path), ".zip"):
		return "application/zip"
	case strings.HasSuffix(strings.ToLower(path), ".md"):
		return "text/markdown; charset=utf-8"
	default:
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
}

// buildReportInput flattens the task's confirmed findings + global asset counts
// into the report input, with optional query overrides for the cover metadata.
func (s *Server) buildReportInput(t *Task, q map[string][]string) *report.GenInput {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
		return ""
	}
	// Optional named template: preset cover/org metadata + default language.
	var tmpl *db.ReportTemplate
	if tid, _ := strconv.ParseInt(get("template_id"), 10, 64); tid > 0 {
		tmpl, _ = s.m.pg.GetReportTemplate(tid)
	}
	locale := get("locale") // "" | zh-CN | zh-TW | en-US
	if locale == "" && tmpl != nil {
		locale = tmpl.Locale
	}
	// Only reuse the persisted (Chinese) enrichment for zh-CN reports; for zh-TW/
	// en-US we regenerate per-finding so the whole report is in the target language.
	reuseEnrichment := locale == "" || strings.EqualFold(locale, "zh-CN")
	// Optional subset: ?finding_ids=12,15,18 selects specific findings (node IDs).
	idFilter := parseInt64Set(get("finding_ids"))

	nodes, _ := t.Store.ListByKind(db.KindFinding, 500)
	findings := make([]report.FindingInput, 0, len(nodes))
	for _, n := range nodes {
		fid, _ := s.m.pg.FindingIDByNodeID(n.ID)
		if idFilter != nil && (fid == 0 || !idFilter[fid]) {
			continue
		}
		var p struct {
			VulnClass string `json:"vulnclass"`
			Name      string `json:"name"`
			Severity  string `json:"severity"`
			Summary   string `json:"summary"`
			Evidence  struct {
				PoC string `json:"poc"`
			} `json:"evidence"`
			Reproduction json.RawMessage `json:"reproduction"`
		}
		_ = json.Unmarshal(n.Payload, &p)
		fdb, _ := s.m.pg.GetFinding(fid)
		var assets []*db.Asset
		if fdb != nil && len(fdb.AssetIDs) > 0 {
			if as := s.m.Assets(); as != nil {
				assets, _ = as.GetByIDs(fdb.AssetIDs)
			}
		}
		target, exactURL := deriveFindingLocation(p.Summary, p.Evidence.PoC, p.Reproduction, fdb, assets)
		fi := report.FindingInput{
			NodeID:    fid,
			VulnClass: p.VulnClass, Severity: p.Severity, Summary: p.Summary,
			PoC: p.Evidence.PoC, CreatedAt: n.CreatedAt,
			Reproduction: p.Reproduction,
			Target:       target, URL: exactURL,
		}
		if fdb != nil {
			fi.Report = fdb.Report
		}
		if p.Name != "" {
			fi.VulnClass = p.Name
		}
		if enr, _ := s.m.pg.GetFindingEnrichment(fid); enr != nil {
			if reuseEnrichment {
				fi.Enrichment = reportEnrichmentFromDB(enr)
			}
			if strings.TrimSpace(enr.Severity) != "" {
				fi.Severity = enr.Severity
			}
		}
		findings = append(findings, fi)
	}
	counts := map[string]int{}
	if a := s.m.Assets(); a != nil {
		if c, err := a.CountsByType(); err == nil {
			counts = c
		}
	}
	// 项目名(封面/标题)用【短任务名】，绝不用整段描述——否则用户把目标系统清单写进
	// 描述时会被灌进封面"项目名称"、撑爆封面(整段描述当标题会很乱)。完整描述另经 Scope 喂 AI。
	project := defaultStrSrv(t.Name, "渗透测试项目")
	if len([]rune(project)) > 40 { // 名称异常长(误填清单)→ 回退,别撑爆封面
		project = "渗透测试项目"
	}

	// Resolve org-level cover metadata. Precedence: explicit query param >
	// selected template > singleton report settings > built-in default.
	rs, _ := s.m.pg.GetReportSettings()
	var personnel []report.PersonInput
	companyName, companyEn, cvss, logoRel := "", "", "3.1", ""
	if rs != nil {
		_ = json.Unmarshal(rs.Personnel, &personnel)
		companyName, companyEn = rs.CompanyName, rs.CompanyNameEn
		cvss = defaultStrSrv(rs.CVSSVersion, "3.1")
		logoRel = rs.LogoPath
	}
	if tmpl != nil {
		if strings.TrimSpace(tmpl.CompanyName) != "" {
			companyName = tmpl.CompanyName
		}
		if strings.TrimSpace(tmpl.CompanyNameEn) != "" {
			companyEn = tmpl.CompanyNameEn
		}
		cvss = defaultStrSrv(tmpl.CVSSVersion, cvss)
		if strings.TrimSpace(tmpl.LogoPath) != "" {
			logoRel = tmpl.LogoPath
		}
		var tp []report.PersonInput
		if json.Unmarshal(tmpl.Personnel, &tp) == nil && len(tp) > 0 {
			personnel = tp
		}
	}
	logoPath := ""
	if strings.TrimSpace(logoRel) != "" {
		logoPath = filepath.Join(s.m.dir, logoRel) // stored relative → absolute for python
	}
	return &report.GenInput{
		CompanyName:   defaultStrSrv(get("company"), companyName),
		CompanyNameEn: companyEn,
		ClientName:    get("client"),
		ProjectName:   defaultStrSrv(get("project"), project),
		Scope:         strings.TrimSpace(t.Description), // 完整目标系统清单/范围→喂 AI 叙述,不上封面

		ReportTitle: get("title"), // empty → BuildDoc applies locale-aware "<project> <报告词>"
		Version:     defaultStrSrv(get("version"), "V1.0"),
		Locale:      defaultStrSrv(locale, "zh-CN"),
		CVSSVersion: cvss,
		LogoPath:    logoPath,
		Personnel:   personnel,
		Findings:    findings,
		AssetCounts: counts,
		SkillDir:    s.skillDir,
		DataDir:     s.m.dir, // 用于客户报告脱敏内部 scratch 路径
	}
}

func defaultStrSrv(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

// parseInt64Set parses "12,15,18" into a set. Returns nil when empty so callers
// treat "no filter" as "all findings".
func parseInt64Set(csv string) map[int64]bool {
	csv = strings.TrimSpace(csv)
	if csv == "" {
		return nil
	}
	set := map[int64]bool{}
	for _, p := range strings.Split(csv, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil {
			set[id] = true
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

func reportEnrichmentFromDB(e *db.FindingEnrichment) *report.Enrichment {
	if e == nil {
		return nil
	}
	var desc, risk, rem []string
	_ = json.Unmarshal(e.Description, &desc)
	_ = json.Unmarshal(e.RiskAnalysis, &risk)
	_ = json.Unmarshal(e.Remediation, &rem)
	metrics := map[string]string{}
	_ = json.Unmarshal(e.CVSSMetrics, &metrics)
	return &report.Enrichment{
		Title: e.Name, Target: e.Target, Module: e.Module,
		Description: desc, RiskAnalysis: risk, Remediation: rem,
		ExploitScript: e.ExploitScript,
		CVSSScore:     e.CVSSScore, CVSSVector: e.CVSSVector, CVSSMetrics: metrics,
	}
}

var reportFindingURLRe = regexp.MustCompile(`https?://[^\s"'<>）)\]，。；;]+`)

func cleanFindingURL(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimRight(raw, ".,;:)]}）】。，；：")
	return raw
}

// assetWebURL returns the most specific web URL an asset represents.
func assetWebURL(a *db.Asset) string {
	if a == nil {
		return ""
	}
	if strings.TrimSpace(a.URL) != "" {
		return cleanFindingURL(a.URL)
	}
	host := strings.TrimSpace(a.Domain)
	if host == "" {
		host = strings.TrimSpace(a.IP)
	}
	if host == "" {
		return ""
	}
	scheme := "https"
	if a.Port != nil && *a.Port != 0 && *a.Port != 80 && *a.Port != 443 {
		host = fmt.Sprintf("%s:%d", host, *a.Port)
		scheme = "http"
	}
	return scheme + "://" + host
}

// deriveFindingLocation resolves the finding's target host and exact URL from
// (in order): structured reproduction entry_point, matching linked asset URL,
// URLs mentioned in report/summary/evidence, any linked asset URL, then host.
func deriveFindingLocation(summary, poc string, reproRaw json.RawMessage, fdb *db.DBFinding, assets []*db.Asset) (target, exactURL string) {
	var entryPoint string
	if rp, ok := db.ParseReproduction(reproRaw); ok {
		entryPoint = strings.TrimSpace(rp.EntryPoint)
	}
	hay := strings.ToLower(strings.Join([]string{entryPoint, summary, poc}, " "))
	if fdb != nil && strings.TrimSpace(fdb.Report) != "" {
		hay += strings.ToLower(fdb.Report)
	}

	findURL := func(s string) string {
		if m := reportFindingURLRe.FindString(s); m != "" {
			return cleanFindingURL(m)
		}
		return ""
	}

	// 1. exact URL in structured entry_point
	if u := findURL(entryPoint); u != "" {
		exactURL = u
	}

	assetURLs := make([]string, 0, len(assets))
	for _, a := range assets {
		if u := assetWebURL(a); u != "" {
			assetURLs = append(assetURLs, u)
		}
	}
	// 2. asset URL whose path is referenced by the finding evidence/summary
	if exactURL == "" {
		for _, u := range assetURLs {
			if parsed, err := url.Parse(u); err == nil {
				p := strings.ToLower(strings.TrimSpace(parsed.Path))
				if p != "" && p != "/" && strings.Contains(hay, p) {
					exactURL = u
					break
				}
			}
		}
	}
	// 3. URL mentioned in report / summary / evidence
	if exactURL == "" {
		if fdb != nil {
			exactURL = findURL(fdb.Report)
		}
		if exactURL == "" {
			exactURL = findURL(summary)
		}
		if exactURL == "" {
			exactURL = findURL(poc)
		}
	}
	// 4. combine entry_point path with a linked host when possible
	if exactURL == "" && entryPoint != "" && len(assetURLs) > 0 {
		if f := strings.Fields(entryPoint); len(f) > 0 {
			path := f[len(f)-1]
			if strings.HasPrefix(path, "/") {
				if base, err := url.Parse(assetURLs[0]); err == nil && base.Scheme != "" && base.Host != "" {
					exactURL = base.Scheme + "://" + base.Host + path
				}
			}
		}
	}
	// 5. first linked asset URL (prefer endpoint/service assets)
	if exactURL == "" {
		for _, a := range assets {
			if a != nil && (a.Type == "endpoint" || a.Type == "service") {
				if u := assetWebURL(a); u != "" {
					exactURL = u
					break
				}
			}
		}
	}
	if exactURL == "" && len(assetURLs) > 0 {
		exactURL = assetURLs[0]
	}
	// target host: explicit URL host > first asset domain/ip > raw URL
	if exactURL != "" {
		if parsed, err := url.Parse(exactURL); err == nil && parsed.Host != "" {
			target = parsed.Host
		} else {
			target = exactURL
		}
	}
	if target == "" {
		for _, a := range assets {
			if a == nil {
				continue
			}
			if strings.TrimSpace(a.Domain) != "" {
				target = strings.TrimSpace(a.Domain)
				break
			}
			if strings.TrimSpace(a.IP) != "" {
				target = strings.TrimSpace(a.IP)
				break
			}
		}
	}
	return target, exactURL
}
