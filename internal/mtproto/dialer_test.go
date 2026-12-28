package mtproto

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
	"net"
	"sync"
	"testing"
	"time"
)

func TestObfuscated2RoundTrip(t *testing.T) {
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	errCh := make(chan error, 1)
	go func() {
		var hdr [64]byte
		if _, err := io.ReadFull(c2, hdr[:]); err != nil {
			errCh <- err
			return
		}
		srv, meta, err := AcceptObfuscated2(hdr, c2, secret)
		if err != nil {
			errCh <- err
			return
		}
		if meta.Protocol != ProtocolPaddedIntermediate || meta.DC != -4 {
			errCh <- fmt.Errorf("unexpected meta: %+v", meta)
			return
		}
		buf := make([]byte, 64)
		n, err := srv.Read(buf)
		if err != nil {
			errCh <- err
			return
		}
		if _, err := srv.Write(buf[:n]); err != nil {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	cli, err := DialObfuscated2(c1, secret, ProtocolPaddedIntermediate, -4)
	if err != nil {
		t.Fatalf("DialObfuscated2: %v", err)
	}
	msg := []byte("hello-mtproto-obfuscated2-stream")
	if _, err := cli.Write(msg); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(cli, got); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !bytes.Equal(got, msg) {
		t.Fatalf("echo mismatch: got %q want %q", got, msg)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("server error: %v", err)
	}
}

func TestUnpadMTProtoPayload(t *testing.T) {
	// 1. Encrypted MTProto 2.0: 8 + 16 + 32 = 56 bytes, padded with 0..15 random bytes.
	enc := make([]byte, 56)
	enc[0] = 0x11 // non-zero auth_key_id
	for pad := 0; pad < 16; pad++ {
		framed := append(append([]byte(nil), enc...), make([]byte, pad)...)
		got := UnpadMTProtoPayload(framed)
		if len(got) != len(enc) {
			t.Fatalf("encrypted pad=%d: got len %d, want %d", pad, len(got), len(enc))
		}
	}

	// 2. Unencrypted MTProto: auth_key_id=0 (8) + msg_id(8) + msg_len=20(4) + 20 bytes = 40 bytes.
	unenc := make([]byte, 40)
	binary.LittleEndian.PutUint32(unenc[16:20], 20)
	for pad := 0; pad < 16; pad++ {
		framed := append(append([]byte(nil), unenc...), make([]byte, pad)...)
		got := UnpadMTProtoPayload(framed)
		if len(got) != len(unenc) {
			t.Fatalf("unencrypted pad=%d: got len %d, want %d", pad, len(got), len(unenc))
		}
	}

	// 3. 4-byte transport error (-404) + 0..15 pad.
	errPkt := make([]byte, 4)
	binary.LittleEndian.PutUint32(errPkt, uint32(0xfffffe6c)) // -404
	for pad := 0; pad < 16; pad++ {
		framed := append(append([]byte(nil), errPkt...), make([]byte, pad)...)
		got := UnpadMTProtoPayload(framed)
		if len(got) != 4 || !bytes.Equal(got, errPkt) {
			t.Fatalf("transport error pad=%d: got %x", pad, got)
		}
	}
}

func TestCodecTranscodingAbridgedAndPadded(t *testing.T) {
	// Test both small (< 508B) and large (> 1024B) MTProto packets.
	for _, size := range []int{40, 56, 2048} {
		payload := make([]byte, size)
		_, _ = rand.Read(payload)
		payload[0] = 0x42 // non-zero auth_key_id
		if size == 40 {
			// Make it a valid unencrypted message
			clear(payload[:8])
			binary.LittleEndian.PutUint32(payload[16:20], 20)
		} else {
			// Ensure size = 24 + 16*k for encrypted test
			rem := (size - 24) % 16
			if rem != 0 {
				payload = payload[:size-rem]
			}
		}

		var wire bytes.Buffer
		if err := WriteFrame(&wire, ProtocolPaddedIntermediate, MTProtoFrame{Payload: payload}); err != nil {
			t.Fatalf("WriteFrame padded: %v", err)
		}
		got, err := ReadFrame(&wire, ProtocolPaddedIntermediate)
		if err != nil {
			t.Fatalf("ReadFrame padded: %v", err)
		}
		if !bytes.Equal(got.Payload, payload) {
			t.Fatalf("padded roundtrip mismatch for size %d", len(payload))
		}

		var abr bytes.Buffer
		if err := WriteFrame(&abr, ProtocolAbridged, got); err != nil {
			t.Fatalf("WriteFrame abridged: %v", err)
		}
		gotAbr, err := ReadFrame(&abr, ProtocolAbridged)
		if err != nil {
			t.Fatalf("ReadFrame abridged: %v", err)
		}
		if !bytes.Equal(gotAbr.Payload, payload) {
			t.Fatalf("abridged roundtrip mismatch for size %d", len(payload))
		}
	}
}

// mockMTProxyServer implements a real server-side MTProto proxy supporting
// plain, dd, and ee (Fake-TLS with HMAC + timestamp + SNI verification) secrets
// and answering req_pq_multi with a valid resPQ packet.
type mockMTProxyServer struct {
	ln     net.Listener
	secret Secret
	wg     sync.WaitGroup
}

func startMockMTProxy(t *testing.T, sec Secret) *mockMTProxyServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock mtproxy: %v", err)
	}
	s := &mockMTProxyServer{ln: ln, secret: sec}
	s.wg.Add(1)
	go s.serve()
	t.Cleanup(func() {
		_ = ln.Close()
		s.wg.Wait()
	})
	return s
}

