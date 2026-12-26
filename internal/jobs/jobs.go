// Package jobs runs the periodic source refresh, latency test and speed test
// jobs. The three jobs are independent and can be enabled/disabled and
// scheduled separately.
package jobs

import (
	"context"
	"fmt"
	"log"
	"math/rand/v2"
	"sort"
	"strings"
	"sync"
	"time"

	"cf-best-ip/internal/cron"
	"cf-best-ip/internal/model"
	"cf-best-ip/internal/netx"
	"cf-best-ip/internal/source"
	"cf-best-ip/internal/store"
	"cf-best-ip/internal/tester"
)

// Manager owns the background schedules.
type Manager struct {
	st *store.Store

	mu           sync.Mutex
	sourceOn     bool
	sourceCancel context.CancelFunc
	queue        []string
	queued       map[string]bool
	workerOn     bool
	runID        string
	runCancel    context.CancelFunc

	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

// New returns a Manager.
func New(st *store.Store) *Manager {
	return &Manager{st: st}
}

// Start runs the scheduler loop until ctx is cancelled.
func (m *Manager) Start(ctx context.Context) {
	m.ctx, m.cancel = context.WithCancel(ctx)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		m.tick()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-ticker.C:
				m.tick()
			}
		}
	}()
}

// Stop cancels running jobs and waits for the loop to exit.
func (m *Manager) Stop() {
	if m.cancel != nil {
		m.cancel()
	}
	m.wg.Wait()
}

func due(last time.Time, intervalMin int, now time.Time) bool {
	return last.IsZero() || now.Sub(last) >= time.Duration(intervalMin)*time.Minute
}

// dueSchedule reports whether a job is due under its chosen mode. In interval
// mode it checks the last run time against intervalMin; in cron mode it checks
// whether the next scheduled occurrence after the last run has passed. A job
// that never ran is due immediately in both modes.
func dueSchedule(mode string, last time.Time, intervalMin int, cronExpr string, now time.Time) bool {
	if mode == model.ScheduleCron {
		if last.IsZero() {
			return true
		}
		sch, err := cron.Parse(cronExpr)
		if err != nil {
			log.Printf("invalid cron %q: %v", cronExpr, err)
			return false
		}
		next, ok := sch.Next(last)
		return ok && !next.After(now)
	}
	return due(last, intervalMin, now)
}

// lastRun returns the most recent run timestamp, preferring RunAt (which is
// written by new versions) and falling back to the older *At field.
func lastRun(runAt, at time.Time) time.Time {
	if runAt.After(at) {
		return runAt
	}
	return at
}

// NextRun returns when a job scheduled in mode will next run, or the zero time
// when it cannot be determined (invalid cron expression or never scheduled).
func NextRun(mode string, last time.Time, intervalMin int, cronExpr string, now time.Time) time.Time {
	if mode == model.ScheduleCron {
		sch, err := cron.Parse(cronExpr)
		if err != nil {
			return time.Time{}
		}
		base := last
		if base.IsZero() {
			base = now.Add(-time.Minute)
		}
		next, ok := sch.Next(base)
		if !ok {
			return time.Time{}
		}
		return next
	}
	if last.IsZero() {
		return now
	}
	return last.Add(time.Duration(intervalMin) * time.Minute)
}

// pruneExpiredResults drops results whose latest test is older than the
// configured retention window so stale entries leave the results page and
// subscription endpoints.
func (m *Manager) pruneExpiredResults(cfg model.Config, now time.Time) {
	results := m.st.Results()
	if len(results) == 0 {
		return
	}
	cutoff := now.Add(-time.Duration(cfg.ResultTTLMin) * time.Minute)
	fresh := model.FreshResults(results, cutoff)
	if len(fresh) == len(results) {
		return
	}
	if err := m.st.ReplaceResults(fresh); err != nil {
		log.Printf("prune results: %v", err)
	}
}

func (m *Manager) tick() {
	cfg := m.st.Config()
	st := m.st.State()
	now := time.Now()
	m.pruneExpiredResults(cfg, now)

	if !st.SourceRunning && dueSchedule(cfg.SourceMode, lastRun(st.LastSourceRunAt, st.LastSourceAt), cfg.SourceIntervalMin, cfg.SourceCron, now) {
		m.StartSource()
	}
	// Tests only run after the first source refresh has populated the pool.
	if st.LastSourceAt.IsZero() {
		return
	}
	m.mu.Lock()
	busy := m.workerOn || len(m.queue) > 0
	m.mu.Unlock()
	if busy {
		return
	}
	for _, task := range m.st.Tasks() {
		if !task.Enabled {
			continue
		}
		if dueSchedule(task.Mode, task.LastRunAt, task.IntervalMin, task.Cron, now) {
			_ = m.StartTask(task.ID)
			break
		}
	}
}

