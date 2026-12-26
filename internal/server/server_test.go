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

func TestSubEndpoint(t *testing.T) {
	srv, _ := newTestServer(t)

	resp, err := http.Get(srv.URL + "/sub?regions=HK&cdnN=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b bytes.Buffer
	_, _ = b.ReadFrom(resp.Body)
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

	resp2, err := http.Get(srv.URL + "/sub?cdnN=abc")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	b.Reset()
	_, _ = b.ReadFrom(resp2.Body)
	if resp2.StatusCode != 400 || !strings.Contains(b.String(), "cdnN") {
		t.Errorf("bad param: status=%d body=%q", resp2.StatusCode, b.String())
	}

	resp3, err := http.Get(srv.URL + "/sub?regions=HK")
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	b.Reset()
	_, _ = b.ReadFrom(resp3.Body)
	if resp3.StatusCode != 400 || !strings.Contains(b.String(), "cdnN") {
		t.Errorf("missing cdnN: status=%d body=%q", resp3.StatusCode, b.String())
	}
}

func TestSubSortPriority(t *testing.T) {
	srv, _ := newTestServer(t)
	resp, err := http.Get(srv.URL + "/sub?regions=HK&cdnN=1&cdnSort=latency")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b bytes.Buffer
	_, _ = b.ReadFrom(resp.Body)
	if !strings.Contains(b.String(), "1.1.1.1") {
		t.Errorf("latency priority body = %q", b.String())
	}
	if got := resp.Header.Get("profile-update-interval"); got != "" {
		t.Errorf("profile-update-interval should be absent, got %q", got)
	}
	resp2, err := http.Get(srv.URL + "/sub?cdnSort=bad&cdnN=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != 400 {
		t.Errorf("bad sort status = %d", resp2.StatusCode)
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

	payload := `{"name":"测试源","url":"https://example.com/ips.txt"}`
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
