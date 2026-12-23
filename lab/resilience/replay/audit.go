package replay

import (
	"context"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// OfflineRegradeReport verifies deterministic offline re-grading and stats
// computation with model access strictly disabled.
type OfflineRegradeReport struct {
	OriginalReport      grader.EpisodeReport
	RegradedReport      grader.EpisodeReport
	OriginalRouting     stats.RoutingComparison
	RegradedRouting     stats.RoutingComparison
	ExactGradeMatch     bool
	ExactStatsMatch     bool
	ModelCallsAttempted int
}

// WorkerPermutationReport summarizes worker-ID and input-order permutation
// invariance over a synthetic world episode.
type WorkerPermutationReport struct {
	OriginalExecutionDigest string
	PermutedExecutionDigest string
	EqualResolvedFields     bool
	EqualViewDigests        bool
	EqualUsefulCount        bool
	OriginalUseful          int
	PermutedUseful          int
}

// SynthEvaluationReport summarizes integrating world/synth, eval/faults,
// control/router + SwitchRegistry, eval/grader, and eval/stats.
type SynthEvaluationReport struct {
	HealthyReport   grader.EpisodeReport
	DamagedReport   grader.EpisodeReport
	TwinComparison  grader.TwinComparison
	Decomposition   grader.InteractionReport
	Routing         stats.RoutingComparison
	DamageComp      stats.DamageComparison
	Bootstrap       stats.BootstrapResult
	DecisionReport  stats.DecisionReport
	LogicalCollapse stats.LogicalCollapseReport
}

// HistoricalReplayReport summarizes verifying and replaying a historical study
// alongside live SwitchRegistry/Router routing of one reconstructed history.
type HistoricalReplayReport struct {
	Verification    historical.ManifestVerification
	StudyResults    historical.StudyResults
	Reconstructed   historical.StudyResults
	RoutedTurn      router.TurnResult
	RoutedHistories int
}

// BlindingAuditReport holds AST import-blinding and global math/rand audit counts.
type BlindingAuditReport struct {
	Violations      []sealed.BlindingViolation
	GlobalRandFiles []string
}

// RegradeOffline verifies canonical archive integrity and deterministically
// re-runs eval/grader and eval/stats over saved answers and receipts with model
// invocation strictly enforced through guard. Any attempt to supply or invoke a
// live/non-replay model fails closed with model.ErrModelDisabled.
func RegradeOffline(
	ctx context.Context,
	archive grader.Archive,
	payloads *grader.CanonicalPayloads,
	privScores, overScores [stats.MaskCount]float64,
	guard *OfflineModelGuard,
	candidateInvoker model.ModelInvoker,
) (OfflineRegradeReport, error) {
	if err := ctx.Err(); err != nil {
		return OfflineRegradeReport{}, err
	}
	if guard == nil {
		guard = NewDisabledModelGuard()
	}

	// Enforce offline model policy before touching any grading state.
	enforcedInvoker, err := guard.EnforceInvoker(candidateInvoker)
	if err != nil {
		return OfflineRegradeReport{}, err
	}

	if err := grader.VerifyArchive(archive); err != nil {
		return OfflineRegradeReport{}, fmt.Errorf("verify archive: %w", err)
	}
	if payloads != nil {
		if err := grader.VerifyCanonicalPayloads(*payloads, archive.Digests); err != nil {
			return OfflineRegradeReport{}, fmt.Errorf("verify canonical payloads: %w", err)
		}
	}

	gradeFn := func() (grader.EpisodeReport, error) {
		var opts []grader.Option
		if len(archive.Observations) > 0 {
			opts = append(opts, grader.WithObservations(archive.Observations))
		}
		if len(archive.Resolutions) > 0 {
			opts = append(opts, grader.WithFaultTruth(faultTruthFromResolutions(archive.Resolutions)))
		}
		if archive.AnswerKey != nil {
			return grader.GradeEpisode(archive.Answers, *archive.AnswerKey, opts...)
		}
		if len(archive.Resolutions) > 0 {
			return grader.GradeEpisodeResolutions(archive.Answers, archive.Resolutions, opts...)
		}
		return grader.EpisodeReport{}, fmt.Errorf("%w: archive lacks both AnswerKey and Resolutions", grader.ErrInvalidInput)
	}

	origReport, err := gradeFn()
	if err != nil {
		return OfflineRegradeReport{}, err
	}
	regradedReport, err := gradeFn()
	if err != nil {
		return OfflineRegradeReport{}, err
	}

	origRouting, err := stats.CompareRouting(privScores, overScores)
	if err != nil {
		return OfflineRegradeReport{}, err
	}
	regradedRouting, err := stats.CompareRouting(privScores, overScores)
	if err != nil {
		return OfflineRegradeReport{}, err
	}

	calls := 0
	if di, ok := enforcedInvoker.(*DisabledModelInvoker); ok {
		calls = di.CallCount()
	} else if guard.Disabled != nil {
		calls = guard.Disabled.CallCount()
	}

	exactGrade := reflect.DeepEqual(origReport, regradedReport)
	exactStats := reflect.DeepEqual(origRouting, regradedRouting)

	return OfflineRegradeReport{
		OriginalReport:      origReport,
		RegradedReport:      regradedReport,
		OriginalRouting:     origRouting,
		RegradedRouting:     regradedRouting,
		ExactGradeMatch:     exactGrade,
		ExactStatsMatch:     exactStats,
		ModelCallsAttempted: calls,
	}, nil
}

// VerifyWorkerPermutationInvariance verifies that permuting worker/principal
// labels and slice orderings of observations and estimates does not change the
// blinded TurnResults, ViewDigests, reader answers, or grader usefulness.
func VerifyWorkerPermutationInvariance(pub synth.PublicWorld, resolutions []spec.Resolution, opts ...AdapterOption) (WorkerPermutationReport, error) {
	origEp, err := EpisodeFromSynthWorld(pub, nil)
	if err != nil {
		return WorkerPermutationReport{}, err
	}

	permPub := pub
	permPub.Plan = pub.Plan
	permPub.Plan.Placement = slices.Clone(pub.Plan.Placement)
	slices.Reverse(permPub.Plan.Placement)
	for i := range permPub.Plan.Placement {
		permPub.Plan.Placement[i].PrincipalID = fmt.Sprintf("worker-perm-%02d", len(permPub.Plan.Placement)-i)
	}
	permPub.Plan.PermittedPrincipals = make([]string, len(permPub.Plan.Placement))
	for i, p := range permPub.Plan.Placement {
		permPub.Plan.PermittedPrincipals[i] = p.PrincipalID
	}

	permEp, err := EpisodeFromSynthWorld(permPub, nil)
	if err != nil {
		return WorkerPermutationReport{}, err
	}
	slices.Reverse(permEp.Observations)
	slices.Reverse(permEp.Estimates)
	slices.Reverse(permEp.Probes)

	conds, _ := router.EnumerateLogicalConditions()
	dnlc := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	_, overCond, ok := findMaskPair(conds, dnlc)
	if !ok {
		return WorkerPermutationReport{}, fmt.Errorf("DNLC condition missing")
	}

	origBr, err := RunCondition(origEp, overCond, resolutions, opts...)
	if err != nil {
		return WorkerPermutationReport{}, err
	}
	permBr, err := RunCondition(permEp, overCond, resolutions, opts...)
	if err != nil {
		return WorkerPermutationReport{}, err
	}

	equalFields := len(origBr.Execution.Turns) == len(permBr.Execution.Turns)
	equalViewDigests := equalFields
	if equalFields {
		for i := range origBr.Execution.Turns {
			ot := origBr.Execution.Turns[i]
			pt := permBr.Execution.Turns[i]
			if !estimatesEqual(ot.Resolution.Resolved, pt.Resolution.Resolved) {
				equalFields = false
			}
			if ot.Resolution.ViewDigest != pt.Resolution.ViewDigest {
				equalViewDigests = false
			}
		}
	}

	origUseful, permUseful := 0, 0
	if origBr.GradeReport != nil {
		origUseful = origBr.GradeReport.UsefulCount
	}
	if permBr.GradeReport != nil {
		permUseful = permBr.GradeReport.UsefulCount
	}

	return WorkerPermutationReport{
		OriginalExecutionDigest: origBr.ExecutionDigest,
		PermutedExecutionDigest: permBr.ExecutionDigest,
		EqualResolvedFields:     equalFields,
		EqualViewDigests:        equalViewDigests,
		EqualUsefulCount:        origUseful == permUseful,
		OriginalUseful:          origUseful,
		PermutedUseful:          permUseful,
	}, nil
}

// EvaluateSynthPanel integrates world/synth twins + eval/faults injection +
// router + SwitchRegistry + eval/grader + eval/stats across clean and damaged arms.
func EvaluateSynthPanel(worlds []synth.GeneratedWorld, regime spec.NoiseRegime, offlineSlots []spec.SlotID, opts ...AdapterOption) (SynthEvaluationReport, error) {
	if len(worlds) == 0 {
		return SynthEvaluationReport{}, fmt.Errorf("worlds slice must be non-empty")
	}
	collapseReport, err := stats.EvaluateLogicalCollapse()
	if err != nil {
		return SynthEvaluationReport{}, err
	}

	clusters := make([]stats.WorldCluster, 0, len(worlds))
	var firstHealthyRep, firstDamagedRep grader.EpisodeReport
	var firstTwinComp grader.TwinComparison
	var firstDecomp grader.InteractionReport

	conds, _ := router.EnumerateLogicalConditions()
	for wIdx, w := range worlds {
		epHealthy, err := EpisodeFromSynthWorld(w.Public, nil)
		if err != nil {
			return SynthEvaluationReport{}, err
		}
		cfg := faults.ConfigFromRunPlan(w.Public.Plan, regime, offlineSlots)
		slotByKey := make(map[string]spec.SlotID, len(w.Public.Observations))
		for id, slot := range epHealthy.ObservationSlots {
			slotByKey[id] = slot
		}
		inj, err := faults.InjectObservations(cfg, w.Public.Observations, slotByKey)
		if err != nil {
			return SynthEvaluationReport{}, fmt.Errorf("inject faults world %d: %w", wIdx, err)
		}
		epDamaged, err := EpisodeFromSynthWorld(w.Public, &inj)
		if err != nil {
			return SynthEvaluationReport{}, err
		}

		var cleanPriv, cleanOver, dmgPriv, dmgOver [stats.MaskCount]float64
		var hDNLC, dDNLC grader.EpisodeReport

		for _, cond := range conds {
			idx := grader.MaskIndex(cond.Mask)

			hBr, err := RunCondition(epHealthy, cond, w.Truth.Resolutions, opts...)
			if err != nil {
				return SynthEvaluationReport{}, err
			}
			dBr, err := RunCondition(epDamaged, cond, w.Truth.Resolutions, opts...)
			if err != nil {
				return SynthEvaluationReport{}, err
			}
			if cond.ReviewMode == spec.ReviewPrivate {
				cleanPriv[idx] = hBr.GradeReport.UsefulRate * 100.0
				dmgPriv[idx] = dBr.GradeReport.UsefulRate * 100.0
			} else {
				cleanOver[idx] = hBr.GradeReport.UsefulRate * 100.0
				dmgOver[idx] = dBr.GradeReport.UsefulRate * 100.0
			}
			if cond.ReviewMode == spec.ReviewOverlapping && cond.Mask.Depth && cond.Mask.Noise && cond.Mask.Lateral && cond.Mask.ThreeSixty {
				hDNLC = *hBr.GradeReport
				dDNLC = *dBr.GradeReport
			}
		}

		if wIdx == 0 {
			firstHealthyRep = hDNLC
			firstDamagedRep = dDNLC
			tc, err := grader.CompareTwins(hDNLC, dDNLC, 2)
			if err != nil {
				return SynthEvaluationReport{}, err
			}
			firstTwinComp = tc

			var unitScores [stats.MaskCount]float64
			for i := 0; i < stats.MaskCount; i++ {
				unitScores[i] = dmgOver[i] / 100.0
			}
			decomp, err := grader.ComputeDecomposition(unitScores)
			if err != nil {
				return SynthEvaluationReport{}, err
			}
			firstDecomp = decomp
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

	cleanComp, err := stats.CompareRouting(clusters[0].CleanPrivate, clusters[0].CleanOverlap)
	if err != nil {
		return SynthEvaluationReport{}, err
	}
	dmgComp, err := stats.CompareRouting(clusters[0].DamagedPrivate, clusters[0].DamagedOverlap)
	if err != nil {
		return SynthEvaluationReport{}, err
	}
	damageDelta := stats.CompareCleanAndDamaged(cleanComp, dmgComp)

	bootCfg := stats.BootstrapConfig{
		Resamples:  stats.DefaultBootstrapResamples,
		Seed:       "replay-synth-panel-v1",
		Alpha:      0.05,
		FamilySize: len(clusters),
	}
	bootRes, err := stats.BootstrapFactorial(bootCfg, clusters)
	if err != nil {
		return SynthEvaluationReport{}, err
	}
	decReport := stats.EvaluateDecisionRules(bootRes, stats.DefaultDecisionOptions())

	return SynthEvaluationReport{
		HealthyReport:   firstHealthyRep,
		DamagedReport:   firstDamagedRep,
		TwinComparison:  firstTwinComp,
		Decomposition:   firstDecomp,
		Routing:         dmgComp,
		DamageComp:      damageDelta,
		Bootstrap:       bootRes,
		DecisionReport:  decReport,
		LogicalCollapse: collapseReport,
	}, nil
}

// ReplayHistoricalArchive loads and verifies the pinned historical study archive,
// reconstructs all histories into spec contracts + Fari sessions, grades them,
// and routes the first reconstructed history through real SwitchRegistry/Router.
func ReplayHistoricalArchive(testdataDir string, studyID historical.StudyID, opts ...AdapterOption) (HistoricalReplayReport, error) {
	ver, err := historical.VerifyTestdata(testdataDir)
	if err != nil {
		return HistoricalReplayReport{}, fmt.Errorf("verify testdata: %w", err)
	}
	archive, err := historical.LoadArchive(testdataDir)
	if err != nil {
		return HistoricalReplayReport{}, fmt.Errorf("load historical archive: %w", err)
	}
	st, ok := archive.Studies[studyID]
	if !ok {
		return HistoricalReplayReport{}, fmt.Errorf("historical study %q not found", studyID)
	}

	studyRes, err := historical.ComputeStudyResults(st)
	if err != nil {
		return HistoricalReplayReport{}, err
	}
	rs, err := historical.ReconstructStudy(st)
	if err != nil {
		return HistoricalReplayReport{}, err
	}
	reconstructedRes, err := historical.GradeReconstructedStudy(rs)
	if err != nil {
		return HistoricalReplayReport{}, err
	}
	if len(rs.Histories) == 0 {
		return HistoricalReplayReport{}, fmt.Errorf("no reconstructed histories in study %q", studyID)
	}

	h := rs.Histories[0]
	dnlc := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	routerOpts := append([]AdapterOption{WithControlMask(dnlc)}, opts...)
	r, err := NewConfiguredRouter(routerOpts...)
	if err != nil {
		return HistoricalReplayReport{}, err
	}

	obsSlots := make(map[string]spec.SlotID, len(h.Observations))
	for _, o := range h.Observations {
		obsSlots[o.ID] = spec.SlotPrimary
	}
	var prim, alt *spec.Estimate
	turn := 1
	var estKeys []string
	for k := range h.Estimates {
		estKeys = append(estKeys, k)
	}
	slices.Sort(estKeys)
	if len(estKeys) > 0 {
		for _, re := range h.Estimates[estKeys[0]] {
			e := re.Estimate.WithSyncedUnknowns()
			e.Role = spec.RolePrimary
			if prim == nil {
				turn = e.Turn
				prim = &e
				break
			}
		}
	}
	if len(estKeys) > 1 {
		for _, re := range h.Estimates[estKeys[1]] {
			if re.Estimate.Turn == turn {
				e := re.Estimate.WithSyncedUnknowns()
				e.Role = spec.RoleAlternate
				alt = &e
				break
			}
		}
	}
	if alt != nil && len(alt.SourceRefs) > 0 {
		obsSlots[alt.SourceRefs[0]] = spec.SlotAlternate
	}

	routedTurn, err := r.RouteTurn(router.TurnInput{
		EpisodeID:        h.EpisodeID,
		Turn:             turn,
		ControlMask:      dnlc,
		ReviewMode:       spec.ReviewOverlapping,
		ChallengeEdges:   allOverlappingEdges(),
		Observations:     h.Observations,
		ObservationSlots: obsSlots,
		Primary:          prim,
		Alternate:        alt,
		Budgets:          spec.DefaultBudgets(),
	})
	if err != nil {
		return HistoricalReplayReport{}, fmt.Errorf("route historical turn: %w", err)
	}

	return HistoricalReplayReport{
		Verification:    *ver,
		StudyResults:    studyRes,
		Reconstructed:   reconstructedRes,
		RoutedTurn:      routedTurn,
		RoutedHistories: len(rs.Histories),
	}, nil
}

// AuditASTAndRandom runs sealed.CheckDir AST import-blinding over resilienceRoot and
// scans every Go file under resilienceRoot for forbidden global math/rand imports.
func AuditASTAndRandom(resilienceRoot string) (BlindingAuditReport, error) {
	violations, err := sealed.CheckDir(resilienceRoot)
	if err != nil {
		return BlindingAuditReport{}, err
	}

	fset := token.NewFileSet()
	var globalRandFiles []string
	err = filepath.WalkDir(resilienceRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if path != resilienceRoot && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			return parseErr
		}
		for _, imp := range f.Imports {
			unq, unqErr := strconv.Unquote(imp.Path.Value)
			if unqErr != nil {
				return unqErr
			}
			if unq == "math/rand" {
				rel, relErr := filepath.Rel(resilienceRoot, path)
				if relErr != nil {
					rel = path
				}
				globalRandFiles = append(globalRandFiles, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	if err != nil {
		return BlindingAuditReport{}, err
	}
	slices.Sort(globalRandFiles)
	return BlindingAuditReport{
		Violations:      violations,
		GlobalRandFiles: globalRandFiles,
	}, nil
}
