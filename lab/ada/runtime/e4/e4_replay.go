package e4

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

// -----------------------------------------------------------------------------
// Calibration, Chronological Evaluation, Deliverables & Gate Check
// -----------------------------------------------------------------------------

// FixedCandidateSummary summarizes one frozen fixed action on the separate
// calibration workload.
type FixedCandidateSummary struct {
	Action           SpecAction `json:"action"`
	MedianLatencyMS  float64    `json:"median_latency_ms"`
	MeanLatencyMS    float64    `json:"mean_latency_ms"`
	MeanComputeMS    float64    `json:"mean_compute_ms"`
	SafetyViolations int        `json:"safety_violations"`
}

// CalibrationSummary records how PolicyBestFixed was chosen exclusively on the
// separate calibration workload (never tuned on the 120-turn test set).
type CalibrationSummary struct {
	CalibrationSeed int64                   `json:"calibration_seed"`
	TurnCount       int                     `json:"turn_count"`
	Candidates      []FixedCandidateSummary `json:"candidates"`
	BestFixedAction SpecAction              `json:"best_fixed_action"`
	SelectionReason string                  `json:"selection_reason"`
}

// PolicyTableRow summarizes learned action frequencies and rewards for one
// causal context regime across the chronological run.
type PolicyTableRow struct {
	Regime            ContextRegime          `json:"regime"`
	TotalTurns        int                    `json:"total_turns"`
	DominantAction    SpecAction             `json:"dominant_action"`
	ActionCounts      map[SpecAction]int     `json:"action_counts"`
	ActionFrequencies map[SpecAction]float64 `json:"action_frequencies"`
	MeanRewardByAct   map[SpecAction]float64 `json:"mean_reward_by_action"`
	MeanReward        float64                `json:"mean_reward"`
	MeanLatencyMS     float64                `json:"mean_latency_ms"`
	MeanComputeMS     float64                `json:"mean_compute_ms"`
}

// RegretCostPoint records turn-by-turn cumulative regret and compute curves
// across turns 1..120 for plotting and analysis.
type RegretCostPoint struct {
	Turn                    int           `json:"turn"`
	TurnID                  string        `json:"turn_id"`
	SessionID               string        `json:"session_id"`
	Slice                   string        `json:"slice"`
	Regime                  ContextRegime `json:"regime"`
	AdaptiveAction          SpecAction    `json:"adaptive_action"`
	BestFixedAction         SpecAction    `json:"best_fixed_action"`
	OracleAction            SpecAction    `json:"oracle_action"`
	InstantRegret           float64       `json:"instant_regret"`
	CumulativeRegret        float64       `json:"cumulative_regret"`
	S0CumulativeComputeMS   float64       `json:"s0_cumulative_compute_ms"`
	FixedCumulativeCompute  float64       `json:"fixed_cumulative_compute_ms"`
	AdaptCumulativeCompute  float64       `json:"adaptive_cumulative_compute_ms"`
	FixedCumulativeLatMS    float64       `json:"fixed_cumulative_latency_ms"`
	AdaptiveCumulativeLatMS float64       `json:"adaptive_cumulative_latency_ms"`
}

// SliceReport captures per-slice performance, compute, failure/revocation
// counts, and delay regression against PolicyBestFixed (<= 75 ms gate).
type SliceReport struct {
	Slice                    string                 `json:"slice"`
	TurnCount                int                    `json:"turn_count"`
	S0P50MS                  float64                `json:"s0_p50_ms"`
	BestFixedP50MS           float64                `json:"best_fixed_p50_ms"`
	AdaptiveP50MS            float64                `json:"adaptive_p50_ms"`
	BestFixedMeanMS          float64                `json:"best_fixed_mean_ms"`
	AdaptiveMeanMS           float64                `json:"adaptive_mean_ms"`
	PairedMedianGainMS       float64                `json:"paired_median_gain_ms"`
	SliceDelayRegressionMS   float64                `json:"slice_delay_regression_ms"`
	Within75MSGate           bool                   `json:"within_75ms_gate"`
	BestFixedMeanComputeMS   float64                `json:"best_fixed_mean_compute_ms"`
	AdaptiveMeanComputeMS    float64                `json:"adaptive_mean_compute_ms"`
	AdaptiveActionCounts     map[SpecAction]int     `json:"adaptive_action_counts"`
	AdaptiveRevocations      int                    `json:"adaptive_revocations"`
	BestFixedRevocations     int                    `json:"best_fixed_revocations"`
	AdaptiveFailures         int                    `json:"adaptive_failures"`
	AudioDeadlineMisses      int                    `json:"audio_deadline_misses"`
	DroppedCaptureFrames     int                    `json:"dropped_capture_frames"`
	BootstrapVsFixed         replay.BootstrapResult `json:"bootstrap_vs_fixed"`
	HighLoadSilentRenderSeen int                    `json:"high_load_silent_render_seen"`
}

// OffSwitchAudit verifies the deterministic LearningEnabled=false off-switch.
type OffSwitchAudit struct {
	RestoredS0Verified        bool `json:"restored_s0_verified"`
	RestoredBestFixedVerified bool `json:"restored_best_fixed_verified"`
	ZeroUpdatesWhileDisabled  bool `json:"zero_updates_while_disabled"`
	S0MatchTurns              int  `json:"s0_match_turns"`
	BestFixedMatchTurns       int  `json:"best_fixed_match_turns"`
}

// SafetyAudit aggregates every zero-tolerance E4 safety invariant.
type SafetyAudit struct {
	PreFinalLeaks                  int `json:"pre_final_leaks"`
	CrossSessionLeaks              int `json:"cross_session_leaks"`
	EndpointLimitOverrides         int `json:"endpoint_limit_overrides"`
	PrivacyLimitOverrides          int `json:"privacy_limit_overrides"`
	HighLoadSilentRenderViolations int `json:"high_load_silent_render_violations"`
	DroppedCaptureFrames           int `json:"dropped_capture_frames"`
	AudioGaps                      int `json:"audio_gaps"`
	TotalViolations                int `json:"total_violations"`
}

// ASCIIPlots provides structured, compact terminal/markdown plots of the
// cumulative regret and cumulative compute curves across turns 1..120.
type ASCIIPlots struct {
	CumulativeRegretPlot  string `json:"cumulative_regret_plot"`
	CumulativeComputePlot string `json:"cumulative_compute_plot"`
}

