package report

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestGenerateDocxSmoke(t *testing.T) {
	if !PythonAvailable() {
		t.Skip("python3 + python-docx unavailable")
	}
	in := &GenInput{
		CompanyName: "Woodpecker 安全团队",
		ClientName:  "测试客户",
		ProjectName: "演示项目",
		Locale:      "zh-CN",
		Findings: []FindingInput{{
			NodeID:    1,
			VulnClass: "越权访问",
			Severity:  "high",
			Summary:   "未授权接口可读取其他用户数据",
			PoC:       "GET /api/user/2 HTTP/1.1",
			CreatedAt: time.Now(),
			Reproduction: json.RawMessage(`{"entry_point":"GET /api/user/2","prerequisites":["普通用户会话"],"steps":[{"request":"GET /api/user/2 HTTP/1.1","response":"HTTP/1.1 200 OK {\"id\":2}","expected":"返回 403","proves":"可读取他人数据"}],"provenance":"意图 #1"}`),
			Enrichment: &Enrichment{
				Title:        "越权访问他人用户信息",
				Target:       "example.com",
				Module:       "用户中心",
				Description:  []string{"接口缺少对象归属校验，可越权读取其他用户信息。"},
				RiskAnalysis: []string{"攻击者可批量获取其他用户敏感数据。"},
				Remediation:  []string{"在查询前校验当前用户与目标对象归属关系。"},
				CVSSScore:    7.5,
				CVSSVector:   "AV:N/AC:L/PR:L/UI:N/S:U/C:H/I:N/A:N",
			},
		}},
		AssetCounts: map[string]int{"domain": 1, "endpoint": 2},
	}
	dir := t.TempDir()
	out, err := GenerateDocx(context.Background(), nil, in, dir, "smoke")
	if err != nil {
		t.Fatalf("GenerateDocx: %v", err)
	}
	fi, err := os.Stat(out)
	if err != nil {
		t.Fatalf("stat output: %v", err)
	}
	if fi.Size() < 1000 {
		t.Fatalf("docx too small: %d", fi.Size())
	}
}
