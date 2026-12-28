package webproxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DialResult wraps an established tunneled TCP connection through an upstream
// SOCKS5 or HTTP proxy along with dial/handshake latency telemetry.
type DialResult struct {
	Conn              net.Conn
	TCPDuration       time.Duration
	HandshakeDuration time.Duration
}

// ProbeResult contains end-to-end internet reachability probe timings.
type ProbeResult struct {
	TCPDuration       time.Duration
	HandshakeDuration time.Duration
	RTT               time.Duration
	StatusCode        int
}

// DialThroughProxy opens a TCP tunnel to targetAddr ("host:port") through an
// upstream SOCKS5, SOCKS4/4a, or HTTP CONNECT proxy.
func DialThroughProxy(ctx context.Context, spec Spec, targetAddr string) (DialResult, error) {
	dialer := &net.Dialer{
		KeepAlive: 30 * time.Second,
	}

	if spec.Scheme == SchemeSOCKS4 {
		return dialThroughSOCKS4(ctx, dialer, spec, targetAddr)
	}

	t0 := time.Now()
	rawConn, err := dialer.DialContext(ctx, "tcp", spec.Address())
	if err != nil {
		return DialResult{}, fmt.Errorf("tcp dial %s: %w", spec.Address(), err)
	}
	tcpDur := time.Since(t0)

	if tc, ok := rawConn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}

	stopCancel := context.AfterFunc(ctx, func() {
		_ = rawConn.SetDeadline(time.Now())
	})
	if dl, ok := ctx.Deadline(); ok {
		_ = rawConn.SetDeadline(dl)
	}

	t1 := time.Now()
	var tunnelConn net.Conn
	switch spec.Scheme {
	case SchemeSOCKS5:
		err = socks5ClientConnect(rawConn, spec.Username, spec.Password, targetAddr)
		tunnelConn = rawConn
	case SchemeHTTP:
		tunnelConn, err = httpClientConnect(rawConn, spec.Username, spec.Password, targetAddr)
	default:
		err = fmt.Errorf("unsupported upstream scheme %q", spec.Scheme)
	}
	hsDur := time.Since(t1)

	stopCancel()
	if err != nil {
		_ = rawConn.Close()
		return DialResult{}, fmt.Errorf("%s handshake %s: %w", spec.Scheme, spec.Address(), err)
	}
	if ctx.Err() != nil {
		_ = tunnelConn.Close()
		return DialResult{}, ctx.Err()
	}
	_ = tunnelConn.SetDeadline(time.Time{})

	return DialResult{
		Conn:              tunnelConn,
		TCPDuration:       tcpDur,
		HandshakeDuration: hsDur,
	}, nil
}

// dialThroughSOCKS4 tries SOCKS4a (remote DNS) for domain targets first, and
// transparently falls back to classic SOCKS4 (IPv4) if a legacy SOCKS4-only
// server rejects SOCKS4a.
func dialThroughSOCKS4(ctx context.Context, dialer *net.Dialer, spec Spec, targetAddr string) (DialResult, error) {
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return DialResult{}, fmt.Errorf("split target %q: %w", targetAddr, err)
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		return DialResult{}, fmt.Errorf("invalid target port %q", portStr)
	}

	attempt := func(ip4 net.IP, domain string) (DialResult, error) {
		t0 := time.Now()
		rawConn, derr := dialer.DialContext(ctx, "tcp", spec.Address())
		if derr != nil {
			return DialResult{}, fmt.Errorf("tcp dial %s: %w", spec.Address(), derr)
		}
		tcpDur := time.Since(t0)
		if tc, ok := rawConn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}

		stopCancel := context.AfterFunc(ctx, func() {
			_ = rawConn.SetDeadline(time.Now())
		})
		if dl, ok := ctx.Deadline(); ok {
			_ = rawConn.SetDeadline(dl)
		}

		t1 := time.Now()
		herr := socks4WireConnect(rawConn, spec.Username, uint16(portNum), ip4, domain)
		hsDur := time.Since(t1)
		stopCancel()

		if herr != nil {
			_ = rawConn.Close()
			return DialResult{}, fmt.Errorf("socks4 handshake %s: %w", spec.Address(), herr)
		}
		if ctx.Err() != nil {
			_ = rawConn.Close()
			return DialResult{}, ctx.Err()
		}
		_ = rawConn.SetDeadline(time.Time{})
		return DialResult{
			Conn:              rawConn,
			TCPDuration:       tcpDur,
			HandshakeDuration: hsDur,
		}, nil
	}

	if ip := net.ParseIP(host); ip != nil {
		ip4 := ip.To4()
		if ip4 == nil {
			return DialResult{}, errors.New("SOCKS4 does not support IPv6 targets")
		}
		return attempt(ip4, "")
	}

	// 1. Prefer SOCKS4a (remote DNS resolution on proxy, avoids local DNS poisoning).
	res, firstErr := attempt(nil, host)
	if firstErr == nil || ctx.Err() != nil {
		return res, firstErr
	}

	// 2. Fallback for legacy SOCKS4-only servers: resolve public IPv4 locally and retry.
	resolveCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	ips, rerr := net.DefaultResolver.LookupIP(resolveCtx, "ip4", host)
	cancel()
	if rerr != nil {
		return DialResult{}, firstErr
	}
	for _, ip := range ips {
		ip4 := ip.To4()
		if ip4 == nil || ip4.IsPrivate() || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
			continue
		}
		return attempt(ip4, "")
	}
	return DialResult{}, firstErr
}

