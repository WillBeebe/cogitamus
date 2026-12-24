// Package turn implements the Ada 07 server-side session lifecycle, isolated
// speculative draft registry, deterministic fake ASR/LLM/renderer providers,
// Fari-backed state-transition policies, and HTTP/NDJSON + relay protocol.
package turn

import "github.com/WillBeebe/cogitamus/lab/ada/turn/internal/turnpolicy"

//go:generate sh -c "mkdir -p internal/turnpolicy && faric go -package turnpolicy policy.fari > internal/turnpolicy/policy_gen.go"

const maxPolicyCount = 1_000_000_000

func approved(ok bool, err error) bool { return err == nil && ok }

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return turnpolicy.SourceSHA256
}

// AdmitPreview evaluates the Fari 4 admit_preview refrain. Negative or out-of-range counts fail closed.
func AdmitPreview(
	specEnabled bool,
	activeDrafts, maxDrafts, attempts, maxAttempts int,
	finalOrAckPending, fenced, expired, wavValid bool,
) bool {
	if activeDrafts < 0 || maxDrafts < 0 || attempts < 0 || maxAttempts < 0 ||
		activeDrafts > maxPolicyCount || maxDrafts > maxPolicyCount ||
		attempts > maxPolicyCount || maxAttempts > maxPolicyCount {
		return false
	}
	return approved(turnpolicy.AdmitPreview(
		specEnabled,
		uint64(activeDrafts),
		uint64(maxDrafts),
		uint64(attempts),
		uint64(maxAttempts),
		finalOrAckPending,
		fenced,
		expired,
		wavValid,
	))
}

// CanPromote evaluates the Fari 4 can_promote refrain.
func CanPromote(
	draftPresent, revisionMatch, genMatch, contextMatch, modelMatch, promptMatch,
	wavExactMatch, fenced, expired, alreadyPromoted bool,
) bool {
	return approved(turnpolicy.CanPromote(
		draftPresent,
		revisionMatch,
		genMatch,
		contextMatch,
		modelMatch,
		promptMatch,
		wavExactMatch,
		fenced,
		expired,
		alreadyPromoted,
	))
}

// CanCommitAck evaluates the Fari 4 can_commit_ack refrain.
func CanCommitAck(turnFinished, playbackOK, alreadyAcked, stopped, cleared, epochMatch bool) bool {
	return approved(turnpolicy.CanCommitAck(
		turnFinished,
		playbackOK,
		alreadyAcked,
		stopped,
		cleared,
		epochMatch,
	))
}

// CanAcceptPresented evaluates the Fari 4 can_accept_presented refrain.
func CanAcceptPresented(isDraft, epochMatch, turnValid bool) bool {
	return approved(turnpolicy.CanAcceptPresented(isDraft, epochMatch, turnValid))
}

// CanRetryAdopted evaluates the Fari 4 can_retry_adopted refrain. Negative counts fail closed.
func CanRetryAdopted(firstEventEmitted bool, retriesUsed int) bool {
	if retriesUsed < 0 || retriesUsed > maxPolicyCount {
		return false
	}
	return approved(turnpolicy.CanRetryAdopted(firstEventEmitted, uint64(retriesUsed)))
}

// Pure Go reference implementations retained for Go-vs-Fari equivalence tests.
func admitPreviewRef(
	specEnabled bool,
	activeDrafts, maxDrafts, attempts, maxAttempts int,
	finalOrAckPending, fenced, expired, wavValid bool,
) bool {
	if activeDrafts < 0 || maxDrafts < 0 || attempts < 0 || maxAttempts < 0 ||
		activeDrafts > maxPolicyCount || maxDrafts > maxPolicyCount ||
		attempts > maxPolicyCount || maxAttempts > maxPolicyCount {
		return false
	}
	return specEnabled &&
		activeDrafts < maxDrafts &&
		attempts < maxAttempts &&
		!finalOrAckPending &&
		!fenced &&
		!expired &&
		wavValid
}

func canPromoteRef(
	draftPresent, revisionMatch, genMatch, contextMatch, modelMatch, promptMatch,
	wavExactMatch, fenced, expired, alreadyPromoted bool,
) bool {
	return draftPresent &&
		revisionMatch &&
		genMatch &&
		contextMatch &&
		modelMatch &&
		promptMatch &&
		wavExactMatch &&
		!fenced &&
		!expired &&
		!alreadyPromoted
}

func canCommitAckRef(turnFinished, playbackOK, alreadyAcked, stopped, cleared, epochMatch bool) bool {
	return turnFinished && playbackOK && !alreadyAcked && !stopped && !cleared && epochMatch
}

func canAcceptPresentedRef(isDraft, epochMatch, turnValid bool) bool {
	return !isDraft && epochMatch && turnValid
}

func canRetryAdoptedRef(firstEventEmitted bool, retriesUsed int) bool {
	if retriesUsed < 0 || retriesUsed > maxPolicyCount {
		return false
	}
	return !firstEventEmitted && retriesUsed == 0
}