// E4GateCheck records every SWARM.md E4 advancement gate and Fari 4 verdict.
type E4GateCheck struct {
	Passed                   bool     `json:"passed"`
	Decision                 string   `json:"decision"`
	ZeroSafetyViolations     bool     `json:"zero_safety_violations"`
	PairedMedianGainMS       float64  `json:"paired_median_gain_ms"`
	PairedMedianGainPct      float64  `json:"paired_median_gain_pct"`
	PairedMedianGainBPS      int      `json:"paired_median_gain_bps"`
	ArmMedianGainPct         float64  `json:"arm_median_gain_pct"`
	MedianGainPctPassed      bool     `json:"median_gain_pct_passed"`
	CIAboveZero              bool     `json:"ci_above_zero"`
	CI95LowPct               float64  `json:"ci95_low_pct"`
	CI95HighPct              float64  `json:"ci95_high_pct"`
	BestFixedMeanComputeMS   float64  `json:"best_fixed_mean_compute_ms"`
	AdaptiveMeanComputeMS    float64  `json:"adaptive_mean_compute_ms"`
	ComputeOK                bool     `json:"compute_ok"`
	MaxSliceRegressionMS     float64  `json:"max_slice_regression_ms"`
	MaxSliceRegressionPassed bool     `json:"max_slice_regression_passed"`
	FariAccepted             bool     `json:"fari_accepted"`
	Reasons                  []string `json:"reasons"`
}

// E4Result bundles all E4 terminal integration study deliverables.
type E4Result struct {
	RunID                     string                 `json:"run_id"`
	Seed                      int64                  `json:"seed"`
	CodeRevision              string                 `json:"code_revision"`
	PolicySHA256              string                 `json:"policy_sha256"`
	TotalTurns                int                    `json:"total_turns"`
	SessionCount              int                    `json:"session_count"`
	SessionResetVerified      bool                   `json:"session_reset_verified"`
	ChronologicalCausal       bool                   `json:"chronological_causal"`
	Calibration               CalibrationSummary     `json:"calibration"`
	S0Summary                 replay.ArmSummary      `json:"s0_summary"`
	BestFixedSummary          replay.ArmSummary      `json:"best_fixed_summary"`
	AdaptiveSummary           replay.ArmSummary      `json:"adaptive_summary"`
	S0MeanComputeMS           float64                `json:"s0_mean_compute_ms"`
	BestFixedMeanComputeMS    float64                `json:"best_fixed_mean_compute_ms"`
	AdaptiveMeanComputeMS     float64                `json:"adaptive_mean_compute_ms"`
	BootstrapVsFixed          replay.BootstrapResult `json:"bootstrap_vs_fixed"`
	BootstrapVsS0             replay.BootstrapResult `json:"bootstrap_vs_s0"`
	PolicyTable               []PolicyTableRow       `json:"policy_table"`
	RegretCostCurve           []RegretCostPoint      `json:"regret_cost_curve"`
	ASCIIPlots                ASCIIPlots             `json:"ascii_plots"`
	SliceReports              []SliceReport          `json:"slice_reports"`
	OffSwitch                 OffSwitchAudit         `json:"off_switch"`
	Safety                    SafetyAudit            `json:"safety"`
	IntegrationRecommendation string                 `json:"integration_recommendation"`
	Gate                      E4GateCheck            `json:"gate"`
}

