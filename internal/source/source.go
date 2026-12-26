// Package source fetches and parses upstream IP/domain/relay lists.
package source

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"cf-best-ip/internal/model"
	"cf-best-ip/internal/region"
)

const maxBody = 16 << 20

// Fetch retrieves a source URL and returns its body.
func Fetch(ctx context.Context, client *http.Client, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "cf-best-ip/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxBody {
		return "", fmt.Errorf("响应超过 %d 字节", maxBody)
	}
	return string(b), nil
}

var (
	v6BracketRe = regexp.MustCompile(`\[([0-9a-fA-F:.]+)\]:(\d{1,5})`)
	v6BareRe    = regexp.MustCompile(`^([0-9a-fA-F]{0,4}(?::[0-9a-fA-F]{0,4}){2,7})$`)
	portSufRe   = regexp.MustCompile(`:(\d{1,5})(?:$|[^0-9])`)
	domainRe    = regexp.MustCompile(`^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?\.)+[a-zA-Z]{2,}$`)
	csvRowRe    = regexp.MustCompile(`^([^,\s]+),\s*(\d{1,5})\s*,\s*([A-Za-z]{2})`)
	plainCCRe   = regexp.MustCompile(`^([^#\s]+)#([A-Za-z]{2})(?:$|[-\s])`)
	autosubRe   = regexp.MustCompile(`^([0-9.]+):(\d+)#([A-Z]{2})`)
	ccTagRe     = regexp.MustCompile(`\b([A-Z]{2})\b`)
)

// Parse parses a source body into candidates according to the source format.
func Parse(src model.Source, body string) []model.Candidate {
	format := src.Format
	if format == "" {
		if src.Type == model.SourceRelay {
			format = "relay"
		} else {
			switch src.Group {
			case "IPv6":
				format = "ipv6"
			case "域名":
				format = "domain"
			case "WARP":
				format = "warp"
			default:
				format = "list"
			}
		}
	}
	var cands []model.Candidate
	switch format {
	case "ipv6":
		cands = parseIPv6List(src, body)
	case "domain":
		cands = parseDomainList(src, body)
	case "warp":
		cands = parseWarpList(src, body)
	case "zipcm", "ipdb", "autosub", "baregeo", "barecc", "cbjson", "qianqi", "rxcsv", "emilia", "farel", "wwuyi":
		cands = parseRelay(src, format, body)
	case "relay":
		cands = parseRelay(src, "loose", body)
	default:
		cands = parseList(src, body)
	}
	if src.IsRelay() {
		for i := range cands {
			if cands[i].Kind != model.KindWarp {
				cands[i].Kind = model.KindRelay
			}
		}
	}
	return cands
}

func cleanLine(raw string) string {
	line := strings.TrimSpace(raw)
	line = strings.TrimPrefix(line, "\ufeff")
	line = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || r == '\r' {
			return -1
		}
		return r
	}, line)
	return strings.TrimPrefix(line, "//")
}

func isPublicIPv4(ip net.IP) bool {
	return ip != nil && ip.To4() != nil && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsMulticast()
}

func isPublicIPv6(ip net.IP) bool {
	return ip != nil && ip.To4() == nil && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsMulticast() && !ip.IsLinkLocalUnicast()
}

func normalizeDomain(s string) string {
	s = strings.TrimSpace(strings.ToLower(strings.TrimSuffix(s, ".")))
	if len(s) > 253 || !domainRe.MatchString(s) {
		return ""
	}
	return s
}

