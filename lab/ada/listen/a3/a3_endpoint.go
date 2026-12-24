package a3

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/runtime"
)

const (
	// A3ExperimentID is the canonical SWARM.md experiment identifier for A3.
	A3ExperimentID = "A3"

	// A3ArmFixed560 is the frozen 560 ms silence-gate control arm.
	A3ArmFixed560 = "A3_FIXED_560"

	// A3ArmAdaptiveShadow is the adaptive 320/400/480/560/900 ms shadow-mode treatment arm.
	A3ArmAdaptiveShadow = "A3_ADAPTIVE_SHADOW"

	// A3CorpusTotalTurns is the SWARM.md required 100 labeled turns.
	A3CorpusTotalTurns = 100

	// A3LongPauseCount is the SWARM.md required 40 pauses from 420 to 900 ms.
	A3LongPauseCount = 40

	// A3CompleteTurnCount is the number of truly complete turns in the 100-turn corpus.
	A3CompleteTurnCount = 45

	// A3BreathCount is the number of breath-pause turns in the 100-turn corpus.
	A3BreathCount = 5

	// A3CorrectionCount is the number of deliberate-correction turns in the 100-turn corpus.
	A3CorrectionCount = 5

	// A3OverlapCount is the number of overlapping-sound turns in the 100-turn corpus.
	A3OverlapCount = 5

	// A3MinCompleteMedianGainMS is the SWARM.md gate (>= 100 ms median gain on truly complete turns).
	A3MinCompleteMedianGainMS = 100.0

	// A3MaxOverallP95RegressionMS is the SWARM.md gate (<= 100 ms overall p95 regression).
	A3MaxOverallP95RegressionMS = 100.0

	// A3Sub500MSThresholdMS is the SWARM.md reporting milestone for end-to-meaningful onset.
	A3Sub500MSThresholdMS = 500.0

	// Turn categories in the 100-turn shadow replay corpus.
	CategoryCompleteTurn         = "complete_turn"
	CategoryLongPause420To900    = "long_pause_420_900"
	CategoryBreathPause          = "breath_pause"
	CategoryDeliberateCorrection = "deliberate_correction"
	CategoryOverlappingSound     = "overlapping_sound"

	// LiveTrialAdvisory states the SWARM.md requirement that shadow replay only
	// unlocks a supervised private trial, never unsupervised live rollout.
	LiveTrialAdvisory = "Move only to a supervised private trial"
)

// SweepBaseConfPPMs defines the confidence threshold sweep for the A3
// risk-versus-delay curve (from permissive 0.15 to ultra-conservative 0.96).
var SweepBaseConfPPMs = []int{
	150_000,
	250_000,
	350_000,
	450_000,
	550_000,
	600_000,
	700_000,
	800_000,
	900_000,
	960_000,
}

// ---------------------------------------------------------------------------
// Clean Exported Interfaces for Downstream A4, B4, and E4
// ---------------------------------------------------------------------------

// EndpointDecision is the structured release-gate decision exported for A4, B4, and E4.
type EndpointDecision struct {
	ReleaseGateMS  int                    `json:"release_gate_ms"`           // Effective release gate: 320, 400, 480, 560, or 900 ms
	ShadowGateMS   int                    `json:"shadow_gate_ms,omitempty"`  // Counterfactual adaptive gate when ShadowMode is true
	Abstained      bool                   `json:"abstained"`                 // True when predictor abstained, transport was unverified, or confidence was below threshold
	EarlyReleased  bool                   `json:"early_released"`            // True iff ReleaseGateMS < 560
	HeldIncomplete bool                   `json:"held_incomplete,omitempty"` // True iff ReleaseGateMS == 900 (uncertain incomplete clause hold)
	ShadowMode     bool                   `json:"shadow_mode,omitempty"`     // True when live gate was locked to 560 ms in shadow mode
	TransportReady bool                   `json:"transport_ready"`           // True when E2 verified prefix/tail was confirmed
	Reason         string                 `json:"reason"`                    // Opaque machine-readable reason slug
	Prediction     listen.PausePrediction `json:"prediction"`                // Underlying locked A2 continuation prediction
}

// EndpointController is the clean adaptive endpoint control interface exported
// for A4 (barge-in), B4 (spoken repair), and E4 (adaptive policy).
type EndpointController interface {
	Name() string
	Enabled() bool
	ShadowMode() bool
	Decide(obs listen.PauseObservation, transportReady bool) EndpointDecision
	DecideWithTransport(obs listen.PauseObservation, req runtime.AudioTransferRequest) (EndpointDecision, runtime.AudioTransferResult, error)
}

type fixed560Controller struct {
	fallbackPred *listen.FixedTriggerFallback
	transport    runtime.AudioTransport
}

// Fixed560Fallback returns the explicit SWARM.md A3 safe fallback controller:
// reinstate the 560 ms fixed silence endpoint, retain preview-only decisions,
// and use runtime.FullWAVFallback() for canonical full WAV validation.
func Fixed560Fallback() EndpointController {
	return &fixed560Controller{
		fallbackPred: listen.NewFixedTriggerFallback(listen.A2DefaultFallbackTriggerMS),
		transport:    runtime.FullWAVFallback(),
	}
}

func (f *fixed560Controller) Name() string     { return "fixed_560_fallback" }
func (f *fixed560Controller) Enabled() bool    { return false }
func (f *fixed560Controller) ShadowMode() bool { return false }

func (f *fixed560Controller) Decide(obs listen.PauseObservation, transportReady bool) EndpointDecision {
	pred := f.fallbackPred.Predict(obs)
	gate := EvalSelectReleaseGate(
		false,
		false,
		listen.ProbToPPM(pred.ContinuationProb),
		listen.ProbToPPM(pred.Confidence),
		pred.Abstain,
		transportReady,
		isIncompleteClause(obs),
	)
	return EndpointDecision{
		ReleaseGateMS:  gate,
		Abstained:      false,
		EarlyReleased:  false,
		TransportReady: transportReady,
		Reason:         "fixed_560_fallback",
		Prediction:     pred,
	}
}

func (f *fixed560Controller) DecideWithTransport(obs listen.PauseObservation, req runtime.AudioTransferRequest) (EndpointDecision, runtime.AudioTransferResult, error) {
	trRes, err := f.transport.Transfer(req)
	if err != nil {
		return f.Decide(obs, false), runtime.AudioTransferResult{}, err
	}
	return f.Decide(obs, false), trRes, nil
}

type adaptiveEndpointController struct {
	name              string
	pred              listen.PausePredictor
	enabled           bool
	shadowMode        bool
	thresholds        ReleaseThresholds
	useLockedFari     bool
	primaryTransport  runtime.AudioTransport
	fallbackTransport runtime.AudioTransport
}

// DefaultEndpointController constructs the locked A3 adaptive endpoint controller
// consuming a frozen A2 PausePredictor and E2 ModeVerifiedPrefixTail transport
// (with safe FullWAVFallback). When enabled is false, or if pred is nil or
// unfrozen, it fails closed to the 560 ms gate.
func DefaultEndpointController(pred listen.PausePredictor, enabled bool) EndpointController {
	return &adaptiveEndpointController{
		name:              "a3_adaptive_endpoint",
		pred:              pred,
		enabled:           enabled,
		shadowMode:        false,
		thresholds:        DefaultReleaseThresholds(),
		useLockedFari:     true,
		primaryTransport:  runtime.NewAudioTransport(runtime.ModeVerifiedPrefixTail),
		fallbackTransport: runtime.FullWAVFallback(),
	}
}

