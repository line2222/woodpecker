package report

// Fallbacks for report sections that used to depend entirely on AI enrichment:
// URL / 风险分析 / 修复建议. When enrichment is missing (or a section is empty)
// we first reuse the finding's own detailed report Markdown (reporter output),
// then fall back to deterministic, keyword-aware prose so the Word/Markdown
// report never ships blank required sections.

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

var (
	reportURLRe   = regexp.MustCompile(`https?://[^\s"'<>）)\]，。；;]+`)
	reportNumRe   = regexp.MustCompile(`^\d+[.、)]\s*`)
	reportStripRe = regexp.MustCompile("[`*]")
)

func cleanExtractedURL(u string) string {
	u = strings.TrimSpace(u)
	u = strings.TrimRight(u, ".,;:)]}）】。，；：")
	return u
}

// extractURLFromText returns the first http(s) URL in free text.
func extractURLFromText(text string) string {
	if m := reportURLRe.FindString(text); m != "" {
		return cleanExtractedURL(m)
	}
	return ""
}

// extractMarkdownSection pulls the body lines of the first matching `## heading`
// section out of a finding report. Bullet markers and basic markdown emphasis
// are stripped; fenced code blocks and tables are skipped.
func extractMarkdownSection(md string, headings ...string) []string {
	if strings.TrimSpace(md) == "" {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	active := false
	inFence := false
	var out []string
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			continue
		}
		if strings.HasPrefix(line, "## ") {
			if active {
				break
			}
			title := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			for _, h := range headings {
				if strings.Contains(title, h) {
					active = true
					break
				}
			}
			continue
		}
		if !active || inFence || line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "|") || strings.HasPrefix(line, ">") {
			continue
		}
		text := line
		if strings.HasPrefix(text, "- ") || strings.HasPrefix(text, "* ") {
			text = strings.TrimSpace(text[2:])
		} else if m := reportNumRe.FindString(text); m != "" {
			text = strings.TrimSpace(strings.TrimPrefix(text, m))
		}
		text = strings.TrimSpace(reportStripRe.ReplaceAllString(text, ""))
		if text == "" || text == "—" || text == "-" {
			continue
		}
		out = append(out, text)
	}
	return out
}

// vulnProfileText flattens the fields we inspect for keyword heuristics.
func vulnProfileText(f FindingInput, enr Enrichment) string {
	return strings.ToLower(strings.Join([]string{
		enr.Title, f.VulnClass, f.Summary, f.PoC,
	}, " "))
}

