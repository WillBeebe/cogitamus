// Package engine implements a synchronized, causal extension to a frozen
// phrase tokenizer. Slots are assigned only after decoding a complete turn.
package engine

import (
	"errors"
	"math"
	"slices"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/decision"
)

const Million = 1000000
const ways = 4
const longest = 8

var widths = [...]int{2, 3, 4, 6, 8}
var labels = [...]string{"pair", "triple", "four", "six", "eight"}

type Entry struct {
	seq   [longest]uint32
	last  uint64
	hits  uint16
	class uint8
	used  bool
}
type Policy uint8

const (
	Frozen Policy = iota
	LRU
	Score
	Cog
	FIFO
	Selective
	SelectiveBlind
)

type Config struct {
	Slots   int
	Policy  Policy
	Minimum int
	Dynamic bool
}

type Counts struct {
	Admitted, Evicted, Matched, Retained, Saved, Occupied, Updates, Declined uint64
	ByWidth                                                                  [5]uint64
}
type Vocab struct {
	stamp   uint32
	cfg     Config
	table   []Entry
	mask    uint32
	clock   uint64
	mind    *base.Mind
	weights [5]uint64
	seen    []uint64
	Stats   Counts
}

func NewVocab(c Config) (*Vocab, error) {
	if c.Policy > SelectiveBlind || c.Minimum < 1 || c.Minimum > 255 || (c.Slots != 0 && (c.Slots < ways || c.Slots > 65536 || c.Slots&(c.Slots-1) != 0)) || (c.Slots == 0) != (c.Policy == Frozen) {
		return nil, errors.New("invalid vocabulary profile")
	}
	v := &Vocab{cfg: c, table: make([]Entry, c.Slots), mask: uint32(c.Slots/ways) - 1}
	if c.Policy == Cog || c.Policy == Selective {
		v.mind = base.Model{}.Adapt()
	}
	if c.Minimum > 1 {
		v.seen = make([]uint64, 65536)
	}
	v.refresh()
	return v, nil
}

func (v *Vocab) refresh() {
	for c, k := range widths {
		p := .5
		if v.mind != nil {
			p = v.mind.Forecast(labels[c], int(v.Stats.Updates)+1)
		}
		// The initial prediction has no evidence, so the two scoring policies
		// begin with the same priorities. Avoid zero priority for rare lengths.
		v.weights[c] = uint64(math.Round((.002 + p) * 1e6 * float64(k-1)))
	}
}
func hash(seq []uint32) uint32 {
	h := uint32(2166136261)
	for _, x := range seq {
		h = (h ^ x) * 16777619
	}
	h ^= h >> 16
	h *= 0x7feb352d
	return h ^ (h >> 15)
}
func same(e *Entry, seq []uint32, c int) bool {
	if !e.used || int(e.class) != c {
		return false
	}
	for j, x := range seq {
		if e.seq[j] != x {
			return false
		}
	}
	return true
}
func (v *Vocab) find(seq []uint32, c int) int {
	pos := int(hash(seq)&v.mask) * ways
	for i := pos; i < pos+ways; i++ {
		if same(&v.table[i], seq, c) {
			return i
		}
	}
	return -1
}

// Read-only dynamic programming. Existing base IDs cost one each. A live
// phrase may replace two or more and cannot recursively contain live IDs.
func (v *Vocab) Encode(in []uint32) ([]uint32, error) {
	for _, id := range in {
		if id >= uint32(Million-v.cfg.Slots) {
			return nil, errors.New("base ID outside frozen prefix")
		}
	}
	if v.cfg.Policy == Frozen {
		return in, nil
	}
	n := len(in)
	dp := make([]int, n+1)
	out := make([]uint32, n)
	for i := n - 1; i >= 0; i-- {
		dp[i] = 1 + dp[i+1]
		out[i] = in[i]
		for c, k := range widths {
			if i+k > n {
				break
			}
			if dp[i+k]+1 > dp[i] {
				continue
			}
			if idx := v.find(in[i:i+k], c); idx >= 0 {
				out[i] = Million - 1 - uint32(idx)
				dp[i] = 1 + dp[i+k]
			}
		}
	}
	count := 0
	for i := 0; i < n; {
		x := out[i]
		out[count] = x
		count++
		if x < uint32(Million-v.cfg.Slots) {
			i++
		} else {
			i += widths[v.table[Million-1-x].class]
		}
	}
	return out[:count], nil
}

