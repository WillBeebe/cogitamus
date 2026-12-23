package lateral_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/lateral"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func basePlan(mask spec.ControlMask, mode spec.ReviewMode, edges []spec.ChallengeEdge) spec.RunPlan {
	ep := spec.ReferenceSampleEpisode()
	plan := ep.Plan
	plan.ControlMask = mask
	plan.ReviewMode = mode
	plan.ChallengeEdges = edges
	return plan
}

func makeObs(id, root string, turn int, frame fari.CoordinateFrame, parents []string, deps spec.DependencyLabels) spec.Observation {
	return spec.Observation{
		ID:               id,
		SourceRoot:       root,
		ParentIDs:        parents,
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        "ep-lateral-test-01",
		Turn:             turn,
		AcquisitionTime:  int64(turn * 100),
		ExpiryTime:       5000,
		CoordinateFrame:  string(frame),
		FrameHashes:      []string{spec.SHA256Hex([]byte(id))},
		Dependencies:     deps,
		Status:           spec.ObsAvailable,
	}
}

func makeEst(revID string, turn int, role spec.EstimateRole, subject, obj, color, horiz, vert, action string, refs ...string) spec.Estimate {
	return spec.Estimate{
		RevisionID: revID,
		EpisodeID:  "ep-lateral-test-01",
		Turn:       turn,
		Subject:    subject,
		EventTime:  int64(turn * 100),
		Role:       role,
		Object:     obj,
		Color:      color,
		Horizontal: horiz,
		Vertical:   vert,
		Action:     action,
		SourceRefs: refs,
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()
}

func findField(t *testing.T, fields []lateral.FieldAssessment, target spec.EstimateField) lateral.FieldAssessment {
	t.Helper()
	for _, f := range fields {
		if f.Field == target {
			return f
		}
	}
	t.Fatalf("missing field assessment for %q", target)
	return lateral.FieldAssessment{}
}

func findChallenge(t *testing.T, list []spec.Challenge, target spec.EstimateField, reason spec.ChallengeReason) (spec.Challenge, bool) {
	t.Helper()
	for _, ch := range list {
		if ch.TargetField == target && ch.ReasonCode == reason {
			return ch, true
		}
	}
	return spec.Challenge{}, false
}

func TestLateralCorroborationAndContradiction(t *testing.T) {
	plan := basePlan(spec.ControlMask{Lateral: true}, spec.ReviewPrivate, nil)
	obsMain := makeObs("obs-main", "root-cam-main", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{
		Device: "cam-main", Service: "svc-main", ModelFamily: "qwen3-vl", Prompt: "p-main",
	})
	obsAlt := makeObs("obs-alt", "root-cam-alt", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{
		Device: "cam-alt", Service: "svc-alt", ModelFamily: "gpt-6", Prompt: "p-alt",
	})

	prim := makeEst("est-p-1", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
	alt := makeEst("est-a-1", 1, spec.RoleAlternate, "cup", "cup", "red", "left", "bottom", "still", "obs-alt")

	res, err := lateral.Evaluate(lateral.Input{
		Plan:         plan,
		Observations: []spec.Observation{obsMain, obsAlt},
		Primary:      prim,
		Alternate:    &alt,
		TargetFields: []spec.EstimateField{spec.FieldColor, spec.FieldHorizontal},
	})
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !res.Enabled || res.DistinctRoots != 2 || !res.Deduplication.StatisticallyIndependent {
		t.Fatalf("unexpected lateral summary: %+v", res)
	}

	// Independent conflict on Color -> ReasonPeerContradiction.
	colorFA := findField(t, res.Fields, spec.FieldColor)
	if !colorFA.Contradicted || colorFA.Corroborated || colorFA.ReasonCode != spec.ReasonPeerContradiction || colorFA.ResolveOutcome != fari.ResolveUnknown {
		t.Fatalf("color assessment mismatch: %+v", colorFA)
	}
	colorCh, ok := findChallenge(t, res.Challenges, spec.FieldColor, spec.ReasonPeerContradiction)
	if !ok {
		t.Fatalf("expected ReasonPeerContradiction challenge for color, got %+v", res.Challenges)
	}
	if colorCh.ProposedValue != "red" || colorCh.RivalValue != "blue" {
		t.Fatalf("color contradiction values = (%q, %q), want (red, blue)", colorCh.ProposedValue, colorCh.RivalValue)
	}
	if !slices.Equal(colorCh.SupportingRefs, []string{"obs-alt"}) || !slices.Equal(colorCh.ConflictingRefs, []string{"obs-main"}) {
		t.Fatalf("color contradiction refs mismatch: %+v", colorCh)
	}

	// Independent agreement on Horizontal -> ReasonCorroboration.
	horizFA := findField(t, res.Fields, spec.FieldHorizontal)
	if !horizFA.Corroborated || horizFA.Contradicted || horizFA.ReasonCode != spec.ReasonCorroboration || horizFA.ResolveOutcome != fari.ResolvePrimary {
		t.Fatalf("horizontal assessment mismatch: %+v", horizFA)
	}
	horizCh, ok := findChallenge(t, res.Challenges, spec.FieldHorizontal, spec.ReasonCorroboration)
	if !ok {
		t.Fatalf("expected ReasonCorroboration challenge for horizontal, got %+v", res.Challenges)
	}
	if horizCh.ProposedValue != "left" || horizCh.RivalValue != "" {
		t.Fatalf("corroboration challenge values = (%q, %q), want (left, empty)", horizCh.ProposedValue, horizCh.RivalValue)
	}
	if !slices.Equal(horizCh.SupportingRefs, []string{"obs-alt", "obs-main"}) || len(horizCh.ConflictingRefs) != 0 {
		t.Fatalf("corroboration refs mismatch: %+v", horizCh)
	}

	// Mirrored frame handling: C off -> ReasonAxisMismatch; C on -> aligned comparison.
	obsMirr := makeObs("obs-mirr", "root-cam-alt", 1, fari.FrameMirroredHorizontal, nil, spec.DependencyLabels{
		Device: "cam-alt", Service: "svc-alt", ModelFamily: "gpt-6", Prompt: "p-alt",
	})
	altMirr := makeEst("est-a-mirr", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-mirr")

	noCRes, err := lateral.Evaluate(lateral.Input{
		Plan:         plan,
		Observations: []spec.Observation{obsMain, obsMirr},
		Primary:      prim,
		Alternate:    &altMirr,
		TargetFields: []spec.EstimateField{spec.FieldHorizontal},
	})
	if err != nil {
		t.Fatalf("Evaluate without C failed: %v", err)
	}
	if _, ok := findChallenge(t, noCRes.Challenges, spec.FieldHorizontal, spec.ReasonAxisMismatch); !ok {
		t.Fatalf("expected ReasonAxisMismatch when ThreeSixty=false, got %+v", noCRes.Challenges)
	}

	withCPlan := basePlan(spec.ControlMask{Lateral: true, ThreeSixty: true}, spec.ReviewPrivate, nil)
	withCRes, err := lateral.Evaluate(lateral.Input{
		Plan:         withCPlan,
		Observations: []spec.Observation{obsMain, obsMirr},
		Primary:      prim,
		Alternate:    &altMirr,
		TargetFields: []spec.EstimateField{spec.FieldHorizontal},
	})
	if err != nil {
		t.Fatalf("Evaluate with C failed: %v", err)
	}
	if _, ok := findChallenge(t, withCRes.Challenges, spec.FieldHorizontal, spec.ReasonCorroboration); !ok {
		t.Fatalf("expected ReasonCorroboration after mirrored alignment when ThreeSixty=true, got %+v", withCRes.Challenges)
	}

	// Rotated180 mirrored contradiction on vertical axis when C is active.
	obsRot := makeObs("obs-rot", "root-cam-alt", 1, fari.FrameRotated180, nil, spec.DependencyLabels{
		Device: "cam-alt", Service: "svc-alt", ModelFamily: "gpt-6", Prompt: "p-alt",
	})
	altRot := makeEst("est-a-rot", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-rot")
	rotRes, err := lateral.Evaluate(lateral.Input{
		Plan:         withCPlan,
		Observations: []spec.Observation{obsMain, obsRot},
		Primary:      prim,
		Alternate:    &altRot,
		TargetFields: []spec.EstimateField{spec.FieldVertical},
	})
	if err != nil {
		t.Fatalf("Evaluate rotated180 failed: %v", err)
	}
	vertCh, ok := findChallenge(t, rotRes.Challenges, spec.FieldVertical, spec.ReasonPeerContradiction)
	if !ok || vertCh.ProposedValue != "top" || vertCh.RivalValue != "bottom" {
		t.Fatalf("expected vertical contradiction (proposed=top, rival=bottom), got %+v", rotRes.Challenges)
	}
}

func TestLateralSharedAncestorAndDiamondEcho(t *testing.T) {
	plan := basePlan(spec.ControlMask{Lateral: true}, spec.ReviewPrivate, nil)

	t.Run("parent_child_echo_agreement_and_disagreement", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "cam-main"})
		obsDup := makeObs("obs-dup", "root-main", 1, fari.FrameMainCamera, []string{"obs-main"}, spec.DependencyLabels{Device: "cam-main"})
		prim := makeEst("est-p", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		altAgree := makeEst("est-a-agree", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-dup")

		res, err := lateral.Compare(plan, []spec.Observation{obsMain, obsDup}, prim, altAgree)
		if err != nil {
			t.Fatalf("Compare agree echo failed: %v", err)
		}
		if res.DistinctRoots != 1 {
			t.Fatalf("DistinctRoots = %d, want 1", res.DistinctRoots)
		}
		for _, fa := range res.Fields {
			if fa.Corroborated || !fa.EchoDetected || fa.ReasonCode != spec.ReasonSharedOriginEcho {
				t.Fatalf("echoed copy must never corroborate: %+v", fa)
			}
		}

		// Negative control: two models interpreted the same bad frame differently.
		altDisagree := makeEst("est-a-disagree", 1, spec.RoleAlternate, "cup", "cup", "red", "right", "bottom", "still", "obs-dup")
		resDis, err := lateral.Compare(plan, []spec.Observation{obsMain, obsDup}, prim, altDisagree)
		if err != nil {
			t.Fatalf("Compare disagree echo failed: %v", err)
		}
		if resDis.DistinctRoots != 1 {
			t.Fatalf("DistinctRoots = %d, want 1", resDis.DistinctRoots)
		}
		colorFA := findField(t, resDis.Fields, spec.FieldColor)
		if colorFA.ReasonCode != spec.ReasonSharedOriginEcho || colorFA.Contradicted || colorFA.ResolveOutcome != fari.ResolveUnknown {
			t.Fatalf("disagreeing echo should emit ReasonSharedOriginEcho and ResolveUnknown: %+v", colorFA)
		}
	})

	t.Run("diamond_dag_single_and_multi_root", func(t *testing.T) {
		root1 := makeObs("diam-root-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "cam-1"})
		left := makeObs("diam-left", "root-1", 1, fari.FrameMainCamera, []string{"diam-root-1"}, spec.DependencyLabels{})
		right := makeObs("diam-right", "root-1", 1, fari.FrameMainCamera, []string{"diam-root-1"}, spec.DependencyLabels{})
		joinSingle := makeObs("diam-join-1", "root-1", 1, fari.FrameMainCamera, []string{"diam-left", "diam-right"}, spec.DependencyLabels{})

		rep, err := lateral.DeduplicateObservations([]spec.Observation{root1, left, right, joinSingle}, "diam-left", "diam-right", "diam-join-1")
		if err != nil {
			t.Fatalf("DeduplicateObservations diamond failed: %v", err)
		}
		if rep.DistinctRoots != 1 || !rep.DuplicateFiltered || !slices.Equal(rep.DerivedRoots, []string{"root-1"}) {
			t.Fatalf("diamond deduplication mismatch: %+v", rep)
		}

		prim := makeEst("est-p-diam", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "diam-left")
		alt := makeEst("est-a-diam", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "diam-right")
		res, err := lateral.Compare(plan, []spec.Observation{root1, left, right, joinSingle}, prim, alt)
		if err != nil {
			t.Fatalf("Compare diamond siblings failed: %v", err)
		}
		if res.DistinctRoots != 1 || res.Challenges[0].ReasonCode != spec.ReasonSharedOriginEcho {
			t.Fatalf("diamond siblings must emit ReasonSharedOriginEcho: %+v", res)
		}

		// Multi-root diamond: join mixes diam-root-1 and diam-root-2; Primary already uses diam-left (root-1).
		root2 := makeObs("diam-root-2", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "cam-2"})
		joinMulti := makeObs("diam-join-multi", "root-1", 1, fari.FrameMainCamera, []string{"diam-root-1", "diam-root-2"}, spec.DependencyLabels{})
		altMulti := makeEst("est-a-diam-multi", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "diam-join-multi")
		resMulti, err := lateral.Compare(plan, []spec.Observation{root1, root2, left, joinMulti}, prim, altMulti)
		if err != nil {
			t.Fatalf("Compare multi-root diamond failed: %v", err)
		}
		if resMulti.DistinctRoots != 1 {
			t.Fatalf("multi-root diamond sharing diam-root-1 must collapse to 1 cluster, got %d", resMulti.DistinctRoots)
		}
		colorFA := findField(t, resMulti.Fields, spec.FieldColor)
		if colorFA.ReasonCode != spec.ReasonSharedOriginEcho || colorFA.Corroborated {
			t.Fatalf("multi-root diamond sharing primary ancestor must not corroborate: %+v", colorFA)
		}
	})

	t.Run("same_observation_id_and_intra_estimate_echo", func(t *testing.T) {
		obsMain := makeObs("obs-same", "root-main", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "cam-main"})
		obsDup := makeObs("obs-same-dup", "root-main", 1, fari.FrameMainCamera, []string{"obs-same"}, spec.DependencyLabels{Device: "cam-main"})
		prim := makeEst("est-p-same", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-same")
		altSame := makeEst("est-a-same", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-same")

		resSame, err := lateral.Compare(plan, []spec.Observation{obsMain}, prim, altSame)
		if err != nil {
			t.Fatalf("Compare same ref failed: %v", err)
		}
		if resSame.DistinctRoots != 1 || resSame.Challenges[0].ReasonCode != spec.ReasonSharedOriginEcho {
			t.Fatalf("same observation id must emit ReasonSharedOriginEcho: %+v", resSame)
		}
		if err := resSame.Challenges[0].Validate(); err != nil {
			t.Fatalf("challenge validation failed: %v", err)
		}

		// Primary citing both obs-same and obs-same-dup with absent Alternate.
		primDup := makeEst("est-p-intra", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-same", "obs-same-dup")
		resIntra, err := lateral.Evaluate(lateral.Input{
			Plan:         plan,
			Observations: []spec.Observation{obsMain, obsDup},
			Primary:      primDup,
		})
		if err != nil {
			t.Fatalf("Evaluate intra-estimate echo failed: %v", err)
		}
		if resIntra.DistinctRoots != 1 || len(resIntra.Challenges) != 1 || resIntra.Challenges[0].ReasonCode != spec.ReasonSharedOriginEcho {
			t.Fatalf("intra-estimate duplicate mismatch: %+v", resIntra)
		}
	})

	t.Run("temporal_raw_captures_same_camera_not_flagged_as_copy", func(t *testing.T) {
		obsT1 := makeObs("obs-t1", "root-main", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "cam-main"})
		obsT2 := makeObs("obs-t2", "root-main", 2, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "cam-main"})
		prim := makeEst("est-p-temp", 2, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-t1", "obs-t2")
		res, err := lateral.Evaluate(lateral.Input{
			Plan:         plan,
			Observations: []spec.Observation{obsT1, obsT2},
			Primary:      prim,
		})
		if err != nil {
			t.Fatalf("Evaluate temporal raw captures failed: %v", err)
		}
		if res.DistinctRoots != 1 || len(res.Challenges) != 0 {
			t.Fatalf("temporal raw captures should deduplicate to 1 root without copy alarm: roots=%d chals=%+v", res.DistinctRoots, res.Challenges)
		}
	})
}

func TestLateralDependencyLabelsDeduplication(t *testing.T) {
	plan := basePlan(spec.ControlMask{Lateral: true}, spec.ReviewPrivate, nil)

	cases := []struct {
		name               string
		obs                []spec.Observation
		primRefs           []string
		altRefs            []string
		strictDeps         bool
		wantRoots          int
		wantReason         spec.ChallengeReason
		wantIndep          bool
		wantMatchedOverlap []string
	}{
		{
			name: "shared_with_direct_despite_distinct_roots",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1", Service: "s1", ModelFamily: "m1", Prompt: "p1"}),
				makeObs("obs-2", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2", Service: "s2", ModelFamily: "m2", Prompt: "p2", SharedWith: []string{"obs-1"}}),
			},
			primRefs:           []string{"obs-1"},
			altRefs:            []string{"obs-2"},
			wantRoots:          1,
			wantReason:         spec.ReasonSharedOriginEcho,
			wantMatchedOverlap: []string{"shared_with"},
		},
		{
			name: "shared_with_common_external_target",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1", SharedWith: []string{"obs-ext"}}),
				makeObs("obs-2", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2", SharedWith: []string{"obs-ext"}}),
			},
			primRefs:           []string{"obs-1"},
			altRefs:            []string{"obs-2"},
			wantRoots:          1,
			wantReason:         spec.ReasonSharedOriginEcho,
			wantMatchedOverlap: []string{"shared_with"},
		},
		{
			name: "shared_with_transitive_chain",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1"}),
				makeObs("obs-mid", "root-mid", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d-mid", SharedWith: []string{"obs-1"}}),
				makeObs("obs-3", "root-3", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d3", SharedWith: []string{"obs-mid"}}),
			},
			primRefs:   []string{"obs-1"},
			altRefs:    []string{"obs-3"},
			wantRoots:  1,
			wantReason: spec.ReasonSharedOriginEcho,
		},
		{
			name: "shared_device_via_ancestor",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "shared-cam"}),
				makeObs("obs-2-raw", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "shared-cam"}),
				makeObs("obs-2", "root-2", 1, fari.FrameAlternateCamera, []string{"obs-2-raw"}, spec.DependencyLabels{}),
			},
			primRefs:           []string{"obs-1"},
			altRefs:            []string{"obs-2"},
			wantRoots:          1,
			wantReason:         spec.ReasonSharedOriginEcho,
			wantMatchedOverlap: []string{"device"},
		},
		{
			name: "shared_service",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1", Service: "shared-vision-api"}),
				makeObs("obs-2", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2", Service: "shared-vision-api"}),
			},
			primRefs:           []string{"obs-1"},
			altRefs:            []string{"obs-2"},
			wantRoots:          1,
			wantReason:         spec.ReasonSharedOriginEcho,
			wantMatchedOverlap: []string{"service"},
		},
		{
			name: "shared_upstream_description_mention_and_boundary",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1"}),
				makeObs("obs-2", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2", UpstreamDescription: "copied-from-obs-1"}),
			},
			primRefs:           []string{"obs-1"},
			altRefs:            []string{"obs-2"},
			wantRoots:          1,
			wantReason:         spec.ReasonSharedOriginEcho,
			wantMatchedOverlap: []string{"upstream_description"},
		},
		{
			name: "upstream_description_id_boundary_no_false_match_obs1_vs_obs10",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1"}),
				makeObs("obs-2", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2", UpstreamDescription: "copied-from-obs-10"}),
			},
			primRefs:   []string{"obs-1"},
			altRefs:    []string{"obs-2"},
			wantRoots:  2,
			wantReason: spec.ReasonCorroboration,
			wantIndep:  true,
		},
		{
			name: "shared_model_family_and_prompt_chain",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1", Service: "s1", ModelFamily: "qwen3-vl", Prompt: "prompt-shared"}),
				makeObs("obs-2", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2", Service: "s2", ModelFamily: "qwen3-vl", Prompt: "prompt-shared"}),
			},
			primRefs:           []string{"obs-1"},
			altRefs:            []string{"obs-2"},
			wantRoots:          1,
			wantReason:         spec.ReasonSharedOriginEcho,
			wantMatchedOverlap: []string{"model_family", "prompt"},
		},
		{
			name: "shared_prompt_only_preserves_physical_roots_and_tracks_overlap",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1", Service: "s1", ModelFamily: "m1", Prompt: "prompt-turn-1"}),
				makeObs("obs-2", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2", Service: "s2", ModelFamily: "m2", Prompt: "prompt-turn-1"}),
			},
			primRefs:           []string{"obs-1"},
			altRefs:            []string{"obs-2"},
			wantRoots:          2,
			wantReason:         spec.ReasonCorroboration,
			wantIndep:          false,
			wantMatchedOverlap: []string{"prompt"},
		},
		{
			name: "shared_model_family_only_default_keeps_physical_roots",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1", Service: "s1", ModelFamily: "qwen3-vl", Prompt: "p1"}),
				makeObs("obs-2", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2", Service: "s2", ModelFamily: "qwen3-vl", Prompt: "p2"}),
			},
			primRefs:           []string{"obs-1"},
			altRefs:            []string{"obs-2"},
			strictDeps:         false,
			wantRoots:          2,
			wantReason:         spec.ReasonCorroboration,
			wantIndep:          false,
			wantMatchedOverlap: []string{"model_family"},
		},
		{
			name: "shared_model_family_only_strict_collapses",
			obs: []spec.Observation{
				makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1", Service: "s1", ModelFamily: "qwen3-vl", Prompt: "p1"}),
				makeObs("obs-2", "root-2", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2", Service: "s2", ModelFamily: "qwen3-vl", Prompt: "p2"}),
			},
			primRefs:           []string{"obs-1"},
			altRefs:            []string{"obs-2"},
			strictDeps:         true,
			wantRoots:          1,
			wantReason:         spec.ReasonSharedOriginEcho,
			wantMatchedOverlap: []string{"model_family"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prim := makeEst("est-p", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", tc.primRefs...)
			alt := makeEst("est-a", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", tc.altRefs...)
			res, err := lateral.Evaluate(lateral.Input{
				Plan:               plan,
				Observations:       tc.obs,
				Primary:            prim,
				Alternate:          &alt,
				TargetFields:       []spec.EstimateField{spec.FieldColor},
				StrictDependencies: tc.strictDeps,
			})
			if err != nil {
				t.Fatalf("Evaluate failed: %v", err)
			}
			if res.DistinctRoots != tc.wantRoots {
				t.Fatalf("DistinctRoots = %d, want %d (clusters=%+v)", res.DistinctRoots, tc.wantRoots, res.Deduplication.Clusters)
			}
			fa := findField(t, res.Fields, spec.FieldColor)
			if fa.ReasonCode != tc.wantReason {
				t.Fatalf("ReasonCode = %q, want %q", fa.ReasonCode, tc.wantReason)
			}
			if res.Deduplication.StatisticallyIndependent != tc.wantIndep {
				t.Fatalf("StatisticallyIndependent = %v, want %v", res.Deduplication.StatisticallyIndependent, tc.wantIndep)
			}
			for _, kind := range tc.wantMatchedOverlap {
				if !slices.Contains(res.SharedDependencies.MatchedKinds(), kind) {
					t.Fatalf("expected dependency overlap kind %q, got %v", kind, res.SharedDependencies.MatchedKinds())
				}
			}
		})
	}
}

func TestLateralLineageBreaksStalenessSubjectMismatchAndAbstention(t *testing.T) {
	plan := basePlan(spec.ControlMask{Lateral: true}, spec.ReviewPrivate, nil)
	obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1"})
	prim := makeEst("est-p", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")

	t.Run("missing_and_stale_alt_observations", func(t *testing.T) {
		obsMiss := makeObs("obs-miss", "root-alt", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2"})
		obsMiss.Status = spec.ObsMissing
		altMiss := makeEst("est-a-miss", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-miss")

		resMiss, err := lateral.Evaluate(lateral.Input{
			Plan:         plan,
			Observations: []spec.Observation{obsMain, obsMiss},
			Primary:      prim,
			Alternate:    &altMiss,
			TargetFields: []spec.EstimateField{spec.FieldColor},
		})
		if err != nil {
			t.Fatalf("Evaluate missing ref failed: %v", err)
		}
		if resMiss.DistinctRoots != 1 || resMiss.Challenges[0].ReasonCode != spec.ReasonMissingDependency {
			t.Fatalf("expected ReasonMissingDependency and 1 root, got %+v", resMiss)
		}

		obsStale := makeObs("obs-stale", "root-alt", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2"})
		obsStale.ExpiryTime = 150
		altStale := makeEst("est-a-stale", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-stale")
		resStale, err := lateral.Evaluate(lateral.Input{
			Plan:         plan,
			Observations: []spec.Observation{obsMain, obsStale},
			Primary:      prim,
			Alternate:    &altStale,
			TargetFields: []spec.EstimateField{spec.FieldColor},
			EvalTime:     200,
		})
		if err != nil {
			t.Fatalf("Evaluate stale ref failed: %v", err)
		}
		if resStale.DistinctRoots != 1 || resStale.Challenges[0].ReasonCode != spec.ReasonStaleReference {
			t.Fatalf("expected ReasonStaleReference and 1 root, got %+v", resStale)
		}
	})

	t.Run("cycle_and_forged_root_cannot_corroborate", func(t *testing.T) {
		cycA := makeObs("obs-cyc-a", "root-cyc", 1, fari.FrameAlternateCamera, []string{"obs-cyc-b"}, spec.DependencyLabels{Device: "d2"})
		cycB := makeObs("obs-cyc-b", "root-cyc", 1, fari.FrameAlternateCamera, []string{"obs-cyc-a"}, spec.DependencyLabels{Device: "d2"})
		altCyc := makeEst("est-a-cyc", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-cyc-a")

		resCyc, err := lateral.Evaluate(lateral.Input{
			Plan:         plan,
			Observations: []spec.Observation{obsMain, cycA, cycB},
			Primary:      prim,
			Alternate:    &altCyc,
			TargetFields: []spec.EstimateField{spec.FieldColor},
		})
		if err != nil {
			t.Fatalf("Evaluate cycle failed: %v", err)
		}
		if resCyc.DistinctRoots != 1 || resCyc.Challenges[0].ReasonCode != spec.ReasonLineageBreak {
			t.Fatalf("cycle must yield ReasonLineageBreak and 1 root, got %+v", resCyc)
		}

		forgedParent := makeObs("obs-parent", "root-main", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1"})
		forgedChild := makeObs("obs-forged", "root-forged", 1, fari.FrameAlternateCamera, []string{"obs-parent"}, spec.DependencyLabels{Device: "d2"})
		altForged := makeEst("est-a-forged", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-forged")
		resForged, err := lateral.Evaluate(lateral.Input{
			Plan:         plan,
			Observations: []spec.Observation{obsMain, forgedParent, forgedChild},
			Primary:      prim,
			Alternate:    &altForged,
			TargetFields: []spec.EstimateField{spec.FieldColor},
		})
		if err != nil {
			t.Fatalf("Evaluate forged root failed: %v", err)
		}
		if resForged.DistinctRoots != 1 || resForged.Challenges[0].ReasonCode != spec.ReasonLineageBreak {
			t.Fatalf("forged root must yield ReasonLineageBreak and 1 root, got %+v", resForged)
		}
	})

	t.Run("subject_mismatch_and_abstained_echo", func(t *testing.T) {
		obsAlt := makeObs("obs-alt", "root-alt", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2"})
		altSubj := makeEst("est-a-subj", 1, spec.RoleAlternate, "book", "book", "blue", "left", "bottom", "still", "obs-alt")
		resSubj, err := lateral.Compare(plan, []spec.Observation{obsMain, obsAlt}, prim, altSubj)
		if err != nil {
			t.Fatalf("Compare subject mismatch failed: %v", err)
		}
		if len(resSubj.Challenges) != 1 || resSubj.Challenges[0].ReasonCode != spec.ReasonSubjectMismatch {
			t.Fatalf("expected single ReasonSubjectMismatch challenge, got %+v", resSubj.Challenges)
		}

		// Alternate abstained on every field while citing an echoed ref.
		obsDup := makeObs("obs-dup", "root-main", 1, fari.FrameMainCamera, []string{"obs-main"}, spec.DependencyLabels{Device: "cam-main"})
		altAbst := makeEst("est-a-abst", 1, spec.RoleAlternate, "cup", spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown, "obs-dup")
		altAbst.Status = spec.StatusAbstained
		resAbst, err := lateral.Compare(plan, []spec.Observation{obsMain, obsDup}, prim, altAbst)
		if err != nil {
			t.Fatalf("Compare abstained echo failed: %v", err)
		}
		if len(resAbst.Challenges) != 1 || resAbst.Challenges[0].ReasonCode != spec.ReasonSharedOriginEcho {
			t.Fatalf("expected single ReasonSharedOriginEcho on abstained echo, got %+v", resAbst.Challenges)
		}
	})
}

func TestLateralDisabledSwitchModesBudgetsAndNonFabrication(t *testing.T) {
	obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1"})
	obsAlt := makeObs("obs-alt", "root-alt", 1, fari.FrameAlternateCamera, nil, spec.DependencyLabels{Device: "d2"})
	prim := makeEst("est-p", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
	alt := makeEst("est-a", 1, spec.RoleAlternate, "cup", "cup", "red", "right", "top", "moving", "obs-alt")

	// 1. Disabled Lateral switch sends nothing.
	disabledPlan := basePlan(spec.ControlMask{Depth: true, Lateral: false}, spec.ReviewPrivate, nil)
	disabledRes, err := lateral.Compare(disabledPlan, []spec.Observation{obsMain, obsAlt}, prim, alt)
	if err != nil {
		t.Fatalf("Compare disabled failed: %v", err)
	}
	if disabledRes.Enabled || len(disabledRes.Challenges) != 0 {
		t.Fatalf("disabled Lateral switch must emit zero challenges, got %+v", disabledRes)
	}

	// 2. Singleton L path across ReviewPrivate vs ReviewOverlapping produces identical outputs.
	privPlan := basePlan(spec.ControlMask{Lateral: true}, spec.ReviewPrivate, nil)
	overPlan := basePlan(spec.ControlMask{Lateral: true}, spec.ReviewOverlapping, nil)
	privRes, err := lateral.Compare(privPlan, []spec.Observation{obsMain, obsAlt}, prim, alt)
	if err != nil {
		t.Fatalf("Compare singleton private failed: %v", err)
	}
	overRes, err := lateral.Compare(overPlan, []spec.Observation{obsMain, obsAlt}, prim, alt)
	if err != nil {
		t.Fatalf("Compare singleton overlapping failed: %v", err)
	}
	privJSON, _ := json.Marshal(privRes)
	overJSON, _ := json.Marshal(overRes)
	if !bytes.Equal(privJSON, overJSON) {
		t.Fatalf("singleton private vs overlapping outputs differ:\n%s\nvs\n%s", privJSON, overJSON)
	}

	// 3. Budget cap MaxChallengesPerCheck = 4 enforces prioritization without overflow.
	if len(privRes.Challenges) != 4 || privRes.SuppressedChallenges != 1 {
		t.Fatalf("expected 4 challenges for 4 differing + 1 matching field (1 suppressed), got %d (suppressed=%d)", len(privRes.Challenges), privRes.SuppressedChallenges)
	}
	for _, ch := range privRes.Challenges {
		if ch.ReasonCode != spec.ReasonPeerContradiction {
			t.Fatalf("expected contradictions prioritized ahead of corroboration, got %+v", privRes.Challenges)
		}
	}
	// With all 5 fields matching plus an intra-estimate duplicate, MaxChallengesPerCheck=4 keeps echo + 3 corroborations.
	obsDup := makeObs("obs-dup", "root-main", 1, fari.FrameMainCamera, []string{"obs-main"}, spec.DependencyLabels{Device: "d1"})
	primAll := makeEst("est-p-all", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main", "obs-dup")
	altAll := makeEst("est-a-all", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-alt")
	capRes, err := lateral.Compare(privPlan, []spec.Observation{obsMain, obsDup, obsAlt}, primAll, altAll)
	if err != nil {
		t.Fatalf("Compare budget cap failed: %v", err)
	}
	if len(capRes.Challenges) != 4 || capRes.SuppressedChallenges != 2 {
		t.Fatalf("expected 4 capped challenges with 2 suppressed, got %d (suppressed=%d)", len(capRes.Challenges), capRes.SuppressedChallenges)
	}
	if capRes.Challenges[0].ReasonCode != spec.ReasonSharedOriginEcho {
		t.Fatalf("expected ReasonSharedOriginEcho prioritized first under budget cap, got %q", capRes.Challenges[0].ReasonCode)
	}

	// 4. Pass-2 peer challenge validation: rejects fabricated sources, private mode, and unauthorized senders.
	overlapWithC := basePlan(spec.ControlMask{Lateral: true, ThreeSixty: true}, spec.ReviewOverlapping, []spec.ChallengeEdge{
		{From: spec.SwitchThreeSixty, To: spec.SwitchLateral},
		{From: spec.SwitchLateral, To: spec.SwitchThreeSixty},
	})
	fabricatedMsg := spec.Challenge{
		ChallengeID:      "chal-c-fab",
		EpisodeID:        prim.EpisodeID,
		SourceCheck:      spec.SwitchThreeSixty,
		TargetRevisionID: prim.RevisionID,
		TargetField:      spec.FieldColor,
		ReasonCode:       spec.ReasonReferentShift,
		SupportingRefs:   []string{"obs-fabricated-not-in-episode"},
		ConflictingRefs:  []string{"obs-main"},
		RemainingRounds:  0,
		ReplyDeadline:    400,
	}
	if _, err := lateral.Evaluate(lateral.Input{
		Plan:         overlapWithC,
		Observations: []spec.Observation{obsMain, obsAlt},
		Primary:      prim,
		Alternate:    &alt,
		PeerMessages: []spec.Challenge{fabricatedMsg},
	}); !errors.Is(err, spec.ErrMissingRoot) {
		t.Fatalf("expected ErrMissingRoot for fabricated peer source ref, got %v", err)
	}

	// Valid Pass-2 C->L ReferentShift revises conflict into ReasonReferentShift with RemainingRounds=0.
	validShift := fabricatedMsg
	validShift.SupportingRefs = []string{"obs-alt"}
	pass2Res, err := lateral.Evaluate(lateral.Input{
		Plan:         overlapWithC,
		Observations: []spec.Observation{obsMain, obsAlt},
		Primary:      prim,
		Alternate:    &alt,
		PeerMessages: []spec.Challenge{validShift},
		TargetFields: []spec.EstimateField{spec.FieldColor},
	})
	if err != nil {
		t.Fatalf("Pass-2 referent shift failed: %v", err)
	}
	colorFA := findField(t, pass2Res.Fields, spec.FieldColor)
	if colorFA.ReasonCode != spec.ReasonReferentShift || colorFA.ResolveOutcome != fari.ResolveUnknown {
		t.Fatalf("Pass-2 should defer to ReasonReferentShift: %+v", colorFA)
	}

	// Private mode and unauthorized senders must reject peer messages.
	if _, err := lateral.Evaluate(lateral.Input{
		Plan:         privPlan,
		Observations: []spec.Observation{obsMain, obsAlt},
		Primary:      prim,
		Alternate:    &alt,
		PeerMessages: []spec.Challenge{validShift},
	}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for peer messages in ReviewPrivate, got %v", err)
	}
	unauthShift := validShift
	unauthShift.SourceCheck = spec.SwitchDepth
	if _, err := lateral.Evaluate(lateral.Input{
		Plan:         overlapWithC,
		Observations: []spec.Observation{obsMain, obsAlt},
		Primary:      prim,
		Alternate:    &alt,
		PeerMessages: []spec.Challenge{unauthShift},
	}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for unauthorized sender D, got %v", err)
	}

	// Primary unknown + Alternate known on mirrored frame without C triggers ReasonAxisMismatch.
	obsMirr := makeObs("obs-mirr", "root-alt", 1, fari.FrameMirroredHorizontal, nil, spec.DependencyLabels{Device: "d2"})
	primMissing := makeEst("est-p-miss", 1, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", "obs-main")
	altMirr := makeEst("est-a-mirr", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-mirr")
	missRes, err := lateral.Evaluate(lateral.Input{
		Plan:         privPlan,
		Observations: []spec.Observation{obsMain, obsMirr},
		Primary:      primMissing,
		Alternate:    &altMirr,
		TargetFields: []spec.EstimateField{spec.FieldHorizontal},
	})
	if err != nil {
		t.Fatalf("Primary unknown + mirrored alt failed: %v", err)
	}
	if len(missRes.Challenges) != 1 || missRes.Challenges[0].ReasonCode != spec.ReasonAxisMismatch {
		t.Fatalf("expected ReasonAxisMismatch for missing primary + mirrored alt without C, got %+v", missRes.Challenges)
	}
}

func TestLateralMovingCupGoldenEpisode(t *testing.T) {
	fixPath := filepath.Join("..", "..", "fari", "testdata", "moving_cup_golden.json")
	fix, err := fari.LoadGoldenFixture(fixPath)
	if err != nil {
		t.Fatalf("LoadGoldenFixture(%s): %v", fixPath, err)
	}
	ep := fix.Episode

	primByTurn := make(map[int]spec.Estimate)
	altByTurn := make(map[int]*spec.Estimate)
	for _, est := range ep.Estimates {
		estCopy := est
		switch est.Role {
		case spec.RolePrimary:
			primByTurn[est.Turn] = estCopy
		case spec.RoleAlternate:
			altByTurn[est.Turn] = &estCopy
		}
	}

	for turn := 1; turn <= 6; turn++ {
		prim := primByTurn[turn]
		alt := altByTurn[turn]
		res, err := lateral.Evaluate(lateral.Input{
			Plan:         ep.Plan,
			Observations: ep.Observations,
			Primary:      prim,
			Alternate:    alt,
		})
		if err != nil {
			t.Fatalf("Turn %d Evaluate failed: %v", turn, err)
		}

		// Every emitted challenge must pass ValidateWorkerEpisode when injected.
		testEp := ep
		testEp.Challenges = res.Challenges
		if err := fari.ValidateWorkerEpisode(testEp); err != nil {
			t.Fatalf("Turn %d challenges failed ValidateWorkerEpisode: %v", turn, err)
		}

		switch turn {
		case 1, 3, 6:
			if res.DistinctRoots != 2 {
				t.Fatalf("Turn %d DistinctRoots = %d, want 2", turn, res.DistinctRoots)
			}
			horiz := findField(t, res.Fields, spec.FieldHorizontal)
			if !horiz.Corroborated || horiz.ReasonCode != spec.ReasonCorroboration {
				t.Fatalf("Turn %d horizontal should corroborate after mirrored alignment: %+v", turn, horiz)
			}
		case 2:
			if res.DistinctRoots != 2 || !slices.Equal(res.DuplicateTurnRefs, []string{"obs-t2-dup"}) {
				t.Fatalf("Turn %d duplicate detection mismatch: roots=%d dups=%v", turn, res.DistinctRoots, res.DuplicateTurnRefs)
			}
			echoCh, ok := findChallenge(t, res.Challenges, spec.FieldHorizontal, spec.ReasonSharedOriginEcho)
			if !ok || !slices.Contains(echoCh.ConflictingRefs, "obs-t2-dup") {
				t.Fatalf("Turn %d expected ReasonSharedOriginEcho on obs-t2-dup, got %+v", turn, res.Challenges)
			}
		case 4:
			if res.DistinctRoots != 1 || len(res.Challenges) != 0 {
				t.Fatalf("Turn %d absent alternate mismatch: roots=%d chals=%+v", turn, res.DistinctRoots, res.Challenges)
			}
		case 5:
			if res.DistinctRoots != 2 {
				t.Fatalf("Turn %d DistinctRoots = %d, want 2", turn, res.DistinctRoots)
			}
			colorCh, ok := findChallenge(t, res.Challenges, spec.FieldColor, spec.ReasonPeerContradiction)
			if !ok {
				t.Fatalf("Turn %d expected ReasonPeerContradiction on color, got %+v", turn, res.Challenges)
			}
			if colorCh.ProposedValue != "green" || colorCh.RivalValue != "red" ||
				!slices.Equal(colorCh.SupportingRefs, []string{"obs-t5-alt"}) ||
				!slices.Equal(colorCh.ConflictingRefs, []string{"obs-t5-main"}) {
				t.Fatalf("Turn %d color contradiction mismatch vs golden rubric: %+v", turn, colorCh)
			}
		}
	}
}

func TestLateralConcurrencyDeterminismAndIsolation(t *testing.T) {
	plan := basePlan(spec.ControlMask{Lateral: true, ThreeSixty: true}, spec.ReviewPrivate, nil)
	obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{Device: "d1", Service: "s1", ModelFamily: "m1"})
	obsAlt := makeObs("obs-alt", "root-alt", 1, fari.FrameMirroredHorizontal, nil, spec.DependencyLabels{Device: "d2", Service: "s2", ModelFamily: "m2"})
	prim := makeEst("est-p", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
	alt := makeEst("est-a", 1, spec.RoleAlternate, "cup", "cup", "green", "right", "bottom", "still", "obs-alt")

	wantRes, err := lateral.Compare(plan, []spec.Observation{obsMain, obsAlt}, prim, alt)
	if err != nil {
		t.Fatalf("baseline Compare failed: %v", err)
	}
	wantBytes, err := json.Marshal(wantRes)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := lateral.Compare(plan, []spec.Observation{obsMain, obsAlt}, prim, alt)
			if err != nil {
				errs <- err
				return
			}
			gotBytes, err := json.Marshal(got)
			if err != nil {
				errs <- err
				return
			}
			if !bytes.Equal(gotBytes, wantBytes) {
				errs <- errors.New("concurrent output mismatch")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// AST import isolation check: ONLY stdlib (no global math/rand) + spec + fari.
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
		astFile, err := parser.ParseFile(fset, entry.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range astFile.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", entry.Name(), err)
			}
			if p == "math/rand" || p == "math/rand/v2" {
				t.Fatalf("forbidden global random import %q in %s", p, entry.Name())
			}
			allowedLocal := p == "github.com/WillBeebe/cogitamus/lab/resilience/spec" ||
				p == "github.com/WillBeebe/cogitamus/lab/resilience/fari" ||
				p == "github.com/WillBeebe/cogitamus/lab/resilience/control/lateral"
			if strings.Contains(p, ".") && !allowedLocal {
				t.Fatalf("forbidden non-stdlib import %q in %s", p, entry.Name())
			}
		}
	}
	if goFiles == 0 {
		t.Fatal("expected Go files in lab/resilience/control/lateral")
	}

	// Worker-facing struct field isolation check: zero sealed/truth/fault/grant fields.
	forbidden := []string{
		"expected", "truth", "ground_truth", "answer_key", "sealed_key",
		"hidden_cause", "common_cause", "fault", "corrupt", "offline",
		"grant", "permission", "capability", "lease", "authorize",
		"origin_count", "independent_origin", "root_count", "independent_count",
	}
	for _, rt := range []reflect.Type{
		reflect.TypeFor[lateral.Input](),
		reflect.TypeFor[lateral.Result](),
		reflect.TypeFor[lateral.FieldAssessment](),
		reflect.TypeFor[lateral.DeduplicationReport](),
		reflect.TypeFor[lateral.RootCluster](),
		reflect.TypeFor[lateral.DependencyOverlap](),
		reflect.TypeFor[lateral.RefIssue](),
		reflect.TypeFor[lateral.DeduplicateOptions](),
	} {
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
			// Embedded spec contracts enforce their own isolation boundaries in spec_test.go.
			if strings.Contains(f.Type.PkgPath(), "/spec") || strings.Contains(f.Type.PkgPath(), "/fari") {
				continue
			}
			walk(f.Type, prefix+f.Name+".")
		}
	}
	walk(typ, "")
}

func TestLateralRequirePeerMirroredAlignmentPreservesNonMirroredCPeers(t *testing.T) {
	obsMain := makeObs("obs-main", "root-cam-main", 1, fari.FrameMainCamera, nil, spec.DependencyLabels{
		Device: "cam-main", Service: "svc-main",
	})
	obsMirr := makeObs("obs-mirr", "root-cam-alt", 1, fari.FrameMirroredHorizontal, nil, spec.DependencyLabels{
		Device: "cam-alt", Service: "svc-alt",
	})
	prim := makeEst("est-p1", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
	alt := makeEst("est-a1", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-mirr")
	plan := basePlan(spec.ControlMask{Lateral: true, ThreeSixty: true}, spec.ReviewOverlapping, []spec.ChallengeEdge{
		{From: spec.SwitchThreeSixty, To: spec.SwitchLateral},
		{From: spec.SwitchLateral, To: spec.SwitchThreeSixty},
	})

	refShift := spec.Challenge{
		ChallengeID:      "ch-c-refshift-1",
		EpisodeID:        plan.PlanID,
		SourceCheck:      spec.SwitchThreeSixty,
		TargetRevisionID: prim.RevisionID,
		TargetField:      spec.FieldObject,
		ReasonCode:       spec.ReasonReferentShift,
		SupportingRefs:   []string{},
		ConflictingRefs:  []string{"obs-main"},
		RemainingRounds:  0,
		ReplyDeadline:    500,
	}
	refShift.EpisodeID = prim.EpisodeID

	// 1. With RequirePeerMirroredAlignment=true and ONLY non-mirrored C->L ReasonReferentShift:
	//    - FieldObject corroboration MUST be suppressed by C's ReasonReferentShift.
	//    - FieldHorizontal MUST still fail closed with ReasonAxisMismatch (no mirrored leak).
	resOnlyShift, err := lateral.Evaluate(lateral.Input{
		Plan:                         plan,
		Observations:                 []spec.Observation{obsMain, obsMirr},
		Primary:                      prim,
		Alternate:                    &alt,
		PeerMessages:                 []spec.Challenge{refShift},
		TargetFields:                 []spec.EstimateField{spec.FieldObject, spec.FieldHorizontal},
		RequirePeerMirroredAlignment: true,
	})
	if err != nil {
		t.Fatalf("Evaluate(only referent_shift): %v", err)
	}
	if _, ok := findChallenge(t, resOnlyShift.Challenges, spec.FieldObject, spec.ReasonCorroboration); ok {
		t.Fatalf("expected FieldObject corroboration suppressed by C ReasonReferentShift, got %+v", resOnlyShift.Challenges)
	}
	if _, ok := findChallenge(t, resOnlyShift.Challenges, spec.FieldHorizontal, spec.ReasonAxisMismatch); !ok {
		t.Fatalf("expected FieldHorizontal ReasonAxisMismatch without C ReasonMirroredFrame, got %+v", resOnlyShift.Challenges)
	}

	// 2. Adding C->L ReasonMirroredFrame on FieldHorizontal enables mirrored alignment on FieldHorizontal
	//    while still honoring ReasonReferentShift on FieldObject.
	mirrCh := spec.Challenge{
		ChallengeID:      "ch-c-mirr-1",
		EpisodeID:        prim.EpisodeID,
		SourceCheck:      spec.SwitchThreeSixty,
		TargetRevisionID: prim.RevisionID,
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonMirroredFrame,
		ProposedValue:    "left",
		SupportingRefs:   []string{"obs-mirr"},
		ConflictingRefs:  []string{},
		RemainingRounds:  0,
		ReplyDeadline:    500,
	}
	resBoth, err := lateral.Evaluate(lateral.Input{
		Plan:                         plan,
		Observations:                 []spec.Observation{obsMain, obsMirr},
		Primary:                      prim,
		Alternate:                    &alt,
		PeerMessages:                 []spec.Challenge{refShift, mirrCh},
		TargetFields:                 []spec.EstimateField{spec.FieldObject, spec.FieldHorizontal},
		RequirePeerMirroredAlignment: true,
	})
	if err != nil {
		t.Fatalf("Evaluate(referent_shift + mirrored_frame): %v", err)
	}
	if _, ok := findChallenge(t, resBoth.Challenges, spec.FieldObject, spec.ReasonCorroboration); ok {
		t.Fatalf("expected FieldObject corroboration still suppressed, got %+v", resBoth.Challenges)
	}
	if _, ok := findChallenge(t, resBoth.Challenges, spec.FieldHorizontal, spec.ReasonCorroboration); !ok {
		t.Fatalf("expected FieldHorizontal ReasonCorroboration once C ReasonMirroredFrame delivered, got %+v", resBoth.Challenges)
	}
}
