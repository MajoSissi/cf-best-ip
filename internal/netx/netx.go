// Package netx provides HTTP clients and TCP/TLS dialing that optionally
// tunnel through an HTTP(S) or SOCKS5 forward proxy.
package netx

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ParseProxy validates a proxy URL. Empty string means no proxy. Supported
// schemes are http, https, socks5 and socks5h.
func ParseProxy(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("代理地址无效: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("代理仅支持 http://、https://、socks5:// 或 socks5h://")
	}
	if u.Host == "" {
		return nil, fmt.Errorf("代理地址缺少主机")
	}
	return u, nil
}

// NewClient returns an HTTP client that uses the given proxy when set.
func NewClient(timeout time.Duration, proxyRaw string) (*http.Client, error) {
	pu, err := ParseProxy(proxyRaw)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        32,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second,
	}
	if pu != nil {
		tr.Proxy = http.ProxyURL(pu)
	}
	return &http.Client{Timeout: timeout, Transport: tr}, nil
}

// ProxyTestResult is the outcome of a real HTTP request through a proxy.
type ProxyTestResult struct {
	OK        bool    `json:"ok"`
	Target    string  `json:"target"`
	Status    int     `json:"status,omitempty"`
	LatencyMs float64 `json:"latencyMs"`
	Error     string  `json:"error,omitempty"`
}

// ProxyTest sends a real HTTP request to target through proxyRaw and reports
// whether the request completed and how long it took. Unlike a TCP dial this
// exercises the proxy handshake, DNS and the HTTP response.
func ProxyTest(ctx context.Context, proxyRaw, target string, timeout time.Duration) ProxyTestResult {
	target = strings.TrimSpace(target)
	if target == "" {
		target = "google.com"
	}
	raw := target
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ProxyTestResult{Target: target, Error: "测试地址无效"}
	}
	raw = u.String()
	res := ProxyTestResult{Target: raw}
	if _, err := ParseProxy(proxyRaw); err != nil {
		res.Error = err.Error()
		return res
	}
	client, err := NewClient(timeout, proxyRaw)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	req.Header.Set("User-Agent", "cf-best-ip/1.0")
	resp, err := client.Do(req)
	res.LatencyMs = float64(time.Since(start).Microseconds()) / 1000
	if err != nil {
		res.Error = err.Error()
		return res
	}
	// Read a small prefix so the response actually started arriving, then
	// close instead of downloading the whole page.
	_, _ = io.CopyN(io.Discard, resp.Body, 1024)
	resp.Body.Close()
	res.Status = resp.StatusCode
	res.OK = resp.StatusCode > 0
	res.LatencyMs = float64(time.Since(start).Microseconds()) / 1000
	return res
}

// DialContext opens a TCP connection to addr, tunneling through the proxy
// when proxyRaw is not empty.
func DialContext(ctx context.Context, proxyRaw, addr string, timeout time.Duration) (net.Conn, error) {
	pu, err := ParseProxy(proxyRaw)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	if pu == nil {
		return d.DialContext(ctx, "tcp", addr)
	}
	if strings.HasPrefix(strings.ToLower(pu.Scheme), "socks5") {
		return dialSocks5(ctx, pu, addr, timeout)
	}
	proxyAddr := pu.Host
	if _, _, err := net.SplitHostPort(proxyAddr); err != nil {
		if strings.EqualFold(pu.Scheme, "https") {
			proxyAddr = net.JoinHostPort(proxyAddr, "443")
		} else {
			proxyAddr = net.JoinHostPort(proxyAddr, "80")
		}
	}
	// Probe the proxy directly; resolve the target ourselves so CONNECT gets
	// an address we already know is reachable from the proxy host name.
	raw, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = raw.Close()
		case <-done:
		}
	}()
	if deadline, ok := ctx.Deadline(); ok {
		_ = raw.SetDeadline(deadline)
	} else {
		_ = raw.SetDeadline(time.Now().Add(timeout))
	}
	if strings.EqualFold(pu.Scheme, "https") {
		tc := tls.Client(raw, &tls.Config{ServerName: pu.Hostname(), InsecureSkipVerify: true})
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, err
		}
		raw = tc
	}
	req := "CONNECT " + addr + " HTTP/1.1\r\nHost: " + addr + "\r\n"
	if pu.User != nil {
		pass, _ := pu.User.Password()
		token := base64.StdEncoding.EncodeToString([]byte(pu.User.Username() + ":" + pass))
		req += "Proxy-Authorization: Basic " + token + "\r\n"
	}
	req += "Proxy-Connection: keep-alive\r\n\r\n"
	if _, err := io.WriteString(raw, req); err != nil {
		_ = raw.Close()
		return nil, err
	}
	br := bufio.NewReaderSize(raw, 4096)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = raw.Close()
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if strings.HasPrefix(line, "HTTP/") {
			parts := strings.SplitN(line, " ", 3)
			if len(parts) < 2 || parts[1] != "200" {
				_ = raw.Close()
				return nil, fmt.Errorf("代理 CONNECT 失败: %s", line)
			}
		}
	}
	_ = raw.SetDeadline(time.Time{})
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: raw, r: br}, nil
	}
	return raw, nil
}