func (m *Manager) background(fn func(context.Context) error) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		ctx := m.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		if err := fn(ctx); err != nil {
			log.Printf("job: %v", err)
		}
	}()
}

// StartSource launches a source refresh in the background.
func (m *Manager) StartSource() error {
	m.mu.Lock()
	if m.sourceOn {
		m.mu.Unlock()
		return fmt.Errorf("来源更新正在运行")
	}
	ctx, cancel := context.WithCancel(m.baseCtxLocked())
	m.sourceOn = true
	m.sourceCancel = cancel
	m.mu.Unlock()

	m.background(func(context.Context) error {
		defer func() {
			cancel()
			m.mu.Lock()
			m.sourceOn = false
			m.sourceCancel = nil
			m.mu.Unlock()
		}()
		return m.refreshSources(ctx)
	})
	return nil
}

// baseCtxLocked returns the manager context; callers must hold m.mu.
func (m *Manager) baseCtxLocked() context.Context {
	if m.ctx != nil {
		return m.ctx
	}
	return context.Background()
}

func (m *Manager) findSource(id string) (model.Source, bool) {
	for _, src := range m.st.Sources() {
		if src.ID == id {
			return src, true
		}
	}
	return model.Source{}, false
}

// StartSourceOne refreshes a single source in the background, keeping the
// candidates of the other sources untouched.
func (m *Manager) StartSourceOne(id string) error {
	src, ok := m.findSource(id)
	if !ok {
		return fmt.Errorf("来源不存在")
	}
	m.mu.Lock()
	if m.sourceOn {
		m.mu.Unlock()
		return fmt.Errorf("来源更新正在运行")
	}
	ctx, cancel := context.WithCancel(m.baseCtxLocked())
	m.sourceOn = true
	m.sourceCancel = cancel
	m.mu.Unlock()

	m.background(func(context.Context) error {
		defer func() {
			cancel()
			m.mu.Lock()
			m.sourceOn = false
			m.sourceCancel = nil
			m.mu.Unlock()
		}()
		return m.refreshSourceOne(ctx, src)
	})
	return nil
}

// StartTask queues a test task for execution. Test tasks never run
// concurrently: queued tasks execute one after another in the background.
func (m *Manager) StartTask(id string) error {
	if _, ok := m.findTask(id); !ok {
		return fmt.Errorf("任务不存在")
	}
	if len(m.st.Candidates()) == 0 {
		return fmt.Errorf("候选池为空，请先更新来源")
	}
	m.mu.Lock()
	if m.queued == nil {
		m.queued = map[string]bool{}
	}
	if m.queued[id] {
		m.mu.Unlock()
		return fmt.Errorf("任务已在队列中")
	}
	m.queue = append(m.queue, id)
	m.queued[id] = true
	if !m.workerOn {
		m.workerOn = true
		m.mu.Unlock()
		m.background(func(ctx context.Context) error {
			m.worker(ctx)
			return nil
		})
		return nil
	}
	m.mu.Unlock()
	return nil
}

// worker drains the task queue sequentially. The workerOn flag is cleared
// under the same lock that observes an empty queue, so a task queued at the
// last moment always gets picked up.
func (m *Manager) worker(ctx context.Context) {
	for {
		m.mu.Lock()
		if len(m.queue) == 0 {
			m.workerOn = false
			m.mu.Unlock()
			return
		}
		id := m.queue[0]
		m.queue = m.queue[1:]
		delete(m.queued, id)
		m.mu.Unlock()
		task, ok := m.findTask(id)
		if !ok {
			continue
		}
		tctx, cancel := context.WithCancel(ctx)
		m.mu.Lock()
		m.runID = task.ID
		m.runCancel = cancel
		m.mu.Unlock()
		err := m.runTask(tctx, task)
		cancel()
		m.mu.Lock()
		m.runID = ""
		m.runCancel = nil
		m.mu.Unlock()
		if err != nil {
			log.Printf("task %s: %v", task.Name, err)
		}
		if ctx.Err() != nil {
			m.mu.Lock()
			m.workerOn = false
			m.queue = nil
			m.queued = map[string]bool{}
			m.mu.Unlock()
			return
		}
	}
}

// RunTask runs a test task synchronously. It fails when another test task is
// already running so tests never overlap.
func (m *Manager) RunTask(ctx context.Context, id string) error {
	task, ok := m.findTask(id)
	if !ok {
		return fmt.Errorf("任务不存在")
	}
	m.mu.Lock()
	if m.workerOn {
		m.mu.Unlock()
		return fmt.Errorf("已有测试任务在运行")
	}
	rctx, cancel := context.WithCancel(ctx)
	m.workerOn = true
	m.runID = task.ID
	m.runCancel = cancel
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		m.workerOn = false
		m.runID = ""
		m.runCancel = nil
		m.mu.Unlock()
	}()
	return m.runTask(rctx, task)
}

