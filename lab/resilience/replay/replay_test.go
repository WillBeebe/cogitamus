package replay_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/noise"
	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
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
	if panelRep.Routing.Overlap.Scores[0b1111] > 100.0 || panelRep.Routing.Private.Scores[0b1111] > 100.0 ||
		panelRep.Bootstrap.PointDamaged.Overlap.Scores[0b1111] > 100.0 ||
		math.Abs(panelRep.Decomposition.JointScore-panelRep.Routing.Overlap.Scores[0b1111]) > 1e-9 ||
		math.Abs(panelRep.Routing.Overlap.Scores[0b1111]-panelRep.Bootstrap.PointDamaged.Overlap.Scores[0b1111]) > 1e-9 ||
		math.Abs(panelRep.Routing.OverlapGain-panelRep.Bootstrap.PointDamaged.OverlapGain) > 1e-9 ||
		panelRep.Bootstrap.PointDamageAdvantage == nil ||
		math.Abs(panelRep.DamageComp.DamageAdvantage-panelRep.Bootstrap.PointDamageAdvantage.DamageAdvantage) > 1e-9 ||
		panelRep.HealthyReport.PostDamageAnswerableCount == 0 ||
		panelRep.DamagedReport.PostDamageAnswerableCount == 0 {
		t.Fatalf("panel aggregation or post-damage attribution mismatch: decomp=%v routing=%v boot=%+v damagedPost=%d",
			panelRep.Decomposition.JointScore, panelRep.Routing.Overlap.Scores[0b1111],
			panelRep.Bootstrap.PointDamaged, panelRep.DamagedReport.PostDamageAnswerableCount)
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
	if rep.RoutedTurn.Resolution.Resolved.Object != "mug" ||
		rep.RoutedTurn.Resolution.Resolved.Color != "red" ||
		rep.RoutedTurn.Resolution.Resolved.Horizontal != "left" ||
		rep.RoutedTurn.Resolution.Resolved.Action != "still" {
		t.Fatalf("expected historical turn 1 to route qwen/luna estimates (mug/red/left/still), got %+v",
			rep.RoutedTurn.Resolution.Resolved)
	}
}

