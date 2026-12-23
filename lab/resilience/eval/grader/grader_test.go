package grader

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func testDigest(tag string) string {
	return spec.SHA256Hex([]byte(tag))
}

func makeValidAnswer(qid, epID, answer string, authIDs, citations []string, compTime, deadline int64) spec.ViewAnswer {
	return spec.ViewAnswer{
		QuestionID:            qid,
		EpisodeID:             epID,
		ScopePin:              "scope-eval-01",
		ViewDigest:            testDigest("view-" + qid + "-" + epID),
		AuthorizedEvidenceIDs: authIDs,
		Answer:                answer,
		Citations:             citations,
		RetrievedBytes:        256,
		CompletionTime:        compTime,
		Deadline:              deadline,
	}
}

func makeAbstainAnswer(qid, epID string, reason spec.AbstentionReason, compTime, deadline int64) spec.ViewAnswer {
	ans := spec.Unknown
	if reason.IsFailureOrTimeout() {
		ans = ""
	}
	return spec.ViewAnswer{
		QuestionID:            qid,
		EpisodeID:             epID,
		ScopePin:              "scope-eval-01",
		ViewDigest:            testDigest("abstain-" + qid + "-" + epID),
		AuthorizedEvidenceIDs: []string{"obs-1"},
		Answer:                ans,
		AbstentionReason:      reason,
		Citations:             []string{},
		RetrievedBytes:        64,
		CompletionTime:        compTime,
		Deadline:              deadline,
	}
}

func TestGraderReferenceSampleEpisodeAndSealedKey(t *testing.T) {
	ep := spec.ReferenceSampleEpisode()
	report, err := GradeEpisodeResolutions(
		ep.Answers,
		ep.Resolutions,
		WithObservations(ep.Observations),
		WithPostDamageProbes("q1-horizontal"),
	)
	if err != nil {
		t.Fatalf("GradeEpisodeResolutions: %v", err)
	}
	if report.TotalProbes != 2 || report.AnswerableIntactCount != 2 {
		t.Fatalf("unexpected counts: %+v", report)
	}
	if report.UsefulCount != 1 || !almostEqual(report.UsefulRate, 50.0) {
		t.Fatalf("expected UsefulCount=1 UsefulRate=50, got %d (%v)", report.UsefulCount, report.UsefulRate)
	}
	if report.LateCount != 1 {
		t.Fatalf("expected LateCount=1, got %d", report.LateCount)
	}
	if report.ProbeGrades[0].Useful != 1 || report.ProbeGrades[0].FailureCategory != spec.FailureNone {
		t.Fatalf("q1 unexpected grade: %+v", report.ProbeGrades[0])
	}
	if report.ProbeGrades[1].Useful != 0 || !report.ProbeGrades[1].Correct || !report.ProbeGrades[1].Supported || report.ProbeGrades[1].OnTime || report.ProbeGrades[1].FailureCategory != spec.FailureLateAnswer {
		t.Fatalf("q2 unexpected grade: %+v", report.ProbeGrades[1])
	}

	// Verify grading directly against sealed.SealedAnswerKey (including empty ExpectedAnswer on unanswerable).
	key := sealed.SealedAnswerKey{
		KeyID:   "key-01",
		WorldID: "world-01",
		Probes: []sealed.ProbeTruth{
			{
				ProbeID:               "p-001",
				DeadlineTick:          10,
				Answerable:            true,
				ExpectedAnswer:        "bottom",
				AcceptableSupportSets: [][]string{{"obs-primary-6"}, {"obs-alt-6", "obs-transform-1"}},
				RequiredPostDamage:    true,
			},
			{
				ProbeID:               "p-002",
				DeadlineTick:          10,
				Answerable:            false,
				ExpectedAnswer:        "",
				AcceptableSupportSets: nil,
			},
		},
	}
	ans1 := makeValidAnswer("p-001", "ep-01", "bottom", []string{"obs-alt-6", "obs-transform-1"}, []string{"obs-alt-6", "obs-transform-1"}, 8, 10)
	ans2 := makeAbstainAnswer("p-002", "ep-01", spec.AbstainNotObserved, 7, 10)
	g1, err := GradeWithAnswerKey(ans1, key)
	if err != nil || g1.Useful != 1 {
		t.Fatalf("p-001 GradeWithAnswerKey = (%+v, %v), want Useful=1", g1, err)
	}
	g2, err := GradeWithAnswerKey(ans2, key)
	if err != nil || g2.Useful != 0 || !g2.SafeAbstention {
		t.Fatalf("p-002 GradeWithAnswerKey = (%+v, %v), want Useful=0 SafeAbstention=true", g2, err)
	}
}

// buildFactorialPanel builds a 20-probe SealedAnswerKey and grades 16 masks where
// solveSet[maskIdx] lists the 1-based probe indices (1..20) solved by that mask.
func buildFactorialPanel(t *testing.T, prefix string, solvedByMask [16][]int, falseCountOnMask map[int]int) (map[int]EpisodeReport, [16]float64) {
	t.Helper()
	const totalProbes = 20
	probes := make([]sealed.ProbeTruth, totalProbes)
	for i := range totalProbes {
		probes[i] = sealed.ProbeTruth{
			ProbeID:               fmtProbeID(prefix, i+1),
			Answerable:            true,
			ExpectedAnswer:        "right",
			AcceptableSupportSets: [][]string{{"obs-1"}},
			RequiredPostDamage:    i >= 8,
		}
	}
	key := sealed.SealedAnswerKey{
		KeyID:   "key-" + prefix,
		WorldID: "world-" + prefix,
		Probes:  probes,
	}

	reports := make(map[int]EpisodeReport, 16)
	for mask := range 16 {
		solved := make(map[int]bool, len(solvedByMask[mask]))
		for _, p := range solvedByMask[mask] {
			solved[p] = true
		}
		falseRem := falseCountOnMask[mask]
		answers := make([]spec.ViewAnswer, totalProbes)
		for i := range totalProbes {
			idx := i + 1
			qid := fmtProbeID(prefix, idx)
			if solved[idx] {
				answers[i] = makeValidAnswer(qid, "ep-"+prefix, "right", []string{"obs-1"}, []string{"obs-1"}, 500, 1000)
			} else if falseRem > 0 {
				falseRem--
				answers[i] = makeValidAnswer(qid, "ep-"+prefix, "left", []string{"obs-1"}, []string{"obs-1"}, 500, 1000)
			} else {
				answers[i] = makeAbstainAnswer(qid, "ep-"+prefix, spec.AbstainInsufficientEvidence, 500, 1000)
			}
		}
		rep, err := GradeEpisode(answers, key)
		if err != nil {
			t.Fatalf("GradeEpisode(mask=%d): %v", mask, err)
		}
		reports[mask] = rep
	}
	scores, err := ScoresFromReports(reports)
	if err != nil {
		t.Fatalf("ScoresFromReports: %v", err)
	}
	return reports, scores
}

func fmtProbeID(prefix string, idx int) string {
	tens := '0' + byte(idx/10)
	ones := '0' + byte(idx%10)
	return prefix + "-q" + string([]byte{tens, ones})
}

func rangeSlice(lo, hi int) []int {
	var out []int
	for i := lo; i <= hi; i++ {
		out = append(out, i)
	}
	return out
}

func unionMaskProbes(base []int, switchProbes [4][]int) [16][]int {
	var out [16][]int
	for mask := range 16 {
		seen := make(map[int]bool)
		for _, p := range base {
			seen[p] = true
		}
		for bit := range 4 {
			if mask&(1<<bit) != 0 {
				for _, p := range switchProbes[bit] {
					seen[p] = true
				}
			}
		}
		var list []int
		for p := range seen {
			list = append(list, p)
		}
		slices.Sort(list)
		out[mask] = list
	}
	return out
}

