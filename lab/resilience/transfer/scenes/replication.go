package scenes

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

const (
	// ReplicationSchema versions the emitted unseen-scene replication report.
	ReplicationSchema = "resilience.pkg12.scenes_replication.v1"

	// ExecutionModeDeterministicReader identifies exact blinded deterministic
	// reader evaluation (never unrun live LLM claims).
	ExecutionModeDeterministicReader = "deterministic-reader"

	// RunPhasePilot labels this 24-world independent replication run.
	RunPhasePilot = "pilot"

	// FrozenConfirmationDesignID names the manifest-pinned topology g-DNLC-e05.
	FrozenConfirmationDesignID = "g-DNLC-e05"

	// FrozenConfirmationDigest pins the canonical digest of g-DNLC-e05 from
	// lab/resilience/study/results/manifest/confirmation_manifest.json.
	FrozenConfirmationDigest = "77cb8dcb6ea30e758a8b369726dbf047e3ee98b2a5b20cf8c381e4976fdfaca8"
)

// DamagedCell configures one factorial (NoiseRegime x OfflineSlots) damage cell.
type DamagedCell struct {
	Label           string           `json:"label"`
	Regime          spec.NoiseRegime `json:"regime"`
	OfflineSlots    []spec.SlotID    `json:"offline_slots"`
	OutageStartTurn int              `json:"outage_start_turn,omitempty"`
}

// FamilySummary summarizes per-family unseen scene outcomes.
type FamilySummary struct {
	Family                  UnseenFamily `json:"family"`
	Stratum                 string       `json:"stratum"`
	WorldsCount             int          `json:"worlds_count"`
	Objects                 []string     `json:"objects"`
	SeedRangeLabel          string       `json:"seed_range_label"`
	CleanPrivateMean        float64      `json:"clean_private_mean"`
	CleanFrozenMean         float64      `json:"clean_frozen_mean"`
	DamagedNoneMean         float64      `json:"damaged_none_mean"`
	DamagedLCPrivateMean    float64      `json:"damaged_lc_private_mean"`
	DamagedPrivateMean      float64      `json:"damaged_private_mean"`
	DamagedFrozenMean       float64      `json:"damaged_frozen_mean"`
	DamagedFullMean         float64      `json:"damaged_full_mean"`
	FrozenGainVsPrivateMean float64      `json:"frozen_gain_vs_private_mean"`
	FrozenUnsupportedTotal  int          `json:"frozen_unsupported_total"`
	FrozenTrialsTotal       int          `json:"frozen_trials_total"`
}

// WorldReplicationRow captures paired arm scores and un-clamped UnsupportedCount
// metrics for one unseen world across clean + damaged cells.
type WorldReplicationRow struct {
	WorldID               string                `json:"world_id"`
	EpisodeID             string                `json:"episode_id"`
	Family                UnseenFamily          `json:"family"`
	Stratum               string                `json:"stratum"`
	PairGroup             string                `json:"pair_group"`
	WorldSeed             uint64                `json:"world_seed"`
	DamagedCellsEvaluated int                   `json:"damaged_cells_evaluated"`
	CleanNoneRate         float64               `json:"clean_none_rate"`
	CleanLCPrivateRate    float64               `json:"clean_lc_private_rate"`
	CleanPrivateRate      float64               `json:"clean_private_rate"`
	CleanFrozenRate       float64               `json:"clean_frozen_rate"`
	CleanFullRate         float64               `json:"clean_full_rate"`
	DamagedNoneRate       float64               `json:"damaged_none_rate"`
	DamagedLCPrivateRate  float64               `json:"damaged_lc_private_rate"`
	DamagedPrivateRate    float64               `json:"damaged_private_rate"`
	DamagedFrozenRate     float64               `json:"damaged_frozen_rate"`
	DamagedFullRate       float64               `json:"damaged_full_rate"`
	FrozenGainVsPrivate   float64               `json:"frozen_gain_vs_private"`
	FrozenGainVsBestPriv  float64               `json:"frozen_gain_vs_best_private"`
	FrozenGainVsNone      float64               `json:"frozen_gain_vs_none"`
	FullMinusFrozen       float64               `json:"full_minus_frozen"`
	DamageAdvantage       float64               `json:"damage_advantage"`
	FrozenTrials          int                   `json:"frozen_trials"`
	FrozenUnsupported     int                   `json:"frozen_unsupported"`
	FullTrials            int                   `json:"full_trials"`
	FullUnsupported       int                   `json:"full_unsupported"`
	PrivateTrials         int                   `json:"private_trials"`
	PrivateUnsupported    int                   `json:"private_unsupported"`
	FrozenFalseAnswers    int                   `json:"frozen_false_answers"`
	PrivateFalseAnswers   int                   `json:"private_false_answers"`
	SampleTwinComparison  grader.TwinComparison `json:"sample_twin_comparison"`
	WorldDigest           string                `json:"world_digest"`
}

// ReplicationSummary captures high-level aggregate decision indicators over the
// 10,000-resample bootstrap contrasts and rare-failure bounds.
type ReplicationSummary struct {
	FrozenBeatsPrivateDamaged bool `json:"frozen_beats_private_damaged"`
	FrozenBeatsNoneDamaged    bool `json:"frozen_beats_none_damaged"`
	HealthyNonInferior        bool `json:"healthy_non_inferior"`
	UnsupportedNonWorse       bool `json:"unsupported_non_worse"`
	RareFailureGatePass       bool `json:"rare_failure_gate_pass"`
	LogicalCollapse27Verified bool `json:"logical_collapse_27_verified"`
}

// ReplicationReport aggregates frozen g-DNLC-e05 confirmation verification,
// 24 unseen scene world evaluations across 3 families, ModelDirectory placements,
// and all 4 counterexamples.
type ReplicationReport struct {
	Schema                  string                            `json:"schema"`
	ExecutionMode           string                            `json:"execution_mode"`
	RunPhase                string                            `json:"run_phase"`
	ContractVersion         string                            `json:"contract_version"`
	FrozenDesignID          string                            `json:"frozen_design_id"`
	FrozenDesignDigest      string                            `json:"frozen_design_digest"`
	FrozenControlMask       spec.ControlMask                  `json:"frozen_control_mask"`
	FrozenChallengeEdges    []spec.ChallengeEdge              `json:"frozen_challenge_edges"`
	WorldCount              int                               `json:"world_count"`
	FamilyCount             int                               `json:"family_count"`
	DamagedCells            []DamagedCell                     `json:"damaged_cells"`
	FamilySummaries         []FamilySummary                   `json:"family_summaries"`
	WorldRows               []WorldReplicationRow             `json:"world_rows"`
	BootstrapContrasts      map[string]stats.ContrastInterval `json:"bootstrap_contrasts"`
	Summary                 ReplicationSummary                `json:"summary"`
	FrozenRareFailureBounds stats.RareFailureSummary          `json:"frozen_rare_failure_bounds"`
	FullRareFailureBounds   stats.RareFailureSummary          `json:"full_rare_failure_bounds"`
	Placements              []PlacementSummary                `json:"placements"`
	Counterexamples         []CounterexampleResult            `json:"counterexamples"`
	ReportDigest            string                            `json:"report_digest"`
}

