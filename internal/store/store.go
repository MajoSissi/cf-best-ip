// Package store persists configuration, sources, candidates, results and job
// state as JSON files in a data directory.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cf-best-ip/internal/cron"
	"cf-best-ip/internal/model"
	"cf-best-ip/internal/netx"
)

// Store is a thread-safe JSON-backed store.
type Store struct {
	mu         sync.RWMutex
	dir        string
	cfg        model.Config
	sources    []model.Source
	candidates []model.Candidate
	results    []model.Result
	presets    []model.SubPreset
	tasks      []model.Task
	state      model.State
}

// Open loads (or initializes) the store in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, cfg: model.DefaultConfig()}

	if err := s.readFile("config.json", &s.cfg); err != nil {
		return nil, err
	}
	if err := NormalizeConfig(&s.cfg); err != nil {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	if err := s.readFile("sources.json", &s.sources); err != nil {
		return nil, err
	}
	if len(s.sources) == 0 {
		var existed bool
		if _, err := os.Stat(filepath.Join(dir, "sources.json")); err == nil {
			existed = true
		}
		if !existed {
			s.sources = DefaultSources()
			if err := s.writeFile("sources.json", s.sources); err != nil {
				return nil, err
			}
		}
	}
	if err := s.readFile("pool.json", &s.candidates); err != nil {
		return nil, err
	}
	if err := s.readFile("results.json", &s.results); err != nil {
		return nil, err
	}
	if err := s.readFile("state.json", &s.state); err != nil {
		return nil, err
	}
	if err := s.readFile("presets.json", &s.presets); err != nil {
		return nil, err
	}
	if err := s.readFile("tasks.json", &s.tasks); err != nil {
		return nil, err
	}
	if len(s.tasks) == 0 {
		s.tasks = model.DefaultTasks(s.cfg)
		if err := s.writeFile("tasks.json", s.tasks); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

func (s *Store) readFile(name string, v any) error {
	b, err := os.ReadFile(s.path(name))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func (s *Store) writeFile(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(s.path(name), b)
}

func atomicWrite(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmp, path); err2 != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}

// NormalizeConfig validates and fills defaults for a config.
func NormalizeConfig(c *model.Config) error {
	checkMode := func(name string, mode *string, cronExpr string) error {
		switch *mode {
		case "", model.ScheduleInterval:
			*mode = model.ScheduleInterval
		case model.ScheduleCron:
		default:
			return fmt.Errorf("%s 须为 interval 或 cron", name)
		}
		if *mode == model.ScheduleCron {
			if _, err := cron.Parse(cronExpr); err != nil {
				return fmt.Errorf("%s: %w", strings.ReplaceAll(name, "Mode", "Cron"), err)
			}
		}
		return nil
	}
	if err := checkMode("sourceMode", &c.SourceMode, c.SourceCron); err != nil {
		return err
	}
	if err := checkMode("latencyMode", &c.LatencyMode, c.LatencyCron); err != nil {
		return err
	}
	if err := checkMode("speedMode", &c.SpeedMode, c.SpeedCron); err != nil {
		return err
	}
	if c.LatencyIntervalMin < 1 || c.LatencyIntervalMin > 7*24*60 {
		return errors.New("latencyIntervalMin 须在 1..10080 之间")
	}
	if c.SpeedIntervalMin < 1 || c.SpeedIntervalMin > 7*24*60 {
		return errors.New("speedIntervalMin 须在 1..10080 之间")
	}
	if c.SourceIntervalMin < 1 || c.SourceIntervalMin > 30*24*60 {
		return errors.New("sourceIntervalMin 须在 1..43200 之间")
	}
	for name, v := range map[string]int{
		"latencyConcurrency": c.LatencyConcurrency,
		"speedConcurrency":   c.SpeedConcurrency,
	} {
		if v < 1 || v > 256 {
			return fmt.Errorf("%s 须在 1..256 之间", name)
		}
	}
	for name, v := range map[string]int{
		"latencyTimeoutSec": c.LatencyTimeoutSec,
		"speedTimeoutSec":   c.SpeedTimeoutSec,
	} {
		if v < 1 || v > 60 {
			return fmt.Errorf("%s 须在 1..60 之间", name)
		}
	}
	if c.SpeedTestBytes < 65536 || c.SpeedTestBytes > 50_000_000 {
		return errors.New("speedTestBytes 须在 65536..50000000 之间")
	}
	for name, v := range map[string]int{
		"latencyTestLimit": c.LatencyTestLimit,
		"speedTestLimit":   c.SpeedTestLimit,
	} {
		if v < 1 || v > 100_000 {
			return fmt.Errorf("%s 须在 1..100000 之间", name)
		}
	}
	if c.ResultTTLMin < 1 || c.ResultTTLMin > 365*24*60 {
		return errors.New("resultTTLMin 须在 1..525600 之间")
	}
	c.SniHost = strings.TrimSpace(c.SniHost)
	if c.SniHost == "" || strings.ContainsAny(c.SniHost, " \t\r\n/") {
		return errors.New("sniHost 不能为空且不能包含空白或斜杠")
	}
	c.ProxyURL = strings.TrimSpace(c.ProxyURL)
	if _, err := netx.ParseProxy(c.ProxyURL); err != nil {
		return err
	}
	c.ProxyTestURL = strings.TrimSpace(c.ProxyTestURL)
	if c.ProxyTestURL == "" {
		c.ProxyTestURL = "google.com"
	}
	if len(c.ProxyTestURL) > 200 || strings.ContainsAny(c.ProxyTestURL, " \t\r\n") {
		return errors.New("proxyTestUrl 不能包含空白且不超过 200 个字符")
	}
	c.RegionPins = strings.TrimSpace(c.RegionPins)
	if len([]rune(c.RegionPins)) > 500 {
		return errors.New("regionPins 不能超过 500 个字符")
	}
	if strings.ContainsAny(c.RegionPins, "\r\n\t") {
		return errors.New("regionPins 不能包含换行或制表符")
	}
	return nil
}

// NormalizeTask validates and fills defaults for a user-defined test task.
func NormalizeTask(t *model.Task) error {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" {
		return errors.New("任务名称不能为空")
	}
	if len([]rune(t.Name)) > 60 {
		return errors.New("任务名称不能超过 60 个字符")
	}
	switch t.Type {
	case model.TaskLatency, model.TaskSpeed, model.TaskRelay:
	default:
		return errors.New("任务类型须为 latency、speed 或 relay")
	}
	switch t.Mode {
	case "", model.ScheduleInterval:
		t.Mode = model.ScheduleInterval
	case model.ScheduleCron:
	default:
		return errors.New("调度方式须为 interval 或 cron")
	}
	if t.Mode == model.ScheduleCron {
		if _, err := cron.Parse(t.Cron); err != nil {
			return fmt.Errorf("cron: %w", err)
		}
	}
	if t.IntervalMin < 1 || t.IntervalMin > 7*24*60 {
		return errors.New("间隔分钟须在 1..10080 之间")
	}
	if t.Concurrency < 1 || t.Concurrency > 256 {
		return errors.New("并发数须在 1..256 之间")
	}
	if t.TimeoutSec < 1 || t.TimeoutSec > 60 {
		return errors.New("超时秒数须在 1..60 之间")
	}
	if t.Limit < 1 || t.Limit > 100000 {
		return errors.New("每轮上限须在 1..100000 之间")
	}
	if t.MinPerRegion < 0 || t.MinPerRegion > 100000 {
		return errors.New("每地区保底须在 0..100000 之间")
	}
	if t.Type == model.TaskSpeed {
		if t.Bytes < 65536 || t.Bytes > 50_000_000 {
			return errors.New("测速流量须在 65536..50000000 字节之间")
		}
		if t.MaxLatencyMs < 0 || t.MaxLatencyMs > 60000 {
			return errors.New("延迟上限须在 0..60000 毫秒之间")
		}
	} else {
		t.Bytes = 0
		t.MaxLatencyMs = 0
		t.RequireLatency = false
	}
	regions := make([]string, 0, len(t.Regions))
	seen := map[string]bool{}
	for _, cc := range t.Regions {
		cc = strings.ToUpper(strings.TrimSpace(cc))
		if cc == "" || seen[cc] {
			continue
		}
		seen[cc] = true
		regions = append(regions, cc)
	}
	t.Regions = regions
	return nil
}

// Config returns a copy of the config.
func (s *Store) Config() model.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// SetConfig saves a new config.
func (s *Store) SetConfig(c model.Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = c
	return s.writeFile("config.json", s.cfg)
}

// Sources returns a copy of the sources.
func (s *Store) Sources() []model.Source {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Source, len(s.sources))
	copy(out, s.sources)
	return out
}

