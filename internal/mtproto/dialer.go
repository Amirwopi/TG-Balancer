package mtproto

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

const (
	// MTProto TL constructor IDs for real Telegram DC liveness probing.
	tlReqPQMulti uint32 = 0xbe7e8ef1
	tlResPQ      uint32 = 0x05162463
)

// UpstreamConn is an established MTProto proxy connection ready to carry
// framed MTProto messages in Protocol().
type UpstreamConn struct {
	rawConn           net.Conn
	stream            *Obfuscated2Stream
	protocol          [4]byte
	TCPDuration       time.Duration
	HandshakeDuration time.Duration
}

func (u *UpstreamConn) Read(p []byte) (int, error) {
	return u.stream.Read(p)
}

func (u *UpstreamConn) Write(p []byte) (int, error) {
	return u.stream.Write(p)
}

func (u *UpstreamConn) Close() error {
	return u.rawConn.Close()
}

func (u *UpstreamConn) SetDeadline(t time.Time) error {
	return u.rawConn.SetDeadline(t)
}

func (u *UpstreamConn) Protocol() [4]byte {
	return u.protocol
}

// DialUpstream connects to an upstream MTProto proxy (plain, dd, or ee Fake-TLS),
// performs the Fake-TLS + obfuscated2 handshakes targeting dcID, and returns a
// ready-to-use UpstreamConn.
func DialUpstream(ctx context.Context, proxy ProxySpec, dcID int16, clientProto [4]byte) (*UpstreamConn, error) {
	if !IsValidProtocolTag(clientProto) {
		clientProto = ProtocolPaddedIntermediate
	}
	upstreamProto := clientProto
	if proxy.Secret.RequiresPaddedIntermediate() {
		upstreamProto = ProtocolPaddedIntermediate
	}

	dialer := &net.Dialer{
		KeepAlive: 30 * time.Second,
	}

	t0 := time.Now()
	rawConn, err := dialer.DialContext(ctx, "tcp", proxy.Address())
	if err != nil {
		return nil, fmt.Errorf("tcp dial %s: %w", proxy.Address(), err)
	}
	tcpDur := time.Since(t0)

	if tc, ok := rawConn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}

	// Enforce context deadline/cancellation during handshake.
	stopCancel := context.AfterFunc(ctx, func() {
		_ = rawConn.SetDeadline(time.Now())
	})
	if dl, ok := ctx.Deadline(); ok {
		_ = rawConn.SetDeadline(dl)
	}

	t1 := time.Now()
	var transport io.ReadWriter = rawConn
	if proxy.Secret.Type == SecretTypeTLS {
		ftls, err := DialFakeTLS(rawConn, proxy.Secret.Key[:], proxy.Secret.CloakHost)
		if err != nil {
			stopCancel()
			_ = rawConn.Close()
			return nil, fmt.Errorf("faketls handshake %s: %w", proxy.Address(), err)
		}
		transport = ftls
	}

	obfs, err := DialObfuscated2(transport, proxy.Secret.Key[:], upstreamProto, dcID)
	if err != nil {
		stopCancel()
		_ = rawConn.Close()
		return nil, fmt.Errorf("obfuscated2 handshake %s: %w", proxy.Address(), err)
	}
	hsDur := time.Since(t1)

	stopCancel()
	if ctx.Err() != nil {
		_ = rawConn.Close()
		return nil, ctx.Err()
	}
	// Clear handshake deadline so long-lived Telegram sessions stay open.
	_ = rawConn.SetDeadline(time.Time{})

	return &UpstreamConn{
		rawConn:           rawConn,
		stream:            obfs,
		protocol:          upstreamProto,
		TCPDuration:       tcpDur,
		HandshakeDuration: hsDur,
	}, nil
}

// ProbeResult contains end-to-end MTProto health probe timings.
type ProbeResult struct {
	TCPDuration       time.Duration
	HandshakeDuration time.Duration
	RTT               time.Duration // Average end-to-end MTProto req_pq_multi -> resPQ round-trip
	MinRTT            time.Duration
	Jitter            time.Duration // Latency spread across consecutive MTProto probes
	TotalDuration     time.Duration // TCP + Handshake + RTT
	ProbeDC           int16
}

