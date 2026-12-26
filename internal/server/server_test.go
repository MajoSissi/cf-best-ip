package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cf-best-ip/internal/jobs"
	"cf-best-ip/internal/model"
	"cf-best-ip/internal/store"
)

func newTestServer(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	now := time.Now()
	if err := st.ReplacePool([]model.Candidate{
		{IP: "1.1.1.1", Port: 443, SourceID: "s01", RegionHint: "HK"},
		{IP: "2.2.2.2", Port: 443, SourceID: "s01", RegionHint: "JP"},
	}); err != nil {
		t.Fatalf("pool: %v", err)
	}
	if err := st.ReplaceResults([]model.Result{
		{IP: "1.1.1.1", Port: 443, Region: "HK", LatencyMs: 40, LatencyOK: true, SpeedMbps: 30, SpeedOK: true, TestedAt: now},
		{IP: "2.2.2.2", Port: 443, Region: "JP", LatencyMs: 80, LatencyOK: true, SpeedMbps: 50, SpeedOK: true, TestedAt: now},
	}); err != nil {
		t.Fatalf("results: %v", err)
	}
	jm := jobs.New(st)
	srv := httptest.NewServer(New(st, jm, WebFS{}).Handler())
	t.Cleanup(srv.Close)
	return srv, st
}

func postJSON(t *testing.T, url, method, payload string) (*http.Response, bytes.Buffer) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	_, _ = b.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	return resp, b
}

func createSub(t *testing.T, srv *httptest.Server, payload string) model.Subscription {
	t.Helper()
	resp, b := postJSON(t, srv.URL+"/api/subs", http.MethodPost, payload)
	if resp.StatusCode != 200 {
		t.Fatalf("create sub status=%d body=%s", resp.StatusCode, b.String())
	}
	var out model.Subscription
	if err := json.Unmarshal(b.Bytes(), &out); err != nil {
		t.Fatalf("decode sub: %v", err)
	}
	if out.ID == "" {
		t.Fatalf("empty id: %s", b.String())
	}
	return out
}

func TestSubEndpoint(t *testing.T) {
	srv, _ := newTestServer(t)
	created := createSub(t, srv, `{"name":"hk","type":"cdn","regions":["HK"],"cdnN":1}`)

	resp, err := http.Get(srv.URL + "/sub/" + created.ID)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	_, _ = b.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	got := b.String()
	if !strings.Contains(got, "1.1.1.1:443#") || strings.Contains(got, "2.2.2.2") {
		t.Errorf("unexpected body: %q", got)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("content-type = %q", ct)
	}

	// Editing keeps the same stable ID and URL.
	updResp, ub := postJSON(t, srv.URL+"/api/subs/"+created.ID, http.MethodPut, `{"name":"jp","type":"cdn","regions":["JP"],"cdnN":1}`)
	if updResp.StatusCode != 200 {
		t.Fatalf("update status=%d body=%s", updResp.StatusCode, ub.String())
	}
	var updated model.Subscription
	if err := json.Unmarshal(ub.Bytes(), &updated); err != nil || updated.ID != created.ID {
		t.Fatalf("id changed: %+v %v", updated, err)
	}
	resp2, err := http.Get(srv.URL + "/sub/" + created.ID)
	if err != nil {
		t.Fatal(err)
	}
	b.Reset()
	_, _ = b.ReadFrom(resp2.Body)
	_ = resp2.Body.Close()
	if !strings.Contains(b.String(), "2.2.2.2") || strings.Contains(b.String(), "1.1.1.1") {
		t.Errorf("updated body: %q", b.String())
	}

	// Invalid config is rejected on create.
	bad, badBody := postJSON(t, srv.URL+"/api/subs", http.MethodPost, `{"type":"cdn"}`)
	if bad.StatusCode != 400 || !strings.Contains(badBody.String(), "cdnN") {
		t.Errorf("bad config: status=%d body=%q", bad.StatusCode, badBody.String())
	}
	// Unknown ID returns 404.
	nf, err := http.Get(srv.URL + "/sub/nope")
	if err != nil {
		t.Fatal(err)
	}
	_ = nf.Body.Close()
	if nf.StatusCode != 404 {
		t.Errorf("unknown id status = %d", nf.StatusCode)
	}
}

