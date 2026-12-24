package c4

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/WillBeebe/cogitamus/lab/ada/memory/c3"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d3"
)

const (
	// Standard C4 bounded dictionary capacities required by SWARM.md C4.
	Cap256    = 256
	Cap4096   = 4096
	Cap200000 = 200_000

	// MinGlyphSpanBytes prevents defining tiny spans that cannot amortize overhead.
	MinGlyphSpanBytes = 8

	// Arm identifiers.
	ArmLiteralBaseline = "literal_baseline"
	ArmFixed256        = "glyph_fixed_256"
	ArmLRU256          = "glyph_lru_256"
	ArmFixed4096       = "glyph_fixed_4096"
	ArmLRU4096         = "glyph_lru_4096"
	ArmFixed200000     = "glyph_fixed_200000"
	ArmLRU200000       = "glyph_lru_200000"

	// Wire protocol version & frame flags (first byte of every side-channel frame).
	WireVersionMask     byte = 0xF0
	WireVersionC4       byte = 0x40
	WireFlagGlyphStream byte = 0x01
	WireFlagEpochReset  byte = 0x02
	WireFlagColdSync    byte = 0x04

	// Chunk opcodes inside a GlyphStreamPacket.
	// 0x01..0x7F: short literal run of length 1..127 bytes.
	OpLiteralExt byte = 0x80 // [0x80][uvarint(len)][utf8 bytes]
	OpDef        byte = 0x82 // [0x82][uvarint(id)][cat:1B][uvarint(len)][utf8 bytes]
	OpInv        byte = 0x83 // [0x83][uvarint(evictedID)]
	OpReset      byte = 0x84 // [0x84][uvarint(epoch)]
	OpRefLong    byte = 0x90 // [0x90][uvarint(id)] for id >= 8192
	OpRefMedBase byte = 0xA0 // 0xA0..0xBF: 2-byte ref for id in [64, 8191]
	OpRefShort   byte = 0xC0 // 0xC0..0xFF: 1-byte ref for id in [1, 63]
)

var (
	ErrSideChannelRequired     = errors.New("c4: valid open private opt-in d3.SideChannelEpoch required")
	ErrSessionMismatch         = errors.New("c4: packet session ID does not match side-channel session")
	ErrEpochMismatch           = errors.New("c4: packet epoch does not match side-channel epoch")
	ErrCrossSessionGlyph       = errors.New("c4: cross-session glyph resolution rejected by Fari policy")
	ErrStaleEpochGlyph         = errors.New("c4: stale-epoch glyph resolution rejected by Fari policy")
	ErrUnknownGlyph            = errors.New("c4: unknown glyph ID rejected by Fari policy")
	ErrColdDecoderSyncRequired = errors.New("c4: cold decoder missing glyph definitions; resync required")
	ErrMalformedFrame          = errors.New("c4: malformed side-channel wire frame")
	ErrQwenGlyphLeak           = errors.New("c4: raw glyph opcode or ID detected in Qwen payload")
)

// SpanCategory identifies approved vs unapproved temporary vocabulary categories.
type SpanCategory uint8

const (
	CategoryUnapproved     SpanCategory = 0
	CategoryMusicalTerm    SpanCategory = 1
	CategoryMachineRouting SpanCategory = 2
	CategoryDialogueSpan   SpanCategory = 3
)

// Approved reports whether c is one of the 3 SWARM.md-approved span categories.
func (c SpanCategory) Approved() bool {
	return c == CategoryMusicalTerm || c == CategoryMachineRouting || c == CategoryDialogueSpan
}

// String returns a concise redacted label for the span category.
func (c SpanCategory) String() string {
	switch c {
	case CategoryMusicalTerm:
		return "musical_term"
	case CategoryMachineRouting:
		return "machine_routing"
	case CategoryDialogueSpan:
		return "dialogue_span"
	default:
		return "unapproved"
	}
}

// EvictionPolicy selects fixed-cap vs LRU-reallocated dictionary behavior.
type EvictionPolicy string

const (
	EvictionFixed EvictionPolicy = "fixed"
	EvictionLRU   EvictionPolicy = "lru"
)

// DictConfig configures a C4 side-channel encoder/decoder pair.
type DictConfig struct {
	Name       string
	Enabled    bool
	Cap        int
	Eviction   EvictionPolicy
	MinRepeats int
}

// LiteralFallbackConfig returns the safe SWARM.md C4 fallback configuration:
// original literal payloads with temporary vocabulary disabled.
func LiteralFallbackConfig() DictConfig {
	return DictConfig{
		Name:       ArmLiteralBaseline,
		Enabled:    false,
		Cap:        0,
		Eviction:   EvictionFixed,
		MinRepeats: DefaultMinRepeats,
	}
}

// -----------------------------------------------------------------------------
// Deterministic Approved-Span Recognizer (Lossless Byte Partition)
// -----------------------------------------------------------------------------

// TextSegment is one contiguous byte slice of an input payload.
type TextSegment struct {
	Text     string
	Category SpanCategory
}

type phraseEntry struct {
	text     string
	category SpanCategory
}

// SpanRecognizer partitions arbitrary UTF-8 text into contiguous exact slices
// tagged as musical_term, machine_routing, dialogue_span, or unapproved.
// Concatenating all returned segments always equals the exact original input.
type SpanRecognizer struct {
	byFirstByte [256][]phraseEntry
}

var defaultRecognizer = newDefaultSpanRecognizer()

func newDefaultSpanRecognizer() *SpanRecognizer {
	r := &SpanRecognizer{}
	add := func(list []string, cat SpanCategory) {
		for _, s := range list {
			if len(s) < MinGlyphSpanBytes {
				continue
			}
			b := s[0]
			r.byFirstByte[b] = append(r.byFirstByte[b], phraseEntry{text: s, category: cat})
		}
	}
	add(approvedMusicalTerms, CategoryMusicalTerm)
	add(approvedRoutingLabels, CategoryMachineRouting)
	add(approvedDialogueSpans, CategoryDialogueSpan)

	// Sort longest-first per starting byte for deterministic longest-match scanning.
	for i := range r.byFirstByte {
		sort.Slice(r.byFirstByte[i], func(a, b int) bool {
			if len(r.byFirstByte[i][a].text) != len(r.byFirstByte[i][b].text) {
				return len(r.byFirstByte[i][a].text) > len(r.byFirstByte[i][b].text)
			}
			return r.byFirstByte[i][a].text < r.byFirstByte[i][b].text
		})
	}
	return r
}