// StopTask force-stops one task. If it is running its context is cancelled;
// if it is only queued it is removed from the queue.
func (m *Manager) StopTask(id string) error {
	m.mu.Lock()
	removed := false
	if m.queued[id] {
		kept := make([]string, 0, len(m.queue))
		for _, qid := range m.queue {
			if qid != id {
				kept = append(kept, qid)
			}
		}
		m.queue = kept
		delete(m.queued, id)
		removed = true
	}
	var cancel context.CancelFunc
	if m.runID == id {
		cancel = m.runCancel
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
		return nil
	}
	if removed {
		return nil
	}
	return fmt.Errorf("任务未在运行")
}

// StopAll force-stops the source refresh and the running test task, and
// clears the pending test queue.
func (m *Manager) StopAll() error {
	m.mu.Lock()
	sourceCancel := m.sourceCancel
	runCancel := m.runCancel
	hadQueue := len(m.queue) > 0
	m.queue = nil
	m.queued = map[string]bool{}
	m.mu.Unlock()
	if sourceCancel != nil {
		sourceCancel()
	}
	if runCancel != nil {
		runCancel()
	}
	if sourceCancel == nil && runCancel == nil && !hadQueue {
		return fmt.Errorf("没有正在运行的任务")
	}
	return nil
}

func (m *Manager) findTask(id string) (model.Task, bool) {
	for _, t := range m.st.Tasks() {
		if t.ID == id {
			return t, true
		}
	}
	return model.Task{}, false
}

// StartLatency queues the first latency task.
func (m *Manager) StartLatency() error {
	for _, t := range m.st.Tasks() {
		if t.Type == model.TaskLatency {
			return m.StartTask(t.ID)
		}
	}
	return fmt.Errorf("没有延迟测试任务")
}

// StartSpeed queues the first speed task.
func (m *Manager) StartSpeed() error {
	for _, t := range m.st.Tasks() {
		if t.Type == model.TaskSpeed {
			return m.StartTask(t.ID)
		}
	}
	return fmt.Errorf("没有测速任务")
}

// RefreshSources synchronously refreshes sources.
func (m *Manager) RefreshSources(ctx context.Context) error {
	m.mu.Lock()
	if m.sourceOn {
		m.mu.Unlock()
		return fmt.Errorf("来源更新正在运行")
	}
	m.sourceOn = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.sourceOn = false
		m.mu.Unlock()
	}()
	return m.refreshSources(ctx)
}

func (m *Manager) refreshSources(ctx context.Context) error {
	_ = m.st.UpdateState(func(s *model.State) {
		s.SourceRunning = true
		s.LastSourceMsg = "正在拉取来源"
	})
	start := time.Now()
	cfg := m.st.Config()

	proxyRaw := ""
	if cfg.ProxySource {
		proxyRaw = cfg.ProxyURL
	}
	client, err := netx.NewClient(25*time.Second, proxyRaw)
	if err != nil {
		_ = m.st.UpdateState(func(s *model.State) {
			s.SourceRunning = false
			s.LastSourceMsg = err.Error()
		})
		return err
	}

	sources := m.st.Sources()
	// Keep the previous pool so a failed or empty source retains its old
	// candidates instead of wiping them.
	prev := map[string][]model.Candidate{}
	for _, c := range m.st.Candidates() {
		prev[c.SourceID] = append(prev[c.SourceID], c)
	}

	lists := make([][]model.Candidate, len(sources))
	updated := make([]model.Source, len(sources))
	copy(updated, sources)

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		sem     = make(chan struct{}, 6)
		failed  int
		countOK int
	)
	for i := range sources {
		src := sources[i]
		if !src.Enabled {
			// Disabled sources keep whatever was collected before.
			lists[i] = prev[src.ID]
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, src model.Source) {
			defer wg.Done()
			defer func() { <-sem }()
			cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			body, ferr := source.Fetch(cctx, client, src.URL)
			if ferr == nil {
				_ = m.st.SaveSourceBody(src.ID, body)
			}
			if ferr != nil {
				mu.Lock()
				failed++
				updated[i].LastError = ferr.Error()
				updated[i].LastCheck = time.Now()
				lists[i] = prev[src.ID]
				mu.Unlock()
				return
			}
			cands := source.Parse(src, body)
			if len(cands) == 0 {
				mu.Lock()
				failed++
				updated[i].LastError = "未解析到有效 IP"
				updated[i].LastCheck = time.Now()
				lists[i] = prev[src.ID]
				mu.Unlock()
				return
			}
			mu.Lock()
			updated[i].LastError = ""
			updated[i].LastFetch = time.Now()
			updated[i].LastCheck = time.Now()
			updated[i].Count = len(cands)
			lists[i] = cands
			countOK++
			mu.Unlock()
		}(i, src)
	}
	wg.Wait()

	if ctx.Err() != nil {
		_ = m.st.UpdateState(func(s *model.State) {
			s.SourceRunning = false
			s.LastSourceMsg = "来源更新已强制停止"
		})
		return ctx.Err()
	}

	merged := source.Merge(lists)
	if err := m.st.SetSources(updated); err != nil {
		return err
	}
	if err := m.st.ReplacePool(merged); err != nil {
		return err
	}
	m.seedRelays(merged)
	msg := fmt.Sprintf("来源成功 %d 个，失败 %d 个，候选 %d 条，用时 %.1fs", countOK, failed, len(merged), time.Since(start).Seconds())
	if countOK == 0 {
		msg = fmt.Sprintf("全部来源拉取失败（%d 个），保留旧数据", failed)
	}
	elapsed := time.Since(start).Seconds()
	_ = m.st.UpdateState(func(s *model.State) {
		s.SourceRunning = false
		s.LastSourceAt = time.Now()
		s.LastSourceRunAt = time.Now()
		s.LastSourceMsg = msg
		s.LastSourceCount = len(merged)
		s.LastSourceOK = countOK
		s.LastSourceFail = failed
		s.LastSourceSecs = elapsed
	})
	log.Printf("source refresh done: %s", msg)
	return nil
}