// dialSocks5 opens a TCP connection to addr through a SOCKS5 proxy. Hostnames
// are sent to the proxy for resolution (the same behavior for socks5:// and
// socks5h://).
func dialSocks5(ctx context.Context, pu *url.URL, addr string, timeout time.Duration) (net.Conn, error) {
	proxyAddr := pu.Host
	if _, _, err := net.SplitHostPort(proxyAddr); err != nil {
		proxyAddr = net.JoinHostPort(proxyAddr, "1080")
	}
	d := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	defer close(done)
	ok := false
	defer func() {
		if !ok {
			_ = conn.Close()
		}
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}

	hasAuth := pu.User != nil
	methods := []byte{0x00}
	if hasAuth {
		methods = append(methods, 0x02)
	}
	greet := append([]byte{0x05, byte(len(methods))}, methods...)
	if _, err := conn.Write(greet); err != nil {
		return nil, fmt.Errorf("socks5 握手失败: %w", err)
	}
	var head [2]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return nil, fmt.Errorf("socks5 握手失败: %w", err)
	}
	if head[0] != 0x05 {
		return nil, fmt.Errorf("socks5 代理返回了无效版本")
	}
	switch head[1] {
	case 0x00:
	case 0x02:
		if !hasAuth {
			return nil, fmt.Errorf("socks5 代理需要用户名密码认证")
		}
		user := pu.User.Username()
		pass, _ := pu.User.Password()
		if len(user) > 255 || len(pass) > 255 {
			return nil, fmt.Errorf("socks5 用户名或密码过长")
		}
		auth := []byte{0x01, byte(len(user))}
		auth = append(auth, user...)
		auth = append(auth, byte(len(pass)))
		auth = append(auth, pass...)
		if _, err := conn.Write(auth); err != nil {
			return nil, fmt.Errorf("socks5 认证失败: %w", err)
		}
		if _, err := io.ReadFull(conn, head[:]); err != nil {
			return nil, fmt.Errorf("socks5 认证失败: %w", err)
		}
		if head[0] != 0x01 || head[1] != 0x00 {
			return nil, fmt.Errorf("socks5 用户名密码错误")
		}
	case 0xFF:
		return nil, fmt.Errorf("socks5 代理不支持可用的认证方式")
	default:
		return nil, fmt.Errorf("socks5 代理选择了不支持的认证方式")
	}

	host, portPart, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("目标地址无效: %w", err)
	}
	port, err := strconv.Atoi(portPart)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("目标端口无效")
	}
	req := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, 0x01)
			req = append(req, v4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return nil, fmt.Errorf("目标主机名过长")
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	req = append(req, byte(port>>8), byte(port))
	if _, err := conn.Write(req); err != nil {
		return nil, fmt.Errorf("socks5 CONNECT 失败: %w", err)
	}
	var reply [4]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return nil, fmt.Errorf("socks5 CONNECT 失败: %w", err)
	}
	if reply[0] != 0x05 {
		return nil, fmt.Errorf("socks5 代理返回了无效版本")
	}
	if reply[1] != 0x00 {
		return nil, fmt.Errorf("socks5 CONNECT 失败: %s", socks5ReplyText(reply[1]))
	}
	switch reply[3] {
	case 0x01:
		_, err = io.ReadFull(conn, make([]byte, 4))
	case 0x04:
		_, err = io.ReadFull(conn, make([]byte, 16))
	case 0x03:
		var n [1]byte
		if _, err = io.ReadFull(conn, n[:]); err == nil {
			_, err = io.ReadFull(conn, make([]byte, int(n[0])))
		}
	default:
		err = fmt.Errorf("未知地址类型")
	}
	if err != nil {
		return nil, fmt.Errorf("socks5 CONNECT 响应读取失败: %w", err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 2)); err != nil {
		return nil, fmt.Errorf("socks5 CONNECT 响应读取失败: %w", err)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	ok = true
	return conn, nil
}

func socks5ReplyText(code byte) string {
	switch code {
	case 0x01:
		return "通用失败"
	case 0x02:
		return "规则不允许连接"
	case 0x03:
		return "网络不可达"
	case 0x04:
		return "主机不可达"
	case 0x05:
		return "连接被拒绝"
	case 0x06:
		return "TTL 过期"
	case 0x07:
		return "不支持的命令"
	case 0x08:
		return "不支持的地址类型"
	default:
		return fmt.Sprintf("错误码 %d", code)
	}
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	if c.r != nil && c.r.Buffered() > 0 {
		return c.r.Read(p)
	}
	return c.Conn.Read(p)
}
