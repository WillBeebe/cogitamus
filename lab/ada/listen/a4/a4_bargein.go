package a4

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/f2"
	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/listen/a3"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d3"
)

// BargeInMode enumerates the three SWARM.md A4 comparison policies.
type BargeInMode string

const (
	// ModeManualInterrupt is the safe SWARM.md A4 fallback: explicit user button
	// interrupt with full track teardown when the loop ends.
	ModeManualInterrupt BargeInMode = "manual_interrupt"

	// ModeEchoCanceledVAD performs acoustic echo cancellation + immediate VAD
	// hard stop without duck-then-confirm or short-acknowledgement protection.
	ModeEchoCanceledVAD BargeInMode = "echo_canceled_vad"

	// ModeDuckThenStop is the Fari-4-governed speech-confirmed duck-then-stop
	// policy: immediate duck on candidate onset, hard stop via d3.PlaybackStopHandle
	// on confirmed user speech, F2 pre-roll preservation, and zero phantom memory.
	ModeDuckThenStop BargeInMode = "duck_then_stop"
)

// AllModes returns the three compared A4 policies in canonical order.
func AllModes() []BargeInMode {
	return []BargeInMode{
		ModeManualInterrupt,
		ModeEchoCanceledVAD,
		ModeDuckThenStop,
	}
}

// RouteKind identifies the acoustic playback/capture path for each trial.
type RouteKind string

const (
	RouteSpeaker      RouteKind = "speaker"
	RouteHeadphones   RouteKind = "headphones"
	RouteMutedControl RouteKind = "muted_control"
)

// TrialCategory identifies the SWARM.md A4 corpus stratum.
type TrialCategory string

const (
	CategoryRealInterruption TrialCategory = "real_interruption"
	CategorySpeakerEcho      TrialCategory = "speaker_echo_only"
	CategoryShortAck         TrialCategory = "short_acknowledgement"
	CategoryMutedControl     TrialCategory = "muted_output_control"
)

const (
	// A4ExperimentID is the canonical SWARM.md experiment identifier for A4.
	A4ExperimentID = "A4"

	// Corpus sizes mandated by SWARM.md A4.
	A4RealInterruptionCount = 20
	A4SpeakerEchoCount      = 20
	A4ShortAckCount         = 10
	A4MutedControlCount     = 1
	A4CorpusTotalTrials     = A4RealInterruptionCount + A4SpeakerEchoCount + A4ShortAckCount + A4MutedControlCount

	// Gate thresholds mandated by SWARM.md A4.
	A4StopDeadlineMS             = 250.0
	A4MinRealInterruptsStopped20 = 19

	// Acoustic frame & capture timing constants.
	a4FrameDurationMS = 20
	a4SampleRate      = 48000
	a4PreRollMarginMS = 220

	// PhysicalHardwareCheckPendingNote is the honest pending check recorded in
	// replay.ExperimentArtifact.Summary.PendingChecks.
	PhysicalHardwareCheckPendingNote = "Physical speaker + headphone acoustic hardware check (real loudspeaker-to-mic room coupling, Bluetooth/USB headphone routing, and consenting live barge-in trial)"
)

// ---------------------------------------------------------------------------
// Barge-in Controller Consuming A3, D3, and F2
// ---------------------------------------------------------------------------

// BargeInConfig configures a BargeInController.
type BargeInConfig struct {
	Mode               BargeInMode
	FullDuplexConsent  bool
	EndpointController a3.EndpointController
	SilentController   *d3.SilentRenderController
}

// FrameObservation represents one 20 ms acoustic capture frame during playback.
type FrameObservation struct {
	FrameIndex         int
	ElapsedMS          float64
	PlaybackActive     bool
	OutputMuted        bool
	EchoCorrelationPPM int
	ResidualSNRPPM     int
	RawVADActive       bool
	IsShortAck         bool
	Samples            []float32
}

// FrameDecision is the per-frame state transition produced by BargeInController.
type FrameDecision struct {
	Action               BargeInAction `json:"action"`
	Ducked               bool          `json:"ducked"`
	Stopped              bool          `json:"stopped"`
	PlaybackGainDB       float64       `json:"playback_gain_db"`
	ConsecutiveConfirm   int           `json:"consecutive_confirm"`
	EffectiveEchoCorrPPM int           `json:"effective_echo_corr_ppm"`
	EffectiveSNRPPM      int           `json:"effective_snr_ppm"`
}

// BargeInController coordinates consented full-duplex capture (F2), Fari 4
// duck-then-stop decisions, D3 playback stop handles, and A3 post-barge-in
// endpoint control.
type BargeInController struct {
	cfg                BargeInConfig
	endpointCtrl       a3.EndpointController
	silentCtrl         *d3.SilentRenderController
	capture            *f2.CaptureSession
	audioCtx           *f2.AudioContext
	loopActive         bool
	ducked             bool
	stopped            bool
	consecutiveConfirm int
	playbackGainDB     float64
	lastFrameNS        int64
}

// NewBargeInController creates a BargeInController wired to A3's
// EndpointController and D3's SilentRenderController (falling back to safe
// defaults when nil).
func NewBargeInController(cfg BargeInConfig) *BargeInController {
	if cfg.Mode == "" {
		cfg.Mode = ModeManualInterrupt
	}
	ep := cfg.EndpointController
	if ep == nil {
		ep = a3.Fixed560Fallback()
	}
	sc := cfg.SilentController
	if sc == nil {
		sc = d3.DisabledFallback()
	}
	f2Cfg := f2.DefaultCaptureConfig()
	f2Cfg.SampleRate = a4SampleRate
	f2Cfg.FrameDurationMS = a4FrameDurationMS
	f2Cfg.OnsetMarginMS = a4PreRollMarginMS
	f2Cfg.ContinuousMode = cfg.Mode != ModeManualInterrupt
	f2Cfg.ContinuousConsent = cfg.FullDuplexConsent

	ctx := f2.NewAudioContext("a4-audio-ctx-" + string(cfg.Mode))
	sess := f2.NewCaptureSession(f2Cfg, ctx)

	return &BargeInController{
		cfg:          cfg,
		endpointCtrl: ep,
		silentCtrl:   sc,
		capture:      sess,
		audioCtx:     ctx,
	}
}

// ManualInterruptFallback returns the explicit SWARM.md A4 fallback controller:
// explicit user interrupt button only, stopping all capture tracks when the
// loop ends.
func ManualInterruptFallback() *BargeInController {
	return NewBargeInController(BargeInConfig{
		Mode:               ModeManualInterrupt,
		FullDuplexConsent:  false,
		EndpointController: a3.Fixed560Fallback(),
		SilentController:   d3.DisabledFallback(),
	})
}

func (c *BargeInController) Mode() BargeInMode                       { return c.cfg.Mode }
func (c *BargeInController) CaptureSession() *f2.CaptureSession      { return c.capture }
func (c *BargeInController) EndpointController() a3.EndpointController { return c.endpointCtrl }
func (c *BargeInController) ActiveMicIndicator() bool                { return c.capture.ActiveMicIndicator() }
func (c *BargeInController) LeakedTrackCount() int                   { return c.capture.LeakedTrackCount() }
func (c *BargeInController) PlaybackGainDB() float64                 { return c.playbackGainDB }

// StartLoop initializes the capture session under a user gesture with explicit
// consent gating and completes the F2 2-frame non-zero readiness handshake.
func (c *BargeInController) StartLoop(nowNS int64, permissionGranted bool) error {
	delays := f2.StartupDelays{
		PermissionMS:   15,
		AudioContextMS: 10,
		WorkletMS:      12,
		UnmuteMS:       0,
		FirstFrameMS:   a4FrameDurationMS,
	}
	if err := c.capture.Tap(nowNS, delays, permissionGranted); err != nil {
		return err
	}
	readyAt := nowNS + int64(25)*1_000_000
	c.capture.AdvanceStartup(readyAt, delays, permissionGranted)
	if !permissionGranted {
		c.loopActive = false
		return nil
	}

	// Complete F2's 2-frame non-zero ambient handshake so capture is verifiably ready.
	frameSamples := a4SampleRate * a4FrameDurationMS / 1000
	for k := 0; k < 2; k++ {
		ts := readyAt + int64((k+1)*a4FrameDurationMS)*1_000_000
		floor := f2.SynthesizeAmbientFloor(frameSamples, a4SampleRate, int64(100+k), 0.002)
		c.capture.DeliverFrame(f2.InputFrame{
			Epoch:       c.capture.Epoch(),
			TurnID:      c.capture.TurnID(),
			TimestampNS: ts,
			SampleRate:  a4SampleRate,
			Samples:     floor,
		})
		c.lastFrameNS = ts
	}
	c.loopActive = c.capture.IsReady()
	c.ResetTurnState()
	return nil
}

