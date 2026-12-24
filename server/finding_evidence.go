package server

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/woodpecker/db"
)

const (
	evidenceMaxBytes  = 16 << 20
	evidenceMaxPixels = 50_000_000
	evidenceMaxDim    = 20000
)

// sanitizeEvidenceImage validates by content and re-encodes png/jpeg/gif to a
// clean png/jpg, stripping trailing payloads / EXIF / polyglot tricks.
func sanitizeEvidenceImage(raw []byte) ([]byte, string, error) {
	ct := http.DetectContentType(raw)
	switch ct {
	case "image/png", "image/jpeg", "image/gif":
	default:
		return nil, "", fmt.Errorf("仅支持 png/jpg/gif 图片（检测到 %s）", ct)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", fmt.Errorf("不是有效图片")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > evidenceMaxDim || cfg.Height > evidenceMaxDim ||
		cfg.Width*cfg.Height > evidenceMaxPixels {
		return nil, "", fmt.Errorf("图片尺寸超限")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", fmt.Errorf("图片解码失败")
	}
	var buf bytes.Buffer
	if ct == "image/jpeg" {
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			return nil, "", fmt.Errorf("图片处理失败")
		}
		return buf.Bytes(), ".jpg", nil
	}
	if err := png.Encode(&buf, img); err != nil {
		return nil, "", fmt.Errorf("图片处理失败")
	}
	return buf.Bytes(), ".png", nil
}

func (s *Server) evidenceDir(findingID int64) string {
	return filepath.Join(s.m.dir, "report_assets", "evidence", strconv.FormatInt(findingID, 10))
}

func evidenceURL(findingID int64, filename string) string {
	return fmt.Sprintf("/api/exploration/findings/%d/evidence/%s", findingID, filename)
}

// deriveEvidenceCaption derives a default caption from the finding's structured
// reproduction step (N: proves/expected), without an extra LLM call.
func (s *Server) deriveEvidenceCaption(f *db.DBFinding, stepIndex int) string {
	if f == nil || stepIndex <= 0 {
		return ""
	}
	rp, ok := db.ParseReproduction(f.Reproduction)
	if !ok || stepIndex > len(rp.Steps) {
		return ""
	}
	st := rp.Steps[stepIndex-1]
	text := strings.TrimSpace(st.Proves)
	if text == "" {
		text = strings.TrimSpace(st.Expected)
	}
	if text == "" {
		return ""
	}
	text = strings.SplitN(text, "\n", 2)[0]
	if r := []rune(text); len(r) > 120 {
		text = string(r[:120]) + "…"
	}
	return fmt.Sprintf("步骤%d：%s", stepIndex, text)
}

// POST /api/exploration/findings/{id}/evidence — multipart file + caption/step_index.
func (s *Server) uploadFindingEvidence(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, evidenceMaxBytes+1<<20)
	if err := r.ParseMultipartForm(evidenceMaxBytes); err != nil {
		writeErr(w, 400, "上传解析失败或超出大小限制")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "缺少文件")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, evidenceMaxBytes+1))
	if err != nil {
		writeErr(w, 400, "读取文件失败")
		return
	}
	if len(raw) > evidenceMaxBytes {
		writeErr(w, 400, "图片过大（上限 16MB）")
		return
	}
	clean, ext, err := sanitizeEvidenceImage(raw)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	dir := s.evidenceDir(f.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, 500, "创建目录失败")
		return
	}
	name := fmt.Sprintf("ev-%d%s", time.Now().UnixNano(), ext)
	if err := os.WriteFile(filepath.Join(dir, name), clean, 0o644); err != nil {
		writeErr(w, 500, "写入失败")
		return
	}
	caption := strings.TrimSpace(r.FormValue("caption"))
	stepIndex, _ := strconv.Atoi(r.FormValue("step_index"))
	if caption == "" {
		caption = s.deriveEvidenceCaption(f, stepIndex)
	}
	ev, err := s.m.pg.CreateFindingEvidence(f.ID, name, caption, stepIndex)
	if err != nil {
		_ = os.Remove(filepath.Join(dir, name))
		writeErr(w, 500, "保存失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"evidence": ev, "url": evidenceURL(f.ID, name)})
}

// GET /api/exploration/findings/{id}/evidence
func (s *Server) listFindingEvidence(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	list, err := s.m.pg.ListFindingEvidence(f.ID)
	if err != nil {
		writeErr(w, 500, "获取失败")
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, e := range list {
		out = append(out, map[string]any{"evidence": e, "url": evidenceURL(f.ID, e.Filename)})
	}
	writeJSON(w, 200, map[string]any{"items": out})
}

// PATCH /api/exploration/findings/{id}/evidence/{eid}
func (s *Server) updateFindingEvidence(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	eid, ok := pathInt(r, "eid")
	if !ok {
		writeErr(w, 400, "无效的证据 id")
		return
	}
	ev, err := s.m.pg.GetFindingEvidence(eid)
	if err != nil || ev == nil || ev.FindingID != f.ID {
		writeErr(w, 404, "证据不存在")
		return
	}
	var req struct {
		Caption   string `json:"caption"`
		StepIndex int    `json:"step_index"`
		SortOrder int    `json:"sort_order"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if err := s.m.pg.UpdateFindingEvidence(eid, req.Caption, req.StepIndex, req.SortOrder); err != nil {
		writeErr(w, 500, "保存失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// DELETE /api/exploration/findings/{id}/evidence/{eid}
func (s *Server) deleteFindingEvidence(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	eid, ok := pathInt(r, "eid")
	if !ok {
		writeErr(w, 400, "无效的证据 id")
		return
	}
	ev, err := s.m.pg.GetFindingEvidence(eid)
	if err != nil || ev == nil || ev.FindingID != f.ID {
		writeErr(w, 404, "证据不存在")
		return
	}
	if err := s.m.pg.DeleteFindingEvidence(eid); err != nil {
		writeErr(w, 500, "删除失败: "+err.Error())
		return
	}
	_ = os.Remove(filepath.Join(s.evidenceDir(f.ID), filepath.Base(ev.Filename)))
	writeJSON(w, 200, map[string]any{"deleted": eid})
}

// GET /api/exploration/findings/{id}/evidence/{file} — serve image inline.
func (s *Server) serveFindingEvidence(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	file := filepath.Base(r.PathValue("file"))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	switch strings.ToLower(filepath.Ext(file)) {
	case ".png":
		w.Header().Set("Content-Type", "image/png")
	case ".jpg", ".jpeg":
		w.Header().Set("Content-Type", "image/jpeg")
	default:
		writeErr(w, 404, "not found")
		return
	}
	w.Header().Set("Content-Disposition", "inline")
	http.ServeFile(w, r, filepath.Join(s.evidenceDir(f.ID), file))
}