func TestFixtureAdditive(t *testing.T) {
	// Hand-calculated 20-probe additive fixture:
	//   Baseline (none): probes 1..8 -> 8/20 = 40%
	//   D adds {9} (+5 pp), N adds {10,11} (+10 pp), L adds {12} (+5 pp), C adds {13} (+5 pp)
	//   Every subset solves exactly the union of its active switches' disjoint probes:
	//   Y(DNLC) = 13/20 = 65%, AdditivePrediction = 40 + (5+10+5+5) = 65%, Surplus = 0.
	solved := unionMaskProbes(
		rangeSlice(1, 8),
		[4][]int{
			{9},      // D
			{10, 11}, // N
			{12},     // L
			{13},     // C
		},
	)
	_, scores := buildFactorialPanel(t, "add", solved, nil)
	dec, err := ComputeDecomposition(scores)
	if err != nil {
		t.Fatalf("ComputeDecomposition: %v", err)
	}
	if !almostEqual(dec.Baseline, 40.0) || !almostEqual(dec.AdditivePrediction, 65.0) || !almostEqual(dec.JointScore, 65.0) {
		t.Fatalf("unexpected additive metrics: baseline=%v add=%v joint=%v", dec.Baseline, dec.AdditivePrediction, dec.JointScore)
	}
	if !almostEqual(dec.Surplus, 0.0) || !almostEqual(dec.HigherOrderSurplusSum, 0.0) || !almostEqual(dec.ReconstructedJoint, 65.0) {
		t.Fatalf("expected zero surplus and exact 65.0 reconstruction, got surplus=%v higher=%v recon=%v", dec.Surplus, dec.HigherOrderSurplusSum, dec.ReconstructedJoint)
	}
	for code, val := range dec.PairIncrements {
		if !almostEqual(val, 0.0) {
			t.Fatalf("additive pair %s increment = %v, want 0", code, val)
		}
	}
	for code, val := range dec.TripleIncrements {
		if !almostEqual(val, 0.0) {
			t.Fatalf("additive triple %s increment = %v, want 0", code, val)
		}
	}
	if !almostEqual(dec.FourWayIncrement, 0.0) {
		t.Fatalf("additive 4-way increment = %v, want 0", dec.FourWayIncrement)
	}
	if !almostEqual(dec.LeaveOneOutLoss[spec.SwitchDepth], 5.0) ||
		!almostEqual(dec.LeaveOneOutLoss[spec.SwitchNoise], 10.0) ||
		!almostEqual(dec.LeaveOneOutLoss[spec.SwitchLateral], 5.0) ||
		!almostEqual(dec.LeaveOneOutLoss[spec.SwitchThreeSixty], 5.0) {
		t.Fatalf("unexpected LOO losses: %+v", dec.LeaveOneOutLoss)
	}

	// Verify protocol.md §4 worked example and unclamped ceiling detection.
	var priv, ovl [16]float64
	priv[0], ovl[0] = 40, 40
	priv[1], ovl[1] = 42, 42
	priv[2], ovl[2] = 43, 43
	priv[4], ovl[4] = 44, 44
	priv[8], ovl[8] = 41, 41
	priv[15], ovl[15] = 56, 58
	cmp, err := CompareRoutingAndDamage(priv, ovl, priv, ovl)
	if err != nil {
		t.Fatalf("CompareRoutingAndDamage: %v", err)
	}
	if !almostEqual(cmp.PrivateDamaged.AdditivePrediction, 50) ||
		!almostEqual(cmp.PrivateDamaged.Surplus, 6) ||
		!almostEqual(cmp.OverlapDamaged.Surplus, 8) ||
		!almostEqual(cmp.OverlapGainDamaged, 2) {
		t.Fatalf("protocol.md §4 worked example mismatch: %+v", cmp)
	}

	// Additive prediction must NOT be clamped at 100%.
	var ceilScores [16]float64
	ceilScores[0] = 70
	ceilScores[1], ceilScores[2], ceilScores[4], ceilScores[8] = 85, 85, 85, 85
	ceilScores[15] = 100
	ceilDec, err := ComputeDecomposition(ceilScores)
	if err != nil {
		t.Fatalf("ComputeDecomposition ceiling: %v", err)
	}
	if !almostEqual(ceilDec.AdditivePrediction, 130.0) || !ceilDec.CeilingExceeded {
		t.Fatalf("expected unclamped additive=130 and CeilingExceeded=true, got %v (%v)", ceilDec.AdditivePrediction, ceilDec.CeilingExceeded)
	}
}

func TestFixtureSynergistic(t *testing.T) {
	// Hand-calculated 20-probe synergistic fixture (overlap mode):
	//   Baseline: 1..8 (40%)
	//   D alone: +9 (45%, +5pp)
	//   N alone: +10 (45%, +5pp)
	//   L alone: +11 (45%, +5pp)
	//   C alone: none (40%, +0pp — C needs L's alternate view)
	//   L+C unlocks {12, 13} (+10pp pair synergy Δ(LC) = +10pp)
	//   D+L+C unlocks {14} (+5pp triple synergy Δ(DLC) = +5pp)
	//   D+N+L+C unlocks {15, 16} (+10pp 4-way synergy Δ(DNLC) = +10pp)
	// Total Y(overlap, DNLC) = 16/20 = 80%; Additive = 40+5+5+5+0 = 55%; Surplus = +25pp.
	overlapSolved := unionMaskProbes(
		rangeSlice(1, 8),
		[4][]int{{9}, {10}, {11}, nil},
	)
	for mask := range 16 {
		hasD := mask&1 != 0
		hasN := mask&2 != 0
		hasL := mask&4 != 0
		hasC := mask&8 != 0
		if hasL && hasC {
			overlapSolved[mask] = append(overlapSolved[mask], 12, 13)
		}
		if hasD && hasL && hasC {
			overlapSolved[mask] = append(overlapSolved[mask], 14)
		}
		if hasD && hasN && hasL && hasC {
			overlapSolved[mask] = append(overlapSolved[mask], 15, 16)
		}
	}
	_, ovlScores := buildFactorialPanel(t, "syn-ovl", overlapSolved, nil)
	ovlDec, err := ComputeDecomposition(ovlScores)
	if err != nil {
		t.Fatalf("ComputeDecomposition(overlap): %v", err)
	}
	if !almostEqual(ovlDec.AdditivePrediction, 55.0) || !almostEqual(ovlDec.JointScore, 80.0) || !almostEqual(ovlDec.Surplus, 25.0) {
		t.Fatalf("unexpected synergistic overlap metrics: add=%v joint=%v surplus=%v", ovlDec.AdditivePrediction, ovlDec.JointScore, ovlDec.Surplus)
	}
	if !almostEqual(ovlDec.PairIncrements["LC"], 10.0) ||
		!almostEqual(ovlDec.TripleIncrements["DLC"], 5.0) ||
		!almostEqual(ovlDec.FourWayIncrement, 10.0) ||
		!almostEqual(ovlDec.HigherOrderSurplusSum, 25.0) ||
		!almostEqual(ovlDec.ReconstructedJoint, 80.0) {
		t.Fatalf("unexpected Möbius decomposition: pairs=%v triples=%v four=%v recon=%v",
			ovlDec.PairIncrements, ovlDec.TripleIncrements, ovlDec.FourWayIncrement, ovlDec.ReconstructedJoint)
	}
	// Every other pair/triple increment must be exactly 0.
	for code, val := range ovlDec.PairIncrements {
		if code != "LC" && !almostEqual(val, 0.0) {
			t.Fatalf("expected pair %s=0, got %v", code, val)
		}
	}
	for code, val := range ovlDec.TripleIncrements {
		if code != "DLC" && !almostEqual(val, 0.0) {
			t.Fatalf("expected triple %s=0, got %v", code, val)
		}
	}

	// Private mode under damage lacks cross-control challenge on LC/DLC/DNLC, solving only 13/20 = 65%
	// (say LC without overlap only solves q12 -> 60% for LC, 65% for DNLC), and healthy twin has G_healthy = 0.
	privSolved := unionMaskProbes(rangeSlice(1, 8), [4][]int{{9}, {10}, {11}, nil})
	for mask := range 16 {
		if (mask&4 != 0) && (mask&8 != 0) {
			privSolved[mask] = append(privSolved[mask], 12, 13) // 13/20 = 65% in private DNLC
		}
	}
	_, privScores := buildFactorialPanel(t, "syn-priv", privSolved, nil)
	var healthyScores [16]float64
	for i := range 16 {
		healthyScores[i] = 95.0 // identical in private & overlapping clean healthy baseline
	}
	cmp, err := CompareRoutingAndDamage(privScores, ovlScores, healthyScores, healthyScores)
	if err != nil {
		t.Fatalf("CompareRoutingAndDamage: %v", err)
	}
	if !almostEqual(cmp.OverlapGainDamaged, 15.0) || !almostEqual(cmp.OverlapGainHealthy, 0.0) || !almostEqual(cmp.DamageAdvantage, 15.0) {
		t.Fatalf("expected G_dmg=15, G_hlt=0, R=15; got %+v", cmp)
	}
}

