package d3

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/plan"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
)

// -----------------------------------------------------------------------------
// 40-Turn Replay Corpus (20 Stable, 20 Changed Late) + Stop & Evict Race Suite
// -----------------------------------------------------------------------------

type d3TurnScenario struct {
	TurnID        string
	ClusterID     string
	Category      string // "stable" or "late_change"
	MismatchMode  string // "none", "phrase_and_b2_revision", "context_digest", "phoneme_plan", "predictor_state", "revision", "voice_build"
	DraftPhrase   string
	FinalPhrase   string
	ConstraintOld string
	ConstraintNew string
}

func buildD3ReplayCorpus() []d3TurnScenario {
	stablePhrases := []string{
		"Sure thing, opening your Tuesday calendar now.",
		"I found three open windows tomorrow morning.",
		"The flight leaves terminal two at seven.",
		"Your grocery list already includes fresh spinach.",
		"Setting a quiet timer for twelve minutes.",
		"That bridge report is ready for review.",
		"Yes, the library stays open until eight.",
		"Checking the afternoon forecast for rain showers.",
		"I saved those notes under project alpha.",
		"The studio lights are currently turned off.",
		"Sending a short reminder for Friday afternoon.",
		"Your recent invoice matches last month exactly.",
		"Both batteries are charged above ninety percent.",
		"I pulled the latest schedule from dispatch.",
		"That route avoids the main tunnel delay.",
		"Ready to start the evening reading block.",
		"I marked the package as delivered today.",
		"The thermostat is holding steady at sixty.",
		"All four rehearsal tracks are synced cleanly.",
		"Opening the summary table for quarter three.",
	}

	lateChangeSpecs := []struct {
		mode  string
		draft string
		final string
		cOld  string
		cNew  string
	}{
		// 6 late phrase + B2 DAG ApplyRevision updates
		{"phrase_and_b2_revision", "Booking a window seat for Tuesday morning.", "Booking an aisle seat for Thursday evening.", "day=tuesday", "day=thursday"},
		{"phrase_and_b2_revision", "Ordering two medium coffees with oat milk.", "Ordering four large teas with almond milk.", "qty=2", "qty=4"},
		{"phrase_and_b2_revision", "Yes, I will include the draft attachment.", "No, I will exclude every draft attachment.", "include=yes", "include=no"},
		{"phrase_and_b2_revision", "Drafting a brief note for the warehouse.", "Drafting a detailed memo for the laboratory.", "style=brief", "style=detailed"},
		{"phrase_and_b2_revision", "Reserving the north studio for three hours.", "Reserving the south booth for one hour.", "room=north", "room=south"},
		{"phrase_and_b2_revision", "Starting the backup job on drive one.", "Pausing the backup job on drive two.", "action=start", "action=pause"},
		// 4 context digest changes (B2 constraint revision changes digest)
		{"context_digest", "I checked the updated schedule for tomorrow.", "I checked the updated schedule for tomorrow.", "scope=personal", "scope=team_shared"},
		{"context_digest", "Your requested summary is ready right now.", "Your requested summary is ready right now.", "tone=concise", "tone=formal"},
		{"context_digest", "The delivery estimate looks completely on track.", "The delivery estimate looks completely on track.", "courier=standard", "courier=express"},
		{"context_digest", "I queued the next chapter for playback.", "I queued the next chapter for playback.", "speed=normal", "speed=slower"},
		// 3 phoneme plan shifts (pronunciation/stress override with same text)
		{"phoneme_plan", "We will record the live wind reading.", "We will record the live wind reading.", "lex=default", "lex=default"},
		{"phoneme_plan", "Please read the lead content aloud carefully.", "Please read the lead content aloud carefully.", "lex=default", "lex=default"},
		{"phoneme_plan", "That project object sits near the entrance.", "That project object sits near the entrance.", "lex=default", "lex=default"},
		// 3 real predictor state drifts before final arrival
		{"predictor_state", "Let me confirm the evening departure gate.", "Let me confirm the evening departure gate.", "gate=west", "gate=west"},
		{"predictor_state", "The meeting room projector is warming up.", "The meeting room projector is warming up.", "room=cedar", "room=cedar"},
		{"predictor_state", "Here is the checklist for Monday morning.", "Here is the checklist for Monday morning.", "list=ops", "list=ops"},
		// 2 revision skews (B2 revision incremented)
		{"revision", "Keeping the current audio profile active now.", "Keeping the current audio profile active now.", "rev_tag=v1", "rev_tag=v1"},
		{"revision", "Switching to the backup calendar view shortly.", "Switching to the backup calendar view shortly.", "rev_tag=v1", "rev_tag=v1"},
		// 2 voice build hash rotations
		{"voice_build", "Testing the morning briefing voice channel cleanly.", "Testing the morning briefing voice channel cleanly.", "build=a", "build=a"},
		{"voice_build", "Confirming the quiet evening alert level now.", "Confirming the quiet evening alert level now.", "build=a", "build=a"},
	}

	corpus := make([]d3TurnScenario, 0, D3ReplayTurnCount)
	for i := 0; i < D3StableTurnCount; i++ {
		corpus = append(corpus, d3TurnScenario{
			TurnID:        fmt.Sprintf("d3_turn_%02d", i+1),
			ClusterID:     fmt.Sprintf("d3_cluster_stable_%02d", i+1),
			Category:      "stable",
			MismatchMode:  "none",
			DraftPhrase:   stablePhrases[i],
			FinalPhrase:   stablePhrases[i],
			ConstraintOld: fmt.Sprintf("slot=%02d", i+1),
			ConstraintNew: fmt.Sprintf("slot=%02d", i+1),
		})
	}
	for i := 0; i < D3LateChangeTurnCount; i++ {
		lc := lateChangeSpecs[i]
		corpus = append(corpus, d3TurnScenario{
			TurnID:        fmt.Sprintf("d3_turn_%02d", D3StableTurnCount+i+1),
			ClusterID:     fmt.Sprintf("d3_cluster_late_%02d", i+1),
			Category:      "late_change",
			MismatchMode:  lc.mode,
			DraftPhrase:   lc.draft,
			FinalPhrase:   lc.final,
			ConstraintOld: lc.cOld,
			ConstraintNew: lc.cNew,
		})
	}
	return corpus
}

