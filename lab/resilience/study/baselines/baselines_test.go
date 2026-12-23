package baselines

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func TestAuditBlindingAndRandomHygiene(t *testing.T) {
	root, err := ResolveResilienceRoot("")
	if err != nil {
		t.Fatalf("ResolveResilienceRoot: %v", err)
	}
	audit, err := replay.AuditASTAndRandom(root)
	if err != nil {
		t.Fatalf("AuditASTAndRandom(%q): %v", root, err)
	}
	if len(audit.Violations) > 0 {
		t.Fatalf("AST blinding violations found: %+v", audit.Violations)
	}
	if len(audit.GlobalRandFiles) > 0 {
		t.Fatalf("forbidden global math/rand imports found: %v", audit.GlobalRandFiles)
	}
}

func TestSchemaOnlyBaseline(t *testing.T) {
	cfg := DefaultStudyConfig()
	cfg.WorldCount = 4

	rep, err := RunSchemaOnly(SchemaOnlyConfig{
		StudyConfig:          cfg,
		IncludeDamagedWorlds: true,
	})
	if err != nil {
		t.Fatalf("RunSchemaOnly: %v", err)
	}

	t.Logf("schema-only rates: legacy=%.2f%% explicit_horiz=%.2f%% two_axis=%.2f%% dnlc_overlap=%.2f%%",
		rep.LegacySingleAxis.Metrics.UsefulRate,
		rep.ExplicitHorizontal.Metrics.UsefulRate,
		rep.SeparatedTwoAxis.Metrics.UsefulRate,
		rep.SeparatedTwoAxisDNLCOverlap.Metrics.UsefulRate,
	)
	t.Logf("schema-only slots: legacy_collapsed=%d explicit_vert_dropped=%d pure_schema_gain=%.2fpp coop_gain=%.2fpp",
		rep.LegacyAxisCollapsedSlots,
		rep.ExplicitHorizDroppedVertSlots,
		rep.PureSchemaGainTwoAxisVsLegacy,
		rep.CooperationGainBeyondTwoAxis,
	)

	t.Logf("schema-only horiz-probes: n=%d legacy_horiz=%.2f%% explicit_horiz=%.2f%% (gain=%.2fpp)",
		rep.LegacyHorizProbeCount,
		rep.LegacyHorizProbeUsefulRate,
		rep.ExplicitHorizProbeUsefulRate,
		rep.ExplicitHorizProbeGainPP,
	)

	if rep.LegacyAxisCollapsedSlots <= 0 {
		t.Fatalf("expected legacy 4-code single-axis ring to collapse vertical axis slots, got %d", rep.LegacyAxisCollapsedSlots)
	}
	if rep.ExplicitHorizDroppedVertSlots <= 0 {
		t.Fatalf("expected explicit horizontal wording to drop ambiguous vertical slots, got %d", rep.ExplicitHorizDroppedVertSlots)
	}
	if rep.LegacyHorizProbeCount <= 0 || !(rep.ExplicitHorizProbeUsefulRate > rep.LegacyHorizProbeUsefulRate) {
		t.Fatalf("expected explicit_horizontal horiz-probe rate (%.2f%%) > legacy_single_axis (%.2f%%) over %d horizontal probes",
			rep.ExplicitHorizProbeUsefulRate, rep.LegacyHorizProbeUsefulRate, rep.LegacyHorizProbeCount)
	}
	if !(rep.SeparatedTwoAxis.Metrics.UsefulRate > rep.LegacySingleAxis.Metrics.UsefulRate) {
		t.Fatalf("expected separated_two_axis useful rate (%.2f%%) > legacy_single_axis (%.2f%%)",
			rep.SeparatedTwoAxis.Metrics.UsefulRate, rep.LegacySingleAxis.Metrics.UsefulRate)
	}
	if !(rep.SeparatedTwoAxis.Metrics.UsefulRate > rep.ExplicitHorizontal.Metrics.UsefulRate) {
		t.Fatalf("expected separated_two_axis useful rate (%.2f%%) > explicit_horizontal (%.2f%%)",
			rep.SeparatedTwoAxis.Metrics.UsefulRate, rep.ExplicitHorizontal.Metrics.UsefulRate)
	}
	if !(rep.PureSchemaGainTwoAxisVsLegacy > 0) {
		t.Fatalf("expected positive pure schema gain two-axis vs legacy, got %.2f", rep.PureSchemaGainTwoAxisVsLegacy)
	}
	if !(rep.SeparatedTwoAxisDNLCOverlap.Metrics.UsefulRate > rep.SeparatedTwoAxis.Metrics.UsefulRate) {
		t.Fatalf("expected DNLC Overlapping useful rate (%.2f%%) > two-axis none (%.2f%%) when damaged",
			rep.SeparatedTwoAxisDNLCOverlap.Metrics.UsefulRate, rep.SeparatedTwoAxis.Metrics.UsefulRate)
	}
	if !(rep.CooperationGainBeyondTwoAxis > 0) {
		t.Fatalf("expected positive cooperation gain beyond separated two-axis schema, got %.2f", rep.CooperationGainBeyondTwoAxis)
	}

	if len(rep.HistoricalArms) < 2 {
		t.Fatalf("expected historical schema arms, got %d", len(rep.HistoricalArms))
	}
	for _, h := range rep.HistoricalArms {
		t.Logf("historical arm: study=%s mem=%s schema=%s archived=%d/%d (%.2f%%) collapsed=%d replay=%.2f%%",
			h.StudyID, h.MemoryArm, h.SchemaKind, h.ArchivedReaderCorrect, h.ArchivedReaderTotal,
			h.ArchivedReaderRate, h.AxisCollapsedCount, h.ReplayMetrics.UsefulRate)
	}
	if !(rep.HistoricalExplicitHorizGain > 0) {
		t.Fatalf("expected positive historical archived reader gain StudyHorizontal vs StudyOriginal, got %.2f", rep.HistoricalExplicitHorizGain)
	}
}

