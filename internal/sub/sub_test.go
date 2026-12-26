package sub

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"cf-best-ip/internal/model"
)

func parse(t *testing.T, raw string) Params {
	t.Helper()
	q, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatalf("bad query %q: %v", raw, err)
	}
	p, err := Parse(q)
	if err != nil {
		t.Fatalf("Parse(%q) error: %v", raw, err)
	}
	return p
}

func TestParseDefaults(t *testing.T) {
	p := parse(t, "cdnN=1")
	if !p.AllRegions || p.CDNN != 1 || p.CDNPorts != "all" || p.RelayPorts != "all" || p.Random || p.IPv6 || p.HasCDNMaxMs || p.HasCDNMinMbps || p.CDNSort != "speed" {
		t.Fatalf("unexpected defaults: %+v", p)
	}
}

func TestParseQuotaValidation(t *testing.T) {
	// CDN quota is required for type=cdn and type=all.
	for _, raw := range []string{"", "relayN=3", "type=cdn", "type=all&relayN=2"} {
		q, _ := url.ParseQuery(raw)
		if _, err := Parse(q); err == nil {
			t.Errorf("expected cdn quota error for %q", raw)
		}
	}
	// Relay quota is required for type=relay and type=all, and never falls
	// back to the CDN quota.
	for _, raw := range []string{"type=relay", "type=relay&cdnN=5", "type=relay&cdnRn=HK.5", "type=all&cdnN=2"} {
		q, _ := url.ParseQuery(raw)
		if _, err := Parse(q); err == nil {
			t.Errorf("expected relay quota error for %q", raw)
		}
	}
	// Regional quota alone is enough.
	p := parse(t, "type=relay&relayRn=HK.10")
	if p.RelayPerRegion["HK"] != 10 {
		t.Fatalf("relayRn = %+v", p)
	}
	p = parse(t, "type=all&cdnRn=HK.2&relayN=1")
	if p.CDNPerRegion["HK"] != 2 || p.RelayN != 1 {
		t.Fatalf("mixed quotas = %+v", p)
	}
}

func TestParseParams(t *testing.T) {
	p := parse(t, "cdnN=12&cdnSort=latency&regions=HK,JP&cdnRn=HK.2&cdnMs=180.5&cdnMbps=5&cdnCarrier=移动,电信&cdnPorts=tls&mode=random&stack=6&fmt={地区}-{延迟}")
	if p.CDNN != 12 || p.CDNSort != "latency" {
		t.Errorf("quota/sort: %+v", p)
	}
	if p.AllRegions || !p.Regions["HK"] || !p.Regions["JP"] || p.CDNPerRegion["HK"] != 2 {
		t.Errorf("regions: %+v", p)
	}
	if !p.HasCDNMaxMs || p.CDNMaxMs != 180.5 || !p.HasCDNMinMbps || p.CDNMinMbps != 5 {
		t.Errorf("thresholds: %+v", p)
	}
	if !p.CDNCarriers["移动"] || !p.CDNCarriers["电信"] || p.CDNPorts != "tls" || !p.Random || !p.IPv6 {
		t.Errorf("misc: %+v", p)
	}
	if !p.HasFmt || p.Fmt != "{地区}-{延迟}" {
		t.Errorf("fmt: %+v", p)
	}
}

func TestParseInvalid(t *testing.T) {
	cases := []string{
		"cdnN=1001", "sort=fast", "sort=1",
		"regions=HK,XX", "regions=", "cdnRn=HK.0.x", "cdnRn=HK", "cdnRn=XX.1",
		"cdnMs=-1", "cdnMs=abc", "cdnMbps=-1", "cdnCarrier=未知", "cdnPorts=80",
		"relayMs=-1", "relayPorts=80", "mode=fast", "stack=4", "type=bad&cdnN=1",
	}
	for _, raw := range cases {
		q, _ := url.ParseQuery(raw)
		if _, err := Parse(q); err == nil {
			t.Errorf("expected error for %q", raw)
		}
	}
}