func TestEpisodeFromSynthWorldOfflineSchedulePreservesHealthyPrefixAndControlOutages(t *testing.T) {
	gw, err := synth.GenerateWorld(spec.SplitDevelopment, 2)
	if err != nil {
		t.Fatalf("GenerateWorld: %v", err)
	}
	epHealthy, err := replay.EpisodeFromSynthWorld(gw.Public, nil)
	if err != nil {
		t.Fatalf("EpisodeFromSynthWorld(healthy): %v", err)
	}
	cfg := faults.ConfigFromRunPlan(gw.Public.Plan, spec.NoiseClean, []spec.SlotID{spec.SlotPrimary, spec.SlotDepth})
	inj, err := faults.InjectObservations(cfg, gw.Public.Observations, epHealthy.ObservationSlots)
	if err != nil {
		t.Fatalf("InjectObservations: %v", err)
	}
	epDamaged, err := replay.EpisodeFromSynthWorld(gw.Public, &inj)
	if err != nil {
		t.Fatalf("EpisodeFromSynthWorld(damaged): %v", err)
	}

	// Turns 1-2 must remain online for both SlotPrimary and SlotDepth; outage begins at Turn 3.
	if epDamaged.OfflineSchedule.IsOffline(spec.SlotPrimary, 1) || epDamaged.OfflineSchedule.IsOffline(spec.SlotPrimary, 2) {
		t.Fatalf("healthy turns 1-2 must not be marked offline for SlotPrimary: %+v", epDamaged.OfflineSchedule)
	}
	if !epDamaged.OfflineSchedule.IsOffline(spec.SlotPrimary, 3) || !epDamaged.OfflineSchedule.IsOffline(spec.SlotPrimary, 6) {
		t.Fatalf("turns 3-6 must be marked offline for SlotPrimary: %+v", epDamaged.OfflineSchedule)
	}
	if epDamaged.OfflineSchedule.IsOffline(spec.SlotDepth, 1) || epDamaged.OfflineSchedule.IsOffline(spec.SlotDepth, 2) {
		t.Fatalf("healthy turns 1-2 must not be marked offline for SlotDepth: %+v", epDamaged.OfflineSchedule)
	}
	if !epDamaged.OfflineSchedule.IsOffline(spec.SlotDepth, 3) {
		t.Fatalf("turn 3+ must be marked offline for SlotDepth: %+v", epDamaged.OfflineSchedule)
	}

	conds, _ := router.EnumerateLogicalConditions()
	var dnlcOver router.LogicalCondition
	for _, c := range conds {
		if c.MaskCode == "DNLC" && c.ReviewMode == spec.ReviewOverlapping {
			dnlcOver = c
			break
		}
	}
	br, err := replay.RunCondition(epDamaged, dnlcOver, gw.Truth.Resolutions, replay.WithPeerDiagnosisForMissingFields(true))
	if err != nil {
		t.Fatalf("RunCondition: %v", err)
	}
	if len(br.Execution.Turns) != 6 {
		t.Fatalf("expected 6 turns, got %d", len(br.Execution.Turns))
	}
	for _, tr := range br.Execution.Turns[:2] {
		if tr.Resolution.Resolved.Color == spec.Unknown {
			t.Fatalf("turn %d healthy Primary estimate was suppressed: %+v", tr.Turn, tr.Resolution.Resolved)
		}
		for _, r := range tr.Roster {
			if (r.Slot == spec.SlotPrimary || r.Slot == spec.SlotDepth) && !r.Online {
				t.Fatalf("turn %d slot %s unexpectedly offline: %+v", tr.Turn, r.Slot, r)
			}
		}
	}
	for _, tr := range br.Execution.Turns[2:] {
		hasP, hasD := false, false
		for _, s := range tr.SuppressedSlots {
			if s == spec.SlotPrimary {
				hasP = true
			}
			if s == spec.SlotDepth {
				hasD = true
			}
		}
		if !hasP || !hasD {
			t.Fatalf("turn %d expected SlotPrimary and SlotDepth suppressed, got %v", tr.Turn, tr.SuppressedSlots)
		}
	}
}

func TestSynthProbesMultiTurnAndBooleanJoins(t *testing.T) {
	conds, _ := router.EnumerateLogicalConditions()
	var dnlcOver router.LogicalCondition
	for _, c := range conds {
		if c.MaskCode == "DNLC" && c.ReviewMode == spec.ReviewOverlapping {
			dnlcOver = c
			break
		}
	}

	for _, split := range []spec.WorldSplit{spec.SplitDevelopment, spec.SplitPractice, spec.SplitReplication} {
		gw, err := synth.GenerateWorld(split, 0)
		if err != nil {
			t.Fatalf("GenerateWorld(%s): %v", split, err)
		}
		ep, err := replay.EpisodeFromSynthWorld(gw.Public, nil)
		if err != nil {
			t.Fatalf("EpisodeFromSynthWorld(%s): %v", split, err)
		}
		br, err := replay.RunCondition(ep, dnlcOver, gw.Truth.Resolutions, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			t.Fatalf("RunCondition(%s): %v", split, err)
		}
		if br.GradeReport == nil {
			t.Fatalf("expected non-nil GradeReport for %s", split)
		}
		if br.GradeReport.UsefulCount != 8 || br.GradeReport.UsefulRate != 100.0 {
			t.Fatalf("%s healthy synth probes useful=%d/8 rate=%.2f (grades=%+v)",
				split, br.GradeReport.UsefulCount, br.GradeReport.UsefulRate, br.GradeReport.ProbeGrades)
		}
		if br.GradeReport.SafeAbstentionCount != 2 || br.GradeReport.FalseAnswerCount != 0 {
			t.Fatalf("%s expected 2 safe abstentions and 0 false answers, got safe=%d false=%d",
				split, br.GradeReport.SafeAbstentionCount, br.GradeReport.FalseAnswerCount)
		}
	}

	// Verify damaged synth panel with normal worlds preserves pre-damage answers and scores in [0,100].
	w0, err := synth.GenerateWorld(spec.SplitDevelopment, 1)
	if err != nil {
		t.Fatal(err)
	}
	w1, err := synth.GenerateWorld(spec.SplitDevelopment, 2)
	if err != nil {
		t.Fatal(err)
	}
	panel, err := replay.EvaluateSynthPanel(
		[]synth.GeneratedWorld{w0, w1},
		spec.NoiseIndependent,
		[]spec.SlotID{spec.SlotPrimary},
		replay.WithPeerDiagnosisForMissingFields(true),
	)
	if err != nil {
		t.Fatalf("EvaluateSynthPanel(normal): %v", err)
	}
	if panel.HealthyReport.UsefulCount != 8 || panel.HealthyReport.UsefulRate != 100.0 {
		t.Fatalf("expected healthy UsefulCount=8 (100%%), got %d (%.2f%%)",
			panel.HealthyReport.UsefulCount, panel.HealthyReport.UsefulRate)
	}
	if panel.DamagedReport.UsefulRate > 100.0 || math.Abs(panel.Decomposition.JointScore-panel.DamagedReport.UsefulRate) > 1e-9 {
		t.Fatalf("unexpected damaged panel score scale: rate=%v decomp=%v",
			panel.DamagedReport.UsefulRate, panel.Decomposition.JointScore)
	}
	if panel.DamagedReport.UsefulCount == 0 || panel.DamagedReport.SafeAbstentionCount < 2 {
		t.Fatalf("expected damaged run to retain early answers and abstain safely, got useful=%d safeAbstain=%d",
			panel.DamagedReport.UsefulCount, panel.DamagedReport.SafeAbstentionCount)
	}
}