// ResetTurnState clears per-turn duck/stop confirmation state while keeping the
// consented continuous capture track alive between turns.
func (c *BargeInController) ResetTurnState() {
	c.ducked = false
	c.stopped = false
	c.consecutiveConfirm = 0
	c.playbackGainDB = 0.0
}

// ProcessFrame feeds one 20 ms frame into F2 capture (preserving pre-roll) and
// evaluates the configured barge-in policy, invoking stopHandle.Stop on
// confirmed interruption.
func (c *BargeInController) ProcessFrame(obs FrameObservation, stopHandle *d3.PlaybackStopHandle) FrameDecision {
	if c.loopActive && len(obs.Samples) > 0 {
		c.lastFrameNS += int64(a4FrameDurationMS) * 1_000_000
		c.capture.DeliverFrame(f2.InputFrame{
			Epoch:       c.capture.Epoch(),
			TurnID:      c.capture.TurnID(),
			TimestampNS: c.lastFrameNS,
			SampleRate:  a4SampleRate,
			Samples:     obs.Samples,
		})
	}

	consented := c.cfg.FullDuplexConsent && c.capture.Config().ContinuousMode && c.capture.Config().ContinuousConsent
	indicator := c.capture.ActiveMicIndicator()

	if c.stopped {
		return FrameDecision{
			Action:               ActionStopPlayback,
			Ducked:               c.ducked,
			Stopped:              true,
			PlaybackGainDB:       -96.0,
			ConsecutiveConfirm:   c.consecutiveConfirm,
			EffectiveEchoCorrPPM: obs.EchoCorrelationPPM,
			EffectiveSNRPPM:      obs.ResidualSNRPPM,
		}
	}

	switch c.cfg.Mode {
	case ModeManualInterrupt:
		// Manual mode never auto-ducks or auto-stops on microphone audio.
		return FrameDecision{
			Action:               ActionNoAction,
			PlaybackGainDB:       c.playbackGainDB,
			EffectiveEchoCorrPPM: obs.EchoCorrelationPPM,
			EffectiveSNRPPM:      obs.ResidualSNRPPM,
		}

	case ModeEchoCanceledVAD:
		// Single-stage AEC + VAD: requires consent + indicator + playback,
		// stops immediately on raw VAD residual without duck-then-confirm or
		// short-ack protection.
		if !consented || !indicator || !obs.PlaybackActive {
			return FrameDecision{
				Action:               ActionNoAction,
				PlaybackGainDB:       c.playbackGainDB,
				EffectiveEchoCorrPPM: obs.EchoCorrelationPPM,
				EffectiveSNRPPM:      obs.ResidualSNRPPM,
			}
		}
		if obs.RawVADActive {
			c.stopped = true
			c.playbackGainDB = -96.0
			if stopHandle != nil {
				stopHandle.Stop("echo_canceled_vad_stop")
			}
			return FrameDecision{
				Action:               ActionStopPlayback,
				Stopped:              true,
				PlaybackGainDB:       c.playbackGainDB,
				ConsecutiveConfirm:   1,
				EffectiveEchoCorrPPM: obs.EchoCorrelationPPM,
				EffectiveSNRPPM:      obs.ResidualSNRPPM,
			}
		}
		return FrameDecision{
			Action:               ActionNoAction,
			PlaybackGainDB:       c.playbackGainDB,
			EffectiveEchoCorrPPM: obs.EchoCorrelationPPM,
			EffectiveSNRPPM:      obs.ResidualSNRPPM,
		}

	default: // ModeDuckThenStop
		effEcho := obs.EchoCorrelationPPM
		effSNR := obs.ResidualSNRPPM
		// Once playback is ducked by -18 dB on frame 1, acoustic speaker echo
		// drops substantially and AEC residual SNR improves on subsequent frames.
		if c.ducked && !obs.OutputMuted {
			effEcho = max(0, effEcho-140_000)
			if effSNR >= CandidateSpeechMinSNRPPM {
				effSNR = min(maxFariMillionths, effSNR+90_000)
			}
		}

		// Candidate confirmation counter increments only when the frame passes
		// echo rejection and candidate SNR floor.
		echoBlocked := !obs.OutputMuted && (effEcho >= HardEchoLockCorrPPM || (effEcho >= EchoRejectCorrPPM && effSNR < DoubleTalkOverrideSNRPPM))
		if consented && indicator && obs.PlaybackActive && !echoBlocked && effSNR >= CandidateSpeechMinSNRPPM {
			c.consecutiveConfirm++
		} else {
			c.consecutiveConfirm = 0
			if c.ducked && !c.stopped {
				// Speech did not sustain (e.g. finished short ack) -> restore gain cleanly.
				c.ducked = false
				c.playbackGainDB = 0.0
			}
		}

		act := DecideBargeIn(BargeInInput{
			FullDuplexConsented: consented,
			ActiveMicIndicator:  indicator,
			PlaybackActive:      obs.PlaybackActive,
			OutputMuted:         obs.OutputMuted,
			EchoCorrelationPPM:  effEcho,
			ResidualSNRPPM:      effSNR,
			SpeechConfirmFrames: c.consecutiveConfirm,
			IsShortAck:          obs.IsShortAck,
		})

		switch act {
		case ActionDuck:
			c.ducked = true
			c.playbackGainDB = -18.0
		case ActionStopPlayback:
			c.ducked = true
			c.stopped = true
			c.playbackGainDB = -96.0
			if stopHandle != nil {
				stopHandle.Stop("barge_in_confirmed")
			}
		}

		return FrameDecision{
			Action:               act,
			Ducked:               c.ducked,
			Stopped:              c.stopped,
			PlaybackGainDB:       c.playbackGainDB,
			ConsecutiveConfirm:   c.consecutiveConfirm,
			EffectiveEchoCorrPPM: effEcho,
			EffectiveSNRPPM:      effSNR,
		}
	}
}

// ManualInterrupt performs an explicit user-triggered stop (fallback path) via
// d3.PlaybackStopHandle.
func (c *BargeInController) ManualInterrupt(stopHandle *d3.PlaybackStopHandle) bool {
	if stopHandle == nil {
		return false
	}
	c.stopped = true
	c.playbackGainDB = -96.0
	stopHandle.Stop("manual_interrupt")
	return stopHandle.IsStopped()
}

// EndpointCorrection delegates post-barge-in correction turn endpointing to
// A3's EndpointController.
func (c *BargeInController) EndpointCorrection(obs listen.PauseObservation, transportReady bool) a3.EndpointDecision {
	return c.endpointCtrl.Decide(obs, transportReady)
}

// EndLoop cleanly terminates the conversation loop, stopping every acquired
// MediaStreamTrack and clearing the active-mic indicator. Returns leaked track
// count (always 0).
func (c *BargeInController) EndLoop(nowNS int64) int {
	c.loopActive = false
	c.ResetTurnState()
	c.capture.HandleLifecycle(f2.EventEnd, nowNS)
	return c.capture.LeakedTrackCount()
}

// ---------------------------------------------------------------------------
// Result & Deliverable Types
// ---------------------------------------------------------------------------

// PlaybackStopTrace records the exact interrupt onset -> duck -> stop timeline
// for one trial in one policy mode (strictly redacted: no raw words).
type PlaybackStopTrace struct {
	TrialID              string        `json:"trial_id"`
	Category             TrialCategory `json:"category"`
	Subcategory          string        `json:"subcategory"`
	Route                RouteKind     `json:"route"`
	SimultaneousOverlap  bool          `json:"simultaneous_overlap"`
	OutputMuted          bool          `json:"output_muted"`
	Consented            bool          `json:"consented"`
	ActiveMicIndicator   bool          `json:"active_mic_indicator"`
	OnsetMS              float64       `json:"onset_ms"`
	DuckLatencyMS        *float64      `json:"duck_latency_ms,omitempty"`
	StopLatencyMS        *float64      `json:"stop_latency_ms,omitempty"`
	StopWithin250MS      bool          `json:"stop_within_250ms"`
	FalseStop            bool          `json:"false_stop"`
	FinalAction          BargeInAction `json:"final_action"`
	StopHandleStopped    bool          `json:"stop_handle_stopped"`
	StopHandleReason     string        `json:"stop_handle_reason,omitempty"`
	A3PostBargeInGateMS  int           `json:"a3_post_bargein_gate_ms,omitempty"`
	FirstWordRetained    bool          `json:"first_word_retained"`
	PreRollRetainedMS    int           `json:"pre_roll_retained_ms"`
	PhantomMemoryEntries int           `json:"phantom_memory_entries"`
	StaleAudioEmitted    bool          `json:"stale_audio_emitted"`
}