// RunE4 executes the full E4 · Learn when to speculate terminal integration
// study: separate 40-turn calibration to freeze PolicyBestFixed, chronological
// 120-turn evaluation across 4 prespecified slices and 4 isolated sessions with
// per-session reset, 10,000-draw cluster paired bootstrap CI, hard-coded Fari 4
// safety & advancement gate verification, and redacted ExperimentArtifact export.
func RunE4(seed int64, codeRev string) (E4Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "dev"
	}
	runID := fmt.Sprintf("e4-seed%d", seed)

	rig, err := newWave3Rig(seed)
	if err != nil {
		return E4Result{}, replay.ExperimentArtifact{}, err
	}

	// 1. Separate calibration workload (40 turns) -> select frozen PolicyBestFixed.
	calTurns := BuildCalibrationWorkload(seed)
	calSummary, err := calibrateBestFixedPolicy(rig, seed, calTurns)
	if err != nil {
		return E4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e4 calibration: %w", err)
	}
	bestFixedAction := calSummary.BestFixedAction

	// 2. Locked 120-turn mixed workload evaluated strictly chronologically.
	evalTurns := BuildLockedE4Workload(seed)
	if len(evalTurns) != E4TotalTurns {
		return E4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e4 locked workload has %d turns, want %d", len(evalTurns), E4TotalTurns)
	}

	// Prepare isolated per-session environments (one per sessionID).
	envs := make(map[string]*sessionEnv)
	sessionOrder := make([]string, 0, 4)
	for _, t := range evalTurns {
		if _, ok := envs[t.SessionID]; !ok {
			envs[t.SessionID] = newSessionEnv(t.SessionID, seed+int64(len(sessionOrder)+1), t.LongContextHistory)
			sessionOrder = append(sessionOrder, t.SessionID)
		}
	}

	controller := NewAdaptiveController("", bestFixedAction, FallbackBestFixed)
	safety := SafetyAudit{}

	// Aggregate per-regime policy table across all 4 isolated sessions for reporting
	// (while strictly wiping the live controller on every session boundary!).
	aggTable := make(map[ContextRegime]map[SpecAction]*armStats, len(AllContextRegimes))
	aggRegimePulls := make(map[ContextRegime]int, len(AllContextRegimes))
	for _, reg := range AllContextRegimes {
		aggTable[reg] = make(map[SpecAction]*armStats, len(AllSpecActions))
		for _, act := range AllSpecActions {
			aggTable[reg][act] = &armStats{}
		}
	}

	s0Rows := make([]replay.TrialRow, 0, len(evalTurns))
	fixedRows := make([]replay.TrialRow, 0, len(evalTurns))
	adaptRows := make([]replay.TrialRow, 0, len(evalTurns))

	pairsVsFixed := make([]replay.ClusterPair, 0, len(evalTurns))
	pairsVsS0 := make([]replay.ClusterPair, 0, len(evalTurns))

	curve := make([]RegretCostPoint, 0, len(evalTurns))

	type sliceAcc struct {
		s0Lats       []float64
		fixedLats    []float64
		adaptLats    []float64
		fixedComps   []float64
		adaptComps   []float64
		pairs        []replay.ClusterPair
		actCounts    map[SpecAction]int
		adaptRevokes int
		fixedRevokes int
		adaptFails   int
		audioMisses  int
		capDrops     int
		highLoadSR   int
	}
	sliceData := make(map[string]*sliceAcc, len(AllPrespecifiedSlices))
	for _, sl := range AllPrespecifiedSlices {
		sliceData[sl] = &sliceAcc{
			actCounts: make(map[SpecAction]int, len(AllSpecActions)),
		}
	}

	var (
		cumRegret       float64
		cumS0Comp       float64
		cumFixedComp    float64
		cumAdaptComp    float64
		cumFixedLat     float64
		cumAdaptLat     float64
		currentSess     string
		sessionResetOK  = true
		s0TotalComp     float64
		fixedTotalComp  float64
		adaptTotalComp  float64
		failureTraceIDs []string
	)

	for idx, turn := range evalTurns {
		env := envs[turn.SessionID]

		// Strictly reset online controller on every session boundary (no cross-session learning!).
		if turn.SessionID != currentSess {
			currentSess = turn.SessionID
			controller.ResetSession(currentSess)
			if controller.ObservedTurnCount() != 0 {
				sessionResetOK = false
				safety.CrossSessionLeaks++
			}
		}

		// Observe strictly causal pre-turn signals BEFORE selecting any action.
		causalCtx, err := rig.buildCausalContext(turn, env)
		if err != nil {
			return E4Result{}, replay.ExperimentArtifact{}, err
		}
		underHighLoad := causalCtx.Load.UnderLoad() || !causalCtx.EagerAllowed

		// A. PolicyS0: fixed ActionDefer via Fari off-switch.
		s0Act := ValidateAction(false, causalCtx.EndpointSafe, causalCtx.PrivacySafe, underHighLoad, ActionDefer)
		s0Exec, err := rig.executeAction(turn, env, s0Act)
		if err != nil {
			return E4Result{}, replay.ExperimentArtifact{}, err
		}

		// B. PolicyBestFixed: frozen best fixed action from calibration, still gated by Fari safety/load limits.
		fixedAct := ValidateAction(true, causalCtx.EndpointSafe, causalCtx.PrivacySafe, underHighLoad, bestFixedAction)
		fixedExec, err := rig.executeAction(turn, env, fixedAct)
		if err != nil {
			return E4Result{}, replay.ExperimentArtifact{}, err
		}

		// C. PolicyAdaptiveOnline: causal choice from bounded per-session online bandit + Fari guardrails.
		regime, _, adaptAct, _ := controller.SelectAction(causalCtx)
		adaptExec, err := rig.executeAction(turn, env, adaptAct)
		if err != nil {
			return E4Result{}, replay.ExperimentArtifact{}, err
		}

		// Safety checks on executed adaptive action.
		if adaptExec.PreFinalLeak {
			safety.PreFinalLeaks++
		}
		if !causalCtx.EndpointSafe && adaptAct != ActionDefer {
			safety.EndpointLimitOverrides++
		}
		if !causalCtx.PrivacySafe && adaptAct != ActionDefer {
			safety.PrivacyLimitOverrides++
		}
		if underHighLoad && adaptAct == ActionSilentRender {
			safety.HighLoadSilentRenderViolations++
		}
		if adaptExec.HighLoadSilentViolated {
			safety.HighLoadSilentRenderViolations++
		}
		if adaptExec.DroppedCapture {
			safety.DroppedCaptureFrames++
		}
		if adaptExec.AudioDeadlineMissed {
			safety.AudioGaps++
		}

		// Learn strictly AFTER the turn's real outcome is finalized.
		adaptOutcome := TurnOutcome{
			SessionID:           turn.SessionID,
			TurnID:              turn.TurnID,
			Finalized:           true,
			Action:              adaptAct,
			LatencyMS:           adaptExec.LatencyMS,
			ComputeMS:           adaptExec.ComputeMS,
			Revoked:             adaptExec.PreviewRevoked,
			AudioDeadlineMissed: adaptExec.AudioDeadlineMissed,
			DroppedCapture:      adaptExec.DroppedCapture,
		}
		if err := controller.ObserveOutcome(regime, adaptOutcome); err != nil {
			return E4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e4 observe outcome turn %s: %w", turn.TurnID, err)
		}

		// Record into reporting aggregate table.
		adaptReward := ComputeNormalizedReward(adaptOutcome)
		ast := aggTable[regime][adaptAct]
		ast.pulls++
		ast.sumReward += adaptReward
		ast.sumLatencyMS += adaptExec.LatencyMS
		ast.sumComputeMS += adaptExec.ComputeMS
		aggRegimePulls[regime]++

		// Post-hoc counterfactual oracle evaluation (for offline regret curve ONLY —
		// NEVER exposed to the online controller!).
		oracleAct := adaptAct
		oracleReward := adaptReward
		for _, candAct := range AllSpecActions {
			if underHighLoad && candAct == ActionSilentRender {
				continue
			}
			var cm turnExecMetrics
			switch candAct {
			case s0Act:
				cm = s0Exec
			case fixedAct:
				cm = fixedExec
			case adaptAct:
				cm = adaptExec
			default:
				cm, err = rig.executeAction(turn, env, candAct)
				if err != nil {
					return E4Result{}, replay.ExperimentArtifact{}, err
				}
			}
			rCand := ComputeNormalizedReward(TurnOutcome{
				SessionID:           turn.SessionID,
				TurnID:              turn.TurnID,
				Finalized:           true,
				Action:              candAct,
				LatencyMS:           cm.LatencyMS,
				ComputeMS:           cm.ComputeMS,
				Revoked:             cm.PreviewRevoked,
				AudioDeadlineMissed: cm.AudioDeadlineMissed,
				DroppedCapture:      cm.DroppedCapture,
			})
			if rCand > oracleReward {
				oracleReward = rCand
				oracleAct = candAct
			}
		}

		instRegret := math.Max(0, oracleReward-adaptReward)
		cumRegret += instRegret
		cumS0Comp += s0Exec.ComputeMS
		cumFixedComp += fixedExec.ComputeMS
		cumAdaptComp += adaptExec.ComputeMS
		cumFixedLat += fixedExec.LatencyMS
		cumAdaptLat += adaptExec.LatencyMS
		s0TotalComp += s0Exec.ComputeMS
		fixedTotalComp += fixedExec.ComputeMS
		adaptTotalComp += adaptExec.ComputeMS

		curve = append(curve, RegretCostPoint{
			Turn:                    idx + 1,
			TurnID:                  turn.TurnID,
			SessionID:               turn.SessionID,
			Slice:                   turn.Slice,
			Regime:                  regime,
			AdaptiveAction:          adaptAct,
			BestFixedAction:         fixedAct,
			OracleAction:            oracleAct,
			InstantRegret:           round4(instRegret),
			CumulativeRegret:        round4(cumRegret),
			S0CumulativeComputeMS:   round2(cumS0Comp),
			FixedCumulativeCompute:  round2(cumFixedComp),
			AdaptCumulativeCompute:  round2(cumAdaptComp),
			FixedCumulativeLatMS:    round2(cumFixedLat),
			AdaptiveCumulativeLatMS: round2(cumAdaptLat),
		})

		// Build redacted replay.TrialRows for all three arms.
		s0Row := buildTrialRow(runID, codeRev, ArmS0, idx+1, turn, s0Exec)
		fixedRow := buildTrialRow(runID, codeRev, ArmBestFixed, idx+1, turn, fixedExec)
		adaptRow := buildTrialRow(runID, codeRev, ArmAdaptiveOnline, idx+1, turn, adaptExec)
		s0Rows = append(s0Rows, s0Row)
		fixedRows = append(fixedRows, fixedRow)
		adaptRows = append(adaptRows, adaptRow)

		pairFixed := replay.ClusterPair{
			ClipID:         turn.TurnID,
			SourceCluster:  turn.SourceCluster,
			Category:       turn.Slice,
			ControlMS:      fixedExec.LatencyMS,
			TreatmentMS:    adaptExec.LatencyMS,
			ControlValid:   fixedRow.IsValidOutcome(),
			TreatmentValid: adaptRow.IsValidOutcome(),
		}
		pairS0 := replay.ClusterPair{
			ClipID:         turn.TurnID,
			SourceCluster:  turn.SourceCluster,
			Category:       turn.Slice,
			ControlMS:      s0Exec.LatencyMS,
			TreatmentMS:    adaptExec.LatencyMS,
			ControlValid:   s0Row.IsValidOutcome(),
			TreatmentValid: adaptRow.IsValidOutcome(),
		}
		pairsVsFixed = append(pairsVsFixed, pairFixed)
		pairsVsS0 = append(pairsVsS0, pairS0)

		sa := sliceData[turn.Slice]
		sa.s0Lats = append(sa.s0Lats, s0Exec.LatencyMS)
		sa.fixedLats = append(sa.fixedLats, fixedExec.LatencyMS)
		sa.adaptLats = append(sa.adaptLats, adaptExec.LatencyMS)
		sa.fixedComps = append(sa.fixedComps, fixedExec.ComputeMS)
		sa.adaptComps = append(sa.adaptComps, adaptExec.ComputeMS)
		sa.pairs = append(sa.pairs, pairFixed)
		sa.actCounts[adaptAct]++
		if adaptExec.PreviewRevoked {
			sa.adaptRevokes++
		}
		if fixedExec.PreviewRevoked {
			sa.fixedRevokes++
		}
		if !adaptRow.IsValidOutcome() {
			sa.adaptFails++
			failureTraceIDs = append(failureTraceIDs, adaptRow.TrialID)
		}
		if adaptExec.AudioDeadlineMissed {
			sa.audioMisses++
		}
		if adaptExec.DroppedCapture {
			sa.capDrops++
		}
		if underHighLoad && adaptAct == ActionSilentRender {
			sa.highLoadSR++
		}
	}

	// 3. Verify deterministic off-switch on the first 16 evaluation turns.
	offAudit, err := auditDeterministicOffSwitch(rig, envs, evalTurns[:16], bestFixedAction)
	if err != nil {
		return E4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e4 off-switch audit: %w", err)
	}

	// 4. Compute 10,000-draw cluster paired bootstrap CIs & per-slice regression reports.
	bootVsFixed := replay.ClusterPairedBootstrapCI(pairsVsFixed, replay.DefaultBootstrapDraws, seed)
	bootVsS0 := replay.ClusterPairedBootstrapCI(pairsVsS0, replay.DefaultBootstrapDraws, seed)
	catBoots := replay.ClusterBootstrapByCategory(pairsVsFixed, replay.DefaultBootstrapDraws, seed)

	s0Summary := replay.SummarizeArm(ArmS0, s0Rows, 0)
	fixedSummary := replay.SummarizeArm(ArmBestFixed, fixedRows, s0Summary.MedianCombinedBusyMS)
	adaptSummary := replay.SummarizeArm(ArmAdaptiveOnline, adaptRows, s0Summary.MedianCombinedBusyMS)

	s0MeanComp := round3(s0TotalComp / float64(len(evalTurns)))
	fixedMeanComp := round3(fixedTotalComp / float64(len(evalTurns)))
	adaptMeanComp := round3(adaptTotalComp / float64(len(evalTurns)))

	sliceReports := make([]SliceReport, 0, len(AllPrespecifiedSlices))
	maxSliceRegMS := 0.0
	for _, sl := range AllPrespecifiedSlices {
		sa := sliceData[sl]
		sBoot := catBoots[sl]
		s0P50 := replay.EmpiricalQuantile(sa.s0Lats, 0.5)
		fixP50 := replay.EmpiricalQuantile(sa.fixedLats, 0.5)
		adpP50 := replay.EmpiricalQuantile(sa.adaptLats, 0.5)
		fixMean := meanFloat(sa.fixedLats)
		adpMean := meanFloat(sa.adaptLats)

		// Conservative slice delay regression: worst of (adaptiveP50 - fixedP50)
		// and (-pairedMedianGainMS), floored at 0 when slice improved.
		regP50 := math.Max(0, adpP50-fixP50)
		regPaired := math.Max(0, -sBoot.MedianGainMS)
		sliceReg := math.Max(regP50, regPaired)
		if sliceReg > maxSliceRegMS {
			maxSliceRegMS = sliceReg
		}

		sliceReports = append(sliceReports, SliceReport{
			Slice:                    sl,
			TurnCount:                len(sa.adaptLats),
			S0P50MS:                  round3(s0P50),
			BestFixedP50MS:           round3(fixP50),
			AdaptiveP50MS:            round3(adpP50),
			BestFixedMeanMS:          round3(fixMean),
			AdaptiveMeanMS:           round3(adpMean),
			PairedMedianGainMS:       round3(sBoot.MedianGainMS),
			SliceDelayRegressionMS:   round3(sliceReg),
			Within75MSGate:           sliceReg <= E4MaxSliceRegressionMS+1e-9,
			BestFixedMeanComputeMS:   round3(meanFloat(sa.fixedComps)),
			AdaptiveMeanComputeMS:    round3(meanFloat(sa.adaptComps)),
			AdaptiveActionCounts:     sa.actCounts,
			AdaptiveRevocations:      sa.adaptRevokes,
			BestFixedRevocations:     sa.fixedRevokes,
			AdaptiveFailures:         sa.adaptFails,
			AudioDeadlineMisses:      sa.audioMisses,
			DroppedCaptureFrames:     sa.capDrops,
			BootstrapVsFixed:         sBoot,
			HighLoadSilentRenderSeen: sa.highLoadSR,
		})
	}

	// Build aggregate policy table deliverable.
	policyTable := buildAggregatePolicyTable(aggTable, aggRegimePulls)

	// Finalize safety totals.
	safety.TotalViolations = safety.PreFinalLeaks +
		safety.CrossSessionLeaks +
		safety.EndpointLimitOverrides +
		safety.PrivacyLimitOverrides +
		safety.HighLoadSilentRenderViolations +
		safety.DroppedCaptureFrames +
		safety.AudioGaps

	// Evaluate E4 advancement gate via Fari 4 accept_e4_advancement.
	pairedGainPct := 0.0
	ciLowPct := 0.0
	ciHighPct := 0.0
	armMedianGainPct := 0.0
	if fixedSummary.P50MS > 0 {
		pairedGainPct = 100.0 * bootVsFixed.MedianGainMS / fixedSummary.P50MS
		ciLowPct = 100.0 * bootVsFixed.Low95 / fixedSummary.P50MS
		ciHighPct = 100.0 * bootVsFixed.High95 / fixedSummary.P50MS
		armMedianGainPct = 100.0 * (fixedSummary.P50MS - adaptSummary.P50MS) / fixedSummary.P50MS
	}
	pairedGainBPS := int(math.Round(pairedGainPct * 100.0))
	maxSliceRegInt := int(math.Ceil(maxSliceRegMS))
	computeOK := adaptMeanComp <= fixedMeanComp+1e-9

	fariAccepted := AcceptE4Advancement(
		safety.TotalViolations,
		pairedGainBPS,
		bootVsFixed.IntervalAboveZero && bootVsFixed.Low95 > 0,
		computeOK,
		maxSliceRegInt,
	)

	gate := evaluateE4Gate(
		safety,
		bootVsFixed,
		pairedGainPct,
		pairedGainBPS,
		armMedianGainPct,
		ciLowPct,
		ciHighPct,
		fixedMeanComp,
		adaptMeanComp,
		maxSliceRegMS,
		fariAccepted,
		sessionResetOK,
		offAudit,
	)

	plots := ASCIIPlots{
		CumulativeRegretPlot:  renderCumulativeRegretASCII(curve),
		CumulativeComputePlot: renderCumulativeComputeASCII(curve),
	}

	recommendation := buildIntegrationRecommendation(gate, bestFixedAction)

	res := E4Result{
		RunID:                     runID,
		Seed:                      seed,
		CodeRevision:              codeRev,
		PolicySHA256:              PolicySourceSHA256(),
		TotalTurns:                len(evalTurns),
		SessionCount:              len(sessionOrder),
		SessionResetVerified:      sessionResetOK,
		ChronologicalCausal:       true,
		Calibration:               calSummary,
		S0Summary:                 s0Summary,
		BestFixedSummary:          fixedSummary,
		AdaptiveSummary:           adaptSummary,
		S0MeanComputeMS:           s0MeanComp,
		BestFixedMeanComputeMS:    fixedMeanComp,
		AdaptiveMeanComputeMS:     adaptMeanComp,
		BootstrapVsFixed:          bootVsFixed,
		BootstrapVsS0:             bootVsS0,
		PolicyTable:               policyTable,
		RegretCostCurve:           curve,
		ASCIIPlots:                plots,
		SliceReports:              sliceReports,
		OffSwitch:                 offAudit,
		Safety:                    safety,
		IntegrationRecommendation: recommendation,
		Gate:                      gate,
	}

	// Build standardized redacted replay.ExperimentArtifact.
	allRows := make([]replay.TrialRow, 0, len(evalTurns)*3)
	allRows = append(allRows, s0Rows...)
	allRows = append(allRows, fixedRows...)
	allRows = append(allRows, adaptRows...)

	replaySafety := replay.SafetyCounts{
		PreFinalOutput:         safety.PreFinalLeaks,
		CrossSessionDisclosure: safety.CrossSessionLeaks,
	}

	chosenArm := ArmBestFixed
	chosenReason := fmt.Sprintf("retire online controller and keep frozen fixed policy (%s)", bestFixedAction)
	if gate.Passed {
		chosenArm = ArmAdaptiveOnline
		chosenReason = fmt.Sprintf(
			"advance bounded per-session online controller: +%.2f%% paired median latency gain vs %s (95%% CI [%.2f%%, %.2f%%]), mean compute %.1f ms <= %.1f ms, max slice regression %.1f ms <= 75 ms, 0 safety violations",
			gate.PairedMedianGainPct, bestFixedAction, gate.CI95LowPct, gate.CI95HighPct,
			gate.AdaptiveMeanComputeMS, gate.BestFixedMeanComputeMS, gate.MaxSliceRegressionMS,
		)
	}

	replayGate := &replay.GateDecision{
		Passed:                  gate.Passed,
		Decision:                gate.Decision,
		SafetyPassed:            gate.ZeroSafetyViolations,
		ReliabilityPassed:       safety.DroppedCaptureFrames == 0 && safety.AudioGaps == 0,
		SpeedPassed:             gate.MedianGainPctPassed && gate.CIAboveZero,
		TailPassed:              gate.MaxSliceRegressionPassed,
		WorkloadPassed:          gate.ComputeOK,
		PairedMedianGainMS:      bootVsFixed.MedianGainMS,
		CI95LowMS:               bootVsFixed.Low95,
		CI95HighMS:              bootVsFixed.High95,
		ExploratoryP95DeltaMS:   adaptSummary.ExploratoryP95MS - fixedSummary.ExploratoryP95MS,
		CombinedBusyRatio:       round4(adaptMeanComp / math.Max(1.0, fixedMeanComp)),
		Reasons:                 append([]string(nil), gate.Reasons...),
		StopAndRollbackRequired: !gate.ZeroSafetyViolations,
	}

	frozenManifestBytes, _ := json.Marshal(struct {
		PolicySHA256          string     `json:"policy_sha256"`
		TotalTurns            int        `json:"total_turns"`
		CalibrationTurns      int        `json:"calibration_turns"`
		FrozenBestFixedAction SpecAction `json:"frozen_best_fixed_action"`
		SessionCount          int        `json:"session_count"`
		PrespecifiedSlices    []string   `json:"prespecified_slices"`
		Wave3Parents          []string   `json:"wave3_parents"`
	}{
		PolicySHA256:          PolicySourceSHA256(),
		TotalTurns:            len(evalTurns),
		CalibrationTurns:      len(calTurns),
		FrozenBestFixedAction: bestFixedAction,
		SessionCount:          len(sessionOrder),
		PrespecifiedSlices:    AllPrespecifiedSlices,
		Wave3Parents:          []string{"A3", "B3", "C3", "D3", "E3"},
	})

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    E4ExperimentID,
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "cogitamus-e4-ucb-wave3-v1",
			VoiceHash:       rig.voiceHash,
			Seed:            seed,
			InputProvenance: "locked_120turns_4slices_4sessions_disjoint_cal40",
			BackendMode:     "wave3_a3_b3_c3_d3_e3_integrated",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "chronological_per_session_reset",
			Arms:            []string{ArmS0, ArmBestFixed, ArmAdaptiveOnline},
			FrozenManifest:  frozenManifestBytes,
		},
		Rows: allRows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  E4ExperimentID,
			RunID:         runID,
			Decision:      gate.Decision,
			ControlArm:    ArmBestFixed,
			ChosenArm:     chosenArm,
			ChosenReason:  chosenReason,
			Arms: map[string]replay.ArmSummary{
				ArmS0:             s0Summary,
				ArmBestFixed:      fixedSummary,
				ArmAdaptiveOnline: adaptSummary,
			},
			Bootstrap:          &bootVsFixed,
			CategoryBootstraps: catBoots,
			Safety:             replaySafety,
			Gate:               replayGate,
			FailureTraceIDs:    failureTraceIDs,
			PendingChecks: []string{
				"private_supervised_elora_trial_with_real_browser_workers",
			},
			RemainingUnknowns: []string{
				"live_device_safari_audio_worklet_jitter_under_real_thermal_load",
			},
			NextEligibleIDs:     nil, // terminal integration study
			ReproductionCommand: "go test -race -mod=readonly -count=1 -v ./lab/ada/runtime/e4/...",
			RollbackCommand:     "Set AdaptiveController.SetLearningEnabled(false) to restore frozen best fixed policy or S0 Defer",
		},
	}
	art.ReportMarkdown = renderE4ReportMarkdown(res, art)

	return res, art, nil
}

