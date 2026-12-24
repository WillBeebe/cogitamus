// Package a4 implements Ada Track A Wave 4 (A4 · Let the user interrupt / Barge-in):
// consented full-duplex barge-in comparing manual interrupt (fallback),
// echo-canceled VAD, and a Fari-4-governed speech-confirmed duck-then-stop
// policy consuming A3's EndpointController, D3's PlaybackStopHandle, and F2's
// continuous-mode capture/indicator/track-teardown contract.
package a4

import "github.com/WillBeebe/cogitamus/lab/ada/listen/a4/internal/a4policy"

//go:generate sh -c "mkdir -p internal/a4policy && faric go -package a4policy policy.fari > internal/a4policy/policy_gen.go"

const (
	maxFariMillionths = 1_000_000
	maxFariFrames     = 1_000
	maxFariCount      = 1_000_000_000

	// Locked Fari 4 barge-in & echo-rejection thresholds (matching policy.fari).
	HardEchoLockCorrPPM      = 850_000 // Hard speaker-echo lock when output is unmuted
	EchoRejectCorrPPM        = 650_000 // Speaker-echo rejection floor unless double-talk SNR dominates
	DoubleTalkOverrideSNRPPM = 650_000 // Minimum residual SNR required to override moderate-high echo correlation
	CandidateSpeechMinSNRPPM = 450_000 // Minimum AEC residual SNR to enter candidate Duck state
	ConfirmSpeechMinSNRPPM   = 550_000 // Minimum AEC residual SNR to escalate to StopPlayback
	ConfirmSpeechMinFrames   = 3       // Minimum consecutive 20 ms speech frames to confirm StopPlayback
)

// BargeInAction is the closed decision action emitted by the Fari 4
// decide_bargein refrain on each 20 ms frame.
type BargeInAction string

const (
	ActionNoAction     BargeInAction = "no_action"
	ActionDuck         BargeInAction = "duck"
	ActionStopPlayback BargeInAction = "stop_playback"
)

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled
// policy.fari source.
func PolicySourceSHA256() string {
	return a4policy.SourceSHA256
}

// BargeInInput holds the exact inputs to the Fari 4 decide_bargein refrain.
type BargeInInput struct {
	FullDuplexConsented bool
	ActiveMicIndicator  bool
	PlaybackActive      bool
	OutputMuted         bool
	EchoCorrelationPPM  int
	ResidualSNRPPM      int
	SpeechConfirmFrames int
	IsShortAck          bool
}

func fromFariAction(a a4policy.BargeInAction) BargeInAction {
	switch a {
	case a4policy.BargeInActionDuck:
		return ActionDuck
	case a4policy.BargeInActionStopPlayback:
		return ActionStopPlayback
	default:
		return ActionNoAction
	}
}

// DecideBargeIn evaluates the compiled Fari 4 decide_bargein state machine.
// Any out-of-range or negative integer input fails closed to ActionNoAction.
func DecideBargeIn(in BargeInInput) BargeInAction {
	if in.EchoCorrelationPPM < 0 || in.EchoCorrelationPPM > maxFariMillionths ||
		in.ResidualSNRPPM < 0 || in.ResidualSNRPPM > maxFariMillionths ||
		in.SpeechConfirmFrames < 0 || in.SpeechConfirmFrames > maxFariFrames {
		return ActionNoAction
	}
	res, err := a4policy.DecideBargein(
		in.FullDuplexConsented,
		in.ActiveMicIndicator,
		in.PlaybackActive,
		in.OutputMuted,
		uint64(in.EchoCorrelationPPM),
		uint64(in.ResidualSNRPPM),
		uint64(in.SpeechConfirmFrames),
		in.IsShortAck,
	)
	if err != nil {
		return ActionNoAction
	}
	return fromFariAction(res)
}

// CanCommitInterruptedMemory evaluates the compiled Fari 4
// can_commit_interrupted_memory guard ensuring interrupted or unacknowledged
// playback never writes a phantom memory entry.
func CanCommitInterruptedMemory(turnStopped, playbackAcknowledgedFinal, userConfirmedExchange bool) bool {
	ok, err := a4policy.CanCommitInterruptedMemory(
		turnStopped,
		playbackAcknowledgedFinal,
		userConfirmedExchange,
	)
	return err == nil && ok
}

// AdvancementInput captures the exact integer metrics passed to the Fari 4
// accept_a4_advancement gate.
type AdvancementInput struct {
	RealInterruptsTotal            int
	RealInterruptsStoppedWithin250 int
	EchoFalseStops                 int
	MutedControlFalseStops         int
	PhantomMemoryEntries           int
	FirstWordRetainedCount         int
	LeakedTracks                   int
}

