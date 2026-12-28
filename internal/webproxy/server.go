package webproxy

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	relayBufSize     = 64 * 1024
	handshakeTimeout = 10 * time.Second
)

// Server listens on port 1081 (default 127.0.0.1:1081) as a mixed SOCKS5 + HTTP/HTTPS
// proxy server for web browsers and general applications, load-balancing across the
// upstream SOCKS5/HTTP Web Proxy pool.
type Server struct {
	addr     string
	username string
	password string
	bal      *Balancer
	logger   *slog.Logger

	mu       sync.Mutex
	listener net.Listener
	wg       sync.WaitGroup
}

// NewServer creates a mixed SOCKS5+HTTP proxy server bound to addr (default 127.0.0.1:1081).
func NewServer(addr, username, password string, bal *Balancer, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		addr:     addr,
		username: username,
		password: password,
		bal:      bal,
		logger:   logger,
	}
}

// ListenAndServe starts accepting connections until ctx is canceled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("listen web proxy on %s: %w", s.addr, err)
	}
	return s.Serve(ctx, ln)
}

// Serve runs the accept loop on ln until ctx is canceled.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.mu.Lock()
	s.listener = ln
	s.mu.Unlock()

	stopClose := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stopClose()

	s.logger.Info("Web mixed SOCKS5/HTTP server listening", "addr", ln.Addr().String())

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			continue
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			s.handleConn(ctx, c)
		}(conn)
	}

	s.wg.Wait()
	return nil
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(30 * time.Second)
	}

	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	br := bufio.NewReaderSize(conn, relayBufSize)
	first, err := br.Peek(1)
	if err != nil {
		return
	}

	if first[0] == 0x05 {
		s.handleSOCKS5(ctx, conn, br)
		return
	}
	s.handleHTTPProxy(ctx, conn, br)
}

func (s *Server) handleSOCKS5(ctx context.Context, conn net.Conn, br *bufio.Reader) {
	var hdr [2]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil || hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(br, methods); err != nil {
		return
	}

	requireAuth := s.username != ""
	chosen := byte(0xff)
	for _, m := range methods {
		if requireAuth && m == 0x02 {
			chosen = 0x02
			break
		}
		if !requireAuth && m == 0x00 {
			chosen = 0x00
			break
		}
	}
	if _, err := conn.Write([]byte{0x05, chosen}); err != nil || chosen == 0xff {
		return
	}
	if chosen == 0x02 {
		if !s.verifySOCKS5Auth(conn, br) {
			return
		}
	}

	var reqHdr [4]byte
	if _, err := io.ReadFull(br, reqHdr[:]); err != nil || reqHdr[0] != 0x05 {
		return
	}
	if reqHdr[1] != 0x01 {
		_ = writeSOCKSReply(conn, 0x07, nil)
		return
	}

	var host string
	switch reqHdr[3] {
	case 0x01:
		var ip [4]byte
		if _, err := io.ReadFull(br, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	case 0x04:
		var ip [16]byte
		if _, err := io.ReadFull(br, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(br, l[:]); err != nil {
			return
		}
		dom := make([]byte, int(l[0]))
		if _, err := io.ReadFull(br, dom); err != nil {
			return
		}
		host = string(dom)
	default:
		_ = writeSOCKSReply(conn, 0x08, nil)
		return
	}

	var portB [2]byte
	if _, err := io.ReadFull(br, portB[:]); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portB[:])
	targetAddr := net.JoinHostPort(host, strconv.Itoa(int(port)))

	upstream, lease, err := s.bal.DialWithFailover(ctx, targetAddr)
	if err != nil {
		_ = writeSOCKSReply(conn, 0x04, nil)
		return
	}
	defer upstream.Close()
	defer lease.Release()

	if err := writeSOCKSReply(conn, 0x00, conn.LocalAddr()); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})

	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.Close()
		_ = upstream.Close()
	})
	defer stopCancel()

	relayBidirectional(conn, br, upstream, lease)
}

func (s *Server) verifySOCKS5Auth(conn net.Conn, br *bufio.Reader) bool {
	var vl [2]byte
	if _, err := io.ReadFull(br, vl[:]); err != nil || vl[0] != 0x01 {
		_, _ = conn.Write([]byte{0x01, 0x01})
		return false
	}
	user := make([]byte, int(vl[1]))
	if _, err := io.ReadFull(br, user); err != nil {
		return false
	}
	var pl [1]byte
	if _, err := io.ReadFull(br, pl[:]); err != nil {
		return false
	}
	pass := make([]byte, int(pl[0]))
	if _, err := io.ReadFull(br, pass); err != nil {
		return false
	}
	if subtle.ConstantTimeCompare(user, []byte(s.username)) != 1 ||
		subtle.ConstantTimeCompare(pass, []byte(s.password)) != 1 {
		_, _ = conn.Write([]byte{0x01, 0x01})
		return false
	}
	_, err := conn.Write([]byte{0x01, 0x00})
	return err == nil
}

func writeSOCKSReply(conn net.Conn, rep byte, bindAddr net.Addr) error {
	resp := make([]byte, 0, 22)
	resp = append(resp, 0x05, rep, 0x00)
	ip := net.IPv4zero
	port := 0
	if ta, ok := bindAddr.(*net.TCPAddr); ok && ta != nil {
		if ta.IP != nil {
			ip = ta.IP
		}
		port = ta.Port
	}
	if ip4 := ip.To4(); ip4 != nil {
		resp = append(resp, 0x01)
		resp = append(resp, ip4...)
	} else {
		resp = append(resp, 0x04)
		resp = append(resp, ip.To16()...)
	}
	resp = binary.BigEndian.AppendUint16(resp, uint16(port))
	_, err := conn.Write(resp)
	return err
}

