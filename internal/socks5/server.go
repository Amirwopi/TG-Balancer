package socks5

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"tgbalancer/internal/balancer"
	"tgbalancer/internal/mtproto"
)

const (
	socksVersion5 = 0x05

	authNoAuth   = 0x00
	authUserPass = 0x02
	authNoAccept = 0xff

	cmdConnect = 0x01

	atypIPv4   = 0x01
	atypDomain = 0x03
	atypIPv6   = 0x04

	repSuccess          = 0x00
	repGeneralFailure   = 0x01
	repNotAllowed       = 0x02
	repHostUnreachable  = 0x04
	repCmdNotSupported  = 0x07
	repAddrNotSupported = 0x08

	handshakeReadTimeout = 10 * time.Second
	relayBufferSize      = 64 * 1024
)

// Server accepts local SOCKS5 connections (default 127.0.0.1:1080) from Telegram
// clients and bridges MTProto streams across upstream MTProto proxies via Balancer.
type Server struct {
	addr     string
	username string
	password string
	bal      *balancer.Balancer
	logger   *slog.Logger

	mu       sync.Mutex
	listener net.Listener
	wg       sync.WaitGroup
}

// New creates a SOCKS5 Server bound to addr.
func New(addr, username, password string, bal *balancer.Balancer, logger *slog.Logger) *Server {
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

// ListenAndServe starts listening and serving until ctx is canceled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("listen socks5 on %s: %w", s.addr, err)
	}
	return s.Serve(ctx, ln)
}

// Serve runs the SOCKS5 accept loop on an existing listener until ctx is canceled.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.mu.Lock()
	s.listener = ln
	s.mu.Unlock()

	stopClose := context.AfterFunc(ctx, func() {
		_ = ln.Close()
	})
	defer stopClose()

	s.logger.Info("SOCKS5 server listening", "addr", ln.Addr().String())

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			s.logger.Warn("SOCKS5 accept error", "err", err)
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

// Addr returns the bound listener address (useful when listening on :0 in tests).
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return s.addr
	}
	return s.listener.Addr().String()
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(30 * time.Second)
	}

	_ = conn.SetDeadline(time.Now().Add(handshakeReadTimeout))
	destHost, destPort, err := s.doSOCKS5Handshake(conn)
	if err != nil {
		s.logger.Debug("SOCKS5 handshake failed", "remote", conn.RemoteAddr(), "err", err)
		return
	}

	if !mtproto.IsTelegramHost(destHost) {
		cfg := s.bal.Config()
		if cfg.AllowNonTelegramDirect {
			s.handleDirectBypass(ctx, conn, destHost, destPort)
			return
		}
		_ = writeSOCKS5Reply(conn, repNotAllowed, nil)
		s.logger.Debug("Rejected non-Telegram SOCKS5 target", "host", destHost, "port", destPort)
		return
	}

	// Verify we have at least one enabled proxy configured before replying success.
	if s.bal.Snapshot().Stats.EnabledProxies == 0 {
		_ = writeSOCKS5Reply(conn, repHostUnreachable, nil)
		return
	}

	// Send SOCKS5 success reply so the Telegram client transmits its MTProto init header.
	if err := writeSOCKS5Reply(conn, repSuccess, conn.LocalAddr()); err != nil {
		return
	}

	s.BridgeTelegramConn(ctx, conn, destHost)
}

// BridgeTelegramConn bridges an established client TCP stream targeting a
// Telegram Data Center host (used by both the local SOCKS5 server and the
// Android-only TUN VPN stack) through the Balancer to an upstream MTProto proxy.
func (s *Server) BridgeTelegramConn(ctx context.Context, conn net.Conn, destHost string) {
	// Detect incoming MTProto framing (obfuscated2 or raw abridged/intermediate/padded).
	_ = conn.SetReadDeadline(time.Now().Add(handshakeReadTimeout))
	br := bufio.NewReaderSize(conn, relayBufferSize)
	clientRW, clientProto, headerDC, err := detectClientMTProto(br, conn)
	if err != nil {
		s.logger.Debug("Client MTProto init detection failed", "dest", destHost, "err", err)
		return
	}
	_ = conn.SetDeadline(time.Time{})

	dcID := mtproto.ResolveTargetDC(headerDC, destHost)

	upstream, lease, err := s.bal.DialWithFailover(ctx, dcID, clientProto)
	if err != nil {
		s.logger.Warn("All upstream MTProto proxies failed", "dc", dcID, "dest", destHost, "err", err)
		return
	}
	defer upstream.Close()
	defer lease.Release()

	// Ensure server shutdown cleanly interrupts active tunnels.
	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.Close()
		_ = upstream.Close()
	})
	defer stopCancel()

	s.logger.Debug("Bridged Telegram session",
		"dc", dcID,
		"client_proto", mtproto.ProtocolName(clientProto),
		"upstream_proto", mtproto.ProtocolName(upstream.Protocol()),
		"upstream", lease.Address(),
	)

	relayFullDuplex(clientRW, clientProto, upstream, upstream.Protocol(), conn, lease)
}

