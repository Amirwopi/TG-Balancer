package mtproto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
)

// MTProto transport protocol tags embedded in obfuscated2 bytes [56:60].
var (
	ProtocolAbridged           = [4]byte{0xef, 0xef, 0xef, 0xef}
	ProtocolIntermediate       = [4]byte{0xee, 0xee, 0xee, 0xee}
	ProtocolPaddedIntermediate = [4]byte{0xdd, 0xdd, 0xdd, 0xdd}
)

// IsValidProtocolTag reports whether tag is a recognized MTProto stream transport tag.
func IsValidProtocolTag(tag [4]byte) bool {
	return tag == ProtocolAbridged ||
		tag == ProtocolIntermediate ||
		tag == ProtocolPaddedIntermediate
}

// ProtocolName returns a short human-readable label for a protocol tag.
func ProtocolName(tag [4]byte) string {
	switch tag {
	case ProtocolAbridged:
		return "abridged"
	case ProtocolIntermediate:
		return "intermediate"
	case ProtocolPaddedIntermediate:
		return "padded-intermediate"
	default:
		return fmt.Sprintf("unknown(%x)", tag)
	}
}

// Obfuscated2Meta holds metadata extracted from an incoming 64-byte obfuscated2 header.
type Obfuscated2Meta struct {
	Protocol [4]byte
	DC       int16
}

// Obfuscated2Stream is a full-duplex AES-256-CTR obfuscated2 stream.
// Read and Write use independent cipher streams and may be called concurrently
// from one reader goroutine and one writer goroutine.
type Obfuscated2Stream struct {
	rw      io.ReadWriter
	encrypt cipher.Stream
	decrypt cipher.Stream
	wbuf    []byte
}

// DialObfuscated2 performs the client-side obfuscated2 handshake on rw.
// Pass secret = nil for direct (unauthenticated) obfuscation, or a 16-byte
// proxy secret key for MTProto proxy connections.
func DialObfuscated2(rw io.ReadWriter, secret []byte, protocol [4]byte, dc int16) (*Obfuscated2Stream, error) {
	initFrame, err := generateObfuscatedInit(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate obfuscated2 init: %w", err)
	}

	enc, dec, err := deriveObfuscatedStreams(initFrame[:], secret)
	if err != nil {
		return nil, err
	}

	copy(initFrame[56:60], protocol[:])
	binary.LittleEndian.PutUint16(initFrame[60:62], uint16(dc))

	var encrypted [64]byte
	enc.XORKeyStream(encrypted[:], initFrame[:])

	var wire [64]byte
	copy(wire[0:56], initFrame[0:56])
	copy(wire[56:64], encrypted[56:64])

	if err := writeFull(rw, wire[:]); err != nil {
		return nil, fmt.Errorf("write obfuscated2 header: %w", err)
	}

	return &Obfuscated2Stream{
		rw:      rw,
		encrypt: enc,
		decrypt: dec,
	}, nil
}

// AcceptObfuscated2 validates and initializes the server-side obfuscated2 stream
// from an already-read 64-byte client initialization frame.
func AcceptObfuscated2(first64 [64]byte, rw io.ReadWriter, secret []byte) (*Obfuscated2Stream, Obfuscated2Meta, error) {
	clientEnc, clientDec, err := deriveObfuscatedStreams(first64[:], secret)
	if err != nil {
		return nil, Obfuscated2Meta{}, err
	}

	// Server decrypts with client's encrypt stream and encrypts with client's decrypt stream.
	srvDecrypt := clientEnc
	srvEncrypt := clientDec

	var decrypted [64]byte
	srvDecrypt.XORKeyStream(decrypted[:], first64[:])

	var meta Obfuscated2Meta
	copy(meta.Protocol[:], decrypted[56:60])
	meta.DC = int16(binary.LittleEndian.Uint16(decrypted[60:62]))

	if !IsValidProtocolTag(meta.Protocol) {
		return nil, meta, fmt.Errorf("invalid obfuscated2 protocol tag %x", meta.Protocol)
	}

	return &Obfuscated2Stream{
		rw:      rw,
		encrypt: srvEncrypt,
		decrypt: srvDecrypt,
	}, meta, nil
}

func (s *Obfuscated2Stream) Read(p []byte) (int, error) {
	n, err := s.rw.Read(p)
	if n > 0 {
		s.decrypt.XORKeyStream(p[:n], p[:n])
	}
	return n, err
}

func (s *Obfuscated2Stream) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if cap(s.wbuf) < len(p) {
		s.wbuf = make([]byte, len(p))
	} else {
		s.wbuf = s.wbuf[:len(p)]
	}
	s.encrypt.XORKeyStream(s.wbuf, p)
	if err := writeFull(s.rw, s.wbuf); err != nil {
		return 0, err
	}
	return len(p), nil
}

func deriveObfuscatedStreams(init []byte, secret []byte) (enc cipher.Stream, dec cipher.Stream, err error) {
	var encKey [32]byte
	var encIV [16]byte
	copy(encKey[:], init[8:40])
	copy(encIV[:], init[40:56])

	// Reverse bytes [8:56] to get the opposite direction's key & IV.
	var rev [48]byte
	for i := 0; i < 48; i++ {
		rev[i] = init[55-i]
	}
	var decKey [32]byte
	var decIV [16]byte
	copy(decKey[:], rev[0:32])
	copy(decIV[:], rev[32:48])

	if len(secret) > 0 {
		if len(secret) < 16 {
			return nil, nil, fmt.Errorf("secret too short: %d bytes", len(secret))
		}
		sec16 := secret[:16]
		hEnc := sha256.New()
		hEnc.Write(encKey[:])
		hEnc.Write(sec16)
		copy(encKey[:], hEnc.Sum(nil))

		hDec := sha256.New()
		hDec.Write(decKey[:])
		hDec.Write(sec16)
		copy(decKey[:], hDec.Sum(nil))
	}

	encBlock, err := aes.NewCipher(encKey[:])
	if err != nil {
		return nil, nil, fmt.Errorf("create encrypt cipher: %w", err)
	}
	decBlock, err := aes.NewCipher(decKey[:])
	if err != nil {
		return nil, nil, fmt.Errorf("create decrypt cipher: %w", err)
	}
	return cipher.NewCTR(encBlock, encIV[:]), cipher.NewCTR(decBlock, decIV[:]), nil
}

func generateObfuscatedInit(r io.Reader) ([64]byte, error) {
	var init [64]byte
	for i := 0; i < 64; i++ {
		if _, err := io.ReadFull(r, init[:]); err != nil {
			return init, err
		}
		if init[0] == 0xef {
			continue
		}
		first := binary.LittleEndian.Uint32(init[0:4])
		switch first {
		case 0x44414548, // HEAD
			0x54534f50, // POST
			0x20544547, // GET
			0x4954504f, // OPTI
			0x02010316, // TLS ClientHello-like
			0xdddddddd, // PaddedIntermediate
			0xeeeeeeee: // Intermediate
			continue
		}
		if binary.LittleEndian.Uint32(init[4:8]) == 0 {
			continue
		}
		return init, nil
	}
	return init, fmt.Errorf("failed to generate valid obfuscated2 init")
}

func writeFull(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