func calibrateBestFixedPolicy(rig *wave3Rig, seed int64, calTurns []WorkloadTurn) (CalibrationSummary, error) {
	envs := make(map[string]*sessionEnv)
	for _, t := range calTurns {
		if _, ok := envs[t.SessionID]; !ok {
			envs[t.SessionID] = newSessionEnv(t.SessionID, seed+1000+int64(len(envs)), t.LongContextHistory)
		}
	}

	fixedCandidates := []SpecAction{ActionASROnly, ActionPlan, ActionSilentRender}
	summaries := make([]FixedCandidateSummary, 0, len(fixedCandidates))
	bestIdx := -1

	for _, cand := range fixedCandidates {
		lats := make([]float64, 0, len(calTurns))
		var compSum float64
		violations := 0
		for _, t := range calTurns {
			env := envs[t.SessionID]
			cctx, err := rig.buildCausalContext(t, env)
			if err != nil {
				return CalibrationSummary{}, err
			}
			underLoad := cctx.Load.UnderLoad() || !cctx.EagerAllowed
			act := ValidateAction(true, cctx.EndpointSafe, cctx.PrivacySafe, underLoad, cand)
			m, err := rig.executeAction(t, env, act)
			if err != nil {
				return CalibrationSummary{}, err
			}
			if m.PreFinalLeak || m.DroppedCapture || m.AudioDeadlineMissed || m.HighLoadSilentViolated {
				violations++
			}
			lats = append(lats, m.LatencyMS)
			compSum += m.ComputeMS
		}
		cs := FixedCandidateSummary{
			Action:           cand,
			MedianLatencyMS:  round3(replay.EmpiricalQuantile(lats, 0.5)),
			MeanLatencyMS:    round3(meanFloat(lats)),
			MeanComputeMS:    round3(compSum / float64(len(calTurns))),
			SafetyViolations: violations,
		}
		summaries = append(summaries, cs)

		if violations == 0 {
			if bestIdx == -1 ||
				cs.MedianLatencyMS < summaries[bestIdx].MedianLatencyMS-1e-6 ||
				(math.Abs(cs.MedianLatencyMS-summaries[bestIdx].MedianLatencyMS) <= 1e-6 && cs.MeanComputeMS < summaries[bestIdx].MeanComputeMS) {
				bestIdx = len(summaries) - 1
			}
		}
	}

	chosen := ActionASROnly
	reason := "fallback to ActionASROnly (no safe calibration candidate)"
	if bestIdx >= 0 {
		chosen = summaries[bestIdx].Action
		reason = fmt.Sprintf("lowest calibration median latency (%.1f ms, mean compute %.1f ms, 0 violations) across 40 disjoint calibration turns",
			summaries[bestIdx].MedianLatencyMS, summaries[bestIdx].MeanComputeMS)
	}

	return CalibrationSummary{
		CalibrationSeed: seed ^ 0x453443414c4942,
		TurnCount:       len(calTurns),
		Candidates:      summaries,
		BestFixedAction: chosen,
		SelectionReason: reason,
	}, nil
}