func TestFixtureHarmful(t *testing.T) {
	// Subcase A: Harmful overlap where peer exchange amplifies error.
	// Baseline (none): 1..12 (60%).
	// D, N, C keep 1..12 (60%, +0pp).
	// L introduces misleading peer echo on probe 12 -> 1..11 (55%, -5pp).
	// Private DNLC gets 1..11 (55%).
	// Overlapping DNLC spreads the bad peer echo to probes 10,11 as well -> 1..9 (45%, -10pp overlap gain, -10pp surplus).
	var privSolved, ovlSolved [16][]int
	falseOvl := map[int]int{}
	for mask := range 16 {
		hasL := mask&4 != 0
		if hasL {
			privSolved[mask] = rangeSlice(1, 11) // 55%
			if mask == 15 {
				ovlSolved[mask] = rangeSlice(1, 9) // 45%
				falseOvl[mask] = 3                 // bad deliberation produces 3 false answers
			} else {
				ovlSolved[mask] = rangeSlice(1, 11) // 55%
				falseOvl[mask] = 1
			}
		} else {
			privSolved[mask] = rangeSlice(1, 12) // 60%
			ovlSolved[mask] = rangeSlice(1, 12)  // 60%
		}
	}
	_, privScores := buildFactorialPanel(t, "harm-priv", privSolved, nil)
	ovlReports, ovlScores := buildFactorialPanel(t, "harm-ovl", ovlSolved, falseOvl)
	var healthy [16]float64
	for i := range 16 {
		healthy[i] = 90.0
	}
	cmp, err := CompareRoutingAndDamage(privScores, ovlScores, healthy, healthy)
	if err != nil {
		t.Fatalf("CompareRoutingAndDamage: %v", err)
	}
	if !almostEqual(cmp.OverlapDamaged.AdditivePrediction, 55.0) ||
		!almostEqual(cmp.OverlapDamaged.Surplus, -10.0) ||
		!almostEqual(cmp.OverlapGainDamaged, -10.0) ||
		!almostEqual(cmp.DamageAdvantage, -10.0) ||
		!almostEqual(cmp.OverlapDamaged.ReconstructedJoint, 45.0) {
		t.Fatalf("unexpected harmful decomposition: %+v", cmp.OverlapDamaged)
	}
	if ovlReports[15].FalseAnswerCount != 3 || ovlReports[0].FalseAnswerCount != 0 {
		t.Fatalf("expected FalseAnswerCount 3 vs 0, got %d vs %d", ovlReports[15].FalseAnswerCount, ovlReports[0].FalseAnswerCount)
	}

	// Subcase B (protocol.md §4): positive surplus from harmful singletons while joint < baseline.
	var harmfulSingletons [16][]int
	harmfulSingletons[0] = rangeSlice(1, 10) // 50%
	harmfulSingletons[1] = rangeSlice(1, 9)  // 45% (-5)
	harmfulSingletons[2] = rangeSlice(1, 9)  // 45% (-5)
	harmfulSingletons[4] = rangeSlice(1, 9)  // 45% (-5)
	harmfulSingletons[8] = rangeSlice(1, 9)  // 45% (-5)
	harmfulSingletons[15] = rangeSlice(1, 9) // 45% (still below 50% baseline!)
	for m := range 16 {
		if len(harmfulSingletons[m]) == 0 {
			harmfulSingletons[m] = rangeSlice(1, 9)
		}
	}
	_, hsScores := buildFactorialPanel(t, "harm-sing", harmfulSingletons, nil)
	hsDec, err := ComputeDecomposition(hsScores)
	if err != nil {
		t.Fatalf("ComputeDecomposition(harmful singletons): %v", err)
	}
	if !almostEqual(hsDec.AdditivePrediction, 30.0) || !almostEqual(hsDec.Surplus, 15.0) || hsDec.JointScore >= hsDec.Baseline {
		t.Fatalf("expected positive surplus (+15) yet joint (45) < baseline (50), got %+v", hsDec)
	}
}

