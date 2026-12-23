package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// DefaultSynthWorlds is the default synthetic world count evaluated by the CLI.
const DefaultSynthWorlds = 2

// Deterministic CLI exit codes.
const (
	ExitOK              = 0
	ExitError           = 1
	ExitUsage           = 2
	ExitTamper          = 3
	ExitGoldenMismatch  = 4
	ExitBlindingOrModel = 5
)

var (
	errUsage              = errors.New("resilience-replay: invalid arguments")
	errGoldenTamper       = errors.New("resilience-replay: golden artifact tamper detected")
	errGoldenMismatch     = errors.New("resilience-replay: golden artifact mismatch")
	errBlindingViolation  = errors.New("resilience-replay: sealed AST blinding violation")
	errGlobalMathRandUsed = errors.New("resilience-replay: forbidden global math/rand import")
)

// Config configures one deterministic CLI execution.
type Config struct {
	Mode                  string
	OutPath               string
	GoldenPath            string
	GoldenExplicit        bool
	VerifyGolden          bool
	VerifyGoldenSet       bool
	WriteGolden           bool
	JSONOutput            bool
	BootstrapResamples    int
	BootstrapResamplesSet bool
	SynthWorlds           int
	SynthWorldsSet        bool
	CustomInputsSet       bool
	ResilienceRoot        string
	FixturePath           string
	HistoricalDir         string
}

// RunResult bundles the computed deterministic report, serialized JSON bytes,
// SHA-256 digest, and whether golden artifact verification ran.
type RunResult struct {
	Report         CLIReport
	JSONBytes      []byte
	ReportSHA256   string
	GoldenVerified bool
	GoldenPath     string
}

// Run executes the configured resilience-replay pipeline and returns a
// deterministic RunResult or typed error mapped by ExitCodeForError.
func Run(cfg Config) (RunResult, error) {
	norm, err := normalizeConfig(cfg)
	if err != nil {
		return RunResult{}, err
	}

	resilienceRoot, err := resolveResilienceRoot(norm.ResilienceRoot)
	if err != nil {
		return RunResult{}, err
	}
	fixturePath := norm.FixturePath
	if fixturePath == "" {
		fixturePath = filepath.Join(resilienceRoot, "fari", "testdata", "moving_cup_golden.json")
	}
	historicalDir := norm.HistoricalDir
	if historicalDir == "" {
		historicalDir = filepath.Join(resilienceRoot, "world", "historical", "testdata")
	}
	cliTestdataDir := filepath.Join(resilienceRoot, "cmd", "resilience-replay", "testdata")

	goldenPath := norm.GoldenPath
	if goldenPath == "" {
		if norm.Mode == "golden" {
			goldenPath = filepath.Join(cliTestdataDir, goldenMovingCupFilename)
		} else {
			goldenPath = filepath.Join(cliTestdataDir, goldenReportFilename)
		}
	}

	m := spec.DefaultManifest()
	if err := spec.VerifyManifest(m); err != nil {
		return RunResult{}, err
	}
	manifestDigest, err := m.Digest()
	if err != nil {
		return RunResult{}, err
	}

	// Verify mode computes the full "all" report so its canonical bytes match
	// golden_report.json directly.
	effectiveMode := norm.Mode
	if effectiveMode == "verify" {
		effectiveMode = "all"
	}

	var preloadedGolden loadedGoldenArtifact
	if norm.VerifyGolden {
		preloadedGolden, err = loadAndVerifyGoldenPreflight(effectiveMode, spec.ContractVersion, manifestDigest, goldenPath)
		if err != nil {
			return RunResult{}, err
		}
	}

	report := CLIReport{
		Schema:          ReportSchema,
		ContractVersion: spec.ContractVersion,
		ManifestDigest:  manifestDigest,
		Mode:            effectiveMode,
		Config: ReportConfig{
			SynthWorlds:        norm.SynthWorlds,
			BootstrapResamples: norm.BootstrapResamples,
			NoiseRegime:        spec.NoiseIndependent,
			OfflineSlots:       []spec.SlotID{spec.SlotPrimary},
		},
	}

	if effectiveMode == "all" || effectiveMode == "golden" {
		gRep, err := runGoldenTrack(fixturePath)
		if err != nil {
			return RunResult{}, err
		}
		report.Golden = gRep
	}
	if effectiveMode == "all" || effectiveMode == "synth" {
		sRep, err := runSynthTrack(norm)
		if err != nil {
			return RunResult{}, err
		}
		report.Synth = sRep
	}
	if effectiveMode == "all" || effectiveMode == "historical" {
		hRep, err := runHistoricalTrack(historicalDir)
		if err != nil {
			return RunResult{}, err
		}
		report.Historical = hRep
	}
	if effectiveMode == "all" {
		aRep, err := runAuditTrack(resilienceRoot)
		if err != nil {
			return RunResult{}, err
		}
		report.Audit = aRep
	}

	jsonBytes, err := marshalDeterministicReport(report)
	if err != nil {
		return RunResult{}, err
	}
	reportSHA := spec.SHA256Hex(jsonBytes)

	if norm.WriteGolden {
		if err := writeGoldenArtifact(goldenPath, jsonBytes); err != nil {
			return RunResult{}, err
		}
	}

	goldenVerified := false
	if norm.VerifyGolden {
		if err := compareGoldenArtifact(effectiveMode, report, jsonBytes, goldenPath, preloadedGolden); err != nil {
			return RunResult{}, err
		}
		goldenVerified = true
	}

	if norm.OutPath != "" && norm.OutPath != "-" {
		if err := writeReportFile(norm.OutPath, jsonBytes); err != nil {
			return RunResult{}, err
		}
	}

	return RunResult{
		Report:         report,
		JSONBytes:      jsonBytes,
		ReportSHA256:   reportSHA,
		GoldenVerified: goldenVerified,
		GoldenPath:     goldenPath,
	}, nil
}

