// Package server exposes the HTTP API, subscription endpoint and web UI.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"cf-best-ip/internal/jobs"
	"cf-best-ip/internal/model"
	"cf-best-ip/internal/netx"
	"cf-best-ip/internal/region"
	"cf-best-ip/internal/source"
	"cf-best-ip/internal/store"
	"cf-best-ip/internal/sub"
)

// WebFS holds the built web assets.
type WebFS struct {
	Root   embed.FS
	Prefix string
}

// Server wires the store, jobs and HTTP mux.
type Server struct {
	st   *store.Store
	jobs *jobs.Manager
	web  WebFS
}

// New returns a Server.
func New(st *store.Store, jm *jobs.Manager, web WebFS) *Server {
	return &Server{st: st, jobs: jm, web: web}
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/overview", s.handleOverview)
	mux.HandleFunc("/api/results", s.handleResults)
	mux.HandleFunc("/api/regions", s.handleRegions)
	mux.HandleFunc("/api/sources", s.handleSources)
	mux.HandleFunc("/api/sources/batch", s.handleSourcesBatch)
	mux.HandleFunc("/api/sources/", s.handleSourceItem)
	mux.HandleFunc("/api/sources/preview", s.handleSourcePreview)
	mux.HandleFunc("/api/subs", s.handleSubs)
	mux.HandleFunc("/api/subs/", s.handleSubItem)
	mux.HandleFunc("/api/latency", s.handleLatency)
	mux.HandleFunc("/api/speed", s.handleSpeed)
	mux.HandleFunc("/api/refresh", s.handleRefresh)
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/tasks", s.handleTasks)
	mux.HandleFunc("/api/tasks/", s.handleTaskItem)
	mux.HandleFunc("/api/stop", s.handleStop)
	mux.HandleFunc("/api/proxy/test", s.handleProxyTest)
	mux.HandleFunc("/api/sub/preview", s.handleSubPreview)
	mux.HandleFunc("/sub/", s.handleSub)
	mux.Handle("/", s.staticHandler())
	return logRequests(mux)
}

func (s *Server) staticHandler() http.Handler {
	sub, err := fs.Sub(s.web.Root, s.web.Prefix)
	if err != nil {
		return http.NotFoundHandler()
	}
	return http.FileServer(http.FS(sub))
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/api") || strings.HasPrefix(r.URL.Path, "/sub") {
			log.Printf("%s %s %d %s", r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond))
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write json: %v", err)
	}
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	return dec.Decode(v)
}

type overview struct {
	Config      model.Config    `json:"config"`
	State       model.State     `json:"state"`
	Sources     sourceSummary   `json:"sources"`
	Candidates  int             `json:"candidates"`
	Unlabeled   int             `json:"unlabeled"`
	Results     int             `json:"results"`
	Tested      int             `json:"tested"`
	Relays      int             `json:"relays"`
	RelaysOK    int             `json:"relaysOk"`
	Best        *model.Result   `json:"best,omitempty"`
	AvgLatency  float64         `json:"avgLatencyMs"`
	AvgSpeed    float64         `json:"avgSpeedMbps"`
	TopRegions  []regionSummary `json:"topRegions"`
	NextSource  *time.Time      `json:"nextSourceAt,omitempty"`
	NextLatency *time.Time      `json:"nextLatencyAt,omitempty"`
	NextSpeed   *time.Time      `json:"nextSpeedAt,omitempty"`
	NextRelay   *time.Time      `json:"nextRelayAt,omitempty"`
	Now         time.Time       `json:"now"`
}

type sourceSummary struct {
	Total   int `json:"total"`
	Enabled int `json:"enabled"`
	Failed  int `json:"failed"`
}