// refreshSourceOne refreshes one source and merges its candidates back into
// the pool, preserving candidates from every other source.
func (m *Manager) refreshSourceOne(ctx context.Context, src model.Source) error {
	_ = m.st.UpdateState(func(s *model.State) {
		s.SourceRunning = true
		s.LastSourceMsg = "正在更新来源：" + src.Name
	})
	start := time.Now()
	cfg := m.st.Config()

	proxyRaw := ""
	if cfg.ProxySource {
		proxyRaw = cfg.ProxyURL
	}
	client, err := netx.NewClient(25*time.Second, proxyRaw)
	if err != nil {
		_ = m.st.UpdateState(func(s *model.State) {
			s.SourceRunning = false
			s.LastSourceMsg = err.Error()
		})
		return err
	}

	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, ferr := source.Fetch(cctx, client, src.URL)
	if ferr == nil {
		_ = m.st.SaveSourceBody(src.ID, body)
	}
	if ctx.Err() != nil {
		_ = m.st.UpdateState(func(s *model.State) {
			s.SourceRunning = false
			s.LastSourceMsg = "来源更新已强制停止"
		})
		return ctx.Err()
	}

	now := time.Now()
	sources := m.st.Sources()
	idx := -1
	for i := range sources {
		if sources[i].ID == src.ID {
			idx = i
			break
		}
	}
	var cands []model.Candidate
	msg := ""
	if ferr != nil {
		if idx >= 0 {
			sources[idx].LastError = ferr.Error()
			sources[idx].LastCheck = now
		}
		msg = fmt.Sprintf("来源 %s 更新失败：%v，保留旧数据", src.Name, ferr)
	} else {
		cands = source.Parse(src, body)
		if len(cands) == 0 {
			if idx >= 0 {
				sources[idx].LastError = "未解析到有效 IP"
				sources[idx].LastCheck = now
			}
			msg = fmt.Sprintf("来源 %s 未解析到有效 IP，保留旧数据", src.Name)
		} else {
			if idx >= 0 {
				sources[idx].LastError = ""
				sources[idx].LastFetch = now
				sources[idx].LastCheck = now
				sources[idx].Count = len(cands)
			}
			msg = fmt.Sprintf("来源 %s 更新成功：%d 条，用时 %.1fs", src.Name, len(cands), time.Since(start).Seconds())
		}
	}
	if err := m.st.SetSources(sources); err != nil {
		return err
	}
	if len(cands) > 0 {
		others := make([]model.Candidate, 0, len(m.st.Candidates()))
		for _, c := range m.st.Candidates() {
			if c.SourceID != src.ID {
				others = append(others, c)
			}
		}
		merged := source.Merge([][]model.Candidate{others, cands})
		if err := m.st.ReplacePool(merged); err != nil {
			return err
		}
		m.seedRelays(merged)
	}
	poolCount := len(m.st.Candidates())
	ok, fail := 0, 1
	if len(cands) > 0 {
		ok, fail = 1, 0
	}
	_ = m.st.UpdateState(func(s *model.State) {
		s.SourceRunning = false
		s.LastSourceAt = now
		s.LastSourceRunAt = now
		s.LastSourceMsg = msg
		s.LastSourceCount = poolCount
		s.LastSourceOK = ok
		s.LastSourceFail = fail
		s.LastSourceSecs = time.Since(start).Seconds()
	})
	log.Printf("source %s refresh: %s", src.ID, msg)
	return nil
}