// SetSources replaces sources and saves them.
func (s *Store) SetSources(list []model.Source) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sources = list
	return s.writeFile("sources.json", s.sources)
}

// ReplacePool atomically replaces the pool and prunes orphaned results.
func (s *Store) ReplacePool(cands []model.Candidate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.candidates = cands
	pool := make(map[string]struct{}, len(cands))
	for _, c := range cands {
		pool[c.Key()] = struct{}{}
	}
	kept := make([]model.Result, 0, len(s.results))
	for _, r := range s.results {
		if _, ok := pool[r.Key()]; ok {
			kept = append(kept, r)
		}
	}
	s.results = kept
	if err := s.writeFile("pool.json", s.candidates); err != nil {
		return err
	}
	return s.writeFile("results.json", s.results)
}

// Candidates returns a copy of the pool.
func (s *Store) Candidates() []model.Candidate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Candidate, len(s.candidates))
	copy(out, s.candidates)
	return out
}

// Results returns a copy of the results.
func (s *Store) Results() []model.Result {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Result, len(s.results))
	copy(out, s.results)
	return out
}

// ReplaceResults atomically replaces results.
func (s *Store) ReplaceResults(results []model.Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.results = results
	return s.writeFile("results.json", s.results)
}

// PruneCandidates removes candidates (and their results) belonging to sourceID.
// SaveSourceBody stores the raw downloaded content of a source in the local
// cache directory so previews can be served without network access.
func (s *Store) SaveSourceBody(id, body string) error {
	if id == "" {
		return nil
	}
	dir := filepath.Join(s.dir, "sourcecache")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, filepath.Base(id)+".txt"), []byte(body), 0o644)
}

