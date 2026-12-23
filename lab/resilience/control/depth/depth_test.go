package depth_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/depth"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func baseObs(id, root string, parents, transforms []string, frame string) spec.Observation {
	return spec.Observation{
		ID:               id,
		SourceRoot:       root,
		ParentIDs:        parents,
		TransformLineage: transforms,
		EpisodeID:        "ep-depth-test-01",
		Turn:             1,
		AcquisitionTime:  100,
		ExpiryTime:       5000,
		CoordinateFrame:  frame,
		FrameHashes:      []string{spec.SHA256Hex([]byte(id))},
		Dependencies: spec.DependencyLabels{
			Device:      "cam-main-sim",
			Prompt:      "prompt-t1",
			ModelFamily: "qwen3-vl",
			Service:     "local-vision",
		},
		Status: spec.ObsAvailable,
	}
}

func baseEstimate(revID string, refs ...string) spec.Estimate {
	return spec.Estimate{
		RevisionID: revID,
		EpisodeID:  "ep-depth-test-01",
		Turn:       1,
		Subject:    "cup",
		EventTime:  200,
		Role:       spec.RolePrimary,
		Object:     "cup",
		Color:      "blue",
		Horizontal: "left",
		Vertical:   "bottom",
		Action:     "moving",
		SourceRefs: refs,
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()
}

func findFieldTrace(t *testing.T, res depth.Result, field spec.EstimateField) depth.FieldTrace {
	t.Helper()
	for _, ft := range res.Fields {
		if ft.Field == field {
			return ft
		}
	}
	t.Fatalf("missing FieldTrace for %s", field)
	return depth.FieldTrace{}
}

func findObsTrace(t *testing.T, res depth.Result, id string) depth.ObservationTrace {
	t.Helper()
	for _, ot := range res.Observations {
		if ot.ID == id {
			return ot
		}
	}
	t.Fatalf("missing ObservationTrace for %s", id)
	return depth.ObservationTrace{}
}

func findChallenge(res depth.Result, field spec.EstimateField) (spec.Challenge, bool) {
	for _, ch := range res.Challenges {
		if ch.TargetField == field {
			return ch, true
		}
	}
	return spec.Challenge{}, false
}

func TestValidDepthChainsAndSampleEpisode(t *testing.T) {
	// 1. Multi-hop transitive chain: est -> obs3 -> obs2 -> obs1 -> root-cam-main.
	obs1 := baseObs("obs-1", "root-cam-main", nil, []string{"raw_capture"}, "main_camera")
	obs2 := baseObs("obs-2", "root-cam-main", []string{"obs-1"}, []string{"crop_roi"}, "main_camera")
	obs2.AcquisitionTime = 120
	obs3 := baseObs("obs-3", "root-cam-main", []string{"obs-2"}, []string{"copy_record"}, "main_camera")
	obs3.AcquisitionTime = 140
	est := baseEstimate("est-chain", "obs-3")

	res, err := depth.Evaluate(depth.Input{
		Estimate:     est,
		Observations: []spec.Observation{obs3, obs1, obs2}, // intentionally unsorted
	})
	if err != nil {
		t.Fatalf("Evaluate valid chain: %v", err)
	}
	if !res.ValidLineage || res.DistinctRoots != 1 || !slices.Equal(res.Roots, []string{"root-cam-main"}) {
		t.Fatalf("unexpected root summary: valid=%v distinct=%d roots=%v", res.ValidLineage, res.DistinctRoots, res.Roots)
	}
	if len(res.Fields) != 5 {
		t.Fatalf("expected 5 FieldTraces, got %d", len(res.Fields))
	}
	for _, ft := range res.Fields {
		if ft.ReasonCode != spec.ReasonCorroboratedDepth || !ft.Supported {
			t.Fatalf("field %s expected ReasonCorroboratedDepth+Supported, got %+v", ft.Field, ft)
		}
		if !slices.Equal(ft.TransformChain, []string{"raw_capture", "crop_roi", "copy_record"}) {
			t.Fatalf("field %s TransformChain = %v", ft.Field, ft.TransformChain)
		}
	}
	if len(res.Challenges) != spec.DefaultBudgets().MaxChallengesPerCheck || !res.BoundedByBudget || res.CandidateChallenges != 5 {
		t.Fatalf("unexpected bounding: emitted=%d candidate=%d bounded=%v", len(res.Challenges), res.CandidateChallenges, res.BoundedByBudget)
	}
	for _, ch := range res.Challenges {
		if err := ch.Validate(); err != nil {
			t.Fatalf("emitted challenge invalid: %v", err)
		}
		if ch.ReasonCode != spec.ReasonCorroboratedDepth || ch.SourceCheck != spec.SwitchDepth {
			t.Fatalf("unexpected challenge %+v", ch)
		}
	}
	ot3 := findObsTrace(t, res, "obs-3")
	if ot3.Depth != 3 || ot3.EffectiveStatus != spec.ObsAvailable {
		t.Fatalf("obs-3 depth=%d status=%s, want 3/available", ot3.Depth, ot3.EffectiveStatus)
	}

	// 2. Derived duplicate observation deduplicates to 1 root.
	ep := spec.ReferenceSampleEpisode()
	estDup := ep.Estimates[0]
	estDup.Horizontal = "left"
	estDup = estDup.WithSyncedUnknowns()
	estDup.SourceRefs = []string{"obs-t2-main", "obs-t2-dup"}
	resDup, err := depth.Evaluate(depth.Input{
		Estimate:     estDup,
		Observations: ep.Observations,
	})
	if err != nil {
		t.Fatalf("Evaluate duplicate root: %v", err)
	}
	if !resDup.ValidLineage || resDup.DistinctRoots != 1 || !slices.Equal(resDup.Roots, []string{"root-cam-main"}) {
		t.Fatalf("duplicate copy must deduplicate to [root-cam-main], got valid=%v roots=%v", resDup.ValidLineage, resDup.Roots)
	}

	// 3. ReferenceSampleEpisode Pass 1 (missing horizontal) and Pass 2 (C repair verified by D).
	resPass1, err := depth.Evaluate(depth.Input{
		Plan:         &ep.Plan,
		Estimate:     ep.Estimates[0], // est-t2-primary with Horizontal == Unknown
		Observations: ep.Observations,
	})
	if err != nil {
		t.Fatalf("Evaluate sample Pass 1: %v", err)
	}
	hChal, ok := findChallenge(resPass1, spec.FieldHorizontal)
	if !ok || hChal.ReasonCode != spec.ReasonMissingDependency {
		t.Fatalf("expected ReasonMissingDependency for missing horizontal, got (%+v, %v)", hChal, ok)
	}
	if !slices.Equal(hChal.SupportingRefs, []string{"obs-t2-main"}) || len(hChal.ConflictingRefs) != 0 {
		t.Fatalf("unexpected refs on missing horiz challenge: %+v", hChal)
	}

	resPass2, err := depth.Evaluate(depth.Input{
		Plan:           &ep.Plan,
		Pass:           2,
		Estimate:       ep.Estimates[0],
		Observations:   ep.Observations,
		PeerChallenges: ep.Challenges, // includes chal-c-valid-repair proposing "right" from obs-t2-alt
	})
	if err != nil {
		t.Fatalf("Evaluate sample Pass 2: %v", err)
	}
	hPass2 := findFieldTrace(t, resPass2, spec.FieldHorizontal)
	if hPass2.ReasonCode != spec.ReasonCorroboratedDepth || !hPass2.Supported || hPass2.ProposedValue != "right" {
		t.Fatalf("Pass 2 horizontal expected corroborated right, got %+v", hPass2)
	}
	if !slices.Equal(hPass2.Roots, []string{"root-cam-alt"}) {
		t.Fatalf("Pass 2 horizontal roots = %v, want [root-cam-alt]", hPass2.Roots)
	}
}

func TestDiamondDAG(t *testing.T) {
	// Single-root diamond DAG: D -> {B, C} -> A -> root-diam.
	diamA := baseObs("diam-a", "root-diam", nil, []string{"raw_capture"}, "main_camera")
	diamB := baseObs("diam-b", "root-diam", []string{"diam-a"}, []string{"crop_h"}, "main_camera")
	diamC := baseObs("diam-c", "root-diam", []string{"diam-a"}, []string{"crop_v"}, "main_camera")
	diamD := baseObs("diam-d", "root-diam", []string{"diam-b", "diam-c"}, []string{"fuse"}, "main_camera")
	est := baseEstimate("est-diam", "diam-d")

	res, err := depth.Evaluate(depth.Input{
		Estimate:     est,
		Observations: []spec.Observation{diamD, diamC, diamB, diamA},
	})
	if err != nil {
		t.Fatalf("Evaluate diamond DAG: %v", err)
	}
	if !res.ValidLineage || res.DistinctRoots != 1 || !slices.Equal(res.Roots, []string{"root-diam"}) {
		t.Fatalf("diamond DAG failed: valid=%v distinct=%d roots=%v", res.ValidLineage, res.DistinctRoots, res.Roots)
	}
	otD := findObsTrace(t, res, "diam-d")
	if otD.Depth != 3 || !otD.LineageValid || len(otD.CyclePath) != 0 {
		t.Fatalf("diam-d unexpected trace: %+v", otD)
	}

	// Multi-root diamond join: M -> {L1(root-1), L2(root-2)}.
	l1 := baseObs("leaf-1", "root-1", nil, []string{"raw_capture"}, "main_camera")
	l2 := baseObs("leaf-2", "root-2", nil, []string{"raw_capture"}, "main_camera")
	join := baseObs("join-12", "root-1", []string{"leaf-1", "leaf-2"}, []string{"merge"}, "main_camera")
	resMulti, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-multi", "join-12"),
		Observations: []spec.Observation{l1, l2, join},
	})
	if err != nil {
		t.Fatalf("Evaluate multi-root join: %v", err)
	}
	if !resMulti.ValidLineage || resMulti.DistinctRoots != 2 || !slices.Equal(resMulti.Roots, []string{"root-1", "root-2"}) {
		t.Fatalf("multi-root join got valid=%v roots=%v", resMulti.ValidLineage, resMulti.Roots)
	}

	// Diamond DAG with one expired branch propagates ObsExpired.
	diamCExpired := diamC
	diamCExpired.Status = spec.ObsExpired
	resExpBranch, err := depth.Evaluate(depth.Input{
		Estimate:     est,
		Observations: []spec.Observation{diamA, diamB, diamCExpired, diamD},
	})
	if err != nil {
		t.Fatalf("Evaluate expired diamond branch: %v", err)
	}
	if resExpBranch.ValidLineage {
		t.Fatal("diamond with expired branch must not have ValidLineage=true")
	}
	ch, ok := findChallenge(resExpBranch, spec.FieldHorizontal)
	if !ok || ch.ReasonCode != spec.ReasonStaleReference {
		t.Fatalf("expected ReasonStaleReference on expired diamond branch, got (%+v, %v)", ch, ok)
	}
}