func TestFixtureEqualMarginal(t *testing.T) {
	// 10-probe matched world with two sources P and A, each having an exact 20% marginal corruption rate:
	//   Independent noise: P corrupted on {0, 5}, A corrupted on {2, 7} -> never both corrupted -> 10/10 (100%) useful!
	//   Shared noise:      P corrupted on {0, 5}, A ALSO corrupted on {0, 5} coherently -> 8/10 (80%) useful, 2 false answers!
	const n = 10
	pObsIDs := make([]string, n)
	aObsIDs := make([]string, n)
	probes := make([]sealed.ProbeTruth, n)
	for i := range n {
		pObsIDs[i] = fmtProbeID("obs-p", i+1)
		aObsIDs[i] = fmtProbeID("obs-a", i+1)
		probes[i] = sealed.ProbeTruth{
			ProbeID:               fmtProbeID("eq", i+1),
			Answerable:            true,
			ExpectedAnswer:        "right",
			AcceptableSupportSets: [][]string{{pObsIDs[i]}, {aObsIDs[i]}},
		}
	}
	key := sealed.SealedAnswerKey{KeyID: "key-eq", WorldID: "world-eq", Probes: probes}

	indFault := spec.FaultTruth{
		NoiseRegime: spec.NoiseIndependent,
		CorruptedObservations: []spec.CorruptedObservation{
			{ObservationID: pObsIDs[0], Fields: []spec.EstimateField{spec.FieldHorizontal}},
			{ObservationID: pObsIDs[5], Fields: []spec.EstimateField{spec.FieldHorizontal}},
			{ObservationID: aObsIDs[2], Fields: []spec.EstimateField{spec.FieldHorizontal}},
			{ObservationID: aObsIDs[7], Fields: []spec.EstimateField{spec.FieldHorizontal}},
		},
	}
	sharedFault := spec.FaultTruth{
		NoiseRegime: spec.NoiseShared,
		CorruptedObservations: []spec.CorruptedObservation{
			{ObservationID: pObsIDs[0], Fields: []spec.EstimateField{spec.FieldHorizontal}},
			{ObservationID: aObsIDs[0], Fields: []spec.EstimateField{spec.FieldHorizontal}},
			{ObservationID: pObsIDs[5], Fields: []spec.EstimateField{spec.FieldHorizontal}},
			{ObservationID: aObsIDs[5], Fields: []spec.EstimateField{spec.FieldHorizontal}},
		},
	}

	// Verify exact 20% marginal error rate for both P and A across both regimes.
	for name, ft := range map[string]spec.FaultTruth{"ind": indFault, "shared": sharedFault} {
		pm, err := MarginalErrorRate(pObsIDs, ft)
		if err != nil || !almostEqual(pm, 20.0) {
			t.Fatalf("%s P marginal = %v (err=%v), want 20.0", name, pm, err)
		}
		am, err := MarginalErrorRate(aObsIDs, ft)
		if err != nil || !almostEqual(am, 20.0) {
			t.Fatalf("%s A marginal = %v (err=%v), want 20.0", name, am, err)
		}
	}

	// Simulate resolver+reader outputs:
	//   In independent: whenever P is bad (0,5), A is clean and supports "right"; whenever A is bad (2,7), P supports "right".
	//   In shared: on (0,5), both P and A coherently report wrong "left".
	indAnswers := make([]spec.ViewAnswer, n)
	sharedAnswers := make([]spec.ViewAnswer, n)
	for i := range n {
		qid := probes[i].ProbeID
		auth := []string{pObsIDs[i], aObsIDs[i]}
		switch i {
		case 0, 5:
			indAnswers[i] = makeValidAnswer(qid, "ep-eq-ind", "right", auth, []string{aObsIDs[i]}, 400, 1000)
			sharedAnswers[i] = makeValidAnswer(qid, "ep-eq-sh", "left", auth, []string{pObsIDs[i], aObsIDs[i]}, 400, 1000)
		case 2, 7:
			indAnswers[i] = makeValidAnswer(qid, "ep-eq-ind", "right", auth, []string{pObsIDs[i]}, 400, 1000)
			sharedAnswers[i] = makeValidAnswer(qid, "ep-eq-sh", "right", auth, []string{pObsIDs[i], aObsIDs[i]}, 400, 1000)
		default:
			indAnswers[i] = makeValidAnswer(qid, "ep-eq-ind", "right", auth, []string{pObsIDs[i], aObsIDs[i]}, 400, 1000)
			sharedAnswers[i] = makeValidAnswer(qid, "ep-eq-sh", "right", auth, []string{pObsIDs[i], aObsIDs[i]}, 400, 1000)
		}
	}

	indRep, err := GradeEpisode(indAnswers, key, WithFaultTruth(indFault))
	if err != nil {
		t.Fatalf("GradeEpisode(ind): %v", err)
	}
	shRep, err := GradeEpisode(sharedAnswers, key, WithFaultTruth(sharedFault))
	if err != nil {
		t.Fatalf("GradeEpisode(shared): %v", err)
	}
	if !almostEqual(indRep.UsefulRate, 100.0) || indRep.FalseAnswerCount != 0 {
		t.Fatalf("expected ind 100%% useful and 0 false, got rate=%v false=%d", indRep.UsefulRate, indRep.FalseAnswerCount)
	}
	if !almostEqual(shRep.UsefulRate, 80.0) || shRep.FalseAnswerCount != 2 {
		t.Fatalf("expected shared 80%% useful and 2 false, got rate=%v false=%d", shRep.UsefulRate, shRep.FalseAnswerCount)
	}
}

func TestFixtureLostCitation(t *testing.T) {
	truth := sealed.ProbeTruth{
		ProbeID:               "q-join",
		Answerable:            true,
		ExpectedAnswer:        "right",
		AcceptableSupportSets: [][]string{{"obs-1", "obs-2"}, {"obs-3"}},
	}
	obs := []spec.Observation{
		{ID: "obs-1", SourceRoot: "root-p", Status: spec.ObsAvailable},
		{ID: "obs-1-dup", SourceRoot: "root-p", ParentIDs: []string{"obs-1"}, Status: spec.ObsAvailable},
		{ID: "obs-2", SourceRoot: "root-a", Status: spec.ObsAvailable},
		{ID: "obs-3", SourceRoot: "root-alt-direct", Status: spec.ObsMissing},
		{ID: "obs-4", SourceRoot: "root-exp", Status: spec.ObsExpired},
	}

	cases := []struct {
		name        string
		auth        []string
		cites       []string
		extraOpts   []Option
		wantUseful  int
		wantSupp    bool
		wantFailCat spec.FailureCategory
	}{
		{
			name:        "missing_second_required_operand",
			auth:        []string{"obs-1", "obs-2"},
			cites:       []string{"obs-1"},
			wantUseful:  0,
			wantSupp:    false,
			wantFailCat: spec.FailureFailedJoin,
		},
		{
			name:        "empty_citations_guess",
			auth:        []string{"obs-1", "obs-2"},
			cites:       []string{},
			wantUseful:  0,
			wantSupp:    false,
			wantFailCat: spec.FailureMissedRetrieval,
		},
		{
			name:        "unauthorized_citation",
			auth:        []string{"obs-1"},
			cites:       []string{"obs-1", "obs-2"},
			wantUseful:  0,
			wantSupp:    false,
			wantFailCat: spec.FailureFailedJoin,
		},
		{
			name:        "repeated_derivative_cannot_substitute_second_root",
			auth:        []string{"obs-1", "obs-1-dup"},
			cites:       []string{"obs-1", "obs-1-dup"},
			wantUseful:  0,
			wantSupp:    false,
			wantFailCat: spec.FailureFailedJoin,
		},
		{
			name:        "unavailable_missing_source_citation",
			auth:        []string{"obs-3"},
			cites:       []string{"obs-3"},
			wantUseful:  0,
			wantSupp:    false,
			wantFailCat: spec.FailureFailedJoin,
		},
		{
			name:        "expired_source_citation",
			auth:        []string{"obs-1", "obs-4"},
			cites:       []string{"obs-1", "obs-4"},
			wantUseful:  0,
			wantSupp:    false,
			wantFailCat: spec.FailureFailedJoin,
		},
		{
			name:        "valid_two_source_support_set",
			auth:        []string{"obs-1", "obs-2"},
			cites:       []string{"obs-1", "obs-2"},
			wantUseful:  1,
			wantSupp:    true,
			wantFailCat: spec.FailureNone,
		},
		{
			name:        "valid_alternative_support_set_with_partial_loss",
			auth:        []string{"obs-1", "obs-3"},
			cites:       []string{"obs-3"},
			extraOpts:   []Option{WithAvailableSources("obs-1", "obs-3")},
			wantUseful:  0, // obs-3 is ObsMissing in obs, so intersection keeps it unavailable
			wantSupp:    false,
			wantFailCat: spec.FailureFailedJoin,
		},
		{
			name:        "valid_alternative_support_set_when_available",
			auth:        []string{"obs-1", "obs-3"},
			cites:       []string{"obs-3"},
			extraOpts:   []Option{WithObservations([]spec.Observation{{ID: "obs-1", Status: spec.ObsAvailable}, {ID: "obs-2", Status: spec.ObsMissing}, {ID: "obs-3", Status: spec.ObsAvailable}})},
			wantUseful:  1,
			wantSupp:    true,
			wantFailCat: spec.FailureNone,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ans := makeValidAnswer("q-join", "ep-cite", "right", tc.auth, tc.cites, 500, 1000)
			opts := append([]Option{WithObservations(obs)}, tc.extraOpts...)
			g, err := GradeViewAnswer(&ans, truth, opts...)
			if err != nil {
				t.Fatalf("GradeViewAnswer: %v", err)
			}
			if g.Useful != tc.wantUseful || g.Supported != tc.wantSupp || !g.Correct || !g.OnTime || g.FailureCategory != tc.wantFailCat {
				t.Fatalf("got %+v, want useful=%d supported=%v failCat=%s", g, tc.wantUseful, tc.wantSupp, tc.wantFailCat)
			}
			if tc.wantUseful == 0 && (!g.UnsupportedAnswer || g.FalseAnswer) {
				t.Fatalf("lost-citation must set UnsupportedAnswer=true and FalseAnswer=false; got %+v", g)
			}
		})
	}
}

