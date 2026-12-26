// Package tester measures candidates through TLS SNI against a Cloudflare
// speed endpoint. Latency (handshake) and speed (download) are independent
// optional tests.
package tester

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cf-best-ip/internal/model"
	"cf-best-ip/internal/netx"
	"cf-best-ip/internal/region"
)

// Options controls a test run.
type Options struct {
	Concurrency int
	Timeout     time.Duration
	Bytes       int
	SniHost     string
	ProxyURL    string
	// OnResult, when set, is called as each candidate finishes; it must be
	// safe for concurrent use.
	OnResult func(model.Result)
}

func baseResult(c model.Candidate) model.Result {
	return model.Result{
		IP:       c.IP,
		Port:     c.Port,
		Kind:     c.Kind,
		SourceID: c.SourceID,
		Tag:      c.Tag,
		Region:   c.RegionHint,
		Carrier:  c.Carrier,
		TestedAt: time.Now(),
	}
}

// handshake dials the candidate (optionally through a proxy) and performs a
// TLS handshake with the configured SNI host. It returns the handshake
// duration and the established connection.
func handshake(ctx context.Context, c model.Candidate, opt Options) (net.Conn, time.Duration, error) {
	addr := net.JoinHostPort(c.IP, strconv.Itoa(c.Port))
	raw, err := netx.DialContext(ctx, opt.ProxyURL, addr, opt.Timeout)
	if err != nil {
		return nil, 0, err
	}
	tc := tls.Client(raw, &tls.Config{ServerName: opt.SniHost, InsecureSkipVerify: true})
	_ = tc.SetDeadline(time.Now().Add(opt.Timeout))
	start := time.Now()
	if err := tc.HandshakeContext(ctx); err != nil {
		_ = tc.Close()
		return nil, 0, err
	}
	return tc, time.Since(start), nil
}

func applyColo(res *model.Result, resp *http.Response) {
	for k, vals := range resp.Header {
		if strings.EqualFold(k, "cf-ray") && len(vals) > 0 {
			colo := strings.ToUpper(vals[0])
			if i := strings.LastIndex(colo, "-"); i >= 0 {
				colo = colo[i+1:]
			}
			res.Colo = colo
			if res.Region == "" {
				if cc := region.FromColo(colo); cc != "" {
					res.Region = cc
				}
			}
		}
	}
}

func fillRegion(res *model.Result) {
	if res.Region == "" {
		res.Region = "OT"
	}
}

func newRequest(ctx context.Context, sni string, bytes int) *http.Request {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://"+sni+"/__down?bytes="+strconv.Itoa(bytes), nil)
	req.Host = sni
	req.Header.Set("User-Agent", "cf-best-ip/1.0")
	req.Header.Set("Connection", "close")
	return req
}

// isTimeout reports whether err was caused by the per-node timeout rather
// than by an explicit failure or a force-stop. A force-stop cancels ctx, which
// is not counted as a timeout.
func isTimeout(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// TestLatency performs a TLS handshake and a minimal HTTP request. It never
// downloads a body.
func TestLatency(ctx context.Context, c model.Candidate, opt Options) model.Result {
	res := baseResult(c)
	res.LatencyAt = time.Now()
	conn, hs, err := handshake(ctx, c, opt)
	if err != nil {
		res.LatencyTimedOut = isTimeout(ctx, err)
		return res
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(opt.Timeout))
	req := newRequest(ctx, opt.SniHost, 0)
	if err := req.Write(conn); err != nil {
		res.LatencyTimedOut = isTimeout(ctx, err)
		return res
	}
	br := bufio.NewReaderSize(conn, 4096)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		res.LatencyTimedOut = isTimeout(ctx, err)
		return res
	}
	defer resp.Body.Close()
	applyColo(&res, resp)
	if resp.StatusCode != http.StatusOK {
		return res
	}
	res.LatencyMs = round2(float64(hs.Microseconds()) / 1000)
	res.LatencyOK = true
	fillRegion(&res)
	return res
}