func TestCycles(t *testing.T) {
	// 1. Self-cycle.
	self := baseObs("obs-self", "root-1", []string{"obs-self"}, []string{"copy_record"}, "main_camera")
	resSelf, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-self", "obs-self"),
		Observations: []spec.Observation{self},
	})
	if err != nil {
		t.Fatalf("Evaluate self cycle: %v", err)
	}
	if resSelf.ValidLineage || resSelf.DistinctRoots != 0 {
		t.Fatalf("self cycle must have ValidLineage=false and 0 roots, got valid=%v roots=%d", resSelf.ValidLineage, resSelf.DistinctRoots)
	}
	chSelf, ok := findChallenge(resSelf, spec.FieldHorizontal)
	if !ok || chSelf.ReasonCode != spec.ReasonLineageBreak {
		t.Fatalf("expected ReasonLineageBreak for self cycle, got (%+v, %v)", chSelf, ok)
	}
	if !slices.Equal(chSelf.ConflictingRefs, []string{"obs-self"}) {
		t.Fatalf("expected conflicting_refs=[obs-self], got %v", chSelf.ConflictingRefs)
	}

	// 2. 3-node cycle reachable through a valid leaf: leaf -> c -> b -> a -> c.
	obsA := baseObs("cyc-a", "root-1", []string{"cyc-c"}, []string{"derive"}, "main_camera")
	obsB := baseObs("cyc-b", "root-1", []string{"cyc-a"}, []string{"derive"}, "main_camera")
	obsC := baseObs("cyc-c", "root-1", []string{"cyc-b"}, []string{"derive"}, "main_camera")
	leaf := baseObs("cyc-leaf", "root-1", []string{"cyc-c"}, []string{"copy_record"}, "main_camera")
	res3, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-cyc3", "cyc-leaf"),
		Observations: []spec.Observation{obsA, obsB, obsC, leaf},
	})
	if err != nil {
		t.Fatalf("Evaluate 3-node cycle: %v", err)
	}
	if res3.ValidLineage {
		t.Fatal("3-node cycle must set ValidLineage=false")
	}
	ch3, ok := findChallenge(res3, spec.FieldHorizontal)
	if !ok || ch3.ReasonCode != spec.ReasonLineageBreak {
		t.Fatalf("expected ReasonLineageBreak on 3-node cycle, got (%+v, %v)", ch3, ok)
	}
	otLeaf := findObsTrace(t, res3, "cyc-leaf")
	if otLeaf.LineageValid || len(otLeaf.CyclePath) == 0 {
		t.Fatalf("expected non-empty CyclePath on cyc-leaf, got %+v", otLeaf)
	}
}

