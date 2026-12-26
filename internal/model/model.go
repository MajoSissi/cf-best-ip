package model

import (
	"strings"
	"time"
)

// Candidate kinds.
const (
	KindIPv4   = "ipv4"
	KindIPv6   = "ipv6"
	KindDomain = "domain"
	KindRelay  = "relay"
	KindWarp   = "warp"
)

// Source types.
const (
	SourceCDN   = "cdn"
	SourceRelay = "relay"
)

// Source is an upstream IP/domain/relay list.
type Source struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	Type      string    `json:"type"`
	Group     string    `json:"group,omitempty"`
	Format    string    `json:"format,omitempty"`
	Region    string    `json:"region,omitempty"`
	Enabled   bool      `json:"enabled"`
	LastFetch time.Time `json:"lastFetch,omitempty"`
	LastCheck time.Time `json:"lastCheck,omitempty"`
	LastError string    `json:"lastError,omitempty"`
	Count     int       `json:"count"`
}

func (s Source) IsRelay() bool { return s.Type == SourceRelay }

// Candidate is one endpoint parsed from a source.
type Candidate struct {
	IP         string `json:"ip"`
	Port       int    `json:"port"`
	Kind       string `json:"kind,omitempty"`
	SourceID   string `json:"sourceId"`
	Tag        string `json:"tag,omitempty"`
	RegionHint string `json:"regionHint,omitempty"`
	Carrier    string `json:"carrier,omitempty"`
}

// Key is the unique key for an endpoint.
func (c Candidate) Key() string {
	return c.IP + "|" + itoa(c.Port)
}

// Result is one endpoint with optional latency / speed test data.
type Result struct {
	IP              string    `json:"ip"`
	Port            int       `json:"port"`
	Kind            string    `json:"kind,omitempty"`
	SourceID        string    `json:"sourceId"`
	SourceName      string    `json:"sourceName,omitempty"`
	Tag             string    `json:"tag,omitempty"`
	Region          string    `json:"region,omitempty"`
	Colo            string    `json:"colo,omitempty"`
	Carrier         string    `json:"carrier,omitempty"`
	LatencyMs       float64   `json:"latencyMs"`
	LatencyOK       bool      `json:"latencyOk"`
	LatencyTimedOut bool      `json:"latencyTimedOut,omitempty"`
	LatencyAt       time.Time `json:"latencyAt,omitempty"`
	SpeedMbps       float64   `json:"speedMbps"`
	SpeedOK         bool      `json:"speedOk"`
	SpeedTimedOut   bool      `json:"speedTimedOut,omitempty"`
	SpeedAt         time.Time `json:"speedAt,omitempty"`
	RelayMs         float64   `json:"relayMs,omitempty"`
	RelayOK         bool      `json:"relayOk,omitempty"`
	RelayTimedOut   bool      `json:"relayTimedOut,omitempty"`
	RelayAt         time.Time `json:"relayAt,omitempty"`
	TestedAt        time.Time `json:"testedAt"`
}

// TimedOut reports whether the latest test of either kind ended because the
// node timed out (rather than failing outright).
func (r Result) TimedOut() bool {
	return r.LatencyTimedOut || r.SpeedTimedOut
}

// HasLatency reports whether a usable latency value is present.
func (r Result) HasLatency() bool { return r.LatencyOK && r.LatencyMs > 0 }

// HasSpeed reports whether a usable speed value is present.
func (r Result) HasSpeed() bool { return r.SpeedOK && r.SpeedMbps > 0 }

// HasRelay reports whether a usable local-to-relay TCP latency is present.
func (r Result) HasRelay() bool { return r.IsRelay() && r.RelayOK && r.RelayMs > 0 }

// Key is the unique key for an endpoint.
func (r Result) Key() string {
	return r.IP + "|" + itoa(r.Port)
}

