package report

import "testing"

func TestChecklistHitsForFindings(t *testing.T) {
	items := checklist("zh-CN")
	findings := []FindingInput{
		{VulnClass: "未授权访问", Summary: "接口未授权访问"},
		{VulnClass: "信息泄露", Summary: "Swagger 未授权暴露接口文档"},
		{VulnClass: "认证流程缺陷 / 开放重定向（OAuth）", Summary: "OAuth redirect_url 未校验"},
		{VulnClass: "验证码服务端未校验", Summary: "登录验证码可绕过"},
	}
	hits := checklistHitsForFindings(items, findings)
	want := map[string]bool{
		"未授权访问":      false,
		"敏感信息泄露":     false,
		"OAuth 认证缺陷": false,
		"验证码功能缺陷":    false,
	}
	for _, h := range hits {
		if _, ok := want[h]; ok {
			want[h] = true
		}
	}
	for name, ok := range want {
		if !ok {
			t.Fatalf("missing hit %q in %v", name, hits)
		}
	}
	rows := buildChecklist(items, hits)
	failed := 0
	for _, row := range rows {
		if row.Result == "fail" {
			failed++
		}
	}
	if failed < 4 {
		t.Fatalf("expected >=4 failed checklist rows, got %d", failed)
	}
}

func TestChecklistHitsUnknownFindingStillFailsOne(t *testing.T) {
	items := checklist("zh-CN")
	hits := checklistHitsForFindings(items, []FindingInput{{VulnClass: "自定义业务问题", Summary: "特殊逻辑问题"}})
	if len(hits) == 0 {
		t.Fatal("no checklist row marked failed despite findings")
	}
	if len(checklistHitsForFindings(items, nil)) != 0 {
		t.Fatal("no findings should not produce hits")
	}
}