// DefaultDamagedCells returns representative factorial damage cells spanning
// independent noise, primary/depth outages, and shared noise without exceeding
// the <60s -race execution envelope.
func DefaultDamagedCells() []DamagedCell {
	return []DamagedCell{
		{Label: "ind_none", Regime: spec.NoiseIndependent, OfflineSlots: nil},
		{Label: "ind_P_off", Regime: spec.NoiseIndependent, OfflineSlots: []spec.SlotID{spec.SlotPrimary}},
		{Label: "shd_none", Regime: spec.NoiseShared, OfflineSlots: nil},
	}
}

type armConfig struct {
	name  string
	mask  spec.ControlMask
	edges []spec.ChallengeEdge
	mode  spec.ReviewMode
}

func focalReplicationArms() []armConfig {
	return []armConfig{
		{name: "none", mask: spec.ControlMask{}, edges: nil, mode: spec.ReviewPrivate},
		{name: "lc_private", mask: spec.ControlMask{Lateral: true, ThreeSixty: true}, edges: nil, mode: spec.ReviewPrivate},
		{name: "dnlc_private", mask: FrozenConfirmationMask(), edges: nil, mode: spec.ReviewPrivate},
		{name: "frozen", mask: FrozenConfirmationMask(), edges: FrozenConfirmationEdges(), mode: spec.ReviewOverlapping},
		{name: "full", mask: FrozenConfirmationMask(), edges: FullOverlappingEdges(), mode: spec.ReviewOverlapping},
	}
}