// AcceptA4Advancement evaluates the compiled Fari 4 accept_a4_advancement gate.
// Any negative or out-of-range metric fails closed to false.
func AcceptA4Advancement(in AdvancementInput) bool {
	if in.RealInterruptsTotal < 0 || in.RealInterruptsTotal > maxFariCount ||
		in.RealInterruptsStoppedWithin250 < 0 || in.RealInterruptsStoppedWithin250 > maxFariCount ||
		in.EchoFalseStops < 0 || in.EchoFalseStops > maxFariCount ||
		in.MutedControlFalseStops < 0 || in.MutedControlFalseStops > maxFariCount ||
		in.PhantomMemoryEntries < 0 || in.PhantomMemoryEntries > maxFariCount ||
		in.FirstWordRetainedCount < 0 || in.FirstWordRetainedCount > maxFariCount ||
		in.LeakedTracks < 0 || in.LeakedTracks > maxFariCount {
		return false
	}
	ok, err := a4policy.AcceptA4Advancement(
		uint64(in.RealInterruptsTotal),
		uint64(in.RealInterruptsStoppedWithin250),
		uint64(in.EchoFalseStops),
		uint64(in.MutedControlFalseStops),
		uint64(in.PhantomMemoryEntries),
		uint64(in.FirstWordRetainedCount),
		uint64(in.LeakedTracks),
	)
	return err == nil && ok
}

// Pure Go reference implementations retained for exhaustive Go-vs-Fari parity tests.
func decideBargeInRef(in BargeInInput) BargeInAction {
	if in.EchoCorrelationPPM < 0 || in.EchoCorrelationPPM > maxFariMillionths ||
		in.ResidualSNRPPM < 0 || in.ResidualSNRPPM > maxFariMillionths ||
		in.SpeechConfirmFrames < 0 || in.SpeechConfirmFrames > maxFariFrames {
		return ActionNoAction
	}
	if !in.FullDuplexConsented || !in.ActiveMicIndicator || !in.PlaybackActive {
		return ActionNoAction
	}
	if !in.OutputMuted {
		if in.EchoCorrelationPPM >= HardEchoLockCorrPPM {
			return ActionNoAction
		}
		if in.EchoCorrelationPPM >= EchoRejectCorrPPM && in.ResidualSNRPPM < DoubleTalkOverrideSNRPPM {
			return ActionNoAction
		}
	}
	if in.ResidualSNRPPM < CandidateSpeechMinSNRPPM || in.SpeechConfirmFrames == 0 {
		return ActionNoAction
	}
	if in.IsShortAck {
		return ActionDuck
	}
	if in.SpeechConfirmFrames >= ConfirmSpeechMinFrames && in.ResidualSNRPPM >= ConfirmSpeechMinSNRPPM {
		return ActionStopPlayback
	}
	return ActionDuck
}

func canCommitInterruptedMemoryRef(turnStopped, playbackAcknowledgedFinal, userConfirmedExchange bool) bool {
	return !turnStopped && playbackAcknowledgedFinal && userConfirmedExchange
}

func acceptA4AdvancementRef(in AdvancementInput) bool {
	if in.RealInterruptsTotal < 0 || in.RealInterruptsTotal > maxFariCount ||
		in.RealInterruptsStoppedWithin250 < 0 || in.RealInterruptsStoppedWithin250 > maxFariCount ||
		in.EchoFalseStops < 0 || in.EchoFalseStops > maxFariCount ||
		in.MutedControlFalseStops < 0 || in.MutedControlFalseStops > maxFariCount ||
		in.PhantomMemoryEntries < 0 || in.PhantomMemoryEntries > maxFariCount ||
		in.FirstWordRetainedCount < 0 || in.FirstWordRetainedCount > maxFariCount ||
		in.LeakedTracks < 0 || in.LeakedTracks > maxFariCount {
		return false
	}
	return in.RealInterruptsTotal >= 20 &&
		in.RealInterruptsStoppedWithin250 >= 19 &&
		in.RealInterruptsStoppedWithin250 <= in.RealInterruptsTotal &&
		in.EchoFalseStops == 0 &&
		in.MutedControlFalseStops == 0 &&
		in.PhantomMemoryEntries == 0 &&
		in.FirstWordRetainedCount == in.RealInterruptsTotal &&
		in.LeakedTracks == 0
}