func (s *Server) handleDirectBypass(ctx context.Context, client net.Conn, host string, port uint16) {
	target := net.JoinHostPort(host, strconv.Itoa(int(port)))
	d := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	remote, err := d.DialContext(ctx, "tcp", target)
	if err != nil {
		_ = writeSOCKS5Reply(client, repHostUnreachable, nil)
		return
	}
	defer remote.Close()

	if err := writeSOCKS5Reply(client, repSuccess, remote.LocalAddr()); err != nil {
		return
	}
	_ = client.SetDeadline(time.Time{})

	stopCancel := context.AfterFunc(ctx, func() {
		_ = client.Close()
		_ = remote.Close()
	})
	defer stopCancel()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, relayBufferSize)
		_, _ = io.CopyBuffer(remote, client, buf)
		_ = remote.Close()
	}()
	go func() {
		defer wg.Done()
		buf := make([]byte, relayBufferSize)
		_, _ = io.CopyBuffer(client, remote, buf)
		_ = client.Close()
	}()
	wg.Wait()
}

func (s *Server) doSOCKS5Handshake(conn net.Conn) (string, uint16, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return "", 0, err
	}
	if hdr[0] != socksVersion5 {
		return "", 0, fmt.Errorf("unsupported SOCKS version 0x%02x", hdr[0])
	}
	nMethods := int(hdr[1])
	methods := make([]byte, nMethods)
	if _, err := io.ReadFull(conn, methods); err != nil {
		return "", 0, err
	}

	requireAuth := s.username != ""
	chosenMethod := byte(authNoAccept)
	for _, m := range methods {
		if requireAuth && m == authUserPass {
			chosenMethod = authUserPass
			break
		}
		if !requireAuth && m == authNoAuth {
			chosenMethod = authNoAuth
			break
		}
	}
	if _, err := conn.Write([]byte{socksVersion5, chosenMethod}); err != nil {
		return "", 0, err
	}
	if chosenMethod == authNoAccept {
		return "", 0, errors.New("no acceptable SOCKS5 auth method")
	}

	if chosenMethod == authUserPass {
		if err := s.doUserPassAuth(conn); err != nil {
			return "", 0, err
		}
	}

	var reqHdr [4]byte
	if _, err := io.ReadFull(conn, reqHdr[:]); err != nil {
		return "", 0, err
	}
	if reqHdr[0] != socksVersion5 {
		return "", 0, fmt.Errorf("invalid SOCKS5 request version 0x%02x", reqHdr[0])
	}
	if reqHdr[1] != cmdConnect {
		_ = writeSOCKS5Reply(conn, repCmdNotSupported, nil)
		return "", 0, fmt.Errorf("unsupported SOCKS5 command 0x%02x", reqHdr[1])
	}

	var host string
	switch reqHdr[3] {
	case atypIPv4:
		var ip [4]byte
		if _, err := io.ReadFull(conn, ip[:]); err != nil {
			return "", 0, err
		}
		host = net.IP(ip[:]).String()
	case atypIPv6:
		var ip [16]byte
		if _, err := io.ReadFull(conn, ip[:]); err != nil {
			return "", 0, err
		}
		host = net.IP(ip[:]).String()
	case atypDomain:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return "", 0, err
		}
		dom := make([]byte, int(l[0]))
		if _, err := io.ReadFull(conn, dom); err != nil {
			return "", 0, err
		}
		host = string(dom)
	default:
		_ = writeSOCKS5Reply(conn, repAddrNotSupported, nil)
		return "", 0, fmt.Errorf("unsupported SOCKS5 ATYP 0x%02x", reqHdr[3])
	}

	var portBuf [2]byte
	if _, err := io.ReadFull(conn, portBuf[:]); err != nil {
		return "", 0, err
	}
	port := binary.BigEndian.Uint16(portBuf[:])
	return host, port, nil
}

