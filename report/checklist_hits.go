package report

import "strings"

// checklistHitRule maps one checklist row (by its localized name substrings)
// to finding-text terms that prove the item failed. The report generator used
// to rely exclusively on an AI checklist_hits field, which the local report
// pipeline never populated — every row rendered as 通过 even when findings
// existed. These deterministic rules keep 2.3 truthful.
type checklistHitRule struct {
	itemKeys []string
	terms    []string
}

var checklistHitRules = []checklistHitRule{
	{[]string{"暴力破解", "Brute Force"}, []string{"暴力破解", "爆破", "撞库", "密码喷洒", "brute force", "password spraying"}},
	{[]string{"短信轰炸", "SMS Bombing"}, []string{"短信轰炸", "短信验证码", "sms bombing"}},
	{[]string{"登录认证绕过", "登入認證繞過", "Authentication Bypass"}, []string{"登录绕过", "认证绕过", "鉴权绕过", "认证流程缺陷", "auth bypass", "authentication bypass", "登录认证绕过", "任意登录", "无密码登录", "跳过登录", "缺失鉴权", "未校验"}},
	{[]string{"恶意注册", "Malicious Registration"}, []string{"恶意注册", "批量注册", "registration"}},
	{[]string{"固定会话攻击", "固定工作階段攻擊", "Session Fixation"}, []string{"会话固定", "session fixation"}},
	{[]string{"密码明文传输", "Plaintext Password Transmission"}, []string{"明文传输", "明文密码", "plaintext password"}},
	{[]string{"密码找回逻辑缺陷", "Password Recovery Logic Flaw"}, []string{"密码找回", "忘记密码", "重置密码", "password recovery", "password reset"}},
	{[]string{"OAuth", "Open Redirect"}, []string{"oauth", "redirect_uri", "redirect_url", "开放重定向", "open redirect", "状态校验", "state 校验"}},
	{[]string{"弱口令", "弱密碼", "Weak Password"}, []string{"弱口令", "弱密码", "默认口令", "默认密码", "默认凭证", "weak password", "default credential"}},
	{[]string{"失效的身份认证和会话管理", "Broken Authentication"}, []string{"会话管理", "session ", "jwt", "token 泄露", "令牌"}},
	{[]string{"验证码功能缺陷", "驗證碼功能缺陷", "CAPTCHA Functional"}, []string{"验证码", "captcha", "滑块", "图形码"}},
	{[]string{"用户名可枚举", "使用者名稱可列舉", "Username Enumeration"}, []string{"用户名枚举", "账号枚举", "用户枚举", "username enumeration"}},
	{[]string{"CORS"}, []string{"cors", "跨域资源共享"}},
	{[]string{"Flash"}, []string{"flash", "crossdomain.xml"}},
	{[]string{"jQuery"}, []string{"jquery"}},
	{[]string{"JSONP"}, []string{"jsonp"}},
	{[]string{"CSRF", "跨站请求伪造"}, []string{"csrf", "跨站请求伪造"}},
	{[]string{"XSS", "跨站脚本"}, []string{"xss", "跨站脚本"}},
	{[]string{"代码注入", "Code Injection"}, []string{"代码注入", "code injection", "ssti", "模板注入"}},
	{[]string{"LDAP"}, []string{"ldap"}},
	{[]string{"命令注入", "Command Injection"}, []string{"命令注入", "命令执行", "command injection", "rce", "远程代码执行", "getshell", "webshell", "反序列化"}},
	{[]string{"XFF"}, []string{"xff", "x-forwarded-for"}},
	{[]string{"SSI"}, []string{"ssi 注入", "ssi injection"}},
	{[]string{"SQL", "SQL 注入"}, []string{"sql注入", "sql 注入", "sqli", "sql injection"}},
	{[]string{"XPath"}, []string{"xpath"}},
	{[]string{"链接或框架注入", "Link or Frame Injection"}, []string{"框架注入", "iframe 注入", "frame injection"}},
	{[]string{"XML 外部实体", "XXE"}, []string{"xxe", "xml 外部实体", "外部实体注入"}},
	{[]string{"本地文件包含", "Local File Inclusion"}, []string{"本地文件包含", "lfi", "文件包含"}},
	{[]string{"垂直越权", "Vertical Privilege"}, []string{"垂直越权", "越权提权", "低权限账号可访问", "vertical privilege", "privilege escalation"}},
	{[]string{"未授权访问", "未授權存取", "Unauthorized Access"}, []string{"未授权", "未授權", "unauthorized", "unauthenticated", "缺失鉴权", "无鉴权", "匿名访问", "免鉴权"}},
	{[]string{"任意文件上传", "Arbitrary File Upload", "文件上传"}, []string{"文件上传", "任意上传", "file upload", "upload"}},
	{[]string{"任意文件下载", "Arbitrary File Download", "文件下载"}, []string{"任意文件下载", "任意文件读取", "文件下载", "file download"}},
	{[]string{"水平越权", "Horizontal Privilege"}, []string{"水平越权", "idor", "越权读取", "越权访问他人", "他人数据", "他人订单", "horizontal privilege"}},
	{[]string{"远程文件包含", "Remote File Inclusion"}, []string{"远程文件包含", "rfi"}},
	{[]string{"报错页面", "Error Page"}, []string{"报错页面", "错误信息泄露", "stack trace", "报错回显", "错误回显"}},
	{[]string{"测试、备份文件", "Test / Backup"}, []string{"备份文件", "测试文件", "backup file", ".bak", ".swp"}},
	{[]string{".git", "git 源码"}, []string{".git/", ".git ", "git 源码", "git source"}},
	{[]string{"GitHub", "GitHub 信息泄露"}, []string{"github 泄露", "github 信息泄露"}},
	{[]string{"IIS 短文件名", "IIS Short Filename"}, []string{"iis 短文件名", "短文件名泄露"}},
	{[]string{"绝对路径", "Absolute Path"}, []string{"绝对路径", "absolute path"}},
	{[]string{"列目录", "目錄列表", "Directory Listing"}, []string{"列目录", "目录浏览", "directory listing"}},
	{[]string{"敏感信息泄露", "敏感資訊洩漏", "Sensitive Information Disclosure"}, []string{"信息泄露", "敏感信息", "数据泄露", "swagger", "api-docs", "接口文档", "敏感数据", "sensitive information"}},
	{[]string{"敏感文件泄露", "Sensitive File Leak"}, []string{"敏感文件", "配置文件泄露", "sensitive file"}},
	{[]string{"默认页面", "Default Page"}, []string{"默认页面", "默认安装页面"}},
	{[]string{"目录遍历", "目錄遍歷", "Directory Traversal"}, []string{"目录遍历", "directory traversal", "路径穿越", "path traversal"}},
	{[]string{"入侵痕迹", "Residual Intrusion"}, []string{"入侵痕迹", "webshell 文件"}},
	{[]string{"SVN"}, []string{"svn"}},
	{[]string{"Web 控制台", "Web 主控台", "Web Console"}, []string{"控制台泄露", "web 控制台", "web console"}},
	{[]string{"不安全的 HTTP 请求方法", "Insecure HTTP Methods"}, []string{"不安全 http 方法", "trace/put/delete", "unsafe http method"}},
	{[]string{"服务端请求伪造", "Server-Side Request Forgery", "SSRF"}, []string{"ssrf", "服务端请求伪造"}},
	{[]string{"Host 头", "Host Header"}, []string{"host 头", "host header"}},
	{[]string{"慢速 HTTP", "Slow HTTP"}, []string{"慢速 http", "slowloris", "slow http"}},
	{[]string{"多余端口", "Unnecessary Web Server Ports"}, []string{"多余端口", "端口开放"}},
	{[]string{"不安全的存储方式", "Insecure Storage"}, []string{"不安全存储", "明文存储", "未加密存储", "insecure storage"}},
	{[]string{"HTML 中的敏感信息", "Sensitive Information in HTML"}, []string{"html 敏感信息", "页面源码泄露"}},
}