// PingProxy performs a full end-to-end Telegram MTProto liveness check by
// connecting through proxy to probeDC, sending real unencrypted req_pq_multi
// packets, and verifying the returned resPQ matches each transmitted 16-byte nonce.
func PingProxy(ctx context.Context, proxy ProxySpec, probeDC int16) (ProbeResult, error) {
	if !IsValidDCID(probeDC) {
		probeDC = 2
	}

	start := time.Now()
	upstream, err := DialUpstream(ctx, proxy, probeDC, ProtocolPaddedIntermediate)
	if err != nil {
		return ProbeResult{}, err
	}
	defer upstream.Close()

	stopCancel := context.AfterFunc(ctx, func() {
		_ = upstream.SetDeadline(time.Now())
	})
	defer stopCancel()

	if dl, ok := ctx.Deadline(); ok {
		_ = upstream.SetDeadline(dl)
	} else {
		_ = upstream.SetDeadline(time.Now().Add(5 * time.Second))
	}

	// Send 3 quick back-to-back req_pq_multi probes on the same established tunnel
	// to verify stability and measure true latency & jitter without extra handshake overhead.
	const probeCount = 3
	var samples [probeCount]time.Duration
	completed := 0

	for i := 0; i < probeCount; i++ {
		var nonce [16]byte
		if _, err := io.ReadFull(rand.Reader, nonce[:]); err != nil {
			return ProbeResult{}, fmt.Errorf("generate probe nonce: %w", err)
		}
		reqPayload := buildReqPQMulti(time.Now(), nonce)

		probeStart := time.Now()
		if err := WriteFrame(upstream, upstream.Protocol(), MTProtoFrame{Payload: reqPayload}); err != nil {
			if completed > 0 {
				break
			}
			return ProbeResult{}, fmt.Errorf("send req_pq_multi: %w", err)
		}

		resp, err := ReadFrame(upstream, upstream.Protocol())
		if err != nil {
			if completed > 0 {
				break
			}
			return ProbeResult{}, fmt.Errorf("read resPQ: %w", err)
		}
		if resp.IsAck {
			if completed > 0 {
				break
			}
			return ProbeResult{}, errors.New("unexpected quick-ack in response to req_pq_multi")
		}
		if err := verifyResPQ(resp.Payload, nonce); err != nil {
			if completed > 0 {
				break
			}
			return ProbeResult{}, err
		}

		d := time.Since(probeStart)
		if d < time.Millisecond {
			d = time.Millisecond
		}
		samples[completed] = d
		completed++
	}

	minRTT := samples[0]
	maxRTT := samples[0]
	var sumRTT time.Duration
	for i := 0; i < completed; i++ {
		s := samples[i]
		sumRTT += s
		if s < minRTT {
			minRTT = s
		}
		if s > maxRTT {
			maxRTT = s
		}
	}
	avgRTT := sumRTT / time.Duration(completed)
	jitter := maxRTT - minRTT

	totalDur := time.Since(start)
	if totalDur < time.Millisecond {
		totalDur = time.Millisecond
	}

	return ProbeResult{
		TCPDuration:       upstream.TCPDuration,
		HandshakeDuration: upstream.HandshakeDuration,
		RTT:               avgRTT,
		MinRTT:            minRTT,
		Jitter:            jitter,
		TotalDuration:     totalDur,
		ProbeDC:           probeDC,
	}, nil
}

func buildReqPQMulti(now time.Time, nonce [16]byte) []byte {
	// auth_key_id (8 zero bytes) + msg_id (8) + msg_len (4) + constructor (4) + nonce (16) = 40 bytes.
	buf := make([]byte, 40)
	msgID := (uint64(now.Unix()) << 32) &^ uint64(3)
	binary.LittleEndian.PutUint64(buf[8:16], msgID)
	binary.LittleEndian.PutUint32(buf[16:20], 20)
	binary.LittleEndian.PutUint32(buf[20:24], tlReqPQMulti)
	copy(buf[24:40], nonce[:])
	return buf
}

func verifyResPQ(payload []byte, expectedNonce [16]byte) error {
	if len(payload) == 4 {
		code := int32(binary.LittleEndian.Uint32(payload))
		return fmt.Errorf("telegram transport error %d", code)
	}
	if len(payload) < 40 {
		return fmt.Errorf("resPQ payload too short (%d bytes)", len(payload))
	}
	if !isZero8(payload[0:8]) {
		return errors.New("expected unencrypted resPQ (non-zero auth_key_id)")
	}
	msgLen := binary.LittleEndian.Uint32(payload[16:20])
	if msgLen < 20 || int(20+msgLen) > len(payload) {
		return fmt.Errorf("invalid resPQ message length %d (payload %d)", msgLen, len(payload))
	}
	ctor := binary.LittleEndian.Uint32(payload[20:24])
	if ctor != tlResPQ {
		return fmt.Errorf("unexpected TL constructor 0x%08x (want resPQ 0x%08x)", ctor, tlResPQ)
	}
	if !bytes.Equal(payload[24:40], expectedNonce[:]) {
		return errors.New("resPQ nonce mismatch")
	}
	return nil
}
