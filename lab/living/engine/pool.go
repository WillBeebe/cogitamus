package engine

import (
	"errors"
	"slices"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/decision"
	"github.com/WillBeebe/cogitamus/lab/living/poolwire"
)

const (
	PoolFixed uint8 = iota
	PoolPacked
	PoolEqual
	PoolShared
	PoolSharedGated
	PoolEqualGated
	PoolBlind
	PoolSlots = 200000
	escape    = Million - 1 - PoolSlots
)

var domains = [...]string{"dialogue", "routing", "captions", "audio", "noise", "video", "motion", "still"}

type PoolStats struct{ Occupied, Peak, Admitted, Evicted, Reused, Updates, Skipped int }

// Pool is one end of one ordered stream. Start a fresh pair on reset.
// Tags check synchronization only. The transport authenticates payloads.
type Pool struct {
	profile  uint8
	seq, tag uint32
	clock    uint64
	table    []Entry
	owner    []uint8
	experts  [8]Vocab
	stats    [8]PoolStats
	recent   [8][]uint32
}

func NewPool(profile uint8) (*Pool, error) {
	if profile > PoolBlind {
		return nil, errors.New("unknown pool profile")
	}
	p := &Pool{profile: profile}
	if profile < PoolEqual {
		return p, nil
	}
	p.table = make([]Entry, PoolSlots)
	p.owner = make([]uint8, PoolSlots)
	// The frozen packet.tokens from lab/base/lesson.json seed independent
	// adaptive forecasts. Only an entry's owner receives its retirement label.
	m, err := base.Decode([]uint16{529, 1, 4, 695, 117, 980, 26})
	if err != nil {
		return nil, err
	}
	for i := range p.experts {
		v := &p.experts[i]
		if profile != PoolBlind {
			v.mind = m.Adapt()
		}
		v.refresh()
		if profile >= PoolSharedGated {
			p.recent[i] = make([]uint32, 16384)
		}
	}
	return p, nil
}

func (p *Pool) Tag() uint32 { return p.tag }
func (p *Pool) Stats() map[string]PoolStats {
	out := make(map[string]PoolStats, len(domains))
	for i, k := range domains {
		out[k] = p.stats[i]
	}
	return out
}

func (p *Pool) bucket(d uint8, h uint32) int {
	sets, offset := PoolSlots/ways, 0
	if p.profile == PoolEqual || p.profile == PoolEqualGated {
		sets /= len(domains)
		offset = int(d) * sets
	}
	// Multiply-high maps the whole 32-bit space to a non-power-of-two set count.
	h = (h ^ ((uint32(d) + 1) * 0x9e3779b9)) * 0x7feb352d
	return (offset + int(uint64(h)*uint64(sets)>>32)) * ways
}

func (p *Pool) findPhrase(d uint8, seq []uint32, c int) int {
	start := p.bucket(d, hash(seq))
	for j := start; j < start+ways; j++ {
		if p.owner[j] == d && same(&p.table[j], seq, c) {
			return j
		}
	}
	return -1
}

// Only the phrase representation reserves high IDs. A raw value in that
// interval uses an escape and a low offset. Phrases expand once, to raw IDs.
func (p *Pool) compress(d uint8, in []uint32) []uint32 {
	n := len(in)
	cost := make([]int, n+1)
	choices := make([]int, n)
	for i := n - 1; i >= 0; i-- {
		cost[i] = 1 + cost[i+1]
		if in[i] >= escape {
			cost[i]++
		}
		for c, k := range widths {
			if i+k > n {
				break
			}
			if cost[i+k]+1 > cost[i] {
				continue
			}
			if j := p.findPhrase(d, in[i:i+k], c); j >= 0 {
				cost[i] = cost[i+k] + 1
				choices[i] = j + 1
			}
		}
	}
	ids := make([]uint32, 0, cost[0])
	for i := 0; i < n; {
		if j := choices[i] - 1; j >= 0 {
			ids = append(ids, Million-1-uint32(j))
			i += widths[p.table[j].class]
		} else {
			x := in[i]
			if x >= escape {
				ids = append(ids, escape)
				x -= escape
			}
			ids = append(ids, x)
			i++
		}
	}
	return ids
}

