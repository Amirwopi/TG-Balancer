package mtproto

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"time"
)

const (
	tlsRecordChangeCipherSpec byte = 0x14
	tlsRecordAlert            byte = 0x15
	tlsRecordHandshake        byte = 0x16
	tlsRecordApplicationData  byte = 0x17

	tlsClientRandomOffset = 11 // 5-byte TLS record header + 1-byte type + 3-byte len + 2-byte version
	tlsClientRandomLen    = 32

	// Match TDLib's MAX_TLS_PACKET_LENGTH for maximum compatibility across C MTProxy,
	// 9seconds/mtg, telemt, and Python mtprotoproxy servers.
	maxFakeTLSWriteChunk = 2878

	maxFakeTLSHandshakeRecords = 16
)

var (
	tlsVersion10 = [2]byte{0x03, 0x01}
	tlsVersion11 = [2]byte{0x03, 0x02}
	tlsVersion12 = [2]byte{0x03, 0x03}
	tlsVersion13 = [2]byte{0x03, 0x04}

	changeCipherSpecRecord = []byte{tlsRecordChangeCipherSpec, 0x03, 0x03, 0x00, 0x01, 0x01}
)

// FakeTLSStream wraps a raw TCP stream with Telegram's Fake-TLS (ee-secret) framing.
// Read and Write operate on independent buffers and may be called concurrently by
// one reader goroutine and one writer goroutine.
type FakeTLSStream struct {
	rw io.ReadWriter

	// Write-only state (owned by writer goroutine)
	sentFirstPacket bool
	writeBuf        []byte

	// Read-only state (owned by reader goroutine)
	readBuf bytes.Buffer
}

// DialFakeTLS performs the client-side MTProto Fake-TLS handshake on rw using
// the 16-byte secret key and cloak domain.
func DialFakeTLS(rw io.ReadWriter, secretKey []byte, cloakHost string) (*FakeTLSStream, error) {
	return dialFakeTLSWithClock(rw, rand.Reader, time.Now, secretKey, cloakHost)
}

func dialFakeTLSWithClock(
	rw io.ReadWriter,
	rng io.Reader,
	nowFn func() time.Time,
	secretKey []byte,
	cloakHost string,
) (*FakeTLSStream, error) {
	if len(secretKey) < 16 {
		return nil, fmt.Errorf("faketls secret key too short: %d", len(secretKey))
	}
	key := secretKey[:16]

	record, clientRandom, err := buildFakeTLSClientHello(rng, nowFn(), cloakHost, key)
	if err != nil {
		return nil, fmt.Errorf("build Fake-TLS ClientHello: %w", err)
	}

	if err := writeFull(rw, record); err != nil {
		return nil, fmt.Errorf("write Fake-TLS ClientHello: %w", err)
	}

	if err := verifyFakeTLSServerHello(rw, clientRandom, key); err != nil {
		return nil, fmt.Errorf("verify Fake-TLS ServerHello: %w", err)
	}

	return &FakeTLSStream{
		rw: rw,
	}, nil
}

// Write wraps p into one or more TLS 1.2 ApplicationData records (<= 2878 bytes each).
// On the first write, it prepends the TLS ChangeCipherSpec record in a single flush.
func (f *FakeTLSStream) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	totalWritten := 0
	rem := p
	for len(rem) > 0 {
		chunkLen := len(rem)
		if chunkLen > maxFakeTLSWriteChunk {
			chunkLen = maxFakeTLSWriteChunk
		}
		chunk := rem[:chunkLen]
		rem = rem[chunkLen:]

		prefixLen := 5
		if !f.sentFirstPacket {
			prefixLen += len(changeCipherSpecRecord)
		}
		need := prefixLen + chunkLen
		if cap(f.writeBuf) < need {
			f.writeBuf = make([]byte, need)
		} else {
			f.writeBuf = f.writeBuf[:need]
		}

		pos := 0
		if !f.sentFirstPacket {
			pos += copy(f.writeBuf[pos:], changeCipherSpecRecord)
			f.sentFirstPacket = true
		}
		f.writeBuf[pos] = tlsRecordApplicationData
		f.writeBuf[pos+1] = tlsVersion12[0]
		f.writeBuf[pos+2] = tlsVersion12[1]
		binary.BigEndian.PutUint16(f.writeBuf[pos+3:pos+5], uint16(chunkLen))
		copy(f.writeBuf[pos+5:], chunk)

		if err := writeFull(f.rw, f.writeBuf); err != nil {
			return totalWritten, err
		}
		totalWritten += chunkLen
	}
	return totalWritten, nil
}