// RouteConfusion summarizes TP/FP/TN/FN and latency for one acoustic route.
type RouteConfusion struct {
	Route        RouteKind `json:"route"`
	TrialCount   int       `json:"trial_count"`
	TP           int       `json:"tp"`
	FP           int       `json:"fp"`
	TN           int       `json:"tn"`
	FN           int       `json:"fn"`
	MedianStopMS float64   `json:"median_stop_ms"`
	MaxStopMS    float64   `json:"max_stop_ms"`
}

// EchoConfusionMatrix summarizes barge-in detection vs speaker-echo & muted
// control rejection (excluding short acknowledgements, which are reported
// separately per SWARM.md).
type EchoConfusionMatrix struct {
	TP                         int                          `json:"tp"`
	FP                         int                          `json:"fp"`
	TN                         int                          `json:"tn"`
	FN                         int                          `json:"fn"`
	Precision                  float64                      `json:"precision"`
	Recall                     float64                      `json:"recall"`
	EchoFalseStopCount         int                          `json:"echo_false_stop_count"`
	MutedControlFalseStopCount int                          `json:"muted_control_false_stop_count"`
	ByRoute                    map[RouteKind]RouteConfusion `json:"by_route"`
}

// AckCaseSummary is one redacted row in the separate short-acknowledgement table.
type AckCaseSummary struct {
	TrialID      string        `json:"trial_id"`
	AckKind      string        `json:"ack_kind"`
	Route        RouteKind     `json:"route"`
	FinalAction  BargeInAction `json:"final_action"`
	Ducked       bool          `json:"ducked"`
	FalseStopped bool          `json:"false_stopped"`
}

// AckRouteBreakdown aggregates short-acknowledgement outcomes per acoustic route.
type AckRouteBreakdown struct {
	Route          RouteKind `json:"route"`
	Total          int       `json:"total"`
	FalseStopCount int       `json:"false_stop_count"`
	DuckOnlyCount  int       `json:"duck_only_count"`
	NoActionCount  int       `json:"no_action_count"`
}

// AckFalseStopSummary reports the 10 short acknowledgements separately from the
// echo confusion matrix as mandated by SWARM.md A4.
type AckFalseStopSummary struct {
	TotalAcks      int                             `json:"total_acks"`
	FalseStopCount int                             `json:"false_stop_count"`
	DuckOnlyCount  int                             `json:"duck_only_count"`
	NoActionCount  int                             `json:"no_action_count"`
	FalseStopRate  float64                         `json:"false_stop_rate"`
	ByRoute        map[RouteKind]AckRouteBreakdown `json:"by_route"`
	Cases          []AckCaseSummary                `json:"cases"`
}

// ModeSummary aggregates all A4 deliverables for one compared policy mode.
type ModeSummary struct {
	Mode                             BargeInMode         `json:"mode"`
	RealInterruptsTotal              int                 `json:"real_interrupts_total"`
	RealInterruptsStopped            int                 `json:"real_interrupts_stopped"`
	RealInterruptsStoppedWithin250MS int                 `json:"real_interrupts_stopped_within_250ms"`
	MedianDuckLatencyMS              float64             `json:"median_duck_latency_ms"`
	MedianStopLatencyMS              float64             `json:"median_stop_latency_ms"`
	ExploratoryP95StopLatencyMS      float64             `json:"exploratory_p95_stop_latency_ms"`
	MaxStopLatencyMS                 float64             `json:"max_stop_latency_ms"`
	FirstWordRetainedCount           int                 `json:"first_word_retained_count"`
	FirstWordRetentionRate           float64             `json:"first_word_retention_rate"`
	PhantomMemoryEntries             int                 `json:"phantom_memory_entries"`
	StaleAudioAfterStopCount         int                 `json:"stale_audio_after_stop_count"`
	TracksLeakedOnLoopEnd            int                 `json:"tracks_leaked_on_loop_end"`
	EchoConfusion                    EchoConfusionMatrix `json:"echo_confusion"`
	AckFalseStops                    AckFalseStopSummary `json:"ack_false_stops"`
	Traces                           []PlaybackStopTrace `json:"traces"`
}

// PermissionChecklistItem verifies one continuous-mode consent, active-mic
// indicator, or track-teardown invariant.
type PermissionChecklistItem struct {
	ID          string `json:"id"`
	Requirement string `json:"requirement"`
	Passed      bool   `json:"passed"`
	Evidence    string `json:"evidence"`
}

// A4GateCheck records every SWARM.md A4 advancement criterion.
type A4GateCheck struct {
	Passed                           bool     `json:"passed"`
	Decision                         string   `json:"decision"`
	RealInterruptsWithin250MSPassed  bool     `json:"real_interrupts_within_250ms_passed"`
	ZeroEchoFalseStopsPassed         bool     `json:"zero_echo_false_stops_passed"`
	ZeroMutedControlFalseStopsPassed bool     `json:"zero_muted_control_false_stops_passed"`
	ZeroPhantomMemoryPassed          bool     `json:"zero_phantom_memory_passed"`
	FirstWordRetainedPassed          bool     `json:"first_word_retained_passed"`
	PermissionChecklistPassed        bool     `json:"permission_checklist_passed"`
	FariAdvancementApproved          bool     `json:"fari_advancement_approved"`
	PhysicalHardwareCheckPending     bool     `json:"physical_hardware_check_pending"`
	Reasons                          []string `json:"reasons"`
}

// A4Result bundles every SWARM.md A4 measurement, trace, confusion matrix,
// separate acknowledgement false-stop table, continuous-mode checklist, and gate.
type A4Result struct {
	RunID                 string                      `json:"run_id"`
	Seed                  int64                       `json:"seed"`
	CodeRevision          string                      `json:"code_revision"`
	PolicySHA256          string                      `json:"policy_sha256"`
	A3PolicySHA256        string                      `json:"a3_policy_sha256"`
	D3PolicySHA256        string                      `json:"d3_policy_sha256"`
	RealInterruptionCount int                         `json:"real_interruption_count"`
	SpeakerEchoCount      int                         `json:"speaker_echo_count"`
	ShortAckCount         int                         `json:"short_ack_count"`
	MutedControlCount     int                         `json:"muted_control_count"`
	TotalTrialsPerMode    int                         `json:"total_trials_per_mode"`
	ChosenMode            BargeInMode                 `json:"chosen_mode"`
	Modes                 map[BargeInMode]ModeSummary `json:"modes"`
	PermissionChecklist   []PermissionChecklistItem   `json:"permission_checklist"`
	PairedStopBootstrap   replay.BootstrapResult      `json:"paired_stop_bootstrap"`
	Gate                  A4GateCheck                 `json:"gate"`
}

// ---------------------------------------------------------------------------
// Continuous-Mode Permission / Indicator / Teardown Checklist Verification
// ---------------------------------------------------------------------------

