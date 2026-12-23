package codec

import (
	"errors"
	"math"
	"reflect"
	"slices"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/decision"
)

const (
	// PoolSlots is the fixed 200,000-slot capacity of the living vocabulary pool.
	PoolSlots = 200000

	// PoolWays is the 4-way set-associative bucket width (50,000 sets total).
	PoolWays = 4

	// PoolSets is the total number of 4-way sets in shared profiles.
	PoolSets = PoolSlots / PoolWays // 50,000

	// EqualPoolSets is the per-domain set partition size in equal profiles.
	EqualPoolSets = PoolSets / DomainCount // 6,250

	// RepeatGateSize is the per-domain 16,384-slot fingerprint filter size.
	RepeatGateSize = 16384

	// RepeatGateDivisor admits 1 in 64 unseen hashes for continuous exploration.
	RepeatGateDivisor = 64
	repeatGateShift   = 26 // top 6 bits == 0 with probability 1/64

	// EscapeID separates direct literal IDs (0..799998), escape prefix (799999),
	// and live phrase slots (800000..999999 -> slot = MillionCount-1-id) inside
	// phrase-encoded wire streams (FlagPhrases == 1).
	EscapeID uint32 = MillionCount - 1 - PoolSlots // 799,999
)

// DefaultPhraseWidths enumerates the 5 candidate n-gram lengths tracked by the pool.
var DefaultPhraseWidths = [5]int{2, 3, 4, 6, 8}

// PhraseLabels names each phrase width class for the 8 Base adaptive minds.
var PhraseLabels = [5]string{"pair", "triple", "four", "six", "eight"}

// DefaultLessonTokens is the pinned canonical Base lesson decoded into adaptive minds.
var DefaultLessonTokens = []uint16{529, 1, 4, 695, 117, 980, 26}

var (
	ErrCrossDomainRef = errors.New("codec: cross-domain phrase slot reference forbidden")
	ErrUnknownPhrase  = errors.New("codec: unallocated phrase slot reference")
	ErrInvalidWireSeq = errors.New("codec: malformed escape or empty wire sequence")
	ErrLessonDecode   = errors.New("codec: failed to decode Base lesson tokens")
)

type poolEntry struct {
	seq    [8]uint32
	last   uint64
	hits   uint16
	domain uint8
	class  uint8
	used   bool
}

// PoolStats records deterministic admission, reuse, eviction, adaptation, and skip counters.
type PoolStats struct {
	Occupied uint64
	Peak     uint64
	Hits     uint64
	Direct   uint64
	Admits   uint64
	Updates  uint64
	Evicts   uint64
	Skipped  uint64
	Tag      uint32
}

// OfferResult holds the read-only encoding choice for a single window before
// framing, signing, and durable queueing. Direct strictly wins ties.
type OfferResult struct {
	WireIDs          []uint32
	DirectIDs        []uint32
	Phrases          bool
	DirectPayloadLen int
	PhrasePayloadLen int
}

// PoolOption configures optional Pool initialization parameters.
type PoolOption func(*poolConfig)

type poolConfig struct {
	lessonTokens []uint16
}

// WithLessonTokens overrides the pinned Base lesson tokens decoded into minds.
func WithLessonTokens(tokens []uint16) PoolOption {
	return func(c *poolConfig) {
		c.lessonTokens = slices.Clone(tokens)
	}
}

// Pool implements the deterministic 200,000-slot, 4-way set-associative living
// vocabulary pool across 8 isolated domains and profiles 0..6.
type Pool struct {
	profile      uint8
	entries      []poolEntry
	recent       [DomainCount][]uint32
	minds        [DomainCount]*base.Mind
	weights      [DomainCount][5]uint64
	stats        [DomainCount]PoolStats
	peakOccupied uint64
	clock        uint64
	tag          uint32
	seq          uint64
}