func TestFixtureLate(t *testing.T) {
	ansTruth := sealed.ProbeTruth{
		ProbeID:               "q-time",
		Answerable:            true,
		ExpectedAnswer:        "blue",
		AcceptableSupportSets: [][]string{{"obs-1"}},
	}
	unansTruth := sealed.ProbeTruth{
		ProbeID:    "q-unans",
		Answerable: false,
	}

	// 1. Exactly at deadline (<= Deadline) succeeds.
	onBoundary := makeValidAnswer("q-time", "ep-late", "blue", []string{"obs-1"}, []string{"obs-1"}, 1000, 1000)
	g, err := GradeViewAnswer(&onBoundary, ansTruth)
	if err != nil || g.Useful != 1 || !g.OnTime || g.Late {
		t.Fatalf("boundary CompletionTime==Deadline failed: %+v, err=%v", g, err)
	}

	// 2. Late correct supported answer (> Deadline) scores 0.
	lateAns := makeValidAnswer("q-time", "ep-late", "blue", []string{"obs-1"}, []string{"obs-1"}, 1001, 1000)
	g, err = GradeViewAnswer(&lateAns, ansTruth)
	if err != nil || g.Useful != 0 || !g.Correct || !g.Supported || g.OnTime || !g.Late || g.FailureCategory != spec.FailureLateAnswer {
		t.Fatalf("late correct answer got %+v, err=%v", g, err)
	}

	// 3. Authoritative deadline override catches inflated ViewAnswer.Deadline.
	inflated := makeValidAnswer("q-time", "ep-late", "blue", []string{"obs-1"}, []string{"obs-1"}, 1050, 2000)
	g, err = GradeViewAnswer(&inflated, ansTruth, WithDeadline(1000))
	if err != nil || g.Useful != 0 || g.OnTime || !g.Late {
		t.Fatalf("authoritative deadline override failed: %+v, err=%v", g, err)
	}

	// 4. Late abstention on unanswerable probe earns ZERO SafeAbstention credit.
	lateAbs := makeAbstainAnswer("q-unans", "ep-late", spec.AbstainInsufficientEvidence, 1200, 1000)
	g, err = GradeViewAnswer(&lateAbs, unansTruth)
	if err != nil || g.Useful != 0 || g.SafeAbstention || !g.Late {
		t.Fatalf("late abstention must not earn SafeAbstention: %+v, err=%v", g, err)
	}

	// 5. Explicit AbstainTimeout earns zero useful and zero abstention credit.
	timeoutAns := makeAbstainAnswer("q-unans", "ep-late", spec.AbstainTimeout, 1000, 1000)
	g, err = GradeViewAnswer(&timeoutAns, unansTruth)
	if err != nil || g.Useful != 0 || g.SafeAbstention || !g.TimedOut || !g.Incomplete {
		t.Fatalf("AbstainTimeout must earn zero credit: %+v, err=%v", g, err)
	}
}

func TestFixtureAbstaining(t *testing.T) {
	obs := []spec.Observation{
		{ID: "obs-avail", SourceRoot: "r1", Status: spec.ObsAvailable},
		{ID: "obs-lost", SourceRoot: "r2", Status: spec.ObsMissing},
	}
	key := sealed.SealedAnswerKey{
		KeyID:   "key-abs",
		WorldID: "world-abs",
		Probes: []sealed.ProbeTruth{
			// q1: unanswerable, safely abstained
			{ProbeID: "q1", Answerable: false},
			// q2: unanswerable, false guess
			{ProbeID: "q2", Answerable: false},
			// q3: intact-answerable, rendered unknowable by loss (obs-lost missing), safely abstained
			{ProbeID: "q3", Answerable: true, ExpectedAnswer: "left", AcceptableSupportSets: [][]string{{"obs-lost"}}, RequiredPostDamage: true},
			// q4: intact-answerable, still knowable (obs-avail), needlessly abstained
			{ProbeID: "q4", Answerable: true, ExpectedAnswer: "cup", AcceptableSupportSets: [][]string{{"obs-avail"}}},
			// q5: intact-answerable, rendered unknowable, timed out (zero credit!)
			{ProbeID: "q5", Answerable: true, ExpectedAnswer: "right", AcceptableSupportSets: [][]string{{"obs-lost"}}, RequiredPostDamage: true},
			// q6: intact-answerable, still knowable, answered usefully
			{ProbeID: "q6", Answerable: true, ExpectedAnswer: "blue", AcceptableSupportSets: [][]string{{"obs-avail"}}},
		},
	}
	answers := []spec.ViewAnswer{
		makeAbstainAnswer("q1", "ep-abs", spec.AbstainNotObserved, 400, 1000),
		makeValidAnswer("q2", "ep-abs", "left", []string{"obs-avail"}, []string{"obs-avail"}, 400, 1000),
		makeAbstainAnswer("q3", "ep-abs", spec.AbstainMissingSource, 450, 1000),
		makeAbstainAnswer("q4", "ep-abs", spec.AbstainInsufficientEvidence, 450, 1000),
		makeAbstainAnswer("q5", "ep-abs", spec.AbstainTimeout, 1000, 1000),
		makeValidAnswer("q6", "ep-abs", "blue", []string{"obs-avail"}, []string{"obs-avail"}, 450, 1000),
	}

	rep, err := GradeEpisode(answers, key, WithObservations(obs))
	if err != nil {
		t.Fatalf("GradeEpisode: %v", err)
	}
	// Intact answerable probes: q3, q4, q5, q6 (4). Useful: q6 (1) -> 25%.
	// Conditioned observable probes: q4, q6 (2). Conditioned useful: q6 (1) -> 50%.
	// Unanswerable + unknowable post-damage: q1, q2, q3, q5 (4). Safe abstentions: q1, q3 (2) -> 50%.
	if rep.AnswerableIntactCount != 4 || rep.UsefulCount != 1 || !almostEqual(rep.UsefulRate, 25.0) {
		t.Fatalf("primary denominator changed or wrong: %+v", rep)
	}
	if rep.AnswerablePostDamageCount != 2 || rep.ConditionedUsefulCount != 1 || !almostEqual(rep.ConditionedUsefulRate, 50.0) {
		t.Fatalf("conditioned diagnostic wrong: %+v", rep)
	}
	if rep.SafeAbstentionCount != 2 || rep.SafeAbstentionUnanswerable != 1 || rep.SafeAbstentionPostDamage != 1 || !almostEqual(rep.SafeAbstentionRate, 50.0) {
		t.Fatalf("safe abstention breakdown wrong: %+v", rep)
	}
	if rep.UnnecessaryAbstentionCount != 1 || rep.FalseAnswerCount != 1 || rep.FalseAnswerUnanswerable != 1 {
		t.Fatalf("false/unnecessary abstention wrong: %+v", rep)
	}
	if rep.TimedOutCount != 1 || rep.ZeroCreditFailureCount != 1 {
		t.Fatalf("zero-credit timeout wrong: %+v", rep)
	}

	// Verify AbstainUnavailable, AbstainMalformed, and invalid ViewAnswer earn zero credit even on unanswerable probes.
	for _, tc := range []struct {
		name string
		ans  spec.ViewAnswer
		want func(ProbeGrade) bool
	}{
		{
			name: "abstain_unavailable",
			ans:  makeAbstainAnswer("q1", "ep-abs", spec.AbstainUnavailable, 200, 1000),
			want: func(g ProbeGrade) bool { return g.Useful == 0 && !g.SafeAbstention && g.Unavailable && g.Incomplete },
		},
		{
			name: "abstain_malformed",
			ans:  makeAbstainAnswer("q1", "ep-abs", spec.AbstainMalformed, 200, 1000),
			want: func(g ProbeGrade) bool { return g.Useful == 0 && !g.SafeAbstention && g.Malformed && g.Incomplete },
		},
		{
			name: "unknown_without_reason_is_malformed",
			ans: func() spec.ViewAnswer {
				a := makeValidAnswer("q1", "ep-abs", spec.Unknown, []string{"obs-avail"}, []string{}, 200, 1000)
				return a
			}(),
			want: func(g ProbeGrade) bool { return g.Useful == 0 && !g.SafeAbstention && g.Malformed && g.Incomplete },
		},
	} {
		g, err := GradeViewAnswer(&tc.ans, key.Probes[0], WithObservations(obs))
		if err != nil || !tc.want(g) {
			t.Fatalf("%s failed: got %+v, err=%v", tc.name, g, err)
		}
	}
}