func TestMissingObservationsParentsAndLineageBreaks(t *testing.T) {
	// 1. Direct SourceRef has Status == ObsMissing.
	obsMissing := baseObs("obs-miss", "root-1", nil, []string{"raw_capture"}, "main_camera")
	obsMissing.Status = spec.ObsMissing
	obsMissing.FrameHashes = nil
	resMiss, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-miss", "obs-miss"),
		Observations: []spec.Observation{obsMissing},
	})
	if err != nil {
		t.Fatalf("Evaluate ObsMissing: %v", err)
	}
	chMiss, ok := findChallenge(resMiss, spec.FieldHorizontal)
	if !ok || chMiss.ReasonCode != spec.ReasonMissingDependency {
		t.Fatalf("ObsMissing direct ref expected ReasonMissingDependency, got (%+v, %v)", chMiss, ok)
	}
	otMiss := findObsTrace(t, resMiss, "obs-miss")
	if otMiss.Status != spec.ObsMissing || otMiss.EffectiveStatus != spec.ObsMissing {
		t.Fatalf("expected ObsMissing status in trace, got %+v", otMiss)
	}

	// 2. Direct SourceRef absent from Observations.
	resAbsent, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-absent", "obs-does-not-exist"),
		Observations: nil,
	})
	if err != nil {
		t.Fatalf("Evaluate absent ref: %v", err)
	}
	chAbs, ok := findChallenge(resAbsent, spec.FieldHorizontal)
	if !ok || chAbs.ReasonCode != spec.ReasonMissingDependency {
		t.Fatalf("absent direct ref expected ReasonMissingDependency, got (%+v, %v)", chAbs, ok)
	}
	if findObsTrace(t, resAbsent, "obs-does-not-exist").Present {
		t.Fatal("expected Present=false for absent ref")
	}

	// 3. Empty SourceRefs.
	estEmptyRefs := baseEstimate("est-empty-refs")
	resEmpty, err := depth.Evaluate(depth.Input{Estimate: estEmptyRefs})
	if err != nil {
		t.Fatalf("Evaluate empty SourceRefs: %v", err)
	}
	chEmpty, ok := findChallenge(resEmpty, spec.FieldHorizontal)
	if !ok || chEmpty.ReasonCode != spec.ReasonMissingDependency {
		t.Fatalf("empty SourceRefs expected ReasonMissingDependency, got (%+v, %v)", chEmpty, ok)
	}

	// 4. Missing parent observation (obs-child -> missing-parent) => ReasonLineageBreak.
	orphan := baseObs("obs-orphan", "root-1", []string{"missing-parent"}, []string{"copy_record"}, "main_camera")
	resOrphan, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-orphan", "obs-orphan"),
		Observations: []spec.Observation{orphan},
	})
	if err != nil {
		t.Fatalf("Evaluate missing parent: %v", err)
	}
	chOrphan, ok := findChallenge(resOrphan, spec.FieldHorizontal)
	if !ok || chOrphan.ReasonCode != spec.ReasonLineageBreak {
		t.Fatalf("missing parent expected ReasonLineageBreak, got (%+v, %v)", chOrphan, ok)
	}
	ftOrphan := findFieldTrace(t, resOrphan, spec.FieldHorizontal)
	if !slices.Equal(ftOrphan.MissingRefs, []string{"missing-parent"}) {
		t.Fatalf("expected MissingRefs=[missing-parent], got %v", ftOrphan.MissingRefs)
	}

	// 5. Parent exists with Status == ObsMissing => ReasonLineageBreak.
	parentMiss := baseObs("obs-parent-miss", "root-1", nil, []string{"raw_capture"}, "main_camera")
	parentMiss.Status = spec.ObsMissing
	childOfMiss := baseObs("obs-child-miss", "root-1", []string{"obs-parent-miss"}, []string{"copy_record"}, "main_camera")
	resParentMiss, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-parent-miss", "obs-child-miss"),
		Observations: []spec.Observation{parentMiss, childOfMiss},
	})
	if err != nil {
		t.Fatalf("Evaluate parent ObsMissing: %v", err)
	}
	chPM, ok := findChallenge(resParentMiss, spec.FieldHorizontal)
	if !ok || chPM.ReasonCode != spec.ReasonLineageBreak {
		t.Fatalf("parent ObsMissing expected ReasonLineageBreak, got (%+v, %v)", chPM, ok)
	}

	// 6. Forged root mismatch (ErrRootMismatch) => ReasonLineageBreak.
	rootObs := baseObs("obs-root", "root-cam-main", nil, []string{"raw_capture"}, "main_camera")
	forged := baseObs("obs-forged", "root-cam-forged", []string{"obs-root"}, []string{"copy_record"}, "main_camera")
	resForged, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-forged", "obs-forged"),
		Observations: []spec.Observation{rootObs, forged},
	})
	if err != nil {
		t.Fatalf("Evaluate forged root: %v", err)
	}
	chForged, ok := findChallenge(resForged, spec.FieldHorizontal)
	if !ok || chForged.ReasonCode != spec.ReasonLineageBreak {
		t.Fatalf("forged root expected ReasonLineageBreak, got (%+v, %v)", chForged, ok)
	}

	// 7. Empty TransformLineage => ReasonLineageBreak.
	noTransform := baseObs("obs-notrans", "root-cam-main", nil, nil, "main_camera")
	resNoTrans, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-notrans", "obs-notrans"),
		Observations: []spec.Observation{noTransform},
	})
	if err != nil {
		t.Fatalf("Evaluate empty transform lineage: %v", err)
	}
	chNT, ok := findChallenge(resNoTrans, spec.FieldHorizontal)
	if !ok || chNT.ReasonCode != spec.ReasonLineageBreak {
		t.Fatalf("empty TransformLineage expected ReasonLineageBreak, got (%+v, %v)", chNT, ok)
	}

	// 8. Episode mismatch => ReasonLineageBreak.
	wrongEp := baseObs("obs-wrong-ep", "root-cam-main", nil, []string{"raw_capture"}, "main_camera")
	wrongEp.EpisodeID = "ep-other"
	resWrongEp, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-wrong-ep", "obs-wrong-ep"),
		Observations: []spec.Observation{wrongEp},
	})
	if err != nil {
		t.Fatalf("Evaluate episode mismatch: %v", err)
	}
	chWE, ok := findChallenge(resWrongEp, spec.FieldHorizontal)
	if !ok || chWE.ReasonCode != spec.ReasonLineageBreak {
		t.Fatalf("episode mismatch expected ReasonLineageBreak, got (%+v, %v)", chWE, ok)
	}
}