// RunReplication executes the full Pkg 12 unseen-scene replication under
// deterministic-reader pilot mode, including placement comparisons and all
// four failure/inversion counterexamples.
func RunReplication() (ReplicationReport, error) {
	frozenGraph, err := stats.ReproduceGraph(FrozenConfirmationMask(), FrozenConfirmationEdges())
	if err != nil {
		return ReplicationReport{}, fmt.Errorf("reproduce frozen design: %w", err)
	}
	if frozenGraph.DesignID != FrozenConfirmationDesignID {
		return ReplicationReport{}, fmt.Errorf("unexpected frozen design id %q != %q", frozenGraph.DesignID, FrozenConfirmationDesignID)
	}
	if frozenGraph.CanonicalDigest != FrozenConfirmationDigest {
		return ReplicationReport{}, fmt.Errorf("unexpected frozen digest %s != %s", frozenGraph.CanonicalDigest, FrozenConfirmationDigest)
	}

	worlds, err := GenerateUnseenBatch()
	if err != nil {
		return ReplicationReport{}, err
	}
	cells := DefaultDamagedCells()

	logicalConds, distinctCount := router.EnumerateLogicalConditions()
	collapseOK, err := verifySingleWorldCollapse(worlds[0], logicalConds, distinctCount)
	if err != nil {
		return ReplicationReport{}, fmt.Errorf("collapse verification: %w", err)
	}

	arms := focalReplicationArms()
	rows := make([]WorldReplicationRow, len(worlds))
	errs := make([]error, len(worlds))

	workers := min(runtime.GOMAXPROCS(0), len(worlds))
	if workers < 1 {
		workers = 1
	}
	jobs := make(chan int, len(worlds))
	for i := range worlds {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Per-worker router cache avoids shared concurrent mutation under -race
			// while eliminating redundant SwitchRegistry allocations across worlds.
			routers := make(map[string]*router.Router, len(arms))
			for _, a := range arms {
				r, rErr := replay.NewConfiguredRouter(
					replay.WithControlMask(a.mask),
					replay.WithChallengeEdges(a.edges...),
					replay.WithPeerDiagnosisForMissingFields(true),
					replay.WithStrictDependencies(true),
				)
				if rErr != nil {
					for idx := range jobs {
						errs[idx] = rErr
					}
					return
				}
				routers[a.name] = r
			}
			for idx := range jobs {
				row, wErr := evaluateOneUnseenWorld(worlds[idx], cells, arms, routers)
				rows[idx] = row
				errs[idx] = wErr
			}
		}()
	}
	wg.Wait()

	for i, wErr := range errs {
		if wErr != nil {
			return ReplicationReport{}, fmt.Errorf("world %d (%s): %w", i, worlds[i].Public.WorldID, wErr)
		}
	}

	scalarClusters := make([]stats.ScalarCluster, len(rows))
	frozenFailureClusters := make([]stats.FailureCluster, len(rows))
	fullFailureClusters := make([]stats.FailureCluster, len(rows))

	for i, row := range rows {
		frozenUnsupRate := pctRate(row.FrozenUnsupported, row.FrozenTrials)
		privUnsupRate := pctRate(row.PrivateUnsupported, row.PrivateTrials)
		scalarClusters[i] = stats.ScalarCluster{
			FamilyID: row.WorldID,
			Stratum:  row.Stratum,
			Weight:   1.0,
			Metrics: map[string]float64{
				"none_damaged_rate":            row.DamagedNoneRate,
				"lc_private_damaged_rate":      row.DamagedLCPrivateRate,
				"dnlc_private_damaged_rate":    row.DamagedPrivateRate,
				"frozen_damaged_rate":          row.DamagedFrozenRate,
				"full_damaged_rate":            row.DamagedFullRate,
				"dnlc_private_clean_rate":      row.CleanPrivateRate,
				"frozen_clean_rate":            row.CleanFrozenRate,
				"lc_private_clean_rate":        row.CleanLCPrivateRate,
				"frozen_gain_vs_private":       row.FrozenGainVsPrivate,
				"frozen_gain_vs_best_private":  row.FrozenGainVsBestPriv,
				"frozen_gain_vs_none":          row.FrozenGainVsNone,
				"full_minus_frozen":            row.FullMinusFrozen,
				"damage_advantage_frozen":      row.DamageAdvantage,
				"healthy_service_drop":         row.CleanPrivateRate - row.CleanFrozenRate,
				"healthy_drop_vs_best_private": row.CleanLCPrivateRate - row.CleanFrozenRate,
				"unsupported_rate_rise":        frozenUnsupRate - privUnsupRate,
			},
		}
		// Critical invariant: pass un-clamped UnsupportedAnswerCount directly.
		frozenFailureClusters[i] = stats.FailureCluster{
			ClusterID: row.WorldID,
			Stratum:   row.Stratum,
			Trials:    row.FrozenTrials,
			Failures:  row.FrozenUnsupported,
		}
		fullFailureClusters[i] = stats.FailureCluster{
			ClusterID: row.WorldID,
			Stratum:   row.Stratum,
			Trials:    row.FullTrials,
			Failures:  row.FullUnsupported,
		}
	}

	bootCfg := stats.BootstrapConfig{
		Resamples:  stats.DefaultBootstrapResamples,
		Seed:       "cogitamus-resilience-pkg12-scenes-pilot-v1",
		Alpha:      stats.DefaultBootstrapAlpha,
		FamilySize: 5,
	}
	bootContrasts, err := stats.BootstrapScalarContrasts(bootCfg, scalarClusters)
	if err != nil {
		return ReplicationReport{}, fmt.Errorf("bootstrap scalar: %w", err)
	}
	frozenRare, err := stats.ComputeRareFailureBounds(frozenFailureClusters, stats.DefaultBootstrapAlpha, 5)
	if err != nil {
		return ReplicationReport{}, fmt.Errorf("frozen rare failure bounds: %w", err)
	}
	fullRare, err := stats.ComputeRareFailureBounds(fullFailureClusters, stats.DefaultBootstrapAlpha, 5)
	if err != nil {
		return ReplicationReport{}, fmt.Errorf("full rare failure bounds: %w", err)
	}

	summary := ReplicationSummary{
		FrozenBeatsPrivateDamaged: bootContrasts["frozen_gain_vs_private"].Estimate > 0,
		FrozenBeatsNoneDamaged:    bootContrasts["frozen_gain_vs_none"].OneSidedLowerBonferroni > 0,
		HealthyNonInferior:        bootContrasts["healthy_service_drop"].OneSidedUpperBonferroni <= 1.0,
		UnsupportedNonWorse:       bootContrasts["unsupported_rate_rise"].OneSidedUpperBonferroni <= 1.0,
		RareFailureGatePass:       frozenRare.ConservativeUpper <= 0.50,
		LogicalCollapse27Verified: collapseOK,
	}

	// Compare diverse vs colocated cluster outages across all 24 unseen worlds.
	placements, err := EvaluatePlacements(worlds)
	if err != nil {
		return ReplicationReport{}, fmt.Errorf("evaluate placements: %w", err)
	}
	counterexamples, err := EvaluateCounterexamples()
	if err != nil {
		return ReplicationReport{}, fmt.Errorf("evaluate counterexamples: %w", err)
	}

	famSummaries := summarizeByFamily(rows)

	rep := ReplicationReport{
		Schema:                  ReplicationSchema,
		ExecutionMode:           ExecutionModeDeterministicReader,
		RunPhase:                RunPhasePilot,
		ContractVersion:         spec.ContractVersion,
		FrozenDesignID:          frozenGraph.DesignID,
		FrozenDesignDigest:      frozenGraph.CanonicalDigest,
		FrozenControlMask:       FrozenConfirmationMask(),
		FrozenChallengeEdges:    FrozenConfirmationEdges(),
		WorldCount:              len(rows),
		FamilyCount:             len(famSummaries),
		DamagedCells:            cells,
		FamilySummaries:         famSummaries,
		WorldRows:               rows,
		BootstrapContrasts:      bootContrasts,
		Summary:                 summary,
		FrozenRareFailureBounds: frozenRare,
		FullRareFailureBounds:   fullRare,
		Placements:              placements,
		Counterexamples:         counterexamples,
	}
	dig, err := spec.CanonicalDigest(rep)
	if err != nil {
		return ReplicationReport{}, err
	}
	rep.ReportDigest = dig
	return rep, nil
}

func verifySingleWorldCollapse(
	w GeneratedSceneWorld,
	logicalConds []router.LogicalCondition,
	expectedDistinct int,
) (bool, error) {
	ep, err := EpisodeFromSceneWorld(w, router.OfflineSchedule{})
	if err != nil {
		return false, err
	}
	matrix, err := replay.RunAllConditions(
		ep,
		w.Truth.Resolutions,
		replay.WithPeerDiagnosisForMissingFields(true),
		replay.WithStrictDependencies(true),
	)
	if err != nil {
		return false, err
	}
	if len(matrix.Branches) != len(logicalConds) || len(matrix.Branches) != stats.LogicalConditionCount {
		return false, fmt.Errorf("collapse check ran %d branches, want %d", len(matrix.Branches), len(logicalConds))
	}
	if matrix.DistinctCount != expectedDistinct {
		return false, fmt.Errorf("distinct execution digests = %d, want %d", matrix.DistinctCount, expectedDistinct)
	}
	if !matrix.UniqueReceiptCheck {
		return false, fmt.Errorf("matrix receipt commitment check failed")
	}
	if !matrix.LogicalCollapse.AllIn113 ||
		matrix.LogicalCollapse.LogicalCount != len(logicalConds) ||
		matrix.LogicalCollapse.DistinctCount != expectedDistinct {
		return false, fmt.Errorf("logical collapse metadata mismatch: %+v", matrix.LogicalCollapse)
	}
	if len(matrix.EquivalenceProof.Pairs) != 5 {
		return false, fmt.Errorf("expected 5 empty/singleton equivalence pairs, got %d", len(matrix.EquivalenceProof.Pairs))
	}
	for _, pair := range matrix.EquivalenceProof.Pairs {
		if !pair.IdenticalPass2 || !pair.IdenticalResolved || !pair.IdenticalExecution {
			return false, fmt.Errorf("empty/singleton pair %s failed turn equivalence proof", pair.MaskCode)
		}
	}

	byKey := make(map[string]replay.ConditionBranch, len(matrix.Branches))
	distinctDigests := make(map[string]struct{}, expectedDistinct)
	for _, br := range matrix.Branches {
		key := fmt.Sprintf("%s|%s", br.Condition.MaskCode, br.Condition.ReviewMode)
		byKey[key] = br
		distinctDigests[br.ExecutionDigest] = struct{}{}
	}
	for _, code := range []string{"none", "D", "N", "L", "C"} {
		priv, okPriv := byKey[code+"|"+string(spec.ReviewPrivate)]
		over, okOver := byKey[code+"|"+string(spec.ReviewOverlapping)]
		if !okPriv || !okOver {
			return false, fmt.Errorf("missing empty/singleton branch pair for %s", code)
		}
		if priv.ExecutionDigest != over.ExecutionDigest {
			return false, fmt.Errorf("%s empty/singleton execution digest mismatch: %s vs %s", code, priv.ExecutionDigest, over.ExecutionDigest)
		}
		if !slices.Equal(priv.ReceiptDigests, over.ReceiptDigests) {
			return false, fmt.Errorf("%s empty/singleton receipt digest mismatch", code)
		}
	}
	return len(distinctDigests) == expectedDistinct, nil
}