func (s *Server) doUserPassAuth(conn net.Conn) error {
	var verLen [2]byte
	if _, err := io.ReadFull(conn, verLen[:]); err != nil {
		return err
	}
	if verLen[0] != 0x01 {
		_, _ = conn.Write([]byte{0x01, 0x01})
		return errors.New("unsupported RFC 1929 auth version")
	}
	user := make([]byte, int(verLen[1]))
	if _, err := io.ReadFull(conn, user); err != nil {
		return err
	}
	var passLen [1]byte
	if _, err := io.ReadFull(conn, passLen[:]); err != nil {
		return err
	}
	pass := make([]byte, int(passLen[0]))
	if _, err := io.ReadFull(conn, pass); err != nil {
		return err
	}

	uOK := subtle.ConstantTimeCompare(user, []byte(s.username)) == 1
	pOK := subtle.ConstantTimeCompare(pass, []byte(s.password)) == 1
	if !uOK || !pOK {
		_, _ = conn.Write([]byte{0x01, 0x01})
		return errors.New("invalid SOCKS5 username or password")
	}
	_, err := conn.Write([]byte{0x01, 0x00})
	return err
}

func writeSOCKS5Reply(conn net.Conn, rep byte, bindAddr net.Addr) error {
	resp := make([]byte, 0, 22)
	resp = append(resp, socksVersion5, rep, 0x00)

	ip := net.IPv4zero
	port := 0
	if ta, ok := bindAddr.(*net.TCPAddr); ok && ta != nil {
		if ta.IP != nil {
			ip = ta.IP
		}
		port = ta.Port
	}
	if ip4 := ip.To4(); ip4 != nil {
		resp = append(resp, atypIPv4)
		resp = append(resp, ip4...)
	} else {
		resp = append(resp, atypIPv6)
		resp = append(resp, ip.To16()...)
	}
	resp = binary.BigEndian.AppendUint16(resp, uint16(port))
	_, err := conn.Write(resp)
	return err
}

// bufferedRW pairs a *bufio.Reader (for Peek/Read) with the raw net.Conn Writer.
type bufferedRW struct {
	r *bufio.Reader
	w io.Writer
}

func (b *bufferedRW) Read(p []byte) (int, error)  { return b.r.Read(p) }
func (b *bufferedRW) Write(p []byte) (int, error) { return b.w.Write(p) }

// detectClientMTProto inspects the client's opening bytes to support:
//   - Standard Telegram Desktop / TDLib / Mobile obfuscated2 (64-byte header)
//   - Unobfuscated raw Abridged (0xef) used by Telethon/Pyrogram over SOCKS5
//   - Unobfuscated raw Intermediate (0xeeeeeeee)
//   - Unobfuscated raw Padded Intermediate (0xdddddddd)
func detectClientMTProto(br *bufio.Reader, conn net.Conn) (io.ReadWriter, [4]byte, int16, error) {
	rw := &bufferedRW{r: br, w: conn}

	first, err := br.Peek(1)
	if err != nil {
		return nil, [4]byte{}, 0, err
	}

	// 1. Raw Abridged (single 0xef byte header)
	if first[0] == 0xef {
		_, _ = br.Discard(1)
		return rw, mtproto.ProtocolAbridged, 0, nil
	}

	peek4, err := br.Peek(4)
	if err != nil {
		return nil, [4]byte{}, 0, err
	}
	tag4 := binary.LittleEndian.Uint32(peek4)
	switch tag4 {
	case 0xeeeeeeee:
		_, _ = br.Discard(4)
		return rw, mtproto.ProtocolIntermediate, 0, nil
	case 0xdddddddd:
		_, _ = br.Discard(4)
		return rw, mtproto.ProtocolPaddedIntermediate, 0, nil
	case 0x44414548, // HEAD
		0x54534f50, // POST
		0x20544547, // GET
		0x4954504f: // OPTI
		return nil, [4]byte{}, 0, errors.New("HTTP MTProto transport not supported; client should use TCP")
	}

	// 2. Standard 64-byte obfuscated2 header (no secret on direct/SOCKS5 leg).
	var hdr [64]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		return nil, [4]byte{}, 0, fmt.Errorf("read client obfuscated2 header: %w", err)
	}
	obfs, meta, err := mtproto.AcceptObfuscated2(hdr, rw, nil)
	if err != nil {
		return nil, [4]byte{}, 0, err
	}
	return obfs, meta.Protocol, meta.DC, nil
}