// NewShadowEndpointController constructs a shadow-mode EndpointController whose
// live ReleaseGateMS is always locked to 560 ms by the Fari 4 policy while
// ShadowGateMS records the counterfactual adaptive gate (320/400/480/560/900).
func NewShadowEndpointController(pred listen.PausePredictor, enabled bool) EndpointController {
	return &adaptiveEndpointController{
		name:              "a3_adaptive_shadow",
		pred:              pred,
		enabled:           enabled,
		shadowMode:        true,
		thresholds:        DefaultReleaseThresholds(),
		useLockedFari:     true,
		primaryTransport:  runtime.NewAudioTransport(runtime.ModeVerifiedPrefixTail),
		fallbackTransport: runtime.FullWAVFallback(),
	}
}

// NewThresholdEndpointController constructs an EndpointController with explicit
// ReleaseThresholds and E2 primary/fallback AudioTransport instances (used for
// risk-vs-delay threshold sweeps and custom transport fallback verification).
func NewThresholdEndpointController(
	pred listen.PausePredictor,
	enabled bool,
	shadowMode bool,
	th ReleaseThresholds,
	primaryTransport runtime.AudioTransport,
	fallbackTransport runtime.AudioTransport,
) EndpointController {
	if primaryTransport == nil {
		primaryTransport = runtime.NewAudioTransport(runtime.ModeVerifiedPrefixTail)
	}
	if fallbackTransport == nil {
		fallbackTransport = runtime.FullWAVFallback()
	}
	useLocked := th == DefaultReleaseThresholds()
	return &adaptiveEndpointController{
		name:              fmt.Sprintf("a3_adaptive_conf%d", th.MinConf480PPM),
		pred:              pred,
		enabled:           enabled,
		shadowMode:        shadowMode,
		thresholds:        th,
		useLockedFari:     useLocked,
		primaryTransport:  primaryTransport,
		fallbackTransport: fallbackTransport,
	}
}

func (c *adaptiveEndpointController) Name() string     { return c.name }
func (c *adaptiveEndpointController) Enabled() bool    { return c.enabled }
func (c *adaptiveEndpointController) ShadowMode() bool { return c.shadowMode }

func (c *adaptiveEndpointController) evalGate(enabled, shadowMode bool, contProbPPM, confPPM int, abstain, transportReady, incomplete bool) int {
	if c.useLockedFari {
		return EvalSelectReleaseGate(enabled, shadowMode, contProbPPM, confPPM, abstain, transportReady, incomplete)
	}
	return EvalSelectReleaseGateThresholded(enabled, shadowMode, contProbPPM, confPPM, abstain, transportReady, incomplete, c.thresholds)
}

func (c *adaptiveEndpointController) Decide(obs listen.PauseObservation, transportReady bool) EndpointDecision {
	incomplete := isIncompleteClause(obs)

	if !c.enabled {
		var pred listen.PausePrediction
		if c.pred != nil {
			pred = c.pred.Predict(obs)
		}
		gate := c.evalGate(false, c.shadowMode, listen.ProbToPPM(pred.ContinuationProb), listen.ProbToPPM(pred.Confidence), pred.Abstain, transportReady, incomplete)
		return EndpointDecision{
			ReleaseGateMS:  gate,
			ShadowGateMS:   gate,
			Abstained:      false,
			EarlyReleased:  false,
			ShadowMode:     c.shadowMode,
			TransportReady: transportReady,
			Reason:         "disabled_fixed_560",
			Prediction:     pred,
		}
	}

	// Enforce SWARM.md locked-model rule: never release early with a nil or unfrozen predictor.
	if c.pred == nil || !c.pred.Frozen() {
		return EndpointDecision{
			ReleaseGateMS:  Gate560MS,
			ShadowGateMS:   Gate560MS,
			Abstained:      true,
			EarlyReleased:  false,
			ShadowMode:     c.shadowMode,
			TransportReady: transportReady,
			Reason:         "unfrozen_or_nil_predictor_fallback_560",
		}
	}

	pred := c.pred.Predict(obs)
	contPPM := listen.ProbToPPM(pred.ContinuationProb)
	confPPM := listen.ProbToPPM(pred.Confidence)

	liveGate := c.evalGate(true, c.shadowMode, contPPM, confPPM, pred.Abstain, transportReady, incomplete)
	proposedGate := liveGate
	if c.shadowMode {
		proposedGate = c.evalGate(true, false, contPPM, confPPM, pred.Abstain, transportReady, incomplete)
	}

	abstained, reason := classifyDecisionReason(proposedGate, pred.Abstain, transportReady, incomplete)
	if c.shadowMode {
		reason = "shadow_" + reason
	}

	dec := EndpointDecision{
		ReleaseGateMS:  liveGate,
		Abstained:      abstained,
		EarlyReleased:  liveGate < Gate560MS,
		HeldIncomplete: liveGate == Gate900MS,
		ShadowMode:     c.shadowMode,
		TransportReady: transportReady,
		Reason:         reason,
		Prediction:     pred,
	}
	if c.shadowMode {
		dec.ShadowGateMS = proposedGate
	}
	return dec
}

// DecideWithTransport executes the E2 AudioTransport transfer (falling back to
// runtime.FullWAVFallback() if the primary transport fails), verifies byte-for-byte
// prefix/tail reuse readiness, and evaluates the adaptive endpoint policy.
func (c *adaptiveEndpointController) DecideWithTransport(obs listen.PauseObservation, req runtime.AudioTransferRequest) (EndpointDecision, runtime.AudioTransferResult, error) {
	trRes, ready, err := executeVerifiedTransport(c.primaryTransport, c.fallbackTransport, req)
	if err != nil {
		return c.Decide(obs, false), runtime.AudioTransferResult{}, err
	}
	return c.Decide(obs, ready), trRes, nil
}

func executeVerifiedTransport(primary, fallback runtime.AudioTransport, req runtime.AudioTransferRequest) (runtime.AudioTransferResult, bool, error) {
	if primary == nil {
		primary = runtime.FullWAVFallback()
	}
	if fallback == nil {
		fallback = runtime.FullWAVFallback()
	}

	res, err := primary.Transfer(req)
	if err != nil || !res.Metrics.ByteForByteVerified || res.Metrics.UndetectedDiff {
		// Safe fallback to canonical FullWAVFallback on any transport error or integrity issue.
		fbReq := req
		fbReq.Faults = runtime.NoFaults()
		fbRes, fbErr := fallback.Transfer(fbReq)
		if fbErr != nil {
			return runtime.AudioTransferResult{}, false, fbErr
		}
		fbRes.Metrics.FullWAVFallbackCount = max(1, fbRes.Metrics.FullWAVFallbackCount)
		return fbRes, false, nil
	}

	// Transport is verified-ready for early release ONLY when incremental ModeVerifiedPrefixTail
	// succeeded with reuse approved, zero full-WAV fallbacks, and byte-for-byte identity confirmed.
	ready := primary.Mode() == runtime.ModeVerifiedPrefixTail &&
		res.Metrics.ByteForByteVerified &&
		!res.Metrics.UndetectedDiff &&
		res.Metrics.ReuseApproved &&
		res.Metrics.FullWAVFallbackCount == 0
	return res, ready, nil
}