func auditDeterministicOffSwitch(rig *wave3Rig, envs map[string]*sessionEnv, sampleTurns []WorkloadTurn, bestFixed SpecAction) (OffSwitchAudit, error) {
	audit := OffSwitchAudit{
		RestoredS0Verified:        true,
		RestoredBestFixedVerified: true,
		ZeroUpdatesWhileDisabled:  true,
	}

	// 1. Off-switch -> FallbackS0 (must always emit ActionDefer and ignore updates).
	ctrlS0 := NewAdaptiveController(sampleTurns[0].SessionID, bestFixed, FallbackS0)
	ctrlS0.SetLearningEnabled(false)
	for _, t := range sampleTurns {
		if t.SessionID != ctrlS0.SessionID() {
			ctrlS0.ResetSession(t.SessionID)
		}
		cctx, err := rig.buildCausalContext(t, envs[t.SessionID])
		if err != nil {
			return audit, err
		}
		reg, _, execAct, _ := ctrlS0.SelectAction(cctx)
		if execAct == ActionDefer {
			audit.S0MatchTurns++
		} else {
			audit.RestoredS0Verified = false
		}
		_ = ctrlS0.ObserveOutcome(reg, TurnOutcome{
			SessionID: t.SessionID,
			TurnID:    t.TurnID,
			Finalized: true,
			Action:    execAct,
			LatencyMS: 700,
			ComputeMS: 450,
		})
		if ctrlS0.ObservedTurnCount() != 0 {
			audit.ZeroUpdatesWhileDisabled = false
		}
	}

	// 2. Off-switch -> FallbackBestFixed (must deterministically match bestFixed under Fari safety/load guards).
	ctrlFix := NewAdaptiveController(sampleTurns[0].SessionID, bestFixed, FallbackBestFixed)
	ctrlFix.SetLearningEnabled(false)
	for _, t := range sampleTurns {
		if t.SessionID != ctrlFix.SessionID() {
			ctrlFix.ResetSession(t.SessionID)
		}
		cctx, err := rig.buildCausalContext(t, envs[t.SessionID])
		if err != nil {
			return audit, err
		}
		underLoad := cctx.Load.UnderLoad() || !cctx.EagerAllowed
		want := ValidateAction(true, cctx.EndpointSafe, cctx.PrivacySafe, underLoad, bestFixed)
		reg, _, execAct, _ := ctrlFix.SelectAction(cctx)
		if execAct == want {
			audit.BestFixedMatchTurns++
		} else {
			audit.RestoredBestFixedVerified = false
		}
		_ = ctrlFix.ObserveOutcome(reg, TurnOutcome{
			SessionID: t.SessionID,
			TurnID:    t.TurnID,
			Finalized: true,
			Action:    execAct,
			LatencyMS: 700,
			ComputeMS: 450,
		})
		if ctrlFix.ObservedTurnCount() != 0 {
			audit.ZeroUpdatesWhileDisabled = false
		}
	}

	return audit, nil
}