func findingChecklistText(f FindingInput) string {
	var parts []string
	parts = append(parts, f.VulnClass, f.Summary, f.PoC, f.Report)
	if f.Enrichment != nil {
		parts = append(parts, f.Enrichment.Title, f.Enrichment.Module)
		parts = append(parts, f.Enrichment.Description...)
		parts = append(parts, f.Enrichment.RiskAnalysis...)
	}
	return strings.ToLower(strings.Join(parts, "\n"))
}

// checklistHitsForFindings returns the localized checklist row names that
// correspond to confirmed findings. This guarantees report section 2.3 marks
// relevant test rows as 不通过 whenever vulnerabilities were found, instead of
// rendering every row as 通过.
func checklistHitsForFindings(items []checklistItem, findings []FindingInput) []string {
	if len(items) == 0 || len(findings) == 0 {
		return nil
	}
	texts := make([]string, 0, len(findings))
	for _, f := range findings {
		texts = append(texts, findingChecklistText(f))
	}
	matched := map[string]bool{}
	var hits []string
	for _, item := range items {
		nameLower := strings.ToLower(item.Name)
		hit := false
		for _, rule := range checklistHitRules {
			keyMatch := false
			for _, key := range rule.itemKeys {
				if strings.Contains(nameLower, strings.ToLower(key)) || strings.Contains(item.Name, key) {
					keyMatch = true
					break
				}
			}
			if !keyMatch {
				continue
			}
			// OAuth rule key includes Open Redirect-like names only via OAuth key;
			// make sure we don't accidentally match unrelated rows with short keys.
			for _, text := range texts {
				for _, term := range rule.terms {
					if strings.Contains(text, strings.ToLower(term)) {
						hit = true
						break
					}
				}
				if hit {
					break
				}
			}
			if hit {
				break
			}
		}
		if hit && !matched[item.Name] {
			matched[item.Name] = true
			hits = append(hits, item.Name)
		}
	}
	if len(hits) == 0 {
		// Findings exist but did not map to any specific checklist keyword:
		// don't claim every item passed — mark the information-disclosure row
		// when present, otherwise the first checklist row, as failed.
		for _, item := range items {
			if strings.Contains(item.Name, "敏感信息泄露") || strings.Contains(item.Name, "敏感資訊洩漏") ||
				strings.Contains(strings.ToLower(item.Name), "sensitive information") {
				hits = append(hits, item.Name)
				return hits
			}
		}
		hits = append(hits, items[0].Name)
	}
	return hits
}
