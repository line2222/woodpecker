package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Autumn-27/woodpecker/useragent"
)

type repeaterHeader struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type repeaterRequest struct {
	Method          string           `json:"method"`
	URL             string           `json:"url"`
	Headers         []repeaterHeader `json:"headers"`
	Body            string           `json:"body"`
	TimeoutMs       int              `json:"timeout_ms"`
	FollowRedirects *bool            `json:"follow_redirects"`
}

type repeaterResponse struct {
	OK          bool             `json:"ok"`
	Error       string           `json:"error,omitempty"`
	Status      int              `json:"status"`
	StatusText  string           `json:"status_text"`
	Headers     []repeaterHeader `json:"headers"`
	Body        string           `json:"body"`
	BodyBytes   int64            `json:"body_bytes"`
	Truncated   bool             `json:"truncated"`
	DurationMs  int64            `json:"duration_ms"`
	URL         string           `json:"url"`
	RequestRaw  string           `json:"request_raw"`
	ResponseRaw string           `json:"response_raw"`
}

// POST /api/repeater/send — built-in HTTP repeater (Burp-Repeater-like) used to
// craft packets and produce evidence / screenshots. No traffic recording.
func (s *Server) repeaterSend(w http.ResponseWriter, r *http.Request) {
	var req repeaterRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	if len(method) > 16 || strings.ContainsAny(method, " \r\n\t") {
		writeErr(w, 400, "无效的请求方法")
		return
	}
	rawURL := strings.TrimSpace(req.URL)
	if rawURL == "" {
		writeErr(w, 400, "URL 不能为空")
		return
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		writeErr(w, 400, "URL 必须是合法的 http:// 或 https:// 地址")
		return
	}
	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > 120*time.Second {
		timeout = 120 * time.Second
	}
	follow := false
	if req.FollowRedirects != nil {
		follow = *req.FollowRedirects
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	var bodyReader io.Reader
	if req.Body != "" {
		bodyReader = strings.NewReader(req.Body)
	}
	hreq, err := http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
	if err != nil {
		writeErr(w, 400, "构造请求失败："+err.Error())
		return
	}
	for _, h := range req.Headers {
		k := strings.TrimSpace(h.Key)
		if k == "" {
			continue
		}
		if strings.EqualFold(k, "Host") {
			hreq.Host = strings.TrimSpace(h.Value)
			continue
		}
		if strings.EqualFold(k, "Content-Length") {
			continue // Go computes it
		}
		hreq.Header.Add(k, h.Value)
	}
	if hreq.Header.Get("User-Agent") == "" {
		hreq.Header.Set("User-Agent", useragent.Get())
	}
	reqRaw := dumpRequest(hreq, req.Body)

	client := &http.Client{Timeout: timeout}
	if !follow {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	if proxyStr := strings.TrimSpace(s.m.GlobalProxy()); proxyStr != "" {
		if pu, perr := url.Parse(proxyStr); perr == nil {
			client.Transport = &http.Transport{Proxy: http.ProxyURL(pu)}
		}
	}
	start := time.Now()
	resp, err := client.Do(hreq)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		writeJSON(w, 200, repeaterResponse{OK: false, Error: err.Error(), RequestRaw: reqRaw, DurationMs: elapsed, URL: rawURL})
		return
	}
	defer resp.Body.Close()
	const maxBody = 2 << 20
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if rerr != nil {
		writeJSON(w, 200, repeaterResponse{OK: false, Error: "读取响应失败：" + rerr.Error(), Status: resp.StatusCode, StatusText: http.StatusText(resp.StatusCode), RequestRaw: reqRaw, DurationMs: elapsed, URL: resp.Request.URL.String()})
		return
	}
	truncated := int64(len(raw)) > maxBody
	if truncated {
		raw = raw[:maxBody]
	}
	bodyStr := string(raw)
	if !isTextBody(resp.Header.Get("Content-Type"), raw) {
		bodyStr = fmt.Sprintf("[二进制响应 %d 字节，未内联显示]", len(raw))
	}
	headers := make([]repeaterHeader, 0, len(resp.Header))
	keys := make([]string, 0, len(resp.Header))
	for k := range resp.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range resp.Header.Values(k) {
			headers = append(headers, repeaterHeader{Key: k, Value: v})
		}
	}
	respRaw := dumpResponse(resp, raw)
	writeJSON(w, 200, repeaterResponse{
		OK: true, Status: resp.StatusCode, StatusText: http.StatusText(resp.StatusCode),
		Headers: headers, Body: bodyStr, BodyBytes: int64(len(raw)), Truncated: truncated,
		DurationMs: elapsed, URL: resp.Request.URL.String(), RequestRaw: reqRaw, ResponseRaw: respRaw,
	})
}

func dumpRequest(req *http.Request, body string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\n", req.Method, req.URL.RequestURI())
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	fmt.Fprintf(&b, "Host: %s\r\n", host)
	keys := make([]string, 0, len(req.Header))
	for k := range req.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range req.Header.Values(k) {
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
	}
	b.WriteString("\r\n")
	b.WriteString(body)
	return b.String()
}

func dumpResponse(resp *http.Response, body []byte) string {
	var b strings.Builder
	proto := resp.Proto
	if proto == "" {
		proto = "HTTP/1.1"
	}
	fmt.Fprintf(&b, "%s %s\r\n", proto, resp.Status)
	keys := make([]string, 0, len(resp.Header))
	for k := range resp.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range resp.Header.Values(k) {
			fmt.Fprintf(&b, "%s: %s\r\n", k, v)
		}
	}
	b.WriteString("\r\n")
	b.Write(body)
	return b.String()
}

func isTextBody(contentType string, raw []byte) bool {
	ct := strings.ToLower(contentType)
	for _, kw := range []string{"json", "text/", "xml", "javascript", "x-www-form-urlencoded", "html", "csv", "yaml"} {
		if strings.Contains(ct, kw) {
			return true
		}
	}
	if len(raw) == 0 {
		return true
	}
	limit := len(raw)
	if limit > 512 {
		limit = 512
	}
	for _, c := range raw[:limit] {
		if c == 0 {
			return false
		}
	}
	return true
}