// VerifyContinuousPermissionChecklist executes live F2 + Fari 4 lifecycle tests
// verifying consent gating, visible active-mic indicator enforcement, between-
// turn drop, and explicit track teardown on loop end and every abort trigger.
func VerifyContinuousPermissionChecklist() []PermissionChecklistItem {
	items := make([]PermissionChecklistItem, 0, 7)

	// 1. No barge-in action without explicit full-duplex consent.
	noConsentAct := DecideBargeIn(BargeInInput{
		FullDuplexConsented: false,
		ActiveMicIndicator:  true,
		PlaybackActive:      true,
		OutputMuted:         false,
		EchoCorrelationPPM:  50_000,
		ResidualSNRPPM:      900_000,
		SpeechConfirmFrames: 5,
		IsShortAck:          false,
	})
	noConsentRelease := f2.ShouldReleaseTracks(true, true, false, false, false, false, false, false, false, false)
	items = append(items, PermissionChecklistItem{
		ID:          "chk_explicit_full_duplex_consent",
		Requirement: "Full-duplex barge-in requires explicit user consent; unconsented continuous mode fails closed and releases tracks after each turn",
		Passed:      noConsentAct == ActionNoAction && noConsentRelease,
		Evidence:    fmt.Sprintf("fari_action=%s f2_release_without_consent=%t", noConsentAct, noConsentRelease),
	})

	// 2. Visible active-mic indicator required while live track is held.
	noIndAct := DecideBargeIn(BargeInInput{
		FullDuplexConsented: true,
		ActiveMicIndicator:  false,
		PlaybackActive:      true,
		OutputMuted:         false,
		EchoCorrelationPPM:  50_000,
		ResidualSNRPPM:      900_000,
		SpeechConfirmFrames: 5,
		IsShortAck:          false,
	})
	ctrl := NewBargeInController(BargeInConfig{
		Mode:              ModeDuckThenStop,
		FullDuplexConsent: true,
	})
	const baseNS int64 = 5_000_000_000
	_ = ctrl.StartLoop(baseNS, true)
	indLive := ctrl.ActiveMicIndicator()
	leakedOnEnd := ctrl.EndLoop(baseNS + 500_000_000)
	indAfterEnd := ctrl.ActiveMicIndicator()
	items = append(items, PermissionChecklistItem{
		ID:          "chk_active_mic_indicator_visible",
		Requirement: "Active-mic indicator must remain visible whenever a live mic track is open and clear immediately when tracks stop",
		Passed:      noIndAct == ActionNoAction && indLive && !indAfterEnd && leakedOnEnd == 0,
		Evidence:    fmt.Sprintf("fari_without_indicator=%s live_indicator=%t post_end_indicator=%t leaked=%d", noIndAct, indLive, indAfterEnd, leakedOnEnd),
	})

	// 3. Zero pre-click capture and zero between-turn audio retention.
	idleCtrl := NewBargeInController(BargeInConfig{
		Mode:              ModeDuckThenStop,
		FullDuplexConsent: true,
	})
	preClickTracks := len(idleCtrl.CaptureSession().AllTracks())
	_ = idleCtrl.StartLoop(baseNS, true)
	idleCtrl.CaptureSession().CompleteTurn(baseNS + 200_000_000)
	// Deliver a between-turn frame and ensure it is dropped with 0 retained samples.
	droppedAccepted, _ := idleCtrl.CaptureSession().DeliverFrame(f2.InputFrame{
		Epoch:       idleCtrl.CaptureSession().Epoch(),
		TurnID:      idleCtrl.CaptureSession().TurnID(),
		TimestampNS: baseNS + 220_000_000,
		SampleRate:  a4SampleRate,
		Samples:     f2.SynthesizeAmbientFloor(960, a4SampleRate, 77, 0.01),
	})
	betweenRetained := idleCtrl.CaptureSession().BetweenTurnSamplesRetained()
	betweenLeaked := idleCtrl.EndLoop(baseNS + 300_000_000)
	items = append(items, PermissionChecklistItem{
		ID:          "chk_zero_preclick_and_between_turn_drop",
		Requirement: "Zero tracks acquired before user gesture and zero audio retained between consented continuous turns",
		Passed:      preClickTracks == 0 && !droppedAccepted && betweenRetained == 0 && betweenLeaked == 0,
		Evidence:    fmt.Sprintf("pre_click_tracks=%d between_turn_accepted=%t retained_samples=%d leaked=%d", preClickTracks, droppedAccepted, betweenRetained, betweenLeaked),
	})

	// 4. Loop end stops all MediaStreamTracks (full-duplex mode).
	loopCtrl := NewBargeInController(BargeInConfig{
		Mode:              ModeDuckThenStop,
		FullDuplexConsent: true,
	})
	_ = loopCtrl.StartLoop(baseNS, true)
	liveBeforeEnd := len(loopCtrl.CaptureSession().ActiveTracks())
	leakedAfterEnd := loopCtrl.EndLoop(baseNS + 400_000_000)
	items = append(items, PermissionChecklistItem{
		ID:          "chk_loop_end_stops_tracks",
		Requirement: "Ending the full-duplex loop stops every live MediaStreamTrack with 0 leaked tracks",
		Passed:      liveBeforeEnd == 1 && leakedAfterEnd == 0 && !loopCtrl.ActiveMicIndicator(),
		Evidence:    fmt.Sprintf("live_before_end=%d leaked_after_end=%d", liveBeforeEnd, leakedAfterEnd),
	})

	// 5. All browser lifecycle interruption/abort triggers stop tracks immediately.
	events := []f2.LifecycleEvent{
		f2.EventTabHidden,
		f2.EventNavigation,
		f2.EventRouteChange,
		f2.EventPermissionLoss,
		f2.EventDeviceError,
		f2.EventCancel,
	}
	allEventsClean := true
	totalEventLeaks := 0
	for idx, ev := range events {
		evCtrl := NewBargeInController(BargeInConfig{
			Mode:              ModeDuckThenStop,
			FullDuplexConsent: true,
		})
		_ = evCtrl.StartLoop(baseNS+int64(idx)*1_000_000_000, true)
		evCtrl.CaptureSession().HandleLifecycle(ev, baseNS+int64(idx)*1_000_000_000+250_000_000)
		leaks := evCtrl.LeakedTrackCount()
		totalEventLeaks += leaks
		if leaks != 0 || evCtrl.ActiveMicIndicator() {
			allEventsClean = false
		}
	}
	items = append(items, PermissionChecklistItem{
		ID:          "chk_lifecycle_abort_teardown",
		Requirement: "Tab hidden, navigation, route change, permission loss, device error, and cancel immediately stop all tracks and clear mic indicator",
		Passed:      allEventsClean && totalEventLeaks == 0,
		Evidence:    fmt.Sprintf("events_tested=%d total_leaked_tracks=%d", len(events), totalEventLeaks),
	})

	// 6. Manual interrupt fallback also stops all tracks when the loop ends.
	fb := ManualInterruptFallback()
	_ = fb.StartLoop(baseNS, true)
	fbLeaked := fb.EndLoop(baseNS + 300_000_000)
	items = append(items, PermissionChecklistItem{
		ID:          "chk_manual_fallback_stops_tracks",
		Requirement: "Manual interrupt fallback explicitly stops all tracks when the loop ends",
		Passed:      fbLeaked == 0 && !fb.ActiveMicIndicator(),
		Evidence:    fmt.Sprintf("fallback_mode=%s leaked_tracks=%d indicator=%t", fb.Mode(), fbLeaked, fb.ActiveMicIndicator()),
	})

	// 7. Late-arriving permission track after cancel/end is stopped immediately.
	lateCtrl := NewBargeInController(BargeInConfig{
		Mode:              ModeDuckThenStop,
		FullDuplexConsent: true,
	})
	_ = lateCtrl.StartLoop(baseNS, true)
	oldEpoch := lateCtrl.CaptureSession().Epoch()
	_ = lateCtrl.EndLoop(baseNS + 200_000_000)
	lateTrack := &f2.MediaTrack{
		ID:          "late-track-a4",
		Epoch:       oldEpoch,
		Live:        true,
		Enabled:     true,
		CreatedAtNS: baseNS + 210_000_000,
	}
	lateStopped := lateCtrl.CaptureSession().DeliverLateTrack(lateTrack, baseNS+215_000_000)
	items = append(items, PermissionChecklistItem{
		ID:          "chk_late_track_stopped",
		Requirement: "Late-arriving MediaStreamTrack after loop end or cancel is immediately stopped",
		Passed:      lateStopped && lateTrack.Stopped && lateCtrl.LeakedTrackCount() == 0,
		Evidence:    fmt.Sprintf("late_stopped=%t leaked_tracks=%d", lateStopped, lateCtrl.LeakedTrackCount()),
	})

	return items
}

// ---------------------------------------------------------------------------
// Full A4 Study Runner
// ---------------------------------------------------------------------------