// Segment partitions text into lossless contiguous segments.
func (r *SpanRecognizer) Segment(text string) []TextSegment {
	if len(text) == 0 {
		return nil
	}
	var out []TextSegment
	litStart := 0
	i := 0
	n := len(text)

	flushLit := func(end int) {
		if end > litStart {
			out = append(out, TextSegment{
				Text:     text[litStart:end],
				Category: CategoryUnapproved,
			})
		}
	}

	for i < n {
		// 1. Check structured prefixes: "route:" (machine routing) and "motif:" (musical catalog).
		if mLen, cat, ok := matchStructuredSpan(text, i); ok {
			flushLit(i)
			out = append(out, TextSegment{
				Text:     text[i : i+mLen],
				Category: cat,
			})
			i += mLen
			litStart = i
			continue
		}

		// 2. Check curated approved musical terms, routing labels, and dialogue spans.
		if cands := r.byFirstByte[text[i]]; len(cands) > 0 {
			matched := false
			for _, pe := range cands {
				end := i + len(pe.text)
				if end <= n && text[i:end] == pe.text && isSpanBoundary(text, i, end) {
					flushLit(i)
					out = append(out, TextSegment{
						Text:     text[i:end],
						Category: pe.category,
					})
					i = end
					litStart = i
					matched = true
					break
				}
			}
			if matched {
				continue
			}
		}

		i++
	}
	flushLit(n)
	return out
}

func matchStructuredSpan(text string, i int) (int, SpanCategory, bool) {
	if i > 0 && isSlugChar(text[i-1]) {
		return 0, CategoryUnapproved, false
	}
	var cat SpanCategory
	var prefixLen int
	switch {
	case strings.HasPrefix(text[i:], "route:"):
		cat = CategoryMachineRouting
		prefixLen = 6
	case strings.HasPrefix(text[i:], "motif:"):
		cat = CategoryMusicalTerm
		prefixLen = 6
	default:
		return 0, CategoryUnapproved, false
	}

	j := i + prefixLen
	for j < len(text) && isSlugChar(text[j]) {
		j++
	}
	spanLen := j - i
	if spanLen < MinGlyphSpanBytes {
		return 0, CategoryUnapproved, false
	}
	return spanLen, cat, true
}

func isSlugChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
		b == '/' || b == '-' || b == '_' || b == '.' || b == ':'
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isSpanBoundary(text string, start, end int) bool {
	leftOK := start == 0 || !isWordByte(text[start-1])
	rightOK := end == len(text) || !isWordByte(text[end])
	return leftOK && rightOK
}

// -----------------------------------------------------------------------------
// Bounded Session-Scoped Side-Channel Dictionary (Fixed & LRU-Reallocated)
// -----------------------------------------------------------------------------

type glyphSlot struct {
	ID       uint32
	Category SpanCategory
	Active   bool
	Epoch    uint64
	Text     string
	LastSeq  uint64
}

type lruNode struct {
	ID       uint32
	Category SpanCategory
	Epoch    uint64
	Text     string
	Prev     *lruNode
	Next     *lruNode
}

// DictTraceEvent records a redacted dictionary lifecycle event (zero raw text).
type DictTraceEvent struct {
	SessionID string `json:"session_id"`
	Epoch     uint64 `json:"epoch"`
	TurnID    string `json:"turn_id"`
	Action    string `json:"action"` // admit, ref, evict, reset, cold_sync, literal_escape
	GlyphID   uint32 `json:"glyph_id,omitempty"`
	Category  string `json:"category,omitempty"`
	SpanHash  string `json:"span_hash,omitempty"`
	SpanBytes int    `json:"span_bytes,omitempty"`
	WireBytes int    `json:"wire_bytes,omitempty"`
}

func spanShortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

// GlyphDictionary stores temporary session- and epoch-scoped glyph bindings.
// It strictly forgets all state on Reset() and rejects cross-session/stale-epoch lookups.
type GlyphDictionary struct {
	cfg        DictConfig
	sessionID  string
	epoch      uint64
	active     int
	nextID     uint32
	seq        uint64
	seenCounts map[string]uint64
	textToID   map[string]uint32

	// Fixed-cap direct-index slot array (allocated when cfg.Eviction == EvictionFixed).
	fixedSlots []glyphSlot

	// LRU-reallocated structures (allocated when cfg.Eviction == EvictionLRU).
	lruByID map[uint32]*lruNode
	lruHead *lruNode // most recently used
	lruTail *lruNode // least recently used
	freeIDs []uint32

	// Deterministic memory accounting (bytes).
	liveStringBytes int64
	seenKeyBytes    int64
	peakAllocBytes  int64
}

// NewGlyphDictionary constructs a fresh, empty session-scoped dictionary.
func NewGlyphDictionary(cfg DictConfig) *GlyphDictionary {
	if cfg.MinRepeats < DefaultMinRepeats {
		cfg.MinRepeats = DefaultMinRepeats
	}
	if cfg.Eviction == "" {
		cfg.Eviction = EvictionFixed
	}
	d := &GlyphDictionary{
		cfg:    cfg,
		nextID: 1,
	}
	d.initStorage()
	return d
}

func (d *GlyphDictionary) initStorage() {
	d.active = 0
	d.nextID = 1
	d.seq = 0
	d.liveStringBytes = 0
	d.seenKeyBytes = 0
	d.seenCounts = nil
	d.textToID = nil
	d.fixedSlots = nil
	d.lruByID = nil
	d.lruHead = nil
	d.lruTail = nil
	d.freeIDs = nil

	if !d.cfg.Enabled || d.cfg.Cap <= 0 {
		d.updatePeakBytes()
		return
	}

	d.seenCounts = make(map[string]uint64, min(d.cfg.Cap, 256))
	d.textToID = make(map[string]uint32, min(d.cfg.Cap, 256))
	if d.cfg.Eviction == EvictionFixed {
		// Preallocate direct-indexed slot array sized strictly to Cap+1 (IDs 1..Cap).
		d.fixedSlots = make([]glyphSlot, d.cfg.Cap+1)
	} else {
		// Dynamic LRU index bounded by Cap.
		d.lruByID = make(map[uint32]*lruNode, min(d.cfg.Cap, 256))
	}
	d.updatePeakBytes()
}

// BindSession binds the dictionary to (sessionID, epoch), wiping any prior state
// if the session or epoch changed. Returns true if a reset occurred.
func (d *GlyphDictionary) BindSession(sessionID string, epoch uint64) bool {
	if d.sessionID == sessionID && d.epoch == epoch {
		return false
	}
	hadPrior := d.sessionID != "" || d.epoch != 0 || d.active > 0
	d.Reset()
	d.sessionID = sessionID
	d.epoch = epoch
	return hadPrior
}