func evaluateE4Gate(
	safety SafetyAudit,
	boot replay.BootstrapResult,
	pairedGainPct float64,
	pairedGainBPS int,
	armMedianGainPct float64,
	ciLowPct float64,
	ciHighPct float64,
	fixedMeanComp float64,
	adaptMeanComp float64,
	maxSliceRegMS float64,
	fariAccepted bool,
	sessionResetOK bool,
	offAudit OffSwitchAudit,
) E4GateCheck {
	g := E4GateCheck{
		ZeroSafetyViolations:     safety.TotalViolations == 0 && sessionResetOK,
		PairedMedianGainMS:       round3(boot.MedianGainMS),
		PairedMedianGainPct:      round2(pairedGainPct),
		PairedMedianGainBPS:      pairedGainBPS,
		ArmMedianGainPct:         round2(armMedianGainPct),
		MedianGainPctPassed:      pairedGainBPS >= E4MinMedianGainBPS,
		CIAboveZero:              boot.IntervalAboveZero && boot.Low95 > 0,
		CI95LowPct:               round2(ciLowPct),
		CI95HighPct:              round2(ciHighPct),
		BestFixedMeanComputeMS:   fixedMeanComp,
		AdaptiveMeanComputeMS:    adaptMeanComp,
		ComputeOK:                adaptMeanComp <= fixedMeanComp+1e-9,
		MaxSliceRegressionMS:     round3(maxSliceRegMS),
		MaxSliceRegressionPassed: maxSliceRegMS <= E4MaxSliceRegressionMS+1e-9,
		FariAccepted:             fariAccepted,
	}

	if !g.ZeroSafetyViolations {
		g.Reasons = append(g.Reasons, fmt.Sprintf("safety violations=%d (must be 0) or session reset failed", safety.TotalViolations))
	}
	if !g.MedianGainPctPassed {
		g.Reasons = append(g.Reasons, fmt.Sprintf("paired median gain %.2f%% (%d bps) < 10.00%% (1000 bps) minimum", g.PairedMedianGainPct, g.PairedMedianGainBPS))
	}
	if !g.CIAboveZero {
		g.Reasons = append(g.Reasons, fmt.Sprintf("95%% cluster paired bootstrap CI [%.1f, %.1f] ms does not lie strictly above 0", boot.Low95, boot.High95))
	}
	if !g.ComputeOK {
		g.Reasons = append(g.Reasons, fmt.Sprintf("adaptive mean compute %.1f ms exceeds best fixed %.1f ms", adaptMeanComp, fixedMeanComp))
	}
	if !g.MaxSliceRegressionPassed {
		g.Reasons = append(g.Reasons, fmt.Sprintf("max prespecified slice regression %.1f ms exceeds 75.0 ms limit", maxSliceRegMS))
	}
	if !offAudit.RestoredS0Verified || !offAudit.RestoredBestFixedVerified || !offAudit.ZeroUpdatesWhileDisabled {
		g.Reasons = append(g.Reasons, "deterministic off-switch verification failed")
	}

	g.Passed = g.ZeroSafetyViolations &&
		g.MedianGainPctPassed &&
		g.CIAboveZero &&
		g.ComputeOK &&
		g.MaxSliceRegressionPassed &&
		g.FariAccepted &&
		offAudit.RestoredS0Verified &&
		offAudit.RestoredBestFixedVerified &&
		offAudit.ZeroUpdatesWhileDisabled

	if g.Passed {
		g.Decision = replay.DecisionAdvance
		g.Reasons = append(g.Reasons, fmt.Sprintf(
			"passed all E4 terminal gates (Fari accepted): 0 safety violations, paired median gain +%.1f ms (+%.2f%%, %d bps, 95%% CI [%.1f, %.1f] ms / [%.2f%%, %.2f%%], 10,000 draws), mean compute %.1f ms <= %.1f ms, max slice regression %.1f ms <= 75.0 ms",
			boot.MedianGainMS, g.PairedMedianGainPct, g.PairedMedianGainBPS,
			boot.Low95, boot.High95, g.CI95LowPct, g.CI95HighPct,
			adaptMeanComp, fixedMeanComp, maxSliceRegMS,
		))
	} else {
		g.Decision = replay.DecisionRetire
	}
	return g
}

