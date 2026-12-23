// Package poolwire frames one living-vocabulary observation for a Nexum
// payload. The caller verifies transport authenticity, sequence, state,
// domain assignment and the decoded observation's expected shape.
package poolwire

import (
	"bytes"
	"encoding/binary"
	"errors"

	"github.com/WillBeebe/cogitamus/lab/living/packet"
)

const (
	version    = 0x10
	phrases    = 0x08
	headerSize = 10
	blockLimit = 2048
	byteLimit  = 4096
	maxDirect  = 1152
	maxPhrases = 2304
)

// ErrBudget signals that the encoded payload would exceed 4,096 bytes.
// On Pack, try the original direct words without committing phrase updates.
var ErrBudget = errors.New("poolwire: packet exceeds 4096 bytes")

var (
	errHeader = errors.New("poolwire: invalid header")
	errShape  = errors.New("poolwire: invalid ID count")
	errBlock  = errors.New("poolwire: invalid block")
)

// Header uses a three-bit Domain. Profile 0 uses fixed eight-glyph words.
// Profiles 1 through 6 use dynamic coding. Only profiles 2 through 6 may
// carry phrase references. State is a synchronization tag, not authentication.
type Header struct {
	Domain          uint8
	Sequence, State uint32
	Profile         uint8
	Phrases         bool
}

func (h Header) valid() bool {
	return h.Domain < 8 && h.Profile <= 6 && (!h.Phrases || h.Profile >= 2)
}
func (h Header) validLength(n int) bool {
	if h.Phrases {
		return n > 0 && n <= maxPhrases
	}
	return n > 0 && n <= maxDirect && n%8 == 0
}

// Pack serializes version, flags, domain, profile, sequence and state, then
// big-endian uint16 byte lengths followed by complete greedy packet blocks.
func Pack(h Header, ids []uint32) ([]byte, error) {
	if !h.valid() {
		return nil, errHeader
	}
	if !h.validLength(len(ids)) {
		return nil, errShape
	}
	out := make([]byte, headerSize, min(byteLimit, headerSize+16+(len(ids)*5+1)/2))
	out[0] = version | h.Domain
	if h.Phrases {
		out[0] |= phrases
	}
	out[1] = h.Profile
	binary.BigEndian.PutUint32(out[2:6], h.Sequence)
	binary.BigEndian.PutUint32(out[6:10], h.State)
	for len(ids) > 0 {
		block, n, err := packet.Encode(ids, blockLimit, h.Profile != 0)
		if err != nil {
			return nil, err
		}
		if n <= 0 {
			return nil, errBlock
		}
		if len(out)+2+len(block) > byteLimit {
			return nil, ErrBudget
		}
		out = binary.BigEndian.AppendUint16(out, uint16(len(block)))
		out = append(out, block...)
		ids = ids[n:]
	}
	return out, nil
}

// Unpack validates one complete payload. Re-encoding also rejects a
// noncanonical partition or an alternate mode for the same IDs.
func Unpack(data []byte) (Header, []uint32, error) {
	if len(data) > byteLimit {
		return Header{}, nil, ErrBudget
	}
	if len(data) < headerSize || data[0]&0xf0 != version {
		return Header{}, nil, errHeader
	}
	h := Header{Domain: data[0] & 7, Profile: data[1], Sequence: binary.BigEndian.Uint32(data[2:6]), State: binary.BigEndian.Uint32(data[6:10]), Phrases: data[0]&phrases != 0}
	if !h.valid() {
		return Header{}, nil, errHeader
	}
	maxIDs := maxDirect
	if h.Phrases {
		maxIDs = maxPhrases
	}
	ids := make([]uint32, 0, min(len(data), maxIDs))
	for rest := data[headerSize:]; len(rest) > 0; {
		if len(rest) < 2 {
			return Header{}, nil, errBlock
		}
		size := int(binary.BigEndian.Uint16(rest))
		rest = rest[2:]
		if size < 2 || size > blockLimit || size > len(rest) {
			return Header{}, nil, errBlock
		}
		block := rest[:size]
		rest = rest[size:]
		if (block[0]>>4 == 0) != (h.Profile == 0) {
			return Header{}, nil, errBlock
		}
		n := int(binary.BigEndian.Uint16(block) & 0xfff)
		if n == 0 || n > maxIDs-len(ids) {
			return Header{}, nil, errShape
		}
		part, err := packet.Decode(block)
		if err != nil {
			return Header{}, nil, err
		}
		ids = append(ids, part...)
	}
	encoded, err := Pack(h, ids)
	if err != nil {
		return Header{}, nil, err
	}
	if !bytes.Equal(data, encoded) {
		return Header{}, nil, errBlock
	}
	return h, ids, nil
}
