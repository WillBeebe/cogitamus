package replay

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// EpisodeSpec holds strictly worker-facing episode records ready for
// deterministic routing across all 32 logical / 27 distinct conditions.
type EpisodeSpec struct {
	EpisodeID        string
	Plan             spec.RunPlan
	Observations     []spec.Observation
	Estimates        []spec.Estimate
	SeededChallenges []spec.Challenge
	OfflineSchedule  router.OfflineSchedule
	ObservationSlots map[string]spec.SlotID
	Probes           []fari.PublicProbe
}

// ConditionBranch captures the full execution trace, fresh-reader answers,
// cryptographic receipts, and optional grading for one (Mask x ReviewMode) condition.
type ConditionBranch struct {
	Condition       router.LogicalCondition
	Edges           []spec.ChallengeEdge
	Execution       router.EpisodeResult
	Answers         []spec.ViewAnswer
	Receipts        []spec.Receipt
	InputDigest     string
	OutputDigest    string
	PolicyDigest    string
	ExecutionDigest string
	ReceiptDigests  []string
	GradeReport     *grader.EpisodeReport
}

// MatrixReport summarizes running all 32 logical conditions (16 masks x 2 modes)
// and verifying their collapse to 27 distinct executions plus empty/singleton
// and receipt commitment invariants.
type MatrixReport struct {
	EpisodeID          string
	EquivalenceProof   router.EquivalenceProof
	LogicalCollapse    stats.LogicalCollapseReport
	Branches           []ConditionBranch
	DistinctGroups     map[string][]int
	DistinctCount      int
	UniqueReceiptCheck bool
	Routing            *stats.RoutingComparison
}

// ForkReport records the divergence between Private and Overlapping routing
// at the first disagreement turn in an episode.
type ForkReport struct {
	EpisodeID         string
	Private           ConditionBranch
	Overlapping       ConditionBranch
	ForkTurn          int
	EarliestDecisive  *spec.Challenge
	PrivateFieldValue string
	OverlapFieldValue string
	DigestsDiverge    bool
}

// CounterfactualReport records the causal effect of withholding the earliest
// decisive peer message and recomputing all downstream turns, memory, answers,
// receipts, and grades.
type CounterfactualReport struct {
	EpisodeID         string
	Baseline          ConditionBranch
	Counterfactual    ConditionBranch
	ForkTurn          int
	WithheldChallenge spec.Challenge
	AffectedTurns     int
	ResolutionFlipped bool
	AnswerFlipped     bool
	MemoryDigestDiff  bool
	ScoreDelta        int
}

// NegativeControlsReport captures real SwitchRegistry + Router results for the
// copied-source echo rejection and sustained A->B->B reversal negative controls.
type NegativeControlsReport struct {
	EchoTurn                  router.TurnResult
	EchoRejected              bool
	EchoDistinctRoots         int
	EchoResolvedValue         string
	EchoReasonEmitted         bool
	ReversalTurns             []router.TurnResult
	ReversalPreserved         bool
	ReversalFlickerSuppressed bool
	ReversalResolvedValue     string
}

// OfflineRegradeReport verifies deterministic offline re-grading and stats
// computation with model access strictly disabled.
// EpisodeFromGoldenFixture adapts a worker-facing fari.GoldenFixture into an
// EpisodeSpec without importing seeded/canned challenges so real switches run cleanly.
func EpisodeFromGoldenFixture(fix fari.GoldenFixture) (EpisodeSpec, error) {
	ep := fix.Episode
	if err := ep.Plan.Validate(); err != nil {
		return EpisodeSpec{}, fmt.Errorf("golden plan invalid: %w", err)
	}
	episodeID := "golden-" + ep.Plan.WorldID
	for _, est := range ep.Estimates {
		if est.EpisodeID != "" {
			episodeID = est.EpisodeID
			break
		}
	}

	obsSlots := assignObservationSlots(ep.Observations, ep.Estimates)
	return EpisodeSpec{
		EpisodeID:        episodeID,
		Plan:             ep.Plan,
		Observations:     slices.Clone(ep.Observations),
		Estimates:        cloneSyncedSlice(ep.Estimates),
		OfflineSchedule:  router.OfflineSchedule{},
		ObservationSlots: obsSlots,
		Probes:           slices.Clone(ep.Probes),
	}, nil
}