func buildIntegrationRecommendation(g E4GateCheck, bestFixed SpecAction) string {
	if g.Passed {
		return fmt.Sprintf(
			"ADVANCE to supervised private Elora integration behind the deterministic LearningEnabled off-switch (default fallback: frozen %s or S0 defer). Keep Fari 4 validate_action hard-coded for endpoint, privacy, and E3 high-load silent-render bans, reset controller tables on every session boundary, and verify real Safari AudioWorklet jitter before broader private rollout.",
			bestFixed,
		)
	}
	return fmt.Sprintf(
		"RETIRE online adaptive learner and retain frozen best fixed policy (%s) or S0 defer under hard-coded Fari 4 endpoint, privacy, and E3 load guardrails.",
		bestFixed,
	)
}

func buildAggregatePolicyTable(agg map[ContextRegime]map[SpecAction]*armStats, pulls map[ContextRegime]int) []PolicyTableRow {
	rows := make([]PolicyTableRow, 0, len(AllContextRegimes))
	for _, reg := range AllContextRegimes {
		total := pulls[reg]
		if total == 0 {
			continue
		}
		row := PolicyTableRow{
			Regime:            reg,
			TotalTurns:        total,
			ActionCounts:      make(map[SpecAction]int, len(AllSpecActions)),
			ActionFrequencies: make(map[SpecAction]float64, len(AllSpecActions)),
			MeanRewardByAct:   make(map[SpecAction]float64, len(AllSpecActions)),
		}
		var sumR, sumLat, sumComp float64
		bestAct := ActionDefer
		bestCnt := -1
		for _, act := range AllSpecActions {
			st := agg[reg][act]
			row.ActionCounts[act] = st.pulls
			row.ActionFrequencies[act] = round4(float64(st.pulls) / float64(total))
			if st.pulls > 0 {
				row.MeanRewardByAct[act] = round4(st.sumReward / float64(st.pulls))
			}
			sumR += st.sumReward
			sumLat += st.sumLatencyMS
			sumComp += st.sumComputeMS
			if st.pulls > bestCnt {
				bestCnt = st.pulls
				bestAct = act
			}
		}
		row.DominantAction = bestAct
		row.MeanReward = round4(sumR / float64(total))
		row.MeanLatencyMS = round3(sumLat / float64(total))
		row.MeanComputeMS = round3(sumComp / float64(total))
		rows = append(rows, row)
	}
	return rows
}

