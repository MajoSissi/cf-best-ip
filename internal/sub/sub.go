// Package sub turns stored results into shareable subscription lines.
package sub

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"cf-best-ip/internal/model"
	"cf-best-ip/internal/region"
)

// Subscription types. CDN edge nodes carry TLS latency/speed results; relay
// endpoints are reverse proxies measured only for local TCP latency.
const (
	TypeCDN   = "cdn"
	TypeRelay = "relay"
	TypeAll   = "all"
)

// Query parameters are symmetric between the two node classes:
//
//	cdnN / cdnRn / cdnMs / cdnMbps / cdnPorts / cdnSort / cdnCarrier
//	relayN / relayRn / relayMs / relayPorts
//
// The suffix always means the same thing; the prefix selects the class.

var tlsPorts = map[int]bool{443: true, 8443: true, 2053: true, 2083: true, 2087: true, 2096: true}

var carriers = map[string]bool{"移动": true, "电信": true, "联通": true, "广电": true}

// Params are parsed subscription query parameters.
type Params struct {
	Type       string
	Regions    map[string]bool // nil with AllRegions true means every region
	AllRegions bool

	CDNN          int
	CDNPerRegion  map[string]int
	CDNMaxMs      float64
	HasCDNMaxMs   bool
	CDNMinMbps    float64
	HasCDNMinMbps bool
	CDNCarriers   map[string]bool
	CDNPorts      string
	CDNSort       string // "speed" (default) or "latency"

	RelayN         int
	RelayPerRegion map[string]int
	RelayMaxMs     float64
	HasRelayMaxMs  bool
	RelayPorts     string

	Random bool
	IPv6   bool
	Fmt    string
	HasFmt bool
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func isDecimal(s string) bool {
	if s == "" || s == "." {
		return false
	}
	dot := false
	for _, c := range s {
		if c == '.' {
			if dot {
				return false
			}
			dot = true
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func parseCount(raw, param string, min, max int) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	if !isDigits(s) {
		return 0, errors.New(param)
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < min || v > max {
		return 0, errors.New(param)
	}
	return v, nil
}

// parsePerRegion parses `CC.数量,...` quota overrides.
func parsePerRegion(raw, param string) (map[string]int, error) {
	out := map[string]int{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out, nil
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		pieces := strings.Split(part, ".")
		if len(pieces) != 2 {
			return nil, errors.New(param)
		}
		cc := strings.ToUpper(strings.TrimSpace(pieces[0]))
		if !regionCode(cc) {
			return nil, errors.New(param)
		}
		v, err := strconv.Atoi(pieces[1])
		if err != nil || v < 0 || v > 1000 {
			return nil, errors.New(param)
		}
		out[cc] = v
	}
	return out, nil
}

func parseFloat(raw, param string) (float64, bool, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false, nil
	}
	if !isDecimal(s) {
		return 0, false, errors.New(param)
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0, false, errors.New(param)
	}
	return v, true, nil
}

func parsePorts(raw, param string) (string, error) {
	v := strings.TrimSpace(raw)
	switch v {
	case "", "all":
		return "all", nil
	case "443", "tls":
		return v, nil
	}
	return "", errors.New(param)
}

func quotaSet(n int, per map[string]int) bool {
	if n > 0 {
		return true
	}
	for _, v := range per {
		if v > 0 {
			return true
		}
	}
	return false
}

// Parse validates and parses subscription query parameters. Unknown
// parameters are ignored; invalid values return an error naming the parameter.
func Parse(q url.Values) (Params, error) {
	p := Params{
		Type:           TypeCDN,
		Regions:        nil,
		AllRegions:     true,
		CDNPerRegion:   map[string]int{},
		RelayPerRegion: map[string]int{},
		CDNCarriers:    map[string]bool{},
		CDNPorts:       "all",
		RelayPorts:     "all",
		CDNSort:        "speed",
	}

	if raw := strings.ToLower(strings.TrimSpace(q.Get("type"))); raw != "" {
		switch raw {
		case TypeCDN, TypeRelay, TypeAll:
			p.Type = raw
		default:
			return p, errors.New("type")
		}
	}

	var err error
	if p.CDNN, err = parseCount(q.Get("cdnN"), "cdnN", 0, 1000); err != nil {
		return p, err
	}
	if p.CDNPerRegion, err = parsePerRegion(q.Get("cdnRn"), "cdnRn"); err != nil {
		return p, err
	}
	if p.RelayN, err = parseCount(q.Get("relayN"), "relayN", 0, 1000); err != nil {
		return p, err
	}
	if p.RelayPerRegion, err = parsePerRegion(q.Get("relayRn"), "relayRn"); err != nil {
		return p, err
	}
	switch p.Type {
	case TypeCDN:
		if !quotaSet(p.CDNN, p.CDNPerRegion) {
			return p, errors.New("cdnN/cdnRn")
		}
	case TypeRelay:
		if !quotaSet(p.RelayN, p.RelayPerRegion) {
			return p, errors.New("relayN/relayRn")
		}
	case TypeAll:
		if !quotaSet(p.CDNN, p.CDNPerRegion) {
			return p, errors.New("cdnN/cdnRn")
		}
		if !quotaSet(p.RelayN, p.RelayPerRegion) {
			return p, errors.New("relayN/relayRn")
		}
	}

	if raw, ok := q["regions"]; ok && len(raw) > 0 {
		rawRegions := strings.TrimSpace(raw[0])
		if rawRegions == "" {
			return p, errors.New("regions")
		}
		if strings.EqualFold(rawRegions, "all") {
			p.AllRegions = true
		} else {
			set := map[string]bool{}
			for _, token := range strings.Split(rawRegions, ",") {
				cc := strings.ToUpper(strings.TrimSpace(token))
				if !regionCode(cc) {
					return p, errors.New("regions")
				}
				set[cc] = true
			}
			p.Regions = set
			p.AllRegions = false
		}
	}
	if p.Regions != nil {
		for cc := range p.CDNPerRegion {
			p.Regions[cc] = true
		}
		for cc := range p.RelayPerRegion {
			p.Regions[cc] = true
		}
	}

	if p.CDNMaxMs, p.HasCDNMaxMs, err = parseFloat(q.Get("cdnMs"), "cdnMs"); err != nil {
		return p, err
	}
	if p.CDNMinMbps, p.HasCDNMinMbps, err = parseFloat(q.Get("cdnMbps"), "cdnMbps"); err != nil {
		return p, err
	}
	if p.RelayMaxMs, p.HasRelayMaxMs, err = parseFloat(q.Get("relayMs"), "relayMs"); err != nil {
		return p, err
	}
	if p.CDNPorts, err = parsePorts(q.Get("cdnPorts"), "cdnPorts"); err != nil {
		return p, err
	}
	if p.RelayPorts, err = parsePorts(q.Get("relayPorts"), "relayPorts"); err != nil {
		return p, err
	}

	if raw := strings.TrimSpace(q.Get("cdnCarrier")); raw != "" {
		for _, token := range strings.Split(raw, ",") {
			token = strings.TrimSpace(token)
			if token == "" {
				continue
			}
			if !carriers[token] {
				return p, errors.New("cdnCarrier")
			}
			p.CDNCarriers[token] = true
		}
	}
	if raw := strings.TrimSpace(q.Get("cdnSort")); raw != "" {
		switch raw {
		case "speed", "latency":
			p.CDNSort = raw
		default:
			return p, errors.New("cdnSort")
		}
	}
	if raw := strings.TrimSpace(q.Get("mode")); raw != "" {
		if raw != "random" {
			return p, errors.New("mode")
		}
		p.Random = true
	}
	if raw := strings.TrimSpace(q.Get("stack")); raw != "" {
		if raw != "6" {
			return p, errors.New("stack")
		}
		p.IPv6 = true
	}
	if raw, ok := q["fmt"]; ok && len(raw) > 0 {
		v := strings.ReplaceAll(strings.ReplaceAll(raw[0], "\r", ""), "\n", "")
		if utf8.RuneCountInString(v) > 300 {
			v = string([]rune(v)[:300])
		}
		if strings.TrimSpace(v) != "" {
			p.Fmt, p.HasFmt = v, true
		}
	}
	return p, nil
}

func regionCode(cc string) bool {
	if len(cc) != 2 {
		return false
	}
	return region.Valid(cc) || cc == "SW"
}

const (
	lineFormatHelp  = "参数错误：%s 的取值不合法，请检查订阅链接"
	quotaFormatHelp = "参数错误：%s 至少要填写一个，请检查订阅链接"
)

// ErrLine returns the human-readable comment for a bad parameter.
func ErrLine(param string) string {
	if strings.Contains(param, "/") {
		return fmt.Sprintf(quotaFormatHelp, param)
	}
	return fmt.Sprintf(lineFormatHelp, param)
}

func cdnPortOK(r model.Result, p Params) bool {
	switch p.CDNPorts {
	case "443":
		return r.Port == 443
	case "tls":
		return tlsPorts[r.Port]
	}
	return true
}

func relayPortOK(r model.Result, p Params) bool {
	switch p.RelayPorts {
	case "443":
		return r.Port == 443
	case "tls":
		return tlsPorts[r.Port]
	}
	return true
}

func sortCDN(list []model.Result, priority string) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if priority == "latency" {
			if a.HasLatency() != b.HasLatency() {
				return a.HasLatency()
			}
			if a.HasLatency() && a.LatencyMs != b.LatencyMs {
				return a.LatencyMs < b.LatencyMs
			}
			if a.HasSpeed() != b.HasSpeed() {
				return a.HasSpeed()
			}
			if a.HasSpeed() && a.SpeedMbps != b.SpeedMbps {
				return a.SpeedMbps > b.SpeedMbps
			}
			return a.Key() < b.Key()
		}
		if a.HasSpeed() != b.HasSpeed() {
			return a.HasSpeed()
		}
		if a.HasSpeed() && a.SpeedMbps != b.SpeedMbps {
			return a.SpeedMbps > b.SpeedMbps
		}
		if a.HasLatency() != b.HasLatency() {
			return a.HasLatency()
		}
		if a.HasLatency() && a.LatencyMs != b.LatencyMs {
			return a.LatencyMs < b.LatencyMs
		}
		return a.Key() < b.Key()
	})
}