type regionSummary struct {
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	Count      int     `json:"count"`      // all results in the region
	Tested     int     `json:"tested"`     // CDN nodes with at least one successful test
	Candidates int     `json:"candidates"` // CDN candidates assignable to the region
	Relay      int     `json:"relay"`      // relay/proxy nodes
	RelayOK    int     `json:"relayOk"`
	BestMs     float64 `json:"bestMs"`
	BestMbps   float64 `json:"bestMbps"`
	AvgMbps    float64 `json:"avgMbps"`
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	results := s.st.Results()
	sources := s.st.Sources()
	ov := overview{
		Config:     s.st.Config(),
		State:      s.st.State(),
		Candidates: len(s.st.Candidates()),
		Results:    len(results),
		Now:        time.Now(),
	}
	cfg := ov.Config
	st := ov.State
	now := ov.Now
	prevRun := func(runAt, at time.Time) time.Time {
		if runAt.After(at) {
			return runAt
		}
		return at
	}
	if next := jobs.NextRun(cfg.SourceMode, prevRun(st.LastSourceRunAt, st.LastSourceAt), cfg.SourceIntervalMin, cfg.SourceCron, now); !next.IsZero() {
		ov.NextSource = &next
	}
	if !st.LastSourceAt.IsZero() {
		for _, task := range s.st.Tasks() {
			if !task.Enabled {
				continue
			}
			next := jobs.NextRun(task.Mode, task.LastRunAt, task.IntervalMin, task.Cron, now)
			if next.IsZero() {
				continue
			}
			switch task.Type {
			case model.TaskSpeed:
				if ov.NextSpeed == nil || next.Before(*ov.NextSpeed) {
					ov.NextSpeed = &next
				}
			case model.TaskRelay:
				if ov.NextRelay == nil || next.Before(*ov.NextRelay) {
					ov.NextRelay = &next
				}
			default:
				if ov.NextLatency == nil || next.Before(*ov.NextLatency) {
					ov.NextLatency = &next
				}
			}
		}
	}
	for _, src := range sources {
		ov.Sources.Total++
		if src.Enabled {
			ov.Sources.Enabled++
			if src.LastError != "" {
				ov.Sources.Failed++
			}
		}
	}
	var (
		latSum, spdSum float64
		latN, spdN     int
		best           *model.Result
	)
	for i := range results {
		r := results[i]
		if r.IsRelay() {
			ov.Relays++
			if r.RelayOK {
				ov.RelaysOK++
			}
			continue
		}
		if !r.LatencyOK && !r.SpeedOK {
			continue
		}
		ov.Tested++
		if r.HasLatency() {
			latSum += r.LatencyMs
			latN++
		}
		if r.HasSpeed() {
			spdSum += r.SpeedMbps
			spdN++
		}
		if best == nil || r.SpeedMbps > best.SpeedMbps ||
			(r.SpeedMbps == best.SpeedMbps && r.LatencyMs < best.LatencyMs) {
			best = &results[i]
		}
	}
	if latN > 0 {
		ov.AvgLatency = round2(latSum / float64(latN))
	}
	if spdN > 0 {
		ov.AvgSpeed = round2(spdSum / float64(spdN))
	}
	ov.Best = best
	ov.TopRegions, ov.Unlabeled = regionStats(results, s.st.Candidates(), cfg.RegionPins)
	writeJSON(w, http.StatusOK, ov)
}