func (v *Vocab) Expand(ids []uint32) ([]uint32, error) {
	out := make([]uint32, 0, len(ids))
	for _, x := range ids {
		if x >= Million {
			return nil, errors.New("reserved glyph")
		}
		if x < uint32(Million-v.cfg.Slots) {
			out = append(out, x)
			continue
		}
		e := &v.table[Million-1-x]
		if !e.used {
			return nil, errors.New("unassigned live ID")
		}
		out = append(out, e.seq[:widths[e.class]]...)
	}
	return out, nil
}

func (v *Vocab) priority(e *Entry) uint64 {
	age := uint64(v.clock - e.last)
	if v.cfg.Policy == LRU || v.cfg.Policy == FIFO {
		return uint64(e.last)
	}
	// Cap accumulated reuse. A once-popular phrase eventually yields to
	// more recent evidence after a topic change.
	return v.weights[e.class] * (1 + uint64(min(e.hits, 7))) * 32 / (1 + age/200)
}
func (v *Vocab) learn(seq []uint32, c int) {
	v.clock++
	h := hash(seq)
	pos := int(h&v.mask) * ways
	slot := -1
	var low, old uint64
	for j := pos; j < pos+ways; j++ {
		e := &v.table[j]
		if !e.used {
			slot = j
			break
		}
		if same(e, seq, c) {
			return
		}
		score, age := v.priority(e), uint64(v.clock-e.last)
		// Prefer the lower-value resident as the victim. Ties evict the older one.
		if slot < 0 || decision.Prefer(low, score, age, old) {
			slot = j
			low = score
			old = age
		}
	}
	if v.cfg.Minimum > 1 {
		j := (h >> 16) & 65535
		count := uint64(0)
		if uint32(v.seen[j]>>8) == h {
			count = v.seen[j] & 255
		}
		count = min(count+1, 255)
		v.seen[j] = uint64(h)<<8 | count
		if count < uint64(v.cfg.Minimum) {
			return
		}
	}
	e := &v.table[slot]
	if e.used && (v.cfg.Policy == Selective || v.cfg.Policy == SelectiveBlind) {
		// Admit on expected code savings. Treat the incoming phrase as a
		// probationary resident with a horizon proportional to capacity.
		candidate := v.weights[c] * 32 * 200 / uint64(200+v.cfg.Slots/8)
		if decision.Prefer(low, candidate, 0, 1) {
			v.Stats.Declined++
			return
		}
	}
	if e.used {
		// The only label is actual reuse of a retired phrase. There is no
		// lookahead, counterfactual encoder or second pass over the corpus.
		if v.mind != nil {
			v.Stats.Updates++
			if err := v.mind.Observe(labels[e.class], int(v.Stats.Updates), e.hits > 0); err != nil {
				panic(err)
			}
		}
		v.Stats.Evicted++
	} else {
		v.Stats.Occupied++
	}
	*e = Entry{last: v.clock, used: true, class: uint8(c)}
	copy(e.seq[:], seq)
	v.stamp = (v.stamp ^ uint32(slot) ^ h) * 16777619
	v.Stats.Admitted++
}

// Both endpoints execute Observe after a verified whole window, using
// only the transmitted IDs and their decoded base expansions.
func (v *Vocab) Observe(ids, plain []uint32) error {
	decoded, err := v.Expand(ids)
	if err != nil || !slices.Equal(decoded, plain) {
		return errors.New("unverified vocabulary observation")
	}
	v.observe(ids, plain)
	return nil
}

func (v *Vocab) observe(ids, plain []uint32) {
	if v.cfg.Policy == Frozen {
		return
	}
	v.clock++
	for _, x := range ids {
		if x < uint32(Million-v.cfg.Slots) {
			continue
		}
		e := &v.table[Million-1-x]
		if v.cfg.Policy != FIFO {
			v.clock++
			e.last = v.clock
		}
		if e.hits > 0 {
			v.Stats.Retained++
		}
		if e.hits < 65535 {
			e.hits++
		}
		v.Stats.Matched++
		v.Stats.ByWidth[e.class]++
		v.Stats.Saved += uint64(widths[e.class] - 1)
	}
	for i := 0; i < len(plain); i++ {
		for c, k := range widths {
			if i+k > len(plain) {
				break
			}
			v.learn(plain[i:i+k], c)
		}
	}
	v.refresh()
}
func (v *Vocab) Predictions() [5]float64 {
	var out [5]float64
	if v.mind != nil {
		for c := range widths {
			out[c] = v.mind.Forecast(labels[c], int(v.Stats.Updates)+1)
		}
	}
	return out
}