// Reset completely wipes all temporary vocabulary entries and repeat counters.
func (d *GlyphDictionary) Reset() {
	d.sessionID = ""
	d.epoch = 0
	d.initStorage()
}

// SessionID returns the currently bound session ID (empty when cleared).
func (d *GlyphDictionary) SessionID() string { return d.sessionID }

// Epoch returns the currently bound epoch (0 when cleared).
func (d *GlyphDictionary) Epoch() uint64 { return d.epoch }

// Len returns the number of active temporary glyph entries.
func (d *GlyphDictionary) Len() int { return d.active }

// PeakAllocatedBytes returns the peak tracked allocation footprint in bytes.
func (d *GlyphDictionary) PeakAllocatedBytes() int64 { return d.peakAllocBytes }

// CurrentAllocatedBytes returns the current tracked allocation footprint in bytes.
func (d *GlyphDictionary) CurrentAllocatedBytes() int64 {
	var total int64
	if len(d.fixedSlots) > 0 {
		total += int64(len(d.fixedSlots)) * int64(unsafe.Sizeof(glyphSlot{}))
	}
	total += int64(len(d.lruByID)) * (int64(unsafe.Sizeof(lruNode{})) + 48)
	total += int64(len(d.textToID)) * 64
	total += int64(len(d.seenCounts)) * 56
	total += int64(len(d.freeIDs)) * 4
	total += d.liveStringBytes + d.seenKeyBytes
	return total
}

func (d *GlyphDictionary) updatePeakBytes() {
	cur := d.CurrentAllocatedBytes()
	if cur > d.peakAllocBytes {
		d.peakAllocBytes = cur
	}
}

// ObserveAndMaybeAdmit increments the repeat count for span in the current session/epoch
// and admits it via the compiled Fari 4 can_admit_glyph (and can_evict_lru if full) guards.
// Returns (id, newlyAdmitted, evictedID, hadEviction, err).
func (d *GlyphDictionary) ObserveAndMaybeAdmit(span string, cat SpanCategory, isQwenPrompt bool) (uint32, bool, uint32, bool, error) {
	if !d.cfg.Enabled || d.cfg.Cap <= 0 {
		return 0, false, 0, false, nil
	}
	// If already defined in this session/epoch, touch LRU and return existing ID.
	if id, ok := d.textToID[span]; ok {
		d.touchID(id)
		return id, false, 0, false, nil
	}
	if !cat.Approved() || len(span) < MinGlyphSpanBytes {
		return 0, false, 0, false, nil
	}

	cnt := d.seenCounts[span] + 1
	if cnt == 1 {
		d.seenKeyBytes += int64(len(span))
	}
	d.seenCounts[span] = cnt
	d.updatePeakBytes()

	// Fast check: don't evict if repeat threshold isn't met or targeting Qwen.
	if isQwenPrompt || cnt < uint64(d.cfg.MinRepeats) {
		admit, err := CanAdmitGlyph(AdmitGlyphInput{
			Enabled:          d.cfg.Enabled,
			RepeatCount:      min(cnt, MaxPolicyRepeatCount),
			MinRepeats:       uint64(d.cfg.MinRepeats),
			Entries:          uint64(d.active),
			Cap:              uint64(d.cfg.Cap),
			ApprovedCategory: cat.Approved(),
			IsQwenPrompt:     isQwenPrompt,
		})
		if err != nil {
			return 0, false, 0, false, err
		}
		if !admit {
			return 0, false, 0, false, nil
		}
	}

	var evictedID uint32
	hadEviction := false

	// If dictionary is at capacity, consult Fari 4 can_evict_lru before evicting.
	if d.active >= d.cfg.Cap {
		allowEvict, err := CanEvictLRU(EvictLRUInput{
			Enabled:      d.cfg.Enabled,
			AllowRealloc: d.cfg.Eviction == EvictionLRU,
			Entries:      uint64(d.active),
			Cap:          uint64(d.cfg.Cap),
		})
		if err != nil {
			return 0, false, 0, false, err
		}
		if allowEvict {
			var ok bool
			evictedID, ok = d.evictLRU()
			if ok {
				hadEviction = true
			}
		}
	}

	admit, err := CanAdmitGlyph(AdmitGlyphInput{
		Enabled:          d.cfg.Enabled,
		RepeatCount:      min(cnt, MaxPolicyRepeatCount),
		MinRepeats:       uint64(d.cfg.MinRepeats),
		Entries:          uint64(d.active),
		Cap:              uint64(d.cfg.Cap),
		ApprovedCategory: cat.Approved(),
		IsQwenPrompt:     isQwenPrompt,
	})
	if err != nil {
		return 0, false, 0, false, err
	}
	if !admit {
		return 0, false, 0, false, nil
	}

	var id uint32
	if len(d.freeIDs) > 0 {
		id = d.freeIDs[len(d.freeIDs)-1]
		d.freeIDs = d.freeIDs[:len(d.freeIDs)-1]
	} else {
		id = d.nextID
		d.nextID++
	}

	if err := d.Define(id, cat, span); err != nil {
		return 0, false, 0, false, err
	}
	return id, true, evictedID, hadEviction, nil
}

// Define inserts or replaces an explicit glyph definition (used by both encoder and decoder).
func (d *GlyphDictionary) Define(id uint32, cat SpanCategory, text string) error {
	if !d.cfg.Enabled || d.cfg.Cap <= 0 || id == 0 || int(id) > d.cfg.Cap {
		return fmt.Errorf("%w: glyph id %d outside [1,%d]", ErrMalformedFrame, id, d.cfg.Cap)
	}
	if !cat.Approved() {
		return fmt.Errorf("%w: unapproved category %d", ErrMalformedFrame, cat)
	}

	// Remove any existing binding for this ID first.
	d.Invalidate(id)

	if d.cfg.Eviction == EvictionFixed {
		d.seq++
		d.fixedSlots[id] = glyphSlot{
			ID:       id,
			Category: cat,
			Active:   true,
			Epoch:    d.epoch,
			Text:     text,
			LastSeq:  d.seq,
		}
	} else {
		n := &lruNode{
			ID:       id,
			Category: cat,
			Epoch:    d.epoch,
			Text:     text,
		}
		d.lruByID[id] = n
		d.pushFront(n)
	}
	d.textToID[text] = id
	d.active++
	d.liveStringBytes += int64(len(text))
	d.updatePeakBytes()
	return nil
}

