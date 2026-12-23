package codec

import (
	"errors"
	"math/bits"
	"slices"

	"github.com/WillBeebe/fari/wire/million"
)

const (
	// MillionCount is the cardinality of the Fari million-glyph alphabet (0..999999).
	MillionCount = million.Count

	// MaxPacketIDs is the maximum number of IDs carried by a single packet block (12-bit count).
	MaxPacketIDs = 4095

	// MaxBlockBytes is the hard ceiling on a single encoded packet block in bytes.
	MaxBlockBytes = 2048

	// minFixedBlockBytes is the minimum byte size of a 1-ID fixed8 block (2B header + 20B word).
	minFixedBlockBytes = 2 + million.Size

	// minDynamicBlockBytes is the minimum byte size of a 1-ID dynamic block (2B header + 1B low8).
	minDynamicBlockBytes = 3
)

func validateIDs(ids []uint32) error {
	for _, v := range ids {
		if v >= MillionCount {
			return ErrInvalidID
		}
	}
	return nil
}

var (
	ErrInvalidID          = errors.New("codec: token ID out of range")
	ErrInvalidBlock       = errors.New("codec: invalid packet block")
	ErrNonCanonicalPacket = errors.New("codec: non-canonical packet block")
	ErrBudgetTooSmall     = errors.New("codec: packet budget too small")
)

var modeNames = [16]string{
	"fixed8",
	"raw20",
	"low8",
	"low10",
	"low12",
	"low14",
	"low16",
	"low18",
	"mixed12",
	"mixed14",
	"mixed16",
	"repeat128-12",
	"repeat128-14",
	"repeat128-16",
	"repeat512-14",
	"range",
}

var lowModeWidths = [8]int{1: 20, 2: 8, 3: 10, 4: 12, 5: 14, 6: 16, 7: 18}
var tailModeWidths = [16]int{8: 12, 9: 14, 10: 16, 11: 12, 12: 14, 13: 16, 14: 14}

// PacketMode returns the human-readable layout name for an encoded packet block.
func PacketMode(block []byte) string {
	if len(block) < 2 {
		return "bad"
	}
	return modeNames[block[0]>>4]
}

// EncodePacket packs as many leading IDs from ids as fit within budget bytes
// (capped at MaxBlockBytes and MaxPacketIDs). When dynamic is false it always
// uses fixed 8-lane 20-byte million words ("fixed8"); when dynamic is true it
// picks the shortest canonical layout across the 15 dynamic modes.
//
// Policy C (layered): both fixed and dynamic modes validate strictly within the
// budget-bounded candidate prefix — avoiding O(N^2) scans of an unbounded tail
// beyond budget, while returning ErrInvalidID whenever an out-of-range ID falls
// inside the budget rather than silently truncating early. Callers must check
// consumed when encoding streams; atomic whole-window callers should use
// PackEnvelope, Pool.Offer, or Sender.SendWindow.
func EncodePacket(ids []uint32, budget int, dynamic bool) (block []byte, consumed int, err error) {
	if len(ids) == 0 {
		return nil, 0, ErrInvalidBlock
	}
	if budget <= 0 {
		return nil, 0, ErrBudgetTooSmall
	}
	if budget > MaxBlockBytes {
		budget = MaxBlockBytes
	}
	if !dynamic {
		return encodeFixedBlock(ids, budget)
	}
	return fitDynamicBlock(ids, budget)
}

func fitDynamicBlock(ids []uint32, budget int) ([]byte, int, error) {
	if budget < minDynamicBlockBytes {
		return nil, 0, ErrBudgetTooSmall
	}
	limit := min(len(ids), MaxPacketIDs)

	// Exponential search (galloping) bounds scanning and encoding to the
	// fitting prefix instead of scanning up to MaxPacketIDs on every call.
	var best []byte
	bestN := 0
	prevChecked := 0
	probe := 1
	badIdx := -1

	for {
		for i := prevChecked; i < probe; i++ {
			if ids[i] >= MillionCount {
				badIdx = i
				break
			}
		}
		if badIdx >= 0 {
			break
		}
		b, err := encodeDynamicSlice(ids[:probe])
		if err != nil {
			return nil, 0, err
		}
		if len(b) <= budget {
			best = b
			bestN = probe
			prevChecked = probe
			if probe == limit {
				return best, bestN, nil
			}
			probe = min(probe*2, limit)
			continue
		}
		return searchDynamicPrefix(ids, budget, best, bestN, bestN+1, probe-1)
	}

	if badIdx == 0 {
		return nil, 0, ErrInvalidID
	}
	b, err := encodeDynamicSlice(ids[:badIdx])
	if err != nil {
		return nil, 0, err
	}
	if len(b) > budget {
		return searchDynamicPrefix(ids, budget, best, bestN, bestN+1, badIdx-1)
	}
	// Valid prefix ids[:badIdx] fits; if budget still has room for any valid ID
	// at badIdx, reject with ErrInvalidID instead of silently truncating.
	if canFitOneMoreDynamicID(ids[:badIdx], budget) {
		return nil, 0, ErrInvalidID
	}
	return b, badIdx, nil
}

