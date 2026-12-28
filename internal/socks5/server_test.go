package socks5

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"tgbalancer/internal/balancer"
	"tgbalancer/internal/config"
	"tgbalancer/internal/mtproto"
)

// startFakeTLSUpstream launches a real mock Fake-TLS (ee) MTProto server that
// strictly enforces 0xdddddddd PaddedIntermediate and echoes MTProto frames.
func startFakeTLSUpstream(t *testing.T, secret mtproto.Secret) (string, uint16) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer conn.Close()
				handleMockFakeTLS(conn, secret)
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	ta := ln.Addr().(*net.TCPAddr)
	return ta.IP.String(), uint16(ta.Port)
}

func handleMockFakeTLS(c net.Conn, sec mtproto.Secret) {
	var recHdr [5]byte
	if _, err := io.ReadFull(c, recHdr[:]); err != nil {
		return
	}
	bodyLen := int(binary.BigEndian.Uint16(recHdr[3:5]))
	body := make([]byte, bodyLen)
	if _, err := io.ReadFull(c, body); err != nil {
		return
	}
	full := append(recHdr[:], body...)
	var clientRandom [32]byte
	copy(clientRandom[:], full[11:43])

	// Build Fake-TLS ServerHello + ChangeCipherSpec + AppData.
	var resp bytes.Buffer
	shBody := make([]byte, 40)
	shBody[0], shBody[1] = 0x03, 0x03
	resp.Write([]byte{0x16, 0x03, 0x03, 0x00, 44, 0x02, 0x00, 0x00, 40})
	resp.Write(shBody)
	resp.Write([]byte{0x14, 0x03, 0x03, 0x00, 0x01, 0x01})
	resp.Write([]byte{0x17, 0x03, 0x03, 0x00, 0x10})
	resp.Write(make([]byte, 16))

	pkt := resp.Bytes()
	mac := hmac.New(sha256.New, sec.Key[:])
	mac.Write(clientRandom[:])
	mac.Write(pkt)
	copy(pkt[11:43], mac.Sum(nil))
	if _, err := c.Write(pkt); err != nil {
		return
	}

	tlsRW := &testTLSServerRW{conn: c}
	var hdr [64]byte
	if _, err := io.ReadFull(tlsRW, hdr[:]); err != nil {
		return
	}
	obfs, meta, err := mtproto.AcceptObfuscated2(hdr, tlsRW, sec.Key[:])
	if err != nil {
		return
	}
	// Strictly require PaddedIntermediate just like 9seconds/mtg!
	if meta.Protocol != mtproto.ProtocolPaddedIntermediate {
		return
	}

	for {
		frame, err := mtproto.ReadFrame(obfs, meta.Protocol)
		if err != nil {
			return
		}
		// Reply to req_pq_multi probes with valid resPQ#05162463!
		if len(frame.Payload) == 40 && frame.Payload[0] == 0 && binary.LittleEndian.Uint32(frame.Payload[20:24]) == 0xbe7e8ef1 {
			reply := make([]byte, 64)
			binary.LittleEndian.PutUint64(reply[8:16], uint64(time.Now().Unix())<<32|1)
			binary.LittleEndian.PutUint32(reply[16:20], 44)
			binary.LittleEndian.PutUint32(reply[20:24], 0x05162463)
			copy(reply[24:40], frame.Payload[24:40])
			if err := mtproto.WriteFrame(obfs, meta.Protocol, mtproto.MTProtoFrame{Payload: reply}); err != nil {
				return
			}
			continue
		}
		// Echo arbitrary Telegram payloads back!
		if err := mtproto.WriteFrame(obfs, meta.Protocol, frame); err != nil {
			return
		}
	}
}

type testTLSServerRW struct {
	conn net.Conn
	buf  bytes.Buffer
}

func (m *testTLSServerRW) Read(p []byte) (int, error) {
	for {
		if m.buf.Len() > 0 {
			return m.buf.Read(p)
		}
		var hdr [5]byte
		if _, err := io.ReadFull(m.conn, hdr[:]); err != nil {
			return 0, err
		}
		n := int(binary.BigEndian.Uint16(hdr[3:5]))
		payload := make([]byte, n)
		if _, err := io.ReadFull(m.conn, payload); err != nil {
			return 0, err
		}
		if hdr[0] == 0x14 {
			continue
		}
		m.buf.Write(payload)
	}
}