func TestSpendSavingsAndEchoVote(t *testing.T) {
	cfg := DefaultStudyConfig()
	cfg.WorldCount = 4
	cfg.IncludeStrongerArm = true
	cfg.StrongerModelLabel = "stronger-reader-comparison-named"

	rep, err := RunSpendSavings(SpendSavingsConfig{
		StudyConfig:      cfg,
		UseDamagedWorlds: true,
	})
	if err != nil {
		t.Fatalf("RunSpendSavings: %v", err)
	}

	t.Logf("joint DNLC budget: calls=%d in_tok=%d out_tok=%d tot_tok=%d peer_bytes=%d",
		rep.JointBudget.MaxCalls, rep.JointBudget.MaxInputTokens, rep.JointBudget.MaxOutputTokens,
		rep.JointBudget.MaxTotalTokens, rep.JointBudget.MaxPeerBytes)
	t.Logf("spend-savings useful%%: empty=%.2f dnlc=%.2f single_reconsider=%.2f repeated_naive=%.2f repeated_origin=%.2f",
		rep.EmptyPrivate.Metrics.UsefulRate,
		rep.JointDNLCOverlap.Metrics.UsefulRate,
		rep.SingleReaderReconsider.Metrics.UsefulRate,
		rep.RepeatedReaderNaive.Metrics.UsefulRate,
		rep.RepeatedReaderOriginVote.Metrics.UsefulRate,
	)

	for _, arm := range []ArmResult{
		rep.JointDNLCOverlap,
		rep.SingleReaderReconsider,
		rep.RepeatedReaderNaive,
		rep.RepeatedReaderOriginVote,
	} {
		if !arm.WithinBudget {
			t.Fatalf("arm %s exceeded joint DNLC budget: cost=%+v budget=%+v", arm.ArmID, arm.Cost, rep.JointBudget)
		}
		if arm.Cost.Finalize().TotalTokens <= 0 || arm.Cost.Finalize().TotalCalls <= 0 {
			t.Fatalf("arm %s missing full call/token accounting: %+v", arm.ArmID, arm.Cost)
		}
	}

	if rep.SingleReaderReconsider.Cost.Finalize().ReaderCalls <= rep.EmptyPrivate.Cost.Finalize().ReaderCalls {
		t.Fatalf("expected extra reconsideration pass to issue more reader calls than single-pass empty private")
	}
	if rep.RepeatedReaderOriginVote.Cost.Finalize().EnsembleVoteCalls <= 0 {
		t.Fatalf("expected ensemble vote calls > 0")
	}
	if rep.StrongerModelComparison == nil {
		t.Fatalf("expected named StrongerModelComparison arm when IncludeStrongerArm=true")
	}
	if !rep.StrongerModelComparison.StrongerModelComparison || rep.StrongerModelComparison.StrongerModelLabel != "stronger-reader-comparison-named" {
		t.Fatalf("expected segregated named stronger-model comparison flag/label, got %+v", rep.StrongerModelComparison)
	}
	if gotInvID := rep.StrongerModelComparison.Metadata["invoker_model_id"]; gotInvID != "stronger-reader-comparison-named" {
		t.Fatalf("expected AuditedInvoker model_id %q, got %q", "stronger-reader-comparison-named", gotInvID)
	}
	if !(rep.JointDNLCOverlap.Metrics.UsefulRate >= rep.SingleReaderReconsider.Metrics.UsefulRate) {
		t.Fatalf("expected joint DNLC Overlap (%.2f%%) >= single reader reconsideration (%.2f%%)",
			rep.JointDNLCOverlap.Metrics.UsefulRate, rep.SingleReaderReconsider.Metrics.UsefulRate)
	}

	// Verify copied-primary echo vote invariant: independent-origin caps each SourceRoot at 1 vote,
	// preventing corrupted copied Primary echoes from flipping majority vote into false answers.
	ev := rep.EchoVote
	t.Logf("echo vote comparison: naive_false=%d origin_false=%d max_votes_per_root=%d capped=%t",
		ev.NaiveFalseAnswers, ev.OriginRestrictedFalseAns, ev.MaxVotesPerSourceRoot, ev.OriginVotesCappedPerRoot)
	if !ev.OriginVotesCappedPerRoot || ev.MaxVotesPerSourceRoot != 1 {
		t.Fatalf("expected origin vote cap == 1 per SourceRoot, got capped=%t max=%d", ev.OriginVotesCappedPerRoot, ev.MaxVotesPerSourceRoot)
	}
	if ev.NaiveFalseAnswers <= 0 {
		t.Fatalf("expected naive majority over corrupted copied Primary observations to produce false answers, got %d", ev.NaiveFalseAnswers)
	}
	if ev.OriginRestrictedFalseAns >= ev.NaiveFalseAnswers || ev.OriginRestrictedFalseAns != 0 {
		t.Fatalf("expected independent-origin majority vote to avoid false answers (0), got %d vs naive %d",
			ev.OriginRestrictedFalseAns, ev.NaiveFalseAnswers)
	}

	// Direct AuditedInvoker fail-closed budget enforcement check.
	inv, err := NewAuditedReaderInvoker("test-tight-budget", "qwen3-vl", CostBudget{
		MaxCalls:        1,
		MaxTotalTokens:  256,
		MaxInputTokens:  128,
		MaxOutputTokens: 128,
	}, func(_ context.Context, _ model.Invocation) (model.AttestedReply, error) {
		return model.AttestedReply{
			Text: "left",
			Usage: model.TokenUsage{
				InputTokens:  16,
				OutputTokens: 8,
				TotalTokens:  24,
			},
		}, nil
	})
	if err != nil {
		t.Fatalf("NewAuditedReaderInvoker: %v", err)
	}
	req := model.Invocation{
		Prompt:          "Question 1\nTURN 1\nalpha\nball=left",
		MaxOutputTokens: 32,
	}
	if _, err := inv.Invoke(context.Background(), req); err != nil {
		t.Fatalf("first budgeted call failed unexpectedly: %v", err)
	}
	if _, err := inv.Invoke(context.Background(), req); !errors.Is(err, model.ErrBudgetExceeded) {
		t.Fatalf("expected model.ErrBudgetExceeded on second call past MaxCalls=1, got %v", err)
	}
}

