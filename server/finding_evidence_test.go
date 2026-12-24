package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFindingEvidenceAndEnrichmentAPI(t *testing.T) {
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	defer m.Close()
	td := t.TempDir()
	s := New(context.Background(), m, td, td, td)
	tok, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	fid, err := m.pg.AddFinding(0, 0, "XSS", "证据测试漏洞", "high", "summary", "poc", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.pg.DeleteFinding(fid)

	do := func(method, path string, body []byte, ctype string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tok)
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, r)
		return rec
	}
	idStr := i64s(fid)

	// manual enrichment patch + read
	patch := []byte(`{"description":["AI 手动描述"],"risk_analysis":["风险1"],"remediation":["修复1"],"cvss_score":7.5,"cvss_vector":"AV:N/AC:L/PR:N/UI:R/S:U/C:H/I:N/A:N"}`)
	if rec := do(http.MethodPatch, "/api/exploration/findings/"+idStr+"/enrichment", patch, "application/json"); rec.Code != 200 {
		t.Fatalf("patch enrichment: %d %s", rec.Code, rec.Body.String())
	}
	rec := do(http.MethodGet, "/api/exploration/findings/"+idStr+"/enrichment", nil, "")
	if rec.Code != 200 {
		t.Fatalf("get enrichment: %d %s", rec.Code, rec.Body.String())
	}
	var enrResp struct {
		Enrichment *struct {
			Description []string `json:"description"`
			CVSSScore   float64  `json:"cvss_score"`
		} `json:"enrichment"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &enrResp); err != nil || enrResp.Enrichment == nil || len(enrResp.Enrichment.Description) != 1 {
		t.Fatalf("unexpected enrichment: %s", rec.Body.String())
	}

	// upload a tiny PNG evidence image
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	var mb bytes.Buffer
	mw := multipart.NewWriter(&mb)
	fw, _ := mw.CreateFormFile("file", "shot.png")
	_, _ = fw.Write(pngBuf.Bytes())
	_ = mw.WriteField("caption", "测试截图")
	_ = mw.WriteField("step_index", "1")
	_ = mw.Close()
	rec = do(http.MethodPost, "/api/exploration/findings/"+idStr+"/evidence", mb.Bytes(), mw.FormDataContentType())
	if rec.Code != 200 {
		t.Fatalf("upload evidence: %d %s", rec.Code, rec.Body.String())
	}
	var up struct {
		Evidence struct {
			ID      string `json:"id"`
			Caption string `json:"caption"`
		} `json:"evidence"`
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &up); err != nil || up.Evidence.ID == "" || up.URL == "" {
		t.Fatalf("bad upload response: %s", rec.Body.String())
	}
	// list
	rec = do(http.MethodGet, "/api/exploration/findings/"+idStr+"/evidence", nil, "")
	if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte("测试截图")) {
		t.Fatalf("list evidence: %d %s", rec.Code, rec.Body.String())
	}
	// serve image
	if rec = do(http.MethodGet, up.URL, nil, ""); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("serve evidence: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	// delete
	if rec = do(http.MethodDelete, "/api/exploration/findings/"+idStr+"/evidence/"+up.Evidence.ID, nil, ""); rec.Code != 200 {
		t.Fatalf("delete evidence: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/api/exploration/findings/"+idStr+"/evidence", nil, "")
	if rec.Code != 200 || bytes.Contains(rec.Body.Bytes(), []byte("测试截图")) {
		t.Fatalf("evidence still present after delete: %s", rec.Body.String())
	}
}
