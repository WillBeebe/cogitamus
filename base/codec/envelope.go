package codec

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"
)

const (
	// DomainCount is the fixed number of independent adaptive domains (0..7).
	DomainCount = 8

	DomainDialogue uint8 = 0
	DomainRouting  uint8 = 1
	DomainCaptions uint8 = 2
	DomainAudio    uint8 = 3
	DomainNoise    uint8 = 4
	DomainVideo    uint8 = 5
	DomainMotion   uint8 = 6
	DomainStill    uint8 = 7

	// Living pool / wire profile identifiers (0..6).
	ProfileFixed       uint8 = 0
	ProfilePacked      uint8 = 1
	ProfileEqual       uint8 = 2
	ProfileShared      uint8 = 3
	ProfileSharedGated uint8 = 4
	ProfileEqualGated  uint8 = 5
	ProfileBlind       uint8 = 6
	MaxProfile         uint8 = ProfileBlind

	// Envelope protocol versions and fixed header byte sizes.
	EnvelopeVersion1 uint8 = 1
	EnvelopeVersion2 uint8 = 2
	HeaderSizeV1           = 10
	HeaderSizeV2           = 60

	// Production framing ceilings aligned with base/channels/inputs.json.
	MaxPayloadBytes = 4096
	MaxWindowIDs    = 1152
	MaxPhraseIDs    = 2304

	// Envelope flag bits.
	FlagPhrases      uint8 = 1 << 0
	FlagHasParentPTS uint8 = 1 << 1
	FlagFragmented   uint8 = 1 << 2
	FlagFragmentEnd  uint8 = 1 << 3

	flagMaskV2 = FlagPhrases | FlagHasParentPTS | FlagFragmented | FlagFragmentEnd
)

// DefaultDomainNames maps Domain 0..7 to canonical domain names matching
// base/channels/config.go without importing base/channels.
var DefaultDomainNames = [DomainCount]string{
	"dialogue",
	"routing",
	"captions",
	"audio",
	"noise",
	"video",
	"motion",
	"still",
}

var profileNames = [MaxProfile + 1]string{
	"fixed",
	"packed",
	"equal",
	"shared",
	"shared-gated",
	"equal-gated",
	"blind",
}

var (
	ErrInvalidEnvelope   = errors.New("codec: invalid envelope")
	ErrEnvelopeTooLarge  = errors.New("codec: envelope exceeds 4096-byte ceiling")
	ErrInvalidProfile    = errors.New("codec: invalid profile")
	ErrInvalidDomain     = errors.New("codec: invalid domain")
	ErrExpansionExceeded = errors.New("codec: decoded expansion exceeds 1152 IDs")
)

// ProfileName returns the canonical name of a profile index (0..6).
func ProfileName(profile uint8) string {
	if int(profile) < len(profileNames) {
		return profileNames[profile]
	}
	return "unknown"
}

// Header carries versioned authenticated framing metadata for v1 (10-byte compat)
// and v2 (60-byte production) envelopes.
type Header struct {
	Version   uint8
	Domain    uint8
	Profile   uint8
	Flags     uint8
	SourceSeq uint64
	StreamSeq uint64
	PTS       int64
	ParentPTS int64
	Epoch     uint64
	Revision  uint32
	StateTag  uint32
	FragGroup uint32
	FragIndex uint16
	FragTotal uint16
}

// Envelope pairs a validated Header with its decoded wire token IDs.
type Envelope struct {
	Header Header
	IDs    []uint32
}

// HeaderBytes returns the wire header length for h.Version, or 0 if invalid.
func (h Header) HeaderBytes() int {
	switch h.Version {
	case EnvelopeVersion1:
		return HeaderSizeV1
	case EnvelopeVersion2:
		return HeaderSizeV2
	default:
		return 0
	}
}

func validateHeader(h Header) error {
	if h.Domain >= DomainCount {
		return ErrInvalidDomain
	}
	if h.Profile > MaxProfile {
		return ErrInvalidProfile
	}
	if !isLiveProfile(h.Profile) && h.Flags&FlagPhrases != 0 {
		return ErrProfileMismatch
	}
	switch h.Version {
	case EnvelopeVersion1:
		if h.Flags&^FlagPhrases != 0 {
			return ErrInvalidEnvelope
		}
		if h.StreamSeq > math.MaxUint32 {
			return ErrInvalidEnvelope
		}
		if h.SourceSeq != 0 || h.PTS != 0 || h.ParentPTS != 0 ||
			h.Epoch != 0 || h.Revision != 0 ||
			h.FragGroup != 0 || h.FragIndex != 0 || h.FragTotal != 0 {
			return ErrInvalidEnvelope
		}
	case EnvelopeVersion2:
		if h.Flags&^flagMaskV2 != 0 {
			return ErrInvalidEnvelope
		}
		if h.Flags&FlagHasParentPTS == 0 && h.ParentPTS != 0 {
			return ErrInvalidEnvelope
		}
		if h.Flags&FlagFragmented == 0 {
			if h.Flags&FlagFragmentEnd != 0 || h.FragIndex != 0 || h.FragTotal > 1 {
				return ErrInvalidEnvelope
			}
		} else {
			if h.FragTotal > 0 && h.FragIndex >= h.FragTotal {
				return ErrInvalidEnvelope
			}
			if h.Flags&FlagFragmentEnd != 0 && h.FragTotal > 0 && h.FragIndex+1 != h.FragTotal {
				return ErrInvalidEnvelope
			}
		}
	default:
		return ErrInvalidEnvelope
	}
	return nil
}