func classifyDecisionReason(gate int, predAbstain, transportReady, incomplete bool) (abstained bool, reason string) {
	switch gate {
	case Gate320MS:
		return false, "confident_early_release_320"
	case Gate400MS:
		return false, "confident_early_release_400"
	case Gate480MS:
		return false, "confident_early_release_480"
	case Gate900MS:
		return true, "incomplete_clause_hold_900"
	default:
		if incomplete {
			return true, "incomplete_clause_fallback_560"
		}
		if predAbstain {
			return true, "predictor_abstain_fallback_560"
		}
		if !transportReady {
			return true, "transport_unverified_fallback_560"
		}
		return true, "below_confidence_threshold_fallback_560"
	}
}

func isIncompleteClause(obs listen.PauseObservation) bool {
	return obs.IncompleteClause || obs.TrailingConjunction || obs.TrailingPreposition
}

// NewLockedA2Predictor trains the canonical A2 AcousticsPlusTranscriptPredictor
// strictly on A2's 60 training examples and permanently freezes its weights.
func NewLockedA2Predictor(seed int64) (*listen.AcousticsPlusTranscriptPredictor, error) {
	train, holdout := listen.BuildA2Corpus(seed)
	if err := listen.VerifyDisjointSplits(train, holdout); err != nil {
		return nil, err
	}
	pred := listen.NewAcousticsPlusTranscriptPredictor()
	for epoch := 0; epoch < 4; epoch++ {
		for _, ex := range train {
			for _, ms := range listen.A2CheckpointsMS {
				if err := pred.TrainOnline(ex.Observations[ms], ex.WillContinue); err != nil {
					return nil, err
				}
			}
		}
	}
	pred.Freeze()
	return pred, nil
}

// ---------------------------------------------------------------------------
// Result Types & Gate Check
// ---------------------------------------------------------------------------

// RiskDelayPoint summarizes one operating point on the A3 risk-versus-delay curve.
type RiskDelayPoint struct {
	BaseMinConfPPM         int               `json:"base_min_conf_ppm"`
	Thresholds             ReleaseThresholds `json:"thresholds"`
	FalseFinals            int               `json:"false_finals"`
	NewFalseFinals         int               `json:"new_false_finals"`
	FalseFinalRate         float64           `json:"false_final_rate"`
	ClippedWords           int               `json:"clipped_words"`
	NewClippedWords        int               `json:"new_clipped_words"`
	EarlyReleaseCount      int               `json:"early_release_count"`
	Gate320Count           int               `json:"gate_320_count"`
	Gate400Count           int               `json:"gate_400_count"`
	Gate480Count           int               `json:"gate_480_count"`
	Gate560Count           int               `json:"gate_560_count"`
	Gate900Count           int               `json:"gate_900_count"`
	AbstentionCount        int               `json:"abstention_count"`
	ValidTurnsBelow500MS   int               `json:"valid_turns_below_500ms"`
	CompleteMedianDelayMS  float64           `json:"complete_median_delay_ms"`
	CompleteMedianGainMS   float64           `json:"complete_median_gain_ms"`
	MeanReleaseGateMS      float64           `json:"mean_release_gate_ms"`
	OverallP95DeltaMS      float64           `json:"overall_p95_delta_ms"`
	ValidOverallP95DeltaMS float64           `json:"valid_overall_p95_delta_ms"`
	MeetsShadowGate        bool              `json:"meets_shadow_gate"`
}

// AbstentionCase documents an explicit A3 abstention / safe hold decision
// (predictor abstain, low confidence, incomplete clause 900 ms hold, or
// unverified E2 transport fallback).
type AbstentionCase struct {
	TurnID           string  `json:"turn_id"`
	Category         string  `json:"category"`
	Subcategory      string  `json:"subcategory"`
	Stage            string  `json:"stage"` // "mid_pause" or "voiced_end"
	ContinuationProb float64 `json:"continuation_prob"`
	Confidence       float64 `json:"confidence"`
	IncompleteClause bool    `json:"incomplete_clause"`
	TransportReady   bool    `json:"transport_ready"`
	ShadowGateMS     int     `json:"shadow_gate_ms"`
	LiveGateMS       int     `json:"live_gate_ms"`
	Reason           string  `json:"reason"`
}

// A3GateCheck captures every SWARM.md A3 shadow-replay advancement gate.
type A3GateCheck struct {
	Passed                   bool     `json:"passed"`
	Decision                 string   `json:"decision"`
	ZeroNewFalseFinals       bool     `json:"zero_new_false_finals"`
	ZeroNewClippedWords      bool     `json:"zero_new_clipped_words"`
	MedianCompleteGainPassed bool     `json:"median_complete_gain_passed"`
	OverallP95Passed         bool     `json:"overall_p95_passed"`
	HygienePassed            bool     `json:"hygiene_passed"`
	LiveTrialPending         bool     `json:"live_trial_pending"`
	NextStepAdvisory         string   `json:"next_step_advisory"`
	Reasons                  []string `json:"reasons"`
}

// A3Result holds all A3 shadow-mode replay deliverables: risk-vs-delay curve,
// accepted threshold, explicit abstention cases, sub-500 ms valid turn count,
// false finals, clipped words, paired bootstrap CI on truly complete turns,
// exploratory p95 delta, E2 transport telemetry, and gate decision.
type A3Result struct {
	RunID                      string                `json:"run_id"`
	Seed                       int64                 `json:"seed"`
	CodeRevision               string                `json:"code_revision"`
	PolicySHA256               string                `json:"policy_sha256"`
	ShadowModeEnforced         bool                  `json:"shadow_mode_enforced"`
	WeightsFrozenDuringEval    bool                  `json:"weights_frozen_during_eval"`
	AllActualVoicedEndLabeled  bool                  `json:"all_actual_voiced_end_labeled"`
	TotalTurns                 int                   `json:"total_turns"`
	CompleteTurns              int                   `json:"complete_turns"`
	LongPauseTurns             int                   `json:"long_pause_turns"`
	BreathTurns                int                   `json:"breath_turns"`
	CorrectionTurns            int                   `json:"correction_turns"`
	OverlapTurns               int                   `json:"overlap_turns"`
	AcceptedBaseConfPPM        int                   `json:"accepted_base_conf_ppm"`
	AcceptedThresholds         ReleaseThresholds     `json:"accepted_thresholds"`
	RiskDelayCurve             []RiskDelayPoint      `json:"risk_delay_curve"`
	AbstentionCases            []AbstentionCase      `json:"abstention_cases"`
	ControlFalseFinals         int                   `json:"control_false_finals"`
	AdaptiveFalseFinals        int                   `json:"adaptive_false_finals"`
	NewFalseFinals             int                   `json:"new_false_finals"`
	ControlClippedWords        int                   `json:"control_clipped_words"`
	AdaptiveClippedWords       int                   `json:"adaptive_clipped_words"`
	NewClippedWords            int                   `json:"new_clipped_words"`
	ControlValidTurnsBelow500  int                   `json:"control_valid_turns_below_500ms"`
	AdaptiveValidTurnsBelow500 int                   `json:"adaptive_valid_turns_below_500ms"`
	CompleteBootstrap          replay.BootstrapResult `json:"complete_bootstrap"`
	OverallBootstrap           replay.BootstrapResult `json:"overall_bootstrap"`
	ControlExploratoryP95MS    float64               `json:"control_exploratory_p95_ms"`
	AdaptiveExploratoryP95MS   float64               `json:"adaptive_exploratory_p95_ms"`
	OverallP95DeltaMS          float64               `json:"overall_p95_delta_ms"`
	ControlValidP95MS          float64               `json:"control_valid_p95_ms"`
	AdaptiveValidP95MS         float64               `json:"adaptive_valid_p95_ms"`
	ValidOverallP95DeltaMS     float64               `json:"valid_overall_p95_delta_ms"`
	TransportVerifiedTurns     int                   `json:"transport_verified_turns"`
	TransportFallbackTurns     int                   `json:"transport_fallback_turns"`
	UndetectedAudioDiffs       int                   `json:"undetected_audio_diffs"`
	Gate                       A3GateCheck           `json:"gate"`
}

