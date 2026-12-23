// Package packet carries Fari glyphs as either exact million.Word payloads
// or an experimental self-describing bitstream. It owns no session state.
package packet

import (
	"encoding/binary"
	"errors"
	"math/bits"

	"github.com/WillBeebe/fari/wire/million"
)

const (
	maxCount  = 4095
	maxBytes  = 2048
	baseCount = million.Count
)

var (
	errSize = errors.New("packet: invalid size or count")
	errID   = errors.New("packet: reserved ID")
	errCode = errors.New("packet: malformed code or padding")
	modes   = [16]string{"fixed8", "raw20", "low8", "low10", "low12", "low14", "low16", "low18", "mixed12", "mixed14", "mixed16", "repeat128-12", "repeat128-14", "repeat128-16", "repeat512-14", "range"}
	tail    = [16]int{8: 12, 9: 14, 10: 16, 11: 12, 12: 14, 13: 16, 14: 14}
)

// Mode reports the header's coding style without validating its body.
func Mode(blob []byte) string {
	if len(blob) == 0 {
		return "empty"
	}
	if len(blob) < 2 {
		return "invalid"
	}
	return modes[blob[0]>>4]
}

// mixed returns a complete code and its size. Low values are frequent in
// base tokenizers. The top of the ID space holds the replaceable dictionary.
func mixed(x uint32, k int) (uint32, int) {
	switch {
	case x < 1<<10:
		return x, 12 // 00
	case x < 1<<14:
		return 1<<14 | x, 16 // 01
	case x < 1<<18:
		return 2<<18 | x, 20 // 10
	case x >= baseCount-(1<<k):
		return 6<<k | (baseCount - 1 - x), 3 + k // 110
	default:
		return 7<<20 | x, 23 // 111
	}
}

func distBits(mode int) int {
	if mode == 14 {
		return 9
	}
	return 7
}

// Encode returns the longest prefix that fits limit bytes and, among equally
// long prefixes, uses the fewest bits in the tested formats. Supply 22..2048
// bytes after outer framing. Empty input emits no packet.
func Encode(ids []uint32, limit int, dynamic bool) ([]byte, int, error) {
	if limit < 2+million.Size || limit > maxBytes {
		return nil, 0, errSize
	}
	if len(ids) == 0 {
		return nil, 0, nil
	}
	if !dynamic {
		n := min(len(ids), million.Lanes*((limit-2)/million.Size))
		buf := make([]byte, 2, 2+((n+7)/8)*million.Size)
		binary.BigEndian.PutUint16(buf, uint16(n))
		for i := 0; i < n; i += million.Lanes {
			var w million.Word
			for j, x := range ids[i:min(i+million.Lanes, n)] {
				w[j] = million.ID(x)
			}
			block, err := w.Pack()
			if err != nil {
				return nil, 0, err
			}
			buf = append(buf, block[:]...)
		}
		return buf, n, nil
	}
	var last [4096]uint16 // position + 1, with exact-ID check on collisions
	var back [maxCount]uint16
	var costs [16]int
	n, mode, nbits := 0, 0, 0
	lo, hi := uint32(baseCount), uint32(0)
	var base uint32
	width := 0
	maxBits := (limit - 2) * 8
	for i, x := range ids[:min(len(ids), maxCount)] {
		if x >= baseCount {
			return nil, 0, errID
		}
		pos := (x * 2654435761) >> 20
		if j := int(last[pos]) - 1; j >= 0 && i-j <= 512 && ids[j] == x {
			back[i] = uint16(i - j)
		}
		last[pos] = uint16(i + 1)
		costs[1] += 20
		for m := 2; m <= 7; m++ {
			k := 4 + 2*m
			if x < 1<<k {
				costs[m] += k + 1
			} else {
				costs[m] += 21
			}
		}
		for m := 8; m <= 10; m++ {
			_, b := mixed(x, tail[m])
			costs[m] += b
			if d := back[i]; d != 0 && d <= 128 {
				costs[m+3] += 8
			} else {
				costs[m+3] += 1 + b
			}
			if m == 9 {
				if back[i] != 0 {
					costs[14] += 10
				} else {
					costs[14] += 1 + b
				}
			}
		}
		lo = min(lo, x)
		hi = max(hi, x)
		k := bits.Len32(hi - lo)
		costs[15] = 25 + (i+1)*k
		which := 1
		for m := 2; m <= 15; m++ {
			if costs[m] < costs[which] {
				which = m
			}
		}
		// Every candidate's prefix cost is nondecreasing, including the range.
		if costs[which] > maxBits {
			break
		}
		n, mode, nbits = i+1, which, costs[which]
		base, width = lo, k
	}
	b := writer{data: make([]byte, 2, 2+(nbits+7)/8)}
	binary.BigEndian.PutUint16(b.data, uint16(mode<<12|n))
	if mode == 15 {
		b.put(base, 20)
		b.put(uint32(width), 5)
	}
	for i, x := range ids[:n] {
		switch {
		case mode == 1:
			b.put(x, 20)
		case mode <= 7:
			k := 4 + 2*mode
			if x < 1<<k {
				b.put(x, k+1)
			} else {
				b.put(1<<20|x, 21)
			}
		case mode == 15:
			b.put(x-base, width)
		default:
			if mode >= 11 {
				k := distBits(mode)
				if d := back[i]; d != 0 && int(d) <= 1<<k {
					b.put(uint32(d-1), 1+k)
					continue
				}
				b.put(1, 1)
			}
			code, k := mixed(x, tail[mode])
			b.put(code, k)
		}
	}
	if b.n > 0 {
		b.data = append(b.data, byte(b.acc<<(8-b.n)))
	}
	return b.data, n, nil
}