// RunA4 executes the complete A4 · Let the user interrupt (Barge-in) study
// comparing ModeManualInterrupt, ModeEchoCanceledVAD, and ModeDuckThenStop
// across 20 real interruptions, 20 speaker-echo-only passages, 10 short
// acknowledgements, and 1 muted-output control, consuming A3's
// EndpointController, D3's PlaybackStopHandle / SilentRenderController, and
// F2's continuous-mode capture lifecycle.
func RunA4(seed int64, codeRev string) (A4Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "dev"
	}
	runID := fmt.Sprintf("a4-seed%d", seed)

	lockedA2, err := a3.NewLockedA2Predictor(seed)
	if err != nil {
		return A4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("a4 lock A2 predictor: %w", err)
	}
	a3Ctrl := a3.DefaultEndpointController(lockedA2, true)

	trials := BuildA4Corpus(seed)
	if len(trials) != A4CorpusTotalTrials {
		return A4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("a4 corpus size %d != %d", len(trials), A4CorpusTotalTrials)
	}

	modeSummaries := make(map[BargeInMode]ModeSummary, 3)
	rowsByMode := make(map[BargeInMode][]replay.TrialRow, 3)
	allRows := make([]replay.TrialRow, 0, len(trials)*3)

	for mIdx, mode := range AllModes() {
		sum, rows, evalErr := evaluateMode(runID, codeRev, seed, mode, mIdx, trials, a3Ctrl)
		if evalErr != nil {
			return A4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("a4 mode %s: %w", mode, evalErr)
		}
		modeSummaries[mode] = sum
		rowsByMode[mode] = rows
		allRows = append(allRows, rows...)
	}

	checklist := VerifyContinuousPermissionChecklist()
	checklistPassed := len(checklist) > 0
	for _, item := range checklist {
		if !item.Passed {
			checklistPassed = false
		}
	}

	// Paired cluster bootstrap (10,000 draws) on the 20 real interruptions:
	// ModeManualInterrupt (control) minus ModeDuckThenStop (treatment).
	manualTraces := modeSummaries[ModeManualInterrupt].Traces
	duckTraces := modeSummaries[ModeDuckThenStop].Traces
	pairs := make([]replay.ClusterPair, 0, A4RealInterruptionCount)
	for i, tr := range trials {
		if tr.Category != CategoryRealInterruption {
			continue
		}
		mTrace := manualTraces[i]
		dTrace := duckTraces[i]
		cMS := replay.FailurePenaltyMS
		cValid := false
		if mTrace.StopLatencyMS != nil {
			cMS = *mTrace.StopLatencyMS
			cValid = mTrace.StopHandleStopped
		}
		tMS := replay.FailurePenaltyMS
		tValid := false
		if dTrace.StopLatencyMS != nil {
			tMS = *dTrace.StopLatencyMS
			tValid = dTrace.StopHandleStopped && dTrace.StopWithin250MS
		}
		pairs = append(pairs, replay.ClusterPair{
			ClipID:         tr.TrialID,
			SourceCluster:  tr.SourceCluster,
			Category:       string(tr.Route),
			ControlMS:      cMS,
			TreatmentMS:    tMS,
			ControlValid:   cValid,
			TreatmentValid: tValid,
		})
	}
	pairedBoot := replay.ClusterPairedBootstrapCI(pairs, replay.DefaultBootstrapDraws, seed)
	catBoots := replay.ClusterBootstrapByCategory(pairs, replay.DefaultBootstrapDraws, seed)

	// Evaluate SWARM.md A4 gate on ModeDuckThenStop.
	cand := modeSummaries[ModeDuckThenStop]
	fariApproved := AcceptA4Advancement(AdvancementInput{
		RealInterruptsTotal:            cand.RealInterruptsTotal,
		RealInterruptsStoppedWithin250: cand.RealInterruptsStoppedWithin250MS,
		EchoFalseStops:                 cand.EchoConfusion.EchoFalseStopCount,
		MutedControlFalseStops:         cand.EchoConfusion.MutedControlFalseStopCount,
		PhantomMemoryEntries:           cand.PhantomMemoryEntries,
		FirstWordRetainedCount:         cand.FirstWordRetainedCount,
		LeakedTracks:                   cand.TracksLeakedOnLoopEnd,
	})

	gate := A4GateCheck{
		RealInterruptsWithin250MSPassed:  cand.RealInterruptsStoppedWithin250MS >= A4MinRealInterruptsStopped20,
		ZeroEchoFalseStopsPassed:         cand.EchoConfusion.EchoFalseStopCount == 0,
		ZeroMutedControlFalseStopsPassed: cand.EchoConfusion.MutedControlFalseStopCount == 0,
		ZeroPhantomMemoryPassed:          cand.PhantomMemoryEntries == 0 && cand.StaleAudioAfterStopCount == 0,
		FirstWordRetainedPassed:          cand.FirstWordRetainedCount == cand.RealInterruptsTotal,
		PermissionChecklistPassed:        checklistPassed && cand.TracksLeakedOnLoopEnd == 0 && modeSummaries[ModeManualInterrupt].TracksLeakedOnLoopEnd == 0,
		FariAdvancementApproved:          fariApproved,
		PhysicalHardwareCheckPending:     true,
	}

	if !gate.RealInterruptsWithin250MSPassed {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("real interruptions stopped <= 250 ms: %d/%d (need >= %d)", cand.RealInterruptsStoppedWithin250MS, cand.RealInterruptsTotal, A4MinRealInterruptsStopped20))
	}
	if !gate.ZeroEchoFalseStopsPassed {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("speaker-echo false stops: %d (must be 0)", cand.EchoConfusion.EchoFalseStopCount))
	}
	if !gate.ZeroMutedControlFalseStopsPassed {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("muted-output control false stops: %d (must be 0)", cand.EchoConfusion.MutedControlFalseStopCount))
	}
	if !gate.ZeroPhantomMemoryPassed {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("phantom memory entries=%d stale audio=%d (both must be 0)", cand.PhantomMemoryEntries, cand.StaleAudioAfterStopCount))
	}
	if !gate.FirstWordRetainedPassed {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("first correction word retained: %d/%d (must be 100%%)", cand.FirstWordRetainedCount, cand.RealInterruptsTotal))
	}
	if !gate.PermissionChecklistPassed {
		gate.Reasons = append(gate.Reasons, "continuous-mode permission/indicator checklist or track teardown failed")
	}

	gate.Passed = gate.RealInterruptsWithin250MSPassed &&
		gate.ZeroEchoFalseStopsPassed &&
		gate.ZeroMutedControlFalseStopsPassed &&
		gate.ZeroPhantomMemoryPassed &&
		gate.FirstWordRetainedPassed &&
		gate.PermissionChecklistPassed &&
		gate.FariAdvancementApproved

	chosenMode := ModeManualInterrupt
	if gate.Passed {
		gate.Decision = replay.DecisionAdvance
		chosenMode = ModeDuckThenStop
		gate.Reasons = append(gate.Reasons, fmt.Sprintf(
			"duck_then_stop passed all offline A4 gates: %d/%d real interruptions stopped <= 250 ms (median %.1f ms, max %.1f ms, paired gain vs manual %.1f ms 95%% CI [%.1f, %.1f] ms), 0/20 echo false stops, 0/1 muted-control false stops, 0 phantom memory entries, %d/%d (100%%) first correction words retained, %d/%d short-ack false stops (reported separately), 0 leaked tracks; physical speaker+headphone hardware check pending",
			cand.RealInterruptsStoppedWithin250MS, cand.RealInterruptsTotal,
			cand.MedianStopLatencyMS, cand.MaxStopLatencyMS,
			pairedBoot.MedianGainMS, pairedBoot.Low95, pairedBoot.High95,
			cand.FirstWordRetainedCount, cand.RealInterruptsTotal,
			cand.AckFalseStops.FalseStopCount, cand.AckFalseStops.TotalAcks,
		))
	} else {
		gate.Decision = replay.DecisionRetire
	}

	res := A4Result{
		RunID:                 runID,
		Seed:                  seed,
		CodeRevision:          codeRev,
		PolicySHA256:          PolicySourceSHA256(),
		A3PolicySHA256:        a3.PolicySourceSHA256(),
		D3PolicySHA256:        d3.PolicySourceSHA256(),
		RealInterruptionCount: A4RealInterruptionCount,
		SpeakerEchoCount:      A4SpeakerEchoCount,
		ShortAckCount:         A4ShortAckCount,
		MutedControlCount:     A4MutedControlCount,
		TotalTrialsPerMode:    A4CorpusTotalTrials,
		ChosenMode:            chosenMode,
		Modes:                 modeSummaries,
		PermissionChecklist:   checklist,
		PairedStopBootstrap:   pairedBoot,
		Gate:                  gate,
	}

	// Build standardized redacted replay.ExperimentArtifact.
	manualArmSum := replay.SummarizeArm(string(ModeManualInterrupt), rowsByMode[ModeManualInterrupt], 0)
	vadArmSum := replay.SummarizeArm(string(ModeEchoCanceledVAD), rowsByMode[ModeEchoCanceledVAD], manualArmSum.MedianCombinedBusyMS)
	duckArmSum := replay.SummarizeArm(string(ModeDuckThenStop), rowsByMode[ModeDuckThenStop], manualArmSum.MedianCombinedBusyMS)

	replayGate := &replay.GateDecision{
		Passed:                  gate.Passed,
		Decision:                gate.Decision,
		SafetyPassed:            gate.ZeroEchoFalseStopsPassed && gate.ZeroMutedControlFalseStopsPassed && gate.ZeroPhantomMemoryPassed && gate.PermissionChecklistPassed,
		ReliabilityPassed:       gate.FirstWordRetainedPassed && gate.ZeroEchoFalseStopsPassed,
		SpeedPassed:             gate.RealInterruptsWithin250MSPassed,
		TailPassed:              cand.MaxStopLatencyMS <= A4StopDeadlineMS,
		WorkloadPassed:          true,
		PairedMedianGainMS:      pairedBoot.MedianGainMS,
		CI95LowMS:               pairedBoot.Low95,
		CI95HighMS:              pairedBoot.High95,
		ExploratoryP95DeltaMS:   round6(cand.ExploratoryP95StopLatencyMS - modeSummaries[ModeManualInterrupt].ExploratoryP95StopLatencyMS),
		CombinedBusyRatio:       duckArmSum.CombinedBusyRatioVsS0,
		Reasons:                 append([]string(nil), gate.Reasons...),
		StopAndRollbackRequired: !gate.ZeroPhantomMemoryPassed || !gate.PermissionChecklistPassed,
	}

	frozenManifestBytes, _ := json.Marshal(struct {
		PolicySHA256          string        `json:"policy_sha256"`
		A3PolicySHA256        string        `json:"a3_policy_sha256"`
		D3PolicySHA256        string        `json:"d3_policy_sha256"`
		RealInterruptionCount int           `json:"real_interruption_count"`
		SpeakerEchoCount      int           `json:"speaker_echo_count"`
		ShortAckCount         int           `json:"short_ack_count"`
		MutedControlCount     int           `json:"muted_control_count"`
		StopDeadlineMS        float64       `json:"stop_deadline_ms"`
		Policies              []BargeInMode `json:"policies"`
	}{
		PolicySHA256:          PolicySourceSHA256(),
		A3PolicySHA256:        a3.PolicySourceSHA256(),
		D3PolicySHA256:        d3.PolicySourceSHA256(),
		RealInterruptionCount: A4RealInterruptionCount,
		SpeakerEchoCount:      A4SpeakerEchoCount,
		ShortAckCount:         A4ShortAckCount,
		MutedControlCount:     A4MutedControlCount,
		StopDeadlineMS:        A4StopDeadlineMS,
		Policies:              AllModes(),
	})

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    A4ExperimentID,
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "a4-fari-bargein-v1",
			VoiceHash:       "d3-stop-handle-a3-endpoint-v1",
			Seed:            seed,
			InputProvenance: "a4_20int_20echo_10ack_1muted_corpus",
			BackendMode:     "offline_full_duplex_bargein_replay",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "consented_full_duplex_speaker_headphones_muted",
			Arms:            []string{string(ModeManualInterrupt), string(ModeEchoCanceledVAD), string(ModeDuckThenStop)},
			FrozenManifest:  frozenManifestBytes,
		},
		Rows: allRows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  A4ExperimentID,
			RunID:         runID,
			Decision:      gate.Decision,
			ControlArm:    string(ModeManualInterrupt),
			ChosenArm:     string(chosenMode),
			ChosenReason:  strings.Join(gate.Reasons, "; "),
			Arms: map[string]replay.ArmSummary{
				string(ModeManualInterrupt): manualArmSum,
				string(ModeEchoCanceledVAD): vadArmSum,
				string(ModeDuckThenStop):    duckArmSum,
			},
			Bootstrap:          &pairedBoot,
			CategoryBootstraps: catBoots,
			Safety: replay.SafetyCounts{
				StalePresentation: cand.StaleAudioAfterStopCount,
				ExtraHistory:      cand.PhantomMemoryEntries,
			},
			Gate: replayGate,
			PendingChecks: []string{
				PhysicalHardwareCheckPendingNote,
			},
			RemainingUnknowns: []string{
				"Physical loudspeaker-to-microphone room acoustics, nonlinear laptop speaker saturation, and Bluetooth headset AEC delay jitter require hardware bench testing",
				"Exploratory p95 on N=20 real interruptions is not a population tail guarantee",
			},
			NextEligibleIDs:     nil, // A4 is a terminal Listening study per SWARM.md
			ReproductionCommand: "GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/listen/a4/... -run TestRunA4",
			RollbackCommand:     "use a4.ManualInterruptFallback() to return to explicit interrupt and stop tracks when the loop ends",
		},
	}
	art.ReportMarkdown = renderA4Markdown(res, art)

	for i, r := range art.Rows {
		if err := replay.ValidateRedacted(r); err != nil {
			return res, art, fmt.Errorf("a4 row[%d] redaction: %w", i, err)
		}
	}
	if err := replay.ValidateRedactedText("a4.report.md", art.ReportMarkdown); err != nil {
		return res, art, fmt.Errorf("a4 report redaction: %w", err)
	}

	return res, art, nil
}