func (s *mockMTProxyServer) Spec() ProxySpec {
	addr := s.ln.Addr().(*net.TCPAddr)
	return ProxySpec{
		Host:   addr.IP.String(),
		Port:   uint16(addr.Port),
		Secret: s.secret,
	}
}

func (s *mockMTProxyServer) serve() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer c.Close()
			s.handleConn(c)
		}(conn)
	}
}

func (s *mockMTProxyServer) handleConn(c net.Conn) {
	var rw io.ReadWriter = c
	if s.secret.Type == SecretTypeTLS {
		// Read and validate Fake-TLS ClientHello exactly like 9seconds/mtg.
		var recHdr [5]byte
		if _, err := io.ReadFull(c, recHdr[:]); err != nil {
			return
		}
		if recHdr[0] != tlsRecordHandshake || recHdr[1] != 0x03 || recHdr[2] != 0x01 {
			return
		}
		bodyLen := int(binary.BigEndian.Uint16(recHdr[3:5]))
		body := make([]byte, bodyLen)
		if _, err := io.ReadFull(c, body); err != nil {
			return
		}
		full := append(recHdr[:], body...)
		if !bytes.Contains(full, []byte(s.secret.CloakHost)) {
			return
		}

		var clientRandom [32]byte
		copy(clientRandom[:], full[tlsClientRandomOffset:tlsClientRandomOffset+32])

		zeroed := append([]byte(nil), full...)
		clear(zeroed[tlsClientRandomOffset : tlsClientRandomOffset+32])
		mac := hmac.New(sha256.New, s.secret.Key[:])
		mac.Write(zeroed)
		digest := mac.Sum(nil)

		var xored [32]byte
		for i := range 32 {
			xored[i] = digest[i] ^ clientRandom[i]
		}
		for i := range 28 {
			if xored[i] != 0 {
				return
			}
		}
		ts := int64(binary.LittleEndian.Uint32(xored[28:32]))
		if diff := time.Since(time.Unix(ts, 0)); diff < -2*time.Minute || diff > 2*time.Minute {
			return
		}

		// Send Fake-TLS ServerHello + ChangeCipherSpec + AppData with HMAC digest.
		var resp bytes.Buffer
		// ServerHello record (type 0x16, version 0x0303, len 44)
		shBody := make([]byte, 40)
		shBody[0] = 0x03
		shBody[1] = 0x03
		// bytes 2..34 = serverRandom (zeroed before HMAC)
		resp.Write([]byte{tlsRecordHandshake, 0x03, 0x03, 0x00, 44, 0x02, 0x00, 0x00, 40})
		resp.Write(shBody)
		// ChangeCipherSpec
		resp.Write([]byte{tlsRecordChangeCipherSpec, 0x03, 0x03, 0x00, 0x01, 0x01})
		// ApplicationData noise
		resp.Write([]byte{tlsRecordApplicationData, 0x03, 0x03, 0x00, 0x10})
		resp.Write(make([]byte, 16))

		pkt := resp.Bytes()
		smac := hmac.New(sha256.New, s.secret.Key[:])
		smac.Write(clientRandom[:])
		smac.Write(pkt)
		copy(pkt[tlsClientRandomOffset:tlsClientRandomOffset+32], smac.Sum(nil))
		if _, err := c.Write(pkt); err != nil {
			return
		}

		rw = &mockServerFakeTLS{conn: c}
	}

	var obfsHdr [64]byte
	if _, err := io.ReadFull(rw, obfsHdr[:]); err != nil {
		return
	}
	obfs, meta, err := AcceptObfuscated2(obfsHdr, rw, s.secret.Key[:])
	if err != nil {
		return
	}
	if s.secret.RequiresPaddedIntermediate() && meta.Protocol != ProtocolPaddedIntermediate {
		return
	}

	for {
		frame, err := ReadFrame(obfs, meta.Protocol)
		if err != nil {
			return
		}
		if len(frame.Payload) == 40 && isZero8(frame.Payload[:8]) && binary.LittleEndian.Uint32(frame.Payload[20:24]) == tlReqPQMulti {
			// Respond with valid resPQ#05162463 echoing the exact 16-byte nonce!
			reply := make([]byte, 64)
			binary.LittleEndian.PutUint64(reply[8:16], uint64(time.Now().Unix())<<32|1)
			binary.LittleEndian.PutUint32(reply[16:20], 44)
			binary.LittleEndian.PutUint32(reply[20:24], tlResPQ)
			copy(reply[24:40], frame.Payload[24:40])
			if err := WriteFrame(obfs, meta.Protocol, MTProtoFrame{Payload: reply}); err != nil {
				return
			}
			continue
		}
		// Echo arbitrary payloads for bridge testing.
		if err := WriteFrame(obfs, meta.Protocol, frame); err != nil {
			return
		}
	}
}

