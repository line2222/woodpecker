package traffic

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/line2222/woodpecker/db"
)

// HARImportResult reports how many HAR entries were stored.
type HARImportResult struct {
	Total    int `json:"total"`
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
}

type harFile struct {
	Log struct {
		Entries []harEntry `json:"entries"`
	} `json:"log"`
}

type harEntry struct {
	StartedDateTime string      `json:"startedDateTime"`
	Request         harRequest  `json:"request"`
	Response        harResponse `json:"response"`
}

type harRequest struct {
	Method      string         `json:"method"`
	URL         string         `json:"url"`
	HTTPVersion string         `json:"httpVersion"`
	Headers     []harNameValue `json:"headers"`
	PostData    *harPostData   `json:"postData"`
}

type harResponse struct {
	Status      int            `json:"status"`
	StatusText  string         `json:"statusText"`
	HTTPVersion string         `json:"httpVersion"`
	Headers     []harNameValue `json:"headers"`
	Content     harContent     `json:"content"`
}

type harNameValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type harPostData struct {
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
	Params   []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"params"`
}

type harContent struct {
	Size     int    `json:"size"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
	Encoding string `json:"encoding"`
}

// ImportHAR parses a HAR file (Chrome DevTools / Charles / Fiddler / Reqable / 微信开发者工具等)
// and stores every http(s) entry into the same file tree + SQLite index as MITM-recorded flows.
// Entries whose URL is missing/non-http(s) are skipped and counted.
func (t *Traffic) ImportHAR(r io.Reader) (HARImportResult, error) {
	var res HARImportResult
	var hf harFile
	if err := json.NewDecoder(r).Decode(&hf); err != nil {
		return res, fmt.Errorf("invalid HAR JSON: %w", err)
	}
	entries := hf.Log.Entries
	if len(entries) == 0 {
		return res, fmt.Errorf("HAR 中没有 log.entries（可能不是标准 HAR 文件）")
	}
	for _, e := range entries {
		res.Total++
		if t.importHAREntry(e) {
			res.Imported++
		} else {
			res.Skipped++
		}
	}
	return res, nil
}

func (t *Traffic) importHAREntry(e harEntry) bool {
	rawURL := strings.TrimSpace(e.Request.URL)
	if rawURL == "" {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	host := u.Hostname()
	if host == "" {
		return false
	}
	method := strings.ToUpper(strings.TrimSpace(e.Request.Method))
	if method == "" {
		method = "GET"
	}

	ts := parseHARTime(e.StartedDateTime)
	tmpl := db.TemplatePath(u.EscapedPath())

	// request body: prefer postData.text; fall back to postData.params (form fields).
	var reqBody []byte
	if pd := e.Request.PostData; pd != nil {
		if pd.Text != "" {
			reqBody = []byte(pd.Text)
		} else if len(pd.Params) > 0 {
			vals := url.Values{}
			for _, p := range pd.Params {
				vals.Add(p.Name, p.Value)
			}
			reqBody = []byte(vals.Encode())
		}
	}

	// response body (decode base64 when HAR marks it so).
	var respBody []byte
	if c := e.Response.Content; c.Text != "" {
		if strings.EqualFold(c.Encoding, "base64") {
			if b, derr := base64.StdEncoding.DecodeString(c.Text); derr == nil {
				respBody = b
			} else {
				respBody = []byte(c.Text)
			}
		} else {
			respBody = []byte(c.Text)
		}
	}

	ct := ""
	for _, h := range e.Response.Headers {
		if strings.EqualFold(h.Name, "Content-Type") {
			ct = h.Value
			break
		}
	}
	if ct == "" {
		ct = e.Response.Content.MimeType
	}

	status := e.Response.Status
	reqProto := e.Request.HTTPVersion
	if reqProto == "" {
		reqProto = "HTTP/1.1"
	}

	// unique id in the same shape as record() but with an "har-" prefix.
	n := t.seq.Add(1)
	id := fmt.Sprintf("har-%d-%04d", ts.Unix(), n%10000)

	parts := []string{t.dir, sanitize(host)}
	for _, seg := range strings.Split(strings.Trim(tmpl, "/"), "/") {
		if seg != "" {
			parts = append(parts, sanitize(seg))
		}
	}
	parts = append(parts, sanitize(method), id)
	exDir := filepath.Join(parts...)
	if err := os.MkdirAll(exDir, 0o755); err != nil {
		return false
	}

	reqTxt := fmt.Sprintf("%s %s %s\n%s\n%s", method, u.RequestURI(), reqProto, harHeaderLines(e.Request.Headers), t.bodyOrBlob(reqBody))
	respTxt := fmt.Sprintf("HTTP %d\n%s\n%s", status, harHeaderLines(e.Response.Headers), t.bodyOrBlob(respBody))
	_ = os.WriteFile(filepath.Join(exDir, "request.http"), []byte(reqTxt), 0o644)
	_ = os.WriteFile(filepath.Join(exDir, "response.http"), []byte(respTxt), 0o644)
	meta := fmt.Sprintf(`{"id":%q,"host":%q,"method":%q,"url":%q,"template":%q,"status":%d,"content_type":%q,"source":"har"}`,
		id, host, method, u.String(), tmpl, status, ct)
	_ = os.WriteFile(filepath.Join(exDir, "meta.json"), []byte(meta), 0o644)

	rel, _ := filepath.Rel(t.dir, exDir)
	t.wmu.Lock()
	_, err = t.db.Exec(`INSERT OR REPLACE INTO exchanges(id,ts,host,method,url_template,url,status,content_type,req_len,resp_len,path)
VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		id, ts.Unix(), host, method, tmpl, u.String(), status, ct,
		len(reqBody), len(respBody), rel)
	t.wmu.Unlock()
	if err != nil {
		return false
	}

	if t.ftsOK {
		t.indexBody(id, capStr(string(reqBody), maxIndexBody), capStr(string(respBody), maxIndexBody))
	}
	return true
}

// harHeaderLines preserves HAR header order (unlike map iteration).
func harHeaderLines(hs []harNameValue) string {
	var b strings.Builder
	for _, h := range hs {
		if h.Name == "" {
			continue
		}
		b.WriteString(h.Name)
		b.WriteString(": ")
		b.WriteString(h.Value)
		b.WriteByte('\n')
	}
	return b.String()
}

func parseHARTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s != "" {
		if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return ts
		}
		if ts, err := time.Parse(time.RFC3339, s); err == nil {
			return ts
		}
	}
	return time.Now()
}
