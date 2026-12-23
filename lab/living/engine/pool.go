package engine

import (
	"errors"
	"slices"

	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/cogitamus/lab/living/poolwire"
)

const (
	PoolFixed       = codec.ProfileFixed
	PoolPacked      = codec.ProfilePacked
	PoolEqual       = codec.ProfileEqual
	PoolShared      = codec.ProfileShared
	PoolSharedGated = codec.ProfileSharedGated
	PoolEqualGated  = codec.ProfileEqualGated
	PoolBlind       = codec.ProfileBlind
	PoolSlots       = codec.PoolSlots
	escape          = codec.EscapeID
)

var domains = codec.DefaultDomainNames

type PoolStats struct{ Occupied, Peak, Admitted, Evicted, Reused, Updates, Skipped int }

// Pool is one end of one ordered stream backed by the shared production
// base/codec.Pool implementation. Start a fresh pair on reset. Tags check
// synchronization only; the transport authenticates payloads.
type Pool struct {
	inner   *codec.Pool
	profile uint8
	seq     uint32
}

func NewPool(profile uint8) (*Pool, error) {
	inner, err := codec.NewPool(profile)
	if err != nil {
		return nil, err
	}
	return &Pool{inner: inner, profile: profile}, nil
}

func (p *Pool) Tag() uint32 { return p.inner.Tag() }

func (p *Pool) Stats() map[string]PoolStats {
	out := make(map[string]PoolStats, len(domains))
	for i, k := range domains {
		st, err := p.inner.DomainStats(uint8(i))
		if err != nil {
			continue
		}
		out[k] = PoolStats{
			Occupied: int(st.Occupied),
			Peak:     int(st.Peak),
			Admitted: int(st.Admits),
			Evicted:  int(st.Evicts),
			Reused:   int(st.Hits),
			Updates:  int(st.Updates),
			Skipped:  int(st.Skipped),
		}
	}
	return out
}

func (p *Pool) compress(d uint8, in []uint32) []uint32 {
	offer, err := p.inner.Offer(d, in, codec.MaxPayloadBytes)
	if err != nil {
		return nil
	}
	if offer.Phrases {
		return offer.WireIDs
	}
	// When plain fits in low8 (<256), base/codec's Offer compares against
	// unescaped 8-bit low8 and may keep direct even when lab/living/packet's
	// 4-tier mixed encoding would save bytes with a phrase. Probe read-only
	// with a non-phrase high literal sentinel (< EscapeID) to force mixed mode
	// comparison and extract the exact pool phrase segmentation.
	if len(in)+2 <= codec.MaxWindowIDs {
		const sentinel uint32 = codec.EscapeID - 1
		probe := make([]uint32, 0, len(in)+1)
		probe = append(probe, sentinel)
		probe = append(probe, in...)
		if po, perr := p.inner.Offer(d, probe, codec.MaxPayloadBytes); perr == nil && po.Phrases && len(po.WireIDs) > 1 && po.WireIDs[0] == sentinel {
			cand := po.WireIDs[1:]
			if expanded, eerr := p.inner.Expand(d, cand); eerr == nil && slices.Equal(expanded, in) {
				return cand
			}
		}
	}
	return offer.WireIDs
}

func (p *Pool) expand(d uint8, ids []uint32) ([]uint32, []int, error) {
	plain, err := p.inner.Expand(d, ids)
	if err != nil {
		return nil, nil, err
	}
	if len(plain)%8 != 0 {
		return nil, nil, errors.New("partial source word")
	}
	return plain, nil, nil
}

// Offer is read-only. The direct encoding is always a candidate. It wins
// ties, including cases where escaping high media values costs too much.
func (p *Pool) Offer(kind string, plain []uint32) ([]byte, error) {
	d := slices.Index(domains[:], kind)
	if d < 0 {
		return nil, errors.New("unknown source")
	}
	h := poolwire.Header{Domain: uint8(d), Sequence: p.seq, State: p.inner.Tag(), Profile: p.profile}
	direct, err := poolwire.Pack(h, plain)
	if err != nil || p.profile < PoolEqual {
		return direct, err
	}
	alt := p.compress(h.Domain, plain)
	if len(alt) == 0 || slices.Equal(alt, plain) {
		return direct, nil
	}
	h.Phrases = true
	payload, err := poolwire.Pack(h, alt)
	if errors.Is(err, poolwire.ErrBudget) {
		return direct, nil
	}
	if err != nil {
		return nil, err
	}
	if len(payload) < len(direct) {
		return payload, nil
	}
	return direct, nil
}

// Accept requires a verified frame. Validate before mutation, credit only
// actually transmitted references, then learn from the expanded observation.
func (p *Pool) Accept(payload []byte) (string, []uint32, error) {
	h, ids, err := poolwire.Unpack(payload)
	if err != nil {
		return "", nil, err
	}
	if h.Sequence != p.seq || h.Profile != p.profile || h.State != p.inner.Tag() || p.seq == ^uint32(0) {
		return "", nil, errors.New("pool sequence, profile or tag mismatch")
	}
	var plain []uint32
	if h.Phrases {
		plain, _, err = p.expand(h.Domain, ids)
		if err != nil {
			return "", nil, err
		}
	} else {
		plain, err = p.inner.Direct(ids)
		if err != nil {
			return "", nil, err
		}
		if len(plain)%8 != 0 {
			return "", nil, errors.New("partial source word")
		}
	}
	if err := p.inner.CommitWindow(h.Domain, ids, plain, h.Phrases); err != nil {
		return "", nil, err
	}
	p.seq++
	return domains[h.Domain], plain, nil
}