func TestExpiredObservations(t *testing.T) {
	// 1. Explicit ObsExpired status.
	obsExp := baseObs("obs-exp-status", "root-1", nil, []string{"raw_capture"}, "main_camera")
	obsExp.Status = spec.ObsExpired
	resExp, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-exp-status", "obs-exp-status"),
		Observations: []spec.Observation{obsExp},
	})
	if err != nil {
		t.Fatalf("Evaluate ObsExpired: %v", err)
	}
	chExp, ok := findChallenge(resExp, spec.FieldHorizontal)
	if !ok || chExp.ReasonCode != spec.ReasonStaleReference {
		t.Fatalf("ObsExpired expected ReasonStaleReference, got (%+v, %v)", chExp, ok)
	}
	if findObsTrace(t, resExp, "obs-exp-status").EffectiveStatus != spec.ObsExpired {
		t.Fatal("expected EffectiveStatus == ObsExpired")
	}

	// 2. ObsAvailable whose ExpiryTime == est.EventTime (expired at event time).
	obsTTL := baseObs("obs-ttl", "root-1", nil, []string{"raw_capture"}, "main_camera")
	obsTTL.ExpiryTime = 200 // equals est.EventTime == 200
	resTTL, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-ttl", "obs-ttl"),
		Observations: []spec.Observation{obsTTL},
	})
	if err != nil {
		t.Fatalf("Evaluate ExpiryTime <= EventTime: %v", err)
	}
	chTTL, ok := findChallenge(resTTL, spec.FieldHorizontal)
	if !ok || chTTL.ReasonCode != spec.ReasonStaleReference {
		t.Fatalf("ExpiryTime==EventTime expected ReasonStaleReference, got (%+v, %v)", chTTL, ok)
	}
	otTTL := findObsTrace(t, resTTL, "obs-ttl")
	if otTTL.Status != spec.ObsAvailable || otTTL.EffectiveStatus != spec.ObsExpired {
		t.Fatalf("expected Status=available EffectiveStatus=expired, got %s/%s", otTTL.Status, otTTL.EffectiveStatus)
	}

	// 3. ObsAvailable valid at EventTime (200), expired at EvaluationTime (600), and valid at 599.
	obsEval := baseObs("obs-eval-ttl", "root-1", nil, []string{"raw_capture"}, "main_camera")
	obsEval.ExpiryTime = 600
	resBefore, err := depth.Evaluate(depth.Input{
		Estimate:       baseEstimate("est-eval-ok", "obs-eval-ttl"),
		Observations:   []spec.Observation{obsEval},
		EvaluationTime: 599,
	})
	if err != nil {
		t.Fatalf("Evaluate before expiry: %v", err)
	}
	if !resBefore.ValidLineage {
		t.Fatal("expected ValidLineage=true at EvaluationTime=599 < ExpiryTime=600")
	}
	resAt, err := depth.Evaluate(depth.Input{
		Estimate:       baseEstimate("est-eval-exp", "obs-eval-ttl"),
		Observations:   []spec.Observation{obsEval},
		EvaluationTime: 600,
	})
	if err != nil {
		t.Fatalf("Evaluate at expiry: %v", err)
	}
	if chAt, ok := findChallenge(resAt, spec.FieldHorizontal); !ok || chAt.ReasonCode != spec.ReasonStaleReference {
		t.Fatalf("expected ReasonStaleReference at EvaluationTime=600, got (%+v, %v)", chAt, ok)
	}

	// 4. Transitive ancestor expiration: fresh child referencing expired parent.
	parentOld := baseObs("obs-parent-old", "root-1", nil, []string{"raw_capture"}, "main_camera")
	parentOld.ExpiryTime = 150
	childFresh := baseObs("obs-child-fresh", "root-1", []string{"obs-parent-old"}, []string{"copy_record"}, "main_camera")
	childFresh.ExpiryTime = 5000
	resAnc, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-anc-exp", "obs-child-fresh"),
		Observations: []spec.Observation{parentOld, childFresh},
	})
	if err != nil {
		t.Fatalf("Evaluate ancestor expiry: %v", err)
	}
	if chAnc, ok := findChallenge(resAnc, spec.FieldHorizontal); !ok || chAnc.ReasonCode != spec.ReasonStaleReference {
		t.Fatalf("expired ancestor expected ReasonStaleReference, got (%+v, %v)", chAnc, ok)
	}
}

func TestSubjectMismatch(t *testing.T) {
	obs := baseObs("obs-1", "root-1", nil, []string{"raw_capture"}, "main_camera")

	// 1. Estimate.Subject ("cup") contradicts Estimate.Object ("mug").
	estWrongObj := baseEstimate("est-wrong-obj", "obs-1")
	estWrongObj.Object = "mug"
	resWrongObj, err := depth.Evaluate(depth.Input{
		Estimate:     estWrongObj,
		Observations: []spec.Observation{obs},
	})
	if err != nil {
		t.Fatalf("Evaluate wrong object: %v", err)
	}
	chObj, ok := findChallenge(resWrongObj, spec.FieldObject)
	if !ok || chObj.ReasonCode != spec.ReasonSubjectMismatch {
		t.Fatalf("expected ReasonSubjectMismatch on FieldObject, got (%+v, %v)", chObj, ok)
	}

	// 2. Non-vocab instance ID ("cup-1") with Object ("cup") must NOT falsely reject.
	estInstance := baseEstimate("est-instance", "obs-1")
	estInstance.Subject = "cup-1"
	resInstance, err := depth.Evaluate(depth.Input{
		Estimate:     estInstance,
		Observations: []spec.Observation{obs},
	})
	if err != nil {
		t.Fatalf("Evaluate instance ID subject: %v", err)
	}
	if findFieldTrace(t, resInstance, spec.FieldObject).ReasonCode != spec.ReasonCorroboratedDepth {
		t.Fatalf("instance ID subject cup-1 with Object=cup must corroborate, got %+v", findFieldTrace(t, resInstance, spec.FieldObject))
	}

	// 3. TargetSubject mismatch.
	resTarget, err := depth.Evaluate(depth.Input{
		Estimate:      baseEstimate("est-target-subj", "obs-1"),
		Observations:  []spec.Observation{obs},
		TargetSubject: "bottle",
	})
	if err != nil {
		t.Fatalf("Evaluate TargetSubject mismatch: %v", err)
	}
	for _, ft := range resTarget.Fields {
		if ft.ReasonCode != spec.ReasonSubjectMismatch {
			t.Fatalf("TargetSubject mismatch expected ReasonSubjectMismatch on %s, got %s", ft.Field, ft.ReasonCode)
		}
	}

	// 4. ObservationSubjects mismatch (including inherited via parent).
	child := baseObs("obs-child", "root-1", []string{"obs-1"}, []string{"copy_record"}, "main_camera")
	resObsSubj, err := depth.Evaluate(depth.Input{
		Estimate:            baseEstimate("est-obs-subj", "obs-child"),
		Observations:        []spec.Observation{obs, child},
		ObservationSubjects: map[string]string{"obs-1": "bowl"},
	})
	if err != nil {
		t.Fatalf("Evaluate ObservationSubjects mismatch: %v", err)
	}
	chSubj, ok := findChallenge(resObsSubj, spec.FieldHorizontal)
	if !ok || chSubj.ReasonCode != spec.ReasonSubjectMismatch {
		t.Fatalf("ObservationSubjects mismatch expected ReasonSubjectMismatch, got (%+v, %v)", chSubj, ok)
	}
}