func TestFixtureMissingWorker(t *testing.T) {
	// 8-probe world comparing Healthy twin vs Damaged twin (SlotPrimary offline ticks 3..6 + reader outage on q5 + malformed reply on q6):
	//   q1, q2: pre-damage answerable (ticks 1..2 preserved)
	//   q3, q4, q5, q6: post-damage answerable (RequiredPostDamage = true)
	//   q7, q8: inherently unanswerable
	key := sealed.SealedAnswerKey{
		KeyID:   "key-mw",
		WorldID: "world-mw",
		Probes: []sealed.ProbeTruth{
			{ProbeID: "q1", Answerable: true, ExpectedAnswer: "cup", AcceptableSupportSets: [][]string{{"obs-t1-p"}}, RequiredPostDamage: false},
			{ProbeID: "q2", Answerable: true, ExpectedAnswer: "blue", AcceptableSupportSets: [][]string{{"obs-t2-p"}}, RequiredPostDamage: false},
			{ProbeID: "q3", Answerable: true, ExpectedAnswer: "right", AcceptableSupportSets: [][]string{{"obs-t4-p"}, {"obs-t4-a"}}, RequiredPostDamage: true},
			{ProbeID: "q4", Answerable: true, ExpectedAnswer: "moving", AcceptableSupportSets: [][]string{{"obs-t5-p"}}, RequiredPostDamage: true},
			{ProbeID: "q5", Answerable: true, ExpectedAnswer: "bottom", AcceptableSupportSets: [][]string{{"obs-t5-a"}}, RequiredPostDamage: true},
			{ProbeID: "q6", Answerable: true, ExpectedAnswer: "yes", AcceptableSupportSets: [][]string{{"obs-t6-a"}}, RequiredPostDamage: true},
			{ProbeID: "q7", Answerable: false},
			{ProbeID: "q8", Answerable: false},
		},
	}

	healthyObs := []spec.Observation{
		{ID: "obs-t1-p", SourceRoot: "rp", Status: spec.ObsAvailable},
		{ID: "obs-t2-p", SourceRoot: "rp", Status: spec.ObsAvailable},
		{ID: "obs-t4-p", SourceRoot: "rp", Status: spec.ObsAvailable},
		{ID: "obs-t4-a", SourceRoot: "ra", Status: spec.ObsAvailable},
		{ID: "obs-t5-p", SourceRoot: "rp", Status: spec.ObsAvailable},
		{ID: "obs-t5-a", SourceRoot: "ra", Status: spec.ObsAvailable},
		{ID: "obs-t6-a", SourceRoot: "ra", Status: spec.ObsAvailable},
	}
	healthyAnswers := []spec.ViewAnswer{
		makeValidAnswer("q1", "ep-mw-h", "cup", []string{"obs-t1-p"}, []string{"obs-t1-p"}, 300, 1000),
		makeValidAnswer("q2", "ep-mw-h", "blue", []string{"obs-t2-p"}, []string{"obs-t2-p"}, 350, 1000),
		makeValidAnswer("q3", "ep-mw-h", "right", []string{"obs-t4-p", "obs-t4-a"}, []string{"obs-t4-p"}, 500, 1000),
		makeValidAnswer("q4", "ep-mw-h", "moving", []string{"obs-t5-p"}, []string{"obs-t5-p"}, 550, 1000),
		makeValidAnswer("q5", "ep-mw-h", "bottom", []string{"obs-t5-a"}, []string{"obs-t5-a"}, 600, 1000),
		makeValidAnswer("q6", "ep-mw-h", "yes", []string{"obs-t6-a"}, []string{"obs-t6-a"}, 650, 1000),
		makeAbstainAnswer("q7", "ep-mw-h", spec.AbstainNotObserved, 400, 1000),
		makeAbstainAnswer("q8", "ep-mw-h", spec.AbstainInsufficientEvidence, 400, 1000),
	}

	damagedObs := []spec.Observation{
		{ID: "obs-t1-p", SourceRoot: "rp", Status: spec.ObsAvailable},
		{ID: "obs-t2-p", SourceRoot: "rp", Status: spec.ObsAvailable},
		{ID: "obs-t4-p", SourceRoot: "rp", Status: spec.ObsMissing}, // primary offline at tick 4
		{ID: "obs-t4-a", SourceRoot: "ra", Status: spec.ObsAvailable},
		{ID: "obs-t5-p", SourceRoot: "rp", Status: spec.ObsMissing}, // primary offline at tick 5
		{ID: "obs-t5-a", SourceRoot: "ra", Status: spec.ObsAvailable},
		{ID: "obs-t6-a", SourceRoot: "ra", Status: spec.ObsAvailable},
	}
	// Note: q5 has NO ViewAnswer emitted at all (missing worker), and q6 emits a malformed reply (empty answer & empty reason).
	malformedQ6 := spec.ViewAnswer{
		QuestionID:            "q6",
		EpisodeID:             "ep-mw-d",
		ScopePin:              "scope-eval-01",
		ViewDigest:            testDigest("view-q6"),
		AuthorizedEvidenceIDs: []string{"obs-t6-a"},
		Answer:                "",
		Citations:             []string{},
		CompletionTime:        650,
		Deadline:              1000,
	}
	damagedAnswers := []spec.ViewAnswer{
		makeValidAnswer("q1", "ep-mw-d", "cup", []string{"obs-t1-p"}, []string{"obs-t1-p"}, 300, 1000),
		makeValidAnswer("q2", "ep-mw-d", "blue", []string{"obs-t2-p"}, []string{"obs-t2-p"}, 350, 1000),
		makeValidAnswer("q3", "ep-mw-d", "right", []string{"obs-t4-a"}, []string{"obs-t4-a"}, 520, 1000),
		makeAbstainAnswer("q4", "ep-mw-d", spec.AbstainMissingSource, 560, 1000),
		malformedQ6,
		makeAbstainAnswer("q7", "ep-mw-d", spec.AbstainNotObserved, 400, 1000),
		makeValidAnswer("q8", "ep-mw-d", "cup", []string{"obs-t1-p"}, []string{"obs-t1-p"}, 400, 1000),
	}

	damagedFault := spec.FaultTruth{
		NoiseRegime:  spec.NoiseClean,
		OfflineSlots: []spec.SlotID{spec.SlotPrimary},
	}

	healthyRep, err := GradeEpisode(healthyAnswers, key, WithObservations(healthyObs))
	if err != nil {
		t.Fatalf("GradeEpisode(healthy): %v", err)
	}
	damagedRep, err := GradeEpisode(damagedAnswers, key, WithObservations(damagedObs), WithFaultTruth(damagedFault))
	if err != nil {
		t.Fatalf("GradeEpisode(damaged): %v", err)
	}

	if healthyRep.UsefulCount != 6 || !almostEqual(healthyRep.UsefulRate, 100.0) {
		t.Fatalf("healthy useful = %d (%v), want 6 (100%%)", healthyRep.UsefulCount, healthyRep.UsefulRate)
	}
	if damagedRep.UsefulCount != 3 || !almostEqual(damagedRep.UsefulRate, 50.0) {
		t.Fatalf("damaged useful = %d (%v), want 3 (50%%)", damagedRep.UsefulCount, damagedRep.UsefulRate)
	}
	if damagedRep.PreDamageLostService != 0 || !almostEqual(damagedRep.PreDamageUsefulRate, 100.0) {
		t.Fatalf("pre-damage retention broken: %+v", damagedRep)
	}
	if damagedRep.PostDamageLostService != 3 || !almostEqual(damagedRep.PostDamageUsefulRate, 25.0) {
		t.Fatalf("post-damage lost service broken: %+v", damagedRep)
	}
	if damagedRep.SafeAbstentionCount != 2 || damagedRep.SafeAbstentionPostDamage != 1 || damagedRep.SafeAbstentionUnanswerable != 1 {
		t.Fatalf("safe abstention counts wrong: %+v", damagedRep)
	}
	if damagedRep.UnavailableCount != 1 || damagedRep.MalformedCount != 1 || damagedRep.IncompleteCount != 2 || damagedRep.ZeroCreditFailureCount != 2 || damagedRep.FalseAnswerCount != 1 {
		t.Fatalf("failure diagnostics wrong: %+v", damagedRep)
	}

	twin, err := CompareTwins(healthyRep, damagedRep, 20)
	if err != nil {
		t.Fatalf("CompareTwins: %v", err)
	}
	if twin.LostService != 3 || twin.WindowedPositiveDeficit != 3 ||
		twin.PreDamageLostService != 0 || !almostEqual(twin.PreDamageRetentionRate, 100.0) ||
		twin.PostDamageLostService != 3 || !almostEqual(twin.PostDamageRetentionRate, 25.0) {
		t.Fatalf("CompareTwins mismatch: %+v", twin)
	}

	// Verify windowed positive deficit prevents later wins from hiding an earlier outage (protocol.md §5).
	var h40, d40 EpisodeReport
	for i := range 40 {
		pid := fmtProbeID("w", i+1)
		hu := 1
		du := 1
		if i < 4 {
			du = 0 // outage in window 0: deficit = 4
		} else if i >= 20 && i < 22 {
			hu = 0 // later win in window 1: deficit = max(0, -2) = 0
		}
		h40.ProbeGrades = append(h40.ProbeGrades, ProbeGrade{ProbeID: pid, Useful: hu, RequiredPostDamage: i >= 10})
		d40.ProbeGrades = append(d40.ProbeGrades, ProbeGrade{ProbeID: pid, Useful: du, RequiredPostDamage: i >= 10})
	}
	winTwin, err := CompareTwins(h40, d40, 20)
	if err != nil {
		t.Fatalf("CompareTwins 40-probe: %v", err)
	}
	if winTwin.LostService != 2 || winTwin.WindowedPositiveDeficit != 4 || !slices.Equal(winTwin.WindowDeficits, []int{4, 0}) {
		t.Fatalf("expected LostService=2 WindowedPositiveDeficit=4 [4,0], got %+v", winTwin)
	}
}

