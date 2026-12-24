// Package voice implements Ada Track D Waves 1-2:
//   - D1 ("Carry a thought across clauses"): 64 browser voice specialists across
//     8 groups, deterministic parametric 16 kHz PCM16 synthesis, loudness matching,
//     and clause-join prosody continuity comparison (reset vs persistent vs lookahead).
//   - D2 ("Measure Fari precision"): 8-axis per-phone control quantization across
//     64 / 1000 / 100000 / 1000000 levels and mixed-width encoding vs the frozen
//     million.Word (1,000,000 x 8, 20 bytes/word) baseline with version/scale headers.
package voice

import "github.com/WillBeebe/cogitamus/lab/ada/voice/internal/voicepolicy"

//go:generate sh -c "mkdir -p internal/voicepolicy && faric go -package voicepolicy policy.fari > internal/voicepolicy/policy_gen.go"

const (
	maxPolicyCount       = 1_000_000_000
	maxPolicyBasisPoints = 10_000
	maxPolicyMilliHz     = 1_000_000
	maxPolicyCentiDB     = 10_000
	maxPolicyMillis      = 60_000

	// MaxFirstBufferCostMS is the SWARM.md D1 ceiling on median first-buffer latency cost.
	MaxFirstBufferCostMS = 50

	// MinD2ByteSavingsBPS is the SWARM.md D2 floor on serialized byte savings (20.00%).
	MinD2ByteSavingsBPS = 2000

	// MinRequiredListeners is the SWARM.md minimum blind human listener count (3).
	MinRequiredListeners = 3
)

func approved(ok bool, err error) bool { return err == nil && ok }

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return voicepolicy.SourceSHA256
}

// AcceptProsodyJoin evaluates the Fari 4 D1 join-continuity guard. Negative or
// out-of-range metrics fail closed.
func AcceptProsodyJoin(
	f0JumpMilliHz, maxF0JumpMilliHz int,
	energyJumpCentiDB, maxEnergyJumpCentiDB int,
	firstBufferCostMS, maxFirstBufferMS int,
	clippedSamples, criticalWordErrors int,
) bool {
	if f0JumpMilliHz < 0 || maxF0JumpMilliHz < 0 ||
		f0JumpMilliHz > maxPolicyMilliHz || maxF0JumpMilliHz > maxPolicyMilliHz ||
		energyJumpCentiDB < 0 || maxEnergyJumpCentiDB < 0 ||
		energyJumpCentiDB > maxPolicyCentiDB || maxEnergyJumpCentiDB > maxPolicyCentiDB ||
		firstBufferCostMS < 0 || maxFirstBufferMS < 0 ||
		firstBufferCostMS > maxPolicyMillis || maxFirstBufferMS > maxPolicyMillis ||
		clippedSamples < 0 || criticalWordErrors < 0 ||
		clippedSamples > maxPolicyCount || criticalWordErrors > maxPolicyCount {
		return false
	}
	return approved(voicepolicy.AcceptProsodyJoin(
		uint64(f0JumpMilliHz),
		uint64(maxF0JumpMilliHz),
		uint64(energyJumpCentiDB),
		uint64(maxEnergyJumpCentiDB),
		uint64(firstBufferCostMS),
		uint64(maxFirstBufferMS),
		uint64(clippedSamples),
		uint64(criticalWordErrors),
	))
}

// AcceptD1Advancement evaluates the Fari 4 D1 full advancement gate.
// Returns false whenever listenerCount < 3.
func AcceptD1Advancement(
	listenerCount, majorityPreferences, totalUtterances int,
	criticalWordErrors, clippedSamples, medianFirstBufferCostMS int,
) bool {
	if listenerCount < 0 || majorityPreferences < 0 || totalUtterances < 0 ||
		criticalWordErrors < 0 || clippedSamples < 0 || medianFirstBufferCostMS < 0 ||
		listenerCount > maxPolicyCount || majorityPreferences > maxPolicyCount ||
		totalUtterances > maxPolicyCount || criticalWordErrors > maxPolicyCount ||
		clippedSamples > maxPolicyCount || medianFirstBufferCostMS > maxPolicyMillis {
		return false
	}
	return approved(voicepolicy.AcceptD1Advancement(
		uint64(listenerCount),
		uint64(majorityPreferences),
		uint64(totalUtterances),
		uint64(criticalWordErrors),
		uint64(clippedSamples),
		uint64(medianFirstBufferCostMS),
	))
}

// AcceptPrecisionReduction evaluates the Fari 4 D2 quantization safety and
// advancement gate. Returns false (pending) whenever listenerCount < 3.
func AcceptPrecisionReduction(
	byteSavingsBPS int,
	rangeErrors, decodeErrors, wordErrors int,
	listenerCount, majorityLosses, maxMajorityLosses int,
) bool {
	if byteSavingsBPS < 0 || byteSavingsBPS > maxPolicyBasisPoints ||
		rangeErrors < 0 || decodeErrors < 0 || wordErrors < 0 ||
		listenerCount < 0 || majorityLosses < 0 || maxMajorityLosses < 0 ||
		rangeErrors > maxPolicyCount || decodeErrors > maxPolicyCount ||
		wordErrors > maxPolicyCount || listenerCount > maxPolicyCount ||
		majorityLosses > maxPolicyCount || maxMajorityLosses > maxPolicyCount {
		return false
	}
	return approved(voicepolicy.AcceptPrecisionReduction(
		uint64(byteSavingsBPS),
		uint64(rangeErrors),
		uint64(decodeErrors),
		uint64(wordErrors),
		uint64(listenerCount),
		uint64(majorityLosses),
		uint64(maxMajorityLosses),
	))
}

