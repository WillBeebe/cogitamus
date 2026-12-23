package replay_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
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

func loadMovingCupFixture(t *testing.T) (fari.GoldenFixture, replay.EpisodeSpec) {
	t.Helper()
	fix, err := fari.LoadGoldenFixture(filepath.Join("..", "fari", "testdata", "moving_cup_golden.json"))
	if err != nil {
		t.Fatalf("LoadGoldenFixture: %v", err)
	}
	ep, err := replay.EpisodeFromGoldenFixture(fix)
	if err != nil {
		t.Fatalf("EpisodeFromGoldenFixture: %v", err)
	}
	return fix, ep
}

func TestMovingCup32Logical27DistinctAndEmptySingletonEquivalence(t *testing.T) {
	fix, ep := loadMovingCupFixture(t)

	rep, err := replay.RunAllConditions(
		ep,
		fix.Rubric.Resolutions,
		replay.WithPeerDiagnosisForMissingFields(true),
	)
	if err != nil {
		t.Fatalf("RunAllConditions: %v", err)
	}

	if got := len(rep.Branches); got != 32 {
		t.Fatalf("expected 32 logical branches, got %d", got)
	}
	if rep.LogicalCollapse.LogicalCount != 32 || rep.LogicalCollapse.DistinctCount != 27 || !rep.LogicalCollapse.AllIn113 {
		t.Fatalf("unexpected logical collapse summary: %+v", rep.LogicalCollapse)
	}
	if rep.DistinctCount != 27 {
		t.Fatalf("expected 27 distinct execution digests, got %d", rep.DistinctCount)
	}
	if !rep.UniqueReceiptCheck {
		t.Fatal("expected UniqueReceiptCheck=true")
	}

	if len(rep.EquivalenceProof.Pairs) != 5 {
		t.Fatalf("expected 5 empty/singleton proof pairs (none, D, N, L, C), got %d", len(rep.EquivalenceProof.Pairs))
	}
	for _, pair := range rep.EquivalenceProof.Pairs {
		if !pair.IdenticalPass2 || !pair.IdenticalResolved || !pair.IdenticalExecution {
			t.Fatalf("empty/singleton pair %s failed equivalence proof: %+v", pair.MaskCode, pair)
		}
	}

	if rep.Routing == nil {
		t.Fatal("expected non-nil RoutingComparison")
	}
	if rep.Routing.OverlapGain <= 0 {
		t.Fatalf("expected positive OverlapGain on Moving Cup DNLC (Overlap - Private), got %+v", *rep.Routing)
	}
}

func TestMovingCupForkAndWithholdingCounterfactual(t *testing.T) {
	fix, ep := loadMovingCupFixture(t)

	fork, err := replay.RunMovingCupFork(ep, fix.Rubric.Resolutions)
	if err != nil {
		t.Fatalf("RunMovingCupFork: %v", err)
	}
	if fork.ForkTurn != 2 {
		t.Fatalf("expected first disagreement fork at Turn 2, got Turn %d", fork.ForkTurn)
	}
	if fork.PrivateFieldValue != spec.Unknown {
		t.Fatalf("expected Private DNLC Turn 2 horizontal=%q, got %q", spec.Unknown, fork.PrivateFieldValue)
	}
	if fork.OverlapFieldValue != "right" {
		t.Fatalf("expected Overlapping DNLC Turn 2 horizontal=%q, got %q", "right", fork.OverlapFieldValue)
	}
	if !fork.DigestsDiverge {
		t.Fatal("expected Private and Overlapping execution digests to diverge")
	}
	if fork.EarliestDecisive == nil {
		t.Fatal("expected non-nil EarliestDecisive challenge at fork turn")
	}
	if fork.EarliestDecisive.ReasonCode != spec.ReasonMissingDependency || fork.EarliestDecisive.SourceCheck != spec.SwitchDepth {
		t.Fatalf("unexpected EarliestDecisive challenge: %+v", *fork.EarliestDecisive)
	}

	cf, err := replay.WithholdEarliestDecisiveMessage(ep, fork, fix.Rubric.Resolutions)
	if err != nil {
		t.Fatalf("WithholdEarliestDecisiveMessage: %v", err)
	}
	if !cf.ResolutionFlipped || !cf.AnswerFlipped || !cf.MemoryDigestDiff {
		t.Fatalf("expected withholding earliest decisive message to flip resolution, answers, and memory: %+v", cf)
	}
	if cf.AffectedTurns < 5 {
		t.Fatalf("expected recomputation of Turn 2..6 descendants (>=5 turns), got %d", cf.AffectedTurns)
	}
	if cf.ScoreDelta <= 0 {
		t.Fatalf("expected positive score drop when withholding decisive challenge, got %d", cf.ScoreDelta)
	}

	// Turn 2 in counterfactual overlapping branch must revert horizontal to unknown.
	var cfT2 *router.TurnResult
	for i := range cf.Counterfactual.Execution.Turns {
		if cf.Counterfactual.Execution.Turns[i].Turn == 2 {
			cfT2 = &cf.Counterfactual.Execution.Turns[i]
			break
		}
	}
	if cfT2 == nil {
		t.Fatal("missing Turn 2 in counterfactual execution")
	}
	if cfT2.Resolution.Resolved.Horizontal != spec.Unknown {
		t.Fatalf("withheld counterfactual Turn 2 horizontal should revert to %q, got %q", spec.Unknown, cfT2.Resolution.Resolved.Horizontal)
	}
}