// perTurnTransport holds the cached E2 AudioTransport transfer outcome for one turn
// so all threshold sweep points share the exact same transport inputs.
type perTurnTransport struct {
	ready     bool
	result    runtime.AudioTransferResult
	fallback  bool
	latencyMS float64
}

// RunA3 executes the full A3 · Release the turn earlier shadow-mode study across
// 100 labeled turns using a locked A2 PausePredictor and E2 AudioTransport.
func RunA3(seed int64, codeRev string) (A3Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "dev"
	}
	runID := fmt.Sprintf("a3-seed%d", seed)

	pred, err := NewLockedA2Predictor(seed)
	if err != nil {
		return A3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("a3 lock A2 predictor: %w", err)
	}
	weightsBefore := pred.Weights()

	turns := BuildA3Corpus(seed)
	if len(turns) != A3CorpusTotalTurns {
		return A3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("a3 corpus size %d != %d", len(turns), A3CorpusTotalTurns)
	}

	// Verify actual voiced-end labels are present on every single turn.
	allVoicedLabeled := true
	for _, turn := range turns {
		if turn.ActualVoicedEndMS <= 0 {
			allVoicedLabeled = false
			break
		}
	}

	// Precompute E2 AudioTransport verification once per turn (identical inputs for control and adaptive).
	lanProfile := runtime.DefaultE2NetworkProfiles()[0]
	primaryTransport := runtime.NewAudioTransport(runtime.ModeVerifiedPrefixTail)
	fallbackTransport := runtime.FullWAVFallback()

	turnTransports := make([]perTurnTransport, len(turns))
	verifiedCount := 0
	fallbackCount := 0
	undetectedDiffs := 0

	for i, turn := range turns {
		req := runtime.AudioTransferRequest{
			SessionID:      runID,
			TurnID:         turn.TurnID,
			Revision:       1,
			SrcSampleRate:  turn.SrcSampleRate,
			PreviewSamples: turn.PreviewSamples,
			FinalSamples:   turn.FinalSamples,
			Network:        lanProfile,
			Faults:         turn.TransportFaults,
		}
		trRes, ready, trErr := executeVerifiedTransport(primaryTransport, fallbackTransport, req)
		if trErr != nil {
			return A3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("a3 turn %s transport: %w", turn.TurnID, trErr)
		}
		if trRes.Metrics.UndetectedDiff || !trRes.Metrics.ByteForByteVerified {
			undetectedDiffs++
		}
		if ready {
			verifiedCount++
		} else {
			fallbackCount++
		}
		turnTransports[i] = perTurnTransport{
			ready:     ready,
			result:    trRes,
			fallback:  !ready,
			latencyMS: trRes.Metrics.FinalUploadLatencyMS,
		}
	}

	// Evaluate baseline fixed 560 ms control arm first.
	ctrlEval := evaluateFixed560Arm(runID, codeRev, turns, turnTransports)

	// Sweep confidence thresholds to construct the risk-versus-delay curve.
	curve := make([]RiskDelayPoint, 0, len(SweepBaseConfPPMs))
	var acceptedEval adaptiveArmEval
	acceptedThresholds := DefaultReleaseThresholds()
	acceptedFound := false

	for _, baseConfPPM := range SweepBaseConfPPMs {
		th := ThresholdsFromBaseConfPPM(baseConfPPM)
		ev := evaluateAdaptiveShadowArm(runID, codeRev, pred, th, turns, turnTransports, ctrlEval)
		pt := RiskDelayPoint{
			BaseMinConfPPM:         baseConfPPM,
			Thresholds:             th,
			FalseFinals:            ev.falseFinals,
			NewFalseFinals:         ev.newFalseFinals,
			FalseFinalRate:         round6(float64(ev.falseFinals) / float64(len(turns))),
			ClippedWords:           ev.clippedWords,
			NewClippedWords:        ev.newClippedWords,
			EarlyReleaseCount:      ev.gate320 + ev.gate400 + ev.gate480,
			Gate320Count:           ev.gate320,
			Gate400Count:           ev.gate400,
			Gate480Count:           ev.gate480,
			Gate560Count:           ev.gate560,
			Gate900Count:           ev.gate900,
			AbstentionCount:        len(ev.abstentions),
			ValidTurnsBelow500MS:   ev.validBelow500,
			CompleteMedianDelayMS:  round6(ev.completeMedianDelayMS),
			CompleteMedianGainMS:   round6(ev.completeMedianGainMS),
			MeanReleaseGateMS:      round6(ev.meanReleaseGateMS),
			OverallP95DeltaMS:      round6(ev.overallP95MS - ctrlEval.overallP95MS),
			ValidOverallP95DeltaMS: round6(ev.validOverallP95MS - ctrlEval.validOverallP95MS),
			MeetsShadowGate: ev.newFalseFinals == 0 &&
				ev.newClippedWords == 0 &&
				ev.completeMedianGainMS >= A3MinCompleteMedianGainMS &&
				(ev.overallP95MS-ctrlEval.overallP95MS) <= A3MaxOverallP95RegressionMS &&
				(ev.validOverallP95MS-ctrlEval.validOverallP95MS) <= A3MaxOverallP95RegressionMS,
		}
		curve = append(curve, pt)
		if baseConfPPM == AcceptedMinConf480PPM {
			acceptedEval = ev
			acceptedFound = true
		}
	}
	if !acceptedFound {
		acceptedEval = evaluateAdaptiveShadowArm(runID, codeRev, pred, acceptedThresholds, turns, turnTransports, ctrlEval)
	}

	weightsFrozen := pred.Frozen() && slices.Equal(weightsBefore, pred.Weights())

	// Paired cluster bootstrap (10,000 draws) on truly complete turns AND overall.
	completePairs := make([]replay.ClusterPair, 0, A3CompleteTurnCount)
	overallPairs := make([]replay.ClusterPair, 0, len(turns))
	for i, turn := range turns {
		cRow := ctrlEval.rows[i]
		aRow := acceptedEval.rows[i]
		pair := replay.ClusterPair{
			ClipID:         turn.TurnID,
			SourceCluster:  turn.SourceCluster,
			Category:       turn.Category,
			ControlMS:      derefFloat(cRow.LatencyMS),
			TreatmentMS:    derefFloat(aRow.LatencyMS),
			ControlValid:   cRow.IsValidOutcome(),
			TreatmentValid: aRow.IsValidOutcome(),
		}
		overallPairs = append(overallPairs, pair)
		if turn.TrulyComplete {
			completePairs = append(completePairs, pair)
		}
	}

	completeBoot := replay.ClusterPairedBootstrapCI(completePairs, replay.DefaultBootstrapDraws, seed)
	overallBoot := replay.ClusterPairedBootstrapCI(overallPairs, replay.DefaultBootstrapDraws, seed)
	catBoots := replay.ClusterBootstrapByCategory(overallPairs, replay.DefaultBootstrapDraws, seed)

	overallP95Delta := acceptedEval.overallP95MS - ctrlEval.overallP95MS
	validP95Delta := acceptedEval.validOverallP95MS - ctrlEval.validOverallP95MS

	// Evaluate SWARM.md A3 shadow-replay gate.
	gate := A3GateCheck{
		ZeroNewFalseFinals:       acceptedEval.newFalseFinals == 0,
		ZeroNewClippedWords:      acceptedEval.newClippedWords == 0,
		MedianCompleteGainPassed: completeBoot.MedianGainMS >= A3MinCompleteMedianGainMS && completeBoot.IntervalAboveZero,
		OverallP95Passed:         overallP95Delta <= A3MaxOverallP95RegressionMS && validP95Delta <= A3MaxOverallP95RegressionMS,
		HygienePassed:            weightsFrozen && allVoicedLabeled && undetectedDiffs == 0 && acceptedEval.shadowLiveLocked560,
		LiveTrialPending:         true,
		NextStepAdvisory:         LiveTrialAdvisory,
	}

	if !gate.ZeroNewFalseFinals {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("new false finals: %d (must be 0)", acceptedEval.newFalseFinals))
	}
	if !gate.ZeroNewClippedWords {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("new clipped words: %d (must be 0)", acceptedEval.newClippedWords))
	}
	if !gate.MedianCompleteGainPassed {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("complete-turn median gain %.1f ms (95%% CI [%.1f, %.1f]) fails >= %.0f ms gate", completeBoot.MedianGainMS, completeBoot.Low95, completeBoot.High95, A3MinCompleteMedianGainMS))
	}
	if !gate.OverallP95Passed {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("overall p95 regressed by %.1f ms (valid-only %.1f ms) > %.0f ms limit", overallP95Delta, validP95Delta, A3MaxOverallP95RegressionMS))
	}
	if !gate.HygienePassed {
		gate.Reasons = append(gate.Reasons, "shadow-mode hygiene, frozen-model, voiced-end labeling, or E2 byte-identity invariant failed")
	}

	gate.Passed = gate.ZeroNewFalseFinals && gate.ZeroNewClippedWords && gate.MedianCompleteGainPassed && gate.OverallP95Passed && gate.HygienePassed
	if gate.Passed {
		gate.Decision = replay.DecisionAdvance
		gate.Reasons = append(gate.Reasons, fmt.Sprintf(
			"shadow replay passed all A3 gates: 0 new false finals (total %d vs control %d), 0 new clipped words, complete-turn median gain %.1f ms (95%% CI [%.1f, %.1f] ms, 10,000 draws), overall p95 delta %.1f ms (valid-only %.1f ms), %d/%d valid turns < 500 ms; %s",
			acceptedEval.falseFinals, ctrlEval.falseFinals,
			completeBoot.MedianGainMS, completeBoot.Low95, completeBoot.High95,
			overallP95Delta, validP95Delta,
			acceptedEval.validBelow500, len(turns),
			LiveTrialAdvisory,
		))
	} else {
		gate.Decision = replay.DecisionRetire
	}

	res := A3Result{
		RunID:                      runID,
		Seed:                       seed,
		CodeRevision:               codeRev,
		PolicySHA256:               PolicySourceSHA256(),
		ShadowModeEnforced:         acceptedEval.shadowLiveLocked560,
		WeightsFrozenDuringEval:    weightsFrozen,
		AllActualVoicedEndLabeled:  allVoicedLabeled,
		TotalTurns:                 len(turns),
		CompleteTurns:              A3CompleteTurnCount,
		LongPauseTurns:             A3LongPauseCount,
		BreathTurns:                A3BreathCount,
		CorrectionTurns:            A3CorrectionCount,
		OverlapTurns:               A3OverlapCount,
		AcceptedBaseConfPPM:        AcceptedMinConf480PPM,
		AcceptedThresholds:         acceptedThresholds,
		RiskDelayCurve:             curve,
		AbstentionCases:            acceptedEval.abstentions,
		ControlFalseFinals:         ctrlEval.falseFinals,
		AdaptiveFalseFinals:        acceptedEval.falseFinals,
		NewFalseFinals:             acceptedEval.newFalseFinals,
		ControlClippedWords:        ctrlEval.clippedWords,
		AdaptiveClippedWords:       acceptedEval.clippedWords,
		NewClippedWords:            acceptedEval.newClippedWords,
		ControlValidTurnsBelow500:  ctrlEval.validBelow500,
		AdaptiveValidTurnsBelow500: acceptedEval.validBelow500,
		CompleteBootstrap:          completeBoot,
		OverallBootstrap:           overallBoot,
		ControlExploratoryP95MS:    round6(ctrlEval.overallP95MS),
		AdaptiveExploratoryP95MS:   round6(acceptedEval.overallP95MS),
		OverallP95DeltaMS:          round6(overallP95Delta),
		ControlValidP95MS:          round6(ctrlEval.validOverallP95MS),
		AdaptiveValidP95MS:         round6(acceptedEval.validOverallP95MS),
		ValidOverallP95DeltaMS:     round6(validP95Delta),
		TransportVerifiedTurns:     verifiedCount,
		TransportFallbackTurns:     fallbackCount,
		UndetectedAudioDiffs:       undetectedDiffs,
		Gate:                       gate,
	}

	// Build standardized redacted replay.ExperimentArtifact.
	allRows := make([]replay.TrialRow, 0, len(turns)*2)
	allRows = append(allRows, ctrlEval.rows...)
	allRows = append(allRows, acceptedEval.rows...)

	ctrlSummary := replay.SummarizeArm(A3ArmFixed560, ctrlEval.rows, 0)
	adaptSummary := replay.SummarizeArm(A3ArmAdaptiveShadow, acceptedEval.rows, ctrlSummary.MedianCombinedBusyMS)

	replayGate := &replay.GateDecision{
		Passed:                  gate.Passed,
		Decision:                gate.Decision,
		SafetyPassed:            gate.ZeroNewFalseFinals && gate.ZeroNewClippedWords && gate.HygienePassed,
		ReliabilityPassed:       gate.ZeroNewFalseFinals && gate.ZeroNewClippedWords,
		SpeedPassed:             gate.MedianCompleteGainPassed,
		TailPassed:              gate.OverallP95Passed,
		WorkloadPassed:          true,
		PairedMedianGainMS:      completeBoot.MedianGainMS,
		CI95LowMS:               completeBoot.Low95,
		CI95HighMS:              completeBoot.High95,
		ExploratoryP95DeltaMS:   overallP95Delta,
		CombinedBusyRatio:       adaptSummary.CombinedBusyRatioVsS0,
		Reasons:                 append([]string(nil), gate.Reasons...),
		StopAndRollbackRequired: !gate.ZeroNewFalseFinals || !gate.ZeroNewClippedWords,
	}

	nextEligible := []string(nil)
	if gate.Passed {
		nextEligible = []string{"A4", "B4", "E4"}
	}

	frozenManifestBytes, _ := json.Marshal(struct {
		PolicySHA256       string            `json:"policy_sha256"`
		A2PolicySHA256     string            `json:"a2_policy_sha256"`
		TotalTurns         int               `json:"total_turns"`
		LongPauseCount     int               `json:"long_pause_count"`
		AcceptedThresholds ReleaseThresholds `json:"accepted_thresholds"`
		ShadowModeFirst    bool              `json:"shadow_mode_first"`
		NextStepAdvisory   string            `json:"next_step_advisory"`
	}{
		PolicySHA256:       PolicySourceSHA256(),
		A2PolicySHA256:     listen.PolicySourceSHA256(),
		TotalTurns:         len(turns),
		LongPauseCount:     A3LongPauseCount,
		AcceptedThresholds: acceptedThresholds,
		ShadowModeFirst:    true,
		NextStepAdvisory:   LiveTrialAdvisory,
	})

	chosenArm := A3ArmFixed560
	if gate.Passed {
		chosenArm = A3ArmAdaptiveShadow
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    A3ExperimentID,
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "a2-locked-plus-a3-fari-v1",
			VoiceHash:       "e2-verified-prefix-tail-v1",
			Seed:            seed,
			InputProvenance: "shadow_100turns_40longpauses_breaths_corrections_overlaps",
			BackendMode:     "offline_shadow_endpoint_replay",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "shadow_mode_locked_a2_e2_verified",
			Arms:            []string{A3ArmFixed560, A3ArmAdaptiveShadow},
			FrozenManifest:  frozenManifestBytes,
		},
		Rows: allRows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  A3ExperimentID,
			RunID:         runID,
			Decision:      gate.Decision,
			ControlArm:    A3ArmFixed560,
			ChosenArm:     chosenArm,
			ChosenReason:  strings.Join(gate.Reasons, "; "),
			Arms: map[string]replay.ArmSummary{
				A3ArmFixed560:       ctrlSummary,
				A3ArmAdaptiveShadow: adaptSummary,
			},
			Bootstrap:          &completeBoot,
			CategoryBootstraps: catBoots,
			Safety: replay.SafetyCounts{
				NewlySplitTurns: acceptedEval.newFalseFinals,
			},
			Gate: replayGate,
			PendingChecks: []string{
				"Live supervised private trial with consenting speaker (shadow replay alone does not authorize unsupervised release): " + LiveTrialAdvisory,
			},
			RemainingUnknowns: []string{
				"Live acoustic room variance and real-time ASR endpoint jitter under supervised private trial",
				"Exploratory p95 on N=100 shadow turns is not a population tail guarantee",
			},
			NextEligibleIDs:     nextEligible,
			ReproductionCommand: "GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/listen/a3/... -run TestRunA3",
			RollbackCommand:     "use a3.Fixed560Fallback() (or DefaultEndpointController(pred, false)) to reinstate 560 ms and retain preview-only decisions",
		},
	}
	art.ReportMarkdown = renderA3Markdown(res, art)

	for i, r := range art.Rows {
		if err := replay.ValidateRedacted(r); err != nil {
			return res, art, fmt.Errorf("a3 row[%d] redaction: %w", i, err)
		}
	}
	if err := replay.ValidateRedactedText("a3.report.md", art.ReportMarkdown); err != nil {
		return res, art, fmt.Errorf("a3 report redaction: %w", err)
	}

	return res, art, nil
}

