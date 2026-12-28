package mtproto

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
)

const (
	// MaxMTProtoFrameSize guards against malformed/malicious length prefixes (16 MiB).
	MaxMTProtoFrameSize = 16 * 1024 * 1024
)

// MTProtoFrame represents one decoded transport frame (either a regular payload
// or a 4-byte quick-ack token).
type MTProtoFrame struct {
	Payload  []byte
	QuickAck bool   // Client->Server: request quick-ack on this payload
	IsAck    bool   // Server->Client: this frame is a 4-byte quick-ack token (no payload)
	AckToken uint32 // Little-endian quick-ack token with bit 31 set
}

// ReadFrame reads a single MTProto transport frame from r using the specified protocol.
// For PaddedIntermediate, random trailing padding (0..15 bytes) is stripped so Payload
// always contains the exact unpadded MTProto message.
func ReadFrame(r io.Reader, proto [4]byte) (MTProtoFrame, error) {
	switch proto {
	case ProtocolAbridged:
		return readAbridgedFrame(r)
	case ProtocolIntermediate:
		return readIntermediateFrame(r, false)
	case ProtocolPaddedIntermediate:
		return readIntermediateFrame(r, true)
	default:
		return MTProtoFrame{}, fmt.Errorf("unsupported MTProto codec %x", proto)
	}
}

// WriteFrame writes a single MTProto transport frame to w using the specified protocol.
func WriteFrame(w io.Writer, proto [4]byte, frame MTProtoFrame) error {
	switch proto {
	case ProtocolAbridged:
		return writeAbridgedFrame(w, frame)
	case ProtocolIntermediate:
		return writeIntermediateFrame(w, frame, false)
	case ProtocolPaddedIntermediate:
		return writeIntermediateFrame(w, frame, true)
	default:
		return fmt.Errorf("unsupported MTProto codec %x", proto)
	}
}

func readAbridgedFrame(r io.Reader) (MTProtoFrame, error) {
	var b0 [1]byte
	if _, err := io.ReadFull(r, b0[:]); err != nil {
		return MTProtoFrame{}, err
	}

	quickAck := (b0[0] & 0x80) != 0
	wordLen := uint32(b0[0] & 0x7f)
	if wordLen == 0x7f {
		var ext [3]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return MTProtoFrame{}, err
		}
		wordLen = uint32(ext[0]) | uint32(ext[1])<<8 | uint32(ext[2])<<16
	}

	byteLen := wordLen * 4
	if byteLen == 0 || byteLen > MaxMTProtoFrameSize {
		return MTProtoFrame{}, fmt.Errorf("invalid abridged frame length %d", byteLen)
	}

	payload := make([]byte, byteLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return MTProtoFrame{}, err
	}
	return MTProtoFrame{
		Payload:  payload,
		QuickAck: quickAck,
	}, nil
}

func writeAbridgedFrame(w io.Writer, frame MTProtoFrame) error {
	if frame.IsAck {
		// In Abridged mode, quick-ack response is the 4-byte token in big-endian
		// (so the MSB of the first byte is set).
		var ackBuf [4]byte
		binary.BigEndian.PutUint32(ackBuf[:], frame.AckToken|0x80000000)
		return writeFull(w, ackBuf[:])
	}

	if len(frame.Payload) == 0 || len(frame.Payload)%4 != 0 {
		return fmt.Errorf("abridged payload length %d must be a positive multiple of 4", len(frame.Payload))
	}
	wordLen := uint32(len(frame.Payload) / 4)
	var hdrBuf [4]byte
	var hdr []byte
	if wordLen < 0x7f {
		hdrBuf[0] = byte(wordLen)
		if frame.QuickAck {
			hdrBuf[0] |= 0x80
		}
		hdr = hdrBuf[:1]
	} else {
		hdrBuf[0] = 0x7f
		if frame.QuickAck {
			hdrBuf[0] |= 0x80
		}
		hdrBuf[1] = byte(wordLen)
		hdrBuf[2] = byte(wordLen >> 8)
		hdrBuf[3] = byte(wordLen >> 16)
		hdr = hdrBuf[:4]
	}

	buf := make([]byte, len(hdr)+len(frame.Payload))
	copy(buf, hdr)
	copy(buf[len(hdr):], frame.Payload)
	return writeFull(w, buf)
}