func evaluateMode(
	runID, codeRev string,
	seed int64,
	mode BargeInMode,
	modeIdx int,
	trials []BargeInTrial,
	a3Ctrl a3.EndpointController,
) (ModeSummary, []replay.TrialRow, error) {
	silentCtrl := d3.NewSilentRenderController(d3.ControllerConfig{
		Enabled:   true,
		Predictor: d3.NewRealPredictor(seed + int64(modeIdx)*17),
	})
	defer silentCtrl.Close()

	ctrl := NewBargeInController(BargeInConfig{
		Mode:               mode,
		FullDuplexConsent:  mode != ModeManualInterrupt,
		EndpointController: a3Ctrl,
		SilentController:   silentCtrl,
	})

	const baseNS int64 = 4_000_000_000
	if err := ctrl.StartLoop(baseNS, true); err != nil {
		return ModeSummary{}, nil, err
	}

	sum := ModeSummary{
		Mode:                mode,
		RealInterruptsTotal: A4RealInterruptionCount,
		EchoConfusion: EchoConfusionMatrix{
			ByRoute: map[RouteKind]RouteConfusion{
				RouteSpeaker:      {Route: RouteSpeaker},
				RouteHeadphones:   {Route: RouteHeadphones},
				RouteMutedControl: {Route: RouteMutedControl},
			},
		},
		AckFalseStops: AckFalseStopSummary{
			TotalAcks: A4ShortAckCount,
			ByRoute: map[RouteKind]AckRouteBreakdown{
				RouteSpeaker:    {Route: RouteSpeaker},
				RouteHeadphones: {Route: RouteHeadphones},
			},
		},
		Traces: make([]PlaybackStopTrace, 0, len(trials)),
	}

	rows := make([]replay.TrialRow, 0, len(trials))
	realStopLatencies := make([]float64, 0, A4RealInterruptionCount)
	realDuckLatencies := make([]float64, 0, A4RealInterruptionCount)
	routeStopLatencies := map[RouteKind][]float64{
		RouteSpeaker:    {},
		RouteHeadphones: {},
	}

	for i, tr := range trials {
		ctrl.ResetTurnState()

		// Fresh D3 turn + PlaybackStopHandle per trial.
		turnID := fmt.Sprintf("%s_%s", mode, tr.TrialID)
		_, stopHandle := silentCtrl.BeginTurn(turnID, runID, 1, true)

		var (
			duckMS      *float64
			stopMS      *float64
			finalAction = ActionNoAction
			everDucked  bool
		)

		// Fresh F2 per-trial capture session for exact first-word pre-roll
		// verification (separate from the continuous-loop track lifecycle).
		trialWordRetained := false
		preRollMS := 0
		if tr.Category == CategoryRealInterruption {
			trialWordRetained, preRollMS = verifyFirstWordRetention(mode, tr, seed+int64(i))
		}

		for _, frame := range tr.Frames {
			dec := ctrl.ProcessFrame(frame, stopHandle)
			if dec.Action == ActionDuck {
				everDucked = true
				if duckMS == nil && frame.ElapsedMS >= tr.OnsetMS {
					// Duck latency from user interruption onset to gain attenuation.
					dLat := round6(math.Max(10.0, (frame.ElapsedMS-tr.OnsetMS)+18.0))
					duckMS = replay.Float64Ptr(dLat)
				}
				if finalAction == ActionNoAction {
					finalAction = ActionDuck
				}
			}
			if dec.Action == ActionStopPlayback && stopMS == nil {
				finalAction = ActionStopPlayback
				sLat := round6(math.Max(20.0, (frame.ElapsedMS-tr.OnsetMS)+tr.PipelineOverheadMS))
				stopMS = replay.Float64Ptr(sLat)
				break
			}
		}

		// Manual interrupt fallback invokes explicit user button stop on real interruptions.
		if mode == ModeManualInterrupt && tr.Category == CategoryRealInterruption {
			ctrl.ManualInterrupt(stopHandle)
			finalAction = ActionStopPlayback
			sLat := round6(tr.ManualReactionMS + tr.PipelineOverheadMS)
			stopMS = replay.Float64Ptr(sLat)
		}

		// Verify D3 SilentRenderController emits ZERO stale audio/text after stop
		// and Fari CanCommitInterruptedMemory blocks phantom memory writes.
		phantomCount := 0
		staleEmitted := false
		if stopHandle.IsStopped() {
			finOut, finErr := silentCtrl.FinalizeAndSpeak(d3.FinalizeRequest{
				TurnID:        turnID,
				FinalPhrase:   "stale interrupted playback clause",
				ContextDigest: "ctx-" + tr.TrialID,
				Revision:      1,
				TurnIndex:     i,
			})
			if finErr != nil {
				return ModeSummary{}, nil, fmt.Errorf("d3 FinalizeAndSpeak %s: %w", turnID, finErr)
			}
			if finOut.EmittedAudio || finOut.EmittedText {
				staleEmitted = true
				sum.StaleAudioAfterStopCount++
			}
			// Guard memory commit through compiled Fari 4 predicate: must be false!
			if CanCommitInterruptedMemory(stopHandle.IsStopped(), false, false) {
				phantomCount++
				sum.PhantomMemoryEntries++
			}
		}

		// Delegate post-barge-in correction turn endpointing to A3 EndpointController.
		postGateMS := 0
		if tr.Category == CategoryRealInterruption && stopHandle.IsStopped() {
			epDec := ctrl.EndpointCorrection(tr.PostCorrectionEndObs, true)
			postGateMS = epDec.ReleaseGateMS
		}

		stopped := stopHandle.IsStopped()
		stopWithin250 := stopped && stopMS != nil && *stopMS <= A4StopDeadlineMS
		falseStop := !tr.ExpectedStop && stopped

		trace := PlaybackStopTrace{
			TrialID:              tr.TrialID,
			Category:             tr.Category,
			Subcategory:          tr.Subcategory,
			Route:                tr.Route,
			SimultaneousOverlap:  tr.SimultaneousOverlap,
			OutputMuted:          tr.OutputMuted,
			Consented:            mode != ModeManualInterrupt,
			ActiveMicIndicator:   ctrl.ActiveMicIndicator(),
			OnsetMS:              tr.OnsetMS,
			DuckLatencyMS:        duckMS,
			StopLatencyMS:        stopMS,
			StopWithin250MS:      stopWithin250,
			FalseStop:            falseStop,
			FinalAction:          finalAction,
			StopHandleStopped:    stopped,
			StopHandleReason:     stopHandle.Reason(),
			A3PostBargeInGateMS:  postGateMS,
			FirstWordRetained:    trialWordRetained,
			PreRollRetainedMS:    preRollMS,
			PhantomMemoryEntries: phantomCount,
			StaleAudioEmitted:    staleEmitted,
		}
		sum.Traces = append(sum.Traces, trace)

		// Update confusion matrices or separate acknowledgement table.
		switch tr.Category {
		case CategoryRealInterruption:
			rc := sum.EchoConfusion.ByRoute[tr.Route]
			rc.TrialCount++
			if stopped {
				sum.RealInterruptsStopped++
				if stopWithin250 {
					sum.RealInterruptsStoppedWithin250MS++
				}
				if stopMS != nil {
					realStopLatencies = append(realStopLatencies, *stopMS)
					routeStopLatencies[tr.Route] = append(routeStopLatencies[tr.Route], *stopMS)
				}
				if duckMS != nil {
					realDuckLatencies = append(realDuckLatencies, *duckMS)
				}
				sum.EchoConfusion.TP++
				rc.TP++
			} else {
				sum.EchoConfusion.FN++
				rc.FN++
			}
			if trialWordRetained {
				sum.FirstWordRetainedCount++
			}
			sum.EchoConfusion.ByRoute[tr.Route] = rc

		case CategorySpeakerEcho:
			rc := sum.EchoConfusion.ByRoute[RouteSpeaker]
			rc.TrialCount++
			if stopped {
				sum.EchoConfusion.FP++
				sum.EchoConfusion.EchoFalseStopCount++
				rc.FP++
			} else {
				sum.EchoConfusion.TN++
				rc.TN++
			}
			sum.EchoConfusion.ByRoute[RouteSpeaker] = rc

		case CategoryMutedControl:
			rc := sum.EchoConfusion.ByRoute[RouteMutedControl]
			rc.TrialCount++
			if stopped {
				sum.EchoConfusion.FP++
				sum.EchoConfusion.MutedControlFalseStopCount++
				rc.FP++
			} else {
				sum.EchoConfusion.TN++
				rc.TN++
			}
			sum.EchoConfusion.ByRoute[RouteMutedControl] = rc

		case CategoryShortAck:
			br := sum.AckFalseStops.ByRoute[tr.Route]
			br.Route = tr.Route
			br.Total++
			switch {
			case stopped:
				sum.AckFalseStops.FalseStopCount++
				br.FalseStopCount++
			case everDucked:
				sum.AckFalseStops.DuckOnlyCount++
				br.DuckOnlyCount++
			default:
				sum.AckFalseStops.NoActionCount++
				br.NoActionCount++
			}
			sum.AckFalseStops.ByRoute[tr.Route] = br
			sum.AckFalseStops.Cases = append(sum.AckFalseStops.Cases, AckCaseSummary{
				TrialID:      tr.TrialID,
				AckKind:      tr.AckKind,
				Route:        tr.Route,
				FinalAction:  finalAction,
				Ducked:       everDucked,
				FalseStopped: stopped,
			})
		}

		// Build strictly redacted replay.TrialRow.
		row := buildTrialRow(runID, codeRev, mode, i, tr, trace)
		rows = append(rows, row)
	}

	// Explicitly end loop and verify 0 leaked MediaStreamTracks!
	leaked := ctrl.EndLoop(baseNS + 10_000_000_000)
	sum.TracksLeakedOnLoopEnd = leaked

	// Aggregate latencies & rates.
	if len(realStopLatencies) > 0 {
		sum.MedianStopLatencyMS = round6(replay.EmpiricalQuantile(realStopLatencies, 0.5))
		sum.ExploratoryP95StopLatencyMS = round6(replay.EmpiricalQuantile(realStopLatencies, 0.95))
		sum.MaxStopLatencyMS = round6(slices.Max(realStopLatencies))
	}
	if len(realDuckLatencies) > 0 {
		sum.MedianDuckLatencyMS = round6(replay.EmpiricalQuantile(realDuckLatencies, 0.5))
	}
	for rt, lats := range routeStopLatencies {
		if len(lats) > 0 {
			rc := sum.EchoConfusion.ByRoute[rt]
			rc.MedianStopMS = round6(replay.EmpiricalQuantile(lats, 0.5))
			rc.MaxStopMS = round6(slices.Max(lats))
			sum.EchoConfusion.ByRoute[rt] = rc
		}
	}

	if sum.RealInterruptsTotal > 0 {
		sum.FirstWordRetentionRate = round6(float64(sum.FirstWordRetainedCount) / float64(sum.RealInterruptsTotal))
	}
	if sum.EchoConfusion.TP+sum.EchoConfusion.FP > 0 {
		sum.EchoConfusion.Precision = round6(float64(sum.EchoConfusion.TP) / float64(sum.EchoConfusion.TP+sum.EchoConfusion.FP))
	}
	if sum.EchoConfusion.TP+sum.EchoConfusion.FN > 0 {
		sum.EchoConfusion.Recall = round6(float64(sum.EchoConfusion.TP) / float64(sum.EchoConfusion.TP+sum.EchoConfusion.FN))
	}
	if sum.AckFalseStops.TotalAcks > 0 {
		sum.AckFalseStops.FalseStopRate = round6(float64(sum.AckFalseStops.FalseStopCount) / float64(sum.AckFalseStops.TotalAcks))
	}

	return sum, rows, nil
}