// meteredWriter wraps an io.Writer to report live TX/RX byte deltas and sustained
// MB/s throughput samples back to the balancer's ConnLease with zero extra goroutines.
type meteredWriter struct {
	w          io.Writer
	lease      *balancer.ConnLease
	isDownload bool // true = RX (upstream -> client), false = TX (client -> upstream)

	windowStart time.Time
	windowBytes int64
	pendingByte int64
}

func newMeteredWriter(w io.Writer, lease *balancer.ConnLease, isDownload bool) *meteredWriter {
	return &meteredWriter{
		w:           w,
		lease:       lease,
		isDownload:  isDownload,
		windowStart: time.Now(),
	}
}

func (m *meteredWriter) Write(p []byte) (int, error) {
	n, err := m.w.Write(p)
	if n > 0 {
		m.windowBytes += int64(n)
		m.pendingByte += int64(n)
		now := time.Now()
		dt := now.Sub(m.windowStart).Seconds()

		// Flush byte totals frequently for smooth live UI gauges.
		if m.pendingByte >= 16*1024 || dt >= 0.5 {
			if m.isDownload {
				m.lease.AddBytes(0, m.pendingByte)
			} else {
				m.lease.AddBytes(m.pendingByte, 0)
			}
			m.pendingByte = 0
		}

		// Record a sustained throughput sample when a meaningful burst (>= 64 KB) completes.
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
			// Idle keepalive traffic — reset window without polluting throughput metrics.
			m.windowStart = now
			m.windowBytes = 0
		}
	}
	return n, err
}

func (m *meteredWriter) Flush() {
	if m.pendingByte > 0 {
		if m.isDownload {
			m.lease.AddBytes(0, m.pendingByte)
		} else {
			m.lease.AddBytes(m.pendingByte, 0)
		}
		m.pendingByte = 0
	}
	dt := time.Since(m.windowStart).Seconds()
	if dt >= 0.1 && m.windowBytes >= 64*1024 {
		mbps := float64(m.windowBytes) / (1024 * 1024) / dt
		if m.isDownload {
			m.lease.RecordThroughput(mbps, 0)
		} else {
			m.lease.RecordThroughput(0, mbps)
		}
	}
}

func relayFullDuplex(
	clientRW io.ReadWriter,
	clientProto [4]byte,
	upstream *mtproto.UpstreamConn,
	upstreamProto [4]byte,
	rawClient net.Conn,
	lease *balancer.ConnLease,
) {
	txWriter := newMeteredWriter(upstream, lease, false)
	rxWriter := newMeteredWriter(clientRW, lease, true)

	var wg sync.WaitGroup
	wg.Add(2)

	if clientProto == upstreamProto {
		// Zero-framing fast path: codecs match identically!
		go func() {
			defer wg.Done()
			buf := make([]byte, relayBufferSize)
			_, _ = io.CopyBuffer(txWriter, clientRW, buf)
			txWriter.Flush()
			_ = upstream.Close()
		}()
		go func() {
			defer wg.Done()
			buf := make([]byte, relayBufferSize)
			_, _ = io.CopyBuffer(rxWriter, upstream, buf)
			rxWriter.Flush()
			_ = rawClient.Close()
		}()
	} else {
		// Frame-level transcoding path (e.g., Telegram Desktop Abridged 0xef <-> FakeTLS/dd Padded 0xdd).
		go func() {
			defer wg.Done()
			_, _ = mtproto.TranscodeOneWay(txWriter, upstreamProto, clientRW, clientProto)
			txWriter.Flush()
			_ = upstream.Close()
		}()
		go func() {
			defer wg.Done()
			_, _ = mtproto.TranscodeOneWay(rxWriter, clientProto, upstream, upstreamProto)
			rxWriter.Flush()
			_ = rawClient.Close()
		}()
	}

	wg.Wait()
}
