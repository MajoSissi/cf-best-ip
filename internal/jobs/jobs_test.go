package jobs

import (
	"fmt"
	"testing"
	"time"

	"cf-best-ip/internal/model"
	"cf-best-ip/internal/store"
)

func TestPickTaskCandidatesBalancedAllocation(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	var pool []model.Candidate
	add := func(cc string, n int) {
		for i := 0; i < n; i++ {
			pool = append(pool, model.Candidate{
				IP:         fmt.Sprintf("10.%d.%d.%d", len(cc), i/250, i%250+1),
				Port:       443,
				RegionHint: cc,
				SourceID:   "s01",
			})
		}
	}
	add("US", 1300)
	add("GB", 300)
	add("HK", 10)
	add("JP", 29)
	if err := st.ReplacePool(pool); err != nil {
		t.Fatalf("pool: %v", err)
	}
	m := New(st)
	task := model.Task{
		Name:         "balanced",
		Type:         model.TaskLatency,
		Limit:        800,
		MinPerRegion: 100,
	}
	got := m.pickTaskCandidates(task, st.Config(), nil, task.Limit)
	if len(got) != 800 {
		t.Fatalf("picked %d candidates, want 800", len(got))
	}
	per := map[string]int{}
	for _, c := range got {
		per[c.RegionHint]++
	}
	want := map[string]int{"US": 461, "GB": 300, "HK": 10, "JP": 29}
	for cc, n := range want {
		if per[cc] != n {
			t.Errorf("region %s picked %d, want %d (all=%v)", cc, per[cc], n, per)
		}
	}
}

func TestTaskSummaryCountsAddUp(t *testing.T) {
	msg := taskSummary("延迟测试", 10, 6, 1, 3, 2*time.Second, false)
	want := "延迟测试 10 条，成功 6 条，失败 1 条，超时 3 条，用时 2.0s"
	if msg != want {
		t.Fatalf("msg = %q, want %q", msg, want)
	}
	msg = taskSummary("测速", 4, 1, 2, 1, time.Second, true)
	want = "测速已强制停止 4 条，成功 1 条，失败 2 条，超时 1 条，用时 1.0s"
	if msg != want {
		t.Fatalf("msg = %q, want %q", msg, want)
	}
}

func TestPickTaskCandidatesFloorOverLimit(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	var pool []model.Candidate
	for _, cc := range []string{"US", "HK", "JP"} {
		for i := 0; i < 50; i++ {
			pool = append(pool, model.Candidate{
				IP:         fmt.Sprintf("10.%d.0.%d", len(cc), i+1),
				Port:       443,
				RegionHint: cc,
				SourceID:   "s01",
			})
		}
	}
	if err := st.ReplacePool(pool); err != nil {
		t.Fatalf("pool: %v", err)
	}
	m := New(st)
	task := model.Task{Name: "scaled", Type: model.TaskLatency, Limit: 30, MinPerRegion: 20}
	got := m.pickTaskCandidates(task, st.Config(), nil, task.Limit)
	if len(got) != 30 {
		t.Fatalf("picked %d candidates, want 30", len(got))
	}
}

func TestPickTaskCandidatesSkip(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	var pool []model.Candidate
	for i := 0; i < 10; i++ {
		pool = append(pool, model.Candidate{
			IP: fmt.Sprintf("10.0.0.%d", i+1), Port: 443, RegionHint: "HK", SourceID: "s01",
		})
	}
	if err := st.ReplacePool(pool); err != nil {
		t.Fatalf("pool: %v", err)
	}
	m := New(st)
	task := model.Task{Name: "skip", Type: model.TaskLatency, Limit: 5}
	first := m.pickTaskCandidates(task, st.Config(), nil, 5)
	if len(first) != 5 {
		t.Fatalf("first pick = %d, want 5", len(first))
	}
	skip := map[string]bool{}
	for _, c := range first {
		skip[c.Key()] = true
	}
	next := m.pickTaskCandidates(task, st.Config(), skip, 5)
	if len(next) != 5 {
		t.Fatalf("second pick = %d, want 5", len(next))
	}
	for _, c := range next {
		if skip[c.Key()] {
			t.Errorf("second pick returned already-tested candidate %s", c.Key())
		}
	}
}

func TestPickTaskCandidatesRelayOnly(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	var pool []model.Candidate
	for i := 0; i < 5; i++ {
		pool = append(pool,
			model.Candidate{IP: fmt.Sprintf("10.1.0.%d", i+1), Port: 443, RegionHint: "HK", SourceID: "s01"},
			model.Candidate{IP: fmt.Sprintf("10.2.0.%d", i+1), Port: 443, Kind: model.KindRelay, RegionHint: "HK", SourceID: "s02"},
		)
	}
	if err := st.ReplacePool(pool); err != nil {
		t.Fatalf("pool: %v", err)
	}
	m := New(st)
	relayTask := model.Task{Name: "relay", Type: model.TaskRelay, Limit: 10}
	got := m.pickTaskCandidates(relayTask, st.Config(), nil, 10)
	if len(got) != 5 {
		t.Fatalf("relay pick = %d, want 5", len(got))
	}
	for _, c := range got {
		if c.Kind != model.KindRelay {
			t.Errorf("non-relay candidate picked for relay task: %+v", c)
		}
	}
	latencyTask := model.Task{Name: "latency", Type: model.TaskLatency, Limit: 10}
	for _, c := range m.pickTaskCandidates(latencyTask, st.Config(), nil, 10) {
		if c.Kind == model.KindRelay {
			t.Errorf("relay candidate picked for latency task: %+v", c)
		}
	}
}

func TestPickTaskCandidatesUnlabeledRegion(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	var pool []model.Candidate
	for i := 0; i < 5; i++ {
		pool = append(pool, model.Candidate{IP: fmt.Sprintf("10.9.0.%d", i+1), Port: 443, SourceID: "s01"})
	}
	pool = append(pool, model.Candidate{IP: "10.9.1.1", Port: 443, SourceID: "s01", RegionHint: "HK"})
	if err := st.ReplacePool(pool); err != nil {
		t.Fatalf("pool: %v", err)
	}
	m := New(st)
	// Region filter without OT must skip unlabeled candidates.
	got := m.pickTaskCandidates(model.Task{Type: model.TaskLatency, Regions: []string{"HK"}, Limit: 10}, st.Config(), nil, 10)
	if len(got) != 1 {
		t.Fatalf("HK-only picked %d, want 1", len(got))
	}
	// OT selects unlabeled candidates explicitly.
	got = m.pickTaskCandidates(model.Task{Type: model.TaskLatency, Regions: []string{"OT"}, Limit: 10}, st.Config(), nil, 10)
	if len(got) != 5 {
		t.Fatalf("OT picked %d, want 5", len(got))
	}
}