func TestSubCustomID(t *testing.T) {
	srv, _ := newTestServer(t)
	created := createSub(t, srv, `{"id":"hk-fast","name":"自定义","type":"cdn","regions":["HK"],"cdnN":1}`)
	if created.ID != "hk-fast" {
		t.Fatalf("id = %q", created.ID)
	}
	dup, b := postJSON(t, srv.URL+"/api/subs", http.MethodPost, `{"id":"hk-fast","type":"cdn","regions":["HK"],"cdnN":1}`)
	if dup.StatusCode != 409 {
		t.Errorf("dup status=%d body=%s", dup.StatusCode, b.String())
	}
	bad, _ := postJSON(t, srv.URL+"/api/subs", http.MethodPost, `{"id":"a/b","type":"cdn","cdnN":1}`)
	if bad.StatusCode != 400 {
		t.Errorf("bad id status=%d", bad.StatusCode)
	}
	auto := createSub(t, srv, `{"type":"cdn","regions":["HK"],"cdnN":1}`)
	if auto.ID == "" || auto.ID == "hk-fast" {
		t.Errorf("auto id = %q", auto.ID)
	}
	upd, ub := postJSON(t, srv.URL+"/api/subs/hk-fast", http.MethodPut, `{"id":"other","type":"cdn","regions":["HK"],"cdnN":1}`)
	if upd.StatusCode != 400 || !strings.Contains(ub.String(), "不可修改") {
		t.Errorf("put id change: status=%d body=%s", upd.StatusCode, ub.String())
	}
	resp, err := http.Get(srv.URL + "/sub/hk-fast")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("custom sub: %v %v", err, resp)
	}
	_ = resp.Body.Close()
}

func TestSubSortPriority(t *testing.T) {
	srv, _ := newTestServer(t)
	created := createSub(t, srv, `{"type":"cdn","regions":["HK"],"cdnN":1,"cdnSort":"latency"}`)
	resp, err := http.Get(srv.URL + "/sub/" + created.ID)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	_, _ = b.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(b.String(), "1.1.1.1") {
		t.Errorf("latency priority body = %q", b.String())
	}
	if got := resp.Header.Get("profile-update-interval"); got != "" {
		t.Errorf("profile-update-interval should be absent, got %q", got)
	}
	bad, _ := postJSON(t, srv.URL+"/api/subs", http.MethodPost, `{"type":"cdn","cdnN":1,"cdnSort":"bad"}`)
	if bad.StatusCode != 400 {
		t.Errorf("bad sort status = %d", bad.StatusCode)
	}
}

func TestSubPreviewPOST(t *testing.T) {
	srv, _ := newTestServer(t)
	resp, b := postJSON(t, srv.URL+"/api/sub/preview", http.MethodPost, `{"type":"cdn","regions":["HK"],"cdnN":1}`)
	if resp.StatusCode != 200 {
		t.Fatalf("preview status=%d body=%s", resp.StatusCode, b.String())
	}
	var out struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(b.Bytes(), &out); err != nil || out.Total != 1 {
		t.Errorf("preview = %s (%v)", b.String(), err)
	}
}