// Invalidate removes glyph id from the dictionary (used on LRU eviction).
func (d *GlyphDictionary) Invalidate(id uint32) bool {
	if !d.cfg.Enabled || id == 0 {
		return false
	}
	if d.cfg.Eviction == EvictionFixed {
		if int(id) >= len(d.fixedSlots) || !d.fixedSlots[id].Active {
			return false
		}
		old := d.fixedSlots[id]
		delete(d.textToID, old.Text)
		d.liveStringBytes -= int64(len(old.Text))
		d.fixedSlots[id] = glyphSlot{}
		d.active--
		return true
	}
	n, ok := d.lruByID[id]
	if !ok {
		return false
	}
	d.unlink(n)
	delete(d.lruByID, id)
	delete(d.textToID, n.Text)
	d.liveStringBytes -= int64(len(n.Text))
	d.active--
	return true
}

func (d *GlyphDictionary) evictLRU() (uint32, bool) {
	if d.lruTail == nil {
		return 0, false
	}
	victim := d.lruTail
	id := victim.ID
	d.Invalidate(id)
	d.freeIDs = append(d.freeIDs, id)
	return id, true
}

// Resolve looks up glyph id strictly guarded by Fari 4 can_resolve_glyph.
// Any cross-session, stale-epoch, or unknown-glyph lookup is strictly rejected.
func (d *GlyphDictionary) Resolve(reqSessionID string, reqEpoch uint64, id uint32) (string, SpanCategory, error) {
	sameSession := d.sessionID != "" && reqSessionID == d.sessionID
	epochMatch := d.epoch != 0 && reqEpoch == d.epoch

	var (
		known bool
		text  string
		cat   SpanCategory
		node  *lruNode
	)
	if d.cfg.Enabled && id > 0 {
		if d.cfg.Eviction == EvictionFixed {
			if int(id) < len(d.fixedSlots) && d.fixedSlots[id].Active {
				slot := d.fixedSlots[id]
				known = slot.Epoch == d.epoch
				text = slot.Text
				cat = slot.Category
			}
		} else if n, ok := d.lruByID[id]; ok {
			known = n.Epoch == d.epoch
			text = n.Text
			cat = n.Category
			node = n
		}
	}

	ok, err := CanResolveGlyph(ResolveGlyphInput{
		SameSession: sameSession,
		EpochMatch:  epochMatch,
		GlyphKnown:  known,
	})
	if err != nil {
		return "", CategoryUnapproved, err
	}
	if !ok {
		switch {
		case !sameSession:
			return "", CategoryUnapproved, ErrCrossSessionGlyph
		case !epochMatch:
			return "", CategoryUnapproved, ErrStaleEpochGlyph
		default:
			return "", CategoryUnapproved, ErrUnknownGlyph
		}
	}

	if node != nil {
		d.moveToFront(node)
	}
	return text, cat, nil
}

func (d *GlyphDictionary) touchID(id uint32) {
	if d.cfg.Eviction == EvictionFixed {
		if int(id) < len(d.fixedSlots) && d.fixedSlots[id].Active {
			d.seq++
			d.fixedSlots[id].LastSeq = d.seq
		}
		return
	}
	if n, ok := d.lruByID[id]; ok {
		d.moveToFront(n)
	}
}

func (d *GlyphDictionary) pushFront(n *lruNode) {
	n.Prev = nil
	n.Next = d.lruHead
	if d.lruHead != nil {
		d.lruHead.Prev = n
	} else {
		d.lruTail = n
	}
	d.lruHead = n
}

func (d *GlyphDictionary) unlink(n *lruNode) {
	if n.Prev != nil {
		n.Prev.Next = n.Next
	} else {
		d.lruHead = n.Next
	}
	if n.Next != nil {
		n.Next.Prev = n.Prev
	} else {
		d.lruTail = n.Prev
	}
	n.Prev = nil
	n.Next = nil
}

func (d *GlyphDictionary) moveToFront(n *lruNode) {
	if d.lruHead == n {
		return
	}
	d.unlink(n)
	d.pushFront(n)
}

// -----------------------------------------------------------------------------
// Side-Channel Wire Encoder / Decoder, Cold-Sync Protocol & Qwen Zero-Leak Guard
// -----------------------------------------------------------------------------

// WireByteBreakdown accounts for every single byte emitted on the side channel.
type WireByteBreakdown struct {
	LiteralBaselineBytes int64 `json:"literal_baseline_bytes"`
	EpochHeaderBytes     int64 `json:"epoch_header_bytes"`
	DefinitionBytes      int64 `json:"definition_bytes"`
	InvalidationBytes    int64 `json:"invalidation_bytes"`
	LiteralEscapeBytes   int64 `json:"literal_escape_bytes"`
	ReferenceBytes       int64 `json:"reference_bytes"`
	TotalWireBytes       int64 `json:"total_wire_bytes"`
}

// Add accumulates another WireByteBreakdown into b.
func (b *WireByteBreakdown) Add(other WireByteBreakdown) {
	b.LiteralBaselineBytes += other.LiteralBaselineBytes
	b.EpochHeaderBytes += other.EpochHeaderBytes
	b.DefinitionBytes += other.DefinitionBytes
	b.InvalidationBytes += other.InvalidationBytes
	b.LiteralEscapeBytes += other.LiteralEscapeBytes
	b.ReferenceBytes += other.ReferenceBytes
	b.TotalWireBytes += other.TotalWireBytes
}

// ExactSum reports whether TotalWireBytes equals the sum of all 5 wire categories.
func (b WireByteBreakdown) ExactSum() bool {
	return b.TotalWireBytes == b.EpochHeaderBytes+b.DefinitionBytes+b.InvalidationBytes+b.LiteralEscapeBytes+b.ReferenceBytes
}

// ColdSyncRequest is sent by a cold decoder when it encounters unknown glyph IDs
// in an active session/epoch and needs definition re-transmission.
type ColdSyncRequest struct {
	SessionID  string   `json:"session_id"`
	Epoch      uint64   `json:"epoch"`
	MissingIDs []uint32 `json:"missing_ids"`
	WireBytes  int64    `json:"wire_bytes"`
}

// EncodedFrame bundles the serialized side-channel bytes, accounting breakdown,
// and redacted dictionary trace events for one encoded C3 ContextPacket.
type EncodedFrame struct {
	SessionID string
	Epoch     uint64
	TurnID    string
	Wire      []byte
	Bytes     WireByteBreakdown
	Events    []DictTraceEvent
	UsedRefs  []uint32
	UsedDefs  int
	UsedInvs  int
}