// Read decodes TLS ApplicationData records and returns their payload bytes.
func (f *FakeTLSStream) Read(p []byte) (int, error) {
	for {
		if f.readBuf.Len() > 0 {
			n, err := f.readBuf.Read(p)
			if f.readBuf.Len() == 0 {
				f.readBuf.Reset()
			}
			return n, err
		}

		recType, payload, err := readTLSRecord(f.rw)
		if err != nil {
			return 0, err
		}

		switch recType {
		case tlsRecordChangeCipherSpec:
			continue
		case tlsRecordApplicationData:
			if len(payload) == 0 {
				continue
			}
			if len(p) >= len(payload) {
				return copy(p, payload), nil
			}
			n := copy(p, payload)
			f.readBuf.Write(payload[n:])
			return n, nil
		case tlsRecordAlert:
			return 0, io.EOF
		default:
			return 0, fmt.Errorf("unexpected Fake-TLS record type 0x%02x", recType)
		}
	}
}

func readTLSRecord(r io.Reader) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	ver := [2]byte{hdr[1], hdr[2]}
	if ver != tlsVersion10 && ver != tlsVersion11 && ver != tlsVersion12 && ver != tlsVersion13 {
		return 0, nil, fmt.Errorf("invalid TLS record version %x", ver)
	}
	recLen := int(binary.BigEndian.Uint16(hdr[3:5]))
	payload := make([]byte, recLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return hdr[0], payload, nil
}

func verifyFakeTLSServerHello(r io.Reader, clientRandom [32]byte, secretKey []byte) error {
	var packetBuf bytes.Buffer
	tr := io.TeeReader(r, &packetBuf)

	recType, _, err := readTLSRecord(tr)
	if err != nil {
		return fmt.Errorf("read ServerHello handshake record: %w", err)
	}
	if recType != tlsRecordHandshake {
		return fmt.Errorf("expected handshake record 0x16, got 0x%02x", recType)
	}
	if packetBuf.Len() < tlsClientRandomOffset+tlsClientRandomLen {
		return errors.New("ServerHello handshake record too short")
	}

	foundCCS := false
	for i := 0; i < maxFakeTLSHandshakeRecords; i++ {
		rt, _, err := readTLSRecord(tr)
		if err != nil {
			return fmt.Errorf("read ChangeCipherSpec record: %w", err)
		}
		switch rt {
		case tlsRecordHandshake:
			continue
		case tlsRecordChangeCipherSpec:
			foundCCS = true
		default:
			return fmt.Errorf("unexpected record type 0x%02x before ChangeCipherSpec", rt)
		}
		break
	}
	if !foundCCS {
		return errors.New("missing ChangeCipherSpec in Fake-TLS ServerHello")
	}

	appType, _, err := readTLSRecord(tr)
	if err != nil {
		return fmt.Errorf("read encrypted handshake record: %w", err)
	}
	if appType != tlsRecordApplicationData {
		return fmt.Errorf("expected application data record 0x17, got 0x%02x", appType)
	}

	packet := packetBuf.Bytes()
	var serverDigest [32]byte
	copy(serverDigest[:], packet[tlsClientRandomOffset:tlsClientRandomOffset+tlsClientRandomLen])
	clear(packet[tlsClientRandomOffset : tlsClientRandomOffset+tlsClientRandomLen])

	mac := hmac.New(sha256.New, secretKey)
	mac.Write(clientRandom[:])
	mac.Write(packet)
	expected := mac.Sum(nil)
	if !hmac.Equal(expected, serverDigest[:]) {
		return errors.New("Fake-TLS ServerHello HMAC mismatch")
	}
	return nil
}