// parseList handles plain `ip[:port][#tag]` and `[v6]:port#tag` lines.
func parseList(src model.Source, body string) []model.Candidate {
	var out []model.Candidate
	seen := map[string]struct{}{}
	for _, raw := range strings.Split(body, "\n") {
		line := cleanLine(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		addrPart, tag := line, ""
		if i := strings.Index(line, "#"); i >= 0 {
			addrPart = strings.TrimSpace(line[:i])
			tag = strings.TrimSpace(line[i+1:])
		}
		addrPart = strings.Fields(addrPart)[0]
		if addrPart == "" {
			continue
		}
		if m := v6BracketRe.FindStringSubmatch(addrPart); m != nil {
			ip := net.ParseIP(m[1])
			port, _ := strconv.Atoi(m[2])
			if !isPublicIPv6(ip) || port < 1 || port > 65535 {
				continue
			}
			c := makeCandidate(src, ip.String(), port, model.KindIPv6, tag)
			if addUnique(&out, seen, c) {
				continue
			}
			continue
		}
		ipStr := addrPart
		port := 443
		if pm := portSufRe.FindStringSubmatchIndex(addrPart); pm != nil && !strings.Contains(ipStr[pm[2]:pm[3]], ":") {
			p, _ := strconv.Atoi(addrPart[pm[2]:pm[3]])
			if p >= 1 && p <= 65535 {
				port = p
				ipStr = addrPart[:pm[0]]
			}
		}
		ip := net.ParseIP(ipStr)
		if !isPublicIPv4(ip) {
			continue
		}
		c := makeCandidate(src, ip.String(), port, model.KindIPv4, tag)
		addUnique(&out, seen, c)
	}
	return out
}

func makeCandidate(src model.Source, host string, port int, kind, tag string) model.Candidate {
	regionHint, carrier := region.FromTag(tag)
	reg := strings.ToUpper(strings.TrimSpace(src.Region))
	if reg == "" {
		reg = regionHint
	}
	if cc := ccFromTag(tag); cc != "" && region.Valid(cc) {
		reg = cc
	}
	if tag == "" {
		tag = src.Name
	}
	return model.Candidate{IP: host, Port: port, Kind: kind, SourceID: src.ID, Tag: tag, RegionHint: reg, Carrier: carrier}
}

func ccFromTag(tag string) string {
	if tag == "" {
		return ""
	}
	if m := ccTagRe.FindStringSubmatch(tag); m != nil {
		if region.Valid(m[1]) && m[1] != "CF" {
			return m[1]
		}
	}
	return ""
}

func addUnique(out *[]model.Candidate, seen map[string]struct{}, c model.Candidate) bool {
	if _, ok := seen[c.Key()]; ok {
		return false
	}
	seen[c.Key()] = struct{}{}
	*out = append(*out, c)
	return true
}

func parseIPv6List(src model.Source, body string) []model.Candidate {
	var out []model.Candidate
	seen := map[string]struct{}{}
	for _, raw := range strings.Split(body, "\n") {
		line := cleanLine(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		addrPart, tag := line, ""
		if i := strings.Index(line, "#"); i >= 0 {
			addrPart = strings.TrimSpace(line[:i])
			tag = strings.TrimSpace(line[i+1:])
		}
		host, port := "", 443
		if m := v6BracketRe.FindStringSubmatch(addrPart); m != nil {
			host = m[1]
			port, _ = strconv.Atoi(m[2])
		} else {
			tok := strings.Fields(addrPart)[0]
			h, p, _ := strings.Cut(tok, ":")
			if p != "" {
				if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
					port = n
				}
				host = h
			} else {
				host = tok
			}
			if !v6BareRe.MatchString(host) {
				continue
			}
		}
		ip := net.ParseIP(host)
		if !isPublicIPv6(ip) || port < 1 || port > 65535 {
			continue
		}
		addUnique(&out, seen, makeCandidate(src, ip.String(), port, model.KindIPv6, tag))
	}
	return out
}

func parseDomainList(src model.Source, body string) []model.Candidate {
	var out []model.Candidate
	seen := map[string]struct{}{}
	for _, raw := range strings.Split(body, "\n") {
		line := cleanLine(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		hostPort, label := line, ""
		if i := strings.IndexAny(line, "#"); i >= 0 {
			hostPort = strings.TrimSpace(line[:i])
			label = strings.TrimSpace(line[i+1:])
		}
		hostPort = strings.Fields(hostPort)[0]
		if hostPort == "" || strings.Contains(hostPort, "/") {
			continue
		}
		if strings.Contains(hostPort, "[") || net.ParseIP(hostPort) != nil {
			continue
		}
		host, port := hostPort, 443
		if h, p, has := strings.Cut(hostPort, ":"); has && h != "" {
			n, err := strconv.Atoi(p)
			if err == nil && n > 0 && n < 65536 {
				host, port = h, n
			} else {
				continue
			}
		}
		host = normalizeDomain(host)
		if host == "" {
			continue
		}
		if i := strings.Index(label, "|"); i >= 0 {
			label = strings.TrimSpace(label[i+1:])
		}
		c := makeCandidate(src, host, port, model.KindDomain, label)
		if c.RegionHint == "" {
			c.RegionHint = strings.ToUpper(src.Region)
		}
		addUnique(&out, seen, c)
	}
	return out
}

func parseWarpList(src model.Source, body string) []model.Candidate {
	var out []model.Candidate
	seen := map[string]struct{}{}
	for _, raw := range strings.Split(body, "\n") {
		line := cleanLine(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		tok := strings.Fields(line)[0]
		if strings.HasPrefix(tok, "#") {
			continue
		}
		host := tok
		port := 443
		if h, p, has := strings.Cut(tok, ":"); has && !strings.Contains(h, ":") && !strings.HasPrefix(tok, "[") {
			if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
				host, port = h, n
			}
		}
		host = normalizeDomain(host)
		if host == "" {
			continue
		}
		c := makeCandidate(src, host, port, model.KindWarp, "WARP")
		addUnique(&out, seen, c)
	}
	return out
}

// parseRelay handles the relay formats. Relays are listed as-is; a separate
// task may measure local TCP latency to them, but they are never probed as
// Cloudflare edge nodes.
func parseRelay(src model.Source, format, body string) []model.Candidate {
	var out []model.Candidate
	seen := map[string]struct{}{}
	push := func(host string, port int, tag, regionHint string) {
		if host == "" || port < 1 || port > 65535 {
			return
		}
		c := makeCandidate(src, host, port, model.KindRelay, tag)
		if regionHint != "" {
			c.RegionHint = strings.ToUpper(regionHint)
		}
		if strings.EqualFold(src.Group, "WARP") {
			c.Kind = model.KindWarp
		}
		addUnique(&out, seen, c)
	}
	switch format {
	case "cbjson":
		var rows []struct {
			IP      string `json:"ip"`
			Port    int    `json:"port"`
			Country string `json:"country"`
		}
		if err := json.Unmarshal([]byte(body), &rows); err == nil {
			for _, r := range rows {
				push(r.IP, r.Port, src.Name, r.Country)
			}
		}
		return out
	case "rxcsv", "emilia":
		for _, raw := range strings.Split(body, "\n") {
			m := csvRowRe.FindStringSubmatch(strings.TrimSpace(raw))
			if m == nil {
				continue
			}
			ip := net.ParseIP(m[1])
			port, _ := strconv.Atoi(m[2])
			if !isPublicIPv4(ip) || isCFCloudflare(ip) {
				continue
			}
			push(ip.String(), port, src.Name, m[3])
		}
		return out
	case "farel":
		for _, raw := range strings.Split(body, "\n") {
			parts := strings.Split(strings.TrimSpace(raw), ",")
			if len(parts) < 2 {
				continue
			}
			ip := net.ParseIP(strings.TrimSpace(parts[0]))
			if !isPublicIPv4(ip) || isCFCloudflare(ip) {
				continue
			}
			cc := region.FromColo(strings.TrimSpace(parts[1]))
			if cc == "" {
				continue
			}
			push(ip.String(), 443, src.Name, cc)
		}
		return out
	case "ipdb":
		for _, raw := range strings.Split(body, "\n") {
			line := cleanLine(raw)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			addr, tag := line, ""
			if i := strings.Index(line, "#"); i >= 0 {
				addr, tag = strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
			}
			addr = strings.Fields(addr)[0]
			host, port := addr, 443
			if h, p, ok := strings.Cut(addr, ":"); ok && !strings.Contains(h, ":") {
				if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
					host, port = h, n
				}
			}
			ip := net.ParseIP(host)
			if !isPublicIPv4(ip) || isCFCloudflare(ip) {
				continue
			}
			cc := firstUpperCC(tag)
			if cc == "" {
				cc = strings.ToUpper(src.Region)
			}
			push(ip.String(), port, src.Name, cc)
		}
		return out
	case "zipcm", "wwuyi":
		for _, raw := range strings.Split(body, "\n") {
			line := cleanLine(raw)
			if line == "" {
				continue
			}
			addr, tag := line, ""
			if i := strings.Index(line, "#"); i >= 0 {
				addr, tag = strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:])
			}
			addr = strings.Fields(addr)[0]
			host, port := addr, 443
			if h, p, ok := strings.Cut(addr, ":"); ok && !strings.Contains(h, ":") {
				if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
					host, port = h, n
				}
			}
			ip := net.ParseIP(host)
			if !isPublicIPv4(ip) || isCFCloudflare(ip) {
				continue
			}
			cc, carrier := region.FromTag(tag)
			if cc == "" {
				cc = firstUpperCC(tag)
			}
			c := makeCandidate(src, ip.String(), port, model.KindRelay, tag)
			if cc != "" {
				c.RegionHint = cc
			}
			if carrier != "" {
				c.Carrier = carrier
			}
			addUnique(&out, seen, c)
		}
		return out
	case "qianqi":
		for _, raw := range strings.Split(body, "\n") {
			line := cleanLine(raw)
			m := autosubRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			ip := net.ParseIP(m[1])
			port, _ := strconv.Atoi(m[2])
			if !isPublicIPv4(ip) || isCFCloudflare(ip) {
				continue
			}
			push(ip.String(), port, src.Name, m[3])
		}
		return out
	case "autosub":
		for _, raw := range strings.Split(body, "\n") {
			line := cleanLine(raw)
			m := autosubRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			ip := net.ParseIP(m[1])
			port, _ := strconv.Atoi(m[2])
			if !isPublicIPv4(ip) || isCFCloudflare(ip) {
				continue
			}
			cc := m[3]
			if idx := strings.Index(line, "›"); idx >= 0 {
				rest := line[idx+len("›"):]
				if len(rest) >= 3 {
					if r := region.FromColo(rest[:3]); r != "" {
						cc = r
					}
				}
			}
			push(ip.String(), port, src.Name, cc)
		}
		return out
	case "barecc", "baregeo", "loose":
		for _, raw := range strings.Split(body, "\n") {
			line := cleanLine(raw)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			addr := line
			if i := strings.Index(addr, "#"); i >= 0 {
				addr = strings.TrimSpace(addr[:i])
			}
			fields := strings.Fields(addr)
			if len(fields) == 0 {
				continue
			}
			tok := fields[0]
			host, port := tok, 443
			if h, p, ok := strings.Cut(tok, ":"); ok && !strings.Contains(h, ":") {
				if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
					host, port = h, n
				}
			}
			ip := net.ParseIP(host)
			if !isPublicIPv4(ip) || isCFCloudflare(ip) {
				continue
			}
			tag := ""
			if i := strings.Index(line, "#"); i >= 0 {
				tag = strings.TrimSpace(line[i+1:])
			}
			cc := strings.ToUpper(src.Region)
			if cc == "" {
				if idx := strings.Index(line, "#"); idx >= 0 {
					cc = firstUpperCC(line[idx+1:])
				}
			}
			if cc == "" {
				tag = "中转"
			}
			c := makeCandidate(src, ip.String(), port, model.KindRelay, tag)
			if cc != "" {
				c.RegionHint = cc
			}
			if c.Kind == model.KindRelay {
				if f := strings.ToLower(src.Format); f == "" {
					c.Tag = src.Name
				}
			}
			addUnique(&out, seen, c)
		}
		return out
	default:
		// Fallback: try ip:port#CC lines.
		for _, raw := range strings.Split(body, "\n") {
			line := cleanLine(raw)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			tag := ""
			addrPart := line
			if i := strings.Index(line, "#"); i >= 0 {
				addrPart = strings.TrimSpace(line[:i])
				tag = strings.TrimSpace(line[i+1:])
			}
			addrPart = strings.Fields(addrPart)[0]
			host, port := addrPart, 443
			if h, p, ok := strings.Cut(addrPart, ":"); ok && !strings.Contains(h, ":") {
				if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
					host, port = h, n
				}
			}
			ip := net.ParseIP(host)
			if !isPublicIPv4(ip) || isCFCloudflare(ip) {
				continue
			}
			cc, _ := region.FromTag(tag)
			if cc == "" {
				cc = firstUpperCC(tag)
			}
			c := makeCandidate(src, ip.String(), port, model.KindRelay, tag)
			if cc != "" {
				c.RegionHint = cc
			}
			addUnique(&out, seen, c)
		}
		return out
	}
}

