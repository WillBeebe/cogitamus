package f2

import (
	"fmt"
	"math"
)

// DelayCaseResult records one cell of the independent delay-injection matrix.
type DelayCaseResult struct {
	Stage               string        `json:"stage"`
	DelayMS             int           `json:"delay_ms"`
	Processor           ProcessorKind `json:"processor"`
	SampleRate          int           `json:"sample_rate"`
	ControlTapToReadyMS float64       `json:"control_tap_to_ready_ms"`
	F2TapToReadyMS      float64       `json:"f2_tap_to_ready_ms"`
	ControlPremature    int           `json:"control_premature_listening"`
	F2Premature         int           `json:"f2_premature_listening"`
	F2TimedOutCleanly   bool          `json:"f2_timed_out_cleanly"`
	F2LeakedTracks      int           `json:"f2_leaked_tracks"`
	F2TraceValid        bool          `json:"f2_trace_valid"`
}

// OnsetCaseResult records PCM and deterministic recognition comparison for a
// specific word alignment relative to first input frame / readiness.
type OnsetCaseResult struct {
	Label              string        `json:"label"`
	Word               string        `json:"word"`
	SampleRate         int           `json:"sample_rate"`
	Processor          ProcessorKind `json:"processor"`
	OnsetOffsetMS      int           `json:"onset_offset_ms"`
	Recoverable        bool          `json:"recoverable"`
	ControlCaptureLoss bool          `json:"control_capture_loss"`
	F2CaptureLoss      bool          `json:"f2_capture_loss"`
	ControlComparison  PCMComparison `json:"control_comparison"`
	F2Comparison       PCMComparison `json:"f2_comparison"`
}

// PreRollComparisonResult compares the default 220 ms onset margin against the
// 400 ms ring option.
type PreRollComparisonResult struct {
	Margin220LossCount int    `json:"margin_220ms_loss_count"`
	Margin400LossCount int    `json:"margin_400ms_loss_count"`
	Recommendation     string `json:"recommendation"`
}

// AdversarialSummary summarizes all F2 safety, lifecycle, and echo tests.
type AdversarialSummary struct {
	CancellationClean           bool `json:"cancellation_clean"`
	DeniedAccessClean           bool `json:"denied_access_clean"`
	AllZeroStallDetected        bool `json:"all_zero_stall_detected"`
	SilentRoomReadyWithoutVoice bool `json:"silent_room_ready_without_voice"`
	LateTrackStopped            bool `json:"late_track_stopped"`
	TabHideReleased             bool `json:"tab_hide_released"`
	NavigationReleased          bool `json:"navigation_released"`
	RouteChangeReleased         bool `json:"route_change_released"`
	PermissionLossReleased      bool `json:"permission_loss_released"`
	DeviceErrorReleased         bool `json:"device_error_released"`
	ContinuousModeClean         bool `json:"continuous_mode_clean"`
	EpochFencingBlockedStale    bool `json:"epoch_fencing_blocked_stale"`
	TurnLimitExcludesStartup    bool `json:"turn_limit_excludes_startup"`
	NoNetworkGating             bool `json:"no_network_gating"`
	NoPreClickCapture           bool `json:"no_pre_click_capture"`
	CueTonePreRollPreserved     bool `json:"cue_tone_pre_roll_preserved"`
	CueExcludedFromReplyMetric  bool `json:"cue_excluded_from_reply_metric"`
	CueInducedSubmissions       int  `json:"cue_induced_submissions"`
	CueASRLeaks                 int  `json:"cue_asr_leaks"`
	CuePreviewCancels           int  `json:"cue_preview_cancels"`
	AllPassed                   bool `json:"all_passed"`
}

// ModeSummary aggregates headline counts for control (Ada 06) vs F2.
type ModeSummary struct {
	Mode                    CaptureMode `json:"mode"`
	TotalRuns               int         `json:"total_runs"`
	PrematureListeningCount int         `json:"premature_listening_count"`
	FirstWordCaptureLoss    int         `json:"first_word_capture_loss"`
	StuckCaptureCount       int         `json:"stuck_capture_count"`
	LeakedTrackCount        int         `json:"leaked_track_count"`
	TapToReadyP50MS         float64     `json:"tap_to_ready_p50_ms"`
	TapToReadyP95MS         float64     `json:"tap_to_ready_p95_ms"`
}

// GateReport evaluates all F2 numeric and safety gates.
type GateReport struct {
	TapToVisualFeedbackP50MS      float64 `json:"tap_to_visual_feedback_p50_ms"`
	TapToVisualFeedbackP95MS      float64 `json:"tap_to_visual_feedback_p95_ms"`
	ConfirmedInputToReadyCueP50MS float64 `json:"confirmed_input_to_ready_cue_p50_ms"`
	ConfirmedInputToReadyCueP95MS float64 `json:"confirmed_input_to_ready_cue_p95_ms"`
	WarmTapToReadyP50MS           float64 `json:"warm_tap_to_ready_p50_ms"`
	WarmTapToReadyP95MS           float64 `json:"warm_tap_to_ready_p95_ms"`
	OfflineGatePassed             bool    `json:"offline_gate_passed"`
}

// HardwareCheckStatus explicitly records required real-browser and real-mic
// checks that remain pending during offline simulation.
type HardwareCheckStatus struct {
	Name          string `json:"name"`
	RequiredCount int    `json:"required_count"`
	Completed     int    `json:"completed"`
	Status        string `json:"status"` // "pending" in offline runs
	Notes         string `json:"notes"`
}