// FreshResults drops results whose latest test is older than cutoff. Relay
// endpoints are not time-bound and are always kept.
func FreshResults(results []Result, cutoff time.Time) []Result {
	out := make([]Result, 0, len(results))
	for _, r := range results {
		if r.IsRelay() {
			out = append(out, r)
			continue
		}
		latest := r.TestedAt
		if r.LatencyAt.After(latest) {
			latest = r.LatencyAt
		}
		if r.SpeedAt.After(latest) {
			latest = r.SpeedAt
		}
		if r.RelayAt.After(latest) {
			latest = r.RelayAt
		}
		if latest.Before(cutoff) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// SubConfig is the saved configuration of a subscription.
type SubConfig struct {
	Type           string         `json:"type"`
	Regions        []string       `json:"regions,omitempty"`
	CDNN           int            `json:"cdnN,omitempty"`
	CDNPerRegion   map[string]int `json:"cdnRn,omitempty"`
	CDNMs          *float64       `json:"cdnMs,omitempty"`
	CDNMbps        *float64       `json:"cdnMbps,omitempty"`
	CDNPorts       string         `json:"cdnPorts,omitempty"`
	CDNSort        string         `json:"cdnSort,omitempty"`
	RelayN         int            `json:"relayN,omitempty"`
	RelayPerRegion map[string]int `json:"relayRn,omitempty"`
	RelayMs        *float64       `json:"relayMs,omitempty"`
	RelayPorts     string         `json:"relayPorts,omitempty"`
	RelaySort      string         `json:"relaySort,omitempty"`
	IPv6           bool           `json:"ipv6,omitempty"`
	Fmt            string         `json:"fmt,omitempty"`
}

// Subscription is a saved subscription with a stable public ID. The name is
// just a label; the public URL is /sub/{id} and never changes on edit.
type Subscription struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	SubConfig
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Test task types.
const (
	TaskLatency = "latency"
	TaskSpeed   = "speed"
	TaskRelay   = "relay"
)

// Task is a user-defined periodic test. Several tasks may be configured; the
// manager runs at most one test task at a time.
type Task struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Type           string    `json:"type"`
	Enabled        bool      `json:"enabled"`
	Regions        []string  `json:"regions,omitempty"`
	Mode           string    `json:"mode"`
	IntervalMin    int       `json:"intervalMin"`
	Cron           string    `json:"cron"`
	Concurrency    int       `json:"concurrency"`
	TimeoutSec     int       `json:"timeoutSec"`
	Limit          int       `json:"limit"`
	MinPerRegion   int       `json:"minPerRegion,omitempty"`
	Randomize      bool      `json:"randomize,omitempty"`
	Bytes          int       `json:"bytes,omitempty"`
	MaxLatencyMs   float64   `json:"maxLatencyMs,omitempty"`
	RequireLatency bool      `json:"requireLatency,omitempty"`
	Proxy          bool      `json:"proxy"`
	LastRunAt      time.Time `json:"lastRunAt,omitempty"`
	LastMsg        string    `json:"lastMsg,omitempty"`
	LastCount      int       `json:"lastCount,omitempty"`
}

// DefaultTasks builds the initial latency and speed tasks. Built-in tasks are
// disabled by default so fresh installations do not start network tests
// before the user opts in.
func DefaultTasks(c Config) []Task {
	return []Task{
		{
			ID:          "t01",
			Name:        "延迟测试（CDN）",
			Type:        TaskLatency,
			Enabled:     false,
			Mode:        c.LatencyMode,
			IntervalMin: c.LatencyIntervalMin,
			Cron:        c.LatencyCron,
			Concurrency: c.LatencyConcurrency,
			TimeoutSec:  c.LatencyTimeoutSec,
			Limit:       c.LatencyTestLimit,
			Proxy:       c.ProxyLatency,
		},
		{
			ID:          "t02",
			Name:        "测速（CDN）",
			Type:        TaskSpeed,
			Enabled:     false,
			Mode:        c.SpeedMode,
			IntervalMin: c.SpeedIntervalMin,
			Cron:        c.SpeedCron,
			Concurrency: c.SpeedConcurrency,
			TimeoutSec:  c.SpeedTimeoutSec,
			Limit:       c.SpeedTestLimit,
			Bytes:       c.SpeedTestBytes,
			Proxy:       c.ProxySpeed,
		},
		{
			ID:          "t03",
			Name:        "延迟测试（中转）",
			Type:        TaskRelay,
			Enabled:     false,
			Mode:        c.LatencyMode,
			IntervalMin: c.LatencyIntervalMin,
			Cron:        c.LatencyCron,
			Concurrency: c.LatencyConcurrency,
			TimeoutSec:  c.LatencyTimeoutSec,
			Limit:       c.LatencyTestLimit,
			Proxy:       c.ProxyLatency,
		},
	}
}

// IsIPv6 reports whether this result is an IPv6 endpoint.
func (r Result) IsIPv6() bool {
	return r.Kind == KindIPv6 || strings.Contains(r.IP, ":")
}

// IsRelay reports whether this is a relay/proxy endpoint that is not probed
// as a Cloudflare edge (it is listed as-is).
func (r Result) IsRelay() bool {
	return r.Kind == KindRelay
}

// Config holds runtime settings. Each periodic job can be scheduled either by
// a fixed interval or by a 5-field cron expression. Latency and speed tests
// have independent concurrency, timeout and candidate-limit settings.
type Config struct {
	SourceMode         string `json:"sourceMode"`
	SourceIntervalMin  int    `json:"sourceIntervalMin"`
	SourceCron         string `json:"sourceCron"`
	EnableLatency      bool   `json:"enableLatency"`
	LatencyMode        string `json:"latencyMode"`
	LatencyIntervalMin int    `json:"latencyIntervalMin"`
	LatencyCron        string `json:"latencyCron"`
	LatencyConcurrency int    `json:"latencyConcurrency"`
	LatencyTimeoutSec  int    `json:"latencyTimeoutSec"`
	LatencyTestLimit   int    `json:"latencyTestLimit"`
	ProxyLatency       bool   `json:"proxyLatency"`
	EnableSpeed        bool   `json:"enableSpeed"`
	SpeedMode          string `json:"speedMode"`
	SpeedIntervalMin   int    `json:"speedIntervalMin"`
	SpeedCron          string `json:"speedCron"`
	SpeedConcurrency   int    `json:"speedConcurrency"`
	SpeedTimeoutSec    int    `json:"speedTimeoutSec"`
	SpeedTestBytes     int    `json:"speedTestBytes"`
	SpeedTestLimit     int    `json:"speedTestLimit"`
	ProxySpeed         bool   `json:"proxySpeed"`
	ResultTTLMin       int    `json:"resultTTLMin"`
	SniHost            string `json:"sniHost"`
	ProxyURL           string `json:"proxyUrl"`
	ProxySource        bool   `json:"proxySource"`
	ProxyTestURL       string `json:"proxyTestUrl"`
	RegionPins         string `json:"regionPins"`
}

// Schedule modes.
const (
	ScheduleInterval = "interval"
	ScheduleCron     = "cron"
)

// DefaultConfig returns the built-in defaults.
func DefaultConfig() Config {
	return Config{
		SourceMode:         ScheduleInterval,
		SourceIntervalMin:  360,
		SourceCron:         "0 4 * * *",
		EnableLatency:      true,
		LatencyMode:        ScheduleInterval,
		LatencyIntervalMin: 60,
		LatencyCron:        "0 * * * *",
		LatencyConcurrency: 16,
		LatencyTimeoutSec:  6,
		LatencyTestLimit:   800,
		EnableSpeed:        true,
		SpeedMode:          ScheduleInterval,
		SpeedIntervalMin:   240,
		SpeedCron:          "0 */4 * * *",
		SpeedConcurrency:   16,
		SpeedTimeoutSec:    6,
		SpeedTestBytes:     1_000_000,
		SpeedTestLimit:     800,
		ResultTTLMin:       1440,
		SniHost:            "speed.cloudflare.com",
		ProxyTestURL:       "google.com",
		RegionPins:         "",
	}
}

// State is the persisted job state. Last*RunAt records when a job actually
// last ran, so interval and cron schedules can both be honored across
// restarts.
type State struct {
	LastSourceAt     time.Time `json:"lastSourceAt,omitempty"`
	LastSourceRunAt  time.Time `json:"lastSourceRunAt,omitempty"`
	LastLatencyAt    time.Time `json:"lastLatencyAt,omitempty"`
	LastLatencyRunAt time.Time `json:"lastLatencyRunAt,omitempty"`
	LastSpeedAt      time.Time `json:"lastSpeedAt,omitempty"`
	LastSpeedRunAt   time.Time `json:"lastSpeedRunAt,omitempty"`
	SourceRunning    bool      `json:"sourceRunning"`
	TaskRunning      bool      `json:"taskRunning"`
	TaskID           string    `json:"taskId,omitempty"`
	TaskName         string    `json:"taskName,omitempty"`
	TaskType         string    `json:"taskType,omitempty"`
	TaskMsg          string    `json:"taskMsg,omitempty"`
	TaskDone         int       `json:"taskDone"`
	TaskTotal        int       `json:"taskTotal"`
	TaskOK           int       `json:"taskOk"`
	TaskFail         int       `json:"taskFail"`
	TaskTimeout      int       `json:"taskTimeout"`
	LastSourceMsg    string    `json:"lastSourceMsg,omitempty"`
	LastLatencyMsg   string    `json:"lastLatencyMsg,omitempty"`
	LastSpeedMsg     string    `json:"lastSpeedMsg,omitempty"`
	LastRelayMsg     string    `json:"lastRelayMsg,omitempty"`
	LastSourceCount  int       `json:"lastSourceCount"`
	LastSourceOK     int       `json:"lastSourceOk"`
	LastSourceFail   int       `json:"lastSourceFail"`
	LastSourceSecs   float64   `json:"lastSourceSecs"`
	LastLatencyCount int       `json:"lastLatencyCount"`
	LastSpeedCount   int       `json:"lastSpeedCount"`
	LastRelayCount   int       `json:"lastRelayCount"`
	LastRelayAt      time.Time `json:"lastRelayAt,omitempty"`
	LastRelayRunAt   time.Time `json:"lastRelayRunAt,omitempty"`
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