func TestAxisAndFrameChecks(t *testing.T) {
	obsMain := baseObs("obs-main", "root-main", nil, []string{"raw_capture"}, "main_camera")

	// 1. Cross-axis rejection via SplitPosition: vertical token "bottom" in Horizontal.
	estCrossH := baseEstimate("est-cross-h", "obs-main")
	estCrossH.Horizontal = "bottom"
	resCrossH, err := depth.Evaluate(depth.Input{
		Estimate:     estCrossH,
		Observations: []spec.Observation{obsMain},
	})
	if err != nil {
		t.Fatalf("Evaluate cross-axis Horizontal=bottom: %v", err)
	}
	chCrossH, ok := findChallenge(resCrossH, spec.FieldHorizontal)
	if !ok || chCrossH.ReasonCode != spec.ReasonAxisMismatch {
		t.Fatalf("cross-axis Horizontal=bottom expected ReasonAxisMismatch, got (%+v, %v)", chCrossH, ok)
	}
	if chCrossH.RivalValue != "" {
		t.Fatalf("invalid vocab cross-axis token must not populate RivalValue, got %q", chCrossH.RivalValue)
	}
	if err := chCrossH.Validate(); err != nil {
		t.Fatalf("cross-axis challenge invalid: %v", err)
	}

	// 2. Cross-axis rejection via SplitPosition: horizontal token "left" in Vertical.
	estCrossV := baseEstimate("est-cross-v", "obs-main")
	estCrossV.Vertical = "left"
	resCrossV, err := depth.Evaluate(depth.Input{
		Estimate:     estCrossV,
		Observations: []spec.Observation{obsMain},
	})
	if err != nil {
		t.Fatalf("Evaluate cross-axis Vertical=left: %v", err)
	}
	chCrossV, ok := findChallenge(resCrossV, spec.FieldVertical)
	if !ok || chCrossV.ReasonCode != spec.ReasonAxisMismatch {
		t.Fatalf("cross-axis Vertical=left expected ReasonAxisMismatch, got (%+v, %v)", chCrossV, ok)
	}

	// 3. LegacyPosition ("bottom") split check.
	estMissingH := baseEstimate("est-legacy-pos", "obs-main")
	estMissingH.Horizontal = spec.Unknown
	estMissingH = estMissingH.WithSyncedUnknowns()
	resLegacy, err := depth.Evaluate(depth.Input{
		Estimate:       estMissingH,
		Observations:   []spec.Observation{obsMain},
		LegacyPosition: "bottom",
	})
	if err != nil {
		t.Fatalf("Evaluate LegacyPosition=bottom: %v", err)
	}
	if findFieldTrace(t, resLegacy, spec.FieldVertical).ReasonCode != spec.ReasonCorroboratedDepth {
		t.Fatalf("Vertical=bottom should corroborate against LegacyPosition=bottom")
	}
	if findFieldTrace(t, resLegacy, spec.FieldHorizontal).ReasonCode != spec.ReasonMissingDependency {
		t.Fatalf("Horizontal=unknown should flag ReasonMissingDependency with LegacyPosition=bottom")
	}
	estConflictLegacy := baseEstimate("est-legacy-conflict", "obs-main")
	estConflictLegacy.Vertical = "top"
	resLegacyConflict, err := depth.Evaluate(depth.Input{
		Estimate:       estConflictLegacy,
		Observations:   []spec.Observation{obsMain},
		LegacyPosition: "bottom",
	})
	if err != nil {
		t.Fatalf("Evaluate LegacyPosition conflict: %v", err)
	}
	if chLC, ok := findChallenge(resLegacyConflict, spec.FieldVertical); !ok || chLC.ReasonCode != spec.ReasonAxisMismatch {
		t.Fatalf("Vertical=top vs LegacyPosition=bottom expected ReasonAxisMismatch, got (%+v, %v)", chLC, ok)
	}

	// 4. fari.IsFrameCompatibleWithMain checks across mirrored_horizontal, mirrored_vertical, rotated_180, unknown.
	obsMirH := baseObs("obs-mir-h", "root-alt", nil, []string{"raw_capture", "mirror_horizontal"}, string(fari.FrameMirroredHorizontal))
	resMirH, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-mir-h", "obs-mir-h"),
		Observations: []spec.Observation{obsMirH},
	})
	if err != nil {
		t.Fatalf("Evaluate mirrored_horizontal: %v", err)
	}
	if ch, ok := findChallenge(resMirH, spec.FieldHorizontal); !ok || ch.ReasonCode != spec.ReasonAxisMismatch {
		t.Fatalf("mirrored_horizontal on FieldHorizontal expected ReasonAxisMismatch, got (%+v, %v)", ch, ok)
	}
	if findFieldTrace(t, resMirH, spec.FieldVertical).ReasonCode != spec.ReasonCorroboratedDepth {
		t.Fatalf("mirrored_horizontal on FieldVertical should corroborate")
	}

	obsMirV := baseObs("obs-mir-v", "root-alt", nil, []string{"raw_capture", "mirror_vertical"}, string(fari.FrameMirroredVertical))
	resMirV, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-mir-v", "obs-mir-v"),
		Observations: []spec.Observation{obsMirV},
	})
	if err != nil {
		t.Fatalf("Evaluate mirrored_vertical: %v", err)
	}
	if ch, ok := findChallenge(resMirV, spec.FieldVertical); !ok || ch.ReasonCode != spec.ReasonAxisMismatch {
		t.Fatalf("mirrored_vertical on FieldVertical expected ReasonAxisMismatch, got (%+v, %v)", ch, ok)
	}
	if findFieldTrace(t, resMirV, spec.FieldHorizontal).ReasonCode != spec.ReasonCorroboratedDepth {
		t.Fatalf("mirrored_vertical on FieldHorizontal should corroborate")
	}

	obsRot := baseObs("obs-rot", "root-alt", nil, []string{"raw_capture", "rotate_180"}, string(fari.FrameRotated180))
	resRot, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-rot", "obs-rot"),
		Observations: []spec.Observation{obsRot},
	})
	if err != nil {
		t.Fatalf("Evaluate rotated_180: %v", err)
	}
	if findFieldTrace(t, resRot, spec.FieldHorizontal).ReasonCode != spec.ReasonAxisMismatch ||
		findFieldTrace(t, resRot, spec.FieldVertical).ReasonCode != spec.ReasonAxisMismatch {
		t.Fatalf("rotated_180 must reject both axes")
	}

	obsUnkFrame := baseObs("obs-unk-frame", "root-alt", nil, []string{"raw_capture"}, string(fari.FrameUnknown))
	resUnkF, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-unk-frame", "obs-unk-frame"),
		Observations: []spec.Observation{obsUnkFrame},
	})
	if err != nil {
		t.Fatalf("Evaluate unknown frame: %v", err)
	}
	for _, ft := range resUnkF.Fields {
		if ft.ReasonCode != spec.ReasonAxisMismatch {
			t.Fatalf("FrameUnknown must reject %s with ReasonAxisMismatch, got %s", ft.Field, ft.ReasonCode)
		}
	}

	// 5. TransformLineage flip contradicting CoordinateFrame (uncompensated mirror labeled main_camera).
	obsDeceptive := baseObs("obs-deceptive", "root-alt", []string{"obs-mir-h"}, []string{"copy_record"}, string(fari.FrameMainCamera))
	resDec, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-deceptive", "obs-deceptive"),
		Observations: []spec.Observation{obsMirH, obsDeceptive},
	})
	if err != nil {
		t.Fatalf("Evaluate deceptive TransformLineage: %v", err)
	}
	if ch, ok := findChallenge(resDec, spec.FieldHorizontal); !ok || ch.ReasonCode != spec.ReasonAxisMismatch {
		t.Fatalf("uncompensated mirrored ancestor labeled main_camera expected ReasonAxisMismatch, got (%+v, %v)", ch, ok)
	}

	// 6. Explicit alignment transform ("align_to_main") restores frame consistency.
	obsAligned := baseObs("obs-aligned", "root-alt", []string{"obs-mir-h"}, []string{"align_to_main"}, string(fari.FrameMainCamera))
	resAligned, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-aligned", "obs-aligned"),
		Observations: []spec.Observation{obsMirH, obsAligned},
	})
	if err != nil {
		t.Fatalf("Evaluate aligned TransformLineage: %v", err)
	}
	if findFieldTrace(t, resAligned, spec.FieldHorizontal).ReasonCode != spec.ReasonCorroboratedDepth {
		t.Fatalf("aligned TransformLineage expected ReasonCorroboratedDepth, got %+v", findFieldTrace(t, resAligned, spec.FieldHorizontal))
	}

	// 7. Pass-2 wrong-way peer repair and zero-source peer repair rejection.
	estNeedH := baseEstimate("est-need-h", "obs-main")
	estNeedH.Horizontal = spec.Unknown
	estNeedH = estNeedH.WithSyncedUnknowns()
	wrongWayChal := spec.Challenge{
		ChallengeID:      "chal-c-wrong-way",
		EpisodeID:        "ep-depth-test-01",
		SourceCheck:      spec.SwitchThreeSixty,
		TargetRevisionID: "est-need-h",
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonMirroredFrame,
		ProposedValue:    "left",
		RivalValue:       "left", // AlignHorizontalToMain(mirrored_horizontal, left) == "right" != "left"!
		SupportingRefs:   []string{"obs-mir-h"},
		ConflictingRefs:  []string{},
		RemainingRounds:  0,
		ReplyDeadline:    500,
	}
	resWrongWay, err := depth.Evaluate(depth.Input{
		Pass:           2,
		Estimate:       estNeedH,
		Observations:   []spec.Observation{obsMain, obsMirH},
		PeerChallenges: []spec.Challenge{wrongWayChal},
	})
	if err != nil {
		t.Fatalf("Evaluate wrong-way peer repair: %v", err)
	}
	if ch, ok := findChallenge(resWrongWay, spec.FieldHorizontal); !ok || ch.ReasonCode != spec.ReasonAxisMismatch {
		t.Fatalf("wrong-way mirror repair expected ReasonAxisMismatch, got (%+v, %v)", ch, ok)
	}

	noSourceChal := spec.Challenge{
		ChallengeID:      "chal-c-no-src",
		EpisodeID:        "ep-depth-test-01",
		SourceCheck:      spec.SwitchThreeSixty,
		TargetRevisionID: "est-need-h",
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonMirroredFrame,
		ProposedValue:    "right",
		SupportingRefs:   []string{},
		ConflictingRefs:  []string{},
		RemainingRounds:  0,
		ReplyDeadline:    500,
	}
	resNoSrc, err := depth.Evaluate(depth.Input{
		Pass:           2,
		Estimate:       estNeedH,
		Observations:   []spec.Observation{obsMain},
		PeerChallenges: []spec.Challenge{noSourceChal},
	})
	if err != nil {
		t.Fatalf("Evaluate zero-source peer repair: %v", err)
	}
	if ch, ok := findChallenge(resNoSrc, spec.FieldHorizontal); !ok || ch.ReasonCode != spec.ReasonMissingDependency {
		t.Fatalf("zero-source peer repair expected ReasonMissingDependency, got (%+v, %v)", ch, ok)
	}
}

