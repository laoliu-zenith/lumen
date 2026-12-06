package wayland

// This file implements the wl_wire low level codec. A Wayland message is a
// sequence of 32-bit little-endian words:
//
//	word 0: object id
//	word 1: (byte length << 16) | opcode
//	words 2..n: arguments
//
// The byte length includes the 8 byte header, so every message is a multiple
// of four bytes. Strings carry a length that includes their terminating NUL;
// arrays carry a plain byte length. Both pad their payload to 4 bytes. File
// descriptors travel out-of-band in an SCM_RIGHTS control message, while the
// wire itself only holds a placeholder word.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"
)

const (
	wordSize       = 4
	headerSize     = 2 * wordSize
	maxMessageSize = 1 << 20 // 1 MiB; generous enough for any core-protocol message
)

// arg kinds used in signatures. new_id and object ids are plain uint32 on the
// wire; fixed is signed 24.8; fd is a placeholder word plus out-of-band data.
const (
	argUint    = 'u' // uint32 / int32 / enum / object id / new_id
	argString  = 's'
	argArray   = 'a'
	argFD      = 'h'
	argFixed   = 'f'
	argObject  = 'o'
	argNewID   = 'n'
	argInt     = 'i'
)

// wireValue is a decoded argument. Only the field matching the signature
// kind is meaningful; the rest are zero.
type wireValue struct {
	kind byte
	u    uint32
	s    string
	a    []byte
	fd   int
	f    float64
}

// uval wraps a uint32 as a wireValue.
func uval(v uint32) wireValue { return wireValue{kind: argUint, u: v} }

// ival wraps an int32 as a wireValue (signed values travel as uint32 words).
func ival(v int32) wireValue { return wireValue{kind: argInt, u: uint32(v)} }

// sval wraps a string as a wireValue.
func sval(v string) wireValue { return wireValue{kind: argString, s: v} }

// aval wraps a byte array as a wireValue.
func aval(v []byte) wireValue { return wireValue{kind: argArray, a: v} }

// fval wraps a fixed-point value as a wireValue.
func fval(v float64) wireValue { return wireValue{kind: argFixed, f: v} }

// fdval wraps a file descriptor as a wireValue.
func fdval(v int) wireValue { return wireValue{kind: argFD, fd: v} }

// fixedFromFloat converts a float to Wayland's signed 24.8 fixed point.
func fixedFromFloat(v float64) int32 { return int32(v * 256.0) }

// floatFromFixed converts signed 24.8 fixed point back to a float.
func floatFromFixed(v int32) float64 { return float64(v) / 256.0 }

// wireHeader is the decoded 8 byte message header.
type wireHeader struct {
	objectID uint32
	opcode   uint16
	length   uint32 // total message size in bytes
}

// parseHeader reads the header from b. It does not check that len(b) >= len
// reported in the header; the caller performs that framing check.
func parseHeader(b []byte) (wireHeader, error) {
	if len(b) < headerSize {
		return wireHeader{}, errors.New("wl_wire: short message header")
	}
	obj := binary.LittleEndian.Uint32(b[0:4])
	word := binary.LittleEndian.Uint32(b[4:8])
	h := wireHeader{
		objectID: obj,
		opcode:   uint16(word & 0xffff),
		length:   uint32(word >> 16),
	}
	if h.length < headerSize {
		return wireHeader{}, fmt.Errorf("wl_wire: bad message length %d", h.length)
	}
	if h.length > maxMessageSize {
		return wireHeader{}, fmt.Errorf("wl_wire: oversized message %d", h.length)
	}
	return h, nil
}

// wireReader decodes a sequence of typed arguments from a message body.
// Descriptors are consumed from fds in order, one per 'h' argument. After
// decoding, fds holds the descriptors that were not consumed.
type wireReader struct {
	data []byte
	off  int
	fds  []int
}

func (r *wireReader) word() (uint32, error) {
	if r.off+wordSize > len(r.data) {
		return 0, errors.New("wl_wire: truncated message")
	}
	v := binary.LittleEndian.Uint32(r.data[r.off : r.off+wordSize])
	r.off += wordSize
	return v, nil
}

// paddedBytes advances over a length-prefixed payload, returning its
// unpadded bytes.
func (r *wireReader) paddedBytes() ([]byte, error) {
	n, err := r.word()
	if err != nil {
		return nil, err
	}
	if n > uint32(len(r.data)-r.off) {
		return nil, errors.New("wl_wire: payload exceeds message")
	}
	end := r.off + int(n)
	pad := (int(n) + 3) &^ 3
	if r.off+pad > len(r.data) {
		return nil, errors.New("wl_wire: truncated padding")
	}
	out := r.data[r.off:end]
	r.off += pad
	return out, nil
}