// regionStats merges tested results with the source candidate pool so region
// counts reflect where nodes come from, not only what has already been tested.
// Candidates without a region hint become assignable after a test resolves
// their Cloudflare colo; until then they are reported as unlabeled.
func regionStats(results []model.Result, candidates []model.Candidate, pins string) ([]regionSummary, int) {
	by := map[string]*regionSummary{}
	resultRegion := make(map[string]string, len(results))
	for _, r := range results {
		cc := r.Region
		if cc == "" {
			cc = "OT"
		}
		resultRegion[r.Key()] = cc
		rs, ok := by[cc]
		if !ok {
			rs = &regionSummary{Code: cc, Name: region.Name(cc)}
			by[cc] = rs
		}
		rs.Count++
		if r.IsRelay() {
			rs.Relay++
			if r.RelayOK {
				rs.RelayOK++
			}
			continue
		}
		if !r.LatencyOK && !r.SpeedOK {
			continue
		}
		rs.Tested++
		rs.AvgMbps += r.SpeedMbps
		if r.HasLatency() && (rs.BestMs == 0 || r.LatencyMs < rs.BestMs) {
			rs.BestMs = r.LatencyMs
		}
		if r.SpeedMbps > rs.BestMbps {
			rs.BestMbps = r.SpeedMbps
		}
	}
	unlabeled := 0
	for _, c := range candidates {
		if c.Kind == model.KindRelay {
			continue
		}
		cc := strings.ToUpper(strings.TrimSpace(c.RegionHint))
		if cc == "" {
			cc = resultRegion[c.Key()]
		}
		if cc == "" {
			unlabeled++
			continue
		}
		rs, ok := by[cc]
		if !ok {
			rs = &regionSummary{Code: cc, Name: region.Name(cc)}
			by[cc] = rs
		}
		rs.Candidates++
	}
	if unlabeled > 0 {
		rs, ok := by["OT"]
		if !ok {
			rs = &regionSummary{Code: "OT", Name: region.Name("OT")}
			by["OT"] = rs
		}
		rs.Candidates += unlabeled
	}
	out := make([]regionSummary, 0, len(by))
	for _, rs := range by {
		if rs.Tested > 0 {
			rs.AvgMbps = round2(rs.AvgMbps / float64(rs.Tested))
		}
		rs.BestMs = round2(rs.BestMs)
		rs.BestMbps = round2(rs.BestMbps)
		out = append(out, *rs)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Candidates+out[i].Relay, out[j].Candidates+out[j].Relay
		if a != b {
			return a > b
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].BestMbps > out[j].BestMbps
	})
	pinList := splitRegionPins(pins)
	if len(pinList) == 0 {
		return out, unlabeled
	}
	rank := make(map[string]int, len(out))
	for _, rs := range out {
		rank[rs.Code] = pinRank(rs.Code, rs.Name, pinList)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return rank[out[i].Code] < rank[out[j].Code]
	})
	return out, unlabeled
}

func splitRegionPins(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || unicode.IsSpace(r)
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func pinRank(code, name string, pins []string) int {
	lname := strings.ToLower(name)
	for i, p := range pins {
		if strings.EqualFold(code, p) || strings.Contains(lname, strings.ToLower(p)) {
			return i
		}
	}
	return len(pins)
}

// latencyOf returns the sortable latency: local TCP latency for relays, TLS
// handshake latency for CDN edge nodes.
func latencyOf(r model.Result) (float64, bool) {
	if r.IsRelay() {
		return r.RelayMs, r.HasRelay()
	}
	return r.LatencyMs, r.HasLatency()
}

// sortResults orders results by latency, speed or test time. Rows without a
// usable value for the sorted field always sink to the end, whichever
// direction is requested.
func sortResults(out []model.Result, sortKey, dir string) {
	asc := dir == "asc"
	if dir != "asc" && dir != "desc" {
		asc = sortKey == "latency"
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch sortKey {
		case "latency":
			av, aok := latencyOf(a)
			bv, bok := latencyOf(b)
			if aok != bok {
				return aok
			}
			if aok && av != bv {
				if asc {
					return av < bv
				}
				return av > bv
			}
			if a.HasSpeed() != b.HasSpeed() {
				return a.HasSpeed()
			}
			if a.HasSpeed() && a.SpeedMbps != b.SpeedMbps {
				return a.SpeedMbps > b.SpeedMbps
			}
			return a.TestedAt.After(b.TestedAt)
		case "time":
			if a.TestedAt.Equal(b.TestedAt) {
				return false
			}
			if asc {
				return a.TestedAt.Before(b.TestedAt)
			}
			return a.TestedAt.After(b.TestedAt)
		default:
			if a.HasSpeed() != b.HasSpeed() {
				return a.HasSpeed()
			}
			if a.HasSpeed() && a.SpeedMbps != b.SpeedMbps {
				if asc {
					return a.SpeedMbps < b.SpeedMbps
				}
				return a.SpeedMbps > b.SpeedMbps
			}
			if a.HasLatency() != b.HasLatency() {
				return a.HasLatency()
			}
			if a.HasLatency() && a.LatencyMs != b.LatencyMs {
				return a.LatencyMs < b.LatencyMs
			}
			return a.TestedAt.After(b.TestedAt)
		}
	})
}

