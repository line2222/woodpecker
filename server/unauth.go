package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/line2222/woodpecker/db"
	"github.com/line2222/woodpecker/useragent"
)

// 未授权识别：对已登记的 HTTP 页面（service）和接口（endpoint）发起一次不带
// Cookie / Authorization 的探测，把"无需登录即可拿到业务内容"的资产打上
// extra.unauth 标记，供资产页的「未授权接口 / 未授权页面」视图使用。
//
// 只发 GET/HEAD，绝不对 POST/PUT/PATCH/DELETE 发包，避免识别动作本身产生写副作用。
const (
	unauthScanMaxAssets    = 300
	unauthScanWorkers      = 6
	unauthProbeTimeout     = 10 * time.Second
	unauthBodyLimit        = 256 << 10
	unauthRenderTimeout    = 15 * time.Second
	unauthRenderMaxBytes   = 8 << 20
	unauthRenderMaxPerScan = 8
	unauthRenderWorkers    = 2
)

type unauthScanRequest struct {
	TaskID int64   `json:"task_id"`
	IDs    []int64 `json:"ids"`
	Kind   string  `json:"kind"` // endpoint / page / 空=全部
	Limit  int     `json:"limit"`
	Offset int     `json:"offset"`
}

type unauthProbeResult struct {
	Kind         string `json:"kind"`
	Unauthorized bool   `json:"unauthorized"`
	Confidence   string `json:"confidence,omitempty"` // high = 已确认；suspected = 疑似（前端渲染，需人工确认）
	StatusCode   int    `json:"status_code"`
	ContentType  string `json:"content_type,omitempty"`
	Evidence     string `json:"evidence,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// GET /api/assets/unauth?kind=endpoint|page&task_id=&limit=&offset=
func (s *Server) listUnauthAssets(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	if as == nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	q := r.URL.Query()
	kind := strings.ToLower(strings.TrimSpace(q.Get("kind")))
	if kind != "page" {
		kind = "endpoint"
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if limit <= 0 {
		limit = defaultAssetPageSize
	} else if limit > maxAssetPageSize {
		limit = maxAssetPageSize
	}
	if offset < 0 {
		offset = 0
	}
	taskID, _ := strconv.ParseInt(q.Get("task_id"), 10, 64)

	total, err := as.CountUnauth(kind, taskID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	assets := []*db.Asset{}
	if offset < total {
		assets, err = as.QueryUnauth(kind, taskID, limit, offset)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	writeJSON(w, 200, map[string]any{
		"count":  len(assets),
		"total":  total,
		"assets": assets,
	})
}

// POST /api/assets/unauth/scan — 对候选 HTTP 页面/接口做一次无凭据探测。
func (s *Server) scanUnauth(w http.ResponseWriter, r *http.Request) {
	as := s.assetStore()
	if as == nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	var req unauthScanRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid JSON: "+err.Error())
		return
	}
	if req.Limit <= 0 || req.Limit > unauthScanMaxAssets {
		req.Limit = unauthScanMaxAssets
	}
	if req.Offset < 0 {
		req.Offset = 0
	}
	// Fetch one extra row to tell whether another page of candidates remains.
	candidates, err := as.UnauthCandidates(req.TaskID, req.IDs, req.Limit+1, req.Offset)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	hasMore := len(candidates) > req.Limit
	if hasMore {
		candidates = candidates[:req.Limit]
	}
	nextOffset := req.Offset + len(candidates)
	kindFilter := strings.ToLower(strings.TrimSpace(req.Kind))
	if kindFilter == "endpoint" || kindFilter == "page" {
		filtered := candidates[:0]
		for _, c := range candidates {
			want := "page"
			if c.Type == "endpoint" {
				want = "endpoint"
			}
			if want == kindFilter {
				filtered = append(filtered, c)
			}
		}
		candidates = filtered
	}

	client := newUnauthClient(s.m.ProxyAddr())
	budget := &renderBudget{left: unauthRenderMaxPerScan}
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		scanned   int
		skipped   int
		endpoint  int
		page      int
		suspected int
		errs      []string
	)
	sem := make(chan struct{}, unauthScanWorkers)
	for _, c := range candidates {
		c := c
		kind := "page"
		if c.Type == "endpoint" {
			kind = "endpoint"
			// 只读探测：写方法一律跳过，避免识别动作改变线上数据。
			switch strings.ToUpper(c.Method) {
			case "", "GET", "HEAD", "OPTIONS":
			default:
				mu.Lock()
				skipped++
				mu.Unlock()
				continue
			}
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()

			res := probeUnauth(client, c, kind)
			// SPA 壳仅凭 HTML 判断不了是否登录；有可用浏览器时真正渲染一次：
			// 登录页/空壳剔除，渲染出业务正文的升级为确认。
			if res.Unauthorized && kind == "page" && res.Confidence == "suspected" && budget.take() {
				switch verdict, ev := verifyRenderedPage(c.URL); verdict {
				case "login":
					res.Unauthorized = false
					res.Reason = "rendered login page"
				case "empty":
					res.Unauthorized = false
					res.Reason = "rendered empty page"
				case "content":
					res.Confidence = "high"
					res.Evidence = ev
				}
			}
			mu.Lock()
			scanned++
			if res.Unauthorized {
				if kind == "endpoint" {
					endpoint++
				} else {
					page++
					if res.Confidence == "suspected" {
						suspected++
					}
				}
			}
			mu.Unlock()

			if res.Unauthorized {
				payload := map[string]any{
					"kind":         kind,
					"confidence":   res.Confidence,
					"status_code":  res.StatusCode,
					"content_type": res.ContentType,
					"evidence":     res.Evidence,
					"method":       probeMethod(c, kind),
					"checked_at":   time.Now().UTC().Format(time.RFC3339),
				}
				if err := as.SetUnauthResult(c.ID, payload); err != nil {
					mu.Lock()
					if len(errs) < 5 {
						errs = append(errs, err.Error())
					}
					mu.Unlock()
				}
			} else if err := as.ClearUnauthResult(c.ID); err != nil {
				mu.Lock()
				if len(errs) < 5 {
					errs = append(errs, err.Error())
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	writeJSON(w, 200, map[string]any{
		"scanned":               scanned,
		"skipped":               skipped,
		"unauth_endpoint":       endpoint,
		"unauth_page":           page,
		"unauth_page_suspected": suspected,
		"errors":                errs,
		"offset":                req.Offset,
		"next_offset":           nextOffset,
		"has_more":              hasMore,
	})
}

// renderBudget caps how many suspected pages get a full headless-browser check
// per scan, so a large asset set cannot turn one scan into minutes of Chrome.
type renderBudget struct {
	mu   sync.Mutex
	left int
}

func (b *renderBudget) take() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.left <= 0 {
		return false
	}
	b.left--
	return true
}

var (
	headlessBrowserOnce sync.Once
	headlessBrowserPath string
	unauthRenderSem     = make(chan struct{}, unauthRenderWorkers)
)

// headlessBrowser locates a local Chromium/Chrome used to render SPA shells that
// cannot be judged from raw HTML alone.
func headlessBrowser() string {
	headlessBrowserOnce.Do(func() {
		if p := strings.TrimSpace(os.Getenv("WOODPECKER_HEADLESS_BROWSER")); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				headlessBrowserPath = p
				return
			}
			if found, err := exec.LookPath(p); err == nil {
				headlessBrowserPath = found
				return
			}
		}
		for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"} {
			if p, err := exec.LookPath(name); err == nil {
				headlessBrowserPath = p
				return
			}
		}
		// Docker 镜像里的 Playwright Chromium 不在 PATH 上。
		if home, err := os.UserHomeDir(); err == nil {
			if matches, _ := filepath.Glob(filepath.Join(home, ".cache/ms-playwright/chromium-*/chrome-linux/chrome")); len(matches) > 0 {
				headlessBrowserPath = matches[len(matches)-1]
				return
			}
		}
		for _, p := range []string{
			"/mnt/c/Program Files/Google/Chrome/Application/chrome.exe",
			"/mnt/c/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
		} {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				headlessBrowserPath = p
				return
			}
		}
	})
	return headlessBrowserPath
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() >= b.max {
		return len(p), nil
	}
	remain := b.max - b.buf.Len()
	if len(p) > remain {
		_, _ = b.buf.Write(p[:remain])
	} else {
		_, _ = b.buf.Write(p)
	}
	return len(p), nil
}

// renderPageDOM runs a headless browser with --dump-dom and returns the rendered DOM.
func renderPageDOM(rawURL string) (string, bool) {
	browser := headlessBrowser()
	if browser == "" {
		return "", false
	}
	unauthRenderSem <- struct{}{}
	defer func() { <-unauthRenderSem }()

	dir, err := os.MkdirTemp("", "wpk-unauth-render-")
	if err != nil {
		return "", false
	}
	defer os.RemoveAll(dir)
	profile := dir
	if strings.HasPrefix(browser, "/mnt/") {
		// Windows Chrome cannot see a WSL /tmp path; keep its profile in Windows temp.
		profile = `C:\Windows\Temp\wpk-render-` + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	ctx, cancel := context.WithTimeout(context.Background(), unauthRenderTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser,
		"--headless=new",
		"--disable-gpu",
		"--no-sandbox",
		"--disable-dev-shm-usage",
		"--hide-scrollbars",
		"--mute-audio",
		"--virtual-time-budget=8000",
		"--user-data-dir="+profile,
		"--dump-dom",
		rawURL,
	)
	out := &limitedBuffer{max: unauthRenderMaxBytes}
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	_ = cmd.Run() // timeout / non-zero exit still often leaves usable partial DOM
	if out.buf.Len() == 0 {
		return "", false
	}
	return out.buf.String(), true
}

// verifyRenderedPage renders a suspected SPA page and decides whether it is
// actually a login shell, a page with real rendered content, or still empty.
func verifyRenderedPage(rawURL string) (string, string) {
	dom, ok := renderPageDOM(rawURL)
	if !ok {
		return "unrendered", ""
	}
	text := visibleText([]byte(dom))
	if renderedLooksLogin(dom, text) {
		return "login", ""
	}
	if utf8.RuneCountInString(text) >= 20 {
		return "content", truncateRunes(collapseSpace(text), 140)
	}
	return "empty", ""
}

var reRenderedLoginText = regexp.MustCompile(`(?i)(请先?登录|用户名|密码|登录密码|账号登录|欢迎回来|sign\s*in|log\s*in|login)`)

func renderedLooksLogin(dom, text string) bool {
	lowDOM := strings.ToLower(dom)
	if strings.Contains(lowDOM, `type="password"`) ||
		strings.Contains(lowDOM, "login-container") ||
		strings.Contains(lowDOM, "login-box") ||
		strings.Contains(lowDOM, "login-form") {
		return true
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "登录") || strings.HasPrefix(trimmed, "登陆") {
		return true
	}
	return reRenderedLoginText.MatchString(text)
}

func newUnauthClient(proxy string) *http.Client {
	tr := &http.Transport{
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, // 目标常见自签/代理重签，识别探测不校验证书
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: unauthProbeTimeout,
	}
	if strings.TrimSpace(proxy) != "" {
		if pu, err := url.Parse(proxy); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{
		Transport: tr,
		Timeout:   unauthProbeTimeout,
		// 不跟随跳转：302 → 登录页 本身就是"受保护"的证据。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func probeMethod(c *db.UnauthCandidate, kind string) string {
	if kind == "page" {
		return "GET"
	}
	m := strings.ToUpper(strings.TrimSpace(c.Method))
	if m == "" || m == "HEAD" || m == "OPTIONS" {
		return "GET"
	}
	return m
}

func probeUnauth(client *http.Client, c *db.UnauthCandidate, kind string) unauthProbeResult {
	method := probeMethod(c, kind)
	req, err := http.NewRequest(method, c.URL, nil)
	if err != nil {
		return unauthProbeResult{Kind: kind, Reason: "bad url"}
	}
	req.Header.Set("User-Agent", useragent.Get())
	req.Header.Set("Accept", "text/html,application/json,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return unauthProbeResult{Kind: kind, Reason: "request failed"}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, unauthBodyLimit))
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	res := unauthProbeResult{Kind: kind, StatusCode: resp.StatusCode, ContentType: ct}
	if kind == "page" {
		res.Unauthorized, res.Evidence, res.Confidence = classifyUnauthPage(c.URL, resp.StatusCode, ct, body)
	} else {
		res.Unauthorized, res.Evidence = classifyUnauthEndpoint(c.URL, resp.StatusCode, ct, body)
		if res.Unauthorized {
			res.Confidence = "high"
		}
	}
	if !res.Unauthorized && res.Evidence == "" {
		res.Reason = "no unauthorized signal"
	}
	return res
}

var (
	reAuthPath   = regexp.MustCompile(`(?i)/(login|logout|signin|sign-in|signout|sign-out|captcha|kaptcha|imagecode|verifycode|verificationcode|smscode|sendcode|register|signup|forgot|reset)(/|$|\.)`)
	rePublicPath = regexp.MustCompile(`(?i)(application-configuration|applicationconfiguration|/health(z)?|/readyz|/livez|/metrics)(/|$|\.)`)
	reLoginText  = regexp.MustCompile(`(?i)(请先登录|请重新登录|登录已过期|登录超时|登录状态.*(失效|过期)|未登录|未授权|认证失败|无权限访问|not\s*log(ged)?\s*in|notlogin|please\s+(log|sign)\s*in|session\s*[_\s-]?invalid|invalid\s*[_\s-]?session|session\s+(expired|timeout)|invalid\s*[_\s-]?token|token\s*[_\s-]?(invalid|expired)|令牌.*(不合法|无效|过期)|login\s*[_\s-]?required|auth\s*[_\s-]?required|unauthorized|access\s+denied)`)
	reLoginPage  = regexp.MustCompile(`(?i)(登录|登陆|signin|sign-in|log\s*in|login|统一认证|单点登录|sso)`)
	reErrorMsg   = regexp.MustCompile(`(?i)(系统异常|服务异常|服务器异常|异常|错误|失败|不合法|无效|非法|禁止|系统繁忙|请联系管理员|服务不可用|error|fail|invalid|forbidden|denied)`)
	rePrivPath   = regexp.MustCompile(`(?i)(admin|manage|manager|console|dashboard|system|backend|user|member|account|order|bill|finance|config|setting|upload|download|export|report|log|monitor|internal|staff|oa|crm|erp|org|dept|role|permission|menu|data)`)
	rePrivTitle  = regexp.MustCompile(`(?i)(管理|后台|控制台|系统|用户|订单|账号|权限|配置|报表|监控|数据|成员|组织|部门|admin|manage|console|dashboard|user|order|report)`)
	reTitleTag   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	// 登录壳特征：SPA 登录页常在 HTML 外壳里就引用 login/sso/accessToken/jsencrypt 等，
	// 这类页面不应当算"未授权页面"。
	rePageLoginShell = regexp.MustCompile(`(?i)(\blogin\b|\bsignin\b|sign-in|\bsso\b|oauth|access[_-]?token|jsencrypt|type=["']?password|密码)`)
	reScriptBlock    = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	reStyleBlock     = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	reHTMLTag        = regexp.MustCompile(`(?s)<[^>]*>`)
)

// classifyUnauthPage 判断一个 HTTP 页面是否在未登录状态下暴露出"受限页面"。
// 返回值第三项：high（服务端已渲染业务正文，确认）/ suspected（前端 SPA 壳，
// 需 JS 渲染后才知道是否跳登录，列为疑似）。
func classifyUnauthPage(rawURL string, status int, ct string, body []byte) (bool, string, string) {
	if status < 200 || status >= 300 {
		return false, "", ""
	}
	if !isHTMLBody(ct, body) || len(body) < 256 {
		return false, "", ""
	}
	u, _ := url.Parse(rawURL)
	path := "/"
	if u != nil && u.Path != "" {
		path = u.Path
	}
	if reAuthPath.MatchString(path) {
		return false, "", ""
	}
	title := titleOf(body)
	if isLoginLike(title, body) {
		return false, "", ""
	}
	// 只把"看起来是受限业务页"的页面算作未授权/疑似页面，避免把企业官网首页当洞。
	if !rePrivPath.MatchString(path) && !rePrivTitle.MatchString(title) {
		return false, "", ""
	}
	ev := title
	if ev == "" {
		ev = path
	}
	// 前端 SPA 壳（外壳里出现 login/sso/accessToken 等）或纯 iframe 页，服务端
	// 拿不到业务正文，无法自动证明；列为疑似，交给人工打开确认。
	if rePageLoginShell.Match(body) {
		return true, ev + "（登录壳/前端渲染，需人工确认）", "suspected"
	}
	if visibleTextLen(body) < 20 {
		return true, ev + "（前端渲染/iframe，需人工确认）", "suspected"
	}
	return true, ev, "high"
}

// classifyUnauthEndpoint 判断接口是否在未登录状态下返回了业务数据。
func classifyUnauthEndpoint(rawURL string, status int, ct string, body []byte) (bool, string) {
	if status < 200 || status >= 300 {
		return false, ""
	}
	u, _ := url.Parse(rawURL)
	path := "/"
	if u != nil && u.Path != "" {
		path = u.Path
	}
	if reAuthPath.MatchString(path) {
		return false, ""
	}
	// ABP 等框架默认公开的配置/健康检查口，不应当按未授权接口算。
	if rePublicPath.MatchString(path) {
		return false, ""
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return false, ""
	}
	title := titleOf(body)
	if isLoginLike(title, body) {
		return false, ""
	}
	if jsonBodyLooksLikeAuthError(trimmed) || jsonBodyLooksLikeError(trimmed) {
		return false, ""
	}
	isJSON := strings.Contains(ct, "json") || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
	isXML := strings.Contains(ct, "xml") || strings.HasPrefix(trimmed, "<?xml") || strings.HasPrefix(strings.ToLower(trimmed), "<soap")
	if !isJSON && !isXML {
		return false, ""
	}
	ev := collapseSpace(trimmed)
	if len([]rune(ev)) > 140 {
		ev = string([]rune(ev)[:140]) + "…"
	}
	return true, ev
}

func isHTMLBody(ct string, body []byte) bool {
	if strings.Contains(ct, "html") {
		return true
	}
	head := strings.ToLower(strings.TrimSpace(string(body[:minInt(len(body), 256)])))
	return strings.HasPrefix(head, "<!doctype") || strings.HasPrefix(head, "<html")
}

func isLoginLike(title string, body []byte) bool {
	if reLoginPage.MatchString(title) {
		return true
	}
	lower := strings.ToLower(string(body))
	if strings.Contains(lower, `type="password"`) || strings.Contains(lower, `type='password'`) ||
		strings.Contains(lower, `type=password`) {
		return true
	}
	return reLoginText.MatchString(lower)
}

func jsonBodyLooksLikeAuthError(body string) bool {
	if !strings.HasPrefix(body, "{") {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return false
	}
	for _, k := range []string{"code", "status", "status_code", "statusCode", "httpStatus", "http_status"} {
		v, ok := m[k]
		if !ok {
			continue
		}
		switch x := v.(type) {
		case float64:
			if int(x) == 401 || int(x) == 403 {
				return true
			}
		case string:
			if x == "401" || x == "403" {
				return true
			}
		}
	}
	for _, k := range []string{"msg", "message", "error", "errmsg"} {
		if s, ok := m[k].(string); ok && reLoginText.MatchString(s) {
			return true
		}
	}
	return false
}

// jsonBodyLooksLikeError 过滤"接口本身报错"的 JSON，避免把 200 + code:500 当成未授权。
func jsonBodyLooksLikeError(body string) bool {
	if !strings.HasPrefix(body, "{") {
		return false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return false
	}
	if ok, v := m["success"].(bool); ok && !v {
		return true
	}
	msgError := false
	for _, k := range []string{"msg", "message", "error", "errmsg", "msgCode"} {
		if s, ok := m[k].(string); ok && reErrorMsg.MatchString(s) {
			msgError = true
			break
		}
	}
	if msgError {
		return true
	}
	dataPresent := false
	if d, ok := m["data"]; ok && d != nil {
		dataPresent = true
	}
	for _, k := range []string{"code", "status", "status_code", "statusCode", "httpStatus", "http_status"} {
		v, ok := m[k]
		if !ok {
			continue
		}
		switch x := v.(type) {
		case float64:
			if int(x) >= 400 && !dataPresent {
				return true
			}
		case string:
			if n, err := strconv.Atoi(x); err == nil && n >= 400 && !dataPresent {
				return true
			}
		}
	}
	return false
}

func titleOf(body []byte) string {
	m := reTitleTag.FindSubmatch(body)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(string(m[1])))
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// visibleTextLen counts the visible text runes after stripping scripts/styles/tags.
// SPA 壳、纯 iframe 页的正文接近 0；服务端渲染的业务页通常有导航/表格文字。
func visibleTextLen(body []byte) int {
	return utf8.RuneCountInString(strings.ReplaceAll(visibleText(body), " ", ""))
}

func visibleText(body []byte) string {
	s := reScriptBlock.ReplaceAllString(string(body), " ")
	s = reStyleBlock.ReplaceAllString(s, " ")
	s = reHTMLTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