func (r *wireReader) decode(sig string) ([]wireValue, error) {
	vals := make([]wireValue, 0, len(sig))
	for i := 0; i < len(sig); i++ {
		var v wireValue
		v.kind = sig[i]
		switch sig[i] {
		case argUint, argInt, argObject, argNewID:
			w, err := r.word()
			if err != nil {
				return nil, err
			}
			v.u = w
		case argFixed:
			w, err := r.word()
			if err != nil {
				return nil, err
			}
			v.f = floatFromFixed(int32(w))
		case argString:
			b, err := r.paddedBytes()
			if err != nil {
				return nil, err
			}
			if len(b) == 0 || b[len(b)-1] != 0 {
				return nil, errors.New("wl_wire: malformed string")
			}
			v.s = string(b[:len(b)-1])
		case argArray:
			b, err := r.paddedBytes()
			if err != nil {
				return nil, err
			}
			v.a = append([]byte(nil), b...)
		case argFD:
			if _, err := r.word(); err != nil {
				return nil, err
			}
			if len(r.fds) == 0 {
				return nil, errors.New("wl_wire: missing fd for 'h' argument")
			}
			v.fd = r.fds[0]
			r.fds = r.fds[1:]
		default:
			return nil, fmt.Errorf("wl_wire: unknown signature kind %q", sig[i])
		}
		vals = append(vals, v)
	}
	return vals, nil
}

// wireWriter assembles an outgoing message. The words slice is the complete
// message including its header; fds are the out-of-band descriptors matched
// to 'h' arguments in the same order.
type wireWriter struct {
	words []uint32
	fds   []int
}

func (w *wireWriter) word(v uint32) {
	w.words = append(w.words, v)
}

func (w *wireWriter) string(s string) {
	// The length includes the terminating NUL, then pads to 4 bytes.
	data := append([]byte(s), 0)
	w.word(uint32(len(data)))
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	for i := 0; i < len(data); i += 4 {
		w.word(binary.LittleEndian.Uint32(data[i : i+4]))
	}
}

func (w *wireWriter) array(a []byte) {
	w.word(uint32(len(a)))
	for len(a)%4 != 0 {
		a = append(a, 0)
	}
	for i := 0; i < len(a); i += 4 {
		w.word(binary.LittleEndian.Uint32(a[i : i+4]))
	}
}

// encodeMessage builds a complete wire message for object id and opcode.
// Signature characters select how each wireValue is emitted.
func encodeMessage(id uint32, opcode uint16, sig string, vals ...wireValue) ([]byte, []int) {
	w := &wireWriter{}
	if len(vals) < len(sig) {
		// Missing values are encoded as zeros so a malformed caller cannot
		// desynchronise the stream.
		vals = append(vals, make([]wireValue, len(sig)-len(vals))...)
	}
	for i := 0; i < len(sig); i++ {
		v := vals[i]
		switch sig[i] {
		case argUint, argInt, argObject, argNewID:
			w.word(v.u)
		case argFixed:
			w.word(uint32(fixedFromFloat(v.f)))
		case argString:
			w.string(v.s)
		case argArray:
			w.array(v.a)
		case argFD:
			w.word(0) // placeholder; the real descriptor is in SCM_RIGHTS
			w.fds = append(w.fds, v.fd)
		}
	}
	length := headerSize + len(w.words)*wordSize
	words := make([]uint32, 0, 2+len(w.words))
	words = append(words, id, uint32(opcode)|uint32(length<<16))
	words = append(words, w.words...)

	buf := make([]byte, len(words)*wordSize)
	for i, word := range words {
		binary.LittleEndian.PutUint32(buf[i*wordSize:], word)
	}
	return buf, w.fds
}

// parseRights extracts file descriptors from SCM_RIGHTS ancillary data.
func parseRights(oob []byte) ([]int, error) {
	if len(oob) == 0 {
		return nil, nil
	}
	msgs, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return nil, err
	}
	var out []int
	for _, m := range msgs {
		if m.Header.Level != syscall.SOL_SOCKET || m.Header.Type != syscall.SCM_RIGHTS {
			continue
		}
		fds, err := syscall.ParseUnixRights(&m)
		if err != nil {
			return nil, err
		}
		out = append(out, fds...)
	}
	return out, nil
}

// closeFDs closes every descriptor in the slice, ignoring errors.
func closeFDs(fds []int) {
	for _, fd := range fds {
		if fd >= 0 {
			_ = syscall.Close(fd)
		}
	}
}
