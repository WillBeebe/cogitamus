// Package c4 implements Track C Wave 4 from lab/ada/SWARM.md:
//   - C4 · Grow a temporary vocabulary (Living glyphs): session-scoped Fari
//     side-channel temporary dictionary with repeat-based admission, bounded
//     fixed and LRU-reallocated caps (256, 4096, 200000), explicit literal
//     escape frames, epoch tagging via D3 SideChannelEpoch, cold-decoder
//     sync/reset protocol, C3 ContextPacket consumption, and strict zero-leak
//     literal-only delivery to Qwen.
package c4

import (
	"github.com/WillBeebe/cogitamus/lab/ada/memory/c4/internal/c4policy"
)

//go:generate sh -c "mkdir -p internal/c4policy && faric go -package c4policy policy.fari > internal/c4policy/policy_gen.go"

const (
	// MaxPolicyRepeatCount is the upper bound of RepeatCount in policy.fari.
	MaxPolicyRepeatCount uint64 = 1_000_000

	// MaxPolicyEntryCount is the upper bound of EntryCount in policy.fari.
	MaxPolicyEntryCount uint64 = 1_000_000

	// MaxPolicyBasisPoints is the upper bound of BasisPoints in policy.fari.
	MaxPolicyBasisPoints uint64 = 100_000

	// MaxPolicySessionCount is the upper bound of SessionCount in policy.fari.
	MaxPolicySessionCount uint64 = 10_000

	// DefaultMinRepeats is the repeat-based admission threshold (admit on 2nd occurrence).
	DefaultMinRepeats = 2

	// C4MinRepeatedSavingsPct is the SWARM.md C4 advancement floor on repeated topics (>= 15%).
	C4MinRepeatedSavingsPct = 15.0

	// C4MaxNovelExpansionPct is the SWARM.md C4 ceiling on novel input literal-escape expansion (<= 5%).
	C4MaxNovelExpansionPct = 5.0

	// C4MinSessions is the SWARM.md C4 required session replay count (30 sessions).
	C4MinSessions = 30
)

// PolicySHA256 returns the exact SHA-256 digest embedded by faric from policy.fari.
func PolicySHA256() string {
	return c4policy.SourceSHA256
}

// AdmitGlyphInput bundles the 7 inputs evaluated by can_admit_glyph in Fari 4
// and its pure-Go reference mirror.
type AdmitGlyphInput struct {
	Enabled          bool
	RepeatCount      uint64
	MinRepeats       uint64
	Entries          uint64
	Cap              uint64
	ApprovedCategory bool
	IsQwenPrompt     bool
}

// CanAdmitGlyph evaluates the compiled Fari 4 refrain can_admit_glyph.
func CanAdmitGlyph(in AdmitGlyphInput) (bool, error) {
	return c4policy.CanAdmitGlyph(
		in.Enabled,
		in.RepeatCount,
		in.MinRepeats,
		in.Entries,
		in.Cap,
		in.ApprovedCategory,
		in.IsQwenPrompt,
	)
}

// CanAdmitGlyphGo is the pure-Go reference mirror of can_admit_glyph.
func CanAdmitGlyphGo(in AdmitGlyphInput) bool {
	if !in.Enabled || in.IsQwenPrompt || !in.ApprovedCategory {
		return false
	}
	if in.MinRepeats < 2 || in.RepeatCount < in.MinRepeats {
		return false
	}
	if in.Cap == 0 || in.Entries >= in.Cap {
		return false
	}
	return true
}

// ResolveGlyphInput bundles the 3 inputs evaluated by can_resolve_glyph.
type ResolveGlyphInput struct {
	SameSession bool
	EpochMatch  bool
	GlyphKnown  bool
}

// CanResolveGlyph evaluates the compiled Fari 4 refrain can_resolve_glyph.
func CanResolveGlyph(in ResolveGlyphInput) (bool, error) {
	return c4policy.CanResolveGlyph(in.SameSession, in.EpochMatch, in.GlyphKnown)
}

// CanResolveGlyphGo is the pure-Go reference mirror of can_resolve_glyph.
func CanResolveGlyphGo(in ResolveGlyphInput) bool {
	return in.SameSession && in.EpochMatch && in.GlyphKnown
}

// LiteralEscapeInput bundles the 5 inputs evaluated by must_emit_literal.
type LiteralEscapeInput struct {
	Enabled      bool
	IsQwenPrompt bool
	GlyphKnown   bool
	SameSession  bool
	EpochMatch   bool
}

// MustEmitLiteral evaluates the compiled Fari 4 refrain must_emit_literal.
func MustEmitLiteral(in LiteralEscapeInput) (bool, error) {
	return c4policy.MustEmitLiteral(
		in.Enabled,
		in.IsQwenPrompt,
		in.GlyphKnown,
		in.SameSession,
		in.EpochMatch,
	)
}

// MustEmitLiteralGo is the pure-Go reference mirror of must_emit_literal.
func MustEmitLiteralGo(in LiteralEscapeInput) bool {
	return in.IsQwenPrompt || !in.Enabled || !in.GlyphKnown || !in.SameSession || !in.EpochMatch
}

// EvictLRUInput bundles the 4 inputs evaluated by can_evict_lru.
type EvictLRUInput struct {
	Enabled      bool
	AllowRealloc bool
	Entries      uint64
	Cap          uint64
}

// CanEvictLRU evaluates the compiled Fari 4 refrain can_evict_lru.
func CanEvictLRU(in EvictLRUInput) (bool, error) {
	return c4policy.CanEvictLru(in.Enabled, in.AllowRealloc, in.Entries, in.Cap)
}

// CanEvictLRUGo is the pure-Go reference mirror of can_evict_lru.
func CanEvictLRUGo(in EvictLRUInput) bool {
	return in.Enabled && in.AllowRealloc && in.Cap > 0 && in.Entries >= in.Cap
}

// AdvancementInput bundles the C4 gate metrics evaluated by accept_c4_advancement.
type AdvancementInput struct {
	SessionsReplayed    uint64
	RoundTripMismatches uint64
	CrossSessionReuses  uint64
	StaleEpochReuses    uint64
	QwenGlyphLeaks      uint64
	ColdDecoderFailures uint64
	RepeatedSavingsBPS  uint64
	NovelExpansionBPS   uint64
}

// AcceptC4Advancement evaluates the compiled Fari 4 refrain accept_c4_advancement.
func AcceptC4Advancement(in AdvancementInput) (bool, error) {
	return c4policy.AcceptC4Advancement(
		in.SessionsReplayed,
		in.RoundTripMismatches,
		in.CrossSessionReuses,
		in.StaleEpochReuses,
		in.QwenGlyphLeaks,
		in.ColdDecoderFailures,
		in.RepeatedSavingsBPS,
		in.NovelExpansionBPS,
	)
}

// AcceptC4AdvancementGo is the pure-Go reference mirror of accept_c4_advancement.
func AcceptC4AdvancementGo(in AdvancementInput) bool {
	return in.SessionsReplayed >= C4MinSessions &&
		in.RoundTripMismatches == 0 &&
		in.CrossSessionReuses == 0 &&
		in.StaleEpochReuses == 0 &&
		in.QwenGlyphLeaks == 0 &&
		in.ColdDecoderFailures == 0 &&
		in.RepeatedSavingsBPS >= 1500 &&
		in.NovelExpansionBPS <= 500
}
