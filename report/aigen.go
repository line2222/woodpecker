package report

import (
	"context"

	"github.com/Autumn-27/woodpecker/db"
)

// Enrichment is the per-finding structured narrative used by the report pipeline.
// In Woodpecker it is normally preloaded from the persisted finding_enrichment
// table (see server.buildReportInput); AI generation inside the report package is
// optional and kept as a no-op fallback here so the deterministic skeleton and
// fallback prose still produce a complete deliverable when no LLM is available.
type Enrichment struct {
	Title         string            `json:"title"`
	Target        string            `json:"target"`
	Description   []string          `json:"description"`
	Module        string            `json:"module"`
	TestProcess   []procBlock       `json:"test_process"`
	RiskAnalysis  []string          `json:"risk_analysis"`
	Remediation   []string          `json:"remediation"`
	CVSSScore     float64           `json:"cvss_score"`
	CVSSVector    string            `json:"cvss_vector"`
	CVSSMetrics   map[string]string `json:"cvss_metrics"`
	ExploitScript string            `json:"exploit_script"`
}

type reportLevelOut struct {
	Background            []string `json:"background"`
	ServiceResult         string   `json:"service_result"`
	RemediationConclusion string   `json:"remediation_conclusion"`
	ChecklistHits         []string `json:"checklist_hits"`
}

// aiReportLevel is the optional AI-written report-level narrative hook. It
// returns an empty struct so BuildDoc uses its deterministic fallback prose.
// Per-finding narrative comes from finding_enrichment (server preloads it).
func aiReportLevel(ctx context.Context, pg *db.DB, in *GenInput, sk *skillContent) reportLevelOut {
	return reportLevelOut{}
}
