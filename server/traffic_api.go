package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/woodpecker/db"
	"github.com/Autumn-27/woodpecker/traffic"
)

// TrafficExchangeDTO is the wire shape for one recorded HTTP exchange metadata.
type TrafficExchangeDTO struct {
	ID           string `json:"id"`
	TS           string `json:"ts"`
	Host         string `json:"host"`
	Method       string `json:"method"`
	URL          string `json:"url"`
	Status       int    `json:"status"`
	ContentType  string `json:"content_type"`
	RespLen      int    `json:"resp_len"`
	MatchSnippet string `json:"match_snippet,omitempty"`
}

func trafficDTOs(ex []traffic.ExchangeMeta) []TrafficExchangeDTO {
	out := make([]TrafficExchangeDTO, 0, len(ex))
	for _, e := range ex {
		out = append(out, TrafficExchangeDTO{
			ID: e.ID, TS: rfc3339(time.Unix(e.TS, 0)), Host: e.Host, Method: e.Method,
			URL: e.URL, Status: e.Status, ContentType: e.ContentType, RespLen: e.RespLen,
		})
	}
	return out
}

func parseTrafficFilter(q url.Values) traffic.TrafficFilter {
	f := traffic.TrafficFilter{
		Path: strings.TrimSpace(q.Get("path")), RespMin: atoiDefault(q.Get("resp_min"), 0),
		RespMax: atoiDefault(q.Get("resp_max"), 0), Body: strings.TrimSpace(q.Get("body")),
	}
	switch strings.TrimSpace(q.Get("status")) {
	case "2xx":
		f.StatusMin, f.StatusMax = 200, 299
	case "3xx":
		f.StatusMin, f.StatusMax = 300, 399
	case "4xx":
		f.StatusMin, f.StatusMax = 400, 499
	case "5xx":
		f.StatusMin, f.StatusMax = 500, 599
	}
	return f
}

func (s *Server) taskTrafficWindow(taskID int64) (int64, int64) {
	tk, err := s.m.pg.GetTask(taskID)
	if err != nil || tk == nil {
		return 0, 0
	}
	start := tk.CreatedAt
	if tk.FirstRunAt != nil {
		start = *tk.FirstRunAt
	}
	end := time.Now()
	if tk.CompletedAt != nil {
		end = *tk.CompletedAt
	}
	return start.Unix(), end.Unix()
}

// GET /api/traffic
func (s *Server) getTraffic(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeJSON(w, 200, map[string]any{"enabled": false, "exchanges": []any{}})
		return
	}
	q := r.URL.Query()
	page := atoiDefault(q.Get("page"), 0)
	size := atoiDefault(q.Get("size"), 100)
	filter := parseTrafficFilter(q)
	var ex []traffic.ExchangeMeta
	var matched, count int
	buckets := map[int]int{}
	if taskID, _ := strconv.ParseInt(q.Get("task"), 10, 64); taskID > 0 {
		hosts, _ := s.m.Assets().HostsForTask(taskID)
		tmin, tmax := s.taskTrafficWindow(taskID)
		filter.TsMin, filter.TsMax = tmin, tmax
		ex, matched, _ = tr.PageHosts(hosts, q.Get("method"), q.Get("q"), filter, page, size)
		count = matched
		if len(hosts) > 0 {
			buckets, _ = tr.StatusCounts(hosts, tmin, tmax)
		}
	} else {
		ex, matched, _ = tr.Page(q.Get("host"), q.Get("method"), q.Get("q"), filter, page, size)
		count, _ = tr.Count()
		buckets, _ = tr.StatusCounts(nil, 0, 0)
	}
	dtos := trafficDTOs(ex)
	if filter.Body != "" {
		ids := make([]string, len(ex))
		for i, e := range ex {
			ids[i] = e.ID
		}
		snips := tr.BodyMatchSnippets(ids, filter.Body)
		for i := range dtos {
			dtos[i].MatchSnippet = snips[dtos[i].ID]
		}
	}
	writeJSON(w, 200, map[string]any{
		"enabled": s.m.TrafficEnabled(), "proxy": s.m.ProxyAddr(),
		"count": count, "total": matched, "page": page, "size": size,
		"exchanges": dtos, "status_buckets": buckets,
	})
}

// GET /api/traffic/exchange?id=
func (s *Server) getTrafficExchange(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeErr(w, 404, "traffic disabled")
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		writeErr(w, 400, "missing id")
		return
	}
	req, resp, err := tr.Get(id)
	if err != nil {
		writeErr(w, 404, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"req": req, "resp": resp})
}