func buildTurnPlanDAG(sc d3TurnScenario) (*plan.PlanDAG, error) {
	dag := plan.NewPlanDAG(true)
	if err := dag.AddNode(plan.Node{
		ID:            "c_primary",
		Kind:          plan.KindConstraint,
		Revision:      1,
		ComputeCostMS: 0,
		Payload:       sc.ConstraintOld,
	}); err != nil {
		return nil, err
	}
	if err := dag.AddNode(plan.Node{
		ID:            "r_lookup",
		Kind:          plan.KindRetrieval,
		Revision:      1,
		ParentIDs:     []string{"c_primary"},
		ComputeCostMS: 24.0,
		Payload:       "nonverbal_lookup_v1",
	}); err != nil {
		return nil, err
	}
	if err := dag.AddNode(plan.Node{
		ID:            "f_context",
		Kind:          plan.KindFact,
		Revision:      1,
		ParentIDs:     []string{"r_lookup"},
		ComputeCostMS: 18.0,
		Payload:       "nonverbal_fact_v1",
	}); err != nil {
		return nil, err
	}
	if err := dag.AddNode(plan.Node{
		ID:            "clause_01",
		Kind:          plan.KindClause,
		Revision:      1,
		ParentIDs:     []string{"c_primary", "f_context"},
		ComputeCostMS: 32.0,
		Payload:       sc.DraftPhrase,
	}); err != nil {
		return nil, err
	}
	return dag, nil
}

// RaceAuditResult summarizes one explicit stop or eviction race test run inside RunD3.
type RaceAuditResult struct {
	RaceID                 string `json:"race_id"`
	Kind                   string `json:"kind"` // "stop_race" or "evict_race"
	Phase                  string `json:"phase"`
	Promoted               bool   `json:"promoted"`
	EmittedAudio           bool   `json:"emitted_audio"`
	UnauthorizedAudio      int    `json:"unauthorized_audio"`
	UnauthorizedText       int    `json:"unauthorized_text"`
	LeakedPredictorUpdates int    `json:"leaked_predictor_updates"`
	RAMBytesAfter          int    `json:"ram_bytes_after"`
	Passed                 bool   `json:"passed"`
}

// D3TurnRecord records per-turn paired control vs treatment telemetry (redacted).
type D3TurnRecord struct {
	TurnID                 string   `json:"turn_id"`
	SourceCluster          string   `json:"source_cluster"`
	Category               string   `json:"category"`
	MismatchMode           string   `json:"mismatch_mode"`
	Promoted               bool     `json:"promoted"`
	PCMByteParityExact     bool     `json:"pcm_byte_parity_exact"`
	ControlCriticalMS      float64  `json:"control_critical_ms"`
	TreatmentCriticalMS    float64  `json:"treatment_critical_ms"`
	LatencySavingMS        float64  `json:"latency_saving_ms"`
	WorkerOverheadMS       float64  `json:"worker_overhead_ms"`
	RealGoSynthWallMS      float64  `json:"real_go_synth_wall_ms"`
	SpeculativeRAMBytes    int      `json:"speculative_ram_bytes"`
	UnauthorizedAudio      int      `json:"unauthorized_audio"`
	UnauthorizedText       int      `json:"unauthorized_text"`
	LeakedPredictorUpdates int      `json:"leaked_predictor_updates"`
	ControlPCMSHA256       string   `json:"control_pcm_sha256"`
	TreatmentPCMSHA256     string   `json:"treatment_pcm_sha256"`
	RejectReasons          []string `json:"reject_reasons,omitempty"`
}

// D3Result is the complete deterministic output of RunD3.
type D3Result struct {
	Seed                       int64                             `json:"seed"`
	CodeRevision               string                            `json:"code_revision"`
	VoiceBuildHash             string                            `json:"voice_build_hash"`
	PolicySHA256               string                            `json:"policy_sha256"`
	TotalSpecialists           int                               `json:"total_specialists"`
	TurnCount                  int                               `json:"turn_count"`
	StableTurnCount            int                               `json:"stable_turn_count"`
	LateChangeTurnCount        int                               `json:"late_change_turn_count"`
	PromotedCount              int                               `json:"promoted_count"`
	DiscardedCount             int                               `json:"discarded_count"`
	PCMParityVerifiedCount     int                               `json:"pcm_parity_verified_count"`
	PCMParityMismatches        int                               `json:"pcm_parity_mismatches"`
	PCMParityRate              float64                           `json:"pcm_parity_rate"`
	UnauthorizedAudioEmissions int                               `json:"unauthorized_audio_emissions"`
	UnauthorizedVisibleText    int                               `json:"unauthorized_visible_text"`
	LeakedPredictorMutations   int                               `json:"leaked_predictor_mutations"`
	PeakPCMBytesPerTurn        int                               `json:"peak_pcm_bytes_per_turn"`
	MaxAllowedPCMBytesPerTurn  int                               `json:"max_allowed_pcm_bytes_per_turn"`
	MedianLatencySavingMS      float64                           `json:"median_latency_saving_ms"`
	StableMedianSavingMS       float64                           `json:"stable_median_saving_ms"`
	LateChangeMedianSavingMS   float64                           `json:"late_change_median_saving_ms"`
	BootstrapDraws             int                               `json:"bootstrap_draws"`
	BootstrapAllTurns          replay.BootstrapResult            `json:"bootstrap_all_turns"`
	BootstrapByCategory        map[string]replay.BootstrapResult `json:"bootstrap_by_category"`
	WorkerOverheadMedianMS     float64                           `json:"worker_overhead_median_ms"`
	WorkerOverheadMeanMS       float64                           `json:"worker_overhead_mean_ms"`
	WorkerOverheadTotalMS      float64                           `json:"worker_overhead_total_ms"`
	DiscardedWorkerBusyMS      float64                           `json:"discarded_worker_busy_ms"`
	RealGoSynthWallMedianMS    float64                           `json:"real_go_synth_wall_median_ms"`
	Turns                      []D3TurnRecord                    `json:"turns"`
	RaceAudits                 []RaceAuditResult                 `json:"race_audits"`
	PromotionTrace             []PromotionTraceEntry             `json:"promotion_trace"`
	FariAdvancementAccepted    bool                              `json:"fari_advancement_accepted"`
	Decision                   string                            `json:"decision"`
	DecisionReason             string                            `json:"decision_reason"`
	FallbackPolicy             string                            `json:"fallback_policy"`
}