func searchDynamicPrefix(ids []uint32, budget int, best []byte, bestN, lo, hi int) ([]byte, int, error) {
	for lo <= hi {
		mid := lo + (hi-lo)/2
		b, err := encodeDynamicSlice(ids[:mid])
		if err != nil {
			return nil, 0, err
		}
		if len(b) <= budget {
			best = b
			bestN = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if bestN == 0 {
		return nil, 0, ErrBudgetTooSmall
	}
	return best, bestN, nil
}

func canFitOneMoreDynamicID(prefix []uint32, budget int) bool {
	if len(prefix) >= MaxPacketIDs {
		return false
	}
	cand := make([]uint32, len(prefix)+1)
	copy(cand, prefix)
	// Repeating the last ID minimizes lowW, repeat, and range mode sizes.
	last := prefix[len(prefix)-1]
	cand[len(prefix)] = last
	if b, err := encodeDynamicSlice(cand); err == nil && len(b) <= budget {
		return true
	}
	// Value 0 minimizes mixedT literal size when last >= 2^tail.
	if last != 0 {
		cand[len(prefix)] = 0
		if b, err := encodeDynamicSlice(cand); err == nil && len(b) <= budget {
			return true
		}
	}
	return false
}

func encodeFixedBlock(ids []uint32, budget int) ([]byte, int, error) {
	if budget < minFixedBlockBytes {
		return nil, 0, ErrBudgetTooSmall
	}
	wordsCap := (budget - 2) / million.Size
	if wordsCap <= 0 {
		return nil, 0, ErrBudgetTooSmall
	}
	count := min(len(ids), min(MaxPacketIDs, wordsCap*million.Lanes))
	if count == 0 {
		return nil, 0, ErrBudgetTooSmall
	}
	words := (count + million.Lanes - 1) / million.Lanes
	out := make([]byte, 0, 2+words*million.Size)
	out = append(out, byte(count>>8), byte(count))
	for i := 0; i < count; i += million.Lanes {
		var w million.Word
		for lane := 0; lane < million.Lanes && i+lane < count; lane++ {
			v := ids[i+lane]
			if v >= MillionCount {
				return nil, 0, ErrInvalidID
			}
			w[lane] = million.ID(v)
		}
		packed, err := w.Pack()
		if err != nil {
			return nil, 0, err
		}
		out = append(out, packed[:]...)
	}
	if len(out) > budget {
		return nil, 0, ErrBudgetTooSmall
	}
	return out, count, nil
}

func encodeDynamicSlice(ids []uint32) ([]byte, error) {
	n := len(ids)
	if n == 0 || n > MaxPacketIDs {
		return nil, ErrInvalidBlock
	}
	var maxVal uint32
	for _, v := range ids {
		if v >= MillionCount {
			return nil, ErrInvalidID
		}
		if v > maxVal {
			maxVal = v
		}
	}

	var best []byte
	consider := func(cand []byte) {
		if len(cand) > 0 && (len(best) == 0 || len(cand) < len(best)) {
			best = cand
		}
	}

	// Modes 1..7: raw20 and low8..low18 (only eligible widths >= bits needed).
	for mode := uint8(2); mode <= 7; mode++ {
		w := lowModeWidths[mode]
		if maxVal < uint32(1<<w) {
			consider(packLow(ids, mode, w))
			break
		}
	}
	consider(packLow(ids, 1, 20))

	// Modes 8..10: mixed12, mixed14, mixed16.
	for mode := uint8(8); mode <= 10; mode++ {
		consider(packMixed(ids, mode))
	}

	// Modes 11..14: repeat128-12/14/16, repeat512-14.
	for mode := uint8(11); mode <= 14; mode++ {
		consider(packRepeat(ids, mode))
	}

	// Mode 15: range.
	consider(packRange(ids))

	if len(best) == 0 {
		return nil, ErrInvalidBlock
	}
	return best, nil
}

func headerBytes(mode uint8, n int, payloadBytes int) []byte {
	out := make([]byte, 2, 2+payloadBytes)
	out[0] = (mode << 4) | byte(n>>8)
	out[1] = byte(n)
	return out
}

func packLow(ids []uint32, mode uint8, width int) []byte {
	out := headerBytes(mode, len(ids), (len(ids)*width+7)/8)
	var bw bitWriter
	for _, v := range ids {
		bw.write(v, width)
	}
	return bw.finish(out)
}

func packMixed(ids []uint32, mode uint8) []byte {
	tail := tailModeWidths[mode]
	threshold := uint32(1 << tail)
	out := headerBytes(mode, len(ids), (len(ids)*21+7)/8)
	var bw bitWriter
	for _, v := range ids {
		if v < threshold {
			bw.write(0, 1)
			bw.write(v, tail)
		} else {
			bw.write(1, 1)
			bw.write(v, 20)
		}
	}
	return bw.finish(out)
}

func packRepeat(ids []uint32, mode uint8) []byte {
	tail := tailModeWidths[mode]
	threshold := uint32(1 << tail)
	distBits, maxDist := 7, 128
	if mode == 14 {
		distBits, maxDist = 9, 512
	}
	var seen [4096]uint16
	out := headerBytes(mode, len(ids), (len(ids)*22+7)/8)
	var bw bitWriter
	for i, v := range ids {
		slot := (v * 2654435761) >> 20
		prev := int(seen[slot])
		seen[slot] = uint16(i + 1)
		if prev > 0 {
			if dist := i + 1 - prev; dist >= 1 && dist <= maxDist && ids[prev-1] == v {
				bw.write(1, 1)
				bw.write(uint32(dist-1), distBits)
				continue
			}
		}
		bw.write(0, 1)
		if v < threshold {
			bw.write(0, 1)
			bw.write(v, tail)
		} else {
			bw.write(1, 1)
			bw.write(v, 20)
		}
	}
	return bw.finish(out)
}

func packRange(ids []uint32) []byte {
	low, high := ids[0], ids[0]
	for _, v := range ids[1:] {
		if v < low {
			low = v
		}
		if v > high {
			high = v
		}
	}
	width := bits.Len32(high - low)
	out := headerBytes(15, len(ids), (25+len(ids)*width+7)/8)
	var bw bitWriter
	bw.write(low, 20)
	bw.write(uint32(width), 5)
	for _, v := range ids {
		if width > 0 {
			bw.write(v-low, width)
		}
	}
	return bw.finish(out)
}

// DecodePacket decodes and canonically validates a packet block previously
// produced by EncodePacket. It rejects invalid bounds, non-zero tail bits,
// non-zero unused fixed8 padding lanes, and non-canonical mode encodings.
func DecodePacket(block []byte) ([]uint32, error) {
	if len(block) < 2 || len(block) > MaxBlockBytes {
		return nil, ErrInvalidBlock
	}
	mode := block[0] >> 4
	n := (int(block[0]&0x0f) << 8) | int(block[1])
	if n <= 0 || n > MaxPacketIDs {
		return nil, ErrInvalidBlock
	}
	body := block[2:]

	if mode == 0 {
		words := (n + million.Lanes - 1) / million.Lanes
		if len(body) != words*million.Size {
			return nil, ErrInvalidBlock
		}
		out := make([]uint32, 0, n)
		for wIdx := 0; wIdx < words; wIdx++ {
			w, err := million.Unpack(body[wIdx*million.Size : (wIdx+1)*million.Size])
			if err != nil {
				return nil, ErrInvalidBlock
			}
			for lane := 0; lane < million.Lanes; lane++ {
				val := uint32(w[lane])
				if val >= MillionCount {
					return nil, ErrInvalidID
				}
				if len(out) < n {
					out = append(out, val)
				} else if val != 0 {
					return nil, ErrNonCanonicalPacket
				}
			}
		}
		return out, nil
	}

	out := make([]uint32, 0, n)
	br := bitReader{data: body}

	switch {
	case mode <= 7:
		width := lowModeWidths[mode]
		if len(body) != (n*width+7)/8 {
			return nil, ErrInvalidBlock
		}
		for range n {
			v, ok := br.read(width)
			if !ok || v >= MillionCount {
				return nil, ErrInvalidBlock
			}
			out = append(out, v)
		}
	case mode <= 10:
		tail := tailModeWidths[mode]
		threshold := uint32(1 << tail)
		for range n {
			tag, ok := br.read(1)
			if !ok {
				return nil, ErrInvalidBlock
			}
			width := tail
			if tag == 1 {
				width = 20
			}
			v, ok := br.read(width)
			if !ok || v >= MillionCount {
				return nil, ErrInvalidBlock
			}
			if tag == 1 && v < threshold {
				return nil, ErrNonCanonicalPacket
			}
			out = append(out, v)
		}
	case mode <= 14:
		tail := tailModeWidths[mode]
		threshold := uint32(1 << tail)
		distBits := 7
		if mode == 14 {
			distBits = 9
		}
		for i := range n {
			kind, ok := br.read(1)
			if !ok {
				return nil, ErrInvalidBlock
			}
			if kind == 1 {
				d, ok := br.read(distBits)
				dist := int(d) + 1
				if !ok || dist > i {
					return nil, ErrInvalidBlock
				}
				out = append(out, out[i-dist])
				continue
			}
			tag, ok := br.read(1)
			if !ok {
				return nil, ErrInvalidBlock
			}
			width := tail
			if tag == 1 {
				width = 20
			}
			v, ok := br.read(width)
			if !ok || v >= MillionCount {
				return nil, ErrInvalidBlock
			}
			if tag == 1 && v < threshold {
				return nil, ErrNonCanonicalPacket
			}
			out = append(out, v)
		}
	default: // mode == 15 ("range")
		base, ok := br.read(20)
		wBits, ok2 := br.read(5)
		if !ok || !ok2 || base >= MillionCount || wBits > 20 {
			return nil, ErrInvalidBlock
		}
		width := int(wBits)
		if len(body) != (25+n*width+7)/8 {
			return nil, ErrInvalidBlock
		}
		low, high := uint32(MillionCount), uint32(0)
		for range n {
			var off uint32
			if width > 0 {
				var ok3 bool
				off, ok3 = br.read(width)
				if !ok3 {
					return nil, ErrInvalidBlock
				}
			}
			v := base + off
			if v >= MillionCount {
				return nil, ErrInvalidID
			}
			if v < low {
				low = v
			}
			if v > high {
				high = v
			}
			out = append(out, v)
		}
		if low != base || bits.Len32(high-low) != width {
			return nil, ErrNonCanonicalPacket
		}
	}

	if !br.doneZeroed() {
		return nil, ErrNonCanonicalPacket
	}
	// Canonical dynamic verification: the encoder must reproduce the exact block bytes.
	reencoded, err := encodeDynamicSlice(out)
	if err != nil || !slices.Equal(reencoded, block) {
		return nil, ErrNonCanonicalPacket
	}
	return out, nil
}

type bitWriter struct {
	out []byte
	acc uint64
	n   int
}

func (w *bitWriter) write(v uint32, k int) {
	w.acc = (w.acc << k) | uint64(v&uint32((uint64(1)<<k)-1))
	w.n += k
	for w.n >= 8 {
		w.n -= 8
		w.out = append(w.out, byte(w.acc>>w.n))
		if w.n == 0 {
			w.acc = 0
		} else {
			w.acc &= (uint64(1) << w.n) - 1
		}
	}
}

func (w *bitWriter) finish(dst []byte) []byte {
	dst = append(dst, w.out...)
	if w.n > 0 {
		dst = append(dst, byte(w.acc<<(8-w.n)))
	}
	return dst
}

type bitReader struct {
	data []byte
	acc  uint64
	n    int
}

func (r *bitReader) read(k int) (uint32, bool) {
	for r.n < k {
		if len(r.data) == 0 {
			return 0, false
		}
		r.acc = (r.acc << 8) | uint64(r.data[0])
		r.data = r.data[1:]
		r.n += 8
	}
	r.n -= k
	v := uint32((r.acc >> r.n) & uint64((uint64(1)<<k)-1))
	if r.n == 0 {
		r.acc = 0
	} else {
		r.acc &= (uint64(1) << r.n) - 1
	}
	return v, true
}

func (r *bitReader) doneZeroed() bool {
	if len(r.data) != 0 {
		return false
	}
	if r.n == 0 {
		return true
	}
	return (r.acc & ((uint64(1) << r.n) - 1)) == 0
}