func sortRelay(list []model.Result) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.HasRelay() != b.HasRelay() {
			return a.HasRelay()
		}
		if a.HasRelay() && a.RelayMs != b.RelayMs {
			return a.RelayMs < b.RelayMs
		}
		return a.Key() < b.Key()
	})
}

// render groups nodes by region and applies the per-region quota.
func render(list []model.Result, p Params, n int, per map[string]int, rng *rand.Rand) []string {
	groups := map[string][]model.Result{}
	for _, r := range list {
		cc := strings.ToUpper(r.Region)
		if cc == "" {
			cc = "OT"
		}
		if !p.AllRegions && !p.Regions[cc] {
			continue
		}
		groups[cc] = append(groups[cc], r)
	}
	codes := make([]string, 0, len(groups))
	for cc := range groups {
		codes = append(codes, cc)
	}
	sort.Strings(codes)

	out := make([]string, 0, len(codes)*n)
	for _, cc := range codes {
		group := groups[cc]
		if p.Random {
			rng.Shuffle(len(group), func(i, j int) { group[i], group[j] = group[j], group[i] })
		}
		limit := n
		if v, ok := per[cc]; ok {
			limit = v
		}
		if limit > len(group) {
			limit = len(group)
		}
		label := cc
		if p.IPv6 {
			label = "IPv6"
		}
		for i := range limit {
			out = append(out, formatLine(group[i], label, i+1, p))
		}
	}
	return out
}