// SideChannelEncoder encodes c3.ContextPacket payloads over a d3.SideChannelEpoch.
type SideChannelEncoder struct {
	Dict       *GlyphDictionary
	Recognizer *SpanRecognizer
}

// NewSideChannelEncoder creates an encoder bound to cfg.
func NewSideChannelEncoder(cfg DictConfig) *SideChannelEncoder {
	return &SideChannelEncoder{
		Dict:       NewGlyphDictionary(cfg),
		Recognizer: defaultRecognizer,
	}
}

// NewLiteralFallbackEncoder returns the safe SWARM.md fallback encoder.
func NewLiteralFallbackEncoder() *SideChannelEncoder {
	return NewSideChannelEncoder(LiteralFallbackConfig())
}

// Reset clears the session-scoped temporary dictionary completely.
func (e *SideChannelEncoder) Reset() {
	e.Dict.Reset()
}

// EncodeContextPacket encodes a c3.ContextPacket over a revision-scoped
// d3.SideChannelEpoch, enforcing Fari 4 admission/escape rules and exact byte accounting.
func (e *SideChannelEncoder) EncodeContextPacket(pkt c3.ContextPacket, sc *d3.SideChannelEpoch, turnID string) (EncodedFrame, error) {
	if sc == nil || sc.IsClosed() || !sc.PrivateChannel() {
		return EncodedFrame{}, ErrSideChannelRequired
	}
	if pkt.SessionID == "" || pkt.SessionID != sc.SessionID() {
		return EncodedFrame{}, ErrSessionMismatch
	}
	if pkt.Epoch == 0 || pkt.Epoch != sc.Epoch() {
		return EncodedFrame{}, ErrEpochMismatch
	}

	raw := pkt.Text
	var breakdown WireByteBreakdown
	breakdown.LiteralBaselineBytes = int64(len(raw))

	// If side-channel glyphs are disabled OR caller did not opt in on d3.SideChannelEpoch,
	// force explicit literal escape fallback via Fari 4 must_emit_literal.
	effectiveEnabled := e.Dict.cfg.Enabled && sc.OptIn()
	mustLit, err := MustEmitLiteral(LiteralEscapeInput{
		Enabled:      effectiveEnabled,
		IsQwenPrompt: false,
		GlyphKnown:   false,
		SameSession:  true,
		EpochMatch:   true,
	})
	if err != nil {
		return EncodedFrame{}, err
	}
	if !effectiveEnabled && mustLit {
		// Clear any lingering state when disabled.
		e.Dict.Reset()
		return encodeLiteralEscapeFrame(pkt.SessionID, pkt.Epoch, turnID, raw, false), nil
	}

	resetOccurred := e.Dict.BindSession(pkt.SessionID, pkt.Epoch)
	var events []DictTraceEvent
	if resetOccurred {
		events = append(events, DictTraceEvent{
			SessionID: pkt.SessionID,
			Epoch:     pkt.Epoch,
			TurnID:    turnID,
			Action:    "reset",
		})
	}

	segments := e.Recognizer.Segment(raw)

	type emittedOp struct {
		kind      byte // 'L'=literal, 'R'=ref, 'D'=def, 'I'=inv
		text      string
		id        uint32
		cat       SpanCategory
		evictedID uint32
	}
	ops := make([]emittedOp, 0, len(segments)+4)
	hasGlyphActivity := resetOccurred
	var usedRefs []uint32
	usedDefs := 0
	usedInvs := 0

	// Helper to coalesce adjacent literal ops so novel spans never pay per-word headers.
	appendLiteral := func(s string) {
		if len(s) == 0 {
			return
		}
		if len(ops) > 0 && ops[len(ops)-1].kind == 'L' {
			ops[len(ops)-1].text += s
			return
		}
		ops = append(ops, emittedOp{kind: 'L', text: s})
	}

	for _, seg := range segments {
		if !seg.Category.Approved() || len(seg.Text) < MinGlyphSpanBytes {
			appendLiteral(seg.Text)
			continue
		}

		id, admitted, evictedID, hadEvict, obsErr := e.Dict.ObserveAndMaybeAdmit(seg.Text, seg.Category, false)
		if obsErr != nil {
			return EncodedFrame{}, obsErr
		}
		if id == 0 {
			appendLiteral(seg.Text)
			continue
		}

		hasGlyphActivity = true
		if hadEvict {
			usedInvs++
			ops = append(ops, emittedOp{kind: 'I', evictedID: evictedID})
			events = append(events, DictTraceEvent{
				SessionID: pkt.SessionID,
				Epoch:     pkt.Epoch,
				TurnID:    turnID,
				Action:    "evict",
				GlyphID:   evictedID,
				WireBytes: invRecordLen(evictedID),
			})
		}
		if admitted {
			usedDefs++
			ops = append(ops, emittedOp{kind: 'D', id: id, cat: seg.Category, text: seg.Text})
			events = append(events, DictTraceEvent{
				SessionID: pkt.SessionID,
				Epoch:     pkt.Epoch,
				TurnID:    turnID,
				Action:    "admit",
				GlyphID:   id,
				Category:  seg.Category.String(),
				SpanHash:  spanShortHash(seg.Text),
				SpanBytes: len(seg.Text),
				WireBytes: defRecordLen(id, len(seg.Text)),
			})
		}
		ops = append(ops, emittedOp{kind: 'R', id: id, cat: seg.Category, text: seg.Text})
		usedRefs = append(usedRefs, id)
		events = append(events, DictTraceEvent{
			SessionID: pkt.SessionID,
			Epoch:     pkt.Epoch,
			TurnID:    turnID,
			Action:    "ref",
			GlyphID:   id,
			Category:  seg.Category.String(),
			SpanHash:  spanShortHash(seg.Text),
			SpanBytes: len(seg.Text),
			WireBytes: refRecordLen(id),
		})
	}

	// If no glyph references, definitions, evictions, or resets occurred (e.g., novel-only input),
	// emit the compact Explicit Literal Escape Frame to keep expansion well below 5%.
	if !hasGlyphActivity {
		return encodeLiteralEscapeFrame(pkt.SessionID, pkt.Epoch, turnID, raw, false), nil
	}

	// Serialize GlyphStreamPacket with exact byte accounting.
	var buf bytes.Buffer
	flags := WireVersionC4 | WireFlagGlyphStream
	if resetOccurred {
		flags |= WireFlagEpochReset
	}
	buf.WriteByte(flags)
	writeUvarint(&buf, pkt.Epoch)
	breakdown.EpochHeaderBytes = int64(buf.Len())

	if resetOccurred {
		before := buf.Len()
		buf.WriteByte(OpReset)
		writeUvarint(&buf, pkt.Epoch)
		breakdown.InvalidationBytes += int64(buf.Len() - before)
	}

	for _, op := range ops {
		before := buf.Len()
		switch op.kind {
		case 'I':
			buf.WriteByte(OpInv)
			writeUvarint(&buf, uint64(op.evictedID))
			breakdown.InvalidationBytes += int64(buf.Len() - before)
		case 'D':
			buf.WriteByte(OpDef)
			writeUvarint(&buf, uint64(op.id))
			buf.WriteByte(byte(op.cat))
			writeUvarint(&buf, uint64(len(op.text)))
			buf.WriteString(op.text)
			breakdown.DefinitionBytes += int64(buf.Len() - before)
		case 'R':
			writeRef(&buf, op.id)
			breakdown.ReferenceBytes += int64(buf.Len() - before)
		case 'L':
			writeLiteralChunk(&buf, op.text)
			breakdown.LiteralEscapeBytes += int64(buf.Len() - before)
		}
	}

	breakdown.TotalWireBytes = int64(buf.Len())
	return EncodedFrame{
		SessionID: pkt.SessionID,
		Epoch:     pkt.Epoch,
		TurnID:    turnID,
		Wire:      buf.Bytes(),
		Bytes:     breakdown,
		Events:    events,
		UsedRefs:  usedRefs,
		UsedDefs:  usedDefs,
		UsedInvs:  usedInvs,
	}, nil
}