// buildFakeTLSClientHello constructs a Chrome-like TLS 1.3 ClientHello (padded
// to 517 bytes, with GREASE, randomized extension order, real X25519 key share,
// and the MTProto HMAC-SHA256 + timestamp digest embedded in ClientRandom).
func buildFakeTLSClientHello(
	rng io.Reader,
	now time.Time,
	cloakHost string,
	secretKey []byte,
) ([]byte, [32]byte, error) {
	var grease [7]byte
	if _, err := io.ReadFull(rng, grease[:]); err != nil {
		return nil, [32]byte{}, err
	}
	for i := range grease {
		grease[i] = (grease[i] & 0xF0) | 0x0A
	}
	for i := 1; i < len(grease); i += 2 {
		if grease[i] == grease[i-1] {
			grease[i] ^= 0x10
		}
	}
	greasePair := func(idx int) []byte {
		b := grease[idx]
		return []byte{b, b}
	}

	var sessionID [32]byte
	if _, err := io.ReadFull(rng, sessionID[:]); err != nil {
		return nil, [32]byte{}, err
	}

	privKey, err := ecdh.X25519().GenerateKey(rng)
	if err != nil {
		return nil, [32]byte{}, fmt.Errorf("generate X25519 key: %w", err)
	}
	x25519Pub := privKey.PublicKey().Bytes()

	// Build individual TLS extensions.
	sniExt := buildSNIExtension(cloakHost)
	supportedGroupsExt := buildSupportedGroupsExtension(greasePair(4))
	keyShareExt := buildKeyShareExtension(greasePair(4), x25519Pub)
	supportedVersionsExt := buildSupportedVersionsExtension(greasePair(6))

	exts := [][]byte{
		sniExt,
		// extended_master_secret (0x0017)
		{0x00, 0x17, 0x00, 0x00},
		// renegotiation_info (0xff01)
		{0xff, 0x01, 0x00, 0x01, 0x00},
		supportedGroupsExt,
		// ec_point_formats (0x000b)
		{0x00, 0x0b, 0x00, 0x02, 0x01, 0x00},
		// session_ticket (0x0023)
		{0x00, 0x23, 0x00, 0x00},
		// ALPN (0x0010): h2, http/1.1
		{0x00, 0x10, 0x00, 0x0e, 0x00, 0x0c, 0x02, 'h', '2', 0x08, 'h', 't', 't', 'p', '/', '1', '.', '1'},
		// status_request (0x0005)
		{0x00, 0x05, 0x00, 0x05, 0x01, 0x00, 0x00, 0x00, 0x00},
		// signature_algorithms (0x000d)
		{
			0x00, 0x0d, 0x00, 0x12, 0x00, 0x10,
			0x04, 0x03, 0x08, 0x04, 0x04, 0x01,
			0x05, 0x03, 0x08, 0x05, 0x05, 0x01,
			0x08, 0x06, 0x06, 0x01,
		},
		// signed_certificate_timestamp (0x0012)
		{0x00, 0x12, 0x00, 0x00},
		keyShareExt,
		// psk_key_exchange_modes (0x002d)
		{0x00, 0x2d, 0x00, 0x02, 0x01, 0x01},
		supportedVersionsExt,
		// compress_certificate (0x001b): brotli (0x0002)
		{0x00, 0x1b, 0x00, 0x03, 0x02, 0x00, 0x02},
		// application_settings (0x44cd): h2
		{0x44, 0xcd, 0x00, 0x05, 0x00, 0x03, 0x02, 'h', '2'},
	}

	// Shuffle extension order like modern Chrome.
	shuffleExtensions(rng, exts)

	var extBuf bytes.Buffer
	// Leading GREASE extension
	extBuf.Write(greasePair(2))
	extBuf.Write([]byte{0x00, 0x00})
	for _, e := range exts {
		extBuf.Write(e)
	}
	// Trailing GREASE extension (1-byte 0x00 payload)
	extBuf.Write(greasePair(3))
	extBuf.Write([]byte{0x00, 0x01, 0x00})

	// Cipher suites: GREASE + standard Chrome suites (16 suites = 32 bytes)
	var cipherSuites bytes.Buffer
	cipherSuites.Write(greasePair(0))
	cipherSuites.Write([]byte{
		0x13, 0x01, // TLS_AES_128_GCM_SHA256
		0x13, 0x02, // TLS_AES_256_GCM_SHA384
		0x13, 0x03, // TLS_CHACHA20_POLY1305_SHA256
		0xc0, 0x2b, // TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256
		0xc0, 0x2f, // TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256
		0xc0, 0x2c, // TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384
		0xc0, 0x30, // TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384
		0xcc, 0xa9, // TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256
		0xcc, 0xa8, // TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256
		0xc0, 0x13, // TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA
		0xc0, 0x14, // TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA
		0x00, 0x9c, // TLS_RSA_WITH_AES_128_GCM_SHA256
		0x00, 0x9d, // TLS_RSA_WITH_AES_256_GCM_SHA384
		0x00, 0x2f, // TLS_RSA_WITH_AES_128_CBC_SHA
		0x00, 0x35, // TLS_RSA_WITH_AES_256_CBC_SHA
	})

	// Calculate total record size before padding so we can pad cleanly to 517 bytes (TDLib standard).
	// Record header (5) + Handshake header (4) + Version (2) + Random (32) +
	// SessionID (1+32) + CipherSuites (2+len) + Compression (2) + ExtLen (2) + extBuf
	baseRecordLen := 5 + 4 + 2 + 32 + 1 + 32 + 2 + cipherSuites.Len() + 2 + 2 + extBuf.Len()
	if baseRecordLen <= 513 {
		padDataLen := 517 - baseRecordLen - 4
		extBuf.Write([]byte{0x00, 0x15})
		var lenB [2]byte
		binary.BigEndian.PutUint16(lenB[:], uint16(padDataLen))
		extBuf.Write(lenB[:])
		extBuf.Write(make([]byte, padDataLen))
	}

	// Assemble ClientHello body.
	var body bytes.Buffer
	body.Write(tlsVersion12[:])
	body.Write(make([]byte, tlsClientRandomLen)) // zeroed for HMAC
	body.WriteByte(byte(len(sessionID)))
	body.Write(sessionID[:])
	var u16 [2]byte
	binary.BigEndian.PutUint16(u16[:], uint16(cipherSuites.Len()))
	body.Write(u16[:])
	body.Write(cipherSuites.Bytes())
	body.Write([]byte{0x01, 0x00}) // compression methods: null
	binary.BigEndian.PutUint16(u16[:], uint16(extBuf.Len()))
	body.Write(u16[:])
	body.Write(extBuf.Bytes())

	bodyBytes := body.Bytes()
	handshakeLen := len(bodyBytes)
	recordPayloadLen := 4 + handshakeLen

	record := make([]byte, 0, 5+recordPayloadLen)
	record = append(record, tlsRecordHandshake, tlsVersion10[0], tlsVersion10[1])
	record = binary.BigEndian.AppendUint16(record, uint16(recordPayloadLen))
	record = append(record,
		0x01, // ClientHello
		byte(handshakeLen>>16),
		byte(handshakeLen>>8),
		byte(handshakeLen),
	)
	record = append(record, bodyBytes...)

	// Compute Fake-TLS HMAC-SHA256 over the entire record (with zeroed ClientRandom).
	mac := hmac.New(sha256.New, secretKey)
	mac.Write(record)
	digest := mac.Sum(nil)

	randomSlice := record[tlsClientRandomOffset : tlsClientRandomOffset+tlsClientRandomLen]
	copy(randomSlice, digest)

	// XOR the last 4 bytes of ClientRandom with current UNIX timestamp (LE uint32).
	tsWord := binary.LittleEndian.Uint32(randomSlice[28:32])
	tsWord ^= uint32(now.Unix())
	binary.LittleEndian.PutUint32(randomSlice[28:32], tsWord)

	var clientRandom [32]byte
	copy(clientRandom[:], randomSlice)
	return record, clientRandom, nil
}