// StudyResult is the complete deterministic output of RunStudy.
type StudyResult struct {
	Seed                 int64                             `json:"seed"`
	DelayMatrix          []DelayCaseResult                 `json:"delay_matrix"`
	OnsetMatrix          []OnsetCaseResult                 `json:"onset_matrix"`
	NegativeControl      OnsetCaseResult                   `json:"negative_control"`
	PreRollComparison    PreRollComparisonResult           `json:"pre_roll_comparison"`
	Adversarial          AdversarialSummary                `json:"adversarial"`
	CategoryMetrics      map[StartupCategory]CategoryStats `json:"category_metrics"`
	ControlSummary       ModeSummary                       `json:"control_summary"`
	F2Summary            ModeSummary                       `json:"f2_summary"`
	Gate                 GateReport                        `json:"gate"`
	HardwareChecks       []HardwareCheckStatus             `json:"hardware_checks"`
	RollbackInstructions []string                          `json:"rollback_instructions"`
	Decision             string                            `json:"decision"`
}

// RunStudy executes the complete deterministic F2 proof suite.
func RunStudy(seed int64) (StudyResult, error) {
	res := StudyResult{
		Seed: seed,
	}

	var allF2Traces []Trace
	var controlReadyVals, f2ReadyVals []float64
	var tapFeedbackVals, confirmedToReadyVals []float64

	// 1. Independent delay injection: 0, 100, 500, 2000 ms across
	// permission, unmute, worklet, and first_frame; both AudioWorklet and
	// ScriptProcessor; both 44.1 kHz and 48 kHz.
	stages := []string{"permission", "unmute", "worklet", "first_frame"}
	delayValues := []int{0, 100, 500, 2000}
	processors := []ProcessorKind{ProcessorAudioWorklet, ProcessorScriptProcessor}
	sampleRates := []int{44100, 48000}

	caseIdx := int64(0)
	for _, stage := range stages {
		for _, dms := range delayValues {
			for _, proc := range processors {
				for _, sr := range sampleRates {
					caseIdx++
					delays := StartupDelays{
						AudioContextMS:  10,
						OutputMonitorMS: 120,
						WorkletMS:       15,
						FirstFrameMS:    20,
						NetworkDelayMS:  500,
					}
					switch stage {
					case "permission":
						delays.PermissionMS = dms
					case "unmute":
						delays.UnmuteMS = dms
					case "worklet":
						delays.WorkletMS = dms
					case "first_frame":
						delays.FirstFrameMS = dms
					}

					ctrlSess, err := runStartupScenario(ModeBaselineAda06, StartupAlreadyGranted, proc, sr, delays, seed+caseIdx, 220, 4000)
					if err != nil {
						return res, err
					}
					f2Sess, err := runStartupScenario(ModeF2, StartupAlreadyGranted, proc, sr, delays, seed+caseIdx, 220, 4000)
					if err != nil {
						return res, err
					}

					ctrlReady, _ := ctrlSess.Trace().TapToReadyMS()
					f2Ready, f2HasReady := f2Sess.Trace().TapToReadyMS()
					traceErr := f2Sess.Trace().ValidateMonotonic()

					cell := DelayCaseResult{
						Stage:               stage,
						DelayMS:             dms,
						Processor:           proc,
						SampleRate:          sr,
						ControlTapToReadyMS: ctrlReady,
						F2TapToReadyMS:      f2Ready,
						ControlPremature:    ctrlSess.PrematureListeningCount(),
						F2Premature:         f2Sess.PrematureListeningCount(),
						F2TimedOutCleanly:   !f2HasReady && f2Sess.Cue().Status() == StatusTimeoutRetry && f2Sess.LeakedTrackCount() == 0,
						F2LeakedTracks:      f2Sess.LeakedTrackCount(),
						F2TraceValid:        traceErr == nil,
					}
					res.DelayMatrix = append(res.DelayMatrix, cell)

					res.ControlSummary.TotalRuns++
					res.ControlSummary.PrematureListeningCount += ctrlSess.PrematureListeningCount()
					res.ControlSummary.LeakedTrackCount += ctrlSess.LeakedTrackCount()
					if ctrlReady > 0 {
						controlReadyVals = append(controlReadyVals, ctrlReady)
					}

					res.F2Summary.TotalRuns++
					res.F2Summary.PrematureListeningCount += f2Sess.PrematureListeningCount()
					res.F2Summary.LeakedTrackCount += f2Sess.LeakedTrackCount()
					if f2Sess.IsStuck() {
						res.F2Summary.StuckCaptureCount++
					}
					if f2HasReady {
						f2ReadyVals = append(f2ReadyVals, f2Ready)
					}
					if fb, ok := f2Sess.Trace().TapToVisualFeedbackMS(); ok {
						tapFeedbackVals = append(tapFeedbackVals, fb)
					}
					if cr, ok := f2Sess.Trace().ConfirmedInputToReadyCueMS(); ok {
						confirmedToReadyVals = append(confirmedToReadyVals, cr)
					}
					allF2Traces = append(allF2Traces, f2Sess.Trace())
				}
			}
		}
	}

	// 2. Startup category sweeps (all 5 categories explicitly separated).
	catTraces, err := runCategoryTraces(seed)
	if err != nil {
		return res, err
	}
	allF2Traces = append(allF2Traces, catTraces...)
	for _, tr := range catTraces {
		if fb, ok := tr.TapToVisualFeedbackMS(); ok {
			tapFeedbackVals = append(tapFeedbackVals, fb)
		}
		if cr, ok := tr.ConfirmedInputToReadyCueMS(); ok {
			confirmedToReadyVals = append(confirmedToReadyVals, cr)
		}
	}
	res.CategoryMetrics = SummarizeByCategory(allF2Traces)

	// 3. First-word onset alignment matrix (plosives & quiet vowels) across
	// 44.1 kHz and 48 kHz and both processors:
	//   - on first input frame
	//   - 100 ms before readiness (buffered while handshake completes)
	//   - at readiness (0 ms)
	//   - 50 ms after readiness
	//   - 200 ms after readiness
	// Plus negative control BEFORE first available frame (NOT recoverable!).
	onsetSpecs := []struct {
		label         string
		word          string
		alignMode     string
		onsetOffsetMS int
	}{
		{"on_first_input_frame_plosive", "piano", "first_frame", 0},
		{"on_first_input_frame_quiet_vowel", "open", "first_frame", 0},
		{"100ms_before_readiness_plosive", "cello", "before_ready", -100},
		{"100ms_before_readiness_quiet_vowel", "auto", "before_ready", -100},
		{"at_readiness_plosive", "tap", "after_ready", 0},
		{"50ms_after_readiness_plosive", "piano", "after_ready", 50},
		{"200ms_after_readiness_quiet_vowel", "open", "after_ready", 200},
	}

	for _, spec := range onsetSpecs {
		for _, proc := range processors {
			for _, sr := range sampleRates {
				r, err := runOnsetCase(spec.label, spec.word, spec.alignMode, spec.onsetOffsetMS, proc, sr, 220, seed)
				if err != nil {
					return res, err
				}
				res.OnsetMatrix = append(res.OnsetMatrix, r)
				if r.Recoverable {
					if r.ControlCaptureLoss {
						res.ControlSummary.FirstWordCaptureLoss++
					}
					if r.F2CaptureLoss {
						res.F2Summary.FirstWordCaptureLoss++
					}
				}
			}
		}
	}

	// Negative control: word starts 140 ms BEFORE first available device frame.
	negCtrl, err := runNegativeControlCase("piano", ProcessorAudioWorklet, 48000, 140, seed)
	if err != nil {
		return res, err
	}
	res.NegativeControl = negCtrl

	// 4. Pre-roll comparison: 220 ms default vs 400 ms ring option.
	loss220 := res.F2Summary.FirstWordCaptureLoss
	loss400 := 0
	for _, spec := range onsetSpecs {
		r400, err := runOnsetCase(spec.label+"_400ms", spec.word, spec.alignMode, spec.onsetOffsetMS, ProcessorAudioWorklet, 48000, 400, seed)
		if err != nil {
			return res, err
		}
		if r400.Recoverable && r400.F2CaptureLoss {
			loss400++
		}
	}
	rec := "keep_220ms_default"
	if loss220 > loss400 {
		rec = "consider_400ms_ring"
	}
	res.PreRollComparison = PreRollComparisonResult{
		Margin220LossCount: loss220,
		Margin400LossCount: loss400,
		Recommendation:     rec,
	}

	// 5. Adversarial & lifecycle verification suite.
	adv, err := runAdversarialSuite(seed)
	if err != nil {
		return res, err
	}
	res.Adversarial = adv

	// 6. Aggregate mode summaries & gate metrics.
	res.ControlSummary.Mode = ModeBaselineAda06
	res.ControlSummary.TapToReadyP50MS = percentile(controlReadyVals, 0.50)
	res.ControlSummary.TapToReadyP95MS = percentile(controlReadyVals, 0.95)

	res.F2Summary.Mode = ModeF2
	res.F2Summary.TapToReadyP50MS = percentile(f2ReadyVals, 0.50)
	res.F2Summary.TapToReadyP95MS = percentile(f2ReadyVals, 0.95)

	warmStats := res.CategoryMetrics[StartupWarmRepeat]
	res.Gate = GateReport{
		TapToVisualFeedbackP50MS:      percentile(tapFeedbackVals, 0.50),
		TapToVisualFeedbackP95MS:      percentile(tapFeedbackVals, 0.95),
		ConfirmedInputToReadyCueP50MS: percentile(confirmedToReadyVals, 0.50),
		ConfirmedInputToReadyCueP95MS: percentile(confirmedToReadyVals, 0.95),
		WarmTapToReadyP50MS:           warmStats.TapToReadyP50MS,
		WarmTapToReadyP95MS:           warmStats.TapToReadyP95MS,
	}
	res.Gate.OfflineGatePassed = res.F2Summary.PrematureListeningCount == 0 &&
		res.F2Summary.FirstWordCaptureLoss == 0 &&
		res.F2Summary.StuckCaptureCount == 0 &&
		res.F2Summary.LeakedTrackCount == 0 &&
		res.Adversarial.AllPassed &&
		res.Adversarial.CueInducedSubmissions == 0 &&
		res.Adversarial.CueASRLeaks == 0 &&
		res.Adversarial.CuePreviewCancels == 0 &&
		!res.NegativeControl.Recoverable &&
		res.Gate.TapToVisualFeedbackP95MS <= 100.0 &&
		res.Gate.ConfirmedInputToReadyCueP95MS <= 100.0 &&
		res.Gate.WarmTapToReadyP95MS < 300.0

	// 7. Explicitly mark real Safari / hardware checks as pending.
	res.HardwareChecks = []HardwareCheckStatus{
		{
			Name:          "safari_cold_starts",
			RequiredCount: 10,
			Completed:     0,
			Status:        "pending",
			Notes:         "Requires consented real Safari cold starts on client device; simulation cannot prove Safari driver behavior.",
		},
		{
			Name:          "safari_warm_starts",
			RequiredCount: 20,
			Completed:     0,
			Status:        "pending",
			Notes:         "Requires consented real Safari warm repeat starts to verify warm tap-to-ready p95 < 300 ms.",
		},
		{
			Name:          "builtin_or_wired_microphone_plosives_and_quiet_vowels",
			RequiredCount: 1,
			Completed:     0,
			Status:        "pending",
			Notes:         "Requires real built-in or wired microphone clips beginning with plosives and quiet vowels.",
		},
		{
			Name:          "bluetooth_route_switch",
			RequiredCount: 1,
			Completed:     0,
			Status:        "pending",
			Notes:         "Requires physical Bluetooth route switch check; report real hardware delay honestly if above target.",
		},
	}

	res.RollbackInstructions = []string{
		"Set capture feature flag f2_capture_enabled=false to restore the baseline startup path while keeping truthful readiness gating if desired.",
		"Ensure optional ready tone remains disabled (ready_tone_enabled=false) until live speaker echo validation completes.",
		"On rollback, invoke HandleLifecycle(EventEnd) on active sessions to stop every MediaStreamTrack and clear pre-roll buffers.",
		"Re-run: go test -race -mod=readonly ./lab/ada/f2/...",
	}

	if res.Gate.OfflineGatePassed {
		res.Decision = "offline_gate_passed_hardware_pending"
	} else {
		res.Decision = "offline_gate_failed"
	}

	return res, nil
}