// BuildColdSyncFrame builds a resync side-channel frame for a cold decoder
// that reported missing glyph IDs, prepending DEF records for every missing ID
// followed by the original stream chunks. All resync DEF + epoch header bytes
// are strictly accounted for.
func (e *SideChannelEncoder) BuildColdSyncFrame(req ColdSyncRequest, orig EncodedFrame) (EncodedFrame, error) {
	if req.SessionID != e.Dict.SessionID() {
		return EncodedFrame{}, ErrCrossSessionGlyph
	}
	if req.Epoch != e.Dict.Epoch() {
		return EncodedFrame{}, ErrStaleEpochGlyph
	}
	if len(orig.Wire) < 2 {
		return EncodedFrame{}, ErrMalformedFrame
	}

	// Parse original header length so we can copy its body verbatim after resync DEFs.
	origFlags := orig.Wire[0]
	_, epLen := binary.Uvarint(orig.Wire[1:])
	if epLen <= 0 {
		return EncodedFrame{}, ErrMalformedFrame
	}
	origBody := orig.Wire[1+epLen:]

	// Deduplicate and sort missing IDs deterministically.
	missing := make([]uint32, len(req.MissingIDs))
	copy(missing, req.MissingIDs)
	slices.Sort(missing)
	missing = slices.Compact(missing)

	var buf bytes.Buffer
	var breakdown WireByteBreakdown
	// Resync frame carries only the incremental overhead (epoch header + resync DEFs + sync req bytes)
	// when tallied as resync cost, while TotalWireBytes equals exact serialized bytes of this frame.
	flags := (origFlags &^ WireFlagEpochReset) | WireFlagGlyphStream | WireFlagColdSync
	buf.WriteByte(flags)
	writeUvarint(&buf, req.Epoch)
	breakdown.EpochHeaderBytes = int64(buf.Len())

	var events []DictTraceEvent
	for _, id := range missing {
		text, cat, err := e.Dict.Resolve(req.SessionID, req.Epoch, id)
		if err != nil {
			return EncodedFrame{}, err
		}
		before := buf.Len()
		buf.WriteByte(OpDef)
		writeUvarint(&buf, uint64(id))
		buf.WriteByte(byte(cat))
		writeUvarint(&buf, uint64(len(text)))
		buf.WriteString(text)
		defBytes := int64(buf.Len() - before)
		breakdown.DefinitionBytes += defBytes
		events = append(events, DictTraceEvent{
			SessionID: req.SessionID,
			Epoch:     req.Epoch,
			TurnID:    orig.TurnID,
			Action:    "cold_sync",
			GlyphID:   id,
			Category:  cat.String(),
			SpanHash:  spanShortHash(text),
			SpanBytes: len(text),
			WireBytes: int(defBytes),
		})
	}

	// Append original body chunks (preserving exact breakdown of body chunks).
	buf.Write(origBody)
	breakdown.LiteralBaselineBytes = orig.Bytes.LiteralBaselineBytes
	breakdown.DefinitionBytes += orig.Bytes.DefinitionBytes
	breakdown.InvalidationBytes += orig.Bytes.InvalidationBytes
	breakdown.LiteralEscapeBytes += orig.Bytes.LiteralEscapeBytes
	breakdown.ReferenceBytes += orig.Bytes.ReferenceBytes
	breakdown.TotalWireBytes = int64(buf.Len())

	return EncodedFrame{
		SessionID: req.SessionID,
		Epoch:     req.Epoch,
		TurnID:    orig.TurnID,
		Wire:      buf.Bytes(),
		Bytes:     breakdown,
		Events:    events,
		UsedRefs:  orig.UsedRefs,
		UsedDefs:  orig.UsedDefs + len(missing),
		UsedInvs:  orig.UsedInvs,
	}, nil
}

func encodeLiteralEscapeFrame(sessionID string, epoch uint64, turnID, raw string, resetBit bool) EncodedFrame {
	var buf bytes.Buffer
	flags := WireVersionC4 // WireFlagGlyphStream = 0 -> Explicit Literal Escape Packet
	if resetBit {
		flags |= WireFlagEpochReset
	}
	buf.WriteByte(flags)
	writeUvarint(&buf, epoch)
	epochBytes := int64(buf.Len())

	litBefore := buf.Len()
	writeUvarint(&buf, uint64(len(raw)))
	buf.WriteString(raw)
	litBytes := int64(buf.Len() - litBefore)

	bd := WireByteBreakdown{
		LiteralBaselineBytes: int64(len(raw)),
		EpochHeaderBytes:     epochBytes,
		LiteralEscapeBytes:   litBytes,
		TotalWireBytes:       int64(buf.Len()),
	}
	return EncodedFrame{
		SessionID: sessionID,
		Epoch:     epoch,
		TurnID:    turnID,
		Wire:      buf.Bytes(),
		Bytes:     bd,
		Events: []DictTraceEvent{
			{
				SessionID: sessionID,
				Epoch:     epoch,
				TurnID:    turnID,
				Action:    "literal_escape",
				SpanHash:  spanShortHash(raw),
				SpanBytes: len(raw),
				WireBytes: int(bd.TotalWireBytes),
			},
		},
	}
}