func TestMeasurementProbes(t *testing.T) {
	cfg := DefaultStudyConfig()
	cfg.WorldCount = 4

	rep, err := RunMeasurementProbes(ProbesConfig{
		StudyConfig: cfg,
	})
	if err != nil {
		t.Fatalf("RunMeasurementProbes: %v", err)
	}

	t.Logf("probes useful%%: intact=%.2f empty=%.2f shuffled=%.2f copied_aware=%.2f copied_blind=%.2f perfect_diag=%.2f det_reader=%.2f",
		rep.IntactReference.Metrics.UsefulRate,
		rep.EmptyMemory.Metrics.UsefulRate,
		rep.ShuffledHistory.Metrics.UsefulRate,
		rep.CopiedObservationsEchoAware.Metrics.UsefulRate,
		rep.CopiedObservationsEchoBlind.Metrics.UsefulRate,
		rep.PerfectMemoryDiagnostic.Metrics.UsefulRate,
		rep.DeterministicReader.Metrics.UsefulRate,
	)

	// Probe 1: empty_memory
	if !rep.EmptyMemorySafeAbstentionOK || !rep.EmptyMemoryZeroFalseAnswers {
		t.Fatalf("empty_memory failed safe abstention/zero-false invariant: safeOK=%t zeroFalseOK=%t false=%d useful=%d safeAbs=%.2f%%",
			rep.EmptyMemorySafeAbstentionOK, rep.EmptyMemoryZeroFalseAnswers,
			rep.EmptyMemory.Metrics.FalseAnswerCount, rep.EmptyMemory.Metrics.UsefulCount, rep.EmptyMemory.Metrics.SafeAbstentionRate)
	}
	if rep.EmptyMemory.Metrics.UsefulCount != 0 || rep.EmptyMemory.Metrics.FalseAnswerCount != 0 {
		t.Fatalf("expected empty_memory 0 useful and 0 false answers, got useful=%d false=%d",
			rep.EmptyMemory.Metrics.UsefulCount, rep.EmptyMemory.Metrics.FalseAnswerCount)
	}

	// Probe 2: shuffled_history
	if !rep.ShuffledSliceInvarianceOK {
		t.Fatalf("expected shuffled_history slice-order permutation invariance (ChaCha8 shuffled slice == unshuffled)")
	}
	if !(rep.ShuffledTurnDropPP > 0) {
		t.Fatalf("expected temporal turn permutation under shuffled_history to degrade useful rate, got drop=%.2fpp", rep.ShuffledTurnDropPP)
	}

	// Probe 3: copied_observations
	if rep.CopiedEchoChallengesEmitted <= 0 {
		t.Fatalf("expected copied_observations to emit ReasonSharedOriginEcho challenges, got %d", rep.CopiedEchoChallengesEmitted)
	}
	if rep.CopiedMaxDistinctRoots != 1 {
		t.Fatalf("expected copied_observations max distinct roots == 1, got %d", rep.CopiedMaxDistinctRoots)
	}
	if !(rep.CopiedImpactVsIntactPP < 0) {
		t.Fatalf("expected copied_observations replacing independent alternate view to hurt intact score, got delta=%.2fpp", rep.CopiedImpactVsIntactPP)
	}

	// Probe 4: perfect_memory (strictly labeled diagnostic-only)
	if !rep.PerfectMemoryDiagnostic.DiagnosticOnly {
		t.Fatalf("perfect_memory MUST have DiagnosticOnly=true")
	}
	if rep.PerfectMemoryDiagnosticLabel != "diagnostic_only:perfect_memory" {
		t.Fatalf("unexpected perfect_memory diagnostic label: %q", rep.PerfectMemoryDiagnosticLabel)
	}
	if !(rep.PerfectMemoryCeilingRate >= rep.DeterministicReader.Metrics.UsefulRate) {
		t.Fatalf("expected perfect_memory ceiling (%.2f%%) >= deterministic_reader (%.2f%%)",
			rep.PerfectMemoryCeilingRate, rep.DeterministicReader.Metrics.UsefulRate)
	}
	if !(rep.PerfectMemoryEvictionDropPP > 0) {
		t.Fatalf("expected Depth=8 eviction impact to be > 0 when >8 facts compete, got %.2fpp", rep.PerfectMemoryEvictionDropPP)
	}

	// Probe 5: deterministic_reader (blinded)
	if !rep.DeterministicReaderVerified || !rep.DeterministicReaderParityOK {
		t.Fatalf("expected deterministic_reader blinded verification and exact parity: verified=%t parity=%t",
			rep.DeterministicReaderVerified, rep.DeterministicReaderParityOK)
	}
}