func runStartupScenario(mode CaptureMode, cat StartupCategory, proc ProcessorKind, sr int, delays StartupDelays, seed int64, onsetMarginMS int, timeoutMS int) (*CaptureSession, error) {
	ctx := NewAudioContext(fmt.Sprintf("%s-%s-%d", mode, proc, sr))
	cfg := DefaultCaptureConfig()
	cfg.Mode = mode
	cfg.Category = cat
	cfg.Processor = proc
	cfg.SampleRate = sr
	cfg.OnsetMarginMS = onsetMarginMS
	cfg.StartupTimeoutMS = timeoutMS
	s := NewCaptureSession(cfg, ctx)

	if err := s.Tap(0, delays, true); err != nil {
		return nil, err
	}
	const ms = int64(1_000_000)
	connectNS := s.ExpectedGraphConnectNS(delays)
	unmuteNS := s.ExpectedTrackUnmuteNS(delays)
	firstFrameNS := max(connectNS, unmuteNS) + int64(delays.FirstFrameMS)*ms

	s.AdvanceStartup(connectNS, delays, true)
	if unmuteNS > connectNS {
		s.AdvanceStartup(unmuteNS, delays, true)
	}
	s.AdvanceStartup(firstFrameNS, delays, true)

	frameLen := sr * 20 / 1000
	for i := 0; i < 4; i++ {
		ts := firstFrameNS + int64(i*20)*ms
		s.AdvanceStartup(ts, delays, true)
		floor := SynthesizeAmbientFloor(frameLen, sr, seed+int64(i), 0.0005)
		s.DeliverFrame(InputFrame{
			Epoch:       s.Epoch(),
			TurnID:      s.TurnID(),
			TimestampNS: ts,
			SampleRate:  sr,
			Samples:     floor,
		})
	}
	s.CompleteTurn(firstFrameNS + 200*ms)
	return s, nil
}