func containsAnyFold(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// fallbackRiskAnalysis deterministically describes the risk when enrichment +
// finding report provide nothing usable.
func fallbackRiskAnalysis(loc string, f FindingInput, enr Enrichment) []string {
	text := vulnProfileText(f, enr)
	sev := strings.ToLower(strings.TrimSpace(f.Severity))
	target := strings.TrimSpace(nz(f.Target, nz(enr.Target, f.URL)))

	var out []string
	if sev == "critical" || sev == "high" || strings.Contains(sev, "严重") || strings.Contains(sev, "高危") {
		out = append(out, pick(loc,
			"该漏洞定级为高危/严重，一旦被利用会直接危及目标业务系统与数据安全。",
			"該漏洞定級為高危/嚴重，一旦被利用會直接危及目標業務系統與資料安全。",
			"This vulnerability is rated high/critical; successful exploitation directly threatens the target system and data."))
	} else {
		out = append(out, pick(loc,
			"该漏洞可能导致目标业务信息泄露、权限被滥用或接口被恶意调用。",
			"該漏洞可能導致目標業務資訊洩露、權限被濫用或介面被惡意呼叫。",
			"This vulnerability may lead to information disclosure, privilege abuse or malicious use of the affected interface."))
	}

	impact := pick(loc,
		"可能导致敏感数据泄露或未授权操作，进而影响业务数据的机密性与完整性。",
		"可能導致敏感資料洩露或未授權操作，進而影響業務資料的機密性與完整性。",
		"It may cause sensitive data disclosure or unauthorized operations, affecting data confidentiality and integrity.")
	switch {
	case containsAnyFold(text, "注入", "sql", "sqli", "命令执行", "rce", "代码执行"):
		impact = pick(loc,
			"攻击者可利用该漏洞读取或篡改数据库/系统数据，严重时可能导致服务器被控制。",
			"攻擊者可利用該漏洞讀取或竄改資料庫/系統資料，嚴重時可能導致伺服器被控制。",
			"Attackers may read or tamper with database/system data, potentially leading to server compromise.")
	case containsAnyFold(text, "未授权", "越权", "鉴权", "权限", "idor", "越權", "未授權"):
		impact = pick(loc,
			"未授权或低权限用户可访问本不应可见/可写的业务接口与敏感数据，造成越权读取或篡改。",
			"未授權或低權限使用者可存取本不應可見/可寫的業務介面與敏感資料，造成越權讀取或竄改。",
			"Unauthenticated or low-privilege users can access or modify business interfaces and sensitive data they should not reach.")
	case containsAnyFold(text, "信息泄露", "泄露", "swagger", "api-docs", "敏感信息", "越权暴露"):
		impact = pick(loc,
			"内部接口、配置或敏感信息暴露，攻击者可据此扩大攻击面并进一步利用其他接口。",
			"內部介面、設定或敏感資訊暴露，攻擊者可據此擴大攻擊面並進一步利用其他介面。",
			"Exposure of internal interfaces, configuration or sensitive data helps attackers expand the attack surface and exploit further interfaces.")
	case containsAnyFold(text, "oauth", "redirect", "重定向", "state", "回调", "sso", "登录"):
		impact = pick(loc,
			"可被用于绕过认证流程、劫持登录会话或窃取授权令牌，导致账号被接管。",
			"可被用於繞過認證流程、劫持登入工作階段或竊取授權權杖，導致帳號被接管。",
			"It can bypass authentication, hijack sessions or steal authorization tokens, leading to account takeover.")
	case containsAnyFold(text, "验证码", "captcha", "锁定", "限流", "弱口令", "默认口令", "爆破"):
		impact = pick(loc,
			"缺少有效的服务端校验与限流，攻击者可反复尝试登录或爆破账号，增加凭证泄露风险。",
			"缺少有效的伺服器端校驗與限流，攻擊者可反覆嘗試登入或爆破帳號，增加憑證洩露風險。",
			"Missing server-side validation or rate limiting lets attackers repeatedly attempt logins or brute-force accounts.")
	case containsAnyFold(text, "xss", "跨站脚本"):
		impact = pick(loc,
			"可在受害者浏览器中执行恶意脚本，窃取会话 Cookie、令牌或实施钓鱼。",
			"可在受害者瀏覽器中執行惡意腳本，竊取工作階段 Cookie、權杖或實施釣魚。",
			"Malicious scripts can run in victims' browsers to steal session cookies/tokens or enable phishing.")
	case containsAnyFold(text, "上传", "upload", "文件上传"):
		impact = pick(loc,
			"可能被上传恶意文件并进一步利用，导致文件写入甚至代码执行。",
			"可能被上傳惡意檔案並進一步利用，導致檔案寫入甚至程式碼執行。",
			"It may allow uploading malicious files, leading to arbitrary file write or code execution.")
	case containsAnyFold(text, "ssrf", "服务端请求伪造"):
		impact = pick(loc,
			"可被用于探测或访问内网服务与云元数据，扩大内网攻击面。",
			"可被用於探測或存取內網服務與雲端中繼資料，擴大內網攻擊面。",
			"It can be used to probe or access internal services and cloud metadata, expanding the internal attack surface.")
	}
	out = append(out, impact)
	if target != "" {
		out = append(out, pick(loc,
			"影响范围：目标 "+target+" 上对应的业务接口与数据。",
			"影響範圍：目標 "+target+" 上對應的業務介面與資料。",
			"Scope: the affected business interfaces and data on "+target+"."))
	}
	return out
}

// fallbackRemediation deterministically suggests fixes when enrichment +
// finding report provide nothing usable.
func fallbackRemediation(loc string, f FindingInput, enr Enrichment) []string {
	text := vulnProfileText(f, enr)
	var out []string
	switch {
	case containsAnyFold(text, "未授权", "鉴权", "权限", "越权", "idor", "未授權", "越權"):
		out = append(out, pick(loc,
			"为相关接口及同前缀路由补齐统一鉴权，默认拒绝匿名访问；将免鉴权白名单收敛到最小必要路径并定期审计。",
			"為相關介面及同前綴路由補齊統一鑑權，預設拒絕匿名存取；將免鑑權白名單收斂到最小必要路徑並定期審計。",
			"Enforce unified authentication on the affected interfaces and sibling routes, deny anonymous access by default, and keep the auth allowlist minimal and audited."))
	case containsAnyFold(text, "swagger", "api-docs", "openapi", "接口文档", "信息泄露", "泄露"):
		out = append(out, pick(loc,
			"生产环境关闭 Swagger/OpenAPI 文档端点（或限制为内网/管理员访问），并排查同源接口是否还存在其他未授权信息暴露。",
			"生產環境關閉 Swagger/OpenAPI 文件端點（或限制為內網/管理員存取），並排查同源介面是否還存在其他未授權資訊暴露。",
			"Disable Swagger/OpenAPI documentation endpoints in production (or restrict them to internal/admin access) and audit sibling endpoints for other unauthenticated exposure."))
	case containsAnyFold(text, "验证码", "captcha", "滑块", "登录", "锁定", "限流"):
		out = append(out, pick(loc,
			"服务端强制校验验证码（一次性、带时效并绑定会话），同时对登录失败实施账号/IP 维度限流与锁定策略。",
			"伺服器端強制校驗驗證碼（一次性、具時效並綁定工作階段），同時對登入失敗實施帳號/IP 維度限流與鎖定策略。",
			"Validate captchas server-side (single-use, expiring, session-bound) and enforce per-account/IP rate limiting and lockout on failed logins."))
	case containsAnyFold(text, "oauth", "redirect_uri", "redirect_url", "state", "回调", "重定向"):
		out = append(out, pick(loc,
			"对 redirect_uri/callback 实施精确白名单校验，强制校验并绑定 state/nonce，禁止开放重定向与跨站令牌传递。",
			"對 redirect_uri/callback 實施精確白名單校驗，強制校驗並綁定 state/nonce，禁止開放重定向與跨站權杖傳遞。",
			"Enforce strict redirect_uri/callback allowlists and mandatory state/nonce binding to prevent open redirect and cross-site token leakage."))
	case containsAnyFold(text, "注入", "sql", "sqli", "command", "命令执行"):
		out = append(out, pick(loc,
			"使用参数化查询/预编译语句并对输入做白名单校验，遵循最小权限原则收敛数据库与系统命令权限。",
			"使用參數化查詢/預編譯語句並對輸入做白名單校驗，遵循最小權限原則收斂資料庫與系統命令權限。",
			"Use parameterized queries/prepared statements, validate inputs with allowlists, and apply least privilege to database and command execution."))
	case containsAnyFold(text, "xss", "跨站脚本"):
		out = append(out, pick(loc,
			"对输出按上下文进行编码，启用 CSP，并对富文本输入使用白名单过滤器。",
			"對輸出依上下文進行編碼，啟用 CSP，並對富文字輸入使用白名單過濾器。",
			"Apply context-aware output encoding, enable CSP, and use allowlist sanitization for rich-text input."))
	case containsAnyFold(text, "上传", "upload"):
		out = append(out, pick(loc,
			"限制上传类型/大小与内容校验，随机重命名文件并存放在不可执行目录，禁止内网路径穿越。",
			"限制上傳類型/大小與內容校驗，隨機重新命名檔案並存放在不可執行目錄，禁止內網路徑穿越。",
			"Restrict upload type/size and validate content, store randomized filenames in a non-executable directory, and block path traversal."))
	case containsAnyFold(text, "ssrf", "服务端请求伪造"):
		out = append(out, pick(loc,
			"对目标地址做白名单校验，禁止访问内网与云元数据地址，并限制重定向。",
			"對目標位址做白名單校驗，禁止存取內網與雲端中繼資料位址，並限制重定向。",
			"Implement URL allowlisting, block internal/cloud-metadata targets, and disable unsafe redirects."))
	case containsAnyFold(text, "弱口令", "默认口令", "口令", "爆破", "credential"):
		out = append(out, pick(loc,
			"移除默认/弱口令并强制复杂度与定期更换，启用多因素认证；对异常登录行为增加告警与封禁。",
			"移除預設/弱口令並強制複雜度與定期更換，啟用多因素認證；對異常登入行為增加告警與封禁。",
			"Remove default/weak credentials, enforce strong passwords and MFA, and add alerting/lockout for anomalous logins."))
	default:
		out = append(out, pick(loc,
			"确认并修复该漏洞的根因（补齐鉴权、输入校验或配置收敛），避免仅在前端做限制。",
			"確認並修復該漏洞的根因（補齊鑑權、輸入校驗或設定收斂），避免僅在前端做限制。",
			"Fix the root cause (authentication, input validation or configuration hardening) rather than relying on client-side controls."))
	}
	out = append(out, pick(loc,
		"对同类接口与组件做横向排查，修复后安排复测以确认漏洞闭环。",
		"對同類介面與元件做橫向排查，修復後安排複測以確認漏洞閉環。",
		"Sweep sibling interfaces/components for the same root cause and retest after remediation to confirm closure."))
	return out
}

// nonBlankLines drops empty / whitespace-only entries from a line list.
func nonBlankLines(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

// urlFallbackFromFinding extracts an evidence URL from the structured
// reproduction, finding report or summary/PoC when the server did not supply one.
func urlFallbackFromFinding(f FindingInput) string {
	if len(f.Reproduction) > 0 {
		var rp Reproduction
		if json.Unmarshal(f.Reproduction, &rp) == nil {
			if u := extractURLFromText(rp.EntryPoint); u != "" {
				return u
			}
			for _, st := range rp.Steps {
				if u := extractURLFromText(st.Request); u != "" {
					return u
				}
			}
		}
	}
	if u := extractURLFromText(f.Report); u != "" {
		return u
	}
	if u := extractURLFromText(f.Summary); u != "" {
		return u
	}
	return extractURLFromText(f.PoC)
}

// hostFromURL returns host[:port] for a URL, or the trimmed input if unparsable.
func hostFromURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	if u, err := url.Parse("https://" + raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}