func TestPlaceboAndFieldMismatchStress(t *testing.T) {
	cfg := DefaultStudyConfig()
	cfg.WorldCount = 4

	rep, err := RunPlaceboAndMismatch(PlaceboConfig{
		StudyConfig:      cfg,
		IncludeMovingCup: true,
	})
	if err != nil {
		t.Fatalf("RunPlaceboAndMismatch: %v", err)
	}

	if rep.MovingCup == nil {
		t.Fatalf("expected MovingCup scenario report when IncludeMovingCup=true")
	}

	for _, sc := range []PlaceboScenarioReport{*rep.MovingCup, rep.Synth} {
		t.Logf("scenario=%s priv=%.2f%% overlap=%.2f%% placebo=%.2f%% mis_peer=%.2f%% mis_strict=%.2f%% placebo_msgs=%d bytes=(%d/%d) parity=%t mismatch_loss=%.2fpp repairs_lost=%d",
			sc.ScenarioName,
			sc.Private.Metrics.UsefulRate,
			sc.RelevantOverlap.Metrics.UsefulRate,
			sc.CommunicationPlacebo.Metrics.UsefulRate,
			sc.FieldMismatchedPeer.Metrics.UsefulRate,
			sc.FieldMismatchedStrict.Metrics.UsefulRate,
			sc.Placebo.DeliveredMessages,
			sc.Placebo.ActualPlaceboBytes,
			sc.Placebo.ExpectedPeerBytes,
			sc.Placebo.ExactByteParity,
			sc.RelevantVsMismatchPP,
			sc.Mismatch.RepairsLostVsRelevant,
		)

		if sc.Placebo.DeliveredMessages <= 0 {
			t.Fatalf("%s: expected delivered placebo messages > 0, got %d", sc.ScenarioName, sc.Placebo.DeliveredMessages)
		}
		if !sc.Placebo.ExactByteParity {
			t.Fatalf("%s: expected exact byte parity between real peer bytes (%d) and placebo bytes (%d)",
				sc.ScenarioName, sc.Placebo.ExpectedPeerBytes, sc.Placebo.ActualPlaceboBytes)
		}
		if !sc.ZeroSpuriousGainOK || sc.PlaceboGainVsPrivate != 0 {
			t.Fatalf("%s: expected zero spurious placebo gain vs Private, got %.2fpp (ok=%t)",
				sc.ScenarioName, sc.PlaceboGainVsPrivate, sc.ZeroSpuriousGainOK)
		}
		if !(sc.OverlapGainVsPrivate > 0) {
			t.Fatalf("%s: expected positive RelevantOverlap gain vs Private, got %.2fpp",
				sc.ScenarioName, sc.OverlapGainVsPrivate)
		}
		if sc.Mismatch.MismatchedPeerChallenges <= 0 {
			t.Fatalf("%s: expected mismatched peer challenges > 0", sc.ScenarioName)
		}
		if !(sc.RelevantVsMismatchPP > 0) || sc.Mismatch.RepairsLostVsRelevant <= 0 {
			t.Fatalf("%s: expected field-mismatched stress test to lose repairs vs relevant challenges (delta=%.2fpp, lost=%d)",
				sc.ScenarioName, sc.RelevantVsMismatchPP, sc.Mismatch.RepairsLostVsRelevant)
		}
	}
}

func TestRunAllBaselinesAndDeterministicExports(t *testing.T) {
	cfg := DefaultStudyConfig()
	cfg.WorldCount = 2

	r1, err := RunAllBaselines(cfg)
	if err != nil {
		t.Fatalf("RunAllBaselines run 1: %v", err)
	}
	r2, err := RunAllBaselines(cfg)
	if err != nil {
		t.Fatalf("RunAllBaselines run 2: %v", err)
	}

	if r1.Schema != SchemaVersion || r1.ContractVersion != spec.ContractVersion {
		t.Fatalf("unexpected schema/contract: %q / %q", r1.Schema, r1.ContractVersion)
	}
	if r1.ReportDigest == "" || r1.ReportDigest != r2.ReportDigest {
		t.Fatalf("expected deterministic non-empty ReportDigest, got %q vs %q", r1.ReportDigest, r2.ReportDigest)
	}

	j1, err := ExportJSON(r1)
	if err != nil {
		t.Fatalf("ExportJSON 1: %v", err)
	}
	j2, err := ExportJSON(r2)
	if err != nil {
		t.Fatalf("ExportJSON 2: %v", err)
	}
	if !bytes.Equal(j1, j2) {
		t.Fatalf("ExportJSON is not byte-identical across deterministic runs")
	}
	var roundTrip SuiteReport
	if err := json.Unmarshal(j1, &roundTrip); err != nil {
		t.Fatalf("ExportJSON round-trip decode: %v", err)
	}
	if roundTrip.ReportDigest != r1.ReportDigest {
		t.Fatalf("round-trip digest mismatch: %q vs %q", roundTrip.ReportDigest, r1.ReportDigest)
	}

	c1, err := ExportCSV(r1)
	if err != nil {
		t.Fatalf("ExportCSV 1: %v", err)
	}
	c2, err := ExportCSV(r2)
	if err != nil {
		t.Fatalf("ExportCSV 2: %v", err)
	}
	if !bytes.Equal(c1, c2) {
		t.Fatalf("ExportCSV is not byte-identical across deterministic runs")
	}
	records, err := csv.NewReader(bytes.NewReader(c1)).ReadAll()
	if err != nil {
		t.Fatalf("parse ExportCSV output: %v", err)
	}
	// Expect header + 4 schema + 5 spend + 2 echo + 7 probes + 5 MovingCup + 5 Synth = 29 rows.
	if len(records) != 29 {
		t.Fatalf("expected 29 CSV rows (header + 28 arms), got %d", len(records))
	}

	m1 := ExportMarkdown(r1)
	m2 := ExportMarkdown(r2)
	if m1 != m2 {
		t.Fatalf("ExportMarkdown is not deterministic")
	}
	for _, want := range []string{
		"1. Schema-Only Baseline",
		"2. Spend-the-Savings Baseline",
		"3. Five Measurement Probes",
		"4. Communication Placebo & Field-Mismatched Challenge Stress Test",
		"diagnostic_only:perfect_memory",
	} {
		if !strings.Contains(m1, want) {
			t.Fatalf("ExportMarkdown missing section/marker %q", want)
		}
	}
}