func (m *Manager) runTask(ctx context.Context, task model.Task) error {
	start := time.Now()
	cfg := m.st.Config()

	opt := tester.Options{
		Concurrency: task.Concurrency,
		Timeout:     time.Duration(task.TimeoutSec) * time.Second,
		SniHost:     cfg.SniHost,
	}
	if task.Proxy {
		opt.ProxyURL = cfg.ProxyURL
	}
	if task.Type == model.TaskSpeed {
		opt.Bytes = task.Bytes
	}

	kind := "延迟测试（CDN）"
	switch task.Type {
	case model.TaskSpeed:
		kind = "测速（CDN）"
	case model.TaskRelay:
		kind = "延迟测试（中转）"
	}
	limit := task.Limit
	if limit < 1 {
		limit = 1
	}
	_ = m.st.UpdateState(func(s *model.State) {
		s.TaskRunning = true
		s.TaskID = task.ID
		s.TaskName = task.Name
		s.TaskType = task.Type
		s.TaskMsg = "正在运行 " + task.Name
		s.TaskDone = 0
		s.TaskTotal = limit
		s.TaskOK = 0
		s.TaskFail = 0
		s.TaskTimeout = 0
	})
	// testedAsTimeout reports whether a result ended by timing out, which
	// does not consume the per-round slot budget.
	testedAsTimeout := func(r model.Result) bool {
		switch task.Type {
		case model.TaskSpeed:
			return r.SpeedTimedOut
		case model.TaskRelay:
			return r.RelayTimedOut
		}
		return r.LatencyTimedOut
	}
	// Progress counters are updated from tester worker goroutines, so they
	// are guarded by pmu. State writes are throttled to avoid rewriting
	// state.json for every single node.
	var (
		pmu     sync.Mutex
		done    int
		okSoFar int
		failCnt int
		timeout int
		lastPut time.Time
	)
	flushProgress := func(force bool) {
		pmu.Lock()
		if !force && time.Since(lastPut) < 500*time.Millisecond {
			pmu.Unlock()
			return
		}
		lastPut = time.Now()
		d, ok, fail, to := done, okSoFar, failCnt, timeout
		pmu.Unlock()
		_ = m.st.UpdateState(func(s *model.State) {
			s.TaskDone = d
			s.TaskTotal = limit + to
			s.TaskOK = ok
			s.TaskFail = fail
			s.TaskTimeout = to
		})
	}
	opt.OnResult = func(r model.Result) {
		pmu.Lock()
		done++
		if testedAsTimeout(r) {
			timeout++
		} else {
			ok := false
			switch task.Type {
			case model.TaskSpeed:
				ok = r.SpeedOK
			case model.TaskRelay:
				ok = r.RelayOK
			default:
				ok = r.LatencyOK
			}
			if ok {
				okSoFar++
			} else {
				failCnt++
			}
		}
		pmu.Unlock()
		flushProgress(false)
	}

	var (
		results []model.Result
		okCount int
	)
	// Candidates are picked in batches. A timed-out test does not count
	// toward the round budget, so another candidate is picked to replace it
	// until the budget is filled or the pool is exhausted.
	exclude := map[string]bool{}
	counted := 0
	results = make([]model.Result, 0, limit)
	exhausted := false
	for counted < limit && ctx.Err() == nil {
		cands := m.pickTaskCandidates(task, cfg, exclude, limit-counted)
		if len(cands) == 0 {
			exhausted = true
			break
		}
		var batch []model.Result
		switch task.Type {
		case model.TaskSpeed:
			batch = tester.RunSpeed(ctx, cands, opt)
		case model.TaskRelay:
			batch = tester.RunRelay(ctx, cands, opt)
		default:
			batch = tester.RunLatency(ctx, cands, opt)
		}
		for _, r := range batch {
			exclude[r.Key()] = true
			results = append(results, r)
			if testedAsTimeout(r) {
				continue
			}
			counted++
		}
		if ctx.Err() != nil {
			break
		}
	}

	pmu.Lock()
	failCount := failCnt
	timeoutCount := timeout
	pmu.Unlock()
	for _, r := range results {
		switch task.Type {
		case model.TaskSpeed:
			if r.SpeedOK {
				okCount++
			}
		case model.TaskRelay:
			if r.RelayOK {
				okCount++
			}
		default:
			if r.LatencyOK {
				okCount++
			}
		}
	}
	if task.Type == model.TaskSpeed {
		m.mergeResults(results, func(dst *model.Result, src model.Result) {
			dst.SpeedMbps = src.SpeedMbps
			dst.SpeedOK = src.SpeedOK
			dst.SpeedTimedOut = src.SpeedTimedOut
			dst.SpeedAt = src.SpeedAt
			if src.Colo != "" && dst.Colo == "" {
				dst.Colo = src.Colo
			}
			if src.Region != "" && dst.Region == "" {
				dst.Region = src.Region
			}
		})
	} else if task.Type == model.TaskRelay {
		m.mergeResults(results, func(dst *model.Result, src model.Result) {
			dst.RelayMs = src.RelayMs
			dst.RelayOK = src.RelayOK
			dst.RelayTimedOut = src.RelayTimedOut
			dst.RelayAt = src.RelayAt
			if src.Region != "" && dst.Region == "" {
				dst.Region = src.Region
			}
		})
	} else {
		m.mergeResults(results, func(dst *model.Result, src model.Result) {
			dst.LatencyMs = src.LatencyMs
			dst.LatencyOK = src.LatencyOK
			dst.LatencyTimedOut = src.LatencyTimedOut
			dst.LatencyAt = src.LatencyAt
			if src.Colo != "" {
				dst.Colo = src.Colo
			}
			if src.Region != "" {
				dst.Region = src.Region
			}
		})
	}

	stopped := ctx.Err() != nil
	msg := taskSummary(kind, len(results), okCount, failCount, timeoutCount, time.Since(start), false)
	if stopped {
		msg = taskSummary(kind, len(results), okCount, failCount, timeoutCount, time.Since(start), true)
	}
	if exhausted && !stopped {
		msg += "，符合条件候选已耗尽"
	}
	now := time.Now()
	m.updateTask(task.ID, func(t *model.Task) {
		t.LastRunAt = now
		t.LastMsg = msg
		t.LastCount = okCount
	})
	_ = m.st.UpdateState(func(s *model.State) {
		s.TaskRunning = false
		s.TaskID = ""
		s.TaskName = ""
		s.TaskType = ""
		s.TaskMsg = msg
		s.TaskDone = len(results)
		s.TaskTotal = len(results)
		s.TaskOK = okCount
		s.TaskFail = failCount
		s.TaskTimeout = timeoutCount
		switch task.Type {
		case model.TaskSpeed:
			s.LastSpeedAt = now
			s.LastSpeedRunAt = now
			s.LastSpeedMsg = msg
			s.LastSpeedCount = okCount
		case model.TaskRelay:
			s.LastRelayAt = now
			s.LastRelayRunAt = now
			s.LastRelayMsg = msg
			s.LastRelayCount = okCount
		default:
			s.LastLatencyAt = now
			s.LastLatencyRunAt = now
			s.LastLatencyMsg = msg
			s.LastLatencyCount = okCount
		}
	})
	log.Printf("task %s done: %s", task.Name, msg)
	return nil
}