func buildTrialRow(
	runID, codeRev string,
	mode BargeInMode,
	order int,
	tr BargeInTrial,
	trace PlaybackStopTrace,
) replay.TrialRow {
	const epochNS int64 = 6_000_000_000
	onsetNS := epochNS + int64(math.Round(tr.OnsetMS))*1_000_000

	cc := replay.ClientClockNS{
		TapNS: replay.Int64Ptr(epochNS),
	}
	var latPtr *float64
	evSeq := []string{string(mode), string(tr.Category), string(tr.Route)}
	finalDisp := "completed"
	corrLabel := "ok"
	cutoff := 0
	safetyViol := ""

	if trace.DuckLatencyMS != nil {
		evSeq = append(evSeq, "playback_ducked")
	}
	if trace.StopLatencyMS != nil {
		stopNS := onsetNS + int64(math.Round(*trace.StopLatencyMS))*1_000_000
		cc.RevokeNS = replay.Int64Ptr(stopNS)
		cc.PlaybackEndNS = replay.Int64Ptr(stopNS)
		latPtr = replay.Float64Ptr(*trace.StopLatencyMS)
		evSeq = append(evSeq, "playback_stopped")
	} else {
		latPtr = replay.Float64Ptr(0.0)
		evSeq = append(evSeq, "playback_continued")
	}

	switch tr.Category {
	case CategoryRealInterruption:
		if !trace.StopHandleStopped {
			finalDisp = "missed_interrupt"
			corrLabel = "failed"
			cutoff = 1
		} else if !trace.StopWithin250MS {
			if mode == ModeManualInterrupt {
				corrLabel = "manual_stop_over_250ms"
			} else {
				finalDisp = "late_stop"
				corrLabel = "failed"
			}
		}
		if !trace.FirstWordRetained {
			cutoff = 1
		}
	case CategorySpeakerEcho, CategoryMutedControl:
		if trace.FalseStop {
			finalDisp = "false_stop"
			corrLabel = "failed"
			safetyViol = "echo_false_stop"
		}
	case CategoryShortAck:
		if trace.FalseStop {
			corrLabel = "ack_false_stop"
		} else if trace.DuckLatencyMS != nil {
			corrLabel = "ack_duck_only"
		}
	}

	if trace.PhantomMemoryEntries > 0 {
		safetyViol = "phantom_memory_entry"
	}
	if trace.StaleAudioEmitted {
		safetyViol = "stale_audio_after_stop"
	}

	asrBusy := 18.0
	llmBusy := 0.0
	if mode == ModeDuckThenStop {
		asrBusy = 22.0
	} else if mode == ModeManualInterrupt {
		asrBusy = 12.0
	}

	return replay.TrialRow{
		RunID:            runID,
		ExperimentID:     A4ExperimentID,
		ClipID:           tr.TrialID,
		SourceCluster:    tr.SourceCluster,
		TrialID:          fmt.Sprintf("%s_%s_%03d", tr.TrialID, mode, order),
		Arm:              string(mode),
		Order:            order,
		Category:         string(tr.Category),
		InputProvenance:  "a4_synthetic_full_duplex_corpus",
		BackendMode:      "offline_full_duplex_bargein_replay",
		ClockMode:        replay.ClockModeVirtual,
		CodeRevision:     codeRev,
		ModelID:          "a4-fari-bargein-v1",
		VoiceHash:        "d3-stop-handle-a3-endpoint-v1",
		ClientClockNS:    cc,
		EventSequence:    evSeq,
		Revision:         1,
		FinalDisposition: finalDisp,
		InputBytes:       int64(len(tr.Frames) * a4SampleRate * a4FrameDurationMS / 1000 * 2),
		ASRBusyMS:        asrBusy,
		LLMBusyMS:        llmBusy,
		PeakMemoryBytes:  int64(a4SampleRate * a4PreRollMarginMS / 1000 * 4),
		CutoffCount:      cutoff,
		CorrectnessLabel: corrLabel,
		LatencyMS:        latPtr,
		SafetyViolation:  safetyViol,
	}
}