func runCategoryTraces(seed int64) ([]Trace, error) {
	var out []Trace
	const ms = int64(1_000_000)

	// 1. first_permission (10 runs)
	for i := 0; i < 10; i++ {
		d := StartupDelays{PermissionMS: 600 + i*25, AudioContextMS: 20, WorkletMS: 25, UnmuteMS: 20, FirstFrameMS: 20}
		s, err := runStartupScenario(ModeF2, StartupFirstPermission, ProcessorAudioWorklet, 48000, d, seed+int64(i), 220, 4000)
		if err != nil {
			return nil, err
		}
		out = append(out, s.Trace())
	}

	// 2. already_granted (10 runs)
	for i := 0; i < 10; i++ {
		d := StartupDelays{PermissionMS: 25 + i*3, AudioContextMS: 15, WorkletMS: 20, UnmuteMS: 10, FirstFrameMS: 20}
		s, err := runStartupScenario(ModeF2, StartupAlreadyGranted, ProcessorAudioWorklet, 48000, d, seed+100+int64(i), 220, 4000)
		if err != nil {
			return nil, err
		}
		out = append(out, s.Trace())
	}

	// 3. warm_repeat (20 runs sharing a single warmed AudioContext -> module reused!)
	warmCtx := NewAudioContext("warm-shared")
	warmCfg := DefaultCaptureConfig()
	warmCfg.Mode = ModeF2
	warmCfg.Category = StartupWarmRepeat
	warmSess := NewCaptureSession(warmCfg, warmCtx)
	primeDelays := StartupDelays{PermissionMS: 20, AudioContextMS: 15, WorkletMS: 25, FirstFrameMS: 20}
	if err := warmSess.Tap(0, primeDelays, true); err != nil {
		return nil, err
	}
	warmSess.AdvanceStartup(60*ms, primeDelays, true)
	floor := SynthesizeAmbientFloor(960, 48000, seed+200, 0.0005)
	warmSess.DeliverFrame(InputFrame{Epoch: warmSess.Epoch(), TurnID: warmSess.TurnID(), TimestampNS: 60 * ms, SampleRate: 48000, Samples: floor})
	warmSess.DeliverFrame(InputFrame{Epoch: warmSess.Epoch(), TurnID: warmSess.TurnID(), TimestampNS: 80 * ms, SampleRate: 48000, Samples: floor})
	warmSess.CompleteTurn(200 * ms)

	baseTime := int64(500) * ms
	for i := 0; i < 20; i++ {
		d := StartupDelays{PermissionMS: 15 + (i%5)*4, AudioContextMS: 10, WorkletMS: 25, UnmuteMS: 5, FirstFrameMS: 20}
		if err := warmSess.Tap(baseTime, d, true); err != nil {
			return nil, err
		}
		connectNS := warmSess.ExpectedGraphConnectNS(d)
		unmuteNS := warmSess.ExpectedTrackUnmuteNS(d)
		firstFrameNS := max(connectNS, unmuteNS) + int64(d.FirstFrameMS)*ms
		warmSess.AdvanceStartup(firstFrameNS, d, true)
		warmSess.DeliverFrame(InputFrame{Epoch: warmSess.Epoch(), TurnID: warmSess.TurnID(), TimestampNS: firstFrameNS, SampleRate: 48000, Samples: floor})
		warmSess.DeliverFrame(InputFrame{Epoch: warmSess.Epoch(), TurnID: warmSess.TurnID(), TimestampNS: firstFrameNS + 20*ms, SampleRate: 48000, Samples: floor})
		out = append(out, warmSess.Trace())
		warmSess.CompleteTurn(firstFrameNS + 100*ms)
		baseTime = firstFrameNS + 200*ms
	}

	// 4. continuous_reopen (10 runs with consented continuous mode)
	contCtx := NewAudioContext("cont-shared")
	contCfg := DefaultCaptureConfig()
	contCfg.Mode = ModeF2
	contCfg.Category = StartupContinuousReopen
	contCfg.ContinuousMode = true
	contCfg.ContinuousConsent = true
	contSess := NewCaptureSession(contCfg, contCtx)
	tNow := int64(0)
	for i := 0; i < 10; i++ {
		d := StartupDelays{PermissionMS: 20, AudioContextMS: 10, WorkletMS: 20, FirstFrameMS: 20}
		if err := contSess.Tap(tNow, d, true); err != nil {
			return nil, err
		}
		connectNS := contSess.ExpectedGraphConnectNS(d)
		firstFrameNS := connectNS + 20*ms
		contSess.AdvanceStartup(firstFrameNS, d, true)
		contSess.DeliverFrame(InputFrame{Epoch: contSess.Epoch(), TurnID: contSess.TurnID(), TimestampNS: firstFrameNS, SampleRate: 48000, Samples: floor})
		contSess.DeliverFrame(InputFrame{Epoch: contSess.Epoch(), TurnID: contSess.TurnID(), TimestampNS: firstFrameNS + 20*ms, SampleRate: 48000, Samples: floor})
		if i > 0 {
			out = append(out, contSess.Trace())
		}
		contSess.CompleteTurn(firstFrameNS + 100*ms)
		tNow = firstFrameNS + 200*ms
	}
	contSess.HandleLifecycle(EventEnd, tNow)

	// 5. bluetooth_switch (10 runs with realistic HFP/SCO route switch latency)
	for i := 0; i < 10; i++ {
		d := StartupDelays{PermissionMS: 20, AudioContextMS: 20, WorkletMS: 20, UnmuteMS: 320 + i*20, FirstFrameMS: 80}
		s, err := runStartupScenario(ModeF2, StartupBluetoothSwitch, ProcessorAudioWorklet, 48000, d, seed+500+int64(i), 220, 4000)
		if err != nil {
			return nil, err
		}
		out = append(out, s.Trace())
	}

	return out, nil
}