type fixedArmEval struct {
	rows                 []replay.TrialRow
	falseFinals          int
	clippedWords         int
	falseFinalByTurn     []bool
	clippedByTurn        []bool
	validBelow500        int
	completeLatenciesMS  []float64
	overallPenalizedMS   []float64
	overallValidMS       []float64
	overallP95MS         float64
	validOverallP95MS    float64
}

func evaluateFixed560Arm(
	runID, codeRev string,
	turns []LabeledTurn,
	transports []perTurnTransport,
) fixedArmEval {
	ctrl := Fixed560Fallback()
	ev := fixedArmEval{
		rows:             make([]replay.TrialRow, 0, len(turns)),
		falseFinalByTurn: make([]bool, len(turns)),
		clippedByTurn:    make([]bool, len(turns)),
	}

	const epochNS int64 = 3_000_000_000

	for i, turn := range turns {
		tr := transports[i]
		decPause := ctrl.Decide(turn.PauseObs, tr.ready)
		decEnd := ctrl.Decide(turn.EndObs, tr.ready)

		gatePause := decPause.ReleaseGateMS
		gateEnd := decEnd.ReleaseGateMS

		falseFinal := turn.MidUtterancePauseMS > 0 && gatePause < turn.MidUtterancePauseMS
		clipped := !falseFinal && turn.MinSafeGateMS > 0 && gateEnd < turn.MinSafeGateMS

		if falseFinal {
			ev.falseFinals++
			ev.falseFinalByTurn[i] = true
		}
		if clipped {
			ev.clippedWords++
			ev.clippedByTurn[i] = true
		}

		// End-to-meaningful-onset latency from actual voiced end (ms).
		latMS := float64(gateEnd) + tr.latencyMS + turn.PipelineResidualMS
		if !tr.ready {
			latMS += 40.0 // extra cold-ASR fallback penalty
		}

		finalDisp := "completed"
		corrLabel := "ok"
		cutoff := 0
		evSeq := []string{"fixed_560_gate"}
		if falseFinal {
			finalDisp = "false_final"
			corrLabel = "false_final"
			evSeq = append(evSeq, "mid_pause_false_final")
		} else if clipped {
			corrLabel = "clipped_word"
			cutoff = 1
			evSeq = append(evSeq, "clipped_final_word")
		} else {
			evSeq = append(evSeq, "voiced_end_release")
		}

		if !falseFinal && !clipped && latMS < A3Sub500MSThresholdMS {
			ev.validBelow500++
		}

		annotatedEndNS := epochNS + int64(turn.ActualVoicedEndMS)*1_000_000
		cc := replay.ClientClockNS{
			TapNS:                replay.Int64Ptr(epochNS),
			AnnotatedSpeechEndNS: replay.Int64Ptr(annotatedEndNS),
			DetectorLastVoiceNS:  replay.Int64Ptr(annotatedEndNS),
			DetectorEndpointNS:   replay.Int64Ptr(annotatedEndNS + int64(gateEnd)*1_000_000),
			FirstHeardNS:         replay.Int64Ptr(annotatedEndNS + int64(math.Round(latMS))*1_000_000),
		}
		if turn.MidUtterancePauseMS > 0 {
			cc.ResumeNS = replay.Int64Ptr(epochNS + int64(turn.MidUtterancePauseMS)*1_000_000)
		}

		row := replay.TrialRow{
			RunID:            runID,
			ExperimentID:     A3ExperimentID,
			ClipID:           turn.TurnID,
			SourceCluster:    turn.SourceCluster,
			TrialID:          fmt.Sprintf("%s_%s_%03d", turn.TurnID, A3ArmFixed560, i),
			Arm:              A3ArmFixed560,
			Order:            i,
			Category:         turn.Category,
			InputProvenance:  "labeled_voiced_end_shadow_corpus",
			BackendMode:      "offline_shadow_endpoint_replay",
			ClockMode:        replay.ClockModeVirtual,
			CodeRevision:     codeRev,
			ModelID:          "fixed-560-gate",
			VoiceHash:        "e2-verified-prefix-tail-v1",
			ClientClockNS:    cc,
			EventSequence:    evSeq,
			Revision:         1,
			FinalDisposition: finalDisp,
			InputBytes:       tr.result.Metrics.TotalBytesSent,
			ASRBusyMS:        115.0,
			LLMBusyMS:        175.0,
			CutoffCount:      cutoff,
			CorrectnessLabel: corrLabel,
			LatencyMS:        replay.Float64Ptr(round6(latMS)),
		}
		ev.rows = append(ev.rows, row)

		valid := row.IsValidOutcome()
		if valid {
			ev.overallValidMS = append(ev.overallValidMS, latMS)
			ev.overallPenalizedMS = append(ev.overallPenalizedMS, latMS)
		} else {
			ev.overallPenalizedMS = append(ev.overallPenalizedMS, replay.FailurePenaltyMS)
		}
		if turn.TrulyComplete {
			ev.completeLatenciesMS = append(ev.completeLatenciesMS, latMS)
		}
	}

	ev.overallP95MS = replay.EmpiricalQuantile(ev.overallPenalizedMS, 0.95)
	ev.validOverallP95MS = replay.EmpiricalQuantile(ev.overallValidMS, 0.95)
	return ev
}