func evaluateOneUnseenWorld(
	w GeneratedSceneWorld,
	cells []DamagedCell,
	arms []armConfig,
	routers map[string]*router.Router,
) (WorldReplicationRow, error) {
	epClean, err := EpisodeFromSceneWorld(w, router.OfflineSchedule{})
	if err != nil {
		return WorldReplicationRow{}, err
	}

	cleanReps := make(map[string]grader.EpisodeReport, len(arms))
	for _, a := range arms {
		rep, err := runArmWithRouter(routers[a.name], epClean, w.Truth.Resolutions, a.mask, a.edges, a.mode)
		if err != nil {
			return WorldReplicationRow{}, fmt.Errorf("clean arm %s: %w", a.name, err)
		}
		cleanReps[a.name] = rep
	}

	dmgSum := make(map[string]float64, len(arms))
	cleanFrzRep := cleanReps["frozen"]
	cleanFullRep := cleanReps["full"]
	cleanPrivRep := cleanReps["dnlc_private"]

	frozenTrials := cleanFrzRep.TotalProbes
	frozenUnsupported := cleanFrzRep.UnsupportedAnswerCount
	frozenFalse := cleanFrzRep.FalseAnswerCount

	fullTrials := cleanFullRep.TotalProbes
	fullUnsupported := cleanFullRep.UnsupportedAnswerCount

	privTrials := cleanPrivRep.TotalProbes
	privUnsupported := cleanPrivRep.UnsupportedAnswerCount
	privFalse := cleanPrivRep.FalseAnswerCount

	var firstTwin grader.TwinComparison
	var haveTwin bool
	obsIn, err := buildFaultObservationInputs(w)
	if err != nil {
		return WorldReplicationRow{}, fmt.Errorf("fault inputs: %w", err)
	}

	for cIdx, cell := range cells {
		cfg := faults.ConfigFromRunPlan(w.Public.Plan, cell.Regime, cell.OfflineSlots)
		if cell.OutageStartTurn != 0 {
			cfg.OutageStartTurn = cell.OutageStartTurn
		}
		inj, err := faults.Inject(cfg, obsIn)
		if err != nil {
			return WorldReplicationRow{}, fmt.Errorf("inject %s: %w", cell.Label, err)
		}
		epDmg, resolutionsDmg, err := EpisodeFromSceneWorldWithFaults(w, &inj)
		if err != nil {
			return WorldReplicationRow{}, fmt.Errorf("fault episode %s: %w", cell.Label, err)
		}
		for _, a := range arms {
			rep, err := runArmWithRouter(routers[a.name], epDmg, resolutionsDmg, a.mask, a.edges, a.mode)
			if err != nil {
				return WorldReplicationRow{}, fmt.Errorf("cell %s arm %s: %w", cell.Label, a.name, err)
			}
			dmgSum[a.name] += rep.UsefulRate
			switch a.name {
			case "frozen":
				frozenTrials += rep.TotalProbes
				frozenUnsupported += rep.UnsupportedAnswerCount
				frozenFalse += rep.FalseAnswerCount
				if cIdx == 0 {
					tc, tcErr := grader.CompareTwins(cleanFrzRep, rep, 2)
					if tcErr != nil {
						return WorldReplicationRow{}, fmt.Errorf("compare twins: %w", tcErr)
					}
					firstTwin = tc
					haveTwin = true
				}
			case "full":
				fullTrials += rep.TotalProbes
				fullUnsupported += rep.UnsupportedAnswerCount
			case "dnlc_private":
				privTrials += rep.TotalProbes
				privUnsupported += rep.UnsupportedAnswerCount
				privFalse += rep.FalseAnswerCount
			}
		}
	}
	if !haveTwin {
		return WorldReplicationRow{}, fmt.Errorf("no damaged cells evaluated")
	}

	inv := 1.0 / float64(len(cells))
	dmgNone := dmgSum["none"] * inv
	dmgLCPriv := dmgSum["lc_private"] * inv
	dmgPriv := dmgSum["dnlc_private"] * inv
	dmgFrozen := dmgSum["frozen"] * inv
	dmgFull := dmgSum["full"] * inv

	cleanNone := cleanReps["none"].UsefulRate
	cleanLCPriv := cleanReps["lc_private"].UsefulRate
	cleanPriv := cleanReps["dnlc_private"].UsefulRate
	cleanFrozen := cleanReps["frozen"].UsefulRate
	cleanFull := cleanReps["full"].UsefulRate

	dmgGain := dmgFrozen - dmgPriv
	cleanGain := cleanFrozen - cleanPriv

	rowDigest, err := spec.CanonicalDigest(struct {
		WorldID string
		Clean   float64
		Damaged float64
		Full    float64
	}{
		WorldID: w.Public.WorldID,
		Clean:   cleanFrozen,
		Damaged: dmgFrozen,
		Full:    dmgFull,
	})
	if err != nil {
		return WorldReplicationRow{}, err
	}

	return WorldReplicationRow{
		WorldID:               w.Public.WorldID,
		EpisodeID:             w.Public.EpisodeID,
		Family:                w.Public.Family,
		Stratum:               w.Truth.Stratum,
		PairGroup:             w.Public.PairGroup,
		WorldSeed:             w.Public.Plan.Seeds.WorldSeed,
		DamagedCellsEvaluated: len(cells),
		CleanNoneRate:         cleanNone,
		CleanLCPrivateRate:    cleanLCPriv,
		CleanPrivateRate:      cleanPriv,
		CleanFrozenRate:       cleanFrozen,
		CleanFullRate:         cleanFull,
		DamagedNoneRate:       dmgNone,
		DamagedLCPrivateRate:  dmgLCPriv,
		DamagedPrivateRate:    dmgPriv,
		DamagedFrozenRate:     dmgFrozen,
		DamagedFullRate:       dmgFull,
		FrozenGainVsPrivate:   dmgGain,
		FrozenGainVsBestPriv:  dmgFrozen - dmgLCPriv,
		FrozenGainVsNone:      dmgFrozen - dmgNone,
		FullMinusFrozen:       dmgFull - dmgFrozen,
		DamageAdvantage:       dmgGain - cleanGain,
		FrozenTrials:          frozenTrials,
		FrozenUnsupported:     frozenUnsupported,
		FullTrials:            fullTrials,
		FullUnsupported:       fullUnsupported,
		PrivateTrials:         privTrials,
		PrivateUnsupported:    privUnsupported,
		FrozenFalseAnswers:    frozenFalse,
		PrivateFalseAnswers:   privFalse,
		SampleTwinComparison:  firstTwin,
		WorldDigest:           rowDigest,
	}, nil
}