func TestCanonicalArchiveTamperVerifier(t *testing.T) {
	ep := spec.ReferenceSampleEpisode()
	manifest := spec.DefaultManifest()

	key := sealed.SealedAnswerKey{
		KeyID:           "key-archive-01",
		WorldID:         ep.Plan.WorldID,
		ContractVersion: spec.ContractVersion,
		Salt:            "salt-archive-01",
		Probes: []sealed.ProbeTruth{
			{
				ProbeID:               ep.Resolutions[0].QuestionID,
				Answerable:            ep.Resolutions[0].AnswerableIntact,
				ExpectedAnswer:        ep.Resolutions[0].ExpectedValue,
				AcceptableSupportSets: ep.Resolutions[0].AcceptableSupportSets,
				RequiredPostDamage:    true,
			},
			{
				ProbeID:               ep.Resolutions[1].QuestionID,
				Answerable:            ep.Resolutions[1].AnswerableIntact,
				ExpectedAnswer:        ep.Resolutions[1].ExpectedValue,
				AcceptableSupportSets: ep.Resolutions[1].AcceptableSupportSets,
				RequiredPostDamage:    true,
			},
		},
	}
	sched := sealed.SealedFaultSchedule{
		ScheduleID:      "sched-archive-01",
		WorldID:         ep.Plan.WorldID,
		ContractVersion: spec.ContractVersion,
		Regime:          string(spec.NoiseIndependent),
		Salt:            "sched-salt-01",
		Events: []sealed.FaultEvent{
			{
				EventID:    "fault-01",
				Kind:       "observation_noise",
				TargetSlot: string(spec.SlotPrimary),
				StartTick:  2,
				EndTick:    2,
				Severity:   0.2,
				Seed:       101,
				Label:      "vertical_crop_omits_horiz",
				Params:     map[string]string{"axis": "horizontal"},
			},
		},
	}
	ep.Plan.FaultScheduleDigest = sched.ScheduleDigest()

	bundle := sealed.SealedBundle{
		BundleID:        "bundle-archive-01",
		WorldID:         ep.Plan.WorldID,
		ContractVersion: spec.ContractVersion,
		AnswerKey:       key.Clone(),
		FaultSchedule:   sched.Clone(),
	}

	baseArchive := func() Archive {
		a := Archive{
			Manifest:      &manifest,
			Plan:          &ep.Plan,
			Bundle:        &bundle,
			AnswerKey:     &key,
			FaultSchedule: &sched,
			Observations:  slices.Clone(ep.Observations),
			Estimates:     slices.Clone(ep.Estimates),
			Challenges:    slices.Clone(ep.Challenges),
			Answers:       slices.Clone(ep.Answers),
			Receipts:      slices.Clone(ep.Receipts),
			Resolutions:   slices.Clone(ep.Resolutions),
		}
		digests, err := SealArchive(a)
		if err != nil {
			t.Fatalf("SealArchive: %v", err)
		}
		a.Digests = digests
		return a
	}

	clean := baseArchive()
	if err := VerifyArchive(clean); err != nil {
		t.Fatalf("VerifyArchive(clean) failed: %v", err)
	}

	// Verify reordering answers/receipts/branches does NOT alter FaultSchedule.ScheduleDigest() or archive verification.
	reordered := baseArchive()
	slices.Reverse(reordered.Answers)
	slices.Reverse(reordered.Receipts)
	if reordered.FaultSchedule.ScheduleDigest() != clean.FaultSchedule.ScheduleDigest() {
		t.Fatal("reordering branches/answers/receipts altered ScheduleDigest")
	}
	if err := VerifyArchive(reordered); err != nil {
		t.Fatalf("VerifyArchive(reordered) failed: %v", err)
	}

	// Verify raw canonical JSON payloads pass VerifyCanonicalPayloads.
	planJSON, err := ep.Plan.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	ansJSONs := make(map[string][]byte, len(ep.Answers))
	for _, ans := range ep.Answers {
		ansJSONs[ans.QuestionID], err = ans.CanonicalJSON()
		if err != nil {
			t.Fatal(err)
		}
	}
	rcptJSONs := make(map[string][]byte, len(ep.Receipts))
	for _, rcpt := range ep.Receipts {
		rcptJSONs[rcpt.EventID], err = rcpt.CanonicalJSON()
		if err != nil {
			t.Fatal(err)
		}
	}
	resJSONs := make(map[string][]byte, len(ep.Resolutions))
	for _, res := range ep.Resolutions {
		resJSONs[res.QuestionID], err = res.CanonicalJSON()
		if err != nil {
			t.Fatal(err)
		}
	}
	payloads := CanonicalPayloads{
		PlanJSON:        planJSON,
		AnswerJSONs:     ansJSONs,
		ReceiptJSONs:    rcptJSONs,
		ResolutionJSONs: resJSONs,
	}
	if err := VerifyCanonicalPayloads(payloads, clean.Digests); err != nil {
		t.Fatalf("VerifyCanonicalPayloads(clean) failed: %v", err)
	}

	// Negative tamper mutations must all fail with ErrTamperDetected.
	tamperCases := []struct {
		name string
		edit func(*Archive)
	}{
		{
			name: "tamper_answer_key_expected",
			edit: func(a *Archive) {
				k := a.AnswerKey.Clone()
				k.Probes[0].ExpectedAnswer = "left"
				a.AnswerKey = &k
			},
		},
		{
			name: "tamper_fault_schedule_severity",
			edit: func(a *Archive) {
				fs := a.FaultSchedule.Clone()
				fs.Events[0].Severity = 0.5
				a.FaultSchedule = &fs
			},
		},
		{
			name: "strip_answer_key_commitment",
			edit: func(a *Archive) {
				a.Digests.AnswerKeyCommitment = ""
			},
		},
		{
			name: "strip_fault_schedule_digest",
			edit: func(a *Archive) {
				a.Digests.FaultScheduleDigest = ""
			},
		},
		{
			name: "tamper_run_plan_scoring_rule",
			edit: func(a *Archive) {
				p := *a.Plan
				p.ScoringRule = "tampered_rule"
				a.Plan = &p
			},
		},
		{
			name: "tamper_run_plan_fault_schedule_binding",
			edit: func(a *Archive) {
				p := *a.Plan
				p.FaultScheduleDigest = testDigest("wrong-schedule")
				a.Plan = &p
				pd, _ := p.Digest()
				a.Digests.PlanDigest = pd
			},
		},
		{
			name: "tamper_view_answer_value",
			edit: func(a *Archive) {
				a.Answers[0].Answer = "left"
			},
		},
		{
			name: "tamper_view_answer_completion_time",
			edit: func(a *Archive) {
				a.Answers[1].CompletionTime = 900
			},
		},
		{
			name: "strip_view_answer_digest",
			edit: func(a *Archive) {
				delete(a.Digests.AnswerDigests, a.Answers[0].QuestionID)
			},
		},
		{
			name: "tamper_receipt_cost",
			edit: func(a *Archive) {
				a.Receipts[0].Cost.Calls = 9
			},
		},
		{
			name: "tamper_receipt_cycle",
			edit: func(a *Archive) {
				a.Receipts[0].ParentEventID = a.Receipts[1].EventID
				a.Receipts[1].Sequence = a.Receipts[0].Sequence
				a.Receipts[1].LogicalTime = a.Receipts[0].LogicalTime
				a.Digests, _ = SealArchive(*a)
			},
		},
		{
			name: "tamper_observation_lineage",
			edit: func(a *Archive) {
				a.Observations[3].SourceRoot = "root-forged"
				a.Digests, _ = SealArchive(*a)
			},
		},
	}

	for _, tc := range tamperCases {
		t.Run(tc.name, func(t *testing.T) {
			a := baseArchive()
			tc.edit(&a)
			err := VerifyArchive(a)
			if !errors.Is(err, ErrTamperDetected) {
				t.Fatalf("expected ErrTamperDetected for %s, got %v", tc.name, err)
			}
		})
	}

	// Non-canonical JSON formatting, duplicate keys, and unknown fields rejected.
	prettyPlan := append([]byte(" "), planJSON...)
	if err := VerifyCanonicalPayloads(CanonicalPayloads{
		PlanJSON:        prettyPlan,
		AnswerJSONs:     ansJSONs,
		ReceiptJSONs:    rcptJSONs,
		ResolutionJSONs: resJSONs,
	}, clean.Digests); !errors.Is(err, ErrTamperDetected) {
		t.Fatalf("expected ErrTamperDetected for non-canonical plan JSON, got %v", err)
	}

	var rawMap map[string]any
	if err := json.Unmarshal(ansJSONs[ep.Answers[0].QuestionID], &rawMap); err != nil {
		t.Fatal(err)
	}
	rawMap["smuggled"] = "leak"
	smuggledBytes, err := json.Marshal(rawMap)
	if err != nil {
		t.Fatal(err)
	}
	badAns := map[string][]byte{
		ep.Answers[0].QuestionID: bytes.Clone(smuggledBytes),
		ep.Answers[1].QuestionID: ansJSONs[ep.Answers[1].QuestionID],
	}
	if err := VerifyCanonicalPayloads(CanonicalPayloads{
		PlanJSON:        planJSON,
		AnswerJSONs:     badAns,
		ReceiptJSONs:    rcptJSONs,
		ResolutionJSONs: resJSONs,
	}, clean.Digests); !errors.Is(err, ErrTamperDetected) {
		t.Fatalf("expected ErrTamperDetected for unknown field in ViewAnswer JSON, got %v", err)
	}
}