func readIntermediateFrame(r io.Reader, padded bool) (MTProtoFrame, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return MTProtoFrame{}, err
	}
	raw := binary.LittleEndian.Uint32(lenBuf[:])
	if raw&0x80000000 != 0 {
		return MTProtoFrame{
			IsAck:    true,
			AckToken: raw,
		}, nil
	}

	if raw == 0 || raw > MaxMTProtoFrameSize {
		return MTProtoFrame{}, fmt.Errorf("invalid intermediate frame length %d", raw)
	}

	data := make([]byte, raw)
	if _, err := io.ReadFull(r, data); err != nil {
		return MTProtoFrame{}, err
	}

	if padded {
		data = UnpadMTProtoPayload(data)
	}

	return MTProtoFrame{
		Payload: data,
	}, nil
}

func writeIntermediateFrame(w io.Writer, frame MTProtoFrame, padded bool) error {
	if frame.IsAck {
		var ackBuf [4]byte
		binary.LittleEndian.PutUint32(ackBuf[:], frame.AckToken|0x80000000)
		return writeFull(w, ackBuf[:])
	}

	if len(frame.Payload) == 0 || len(frame.Payload) > MaxMTProtoFrameSize {
		return fmt.Errorf("invalid intermediate payload length %d", len(frame.Payload))
	}

	padLen := 0
	var padBytes [16]byte
	if padded {
		if _, err := io.ReadFull(rand.Reader, padBytes[:]); err != nil {
			return err
		}
		padLen = int(padBytes[0] & 0x0f)
	}

	totalLen := uint32(len(frame.Payload) + padLen)
	hdrVal := totalLen
	if frame.QuickAck {
		hdrVal |= 0x80000000
	}

	buf := make([]byte, 4+len(frame.Payload)+padLen)
	binary.LittleEndian.PutUint32(buf[0:4], hdrVal)
	copy(buf[4:], frame.Payload)
	if padLen > 0 {
		copy(buf[4+len(frame.Payload):], padBytes[1:1+padLen])
	}
	return writeFull(w, buf)
}

// UnpadMTProtoPayload recovers the exact unpadded MTProto message from a
// Padded Intermediate (0xdddddddd) frame that carries 0..15 trailing random bytes.
//
// MTProto message structures:
//   - Transport error (e.g. -404, -429, -444): 4 bytes (+ 0..15 pad => len 4..19)
//   - Unencrypted message (auth_key_id == 0): 8 + 8 + 4 + msg_len (+ 0..15 pad)
//   - Encrypted MTProto 2.0 (auth_key_id != 0): 8 + 16 + 16*k (+ 0..15 pad)
func UnpadMTProtoPayload(frame []byte) []byte {
	n := len(frame)
	if n < 4 {
		return frame
	}

	// 1. 4-byte transport error code (unencrypted messages are >= 20 bytes,
	// encrypted messages are >= 56 bytes).
	if n < 20 {
		return frame[:4]
	}

	// 2. Unencrypted message: first 8 bytes (auth_key_id) are all zero.
	if isZero8(frame[:8]) {
		msgLen := int(binary.LittleEndian.Uint32(frame[16:20]))
		exact := 20 + msgLen
		if msgLen >= 0 && msgLen%4 == 0 && exact <= n && n-exact < 16 {
			return frame[:exact]
		}
		return frame[:n-(n%4)]
	}

	// 3. Encrypted MTProto 2.0 message: auth_key_id(8) + msg_key(16) + 16*k + pad(0..15).
	// Because 0 <= pad < 16, (n - 24) % 16 uniquely recovers pad.
	if n >= 24 {
		pad := (n - 24) % 16
		return frame[:n-pad]
	}
	return frame[:n-(n%4)]
}

func isZero8(b []byte) bool {
	return b[0]|b[1]|b[2]|b[3]|b[4]|b[5]|b[6]|b[7] == 0
}

// TranscodeOneWay continuously reads MTProto frames from src in srcProto and
// writes them to dst in dstProto, returning total payload bytes transferred.
func TranscodeOneWay(dst io.Writer, dstProto [4]byte, src io.Reader, srcProto [4]byte) (int64, error) {
	var total int64
	for {
		frame, err := ReadFrame(src, srcProto)
		if err != nil {
			if err == io.EOF {
				return total, nil
			}
			return total, err
		}
		if err := WriteFrame(dst, dstProto, frame); err != nil {
			return total, err
		}
		if frame.IsAck {
			total += 4
		} else {
			total += int64(len(frame.Payload))
		}
	}
}