func encodeHeader(dst []byte, h Header) []byte {
	if h.Version == EnvelopeVersion1 {
		b0 := byte(0x10) | (h.Domain & 0x07)
		if h.Flags&FlagPhrases != 0 {
			b0 |= 0x08
		}
		var hdr [HeaderSizeV1]byte
		hdr[0] = b0
		hdr[1] = h.Profile
		binary.BigEndian.PutUint32(hdr[2:6], uint32(h.StreamSeq))
		binary.BigEndian.PutUint32(hdr[6:10], h.StateTag)
		return append(dst, hdr[:]...)
	}

	var hdr [HeaderSizeV2]byte
	hdr[0] = 0x20 | (h.Domain & 0x07)
	hdr[1] = h.Profile
	hdr[2] = h.Flags
	hdr[3] = 0
	binary.BigEndian.PutUint64(hdr[4:12], h.SourceSeq)
	binary.BigEndian.PutUint64(hdr[12:20], h.StreamSeq)
	binary.BigEndian.PutUint64(hdr[20:28], uint64(h.PTS))
	binary.BigEndian.PutUint64(hdr[28:36], uint64(h.ParentPTS))
	binary.BigEndian.PutUint64(hdr[36:44], h.Epoch)
	binary.BigEndian.PutUint32(hdr[44:48], h.Revision)
	binary.BigEndian.PutUint32(hdr[48:52], h.StateTag)
	binary.BigEndian.PutUint32(hdr[52:56], h.FragGroup)
	binary.BigEndian.PutUint16(hdr[56:58], h.FragIndex)
	binary.BigEndian.PutUint16(hdr[58:60], h.FragTotal)
	return append(dst, hdr[:]...)
}

func decodeHeader(raw []byte) (Header, int, error) {
	if len(raw) < HeaderSizeV1 {
		return Header{}, 0, ErrInvalidEnvelope
	}
	ver := raw[0] >> 4
	switch ver {
	case EnvelopeVersion1:
		var flags uint8
		if raw[0]&0x08 != 0 {
			flags |= FlagPhrases
		}
		h := Header{
			Version:   EnvelopeVersion1,
			Domain:    raw[0] & 0x07,
			Profile:   raw[1],
			Flags:     flags,
			StreamSeq: uint64(binary.BigEndian.Uint32(raw[2:6])),
			StateTag:  binary.BigEndian.Uint32(raw[6:10]),
		}
		if err := validateHeader(h); err != nil {
			return Header{}, 0, err
		}
		return h, HeaderSizeV1, nil

	case EnvelopeVersion2:
		if len(raw) < HeaderSizeV2 {
			return Header{}, 0, ErrInvalidEnvelope
		}
		if raw[0]&0x08 != 0 || raw[3] != 0 {
			return Header{}, 0, ErrInvalidEnvelope
		}
		h := Header{
			Version:   EnvelopeVersion2,
			Domain:    raw[0] & 0x07,
			Profile:   raw[1],
			Flags:     raw[2],
			SourceSeq: binary.BigEndian.Uint64(raw[4:12]),
			StreamSeq: binary.BigEndian.Uint64(raw[12:20]),
			PTS:       int64(binary.BigEndian.Uint64(raw[20:28])),
			ParentPTS: int64(binary.BigEndian.Uint64(raw[28:36])),
			Epoch:     binary.BigEndian.Uint64(raw[36:44]),
			Revision:  binary.BigEndian.Uint32(raw[44:48]),
			StateTag:  binary.BigEndian.Uint32(raw[48:52]),
			FragGroup: binary.BigEndian.Uint32(raw[52:56]),
			FragIndex: binary.BigEndian.Uint16(raw[56:58]),
			FragTotal: binary.BigEndian.Uint16(raw[58:60]),
		}
		if err := validateHeader(h); err != nil {
			return Header{}, 0, err
		}
		return h, HeaderSizeV2, nil

	default:
		return Header{}, 0, ErrInvalidEnvelope
	}
}

func maxWireIDsForFlags(flags uint8) int {
	if flags&FlagPhrases != 0 {
		return MaxPhraseIDs
	}
	return MaxWindowIDs
}