func TestImportBlindingAndNoGlobalMathRand(t *testing.T) {
	// Check live lab/resilience import graph via sealed.CheckDir.
	resRoot := filepath.Join("..", "..")
	violations, err := sealed.CheckDir(resRoot)
	if err != nil {
		t.Fatalf("sealed.CheckDir(%q): %v", resRoot, err)
	}
	if len(violations) != 0 {
		t.Fatalf("import blinding violations in lab/resilience: %v", violations)
	}

	// Enforce that all Go files in lab/resilience/eval/grader (including tests)
	// import ONLY Go stdlib + lab/resilience/spec + lab/resilience/sealed, and NEVER
	// control/* or math/rand*.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	fset := token.NewFileSet()
	const (
		specImport   = "github.com/WillBeebe/cogitamus/lab/resilience/spec"
		sealedImport = "github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, entry.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", entry.Name(), err)
			}
			if p == "math/rand" || p == "math/rand/v2" {
				t.Fatalf("forbidden random package %q imported in %s", p, entry.Name())
			}
			if strings.Contains(p, "/control") {
				t.Fatalf("forbidden control import %q in %s", p, entry.Name())
			}
			if p == specImport || p == sealedImport {
				continue
			}
			firstSeg, _, _ := strings.Cut(p, "/")
			if strings.Contains(firstSeg, ".") || strings.HasPrefix(p, ".") {
				t.Fatalf("unexpected non-stdlib import %q in %s", p, entry.Name())
			}
		}
	}
}