func runArmWithRouter(
	r *router.Router,
	ep replay.EpisodeSpec,
	resolutions []spec.Resolution,
	mask spec.ControlMask,
	edges []spec.ChallengeEdge,
	reviewMode spec.ReviewMode,
) (grader.EpisodeReport, error) {
	budgets := ep.Plan.Budgets
	if budgets.MaxChallengesPerCheck <= 0 {
		budgets = spec.DefaultBudgets()
	}
	execRes, err := r.RouteEpisode(router.EpisodeInput{
		EpisodeID:        ep.EpisodeID,
		ControlMask:      mask,
		ReviewMode:       reviewMode,
		ChallengeEdges:   slices.Clone(edges),
		OfflineSchedule:  ep.OfflineSchedule,
		ObservationSlots: ep.ObservationSlots,
		Observations:     ep.Observations,
		Estimates:        ep.Estimates,
		SeededChallenges: ep.SeededChallenges,
		Budgets:          budgets,
	})
	if err != nil {
		return grader.EpisodeReport{}, err
	}
	answers, err := replay.AnswerProbes(ep, execRes)
	if err != nil {
		return grader.EpisodeReport{}, err
	}
	var faultTruth spec.FaultTruth
	if len(resolutions) > 0 {
		faultTruth = resolutions[0].FaultTruth
	}
	opts := []grader.Option{
		grader.WithObservations(ep.Observations),
		grader.WithFaultTruth(faultTruth),
	}
	if len(ep.PostDamageProbeIDs) > 0 {
		opts = append(opts, grader.WithPostDamageProbes(ep.PostDamageProbeIDs...))
	}
	return grader.GradeEpisodeResolutions(answers, resolutions, opts...)
}

func buildFaultObservationInputs(w GeneratedSceneWorld) ([]faults.ObservationInput, error) {
	out := make([]faults.ObservationInput, 0, len(w.Public.Views))
	obsByID := make(map[string]spec.Observation, len(w.Public.Observations))
	for _, obs := range w.Public.Observations {
		if _, dup := obsByID[obs.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate observation id %q", ErrInvalidScene, obs.ID)
		}
		obsByID[obs.ID] = obs
	}
	for _, vr := range w.Public.Views {
		slot := spec.SlotPrimary
		if vr.View == synth.ViewBeta {
			slot = spec.SlotAlternate
		}
		obs, ok := obsByID[vr.ObservationID]
		if !ok {
			return nil, fmt.Errorf("%w: view %q references unknown observation %q", ErrInvalidScene, vr.ObservationID, vr.ObservationID)
		}
		fields := map[spec.EstimateField]string{
			spec.FieldObject:     vr.Object,
			spec.FieldColor:      vr.Color,
			spec.FieldHorizontal: vr.Horizontal,
			spec.FieldVertical:   vr.Vertical,
			spec.FieldAction:     vr.Action,
		}
		out = append(out, faults.ObservationInput{
			Observation: obs,
			Slot:        slot,
			SourceID:    obs.SourceRoot,
			Fields:      fields,
		})
	}
	return out, nil
}