func (s *Server) handleResults(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	q := r.URL.Query()
	sortKey := strings.ToLower(strings.TrimSpace(q.Get("sort")))
	dir := strings.ToLower(strings.TrimSpace(q.Get("dir")))
	regionFilter := map[string]bool{}
	for _, raw := range []string{q.Get("region"), q.Get("regions")} {
		for _, part := range strings.Split(raw, ",") {
			cc := strings.ToUpper(strings.TrimSpace(part))
			if cc == "" || cc == "ALL" || cc == "*" {
				continue
			}
			regionFilter[cc] = true
		}
	}
	pageSize := 50
	if v, err := strconv.Atoi(q.Get("pageSize")); err == nil {
		switch v {
		case 50, 100, 200, 300:
			pageSize = v
		}
	}
	page := 1
	if v, err := strconv.Atoi(q.Get("page")); err == nil && v > 0 {
		page = v
	}
	kind := strings.ToLower(strings.TrimSpace(q.Get("type")))
	status := strings.ToLower(strings.TrimSpace(q.Get("status")))
	query := strings.ToLower(strings.TrimSpace(q.Get("q")))
	minSpeed := -1.0
	if v, err := strconv.ParseFloat(strings.TrimSpace(q.Get("minSpeed")), 64); err == nil && v > 0 {
		minSpeed = v
	}
	maxLatency := -1.0
	if v, err := strconv.ParseFloat(strings.TrimSpace(q.Get("maxLatency")), 64); err == nil && v > 0 {
		maxLatency = v
	}
	results := s.st.Results()
	out := make([]model.Result, 0, len(results))
	for _, res := range results {
		if len(regionFilter) > 0 && !regionFilter[res.Region] {
			continue
		}
		if kind == "relay" && !res.IsRelay() {
			continue
		}
		if kind == "cdn" && res.IsRelay() {
			continue
		}
		switch status {
		case "ok":
			if res.IsRelay() {
				if !res.RelayOK {
					continue
				}
			} else if !res.LatencyOK && !res.SpeedOK {
				continue
			}
		case "latency":
			if res.IsRelay() {
				if !res.RelayOK {
					continue
				}
			} else if !res.LatencyOK {
				continue
			}
		case "speed":
			if res.IsRelay() || !res.SpeedOK {
				continue
			}
		case "fail":
			if res.IsRelay() {
				if res.RelayOK {
					continue
				}
			} else if res.LatencyOK || res.SpeedOK {
				continue
			}
		}
		if minSpeed > 0 && (!res.HasSpeed() || res.SpeedMbps < minSpeed) {
			continue
		}
		if maxLatency > 0 {
			v, ok := latencyOf(res)
			if !ok || v > maxLatency {
				continue
			}
		}
		if query != "" {
			hay := strings.ToLower(res.IP + " " + res.SourceName + " " + res.Tag + " " + res.Region + " " + region.Name(res.Region) + " " + res.Carrier)
			if !strings.Contains(hay, query) {
				continue
			}
		}
		out = append(out, res)
	}
	sortResults(out, sortKey, dir)
	total := len(out)
	pages := (total + pageSize - 1) / pageSize
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
		"pages":    pages,
		"items":    out[start:end],
	})
}

func (s *Server) handleRegions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	summaries, _ := regionStats(s.st.Results(), s.st.Candidates(), s.st.Config().RegionPins)
	writeJSON(w, http.StatusOK, summaries)
}

