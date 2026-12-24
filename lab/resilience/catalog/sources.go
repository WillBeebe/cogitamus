package catalog

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func loadSpecManifest(repoRoot string) (spec.Manifest, string, error) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, spec.SpecManifestRelPath))
	if err != nil {
		return spec.Manifest{}, "", err
	}
	var m spec.Manifest
	if err := spec.DecodeValidated(raw, &m); err != nil {
		return spec.Manifest{}, "", err
	}
	histRaw, err := os.ReadFile(filepath.Join(repoRoot, spec.HistoricalManifestPath))
	if err != nil {
		return spec.Manifest{}, "", err
	}
	return m, spec.SHA256Hex(histRaw), nil
}

type manifestIndex map[string]ArtifactDigest

func loadAndVerifyManifests(repoRoot string, maxHashBytes int64) (manifestIndex, map[string]SHA256CheckReport, error) {
	requiredManifests := []string{
		"lab/resilience/cmd/resilience-replay/testdata/SHA256SUMS",
		"lab/resilience/world/historical/testdata/SHA256SUMS",
		"lab/resilience/study/results/matrix21/SHA256SUMS",
		"lab/resilience/study/results/screen113/SHA256SUMS",
		"lab/resilience/study/results/baselines/SHA256SUMS",
		"lab/resilience/study/results/manifest/SHA256SUMS",
		"lab/resilience/topology/results/slot6/SHA256SUMS",
		"lab/resilience/topology/results/trefoil18/SHA256SUMS",
		"lab/resilience/topology/results/capacity/SHA256SUMS",
		"lab/resilience/visual/results/SHA256SUMS",
		"lab/resilience/transfer/books/results/SHA256SUMS",
		"lab/resilience/transfer/runtime/results/SHA256SUMS",
		"lab/resilience/transfer/scenes/results/SHA256SUMS",
		"lab/resilience/transfer/vinyl/results/SHA256SUMS",
	}
	idx := make(manifestIndex)
	reports := make(map[string]SHA256CheckReport, len(requiredManifests))
	for _, mf := range requiredManifests {
		rep, err := VerifySHA256SUMSFile(repoRoot, mf, maxHashBytes)
		if err != nil {
			return nil, nil, fmt.Errorf("verify %s: %w", mf, err)
		}
		if len(rep.Failures) > 0 {
			return nil, nil, fmt.Errorf("%w: %s failures: %s", ErrAuditFailed, mf, strings.Join(rep.Failures, "; "))
		}
		reports[mf] = rep
		baseDir := filepath.Dir(mf)
		for _, ent := range rep.Entries {
			repoRel := filepath.ToSlash(filepath.Join(baseDir, ent.RelTarget))
			idx[repoRel] = ArtifactDigest{
				Path:         repoRel,
				SHA256:       ent.ExpectedHex,
				ManifestPath: mf,
				SizeBytes:    ent.SizeBytes,
				Hashed:       ent.Hashed,
			}
		}
	}
	return idx, reports, nil
}

func mustDigest(idx manifestIndex, relPath string) ArtifactDigest {
	if d, ok := idx[relPath]; ok {
		return d
	}
	return ArtifactDigest{Path: relPath}
}

// --- Primary artifact JSON/CSV schemas & loaders ---

type goldenReportSummary struct {
	Schema         string `json:"schema"`
	ManifestDigest string `json:"manifest_digest"`
	Golden         struct {
		LogicalConditions        int  `json:"logical_conditions"`
		DistinctExecutions       int  `json:"distinct_executions"`
		AllIn113                 bool `json:"all_in_113"`
		EquivalenceProofVerified bool `json:"equivalence_proof_verified"`
		UniqueReceiptCheck       bool `json:"unique_receipt_check"`
		Fork                     struct {
			DigestsDiverge bool `json:"digests_diverge"`
		} `json:"fork"`
		NegativeControls struct {
			EchoRejected      bool `json:"echo_rejected"`
			ReversalPreserved bool `json:"reversal_preserved"`
		} `json:"negative_controls"`
		OfflineRegrade struct {
			ModelAccessDisabled bool `json:"model_access_disabled"`
		} `json:"offline_regrade"`
	} `json:"golden"`
	Historical struct {
		ManifestSHA256 string `json:"manifest_sha256"`
		VerifiedFiles  int    `json:"verified_files"`
	} `json:"historical"`
	Audit struct {
		ASTViolations   int      `json:"ast_violations"`
		GlobalRandFiles []string `json:"global_rand_files"`
	} `json:"audit"`
}

func loadGoldenReport(repoRoot string, idx manifestIndex) (goldenReportSummary, error) {
	rel := "lab/resilience/cmd/resilience-replay/testdata/golden_report.json"
	if _, ok := idx[rel]; !ok {
		return goldenReportSummary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out goldenReportSummary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return goldenReportSummary{}, err
	}
	return out, nil
}

