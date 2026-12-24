package db

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// FindingEnrichment is the structured AI-generated / human-edited overlay on a
// finding row (keyed by standalone findings.id). The raw findings fields are never
// mutated by enrichment; it is a report / management layer.
type FindingEnrichment struct {
	FindingID     int64           `json:"finding_id,string"`
	Name          string          `json:"name"`
	Target        string          `json:"target"`
	Module        string          `json:"module"`
	Severity      string          `json:"severity"`
	CVSSScore     float64         `json:"cvss_score"`
	CVSSVector    string          `json:"cvss_vector"`
	CVSSMetrics   json.RawMessage `json:"cvss_metrics"`
	Description   json.RawMessage `json:"description"`
	RiskAnalysis  json.RawMessage `json:"risk_analysis"`
	Remediation   json.RawMessage `json:"remediation"`
	ExploitScript string          `json:"exploit_script"`
	Source        string          `json:"source"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

func rawOrRaw(r json.RawMessage, def string) string {
	if len(strings.TrimSpace(string(r))) == 0 {
		return def
	}
	return string(r)
}

func strOrDef(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

const feSelect = `SELECT finding_id, name, target, module, severity, cvss_score, cvss_vector,
	cvss_metrics::text, description::text, risk_analysis::text, remediation::text, exploit_script,
	source, created_at, updated_at FROM finding_enrichment`

func scanFindingEnrichment(sc interface{ Scan(...any) error }) (*FindingEnrichment, error) {
	e := &FindingEnrichment{}
	var metrics, desc, risk, rem string
	if err := sc.Scan(&e.FindingID, &e.Name, &e.Target, &e.Module, &e.Severity,
		&e.CVSSScore, &e.CVSSVector, &metrics, &desc, &risk, &rem, &e.ExploitScript,
		&e.Source, &e.CreatedAt, &e.UpdatedAt); err != nil {
		return nil, err
	}
	e.CVSSMetrics = json.RawMessage(metrics)
	e.Description = json.RawMessage(desc)
	e.RiskAnalysis = json.RawMessage(risk)
	e.Remediation = json.RawMessage(rem)
	return e, nil
}

// GetFindingEnrichment returns the enrichment for a finding, or (nil, nil) when absent.
func (d *DB) GetFindingEnrichment(findingID int64) (*FindingEnrichment, error) {
	e, err := scanFindingEnrichment(d.QueryRow(feSelect+" WHERE finding_id=$1", findingID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return e, err
}

// UpsertFindingEnrichment inserts or replaces the AI/human enrichment for a finding.
func (d *DB) UpsertFindingEnrichment(e *FindingEnrichment) error {
	_, err := d.Exec(`INSERT INTO finding_enrichment
		(finding_id, name, target, module, severity, cvss_score, cvss_vector,
		 cvss_metrics, description, risk_analysis, remediation, exploit_script, source, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb,$10::jsonb,$11::jsonb,$12,$13,now())
		ON CONFLICT (finding_id) DO UPDATE SET
			name=EXCLUDED.name, target=EXCLUDED.target, module=EXCLUDED.module,
			severity=EXCLUDED.severity, cvss_score=EXCLUDED.cvss_score,
			cvss_vector=EXCLUDED.cvss_vector, cvss_metrics=EXCLUDED.cvss_metrics,
			description=EXCLUDED.description, risk_analysis=EXCLUDED.risk_analysis,
			remediation=EXCLUDED.remediation, exploit_script=EXCLUDED.exploit_script,
			source=EXCLUDED.source, updated_at=now()`,
		e.FindingID, e.Name, e.Target, e.Module, e.Severity, e.CVSSScore, e.CVSSVector,
		rawOrRaw(e.CVSSMetrics, "{}"), rawOrRaw(e.Description, "[]"),
		rawOrRaw(e.RiskAnalysis, "[]"), rawOrRaw(e.Remediation, "[]"), e.ExploitScript, strOrDef(e.Source, "ai"))
	return err
}

// UpdateFindingEnrichmentFields patches human-editable fields; empty strings preserve
// the existing value (partial update) while creating the row if absent.
func (d *DB) UpdateFindingEnrichmentFields(findingID int64, name, target, module, severity, cvssVector string, cvssScore float64, description, risk, remediation json.RawMessage, exploitScript string) error {
	desc, riskS, rem := rawOrRaw(description, "[]"), rawOrRaw(risk, "[]"), rawOrRaw(remediation, "[]")
	_, err := d.Exec(`INSERT INTO finding_enrichment
		(finding_id, name, target, module, severity, cvss_score, cvss_vector,
		 cvss_metrics, description, risk_analysis, remediation, exploit_script, source, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'{}'::jsonb,$8::jsonb,$9::jsonb,$10::jsonb,$11,'manual',now())
		ON CONFLICT (finding_id) DO UPDATE SET
			name = COALESCE(NULLIF($2, ''), finding_enrichment.name),
			target = COALESCE(NULLIF($3, ''), finding_enrichment.target),
			module = COALESCE(NULLIF($4, ''), finding_enrichment.module),
			severity = COALESCE(NULLIF($5, ''), finding_enrichment.severity),
			cvss_score = CASE WHEN $6::real > 0 THEN $6::real ELSE finding_enrichment.cvss_score END,
			cvss_vector = COALESCE(NULLIF($7, ''), finding_enrichment.cvss_vector),
			description = CASE WHEN $8::text = '[]' THEN finding_enrichment.description ELSE $8::jsonb END,
			risk_analysis = CASE WHEN $9::text = '[]' THEN finding_enrichment.risk_analysis ELSE $9::jsonb END,
			remediation = CASE WHEN $10::text = '[]' THEN finding_enrichment.remediation ELSE $10::jsonb END,
			exploit_script = COALESCE(NULLIF($11, ''), finding_enrichment.exploit_script),
			source='manual', updated_at=now()`,
		findingID, name, target, module, severity, cvssScore, cvssVector, desc, riskS, rem, exploitScript)
	return err
}