func TestStudyConfigValidationAndInjectWorldFaults(t *testing.T) {
	// Zero-value config defaults cleanly.
	zeroNorm, err := (StudyConfig{}).normalize()
	if err != nil {
		t.Fatalf("zero StudyConfig normalize: %v", err)
	}
	if zeroNorm.WorldCount != 4 || zeroNorm.EnsembleReplicates != 5 || zeroNorm.CorruptionRate != faults.DefaultCorruptionRate {
		t.Fatalf("unexpected zero defaults: %+v", zeroNorm)
	}

	// Clean regime normalizes CorruptionRate to 0 after validating range.
	cleanNorm, err := (StudyConfig{NoiseRegime: spec.NoiseClean, CorruptionRate: 0.25}).normalize()
	if err != nil {
		t.Fatalf("clean StudyConfig normalize: %v", err)
	}
	if cleanNorm.CorruptionRate != 0 {
		t.Fatalf("expected NoiseClean CorruptionRate=0, got %v", cleanNorm.CorruptionRate)
	}

	// Negative counts and invalid CorruptionRate must fail closed instead of coercing.
	badConfigs := []struct {
		name string
		cfg  StudyConfig
	}{
		{"negative_world_count", StudyConfig{WorldCount: -1}},
		{"negative_replicates", StudyConfig{EnsembleReplicates: -2}},
		{"too_few_replicates", StudyConfig{EnsembleReplicates: 2}},
		{"negative_corruption", StudyConfig{CorruptionRate: -0.5}},
		{"over_one_corruption", StudyConfig{CorruptionRate: 1.2}},
		{"nan_corruption", StudyConfig{CorruptionRate: math.NaN()}},
		{"inf_corruption", StudyConfig{CorruptionRate: math.Inf(1)}},
		{"combined_negative", StudyConfig{WorldCount: -1, CorruptionRate: -0.5}},
		{"invalid_offline_slot", StudyConfig{OfflineSlots: []spec.SlotID{spec.SlotHost}}},
		{"duplicate_offline_slot", StudyConfig{OfflineSlots: []spec.SlotID{spec.SlotPrimary, spec.SlotPrimary}}},
	}
	for _, tc := range badConfigs {
		if _, err := tc.cfg.normalize(); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("%s: expected ErrInvalidConfig, got %v", tc.name, err)
		}
	}
	if _, err := (StudyConfig{OfflineSlots: []spec.SlotID{spec.SlotHost}}).normalize(); !errors.Is(err, faults.ErrInvalidConfig) {
		t.Fatalf("invalid_offline_slot: expected faults.ErrInvalidConfig too")
	}
	if emptyOfflineNorm, err := (StudyConfig{OfflineSlots: []spec.SlotID{}}).normalize(); err != nil || len(emptyOfflineNorm.OfflineSlots) != 0 {
		t.Fatalf("empty OfflineSlots normalize failed: %+v, err=%v", emptyOfflineNorm.OfflineSlots, err)
	}
	wsNorm, err := (StudyConfig{IncludeStrongerArm: true, StrongerModelLabel: "   \t "}).normalize()
	if err != nil || wsNorm.StrongerModelLabel != "stronger-comparison-reader-v1" {
		t.Fatalf("whitespace StrongerModelLabel normalize failed: %q, err=%v", wsNorm.StrongerModelLabel, err)
	}
	trimNorm, err := (StudyConfig{IncludeStrongerArm: true, StrongerModelLabel: "  custom-stronger-v2  "}).normalize()
	if err != nil || trimNorm.StrongerModelLabel != "custom-stronger-v2" {
		t.Fatalf("trimmed StrongerModelLabel normalize failed: %q, err=%v", trimNorm.StrongerModelLabel, err)
	}
	if _, err := BuildMatchedWorlds(StudyConfig{WorldCount: -1, CorruptionRate: -0.5}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("BuildMatchedWorlds negative config: expected ErrInvalidConfig, got %v", err)
	}

	// InjectWorldFaults must propagate invalid rates (including negative/NaN) rather than falling back to 0.20.
	bundles, err := BuildMatchedWorlds(StudyConfig{WorldCount: 1})
	if err != nil {
		t.Fatalf("BuildMatchedWorlds(1): %v", err)
	}
	b := bundles[0]
	for _, badRate := range []float64{-0.5, 1.5, math.NaN(), math.Inf(1)} {
		if _, err := InjectWorldFaults(b.World, b.HealthyEp, spec.NoiseIndependent, nil, badRate); !errors.Is(err, faults.ErrInvalidConfig) {
			t.Fatalf("InjectWorldFaults(NoiseIndependent, %v): expected faults.ErrInvalidConfig, got %v", badRate, err)
		}
		if _, err := InjectWorldFaults(b.World, b.HealthyEp, spec.NoiseClean, nil, badRate); !errors.Is(err, faults.ErrInvalidConfig) {
			t.Fatalf("InjectWorldFaults(NoiseClean, %v): expected faults.ErrInvalidConfig, got %v", badRate, err)
		}
	}
	// Rate 0 under NoiseIndependent defaults to faults.DefaultCorruptionRate inside eval/faults.
	injDef, err := InjectWorldFaults(b.World, b.HealthyEp, spec.NoiseIndependent, nil, 0)
	if err != nil {
		t.Fatalf("InjectWorldFaults(NoiseIndependent, 0): %v", err)
	}
	if len(injDef.Truth.CorruptedObservations) == 0 {
		t.Fatalf("expected default corruption rate under NoiseIndependent when rate=0")
	}
}