func TestNegativeControlsEchoAndSustainedReversal(t *testing.T) {
	rep, err := replay.EvaluateNegativeControls()
	if err != nil {
		t.Fatalf("EvaluateNegativeControls: %v", err)
	}

	if !rep.EchoRejected || !rep.EchoReasonEmitted || rep.EchoDistinctRoots != 1 || rep.EchoResolvedValue != spec.Unknown {
		t.Fatalf("copied-source echo negative control failed: rejected=%v reason=%v roots=%d resolved=%q",
			rep.EchoRejected, rep.EchoReasonEmitted, rep.EchoDistinctRoots, rep.EchoResolvedValue)
	}
	if !rep.ReversalPreserved || rep.ReversalFlickerSuppressed || rep.ReversalResolvedValue != "right" {
		t.Fatalf("true A->B->B reversal negative control failed: preserved=%v flicker=%v resolved=%q",
			rep.ReversalPreserved, rep.ReversalFlickerSuppressed, rep.ReversalResolvedValue)
	}
}

func buildMovingCupSealedArchive(t *testing.T, br replay.ConditionBranch, ep replay.EpisodeSpec, resolutions []spec.Resolution) (grader.Archive, grader.CanonicalPayloads) {
	t.Helper()
	m := spec.DefaultManifest()
	mDig, err := m.Digest()
	if err != nil {
		t.Fatalf("manifest digest: %v", err)
	}

	plan := ep.Plan
	plan.ManifestDigest = mDig
	plan.ControlMask = br.Condition.Mask
	plan.ReviewMode = br.Condition.ReviewMode
	plan.ChallengeEdges = br.Edges

	var probeTruths []sealed.ProbeTruth
	for _, r := range resolutions {
		pt, ptErr := grader.ResolutionToTruth(r, grader.WithObservations(ep.Observations))
		if ptErr != nil {
			t.Fatalf("ResolutionToTruth(%s): %v", r.QuestionID, ptErr)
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
		t.Fatalf("SealArchive: %v", err)
	}
	archive.Digests = digests

	planJSON, err := plan.CanonicalJSON()
	if err != nil {
		t.Fatalf("plan canonical json: %v", err)
	}
	ansJSONs := make(map[string][]byte, len(br.Answers))
	for _, a := range br.Answers {
		raw, rawErr := a.CanonicalJSON()
		if rawErr != nil {
			t.Fatalf("answer canonical json: %v", rawErr)
		}
		ansJSONs[a.QuestionID] = raw
	}
	rcJSONs := make(map[string][]byte, len(br.Receipts))
	for _, rc := range br.Receipts {
		raw, rawErr := rc.CanonicalJSON()
		if rawErr != nil {
			t.Fatalf("receipt canonical json: %v", rawErr)
		}
		rcJSONs[rc.EventID] = raw
	}
	resJSONs := make(map[string][]byte, len(resolutions))
	for _, r := range resolutions {
		raw, rawErr := r.CanonicalJSON()
		if rawErr != nil {
			t.Fatalf("resolution canonical json: %v", rawErr)
		}
		resJSONs[r.QuestionID] = raw
	}

	payloads := grader.CanonicalPayloads{
		PlanJSON:        planJSON,
		AnswerJSONs:     ansJSONs,
		ReceiptJSONs:    rcJSONs,
		ResolutionJSONs: resJSONs,
	}
	return archive, payloads
}

func TestOfflineRegradeDisabledModelGuardAndReplayAdapter(t *testing.T) {
	fix, ep := loadMovingCupFixture(t)
	fork, err := replay.RunMovingCupFork(ep, fix.Rubric.Resolutions)
	if err != nil {
		t.Fatalf("RunMovingCupFork: %v", err)
	}
	rep, err := replay.RunAllConditions(ep, fix.Rubric.Resolutions, replay.WithPeerDiagnosisForMissingFields(true))
	if err != nil {
		t.Fatalf("RunAllConditions: %v", err)
	}

	var privScores, overScores [stats.MaskCount]float64
	for _, b := range rep.Branches {
		idx := grader.MaskIndex(b.Condition.Mask)
		if b.Condition.ReviewMode == spec.ReviewPrivate {
			privScores[idx] = b.GradeReport.UsefulRate
		} else {
			overScores[idx] = b.GradeReport.UsefulRate
		}
	}

	archive, payloads := buildMovingCupSealedArchive(t, fork.Overlapping, ep, fix.Rubric.Resolutions)

	// 1. Offline regrade with model access strictly disabled reproduces identical grader & stats.
	disabledGuard := replay.NewDisabledModelGuard()
	regrade, err := replay.RegradeOffline(context.Background(), archive, &payloads, privScores, overScores, disabledGuard, nil)
	if err != nil {
		t.Fatalf("RegradeOffline(disabled, nil): %v", err)
	}
	if !regrade.ExactGradeMatch || !regrade.ExactStatsMatch || regrade.ModelCallsAttempted != 0 {
		t.Fatalf("offline regrade mismatch or invoked model: %+v", regrade)
	}
	if regrade.RegradedReport.UsefulCount != fork.Overlapping.GradeReport.UsefulCount {
		t.Fatalf("regraded UsefulCount=%d != online %d", regrade.RegradedReport.UsefulCount, fork.Overlapping.GradeReport.UsefulCount)
	}

	// 2. Passing any live / non-replay invoker must fail with model.ErrModelDisabled.
	detCard := model.ModelCard{
		Identity: model.ModelIdentity{ID: "det-live", Name: "det-live"},
		Domain: model.FailureDomain{
			Provider:        "mock-provider",
			ServiceEndpoint: "local://det",
			ModelFamily:     "test-family",
			HostCluster:     "test-cluster",
		},
		Capabilities: []model.Capability{model.CapabilityText},
	}
	detAdapter, err := model.NewDeterministicAdapter(model.DeterministicConfig{
		Card:            detCard,
		DefaultResponse: "right",
	})
	if err != nil {
		t.Fatalf("NewDeterministicAdapter: %v", err)
	}
	if _, err := replay.RegradeOffline(context.Background(), archive, &payloads, privScores, overScores, disabledGuard, detAdapter); !errors.Is(err, model.ErrModelDisabled) {
		t.Fatalf("expected ErrModelDisabled when live/det invoker passed to offline regrade, got %v", err)
	}

	liveFn := model.ModelInvokerFunc(func(context.Context, model.Invocation) (model.AttestedReply, error) {
		t.Fatal("live ModelInvokerFunc must never be executed during offline re-grading")
		return model.AttestedReply{}, nil
	})
	if _, err := replay.RegradeOffline(context.Background(), archive, &payloads, privScores, overScores, disabledGuard, liveFn); !errors.Is(err, model.ErrModelDisabled) {
		t.Fatalf("expected ErrModelDisabled for live ModelInvokerFunc, got %v", err)
	}

	// Direct invocation against DisabledModelInvoker fails closed and records call.
	sampleInv := model.Invocation{Model: "det-live", Prompt: "Turn 2 horizontal position?"}
	if _, err := disabledGuard.Disabled.Invoke(context.Background(), sampleInv); !errors.Is(err, model.ErrModelDisabled) {
		t.Fatalf("expected ErrModelDisabled on DisabledModelInvoker.Invoke, got %v", err)
	}
	if disabledGuard.Disabled.CallCount() != 1 {
		t.Fatalf("expected DisabledModelInvoker CallCount=1, got %d", disabledGuard.Disabled.CallCount())
	}

	// 3. ReplayAdapter round-trip + ReplayModelGuard rejects non-replay invoker.
	reply, err := detAdapter.Invoke(context.Background(), sampleInv)
	if err != nil {
		t.Fatalf("seed reply via DeterministicAdapter: %v", err)
	}
	rec, err := model.MakeReplayRecord(sampleInv, reply)
	if err != nil {
		t.Fatalf("MakeReplayRecord: %v", err)
	}
	replayAdapter, err := model.NewReplayAdapter(detCard, rec)
	if err != nil {
		t.Fatalf("NewReplayAdapter: %v", err)
	}
	var buf bytes.Buffer
	if err := replayAdapter.SaveArchive(&buf); err != nil {
		t.Fatalf("SaveArchive: %v", err)
	}
	reloaded, err := model.NewReplayAdapter(detCard)
	if err != nil {
		t.Fatalf("NewReplayAdapter empty: %v", err)
	}
	if err := reloaded.LoadArchive(bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatalf("LoadArchive: %v", err)
	}
	replayGuard, err := replay.NewReplayModelGuard(reloaded)
	if err != nil {
		t.Fatalf("NewReplayModelGuard: %v", err)
	}
	guarded, err := replayGuard.EnforceInvoker(reloaded)
	if err != nil {
		t.Fatalf("EnforceInvoker(reloaded): %v", err)
	}
	attested, err := guarded.Invoke(context.Background(), sampleInv)
	if err != nil {
		t.Fatalf("guarded ReplayAdapter Invoke: %v", err)
	}
	if !attested.Replayed || attested.Text != "right" {
		t.Fatalf("unexpected replayed reply: %+v", attested)
	}
	if _, err := replayGuard.EnforceInvoker(detAdapter); !errors.Is(err, model.ErrModelDisabled) {
		t.Fatalf("ReplayModelGuard must reject non-replay DeterministicAdapter, got %v", err)
	}
}

func TestCanonicalArchiveTamperFail(t *testing.T) {
	fix, ep := loadMovingCupFixture(t)
	fork, err := replay.RunMovingCupFork(ep, fix.Rubric.Resolutions)
	if err != nil {
		t.Fatalf("RunMovingCupFork: %v", err)
	}
	archive, payloads := buildMovingCupSealedArchive(t, fork.Overlapping, ep, fix.Rubric.Resolutions)

	if err := grader.VerifyArchive(archive); err != nil {
		t.Fatalf("baseline VerifyArchive failed: %v", err)
	}
	if err := grader.VerifyCanonicalPayloads(payloads, archive.Digests); err != nil {
		t.Fatalf("baseline VerifyCanonicalPayloads failed: %v", err)
	}

	// 1. Tamper RunPlan
	tPlan := archive
	planCopy := *archive.Plan
	planCopy.PlanID = "plan-tampered"
	tPlan.Plan = &planCopy
	if err := grader.VerifyArchive(tPlan); !errors.Is(err, grader.ErrTamperDetected) {
		t.Fatalf("tampered Plan expected ErrTamperDetected, got %v", err)
	}

	// 2. Tamper ViewAnswer
	tAns := archive
	tAns.Answers = append([]spec.ViewAnswer(nil), archive.Answers...)
	tAns.Answers[0].Answer = "center"
	if err := grader.VerifyArchive(tAns); !errors.Is(err, grader.ErrTamperDetected) {
		t.Fatalf("tampered ViewAnswer expected ErrTamperDetected, got %v", err)
	}

	// 3. Tamper Receipt OutputDigest
	tRc := archive
	tRc.Receipts = append([]spec.Receipt(nil), archive.Receipts...)
	tRc.Receipts[0].OutputDigest = strings.Repeat("0", 64)
	if err := grader.VerifyArchive(tRc); !errors.Is(err, grader.ErrTamperDetected) {
		t.Fatalf("tampered Receipt expected ErrTamperDetected, got %v", err)
	}

	// 4. Tamper SealedAnswerKey
	tKey := archive
	keyCopy := archive.AnswerKey.Clone()
	keyCopy.Probes[0].ExpectedAnswer = "center"
	tKey.AnswerKey = &keyCopy
	if err := grader.VerifyArchive(tKey); !errors.Is(err, grader.ErrTamperDetected) {
		t.Fatalf("tampered AnswerKey expected ErrTamperDetected, got %v", err)
	}

	// 5. Tamper raw CanonicalPayloads (trailing whitespace / non-canonical)
	tPay := payloads
	tPay.AnswerJSONs = make(map[string][]byte, len(payloads.AnswerJSONs))
	for k, v := range payloads.AnswerJSONs {
		tPay.AnswerJSONs[k] = v
	}
	firstQ := archive.Answers[0].QuestionID
	tPay.AnswerJSONs[firstQ] = append(append([]byte(nil), payloads.AnswerJSONs[firstQ]...), '\n')
	if err := grader.VerifyCanonicalPayloads(tPay, archive.Digests); !errors.Is(err, grader.ErrTamperDetected) {
		t.Fatalf("non-canonical payload expected ErrTamperDetected, got %v", err)
	}

	// 6. Tamper model.ReplayAdapter archive digest
	card := model.ModelCard{
		Identity: model.ModelIdentity{ID: "tamper-model", Name: "tamper-model"},
		Domain: model.FailureDomain{
			Provider:        "mock",
			ServiceEndpoint: "local://tamper",
			ModelFamily:     "test",
			HostCluster:     "local",
		},
		Capabilities: []model.Capability{model.CapabilityText},
	}
	inv := model.Invocation{Model: "tamper-model", Prompt: "hello"}
	reply := model.AttestedReply{
		Model:         card.Identity,
		FailureDomain: card.Domain,
		Text:          "world",
		AttestedAt:    time.Unix(1, 0).UTC(),
	}
	rec, err := model.MakeReplayRecord(inv, reply)
	if err != nil {
		t.Fatalf("MakeReplayRecord: %v", err)
	}
	// Mutate Reply.Text after sealing OutputDigest
	rec.Reply.Text = "tampered"
	tamperedAdapter, err := model.NewReplayAdapter(card, rec)
	if err != nil {
		t.Fatalf("NewReplayAdapter: %v", err)
	}
	if err := tamperedAdapter.VerifyArchive(); !errors.Is(err, model.ErrDigestMismatch) {
		t.Fatalf("tampered ReplayAdapter VerifyArchive expected ErrDigestMismatch, got %v", err)
	}
	if _, err := tamperedAdapter.Invoke(context.Background(), inv); !errors.Is(err, model.ErrDigestMismatch) {
		t.Fatalf("tampered ReplayAdapter Invoke expected ErrDigestMismatch, got %v", err)
	}
}

func TestSynthPanelWithFaultsAndPermutationInvariance(t *testing.T) {
	w0, _, err := synth.GenerateAmbiguousTwins(synth.GeneratorConfig{
		Split:    spec.SplitDevelopment,
		Index:    0,
		TwinMode: true,
	})
	if err != nil {
		t.Fatalf("GenerateAmbiguousTwins(0): %v", err)
	}
	w1, _, err := synth.GenerateAmbiguousTwins(synth.GeneratorConfig{
		Split:    spec.SplitDevelopment,
		Index:    1,
		TwinMode: true,
	})
	if err != nil {
		t.Fatalf("GenerateAmbiguousTwins(1): %v", err)
	}

	permRep, err := replay.VerifyWorkerPermutationInvariance(w0.Public, w0.Truth.Resolutions)
	if err != nil {
		t.Fatalf("VerifyWorkerPermutationInvariance: %v", err)
	}
	if !permRep.EqualResolvedFields || !permRep.EqualViewDigests || !permRep.EqualUsefulCount {
		t.Fatalf("worker-ID permutation invariance violated: %+v", permRep)
	}
	if permRep.OriginalExecutionDigest != permRep.PermutedExecutionDigest {
		t.Fatalf("expected identical ExecutionDigest across worker label permutation: orig=%s perm=%s",
			permRep.OriginalExecutionDigest, permRep.PermutedExecutionDigest)
	}

	panelRep, err := replay.EvaluateSynthPanel(
		[]synth.GeneratedWorld{w0, w1},
		spec.NoiseIndependent,
		[]spec.SlotID{spec.SlotPrimary},
	)
	if err != nil {
		t.Fatalf("EvaluateSynthPanel: %v", err)
	}
	if panelRep.HealthyReport.TotalProbes == 0 || panelRep.DamagedReport.TotalProbes == 0 {
		t.Fatalf("expected non-zero graded probes in synth panel: %+v", panelRep)
	}
	if panelRep.LogicalCollapse.LogicalCount != 32 || panelRep.LogicalCollapse.DistinctCount != 27 {
		t.Fatalf("unexpected collapse report: %+v", panelRep.LogicalCollapse)
	}
	if panelRep.TwinComparison.TotalPairedProbes == 0 || panelRep.Bootstrap.Resamples != stats.DefaultBootstrapResamples || panelRep.Bootstrap.ClusterCount != 2 {
		t.Fatalf("expected populated TwinComparison & Bootstrap result: resamples=%d clusters=%d",
			panelRep.Bootstrap.Resamples, panelRep.Bootstrap.ClusterCount)
	}
}

func TestDefaultSwitchRegistryWiringAndEquivalence(t *testing.T) {
	_, ep := loadMovingCupFixture(t)
	r, err := replay.NewConfiguredRouter()
	if err != nil {
		t.Fatalf("NewConfiguredRouter: %v", err)
	}

	var t2Obs []spec.Observation
	for _, o := range ep.Observations {
		if o.Turn <= 2 {
			t2Obs = append(t2Obs, o)
		}
	}
	var prim2, alt2 *spec.Estimate
	var priorP []spec.Estimate
	for i := range ep.Estimates {
		e := ep.Estimates[i].WithSyncedUnknowns()
		if e.Role == spec.RolePrimary {
			if e.Turn == 1 {
				priorP = append(priorP, e)
			} else if e.Turn == 2 {
				prim2 = &e
			}
		} else if e.Role == spec.RoleAlternate && e.Turn == 2 {
			alt2 = &e
		}
	}

	eqProof, err := router.ProveEmptySingletonEquivalence(r, router.TurnInput{
		EpisodeID:        ep.EpisodeID,
		Turn:             2,
		ControlMask:      spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true},
		ReviewMode:       spec.ReviewPrivate,
		Observations:     t2Obs,
		ObservationSlots: ep.ObservationSlots,
		Primary:          prim2,
		Alternate:        alt2,
		PriorPrimary:     priorP,
		Budgets:          spec.DefaultBudgets(),
	})
	if err != nil {
		t.Fatalf("ProveEmptySingletonEquivalence(default NewConfiguredRouter): %v", err)
	}
	for _, pair := range eqProof.Pairs {
		if !pair.IdenticalExecution || !pair.IdenticalResolved || !pair.IdenticalPass2 {
			t.Fatalf("default SwitchRegistry failed equivalence for %s: %+v", pair.MaskCode, pair)
		}
	}
}