type writer struct {
	data []byte
	acc  uint32
	n    int
}

func (b *writer) put(x uint32, k int) {
	b.acc = b.acc<<k | x
	b.n += k
	for b.n >= 8 {
		b.n -= 8
		b.data = append(b.data, byte(b.acc>>b.n))
	}
}

type reader struct {
	data []byte
	acc  uint32
	n    int
	bad  bool
}

func (b *reader) get(k int) uint32 {
	for b.n < k {
		if len(b.data) == 0 {
			b.bad = true
			return 0
		}
		b.acc = b.acc<<8 | uint32(b.data[0])
		b.data = b.data[1:]
		b.n += 8
	}
	b.n -= k
	return b.acc >> b.n & ((1 << k) - 1)
}
func (b *reader) mixed(k int) uint32 {
	switch b.get(2) {
	case 0:
		return b.get(10)
	case 1:
		x := b.get(14)
		if x < 1<<10 {
			b.bad = true
		}
		return x
	case 2:
		x := b.get(18)
		if x < 1<<14 {
			b.bad = true
		}
		return x
	default:
		if b.get(1) == 0 {
			return baseCount - 1 - b.get(k)
		}
		x := b.get(20)
		if x < 1<<18 || x >= baseCount-(1<<k) {
			b.bad = true
		}
		return x
	}
}

// Decode checks one whole packet, including zero tail bits. Any external
// sequencing, vocabulary agreement and integrity checks belong to the caller.
func Decode(blob []byte) ([]uint32, error) {
	if len(blob) == 0 {
		return nil, nil
	}
	if len(blob) < 2 || len(blob) > maxBytes {
		return nil, errSize
	}
	mode, n := int(blob[0]>>4), int(binary.BigEndian.Uint16(blob)&maxCount)
	if n == 0 {
		return nil, errSize
	}
	body := blob[2:]
	if mode == 0 {
		if len(body) != (n+7)/8*million.Size {
			return nil, errSize
		}
		out := make([]uint32, 0, n)
		for len(body) > 0 {
			w, err := million.Unpack(body[:million.Size])
			if err != nil {
				return nil, err
			}
			for _, x := range w {
				if len(out) < n {
					out = append(out, uint32(x))
				} else if x != 0 {
					return nil, errCode
				}
			}
			body = body[million.Size:]
		}
		return out, nil
	}
	b := reader{data: body}
	var base, high uint32
	low := uint32(baseCount)
	k := 0
	if mode == 15 {
		base = b.get(20)
		k = int(b.get(5))
		if b.bad || base >= baseCount || k > 20 || len(body) != (25+k*n+7)/8 {
			return nil, errCode
		}
	} else if 8*n > len(body)*8 {
		return nil, errSize
	}
	out := make([]uint32, n)
	for i := range out {
		var x uint32
		switch {
		case mode == 1:
			x = b.get(20)
		case mode <= 7:
			width := 4 + 2*mode
			if b.get(1) == 0 {
				x = b.get(width)
			} else {
				x = b.get(20)
				if x < 1<<width {
					return nil, errCode
				}
			}
		case mode == 15:
			x = base + b.get(k)
			low = min(low, x)
			high = max(high, x)
		default:
			if mode >= 11 && b.get(1) == 0 {
				d := 1 + int(b.get(distBits(mode)))
				if d > i {
					return nil, errCode
				}
				x = out[i-d]
			} else {
				x = b.mixed(tail[mode])
			}
		}
		if b.bad {
			return nil, errCode
		}
		if x >= baseCount {
			return nil, errID
		}
		out[i] = x
	}
	if mode == 15 && (low != base || bits.Len32(high-low) != k) {
		return nil, errCode
	}
	if len(b.data) != 0 || b.acc&((1<<b.n)-1) != 0 {
		return nil, errCode
	}
	return out, nil
}