func TestDisabledBudgetValidationAndDeterminism(t *testing.T) {
	obs := baseObs("obs-1", "root-1", nil, []string{"raw_capture"}, "main_camera")
	obs2 := baseObs("obs-2", "root-2", []string{"obs-1"}, []string{"copy_record"}, "main_camera") // note: root mismatch when traced
	obs3 := baseObs("obs-3", "root-1", []string{"obs-1"}, []string{"copy_record"}, "main_camera")
	est := baseEstimate("est-det", "obs-3")

	// 1. Disabled switch emits nothing.
	resDis, err := depth.Evaluate(depth.Input{
		Disabled:     true,
		Estimate:     est,
		Observations: []spec.Observation{obs, obs3},
	})
	if err != nil {
		t.Fatalf("Evaluate disabled: %v", err)
	}
	if !resDis.Disabled || len(resDis.Challenges) != 0 {
		t.Fatalf("disabled check must emit 0 challenges, got %+v", resDis)
	}

	resMaskOff, err := depth.Evaluate(depth.Input{
		ControlMask:  &spec.ControlMask{Depth: false, Noise: true, Lateral: true, ThreeSixty: true},
		Estimate:     est,
		Observations: []spec.Observation{obs, obs3},
	})
	if err != nil {
		t.Fatalf("Evaluate ControlMask Depth=false: %v", err)
	}
	if !resMaskOff.Disabled || len(resMaskOff.Challenges) != 0 {
		t.Fatalf("ControlMask Depth=false must emit 0 challenges")
	}

	// 2. Budget bounding when MaxChallenges=2.
	resCap, err := depth.Evaluate(depth.Input{
		Estimate:      est,
		Observations:  []spec.Observation{obs, obs3},
		MaxChallenges: 2,
	})
	if err != nil {
		t.Fatalf("Evaluate MaxChallenges=2: %v", err)
	}
	if len(resCap.Challenges) != 2 || !resCap.BoundedByBudget || resCap.CandidateChallenges != 5 {
		t.Fatalf("MaxChallenges=2 unexpected bounding: %+v", resCap)
	}

	// 3. Long RevisionID keeps ChallengeID <= spec.MaxIDLen and valid.
	longRev := strings.Repeat("r", 120)
	estLong := baseEstimate(longRev, "obs-3")
	resLong, err := depth.Evaluate(depth.Input{
		Estimate:     estLong,
		Observations: []spec.Observation{obs, obs3},
	})
	if err != nil {
		t.Fatalf("Evaluate long revision_id: %v", err)
	}
	for _, ch := range resLong.Challenges {
		if len(ch.ChallengeID) > spec.MaxIDLen || !spec.IsValidID(ch.ChallengeID) {
			t.Fatalf("invalid bounded ChallengeID %q (len=%d)", ch.ChallengeID, len(ch.ChallengeID))
		}
	}

	// 4. Determinism across shuffled observation slices.
	resA, err := depth.Evaluate(depth.Input{
		Estimate:     est,
		Observations: []spec.Observation{obs, obs2, obs3},
	})
	if err != nil {
		t.Fatalf("Evaluate order A: %v", err)
	}
	resB, err := depth.Evaluate(depth.Input{
		Estimate:     est,
		Observations: []spec.Observation{obs3, obs2, obs},
	})
	if err != nil {
		t.Fatalf("Evaluate order B: %v", err)
	}
	rawA, _ := json.Marshal(resA)
	rawB, _ := json.Marshal(resB)
	if !bytes.Equal(rawA, rawB) {
		t.Fatalf("Evaluate must be deterministic regardless of observation ordering:\n%s\nvs\n%s", rawA, rawB)
	}

	// 5. Invalid structural invocations return explicit errors.
	badEst := est
	badEst.RevisionID = ""
	if _, err := depth.Evaluate(depth.Input{Estimate: badEst}); !errors.Is(err, spec.ErrInvalidID) {
		t.Fatalf("expected ErrInvalidID for empty RevisionID, got %v", err)
	}
	if _, err := depth.Evaluate(depth.Input{Estimate: est, MaxChallenges: 99}); !errors.Is(err, spec.ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for MaxChallenges=99, got %v", err)
	}
	if _, err := depth.Evaluate(depth.Input{Estimate: est, Observations: []spec.Observation{obs, obs}}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for duplicate observation ID, got %v", err)
	}

	// 6. Mixed valid + missing/expired SourceRefs keep SupportingRefs and ConflictingRefs disjoint.
	obsMissing := baseObs("obs-mix-miss", "root-2", nil, []string{"raw_capture"}, "main_camera")
	obsMissing.Status = spec.ObsMissing
	resDisjoint, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-disjoint", "obs-3", "obs-mix-miss"),
		Observations: []spec.Observation{obs, obs3, obsMissing},
	})
	if err != nil {
		t.Fatalf("Evaluate mixed refs: %v", err)
	}
	chDis, ok := findChallenge(resDisjoint, spec.FieldHorizontal)
	if !ok || chDis.ReasonCode != spec.ReasonMissingDependency {
		t.Fatalf("mixed refs expected ReasonMissingDependency, got (%+v, %v)", chDis, ok)
	}
	if !slices.Equal(chDis.SupportingRefs, []string{"obs-3"}) || !slices.Equal(chDis.ConflictingRefs, []string{"obs-mix-miss"}) {
		t.Fatalf("expected disjoint support=[obs-3] conflict=[obs-mix-miss], got support=%v conflict=%v", chDis.SupportingRefs, chDis.ConflictingRefs)
	}

	// 7. DefectsOnly suppresses ReasonCorroboratedDepth.
	resDefOnly, err := depth.Evaluate(depth.Input{
		Estimate:     est,
		Observations: []spec.Observation{obs, obs3},
		DefectsOnly:  true,
	})
	if err != nil {
		t.Fatalf("Evaluate DefectsOnly: %v", err)
	}
	if len(resDefOnly.Challenges) != 0 {
		t.Fatalf("DefectsOnly on valid chain expected 0 challenges, got %d", len(resDefOnly.Challenges))
	}
}