// TestSpeed downloads opt.Bytes through the candidate and reports throughput
// in Mbps.
func TestSpeed(ctx context.Context, c model.Candidate, opt Options) model.Result {
	res := baseResult(c)
	res.SpeedAt = time.Now()
	conn, _, err := handshake(ctx, c, opt)
	if err != nil {
		res.SpeedTimedOut = isTimeout(ctx, err)
		return res
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(opt.Timeout * 2))
	req := newRequest(ctx, opt.SniHost, opt.Bytes)
	if err := req.Write(conn); err != nil {
		res.SpeedTimedOut = isTimeout(ctx, err)
		return res
	}
	br := bufio.NewReaderSize(conn, 64*1024)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		res.SpeedTimedOut = isTimeout(ctx, err)
		return res
	}
	defer resp.Body.Close()
	applyColo(&res, resp)
	if resp.StatusCode != http.StatusOK {
		return res
	}
	start := time.Now()
	n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, int64(opt.Bytes)))
	elapsed := time.Since(start)
	if n <= 0 || elapsed <= 0 {
		return res
	}
	if err != nil && n < int64(opt.Bytes)/4 {
		res.SpeedTimedOut = isTimeout(ctx, err)
		return res
	}
	res.SpeedMbps = round2(float64(n) * 8 / elapsed.Seconds() / 1e6)
	res.SpeedOK = true
	fillRegion(&res)
	return res
}

// TestRelay measures the TCP connect time from this host to a relay endpoint.
// Relays are reverse proxies, not Cloudflare edge nodes: the result only shows
// local reachability and latency to the relay itself, not the relay's path to
// Cloudflare.
func TestRelay(ctx context.Context, c model.Candidate, opt Options) model.Result {
	res := baseResult(c)
	res.RelayAt = time.Now()
	addr := net.JoinHostPort(c.IP, strconv.Itoa(c.Port))
	start := time.Now()
	conn, err := netx.DialContext(ctx, opt.ProxyURL, addr, opt.Timeout)
	if err != nil {
		res.RelayTimedOut = isTimeout(ctx, err)
		return res
	}
	_ = conn.Close()
	res.RelayMs = round2(float64(time.Since(start).Microseconds()) / 1000)
	res.RelayOK = true
	fillRegion(&res)
	return res
}

// RunLatency tests all candidates concurrently and returns one result per
// candidate (failed ones have LatencyOK=false).
func RunLatency(ctx context.Context, cands []model.Candidate, opt Options) []model.Result {
	return run(ctx, cands, opt, TestLatency)
}

// RunRelay tests relay TCP latency for all candidates concurrently.
func RunRelay(ctx context.Context, cands []model.Candidate, opt Options) []model.Result {
	return run(ctx, cands, opt, TestRelay)
}

// RunSpeed tests all candidates concurrently and returns one result per
// candidate (failed ones have SpeedOK=false).
func RunSpeed(ctx context.Context, cands []model.Candidate, opt Options) []model.Result {
	return run(ctx, cands, opt, TestSpeed)
}

func run(ctx context.Context, cands []model.Candidate, opt Options, fn func(context.Context, model.Candidate, Options) model.Result) []model.Result {
	if opt.Concurrency < 1 {
		opt.Concurrency = 1
	}
	var (
		mu  sync.Mutex
		out = make([]model.Result, 0, len(cands))
		wg  sync.WaitGroup
		sem = make(chan struct{}, opt.Concurrency)
	)
	for _, c := range cands {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(c model.Candidate) {
			defer wg.Done()
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			r := fn(ctx, c, opt)
			mu.Lock()
			out = append(out, r)
			mu.Unlock()
			if opt.OnResult != nil {
				opt.OnResult(r)
			}
		}(c)
	}
	wg.Wait()
	Sort(out)
	return out
}

// Sort orders results by speed desc, latency asc, then address.
func Sort(results []model.Result) {
	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i], results[j]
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

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}