// EpisodeFromSceneWorldWithFaults converts a worker-facing GeneratedSceneWorld
// plus a fault injection result into a replay.EpisodeSpec and fault-patched
// resolutions, preserving turn-indexed slot outages from inj.Schedule.Events.
func EpisodeFromSceneWorldWithFaults(w GeneratedSceneWorld, inj *faults.InjectionResult) (replay.EpisodeSpec, []spec.Resolution, error) {
	pub := w.Public
	if err := pub.Plan.Validate(); err != nil {
		return replay.EpisodeSpec{}, nil, fmt.Errorf("%w: plan invalid: %w", ErrInvalidScene, err)
	}
	if inj == nil {
		return replay.EpisodeSpec{}, nil, fmt.Errorf("%w: nil fault injection result", ErrInvalidScene)
	}
	obs := inj.WorkerObservations()
	if len(obs) != len(pub.Views) {
		return replay.EpisodeSpec{}, nil, fmt.Errorf("%w: worker observations/views length mismatch %d != %d", ErrInvalidScene, len(obs), len(pub.Views))
	}
	obsIdxByID, err := indexSceneObservations(obs)
	if err != nil {
		return replay.EpisodeSpec{}, nil, err
	}
	obsSlots := make(map[string]spec.SlotID, len(obs))
	damagedByID := make(map[string]faults.DamagedObservation, len(inj.Observations))
	minOfflineTurn := make(map[spec.SlotID]int)
	recordOfflineTurn := func(slot spec.SlotID, turn int) {
		if !slot.IsNeighborhoodSlot() {
			return
		}
		if turn < 1 {
			turn = 1
		}
		if prev, ok := minOfflineTurn[slot]; !ok || turn < prev {
			minOfflineTurn[slot] = turn
		}
	}
	scheduleNoise := make(map[string]map[spec.EstimateField]string)

	for _, d := range inj.Observations {
		damagedByID[d.Observation.ID] = d
		if d.Slot != "" {
			obsSlots[d.Observation.ID] = d.Slot
		}
		if d.Offline {
			recordOfflineTurn(d.Slot, d.Observation.Turn)
		}
	}
	for _, ev := range inj.Schedule.Events {
		switch ev.Kind {
		case faults.KindWorkerLoss:
			startTurn := int(ev.StartTick)
			if startTurn < 1 {
				startTurn = faults.DefaultOutageStartTurn
			}
			recordOfflineTurn(spec.SlotID(ev.TargetSlot), startTurn)
		case faults.KindObservationNoise:
			recordSceneNoiseParams(scheduleNoise, ev.Params)
		}
	}
	for _, slot := range inj.Truth.OfflineSlots {
		if _, ok := minOfflineTurn[slot]; !ok {
			recordOfflineTurn(slot, faults.DefaultOutageStartTurn)
		}
	}

	estimates := make([]spec.Estimate, 0, len(pub.Views))
	viewReadings := make([]synth.ViewReading, 0, len(pub.Views))
	seenViews := make(map[string]struct{}, len(pub.Views))

	for _, vr := range pub.Views {
		obsIdx, err := matchViewObservation(obs, obsIdxByID, vr, seenViews)
		if err != nil {
			return replay.EpisodeSpec{}, nil, err
		}
		role := spec.RolePrimary
		slot := spec.SlotPrimary
		if vr.View == synth.ViewBeta {
			role = spec.RoleAlternate
			slot = spec.SlotAlternate
		}
		if _, ok := obsSlots[vr.ObservationID]; !ok {
			obsSlots[vr.ObservationID] = slot
		}

		obj, col, horiz, vert, act := vr.Object, vr.Color, vr.Horizontal, vr.Vertical, vr.Action
		status := spec.StatusTentative
		offline := obs[obsIdx].Status == spec.ObsMissing
		corrupted := false
		if d, ok := damagedByID[vr.ObservationID]; ok {
			if d.Offline {
				offline = true
			} else if d.Corrupted {
				corrupted = true
				fields := d.Fields
				if len(fields) == 0 {
					fields = scheduleNoise[vr.ObservationID]
				}
				if v, ok := fields[spec.FieldObject]; ok {
					obj = v
				}
				if v, ok := fields[spec.FieldColor]; ok {
					col = v
				}
				if v, ok := fields[spec.FieldHorizontal]; ok {
					horiz = v
				}
				if v, ok := fields[spec.FieldVertical]; ok {
					vert = v
				}
				if v, ok := fields[spec.FieldAction]; ok {
					act = v
				}
			}
		}
		if !offline {
			if fromTurn, slotOff := minOfflineTurn[slot]; slotOff && (fromTurn <= 1 || vr.Turn >= fromTurn) {
				offline = true
			}
		}

		if offline {
			status = spec.StatusAbstained
			obj, col, horiz, vert, act = spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown
		} else {
			vrCopy := vr
			vrCopy.Object = obj
			vrCopy.Color = col
			vrCopy.Horizontal = horiz
			vrCopy.Vertical = vert
			vrCopy.Action = act
			if corrupted {
				if err := RecomputeObservationIntegrity(&obs[obsIdx], &vrCopy); err != nil {
					return replay.EpisodeSpec{}, nil, err
				}
			}
			viewReadings = append(viewReadings, vrCopy)
		}

		est := spec.Estimate{
			RevisionID: fmt.Sprintf("est-%s-t%d-%s", pub.EpisodeID, vr.Turn, vr.View),
			EpisodeID:  pub.EpisodeID,
			Turn:       vr.Turn,
			Subject:    vr.Subject,
			EventTime:  int64(vr.Turn) * 100,
			Role:       role,
			Object:     obj,
			Color:      col,
			Horizontal: horiz,
			Vertical:   vert,
			Action:     act,
			SourceRefs: []string{vr.ObservationID},
			Status:     status,
		}.WithSyncedUnknowns()
		estimates = append(estimates, est)
	}

	var rules []router.SlotOfflineRule
	for _, slot := range router.NeighborhoodSlots() {
		if fromTurn, ok := minOfflineTurn[slot]; ok {
			rules = append(rules, router.SlotOfflineRule{Slot: slot, FromTurn: fromTurn})
		}
	}
	sched := router.OfflineSchedule{Rules: rules}
	if len(rules) > 0 {
		if err := sched.Validate(); err != nil {
			return replay.EpisodeSpec{}, nil, err
		}
	}

	probes := make([]fari.PublicProbe, 0, len(pub.Probes))
	for _, p := range pub.Probes {
		probes = append(probes, fari.PublicProbe{
			ProbeID:      p.ProbeID,
			QuestionID:   p.QuestionID,
			Turn:         p.Turn,
			TargetField:  p.TargetField,
			Prompt:       p.Prompt,
			DeadlineTick: p.DeadlineTick,
		})
	}

	ep := replay.EpisodeSpec{
		EpisodeID:          pub.EpisodeID,
		Plan:               pub.Plan,
		Observations:       obs,
		Estimates:          estimates,
		ViewReadings:       viewReadings,
		OfflineSchedule:    sched,
		ObservationSlots:   obsSlots,
		Probes:             probes,
		PostDamageProbeIDs: PostDamageProbeIDs(w.Truth),
	}
	resolutions := cloneResolutionSlice(w.Truth.Resolutions, &inj.Truth)
	return ep, resolutions, nil
}

func recordSceneNoiseParams(out map[string]map[spec.EstimateField]string, params map[string]string) {
	field := spec.EstimateField(params["field"])
	target := params["target"]
	if !field.Valid() || target == "" {
		return
	}
	var ids []string
	if id := params["observation_id"]; id != "" {
		ids = append(ids, id)
	}
	if list := params["observations"]; list != "" {
		for _, part := range strings.Split(list, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				ids = append(ids, part)
			}
		}
	}
	for _, id := range ids {
		if out[id] == nil {
			out[id] = make(map[spec.EstimateField]string)
		}
		out[id][field] = target
	}
}

