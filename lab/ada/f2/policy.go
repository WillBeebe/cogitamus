// Package f2 implements F2 ("Make the first word safe"): decoupled audio
// capture startup, first-frame readiness handshake, truthful UI/audible cue
// gating, lifecycle track cleanup, and the offline F2 proof study.
package f2

import "github.com/WillBeebe/cogitamus/lab/ada/f2/internal/f2policy"

//go:generate sh -c "faric go -package f2policy policy.fari > internal/f2policy/policy_gen.go"

const (
	maxPolicyCount  = 1_000_000_000
	maxPolicyMillis = 3_600_000
)

func approved(ok bool, err error) bool { return err == nil && ok }

// CanConfirmReady delegates the first-frame readiness handshake gate to Fari.
func CanConfirmReady(trackLive, trackEnabled, trackUnmuted, contextRunning, timestampsAdvancing bool, confirmedFrames, requiredFrames int, nonZeroProgress, canceled, epochMatch bool) bool {
	if confirmedFrames < 0 || requiredFrames < 0 || confirmedFrames > maxPolicyCount || requiredFrames > maxPolicyCount {
		return false
	}
	return approved(f2policy.CanConfirmReady(
		trackLive,
		trackEnabled,
		trackUnmuted,
		contextRunning,
		timestampsAdvancing,
		uint64(confirmedFrames),
		uint64(requiredFrames),
		nonZeroProgress,
		canceled,
		epochMatch,
	))
}

// CanShowListening delegates the "Listening — speak now" transition gate to Fari.
func CanShowListening(readyConfirmed, canceled, permissionDenied, epochMatch, activeTurn bool) bool {
	return approved(f2policy.CanShowListening(readyConfirmed, canceled, permissionDenied, epochMatch, activeTurn))
}

// CanPlayReadyTone delegates optional audible ready-cue gating to Fari.
func CanPlayReadyTone(toneEnabled, toneMuted, readyConfirmed, captureLive, canceled, permissionDenied, epochMatch bool) bool {
	return approved(f2policy.CanPlayReadyTone(toneEnabled, toneMuted, readyConfirmed, captureLive, canceled, permissionDenied, epochMatch))
}

// ShouldReleaseTracks delegates media track teardown policy to Fari.
func ShouldReleaseTracks(singleTurnDone, continuousMode, continuousConsented, ended, tabHidden, navigated, routeChanged, permissionLost, deviceError, canceled bool) bool {
	return approved(f2policy.ShouldReleaseTracks(
		singleTurnDone,
		continuousMode,
		continuousConsented,
		ended,
		tabHidden,
		navigated,
		routeChanged,
		permissionLost,
		deviceError,
		canceled,
	))
}

// ShouldStopLateTrack delegates late-arriving track cleanup to Fari.
func ShouldStopLateTrack(canceled, epochMatch, sessionActive bool) bool {
	return approved(f2policy.ShouldStopLateTrack(canceled, epochMatch, sessionActive))
}

// IsProlongedZeroStall delegates hardware-dead zero-frame stall detection to Fari.
func IsProlongedZeroStall(zeroFrames, thresholdFrames int, hasAnyNonZero bool) bool {
	if zeroFrames < 0 || thresholdFrames < 0 || zeroFrames > maxPolicyCount || thresholdFrames > maxPolicyCount {
		return false
	}
	return approved(f2policy.IsProlongedZeroStall(uint64(zeroFrames), uint64(thresholdFrames), hasAnyNonZero))
}

// ShouldTimeoutStartup delegates bounded permission/device startup timeout to Fari.
func ShouldTimeoutStartup(elapsedMS, budgetMS int, readyConfirmed, canceled bool) bool {
	if elapsedMS < 0 || budgetMS < 0 || elapsedMS > maxPolicyMillis || budgetMS > maxPolicyMillis {
		return false
	}
	return approved(f2policy.ShouldTimeoutStartup(uint64(elapsedMS), uint64(budgetMS), readyConfirmed, canceled))
}

// CanSubmitTurn delegates turn-submission echo-safety gating to Fari.
func CanSubmitTurn(hasUserSpeech, cueEchoOnly, readyConfirmed, canceled, epochMatch bool) bool {
	return approved(f2policy.CanSubmitTurn(hasUserSpeech, cueEchoOnly, readyConfirmed, canceled, epochMatch))
}

// ShouldDropBetweenTurnAudio delegates continuous-mode between-turn drop gating to Fari.
func ShouldDropBetweenTurnAudio(continuousMode, betweenTurns bool) bool {
	return approved(f2policy.ShouldDropBetweenTurnAudio(continuousMode, betweenTurns))
}

// IsRecoverableOnset delegates pre-first-frame negative control gating to Fari.
func IsRecoverableOnset(speechStartNS, firstAvailableFrameNS int64) bool {
	return approved(f2policy.IsRecoverableOnset(speechStartNS >= firstAvailableFrameNS))
}