func socks4WireConnect(conn net.Conn, user string, port uint16, ip4 net.IP, domain string) error {
	req := make([]byte, 0, 16+len(user)+len(domain))
	req = append(req, 0x04, 0x01)
	req = binary.BigEndian.AppendUint16(req, port)
	if ip4 != nil {
		req = append(req, ip4[0], ip4[1], ip4[2], ip4[3])
	} else {
		// SOCKS4a sentinel IP 0.0.0.1
		req = append(req, 0x00, 0x00, 0x00, 0x01)
	}
	req = append(req, user...)
	req = append(req, 0x00)
	if ip4 == nil {
		req = append(req, domain...)
		req = append(req, 0x00)
	}

	if _, err := conn.Write(req); err != nil {
		return err
	}

	var rep [8]byte
	if _, err := io.ReadFull(conn, rep[:]); err != nil {
		return err
	}
	if rep[0] != 0x00 {
		return fmt.Errorf("not a SOCKS4 server (vn=0x%02x)", rep[0])
	}
	if rep[1] != 0x5A {
		return fmt.Errorf("SOCKS4 CONNECT rejected (cd=0x%02x)", rep[1])
	}
	return nil
}

// ProbeProxy verifies real end-to-end internet connectivity through spec by
// issuing an HTTP GET to cp.cloudflare.com/generate_204 (with fallback to
// connectivitycheck.gstatic.com/generate_204) and verifying an HTTP 2xx/3xx response.
func ProbeProxy(ctx context.Context, spec Spec) (ProbeResult, error) {
	res, err := probeEndpoint(ctx, spec, "cp.cloudflare.com:80", "cp.cloudflare.com", "/generate_204")
	if err == nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return ProbeResult{}, err
	}
	return probeEndpoint(ctx, spec, "connectivitycheck.gstatic.com:80", "connectivitycheck.gstatic.com", "/generate_204")
}

func probeEndpoint(ctx context.Context, spec Spec, targetAddr, hostHeader, path string) (ProbeResult, error) {
	dialRes, err := DialThroughProxy(ctx, spec, targetAddr)
	if err != nil {
		return ProbeResult{}, err
	}
	defer dialRes.Conn.Close()

	stopCancel := context.AfterFunc(ctx, func() {
		_ = dialRes.Conn.SetDeadline(time.Now())
	})
	defer stopCancel()

	if dl, ok := ctx.Deadline(); ok {
		_ = dialRes.Conn.SetDeadline(dl)
	} else {
		_ = dialRes.Conn.SetDeadline(time.Now().Add(4 * time.Second))
	}

	reqStr := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: tgbalancer/1.0\r\nConnection: close\r\n\r\n", path, hostHeader)
	tProbe := time.Now()
	if _, err := io.WriteString(dialRes.Conn, reqStr); err != nil {
		return ProbeResult{}, fmt.Errorf("write probe HTTP request: %w", err)
	}

	br := bufio.NewReaderSize(dialRes.Conn, 1024)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		return ProbeResult{}, fmt.Errorf("read probe HTTP response: %w", err)
	}
	_ = resp.Body.Close()

	rtt := time.Since(tProbe)
	if rtt < time.Millisecond {
		rtt = time.Millisecond
	}
	if resp.StatusCode != http.StatusNoContent && (resp.StatusCode < 200 || resp.StatusCode >= 400) {
		return ProbeResult{}, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}

	return ProbeResult{
		TCPDuration:       dialRes.TCPDuration,
		HandshakeDuration: dialRes.HandshakeDuration,
		RTT:               rtt,
		StatusCode:        resp.StatusCode,
	}, nil
}