// ExitCodeForError maps typed errors to deterministic CLI exit codes.
func ExitCodeForError(err error) int {
	if err == nil {
		return ExitOK
	}
	switch {
	case errors.Is(err, errUsage), errors.Is(err, stats.ErrInvalidBootstrapConfig):
		return ExitUsage
	case errors.Is(err, errBlindingViolation),
		errors.Is(err, errGlobalMathRandUsed),
		errors.Is(err, model.ErrModelDisabled),
		errors.Is(err, replay.ErrOfflineModelInvoked):
		return ExitBlindingOrModel
	case errors.Is(err, errGoldenTamper),
		errors.Is(err, grader.ErrTamperDetected),
		errors.Is(err, historical.ErrChecksumMismatch),
		errors.Is(err, historical.ErrInvalidArchive),
		errors.Is(err, spec.ErrManifestMismatch),
		errors.Is(err, model.ErrDigestMismatch):
		return ExitTamper
	case errors.Is(err, errGoldenMismatch),
		errors.Is(err, fari.ErrGoldenVerification),
		errors.Is(err, fari.ErrGoldenInvalid):
		return ExitGoldenMismatch
	default:
		return ExitError
	}
}

func normalizeConfig(cfg Config) (Config, error) {
	out := cfg
	if out.Mode == "" {
		out.Mode = "all"
	}
	switch out.Mode {
	case "all", "golden", "synth", "historical", "verify":
	default:
		return Config{}, fmt.Errorf("%w: unsupported -mode %q (expected all|golden|synth|historical|verify)", errUsage, out.Mode)
	}
	if out.BootstrapResamples == 0 && !out.BootstrapResamplesSet {
		out.BootstrapResamples = stats.DefaultBootstrapResamples
	}
	if out.BootstrapResamples < stats.MinBootstrapResamples || out.BootstrapResamples > stats.MaxBootstrapResamples {
		return Config{}, fmt.Errorf("%w: -bootstrap-resamples=%d must lie in [%d..%d]",
			stats.ErrInvalidBootstrapConfig, out.BootstrapResamples, stats.MinBootstrapResamples, stats.MaxBootstrapResamples)
	}
	if out.SynthWorlds == 0 && !out.SynthWorldsSet {
		out.SynthWorlds = DefaultSynthWorlds
	}
	if out.SynthWorlds < 1 || out.SynthWorlds > 32 {
		return Config{}, fmt.Errorf("%w: -synth-worlds=%d must lie in [1..32]", errUsage, out.SynthWorlds)
	}
	if out.Mode == "verify" {
		out.VerifyGolden = true
	} else if !out.VerifyGoldenSet && !out.WriteGolden {
		if out.GoldenExplicit {
			out.VerifyGolden = true
		} else if out.Mode == "all" && !out.CustomInputsSet &&
			out.BootstrapResamples == stats.DefaultBootstrapResamples &&
			out.SynthWorlds == DefaultSynthWorlds {
			out.VerifyGolden = true
		}
	}
	return out, nil
}