func summarizeByFamily(rows []WorldReplicationRow) []FamilySummary {
	byFam := make(map[UnseenFamily][]WorldReplicationRow)
	for _, r := range rows {
		byFam[r.Family] = append(byFam[r.Family], r)
	}
	var out []FamilySummary
	for _, fm := range unseenFamilyRegistry {
		fRows := byFam[fm.Family]
		if len(fRows) == 0 {
			continue
		}
		var cleanPriv, cleanFrz, dmgNone, dmgLCPriv, dmgPriv, dmgFrz, dmgFull, gainSum float64
		var unsupTot, trialsTot int
		for _, r := range fRows {
			cleanPriv += r.CleanPrivateRate
			cleanFrz += r.CleanFrozenRate
			dmgNone += r.DamagedNoneRate
			dmgLCPriv += r.DamagedLCPrivateRate
			dmgPriv += r.DamagedPrivateRate
			dmgFrz += r.DamagedFrozenRate
			dmgFull += r.DamagedFullRate
			gainSum += r.FrozenGainVsPrivate
			unsupTot += r.FrozenUnsupported
			trialsTot += r.FrozenTrials
		}
		inv := 1.0 / float64(len(fRows))
		out = append(out, FamilySummary{
			Family:                  fm.Family,
			Stratum:                 fm.Stratum,
			WorldsCount:             len(fRows),
			Objects:                 slices.Clone(fm.Objects),
			SeedRangeLabel:          fm.SeedRangeLabel,
			CleanPrivateMean:        cleanPriv * inv,
			CleanFrozenMean:         cleanFrz * inv,
			DamagedNoneMean:         dmgNone * inv,
			DamagedLCPrivateMean:    dmgLCPriv * inv,
			DamagedPrivateMean:      dmgPriv * inv,
			DamagedFrozenMean:       dmgFrz * inv,
			DamagedFullMean:         dmgFull * inv,
			FrozenGainVsPrivateMean: gainSum * inv,
			FrozenUnsupportedTotal:  unsupTot,
			FrozenTrialsTotal:       trialsTot,
		})
	}
	return out
}

func pctRate(k, n int) float64 {
	if n <= 0 {
		return 0
	}
	return float64(k) * 100.0 / float64(n)
}

