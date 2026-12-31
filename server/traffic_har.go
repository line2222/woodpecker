package server

import "net/http"

// POST /api/traffic/import （multipart 字段 file=xxx.har）
// 把 Chrome DevTools / Charles / Fiddler / Reqable / 微信开发者工具 导出的 HAR
// 解析进流量库（与 MITM 录制共用同一文件树 + 索引），供流量页查看与任务复现关联。
func (s *Server) importTraffic(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeErr(w, 503, "traffic disabled")
		return
	}
	const maxHAR = 256 << 20 // 256 MiB
	r.Body = http.MaxBytesReader(w, r.Body, maxHAR)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeErr(w, 400, "解析上传失败或文件过大: "+err.Error())
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "缺少上传文件(file)")
		return
	}
	defer file.Close()
	res, err := tr.ImportHAR(file)
	if err != nil {
		writeErr(w, 400, "HAR 导入失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":       true,
		"file":     hdr.Filename,
		"total":    res.Total,
		"imported": res.Imported,
		"skipped":  res.Skipped,
	})
}