func sampleResults() []model.Result {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return []model.Result{
		{IP: "1.1.1.1", Port: 443, Region: "HK", LatencyMs: 50, LatencyOK: true, SpeedMbps: 30, SpeedOK: true, Carrier: "移动", SourceName: "srcA", TestedAt: now},
		{IP: "1.1.1.2", Port: 443, Region: "HK", LatencyMs: 40, LatencyOK: true, SpeedMbps: 10, SpeedOK: true, Carrier: "电信", SourceName: "srcB", TestedAt: now},
		{IP: "2.2.2.1", Port: 8443, Region: "JP", LatencyMs: 80, LatencyOK: true, SpeedMbps: 50, SpeedOK: true, SourceName: "srcA", TestedAt: now},
		{IP: "2606:4700::1", Port: 443, Kind: model.KindIPv6, Region: "JP", LatencyMs: 30, LatencyOK: true, SpeedMbps: 5, SpeedOK: true, TestedAt: now},
	}
}

func TestBuildFiltersByRegion(t *testing.T) {
	lines := Build(sampleResults(), parse(t, "regions=HK&cdnN=2"), 1)
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %v", lines)
	}
	if !strings.HasPrefix(lines[0], "1.1.1.1:443#香港 HK 1") || !strings.HasPrefix(lines[1], "1.1.1.2:443#香港 HK 2") {
		t.Errorf("unexpected lines: %v", lines)
	}
}

func TestBuildSortPriority(t *testing.T) {
	lines := Build(sampleResults(), parse(t, "regions=HK&cdnN=1&cdnSort=latency"), 1)
	if len(lines) != 1 || !strings.Contains(lines[0], "1.1.1.2") {
		t.Errorf("latency priority should pick 1.1.1.2: %v", lines)
	}
	lines = Build(sampleResults(), parse(t, "regions=HK&cdnN=1&cdnSort=speed"), 1)
	if len(lines) != 1 || !strings.Contains(lines[0], "1.1.1.1") {
		t.Errorf("speed priority should pick 1.1.1.1: %v", lines)
	}
}

func TestBuildThresholdsAndCarrier(t *testing.T) {
	if got := Build(sampleResults(), parse(t, "cdnMs=45&cdnN=1"), 1); len(got) != 1 || !strings.Contains(got[0], "1.1.1.2") {
		t.Errorf("ms filter: %v", got)
	}
	got := Build(sampleResults(), parse(t, "cdnMbps=20&cdnN=1"), 1)
	if len(got) != 2 || !strings.Contains(got[0], "1.1.1.1") || !strings.Contains(got[1], "2.2.2.1") {
		t.Errorf("mbps filter: %v", got)
	}
	got = Build(sampleResults(), parse(t, "cdnCarrier=电信&cdnN=1"), 1)
	if len(got) != 2 || !strings.Contains(got[0], "1.1.1.2") || !strings.Contains(got[1], "2.2.2.1") {
		t.Errorf("carrier filter (unannotated passes): %v", got)
	}
	if got := Build(sampleResults(), parse(t, "cdnPorts=tls&cdnN=2"), 1); len(got) != 3 {
		t.Errorf("tls ports filter: %v", got)
	}
	if got := Build(sampleResults(), parse(t, "cdnPorts=443&cdnN=2"), 1); len(got) != 2 {
		t.Errorf("443 ports filter: %v", got)
	}
}

func TestBuildPerRegionAndN(t *testing.T) {
	lines := Build(sampleResults(), parse(t, "cdnN=1"), 1)
	if len(lines) != 2 {
		t.Fatalf("want one line per region, got %v", lines)
	}
	if !strings.HasPrefix(lines[0], "1.1.1.1:443#香港 HK 1") || !strings.HasPrefix(lines[1], "2.2.2.1:8443#日本 JP 1") {
		t.Errorf("expected best line per region, got %v", lines)
	}
	lines = Build(sampleResults(), parse(t, "cdnN=5&cdnRn=HK.1&regions=HK,JP"), 1)
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %v", lines)
	}
}

func TestBuildRandomAndStableSeed(t *testing.T) {
	p := parse(t, "mode=random&cdnN=1&regions=HK")
	a := Build(sampleResults(), p, 42)
	b := Build(sampleResults(), p, 42)
	if len(a) != 1 || len(b) != 1 || a[0] != b[0] {
		t.Errorf("random should be deterministic for same seed: %v vs %v", a, b)
	}
	seen := map[string]bool{}
	for seed := int64(1); seed < 20; seed++ {
		lines := Build(sampleResults(), p, seed)
		seen[lines[0]] = true
	}
	if len(seen) < 2 {
		t.Errorf("random mode never varied: %v", seen)
	}
}