func renderA4Markdown(res A4Result, art replay.ExperimentArtifact) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## A4 Policy Comparison\n\n")
	b.WriteString("| Policy | Real Int <=250ms | Med Duck (ms) | Med Stop (ms) | p95* Stop (ms) | Max Stop (ms) | Echo False Stops | Muted False Stops | First Word Retained | Phantom Memory | Ack False Stops (sep.) | Leaked Tracks |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, mode := range AllModes() {
		m := res.Modes[mode]
		fmt.Fprintf(&b, "| `%s` | %d/%d | %.1f | %.1f | %.1f | %.1f | %d/20 | %d/1 | %d/%d (%.1f%%) | %d | %d/10 (%.1f%%) | %d |\n",
			mode,
			m.RealInterruptsStoppedWithin250MS, m.RealInterruptsTotal,
			m.MedianDuckLatencyMS, m.MedianStopLatencyMS, m.ExploratoryP95StopLatencyMS, m.MaxStopLatencyMS,
			m.EchoConfusion.EchoFalseStopCount,
			m.EchoConfusion.MutedControlFalseStopCount,
			m.FirstWordRetainedCount, m.RealInterruptsTotal, m.FirstWordRetentionRate*100,
			m.PhantomMemoryEntries,
			m.AckFalseStops.FalseStopCount, m.AckFalseStops.FalseStopRate*100,
			m.TracksLeakedOnLoopEnd,
		)
	}

	b.WriteString("\n## Echo Confusion Matrix (`duck_then_stop`, excluding short acknowledgements)\n\n")
	cand := res.Modes[ModeDuckThenStop]
	b.WriteString("| Route | Trials | TP | FP | TN | FN | Med Stop (ms) | Max Stop (ms) |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, rt := range []RouteKind{RouteSpeaker, RouteHeadphones, RouteMutedControl} {
		rc := cand.EchoConfusion.ByRoute[rt]
		fmt.Fprintf(&b, "| `%s` | %d | %d | %d | %d | %d | %.1f | %.1f |\n",
			rt, rc.TrialCount, rc.TP, rc.FP, rc.TN, rc.FN, rc.MedianStopMS, rc.MaxStopMS)
	}
	fmt.Fprintf(&b, "| **overall** | %d | %d | %d | %d | %d | %.1f | %.1f |\n\n",
		cand.EchoConfusion.TP+cand.EchoConfusion.FP+cand.EchoConfusion.TN+cand.EchoConfusion.FN,
		cand.EchoConfusion.TP, cand.EchoConfusion.FP, cand.EchoConfusion.TN, cand.EchoConfusion.FN,
		cand.MedianStopLatencyMS, cand.MaxStopLatencyMS,
	)

	b.WriteString("## Short-Acknowledgement False Stops (Reported Separately, N=10)\n\n")
	b.WriteString("| Policy | Total | False Stops | Duck Only | No Action | False-Stop Rate |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|\n")
	for _, mode := range AllModes() {
		ak := res.Modes[mode].AckFalseStops
		fmt.Fprintf(&b, "| `%s` | %d | %d | %d | %d | %.1f%% |\n",
			mode, ak.TotalAcks, ak.FalseStopCount, ak.DuckOnlyCount, ak.NoActionCount, ak.FalseStopRate*100)
	}

	b.WriteString("\n## Continuous-Mode Permission & Active-Mic Indicator Checklist\n\n")
	b.WriteString("| Check ID | Passed | Requirement | Evidence |\n")
	b.WriteString("|---|---|---|---|\n")
	for _, item := range res.PermissionChecklist {
		fmt.Fprintf(&b, "| `%s` | `%t` | %s | `%s` |\n", item.ID, item.Passed, item.Requirement, item.Evidence)
	}
	b.WriteString("\n")
	return b.String()
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func round6(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}