func TestGoldenMovingCupIntegrationAndMixedDiamondFrame(t *testing.T) {
	fix, err := fari.LoadGoldenFixture("../../fari/testdata/moving_cup_golden.json")
	if err != nil {
		t.Fatalf("LoadGoldenFixture: %v", err)
	}
	// Turn 2 primary estimate in moving_cup_golden.json has missing horizontal.
	var estT2 spec.Estimate
	for _, e := range fix.Episode.Estimates {
		if e.RevisionID == "est-t2-primary" {
			estT2 = e
			break
		}
	}
	resP1, err := depth.Evaluate(depth.Input{
		Plan:         &fix.Episode.Plan,
		Estimate:     estT2,
		Observations: fix.Episode.Observations,
	})
	if err != nil {
		t.Fatalf("Evaluate golden Turn 2 Pass 1: %v", err)
	}
	if ch, ok := findChallenge(resP1, spec.FieldHorizontal); !ok || ch.ReasonCode != spec.ReasonMissingDependency {
		t.Fatalf("golden Turn 2 Pass 1 expected ReasonMissingDependency, got (%+v, %v)", ch, ok)
	}

	// Shuffled PeerChallenges determinism on Pass 2.
	revChals := slices.Clone(fix.Episode.Challenges)
	slices.Reverse(revChals)
	resP2A, err := depth.Evaluate(depth.Input{
		Plan:           &fix.Episode.Plan,
		Pass:           2,
		Estimate:       estT2,
		Observations:   fix.Episode.Observations,
		PeerChallenges: fix.Episode.Challenges,
	})
	if err != nil {
		t.Fatalf("Evaluate golden Turn 2 Pass 2A: %v", err)
	}
	resP2B, err := depth.Evaluate(depth.Input{
		Plan:           &fix.Episode.Plan,
		Pass:           2,
		Estimate:       estT2,
		Observations:   fix.Episode.Observations,
		PeerChallenges: revChals,
	})
	if err != nil {
		t.Fatalf("Evaluate golden Turn 2 Pass 2B: %v", err)
	}
	rawP2A, _ := json.Marshal(resP2A)
	rawP2B, _ := json.Marshal(resP2B)
	if !bytes.Equal(rawP2A, rawP2B) {
		t.Fatal("Pass 2 output differed across shuffled PeerChallenges")
	}
	ftH := findFieldTrace(t, resP2A, spec.FieldHorizontal)
	if ftH.ReasonCode != spec.ReasonCorroboratedDepth || ftH.ProposedValue != "right" {
		t.Fatalf("golden Turn 2 Pass 2 horizontal expected corroborated right, got %+v", ftH)
	}

	// Resolved estimate from spec.ReferenceSampleEpisode tolerates reconciled alt ref.
	ep := spec.ReferenceSampleEpisode()
	resResolved, err := depth.Evaluate(depth.Input{
		Plan:         &ep.Plan,
		Estimate:     ep.Estimates[2], // est-t2-resolved
		Observations: ep.Observations,
	})
	if err != nil {
		t.Fatalf("Evaluate ReferenceSampleEpisode resolved: %v", err)
	}
	if !resResolved.ValidLineage || resResolved.DistinctRoots != 2 {
		t.Fatalf("resolved estimate expected ValidLineage=true DistinctRoots=2, got valid=%v roots=%d", resResolved.ValidLineage, resResolved.DistinctRoots)
	}
	if ft := findFieldTrace(t, resResolved, spec.FieldHorizontal); ft.ReasonCode != spec.ReasonCorroboratedDepth {
		t.Fatalf("resolved estimate horizontal expected ReasonCorroboratedDepth, got %+v", ft)
	}

	// Mixed diamond frame (one branch mirrored, one main, merged without alignment) => ReasonAxisMismatch.
	rootA := baseObs("mix-a", "root-mix", nil, []string{"raw_capture"}, "main_camera")
	mirB := baseObs("mix-b", "root-mix", []string{"mix-a"}, []string{"mirror_horizontal"}, string(fari.FrameMirroredHorizontal))
	mainC := baseObs("mix-c", "root-mix", []string{"mix-a"}, []string{"copy_record"}, "main_camera")
	badMerge := baseObs("mix-d", "root-mix", []string{"mix-b", "mix-c"}, []string{"merge"}, "main_camera")
	resMix, err := depth.Evaluate(depth.Input{
		Estimate:     baseEstimate("est-mix-diam", "mix-d"),
		Observations: []spec.Observation{rootA, mirB, mainC, badMerge},
	})
	if err != nil {
		t.Fatalf("Evaluate mixed diamond frame: %v", err)
	}
	if ch, ok := findChallenge(resMix, spec.FieldHorizontal); !ok || ch.ReasonCode != spec.ReasonAxisMismatch {
		t.Fatalf("mixed diamond frame expected ReasonAxisMismatch on horizontal, got (%+v, %v)", ch, ok)
	}
}