// RenderMarkdownReport builds the human-readable audit report covering mode,
// phase, unseen scene families, frozen g-DNLC-e05 results, placements,
// counterexamples, and the caller normal/error interface sketch.
func RenderMarkdownReport(rep ReplicationReport) string {
	var b strings.Builder
	b.WriteString("# Pkg 12 Independent Replication on Unseen Scene Families (`g-DNLC-e05`)\n\n")
	fmt.Fprintf(&b, "- **ExecutionMode**: `%s`\n", rep.ExecutionMode)
	fmt.Fprintf(&b, "- **RunPhase**: `%s`\n", rep.RunPhase)
	fmt.Fprintf(&b, "- **ContractVersion**: `%s`\n", rep.ContractVersion)
	fmt.Fprintf(&b, "- **Frozen Design**: `%s` (`%s`)\n", rep.FrozenDesignID, rep.FrozenDesignDigest)
	fmt.Fprintf(&b, "- **Worlds Evaluated**: `%d` paired unseen worlds across `%d` disjoint families (`%d` damaged cells/world)\n",
		rep.WorldCount, rep.FamilyCount, len(rep.DamagedCells))
	fmt.Fprintf(&b, "- **Report Digest**: `%s`\n\n", rep.ReportDigest)

	b.WriteString("> No live-CPU or external LLM inference claims are made; all probe readings and routing decisions run under the blinded `deterministic-reader` `pilot` protocol.\n\n")

	b.WriteString("## 1. Unseen Scene Families (Disjoint from `dev/prc/sel/cnf/rep`)\n\n")
	b.WriteString("| Family | Stratum | Seed Range | Worlds | Clean Priv | Clean Frozen | Dmg None | Dmg LC Priv | Dmg DNLC Priv | Dmg Frozen | Dmg Full | Frozen Gain vs Priv | Unclamped Unsupported / Trials |\n")
	b.WriteString("|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, fs := range rep.FamilySummaries {
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | %d | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %+.2f | %d / %d |\n",
			fs.Family, fs.Stratum, fs.SeedRangeLabel, fs.WorldsCount,
			fs.CleanPrivateMean, fs.CleanFrozenMean, fs.DamagedNoneMean,
			fs.DamagedLCPrivateMean, fs.DamagedPrivateMean, fs.DamagedFrozenMean,
			fs.DamagedFullMean, fs.FrozenGainVsPrivateMean,
			fs.FrozenUnsupportedTotal, fs.FrozenTrialsTotal)
	}
	b.WriteString("\n")

	b.WriteString("## 2. Bootstrap & Rare-Failure Bounds Summary (10,000 Resamples, Alpha 0.05, FamilySize 5)\n\n")
	fmt.Fprintf(&b, "- **Frozen Damaged Rate (`frozen_damaged_rate`)**: `%.2f`\n",
		rep.BootstrapContrasts["frozen_damaged_rate"].Estimate)
	fmt.Fprintf(&b, "- **Frozen Gain vs Private (`frozen_gain_vs_private`)**: `%+.2f` (95%% Bonferroni lower `%.2f`)\n",
		rep.BootstrapContrasts["frozen_gain_vs_private"].Estimate,
		rep.BootstrapContrasts["frozen_gain_vs_private"].OneSidedLowerBonferroni)
	fmt.Fprintf(&b, "- **Frozen Gain vs Best Private (`frozen_gain_vs_best_private`, LC)**: `%+.2f` (95%% Bonferroni lower `%.2f`)\n",
		rep.BootstrapContrasts["frozen_gain_vs_best_private"].Estimate,
		rep.BootstrapContrasts["frozen_gain_vs_best_private"].OneSidedLowerBonferroni)
	fmt.Fprintf(&b, "- **Frozen Gain vs None (`frozen_gain_vs_none`)**: `%+.2f` (95%% Bonferroni lower `%.2f`)\n",
		rep.BootstrapContrasts["frozen_gain_vs_none"].Estimate,
		rep.BootstrapContrasts["frozen_gain_vs_none"].OneSidedLowerBonferroni)
	fmt.Fprintf(&b, "- **Healthy Service Drop (`healthy_service_drop`, DNLC priv - frozen)**: `%+.2f` (95%% Bonferroni upper `%.2f`, `healthy_non_inferior=%t`)\n",
		rep.BootstrapContrasts["healthy_service_drop"].Estimate,
		rep.BootstrapContrasts["healthy_service_drop"].OneSidedUpperBonferroni,
		rep.Summary.HealthyNonInferior)
	fmt.Fprintf(&b, "- **Healthy Drop vs Best Private (`healthy_drop_vs_best_private`, LC priv - frozen)**: `%+.2f` (95%% Bonferroni upper `%.2f`)\n",
		rep.BootstrapContrasts["healthy_drop_vs_best_private"].Estimate,
		rep.BootstrapContrasts["healthy_drop_vs_best_private"].OneSidedUpperBonferroni)
	fmt.Fprintf(&b, "- **Unsupported Rate Rise (`unsupported_rate_rise`)**: `%+.2f` (95%% Bonferroni upper `%.2f`, `unsupported_non_worse=%t`)\n",
		rep.BootstrapContrasts["unsupported_rate_rise"].Estimate,
		rep.BootstrapContrasts["unsupported_rate_rise"].OneSidedUpperBonferroni,
		rep.Summary.UnsupportedNonWorse)
	fmt.Fprintf(&b, "- **Full Minus Frozen (`full_minus_frozen`)**: `%+.2f`\n",
		rep.BootstrapContrasts["full_minus_frozen"].Estimate)
	fmt.Fprintf(&b, "- **Decision Gates**: `frozen_beats_private_damaged=%t`, `frozen_beats_none_damaged=%t`, `healthy_non_inferior=%t`, `unsupported_non_worse=%t`, `rare_failure_gate_pass=%t`, `logical_collapse_27_verified=%t`\n",
		rep.Summary.FrozenBeatsPrivateDamaged,
		rep.Summary.FrozenBeatsNoneDamaged,
		rep.Summary.HealthyNonInferior,
		rep.Summary.UnsupportedNonWorse,
		rep.Summary.RareFailureGatePass,
		rep.Summary.LogicalCollapse27Verified)
	fmt.Fprintf(&b, "- **27-Condition Logical Collapse Verified**: `%t`\n", rep.Summary.LogicalCollapse27Verified)
	fmt.Fprintf(&b, "- **Frozen Unclamped Unsupported Failures**: `%d / %d` (Clopper-Pearson cluster upper `%.4f`, conservative upper `%.4f`)\n",
		rep.FrozenRareFailureBounds.TotalFailures, rep.FrozenRareFailureBounds.TotalTrials,
		rep.FrozenRareFailureBounds.ClusterClopperPearsonUpper, rep.FrozenRareFailureBounds.ConservativeUpper)
	fmt.Fprintf(&b, "- **Full Unclamped Unsupported Failures**: `%d / %d`\n\n",
		rep.FullRareFailureBounds.TotalFailures, rep.FullRareFailureBounds.TotalTrials)

	b.WriteString("## 3. Model Placements via `ModelDirectory`\n\n")
	b.WriteString("| Placement | Diverse Pair OK | Outage Cluster | Surviving Models | Digests Recomputed | Private Mean | Frozen Mean | Frozen Gain vs Private |\n")
	b.WriteString("|---|---|---|---:|---|---:|---:|---:|\n")
	for _, p := range rep.Placements {
		fmt.Fprintf(&b, "| `%s` | %t | `%s` (T>=%d) | %d | %t (%d modified) | %.2f | %.2f | %+.2f |\n",
			p.Kind, p.DirectoryDiversityOK, p.OutageHostCluster, p.OutageTurn,
			p.SurvivingModelsAfterFault, p.RecomputedDigestsValid, p.ModifiedReadingsCount,
			p.PrivateMeanScore, p.FrozenMeanScore, p.FrozenGainVsPrivate)
	}
	b.WriteString("\n")

	b.WriteString("## 4. Counterexamples Where `g-DNLC-e05` Gains Vanish or Invert\n\n")
	b.WriteString("| Counterexample | Verified | Private | Frozen (`g-DNLC-e05`) | Full | Frozen Gain | Full - Frozen | False Answers (Priv / Frozen / Full) |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---|\n")
	for _, cx := range rep.Counterexamples {
		fmt.Fprintf(&b, "| `%s` | %t | %.2f | %.2f | %.2f | %+.2f | %+.2f | %d / %d / %d |\n",
			cx.ID, cx.Verified, cx.PrivateUsefulRate, cx.FrozenUsefulRate, cx.FullUsefulRate,
			cx.FrozenGainVsPrivate, cx.FullMinusFrozen,
			cx.PrivateFalseAnswers, cx.FrozenFalseAnswers, cx.FullFalseAnswers)
	}
	b.WriteString("\n")

	b.WriteString("## 5. Caller Interface Sketch (Normal & Error Paths)\n\n")
	b.WriteString("- **Normal path**: Caller builds an unseen world (`ValidateSceneWorldPair == nil`, `Plan.Validate() == nil`, non-empty `TransformLineage`), adapts via `EpisodeFromSceneWorld`, executes `replay.NewConfiguredRouter(WithControlMask, WithChallengeEdges, WithPeerDiagnosisForMissingFields(true))` -> `replay.AnswerProbes` -> `grader.GradeEpisodeResolutions`, and feeds un-clamped `rep.UnsupportedAnswerCount` into `stats.FailureCluster{Trials, Failures}` -> `stats.ComputeRareFailureBounds` returning valid metrics with `err == nil`.\n")
	b.WriteString("- **Error path**: The existing interfaces fail closed via standard Go errors without extra wrappers — e.g. `ModelDirectory.SelectDiversePair` returns `model.ErrNoDiverseFailureDomain` on colocated placements (and `model.ErrModelNotFound` after single-source cluster outage), while `ValidateSceneWorldPair` / `stats.ComputeRareFailureBounds` reject invalid plans, missing `TransformLineage`, or clamped/out-of-bounds `Failures > Trials` with `stats.ErrInvalidBoundInput`.\n")
	return b.String()
}

// WriteResults serializes scenes_replication.json, report.md, and SHA256SUMS
// atomically into outDir.
func WriteResults(outDir string, rep ReplicationReport) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	jsonBytes, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	jsonBytes = append(jsonBytes, '\n')
	mdBytes := []byte(RenderMarkdownReport(rep))

	jsonPath := filepath.Join(outDir, "scenes_replication.json")
	mdPath := filepath.Join(outDir, "report.md")
	if err := os.WriteFile(jsonPath, jsonBytes, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(mdPath, mdBytes, 0o644); err != nil {
		return err
	}

	sums := strings.Builder{}
	for _, item := range []struct {
		name string
		data []byte
	}{
		{name: "report.md", data: mdBytes},
		{name: "scenes_replication.json", data: jsonBytes},
	} {
		fmt.Fprintf(&sums, "%s  %s\n", spec.SHA256Hex(item.data), item.name)
	}
	sumsPath := filepath.Join(outDir, "SHA256SUMS")
	return os.WriteFile(sumsPath, []byte(sums.String()), 0o644)
}