type matrix21Summary struct {
	Schema         string `json:"schema"`
	ManifestDigest string `json:"manifest_digest"`
	Invariants     struct {
		CellsCount              int  `json:"cells_count"`
		Damaged12CellCount      int  `json:"damaged_12_cell_count"`
		TotalLogicalExecutions  int  `json:"total_logical_executions"`
		TotalDistinctExecutions int  `json:"total_distinct_executions"`
		AllIn113                bool `json:"all_in_113"`
		AllMobiusExact          bool `json:"all_mobius_exact"`
	} `json:"invariants"`
	Damaged12Panel struct {
		BaselineCondition struct {
			UsefulRate float64 `json:"useful_rate"`
		} `json:"baseline_condition"`
		PrivateDNLC struct {
			UsefulRate float64 `json:"useful_rate"`
		} `json:"private_dnlc"`
		OverlapDNLC struct {
			UsefulRate float64 `json:"useful_rate"`
		} `json:"overlap_dnlc"`
		Routing struct {
			Overlap struct {
				Surplus float64 `json:"surplus"`
			} `json:"overlap"`
			Private struct {
				Surplus float64 `json:"surplus"`
			} `json:"private"`
			OverlapGain float64 `json:"overlap_gain"`
		} `json:"routing"`
		DamageVsClean struct {
			DamageAdvantage float64 `json:"damage_advantage"`
		} `json:"damage_vs_clean"`
	} `json:"damaged_12_panel"`
	Decision struct {
		Superadditive       bool `json:"superadditive"`
		ExchangeAddsValue   bool `json:"exchange_adds_value"`
		ResilienceImproved  bool `json:"resilience_improved"`
		HealthyNonInferior  bool `json:"healthy_non_inferior"`
		UnsupportedNonWorse bool `json:"unsupported_non_worse"`
		WorthAdvancing      bool `json:"worth_advancing"`
	} `json:"decision"`
	CopiedObs struct {
		DiagnosticPassed bool `json:"diagnostic_passed"`
		Results          []struct {
			Regime          string  `json:"regime"`
			UsefulRateDelta float64 `json:"useful_rate_delta"`
			Independent     struct {
				UsefulRate float64 `json:"useful_rate"`
			} `json:"independent"`
			Copied struct {
				UsefulRate       float64 `json:"useful_rate"`
				MaxDistinctRoots int     `json:"max_distinct_roots"`
			} `json:"copied"`
		} `json:"results"`
	} `json:"copied_observation"`
	PerfectSource struct {
		AnswerableIntact   int     `json:"answerable_intact"`
		UsefulCount        int     `json:"useful_count"`
		UsefulRate         float64 `json:"useful_rate"`
		ReaderFailureCount int     `json:"reader_failure_count"`
	} `json:"perfect_source"`
}

func loadMatrix21(repoRoot string, idx manifestIndex) (matrix21Summary, error) {
	rel := "lab/resilience/study/results/matrix21/matrix21.canonical.json"
	if _, ok := idx[rel]; !ok {
		return matrix21Summary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out matrix21Summary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return matrix21Summary{}, err
	}
	return out, nil
}

type screen113Summary struct {
	DesignCount       int
	PrivateUseful     float64
	BestSparseID      string
	BestSparseUseful  float64
	CompleteUseful    float64
	PrivatePeerBytes  float64
	SparsePeerBytes   float64
	CompletePeerBytes float64
	DeltaDC           float64
	DeltaDN           float64
	GainVsPrivate     float64
}

func loadScreen113(repoRoot string, idx manifestIndex) (screen113Summary, error) {
	designRel := "lab/resilience/study/results/screen113/design_summary.csv"
	edgeRel := "lab/resilience/study/results/screen113/edge_additions.csv"
	if _, ok := idx[designRel]; !ok {
		return screen113Summary{}, fmt.Errorf("missing verified digest for %s", designRel)
	}
	if _, ok := idx[edgeRel]; !ok {
		return screen113Summary{}, fmt.Errorf("missing verified digest for %s", edgeRel)
	}

	rows, err := readCSVRecords(filepath.Join(repoRoot, designRel))
	if err != nil {
		return screen113Summary{}, err
	}
	out := screen113Summary{
		DesignCount:  len(rows),
		BestSparseID: "g-DNLC-e05",
	}
	for _, r := range rows {
		id := r["design_id"]
		u, err := strconv.ParseFloat(r["mean_useful_rate"], 64)
		if err != nil {
			return screen113Summary{}, err
		}
		pb, err := strconv.ParseFloat(r["mean_total_peer_bytes"], 64)
		if err != nil {
			return screen113Summary{}, err
		}
		switch id {
		case "g-DNLC-e00":
			out.PrivateUseful = u
			out.PrivatePeerBytes = pb
		case "g-DNLC-e05":
			out.BestSparseUseful = u
			out.SparsePeerBytes = pb
		case "g-DNLC-e3f":
			out.CompleteUseful = u
			out.CompletePeerBytes = pb
		}
	}
	out.GainVsPrivate = out.BestSparseUseful - out.PrivateUseful

	edgeRows, err := readCSVRecords(filepath.Join(repoRoot, edgeRel))
	if err != nil {
		return screen113Summary{}, err
	}
	var sumDC, sumDN float64
	var cntDC, cntDN int
	for _, r := range edgeRows {
		d, err := strconv.ParseFloat(r["delta_useful_rate"], 64)
		if err != nil {
			return screen113Summary{}, err
		}
		switch r["added_edge"] {
		case "D-C":
			sumDC += d
			cntDC++
		case "D-N":
			sumDN += d
			cntDN++
		}
	}
	if cntDC > 0 {
		out.DeltaDC = sumDC / float64(cntDC)
	}
	if cntDN > 0 {
		out.DeltaDN = sumDN / float64(cntDN)
	}
	return out, nil
}

type baselinesArmMetric struct {
	UsefulRate float64 `json:"useful_rate"`
}