// GET /api/traffic/meta?id=
func (s *Server) getTrafficMeta(w http.ResponseWriter, r *http.Request) {
	tr := s.m.Traffic()
	if tr == nil {
		writeErr(w, 404, "traffic disabled")
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		writeErr(w, 400, "missing id")
		return
	}
	metas, err := tr.MetaByIDs([]string{id})
	if err != nil || len(metas) == 0 {
		writeErr(w, 404, "not found")
		return
	}
	writeJSON(w, 200, trafficDTOs(metas)[0])
}

// ---------- automatic reproduction step ↔ recorded packet association ----------

func reproductionHasExchange(raw json.RawMessage) bool {
	if len(raw) < 3 {
		return false
	}
	var rp db.Reproduction
	if json.Unmarshal(raw, &rp) != nil {
		return false
	}
	for _, st := range rp.Steps {
		if strings.TrimSpace(st.ExchangeID) != "" {
			return true
		}
	}
	return false
}

// resolveFindingTraffic maps reproduction steps to recorded exchange ids inside the
// task's activity window.
func (s *Server) resolveFindingTraffic(taskID int64, repro json.RawMessage) json.RawMessage {
	tr := s.m.Traffic()
	if tr == nil || taskID <= 0 || len(repro) < 3 {
		return repro
	}
	var rp db.Reproduction
	if json.Unmarshal(repro, &rp) != nil || len(rp.Steps) == 0 {
		return repro
	}
	since := time.Now().Add(-24 * time.Hour).Unix()
	if tk, err := s.m.pg.GetTask(taskID); err == nil && tk != nil {
		if tk.FirstRunAt != nil {
			since = tk.FirstRunAt.Unix()
		} else if !tk.CreatedAt.IsZero() {
			since = tk.CreatedAt.Unix()
		}
	}
	until := time.Now().Unix()
	refs := make([]traffic.StepRef, len(rp.Steps))
	for i, st := range rp.Steps {
		refs[i] = traffic.StepRef{Request: st.Request, Response: st.Response}
	}
	ids := tr.ResolveSteps(since, until, refs)
	changed := false
	for i, id := range ids {
		if id != "" && rp.Steps[i].ExchangeID == "" {
			rp.Steps[i].ExchangeID = id
			changed = true
		}
	}
	if !changed {
		return repro
	}
	if out, err := json.Marshal(rp); err == nil {
		return out
	}
	return repro
}

// autoLinkFindingTraffic persists exchange ids from the resolved reproduction into
// the finding_traffic table (called right after a finding is recorded).
func (s *Server) autoLinkFindingTraffic(findingID int64, repro json.RawMessage) {
	if findingID <= 0 || len(repro) < 3 || s.m == nil || s.m.pg == nil {
		return
	}
	var rp db.Reproduction
	if json.Unmarshal(repro, &rp) != nil {
		return
	}
	var ids []string
	seen := map[string]bool{}
	for _, st := range rp.Steps {
		id := strings.TrimSpace(st.ExchangeID)
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		_ = s.m.pg.LinkFindingTraffic(findingID, ids, "auto")
	}
}

// ---------- finding ↔ traffic links ----------

// POST /api/exploration/findings/{id}/traffic {exchange_ids:[]}
func (s *Server) linkFindingTraffic(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	var req struct {
		ExchangeIDs []string `json:"exchange_ids"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if err := s.m.pg.LinkFindingTraffic(f.ID, req.ExchangeIDs, "manual"); err != nil {
		writeErr(w, 500, "关联失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "linked": len(req.ExchangeIDs)})
}

// GET /api/exploration/findings/{id}/traffic — linked traffic metadata (manual +
// auto-resolved from reproduction step exchange ids).
func (s *Server) listFindingTraffic(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	ids, err := s.m.pg.ListFindingTrafficIDs(f.ID)
	if err != nil {
		writeErr(w, 500, "获取失败")
		return
	}
	// include exchange ids present in reproduction steps (even if recorded before
	// the link table existed / before auto link)
	if len(f.Reproduction) > 0 {
		var rp db.Reproduction
		if json.Unmarshal(f.Reproduction, &rp) == nil {
			seen := map[string]bool{}
			for _, id := range ids {
				seen[id] = true
			}
			for _, st := range rp.Steps {
				if id := strings.TrimSpace(st.ExchangeID); id != "" && !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
		}
	}
	var metas []traffic.ExchangeMeta
	if tr := s.m.Traffic(); tr != nil && len(ids) > 0 {
		metas, _ = tr.MetaByIDs(ids)
	}
	writeJSON(w, 200, map[string]any{"exchanges": trafficDTOs(metas)})
}

// DELETE /api/exploration/findings/{id}/traffic/{eid}
func (s *Server) unlinkFindingTraffic(w http.ResponseWriter, r *http.Request) {
	f, ok := s.findingForPath(w, r)
	if !ok {
		return
	}
	if err := s.m.pg.UnlinkFindingTraffic(f.ID, r.PathValue("eid")); err != nil {
		writeErr(w, 500, "解除失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