type mockServerFakeTLS struct {
	conn net.Conn
	buf  bytes.Buffer
}

func (m *mockServerFakeTLS) Read(p []byte) (int, error) {
	for {
		if m.buf.Len() > 0 {
			return m.buf.Read(p)
		}
		rt, payload, err := readTLSRecord(m.conn)
		if err != nil {
			return 0, err
		}
		if rt == tlsRecordChangeCipherSpec {
			continue
		}
		if rt != tlsRecordApplicationData {
			return 0, fmt.Errorf("unexpected type %x", rt)
		}
		m.buf.Write(payload)
	}
}

func (m *mockServerFakeTLS) Write(p []byte) (int, error) {
	hdr := []byte{tlsRecordApplicationData, 0x03, 0x03, byte(len(p) >> 8), byte(len(p))}
	if err := writeFull(m.conn, append(hdr, p...)); err != nil {
		return 0, err
	}
	return len(p), nil
}

func TestPingProxyAllSecretTypes(t *testing.T) {
	keyHex := "0123456789abcdeffedcba9876543210"
	eeHex := "ee" + keyHex + hex.EncodeToString([]byte("www.cloudflare.com"))

	secrets := []string{
		keyHex,
		"dd" + keyHex,
		eeHex,
	}

	for _, s := range secrets {
		sec, err := ParseSecret(s)
		if err != nil {
			t.Fatalf("ParseSecret(%s): %v", s, err)
		}
		t.Run(string(sec.Type), func(t *testing.T) {
			srv := startMockMTProxy(t, sec)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()

			res, err := PingProxy(ctx, srv.Spec(), 2)
			if err != nil {
				t.Fatalf("PingProxy(%s) failed: %v", sec.Type, err)
			}
			if res.RTT <= 0 {
				t.Fatalf("expected positive RTT, got %v", res.RTT)
			}
		})
	}
}

func TestFakeTLSLargeChunkedPayload(t *testing.T) {
	keyHex := "0123456789abcdeffedcba9876543210"
	eeHex := "ee" + keyHex + hex.EncodeToString([]byte("cdn.example.org"))
	sec, err := ParseSecret(eeHex)
	if err != nil {
		t.Fatal(err)
	}
	srv := startMockMTProxy(t, sec)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := DialUpstream(ctx, srv.Spec(), 4, ProtocolPaddedIntermediate)
	if err != nil {
		t.Fatalf("DialUpstream: %v", err)
	}
	defer conn.Close()

	// Send 16 KiB encrypted-shaped payload (spans multiple 2878-byte FakeTLS records!).
	bigPayload := make([]byte, 24+16*1024)
	_, _ = rand.Read(bigPayload)
	bigPayload[0] = 0x77 // non-zero auth_key_id

	if err := WriteFrame(conn, conn.Protocol(), MTProtoFrame{Payload: bigPayload}); err != nil {
		t.Fatalf("WriteFrame big: %v", err)
	}
	got, err := ReadFrame(conn, conn.Protocol())
	if err != nil {
		t.Fatalf("ReadFrame big: %v", err)
	}
	if !bytes.Equal(got.Payload, bigPayload) {
		t.Fatalf("big payload echo mismatch: got len %d, want %d", len(got.Payload), len(bigPayload))
	}
}