type baselinesSummary struct {
	ReportDigest string `json:"report_digest"`
	SchemaOnly   struct {
		LegacySingleAxis struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"legacy_single_axis"`
		ExplicitHorizontal struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"explicit_horizontal"`
		SeparatedTwoAxis struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"separated_two_axis"`
		SeparatedTwoAxisDNLCOverlap struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"separated_two_axis_dnlc_overlap"`
		ExplicitHorizontalGainVsLegacy float64 `json:"explicit_horizontal_gain_vs_legacy"`
		PureSchemaGainTwoAxisVsLegacy  float64 `json:"pure_schema_gain_two_axis_vs_legacy"`
		CooperationGainBeyondTwoAxis   float64 `json:"cooperation_gain_beyond_two_axis"`
	} `json:"schema_only"`
	SpendSavings struct {
		EmptyPrivate struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"empty_private"`
		JointDNLCOverlap struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"joint_dnlc_overlap"`
		SingleReaderReconsider struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"single_reader_reconsider"`
		RepeatedReaderNaive struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"repeated_reader_naive"`
		RepeatedReaderOriginVote struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"repeated_reader_origin_vote"`
		EchoVote struct {
			NaiveFalseAnswers        int  `json:"naive_false_answers"`
			OriginRestrictedFalseAns int  `json:"origin_restricted_false_answers"`
			OriginVotesCappedPerRoot bool `json:"origin_votes_capped_per_root"`
		} `json:"echo_vote"`
	} `json:"spend_savings"`
	MeasurementProbes struct {
		IntactReference struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"intact_reference"`
		EmptyMemory struct {
			Metrics struct {
				UsefulRate         float64 `json:"useful_rate"`
				SafeAbstentionRate float64 `json:"safe_abstention_rate"`
				FalseAnswerCount   int     `json:"false_answer_count"`
			} `json:"metrics"`
		} `json:"empty_memory"`
		ShuffledHistory struct {
			Metrics struct {
				UsefulRate             float64 `json:"useful_rate"`
				FalseAnswerCount       int     `json:"false_answer_count"`
				UnsupportedAnswerCount int     `json:"unsupported_answer_count"`
			} `json:"metrics"`
		} `json:"shuffled_history"`
		CopiedObservationsEchoAware struct {
			Metrics baselinesArmMetric `json:"metrics"`
		} `json:"copied_observations_echo_aware"`
		PerfectMemoryDiagnostic struct {
			DiagnosticOnly bool               `json:"diagnostic_only"`
			Metrics        baselinesArmMetric `json:"metrics"`
		} `json:"perfect_memory_diagnostic"`
		ShuffledTurnDropPP     float64 `json:"shuffled_turn_drop_pp"`
		CopiedImpactVsIntactPP float64 `json:"copied_impact_vs_intact_pp"`
	} `json:"measurement_probes"`
	PlaceboStress struct {
		MovingCup struct {
			PlaceboGainVsPrivate float64 `json:"placebo_gain_vs_private"`
			OverlapGainVsPrivate float64 `json:"overlap_gain_vs_private"`
			RelevantVsMismatchPP float64 `json:"relevant_vs_mismatch_pp"`
			ZeroSpuriousGainOK   bool    `json:"zero_spurious_gain_ok"`
			MismatchStats        struct {
				RepairsLostVsRelevant int `json:"repairs_lost_vs_relevant"`
				SpuriousDisputes      int `json:"spurious_disputes"`
			} `json:"mismatch_stats"`
			FieldMismatchedStrict struct {
				Metrics baselinesArmMetric `json:"metrics"`
			} `json:"field_mismatched_strict"`
		} `json:"moving_cup"`
		Synth struct {
			PlaceboGainVsPrivate float64 `json:"placebo_gain_vs_private"`
			OverlapGainVsPrivate float64 `json:"overlap_gain_vs_private"`
			RelevantVsMismatchPP float64 `json:"relevant_vs_mismatch_pp"`
			ZeroSpuriousGainOK   bool    `json:"zero_spurious_gain_ok"`
			MismatchStats        struct {
				RepairsLostVsRelevant int `json:"repairs_lost_vs_relevant"`
				SpuriousDisputes      int `json:"spurious_disputes"`
			} `json:"mismatch_stats"`
			FieldMismatchedStrict struct {
				Metrics baselinesArmMetric `json:"metrics"`
			} `json:"field_mismatched_strict"`
		} `json:"synth"`
	} `json:"placebo_stress"`
}

func loadBaselines(repoRoot string, idx manifestIndex) (baselinesSummary, error) {
	rel := "lab/resilience/study/results/baselines/baselines.canonical.json"
	if _, ok := idx[rel]; !ok {
		return baselinesSummary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out baselinesSummary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return baselinesSummary{}, err
	}
	return out, nil
}

type manifestSummary struct {
	ManifestDigest     string `json:"manifest_digest"`
	AccordGateID       string `json:"accord_gate_id"`
	AccordQuorumDigest string `json:"accord_quorum_digest"`
	AccordApproved     bool   `json:"accord_approved"`
	PaidCallBudget     struct {
		WorldsN          int `json:"worlds_n"`
		TotalCallCeiling int `json:"total_call_ceiling"`
	} `json:"paid_call_budget"`
	PowerPlan struct {
		SelectedN           int     `json:"selected_n"`
		TargetPower         float64 `json:"target_power"`
		AchievedTargetPower bool    `json:"achieved_target_power"`
	} `json:"power_plan"`
	FrozenCompetitors struct {
		BestSparseGraph struct {
			DesignID        string  `json:"design_id"`
			CanonicalDigest string  `json:"canonical_digest"`
			SelectionScore  float64 `json:"selection_score"`
		} `json:"best_sparse_graph"`
	} `json:"frozen_competitors"`
	SelectionSummary struct {
		SurplusOverlap struct {
			Estimate                float64 `json:"estimate"`
			OneSidedLowerBonferroni float64 `json:"one_sided_lower_bonferroni"`
		} `json:"surplus_overlap"`
		OverlapGain struct {
			Estimate                float64 `json:"estimate"`
			OneSidedLowerBonferroni float64 `json:"one_sided_lower_bonferroni"`
		} `json:"overlap_gain"`
		DamageAdvantage struct {
			Estimate                float64 `json:"estimate"`
			OneSidedLowerBonferroni float64 `json:"one_sided_lower_bonferroni"`
		} `json:"damage_advantage"`
		Decision struct {
			WorthAdvancing bool `json:"worth_advancing"`
		} `json:"decision"`
	} `json:"selection_summary"`
}

