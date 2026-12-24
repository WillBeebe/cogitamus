// Package runtime implements Ada 07 Track E Waves 1-2:
//   - E1: Give final work priority (bounded admission, per-stage backpressure,
//     proactive cancellation, real slot reclamation tracking for 1 Whisper + 1 Qwen slot).
//   - E2: Send just the new audio (verified prefix digest + incremental tail with
//     exact Blackman-windowed sinc resampling carry-over, NexumAudioPacketV1 fixtures,
//     loss/reorder/duplicate/truncation recovery, and single full-WAV fallback).
package runtime

import "github.com/WillBeebe/cogitamus/lab/ada/runtime/internal/rtpolicy"

//go:generate sh -c "mkdir -p internal/rtpolicy && faric go -package rtpolicy policy.fari > internal/rtpolicy/policy_gen.go"

const maxPolicyCount = 1_000_000_000

func approved(ok bool, err error) bool { return err == nil && ok }

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return rtpolicy.SourceSHA256
}

// AdmitSpeculativeJob evaluates the Fari 4 admit_speculative_job refrain.
// Denies preview whenever speculation is disabled, a final is waiting, queue depth
// reaches or exceeds the limit, slot capacity is uncertain, reclamation is pending,
// or the target slot is busy. Negative or out-of-range counts fail closed.
func AdmitSpeculativeJob(
	specEnabled, finalWaiting bool,
	queueDepth, queueLimit int,
	slotUncertain, reclamationPending, slotBusy bool,
) bool {
	if queueDepth < 0 || queueLimit < 0 || queueDepth > maxPolicyCount || queueLimit > maxPolicyCount {
		return false
	}
	return approved(rtpolicy.AdmitSpeculativeJob(
		specEnabled,
		finalWaiting,
		uint64(queueDepth),
		uint64(queueLimit),
		slotUncertain,
		reclamationPending,
		slotBusy,
	))
}

// ShouldSkipPreview evaluates the Fari 4 should_skip_preview refrain (E1 fallback).
func ShouldSkipPreview(finalWaiting, capacityUncertain, reclamationPending bool) bool {
	return approved(rtpolicy.ShouldSkipPreview(finalWaiting, capacityUncertain, reclamationPending))
}

// DecideAudioReuse evaluates the Fari 4 decide_audio_reuse refrain (E2).
// Requires exact prefix digest and reconstructed WAV match, zero missing or
// truncated chunks, valid resampling join context, and valid canonical WAV.
// Negative or out-of-range counts fail closed.
func DecideAudioReuse(
	prefixDigestMatch, wavExactMatch bool,
	missingChunks, truncatedChunks int,
	resampleCtxValid, wavValid bool,
) bool {
	if missingChunks < 0 || truncatedChunks < 0 || missingChunks > maxPolicyCount || truncatedChunks > maxPolicyCount {
		return false
	}
	return approved(rtpolicy.DecideAudioReuse(
		prefixDigestMatch,
		wavExactMatch,
		uint64(missingChunks),
		uint64(truncatedChunks),
		resampleCtxValid,
		wavValid,
	))
}

// ShouldRequestFullWAVOnce evaluates the Fari 4 should_request_full_wav_once refrain (E2 fallback).
func ShouldRequestFullWAVOnce(reuseApproved, fullWAVAlreadyRequested bool) bool {
	return approved(rtpolicy.ShouldRequestFullWavOnce(reuseApproved, fullWAVAlreadyRequested))
}

// Pure Go reference implementations retained for Go-vs-Fari equivalence tests.
func admitSpeculativeJobRef(
	specEnabled, finalWaiting bool,
	queueDepth, queueLimit int,
	slotUncertain, reclamationPending, slotBusy bool,
) bool {
	if queueDepth < 0 || queueLimit < 0 || queueDepth > maxPolicyCount || queueLimit > maxPolicyCount {
		return false
	}
	return specEnabled &&
		!finalWaiting &&
		queueLimit > 0 &&
		queueDepth < queueLimit &&
		!slotUncertain &&
		!reclamationPending &&
		!slotBusy
}

func shouldSkipPreviewRef(finalWaiting, capacityUncertain, reclamationPending bool) bool {
	return finalWaiting || capacityUncertain || reclamationPending
}

func decideAudioReuseRef(
	prefixDigestMatch, wavExactMatch bool,
	missingChunks, truncatedChunks int,
	resampleCtxValid, wavValid bool,
) bool {
	if missingChunks < 0 || truncatedChunks < 0 || missingChunks > maxPolicyCount || truncatedChunks > maxPolicyCount {
		return false
	}
	return prefixDigestMatch &&
		wavExactMatch &&
		missingChunks == 0 &&
		truncatedChunks == 0 &&
		resampleCtxValid &&
		wavValid
}

func shouldRequestFullWAVOnceRef(reuseApproved, fullWAVAlreadyRequested bool) bool {
	return !reuseApproved && !fullWAVAlreadyRequested
}