func TestNoiseConfigIndividualFieldDefaulting(t *testing.T) {
	// Zero MaxTurnSpan must NOT discard custom MaxFlickerMs or Fields.
	r, err := replay.NewConfiguredRouter(replay.WithNoiseConfig(noise.Config{
		MaxFlickerMs: 150,
		Fields:       []spec.EstimateField{spec.FieldColor},
	}))
	if err != nil {
		t.Fatalf("NewConfiguredRouter: %v", err)
	}

	buildEpisode := func(epID string, times [3]int64) router.EpisodeInput {
		obs := make([]spec.Observation, 3)
		ests := make([]spec.Estimate, 3)
		slots := make(map[string]spec.SlotID, 3)
		colors := [3]string{"blue", "red", "blue"}
		for i := 0; i < 3; i++ {
			turn := i + 1
			obsID := "obs-" + epID + "-" + string(rune('1'+i))
			obs[i] = spec.Observation{
				ID:               obsID,
				SourceRoot:       "root-" + epID,
				ParentIDs:        []string{},
				TransformLineage: []string{"raw_capture"},
				EpisodeID:        epID,
				Turn:             turn,
				AcquisitionTime:  times[i],
				ExpiryTime:       5000,
				CoordinateFrame:  "main_camera",
				FrameHashes:      []string{spec.SHA256Hex([]byte(obsID))},
				Dependencies:     spec.DependencyLabels{Device: "cam-1", Service: "svc-1"},
				Status:           spec.ObsAvailable,
			}
			slots[obsID] = spec.SlotPrimary
			ests[i] = spec.Estimate{
				RevisionID: "est-" + obsID,
				EpisodeID:  epID,
				Turn:       turn,
				Subject:    "cup",
				EventTime:  times[i],
				Role:       spec.RolePrimary,
				Object:     "cup",
				Color:      colors[i],
				Horizontal: "left",
				Vertical:   "bottom",
				Action:     "still",
				SourceRefs: []string{obsID},
				Status:     spec.StatusTentative,
			}.WithSyncedUnknowns()
		}
		return router.EpisodeInput{
			EpisodeID:        epID,
			ControlMask:      spec.ControlMask{Noise: true},
			ReviewMode:       spec.ReviewPrivate,
			ObservationSlots: slots,
			Observations:     obs,
			Estimates:        ests,
			Budgets:          spec.DefaultBudgets(),
		}
	}

	// Span = 200ms (> MaxFlickerMs=150ms, <= DefaultMaxFlickerMs=2000ms): must NOT emit flicker repair.
	wideRes, err := r.RouteEpisode(buildEpisode("ep-nc-wide", [3]int64{100, 200, 300}))
	if err != nil {
		t.Fatalf("RouteEpisode(wide): %v", err)
	}
	for _, tr := range wideRes.Turns {
		for _, ch := range tr.Pass1Challenges {
			if ch.ReasonCode == spec.ReasonFlickerRepair {
				t.Fatalf("MaxFlickerMs=150 was overwritten by DefaultConfig; unexpected flicker repair at 200ms span: %+v", ch)
			}
		}
	}

	// Span = 100ms (<= MaxFlickerMs=150ms): MUST emit flicker repair on FieldColor.
	tightRes, err := r.RouteEpisode(buildEpisode("ep-nc-tight", [3]int64{100, 150, 200}))
	if err != nil {
		t.Fatalf("RouteEpisode(tight): %v", err)
	}
	foundColorFlicker := false
	for _, tr := range tightRes.Turns {
		for _, ch := range tr.Pass1Challenges {
			if ch.ReasonCode == spec.ReasonFlickerRepair && ch.TargetField == spec.FieldColor {
				foundColorFlicker = true
			}
		}
	}
	if !foundColorFlicker {
		t.Fatal("expected ReasonFlickerRepair on FieldColor for 100ms span <= MaxFlickerMs=150ms")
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

func TestMidEpisodePrimaryOutageAlternateNoiseRepair(t *testing.T) {
	epID := "ep-mid-outage-alt-noise"
	var obs []spec.Observation
	var ests []spec.Estimate
	slots := make(map[string]spec.SlotID)
	altHoriz := []string{"left", "left", "left", "right", "left"}
	for turn := 1; turn <= 5; turn++ {
		pObs := spec.Observation{
			ID:               fmt.Sprintf("obs-mo-p%d", turn),
			SourceRoot:       "root-mo-p",
			ParentIDs:        []string{},
			TransformLineage: []string{"raw_capture"},
			EpisodeID:        epID,
			Turn:             turn,
			AcquisitionTime:  int64(turn) * 100,
			ExpiryTime:       5000,
			CoordinateFrame:  string(fari.FrameMainCamera),
			FrameHashes:      []string{spec.SHA256Hex([]byte(fmt.Sprintf("mop%d", turn)))},
			Dependencies:     spec.DependencyLabels{Device: "cam-p", Service: "svc-p"},
			Status:           spec.ObsAvailable,
		}
		aObs := spec.Observation{
			ID:               fmt.Sprintf("obs-mo-a%d", turn),
			SourceRoot:       "root-mo-a",
			ParentIDs:        []string{},
			TransformLineage: []string{"raw_capture"},
			EpisodeID:        epID,
			Turn:             turn,
			AcquisitionTime:  int64(turn)*100 + 5,
			ExpiryTime:       5000,
			CoordinateFrame:  string(fari.FrameMainCamera),
			FrameHashes:      []string{spec.SHA256Hex([]byte(fmt.Sprintf("moa%d", turn)))},
			Dependencies:     spec.DependencyLabels{Device: "cam-a", Service: "svc-a"},
			Status:           spec.ObsAvailable,
		}
		obs = append(obs, pObs, aObs)
		slots[pObs.ID] = spec.SlotPrimary
		slots[aObs.ID] = spec.SlotAlternate
		ests = append(ests,
			spec.Estimate{
				RevisionID: fmt.Sprintf("est-mo-p%d", turn),
				EpisodeID:  epID,
				Turn:       turn,
				Subject:    "cup",
				EventTime:  int64(turn) * 100,
				Role:       spec.RolePrimary,
				Object:     "cup",
				Color:      "blue",
				Horizontal: "left",
				Vertical:   "bottom",
				Action:     "still",
				SourceRefs: []string{pObs.ID},
				Status:     spec.StatusTentative,
			}.WithSyncedUnknowns(),
			spec.Estimate{
				RevisionID: fmt.Sprintf("est-mo-a%d", turn),
				EpisodeID:  epID,
				Turn:       turn,
				Subject:    "cup",
				EventTime:  int64(turn)*100 + 5,
				Role:       spec.RoleAlternate,
				Object:     "cup",
				Color:      "blue",
				Horizontal: altHoriz[turn-1],
				Vertical:   "bottom",
				Action:     "still",
				SourceRefs: []string{aObs.ID},
				Status:     spec.StatusTentative,
			}.WithSyncedUnknowns(),
		)
	}
	sched, err := router.NewOfflineScheduleFromSlots(3, spec.SlotPrimary)
	if err != nil {
		t.Fatal(err)
	}
	r, err := replay.NewConfiguredRouter(replay.WithEvaluationTime(450))
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.RouteEpisode(router.EpisodeInput{
		EpisodeID:        epID,
		ControlMask:      spec.ControlMask{Noise: true},
		ReviewMode:       spec.ReviewPrivate,
		OfflineSchedule:  sched,
		ObservationSlots: slots,
		Observations:     obs,
		Estimates:        ests,
		Budgets:          spec.DefaultBudgets(),
	})
	if err != nil {
		t.Fatalf("RouteEpisode: %v", err)
	}
	t4 := res.Turns[3]
	foundRepair := false
	for _, ch := range t4.Pass2Challenges {
		if ch.SourceCheck == spec.SwitchNoise && ch.ReasonCode == spec.ReasonFlickerRepair && ch.ProposedValue == "left" {
			foundRepair = true
		}
	}
	if !foundRepair {
		t.Fatalf("expected Noise ReasonFlickerRepair on Alternate at turn 4 after Primary offline at turn 3, got %+v", t4.Pass2Challenges)
	}
	if t4.Resolution.Resolved.Horizontal != "left" {
		t.Fatalf("turn 4 resolved horizontal = %q, want %q after mid-episode Primary outage", t4.Resolution.Resolved.Horizontal, "left")
	}
}

func TestLateralCheckPrivateModeRespectsChallengeIsolation(t *testing.T) {
	epID := "ep-lat-priv-isolation"
	obsP := spec.Observation{
		ID:               "obs-iso-p1",
		SourceRoot:       "root-iso-p",
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        epID,
		Turn:             1,
		AcquisitionTime:  100,
		ExpiryTime:       2000,
		CoordinateFrame:  string(fari.FrameMainCamera),
		FrameHashes:      []string{spec.SHA256Hex([]byte("isop1"))},
		Dependencies:     spec.DependencyLabels{Device: "cam-p", Service: "svc-p"},
		Status:           spec.ObsAvailable,
	}
	obsA := spec.Observation{
		ID:               "obs-iso-a1",
		SourceRoot:       "root-iso-a",
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture", "mirror_horizontal"},
		EpisodeID:        epID,
		Turn:             1,
		AcquisitionTime:  105,
		ExpiryTime:       2000,
		CoordinateFrame:  string(fari.FrameMirroredHorizontal),
		FrameHashes:      []string{spec.SHA256Hex([]byte("isoa1"))},
		Dependencies:     spec.DependencyLabels{Device: "cam-a", Service: "svc-a"},
		Status:           spec.ObsAvailable,
	}
	prim := spec.Estimate{
		RevisionID: "est-iso-p1",
		EpisodeID:  epID,
		Turn:       1,
		Subject:    "cup",
		EventTime:  100,
		Role:       spec.RolePrimary,
		Object:     "cup",
		Color:      "red",
		Horizontal: "left",
		Vertical:   "bottom",
		Action:     "still",
		SourceRefs: []string{obsP.ID},
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()
	alt := spec.Estimate{
		RevisionID: "est-iso-a1",
		EpisodeID:  epID,
		Turn:       1,
		Subject:    "cup",
		EventTime:  105,
		Role:       spec.RoleAlternate,
		Object:     "cup",
		Color:      "red",
		Horizontal: "right",
		Vertical:   "bottom",
		Action:     "still",
		SourceRefs: []string{obsA.ID},
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()

	r, err := replay.NewConfiguredRouter(
		replay.WithControlMask(spec.ControlMask{Lateral: true, ThreeSixty: true}),
		replay.WithEvaluationTime(150),
	)
	if err != nil {
		t.Fatal(err)
	}
	privRes, err := r.RouteTurn(router.TurnInput{
		EpisodeID:        epID,
		Turn:             1,
		ControlMask:      spec.ControlMask{Lateral: true, ThreeSixty: true},
		ReviewMode:       spec.ReviewPrivate,
		Observations:     []spec.Observation{obsP, obsA},
		ObservationSlots: map[string]spec.SlotID{obsP.ID: spec.SlotPrimary, obsA.ID: spec.SlotAlternate},
		Primary:          &prim,
		Alternate:        &alt,
		Budgets:          spec.DefaultBudgets(),
	})
	if err != nil {
		t.Fatalf("RouteTurn(ReviewPrivate): %v", err)
	}
	for _, ch := range privRes.Pass2Challenges {
		if ch.SourceCheck == spec.SwitchLateral && ch.ReasonCode == spec.ReasonCorroboration && ch.TargetField == spec.FieldHorizontal {
			t.Fatalf("Lateral check leaked ThreeSixty alignment in ReviewPrivate without peer C challenge: %+v", ch)
		}
	}
}

func TestLateralCheckOverlappingReceivesNonMirroredReferentShiftFromC(t *testing.T) {
	epID := "ep-lat-c-refshift"
	obsP1 := spec.Observation{
		ID:               "obs-rs-p1",
		SourceRoot:       "root-rs-p",
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        epID,
		Turn:             1,
		AcquisitionTime:  100,
		ExpiryTime:       2000,
		CoordinateFrame:  string(fari.FrameMainCamera),
		FrameHashes:      []string{spec.SHA256Hex([]byte("rsp1"))},
		Dependencies:     spec.DependencyLabels{Device: "cam-p", Service: "svc-p"},
		Status:           spec.ObsAvailable,
	}
	obsP2 := spec.Observation{
		ID:               "obs-rs-p2",
		SourceRoot:       "root-rs-p",
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        epID,
		Turn:             2,
		AcquisitionTime:  200,
		ExpiryTime:       2000,
		CoordinateFrame:  string(fari.FrameMainCamera),
		FrameHashes:      []string{spec.SHA256Hex([]byte("rsp2"))},
		Dependencies:     spec.DependencyLabels{Device: "cam-p", Service: "svc-p"},
		Status:           spec.ObsAvailable,
	}
	obsA2 := spec.Observation{
		ID:               "obs-rs-a2",
		SourceRoot:       "root-rs-a",
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        epID,
		Turn:             2,
		AcquisitionTime:  205,
		ExpiryTime:       2000,
		CoordinateFrame:  string(fari.FrameMainCamera),
		FrameHashes:      []string{spec.SHA256Hex([]byte("rsa2"))},
		Dependencies:     spec.DependencyLabels{Device: "cam-a", Service: "svc-a"},
		Status:           spec.ObsAvailable,
	}
	priorPrim1 := spec.Estimate{
		RevisionID: "est-rs-p1",
		EpisodeID:  epID,
		Turn:       1,
		Subject:    "mug",
		EventTime:  100,
		Role:       spec.RolePrimary,
		Object:     "mug",
		Color:      "red",
		Horizontal: "left",
		Vertical:   "bottom",
		Action:     "still",
		SourceRefs: []string{obsP1.ID},
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()
	prim2 := spec.Estimate{
		RevisionID: "est-rs-p2",
		EpisodeID:  epID,
		Turn:       2,
		Subject:    "cup",
		EventTime:  200,
		Role:       spec.RolePrimary,
		Object:     "cup",
		Color:      "red",
		Horizontal: "left",
		Vertical:   "bottom",
		Action:     "still",
		SourceRefs: []string{obsP2.ID},
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()
	alt2 := spec.Estimate{
		RevisionID: "est-rs-a2",
		EpisodeID:  epID,
		Turn:       2,
		Subject:    "cup",
		EventTime:  205,
		Role:       spec.RoleAlternate,
		Object:     "cup",
		Color:      "red",
		Horizontal: "left",
		Vertical:   "bottom",
		Action:     "still",
		SourceRefs: []string{obsA2.ID},
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()

	mask := spec.ControlMask{Lateral: true, ThreeSixty: true}
	edges := []spec.ChallengeEdge{
		{From: spec.SwitchThreeSixty, To: spec.SwitchLateral},
		{From: spec.SwitchLateral, To: spec.SwitchThreeSixty},
	}
	r, err := replay.NewConfiguredRouter(
		replay.WithControlMask(mask),
		replay.WithChallengeEdges(edges...),
		replay.WithEvaluationTime(250),
	)
	if err != nil {
		t.Fatal(err)
	}
	obs := []spec.Observation{obsP1, obsP2, obsA2}
	slots := map[string]spec.SlotID{
		obsP1.ID: spec.SlotPrimary,
		obsP2.ID: spec.SlotPrimary,
		obsA2.ID: spec.SlotAlternate,
	}

	overRes, err := r.RouteTurn(router.TurnInput{
		EpisodeID:        epID,
		Turn:             2,
		ControlMask:      mask,
		ReviewMode:       spec.ReviewOverlapping,
		ChallengeEdges:   edges,
		Observations:     obs,
		ObservationSlots: slots,
		Primary:          &prim2,
		Alternate:        &alt2,
		PriorPrimary:     []spec.Estimate{priorPrim1},
		Budgets:          spec.DefaultBudgets(),
	})
	if err != nil {
		t.Fatalf("RouteTurn(ReviewOverlapping): %v", err)
	}

	// Verify Pass-1 C emitted ReasonReferentShift (FieldObject) without ReasonMirroredFrame.
	var refShiftID string
	for _, ch := range overRes.Pass1Challenges {
		if ch.SourceCheck == spec.SwitchThreeSixty && ch.ReasonCode == spec.ReasonMirroredFrame {
			t.Fatalf("unexpected ReasonMirroredFrame on FrameMainCamera observations: %+v", ch)
		}
		if ch.SourceCheck == spec.SwitchThreeSixty && ch.ReasonCode == spec.ReasonReferentShift && ch.TargetField == spec.FieldObject {
			refShiftID = ch.ChallengeID
		}
	}
	if refShiftID == "" {
		t.Fatalf("expected Pass-1 Switch C ReasonReferentShift on FieldObject, got %+v", overRes.Pass1Challenges)
	}
	if !slices.Contains(overRes.DeliveredByRecipient[spec.SwitchLateral], refShiftID) {
		t.Fatalf("expected C->L delivery of %q, got delivered=%v", refShiftID, overRes.DeliveredByRecipient[spec.SwitchLateral])
	}
	for _, ch := range overRes.Pass2Challenges {
		if ch.SourceCheck == spec.SwitchLateral && ch.ReasonCode == spec.ReasonCorroboration && ch.TargetField == spec.FieldObject {
			t.Fatalf("expected Pass-2 Lateral to suppress FieldObject ReasonCorroboration after C ReasonReferentShift, got %+v", ch)
		}
	}

	// Contrast with ReviewPrivate: C->L is disabled, so Pass-2 Lateral still corroborates FieldObject.
	privRes, err := r.RouteTurn(router.TurnInput{
		EpisodeID:        epID,
		Turn:             2,
		ControlMask:      mask,
		ReviewMode:       spec.ReviewPrivate,
		Observations:     obs,
		ObservationSlots: slots,
		Primary:          &prim2,
		Alternate:        &alt2,
		PriorPrimary:     []spec.Estimate{priorPrim1},
		Budgets:          spec.DefaultBudgets(),
	})
	if err != nil {
		t.Fatalf("RouteTurn(ReviewPrivate): %v", err)
	}
	foundPrivCorrob := false
	for _, ch := range privRes.Pass2Challenges {
		if ch.SourceCheck == spec.SwitchLateral && ch.ReasonCode == spec.ReasonCorroboration && ch.TargetField == spec.FieldObject {
			foundPrivCorrob = true
		}
	}
	if !foundPrivCorrob {
		t.Fatalf("expected Pass-2 Lateral FieldObject ReasonCorroboration in ReviewPrivate without C->L edge, got %+v", privRes.Pass2Challenges)
	}
}
