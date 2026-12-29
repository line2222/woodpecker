package report

import (
	"strings"
	"testing"
)

func TestAssembleVulnFillsURLRiskRemediationFromFindingReport(t *testing.T) {
	md := `# 漏洞报告

## 概述
未授权写接口

## 影响与危害

- 匿名攻击者可任意污染业务数据。
- 同时泄露内部类名与方法签名。

## 修复建议

1. 为该接口补齐统一鉴权并由默认拒绝匿名访问。
2. 收敛免鉴权白名单并定期审计。
`
	f := FindingInput{
		VulnClass: "未授权访问",
		Severity:  "high",
		Summary:   "POST /api/recordAdd 缺鉴权",
		PoC:       "POST https://smartdata.example.com/api/recordAdd",
		Target:    "smartdata.example.com",
		URL:       "https://smartdata.example.com/api/recordAdd",
		Report:    md,
	}
	d := assembleVuln("zh-CN", f, Enrichment{}, "1.1", "", nil)
	if d.URL != "https://smartdata.example.com/api/recordAdd" {
		t.Fatalf("URL=%q", d.URL)
	}
	if len(d.RiskAnalysis) == 0 || !strings.Contains(d.RiskAnalysis[0], "污染业务数据") {
		t.Fatalf("risk_analysis=%v", d.RiskAnalysis)
	}
	if len(d.Remediation) == 0 || !strings.Contains(d.Remediation[0], "统一鉴权") {
		t.Fatalf("remediation=%v", d.Remediation)
	}
}

func TestAssembleVulnFallsBackWithoutEnrichmentOrReport(t *testing.T) {
	f := FindingInput{
		VulnClass: "SQL 注入",
		Severity:  "high",
		Summary:   "搜索接口存在 SQL 注入，可读取数据库数据",
		PoC:       "GET https://target.example.com/search?q=1' => HTTP/1.1 200 OK",
		Target:    "target.example.com",
		URL:       "https://target.example.com/search?q=1",
	}
	d := assembleVuln("zh-CN", f, Enrichment{}, "1.2", "", nil)
	if len(d.RiskAnalysis) == 0 || len(d.Remediation) == 0 {
		t.Fatalf("fallback empty: risk=%v remediation=%v", d.RiskAnalysis, d.Remediation)
	}
	if !strings.Contains(strings.Join(d.Remediation, " "), "参数化") {
		t.Fatalf("SQLi remediation should mention parameterized query: %v", d.Remediation)
	}
}

func TestURLExtractionAndSectionHelper(t *testing.T) {
	if got := extractURLFromText("请求 https://a.example.com/x?y=1。"); got != "https://a.example.com/x?y=1" {
		t.Fatalf("extractURLFromText=%q", got)
	}
	lines := extractMarkdownSection("## 影响与危害\n- 风险一\n- 风险二\n## 修复建议\n- 修复一\n", "影响与危害")
	if len(lines) != 2 || lines[0] != "风险一" || lines[1] != "风险二" {
		t.Fatalf("extractMarkdownSection=%v", lines)
	}
	if host := hostFromURL("https://x.example.com:8443/a/b"); host != "x.example.com:8443" {
		t.Fatalf("hostFromURL=%q", host)
	}
}