func loadConfirmationManifest(repoRoot string, idx manifestIndex) (manifestSummary, error) {
	rel := "lab/resilience/study/results/manifest/confirmation_manifest.canonical.json"
	if _, ok := idx[rel]; !ok {
		return manifestSummary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out manifestSummary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return manifestSummary{}, err
	}
	return out, nil
}

type slot6Summary struct {
	Kappas        map[string]int
	SubsetRows    int
	TravAgreedAll bool
}

func loadSlot6(repoRoot string, idx manifestIndex) (slot6Summary, error) {
	rel := "lab/resilience/topology/results/slot6/loss_summary.csv"
	if _, ok := idx[rel]; !ok {
		return slot6Summary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	rows, err := readCSVRecords(filepath.Join(repoRoot, rel))
	if err != nil {
		return slot6Summary{}, err
	}
	out := slot6Summary{
		Kappas:        make(map[string]int),
		SubsetRows:    len(rows),
		TravAgreedAll: true,
	}
	for _, r := range rows {
		if r["all_traversals_agreed"] != "true" {
			out.TravAgreedAll = false
		}
		if r["loss_count"] == "0" {
			k, err := strconv.Atoi(r["min_surviving_vertex_cut"])
			if err != nil {
				return slot6Summary{}, err
			}
			out.Kappas[r["topology_kind"]] = k
		}
	}
	return out, nil
}

type trefoil18Summary struct {
	ReportDigest string `json:"report_digest"`
	Trefoil      struct {
		Invariants struct {
			VertexCount int `json:"vertex_count"`
			EdgeCount   int `json:"edge_count"`
			ExactKappa  int `json:"exact_kappa"`
		} `json:"invariants"`
		Catalog struct {
			TotalStates               int  `json:"total_states"`
			NonEmptySubsets           int  `json:"non_empty_subsets"`
			AllThrough4Connected      bool `json:"all_through_4_connected"`
			CrossValidationMismatches int  `json:"cross_validation_mismatches"`
		} `json:"catalog"`
	} `json:"trefoil"`
	CentralHub struct {
		Invariants struct {
			ExactKappa int `json:"exact_kappa"`
		} `json:"invariants"`
	} `json:"central_hub"`
	CapacityComparison struct {
		Entries []struct {
			TopologyName             string `json:"topology_name"`
			CapacityMode             string `json:"capacity_mode"`
			HealthyCongestionBlocked int    `json:"healthy_congestion_blocked"`
			HealthyServiceableTasks  int    `json:"healthy_serviceable_tasks"`
		} `json:"entries"`
	} `json:"capacity_comparison"`
	MacroDrills struct {
		SharedProviderXYZ []struct {
			ScenarioID               string  `json:"scenario_id"`
			Connected                bool    `json:"connected"`
			ServiceableTasks         int     `json:"serviceable_tasks"`
			StrandedFraction         float64 `json:"stranded_service_fraction"`
			CounterexampleConnNoEvid bool    `json:"counterexample_connected_zero_evidence"`
		} `json:"shared_provider_xyz"`
	} `json:"macro_drills"`
}

func loadTrefoil18(repoRoot string, idx manifestIndex) (trefoil18Summary, error) {
	rel := "lab/resilience/topology/results/trefoil18/trefoil18.canonical.json"
	if _, ok := idx[rel]; !ok {
		return trefoil18Summary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out trefoil18Summary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return trefoil18Summary{}, err
	}
	return out, nil
}

type capacityExpBSim struct {
	TopologyAnalysis struct {
		Connected bool `json:"connected"`
	} `json:"topology_analysis"`
	DeliveredBytes         int     `json:"delivered_bytes"`
	DroppedBytes           int     `json:"dropped_bytes"`
	ExpiredDeadlinePackets int     `json:"expired_deadline_packets"`
	MeanCongestionDelay    float64 `json:"mean_congestion_delay_ticks"`
	SucceededProbes        int     `json:"succeeded_probes"`
	FailedProbes           int     `json:"failed_probes"`
	ProbeOutcomes          []struct {
		FirstMissingPrerequisite *struct {
			Kind string `json:"kind"`
		} `json:"first_missing_prerequisite"`
		AllBlockers []struct {
			Kind string `json:"kind"`
		} `json:"all_blockers"`
	} `json:"probe_outcomes"`
}

type capacitySummary struct {
	CanonicalDigest string `json:"canonical_digest"`
	ExperimentA     struct {
		FactorEffects struct {
			DomainSpreadControlSurvivalGain float64 `json:"domain_spread_control_survival_gain_pct"`
			DomainSpreadUsefulGain          float64 `json:"domain_spread_useful_rate_gain_pct"`
			SeparateLinksEvidenceOnTimeGain float64 `json:"separate_links_evidence_ontime_gain_pct"`
			SeparateLinksRepairUsefulGain   float64 `json:"separate_links_repair_useful_gain_pct"`
		} `json:"factor_effects"`
	} `json:"experiment_a"`
	ExperimentB struct {
		ConnectedHubCongested struct {
			Simulation capacityExpBSim `json:"simulation"`
		} `json:"connected_hub_congested"`
		ConnectedTrefoilBypass struct {
			Simulation capacityExpBSim `json:"simulation"`
		} `json:"connected_trefoil_bypass"`
		ConnectedBridgeCongested struct {
			Simulation capacityExpBSim `json:"simulation"`
		} `json:"connected_bridge_congested"`
		MultiBlockerFailure struct {
			Simulation capacityExpBSim `json:"simulation"`
		} `json:"multi_blocker_failure"`
	} `json:"experiment_b"`
	ExperimentC struct {
		Counterexample1 struct {
			FailedDependencyID    string `json:"failed_dependency_id"`
			PostFaultConnectivity struct {
				Connected bool `json:"connected"`
			} `json:"post_fault_connectivity"`
			PostFaultGradeReport struct {
				AnswerableIntactCount int `json:"answerable_intact_count"`
				UsefulCount           int `json:"useful_count"`
			} `json:"post_fault_grade_report"`
			RepairLadder []struct {
				StepName             string `json:"step_name"`
				DomainCount          int    `json:"domain_count"`
				AnswerableProbes     int    `json:"answerable_probes"`
				WorstCase1DepSupport int    `json:"worst_case_1_dep_supported"`
			} `json:"repair_ladder"`
		} `json:"counterexample_1"`
		Counterexample2 struct {
			PartitionConnectivity struct {
				ComponentCount int `json:"component_count"`
			} `json:"partition_connectivity"`
			LocalProbesTotal         int `json:"local_probes_total"`
			LocalProbesSucceeded     int `json:"local_probes_succeeded"`
			CrossRoomJoinsTotal      int `json:"cross_room_joins_total"`
			CrossRoomSafeAbstentions int `json:"cross_room_safe_abstentions"`
			CrossRoomFalseAnswers    int `json:"cross_room_false_answers"`
		} `json:"counterexample_2"`
	} `json:"experiment_c"`
}

func loadCapacity(repoRoot string, idx manifestIndex) (capacitySummary, error) {
	rel := "lab/resilience/topology/results/capacity/capacity.canonical.json"
	if _, ok := idx[rel]; !ok {
		return capacitySummary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out capacitySummary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return capacitySummary{}, err
	}
	return out, nil
}

type visualSummary struct {
	Schema              string `json:"schema"`
	ExecutionMode       string `json:"execution_mode"`
	RunPhase            string `json:"run_phase"`
	TestdataManifestSHA string `json:"testdata_manifest_sha256"`
	MatchesArchivedJSON bool   `json:"matches_archived_json"`
	SummaryDigest       string `json:"summary_digest"`
	Probe               struct {
		ProbedEndpoints []string `json:"probed_endpoints"`
		Reachable       bool     `json:"reachable"`
		Detail          string   `json:"detail"`
	} `json:"probe"`
	ArmMetrics []struct {
		Study     string  `json:"study"`
		MemoryArm string  `json:"memory_arm"`
		Correct   int     `json:"correct"`
		Total     int     `json:"total"`
		Accuracy  float64 `json:"accuracy"`
	} `json:"arm_metrics"`
	ReaderMetrics []struct {
		ReaderID string  `json:"reader_id"`
		Correct  int     `json:"correct"`
		Total    int     `json:"total"`
		Accuracy float64 `json:"accuracy"`
	} `json:"reader_metrics"`
	CommonSourceConflicts []struct {
		ReaderA string `json:"reader_a"`
		ReaderB string `json:"reader_b"`
		Reason  string `json:"reason"`
	} `json:"common_source_conflicts"`
}

func loadVisual(repoRoot string, idx manifestIndex) (visualSummary, error) {
	rel := "lab/resilience/visual/results/visual_panel.json"
	if _, ok := idx[rel]; !ok {
		return visualSummary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out visualSummary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return visualSummary{}, err
	}
	if len(out.CommonSourceConflicts) == 0 {
		return visualSummary{}, fmt.Errorf("visual_panel.json has empty common_source_conflicts")
	}
	return out, nil
}

type scenesSummary struct {
	ExecutionMode      string `json:"execution_mode"`
	RunPhase           string `json:"run_phase"`
	FrozenDesignID     string `json:"frozen_design_id"`
	FrozenDesignDigest string `json:"frozen_design_digest"`
	WorldCount         int    `json:"world_count"`
	FamilyCount        int    `json:"family_count"`
	ReportDigest       string `json:"report_digest"`
	BootstrapContrasts map[string]struct {
		Estimate                float64 `json:"estimate"`
		OneSidedLowerBonferroni float64 `json:"one_sided_lower_bonferroni"`
		OneSidedUpperBonferroni float64 `json:"one_sided_upper_bonferroni"`
	} `json:"bootstrap_contrasts"`
	FrozenRareFailureBounds struct {
		TotalFailures                   int     `json:"total_failures"`
		TotalTrials                     int     `json:"total_trials"`
		ClusterClopperPearsonUpper      float64 `json:"cluster_clopper_pearson_upper"`
		ClusterClopperPearsonBonferroni float64 `json:"cluster_clopper_pearson_bonferroni"`
		ConservativeUpper               float64 `json:"conservative_upper"`
	} `json:"frozen_rare_failure_bounds"`
	Placements []struct {
		Kind                 string  `json:"kind"`
		DirectoryDiversityOK bool    `json:"directory_diversity_ok"`
		SurvivingModels      int     `json:"surviving_models_after_fault"`
		PrivateMean          float64 `json:"private_mean_score"`
		FrozenMean           float64 `json:"frozen_mean_score"`
		FrozenGainVsPrivate  float64 `json:"frozen_gain_vs_private"`
	} `json:"placements"`
	Counterexamples []struct {
		ID              string  `json:"id"`
		Verified        bool    `json:"verified"`
		PrivateRate     float64 `json:"private_useful_rate"`
		FrozenRate      float64 `json:"frozen_useful_rate"`
		FullRate        float64 `json:"full_useful_rate"`
		FrozenGain      float64 `json:"frozen_gain_vs_private"`
		FullMinusFrozen float64 `json:"full_minus_frozen"`
		PrivateFalse    int     `json:"private_false_answers"`
		FrozenFalse     int     `json:"frozen_false_answers"`
		FullFalse       int     `json:"full_false_answers"`
	} `json:"counterexamples"`
}

func loadScenes(repoRoot string, idx manifestIndex) (scenesSummary, error) {
	rel := "lab/resilience/transfer/scenes/results/scenes_replication.json"
	if _, ok := idx[rel]; !ok {
		return scenesSummary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out scenesSummary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return scenesSummary{}, err
	}
	return out, nil
}

type booksSummary struct {
	Schema     string `json:"schema"`
	SourceRepo string `json:"source_repo"`
	Scales     []struct {
		Scale         int `json:"scale"`
		QueryCount    int `json:"query_count"`
		PassedQueries int `json:"passed_queries"`
		Citations     struct {
			ValidCitations int `json:"valid_citations"`
			TotalCitations int `json:"total_citations"`
		} `json:"citations"`
		Bytes struct {
			MaxContextBytes int `json:"max_context_bytes"`
		} `json:"bytes"`
		Latency struct {
			AvgQueryMS float64 `json:"avg_query_ms"`
		} `json:"latency"`
		Indexing struct {
			BuildMS float64 `json:"build_ms"`
		} `json:"indexing"`
	} `json:"scales"`
}

func loadBooks(repoRoot string, idx manifestIndex) (booksSummary, error) {
	rel := "lab/resilience/transfer/books/results/books_scale.json"
	if _, ok := idx[rel]; !ok {
		return booksSummary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out booksSummary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return booksSummary{}, err
	}
	if len(out.Scales) == 0 {
		return booksSummary{}, fmt.Errorf("books_scale.json has empty scales")
	}
	return out, nil
}

type vinylSummary struct {
	Workload          string  `json:"workload"`
	MinRequiredLeadMS float64 `json:"min_required_lead_ms"`
	Results           []struct {
		Condition string `json:"condition"`
		Strategy  string `json:"strategy"`
		Abstained int    `json:"abstained"`
		Scores    struct {
			Blocks int     `json:"blocks"`
			Valid  int     `json:"valid"`
			Corr   float64 `json:"corr"`
			SNR    float64 `json:"snr"`
		} `json:"scores"`
		FailureMode string `json:"failure_mode"`
	} `json:"results"`
	Summaries []struct {
		Strategy      string  `json:"strategy"`
		MeanCorr      float64 `json:"mean_corr"`
		MinCorr       float64 `json:"min_corr"`
		MinLeadMS     float64 `json:"min_lead_ms"`
		TotalBlocks   int     `json:"total_blocks"`
		TotalValid    int     `json:"total_valid"`
		TotalAbstains int     `json:"total_abstains"`
	} `json:"summaries"`
}

func loadVinyl(repoRoot string, idx manifestIndex) (vinylSummary, error) {
	rel := "lab/resilience/transfer/vinyl/results/vinyl_transfer.json"
	if _, ok := idx[rel]; !ok {
		return vinylSummary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out vinylSummary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return vinylSummary{}, err
	}
	return out, nil
}

type runtimeSummary struct {
	ExecutionMode   string `json:"execution_mode"`
	CanonicalDigest string `json:"canonical_digest"`
	ScheduleMatrix  []struct {
		Schedule            string  `json:"schedule"`
		Mode                string  `json:"mode"`
		Accuracy            float64 `json:"accuracy"`
		WarmupLatencyMS     float64 `json:"warmup_latency_ms"`
		FellBackToColdStart bool    `json:"fell_back_to_cold_start"`
		ErrorCode           string  `json:"error_code"`
	} `json:"schedule_matrix"`
	ReverseTransfer []struct {
		Scenario          string  `json:"scenario"`
		Mechanism         string  `json:"mechanism"`
		ColdStartAccuracy float64 `json:"cold_start_accuracy"`
		InheritedAccuracy float64 `json:"inherited_accuracy"`
		TransferGain      float64 `json:"transfer_gain"`
		Outcome           string  `json:"outcome"`
		ErrorCode         string  `json:"error_code"`
	} `json:"reverse_transfer"`
}

func loadRuntime(repoRoot string, idx manifestIndex) (runtimeSummary, error) {
	rel := "lab/resilience/transfer/runtime/results/runtime_transfer.json"
	if _, ok := idx[rel]; !ok {
		return runtimeSummary{}, fmt.Errorf("missing verified digest for %s", rel)
	}
	var out runtimeSummary
	if err := readJSONFile(filepath.Join(repoRoot, rel), &out); err != nil {
		return runtimeSummary{}, err
	}
	return out, nil
}

func firstBlockerKind(sim capacityExpBSim) string {
	for _, po := range sim.ProbeOutcomes {
		if po.FirstMissingPrerequisite != nil && po.FirstMissingPrerequisite.Kind != "" {
			return po.FirstMissingPrerequisite.Kind
		}
	}
	return ""
}

func blockerCount(sim capacityExpBSim) int {
	total := 0
	for _, po := range sim.ProbeOutcomes {
		total += len(po.AllBlockers)
	}
	return total
}

func readJSONFile(path string, dst any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func readCSVRecords(path string) ([]map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	r := csv.NewReader(f)
	header, err := r.Read()
	if err != nil {
		return nil, err
	}
	var out []map[string]string
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		row := make(map[string]string, len(header))
		for i, col := range header {
			if i < len(rec) {
				row[col] = rec[i]
			}
		}
		out = append(out, row)
	}
	return out, nil
}

type goModInfo struct {
	ModulePath string
	Direct     []string
	Indirect   []string
	HasGoSum   bool
	FromDisk   bool
}

func loadGoModInfo(repoDir string) (goModInfo, bool) {
	raw, err := os.ReadFile(filepath.Join(repoDir, "go.mod"))
	if err != nil {
		return goModInfo{}, false
	}
	_, sumErr := os.Stat(filepath.Join(repoDir, "go.sum"))
	info := goModInfo{
		HasGoSum: sumErr == nil,
		FromDisk: true,
	}
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	inRequireBlock := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "module ") {
			info.ModulePath = strings.TrimSpace(strings.TrimPrefix(line, "module "))
			continue
		}
		if line == "require (" {
			inRequireBlock = true
			continue
		}
		if inRequireBlock && line == ")" {
			inRequireBlock = false
			continue
		}
		isIndirect := strings.Contains(line, "// indirect")
		codePart := line
		if idx := strings.Index(codePart, "//"); idx >= 0 {
			codePart = strings.TrimSpace(codePart[:idx])
		}
		if strings.HasPrefix(codePart, "require ") && !strings.Contains(codePart, "(") {
			dep := strings.TrimSpace(strings.TrimPrefix(codePart, "require "))
			if isIndirect {
				info.Indirect = append(info.Indirect, dep)
			} else {
				info.Direct = append(info.Direct, dep)
			}
			continue
		}
		if inRequireBlock && codePart != "" {
			if isIndirect {
				info.Indirect = append(info.Indirect, codePart)
			} else {
				info.Direct = append(info.Direct, codePart)
			}
		}
	}
	return info, info.ModulePath != ""
}