func TestEnsembleObserverLedgerParity(t *testing.T) {
	cfg := DefaultStudyConfig()
	cfg.WorldCount = 1
	cfg.EnsembleReplicates = 3

	rep, err := RunSpendSavings(SpendSavingsConfig{
		StudyConfig:      cfg,
		UseDamagedWorlds: true,
	})
	if err != nil {
		t.Fatalf("RunSpendSavings: %v", err)
	}

	bundles, err := BuildMatchedWorlds(cfg)
	if err != nil {
		t.Fatalf("BuildMatchedWorlds: %v", err)
	}
	nonePrivCond, err := findLogicalCondition(spec.ControlMask{}, spec.ReviewPrivate)
	if err != nil {
		t.Fatalf("findLogicalCondition: %v", err)
	}
	brEmpty, err := replay.RunCondition(bundles[0].DamagedEp, nonePrivCond, bundles[0].World.Truth.Resolutions)
	if err != nil {
		t.Fatalf("RunCondition: %v", err)
	}
	obsOnly := LedgerFromEpisode(bundles[0].DamagedEp, brEmpty.Execution, nil)

	// Observer-only accounting must match LedgerFromEpisode(ep, emptyExec, nil):
	// 96 + EvidenceReads*48 input tokens per observer call (not hardcoded 96/32).
	if obsOnly.InputTokens <= obsOnly.ObserverCalls*96 {
		t.Fatalf("expected observer-only input tokens > ObserverCalls*96, got %d vs %d", obsOnly.InputTokens, obsOnly.ObserverCalls*96)
	}

	// Compare EmptyPrivate observer portion vs RepeatedReaderNaive observer portion directly.
	ensObsIn := rep.RepeatedReaderNaive.Cost.InputTokens
	ensReads := rep.RepeatedReaderNaive.Cost.EvidenceReads
	if ensReads < obsOnly.EvidenceReads {
		t.Fatalf("ensemble evidence reads %d < observer-only evidence reads %d", ensReads, obsOnly.EvidenceReads)
	}
	if ensObsIn <= obsOnly.ObserverCalls*96 {
		t.Fatalf("ensemble input tokens %d did not reflect observer LedgerFromEpisode accounting", ensObsIn)
	}
	if rep.RepeatedReaderNaive.Cost.ObserverCalls != obsOnly.ObserverCalls {
		t.Fatalf("observer calls mismatch: %d vs %d", rep.RepeatedReaderNaive.Cost.ObserverCalls, obsOnly.ObserverCalls)
	}

	// Run ensemble with zero remaining calls budget: ensLedger must equal obsOnly byte-for-byte,
	// and all returned answers must abstain as Unavailable (zero unpaid answers).
	tightBudget := CostBudget{
		MaxCalls:        obsOnly.TotalCalls,
		MaxInputTokens:  obsOnly.InputTokens,
		MaxOutputTokens: obsOnly.OutputTokens,
		MaxTotalTokens:  obsOnly.TotalTokens,
	}
	zeroNaive, zeroOrigin, zeroCallEnsLedger, err := runRepeatedReaderEnsemble(
		bundles[0].DamagedEp, brEmpty.Execution, LedgerFromEpisode(bundles[0].DamagedEp, brEmpty.Execution, brEmpty.Answers),
		tightBudget, 3, cfg.ProbeSeed,
	)
	if err != nil {
		t.Fatalf("runRepeatedReaderEnsemble(tight): %v", err)
	}
	if zeroCallEnsLedger != obsOnly {
		t.Fatalf("expected zero-call ensemble ledger %+v == obsOnly %+v", zeroCallEnsLedger, obsOnly)
	}
	for name, set := range map[string][]spec.ViewAnswer{"naive": zeroNaive, "origin": zeroOrigin} {
		for _, a := range set {
			if a.AbstentionReason != spec.AbstainUnavailable || a.Answer != spec.Unknown || len(a.Citations) != 0 || len(a.AuthorizedEvidenceIDs) != 0 || a.RetrievedBytes != 0 {
				t.Fatalf("zero-call %s answer %s must abstain as Unavailable with zero evidence/bytes, got %+v", name, a.QuestionID, a)
			}
			if err := a.Validate(); err != nil {
				t.Fatalf("zero-call %s answer %s invalid: %v", name, a.QuestionID, err)
			}
		}
		repZero, err := gradeEpisode(bundles[0].DamagedEp, set, bundles[0].World.Truth.Resolutions)
		if err != nil {
			t.Fatalf("gradeEpisode zero-call %s: %v", name, err)
		}
		if repZero.UsefulCount != 0 || repZero.SafeAbstentionCount != 0 || repZero.FalseAnswerCount != 0 || repZero.UnavailableCount != len(bundles[0].DamagedEp.Probes) {
			t.Fatalf("zero-call %s graded unexpected credit: %+v", name, repZero)
		}
	}
}