func runOnsetCase(label, word, alignMode string, onsetOffsetMS int, proc ProcessorKind, sr int, onsetMarginMS int, seed int64) (OnsetCaseResult, error) {
	uncutPCM, err := SynthesizeWordPCM(word, sr, 0.25)
	if err != nil {
		return OnsetCaseResult{}, err
	}
	frameLen := sr * 20 / 1000
	const ms = int64(1_000_000)

	runMode := func(mode CaptureMode) ([]float32, int64, int64, error) {
		cfg := DefaultCaptureConfig()
		cfg.Mode = mode
		cfg.Processor = proc
		cfg.SampleRate = sr
		cfg.OnsetMarginMS = onsetMarginMS
		if alignMode == "before_ready" {
			// Require 6 frames (120 ms) of handshake confirmation so speaking
			// 100 ms before readiness lands cleanly inside active frame delivery.
			cfg.ConfirmFrames = 6
		}
		s := NewCaptureSession(cfg, NewAudioContext(fmt.Sprintf("%s-%s", label, mode)))
		delays := StartupDelays{
			PermissionMS:    20,
			AudioContextMS:  10,
			OutputMonitorMS: 80,
			WorkletMS:       15,
			UnmuteMS:        0,
			FirstFrameMS:    20,
		}
		if err := s.Tap(0, delays, true); err != nil {
			return nil, 0, 0, err
		}
		connectNS := s.ExpectedGraphConnectNS(delays)
		unmuteNS := s.ExpectedTrackUnmuteNS(delays)
		firstFrameNS := max(connectNS, unmuteNS) + int64(delays.FirstFrameMS)*ms
		s.AdvanceStartup(firstFrameNS, delays, true)

		readyFrameIdx := cfg.ConfirmFrames - 1
		var wordStartFrame int
		switch alignMode {
		case "first_frame":
			wordStartFrame = 0
		case "before_ready":
			wordStartFrame = max(0, readyFrameIdx+onsetOffsetMS/20)
		case "after_ready":
			wordStartFrame = readyFrameIdx + 1 + int(math.Ceil(float64(onsetOffsetMS)/20.0))
		}

		wordFrames := len(uncutPCM) / frameLen
		totalFrames := wordStartFrame + wordFrames + 4
		for i := 0; i < totalFrames; i++ {
			ts := firstFrameNS + int64(i*20)*ms
			chunk := SynthesizeAmbientFloor(frameLen, sr, seed+int64(i), 0.0004)
			if i >= wordStartFrame && i < wordStartFrame+wordFrames {
				wOff := (i - wordStartFrame) * frameLen
				for j := 0; j < frameLen && wOff+j < len(uncutPCM); j++ {
					chunk[j] += uncutPCM[wOff+j]
				}
			}
			s.DeliverFrame(InputFrame{
				Epoch:       s.Epoch(),
				TurnID:      s.TurnID(),
				TimestampNS: ts,
				SampleRate:  sr,
				Samples:     chunk,
			})
		}
		captured := s.CapturedSamples()
		speechStartNS := firstFrameNS + int64(wordStartFrame*20)*ms
		s.CompleteTurn(firstFrameNS + int64(totalFrames*20)*ms)
		return captured, speechStartNS, firstFrameNS, nil
	}

	ctrlPCM, _, _, err := runMode(ModeBaselineAda06)
	if err != nil {
		return OnsetCaseResult{}, err
	}
	f2PCM, f2SpeechNS, f2FirstAvailNS, err := runMode(ModeF2)
	if err != nil {
		return OnsetCaseResult{}, err
	}

	ctrlComp := CompareCapturedToUncut(word, uncutPCM, ctrlPCM, sr, DefaultCueConfig())
	f2Comp := CompareCapturedToUncut(word, uncutPCM, f2PCM, sr, DefaultCueConfig())

	recoverable := IsRecoverableOnset(f2SpeechNS, f2FirstAvailNS)
	return OnsetCaseResult{
		Label:              label,
		Word:               word,
		SampleRate:         sr,
		Processor:          proc,
		OnsetOffsetMS:      onsetOffsetMS,
		Recoverable:        recoverable,
		ControlCaptureLoss: ctrlComp.CaptureLoss,
		F2CaptureLoss:      f2Comp.CaptureLoss,
		ControlComparison:  ctrlComp,
		F2Comparison:       f2Comp,
	}, nil
}