func (s *Server) handleSources(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list := s.st.Sources()
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		var in struct {
			Name   string `json:"name"`
			URL    string `json:"url"`
			Type   string `json:"type"`
			Group  string `json:"group"`
			Format string `json:"format"`
			Region string `json:"region"`
		}
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		in.URL = strings.TrimSpace(in.URL)
		if in.URL == "" || !(strings.HasPrefix(in.URL, "http://") || strings.HasPrefix(in.URL, "https://")) {
			writeErr(w, http.StatusBadRequest, "来源地址必须以 http:// 或 https:// 开头")
			return
		}
		if in.Name == "" {
			in.Name = in.URL
		}
		typ, err := normalizeSourceType(in.Type)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		list := s.st.Sources()
		for _, src := range list {
			if src.URL == in.URL {
				writeErr(w, http.StatusBadRequest, "该来源地址已存在")
				return
			}
		}
		id := nextSourceID(list)
		list = append(list, model.Source{
			ID:      id,
			Name:    in.Name,
			URL:     in.URL,
			Type:    typ,
			Group:   strings.TrimSpace(in.Group),
			Format:  strings.TrimSpace(in.Format),
			Region:  strings.ToUpper(strings.TrimSpace(in.Region)),
			Enabled: true,
		})
		if err := s.st.SetSources(list); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 GET / POST")
	}
}

func normalizeSourceType(raw string) (string, error) {
	typ := strings.ToLower(strings.TrimSpace(raw))
	if typ == "" {
		return model.SourceCDN, nil
	}
	if typ != model.SourceCDN && typ != model.SourceRelay {
		return "", fmt.Errorf("来源类型只能是 cdn 或 relay")
	}
	return typ, nil
}

func nextSourceID(list []model.Source) string {
	max := 0
	for _, src := range list {
		if n, err := strconv.Atoi(strings.TrimPrefix(src.ID, "s")); err == nil && n > max {
			max = n
		}
	}
	return fmt.Sprintf("s%02d", max+1)
}

func (s *Server) handleSourceItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/sources/"), "/")
	if rest == "" {
		writeErr(w, http.StatusBadRequest, "缺少来源 ID")
		return
	}
	if rest == "refresh" {
		s.handleRefresh(w, r)
		return
	}
	id, action, _ := strings.Cut(rest, "/")
	if action == "refresh" {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
			return
		}
		if err := s.jobs.StartSourceOne(id); err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
		return
	}
	if action != "" {
		writeErr(w, http.StatusNotFound, "未知操作")
		return
	}
	list := s.st.Sources()
	idx := -1
	for i, src := range list {
		if src.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "来源不存在")
		return
	}
	switch r.Method {
	case http.MethodPut:
		var in struct {
			Name    *string `json:"name"`
			URL     *string `json:"url"`
			Enabled *bool   `json:"enabled"`
			Type    *string `json:"type"`
			Group   *string `json:"group"`
			Format  *string `json:"format"`
			Region  *string `json:"region"`
		}
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		if in.Name != nil {
			if v := strings.TrimSpace(*in.Name); v != "" {
				list[idx].Name = v
			}
		}
		if in.URL != nil {
			if v := strings.TrimSpace(*in.URL); strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				list[idx].URL = v
			} else {
				writeErr(w, http.StatusBadRequest, "来源地址必须以 http:// 或 https:// 开头")
				return
			}
		}
		if in.Enabled != nil {
			list[idx].Enabled = *in.Enabled
		}
		if in.Type != nil {
			typ, err := normalizeSourceType(*in.Type)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			list[idx].Type = typ
		}
		if in.Group != nil {
			list[idx].Group = strings.TrimSpace(*in.Group)
		}
		if in.Format != nil {
			list[idx].Format = strings.TrimSpace(*in.Format)
		}
		if in.Region != nil {
			list[idx].Region = strings.ToUpper(strings.TrimSpace(*in.Region))
		}
		if err := s.st.SetSources(list); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		writeJSON(w, http.StatusOK, list[idx])
	case http.MethodDelete:
		list = append(list[:idx], list[idx+1:]...)
		if err := s.st.SetSources(list); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		_ = s.st.PruneCandidates(id)
		s.st.DeleteSourceBody(id)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 PUT / DELETE")
	}
}