// taskSummary formats the completion message of a test task. Failed and
// timed-out tests are reported separately so the listed counts add up to the
// total number of tested nodes.
func taskSummary(kind string, total, ok, fail, timeout int, d time.Duration, stopped bool) string {
	prefix := kind
	if stopped {
		prefix = kind + "已强制停止"
	}
	return fmt.Sprintf("%s %d 条，成功 %d 条，失败 %d 条，超时 %d 条，用时 %.1fs",
		prefix, total, ok, fail, timeout, d.Seconds())
}

func (m *Manager) updateTask(id string, fn func(*model.Task)) {
	list := m.st.Tasks()
	changed := false
	for i := range list {
		if list[i].ID == id {
			fn(&list[i])
			changed = true
			break
		}
	}
	if changed {
		if err := m.st.SetTasks(list); err != nil {
			log.Printf("save task: %v", err)
		}
	}
}

// pickTaskCandidates selects up to limit candidates for a task: only the
// requested regions. Relay tasks pick relay endpoints only; all other task
// types exclude relays. Speed tasks may additionally require a passed latency
// test or a latency ceiling.
//
// When a per-region floor (MinPerRegion) is set, each region first receives up
// to the floor of candidates; the remaining budget is then distributed evenly
// across regions that still have candidates (water-filling from the region
// with the most remaining candidates, so small regions are fully covered and
// large regions take the rest). Within each region candidates are ordered
// oldest-tested first, or randomly when Randomize is set. skip excludes
// candidates already tried this round (e.g. timed-out nodes being backfilled).
func (m *Manager) pickTaskCandidates(task model.Task, cfg model.Config, skip map[string]bool, limit int) []model.Candidate {
	if limit < 1 {
		limit = 1
	}
	regions := map[string]bool{}
	for _, cc := range task.Regions {
		cc = strings.ToUpper(strings.TrimSpace(cc))
		if cc != "" && cc != "ALL" {
			regions[cc] = true
		}
	}
	existing := map[string]model.Result{}
	for _, r := range m.st.Results() {
		existing[r.Key()] = r
	}
	ts := func(r model.Result) time.Time {
		switch task.Type {
		case model.TaskSpeed:
			return r.SpeedAt
		case model.TaskRelay:
			return r.RelayAt
		}
		return r.LatencyAt
	}
	byRegion := map[string][]model.Candidate{}
	for _, c := range m.st.Candidates() {
		if skip != nil && skip[c.Key()] {
			continue
		}
		if task.Type == model.TaskRelay {
			if c.Kind != model.KindRelay {
				continue
			}
		} else if c.Kind == model.KindRelay {
			continue
		}
		cc := c.RegionHint
		if cc == "" {
			if r, ok := existing[c.Key()]; ok {
				cc = r.Region
			}
		}
		cc = strings.ToUpper(cc)
		if len(regions) > 0 && !regions[cc] {
			continue
		}
		if task.Type == model.TaskSpeed {
			r, ok := existing[c.Key()]
			if task.RequireLatency && (!ok || !r.LatencyOK) {
				continue
			}
			if task.MaxLatencyMs > 0 && (!ok || !r.LatencyOK || r.LatencyMs > task.MaxLatencyMs) {
				continue
			}
		}
		if cc == "" {
			cc = "OT"
		}
		byRegion[cc] = append(byRegion[cc], c)
	}
	codes := make([]string, 0, len(byRegion))
	for cc := range byRegion {
		codes = append(codes, cc)
	}
	sort.Strings(codes)
	for _, cc := range codes {
		list := byRegion[cc]
		if task.Randomize {
			rand.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
		} else {
			sort.SliceStable(list, func(i, j int) bool {
				return ts(existing[list[i].Key()]).Before(ts(existing[list[j].Key()]))
			})
		}
	}

	taken := make(map[string]int, len(codes))
	if task.MinPerRegion <= 0 {
		// No floor: take from every region's oldest-tested candidates as a
		// single pool.
		pool := make([]model.Candidate, 0)
		for _, cc := range codes {
			pool = append(pool, byRegion[cc]...)
		}
		if task.Randomize {
			rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		} else {
			sort.SliceStable(pool, func(i, j int) bool {
				return ts(existing[pool[i].Key()]).Before(ts(existing[pool[j].Key()]))
			})
		}
		if len(pool) > limit {
			pool = pool[:limit]
		}
		return pool
	}

	// Phase 1: each region gets up to MinPerRegion candidates. If the floors
	// together exceed the round limit, scale them down proportionally with
	// largest-remainder rounding so the limit is never exceeded.
	floorSum := 0
	for _, cc := range codes {
		n := task.MinPerRegion
		if n > len(byRegion[cc]) {
			n = len(byRegion[cc])
		}
		taken[cc] = n
		floorSum += n
	}
	total := floorSum
	if floorSum > limit {
		type scaled struct {
			cc   string
			frac float64
		}
		total = 0
		fracs := make([]scaled, 0, len(codes))
		for _, cc := range codes {
			exact := float64(taken[cc]) * float64(limit) / float64(floorSum)
			n := int(exact)
			taken[cc] = n
			total += n
			fracs = append(fracs, scaled{cc: cc, frac: exact - float64(n)})
		}
		sort.SliceStable(fracs, func(i, j int) bool {
			if fracs[i].frac != fracs[j].frac {
				return fracs[i].frac > fracs[j].frac
			}
			return fracs[i].cc < fracs[j].cc
		})
		for i := 0; total < limit && i < len(fracs); i++ {
			cc := fracs[i].cc
			if taken[cc] < len(byRegion[cc]) {
				taken[cc]++
				total++
			}
		}
	}

	// Phase 2: water-fill the remaining budget equally across regions that
	// still have candidates. Regions with fewer remaining candidates than the
	// equal share are exhausted first; the rest of the budget is then shared
	// again among the remaining regions until the budget is used up.
	for total < limit {
		active := make([]string, 0, len(codes))
		for _, cc := range codes {
			if taken[cc] < len(byRegion[cc]) {
				active = append(active, cc)
			}
		}
		if len(active) == 0 {
			break
		}
		budget := limit - total
		share := budget / len(active)
		added := 0
		for _, cc := range active {
			want := share
			capLeft := len(byRegion[cc]) - taken[cc]
			if want > capLeft {
				want = capLeft
			}
			taken[cc] += want
			added += want
		}
		rest := budget - added
		if rest == 0 {
			break
		}
		// Distribute the remainder one by one to regions that still have
		// capacity, in code order so the result is deterministic.
		progress := false
		for _, cc := range active {
			if rest == 0 {
				break
			}
			if taken[cc] < len(byRegion[cc]) {
				taken[cc]++
				added++
				rest--
				progress = true
			}
		}
		total += added
		if !progress && added == 0 {
			break
		}
	}

	out := make([]model.Candidate, 0, total)
	for _, cc := range codes {
		if n := taken[cc]; n > 0 {
			out = append(out, byRegion[cc][:n]...)
		}
	}
	// Deterministic overall order: least recently tested first, then key.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := ts(existing[out[i].Key()]), ts(existing[out[j].Key()])
		if !a.Equal(b) {
			return a.Before(b)
		}
		return out[i].Key() < out[j].Key()
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// seedRelays adds relay candidates to results as-is so they can be served in
// subscriptions without being probed.
func (m *Manager) seedRelays(cands []model.Candidate) {
	names := map[string]string{}
	for _, s := range m.st.Sources() {
		names[s.ID] = s.Name
	}
	results := m.st.Results()
	have := make(map[string]struct{}, len(results))
	for _, r := range results {
		have[r.Key()] = struct{}{}
	}
	now := time.Now()
	changed := false
	for _, c := range cands {
		if c.Kind != model.KindRelay {
			continue
		}
		if _, ok := have[c.Key()]; ok {
			continue
		}
		regionCode := c.RegionHint
		if regionCode == "" {
			regionCode = "OT"
		}
		results = append(results, model.Result{
			IP:         c.IP,
			Port:       c.Port,
			Kind:       c.Kind,
			SourceID:   c.SourceID,
			SourceName: names[c.SourceID],
			Tag:        c.Tag,
			Region:     regionCode,
			Carrier:    c.Carrier,
			TestedAt:   now,
		})
		changed = true
	}
	if changed {
		tester.Sort(results)
		if err := m.st.ReplaceResults(results); err != nil {
			log.Printf("seed relays: %v", err)
		}
	}
}

// mergeResults merges fresh test results into the stored results, preserving
// fields from the other test and keeping untested results that are still
// fresh and in the pool.
func (m *Manager) mergeResults(fresh []model.Result, apply func(dst *model.Result, src model.Result)) {
	cfg := m.st.Config()
	cutoff := time.Now().Add(-time.Duration(cfg.ResultTTLMin) * time.Minute)

	sourceNames := map[string]string{}
	for _, s := range m.st.Sources() {
		sourceNames[s.ID] = s.Name
	}
	pool := map[string]model.Candidate{}
	for _, c := range m.st.Candidates() {
		pool[c.Key()] = c
	}

	existing := m.st.Results()
	byKey := make(map[string]model.Result, len(existing)+len(fresh))
	order := make([]string, 0, len(existing)+len(fresh))
	add := func(r model.Result) {
		if _, ok := byKey[r.Key()]; !ok {
			order = append(order, r.Key())
		}
		byKey[r.Key()] = r
	}
	for _, r := range existing {
		add(r)
	}

	freshKeys := make(map[string]struct{}, len(fresh))
	for _, f := range fresh {
		freshKeys[f.Key()] = struct{}{}
		c, inPool := pool[f.Key()]
		dst, ok := byKey[f.Key()]
		if !ok {
			dst = model.Result{IP: f.IP, Port: f.Port, Kind: f.Kind, SourceID: f.SourceID, Tag: f.Tag}
			if inPool {
				dst.SourceID = c.SourceID
				dst.Kind = c.Kind
				dst.Tag = c.Tag
				dst.Region = c.RegionHint
				dst.Carrier = c.Carrier
			}
			add(dst)
			dst = byKey[f.Key()]
		}
		apply(&dst, f)
		if dst.Region == "" {
			dst.Region = f.Region
			if dst.Region == "" && inPool {
				dst.Region = c.RegionHint
			}
		}
		if dst.Region == "" {
			dst.Region = "OT"
		}
		if dst.SourceID == "" {
			dst.SourceID = f.SourceID
		}
		dst.SourceName = sourceNames[dst.SourceID]
		if dst.Kind == "" {
			dst.Kind = f.Kind
		}
		dst.TestedAt = time.Now()
		byKey[dst.Key()] = dst
	}

	merged := make([]model.Result, 0, len(byKey))
	for _, k := range order {
		r, ok := byKey[k]
		if !ok {
			continue
		}
		if _, inPool := pool[r.Key()]; !inPool {
			continue
		}
		if r.IsRelay() {
			if r.SourceName == "" {
				r.SourceName = sourceNames[r.SourceID]
			}
			merged = append(merged, r)
			continue
		}
		latest := r.TestedAt
		if r.LatencyAt.After(latest) {
			latest = r.LatencyAt
		}
		if r.SpeedAt.After(latest) {
			latest = r.SpeedAt
		}
		if latest.Before(cutoff) {
			continue
		}
		if r.SourceName == "" {
			r.SourceName = sourceNames[r.SourceID]
		}
		merged = append(merged, r)
	}
	tester.Sort(merged)
	if err := m.st.ReplaceResults(merged); err != nil {
		log.Printf("save results: %v", err)
	}
}
