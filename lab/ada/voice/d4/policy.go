// Package d4 implements Ada Track D Wave 4 ("D4 · Shape Ada's delivery"):
// bounded expressive voice delivery driven by explicit approved dialogue acts
// (encouragement, correction, curiosity, reassurance, and neutral fallback)
// across all 64 browser voice specialists, with matched -20.0 dBFS loudness,
// unfamiliar-name and strong-sibilant coverage, separate harshness and fatigue
// reporting, strict rejection of unknown styles, personal-trait inference, and
// named-person mimicry, and Fari 4 compiled policy guards.
package d4

import "github.com/WillBeebe/cogitamus/lab/ada/voice/d4/internal/d4policy"

//go:generate sh -c "mkdir -p internal/d4policy && faric go -package d4policy policy.fari > internal/d4policy/policy_gen.go"

const (
	maxPolicyStyleID = 100
	maxPolicyCount   = 1_000_000_000
	maxPolicyMillis  = 60_000

	// Canonical Fari 4 StyleID codes for the 5 explicitly approved delivery styles.
	StyleIDNeutral       = 0
	StyleIDEncouragement = 1
	StyleIDCorrection    = 2
	StyleIDCuriosity     = 3
	StyleIDReassurance   = 4
	StyleIDUnknown       = 99

	// MaxExtraMedianGenMS is the SWARM.md D4 ceiling on extra median generation time vs neutral.
	MaxExtraMedianGenMS = 40

	// MinRequiredListeners is the SWARM.md D4 minimum blind human listener count (3).
	MinRequiredListeners = 3

	// MinMajorityPreferences is the SWARM.md D4 floor on utterance-majority preferences (16/24).
	MinMajorityPreferences = 16
)

func approved(ok bool, err error) bool { return err == nil && ok }

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return d4policy.SourceSHA256
}

// IsApprovedStyle evaluates the Fari 4 is_approved_style refrain.
// Only style IDs 0..4 (neutral, encouragement, correction, curiosity, reassurance)
// with infersPersonalTrait == false and mimicsNamedPerson == false are approved.
// Negative or out-of-range style IDs fail closed.
func IsApprovedStyle(styleID int, infersPersonalTrait, mimicsNamedPerson bool) bool {
	if styleID < 0 || styleID > maxPolicyStyleID {
		return false
	}
	return approved(d4policy.IsApprovedStyle(
		uint64(styleID),
		infersPersonalTrait,
		mimicsNamedPerson,
	))
}

// OfflineD4Ready evaluates the Fari 4 offline_d4_ready refrain
// (0 clipping, 0 critical-word errors, <= 40 ms extra median generation time).
func OfflineD4Ready(clippedSamples, wordErrors, extraGenMS int) bool {
	if clippedSamples < 0 || clippedSamples > maxPolicyCount ||
		wordErrors < 0 || wordErrors > maxPolicyCount ||
		extraGenMS < 0 || extraGenMS > maxPolicyMillis {
		return false
	}
	return approved(d4policy.OfflineD4Ready(
		uint64(clippedSamples),
		uint64(wordErrors),
		uint64(extraGenMS),
	))
}

// AcceptD4Advancement evaluates the Fari 4 accept_d4_advancement refrain.
// Requires 0 clipping, 0 critical-word loss, <= 40 ms extra median generation time,
// >= 3 human listeners, and >= 16/24 utterance-majority preferences.
// Returns false whenever listeners < 3 or any input is negative/out-of-range.
func AcceptD4Advancement(clippedSamples, wordErrors, extraGenMS, listeners, majorityWins int) bool {
	if clippedSamples < 0 || clippedSamples > maxPolicyCount ||
		wordErrors < 0 || wordErrors > maxPolicyCount ||
		extraGenMS < 0 || extraGenMS > maxPolicyMillis ||
		listeners < 0 || listeners > maxPolicyCount ||
		majorityWins < 0 || majorityWins > maxPolicyCount {
		return false
	}
	return approved(d4policy.AcceptD4Advancement(
		uint64(clippedSamples),
		uint64(wordErrors),
		uint64(extraGenMS),
		uint64(listeners),
		uint64(majorityWins),
	))
}

// Pure Go reference implementations retained for Go-vs-Fari corpus equivalence tests.
func isApprovedStyleRef(styleID int, infersPersonalTrait, mimicsNamedPerson bool) bool {
	if styleID < 0 || styleID > maxPolicyStyleID {
		return false
	}
	return styleID <= StyleIDReassurance && !infersPersonalTrait && !mimicsNamedPerson
}

func offlineD4ReadyRef(clippedSamples, wordErrors, extraGenMS int) bool {
	if clippedSamples < 0 || clippedSamples > maxPolicyCount ||
		wordErrors < 0 || wordErrors > maxPolicyCount ||
		extraGenMS < 0 || extraGenMS > maxPolicyMillis {
		return false
	}
	return clippedSamples == 0 && wordErrors == 0 && extraGenMS <= MaxExtraMedianGenMS
}

func acceptD4AdvancementRef(clippedSamples, wordErrors, extraGenMS, listeners, majorityWins int) bool {
	if clippedSamples < 0 || clippedSamples > maxPolicyCount ||
		wordErrors < 0 || wordErrors > maxPolicyCount ||
		extraGenMS < 0 || extraGenMS > maxPolicyMillis ||
		listeners < 0 || listeners > maxPolicyCount ||
		majorityWins < 0 || majorityWins > maxPolicyCount {
		return false
	}
	return clippedSamples == 0 &&
		wordErrors == 0 &&
		extraGenMS <= MaxExtraMedianGenMS &&
		listeners >= MinRequiredListeners &&
		majorityWins >= MinMajorityPreferences
}