func (m *testTLSServerRW) Write(p []byte) (int, error) {
	hdr := []byte{0x17, 0x03, 0x03, byte(len(p) >> 8), byte(len(p))}
	if _, err := m.conn.Write(append(hdr, p...)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// TestEndToEndTelegramDesktopAbridgedOverSOCKS5ToFakeTLS verifies the complete
// production data path:
//
//	Telegram Desktop (SOCKS5 -> DC2 149.154.167.51:443, Obfuscated2 + Abridged 0xef)
//	-> socks5.Server (transcodes 0xef <-> 0xdd!)
//	-> Balancer (selects healthy Fake-TLS proxy)
//	-> Mock Fake-TLS MTProxy (strictly requires 0xdd PaddedIntermediate!)
func TestEndToEndTelegramDesktopAbridgedOverSOCKS5ToFakeTLS(t *testing.T) {
	keyHex := "0123456789abcdeffedcba9876543210"
	eeHex := "ee" + keyHex + hex.EncodeToString([]byte("www.google.com"))
	sec, err := mtproto.ParseSecret(eeHex)
	if err != nil {
		t.Fatal(err)
	}
	upHost, upPort := startFakeTLSUpstream(t, sec)

	cfg := config.Default()
	cfg.GeoIPCacheFile = ""
	cfg.CheckTimeoutMs = 3000
	cfg.DialTimeoutMs = 3000

	bal := balancer.New(cfg)
	bal.ImportText(fmt.Sprintf("tg://proxy?server=%s&port=%d&secret=%s", upHost, upPort, eeHex), false)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	bal.CheckAll(ctx)
	if bal.Snapshot().Stats.HealthyProxies != 1 {
		t.Fatalf("expected 1 healthy upstream proxy, got %+v", bal.Snapshot().Stats)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := New(ln.Addr().String(), "", "", bal, slog.New(slog.NewTextHandler(io.Discard, nil)))
	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ctx, ln)
	}()

	// Act as Telegram Desktop connecting over SOCKS5 to DC2 (149.154.167.51:443).
	c, err := net.DialTimeout("tcp", ln.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatalf("dial socks5: %v", err)
	}
	defer c.Close()

	// SOCKS5 greeting (NoAuth)
	if _, err := c.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatal(err)
	}
	var mresp [2]byte
	if _, err := io.ReadFull(c, mresp[:]); err != nil || mresp != [2]byte{0x05, 0x00} {
		t.Fatalf("greeting failed: %v %x", err, mresp)
	}

	// SOCKS5 CONNECT 149.154.167.51:443
	connectReq := []byte{0x05, 0x01, 0x00, 0x01, 149, 154, 167, 51, 0x01, 0xbb}
	if _, err := c.Write(connectReq); err != nil {
		t.Fatal(err)
	}
	var rep [10]byte
	if _, err := io.ReadFull(c, rep[:]); err != nil || rep[1] != 0x00 {
		t.Fatalf("CONNECT reply failed: %v %x", err, rep)
	}

	// Start Telegram Desktop's direct Obfuscated2 + Abridged (0xefefefef) stream!
	obfs, err := mtproto.DialObfuscated2(c, nil, mtproto.ProtocolAbridged, -2)
	if err != nil {
		t.Fatalf("client obfuscated2: %v", err)
	}

	// Send an encrypted-shaped MTProto 2.0 packet (24 + 4096 bytes) via Abridged!
	payload := make([]byte, 24+4096)
	_, _ = rand.Read(payload)
	payload[0] = 0xaa // non-zero auth_key_id

	if err := mtproto.WriteFrame(obfs, mtproto.ProtocolAbridged, mtproto.MTProtoFrame{Payload: payload}); err != nil {
		t.Fatalf("write abridged frame: %v", err)
	}

	got, err := mtproto.ReadFrame(obfs, mtproto.ProtocolAbridged)
	if err != nil {
		t.Fatalf("read transcoded reply: %v", err)
	}
	if !bytes.Equal(got.Payload, payload) {
		t.Fatalf("payload mismatch through SOCKS5->FakeTLS bridge: got len %d want %d", len(got.Payload), len(payload))
	}

	_ = c.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("server shutdown error: %v", err)
	}
}