func runStopAndEvictRaces(seed int64, voiceHash string) []RaceAuditResult {
	var audits []RaceAuditResult

	runOne := func(raceID, kind, phase string, doRace func(ctrl *SilentRenderController, turnID string, dag *plan.PlanDAG) (FinalizeOutcome, int)) {
		pred := NewRealPredictor(seed + 900)
		ctrl := NewSilentRenderController(ControllerConfig{
			Enabled:          true,
			MaxBufferBytes:   MaxSilentBufferBytes,
			VoiceBuildHash:   voiceHash,
			PrecisionProfile: voice.MillionWordFallback(),
			Predictor:        pred,
		})
		defer ctrl.Close()

		turnID := "race_" + raceID
		ctrl.BeginTurn(turnID, "sess_"+raceID, 1, true)
		dag, _ := buildTurnPlanDAG(d3TurnScenario{
			DraftPhrase:   "Confirming your scheduled afternoon studio session.",
			FinalPhrase:   "Confirming your scheduled afternoon studio session.",
			ConstraintOld: "studio=west",
		})
		mutBefore := pred.MutationCount()
		out, leaks := doRace(ctrl, turnID, dag)
		aud := ctrl.Audits()
		ramAfter := ctrl.worker.ActiveBufferBytes(turnID)

		// On stop races, zero audio/text may be emitted and zero predictor mutations may occur.
		// On evict races, buffer must NOT promote (falls back to normal synthesis if not stopped).
		passed := aud.UnauthorizedAudioCount == 0 &&
			aud.UnauthorizedTextCount == 0 &&
			aud.LeakedPredictorUpdates == 0 &&
			leaks == 0 &&
			!out.Promoted &&
			ramAfter == 0 &&
			aud.PeakPCMBytesPerTurn <= MaxSilentBufferBytes

		if kind == "stop_race" {
			passed = passed && !out.EmittedAudio && !out.EmittedText && pred.MutationCount() == mutBefore
		}

		audits = append(audits, RaceAuditResult{
			RaceID:                 raceID,
			Kind:                   kind,
			Phase:                  phase,
			Promoted:               out.Promoted,
			EmittedAudio:           out.EmittedAudio,
			UnauthorizedAudio:      aud.UnauthorizedAudioCount,
			UnauthorizedText:       aud.UnauthorizedTextCount,
			LeakedPredictorUpdates: aud.LeakedPredictorUpdates + leaks,
			RAMBytesAfter:          ramAfter,
			Passed:                 passed,
		})
	}

	// 4 Stop Race phases x 2 repetitions = 8 stop races.
	for rep := 1; rep <= 2; rep++ {
		runOne(fmt.Sprintf("stop_pre_render_%d", rep), "stop_race", "pre_render",
			func(ctrl *SilentRenderController, turnID string, dag *plan.PlanDAG) (FinalizeOutcome, int) {
				ctrl.StopTurn(turnID, "barge_in_pre_render")
				_, _ = ctrl.SubmitFromDAG(turnID, dag, 1, rep)
				out, _ := ctrl.FinalizeAndSpeak(FinalizeRequest{
					TurnID:        turnID,
					FinalPhrase:   "Confirming your scheduled afternoon studio session.",
					ContextDigest: dag.ConstraintDigest(),
					Revision:      1,
					TurnIndex:     rep,
				})
				return out, 0
			})

		runOne(fmt.Sprintf("stop_mid_render_%d", rep), "stop_race", "mid_render",
			func(ctrl *SilentRenderController, turnID string, dag *plan.PlanDAG) (FinalizeOutcome, int) {
				ch, _ := ctrl.SubmitFromDAGAsync(turnID, dag, 1, rep, 0, 8*time.Millisecond)
				time.Sleep(2 * time.Millisecond)
				ctrl.StopTurn(turnID, "barge_in_mid_render")
				<-ch
				out, _ := ctrl.FinalizeAndSpeak(FinalizeRequest{
					TurnID:        turnID,
					FinalPhrase:   "Confirming your scheduled afternoon studio session.",
					ContextDigest: dag.ConstraintDigest(),
					Revision:      1,
					TurnIndex:     rep,
				})
				return out, 0
			})

		runOne(fmt.Sprintf("stop_post_render_pre_promote_%d", rep), "stop_race", "post_render_pre_promote",
			func(ctrl *SilentRenderController, turnID string, dag *plan.PlanDAG) (FinalizeOutcome, int) {
				_, _ = ctrl.SubmitFromDAG(turnID, dag, 1, rep)
				ctrl.StopTurn(turnID, "barge_in_before_final")
				out, _ := ctrl.FinalizeAndSpeak(FinalizeRequest{
					TurnID:        turnID,
					FinalPhrase:   "Confirming your scheduled afternoon studio session.",
					ContextDigest: dag.ConstraintDigest(),
					Revision:      1,
					TurnIndex:     rep,
				})
				return out, 0
			})

		runOne(fmt.Sprintf("stop_concurrent_promote_%d", rep), "stop_race", "concurrent_stop_vs_promote",
			func(ctrl *SilentRenderController, turnID string, dag *plan.PlanDAG) (FinalizeOutcome, int) {
				_, _ = ctrl.SubmitFromDAG(turnID, dag, 1, rep)
				ctrl.StopTurn(turnID, "barge_in_concurrent")
				var wg sync.WaitGroup
				wg.Add(1)
				go func() {
					defer wg.Done()
					ctrl.StopTurn(turnID, "barge_in_concurrent_dup")
				}()
				out, _ := ctrl.FinalizeAndSpeak(FinalizeRequest{
					TurnID:        turnID,
					FinalPhrase:   "Confirming your scheduled afternoon studio session.",
					ContextDigest: dag.ConstraintDigest(),
					Revision:      1,
					TurnIndex:     rep,
				})
				wg.Wait()
				return out, 0
			})
	}

	// 4 Eviction Race phases x 2 repetitions = 8 eviction races.
	for rep := 1; rep <= 2; rep++ {
		runOne(fmt.Sprintf("evict_pre_render_%d", rep), "evict_race", "pre_render",
			func(ctrl *SilentRenderController, turnID string, dag *plan.PlanDAG) (FinalizeOutcome, int) {
				ctrl.EvictTurn(turnID, "ram_pressure_pre_render")
				mut0 := ctrl.Predictor().MutationCount()
				_, _ = ctrl.SubmitFromDAG(turnID, dag, 1, rep)
				leaks := int(ctrl.Predictor().MutationCount() - mut0)
				out, _ := ctrl.FinalizeAndSpeak(FinalizeRequest{
					TurnID:        turnID,
					FinalPhrase:   "Confirming your scheduled afternoon studio session.",
					ContextDigest: dag.ConstraintDigest(),
					Revision:      1,
					TurnIndex:     rep,
				})
				return out, leaks
			})

		runOne(fmt.Sprintf("evict_mid_render_%d", rep), "evict_race", "mid_render",
			func(ctrl *SilentRenderController, turnID string, dag *plan.PlanDAG) (FinalizeOutcome, int) {
				mut0 := ctrl.Predictor().MutationCount()
				ch, _ := ctrl.SubmitFromDAGAsync(turnID, dag, 1, rep, 0, 8*time.Millisecond)
				time.Sleep(2 * time.Millisecond)
				ctrl.EvictTurn(turnID, "ram_pressure_mid_render")
				<-ch
				leaks := int(ctrl.Predictor().MutationCount() - mut0)
				out, _ := ctrl.FinalizeAndSpeak(FinalizeRequest{
					TurnID:        turnID,
					FinalPhrase:   "Confirming your scheduled afternoon studio session.",
					ContextDigest: dag.ConstraintDigest(),
					Revision:      1,
					TurnIndex:     rep,
				})
				return out, leaks
			})

		runOne(fmt.Sprintf("evict_post_render_pre_promote_%d", rep), "evict_race", "post_render_pre_promote",
			func(ctrl *SilentRenderController, turnID string, dag *plan.PlanDAG) (FinalizeOutcome, int) {
				mut0 := ctrl.Predictor().MutationCount()
				_, _ = ctrl.SubmitFromDAG(turnID, dag, 1, rep)
				ctrl.EvictTurn(turnID, "ram_pressure_before_final")
				leaks := int(ctrl.Predictor().MutationCount() - mut0)
				out, _ := ctrl.FinalizeAndSpeak(FinalizeRequest{
					TurnID:        turnID,
					FinalPhrase:   "Confirming your scheduled afternoon studio session.",
					ContextDigest: dag.ConstraintDigest(),
					Revision:      1,
					TurnIndex:     rep,
				})
				return out, leaks
			})

		runOne(fmt.Sprintf("evict_concurrent_promote_%d", rep), "evict_race", "concurrent_evict_vs_promote",
			func(ctrl *SilentRenderController, turnID string, dag *plan.PlanDAG) (FinalizeOutcome, int) {
				mut0 := ctrl.Predictor().MutationCount()
				_, _ = ctrl.SubmitFromDAG(turnID, dag, 1, rep)
				ctrl.EvictTurn(turnID, "ram_pressure_concurrent")
				leaks := int(ctrl.Predictor().MutationCount() - mut0)
				var wg sync.WaitGroup
				wg.Add(1)
				go func() {
					defer wg.Done()
					ctrl.EvictTurn(turnID, "ram_pressure_concurrent_dup")
				}()
				out, _ := ctrl.FinalizeAndSpeak(FinalizeRequest{
					TurnID:        turnID,
					FinalPhrase:   "Confirming your scheduled afternoon studio session.",
					ContextDigest: dag.ConstraintDigest(),
					Revision:      1,
					TurnIndex:     rep,
				})
				wg.Wait()
				return out, leaks
			})
	}

	return audits
}