func (s *Server) handleSourcesBatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var in struct {
		IDs    []string `json:"ids"`
		Action string   `json:"action"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	selected := map[string]bool{}
	for _, id := range in.IDs {
		if id = strings.TrimSpace(id); id != "" {
			selected[id] = true
		}
	}
	if len(selected) == 0 {
		writeErr(w, http.StatusBadRequest, "未选择来源")
		return
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	list := s.st.Sources()
	matched := 0
	for i := range list {
		if selected[list[i].ID] {
			matched++
		}
	}
	if matched == 0 {
		writeErr(w, http.StatusNotFound, "所选来源不存在")
		return
	}
	switch action {
	case "enable", "disable":
		on := action == "enable"
		for i := range list {
			if selected[list[i].ID] {
				list[i].Enabled = on
			}
		}
		if err := s.st.SetSources(list); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "updated": matched})
	case "delete":
		keep := make([]model.Source, 0, len(list))
		removed := make([]string, 0, matched)
		for _, src := range list {
			if selected[src.ID] {
				removed = append(removed, src.ID)
				continue
			}
			keep = append(keep, src)
		}
		if err := s.st.SetSources(keep); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		for _, id := range removed {
			_ = s.st.PruneCandidates(id)
			s.st.DeleteSourceBody(id)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": len(removed)})
	default:
		writeErr(w, http.StatusBadRequest, "未知操作")
	}
}

func (s *Server) handleSourcePreview(w http.ResponseWriter, r *http.Request) {
	var src model.Source
	if r.Method == http.MethodGet {
		id := r.URL.Query().Get("id")
		list := s.st.Sources()
		found := false
		for _, item := range list {
			if item.ID == id {
				src = item
				found = true
				break
			}
		}
		if !found {
			writeErr(w, http.StatusNotFound, "来源不存在")
			return
		}
		body, cerr := s.st.SourceBody(id)
		if cerr != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":    false,
				"error": "尚无本地缓存，请先更新该来源",
			})
			return
		}
		cands := source.Parse(src, body)
		samples := cands
		if len(samples) > 20 {
			samples = samples[:20]
		}
		allLines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
		rawLines := make([]string, 0, 60)
		for _, line := range allLines {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			rawLines = append(rawLines, line)
			if len(rawLines) >= 60 {
				break
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"cached":    true,
			"count":     len(cands),
			"samples":   samples,
			"rawLines":  rawLines,
			"size":      len(body),
			"lineCount": len(allLines),
		})
		return
	} else if r.Method == http.MethodPost {
		var in struct {
			URL    string `json:"url"`
			Type   string `json:"type"`
			Group  string `json:"group"`
			Format string `json:"format"`
			Region string `json:"region"`
		}
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		in.URL = strings.TrimSpace(in.URL)
		if !(strings.HasPrefix(in.URL, "http://") || strings.HasPrefix(in.URL, "https://")) {
			writeErr(w, http.StatusBadRequest, "来源地址必须以 http:// 或 https:// 开头")
			return
		}
		typ, terr := normalizeSourceType(in.Type)
		if terr != nil {
			writeErr(w, http.StatusBadRequest, terr.Error())
			return
		}
		src = model.Source{
			URL:    in.URL,
			Type:   typ,
			Group:  strings.TrimSpace(in.Group),
			Format: strings.TrimSpace(in.Format),
			Region: strings.ToUpper(strings.TrimSpace(in.Region)),
		}
	} else {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 GET / POST")
		return
	}

	cfg := s.st.Config()
	proxyRaw := ""
	if cfg.ProxySource {
		proxyRaw = cfg.ProxyURL
	}
	client, err := netx.NewClient(25*time.Second, proxyRaw)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	body, err := source.Fetch(ctx, client, src.URL)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}
	cands := source.Parse(src, body)
	samples := cands
	if len(samples) > 20 {
		samples = samples[:20]
	}
	rawLines := make([]string, 0, 15)
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		rawLines = append(rawLines, line)
		if len(rawLines) >= 15 {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"count":    len(cands),
		"samples":  samples,
		"rawLines": rawLines,
		"size":     len(body),
	})
}

type subPayload struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	model.SubConfig
}

var subIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func normalizeSubID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", nil
	}
	if !subIDRe.MatchString(id) {
		return "", errors.New("订阅 ID 只能包含字母、数字、- 和 _，长度 1–32")
	}
	return id, nil
}

func normalizeSubPayload(in *subPayload) error {
	in.Name = strings.TrimSpace(in.Name)
	if len([]rune(in.Name)) > 60 {
		return errors.New("名称不能超过 60 个字符")
	}
	if len([]rune(in.Fmt)) > 300 {
		in.Fmt = string([]rune(in.Fmt)[:300])
	}
	if _, err := sub.Parse(sub.ConfigValues(in.SubConfig)); err != nil {
		return errors.New(sub.ErrLine(err.Error()))
	}
	return nil
}

func (s *Server) handleSubs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.st.Subs())
	case http.MethodPost:
		var in subPayload
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		if err := normalizeSubPayload(&in); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		customID, err := normalizeSubID(in.ID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		list := s.st.Subs()
		id := customID
		if id == "" {
			id = nextSubID(list)
		} else {
			for _, existing := range list {
				if existing.ID == id {
					writeErr(w, http.StatusConflict, "订阅 ID 已存在")
					return
				}
			}
		}
		now := time.Now()
		item := model.Subscription{
			ID:        id,
			Name:      in.Name,
			SubConfig: in.SubConfig,
			CreatedAt: now,
			UpdatedAt: now,
		}
		list = append(list, item)
		if err := s.st.SetSubs(list); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		writeJSON(w, http.StatusOK, item)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 GET / POST")
	}
}

func (s *Server) handleSubItem(w http.ResponseWriter, r *http.Request) {
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/subs/"), "/")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "缺少订阅 ID")
		return
	}
	list := s.st.Subs()
	idx := -1
	for i, item := range list {
		if item.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "订阅不存在")
		return
	}
	switch r.Method {
	case http.MethodPut:
		var in subPayload
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		if err := normalizeSubPayload(&in); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if in.ID != "" && in.ID != id {
			writeErr(w, http.StatusBadRequest, "订阅 ID 创建后不可修改")
			return
		}
		list[idx].Name = in.Name
		list[idx].SubConfig = in.SubConfig
		list[idx].UpdatedAt = time.Now()
		if err := s.st.SetSubs(list); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		writeJSON(w, http.StatusOK, list[idx])
	case http.MethodDelete:
		list = append(list[:idx], list[idx+1:]...)
		if err := s.st.SetSubs(list); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 PUT / DELETE")
	}
}

func nextSubID(list []model.Subscription) string {
	max := 0
	for _, item := range list {
		if n, err := strconv.Atoi(strings.TrimPrefix(item.ID, "s")); err == nil && n > max {
			max = n
		}
	}
	return fmt.Sprintf("s%02d", max+1)
}

func (s *Server) handleLatency(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	if err := s.jobs.StartLatency(); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
}

func (s *Server) handleSpeed(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	if err := s.jobs.StartSpeed(); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	if err := s.jobs.StartSource(); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	if err := s.jobs.StopAll(); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
}

func (s *Server) handleProxyTest(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.st.Config()
		writeJSON(w, http.StatusOK, map[string]string{
			"proxyUrl": cfg.ProxyURL,
			"testUrl":  cfg.ProxyTestURL,
		})
	case http.MethodPost:
		var in struct {
			ProxyURL string `json:"proxyUrl"`
			TestURL  string `json:"testUrl"`
		}
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		cfg := s.st.Config()
		proxy := strings.TrimSpace(in.ProxyURL)
		if proxy == "" {
			proxy = cfg.ProxyURL
		}
		target := strings.TrimSpace(in.TestURL)
		if target == "" {
			target = cfg.ProxyTestURL
		}
		if target == "" {
			target = "google.com"
		}
		res := netx.ProxyTest(r.Context(), proxy, target, 10*time.Second)
		writeJSON(w, http.StatusOK, res)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 GET / POST")
	}
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.st.Config())
	case http.MethodPut:
		cfg := s.st.Config()
		if err := decodeJSON(r, &cfg); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		if err := store.NormalizeConfig(&cfg); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.st.SetConfig(cfg); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		writeJSON(w, http.StatusOK, cfg)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 GET / PUT")
	}
}

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.st.Tasks())
	case http.MethodPost:
		var t model.Task
		if err := decodeJSON(r, &t); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		list := s.st.Tasks()
		t.ID = nextTaskID(list)
		if err := store.NormalizeTask(&t); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		list = append(list, t)
		if err := s.st.SetTasks(list); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		writeJSON(w, http.StatusOK, t)
	default:
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 GET / POST")
	}
}

func (s *Server) handleTaskItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/tasks/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		writeErr(w, http.StatusBadRequest, "缺少任务 ID")
		return
	}
	id, action, _ := strings.Cut(rest, "/")
	list := s.st.Tasks()
	idx := -1
	for i, t := range list {
		if t.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	if action == "stop" {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
			return
		}
		if err := s.jobs.StopTask(id); err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
		return
	}
	if action == "run" {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
			return
		}
		if err := s.jobs.StartTask(id); err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]bool{"started": true})
		return
	}
	if action != "" {
		writeErr(w, http.StatusNotFound, "未知操作")
		return
	}
	switch r.Method {
	case http.MethodPut:
		cur := list[idx]
		in := cur
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		in.ID = cur.ID
		in.LastRunAt = cur.LastRunAt
		in.LastMsg = cur.LastMsg
		in.LastCount = cur.LastCount
		if err := store.NormalizeTask(&in); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		list[idx] = in
		if err := s.st.SetTasks(list); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		writeJSON(w, http.StatusOK, in)
	case http.MethodDelete:
		list = append(list[:idx], list[idx+1:]...)
		if err := s.st.SetTasks(list); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 PUT / DELETE")
	}
}

func nextTaskID(list []model.Task) string {
	max := 0
	for _, t := range list {
		if n, err := strconv.Atoi(strings.TrimPrefix(t.ID, "t")); err == nil && n > max {
			max = n
		}
	}
	return fmt.Sprintf("t%02d", max+1)
}

func (s *Server) handleSubPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var in subPayload
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := normalizeSubPayload(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p, err := sub.Parse(sub.ConfigValues(in.SubConfig))
	if err != nil {
		writeErr(w, http.StatusBadRequest, sub.ErrLine(err.Error()))
		return
	}
	cfg := s.st.Config()
	cutoff := time.Now().Add(-time.Duration(cfg.ResultTTLMin) * time.Minute)
	cdn, relay := sub.BuildParts(model.FreshResults(s.st.Results(), cutoff), p)
	lines := append(cdn, relay...)
	preview := lines
	if len(preview) > 12 {
		preview = preview[:12]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":   len(lines),
		"cdn":     len(cdn),
		"relay":   len(relay),
		"preview": preview,
	})
}

func (s *Server) handleSub(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Type", "text/plain; charset=utf-8")
	header.Set("Cache-Control", "no-cache")

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		fmt.Fprintln(w, "# 仅支持 GET")
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/sub/"), "/")
	if id == "" || strings.Contains(id, "/") {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintln(w, "# 订阅不存在")
		return
	}
	var found *model.Subscription
	for _, item := range s.st.Subs() {
		if item.ID == id {
			cp := item
			found = &cp
			break
		}
	}
	if found == nil {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintln(w, "# 订阅不存在")
		return
	}
	p, err := sub.Parse(sub.ConfigValues(found.SubConfig))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintln(w, "# "+sub.ErrLine(err.Error()))
		return
	}
	cfg := s.st.Config()
	cutoff := time.Now().Add(-time.Duration(cfg.ResultTTLMin) * time.Minute)
	results := model.FreshResults(s.st.Results(), cutoff)
	if len(results) == 0 {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintln(w, "# 暂无测速数据，请等待后台完成测速")
		return
	}
	lines := sub.Build(results, p)
	if len(lines) == 0 {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintln(w, "# 暂无符合条件的节点")
		return
	}
	fmt.Fprintln(w, strings.Join(lines, "\n"))
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}