func (s *Server) handleHTTPProxy(ctx context.Context, conn net.Conn, br *bufio.Reader) {
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	defer req.Body.Close()

	if s.username != "" && !s.verifyHTTPProxyAuth(req) {
		_, _ = io.WriteString(conn, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"tgbalancer\"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}

	if req.Method == http.MethodConnect {
		targetAddr := req.Host
		if !strings.Contains(targetAddr, ":") {
			targetAddr = net.JoinHostPort(targetAddr, "443")
		}
		upstream, lease, err := s.bal.DialWithFailover(ctx, targetAddr)
		if err != nil {
			_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		}
		defer upstream.Close()
		defer lease.Release()

		if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		_ = conn.SetDeadline(time.Time{})

		stopCancel := context.AfterFunc(ctx, func() {
			_ = conn.Close()
			_ = upstream.Close()
		})
		defer stopCancel()

		relayBidirectional(conn, br, upstream, lease)
		return
	}

	// Plain HTTP proxy forwarding (GET/POST/etc. http://example.com/...)
	host := req.URL.Host
	if host == "" {
		host = req.Host
	}
	if host == "" {
		_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	targetAddr := host
	if _, _, err := net.SplitHostPort(targetAddr); err != nil {
		targetAddr = net.JoinHostPort(strings.Trim(host, "[]"), "80")
	}

	upstream, lease, err := s.bal.DialWithFailover(ctx, targetAddr)
	if err != nil {
		_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	defer upstream.Close()
	defer lease.Release()

	_ = conn.SetDeadline(time.Time{})
	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.Close()
		_ = upstream.Close()
	})
	defer stopCancel()

	// Convert absolute-form proxy request into standard origin-form HTTP request.
	req.RequestURI = ""
	req.URL.Scheme = ""
	req.URL.Host = ""
	req.Header.Del("Proxy-Connection")
	req.Header.Del("Proxy-Authorization")
	req.Header.Set("Connection", "close")

	txW := newMeteredWriter(upstream, lease, false)
	if err := req.Write(txW); err != nil {
		txW.Flush()
		return
	}
	txW.Flush()

	rxW := newMeteredWriter(conn, lease, true)
	buf := make([]byte, relayBufSize)
	_, _ = io.CopyBuffer(rxW, upstream, buf)
	rxW.Flush()
}

func (s *Server) verifyHTTPProxyAuth(req *http.Request) bool {
	hdr := req.Header.Get("Proxy-Authorization")
	if !strings.HasPrefix(hdr, "Basic ") {
		return false
	}
	dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(hdr, "Basic ")))
	if err != nil {
		return false
	}
	parts := strings.SplitN(string(dec), ":", 2)
	if len(parts) != 2 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(parts[0]), []byte(s.username)) == 1 &&
		subtle.ConstantTimeCompare([]byte(parts[1]), []byte(s.password)) == 1
}

type meteredWriter struct {
	w           io.Writer
	lease       *ConnLease
	isDownload  bool
	windowStart time.Time
	windowBytes int64
	pending     int64
}

func newMeteredWriter(w io.Writer, lease *ConnLease, isDownload bool) *meteredWriter {
	return &meteredWriter{w: w, lease: lease, isDownload: isDownload, windowStart: time.Now()}
}

func (m *meteredWriter) Write(p []byte) (int, error) {
	n, err := m.w.Write(p)
	if n > 0 {
		m.windowBytes += int64(n)
		m.pending += int64(n)
		now := time.Now()
		dt := now.Sub(m.windowStart).Seconds()
		if m.pending >= 16*1024 || dt >= 0.5 {
			if m.isDownload {
				m.lease.AddBytes(0, m.pending)
			} else {
				m.lease.AddBytes(m.pending, 0)
			}
			m.pending = 0
		}
		if dt >= 0.6 && m.windowBytes >= 64*1024 {
			mbps := float64(m.windowBytes) / (1024 * 1024) / dt
			if m.isDownload {
				m.lease.RecordThroughput(mbps, 0)
			} else {
				m.lease.RecordThroughput(0, mbps)
			}
			m.windowStart = now
			m.windowBytes = 0
		} else if dt >= 3.0 {
			m.windowStart = now
			m.windowBytes = 0
		}
	}
	return n, err
}

func (m *meteredWriter) Flush() {
	if m.pending > 0 {
		if m.isDownload {
			m.lease.AddBytes(0, m.pending)
		} else {
			m.lease.AddBytes(m.pending, 0)
		}
		m.pending = 0
	}
}

func relayBidirectional(client net.Conn, clientReader io.Reader, upstream net.Conn, lease *ConnLease) {
	txW := newMeteredWriter(upstream, lease, false)
	rxW := newMeteredWriter(client, lease, true)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, relayBufSize)
		_, _ = io.CopyBuffer(txW, clientReader, buf)
		txW.Flush()
		_ = upstream.Close()
	}()
	go func() {
		defer wg.Done()
		buf := make([]byte, relayBufSize)
		_, _ = io.CopyBuffer(rxW, upstream, buf)
		rxW.Flush()
		_ = client.Close()
	}()
	wg.Wait()
}