// runNegativeControlCase places a word starting beforeMS BEFORE the first
// available device frame. By physics, frames before hardware delivery cannot be
// recovered, so Recoverable MUST be false and this fixture is never counted as
// recoverable capture loss.
func runNegativeControlCase(word string, proc ProcessorKind, sr int, beforeMS int, seed int64) (OnsetCaseResult, error) {
	uncutPCM, err := SynthesizeWordPCM(word, sr, 0.25)
	if err != nil {
		return OnsetCaseResult{}, err
	}
	frameLen := sr * 20 / 1000
	const ms = int64(1_000_000)

	cfg := DefaultCaptureConfig()
	cfg.Mode = ModeF2
	cfg.Processor = proc
	cfg.SampleRate = sr
	s := NewCaptureSession(cfg, NewAudioContext("neg-ctrl"))
	delays := StartupDelays{PermissionMS: 20, AudioContextMS: 10, WorkletMS: 15, FirstFrameMS: 200}
	if err := s.Tap(0, delays, true); err != nil {
		return OnsetCaseResult{}, err
	}
	firstAvailNS := s.ExpectedGraphConnectNS(delays) + int64(delays.FirstFrameMS)*ms
	speechStartNS := firstAvailNS - int64(beforeMS)*ms
	s.AdvanceStartup(firstAvailNS, delays, true)

	skipSamples := sr * beforeMS / 1000
	rem := []float32(nil)
	if skipSamples < len(uncutPCM) {
		rem = uncutPCM[skipSamples:]
	}
	deliveredFrames := max(4, (len(rem)+frameLen-1)/frameLen+2)
	for i := 0; i < deliveredFrames; i++ {
		ts := firstAvailNS + int64(i*20)*ms
		chunk := SynthesizeAmbientFloor(frameLen, sr, seed+int64(i), 0.0004)
		off := i * frameLen
		for j := 0; j < frameLen && off+j < len(rem); j++ {
			chunk[j] += rem[off+j]
		}
		s.DeliverFrame(InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: ts, SampleRate: sr, Samples: chunk})
	}
	f2PCM := s.CapturedSamples()
	s.CompleteTurn(firstAvailNS + int64(deliveredFrames*20)*ms)

	f2Comp := CompareCapturedToUncut(word, uncutPCM, f2PCM, sr, DefaultCueConfig())
	recoverable := IsRecoverableOnset(speechStartNS, firstAvailNS)
	return OnsetCaseResult{
		Label:              "negative_control_before_first_available_frame",
		Word:               word,
		SampleRate:         sr,
		Processor:          proc,
		OnsetOffsetMS:      -beforeMS,
		Recoverable:        recoverable,
		ControlCaptureLoss: true,
		F2CaptureLoss:      f2Comp.CaptureLoss,
		F2Comparison:       f2Comp,
	}, nil
}

