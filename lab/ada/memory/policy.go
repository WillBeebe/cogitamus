// Package memory implements Track C Waves 1–2 from lab/ada/SWARM.md:
//   - C1 · Recognize repeated questions (session-local semantic question matcher
//     over normalized question kind, topic, and missing slot, with open_topic
//     pinned and abstention on uncertain general matches).
//   - C2 · Remember corrections (bounded RAM-only FactIndex capped at 32 records
//     per conversation with supersession pointers, ack-only commits, hypothetical
//     and draft isolation, Clear epoch bumps, and cross-session isolation).
package memory

import (
	"github.com/WillBeebe/cogitamus/lab/ada/memory/internal/mempolicy"
)

//go:generate sh -c "faric go -package mempolicy policy.fari > internal/mempolicy/policy_gen.go"

const (
	// MaxFactRecords is the hard RAM cap on fact records per conversation.
	MaxFactRecords = 32

	// DefaultBlockThresholdPPM is the minimum normalized slot-match score
	// (0.85 = 850,000 ppm) required to block a general repeated question.
	DefaultBlockThresholdPPM uint64 = 850_000

	// DefaultAbstainFloorPPM is the lower bound of the uncertain general-match
	// band [450,000, 850,000) ppm that resolves by abstaining rather than
	// silently blocking an essential control.
	DefaultAbstainFloorPPM uint64 = 450_000
)

// RepeatAction is the public decision outcome for C1 repeat gating.
type RepeatAction string

const (
	ActionAllow   RepeatAction = "allow"
	ActionBlock   RepeatAction = "block"
	ActionAbstain RepeatAction = "abstain"
)

// PolicySHA256 returns the exact SHA-256 digest embedded by faric from policy.fari.
func PolicySHA256() string {
	return mempolicy.SourceSHA256
}

// RepeatGateInput bundles all inputs evaluated by decide_repeat_block in Fari 4
// and its Go reference mirror.
type RepeatGateInput struct {
	Enabled               bool
	OpenTopicPinned       bool
	OpenTopicIneligible   bool
	IsQuoteOrReported     bool
	IsUserRequestedRepeat bool
	IsTopicClarification  bool
	HasPriorQuestion      bool
	SlotMatchPPM          uint64
	BlockThresholdPPM     uint64
	AbstainFloorPPM       uint64
	FallbackF1Only        bool
}

// DecideRepeatBlock evaluates the compiled Fari 4 refrain decide_repeat_block.
func DecideRepeatBlock(in RepeatGateInput) (RepeatAction, error) {
	act, err := mempolicy.DecideRepeatBlock(
		in.Enabled,
		in.OpenTopicPinned,
		in.OpenTopicIneligible,
		in.IsQuoteOrReported,
		in.IsUserRequestedRepeat,
		in.IsTopicClarification,
		in.HasPriorQuestion,
		in.SlotMatchPPM,
		in.BlockThresholdPPM,
		in.AbstainFloorPPM,
		in.FallbackF1Only,
	)
	if err != nil {
		return ActionAllow, err
	}
	return repeatActionFromFari(act), nil
}

// DecideRepeatBlockGo is the pure-Go reference implementation of decide_repeat_block,
// verified for 100% parity against the compiled Fari 4 refrain in tests.
func DecideRepeatBlockGo(in RepeatGateInput) RepeatAction {
	if !in.Enabled {
		return ActionAllow
	}
	if in.IsQuoteOrReported || in.IsUserRequestedRepeat || in.IsTopicClarification {
		return ActionAllow
	}
	if in.OpenTopicPinned {
		if in.OpenTopicIneligible {
			return ActionBlock
		}
		return ActionAllow
	}
	if in.FallbackF1Only {
		return ActionAllow
	}
	if !in.HasPriorQuestion {
		return ActionAllow
	}
	if in.SlotMatchPPM >= in.BlockThresholdPPM {
		return ActionBlock
	}
	if in.SlotMatchPPM >= in.AbstainFloorPPM {
		return ActionAbstain
	}
	return ActionAllow
}

func repeatActionFromFari(a mempolicy.RepeatAction) RepeatAction {
	switch a {
	case mempolicy.RepeatActionBlock:
		return ActionBlock
	case mempolicy.RepeatActionAbstain:
		return ActionAbstain
	default:
		return ActionAllow
	}
}

// FactCommitInput bundles all inputs evaluated by can_commit_fact in Fari 4
// and its Go reference mirror.
type FactCommitInput struct {
	TurnAcked        bool
	IsDraft          bool
	IsHypothetical   bool
	IsInterrupted    bool
	SessionMatch     bool
	EpochMatch       bool
	ResultingRecords uint64
	MaxRecords       uint64
}

// CanCommitFact evaluates the compiled Fari 4 refrain can_commit_fact.
func CanCommitFact(in FactCommitInput) (bool, error) {
	return mempolicy.CanCommitFact(
		in.TurnAcked,
		in.IsDraft,
		in.IsHypothetical,
		in.IsInterrupted,
		in.SessionMatch,
		in.EpochMatch,
		in.ResultingRecords,
		in.MaxRecords,
	)
}

// CanCommitFactGo is the pure-Go reference mirror of can_commit_fact.
func CanCommitFactGo(in FactCommitInput) bool {
	return in.TurnAcked &&
		!in.IsDraft &&
		!in.IsHypothetical &&
		!in.IsInterrupted &&
		in.SessionMatch &&
		in.EpochMatch &&
		in.MaxRecords > 0 &&
		in.MaxRecords <= MaxFactRecords &&
		in.ResultingRecords <= in.MaxRecords
}

// ShouldEvictFact evaluates the compiled Fari 4 refrain should_evict_fact.
func ShouldEvictFact(currentRecords, maxRecords uint64, addingNew bool) (bool, error) {
	return mempolicy.ShouldEvictFact(currentRecords, maxRecords, addingNew)
}

// ShouldEvictFactGo is the pure-Go reference mirror of should_evict_fact.
func ShouldEvictFactGo(currentRecords, maxRecords uint64, addingNew bool) bool {
	return addingNew && maxRecords > 0 && currentRecords >= maxRecords
}

// FactCurrentInput bundles all inputs evaluated by is_fact_current in Fari 4
// and its Go reference mirror.
type FactCurrentInput struct {
	IsActive     bool
	IsSuperseded bool
	IsCleared    bool
	SessionMatch bool
	EpochMatch   bool
}

// IsFactCurrent evaluates the compiled Fari 4 refrain is_fact_current.
func IsFactCurrent(in FactCurrentInput) (bool, error) {
	return mempolicy.IsFactCurrent(
		in.IsActive,
		in.IsSuperseded,
		in.IsCleared,
		in.SessionMatch,
		in.EpochMatch,
	)
}

// IsFactCurrentGo is the pure-Go reference mirror of is_fact_current.
func IsFactCurrentGo(in FactCurrentInput) bool {
	return in.IsActive && !in.IsSuperseded && !in.IsCleared && in.SessionMatch && in.EpochMatch
}