func TestDepthIsolationASTAndZeroForbiddenMarkers(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	fset := token.NewFileSet()
	goFiles := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		goFiles++
		isTest := strings.HasSuffix(entry.Name(), "_test.go")
		astFile, err := parser.ParseFile(fset, entry.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range astFile.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", entry.Name(), err)
			}
			// Must ONLY import stdlib, lab/resilience/spec, or lab/resilience/fari
			// (plus package depth itself in *_test.go).
			if strings.Contains(p, ".") {
				allowed := p == "github.com/WillBeebe/cogitamus/lab/resilience/spec" ||
					p == "github.com/WillBeebe/cogitamus/lab/resilience/fari" ||
					(isTest && p == "github.com/WillBeebe/cogitamus/lab/resilience/control/depth")
				if !allowed {
					t.Fatalf("import violation in %s: forbidden external/sibling package %q", entry.Name(), p)
				}
			}
			if p == "math/rand" || p == "math/rand/v2" {
				t.Fatalf("global RNG import violation in %s: %q", entry.Name(), p)
			}
		}
	}
	if goFiles == 0 {
		t.Fatal("expected Go files in lab/resilience/control/depth")
	}

	forbidden := []string{
		"expected", "truth", "ground_truth", "answer_key", "sealed_key",
		"hidden_cause", "common_cause", "fault", "corrupt", "offline",
		"grant", "permission", "capability", "lease", "authorize",
		"origin_count", "independent_origin", "root_count", "independent_count",
	}
	workerTypes := []reflect.Type{
		reflect.TypeFor[depth.Input](),
		reflect.TypeFor[depth.ObservationTrace](),
		reflect.TypeFor[depth.FieldTrace](),
		reflect.TypeFor[depth.Result](),
	}
	for _, rt := range workerTypes {
		assertNoForbiddenTags(t, rt, forbidden)
	}
}

func assertNoForbiddenTags(t *testing.T, typ reflect.Type, forbidden []string) {
	t.Helper()
	visited := make(map[reflect.Type]bool)
	var walk func(rt reflect.Type, prefix string)
	walk = func(rt reflect.Type, prefix string) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct || visited[rt] {
			return
		}
		if rt != typ && !strings.HasSuffix(rt.PkgPath(), "/depth") {
			return
		}
		visited[rt] = true
		for i := range rt.NumField() {
			f := rt.Field(i)
			tag := strings.Split(f.Tag.Get("json"), ",")[0]
			for _, cand := range []string{strings.ToLower(f.Name), strings.ToLower(tag)} {
				for _, bad := range forbidden {
					if strings.Contains(cand, bad) {
						t.Fatalf("worker-facing type %s field %s%s (%q) contains forbidden marker %q", typ.Name(), prefix, f.Name, tag, bad)
					}
				}
			}
			walk(f.Type, prefix+f.Name+".")
		}
	}
	walk(typ, "")
}