func TestOverviewAndResults(t *testing.T) {
	srv, _ := newTestServer(t)
	resp, err := http.Get(srv.URL + "/api/overview")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var ov overview
	if err := json.NewDecoder(resp.Body).Decode(&ov); err != nil {
		t.Fatal(err)
	}
	if ov.Results != 2 || ov.Candidates != 2 {
		t.Errorf("counts: %+v", ov)
	}
	if ov.Best == nil || ov.Best.SpeedMbps != 50 {
		t.Errorf("best: %+v", ov.Best)
	}
	if len(ov.TopRegions) != 2 {
		t.Errorf("top regions: %+v", ov.TopRegions)
	}

	r2, err := http.Get(srv.URL + "/api/results?sort=latency&region=HK")
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Body.Close()
	var body struct {
		Total int            `json:"total"`
		Items []model.Result `json:"items"`
	}
	if err := json.NewDecoder(r2.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 1 || body.Items[0].IP != "1.1.1.1" {
		t.Errorf("filtered results: %+v", body)
	}
}

func TestSourcesCRUD(t *testing.T) {
	srv, st := newTestServer(t)
	before := len(st.Sources())

	payload := `{"name":"测试源","url":"https://example.com/ips.txt","type":"relay","group":"ProxyIP"}`
	resp, err := http.Post(srv.URL+"/api/sources", "application/json", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if resp.StatusCode != 200 || created.ID == "" {
		t.Fatalf("create: status=%d id=%q", resp.StatusCode, created.ID)
	}
	if len(st.Sources()) != before+1 {
		t.Fatalf("source not added")
	}
	for _, s := range st.Sources() {
		if s.ID == created.ID && (s.Type != model.SourceRelay || s.Group != "ProxyIP") {
			t.Errorf("source type/group not saved: %+v", s)
		}
	}
	badType, _ := http.Post(srv.URL+"/api/sources", "application/json", strings.NewReader(`{"url":"https://example.com/ips2.txt","type":"weird"}`))
	badType.Body.Close()
	if badType.StatusCode != 400 {
		t.Errorf("invalid type status = %d", badType.StatusCode)
	}

	dup, _ := http.Post(srv.URL+"/api/sources", "application/json", strings.NewReader(payload))
	dup.Body.Close()
	if dup.StatusCode != 400 {
		t.Errorf("duplicate status = %d", dup.StatusCode)
	}

	bad, _ := http.Post(srv.URL+"/api/sources", "application/json", strings.NewReader(`{"url":"ftp://x"}`))
	bad.Body.Close()
	if bad.StatusCode != 400 {
		t.Errorf("invalid url status = %d", bad.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/sources/"+created.ID, strings.NewReader(`{"enabled":false}`))
	req.Header.Set("Content-Type", "application/json")
	upd, _ := http.DefaultClient.Do(req)
	upd.Body.Close()
	if upd.StatusCode != 200 {
		t.Fatalf("update status = %d", upd.StatusCode)
	}
	for _, s := range st.Sources() {
		if s.ID == created.ID && s.Enabled {
			t.Errorf("source should be disabled")
		}
	}

	del, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/sources/"+created.ID, nil)
	dresp, _ := http.DefaultClient.Do(del)
	dresp.Body.Close()
	if dresp.StatusCode != 200 || len(st.Sources()) != before {
		t.Errorf("delete failed: status=%d count=%d", dresp.StatusCode, len(st.Sources()))
	}
}

func TestTasksCRUD(t *testing.T) {
	srv, _ := newTestServer(t)
	resp, err := http.Get(srv.URL + "/api/tasks")
	if err != nil {
		t.Fatal(err)
	}
	var list []model.Task
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(list) < 2 {
		t.Fatalf("default tasks = %+v", list)
	}

	payload := `{"name":"香港延迟","type":"latency","regions":["hk","JP"],"mode":"cron","cron":"0 * * * *","intervalMin":60,"concurrency":8,"timeoutSec":5,"limit":100,"enabled":true}`
	cr, err := http.Post(srv.URL+"/api/tasks", "application/json", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	var created model.Task
	if err := json.NewDecoder(cr.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	cr.Body.Close()
	if cr.StatusCode != 200 || created.ID == "" {
		t.Fatalf("create task: status=%d body=%+v", cr.StatusCode, created)
	}
	if len(created.Regions) != 2 || created.Regions[0] != "HK" {
		t.Errorf("regions = %v", created.Regions)
	}

	bad, _ := http.Post(srv.URL+"/api/tasks", "application/json", strings.NewReader(`{"name":"x","type":"latency","mode":"cron","cron":"bad","intervalMin":60,"concurrency":8,"timeoutSec":5,"limit":100}`))
	bad.Body.Close()
	if bad.StatusCode != 400 {
		t.Errorf("invalid cron status = %d", bad.StatusCode)
	}

	updReq, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/tasks/"+created.ID, strings.NewReader(`{"name":"香港延迟2","type":"speed","regions":["HK"],"mode":"interval","intervalMin":30,"concurrency":8,"timeoutSec":5,"limit":100,"bytes":100000,"maxLatencyMs":150,"requireLatency":true,"enabled":true}`))
	updReq.Header.Set("Content-Type", "application/json")
	upd, err := http.DefaultClient.Do(updReq)
	if err != nil {
		t.Fatal(err)
	}
	var updated model.Task
	_ = json.NewDecoder(upd.Body).Decode(&updated)
	upd.Body.Close()
	if upd.StatusCode != 200 || updated.Type != "speed" || !updated.RequireLatency || updated.MaxLatencyMs != 150 {
		t.Errorf("update task: status=%d body=%+v", upd.StatusCode, updated)
	}

	run, err := http.Post(srv.URL+"/api/tasks/"+created.ID+"/run", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	run.Body.Close()
	if run.StatusCode != http.StatusAccepted {
		t.Errorf("run task status = %d", run.StatusCode)
	}

	del, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/tasks/"+created.ID, nil)
	dresp, _ := http.DefaultClient.Do(del)
	dresp.Body.Close()
	if dresp.StatusCode != 200 {
		t.Errorf("delete task status = %d", dresp.StatusCode)
	}
}

func TestConfigValidated(t *testing.T) {
	srv, _ := newTestServer(t)
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/config", strings.NewReader(`{"latencyConcurrency":0}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Errorf("invalid config status = %d", resp.StatusCode)
	}
}

func TestOverviewRegionCandidatesFromPool(t *testing.T) {
	srv, st := newTestServer(t)
	pool := []model.Candidate{
		{IP: "1.1.1.1", Port: 443, SourceID: "s01", RegionHint: "HK"},
		{IP: "2.2.2.2", Port: 443, SourceID: "s01", RegionHint: "JP"},
		{IP: "3.3.3.3", Port: 443, SourceID: "s01", RegionHint: "HK"},
		{IP: "4.4.4.4", Port: 443, SourceID: "s01"}, // no hint, not yet tested
	}
	if err := st.ReplacePool(pool); err != nil {
		t.Fatalf("pool: %v", err)
	}
	resp, err := http.Get(srv.URL + "/api/overview")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var ov overview
	if err := json.NewDecoder(resp.Body).Decode(&ov); err != nil {
		t.Fatal(err)
	}
	if ov.Unlabeled != 1 {
		t.Errorf("unlabeled=%d, want 1", ov.Unlabeled)
	}
	got := map[string]int{}
	for _, rs := range ov.TopRegions {
		got[rs.Code] = rs.Candidates
	}
	if got["HK"] != 2 || got["JP"] != 1 {
		t.Errorf("region candidates=%v, want HK=2 JP=1", got)
	}
}