func TestBuildFormat(t *testing.T) {
	lines := Build(sampleResults(), parse(t, "regions=HK&cdnN=1&fmt={地区} {代码} {序号} {延迟} {网速} {运营商}-{来源} {日期} {旗帜} [ ]"), 1)
	if len(lines) != 1 {
		t.Fatalf("want 1 line, got %v", lines)
	}
	want := "1.1.1.1:443#香港 HK 1 50ms 30.0Mbps 移动-srcA 2026-01-02 🇭🇰"
	if lines[0] != want {
		t.Errorf("got %q want %q", lines[0], want)
	}
}

func TestBuildIPv6(t *testing.T) {
	lines := Build(sampleResults(), parse(t, "stack=6&cdnN=1"), 1)
	if len(lines) != 1 || lines[0] != "[2606:4700::1]:443#IPv6 1" {
		t.Errorf("ipv6: %v", lines)
	}
}

func relayResults() []model.Result {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return append(sampleResults(),
		model.Result{IP: "9.9.9.1", Port: 443, Kind: model.KindRelay, Region: "HK", RelayMs: 120, RelayOK: true, RelayAt: now, TestedAt: now},
		model.Result{IP: "9.9.9.2", Port: 8443, Kind: model.KindRelay, Region: "HK", RelayMs: 80, RelayOK: true, RelayAt: now, TestedAt: now},
		model.Result{IP: "9.9.9.3", Port: 443, Kind: model.KindRelay, Region: "JP", TestedAt: now},
	)
}

func TestBuildTypeDefaultCDNExcludesRelay(t *testing.T) {
	lines := Build(relayResults(), parse(t, "cdnN=5"), 1)
	if len(lines) != 3 {
		t.Fatalf("default cdn should skip relays, got %v", lines)
	}
	for _, l := range lines {
		if strings.Contains(l, "9.9.9.") {
			t.Errorf("relay leaked into default subscription: %v", lines)
		}
	}
}

func TestBuildRelayTypeAndQuota(t *testing.T) {
	lines := Build(relayResults(), parse(t, "type=relay&relayN=1"), 1)
	if len(lines) != 2 {
		t.Fatalf("relay type should list one relay per region, got %v", lines)
	}
	if !strings.Contains(lines[0], "9.9.9.2") {
		t.Errorf("relay should sort by local latency first: %v", lines)
	}
	for _, l := range lines {
		if !strings.Contains(l, "9.9.9.") || !strings.Contains(l, "#中转") {
			t.Errorf("unexpected relay line: %q", l)
		}
	}
	// Local relay latency is only filtered by relayMs.
	if got := Build(relayResults(), parse(t, "type=relay&relayN=2&relayMs=100"), 1); len(got) != 1 {
		t.Errorf("relayMs filter: %v", got)
	}
	// Regional quota alone drives the type=relay subscription.
	if got := Build(relayResults(), parse(t, "type=relay&relayRn=HK.10"), 1); len(got) != 2 {
		t.Errorf("relayRn quota: %v", got)
	}
}

func TestBuildAllSplitsQuotas(t *testing.T) {
	p := parse(t, "type=all&cdnN=1&relayN=2&cdnRn=HK.1&relayRn=HK.2")
	cdn, relay := BuildParts(relayResults(), p, 1)
	if len(cdn) != 2 || len(relay) != 3 {
		t.Fatalf("cdn=%v relay=%v", cdn, relay)
	}
	for _, l := range relay {
		if !strings.Contains(l, "9.9.9.") {
			t.Errorf("unexpected relay line: %q", l)
		}
	}
}

func TestErrLine(t *testing.T) {
	if msg := ErrLine("cdnN"); !strings.Contains(msg, "cdnN") || !strings.Contains(msg, "取值不合法") {
		t.Errorf("unexpected error line: %q", msg)
	}
	if msg := ErrLine("relayN/relayRn"); !strings.Contains(msg, "relayN/relayRn") || !strings.Contains(msg, "至少") {
		t.Errorf("unexpected quota error line: %q", msg)
	}
}