func buildSNIExtension(host string) []byte {
	h := []byte(host)
	listLen := 1 + 2 + len(h)
	extLen := 2 + listLen
	out := make([]byte, 0, 4+extLen)
	out = append(out, 0x00, 0x00)
	out = binary.BigEndian.AppendUint16(out, uint16(extLen))
	out = binary.BigEndian.AppendUint16(out, uint16(listLen))
	out = append(out, 0x00) // host_name
	out = binary.BigEndian.AppendUint16(out, uint16(len(h)))
	out = append(out, h...)
	return out
}

func buildSupportedGroupsExtension(grease []byte) []byte {
	// GREASE, x25519 (0x001d), secp256r1 (0x0017), secp384r1 (0x0018)
	out := []byte{
		0x00, 0x0a,
		0x00, 0x0a, // ext len = 10
		0x00, 0x08, // list len = 8
		grease[0], grease[1],
		0x00, 0x1d,
		0x00, 0x17,
		0x00, 0x18,
	}
	return out
}

func buildKeyShareExtension(grease []byte, x25519Pub []byte) []byte {
	// Entries: GREASE (2 + 2 + 1 = 5B) + X25519 (2 + 2 + 32 = 36B) = 41B
	entriesLen := 5 + 4 + len(x25519Pub)
	extLen := 2 + entriesLen
	out := make([]byte, 0, 4+extLen)
	out = append(out, 0x00, 0x33)
	out = binary.BigEndian.AppendUint16(out, uint16(extLen))
	out = binary.BigEndian.AppendUint16(out, uint16(entriesLen))
	out = append(out, grease[0], grease[1], 0x00, 0x01, 0x00)
	out = append(out, 0x00, 0x1d)
	out = binary.BigEndian.AppendUint16(out, uint16(len(x25519Pub)))
	out = append(out, x25519Pub...)
	return out
}

func buildSupportedVersionsExtension(grease []byte) []byte {
	return []byte{
		0x00, 0x2b,
		0x00, 0x07, // ext len
		0x06, // list len
		grease[0], grease[1],
		0x03, 0x04, // TLS 1.3
		0x03, 0x03, // TLS 1.2
	}
}

func shuffleExtensions(rng io.Reader, exts [][]byte) {
	for i := len(exts) - 1; i > 0; i-- {
		n, err := rand.Int(rng, big.NewInt(int64(i+1)))
		if err != nil {
			return
		}
		j := int(n.Int64())
		exts[i], exts[j] = exts[j], exts[i]
	}
}