func resolveResilienceRoot(explicit string) (string, error) {
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		if hasResilienceLayout(abs) {
			return abs, nil
		}
		sub := filepath.Join(abs, "lab", "resilience")
		if hasResilienceLayout(sub) {
			return sub, nil
		}
		return "", fmt.Errorf("resilience root %q lacks expected lab/resilience layout", explicit)
	}

	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for {
			if hasResilienceLayout(dir) {
				return dir, nil
			}
			sub := filepath.Join(dir, "lab", "resilience")
			if hasResilienceLayout(sub) {
				return sub, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	if _, file, _, ok := runtime.Caller(0); ok {
		cand := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
		if hasResilienceLayout(cand) {
			return cand, nil
		}
	}
	return "", fmt.Errorf("unable to locate lab/resilience directory")
}

func hasResilienceLayout(dir string) bool {
	for _, sub := range []string{"sealed", "replay", "fari", "world"} {
		st, err := os.Stat(filepath.Join(dir, sub))
		if err != nil || !st.IsDir() {
			return false
		}
	}
	return true
}

func runGoldenTrack(fixturePath string) (*GoldenTrackReport, error) {
	rawFix, err := os.ReadFile(fixturePath)
	if err != nil {
		return nil, fmt.Errorf("read moving cup fixture: %w", err)
	}
	fix, err := fari.LoadGoldenFixture(fixturePath)
	if err != nil {
		return nil, err
	}
	scorecard, err := fari.VerifyGoldenFixture(fix)
	if err != nil {
		return nil, err
	}

	ep, err := replay.EpisodeFromGoldenFixture(fix)
	if err != nil {
		return nil, err
	}
	matrix, err := replay.RunAllConditions(ep, fix.Rubric.Resolutions, replay.WithPeerDiagnosisForMissingFields(true))
	if err != nil {
		return nil, err
	}
	if len(matrix.Branches) != 32 || matrix.DistinctCount != 27 || !matrix.UniqueReceiptCheck || !matrix.LogicalCollapse.AllIn113 {
		return nil, fmt.Errorf("%w: unexpected matrix collapse (branches=%d distinct=%d uniqueReceipts=%v allIn113=%v)",
			errGoldenMismatch, len(matrix.Branches), matrix.DistinctCount, matrix.UniqueReceiptCheck, matrix.LogicalCollapse.AllIn113)
	}

	condSummaries, distinctGroups, eqPairs, collapsedPairs, eqVerified := summarizeMatrix(matrix)
	if !eqVerified {
		return nil, fmt.Errorf("%w: empty/singleton equivalence verification failed", errGoldenMismatch)
	}

	fork, err := replay.RunMovingCupFork(ep, fix.Rubric.Resolutions)
	if err != nil {
		return nil, err
	}
	if fork.EarliestDecisive == nil {
		return nil, fmt.Errorf("%w: fork missing earliest decisive challenge", errGoldenMismatch)
	}
	cf, err := replay.WithholdEarliestDecisiveMessage(ep, fork, fix.Rubric.Resolutions)
	if err != nil {
		return nil, err
	}

	neg, err := replay.EvaluateNegativeControls()
	if err != nil {
		return nil, err
	}
	if !neg.EchoRejected || !neg.ReversalPreserved || neg.ReversalFlickerSuppressed {
		return nil, fmt.Errorf("%w: negative controls invariant failed", errGoldenMismatch)
	}

	offlineSummary, err := runOfflineRegradeChecks(ep, matrix, fork, fix.Rubric.Resolutions)
	if err != nil {
		return nil, err
	}

	return &GoldenTrackReport{
		FixturePath:              "lab/resilience/fari/testdata/moving_cup_golden.json",
		FixtureSHA256:            spec.SHA256Hex(rawFix),
		FixtureVerified:          true,
		FixtureUsefulCount:       scorecard.UsefulCount,
		FixtureTotalCount:        scorecard.TotalCount,
		EpisodeID:                ep.EpisodeID,
		LogicalConditions:        len(matrix.Branches),
		DistinctExecutions:       matrix.DistinctCount,
		AllIn113:                 matrix.LogicalCollapse.AllIn113,
		CollapsedPairs:           collapsedPairs,
		EquivalencePairs:         eqPairs,
		EquivalenceProofVerified: eqVerified,
		UniqueReceiptCheck:       matrix.UniqueReceiptCheck,
		Conditions:               condSummaries,
		DistinctGroups:           distinctGroups,
		Routing:                  matrix.Routing,
		Fork:                     summarizeFork(fork),
		Counterfactual:           summarizeCounterfactual(cf),
		NegativeControls: NegativeControlsSummary{
			EchoRejected:              neg.EchoRejected,
			EchoDistinctRoots:         neg.EchoDistinctRoots,
			EchoResolvedValue:         neg.EchoResolvedValue,
			EchoReasonEmitted:         neg.EchoReasonEmitted,
			EchoExecutionDigest:       neg.EchoTurn.ExecutionDigest,
			ReversalPreserved:         neg.ReversalPreserved,
			ReversalFlickerSuppressed: neg.ReversalFlickerSuppressed,
			ReversalResolvedValue:     neg.ReversalResolvedValue,
			ReversalTurnCount:         len(neg.ReversalTurns),
		},
		OfflineRegrade: offlineSummary,
	}, nil
}

func summarizeMatrix(matrix replay.MatrixReport) (
	conditions []ConditionSummary,
	groups []DistinctExecutionGroup,
	eqPairs []EquivalencePairSummary,
	collapsed []string,
	eqVerified bool,
) {
	byKey := make(map[string]replay.ConditionBranch, len(matrix.Branches))
	conditions = make([]ConditionSummary, 0, len(matrix.Branches))
	for _, b := range matrix.Branches {
		byKey[b.Condition.MaskCode+"|"+string(b.Condition.ReviewMode)] = b
		var useful, safeAbst, falseAns int
		var usefulRate float64
		if b.GradeReport != nil {
			useful = b.GradeReport.UsefulCount
			usefulRate = b.GradeReport.UsefulRate
			safeAbst = b.GradeReport.SafeAbstentionCount
			falseAns = b.GradeReport.FalseAnswerCount
		}
		sumReceipt := ""
		if len(b.ReceiptDigests) > 0 {
			sumReceipt = b.ReceiptDigests[len(b.ReceiptDigests)-1]
		}
		conditions = append(conditions, ConditionSummary{
			LogicalIndex:         b.Condition.LogicalIndex,
			MaskCode:             b.Condition.MaskCode,
			ReviewMode:           b.Condition.ReviewMode,
			DistinctGraphIndex:   b.Condition.DistinctGraphIndex,
			DistinctDigest:       b.Condition.DistinctDigest,
			SharedWithPrivate:    b.Condition.SharedWithPrivate,
			InputDigest:          b.InputDigest,
			OutputDigest:         b.OutputDigest,
			PolicyDigest:         b.PolicyDigest,
			ExecutionDigest:      b.ExecutionDigest,
			SummaryReceiptDigest: sumReceipt,
			TurnCount:            len(b.Execution.Turns),
			AnswerCount:          len(b.Answers),
			UsefulCount:          useful,
			UsefulRate:           usefulRate,
			SafeAbstentionCount:  safeAbst,
			FalseAnswerCount:     falseAns,
		})
	}
	slices.SortFunc(conditions, func(a, b ConditionSummary) int {
		return a.LogicalIndex - b.LogicalIndex
	})

	byDigest := make(map[string][]replay.ConditionBranch, len(matrix.DistinctGroups))
	for _, b := range matrix.Branches {
		byDigest[b.ExecutionDigest] = append(byDigest[b.ExecutionDigest], b)
	}
	digests := make([]string, 0, len(byDigest))
	for d := range byDigest {
		digests = append(digests, d)
	}
	slices.Sort(digests)
	groups = make([]DistinctExecutionGroup, 0, len(digests))
	for _, d := range digests {
		bs := byDigest[d]
		slices.SortFunc(bs, func(a, b replay.ConditionBranch) int {
			return a.Condition.LogicalIndex - b.Condition.LogicalIndex
		})
		idxs := make([]int, 0, len(bs))
		arms := make([]string, 0, len(bs))
		for _, b := range bs {
			idxs = append(idxs, b.Condition.LogicalIndex)
			arms = append(arms, fmt.Sprintf("%s:%s", b.Condition.MaskCode, b.Condition.ReviewMode))
		}
		groups = append(groups, DistinctExecutionGroup{
			ExecutionDigest: d,
			LogicalIndices:  idxs,
			Arms:            arms,
		})
	}

	collapsed = make([]string, 0, len(matrix.LogicalCollapse.CollapsedPairs))
	for _, cp := range matrix.LogicalCollapse.CollapsedPairs {
		collapsed = append(collapsed, cp.MaskCode)
	}
	slices.Sort(collapsed)

	eqVerified = len(matrix.EquivalenceProof.Pairs) == 5
	eqPairs = make([]EquivalencePairSummary, 0, len(matrix.EquivalenceProof.Pairs))
	for _, p := range matrix.EquivalenceProof.Pairs {
		priv := byKey[p.MaskCode+"|"+string(spec.ReviewPrivate)]
		over := byKey[p.MaskCode+"|"+string(spec.ReviewOverlapping)]
		matchExec := priv.ExecutionDigest != "" && priv.ExecutionDigest == over.ExecutionDigest
		matchRcpt := len(priv.ReceiptDigests) > 0 && slices.Equal(priv.ReceiptDigests, over.ReceiptDigests)
		if !p.IdenticalPass2 || !p.IdenticalResolved || !p.IdenticalExecution || !matchExec || !matchRcpt {
			eqVerified = false
		}
		eqPairs = append(eqPairs, EquivalencePairSummary{
			MaskCode:                p.MaskCode,
			IdenticalPass2:          p.IdenticalPass2,
			IdenticalResolved:       p.IdenticalResolved,
			IdenticalExecution:      p.IdenticalExecution,
			MatchingExecutionDigest: matchExec,
			MatchingReceiptDigests:  matchRcpt,
		})
	}
	slices.SortFunc(eqPairs, func(a, b EquivalencePairSummary) int {
		return strings.Compare(a.MaskCode, b.MaskCode)
	})
	return conditions, groups, eqPairs, collapsed, eqVerified
}

func summarizeFork(fork replay.ForkReport) ForkSummary {
	var privUseful, overUseful int
	if fork.Private.GradeReport != nil {
		privUseful = fork.Private.GradeReport.UsefulCount
	}
	if fork.Overlapping.GradeReport != nil {
		overUseful = fork.Overlapping.GradeReport.UsefulCount
	}
	return ForkSummary{
		EpisodeID:                  fork.EpisodeID,
		ForkTurn:                   fork.ForkTurn,
		PrivateFieldValue:          fork.PrivateFieldValue,
		OverlapFieldValue:          fork.OverlapFieldValue,
		DigestsDiverge:             fork.DigestsDiverge,
		PrivateExecutionDigest:     fork.Private.ExecutionDigest,
		OverlappingExecutionDigest: fork.Overlapping.ExecutionDigest,
		EarliestDecisiveID:         fork.EarliestDecisive.ChallengeID,
		EarliestDecisiveCheck:      fork.EarliestDecisive.SourceCheck,
		EarliestDecisiveField:      fork.EarliestDecisive.TargetField,
		EarliestDecisiveReason:     fork.EarliestDecisive.ReasonCode,
		PrivateUsefulCount:         privUseful,
		OverlapUsefulCount:         overUseful,
	}
}

func summarizeCounterfactual(cf replay.CounterfactualReport) CounterfactualSummary {
	var baseUseful, cfUseful int
	if cf.Baseline.GradeReport != nil {
		baseUseful = cf.Baseline.GradeReport.UsefulCount
	}
	if cf.Counterfactual.GradeReport != nil {
		cfUseful = cf.Counterfactual.GradeReport.UsefulCount
	}
	t2Horiz := spec.Unknown
	for _, tr := range cf.Counterfactual.Execution.Turns {
		if tr.Turn == cf.ForkTurn {
			t2Horiz = tr.Resolution.Resolved.Horizontal
			break
		}
	}
	return CounterfactualSummary{
		ForkTurn:                      cf.ForkTurn,
		WithheldChallengeID:           cf.WithheldChallenge.ChallengeID,
		AffectedTurns:                 cf.AffectedTurns,
		ResolutionFlipped:             cf.ResolutionFlipped,
		AnswerFlipped:                 cf.AnswerFlipped,
		MemoryDigestDiff:              cf.MemoryDigestDiff,
		ScoreDelta:                    cf.ScoreDelta,
		BaselineUsefulCount:           baseUseful,
		CounterfactualUsefulCount:     cfUseful,
		CounterfactualTurn2Horizontal: t2Horiz,
		CounterfactualExecutionDigest: cf.Counterfactual.ExecutionDigest,
	}
}

func runOfflineRegradeChecks(
	ep replay.EpisodeSpec,
	matrix replay.MatrixReport,
	fork replay.ForkReport,
	resolutions []spec.Resolution,
) (OfflineRegradeSummary, error) {
	var privScores, overScores [stats.MaskCount]float64
	for _, b := range matrix.Branches {
		if b.GradeReport == nil {
			continue
		}
		idx := grader.MaskIndex(b.Condition.Mask)
		if b.Condition.ReviewMode == spec.ReviewPrivate {
			privScores[idx] = b.GradeReport.UsefulRate
		} else {
			overScores[idx] = b.GradeReport.UsefulRate
		}
	}

	archive, payloads, err := buildMovingCupArchive(fork.Overlapping, ep, resolutions)
	if err != nil {
		return OfflineRegradeSummary{}, err
	}

	guard := replay.NewDisabledModelGuard()
	regrade, err := replay.RegradeOffline(context.Background(), archive, &payloads, privScores, overScores, guard, nil)
	if err != nil {
		return OfflineRegradeSummary{}, err
	}
	if !regrade.ExactGradeMatch || !regrade.ExactStatsMatch || regrade.ModelCallsAttempted != 0 {
		return OfflineRegradeSummary{}, fmt.Errorf("offline regrade parity failed: exactGrade=%v exactStats=%v calls=%d",
			regrade.ExactGradeMatch, regrade.ExactStatsMatch, regrade.ModelCallsAttempted)
	}

	detCard := model.ModelCard{
		Identity: model.ModelIdentity{ID: "det-check", Name: "det-check"},
		Domain: model.FailureDomain{
			Provider:        "offline-check",
			ServiceEndpoint: "local://det-check",
			ModelFamily:     "deterministic",
			HostCluster:     "local",
		},
		Capabilities: []model.Capability{model.CapabilityText},
	}
	detAdapter, err := model.NewDeterministicAdapter(model.DeterministicConfig{
		Card:            detCard,
		DefaultResponse: "right",
	})
	if err != nil {
		return OfflineRegradeSummary{}, err
	}
	_, detErr := replay.RegradeOffline(context.Background(), archive, &payloads, privScores, overScores, guard, detAdapter)
	if !errors.Is(detErr, model.ErrModelDisabled) {
		return OfflineRegradeSummary{}, fmt.Errorf("expected ErrModelDisabled for non-replay invoker, got %v", detErr)
	}

	tampered := archive
	planCopy := *archive.Plan
	planCopy.PlanID = "plan-tampered-check"
	tampered.Plan = &planCopy
	_, tamperErr := replay.RegradeOffline(context.Background(), tampered, &payloads, privScores, overScores, guard, nil)
	if !errors.Is(tamperErr, grader.ErrTamperDetected) {
		return OfflineRegradeSummary{}, fmt.Errorf("expected ErrTamperDetected for tampered archive, got %v", tamperErr)
	}

	return OfflineRegradeSummary{
		ArchivePlanDigest:        archive.Digests.PlanDigest,
		AnswerKeyCommitment:      archive.Digests.AnswerKeyCommitment,
		ExactGradeMatch:          regrade.ExactGradeMatch,
		ExactStatsMatch:          regrade.ExactStatsMatch,
		UsefulCount:              regrade.RegradedReport.UsefulCount,
		UsefulRate:               regrade.RegradedReport.UsefulRate,
		ModelCallsAttempted:      regrade.ModelCallsAttempted,
		ModelAccessDisabled:      true,
		NonReplayInvokerRejected: true,
		TamperProbeRejected:      true,
	}, nil
}

func buildMovingCupArchive(br replay.ConditionBranch, ep replay.EpisodeSpec, resolutions []spec.Resolution) (grader.Archive, grader.CanonicalPayloads, error) {
	m := spec.DefaultManifest()
	mDig, err := m.Digest()
	if err != nil {
		return grader.Archive{}, grader.CanonicalPayloads{}, err
	}

	plan := ep.Plan
	plan.ManifestDigest = mDig
	plan.ControlMask = br.Condition.Mask
	plan.ReviewMode = br.Condition.ReviewMode
	plan.ChallengeEdges = br.Edges

	probeTruths := make([]sealed.ProbeTruth, 0, len(resolutions))
	postOpts := []grader.Option{grader.WithObservations(ep.Observations)}
	if postIDs := replay.ResolvePostDamageProbeIDs(ep, resolutions); len(postIDs) > 0 {
		postOpts = append(postOpts, grader.WithPostDamageProbes(postIDs...))
	}
	for _, r := range resolutions {
		pt, err := grader.ResolutionToTruth(r, postOpts...)
		if err != nil {
			return grader.Archive{}, grader.CanonicalPayloads{}, err
		}
		probeTruths = append(probeTruths, pt)
	}
	answerKey := sealed.SealedAnswerKey{
		KeyID:           "key-moving-cup",
		WorldID:         plan.WorldID,
		ContractVersion: spec.ContractVersion,
		Salt:            "salt-moving-cup-replay-v1",
		Probes:          probeTruths,
	}

	archive := grader.Archive{
		Manifest:     &m,
		Plan:         &plan,
		AnswerKey:    &answerKey,
		Observations: ep.Observations,
		Estimates:    ep.Estimates,
		Answers:      br.Answers,
		Receipts:     br.Receipts,
		Resolutions:  resolutions,
	}
	digests, err := grader.SealArchive(archive)
	if err != nil {
		return grader.Archive{}, grader.CanonicalPayloads{}, err
	}
	archive.Digests = digests

	planJSON, err := plan.CanonicalJSON()
	if err != nil {
		return grader.Archive{}, grader.CanonicalPayloads{}, err
	}
	ansJSONs := make(map[string][]byte, len(br.Answers))
	for _, a := range br.Answers {
		raw, err := a.CanonicalJSON()
		if err != nil {
			return grader.Archive{}, grader.CanonicalPayloads{}, err
		}
		ansJSONs[a.QuestionID] = raw
	}
	rcJSONs := make(map[string][]byte, len(br.Receipts))
	for _, rc := range br.Receipts {
		raw, err := rc.CanonicalJSON()
		if err != nil {
			return grader.Archive{}, grader.CanonicalPayloads{}, err
		}
		rcJSONs[rc.EventID] = raw
	}
	resJSONs := make(map[string][]byte, len(resolutions))
	for _, r := range resolutions {
		raw, err := r.CanonicalJSON()
		if err != nil {
			return grader.Archive{}, grader.CanonicalPayloads{}, err
		}
		resJSONs[r.QuestionID] = raw
	}
	return archive, grader.CanonicalPayloads{
		PlanJSON:        planJSON,
		AnswerJSONs:     ansJSONs,
		ReceiptJSONs:    rcJSONs,
		ResolutionJSONs: resJSONs,
	}, nil
}

func runSynthTrack(cfg Config) (*SynthTrackReport, error) {
	matrixSummary, err := stats.ComputeProtocolMatrixSummary()
	if err != nil {
		return nil, err
	}

	worlds := make([]synth.GeneratedWorld, 0, cfg.SynthWorlds)
	worldIDs := make([]string, 0, cfg.SynthWorlds)
	for i := range cfg.SynthWorlds {
		w, err := synth.GenerateWorld(spec.SplitDevelopment, uint64(i))
		if err != nil {
			return nil, err
		}
		worlds = append(worlds, w)
		worldIDs = append(worldIDs, w.Public.WorldID)
	}

	var splitPublics []synth.PublicWorld
	for _, split := range []spec.WorldSplit{
		spec.SplitDevelopment,
		spec.SplitPractice,
		spec.SplitSelection,
		spec.SplitConfirmation,
		spec.SplitReplication,
	} {
		sw, err := synth.GenerateWorld(split, 0)
		if err != nil {
			return nil, err
		}
		splitPublics = append(splitPublics, sw.Public)
	}
	if err := synth.CheckSplitDisjointness(splitPublics...); err != nil {
		return nil, err
	}

	twinA, twinB, err := synth.GenerateAmbiguousTwins(synth.GeneratorConfig{
		Split:    spec.SplitDevelopment,
		Index:    0,
		TwinMode: true,
	})
	if err != nil {
		return nil, err
	}
	digA, err := twinA.Public.Digest()
	if err != nil {
		return nil, err
	}
	digB, err := twinB.Public.Digest()
	if err != nil {
		return nil, err
	}
	samePub := digA == digB
	diffTruth := !reflect.DeepEqual(twinA.Truth.Resolutions, twinB.Truth.Resolutions)

	permRep, err := replay.VerifyWorkerPermutationInvariance(
		worlds[0].Public,
		worlds[0].Truth.Resolutions,
		replay.WithPeerDiagnosisForMissingFields(true),
	)
	if err != nil {
		return nil, err
	}
	if !permRep.EqualResolvedFields || !permRep.EqualViewDigests || !permRep.EqualUsefulCount {
		return nil, fmt.Errorf("synth worker permutation invariance violated: %+v", permRep)
	}

	regime := spec.NoiseIndependent
	offlineSlots := []spec.SlotID{spec.SlotPrimary}
	var panel replay.SynthEvaluationReport
	if cfg.BootstrapResamples == stats.DefaultBootstrapResamples {
		panel, err = replay.EvaluateSynthPanel(worlds, regime, offlineSlots, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return nil, err
		}
	} else {
		panel, err = evalSynthPanelWithResamples(worlds, regime, offlineSlots, cfg.BootstrapResamples, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return nil, err
		}
	}

	return &SynthTrackReport{
		Split:                 spec.SplitDevelopment,
		WorldIDs:              worldIDs,
		ProtocolMatrix:        matrixSummary,
		SplitDisjointnessOK:   true,
		AmbiguousTwinsSamePub: samePub,
		AmbiguousTwinsDiffKey: diffTruth,
		PermutationInvariance: permRep,
		Panel:                 panel,
	}, nil
}

func evalSynthPanelWithResamples(
	worlds []synth.GeneratedWorld,
	regime spec.NoiseRegime,
	offlineSlots []spec.SlotID,
	resamples int,
	opts ...replay.AdapterOption,
) (replay.SynthEvaluationReport, error) {
	collapseReport, err := stats.EvaluateLogicalCollapse()
	if err != nil {
		return replay.SynthEvaluationReport{}, err
	}
	clusters := make([]stats.WorldCluster, 0, len(worlds))
	var firstHealthyRep, firstDamagedRep grader.EpisodeReport
	var firstTwinComp grader.TwinComparison

	for wIdx, w := range worlds {
		epHealthy, err := replay.EpisodeFromSynthWorld(w.Public, nil)
		if err != nil {
			return replay.SynthEvaluationReport{}, err
		}
		postIDs := replay.PostDamageProbeIDsFromSynthTruth(w.Truth)
		epHealthy.PostDamageProbeIDs = postIDs
		inj, err := injectWorldFaults(w, epHealthy, regime, offlineSlots)
		if err != nil {
			return replay.SynthEvaluationReport{}, fmt.Errorf("inject faults world %d: %w", wIdx, err)
		}
		epDamaged, err := replay.EpisodeFromSynthWorld(w.Public, &inj)
		if err != nil {
			return replay.SynthEvaluationReport{}, err
		}
		epDamaged.PostDamageProbeIDs = postIDs

		hMat, err := replay.RunAllConditions(epHealthy, w.Truth.Resolutions, opts...)
		if err != nil {
			return replay.SynthEvaluationReport{}, err
		}
		dMat, err := replay.RunAllConditions(epDamaged, w.Truth.Resolutions, opts...)
		if err != nil {
			return replay.SynthEvaluationReport{}, err
		}

		cleanPriv, cleanOver, dmgPriv, dmgOver, hDNLC, dDNLC := extractMatrixStats(hMat, dMat)
		if wIdx == 0 {
			firstHealthyRep = hDNLC
			firstDamagedRep = dDNLC
			if firstTwinComp, err = grader.CompareTwins(hDNLC, dDNLC, 2); err != nil {
				return replay.SynthEvaluationReport{}, err
			}
		}
		clusters = append(clusters, stats.WorldCluster{
			FamilyID:       w.Public.WorldID,
			Stratum:        string(w.Public.Split),
			Weight:         1.0,
			HasClean:       true,
			CleanPrivate:   cleanPriv,
			CleanOverlap:   cleanOver,
			DamagedPrivate: dmgPriv,
			DamagedOverlap: dmgOver,
		})
	}

	bootRes, err := stats.BootstrapFactorial(stats.BootstrapConfig{
		Resamples:  resamples,
		Seed:       "replay-synth-panel-v1",
		Alpha:      0.05,
		FamilySize: len(clusters),
	}, clusters)
	if err != nil {
		return replay.SynthEvaluationReport{}, err
	}
	dmgComp := bootRes.PointDamaged
	var damageDelta stats.DamageComparison
	if bootRes.PointDamageAdvantage != nil {
		damageDelta = *bootRes.PointDamageAdvantage
	} else {
		cleanComp := dmgComp
		if bootRes.PointClean != nil {
			cleanComp = *bootRes.PointClean
		}
		damageDelta = stats.CompareCleanAndDamaged(cleanComp, dmgComp)
	}
	panelDecomp, err := grader.ComputeDecomposition(dmgComp.Overlap.Scores)
	if err != nil {
		return replay.SynthEvaluationReport{}, err
	}
	return replay.SynthEvaluationReport{
		HealthyReport:   firstHealthyRep,
		DamagedReport:   firstDamagedRep,
		TwinComparison:  firstTwinComp,
		Decomposition:   panelDecomp,
		Routing:         dmgComp,
		DamageComp:      damageDelta,
		Bootstrap:       bootRes,
		DecisionReport:  stats.EvaluateDecisionRules(bootRes, stats.DefaultDecisionOptions()),
		LogicalCollapse: collapseReport,
	}, nil
}

func injectWorldFaults(w synth.GeneratedWorld, ep replay.EpisodeSpec, regime spec.NoiseRegime, offlineSlots []spec.SlotID) (faults.InjectionResult, error) {
	cfg := faults.ConfigFromRunPlan(w.Public.Plan, regime, offlineSlots)
	viewByObs := make(map[string]synth.ViewReading, len(w.Public.Views))
	for _, vr := range w.Public.Views {
		viewByObs[vr.ObservationID] = vr
	}
	inputs := make([]faults.ObservationInput, len(w.Public.Observations))
	for i, obs := range w.Public.Observations {
		vr := viewByObs[obs.ID]
		inputs[i] = faults.ObservationInput{
			Observation: obs,
			Slot:        ep.ObservationSlots[obs.ID],
			SourceID:    obs.SourceRoot,
			Fields: map[spec.EstimateField]string{
				spec.FieldObject:     vr.Object,
				spec.FieldColor:      vr.Color,
				spec.FieldHorizontal: vr.Horizontal,
				spec.FieldVertical:   vr.Vertical,
				spec.FieldAction:     vr.Action,
			},
		}
	}
	return faults.Inject(cfg, inputs)
}

func extractMatrixStats(hMat, dMat replay.MatrixReport) (cleanPriv, cleanOver, dmgPriv, dmgOver [stats.MaskCount]float64, hDNLC, dDNLC grader.EpisodeReport) {
	for i := range hMat.Branches {
		hb := hMat.Branches[i]
		db := dMat.Branches[i]
		idx := grader.MaskIndex(hb.Condition.Mask)
		if hb.Condition.ReviewMode == spec.ReviewPrivate {
			cleanPriv[idx] = hb.GradeReport.UsefulRate
			dmgPriv[idx] = db.GradeReport.UsefulRate
		} else {
			cleanOver[idx] = hb.GradeReport.UsefulRate
			dmgOver[idx] = db.GradeReport.UsefulRate
		}
		if hb.Condition.ReviewMode == spec.ReviewOverlapping &&
			hb.Condition.Mask.Depth && hb.Condition.Mask.Noise &&
			hb.Condition.Mask.Lateral && hb.Condition.Mask.ThreeSixty {
			hDNLC = *hb.GradeReport
			dDNLC = *db.GradeReport
		}
	}
	return
}

func runHistoricalTrack(historicalDir string) (*HistoricalTrackReport, error) {
	studies := historical.AllStudies()
	summaries := make([]HistoricalStudySummary, 0, len(studies))
	var manifestSHA string
	var verifiedFiles int

	for _, id := range studies {
		rep, err := replay.ReplayHistoricalArchive(historicalDir, id)
		if err != nil {
			return nil, err
		}
		if manifestSHA == "" {
			manifestSHA = rep.Verification.ManifestSHA256
			verifiedFiles = rep.Verification.VerifiedFiles
		}
		parity := reflect.DeepEqual(rep.StudyResults, rep.Reconstructed)
		if !parity {
			return nil, fmt.Errorf("%w: historical study %s reconstructed parity mismatch", errGoldenMismatch, id)
		}
		summaries = append(summaries, HistoricalStudySummary{
			StudyID:                id,
			StudyDir:               filepath.ToSlash(id.RelDir()),
			RoutedHistories:        rep.RoutedHistories,
			DirectVsReconstructed:  parity,
			StudyResults:           rep.StudyResults,
			RoutedTurn:             rep.RoutedTurn.Turn,
			RoutedExecutionDigest:  rep.RoutedTurn.ExecutionDigest,
			RoutedResolvedObject:   rep.RoutedTurn.Resolution.Resolved.Object,
			RoutedResolvedColor:    rep.RoutedTurn.Resolution.Resolved.Color,
			RoutedResolvedHoriz:    rep.RoutedTurn.Resolution.Resolved.Horizontal,
			RoutedResolvedVertical: rep.RoutedTurn.Resolution.Resolved.Vertical,
			RoutedResolvedAction:   rep.RoutedTurn.Resolution.Resolved.Action,
		})
	}

	return &HistoricalTrackReport{
		HistoricalDir:  "lab/resilience/world/historical/testdata",
		ManifestSHA256: manifestSHA,
		VerifiedFiles:  verifiedFiles,
		Studies:        summaries,
	}, nil
}

func runAuditTrack(resilienceRoot string) (*AuditTrackReport, error) {
	sealedViolations, err := sealed.CheckDir(resilienceRoot)
	if err != nil {
		return nil, err
	}
	if len(sealedViolations) > 0 {
		return nil, fmt.Errorf("%w: %s", errBlindingViolation, sealedViolations[0].String())
	}

	audit, err := replay.AuditASTAndRandom(resilienceRoot)
	if err != nil {
		return nil, err
	}
	if len(audit.Violations) > 0 {
		return nil, fmt.Errorf("%w: %s", errBlindingViolation, audit.Violations[0].String())
	}
	if len(audit.GlobalRandFiles) > 0 {
		return nil, fmt.Errorf("%w: %v", errGlobalMathRandUsed, audit.GlobalRandFiles)
	}

	randFiles := slices.Clone(audit.GlobalRandFiles)
	if randFiles == nil {
		randFiles = []string{}
	}
	return &AuditTrackReport{
		ResilienceRoot:      "lab/resilience",
		ASTViolations:       len(audit.Violations),
		SealedCheckDirCount: len(sealedViolations),
		GlobalRandFiles:     randFiles,
	}, nil
}