// SourceBody returns the cached raw content of a source.
func (s *Store) SourceBody(id string) (string, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, "sourcecache", filepath.Base(id)+".txt"))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// DeleteSourceBody removes the cached raw content of a source.
func (s *Store) DeleteSourceBody(id string) {
	if id == "" {
		return
	}
	_ = os.Remove(filepath.Join(s.dir, "sourcecache", filepath.Base(id)+".txt"))
}

func (s *Store) PruneCandidates(sourceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := make([]model.Candidate, 0, len(s.candidates))
	keys := make(map[string]struct{}, len(s.candidates))
	for _, c := range s.candidates {
		if c.SourceID == sourceID {
			continue
		}
		keep = append(keep, c)
		keys[c.Key()] = struct{}{}
	}
	s.candidates = keep
	keptResults := make([]model.Result, 0, len(s.results))
	for _, r := range s.results {
		if _, ok := keys[r.Key()]; ok {
			keptResults = append(keptResults, r)
		}
	}
	s.results = keptResults
	if err := s.writeFile("pool.json", s.candidates); err != nil {
		return err
	}
	return s.writeFile("results.json", s.results)
}

// State returns a copy of the job state.
func (s *Store) State() model.State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// UpdateState applies fn to the state under the lock and persists it.
func (s *Store) UpdateState(fn func(*model.State)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.state)
	return s.writeFile("state.json", s.state)
}

// Presets returns a copy of the saved subscription presets, oldest first.
func (s *Store) Presets() []model.SubPreset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.SubPreset, len(s.presets))
	copy(out, s.presets)
	return out
}

// SetPresets replaces the saved subscription presets.
func (s *Store) SetPresets(list []model.SubPreset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presets = list
	return s.writeFile("presets.json", s.presets)
}

// Tasks returns a copy of the configured test tasks.
func (s *Store) Tasks() []model.Task {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Task, len(s.tasks))
	copy(out, s.tasks)
	return out
}

// SetTasks replaces the configured test tasks.
func (s *Store) SetTasks(list []model.Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks = list
	return s.writeFile("tasks.json", s.tasks)
}

// Now is a helper for tests.
func Now() time.Time { return time.Now() }