// PackEnvelopePrefix packs as many leading ids as fit within budget (clamped to
// MaxPayloadBytes = 4096) into length-prefixed <=2048 B packet blocks behind h.
// It validates strictly within the budget-bounded candidate prefix across both
// fixed and dynamic profiles (never truncating silently before an invalid ID
// while budget still has room, and never scanning past budget). Callers must
// check consumed and never mistake a prefix result for a complete window.
func PackEnvelopePrefix(h Header, ids []uint32, budget int) ([]byte, int, error) {
	if err := validateHeader(h); err != nil {
		return nil, 0, err
	}
	if budget > MaxPayloadBytes {
		return nil, 0, ErrEnvelopeTooLarge
	}
	hdrLen := h.HeaderBytes()
	if budget <= hdrLen {
		return nil, 0, ErrBudgetTooSmall
	}
	maxIDs := maxWireIDsForFlags(h.Flags)
	if len(ids) == 0 || len(ids) > maxIDs {
		return nil, 0, ErrInvalidEnvelope
	}

	dynamic := h.Profile != ProfileFixed
	out := make([]byte, 0, budget)
	out = encodeHeader(out, h)

	consumed := 0
	rem := ids
	for len(rem) > 0 {
		avail := budget - len(out) - 2
		if avail <= 0 {
			break
		}
		blockBudget := min(MaxBlockBytes, avail)
		block, n, err := EncodePacket(rem, blockBudget, dynamic)
		if err != nil {
			if consumed > 0 && errors.Is(err, ErrBudgetTooSmall) {
				break
			}
			return nil, 0, err
		}
		if n == 0 || len(block) > MaxBlockBytes {
			return nil, 0, ErrInvalidEnvelope
		}
		out = binary.BigEndian.AppendUint16(out, uint16(len(block)))
		out = append(out, block...)
		rem = rem[n:]
		consumed += n
	}
	if consumed == 0 {
		return nil, 0, ErrBudgetTooSmall
	}
	if len(out) > MaxPayloadBytes || len(out) > budget {
		return nil, 0, ErrEnvelopeTooLarge
	}
	return out, consumed, nil
}

// PackEnvelope validates the entire input slice up front before encoding and
// packs all of ids into a single canonical v1 or v2 envelope respecting budget
// and the hard 4096-byte payload ceiling. No partial envelope is ever returned.
func PackEnvelope(h Header, ids []uint32, budget int) ([]byte, error) {
	if err := validateHeader(h); err != nil {
		return nil, err
	}
	if budget == 0 {
		budget = MaxPayloadBytes
	}
	if budget > MaxPayloadBytes {
		return nil, ErrEnvelopeTooLarge
	}
	maxIDs := maxWireIDsForFlags(h.Flags)
	if len(ids) == 0 || len(ids) > maxIDs {
		return nil, ErrInvalidEnvelope
	}
	if err := validateIDs(ids); err != nil {
		return nil, err
	}
	if budget <= h.HeaderBytes() {
		return nil, ErrBudgetTooSmall
	}
	payload, consumed, err := PackEnvelopePrefix(h, ids, budget)
	if err != nil {
		return nil, err
	}
	if consumed != len(ids) {
		return nil, ErrBudgetTooSmall
	}
	return payload, nil
}

// UnpackEnvelope parses a v1 or v2 wire payload, enforces the 4096-byte ceiling,
// validates all header bounds, decodes every <=2048-byte block canonically, and
// confirms exact canonical re-packing equivalence.
func UnpackEnvelope(raw []byte) (Envelope, error) {
	if len(raw) > MaxPayloadBytes {
		return Envelope{}, ErrEnvelopeTooLarge
	}
	h, off, err := decodeHeader(raw)
	if err != nil {
		return Envelope{}, err
	}
	maxIDs := maxWireIDsForFlags(h.Flags)
	dynamic := h.Profile != ProfileFixed
	body := raw[off:]
	if len(body) < 4 {
		return Envelope{}, ErrInvalidEnvelope
	}

	var ids []uint32
	for len(body) > 0 {
		if len(body) < 2 {
			return Envelope{}, ErrInvalidEnvelope
		}
		n := int(binary.BigEndian.Uint16(body[:2]))
		body = body[2:]
		if n < 2 || n > MaxBlockBytes || n > len(body) {
			return Envelope{}, ErrInvalidEnvelope
		}
		blk := body[:n]
		if (blk[0]>>4 != 0) != dynamic {
			return Envelope{}, ErrInvalidEnvelope
		}
		part, err := DecodePacket(blk)
		if err != nil {
			return Envelope{}, err
		}
		ids = append(ids, part...)
		if len(ids) > maxIDs {
			return Envelope{}, ErrExpansionExceeded
		}
		body = body[n:]
	}
	if len(ids) == 0 {
		return Envelope{}, ErrInvalidEnvelope
	}
	repack, consumed, err := PackEnvelopePrefix(h, ids, MaxPayloadBytes)
	if err != nil || consumed != len(ids) || !slices.Equal(repack, raw) {
		return Envelope{}, ErrNonCanonicalPacket
	}
	return Envelope{Header: h, IDs: ids}, nil
}