func runAdversarialSuite(seed int64) (AdversarialSummary, error) {
	var adv AdversarialSummary
	const ms = int64(1_000_000)
	floor := SynthesizeAmbientFloor(960, 48000, seed+900, 0.0004)
	zeros := make([]float32, 960)

	// 1. No pre-click capture.
	preSess := NewCaptureSession(DefaultCaptureConfig(), NewAudioContext("adv-pre"))
	adv.NoPreClickCapture = len(preSess.AllTracks()) == 0 && preSess.Cue().Status() == StatusIdle

	// 2. Cancellation + late track after cancel + epoch fencing.
	cCfg := DefaultCaptureConfig()
	cCfg.Cue.ReadyToneEnabled = true
	cSess := NewCaptureSession(cCfg, NewAudioContext("adv-cancel"))
	_ = cSess.Tap(0, StartupDelays{PermissionMS: 200}, true)
	oldEpoch := cSess.Epoch()
	oldTurn := cSess.TurnID()
	cSess.HandleLifecycle(EventCancel, 50*ms)
	adv.CancellationClean = cSess.Cue().Status() == StatusCanceled && !cSess.Cue().ReadyTonePlayed() && cSess.LeakedTrackCount() == 0

	late := &MediaTrack{ID: "late-adv", Epoch: oldEpoch, Live: true, Enabled: true}
	adv.LateTrackStopped = cSess.DeliverLateTrack(late, 210*ms) && late.Stopped && cSess.LeakedTrackCount() == 0

	acc, ready := cSess.DeliverFrame(InputFrame{Epoch: oldEpoch, TurnID: oldTurn, TimestampNS: 220 * ms, SampleRate: 48000, Samples: floor})
	adv.EpochFencingBlockedStale = !acc && !ready && cSess.Cue().Status() != StatusListening

	// 3. Denied access (never plays tone, never shows Listening).
	dSess := NewCaptureSession(cCfg, NewAudioContext("adv-denied"))
	_ = dSess.Tap(0, StartupDelays{PermissionMS: 50}, false)
	dSess.AdvanceStartup(60*ms, StartupDelays{PermissionMS: 50}, false)
	adv.DeniedAccessClean = dSess.Cue().Status() == StatusPermissionDenied && !dSess.Cue().ReadyTonePlayed() && dSess.LeakedTrackCount() == 0

	// 4. All-zero hardware stall vs actual silent room (no voice threshold!).
	zCfg := DefaultCaptureConfig()
	zCfg.StartupTimeoutMS = 400
	zCfg.ProlongedZeroFrames = 10
	zSess := NewCaptureSession(zCfg, NewAudioContext("adv-zero"))
	_ = zSess.Tap(0, StartupDelays{PermissionMS: 5, AudioContextMS: 5, WorkletMS: 5}, true)
	zSess.AdvanceStartup(20*ms, StartupDelays{PermissionMS: 5, AudioContextMS: 5, WorkletMS: 5}, true)
	for i := 0; i < 12; i++ {
		zSess.DeliverFrame(InputFrame{Epoch: zSess.Epoch(), TurnID: zSess.TurnID(), TimestampNS: int64(20+i*20) * ms, SampleRate: 48000, Samples: zeros})
	}
	stalled := zSess.ProlongedZeroStall() && zSess.Cue().Status() == StatusStartingMic
	zSess.AdvanceStartup(450*ms, StartupDelays{PermissionMS: 5, AudioContextMS: 5, WorkletMS: 5}, true)
	adv.AllZeroStallDetected = stalled && zSess.Cue().Status() == StatusTimeoutRetry && zSess.LeakedTrackCount() == 0

	srSess := NewCaptureSession(DefaultCaptureConfig(), NewAudioContext("adv-silent-room"))
	_ = srSess.Tap(0, StartupDelays{PermissionMS: 5, AudioContextMS: 5, WorkletMS: 5}, true)
	srSess.AdvanceStartup(20*ms, StartupDelays{PermissionMS: 5, AudioContextMS: 5, WorkletMS: 5}, true)
	srSess.DeliverFrame(InputFrame{Epoch: srSess.Epoch(), TurnID: srSess.TurnID(), TimestampNS: 20 * ms, SampleRate: 48000, Samples: floor})
	srSess.DeliverFrame(InputFrame{Epoch: srSess.Epoch(), TurnID: srSess.TurnID(), TimestampNS: 40 * ms, SampleRate: 48000, Samples: floor})
	adv.SilentRoomReadyWithoutVoice = srSess.IsReady() && srSess.Cue().Status() == StatusListening
	srSess.CompleteTurn(100 * ms)

	// 5. Lifecycle teardown events (tab hide, navigation, route change, permission loss, device error).
	testLifecycle := func(ev LifecycleEvent) bool {
		ls := NewCaptureSession(DefaultCaptureConfig(), NewAudioContext("adv-"+string(ev)))
		_ = ls.Tap(0, StartupDelays{}, true)
		ls.AdvanceStartup(10*ms, StartupDelays{}, true)
		ls.DeliverFrame(InputFrame{Epoch: ls.Epoch(), TurnID: ls.TurnID(), TimestampNS: 10 * ms, SampleRate: 48000, Samples: floor})
		ls.DeliverFrame(InputFrame{Epoch: ls.Epoch(), TurnID: ls.TurnID(), TimestampNS: 30 * ms, SampleRate: 48000, Samples: floor})
		prevEpoch := ls.Epoch()
		prevTurn := ls.TurnID()
		ls.HandleLifecycle(ev, 50*ms)
		staleAcc, _ := ls.DeliverFrame(InputFrame{Epoch: prevEpoch, TurnID: prevTurn, TimestampNS: 70 * ms, SampleRate: 48000, Samples: floor})
		return ls.LeakedTrackCount() == 0 && len(ls.CapturedSamples()) == 0 && !staleAcc && ls.Cue().Status() != StatusListening
	}
	adv.TabHideReleased = testLifecycle(EventTabHidden)
	adv.NavigationReleased = testLifecycle(EventNavigation)
	adv.RouteChangeReleased = testLifecycle(EventRouteChange)
	adv.PermissionLossReleased = testLifecycle(EventPermissionLoss)
	adv.DeviceErrorReleased = testLifecycle(EventDeviceError)

	// 6. Continuous mode (consented indicator + between-turn drop + teardown on tab hide).
	cmCfg := DefaultCaptureConfig()
	cmCfg.ContinuousMode = true
	cmCfg.ContinuousConsent = true
	cmSess := NewCaptureSession(cmCfg, NewAudioContext("adv-cont"))
	_ = cmSess.Tap(0, StartupDelays{}, true)
	cmSess.AdvanceStartup(10*ms, StartupDelays{}, true)
	cmSess.DeliverFrame(InputFrame{Epoch: cmSess.Epoch(), TurnID: cmSess.TurnID(), TimestampNS: 10 * ms, SampleRate: 48000, Samples: floor})
	cmSess.DeliverFrame(InputFrame{Epoch: cmSess.Epoch(), TurnID: cmSess.TurnID(), TimestampNS: 30 * ms, SampleRate: 48000, Samples: floor})
	cmSess.CompleteTurn(80 * ms)
	indOn := cmSess.ActiveMicIndicator()
	cmSess.DeliverFrame(InputFrame{Epoch: cmSess.Epoch(), TurnID: cmSess.TurnID(), TimestampNS: 100 * ms, SampleRate: 48000, Samples: floor})
	dropped := cmSess.BetweenTurnSamplesRetained() == 0
	cmSess.HandleLifecycle(EventTabHidden, 120*ms)
	adv.ContinuousModeClean = indOn && dropped && cmSess.LeakedTrackCount() == 0 && !cmSess.ActiveMicIndicator()

	// 7. Turn limit excludes silent startup + no network gating.
	tlCfg := DefaultCaptureConfig()
	tlCfg.StartupTimeoutMS = 5000
	tlSess := NewCaptureSession(tlCfg, NewAudioContext("adv-limit"))
	tlDelays := StartupDelays{PermissionMS: 2000, OutputMonitorMS: 3000, NetworkDelayMS: 5000}
	_ = tlSess.Tap(0, tlDelays, true)
	tlSess.AdvanceStartup(2020*ms, tlDelays, true)
	tlSess.DeliverFrame(InputFrame{Epoch: tlSess.Epoch(), TurnID: tlSess.TurnID(), TimestampNS: 2020 * ms, SampleRate: 48000, Samples: floor})
	tlSess.DeliverFrame(InputFrame{Epoch: tlSess.Epoch(), TurnID: tlSess.TurnID(), TimestampNS: 2040 * ms, SampleRate: 48000, Samples: floor})
	adv.TurnLimitExcludesStartup = tlSess.IsReady() && math.Abs(tlSess.TurnLimitRemainingMS(2040*ms)-20000.0) < 1.0
	readyMS, ok := tlSess.Trace().TapToReadyMS()
	adv.NoNetworkGating = ok && readyMS < 2500.0
	tlSess.CompleteTurn(2100 * ms)

	// 8. Output echo safety & pre-roll preservation through optional ready tone.
	echoCfg := DefaultCaptureConfig()
	echoCfg.Cue.ReadyToneEnabled = true
	echoSess := NewCaptureSession(echoCfg, NewAudioContext("adv-echo"))
	_ = echoSess.Tap(0, StartupDelays{}, true)
	echoSess.AdvanceStartup(10*ms, StartupDelays{}, true)
	echoSess.DeliverFrame(InputFrame{Epoch: echoSess.Epoch(), TurnID: echoSess.TurnID(), TimestampNS: 10 * ms, SampleRate: 48000, Samples: floor})
	echoSess.DeliverFrame(InputFrame{Epoch: echoSess.Epoch(), TurnID: echoSess.TurnID(), TimestampNS: 30 * ms, SampleRate: 48000, Samples: floor})
	tone := echoSess.Cue().ReadyToneSamples(48000)
	for off, i := 0, 0; off < len(tone); off, i = off+960, i+1 {
		chunk := make([]float32, 960)
		copy(chunk, tone[off:min(off+960, len(tone))])
		echoSess.DeliverFrame(InputFrame{Epoch: echoSess.Epoch(), TurnID: echoSess.TurnID(), TimestampNS: int64(50+i*20) * ms, SampleRate: 48000, Samples: chunk})
	}
	sub, cancelPrev, word := echoSess.CanSubmitCapturedAudio()
	if sub {
		adv.CueInducedSubmissions++
	}
	if word != "" {
		adv.CueASRLeaks++
	}
	if cancelPrev {
		adv.CuePreviewCancels++
	}
	adv.CueExcludedFromReplyMetric = math.Abs(echoSess.Cue().ReplyMetricsLatencyMS(500*ms, 650*ms)-150.0) < 1e-6
	echoSess.CompleteTurn(700 * ms)

	// Verify speech overlapping the ready tone keeps pre-roll (no blanket muting).
	ovSess := NewCaptureSession(echoCfg, NewAudioContext("adv-overlap"))
	_ = ovSess.Tap(0, StartupDelays{}, true)
	ovSess.AdvanceStartup(10*ms, StartupDelays{}, true)
	ovSess.DeliverFrame(InputFrame{Epoch: ovSess.Epoch(), TurnID: ovSess.TurnID(), TimestampNS: 10 * ms, SampleRate: 48000, Samples: floor})
	ovSess.DeliverFrame(InputFrame{Epoch: ovSess.Epoch(), TurnID: ovSess.TurnID(), TimestampNS: 30 * ms, SampleRate: 48000, Samples: floor})
	wordPCM, err := SynthesizeWordPCM("tap", 48000, 0.25)
	if err != nil {
		return adv, err
	}
	mixed := make([]float32, len(wordPCM))
	copy(mixed, wordPCM)
	for i := 0; i < len(tone) && i < len(mixed); i++ {
		mixed[i] += tone[i] * 0.5
	}
	for off, i := 0, 0; off < len(mixed); off, i = off+960, i+1 {
		chunk := make([]float32, 960)
		copy(chunk, mixed[off:min(off+960, len(mixed))])
		ovSess.DeliverFrame(InputFrame{Epoch: ovSess.Epoch(), TurnID: ovSess.TurnID(), TimestampNS: int64(50+i*20) * ms, SampleRate: 48000, Samples: chunk})
	}
	ovSub, _, ovWord := ovSess.CanSubmitCapturedAudio()
	adv.CueTonePreRollPreserved = ovSub && ovWord == "tap"
	ovSess.CompleteTurn(300 * ms)

	adv.AllPassed = adv.CancellationClean &&
		adv.DeniedAccessClean &&
		adv.AllZeroStallDetected &&
		adv.SilentRoomReadyWithoutVoice &&
		adv.LateTrackStopped &&
		adv.TabHideReleased &&
		adv.NavigationReleased &&
		adv.RouteChangeReleased &&
		adv.PermissionLossReleased &&
		adv.DeviceErrorReleased &&
		adv.ContinuousModeClean &&
		adv.EpochFencingBlockedStale &&
		adv.TurnLimitExcludesStartup &&
		adv.NoNetworkGating &&
		adv.NoPreClickCapture &&
		adv.CueTonePreRollPreserved &&
		adv.CueExcludedFromReplyMetric &&
		adv.CueInducedSubmissions == 0 &&
		adv.CueASRLeaks == 0 &&
		adv.CuePreviewCancels == 0

	return adv, nil
}