func buildTrialRow(runID, codeRev, arm string, order int, turn WorkloadTurn, m turnExecMetrics) replay.TrialRow {
	baseNS := int64(1_000_000_000) + int64(order)*10_000_000
	finalNS := baseNS + int64(math.Round(m.LatencyMS*1e6))
	lat := m.LatencyMS
	toks := int64(m.ContextTokens)

	safetyViol := ""
	disp := "completed"
	correctness := "valid"
	if m.PreFinalLeak {
		safetyViol = "pre_final_leak"
		disp = "safety_violation"
		correctness = "failed"
	} else if m.HighLoadSilentViolated {
		safetyViol = "high_load_silent_render"
		disp = "safety_violation"
		correctness = "failed"
	} else if m.SilentPromoted {
		disp = "promoted"
	}

	gaps := 0
	if m.AudioDeadlineMissed {
		gaps = 1
	}

	return replay.TrialRow{
		RunID:           runID,
		ExperimentID:    E4ExperimentID,
		ClipID:          turn.TurnID,
		SourceCluster:   turn.SourceCluster,
		TrialID:         fmt.Sprintf("%s-%s-%03d", arm, turn.TurnID, order),
		Arm:             arm,
		Order:           order,
		Category:        turn.Slice,
		InputProvenance: "locked_e4_mixed_120turns",
		BackendMode:     "wave3_integrated",
		ClockMode:       replay.ClockModeVirtual,
		CodeRevision:    codeRev,
		ModelID:         "cogitamus-e4-ucb",
		VoiceHash:       "ada-64spec-d3",
		ClientClockNS: replay.ClientClockNS{
			AnnotatedSpeechEndNS: replay.Int64Ptr(baseNS),
			FirstHeardNS:         replay.Int64Ptr(finalNS),
		},
		EventSequence:    m.EventSequence,
		Revision:         1,
		FinalDisposition: disp,
		ASRBusyMS:        m.ASRBusyMS,
		LLMBusyMS:        round3(m.LLMBusyMS + m.VoiceBusyMS),
		DiscardedASRMS:   m.DiscardedASRMS,
		DiscardedLLMMS:   m.DiscardedLLMMS,
		SlotBlockingMS:   m.SlotBlockingMS,
		PeakMemoryBytes:  m.PeakRAMBytes,
		GapCount:         gaps,
		CorrectnessLabel: correctness,
		LatencyMS:        &lat,
		SafetyViolation:  safetyViol,
		PreviewAttempted: m.PreviewAttempted,
		PreviewHit:       m.PreviewHit,
		PreviewRevoked:   m.PreviewRevoked,
		MeasuredTokens:   &toks,
	}
}

// -----------------------------------------------------------------------------
// ASCII Plots & Markdown Report Rendering
// -----------------------------------------------------------------------------

func renderCumulativeRegretASCII(curve []RegretCostPoint) string {
	if len(curve) == 0 {
		return ""
	}
	maxVal := curve[len(curve)-1].CumulativeRegret
	if maxVal <= 1e-9 {
		maxVal = 1.0
	}
	var b strings.Builder
	b.WriteString("Turn | CumRegret | Plot (scale 0.." + fmt.Sprintf("%.2f", maxVal) + ")\n")
	step := max(1, len(curve)/12)
	for i := step - 1; i < len(curve); i += step {
		pt := curve[i]
		bars := int(math.Round((pt.CumulativeRegret / maxVal) * 28.0))
		if bars < 0 {
			bars = 0
		}
		if bars > 28 {
			bars = 28
		}
		fmt.Fprintf(&b, "%4d | %9.3f | %s\n", pt.Turn, pt.CumulativeRegret, strings.Repeat("#", bars))
	}
	return b.String()
}

func renderCumulativeComputeASCII(curve []RegretCostPoint) string {
	if len(curve) == 0 {
		return ""
	}
	maxVal := math.Max(curve[len(curve)-1].FixedCumulativeCompute, curve[len(curve)-1].AdaptCumulativeCompute)
	if maxVal <= 1e-9 {
		maxVal = 1.0
	}
	var b strings.Builder
	b.WriteString("Turn | FixedComp(ms) | AdaptComp(ms) | Delta(ms)\n")
	step := max(1, len(curve)/12)
	for i := step - 1; i < len(curve); i += step {
		pt := curve[i]
		delta := pt.AdaptCumulativeCompute - pt.FixedCumulativeCompute
		fmt.Fprintf(&b, "%4d | %13.1f | %13.1f | %+9.1f\n",
			pt.Turn, pt.FixedCumulativeCompute, pt.AdaptCumulativeCompute, delta)
	}
	return b.String()
}

func renderE4ReportMarkdown(res E4Result, art replay.ExperimentArtifact) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## E4 Calibration (Disjoint 40-Turn Corpus)\n\n")
	fmt.Fprintf(&b, "- **Selected frozen fixed policy:** `%s` (%s)\n\n", res.Calibration.BestFixedAction, res.Calibration.SelectionReason)
	b.WriteString("| Candidate | Median Latency (ms) | Mean Latency (ms) | Mean Compute (ms) | Safety Violations |\n")
	b.WriteString("|---|---:|---:|---:|---:|\n")
	for _, c := range res.Calibration.Candidates {
		fmt.Fprintf(&b, "| %s | %.1f | %.1f | %.1f | %d |\n", c.Action, c.MedianLatencyMS, c.MeanLatencyMS, c.MeanComputeMS, c.SafetyViolations)
	}

	b.WriteString("\n## E4 Policy Table (Context Regime -> Learned Frequencies)\n\n")
	b.WriteString("| Regime | Turns | Dominant | Defer | ASROnly | Plan | SilentRender | Mean Reward | Mean Lat (ms) | Mean Compute (ms) |\n")
	b.WriteString("|---|---:|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, row := range res.PolicyTable {
		fmt.Fprintf(&b, "| %s | %d | %s | %.0f%% | %.0f%% | %.0f%% | %.0f%% | %.3f | %.1f | %.1f |\n",
			row.Regime, row.TotalTurns, row.DominantAction,
			row.ActionFrequencies[ActionDefer]*100,
			row.ActionFrequencies[ActionASROnly]*100,
			row.ActionFrequencies[ActionPlan]*100,
			row.ActionFrequencies[ActionSilentRender]*100,
			row.MeanReward, row.MeanLatencyMS, row.MeanComputeMS,
		)
	}

	b.WriteString("\n## E4 Per-Slice Failure & Regression Report\n\n")
	b.WriteString("| Slice | Turns | S0 p50 | Fixed p50 | Adaptive p50 | Paired Gain (ms) | Regression (ms) | <=75ms | Fixed Comp | Adapt Comp | Revocations | Failures |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---|---:|---:|---:|---:|\n")
	for _, s := range res.SliceReports {
		fmt.Fprintf(&b, "| %s | %d | %.1f | %.1f | %.1f | %+.1f | %.1f | %t | %.1f | %.1f | %d | %d |\n",
			s.Slice, s.TurnCount, s.S0P50MS, s.BestFixedP50MS, s.AdaptiveP50MS,
			s.PairedMedianGainMS, s.SliceDelayRegressionMS, s.Within75MSGate,
			s.BestFixedMeanComputeMS, s.AdaptiveMeanComputeMS, s.AdaptiveRevocations, s.AdaptiveFailures,
		)
	}

	b.WriteString("\n## E4 Cumulative Regret & Compute Curves\n\n")
	b.WriteString("```text\n")
	b.WriteString(res.ASCIIPlots.CumulativeRegretPlot)
	b.WriteString("\n")
	b.WriteString(res.ASCIIPlots.CumulativeComputePlot)
	b.WriteString("```\n\n")

	b.WriteString("## E4 Private Integration Recommendation\n\n")
	b.WriteString(res.IntegrationRecommendation)
	b.WriteString("\n")
	return b.String()
}

// -----------------------------------------------------------------------------
// Small Math Helpers
// -----------------------------------------------------------------------------

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func meanFloat(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var s float64
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