// EpisodeFromSynthWorld converts a worker-facing synth.PublicWorld (and optional
// eval/faults injection result) into an EpisodeSpec with real Estimate revisions.
func EpisodeFromSynthWorld(pub synth.PublicWorld, inj *faults.InjectionResult) (EpisodeSpec, error) {
	if err := pub.Validate(); err != nil {
		return EpisodeSpec{}, fmt.Errorf("public world invalid: %w", err)
	}

	obs := slices.Clone(pub.Observations)
	obsSlots := make(map[string]spec.SlotID, len(obs))
	damagedByObs := make(map[string]faults.DamagedObservation)
	var offlineSlots []spec.SlotID
	offlineSeen := make(map[spec.SlotID]bool)

	if inj != nil {
		obs = inj.WorkerObservations()
		for _, d := range inj.Observations {
			damagedByObs[d.Observation.ID] = d
			if d.Slot != "" {
				obsSlots[d.Observation.ID] = d.Slot
			}
			if d.Offline && d.Slot.IsNeighborhoodSlot() && !offlineSeen[d.Slot] {
				offlineSeen[d.Slot] = true
				offlineSlots = append(offlineSlots, d.Slot)
			}
		}
	}

	estimates := make([]spec.Estimate, 0, len(pub.Views))
	for _, vr := range pub.Views {
		role := spec.RolePrimary
		slot := spec.SlotPrimary
		if vr.View == synth.ViewBeta {
			role = spec.RoleAlternate
			slot = spec.SlotAlternate
		}
		if _, exists := obsSlots[vr.ObservationID]; !exists {
			obsSlots[vr.ObservationID] = slot
		}

		obj, col, horiz, vert, act := vr.Object, vr.Color, vr.Horizontal, vr.Vertical, vr.Action
		status := spec.StatusTentative
		if d, hasDmg := damagedByObs[vr.ObservationID]; hasDmg {
			if d.Offline {
				status = spec.StatusAbstained
				obj, col, horiz, vert, act = spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown
			} else if d.Corrupted && len(d.Fields) > 0 {
				if v, ok := d.Fields[spec.FieldObject]; ok {
					obj = v
				}
				if v, ok := d.Fields[spec.FieldColor]; ok {
					col = v
				}
				if v, ok := d.Fields[spec.FieldHorizontal]; ok {
					horiz = v
				}
				if v, ok := d.Fields[spec.FieldVertical]; ok {
					vert = v
				}
				if v, ok := d.Fields[spec.FieldAction]; ok {
					act = v
				}
			}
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

	var schedule router.OfflineSchedule
	if len(offlineSlots) > 0 {
		var err error
		schedule, err = router.NewOfflineScheduleFromSlots(1, offlineSlots...)
		if err != nil {
			return EpisodeSpec{}, fmt.Errorf("build offline schedule: %w", err)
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

	return EpisodeSpec{
		EpisodeID:        pub.EpisodeID,
		Plan:             pub.Plan,
		Observations:     obs,
		Estimates:        estimates,
		OfflineSchedule:  schedule,
		ObservationSlots: obsSlots,
		Probes:           probes,
	}, nil
}

// RunCondition executes one logical (ControlMask x ReviewMode) condition end to
// end using real SwitchRegistry adapters + router.Router, blinded fresh reader,
// cryptographic receipts, and optional evaluation grading.
func RunCondition(ep EpisodeSpec, cond router.LogicalCondition, resolutions []spec.Resolution, opts ...AdapterOption) (ConditionBranch, error) {
	allOpts := make([]AdapterOption, 0, len(opts)+1)
	allOpts = append(allOpts, WithControlMask(cond.Mask))
	allOpts = append(allOpts, opts...)

	r, err := NewConfiguredRouter(allOpts...)
	if err != nil {
		return ConditionBranch{}, err
	}

	edges := conditionChallengeEdges(cond)
	obs := slices.Clone(ep.Observations)
	slices.SortStableFunc(obs, func(a, b spec.Observation) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	ests := slices.Clone(ep.Estimates)
	slices.SortStableFunc(ests, func(a, b spec.Estimate) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		if a.Role != b.Role {
			return strings.Compare(string(a.Role), string(b.Role))
		}
		return strings.Compare(a.RevisionID, b.RevisionID)
	})
	in := router.EpisodeInput{
		EpisodeID:        ep.EpisodeID,
		ControlMask:      cond.Mask,
		ReviewMode:       cond.ReviewMode,
		ChallengeEdges:   edges,
		OfflineSchedule:  ep.OfflineSchedule,
		ObservationSlots: ep.ObservationSlots,
		Observations:     obs,
		Estimates:        ests,
		SeededChallenges: ep.SeededChallenges,
		Budgets:          effectiveBudgets(ep.Plan.Budgets),
	}

	execRes, err := r.RouteEpisode(in)
	if err != nil {
		return ConditionBranch{}, fmt.Errorf("route episode (%s, %s): %w", cond.MaskCode, cond.ReviewMode, err)
	}

	answers, err := AnswerProbes(ep, execRes)
	if err != nil {
		return ConditionBranch{}, fmt.Errorf("answer probes (%s, %s): %w", cond.MaskCode, cond.ReviewMode, err)
	}

	policyDigest, inputDigest, outputDigest, execDigest, receipts, receiptDigests, err := commitBranchExecution(ep, cond, edges, execRes, answers)
	if err != nil {
		return ConditionBranch{}, fmt.Errorf("commit branch (%s, %s): %w", cond.MaskCode, cond.ReviewMode, err)
	}

	var gradeReport *grader.EpisodeReport
	if len(resolutions) > 0 {
		rep, gErr := grader.GradeEpisodeResolutions(
			answers,
			resolutions,
			grader.WithObservations(ep.Observations),
			grader.WithFaultTruth(faultTruthFromResolutions(resolutions)),
		)
		if gErr != nil {
			return ConditionBranch{}, fmt.Errorf("grade episode (%s, %s): %w", cond.MaskCode, cond.ReviewMode, gErr)
		}
		gradeReport = &rep
	}

	return ConditionBranch{
		Condition:       cond,
		Edges:           edges,
		Execution:       execRes,
		Answers:         answers,
		Receipts:        receipts,
		InputDigest:     inputDigest,
		OutputDigest:    outputDigest,
		PolicyDigest:    policyDigest,
		ExecutionDigest: execDigest,
		ReceiptDigests:  receiptDigests,
		GradeReport:     gradeReport,
	}, nil
}

// RunAllConditions executes all 32 logical conditions (16 masks x 2 review modes),
// verifies the 32 -> 27 collapse, checks empty/singleton equivalence via
// router.ProveEmptySingletonEquivalence, and asserts that identical receipt digests
// occur iff canonical input, output, and policy commitments match.
func RunAllConditions(ep EpisodeSpec, resolutions []spec.Resolution, opts ...AdapterOption) (MatrixReport, error) {
	collapseReport, err := stats.EvaluateLogicalCollapse()
	if err != nil {
		return MatrixReport{}, err
	}

	conds, distinctExpected := router.EnumerateLogicalConditions()
	if len(conds) != 32 || distinctExpected != 27 {
		return MatrixReport{}, fmt.Errorf("unexpected condition counts: logical=%d distinct=%d", len(conds), distinctExpected)
	}

	// Prove single-turn empty/singleton equivalence with a shared mask-neutral router
	// at the first disagreement turn (turn 2 when present, else turn 1).
	sharedRouter, err := NewConfiguredRouter(opts...)
	if err != nil {
		return MatrixReport{}, err
	}
	probeTurn := 2
	if !hasEstimateForTurn(ep.Estimates, probeTurn) {
		probeTurn = 1
	}
	baseTurn := buildTurnInputForTurn(ep, probeTurn)
	eqProof, err := router.ProveEmptySingletonEquivalence(sharedRouter, baseTurn)
	if err != nil {
		return MatrixReport{}, fmt.Errorf("empty/singleton equivalence proof failed: %w", err)
	}

	branches := make([]ConditionBranch, 0, len(conds))
	distinctGroups := make(map[string][]int)
	var privScores, overScores [stats.MaskCount]float64
	hasScores := len(resolutions) > 0

	for _, cond := range conds {
		br, runErr := RunCondition(ep, cond, resolutions, opts...)
		if runErr != nil {
			return MatrixReport{}, runErr
		}
		branches = append(branches, br)
		distinctGroups[br.ExecutionDigest] = append(distinctGroups[br.ExecutionDigest], cond.LogicalIndex)

		if hasScores && br.GradeReport != nil {
			idx := grader.MaskIndex(cond.Mask)
			if cond.ReviewMode == spec.ReviewPrivate {
				privScores[idx] = br.GradeReport.UsefulRate
			} else {
				overScores[idx] = br.GradeReport.UsefulRate
			}
		}
	}

	// Verify 5 empty/singleton pairs match in execution AND receipt digests across
	// the entire episode, and verify receipt digests match ONLY when input/output/policy
	// commitments match.
	uniqueReceiptCheck, err := verifyMatrixCommitments(branches)
	if err != nil {
		return MatrixReport{}, err
	}

	var routing *stats.RoutingComparison
	if hasScores {
		rc, rcErr := stats.CompareRouting(privScores, overScores)
		if rcErr != nil {
			return MatrixReport{}, fmt.Errorf("compare routing: %w", rcErr)
		}
		routing = &rc
	}

	return MatrixReport{
		EpisodeID:          ep.EpisodeID,
		EquivalenceProof:   eqProof,
		LogicalCollapse:    collapseReport,
		Branches:           branches,
		DistinctGroups:     distinctGroups,
		DistinctCount:      len(distinctGroups),
		UniqueReceiptCheck: uniqueReceiptCheck,
		Routing:            routing,
	}, nil
}

// RunMovingCupFork compares DNLC ReviewPrivate against DNLC ReviewOverlapping
// on an episode, identifying the fork turn at first disagreement and the earliest
// decisive peer-delivered challenge message.
func RunMovingCupFork(ep EpisodeSpec, resolutions []spec.Resolution, opts ...AdapterOption) (ForkReport, error) {
	forkOpts := append([]AdapterOption{WithPeerDiagnosisForMissingFields(true)}, opts...)
	dnlc := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}

	conds, _ := router.EnumerateLogicalConditions()
	privCond, overCond, found := findMaskPair(conds, dnlc)
	if !found {
		return ForkReport{}, fmt.Errorf("DNLC condition pair not found")
	}

	privBr, err := RunCondition(ep, privCond, resolutions, forkOpts...)
	if err != nil {
		return ForkReport{}, err
	}
	overBr, err := RunCondition(ep, overCond, resolutions, forkOpts...)
	if err != nil {
		return ForkReport{}, err
	}

	forkTurn, privVal, overVal := findForkTurn(privBr.Execution, overBr.Execution)
	if forkTurn == 0 {
		return ForkReport{}, fmt.Errorf("no divergence turn found between Private and Overlapping")
	}

	earliest := findEarliestDecisiveChallenge(overBr.Execution, forkTurn)
	return ForkReport{
		EpisodeID:         ep.EpisodeID,
		Private:           privBr,
		Overlapping:       overBr,
		ForkTurn:          forkTurn,
		EarliestDecisive:  earliest,
		PrivateFieldValue: privVal,
		OverlapFieldValue: overVal,
		DigestsDiverge:    privBr.ExecutionDigest != overBr.ExecutionDigest,
	}, nil
}

// WithholdEarliestDecisiveMessage withholds delivery of the earliest decisive
// peer challenge message identified in fork and recomputes all affected
// downstream turns (Pass 2, ResolveBounded, Fari Session memory, reader
// ViewAnswers, Receipts, and GradeEpisodeResolutions).
func WithholdEarliestDecisiveMessage(ep EpisodeSpec, fork ForkReport, resolutions []spec.Resolution, opts ...AdapterOption) (CounterfactualReport, error) {
	if fork.EarliestDecisive == nil {
		return CounterfactualReport{}, fmt.Errorf("no decisive challenge available to withhold")
	}
	withheld := *fork.EarliestDecisive
	cfOpts := make([]AdapterOption, 0, len(opts)+2)
	cfOpts = append(cfOpts, WithPeerDiagnosisForMissingFields(true))
	cfOpts = append(cfOpts, opts...)
	cfOpts = append(cfOpts, WithWithheldPeerChallenges(withheld.ChallengeID))

	cfBr, err := RunCondition(ep, fork.Overlapping.Condition, resolutions, cfOpts...)
	if err != nil {
		return CounterfactualReport{}, fmt.Errorf("counterfactual run: %w", err)
	}

	// Verify prefix before ForkTurn stays identical while descendants from ForkTurn
	// onward are recomputed.
	affected := 0
	for i := range fork.Overlapping.Execution.Turns {
		if i < len(cfBr.Execution.Turns) && fork.Overlapping.Execution.Turns[i].Turn >= fork.ForkTurn {
			affected++
		}
	}

	resFlipped := false
	for i := range fork.Overlapping.Execution.Turns {
		if i >= len(cfBr.Execution.Turns) {
			break
		}
		bTurn := fork.Overlapping.Execution.Turns[i]
		cTurn := cfBr.Execution.Turns[i]
		if bTurn.Turn < fork.ForkTurn && bTurn.ExecutionDigest != cTurn.ExecutionDigest {
			return CounterfactualReport{}, fmt.Errorf("prefix turn %d changed unexpectedly under counterfactual", bTurn.Turn)
		}
		if bTurn.Turn >= fork.ForkTurn && !estimatesEqual(bTurn.Resolution.Resolved, cTurn.Resolution.Resolved) {
			resFlipped = true
		}
	}

	answerFlipped := answersDiffer(fork.Overlapping.Answers, cfBr.Answers)
	memDiff := sessionSummaryDigest(fork.Overlapping.Execution.Memory) != sessionSummaryDigest(cfBr.Execution.Memory)

	scoreDelta := 0
	if fork.Overlapping.GradeReport != nil && cfBr.GradeReport != nil {
		scoreDelta = fork.Overlapping.GradeReport.UsefulCount - cfBr.GradeReport.UsefulCount
	}

	return CounterfactualReport{
		EpisodeID:         ep.EpisodeID,
		Baseline:          fork.Overlapping,
		Counterfactual:    cfBr,
		ForkTurn:          fork.ForkTurn,
		WithheldChallenge: withheld,
		AffectedTurns:     affected,
		ResolutionFlipped: resFlipped,
		AnswerFlipped:     answerFlipped,
		MemoryDigestDiff:  memDiff,
		ScoreDelta:        scoreDelta,
	}, nil
}

// EvaluateNegativeControls exercises real D, N, L, C switches through router.Router
// on: (1) a copied-source mirrored echo attempting to spoof missing horizontal
// position; and (2) a genuine sustained A->B->B reversal verifying no false flicker suppression.
func EvaluateNegativeControls(opts ...AdapterOption) (NegativeControlsReport, error) {
	allOpts := make([]AdapterOption, 0, len(opts)+2)
	dnlc := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	allOpts = append(allOpts, WithControlMask(dnlc))
	allOpts = append(allOpts, opts...)
	r, err := NewConfiguredRouter(allOpts...)
	if err != nil {
		return NegativeControlsReport{}, err
	}

	edges := allOverlappingEdges()
	budgets := spec.DefaultBudgets()

	// Control 1: Copied-source mirrored echo (alt child shares source root and
	// parent lineage with obs-echo-main).
	obsMain := spec.Observation{
		ID:               "obs-echo-main",
		SourceRoot:       "root-echo-1",
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        "ep-neg-echo",
		Turn:             2,
		AcquisitionTime:  200,
		ExpiryTime:       1200,
		CoordinateFrame:  string(fari.FrameMainCamera),
		FrameHashes:      []string{spec.SHA256Hex([]byte("hash-main"))},
		Dependencies:     spec.DependencyLabels{Device: "cam-1", Service: "svc-1"},
		Status:           spec.ObsAvailable,
	}
	obsDup := spec.Observation{
		ID:               "obs-echo-dup",
		SourceRoot:       "root-echo-1",
		ParentIDs:        []string{"obs-echo-main"},
		TransformLineage: []string{"mirror_horizontal"},
		EpisodeID:        "ep-neg-echo",
		Turn:             2,
		AcquisitionTime:  205,
		ExpiryTime:       1205,
		CoordinateFrame:  string(fari.FrameMirroredHorizontal),
		FrameHashes:      []string{spec.SHA256Hex([]byte("hash-dup"))},
		Dependencies:     spec.DependencyLabels{Device: "cam-2", Service: "svc-2"},
		Status:           spec.ObsAvailable,
	}
	primEcho := spec.Estimate{
		RevisionID: "est-echo-p",
		EpisodeID:  "ep-neg-echo",
		Turn:       2,
		Subject:    "cup",
		EventTime:  210,
		Role:       spec.RolePrimary,
		Object:     "cup",
		Color:      "blue",
		Horizontal: spec.Unknown,
		Vertical:   "bottom",
		Action:     "still",
		SourceRefs: []string{"obs-echo-main"},
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()
	altEcho := spec.Estimate{
		RevisionID: "est-echo-a",
		EpisodeID:  "ep-neg-echo",
		Turn:       2,
		Subject:    "cup",
		EventTime:  212,
		Role:       spec.RoleAlternate,
		Object:     "cup",
		Color:      "blue",
		Horizontal: "left",
		Vertical:   "bottom",
		Action:     "still",
		SourceRefs: []string{"obs-echo-dup"},
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()

	echoTurn, err := r.RouteTurn(router.TurnInput{
		EpisodeID:        "ep-neg-echo",
		Turn:             2,
		ControlMask:      dnlc,
		ReviewMode:       spec.ReviewOverlapping,
		ChallengeEdges:   edges,
		Observations:     []spec.Observation{obsMain, obsDup},
		ObservationSlots: map[string]spec.SlotID{"obs-echo-main": spec.SlotPrimary, "obs-echo-dup": spec.SlotAlternate},
		Primary:          &primEcho,
		Alternate:        &altEcho,
		Budgets:          budgets,
	})
	if err != nil {
		return NegativeControlsReport{}, fmt.Errorf("route echo negative control: %w", err)
	}

	echoFound := false
	for _, ch := range echoTurn.Pass1Challenges {
		if ch.ReasonCode == spec.ReasonSharedOriginEcho {
			echoFound = true
			break
		}
	}
	for _, ch := range echoTurn.Pass2Challenges {
		if ch.ReasonCode == spec.ReasonSharedOriginEcho {
			echoFound = true
			break
		}
	}
	horizField := findResolvedField(echoTurn.Resolution.Fields, spec.FieldHorizontal)
	echoRejected := horizField.Value == spec.Unknown &&
		horizField.Outcome == fari.ResolveUnknown &&
		echoTurn.Resolution.DistinctRoots == 1 &&
		echoFound

	// Control 2: True A->B->B step reversal ("left" -> "right" -> "right") with
	// Switch N confirming sustained change and never suppressing B as flicker.
	revObs := make([]spec.Observation, 0, 6)
	revEsts := make([]spec.Estimate, 0, 6)
	revSlots := make(map[string]spec.SlotID, 6)
	seqHoriz := []struct {
		p string
		a string
	}{
		{p: "left", a: "right"},
		{p: "right", a: "left"},
		{p: "right", a: "left"},
	}
	for idx, vals := range seqHoriz {
		turn := idx + 1
		obsP := spec.Observation{
			ID:               fmt.Sprintf("obs-rev-p%d", turn),
			SourceRoot:       fmt.Sprintf("root-rev-p%d", turn),
			ParentIDs:        []string{},
			TransformLineage: []string{"raw_capture"},
			EpisodeID:        "ep-neg-rev",
			Turn:             turn,
			AcquisitionTime:  int64(turn) * 100,
			ExpiryTime:       int64(turn)*100 + 1000,
			CoordinateFrame:  string(fari.FrameMainCamera),
			FrameHashes:      []string{spec.SHA256Hex([]byte(fmt.Sprintf("hash-rev-p%d", turn)))},
			Dependencies:     spec.DependencyLabels{Device: "cam-main", Service: "svc-main"},
			Status:           spec.ObsAvailable,
		}
		obsA := spec.Observation{
			ID:               fmt.Sprintf("obs-rev-a%d", turn),
			SourceRoot:       fmt.Sprintf("root-rev-a%d", turn),
			ParentIDs:        []string{},
			TransformLineage: []string{"raw_capture", "mirror_horizontal"},
			EpisodeID:        "ep-neg-rev",
			Turn:             turn,
			AcquisitionTime:  int64(turn)*100 + 5,
			ExpiryTime:       int64(turn)*100 + 1005,
			CoordinateFrame:  string(fari.FrameMirroredHorizontal),
			FrameHashes:      []string{spec.SHA256Hex([]byte(fmt.Sprintf("hash-rev-a%d", turn)))},
			Dependencies:     spec.DependencyLabels{Device: "cam-alt", Service: "svc-alt"},
			Status:           spec.ObsAvailable,
		}
		revObs = append(revObs, obsP, obsA)
		revSlots[obsP.ID] = spec.SlotPrimary
		revSlots[obsA.ID] = spec.SlotAlternate
		revEsts = append(revEsts,
			spec.Estimate{
				RevisionID: fmt.Sprintf("est-rev-p%d", turn),
				EpisodeID:  "ep-neg-rev",
				Turn:       turn,
				Subject:    "cup",
				EventTime:  int64(turn) * 100,
				Role:       spec.RolePrimary,
				Object:     "cup",
				Color:      "blue",
				Horizontal: vals.p,
				Vertical:   "bottom",
				Action:     "moving",
				SourceRefs: []string{obsP.ID},
				Status:     spec.StatusTentative,
			}.WithSyncedUnknowns(),
			spec.Estimate{
				RevisionID: fmt.Sprintf("est-rev-a%d", turn),
				EpisodeID:  "ep-neg-rev",
				Turn:       turn,
				Subject:    "cup",
				EventTime:  int64(turn)*100 + 5,
				Role:       spec.RoleAlternate,
				Object:     "cup",
				Color:      "blue",
				Horizontal: vals.a,
				Vertical:   "bottom",
				Action:     "moving",
				SourceRefs: []string{obsA.ID},
				Status:     spec.StatusTentative,
			}.WithSyncedUnknowns(),
		)
	}

	revExec, err := r.RouteEpisode(router.EpisodeInput{
		EpisodeID:        "ep-neg-rev",
		ControlMask:      dnlc,
		ReviewMode:       spec.ReviewOverlapping,
		ChallengeEdges:   edges,
		ObservationSlots: revSlots,
		Observations:     revObs,
		Estimates:        revEsts,
		Budgets:          budgets,
	})
	if err != nil {
		return NegativeControlsReport{}, fmt.Errorf("route reversal negative control: %w", err)
	}

	sustainedFound := false
	flickerSuppressed := false
	for _, tr := range revExec.Turns {
		for _, ch := range append(slices.Clone(tr.Pass1Challenges), tr.Pass2Challenges...) {
			if ch.SourceCheck == spec.SwitchNoise {
				if ch.ReasonCode == spec.ReasonSustainedChange {
					sustainedFound = true
				}
				if ch.ReasonCode == spec.ReasonFlickerRepair {
					flickerSuppressed = true
				}
			}
		}
	}
	lastTurn := revExec.Turns[len(revExec.Turns)-1]
	lastHoriz := findResolvedField(lastTurn.Resolution.Fields, spec.FieldHorizontal)
	midTurn := revExec.Turns[1]
	midHoriz := findResolvedField(midTurn.Resolution.Fields, spec.FieldHorizontal)
	revPreserved := sustainedFound && !flickerSuppressed && midHoriz.Value == "right" && lastHoriz.Value == "right"

	return NegativeControlsReport{
		EchoTurn:                  echoTurn,
		EchoRejected:              echoRejected,
		EchoDistinctRoots:         echoTurn.Resolution.DistinctRoots,
		EchoResolvedValue:         horizField.Value,
		EchoReasonEmitted:         echoFound,
		ReversalTurns:             revExec.Turns,
		ReversalPreserved:         revPreserved,
		ReversalFlickerSuppressed: flickerSuppressed,
		ReversalResolvedValue:     lastHoriz.Value,
	}, nil
}

// AnswerProbes runs the deterministic blinded fresh reader over routed turn
// resolutions and observations, using fari.DecideAbstain without touching ground truth.
func AnswerProbes(ep EpisodeSpec, execRes router.EpisodeResult) ([]spec.ViewAnswer, error) {
	turnByNum := make(map[int]router.TurnResult, len(execRes.Turns))
	for _, tr := range execRes.Turns {
		turnByNum[tr.Turn] = tr
	}
	availObs := make(map[string]spec.Observation, len(ep.Observations))
	for _, obs := range ep.Observations {
		if obs.Status == spec.ObsAvailable {
			availObs[obs.ID] = obs
		}
	}

	// Preserve probe input order normalized by QuestionID so output is deterministic.
	probes := slices.Clone(ep.Probes)
	slices.SortStableFunc(probes, func(a, b fari.PublicProbe) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		return strings.Compare(a.QuestionID, b.QuestionID)
	})

	answers := make([]spec.ViewAnswer, 0, len(probes))
	for _, p := range probes {
		tr, hasTurn := turnByNum[p.Turn]
		if !hasTurn {
			viewDig, err := spec.CanonicalDigest(struct {
				QuestionID string `json:"question_id"`
				Turn       int    `json:"turn"`
			}{QuestionID: p.QuestionID, Turn: p.Turn})
			if err != nil {
				return nil, err
			}
			ans := spec.ViewAnswer{
				QuestionID:            p.QuestionID,
				EpisodeID:             ep.EpisodeID,
				ScopePin:              fmt.Sprintf("turn-%d-%s", p.Turn, p.TargetField),
				ViewDigest:            viewDig,
				AuthorizedEvidenceIDs: []string{},
				Answer:                spec.Unknown,
				AbstentionReason:      spec.AbstainNotObserved,
				Citations:             []string{},
				RetrievedBytes:        0,
				CompletionTime:        10,
				Deadline:              maxInt64(p.DeadlineTick, 1),
			}
			answers = append(answers, ans)
			continue
		}

		rf := findResolvedField(tr.Resolution.Fields, p.TargetField)
		authIDs := collectAvailableRefs(availObs, rf.UsedRefs, tr.Resolution.Resolved.SourceRefs)
		val := rf.Value
		hasConflict := rf.ConflictDetected && !rf.ConflictResolved
		observed := val != "" && val != spec.Unknown && spec.IsValidAnswer(val) && rf.Outcome != fari.ResolveUnknown && len(authIDs) > 0

		abstainReason := fari.DecideAbstain(fari.AbstainRouteInput{
			InScope:      true,
			Observed:     observed,
			SupportCount: uint64(len(authIDs)),
			Conflicting:  hasConflict,
			Sufficient:   observed && !hasConflict,
		})

		answerStr := val
		var citations []string
		if abstainReason != "" {
			answerStr = spec.Unknown
			citations = []string{}
		} else {
			maxCite := spec.DefaultBudgets().MaxCitations
			if maxCite > 0 && len(authIDs) > maxCite {
				citations = slices.Clone(authIDs[:maxCite])
			} else {
				citations = slices.Clone(authIDs)
			}
		}

		deadline := maxInt64(p.DeadlineTick, 1)
		compTime := minInt64(int64(p.Turn)*50+10, deadline)
		ans := spec.ViewAnswer{
			QuestionID:            p.QuestionID,
			EpisodeID:             ep.EpisodeID,
			ScopePin:              fmt.Sprintf("turn-%d-%s", p.Turn, p.TargetField),
			ViewDigest:            tr.Resolution.ViewDigest,
			AuthorizedEvidenceIDs: authIDs,
			Answer:                answerStr,
			AbstentionReason:      abstainReason,
			Citations:             citations,
			RetrievedBytes:        len(authIDs) * 64,
			CompletionTime:        compTime,
			Deadline:              deadline,
		}
		if err := ans.Validate(); err != nil {
			return nil, fmt.Errorf("validate answer for probe %s: %w", p.QuestionID, err)
		}
		answers = append(answers, ans)
	}
	return answers, nil
}

func commitBranchExecution(
	ep EpisodeSpec,
	cond router.LogicalCondition,
	edges []spec.ChallengeEdge,
	execRes router.EpisodeResult,
	answers []spec.ViewAnswer,
) (policyDigest, inputDigest, outputDigest, execDigest string, receipts []spec.Receipt, receiptDigests []string, err error) {
	policyPayload := struct {
		ControlMask spec.ControlMask     `json:"control_mask"`
		Edges       []spec.ChallengeEdge `json:"edges"`
	}{
		ControlMask: cond.Mask,
		Edges:       edges,
	}
	policyDigest, err = spec.CanonicalDigest(policyPayload)
	if err != nil {
		return "", "", "", "", nil, nil, err
	}

	type turnOutputCommitment struct {
		Turn            int                          `json:"turn"`
		Pass2Req        map[spec.SwitchRole]string   `json:"pass2_req"`
		Pass1Challenges []spec.Challenge             `json:"pass1_challenges"`
		Delivered       map[spec.SwitchRole][]string `json:"delivered"`
		Pass2Challenges []spec.Challenge             `json:"pass2_challenges"`
		Suppressed      []spec.Challenge             `json:"suppressed"`
		Resolution      router.BlindedResolution     `json:"resolution"`
		ExecutionDigest string                       `json:"execution_digest"`
	}

	turnInputs := make([]map[spec.SwitchRole]string, 0, len(execRes.Turns))
	turnOutputs := make([]turnOutputCommitment, 0, len(execRes.Turns))
	for _, tr := range execRes.Turns {
		turnInputs = append(turnInputs, tr.Pass1RequestDigests)
		turnOutputs = append(turnOutputs, turnOutputCommitment{
			Turn:            tr.Turn,
			Pass2Req:        tr.Pass2RequestDigests,
			Pass1Challenges: tr.Pass1Challenges,
			Delivered:       tr.DeliveredByRecipient,
			Pass2Challenges: tr.Pass2Challenges,
			Suppressed:      tr.SuppressedChallenges,
			Resolution:      tr.Resolution,
			ExecutionDigest: tr.ExecutionDigest,
		})
	}
	inputDigest, err = spec.CanonicalDigest(struct {
		EpisodeID   string                       `json:"episode_id"`
		Pass1Inputs []map[spec.SwitchRole]string `json:"pass1_inputs"`
	}{
		EpisodeID:   ep.EpisodeID,
		Pass1Inputs: turnInputs,
	})
	if err != nil {
		return "", "", "", "", nil, nil, err
	}

	outputDigest, err = spec.CanonicalDigest(struct {
		Turns   []turnOutputCommitment `json:"turns"`
		Answers []spec.ViewAnswer      `json:"answers"`
	}{
		Turns:   turnOutputs,
		Answers: answers,
	})
	if err != nil {
		return "", "", "", "", nil, nil, err
	}

	execDigest, err = spec.CanonicalDigest(struct {
		PolicyDigest string `json:"policy_digest"`
		InputDigest  string `json:"input_digest"`
		OutputDigest string `json:"output_digest"`
	}{
		PolicyDigest: policyDigest,
		InputDigest:  inputDigest,
		OutputDigest: outputDigest,
	})
	if err != nil {
		return "", "", "", "", nil, nil, err
	}

	// BranchID commits strictly to the canonical graph/execution policy so
	// empty/singleton pairs (none, D, N, L, C) produce identical Receipt digests
	// iff PolicyDigest + InputDigest + OutputDigest match.
	branchID := "graph-" + cond.MaskCode + "-edges-" + policyDigest[:8]
	receipts = make([]spec.Receipt, 0, len(execRes.Turns)+1)
	receiptDigests = make([]string, 0, len(execRes.Turns)+1)
	var parentEventID string

	for i, tr := range execRes.Turns {
		tIn, err := spec.CanonicalDigest(struct {
			Turn  int                        `json:"turn"`
			Pass1 map[spec.SwitchRole]string `json:"pass1"`
			Pass2 map[spec.SwitchRole]string `json:"pass2"`
		}{
			Turn:  tr.Turn,
			Pass1: tr.Pass1RequestDigests,
			Pass2: tr.Pass2RequestDigests,
		})
		if err != nil {
			return "", "", "", "", nil, nil, err
		}
		tOut, err := spec.CanonicalDigest(struct {
			Resolution router.BlindedResolution     `json:"resolution"`
			Pass1      []spec.Challenge             `json:"pass1"`
			Pass2      []spec.Challenge             `json:"pass2"`
			Delivered  map[spec.SwitchRole][]string `json:"delivered"`
		}{
			Resolution: tr.Resolution,
			Pass1:      tr.Pass1Challenges,
			Pass2:      tr.Pass2Challenges,
			Delivered:  tr.DeliveredByRecipient,
		})
		if err != nil {
			return "", "", "", "", nil, nil, err
		}

		status := spec.ReceiptOK
		if tr.Resolution.Resolved.Status == spec.StatusAbstained {
			status = spec.ReceiptAbstained
		}
		eventID := fmt.Sprintf("evt-t%d-%s", tr.Turn, branchID)
		rc := spec.Receipt{
			Schema:         spec.ReceiptSchema,
			TrialID:        ep.EpisodeID,
			BranchID:       branchID,
			EventID:        eventID,
			ParentEventID:  parentEventID,
			Actor:          "replay-router",
			Slot:           spec.SlotResolver,
			Generation:     uint64(i + 1),
			Sequence:       uint64(tr.Turn),
			LogicalTime:    int64(tr.Turn) * 100,
			ObservedTimeMS: 1,
			Status:         status,
			OriginKind:     spec.OriginDeterministic,
			Cost:           spec.CostLedger{},
			PolicyDigest:   policyDigest,
			InputDigest:    tIn,
			OutputDigest:   tOut,
		}
		if err := rc.Validate(); err != nil {
			return "", "", "", "", nil, nil, err
		}
		dig, err := rc.Digest()
		if err != nil {
			return "", "", "", "", nil, nil, err
		}
		receipts = append(receipts, rc)
		receiptDigests = append(receiptDigests, dig)
		parentEventID = eventID
	}

	summaryRc := spec.Receipt{
		Schema:         spec.ReceiptSchema,
		TrialID:        ep.EpisodeID,
		BranchID:       branchID,
		EventID:        "evt-summary-" + branchID,
		ParentEventID:  parentEventID,
		Actor:          "replay-reader",
		Slot:           spec.SlotReader,
		Generation:     uint64(len(execRes.Turns) + 1),
		Sequence:       uint64(len(execRes.Turns) + 1),
		LogicalTime:    int64(len(execRes.Turns)+1) * 100,
		ObservedTimeMS: 1,
		Status:         spec.ReceiptOK,
		OriginKind:     spec.OriginDeterministic,
		Cost:           spec.CostLedger{},
		PolicyDigest:   policyDigest,
		InputDigest:    inputDigest,
		OutputDigest:   outputDigest,
	}
	if err := summaryRc.Validate(); err != nil {
		return "", "", "", "", nil, nil, err
	}
	sumDig, err := summaryRc.Digest()
	if err != nil {
		return "", "", "", "", nil, nil, err
	}
	receipts = append(receipts, summaryRc)
	receiptDigests = append(receiptDigests, sumDig)

	return policyDigest, inputDigest, outputDigest, execDigest, receipts, receiptDigests, nil
}

func verifyMatrixCommitments(branches []ConditionBranch) (bool, error) {
	byKey := make(map[string]ConditionBranch, len(branches))
	for _, b := range branches {
		k := fmt.Sprintf("%s|%s", b.Condition.MaskCode, b.Condition.ReviewMode)
		byKey[k] = b
	}

	emptySingletons := []string{"none", "D", "N", "L", "C"}
	for _, code := range emptySingletons {
		priv := byKey[code+"|"+string(spec.ReviewPrivate)]
		over := byKey[code+"|"+string(spec.ReviewOverlapping)]
		if priv.ExecutionDigest != over.ExecutionDigest {
			return false, fmt.Errorf("%s empty/singleton execution digest mismatch: %s vs %s", code, priv.ExecutionDigest, over.ExecutionDigest)
		}
		if !slices.Equal(priv.ReceiptDigests, over.ReceiptDigests) {
			return false, fmt.Errorf("%s empty/singleton receipt digest mismatch", code)
		}
	}

	// Verify receipt digest equality iff commitment tuple (Input, Output, Policy) matches.
	for i := 0; i < len(branches); i++ {
		for j := i + 1; j < len(branches); j++ {
			b1, b2 := branches[i], branches[j]
			r1 := b1.Receipts[len(b1.Receipts)-1]
			r2 := b2.Receipts[len(b2.Receipts)-1]
			d1 := b1.ReceiptDigests[len(b1.ReceiptDigests)-1]
			d2 := b2.ReceiptDigests[len(b2.ReceiptDigests)-1]
			commitmentsMatch := r1.InputDigest == r2.InputDigest &&
				r1.OutputDigest == r2.OutputDigest &&
				r1.PolicyDigest == r2.PolicyDigest
			if (d1 == d2) != commitmentsMatch {
				return false, fmt.Errorf("receipt commitment violation between (%s,%s) and (%s,%s): digestEqual=%v commitEqual=%v",
					b1.Condition.MaskCode, b1.Condition.ReviewMode,
					b2.Condition.MaskCode, b2.Condition.ReviewMode,
					d1 == d2, commitmentsMatch)
			}
		}
	}
	return true, nil
}

func conditionChallengeEdges(cond router.LogicalCondition) []spec.ChallengeEdge {
	if cond.ReviewMode == spec.ReviewPrivate {
		return nil
	}
	return allEdgesForMask(cond.Mask)
}

func allEdgesForMask(mask spec.ControlMask) []spec.ChallengeEdge {
	roles := []spec.SwitchRole{spec.SwitchDepth, spec.SwitchNoise, spec.SwitchLateral, spec.SwitchThreeSixty}
	var out []spec.ChallengeEdge
	for _, from := range roles {
		if !mask.Has(from) {
			continue
		}
		for _, to := range roles {
			if from != to && mask.Has(to) {
				out = append(out, spec.ChallengeEdge{From: from, To: to})
			}
		}
	}
	return out
}

func allOverlappingEdges() []spec.ChallengeEdge {
	return allEdgesForMask(spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true})
}

func findMaskPair(conds []router.LogicalCondition, mask spec.ControlMask) (priv, over router.LogicalCondition, ok bool) {
	var hasPriv, hasOver bool
	for _, c := range conds {
		if c.Mask != mask {
			continue
		}
		if c.ReviewMode == spec.ReviewPrivate {
			priv = c
			hasPriv = true
		} else if c.ReviewMode == spec.ReviewOverlapping {
			over = c
			hasOver = true
		}
	}
	return priv, over, hasPriv && hasOver
}

func findForkTurn(priv, over router.EpisodeResult) (turn int, privVal, overVal string) {
	for i := 0; i < len(priv.Turns) && i < len(over.Turns); i++ {
		pt := priv.Turns[i]
		ot := over.Turns[i]
		if !estimatesEqual(pt.Resolution.Resolved, ot.Resolution.Resolved) {
			pH := findResolvedField(pt.Resolution.Fields, spec.FieldHorizontal).Value
			oH := findResolvedField(ot.Resolution.Fields, spec.FieldHorizontal).Value
			return pt.Turn, pH, oH
		}
	}
	for i := 0; i < len(priv.Turns) && i < len(over.Turns); i++ {
		pt := priv.Turns[i]
		ot := over.Turns[i]
		if pt.ExecutionDigest != ot.ExecutionDigest {
			pH := findResolvedField(pt.Resolution.Fields, spec.FieldHorizontal).Value
			oH := findResolvedField(ot.Resolution.Fields, spec.FieldHorizontal).Value
			return pt.Turn, pH, oH
		}
	}
	return 0, "", ""
}

func findEarliestDecisiveChallenge(over router.EpisodeResult, forkTurn int) *spec.Challenge {
	for _, tr := range over.Turns {
		if tr.Turn < forkTurn {
			continue
		}
		delivered := make(map[string]bool)
		for _, ids := range tr.DeliveredByRecipient {
			for _, id := range ids {
				delivered[id] = true
			}
		}
		// Prefer a delivered MissingDependency challenge first, then any delivered challenge.
		for _, ch := range tr.Pass1Challenges {
			if delivered[ch.ChallengeID] && ch.ReasonCode == spec.ReasonMissingDependency {
				c := ch
				return &c
			}
		}
		for _, ch := range tr.Pass1Challenges {
			if delivered[ch.ChallengeID] {
				c := ch
				return &c
			}
		}
	}
	return nil
}

func assignObservationSlots(obs []spec.Observation, ests []spec.Estimate) map[string]spec.SlotID {
	out := make(map[string]spec.SlotID, len(obs))
	roleByObs := make(map[string]spec.EstimateRole, len(ests))
	for _, e := range ests {
		for _, ref := range e.SourceRefs {
			roleByObs[ref] = e.Role
		}
	}
	for _, o := range obs {
		switch roleByObs[o.ID] {
		case spec.RoleAlternate:
			out[o.ID] = spec.SlotAlternate
		case spec.RolePrimary:
			out[o.ID] = spec.SlotPrimary
		default:
			if strings.Contains(o.ID, "alt") {
				out[o.ID] = spec.SlotAlternate
			} else {
				out[o.ID] = spec.SlotPrimary
			}
		}
	}
	return out
}

func hasEstimateForTurn(ests []spec.Estimate, turn int) bool {
	for _, e := range ests {
		if e.Turn == turn {
			return true
		}
	}
	return false
}

func buildTurnInputForTurn(ep EpisodeSpec, turn int) router.TurnInput {
	var obs []spec.Observation
	var prim, alt *spec.Estimate
	var priorP, priorA []spec.Estimate
	for _, o := range ep.Observations {
		if o.Turn <= turn {
			obs = append(obs, o)
		}
	}
	for _, e := range ep.Estimates {
		ee := e.WithSyncedUnknowns()
		switch ee.Role {
		case spec.RolePrimary:
			if ee.Turn < turn {
				priorP = append(priorP, ee)
			} else if ee.Turn == turn && prim == nil {
				prim = &ee
			}
		case spec.RoleAlternate:
			if ee.Turn < turn {
				priorA = append(priorA, ee)
			} else if ee.Turn == turn && alt == nil {
				alt = &ee
			}
		}
	}
	return router.TurnInput{
		EpisodeID:        ep.EpisodeID,
		Turn:             turn,
		ControlMask:      spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true},
		ReviewMode:       spec.ReviewPrivate,
		OfflineSchedule:  ep.OfflineSchedule,
		ObservationSlots: ep.ObservationSlots,
		Observations:     obs,
		Primary:          prim,
		Alternate:        alt,
		PriorPrimary:     priorP,
		PriorAlternate:   priorA,
		Budgets:          effectiveBudgets(ep.Plan.Budgets),
	}
}

func findResolvedField(fields []router.ResolvedField, target spec.EstimateField) router.ResolvedField {
	for _, f := range fields {
		if f.Field == target {
			return f
		}
	}
	return router.ResolvedField{Field: target, Value: spec.Unknown, Outcome: fari.ResolveUnknown}
}

func collectAvailableRefs(avail map[string]spec.Observation, preferred, fallback []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, id := range preferred {
		if !seen[id] {
			if _, ok := avail[id]; ok {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	if len(out) == 0 {
		for _, id := range fallback {
			if !seen[id] {
				if _, ok := avail[id]; ok {
					seen[id] = true
					out = append(out, id)
				}
			}
		}
	}
	maxIDs := spec.DefaultBudgets().MaxEvidenceIDs
	if maxIDs > 0 && len(out) > maxIDs {
		out = out[:maxIDs]
	}
	return out
}

func faultTruthFromResolutions(resolutions []spec.Resolution) spec.FaultTruth {
	if len(resolutions) == 0 {
		return spec.FaultTruth{}
	}
	return resolutions[0].FaultTruth
}

func estimatesEqual(a, b spec.Estimate) bool {
	return a.Object == b.Object &&
		a.Color == b.Color &&
		a.Horizontal == b.Horizontal &&
		a.Vertical == b.Vertical &&
		a.Action == b.Action &&
		a.Status == b.Status
}

func answersDiffer(a, b []spec.ViewAnswer) bool {
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		if a[i].QuestionID != b[i].QuestionID ||
			a[i].Answer != b[i].Answer ||
			a[i].AbstentionReason != b[i].AbstentionReason ||
			a[i].ViewDigest != b[i].ViewDigest {
			return true
		}
	}
	return false
}

func sessionSummaryDigest(sess fari.Session) string {
	entries := make([]fari.SceneEstimate, 0, fari.Depth)
	for off := 0; off < fari.Depth; off++ {
		if e, ok := sess.Recall(off); ok {
			entries = append(entries, e)
		}
	}
	dig, err := spec.CanonicalDigest(entries)
	if err != nil {
		return ""
	}
	return dig
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
