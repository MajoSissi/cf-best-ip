package source

import (
	"testing"

	"cf-best-ip/internal/model"
)

func TestParseIPv4AndPorts(t *testing.T) {
	body := "\ufeff# comment\n1.1.1.1:443#香港 HK\n2.2.2.2\n3.3.3.3:8443 #SJC\n\r\n10.0.0.1:443\n[2606:4700::1]:443#IPv6\n2606:4700::2\n4.4.4.4:2053#新加坡 移动\n1.1.1.1:443\n"
	cands := Parse(model.Source{ID: "s01"}, body)
	if len(cands) != 5 {
		t.Fatalf("want 5 candidates, got %d: %+v", len(cands), cands)
	}
	want := []struct {
		ip   string
		port int
		reg  string
		car  string
	}{
		{"1.1.1.1", 443, "HK", ""},
		{"2.2.2.2", 443, "", ""},
		{"3.3.3.3", 8443, "US", ""},
		{"2606:4700::1", 443, "", ""},
		{"4.4.4.4", 2053, "SG", "移动"},
	}
	for i, w := range want {
		c := cands[i]
		if c.IP != w.ip || c.Port != w.port || c.RegionHint != w.reg || c.Carrier != w.car {
			t.Errorf("candidate %d = %+v, want %+v", i, c, w)
		}
		if c.SourceID != "s01" {
			t.Errorf("candidate %d source = %q", i, c.SourceID)
		}
	}
}

func TestParseRejectsInvalid(t *testing.T) {
	body := "999.1.1.1:443\nfoo\n1.1.1.1:70000\n127.0.0.1:443\n"
	if got := Parse(model.Source{ID: "x"}, body); len(got) != 0 {
		t.Fatalf("want no candidates, got %+v", got)
	}
}

func TestParseSourceType(t *testing.T) {
	body := "1.2.3.4:443#HK\n8.8.8.8:443\n"
	relay := Parse(model.Source{ID: "r1", Type: model.SourceRelay, Group: "ProxyIP"}, body)
	if len(relay) != 2 {
		t.Fatalf("want 2 relay candidates, got %d", len(relay))
	}
	for _, c := range relay {
		if c.Kind != model.KindRelay {
			t.Errorf("relay source candidate kind = %q, want relay", c.Kind)
		}
	}
	cdn := Parse(model.Source{ID: "c1", Type: model.SourceCDN}, body)
	if len(cdn) != 2 {
		t.Fatalf("want 2 cdn candidates, got %d", len(cdn))
	}
	for _, c := range cdn {
		if c.Kind == model.KindRelay {
			t.Errorf("cdn source candidate kind = relay")
		}
	}
	// A group named 中转 must not decide the type; type drives parsing.
	legacy := Parse(model.Source{ID: "c2", Type: model.SourceCDN, Group: "中转"}, body)
	for _, c := range legacy {
		if c.Kind == model.KindRelay {
			t.Errorf("group must not turn a CDN source into relay")
		}
	}
}
func TestMergePrefersEarlierSource(t *testing.T) {
	a := []model.Candidate{{IP: "1.1.1.1", Port: 443, SourceID: "s01", RegionHint: "HK"}}
	b := []model.Candidate{{IP: "1.1.1.1", Port: 443, SourceID: "s02"}, {IP: "2.2.2.2", Port: 443, SourceID: "s02"}}
	got := Merge([][]model.Candidate{a, b})
	if len(got) != 2 {
		t.Fatalf("want 2, got %d", len(got))
	}
	if got[0].SourceID != "s01" || got[0].RegionHint != "HK" {
		t.Errorf("expected first source to win: %+v", got[0])
	}
}

func TestMergeFillsRegionHint(t *testing.T) {
	a := []model.Candidate{{IP: "1.1.1.1", Port: 443, SourceID: "s01"}}
	b := []model.Candidate{{IP: "1.1.1.1", Port: 443, SourceID: "s02", RegionHint: "JP", Carrier: "电信"}}
	got := Merge([][]model.Candidate{a, b})
	if got[0].RegionHint != "JP" || got[0].Carrier != "电信" {
		t.Errorf("expected hint filled from later source: %+v", got[0])
	}
	if got[0].SourceID != "s01" {
		t.Errorf("expected source to stay s01: %+v", got[0])
	}
}