// OfflinePrecisionReady evaluates the Fari 4 D2 offline readiness check
// (>= 20% byte savings, zero range/decode/word errors).
func OfflinePrecisionReady(byteSavingsBPS, rangeErrors, decodeErrors, wordErrors int) bool {
	if byteSavingsBPS < 0 || byteSavingsBPS > maxPolicyBasisPoints ||
		rangeErrors < 0 || decodeErrors < 0 || wordErrors < 0 ||
		rangeErrors > maxPolicyCount || decodeErrors > maxPolicyCount || wordErrors > maxPolicyCount {
		return false
	}
	return approved(voicepolicy.OfflinePrecisionReady(
		uint64(byteSavingsBPS),
		uint64(rangeErrors),
		uint64(decodeErrors),
		uint64(wordErrors),
	))
}

// Pure Go reference implementations retained for Go-vs-Fari corpus equivalence tests.
func acceptProsodyJoinRef(
	f0JumpMilliHz, maxF0JumpMilliHz int,
	energyJumpCentiDB, maxEnergyJumpCentiDB int,
	firstBufferCostMS, maxFirstBufferMS int,
	clippedSamples, criticalWordErrors int,
) bool {
	if f0JumpMilliHz < 0 || maxF0JumpMilliHz < 0 ||
		f0JumpMilliHz > maxPolicyMilliHz || maxF0JumpMilliHz > maxPolicyMilliHz ||
		energyJumpCentiDB < 0 || maxEnergyJumpCentiDB < 0 ||
		energyJumpCentiDB > maxPolicyCentiDB || maxEnergyJumpCentiDB > maxPolicyCentiDB ||
		firstBufferCostMS < 0 || maxFirstBufferMS < 0 ||
		firstBufferCostMS > maxPolicyMillis || maxFirstBufferMS > maxPolicyMillis ||
		clippedSamples < 0 || criticalWordErrors < 0 ||
		clippedSamples > maxPolicyCount || criticalWordErrors > maxPolicyCount {
		return false
	}
	return f0JumpMilliHz <= maxF0JumpMilliHz &&
		energyJumpCentiDB <= maxEnergyJumpCentiDB &&
		firstBufferCostMS <= maxFirstBufferMS &&
		maxFirstBufferMS <= MaxFirstBufferCostMS &&
		clippedSamples == 0 &&
		criticalWordErrors == 0
}

func acceptD1AdvancementRef(
	listenerCount, majorityPreferences, totalUtterances int,
	criticalWordErrors, clippedSamples, medianFirstBufferCostMS int,
) bool {
	if listenerCount < 0 || majorityPreferences < 0 || totalUtterances < 0 ||
		criticalWordErrors < 0 || clippedSamples < 0 || medianFirstBufferCostMS < 0 ||
		listenerCount > maxPolicyCount || majorityPreferences > maxPolicyCount ||
		totalUtterances > maxPolicyCount || criticalWordErrors > maxPolicyCount ||
		clippedSamples > maxPolicyCount || medianFirstBufferCostMS > maxPolicyMillis {
		return false
	}
	return listenerCount >= MinRequiredListeners &&
		totalUtterances >= 24 &&
		majorityPreferences >= 16 &&
		criticalWordErrors == 0 &&
		clippedSamples == 0 &&
		medianFirstBufferCostMS <= MaxFirstBufferCostMS
}

func acceptPrecisionReductionRef(
	byteSavingsBPS int,
	rangeErrors, decodeErrors, wordErrors int,
	listenerCount, majorityLosses, maxMajorityLosses int,
) bool {
	if byteSavingsBPS < 0 || byteSavingsBPS > maxPolicyBasisPoints ||
		rangeErrors < 0 || decodeErrors < 0 || wordErrors < 0 ||
		listenerCount < 0 || majorityLosses < 0 || maxMajorityLosses < 0 ||
		rangeErrors > maxPolicyCount || decodeErrors > maxPolicyCount ||
		wordErrors > maxPolicyCount || listenerCount > maxPolicyCount ||
		majorityLosses > maxPolicyCount || maxMajorityLosses > maxPolicyCount {
		return false
	}
	return byteSavingsBPS >= MinD2ByteSavingsBPS &&
		rangeErrors == 0 &&
		decodeErrors == 0 &&
		wordErrors == 0 &&
		listenerCount >= MinRequiredListeners &&
		maxMajorityLosses <= 2 &&
		majorityLosses <= maxMajorityLosses
}

func offlinePrecisionReadyRef(byteSavingsBPS, rangeErrors, decodeErrors, wordErrors int) bool {
	if byteSavingsBPS < 0 || byteSavingsBPS > maxPolicyBasisPoints ||
		rangeErrors < 0 || decodeErrors < 0 || wordErrors < 0 ||
		rangeErrors > maxPolicyCount || decodeErrors > maxPolicyCount || wordErrors > maxPolicyCount {
		return false
	}
	return byteSavingsBPS >= MinD2ByteSavingsBPS &&
		rangeErrors == 0 &&
		decodeErrors == 0 &&
		wordErrors == 0
}