func (p *Pool) expand(d uint8, ids []uint32) ([]uint32, []int, error) {
	var refs []int
	plain := make([]uint32, 0, len(ids))
	for i := 0; i < len(ids); i++ {
		x := ids[i]
		switch {
		case x < escape:
			plain = append(plain, x)
		case x == escape:
			i++
			if i >= len(ids) || ids[i] >= Million-escape {
				return nil, nil, errors.New("bad literal escape")
			}
			plain = append(plain, escape+ids[i])
		default:
			if x >= Million {
				return nil, nil, errors.New("invalid phrase ID")
			}
			j := int(Million - 1 - x)
			e := &p.table[j]
			if !e.used || p.owner[j] != d {
				return nil, nil, errors.New("foreign or empty slot")
			}
			refs = append(refs, j)
			plain = append(plain, e.seq[:widths[e.class]]...)
		}
		if len(plain) > 1152 {
			return nil, nil, errors.New("oversized expansion")
		}
	}
	if len(plain)%8 != 0 {
		return nil, nil, errors.New("partial source word")
	}
	return plain, refs, nil
}

// Offer is read-only. The direct encoding is always a candidate. It wins
// ties, including cases where escaping high media values costs too much.
func (p *Pool) Offer(kind string, plain []uint32) ([]byte, error) {
	d := slices.Index(domains[:], kind)
	if d < 0 {
		return nil, errors.New("unknown source")
	}
	h := poolwire.Header{Domain: uint8(d), Sequence: p.seq, State: p.tag, Profile: p.profile}
	direct, err := poolwire.Pack(h, plain)
	if err != nil || p.profile < PoolEqual {
		return direct, err
	}
	alt := p.compress(h.Domain, plain)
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

func (p *Pool) admit(d uint8, seq []uint32, c int) {
	p.clock++
	h := hash(seq)
	if recent := p.recent[d]; recent != nil {
		// A tiny direct-mapped fingerprint table estimates recurrence. Explore
		// one hash class in 64 on first sight. Collisions can change admission
		// but cannot change a decoded ID, which requires a full phrase match.
		idx := h & uint32(len(recent)-1)
		prev := recent[idx]
		recent[idx] = h
		if h != prev && h>>26 != 0 {
			p.stats[d].Skipped++
			return
		}
	}
	pos := p.bucket(d, h)
	j := -1
	var low, old uint64
	for i := pos; i < pos+ways; i++ {
		e := &p.table[i]
		if !e.used {
			j = i
			break
		}
		if p.owner[i] == d && same(e, seq, c) {
			return
		}
		v := &p.experts[p.owner[i]]
		v.clock = p.clock
		score, age := v.priority(e), p.clock-e.last
		if j < 0 || decision.Prefer(low, score, age, old) {
			low, old, j = score, age, i
		}
	}
	e := &p.table[j]
	if e.used {
		victim := p.owner[j]
		st, v := &p.stats[victim], &p.experts[victim]
		st.Occupied--
		st.Evicted++
		if v.mind != nil {
			v.Stats.Updates++
			st.Updates++
			if err := v.mind.Observe(labels[e.class], st.Updates, e.hits > 0); err != nil {
				panic(err)
			}
		}
	}
	*e = Entry{used: true, last: p.clock, class: uint8(c)}
	copy(e.seq[:], seq)
	p.owner[j] = d
	st := &p.stats[d]
	st.Admitted++
	st.Occupied++
	st.Peak = max(st.Peak, st.Occupied)
	p.tag = (p.tag ^ uint32(j) ^ h) * 16777619
}

// Accept requires a verified frame. Validate before mutation, credit only
// actually transmitted references, then learn from the expanded observation.
func (p *Pool) Accept(payload []byte) (string, []uint32, error) {
	h, ids, err := poolwire.Unpack(payload)
	if err != nil {
		return "", nil, err
	}
	if h.Sequence != p.seq || h.Profile != p.profile || h.State != p.tag || p.seq == ^uint32(0) {
		return "", nil, errors.New("pool sequence, profile or tag mismatch")
	}
	d := h.Domain
	plain := ids
	var refs []int
	if h.Phrases {
		plain, refs, err = p.expand(d, ids)
		if err != nil {
			return "", nil, err
		}
	}
	if p.profile >= PoolEqual {
		for _, j := range refs {
			e := &p.table[j]
			p.clock++
			e.last = p.clock
			if e.hits < 65535 {
				e.hits++
			}
			p.stats[d].Reused++
		}
		for i := range plain {
			for c, k := range widths {
				if i+k > len(plain) {
					break
				}
				p.admit(d, plain[i:i+k], c)
			}
		}
		for i := range p.experts {
			v := &p.experts[i]
			if v.Stats.Updates > 0 {
				v.refresh()
			}
		}
	}
	p.tag = (p.tag ^ hash(plain) ^ uint32(d)) * 16777619
	p.seq++
	return domains[d], plain, nil
}