type adaptiveArmEval struct {
	rows                  []replay.TrialRow
	abstentions           []AbstentionCase
	falseFinals           int
	newFalseFinals        int
	clippedWords          int
	newClippedWords       int
	validBelow500         int
	gate320               int
	gate400               int
	gate480               int
	gate560               int
	gate900               int
	completeMedianDelayMS float64
	completeMedianGainMS  float64
	meanReleaseGateMS     float64
	overallP95MS          float64
	validOverallP95MS     float64
	shadowLiveLocked560   bool
}

func evaluateAdaptiveShadowArm(
	runID, codeRev string,
	pred listen.PausePredictor,
	th ReleaseThresholds,
	turns []LabeledTurn,
	transports []perTurnTransport,
	ctrlEval fixedArmEval,
) adaptiveArmEval {
	// Always instantiate in shadow mode first so live ReleaseGateMS is provably locked to 560 ms
	// while ShadowGateMS is scored counterfactually against actual voiced-end labels.
	ctrl := NewThresholdEndpointController(pred, true, true, th, nil, nil)
	ev := adaptiveArmEval{
		rows:                make([]replay.TrialRow, 0, len(turns)),
		shadowLiveLocked560: true,
	}

	const epochNS int64 = 3_000_000_000

	var (
		completeDelays []float64
		completeGains  []float64
		overallPen     []float64
		overallValid   []float64
		gateSum        float64
		compIdx        int
	)

	for i, turn := range turns {
		tr := transports[i]
		decPause := ctrl.Decide(turn.PauseObs, tr.ready)
		decEnd := ctrl.Decide(turn.EndObs, tr.ready)

		// Verify Fari shadow-mode invariant: live gate NEVER changes from 560 ms in shadow mode!
		if decPause.ReleaseGateMS != Gate560MS || decEnd.ReleaseGateMS != Gate560MS || decPause.EarlyReleased || decEnd.EarlyReleased {
			ev.shadowLiveLocked560 = false
		}

		// Score the shadow counterfactual gate (320 / 400 / 480 / 560 / 900 ms).
		gatePause := decPause.ShadowGateMS
		gateEnd := decEnd.ShadowGateMS

		// Record explicit abstention cases.
		if turn.MidUtterancePauseMS > 0 && decPause.Abstained {
			ev.abstentions = append(ev.abstentions, AbstentionCase{
				TurnID:           turn.TurnID,
				Category:         turn.Category,
				Subcategory:      turn.Subcategory,
				Stage:            "mid_pause",
				ContinuationProb: round6(decPause.Prediction.ContinuationProb),
				Confidence:       round6(decPause.Prediction.Confidence),
				IncompleteClause: isIncompleteClause(turn.PauseObs),
				TransportReady:   tr.ready,
				ShadowGateMS:     gatePause,
				LiveGateMS:       decPause.ReleaseGateMS,
				Reason:           decPause.Reason,
			})
		} else if turn.MidUtterancePauseMS == 0 && decEnd.Abstained {
			ev.abstentions = append(ev.abstentions, AbstentionCase{
				TurnID:           turn.TurnID,
				Category:         turn.Category,
				Subcategory:      turn.Subcategory,
				Stage:            "voiced_end",
				ContinuationProb: round6(decEnd.Prediction.ContinuationProb),
				Confidence:       round6(decEnd.Prediction.Confidence),
				IncompleteClause: isIncompleteClause(turn.EndObs),
				TransportReady:   tr.ready,
				ShadowGateMS:     gateEnd,
				LiveGateMS:       decEnd.ReleaseGateMS,
				Reason:           decEnd.Reason,
			})
		}

		switch gateEnd {
		case Gate320MS:
			ev.gate320++
		case Gate400MS:
			ev.gate400++
		case Gate480MS:
			ev.gate480++
		case Gate900MS:
			ev.gate900++
		default:
			ev.gate560++
		}
		gateSum += float64(gateEnd)

		falseFinal := turn.MidUtterancePauseMS > 0 && gatePause < turn.MidUtterancePauseMS
		clipped := !falseFinal && turn.MinSafeGateMS > 0 && gateEnd < turn.MinSafeGateMS

		if falseFinal {
			ev.falseFinals++
			if !ctrlEval.falseFinalByTurn[i] {
				ev.newFalseFinals++
			}
		}
		if clipped {
			ev.clippedWords++
			if !ctrlEval.clippedByTurn[i] {
				ev.newClippedWords++
			}
		}

		latMS := float64(gateEnd) + tr.latencyMS + turn.PipelineResidualMS
		if !tr.ready {
			latMS += 40.0
		}

		finalDisp := "completed"
		corrLabel := "ok"
		cutoff := 0
		evSeq := []string{
			"shadow_live_560",
			fmt.Sprintf("shadow_gate_%dms", gateEnd),
		}
		if gatePause == Gate900MS && turn.MidUtterancePauseMS > 0 {
			evSeq = append(evSeq, "mid_pause_hold_900ms")
		}
		if !tr.ready {
			evSeq = append(evSeq, "e2_full_wav_fallback")
		}
		if falseFinal {
			finalDisp = "false_final"
			corrLabel = "false_final"
			evSeq = append(evSeq, "mid_pause_false_final")
		} else if clipped {
			corrLabel = "clipped_word"
			cutoff = 1
			evSeq = append(evSeq, "clipped_final_word")
		} else if gateEnd < Gate560MS {
			evSeq = append(evSeq, "shadow_early_release")
		} else {
			evSeq = append(evSeq, "voiced_end_release")
		}

		if !falseFinal && !clipped && latMS < A3Sub500MSThresholdMS {
			ev.validBelow500++
		}

		annotatedEndNS := epochNS + int64(turn.ActualVoicedEndMS)*1_000_000
		cc := replay.ClientClockNS{
			TapNS:                replay.Int64Ptr(epochNS),
			AnnotatedSpeechEndNS: replay.Int64Ptr(annotatedEndNS),
			DetectorLastVoiceNS:  replay.Int64Ptr(annotatedEndNS),
			DetectorEndpointNS:   replay.Int64Ptr(annotatedEndNS + int64(gateEnd)*1_000_000),
			FirstHeardNS:         replay.Int64Ptr(annotatedEndNS + int64(math.Round(latMS))*1_000_000),
		}
		if turn.MidUtterancePauseMS > 0 {
			cc.ResumeNS = replay.Int64Ptr(epochNS + int64(turn.MidUtterancePauseMS)*1_000_000)
		}

		row := replay.TrialRow{
			RunID:            runID,
			ExperimentID:     A3ExperimentID,
			ClipID:           turn.TurnID,
			SourceCluster:    turn.SourceCluster,
			TrialID:          fmt.Sprintf("%s_%s_%03d", turn.TurnID, A3ArmAdaptiveShadow, i),
			Arm:              A3ArmAdaptiveShadow,
			Order:            i,
			Category:         turn.Category,
			InputProvenance:  "labeled_voiced_end_shadow_corpus",
			BackendMode:      "offline_shadow_endpoint_replay",
			ClockMode:        replay.ClockModeVirtual,
			CodeRevision:     codeRev,
			ModelID:          pred.Name(),
			VoiceHash:        "e2-verified-prefix-tail-v1",
			ClientClockNS:    cc,
			EventSequence:    evSeq,
			Revision:         1,
			FinalDisposition: finalDisp,
			InputBytes:       tr.result.Metrics.TotalBytesSent,
			ASRBusyMS:        115.0,
			LLMBusyMS:        175.0,
			CutoffCount:      cutoff,
			CorrectnessLabel: corrLabel,
			LatencyMS:        replay.Float64Ptr(round6(latMS)),
			PreviewAttempted: tr.ready,
			PreviewHit:       tr.ready && !falseFinal,
		}
		ev.rows = append(ev.rows, row)

		valid := row.IsValidOutcome()
		if valid {
			overallValid = append(overallValid, latMS)
			overallPen = append(overallPen, latMS)
		} else {
			overallPen = append(overallPen, replay.FailurePenaltyMS)
		}

		if turn.TrulyComplete {
			completeDelays = append(completeDelays, latMS)
			ctrlLat := ctrlEval.completeLatenciesMS[compIdx]
			compIdx++
			effTreat := replay.EffectiveLatencyMS(latMS, valid)
			completeGains = append(completeGains, ctrlLat-effTreat)
		}
	}

	ev.completeMedianDelayMS = replay.EmpiricalQuantile(completeDelays, 0.5)
	ev.completeMedianGainMS = replay.EmpiricalQuantile(completeGains, 0.5)
	if len(turns) > 0 {
		ev.meanReleaseGateMS = gateSum / float64(len(turns))
	}
	ev.overallP95MS = replay.EmpiricalQuantile(overallPen, 0.95)
	ev.validOverallP95MS = replay.EmpiricalQuantile(overallValid, 0.95)
	return ev
}