func socks5ClientConnect(conn net.Conn, user, pass, targetAddr string) error {
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return fmt.Errorf("split target %q: %w", targetAddr, err)
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		return fmt.Errorf("invalid target port %q", portStr)
	}

	methods := []byte{0x00}
	if user != "" {
		methods = []byte{0x00, 0x02}
	}
	greet := append([]byte{0x05, byte(len(methods))}, methods...)
	if _, err := conn.Write(greet); err != nil {
		return err
	}

	var mresp [2]byte
	if _, err := io.ReadFull(conn, mresp[:]); err != nil {
		return err
	}
	if mresp[0] != 0x05 {
		return fmt.Errorf("not a SOCKS5 server (ver=0x%02x)", mresp[0])
	}
	switch mresp[1] {
	case 0x00:
		// No auth required
	case 0x02:
		if len(user) > 255 || len(pass) > 255 {
			return errors.New("SOCKS5 credentials exceed 255 bytes")
		}
		auth := make([]byte, 0, 3+len(user)+len(pass))
		auth = append(auth, 0x01, byte(len(user)))
		auth = append(auth, user...)
		auth = append(auth, byte(len(pass)))
		auth = append(auth, pass...)
		if _, err := conn.Write(auth); err != nil {
			return err
		}
		var aresp [2]byte
		if _, err := io.ReadFull(conn, aresp[:]); err != nil {
			return err
		}
		if aresp[1] != 0x00 {
			return errors.New("SOCKS5 username/password rejected")
		}
	default:
		return fmt.Errorf("SOCKS5 unsupported auth method 0x%02x", mresp[1])
	}

	req := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return errors.New("target hostname too long")
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(portNum))

	if _, err := conn.Write(req); err != nil {
		return err
	}

	var rep [4]byte
	if _, err := io.ReadFull(conn, rep[:]); err != nil {
		return err
	}
	if rep[0] != 0x05 || rep[1] != 0x00 {
		return fmt.Errorf("SOCKS5 CONNECT failed (rep=0x%02x)", rep[1])
	}

	switch rep[3] {
	case 0x01:
		var skip [6]byte
		_, err = io.ReadFull(conn, skip[:])
	case 0x04:
		var skip [18]byte
		_, err = io.ReadFull(conn, skip[:])
	case 0x03:
		var l [1]byte
		if _, err = io.ReadFull(conn, l[:]); err == nil {
			skip := make([]byte, int(l[0])+2)
			_, err = io.ReadFull(conn, skip)
		}
	default:
		return fmt.Errorf("SOCKS5 invalid reply ATYP 0x%02x", rep[3])
	}
	return err
}

func httpClientConnect(conn net.Conn, user, pass, targetAddr string) (net.Conn, error) {
	var sb strings.Builder
	sb.WriteString("CONNECT ")
	sb.WriteString(targetAddr)
	sb.WriteString(" HTTP/1.1\r\nHost: ")
	sb.WriteString(targetAddr)
	sb.WriteString("\r\nProxy-Connection: Keep-Alive\r\n")
	if user != "" || pass != "" {
		token := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		sb.WriteString("Proxy-Authorization: Basic ")
		sb.WriteString(token)
		sb.WriteString("\r\n")
	}
	sb.WriteString("\r\n")

	if _, err := io.WriteString(conn, sb.String()); err != nil {
		return nil, err
	}

	br := bufio.NewReaderSize(conn, 4096)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP CONNECT rejected with status %d", resp.StatusCode)
	}
	if br.Buffered() > 0 {
		return &bufferedNetConn{Conn: conn, br: br}, nil
	}
	return conn, nil
}

type bufferedNetConn struct {
	net.Conn
	br *bufio.Reader
}

func (b *bufferedNetConn) Read(p []byte) (int, error) {
	return b.br.Read(p)
}