// SideChannelDecoder decodes C4 side-channel frames back into exact literal UTF-8 text.
type SideChannelDecoder struct {
	Dict           *GlyphDictionary
	LookupSampleNS []float64
}

// NewSideChannelDecoder creates a fresh (cold) decoder.
func NewSideChannelDecoder(cfg DictConfig) *SideChannelDecoder {
	return &SideChannelDecoder{
		Dict: NewGlyphDictionary(cfg),
	}
}

// Reset wipes the decoder's session-scoped temporary vocabulary completely.
func (d *SideChannelDecoder) Reset() {
	d.Dict.Reset()
}

// DecodeFrame decodes a side-channel wire frame under sc, strictly enforcing
// Fari 4 can_resolve_glyph session/epoch/known invariants. If the decoder is
// cold and missing definitions for referenced glyphs, it returns
// ErrColdDecoderSyncRequired along with a ColdSyncRequest and never emits raw IDs.
func (d *SideChannelDecoder) DecodeFrame(wire []byte, sc *d3.SideChannelEpoch) (string, *ColdSyncRequest, error) {
	if sc == nil || sc.IsClosed() || !sc.PrivateChannel() {
		return "", nil, ErrSideChannelRequired
	}
	if len(wire) < 2 {
		return "", nil, ErrMalformedFrame
	}
	flags := wire[0]
	if (flags & WireVersionMask) != WireVersionC4 {
		return "", nil, ErrMalformedFrame
	}
	wireEpoch, n := binary.Uvarint(wire[1:])
	if n <= 0 || wireEpoch == 0 {
		return "", nil, ErrMalformedFrame
	}
	pos := 1 + n

	// Enforce session and epoch binding against SideChannelEpoch.
	sessionID := sc.SessionID()
	if wireEpoch != sc.Epoch() {
		return "", nil, ErrStaleEpochGlyph
	}

	// Explicit literal escape packet (WireFlagGlyphStream == 0).
	if (flags & WireFlagGlyphStream) == 0 {
		if (flags & WireFlagEpochReset) != 0 {
			d.Dict.BindSession(sessionID, wireEpoch)
		}
		strLen, m := binary.Uvarint(wire[pos:])
		if m <= 0 {
			return "", nil, ErrMalformedFrame
		}
		pos += m
		if pos+int(strLen) != len(wire) {
			return "", nil, ErrMalformedFrame
		}
		return string(wire[pos : pos+int(strLen)]), nil, nil
	}

	// GlyphStreamPacket: verify session/epoch isolation before mutating or resolving.
	isReset := (flags & WireFlagEpochReset) != 0
	isCold := d.Dict.SessionID() == "" && d.Dict.Epoch() == 0
	switch {
	case isCold:
		d.Dict.BindSession(sessionID, wireEpoch)
	case d.Dict.SessionID() != sessionID:
		// Never allow a packet from a different session to resolve against a warm
		// decoder without an explicit Reset() or reset frame!
		if !isReset {
			return "", nil, ErrCrossSessionGlyph
		}
		d.Dict.BindSession(sessionID, wireEpoch)
	case d.Dict.Epoch() != wireEpoch:
		// Stale or mismatched epoch without reset is strictly rejected.
		if !isReset || wireEpoch < d.Dict.Epoch() {
			return "", nil, ErrStaleEpochGlyph
		}
		d.Dict.BindSession(sessionID, wireEpoch)
	}

	// Two-pass safety for cold decoders: if any REF is unknown, collect ALL missing IDs
	// and abort cleanly with ErrColdDecoderSyncRequired without corrupting output.
	var out strings.Builder
	var missingIDs []uint32

	for pos < len(wire) {
		op := wire[pos]
		pos++

		switch {
		case op >= 0x01 && op <= 0x7F:
			litLen := int(op)
			if pos+litLen > len(wire) {
				return "", nil, ErrMalformedFrame
			}
			out.Write(wire[pos : pos+litLen])
			pos += litLen

		case op == OpLiteralExt:
			litLen, m := binary.Uvarint(wire[pos:])
			if m <= 0 {
				return "", nil, ErrMalformedFrame
			}
			pos += m
			if pos+int(litLen) > len(wire) {
				return "", nil, ErrMalformedFrame
			}
			out.Write(wire[pos : pos+int(litLen)])
			pos += int(litLen)

		case op == OpReset:
			rstEpoch, m := binary.Uvarint(wire[pos:])
			if m <= 0 || rstEpoch != wireEpoch {
				return "", nil, ErrMalformedFrame
			}
			pos += m
			d.Dict.Reset()
			d.Dict.BindSession(sessionID, wireEpoch)

		case op == OpInv:
			evID, m := binary.Uvarint(wire[pos:])
			if m <= 0 {
				return "", nil, ErrMalformedFrame
			}
			pos += m
			d.Dict.Invalidate(uint32(evID))

		case op == OpDef:
			idU, m1 := binary.Uvarint(wire[pos:])
			if m1 <= 0 {
				return "", nil, ErrMalformedFrame
			}
			pos += m1
			if pos >= len(wire) {
				return "", nil, ErrMalformedFrame
			}
			cat := SpanCategory(wire[pos])
			pos++
			sLen, m2 := binary.Uvarint(wire[pos:])
			if m2 <= 0 {
				return "", nil, ErrMalformedFrame
			}
			pos += m2
			if pos+int(sLen) > len(wire) {
				return "", nil, ErrMalformedFrame
			}
			span := string(wire[pos : pos+int(sLen)])
			pos += int(sLen)
			if err := d.Dict.Define(uint32(idU), cat, span); err != nil {
				return "", nil, err
			}

		case op >= OpRefShort:
			id := uint32(op & 0x3F)
			t0 := time.Now()
			text, _, err := d.Dict.Resolve(sessionID, wireEpoch, id)
			d.LookupSampleNS = append(d.LookupSampleNS, float64(time.Since(t0).Nanoseconds()))
			if err != nil {
				if errors.Is(err, ErrUnknownGlyph) {
					missingIDs = append(missingIDs, id)
					continue
				}
				return "", nil, err
			}
			out.WriteString(text)

		case op >= OpRefMedBase && op < OpRefShort:
			if pos >= len(wire) {
				return "", nil, ErrMalformedFrame
			}
			hi := uint32(op & 0x1F)
			lo := uint32(wire[pos])
			pos++
			id := (hi << 8) | lo
			t0 := time.Now()
			text, _, err := d.Dict.Resolve(sessionID, wireEpoch, id)
			d.LookupSampleNS = append(d.LookupSampleNS, float64(time.Since(t0).Nanoseconds()))
			if err != nil {
				if errors.Is(err, ErrUnknownGlyph) {
					missingIDs = append(missingIDs, id)
					continue
				}
				return "", nil, err
			}
			out.WriteString(text)

		case op == OpRefLong:
			idU, m := binary.Uvarint(wire[pos:])
			if m <= 0 {
				return "", nil, ErrMalformedFrame
			}
			pos += m
			id := uint32(idU)
			t0 := time.Now()
			text, _, err := d.Dict.Resolve(sessionID, wireEpoch, id)
			d.LookupSampleNS = append(d.LookupSampleNS, float64(time.Since(t0).Nanoseconds()))
			if err != nil {
				if errors.Is(err, ErrUnknownGlyph) {
					missingIDs = append(missingIDs, id)
					continue
				}
				return "", nil, err
			}
			out.WriteString(text)

		default:
			return "", nil, ErrMalformedFrame
		}
	}

	if len(missingIDs) > 0 {
		slices.Sort(missingIDs)
		missingIDs = slices.Compact(missingIDs)
		reqBytes := int64(1 + uvarintLen(wireEpoch) + uvarintLen(uint64(len(missingIDs))))
		for _, id := range missingIDs {
			reqBytes += int64(uvarintLen(uint64(id)))
		}
		return "", &ColdSyncRequest{
			SessionID:  sessionID,
			Epoch:      wireEpoch,
			MissingIDs: missingIDs,
			WireBytes:  reqBytes,
		}, ErrColdDecoderSyncRequired
	}

	return out.String(), nil, nil
}