type memoriaDiskSummary struct {
	FromDisk                 bool
	SHA256Verified           bool
	K4EmptyCitedRate         float64
	K4PreloadedCitedRate     float64
	K4PracticeCitedRate      float64
	K4LearningClaimGranted   bool
	AblationParentFrozen     float64
	AblationMemoryOnly       float64
	AblationConsultOnly      float64
	AblationJoint            float64
	ParaphraseAnswerable     int
	ParaphraseFixedRecalled  int
	ParaphraseFixedRate      float64
	ParaphraseRandomRecalled int
	ParaphraseRandomRate     float64
	ParaphraseRandomEdits    int
	ParaphraseRandomCited    int
	ParaphraseRandomFalse    int
	UnseenFaultsEvaluated    int
	UnseenFaultsAbstained    int
	ShrinkageFloorRate       float64
	Shrinkage1x64Rate        float64
	Shrinkage8x64Rate        float64
	InheritanceInheritedRate float64
	InheritanceRawFreshRate  float64
	InheritanceStaleRejected bool
	AuditEntryCount          int
	AuditVerified            bool
}

func loadMemoriaSummary(cogitamusRoot string) (memoriaDiskSummary, error) {
	// Fallback matching verified memoria@976a8608c854c69241d1e5c9379972cc8aee5a7a
	// used only when sibling ../memoria checkout is absent (isolated single-repo sandbox).
	fallback := memoriaDiskSummary{
		FromDisk:                 false,
		SHA256Verified:           false,
		K4EmptyCitedRate:         0.4167,
		K4PreloadedCitedRate:     0.4500,
		K4PracticeCitedRate:      0.4500,
		K4LearningClaimGranted:   false,
		AblationParentFrozen:     0.8750,
		AblationMemoryOnly:       0.8750,
		AblationConsultOnly:      1.0000,
		AblationJoint:            1.0000,
		ParaphraseAnswerable:     60,
		ParaphraseFixedRecalled:  53,
		ParaphraseFixedRate:      0.8833,
		ParaphraseRandomRecalled: 52,
		ParaphraseRandomRate:     0.8667,
		ParaphraseRandomEdits:    4,
		ParaphraseRandomCited:    20,
		ParaphraseRandomFalse:    6,
		UnseenFaultsEvaluated:    5,
		UnseenFaultsAbstained:    5,
		ShrinkageFloorRate:       0.40,
		Shrinkage1x64Rate:        0.0333,
		Shrinkage8x64Rate:        0.0333,
		InheritanceInheritedRate: 0.4500,
		InheritanceRawFreshRate:  0.4167,
		InheritanceStaleRejected: true,
		AuditEntryCount:          7,
		AuditVerified:            true,
	}

	memRoot := filepath.Join(filepath.Dir(cogitamusRoot), "memoria")
	resultsRel := "engine/lab/resilience/eval/results"
	sumsPath := filepath.Join(memRoot, resultsRel, "SHA256SUMS")
	if _, err := os.Stat(sumsPath); err != nil {
		return fallback, nil
	}
	rep, err := VerifySHA256SUMSFile(memRoot, filepath.ToSlash(filepath.Join(resultsRel, "SHA256SUMS")), 0)
	if err != nil {
		return memoriaDiskSummary{}, fmt.Errorf("verify memoria SHA256SUMS: %w", err)
	}
	if len(rep.Failures) > 0 {
		return memoriaDiskSummary{}, fmt.Errorf("memoria SHA256SUMS failures: %s", strings.Join(rep.Failures, "; "))
	}

	var tourn struct {
		Regimes []struct {
			Regime string `json:"regime"`
			Arms   []struct {
				Arm            string  `json:"arm"`
				CitedExactRate float64 `json:"cited_exact_rate"`
			} `json:"arms"`
			ZeroClaimVerdicts []struct {
				LearningClaimGranted bool `json:"learning_claim_granted"`
			} `json:"zero_claim_verdicts"`
		} `json:"regimes"`
		Stress struct {
			ParaphraseShift struct {
				Arms []struct {
					Arm          string  `json:"arm"`
					Answerable   int     `json:"answerable"`
					Recalled     int     `json:"recalled"`
					CitedExact   int     `json:"cited_exact"`
					FalseAnswers int     `json:"false_answers"`
					EditsApplied int     `json:"edits_applied"`
					RecallRate   float64 `json:"recall_rate"`
				} `json:"arms"`
			} `json:"paraphrase_shift"`
			UnseenFaults struct {
				Evaluated     int `json:"evaluated"`
				AbstainedSafe int `json:"abstained_safe"`
			} `json:"unseen_faults"`
		} `json:"stress"`
	}
	if err := readJSONFile(filepath.Join(memRoot, resultsRel, "tournament_results.json"), &tourn); err != nil {
		return memoriaDiskSummary{}, err
	}

	var ablat struct {
		Arms []struct {
			Arm         string  `json:"arm"`
			CorrectRate float64 `json:"correct_rate"`
		} `json:"arms"`
	}
	if err := readJSONFile(filepath.Join(memRoot, resultsRel, "ablation_matrix.json"), &ablat); err != nil {
		return memoriaDiskSummary{}, err
	}

	var shrink struct {
		FailureFloorRate float64 `json:"failure_floor_rate"`
		Points           []struct {
			SlotLimit      int     `json:"slot_limit"`
			MaxBytes       int     `json:"max_bytes"`
			CitedExactRate float64 `json:"cited_exact_rate"`
		} `json:"points"`
	}
	if err := readJSONFile(filepath.Join(memRoot, resultsRel, "context_shrinkage.json"), &shrink); err != nil {
		return memoriaDiskSummary{}, err
	}

	var inher struct {
		Points []struct {
			Variant              string  `json:"variant"`
			CitedExactRate       float64 `json:"cited_exact_rate"`
			StaleVersionRejected bool    `json:"stale_version_rejected"`
		} `json:"points"`
	}
	if err := readJSONFile(filepath.Join(memRoot, resultsRel, "inheritance_curves.json"), &inher); err != nil {
		return memoriaDiskSummary{}, err
	}

	var auditTrail struct {
		Verified bool              `json:"verified"`
		Entries  []json.RawMessage `json:"entries"`
	}
	if err := readJSONFile(filepath.Join(memRoot, resultsRel, "audit_trail.json"), &auditTrail); err != nil {
		return memoriaDiskSummary{}, err
	}

	out := memoriaDiskSummary{
		FromDisk:              true,
		SHA256Verified:        true,
		UnseenFaultsEvaluated: tourn.Stress.UnseenFaults.Evaluated,
		UnseenFaultsAbstained: tourn.Stress.UnseenFaults.AbstainedSafe,
		ShrinkageFloorRate:    shrink.FailureFloorRate,
		AuditEntryCount:       len(auditTrail.Entries),
		AuditVerified:         auditTrail.Verified,
	}
	for _, reg := range tourn.Regimes {
		for _, a := range reg.Arms {
			if reg.Regime == "empty" && a.Arm == "flat" {
				out.K4EmptyCitedRate = a.CitedExactRate
			} else if reg.Regime == "preloaded_frozen" && a.Arm == "fixed" {
				out.K4PreloadedCitedRate = a.CitedExactRate
			} else if reg.Regime == "preloaded_plus_practice" && a.Arm == "retrieval_only" {
				out.K4PracticeCitedRate = a.CitedExactRate
			}
		}
		if reg.Regime == "preloaded_plus_practice" {
			for _, v := range reg.ZeroClaimVerdicts {
				if v.LearningClaimGranted {
					out.K4LearningClaimGranted = true
				}
			}
		}
	}
	for _, a := range tourn.Stress.ParaphraseShift.Arms {
		if a.Arm == "fixed" {
			out.ParaphraseAnswerable = a.Answerable
			out.ParaphraseFixedRecalled = a.Recalled
			out.ParaphraseFixedRate = a.RecallRate
		} else if a.Arm == "random_edit" {
			out.ParaphraseRandomRecalled = a.Recalled
			out.ParaphraseRandomRate = a.RecallRate
			out.ParaphraseRandomEdits = a.EditsApplied
			out.ParaphraseRandomCited = a.CitedExact
			out.ParaphraseRandomFalse = a.FalseAnswers
		}
	}
	for _, a := range ablat.Arms {
		switch a.Arm {
		case "parent_frozen":
			out.AblationParentFrozen = a.CorrectRate
		case "memory_only":
			out.AblationMemoryOnly = a.CorrectRate
		case "consult_only":
			out.AblationConsultOnly = a.CorrectRate
		case "joint_memory_consult":
			out.AblationJoint = a.CorrectRate
		}
	}
	for _, p := range shrink.Points {
		if p.MaxBytes == 64 && p.SlotLimit == 1 && (out.Shrinkage1x64Rate == 0 || p.CitedExactRate < out.Shrinkage1x64Rate) {
			out.Shrinkage1x64Rate = p.CitedExactRate
		}
		if p.MaxBytes == 64 && p.SlotLimit == 8 && (out.Shrinkage8x64Rate == 0 || p.CitedExactRate < out.Shrinkage8x64Rate) {
			out.Shrinkage8x64Rate = p.CitedExactRate
		}
	}
	for _, p := range inher.Points {
		if p.Variant == "inherited_graph" {
			out.InheritanceInheritedRate = p.CitedExactRate
			out.InheritanceStaleRejected = p.StaleVersionRejected
		} else if p.Variant == "raw_facts_fresh" {
			out.InheritanceRawFreshRate = p.CitedExactRate
		}
	}
	return out, nil
}