func firstUpperCC(s string) string {
	if m := ccTagRe.FindStringSubmatch(s); m != nil {
		if region.Valid(m[1]) && m[1] != "CF" {
			return m[1]
		}
	}
	return ""
}

// cloudflarePrefixes are Cloudflare's published IPv4 ranges; relay sources
// should exclude them (they belong to the official pool).
var cfRanges = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22",
	"141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20",
	"197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
	"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
}

var cfNets = func() []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cfRanges))
	for _, s := range cfRanges {
		if _, n, err := net.ParseCIDR(s); err == nil {
			out = append(out, n)
		}
	}
	return out
}()

func isCFCloudflare(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	for _, n := range cfNets {
		if n.Contains(v4) {
			return true
		}
	}
	return false
}

// Merge combines candidate lists with source priority (earlier sources win
// on duplicate keys). Missing region/carrier hints are filled from later
// sources that carry annotations for the same address.
func Merge(lists [][]model.Candidate) []model.Candidate {
	var out []model.Candidate
	index := make(map[string]int)
	for _, list := range lists {
		for _, c := range list {
			if i, ok := index[c.Key()]; ok {
				if out[i].RegionHint == "" && c.RegionHint != "" {
					out[i].RegionHint = c.RegionHint
				}
				if out[i].Carrier == "" && c.Carrier != "" {
					out[i].Carrier = c.Carrier
				}
				if out[i].Tag == "" && c.Tag != "" {
					out[i].Tag = c.Tag
				}
				continue
			}
			index[c.Key()] = len(out)
			out = append(out, c)
		}
	}
	return out
}