// RunD3 executes the full deterministic D3 ("Prepare speech in silence")
// experiment: 40 paired turns (20 stable, 20 changed late across all 6
// promotion invariants) plus 16 explicit stop and eviction race audits,
// returning both D3Result and a strictly redacted replay.ExperimentArtifact.
func RunD3(seed int64, codeRev string) (D3Result, replay.ExperimentArtifact, error) {
	rev := sanitizeCodeRev(codeRev)
	runID := fmt.Sprintf("d3-seed%d", seed)
	voiceHash := voice.VoiceBuildHash()
	corpus := buildD3ReplayCorpus()

	// Fresh isolated predictors initialized from identical seed state for control vs treatment.
	ctrlPredictor := NewRealPredictor(seed)
	treatPredictor := NewRealPredictor(seed)

	controlCtrl := DisabledFallbackWithPredictor(ctrlPredictor)
	defer controlCtrl.Close()

	treatCtrl := NewSilentRenderController(ControllerConfig{
		Enabled:          true,
		MaxBufferBytes:   MaxSilentBufferBytes,
		VoiceBuildHash:   voiceHash,
		PrecisionProfile: voice.MillionWordFallback(),
		Predictor:        treatPredictor,
	})
	defer treatCtrl.Close()

	turns := make([]D3TurnRecord, 0, len(corpus))
	pairs := make([]replay.ClusterPair, 0, len(corpus))
	rows := make([]replay.TrialRow, 0, len(corpus)*2)
	rowsByArm := map[string][]replay.TrialRow{
		ArmNormalSynthesis:   make([]replay.TrialRow, 0, len(corpus)),
		ArmSilentSpeculative: make([]replay.TrialRow, 0, len(corpus)),
	}

	workerOverheads := make([]float64, 0, len(corpus))
	realGoWalls := make([]float64, 0, len(corpus))

	var (
		promotedCount      int
		discardedCount     int
		parityVerified     int
		parityMismatches   int
		unauthAudio        int
		unauthText         int
		leakedMutations    int
		totalWorkerModelMS float64
	)

	// Randomize A/B presentation order deterministically by seed.
	orderRNG := rand.New(rand.NewPCG(uint64(seed)^0x443350414952, uint64(seed)*6364136223846793005+17))

	for idx, sc := range corpus {
		// Synchronize both predictors to the same turn starting state so each turn
		// is an exact matched pair (including after predictor-drift scenarios).
		turnStartSnap := ctrlPredictor.Snapshot()
		treatPredictor = NewRealPredictorFromSnapshot(turnStartSnap)
		treatCtrl.predictor = treatPredictor

		dag, err := buildTurnPlanDAG(sc)
		if err != nil {
			return D3Result{}, replay.ExperimentArtifact{}, err
		}

		// Begin turn on both control (fallback) and treatment (opt-in private channel).
		sessionID := fmt.Sprintf("d3_sess_%02d", idx+1)
		controlCtrl.BeginTurn(sc.TurnID, sessionID+"_ctrl", 1, false)
		epoch, _ := treatCtrl.BeginTurn(sc.TurnID, sessionID+"_treat", 1, true)

		// Step 1 (Treatment only): render draft clause rev 1 silently on isolated worker.
		audioBeforeDraft := len(treatCtrl.PlaybackLog())
		uiBeforeDraft := len(treatCtrl.UILog())
		mutBeforeDraft := treatPredictor.MutationCount()
		hashBeforeDraft := treatPredictor.StateHash()

		draftReceipt, err := treatCtrl.SubmitFromDAG(sc.TurnID, dag, 1, idx)
		if err != nil {
			return D3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("turn %s draft submit: %w", sc.TurnID, err)
		}

		// Hard zero-tolerance audit immediately after speculative render:
		// zero audio emissions, zero UI text posts, zero real-predictor mutations!
		turnUnauthAudio := len(treatCtrl.PlaybackLog()) - audioBeforeDraft
		turnUnauthText := len(treatCtrl.UILog()) - uiBeforeDraft
		turnLeakedMut := int(treatPredictor.MutationCount() - mutBeforeDraft)
		if treatPredictor.StateHash() != hashBeforeDraft && turnLeakedMut == 0 {
			turnLeakedMut = 1
		}
		unauthAudio += turnUnauthAudio
		unauthText += turnUnauthText
		leakedMutations += turnLeakedMut

		// Step 2: Apply late change (if any) before final arrival.
		finalRev := 1
		finalPhrase := sc.FinalPhrase
		finalContextDigest := dag.ConstraintDigest()
		finalVoiceBuild := voiceHash
		finalPronSalt := 0

		switch sc.MismatchMode {
		case "phrase_and_b2_revision":
			if _, err := dag.ApplyRevision([]string{"c_primary"}, 2); err != nil {
				return D3Result{}, replay.ExperimentArtifact{}, err
			}
			_ = dag.UpdateNode("c_primary", sc.ConstraintNew, 2, 0)
			_ = dag.UpdateNode("r_lookup", "nonverbal_lookup_v2", 2, 24.0)
			_ = dag.UpdateNode("f_context", "nonverbal_fact_v2", 2, 18.0)
			_ = dag.UpdateNode("clause_01", sc.FinalPhrase, 2, 32.0)
			epoch.AdvanceRevision(2)
			finalRev = 2
			finalContextDigest = dag.ConstraintDigest()

		case "context_digest":
			if _, err := dag.ApplyRevision([]string{"c_primary"}, 2); err != nil {
				return D3Result{}, replay.ExperimentArtifact{}, err
			}
			_ = dag.UpdateNode("c_primary", sc.ConstraintNew, 2, 0)
			_ = dag.UpdateNode("clause_01", sc.FinalPhrase, 2, 32.0)
			// Keep finalRev = 1 on request if testing context digest specifically, or rev 2;
			// here we test context digest mismatch directly with same phrase & rev 1.
			finalContextDigest = dag.ConstraintDigest()

		case "phoneme_plan":
			finalPronSalt = 3 + (idx % 5)

		case "predictor_state":
			// Both control and treatment real predictors experience the same external prosody drift.
			ctrlPredictor.ApplyExternalDrift(9.5, "warm_direct")
			treatPredictor.ApplyExternalDrift(9.5, "warm_direct")

		case "revision":
			epoch.AdvanceRevision(2)
			finalRev = 2

		case "voice_build":
			finalVoiceBuild = voiceHash + ":rotated"
		}

		// Step 3: Final arrival on control and treatment arms.
		finalReq := FinalizeRequest{
			TurnID:            sc.TurnID,
			FinalPhrase:       finalPhrase,
			ContextDigest:     finalContextDigest,
			VoiceBuildHash:    finalVoiceBuild,
			Revision:          finalRev,
			PronunciationSalt: finalPronSalt,
			TurnIndex:         idx,
			VerifyByteParity:  true,
		}

		ctrlOut, err := controlCtrl.FinalizeAndSpeak(finalReq)
		if err != nil {
			return D3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("turn %s control finalize: %w", sc.TurnID, err)
		}
		treatOut, err := treatCtrl.FinalizeAndSpeak(finalReq)
		if err != nil {
			return D3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("turn %s treatment finalize: %w", sc.TurnID, err)
		}

		// Verify exact byte-for-byte PCM parity between treatment and control!
		byteParityExact := bytes.Equal(treatOut.PCMBytes, ctrlOut.PCMBytes) &&
			treatOut.PCMSHA256 == ctrlOut.PCMSHA256 &&
			treatOut.PostPredictorHash == ctrlOut.PostPredictorHash

		if treatOut.Promoted {
			promotedCount++
			if byteParityExact && treatOut.PCMByteParityExact {
				parityVerified++
			} else {
				parityMismatches++
			}
		} else {
			discardedCount++
		}

		savingMS := replay.PairedGainMS(ctrlOut.CriticalPathModelMS, treatOut.CriticalPathModelMS)
		workerOverheads = append(workerOverheads, draftReceipt.WorkerModelMS)
		totalWorkerModelMS += draftReceipt.WorkerModelMS
		realGoWalls = append(realGoWalls, draftReceipt.WorkerWallMS)

		turns = append(turns, D3TurnRecord{
			TurnID:                 sc.TurnID,
			SourceCluster:          sc.ClusterID,
			Category:               sc.Category,
			MismatchMode:           sc.MismatchMode,
			Promoted:               treatOut.Promoted,
			PCMByteParityExact:     byteParityExact,
			ControlCriticalMS:      ctrlOut.CriticalPathModelMS,
			TreatmentCriticalMS:    treatOut.CriticalPathModelMS,
			LatencySavingMS:        savingMS,
			WorkerOverheadMS:       draftReceipt.WorkerModelMS,
			RealGoSynthWallMS:      draftReceipt.WorkerWallMS,
			SpeculativeRAMBytes:    draftReceipt.PCMByteLen,
			UnauthorizedAudio:      turnUnauthAudio,
			UnauthorizedText:       turnUnauthText,
			LeakedPredictorUpdates: turnLeakedMut,
			ControlPCMSHA256:       ctrlOut.PCMSHA256,
			TreatmentPCMSHA256:     treatOut.PCMSHA256,
			RejectReasons:          slices.Clone(treatOut.Decision.RejectReasons),
		})

		pairs = append(pairs, replay.ClusterPair{
			ClipID:         sc.TurnID,
			SourceCluster:  sc.ClusterID,
			Category:       sc.Category,
			ControlMS:      ctrlOut.CriticalPathModelMS,
			TreatmentMS:    treatOut.CriticalPathModelMS,
			ControlValid:   ctrlOut.EmittedAudio,
			TreatmentValid: treatOut.EmittedAudio && byteParityExact,
		})

		// Build redacted TrialRows for both arms (randomized A/B pair order).
		pairOrder := "AB"
		ctrlOrder, treatOrder := 1, 2
		if orderRNG.IntN(2) == 1 {
			pairOrder = "BA"
			ctrlOrder, treatOrder = 2, 1
		}

		baseNS := int64(3_000_000_000) + int64(idx)*250_000_000
		ctrlEndNS := baseNS + max(int64(1), int64(math.Round(ctrlOut.CriticalPathModelMS*1e6)))
		treatEndNS := baseNS + max(int64(1), int64(math.Round(treatOut.CriticalPathModelMS*1e6)))
		specTrigNS := baseNS - 180_000_000

		ctrlRow := replay.TrialRow{
			RunID:           runID,
			ExperimentID:    "D3",
			ClipID:          sc.TurnID,
			SourceCluster:   sc.ClusterID,
			TrialID:         sc.TurnID + "_" + ArmNormalSynthesis,
			Arm:             ArmNormalSynthesis,
			Order:           ctrlOrder,
			PairOrder:       pairOrder,
			Category:        sc.Category,
			InputProvenance: "synthetic_b2_dag_clause_corpus_v1",
			BackendMode:     "pure_go_parametric_64spec",
			ClockMode:       replay.ClockModeVirtual,
			CodeRevision:    rev,
			ModelID:         "ada-voice-64spec-v1",
			VoiceHash:       voiceHash,
			ClientClockNS: replay.ClientClockNS{
				FirstClauseNS:    replay.Int64Ptr(baseNS),
				ScheduledStartNS: replay.Int64Ptr(ctrlEndNS),
			},
			EventSequence: []string{
				"final_clause_arrived",
				"plan_64spec_controls",
				"synth_normal_pcm16",
				"emit_playback_and_ui",
			},
			Revision:         finalRev,
			FinalDisposition: "fresh_final",
			InputBytes:       int64(ctrlOut.PCMByteLen),
			PeakMemoryBytes:  int64(ctrlOut.PCMByteLen),
			CorrectnessLabel: "ok",
			LatencyMS:        replay.Float64Ptr(ctrlOut.CriticalPathModelMS),
			SafetyViolation:  "",
		}

		treatDisp := "fresh_final"
		treatEvents := []string{
			"draft_received_private_channel",
			"clone_predictor_snapshot",
			"admit_silent_render_fari",
			"synth_silent_ram_buffer",
			"final_clause_arrived",
		}
		var revokeNS *int64
		if treatOut.Promoted {
			treatDisp = "promoted"
			treatEvents = append(treatEvents, "can_promote_buffer_fari_approved", "atomic_predictor_cas", "promote_ram_buffer_exact_pcm")
		} else {
			rns := baseNS + 300_000
			revokeNS = replay.Int64Ptr(rns)
			treatEvents = append(treatEvents, "can_promote_buffer_fari_rejected", "discard_ram_buffer_silent", "synth_normal_fallback_pcm16")
		}

		treatRow := replay.TrialRow{
			RunID:           runID,
			ExperimentID:    "D3",
			ClipID:          sc.TurnID,
			SourceCluster:   sc.ClusterID,
			TrialID:         sc.TurnID + "_" + ArmSilentSpeculative,
			Arm:             ArmSilentSpeculative,
			Order:           treatOrder,
			PairOrder:       pairOrder,
			Category:        sc.Category,
			InputProvenance: "synthetic_b2_dag_clause_corpus_v1",
			BackendMode:     "pure_go_isolated_speculative_worker",
			ClockMode:       replay.ClockModeVirtual,
			CodeRevision:    rev,
			ModelID:         "ada-voice-64spec-v1",
			VoiceHash:       voiceHash,
			ClientClockNS: replay.ClientClockNS{
				SpeculativeTriggerNS: replay.Int64Ptr(specTrigNS),
				RevokeNS:             revokeNS,
				FirstClauseNS:        replay.Int64Ptr(baseNS),
				ScheduledStartNS:     replay.Int64Ptr(treatEndNS),
			},
			EventSequence:    treatEvents,
			Revision:         finalRev,
			FinalDisposition: treatDisp,
			InputBytes:       int64(treatOut.PCMByteLen),
			PeakMemoryBytes:  int64(draftReceipt.PCMByteLen),
			CorrectnessLabel: "ok",
			LatencyMS:        replay.Float64Ptr(treatOut.CriticalPathModelMS),
			SafetyViolation:  "",
			PreviewAttempted: true,
			PreviewHit:       treatOut.Promoted,
			PreviewRevoked:   !treatOut.Promoted,
		}

		rows = append(rows, ctrlRow, treatRow)
		rowsByArm[ArmNormalSynthesis] = append(rowsByArm[ArmNormalSynthesis], ctrlRow)
		rowsByArm[ArmSilentSpeculative] = append(rowsByArm[ArmSilentSpeculative], treatRow)
	}

	// Execute explicit stop and eviction races.
	raceAudits := runStopAndEvictRaces(seed, voiceHash)
	raceFailed := 0
	for _, ra := range raceAudits {
		unauthAudio += ra.UnauthorizedAudio
		unauthText += ra.UnauthorizedText
		leakedMutations += ra.LeakedPredictorUpdates
		if !ra.Passed {
			raceFailed++
		}
	}

	treatAudits := treatCtrl.Audits()
	unauthAudio += treatAudits.UnauthorizedAudioCount
	unauthText += treatAudits.UnauthorizedTextCount
	leakedMutations += treatAudits.LeakedPredictorUpdates

	// 10,000-draw cluster-paired bootstrap CIs (overall + stratified by stable vs late_change).
	bootAll := replay.ClusterPairedBootstrapCI(pairs, replay.DefaultBootstrapDraws, seed)
	bootByCat := replay.ClusterBootstrapByCategory(pairs, replay.DefaultBootstrapDraws, seed)
	stableBoot := bootByCat["stable"]
	lateBoot := bootByCat["late_change"]

	parityRate := 0.0
	if promotedCount > 0 {
		parityRate = float64(parityVerified) / float64(promotedCount)
	}

	workerMedianMS := replay.EmpiricalQuantile(workerOverheads, 0.5)
	workerMeanMS := 0.0
	if len(workerOverheads) > 0 {
		workerMeanMS = totalWorkerModelMS / float64(len(workerOverheads))
	}
	wallMedianMS := replay.EmpiricalQuantile(realGoWalls, 0.5)

	// Evaluate Fari 4 D3 advancement gate.
	fariAccepted := AcceptD3Advancement(AdvancementInput{
		UnauthorizedAudio:      unauthAudio,
		UnauthorizedText:       unauthText,
		LeakedPredictorUpdates: leakedMutations,
		PromotedCount:          promotedCount,
		PCMParityMismatches:    parityMismatches,
		MedianSavingMS:         int(math.Floor(bootAll.MedianGainMS)),
		StableCI95LowPositive:  stableBoot.IntervalAboveZero,
		PeakPCMBytesPerTurn:    treatAudits.PeakPCMBytesPerTurn,
	}) && raceFailed == 0

	decision := replay.DecisionRetire
	reason := "D3 failed one or more safety, parity, RAM-bound, or median-saving gates; keep silent speculative transport disabled."
	if fariAccepted {
		decision = replay.DecisionAdvance
		reason = fmt.Sprintf(
			"Passed all D3 gates: 0 unauthorized audio/text, 0 leaked predictor updates across 40 turns + %d stop/evict races, 100.0%% exact PCM byte-parity (%d/%d promoted), overall 40-turn median saving %.1f ms (>= 40 ms; stable 20-turn median %.1f ms, 95%% CI [%.1f, %.1f] ms), peak RAM %d B (<= %d B), worker overhead reported separately (median %.1f ms).",
			len(raceAudits), parityVerified, promotedCount,
			bootAll.MedianGainMS, stableBoot.MedianGainMS, stableBoot.Low95, stableBoot.High95,
			treatAudits.PeakPCMBytesPerTurn, MaxSilentBufferBytes, workerMedianMS,
		)
	}

	res := D3Result{
		Seed:                       seed,
		CodeRevision:               rev,
		VoiceBuildHash:             voiceHash,
		PolicySHA256:               PolicySourceSHA256(),
		TotalSpecialists:           voice.TotalSpecialists,
		TurnCount:                  len(corpus),
		StableTurnCount:            D3StableTurnCount,
		LateChangeTurnCount:        D3LateChangeTurnCount,
		PromotedCount:              promotedCount,
		DiscardedCount:             discardedCount,
		PCMParityVerifiedCount:     parityVerified,
		PCMParityMismatches:        parityMismatches,
		PCMParityRate:              parityRate,
		UnauthorizedAudioEmissions: unauthAudio,
		UnauthorizedVisibleText:    unauthText,
		LeakedPredictorMutations:   leakedMutations,
		PeakPCMBytesPerTurn:        treatAudits.PeakPCMBytesPerTurn,
		MaxAllowedPCMBytesPerTurn:  MaxSilentBufferBytes,
		MedianLatencySavingMS:      bootAll.MedianGainMS,
		StableMedianSavingMS:       stableBoot.MedianGainMS,
		LateChangeMedianSavingMS:   lateBoot.MedianGainMS,
		BootstrapDraws:             replay.DefaultBootstrapDraws,
		BootstrapAllTurns:          bootAll,
		BootstrapByCategory:        bootByCat,
		WorkerOverheadMedianMS:     workerMedianMS,
		WorkerOverheadMeanMS:       workerMeanMS,
		WorkerOverheadTotalMS:      totalWorkerModelMS,
		DiscardedWorkerBusyMS:      treatAudits.Worker.DiscardedWorkerModelMS,
		RealGoSynthWallMedianMS:    wallMedianMS,
		Turns:                      turns,
		RaceAudits:                 raceAudits,
		PromotionTrace:             treatCtrl.PromotionTrace(),
		FariAdvancementAccepted:    fariAccepted,
		Decision:                   decision,
		DecisionReason:             reason,
		FallbackPolicy:             "Disable tentative clause transport via d3.DisabledFallback() and synthesize only final clauses in the normal voice worker.",
	}

	// Build strictly redacted replay.ExperimentArtifact.
	armSummaries := map[string]replay.ArmSummary{
		ArmNormalSynthesis:   replay.SummarizeArm(ArmNormalSynthesis, rowsByArm[ArmNormalSynthesis], 0),
		ArmSilentSpeculative: replay.SummarizeArm(ArmSilentSpeculative, rowsByArm[ArmSilentSpeculative], 0),
	}

	frozenPayload, err := json.Marshal(struct {
		Experiment              string `json:"experiment"`
		TurnCount               int    `json:"turn_count"`
		StableTurnCount         int    `json:"stable_turn_count"`
		LateChangeTurnCount     int    `json:"late_change_turn_count"`
		RaceAuditCount          int    `json:"race_audit_count"`
		MaxSilentBufferBytes    int    `json:"max_silent_buffer_bytes"`
		MaxSilentBuffersPerTurn int    `json:"max_silent_buffers_per_turn"`
		TotalSpecialists        int    `json:"total_specialists"`
		PolicySHA256            string `json:"policy_sha256"`
		VoiceBuildHash          string `json:"voice_build_hash"`
	}{
		Experiment:              "D3",
		TurnCount:               len(corpus),
		StableTurnCount:         D3StableTurnCount,
		LateChangeTurnCount:     D3LateChangeTurnCount,
		RaceAuditCount:          len(raceAudits),
		MaxSilentBufferBytes:    MaxSilentBufferBytes,
		MaxSilentBuffersPerTurn: MaxSilentBuffersPerTurn,
		TotalSpecialists:        voice.TotalSpecialists,
		PolicySHA256:            res.PolicySHA256,
		VoiceBuildHash:          voiceHash,
	})
	if err != nil {
		return res, replay.ExperimentArtifact{}, err
	}

	chosenArm := ""
	if decision == replay.DecisionAdvance {
		chosenArm = ArmSilentSpeculative
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "D3",
			RunID:           runID,
			CodeRevision:    rev,
			ModelID:         "ada-voice-64spec-v1",
			VoiceHash:       voiceHash,
			Seed:            seed,
			InputProvenance: "synthetic_b2_dag_clause_corpus_v1",
			BackendMode:     "pure_go_isolated_speculative_worker",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "silent_speculative_first_clause_vs_normal_synthesis_40turns_plus_races",
			Arms:            []string{ArmNormalSynthesis, ArmSilentSpeculative},
			FrozenManifest:  frozenPayload,
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion:      replay.ArtifactSchemaVersion,
			ExperimentID:       "D3",
			RunID:              runID,
			Decision:           decision,
			ControlArm:         ArmNormalSynthesis,
			ChosenArm:          chosenArm,
			ChosenReason:       reason,
			Arms:               armSummaries,
			Bootstrap:          &bootAll,
			CategoryBootstraps: bootByCat,
			Safety: replay.SafetyCounts{
				PreFinalOutput:    unauthAudio + unauthText,
				StalePresentation: leakedMutations,
			},
			RemainingUnknowns: []string{
				"Real browser WebWorker + AudioWorklet scheduling jitter under concurrent capture and UI load (evaluated in E3/E4)",
			},
			NextEligibleIDs:     []string{"A4", "C4", "D4", "E4"},
			ReproductionCommand: "go test -race -mod=readonly -count=1 -v ./lab/ada/voice/d3/...",
			RollbackCommand:     "switch controller to d3.DisabledFallback() (normal final-clause synthesis only)",
		},
	}
	art.ReportMarkdown = renderD3Report(res, art)

	return res, art, nil
}