// BuildParts filters and formats results into separate CDN and relay groups.
func BuildParts(results []model.Result, p Params, nowSeed int64) (cdn, relay []string) {
	rng := rand.New(rand.NewPCG(uint64(nowSeed), uint64(nowSeed)>>32))

	if p.Type != TypeRelay {
		list := make([]model.Result, 0, len(results))
		for _, r := range results {
			if r.IsRelay() || r.IsIPv6() != p.IPv6 || !cdnPortOK(r, p) {
				continue
			}
			if !r.LatencyOK && !r.SpeedOK {
				continue
			}
			if p.HasCDNMaxMs && (!r.HasLatency() || r.LatencyMs > p.CDNMaxMs) {
				continue
			}
			if p.HasCDNMinMbps && (!r.HasSpeed() || r.SpeedMbps < p.CDNMinMbps) {
				continue
			}
			if len(p.CDNCarriers) > 0 && r.Carrier != "" && !p.CDNCarriers[r.Carrier] {
				continue
			}
			list = append(list, r)
		}
		sortCDN(list, p.CDNSort)
		cdn = render(list, p, p.CDNN, p.CDNPerRegion, rng)
	}

	if p.Type != TypeCDN {
		list := make([]model.Result, 0, len(results))
		for _, r := range results {
			if !r.IsRelay() || !relayPortOK(r, p) {
				continue
			}
			// A relay that has been latency-tested and failed is dead weight:
			// never output it again. Untested relays pass through until the
			// relay task has seen them.
			if !r.RelayAt.IsZero() && !r.RelayOK {
				continue
			}
			if p.HasRelayMaxMs && (!r.HasRelay() || r.RelayMs > p.RelayMaxMs) {
				continue
			}
			list = append(list, r)
		}
		sortRelay(list)
		if p.Random {
			rng.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
		}
		relay = render(list, p, p.RelayN, p.RelayPerRegion, rng)
	}
	return cdn, relay
}