func TestAuditedLoopBudgetGuardsAndStrongerModelWiring(t *testing.T) {
	cfg := DefaultStudyConfig()
	cfg.WorldCount = 1
	bundles, err := BuildMatchedWorlds(cfg)
	if err != nil {
		t.Fatalf("BuildMatchedWorlds: %v", err)
	}
	b := bundles[0]
	nonePrivCond, err := findLogicalCondition(spec.ControlMask{}, spec.ReviewPrivate)
	if err != nil {
		t.Fatalf("findLogicalCondition: %v", err)
	}
	brEmpty, err := replay.RunCondition(b.DamagedEp, nonePrivCond, b.World.Truth.Resolutions)
	if err != nil {
		t.Fatalf("RunCondition: %v", err)
	}
	lEmpty := LedgerFromEpisode(b.DamagedEp, brEmpty.Execution, brEmpty.Answers)
	obsOnly := LedgerFromEpisode(b.DamagedEp, brEmpty.Execution, nil)

	// Tight remaining OutputTokens (including 64/80/96 reserve boundaries) must NEVER overrun CostBudget.Within.
	for _, remOut := range []int{0, 10, 50, 64, 80, 96, 110, 160} {
		recBudget := CostBudget{
			MaxCalls:        lEmpty.TotalCalls + 20,
			MaxInputTokens:  lEmpty.InputTokens + 1000,
			MaxOutputTokens: lEmpty.OutputTokens + remOut,
			MaxTotalTokens:  lEmpty.TotalTokens + 1000,
		}
		_, recL, err := runSingleReaderReconsider(b.DamagedEp, brEmpty.Execution, lEmpty, recBudget, "qwen3-vl:2b-instruct", "qwen3-vl")
		if err != nil {
			t.Fatalf("runSingleReaderReconsider(remOut=%d): %v", remOut, err)
		}
		if err := recBudget.Within(recL); err != nil {
			t.Fatalf("reconsider overran budget (remOut=%d): %v (ledger=%+v, budget=%+v)", remOut, err, recL, recBudget)
		}

		ensBudget := CostBudget{
			MaxCalls:        obsOnly.TotalCalls + 20,
			MaxInputTokens:  obsOnly.InputTokens + 1000,
			MaxOutputTokens: obsOnly.OutputTokens + remOut,
			MaxTotalTokens:  obsOnly.TotalTokens + 1000,
		}
		ensNaive, ensOrigin, ensL, err := runRepeatedReaderEnsemble(b.DamagedEp, brEmpty.Execution, lEmpty, ensBudget, 3, cfg.ProbeSeed)
		if err != nil {
			t.Fatalf("runRepeatedReaderEnsemble(remOut=%d): %v", remOut, err)
		}
		if err := ensBudget.Within(ensL); err != nil {
			t.Fatalf("ensemble overran budget (remOut=%d): %v (ledger=%+v, budget=%+v)", remOut, err, ensL, ensBudget)
		}
		if ensL.EnsembleVoteCalls == 0 {
			for _, a := range append(slices.Clone(ensNaive), ensOrigin...) {
				if a.AbstentionReason != spec.AbstainUnavailable || a.RetrievedBytes != 0 {
					t.Fatalf("remOut=%d had 0 ensemble calls yet non-Unavailable answer %+v", remOut, a)
				}
			}
		}
	}

	// Tight remaining TotalTokens near reserve boundaries must also clamp cleanly without ErrBudgetExceeded.
	for _, remTot := range []int{80, 120, 160} {
		recTotBudget := CostBudget{
			MaxCalls:        lEmpty.TotalCalls + 20,
			MaxInputTokens:  lEmpty.InputTokens + 1000,
			MaxOutputTokens: lEmpty.OutputTokens + 1000,
			MaxTotalTokens:  lEmpty.TotalTokens + remTot,
		}
		_, recTotL, err := runSingleReaderReconsider(b.DamagedEp, brEmpty.Execution, lEmpty, recTotBudget, "qwen3-vl:2b-instruct", "qwen3-vl")
		if err != nil {
			t.Fatalf("runSingleReaderReconsider(remTot=%d): %v", remTot, err)
		}
		if err := recTotBudget.Within(recTotL); err != nil {
			t.Fatalf("reconsider overran total budget (remTot=%d): %v", remTot, err)
		}

		ensTotBudget := CostBudget{
			MaxCalls:        obsOnly.TotalCalls + 20,
			MaxInputTokens:  obsOnly.InputTokens + 1000,
			MaxOutputTokens: obsOnly.OutputTokens + 1000,
			MaxTotalTokens:  obsOnly.TotalTokens + remTot,
		}
		_, _, ensTotL, err := runRepeatedReaderEnsemble(b.DamagedEp, brEmpty.Execution, lEmpty, ensTotBudget, 3, cfg.ProbeSeed)
		if err != nil {
			t.Fatalf("runRepeatedReaderEnsemble(remTot=%d): %v", remTot, err)
		}
		if err := ensTotBudget.Within(ensTotL); err != nil {
			t.Fatalf("ensemble overran total budget (remTot=%d): %v", remTot, err)
		}
	}

	// Mid-loop call stop: only billed probes may return voted answers; unbilled probes must abstain as Unavailable.
	partialBudget := CostBudget{
		MaxCalls:        obsOnly.TotalCalls + 3,
		MaxInputTokens:  obsOnly.InputTokens + 4096,
		MaxOutputTokens: obsOnly.OutputTokens + 4096,
		MaxTotalTokens:  obsOnly.TotalTokens + 8192,
	}
	partNaive, partOrigin, partL, err := runRepeatedReaderEnsemble(b.DamagedEp, brEmpty.Execution, lEmpty, partialBudget, 3, cfg.ProbeSeed)
	if err != nil {
		t.Fatalf("runRepeatedReaderEnsemble(partial): %v", err)
	}
	if partL.EnsembleVoteCalls != 3 {
		t.Fatalf("expected 3 executed ensemble calls under partial budget, got %d", partL.EnsembleVoteCalls)
	}
	unavailNaive, unavailOrigin := 0, 0
	for _, a := range partNaive {
		if a.AbstentionReason == spec.AbstainUnavailable && a.RetrievedBytes == 0 && len(a.Citations) == 0 {
			unavailNaive++
		}
	}
	for _, a := range partOrigin {
		if a.AbstentionReason == spec.AbstainUnavailable && a.RetrievedBytes == 0 && len(a.Citations) == 0 {
			unavailOrigin++
		}
	}
	wantUnavail := len(b.DamagedEp.Probes) - 3
	if unavailNaive != wantUnavail || unavailOrigin != wantUnavail {
		t.Fatalf("expected %d Unavailable unbilled probes, got naive=%d origin=%d", wantUnavail, unavailNaive, unavailOrigin)
	}

	// Direct handler clamping check for max citations (4) + max auth_ids (16) from spec.DefaultBudgets().
	cites4 := []string{
		"obs-dev-0123456789abcdef",
		"obs-dev-1123456789abcdef",
		"obs-dev-2123456789abcdef",
		"obs-dev-3123456789abcdef",
	}
	auth16 := append(slices.Clone(cites4),
		"obs-dev-4123456789abcdef", "obs-dev-5123456789abcdef", "obs-dev-6123456789abcdef", "obs-dev-7123456789abcdef",
		"obs-dev-8123456789abcdef", "obs-dev-9123456789abcdef", "obs-dev-a123456789abcdef", "obs-dev-b123456789abcdef",
		"obs-dev-c123456789abcdef", "obs-dev-d123456789abcdef", "obs-dev-e123456789abcdef", "obs-dev-f123456789abcdef",
	)
	bigReply := wireProbeReply{
		Answer:  "left",
		Cites:   cites4,
		AuthIDs: auth16,
		Digest:  spec.SHA256Hex([]byte("big-reply")),
	}
	for _, capTok := range []int{45, 64, 80, 96, 256} {
		raw, err := marshalBoundedWireReply(bigReply, capTok)
		if err != nil {
			t.Fatalf("marshalBoundedWireReply(capTok=%d): %v", capTok, err)
		}
		tok := max(1, (len(raw)+3)/4)
		if tok > capTok {
			t.Fatalf("marshalBoundedWireReply(capTok=%d) emitted %d tokens (%dB)", capTok, tok, len(raw))
		}
		var decoded wireProbeReply
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("unmarshal bounded wire reply: %v", err)
		}
		authSet := make(map[string]bool, len(decoded.AuthIDs))
		for _, a := range decoded.AuthIDs {
			authSet[a] = true
		}
		for _, c := range decoded.Cites {
			if !authSet[c] {
				t.Fatalf("capTok=%d dropped cited ID %q from auth_ids", capTok, c)
			}
		}
	}
	if _, err := marshalBoundedWireReply(bigReply, 10); !errors.Is(err, model.ErrBudgetExceeded) {
		t.Fatalf("expected model.ErrBudgetExceeded for capTok=10, got %v", err)
	}

	// Tight remaining InputTokens must also stay strictly within budget.
	tightInBudget := CostBudget{
		MaxCalls:        obsOnly.TotalCalls + 20,
		MaxInputTokens:  obsOnly.InputTokens + 20,
		MaxOutputTokens: obsOnly.OutputTokens + 1000,
		MaxTotalTokens:  obsOnly.TotalTokens + 1000,
	}
	_, _, ensInL, err := runRepeatedReaderEnsemble(b.DamagedEp, brEmpty.Execution, lEmpty, tightInBudget, 3, cfg.ProbeSeed)
	if err != nil {
		t.Fatalf("runRepeatedReaderEnsemble(tightIn): %v", err)
	}
	if err := tightInBudget.Within(ensInL); err != nil {
		t.Fatalf("ensemble overran tight input budget: %v", err)
	}

	// StrongerModelLabel must be wired into AuditedInvoker's ModelCard and fallback whitespace cleanly.
	generousBudget := CostBudget{
		MaxCalls:        lEmpty.TotalCalls + 20,
		MaxInputTokens:  lEmpty.InputTokens + 4096,
		MaxOutputTokens: lEmpty.OutputTokens + 4096,
		MaxTotalTokens:  lEmpty.TotalTokens + 8192,
	}
	_, _, inv, err := runSingleReaderReconsiderAudited(b.DamagedEp, brEmpty.Execution, lEmpty, generousBudget, "custom-stronger-v9", "stronger-comparison")
	if err != nil {
		t.Fatalf("runSingleReaderReconsiderAudited: %v", err)
	}
	if inv.Card().Identity.ID != "custom-stronger-v9" {
		t.Fatalf("expected stronger model ID %q on AuditedInvoker, got %q", "custom-stronger-v9", inv.Card().Identity.ID)
	}

	wsSpendCfg := SpendSavingsConfig{
		StudyConfig: StudyConfig{
			WorldCount:         1,
			IncludeStrongerArm: true,
			StrongerModelLabel: "   ",
		},
		UseDamagedWorlds: true,
	}
	wsRep, err := RunSpendSavings(wsSpendCfg)
	if err != nil {
		t.Fatalf("RunSpendSavings(whitespace StrongerModelLabel): %v", err)
	}
	if wsRep.StrongerModelComparison == nil || wsRep.StrongerModelComparison.ModelMix != "stronger-comparison-reader-v1" || wsRep.StrongerModelComparison.StrongerModelLabel != "stronger-comparison-reader-v1" {
		t.Fatalf("expected whitespace StrongerModelLabel fallback, got %+v", wsRep.StrongerModelComparison)
	}
}