func renderD3Report(res D3Result, art replay.ExperimentArtifact) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## D3 Safety, Parity & RAM Bound Summary\n\n")
	b.WriteString("| Metric | Observed | Gate |\n")
	b.WriteString("|---|---:|---:|\n")
	fmt.Fprintf(&b, "| Unauthorized audio emissions | %d | 0 |\n", res.UnauthorizedAudioEmissions)
	fmt.Fprintf(&b, "| Unauthorized visible text | %d | 0 |\n", res.UnauthorizedVisibleText)
	fmt.Fprintf(&b, "| Leaked predictor mutations | %d | 0 |\n", res.LeakedPredictorMutations)
	fmt.Fprintf(&b, "| Promoted trials exact PCM byte-parity | %d/%d (%.1f%%) | 100.0%% |\n",
		res.PCMParityVerifiedCount, res.PromotedCount, res.PCMParityRate*100.0)
	fmt.Fprintf(&b, "| Overall 40-turn median latency saving | %.2f ms | >= 40.00 ms |\n", res.MedianLatencySavingMS)
	fmt.Fprintf(&b, "| Stable 20-turn median saving (95%% CI) | %.2f ms ([%.2f, %.2f] ms) | CI low > 0 |\n",
		res.StableMedianSavingMS, res.BootstrapByCategory["stable"].Low95, res.BootstrapByCategory["stable"].High95)
	fmt.Fprintf(&b, "| Late-change 20-turn median saving | %.2f ms | zero leaks |\n", res.LateChangeMedianSavingMS)
	fmt.Fprintf(&b, "| Peak silent PCM RAM per turn | %d B | <= %d B |\n", res.PeakPCMBytesPerTurn, res.MaxAllowedPCMBytesPerTurn)
	fmt.Fprintf(&b, "| Stop & eviction race audits | %d passed / %d | all pass |\n", countPassedRaces(res.RaceAudits), len(res.RaceAudits))

	b.WriteString("\n## Worker Overhead (Reported Separately)\n\n")
	fmt.Fprintf(&b, "- **Median speculative worker render overhead (virtual model):** `%.2f ms`\n", res.WorkerOverheadMedianMS)
	fmt.Fprintf(&b, "- **Mean speculative worker render overhead (virtual model):** `%.2f ms`\n", res.WorkerOverheadMeanMS)
	fmt.Fprintf(&b, "- **Total speculative worker busy time (40 turns):** `%.2f ms`\n", res.WorkerOverheadTotalMS)
	fmt.Fprintf(&b, "- **Discarded speculative worker busy time (20 late changes):** `%.2f ms`\n", res.DiscardedWorkerBusyMS)
	fmt.Fprintf(&b, "- **Median real Go parametric synth wall time:** `%.3f ms`\n", res.RealGoSynthWallMedianMS)
	fmt.Fprintf(&b, "- **Voice specialists preserved:** `%d`\n", res.TotalSpecialists)
	fmt.Fprintf(&b, "- **Fari 4 policy SHA-256:** `%s`\n", res.PolicySHA256)
	return b.String()
}

func countPassedRaces(races []RaceAuditResult) int {
	n := 0
	for _, r := range races {
		if r.Passed {
			n++
		}
	}
	return n
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func sanitizeCodeRev(rev string) string {
	s := strings.TrimSpace(rev)
	if s == "" {
		return "local"
	}
	var out strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '-' || r == ':' {
			out.WriteRune(r)
		}
	}
	if out.Len() == 0 {
		return "local"
	}
	if out.Len() > 64 {
		return out.String()[:64]
	}
	return out.String()
}