// Build filters and formats results into one subscription line list.
func Build(results []model.Result, p Params, nowSeed int64) []string {
	cdn, relay := BuildParts(results, p, nowSeed)
	return append(cdn, relay...)
}

func addrOf(r model.Result) string {
	ip := r.IP
	if strings.Contains(ip, ":") {
		ip = "[" + ip + "]"
	}
	return ip + ":" + strconv.Itoa(r.Port)
}

// latencyValue returns the latency shown in subscription labels: local TCP
// latency for relays, TLS handshake latency for CDN edge nodes.
func latencyValue(r model.Result) float64 {
	if r.IsRelay() {
		return r.RelayMs
	}
	return r.LatencyMs
}

func formatLine(r model.Result, cc string, seq int, p Params) string {
	addr := addrOf(r)
	if !p.HasFmt {
		if cc == "IPv6" {
			return addr + "#IPv6 " + strconv.Itoa(seq)
		}
		if r.IsRelay() {
			return addr + "#中转 " + region.Name(cc) + " " + cc + " " + strconv.Itoa(seq)
		}
		return fmt.Sprintf("%s#%s %s %d", addr, region.Name(cc), cc, seq)
	}
	name := p.Fmt
	name = strings.NewReplacer(
		"{地区}", ipv6Or(cc, func() string { return region.Name(cc) }),
		"{代码}", cc,
		"{序号}", strconv.Itoa(seq),
		"{延迟}", fmt.Sprintf("%.0fms", latencyValue(r)),
		"{网速}", fmt.Sprintf("%.1fMbps", r.SpeedMbps),
		"{运营商}", r.Carrier,
		"{来源}", r.SourceName,
		"{端口}", strconv.Itoa(r.Port),
		"{日期}", dateOf(r),
		"{标签}", r.Tag,
		"{旗帜}", flagEmoji(cc),
	).Replace(name)
	name = strings.Join(strings.Fields(strings.ReplaceAll(strings.ReplaceAll(name, "[ ]", ""), "[]", "")), " ")
	if name == "" {
		return addr
	}
	return addr + "#" + name
}

func ipv6Or(cc string, fn func() string) string {
	if cc == "IPv6" {
		return "IPv6"
	}
	return fn()
}

func flagEmoji(cc string) string {
	if len(cc) != 2 {
		return ""
	}
	for _, c := range cc {
		if c < 'A' || c > 'Z' {
			return ""
		}
	}
	runes := make([]rune, 0, 2)
	for _, c := range cc {
		runes = append(runes, rune(0x1F1E6+c-'A'))
	}
	return string(runes)
}

// dateOf returns the test date (YYYY-MM-DD).
func dateOf(r model.Result) string {
	t := r.TestedAt
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}