func TestHistoricalArchiveReplayAndRouting(t *testing.T) {
	testdataDir := filepath.Join("..", "world", "historical", "testdata")
	rep, err := replay.ReplayHistoricalArchive(testdataDir, historical.StudyOriginal)
	if err != nil {
		t.Fatalf("ReplayHistoricalArchive: %v", err)
	}
	if rep.Verification.VerifiedFiles == 0 || rep.RoutedHistories != 5 {
		t.Fatalf("unexpected historical replay verification: files=%d histories=%d",
			rep.Verification.VerifiedFiles, rep.RoutedHistories)
	}
	if rep.StudyResults.Paired != rep.Reconstructed.Paired {
		t.Fatalf("historical reconstructed parity mismatch: direct=%+v reconstructed=%+v",
			rep.StudyResults.Paired, rep.Reconstructed.Paired)
	}
	if !spec.IsValidSHA256(rep.RoutedTurn.ExecutionDigest) {
		t.Fatalf("expected valid RoutedTurn ExecutionDigest, got %q", rep.RoutedTurn.ExecutionDigest)
	}
}

func TestSealedASTBlindingAndZeroGlobalMathRand(t *testing.T) {
	resilienceRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(resilienceRoot, "sealed")); err != nil {
		t.Fatalf("stat sealed dir: %v", err)
	}

	audit, err := replay.AuditASTAndRandom(resilienceRoot)
	if err != nil {
		t.Fatalf("AuditASTAndRandom: %v", err)
	}
	if len(audit.Violations) != 0 {
		t.Fatalf("expected 0 sealed AST blinding violations, got %d: %+v", len(audit.Violations), audit.Violations)
	}
	if len(audit.GlobalRandFiles) != 0 {
		t.Fatalf("expected 0 global math/rand imports across lab/resilience, found: %v", audit.GlobalRandFiles)
	}
}