func renderA3Markdown(res A3Result, art replay.ExperimentArtifact) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## A3 Shadow-Mode Adaptive Endpoint Summary\n\n")
	fmt.Fprintf(&b, "- **Policy SHA-256:** `%s`\n", res.PolicySHA256)
	fmt.Fprintf(&b, "- **Live rollout status:** %s (live supervised private trial pending; shadow-mode replay only)\n", res.Gate.NextStepAdvisory)
	fmt.Fprintf(&b, "- **Corpus:** %d labeled turns (%d complete, %d long pauses 420-900 ms, %d breaths, %d deliberate corrections, %d overlapping sounds), actual voiced-end labeled=%t, A2 weights frozen=%t\n",
		res.TotalTurns, res.CompleteTurns, res.LongPauseTurns, res.BreathTurns, res.CorrectionTurns, res.OverlapTurns, res.AllActualVoicedEndLabeled, res.WeightsFrozenDuringEval)
	fmt.Fprintf(&b, "- **Accepted thresholds (ppm):** 320 ms (conf >= %d, cont <= %d), 400 ms (conf >= %d, cont <= %d), 480 ms (conf >= %d, cont <= %d)\n",
		res.AcceptedThresholds.MinConf320PPM, res.AcceptedThresholds.MaxCont320PPM,
		res.AcceptedThresholds.MinConf400PPM, res.AcceptedThresholds.MaxCont400PPM,
		res.AcceptedThresholds.MinConf480PPM, res.AcceptedThresholds.MaxCont480PPM)
	fmt.Fprintf(&b, "- **Safety:** false finals=%d (control=%d, new=%d), clipped words=%d (control=%d, new=%d), undetected E2 audio diffs=%d\n",
		res.AdaptiveFalseFinals, res.ControlFalseFinals, res.NewFalseFinals,
		res.AdaptiveClippedWords, res.ControlClippedWords, res.NewClippedWords,
		res.UndetectedAudioDiffs)
	fmt.Fprintf(&b, "- **Speed & tail:** complete-turn median gain=%.1f ms (95%% CI [%.1f, %.1f] ms, %d draws), overall p95 delta=%.1f ms (valid-only=%.1f ms), valid turns < 500 ms=%d (control=%d)\n",
		res.CompleteBootstrap.MedianGainMS, res.CompleteBootstrap.Low95, res.CompleteBootstrap.High95, res.CompleteBootstrap.Draws,
		res.OverallP95DeltaMS, res.ValidOverallP95DeltaMS,
		res.AdaptiveValidTurnsBelow500, res.ControlValidTurnsBelow500)
	fmt.Fprintf(&b, "- **E2 transport:** verified prefix/tail=%d, safe full-WAV fallback=%d\n\n",
		res.TransportVerifiedTurns, res.TransportFallbackTurns)

	b.WriteString("### Risk vs Delay Curve\n\n")
	b.WriteString("| Base Conf (ppm) | False Finals | New FF | Clipped | Early Releases | <500ms Valid | Complete Med Gain (ms) | Mean Gate (ms) | Valid p95 Delta (ms) | Shadow Gate |\n")
	b.WriteString("|---:|---:|---:|---:|---:|---:|---:|---:|---:|:---:|\n")
	for _, pt := range res.RiskDelayCurve {
		fmt.Fprintf(&b, "| %d | %d | %d | %d | %d | %d | %.1f | %.1f | %.1f | %t |\n",
			pt.BaseMinConfPPM, pt.FalseFinals, pt.NewFalseFinals, pt.ClippedWords,
			pt.EarlyReleaseCount, pt.ValidTurnsBelow500MS, pt.CompleteMedianGainMS,
			pt.MeanReleaseGateMS, pt.ValidOverallP95DeltaMS, pt.MeetsShadowGate)
	}

	b.WriteString("\n### Explicit Abstention Cases (Summary)\n\n")
	fmt.Fprintf(&b, "- Total explicit abstention/hold cases at accepted threshold: %d\n", len(res.AbstentionCases))
	return b.String()
}

func derefFloat(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func round6(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}