// NewPool constructs a clean empty Pool for profile (0..6). Both sender and
// receiver instantiate separate independent Pool instances with zero shared state.
func NewPool(profile uint8, opts ...PoolOption) (*Pool, error) {
	if profile > MaxProfile {
		return nil, ErrInvalidProfile
	}
	cfg := poolConfig{
		lessonTokens: slices.Clone(DefaultLessonTokens),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	p := &Pool{
		profile: profile,
		tag:     2166136261,
	}
	if !isLiveProfile(profile) {
		return p, nil
	}

	var model base.Model
	usesMinds := profile != ProfileBlind
	if usesMinds {
		var err error
		model, err = base.Decode(cfg.lessonTokens)
		if err != nil {
			return nil, errors.Join(ErrLessonDecode, err)
		}
	}

	p.entries = make([]poolEntry, PoolSlots)
	if usesRepeatGate(profile) {
		for d := range DomainCount {
			p.recent[d] = make([]uint32, RepeatGateSize)
		}
	}
	for d := range DomainCount {
		if usesMinds {
			p.minds[d] = model.Adapt()
		}
		p.refreshWeights(uint8(d))
	}
	return p, nil
}

func isLiveProfile(profile uint8) bool {
	return profile >= ProfileEqual
}

func isSharedProfile(profile uint8) bool {
	return profile == ProfileShared || profile == ProfileSharedGated || profile == ProfileBlind
}

func usesRepeatGate(profile uint8) bool {
	return profile >= ProfileSharedGated
}

// Profile returns the pool's configured profile index (0..6).
func (p *Pool) Profile() uint8 { return p.profile }

// Tag returns the rolling vocabulary consistency checksum (not authentication).
func (p *Pool) Tag() uint32 { return p.tag }

// Seq returns the number of committed windows processed by this pool.
func (p *Pool) Seq() uint64 { return p.seq }

// Stats returns aggregate statistics across all 8 domains plus the rolling tag.
func (p *Pool) Stats() PoolStats {
	var total PoolStats
	for d := range DomainCount {
		s := p.stats[d]
		total.Occupied += s.Occupied
		total.Hits += s.Hits
		total.Direct += s.Direct
		total.Admits += s.Admits
		total.Updates += s.Updates
		total.Evicts += s.Evicts
		total.Skipped += s.Skipped
	}
	total.Peak = p.peakOccupied
	total.Tag = p.tag
	return total
}

// DomainStats returns statistics for a single domain (0..7).
func (p *Pool) DomainStats(domain uint8) (PoolStats, error) {
	if domain >= DomainCount {
		return PoolStats{}, ErrInvalidDomain
	}
	s := p.stats[domain]
	s.Tag = p.tag
	return s, nil
}

// Forecasts returns the current 5 phrase-class reuse probability forecasts for domain.
func (p *Pool) Forecasts(domain uint8) ([5]float64, error) {
	if domain >= DomainCount {
		return [5]float64{}, ErrInvalidDomain
	}
	var out [5]float64
	if p.minds[domain] == nil {
		for c := range 5 {
			out[c] = 0.5
		}
		return out, nil
	}
	turn := int(p.stats[domain].Updates) + 1
	for c, label := range PhraseLabels {
		out[c] = p.minds[domain].Forecast(label, turn)
	}
	return out, nil
}

// Reliance returns the domain adaptive mind's current weight on the inherited
// predictor (1.0 when minds are disabled).
func (p *Pool) Reliance(domain uint8) (float64, error) {
	if domain >= DomainCount {
		return 0, ErrInvalidDomain
	}
	if p.minds[domain] == nil {
		return 1, nil
	}
	return p.minds[domain].Reliance(), nil
}

// MemoryBytes returns the exact backing array footprint of the pool in bytes.
func (p *Pool) MemoryBytes() int64 {
	entrySize := int64(reflect.TypeOf(poolEntry{}).Size())
	total := int64(len(p.entries)) * entrySize
	for d := range DomainCount {
		total += int64(len(p.recent[d])) * 4
	}
	return total
}

func (p *Pool) refreshWeights(domain uint8) {
	m := p.minds[domain]
	turn := int(p.stats[domain].Updates) + 1
	for c, w := range DefaultPhraseWidths {
		forecast := 0.5
		if m != nil {
			f := m.Forecast(PhraseLabels[c], turn)
			if f > 0 {
				forecast = f
			} else {
				forecast = 0
			}
		}
		p.weights[domain][c] = uint64(math.Round((0.002 + forecast) * 1e6 * float64(w-1)))
	}
}

// Direct validates a direct-encoded plain window (0 < len <= MaxWindowIDs,
// all IDs in 0..999999) and returns an unescaped clone. Direct mode carries no
// temporary phrase IDs and therefore requires no EscapeID escaping.
func (p *Pool) Direct(plain []uint32) ([]uint32, error) {
	if len(plain) == 0 || len(plain) > MaxWindowIDs {
		return nil, ErrInvalidWireSeq
	}
	out := make([]uint32, len(plain))
	for i, id := range plain {
		if id >= MillionCount {
			return nil, ErrInvalidID
		}
		out[i] = id
	}
	return out, nil
}

// Offer validates the entire plain window up front and encodes it read-only
// against budget (0 defaults to MaxPayloadBytes) using both direct IDs (no
// escaping) and, when live, dynamic Viterbi phrase substitution (FlagPhrases == 1,
// escaping uncached literals >= EscapeID). Direct strictly wins exact byte ties.
// Pool state is never mutated by Offer.
func (p *Pool) Offer(domain uint8, plain []uint32, budget int) (OfferResult, error) {
	if domain >= DomainCount {
		return OfferResult{}, ErrInvalidDomain
	}
	directIDs, err := p.Direct(plain)
	if err != nil {
		return OfferResult{}, err
	}
	if budget == 0 {
		budget = MaxPayloadBytes
	}
	if budget <= HeaderSizeV2 || budget > MaxPayloadBytes {
		return OfferResult{}, ErrBudgetTooSmall
	}
	directLen, err := p.measureWireBytes(domain, false, directIDs, budget)
	if err != nil {
		return OfferResult{}, err
	}
	res := OfferResult{
		WireIDs:          directIDs,
		DirectIDs:        directIDs,
		Phrases:          false,
		DirectPayloadLen: directLen,
	}
	if !isLiveProfile(p.profile) {
		return res, nil
	}

	phraseIDs := p.compress(domain, plain)
	if len(phraseIDs) > MaxPhraseIDs {
		return res, nil
	}
	phraseLen, err := p.measureWireBytes(domain, true, phraseIDs, budget)
	if err != nil {
		return res, nil
	}
	res.PhrasePayloadLen = phraseLen
	// Direct wins ties strictly: phrases must be strictly smaller in wire bytes.
	if phraseLen < directLen {
		res.WireIDs = phraseIDs
		res.Phrases = true
	}
	return res, nil
}

func (p *Pool) measureWireBytes(domain uint8, phrases bool, wireIDs []uint32, budget int) (int, error) {
	hdr := Header{
		Version: EnvelopeVersion2,
		Domain:  domain,
		Profile: p.profile,
	}
	if phrases {
		hdr.Flags |= FlagPhrases
	}
	total := 0
	rem := wireIDs
	fragIdx := uint16(0)
	for len(rem) > 0 {
		stepHdr := hdr
		if fragIdx > 0 {
			stepHdr.Flags |= FlagFragmented
			stepHdr.FragIndex = fragIdx
		}
		pkt, consumed, err := PackEnvelopePrefix(stepHdr, rem, budget)
		if err != nil {
			return 0, err
		}
		total += len(pkt)
		rem = rem[consumed:]
		fragIdx++
	}
	return total, nil
}

// compress performs read-only Viterbi/DP segmentation over DefaultPhraseWidths
// matching strictly same-domain active phrase slots. Only phrase mode reserves
// IDs >= EscapeID: raw values >= EscapeID emit [EscapeID, x - EscapeID], and
// phrase slot j emits MillionCount - 1 - j.
func (p *Pool) compress(domain uint8, plain []uint32) []uint32 {
	n := len(plain)
	cost := make([]int, n+1)
	choices := make([]int, n)
	for i := n - 1; i >= 0; i-- {
		cost[i] = 1 + cost[i+1]
		if plain[i] >= EscapeID {
			cost[i]++
		}
		for c, w := range DefaultPhraseWidths {
			if i+w > n {
				break
			}
			if cost[i+w]+1 > cost[i] {
				continue
			}
			if slot, ok := p.findSlot(domain, plain[i:i+w], c); ok {
				cost[i] = cost[i+w] + 1
				choices[i] = slot + 1
			}
		}
	}

	out := make([]uint32, 0, cost[0])
	for i := 0; i < n; {
		if slot := choices[i] - 1; slot >= 0 {
			out = append(out, MillionCount-1-uint32(slot))
			i += DefaultPhraseWidths[p.entries[slot].class]
			continue
		}
		x := plain[i]
		if x >= EscapeID {
			out = append(out, EscapeID, x-EscapeID)
		} else {
			out = append(out, x)
		}
		i++
	}
	return out
}

func (p *Pool) findSlot(domain uint8, seq []uint32, class int) (int, bool) {
	h := hashPhrase(seq)
	baseIdx := p.bucketBase(domain, h)
	for way := range PoolWays {
		idx := baseIdx + way
		e := &p.entries[idx]
		if e.used && e.domain == domain && int(e.class) == class && slices.Equal(e.seq[:len(seq)], seq) {
			return idx, true
		}
	}
	return 0, false
}

// Expand deterministically resolves a phrase-encoded (FlagPhrases == 1) wireIDs
// stream into plain token IDs WITHOUT mutating pool state. It rejects empty
// sequences, out-of-range IDs, malformed escapes, cross-domain references,
// unallocated slots, and >1152 expansions.
func (p *Pool) Expand(domain uint8, wireIDs []uint32) ([]uint32, error) {
	plain, _, err := p.expandWithRefs(domain, wireIDs)
	return plain, err
}

func (p *Pool) expandWithRefs(domain uint8, wireIDs []uint32) ([]uint32, []int, error) {
	if domain >= DomainCount {
		return nil, nil, ErrInvalidDomain
	}
	if !isLiveProfile(p.profile) {
		return nil, nil, ErrUnknownPhrase
	}
	if len(wireIDs) == 0 || len(wireIDs) > MaxPhraseIDs {
		return nil, nil, ErrInvalidWireSeq
	}

	var refs []int
	out := make([]uint32, 0, min(len(wireIDs), MaxWindowIDs))
	for i := 0; i < len(wireIDs); i++ {
		id := wireIDs[i]
		if id >= MillionCount {
			return nil, nil, ErrInvalidID
		}
		if id < EscapeID {
			out = append(out, id)
			if len(out) > MaxWindowIDs {
				return nil, nil, ErrExpansionExceeded
			}
			continue
		}
		if id == EscapeID {
			if i+1 >= len(wireIDs) {
				return nil, nil, ErrInvalidWireSeq
			}
			i++
			offset := wireIDs[i]
			if offset >= MillionCount-EscapeID {
				return nil, nil, ErrInvalidWireSeq
			}
			out = append(out, EscapeID+offset)
			if len(out) > MaxWindowIDs {
				return nil, nil, ErrExpansionExceeded
			}
			continue
		}

		slot := int(MillionCount - 1 - id)
		if slot < 0 || slot >= len(p.entries) {
			return nil, nil, ErrUnknownPhrase
		}
		e := &p.entries[slot]
		if !e.used {
			return nil, nil, ErrUnknownPhrase
		}
		if e.domain != domain {
			return nil, nil, ErrCrossDomainRef
		}
		w := DefaultPhraseWidths[e.class]
		if len(out)+w > MaxWindowIDs {
			return nil, nil, ErrExpansionExceeded
		}
		refs = append(refs, slot)
		out = append(out, e.seq[:w]...)
	}
	if len(out) == 0 || len(out) > MaxWindowIDs {
		return nil, nil, ErrExpansionExceeded
	}
	return out, refs, nil
}

// Accept validates and (when phrases is true) expands wireIDs read-only first,
// then commits pool reuse hits, live n-gram training (even on direct-only
// packets), Base adaptive mind eviction observations, and rolling state updates.
func (p *Pool) Accept(domain uint8, wireIDs []uint32, phrases bool) ([]uint32, error) {
	if domain >= DomainCount {
		return nil, ErrInvalidDomain
	}
	if phrases {
		plain, _, err := p.expandWithRefs(domain, wireIDs)
		if err != nil {
			return nil, err
		}
		if err := p.CommitWindow(domain, wireIDs, plain, true); err != nil {
			return nil, err
		}
		return plain, nil
	}
	plain, err := p.Direct(wireIDs)
	if err != nil {
		return nil, err
	}
	if err := p.CommitWindow(domain, wireIDs, plain, false); err != nil {
		return nil, err
	}
	return plain, nil
}

// CommitWindow advances pool state deterministically after wireIDs and plain have
// already been validated, framed, signed, and durably buffered (on Sender) or
// expanded and verified (on Receiver). Direct-only windows (phrases == false)
// still train live profiles (>= ProfileEqual).
func (p *Pool) CommitWindow(domain uint8, wireIDs, plain []uint32, phrases bool) error {
	if domain >= DomainCount {
		return ErrInvalidDomain
	}
	if len(plain) == 0 || len(plain) > MaxWindowIDs || len(wireIDs) == 0 || len(wireIDs) > MaxPhraseIDs {
		return ErrInvalidWireSeq
	}
	if err := validateIDs(plain); err != nil {
		return err
	}
	if err := validateIDs(wireIDs); err != nil {
		return err
	}
	if !isLiveProfile(p.profile) {
		if phrases {
			return ErrProfileMismatch
		}
		p.stats[domain].Direct += uint64(len(plain))
		p.advanceWindowTag(domain, plain)
		return nil
	}

	if phrases {
		p.recordPhraseUsage(domain, wireIDs)
	} else {
		p.stats[domain].Direct += uint64(len(plain))
	}

	var prevUpdates [DomainCount]uint64
	for d := range DomainCount {
		prevUpdates[d] = p.stats[d].Updates
	}

	if err := p.admitWindow(domain, plain); err != nil {
		return err
	}
	for d := range DomainCount {
		if p.minds[d] != nil && p.stats[d].Updates != prevUpdates[d] {
			p.refreshWeights(uint8(d))
		}
	}
	p.advanceWindowTag(domain, plain)
	return nil
}

func (p *Pool) recordPhraseUsage(domain uint8, wireIDs []uint32) {
	for i := 0; i < len(wireIDs); i++ {
		id := wireIDs[i]
		if id == EscapeID {
			i++
			p.stats[domain].Direct++
			continue
		}
		if id < EscapeID {
			p.stats[domain].Direct++
			continue
		}
		slot := int(MillionCount - 1 - id)
		if slot < 0 || slot >= len(p.entries) {
			continue
		}
		e := &p.entries[slot]
		if !e.used || e.domain != domain {
			continue
		}
		p.clock++
		e.last = p.clock
		if e.hits < math.MaxUint16 {
			e.hits++
		}
		p.stats[domain].Hits++
	}
}

func (p *Pool) admitWindow(domain uint8, plain []uint32) error {
	for i := range plain {
		for c, w := range DefaultPhraseWidths {
			if i+w > len(plain) {
				break
			}
			if err := p.admit(domain, plain[i:i+w], c); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *Pool) admit(domain uint8, sub []uint32, class int) error {
	p.clock++
	h := hashPhrase(sub)
	if recent := p.recent[domain]; recent != nil {
		idx := h & (RepeatGateSize - 1)
		prev := recent[idx]
		recent[idx] = h
		if h != prev && h>>repeatGateShift != 0 {
			p.stats[domain].Skipped++
			return nil
		}
	}

	baseIdx := p.bucketBase(domain, h)
	victimIdx := -1
	var lowScore, oldAge uint64
	for way := range PoolWays {
		idx := baseIdx + way
		e := &p.entries[idx]
		if !e.used {
			victimIdx = idx
			break
		}
		if e.domain == domain && int(e.class) == class && slices.Equal(e.seq[:len(sub)], sub) {
			return nil
		}
		score, age := p.entryPriority(e)
		// Prefer the lower-value resident as the eviction victim. Ties evict the older entry.
		if victimIdx < 0 || decision.Prefer(lowScore, score, age, oldAge) {
			lowScore, oldAge, victimIdx = score, age, idx
		}
	}

	e := &p.entries[victimIdx]
	if e.used {
		victimDomain := e.domain
		p.stats[victimDomain].Occupied--
		p.stats[victimDomain].Evicts++
		if m := p.minds[victimDomain]; m != nil {
			p.stats[victimDomain].Updates++
			if err := m.Observe(PhraseLabels[e.class], int(p.stats[victimDomain].Updates), e.hits > 0); err != nil {
				return err
			}
		}
	}

	*e = poolEntry{
		last:   p.clock,
		domain: domain,
		class:  uint8(class),
		used:   true,
	}
	copy(e.seq[:], sub)
	st := &p.stats[domain]
	st.Admits++
	st.Occupied++
	if st.Occupied > st.Peak {
		st.Peak = st.Occupied
	}
	var totalOcc uint64
	for d := range DomainCount {
		totalOcc += p.stats[d].Occupied
	}
	if totalOcc > p.peakOccupied {
		p.peakOccupied = totalOcc
	}
	p.tag = (p.tag ^ uint32(victimIdx) ^ h) * 16777619
	return nil
}

func (p *Pool) entryPriority(e *poolEntry) (pri uint64, age uint64) {
	if !e.used {
		return 0, math.MaxUint64
	}
	if p.clock > e.last {
		age = p.clock - e.last
	}
	hits := uint64(min(e.hits, 7))
	pri = p.weights[e.domain][e.class] * (1 + hits) * 32 / (1 + age/200)
	return pri, age
}

func (p *Pool) bucketBase(domain uint8, h uint32) int {
	mixed := (h ^ ((uint32(domain) + 1) * 0x9e3779b9)) * 0x7feb352d
	if isSharedProfile(p.profile) {
		set := int((uint64(mixed) * uint64(PoolSets)) >> 32)
		return set * PoolWays
	}
	offset := int(domain) * EqualPoolSets
	set := offset + int((uint64(mixed)*uint64(EqualPoolSets))>>32)
	return set * PoolWays
}

func (p *Pool) advanceWindowTag(domain uint8, plain []uint32) {
	p.tag = (p.tag ^ hashPhrase(plain) ^ uint32(domain)) * 16777619
	p.seq++
}

func hashPhrase(seq []uint32) uint32 {
	var h uint32 = 2166136261
	for _, v := range seq {
		h ^= v
		h *= 16777619
	}
	h ^= h >> 16
	h *= 0x7feb352d
	h ^= h >> 15
	return h
}