// QwenPayload is the strictly literal UTF-8 text payload delivered to Qwen.
// Raw or unknown glyph IDs are NEVER permitted inside QwenPayload.
type QwenPayload struct {
	SessionID      string `json:"session_id"`
	Epoch          uint64 `json:"epoch"`
	Text           string `json:"text"`
	ValidUTF8      bool   `json:"valid_utf8"`
	GlyphIDsLeaked int    `json:"glyph_ids_leaked"`
}

// PrepareQwenPayload validates via Fari 4 (is_qwen_prompt=true) and byte/marker
// inspection that decoded side-channel text contains strictly literal UTF-8 and
// zero raw glyph opcodes or unresolved glyph IDs before delivery to Qwen.
func PrepareQwenPayload(decodedText string, sc *d3.SideChannelEpoch) (QwenPayload, error) {
	if sc == nil {
		return QwenPayload{}, ErrSideChannelRequired
	}
	// Formal Fari 4 invariant checks: Qwen prompts NEVER admit glyphs and ALWAYS emit literal.
	admitQwen, err := CanAdmitGlyph(AdmitGlyphInput{
		Enabled:          true,
		RepeatCount:      10,
		MinRepeats:       DefaultMinRepeats,
		Entries:          0,
		Cap:              Cap256,
		ApprovedCategory: true,
		IsQwenPrompt:     true,
	})
	if err != nil || admitQwen {
		return QwenPayload{}, ErrQwenGlyphLeak
	}
	mustLit, err := MustEmitLiteral(LiteralEscapeInput{
		Enabled:      true,
		IsQwenPrompt: true,
		GlyphKnown:   true,
		SameSession:  true,
		EpochMatch:   true,
	})
	if err != nil || !mustLit {
		return QwenPayload{}, ErrQwenGlyphLeak
	}

	leaks := countQwenGlyphLeaks(decodedText)
	qp := QwenPayload{
		SessionID:      sc.SessionID(),
		Epoch:          sc.Epoch(),
		Text:           decodedText,
		ValidUTF8:      utf8.ValidString(decodedText),
		GlyphIDsLeaked: leaks,
	}
	if !qp.ValidUTF8 || leaks > 0 {
		return qp, ErrQwenGlyphLeak
	}
	return qp, nil
}

func countQwenGlyphLeaks(s string) int {
	leaks := 0
	if !utf8.ValidString(s) {
		leaks++
	}
	if strings.Contains(s, "\x00") {
		leaks++
	}
	lower := strings.ToLower(s)
	for _, marker := range []string{"<glyph:", "[glyph:", "glyph_id="} {
		if strings.Contains(lower, marker) {
			leaks++
		}
	}
	return leaks
}

func writeUvarint(buf *bytes.Buffer, v uint64) {
	var tmp [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(tmp[:], v)
	buf.Write(tmp[:n])
}

func uvarintLen(v uint64) int {
	var tmp [binary.MaxVarintLen64]byte
	return binary.PutUvarint(tmp[:], v)
}

func writeLiteralChunk(buf *bytes.Buffer, s string) {
	if len(s) == 0 {
		return
	}
	if len(s) <= 127 {
		buf.WriteByte(byte(len(s)))
		buf.WriteString(s)
		return
	}
	buf.WriteByte(OpLiteralExt)
	writeUvarint(buf, uint64(len(s)))
	buf.WriteString(s)
}

func writeRef(buf *bytes.Buffer, id uint32) {
	switch {
	case id >= 1 && id <= 63:
		buf.WriteByte(OpRefShort | byte(id))
	case id >= 64 && id <= 8191:
		buf.WriteByte(OpRefMedBase | byte(id>>8))
		buf.WriteByte(byte(id & 0xFF))
	default:
		buf.WriteByte(OpRefLong)
		writeUvarint(buf, uint64(id))
	}
}

func refRecordLen(id uint32) int {
	switch {
	case id >= 1 && id <= 63:
		return 1
	case id >= 64 && id <= 8191:
		return 2
	default:
		return 1 + uvarintLen(uint64(id))
	}
}

func defRecordLen(id uint32, spanLen int) int {
	return 1 + uvarintLen(uint64(id)) + 1 + uvarintLen(uint64(spanLen)) + spanLen
}

func invRecordLen(id uint32) int {
	return 1 + uvarintLen(uint64(id))
}

func litChunkOverhead(spanLen int) int {
	if spanLen <= 127 {
		return 1
	}
	return 1 + uvarintLen(uint64(spanLen))
}
