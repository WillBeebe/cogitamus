package viewpoint_test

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
	"sync"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/viewpoint"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func basePlan(mask spec.ControlMask, mode spec.ReviewMode, edges []spec.ChallengeEdge) spec.RunPlan {
	plan := spec.ReferenceSampleEpisode().Plan
	plan.ControlMask = mask
	plan.ReviewMode = mode
	plan.ChallengeEdges = edges
	return plan
}

func makeObs(id, root string, turn int, frame fari.CoordinateFrame, parents, transforms []string, deps spec.DependencyLabels) spec.Observation {
	if len(transforms) == 0 && transforms == nil {
		transforms = []string{"raw_capture"}
	}
	return spec.Observation{
		ID:               id,
		SourceRoot:       root,
		ParentIDs:        parents,
		TransformLineage: transforms,
		EpisodeID:        "ep-viewpoint-test-01",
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
		EpisodeID:  "ep-viewpoint-test-01",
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

func findField(t *testing.T, res viewpoint.Result, field spec.EstimateField) viewpoint.FieldAssessment {
	t.Helper()
	for _, f := range res.Fields {
		if f.Field == field {
			return f
		}
	}
	t.Fatalf("missing FieldAssessment for %q", field)
	return viewpoint.FieldAssessment{}
}

func findChallenge(res viewpoint.Result, field spec.EstimateField) (spec.Challenge, bool) {
	for _, ch := range res.Challenges {
		if ch.TargetField == field {
			return ch, true
		}
	}
	return spec.Challenge{}, false
}

func TestMirroredHorizontalAndVerticalReconciliation(t *testing.T) {
	plan := basePlan(spec.ControlMask{Depth: true, Lateral: true, ThreeSixty: true}, spec.ReviewOverlapping, nil)
	depsMain := spec.DependencyLabels{Device: "cam-main", Service: "svc-main", ModelFamily: "qwen3-vl", Prompt: "p-turn"}
	depsAlt := spec.DependencyLabels{Device: "cam-alt", Service: "svc-alt", ModelFamily: "gpt-6", Prompt: "p-turn"}

	t.Run("missing_primary_horizontal_repaired_by_mirrored_alt", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 2, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAlt := makeObs("obs-alt", "root-alt", 2, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		prim := makeEst("est-p-2", 2, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "moving", "obs-main")
		alt := makeEst("est-a-2", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "moving", "obs-alt")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsAlt}, prim, alt)
		if err != nil {
			t.Fatalf("Compare failed: %v", err)
		}
		if !res.IndependentLineage || res.SharedOrigin || res.DistinctRoots != 2 {
			t.Fatalf("unexpected lineage summary: %+v", res)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		if !faH.Reconciled || faH.FailedClosed || faH.ReasonCode != spec.ReasonMirroredFrame {
			t.Fatalf("horizontal expected Reconciled+ReasonMirroredFrame, got %+v", faH)
		}
		if faH.ProposedValue != "right" || faH.RivalValue != "left" || faH.AlignedAltValue != "right" {
			t.Fatalf("horizontal alignment values mismatch: %+v", faH)
		}
		ch, ok := findChallenge(res, spec.FieldHorizontal)
		if !ok || ch.ReasonCode != spec.ReasonMirroredFrame || ch.ProposedValue != "right" || ch.RivalValue != "left" {
			t.Fatalf("unexpected horizontal challenge: (%+v, %v)", ch, ok)
		}
		if !slices.Equal(ch.SupportingRefs, []string{"obs-alt"}) || !slices.Equal(ch.ConflictingRefs, []string{"obs-main"}) {
			t.Fatalf("unexpected challenge refs: %+v", ch)
		}
		if err := viewpoint.ValidateChallenge(ch, viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain, obsAlt},
			Primary:      &prim,
			Alternate:    &alt,
		}); err != nil {
			t.Fatalf("ValidateChallenge rejected valid horizontal repair: %v", err)
		}
	})

	t.Run("disagreed_horizontal_reconciled_by_mirrored_alt", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAlt := makeObs("obs-alt", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		prim := makeEst("est-p-1", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		alt := makeEst("est-a-1", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-alt")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsAlt}, prim, alt)
		if err != nil {
			t.Fatalf("Compare failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		if !faH.Reconciled || faH.ReasonCode != spec.ReasonMirroredFrame || faH.ProposedValue != "left" || faH.RivalValue != "right" {
			t.Fatalf("reconciled horizontal disagreement mismatch: %+v", faH)
		}
		ch, ok := findChallenge(res, spec.FieldHorizontal)
		if !ok || len(ch.ConflictingRefs) != 0 {
			t.Fatalf("reconciled disagreement should have empty ConflictingRefs, got (%+v, %v)", ch, ok)
		}
	})

	t.Run("vertical_mirror_reconciliation_and_center_handling", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAltV := makeObs("obs-alt-v", "root-alt", 1, fari.FrameMirroredVertical, nil, []string{"raw_capture", "mirror_vertical"}, depsAlt)
		prim := makeEst("est-p-v", 1, spec.RolePrimary, "cup", "cup", "blue", "center", "top", "still", "obs-main")
		alt := makeEst("est-a-v", 1, spec.RoleAlternate, "cup", "cup", "blue", "center", "bottom", "still", "obs-alt-v")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsAltV}, prim, alt)
		if err != nil {
			t.Fatalf("Compare vertical failed: %v", err)
		}
		faV := findField(t, res, spec.FieldVertical)
		if !faV.Reconciled || faV.ReasonCode != spec.ReasonMirroredFrame || faV.ProposedValue != "top" || faV.RivalValue != "bottom" {
			t.Fatalf("vertical reconciliation mismatch: %+v", faV)
		}
		// Horizontal on FrameMirroredVertical directly agrees without mirror transform.
		faH := findField(t, res, spec.FieldHorizontal)
		if faH.Reconciled || faH.FailedClosed {
			t.Fatalf("horizontal on FrameMirroredVertical should directly agree without mirror: %+v", faH)
		}

		// Center on mirrored horizontal must NOT fail Challenge.Validate() with ProposedValue == RivalValue.
		obsAltH := makeObs("obs-alt-h", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		primMiss := makeEst("est-p-c", 1, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "center", "still", "obs-main")
		altCenter := makeEst("est-a-c", 1, spec.RoleAlternate, "cup", "cup", "blue", "center", "center", "still", "obs-alt-h")
		resCenter, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsAltH}, primMiss, altCenter)
		if err != nil {
			t.Fatalf("Compare center mirrored failed: %v", err)
		}
		chC, ok := findChallenge(resCenter, spec.FieldHorizontal)
		if !ok || chC.ProposedValue != "center" || chC.RivalValue != "" {
			t.Fatalf("mirrored center expected ProposedValue=center, RivalValue='', got (%+v, %v)", chC, ok)
		}
		if err := chC.Validate(); err != nil {
			t.Fatalf("mirrored center challenge invalid: %v", err)
		}
	})

	t.Run("primary_offline_nil_with_mirrored_alternate", func(t *testing.T) {
		obsAlt := makeObs("obs-alt", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		alt := makeEst("est-a-only", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-alt")
		res, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsAlt},
			Alternate:    &alt,
		})
		if err != nil {
			t.Fatalf("Evaluate primary nil failed: %v", err)
		}
		ch, ok := findChallenge(res, spec.FieldHorizontal)
		if !ok || ch.TargetRevisionID != alt.RevisionID || ch.ProposedValue != "right" || ch.ReasonCode != spec.ReasonMirroredFrame {
			t.Fatalf("primary-nil mirrored alternate mismatch: (%+v, %v)", ch, ok)
		}
	})
}

func TestMixedAxisAndZeroCrossAxisLeakage(t *testing.T) {
	plan := basePlan(spec.ControlMask{ThreeSixty: true}, spec.ReviewPrivate, nil)
	depsMain := spec.DependencyLabels{Device: "cam-main", Service: "svc-main", ModelFamily: "qwen3-vl"}
	depsAlt := spec.DependencyLabels{Device: "cam-alt", Service: "svc-alt", ModelFamily: "gpt-6"}

	obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)

	t.Run("rotated_180_reconciles_both_axes_when_aligned", func(t *testing.T) {
		obsRot := makeObs("obs-rot", "root-alt", 1, fari.FrameRotated180, nil, []string{"raw_capture", "rotate_180"}, depsAlt)
		prim := makeEst("est-p-rot", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		alt := makeEst("est-a-rot", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "top", "still", "obs-rot")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsRot}, prim, alt)
		if err != nil {
			t.Fatalf("Compare rotated_180 failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		faV := findField(t, res, spec.FieldVertical)
		if !faH.Reconciled || faH.ProposedValue != "left" || !faV.Reconciled || faV.ProposedValue != "bottom" {
			t.Fatalf("rotated_180 expected both H and V reconciled, got H=%+v V=%+v", faH, faV)
		}
	})

	t.Run("rotated_180_reconciles_h_while_failing_closed_on_v_conflict", func(t *testing.T) {
		obsRot := makeObs("obs-rot", "root-alt", 1, fari.FrameRotated180, nil, []string{"raw_capture", "rotate_180"}, depsAlt)
		prim := makeEst("est-p-mix", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		// Horizontal right -> left (agrees), Vertical bottom -> top (!= bottom, genuine conflict).
		alt := makeEst("est-a-mix", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-rot")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsRot}, prim, alt)
		if err != nil {
			t.Fatalf("Compare mixed rotated_180 failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		faV := findField(t, res, spec.FieldVertical)
		if !faH.Reconciled || faH.ReasonCode != spec.ReasonMirroredFrame {
			t.Fatalf("horizontal should reconcile, got %+v", faH)
		}
		if faV.Reconciled || !faV.FailedClosed || faV.ReasonCode != spec.ReasonUnresolvedRival {
			t.Fatalf("vertical must fail closed with ReasonUnresolvedRival, got %+v", faV)
		}
	})

	t.Run("horizontal_mirror_never_reconciles_vertical_disagreement", func(t *testing.T) {
		obsMirH := makeObs("obs-mir-h", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		prim := makeEst("est-p-leak", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "top", "still", "obs-main")
		alt := makeEst("est-a-leak", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-mir-h")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsMirH}, prim, alt)
		if err != nil {
			t.Fatalf("Compare cross-axis isolation failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		faV := findField(t, res, spec.FieldVertical)
		if !faH.Reconciled || faH.ReasonCode != spec.ReasonMirroredFrame {
			t.Fatalf("horizontal should reconcile, got %+v", faH)
		}
		if faV.Reconciled || !faV.FailedClosed || faV.ReasonCode != spec.ReasonUnresolvedRival {
			t.Fatalf("mirrored_horizontal must NEVER reflect vertical; expected fail-closed, got %+v", faV)
		}
	})

	t.Run("vertical_mirror_never_reconciles_horizontal_disagreement", func(t *testing.T) {
		obsMirV := makeObs("obs-mir-v", "root-alt", 1, fari.FrameMirroredVertical, nil, []string{"raw_capture", "mirror_vertical"}, depsAlt)
		prim := makeEst("est-p-vleak", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "top", "still", "obs-main")
		alt := makeEst("est-a-vleak", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-mir-v")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsMirV}, prim, alt)
		if err != nil {
			t.Fatalf("Compare vertical isolation failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		faV := findField(t, res, spec.FieldVertical)
		if !faV.Reconciled || faV.ReasonCode != spec.ReasonMirroredFrame {
			t.Fatalf("vertical should reconcile, got %+v", faV)
		}
		if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonUnresolvedRival {
			t.Fatalf("mirrored_vertical must NEVER reflect horizontal; expected fail-closed, got %+v", faH)
		}
	})

	t.Run("cross_axis_vocab_token_blocked_gracefully", func(t *testing.T) {
		obsMirH := makeObs("obs-mir-h", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		prim := makeEst("est-p-cross", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		prim.Horizontal = "bottom" // cross-axis vertical token leaked into Horizontal!
		alt := makeEst("est-a-cross", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-mir-h")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsMirH}, prim, alt)
		if err != nil {
			t.Fatalf("Compare cross-axis token failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		if faH.Reconciled || !faH.FailedClosed || !faH.CrossAxisBlocked || faH.ReasonCode != spec.ReasonRivalExplanation {
			t.Fatalf("expected CrossAxisBlocked+FailedClosed, got %+v", faH)
		}
		ch, ok := findChallenge(res, spec.FieldHorizontal)
		if !ok || ch.ProposedValue != "" || ch.RivalValue != "" {
			t.Fatalf("cross-axis challenge must remain valid without invalid tokens: (%+v, %v)", ch, ok)
		}
		if err := ch.Validate(); err != nil {
			t.Fatalf("cross-axis challenge failed Validate(): %v", err)
		}
	})
}

func TestSharedOriginRejection(t *testing.T) {
	plan := basePlan(spec.ControlMask{Lateral: true, ThreeSixty: true}, spec.ReviewOverlapping, nil)

	cases := []struct {
		name string
		obs  []spec.Observation
		pRef string
		aRef string
	}{
		{
			name: "mirrored_derivative_child_of_primary",
			obs: []spec.Observation{
				makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, spec.DependencyLabels{Device: "cam-1", Service: "svc-1"}),
				makeObs("obs-dup", "root-main", 1, fari.FrameMirroredHorizontal, []string{"obs-main"}, []string{"mirror_horizontal"}, spec.DependencyLabels{Device: "cam-2", Service: "svc-2"}),
			},
			pRef: "obs-main",
			aRef: "obs-dup",
		},
		{
			name: "same_source_root_distinct_obs_ids",
			obs: []spec.Observation{
				makeObs("obs-main", "root-shared", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, spec.DependencyLabels{Device: "cam-1"}),
				makeObs("obs-alt", "root-shared", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, spec.DependencyLabels{Device: "cam-2"}),
			},
			pRef: "obs-main",
			aRef: "obs-alt",
		},
		{
			name: "shared_with_dependency_link",
			obs: []spec.Observation{
				makeObs("obs-main", "root-1", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, spec.DependencyLabels{Device: "cam-1", Service: "svc-1"}),
				makeObs("obs-alt", "root-2", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, spec.DependencyLabels{Device: "cam-2", Service: "svc-2", SharedWith: []string{"obs-main"}}),
			},
			pRef: "obs-main",
			aRef: "obs-alt",
		},
		{
			name: "shared_device_despite_distinct_roots",
			obs: []spec.Observation{
				makeObs("obs-main", "root-1", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, spec.DependencyLabels{Device: "cam-shared", Service: "svc-1"}),
				makeObs("obs-alt", "root-2", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, spec.DependencyLabels{Device: "cam-shared", Service: "svc-2"}),
			},
			pRef: "obs-main",
			aRef: "obs-alt",
		},
		{
			name: "shared_service_despite_distinct_roots",
			obs: []spec.Observation{
				makeObs("obs-main", "root-1", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, spec.DependencyLabels{Device: "cam-1", Service: "svc-shared"}),
				makeObs("obs-alt", "root-2", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, spec.DependencyLabels{Device: "cam-2", Service: "svc-shared"}),
			},
			pRef: "obs-main",
			aRef: "obs-alt",
		},
		{
			name: "shared_model_family_and_prompt",
			obs: []spec.Observation{
				makeObs("obs-main", "root-1", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, spec.DependencyLabels{Device: "cam-1", Service: "svc-1", ModelFamily: "qwen3-vl", Prompt: "prompt-shared"}),
				makeObs("obs-alt", "root-2", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, spec.DependencyLabels{Device: "cam-2", Service: "svc-2", ModelFamily: "qwen3-vl", Prompt: "prompt-shared"}),
			},
			pRef: "obs-main",
			aRef: "obs-alt",
		},
		{
			name: "shared_upstream_description",
			obs: []spec.Observation{
				makeObs("obs-main", "root-1", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, spec.DependencyLabels{Device: "cam-1"}),
				makeObs("obs-alt", "root-2", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, spec.DependencyLabels{Device: "cam-2", UpstreamDescription: "derived-from-obs-main"}),
			},
			pRef: "obs-main",
			aRef: "obs-alt",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prim := makeEst("est-p-so", 1, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", tc.pRef)
			alt := makeEst("est-a-so", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", tc.aRef)

			res, err := viewpoint.Compare(plan, tc.obs, prim, alt)
			if err != nil {
				t.Fatalf("Compare(%s) failed: %v", tc.name, err)
			}
			if !res.SharedOrigin || res.IndependentLineage {
				t.Fatalf("%s expected SharedOrigin=true IndependentLineage=false, got %+v", tc.name, res)
			}
			faH := findField(t, res, spec.FieldHorizontal)
			if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonRivalExplanation {
				t.Fatalf("%s must fail closed without ReasonMirroredFrame, got %+v", tc.name, faH)
			}
			if faH.ProposedValue != "" {
				t.Fatalf("%s must not propose mirror repair on shared origin, got %q", tc.name, faH.ProposedValue)
			}
			// Verify ValidateChallenge rejects a forged ReasonMirroredFrame on shared origin.
			forged := spec.Challenge{
				ChallengeID:      "chal-forged-so",
				EpisodeID:        prim.EpisodeID,
				SourceCheck:      spec.SwitchThreeSixty,
				TargetRevisionID: prim.RevisionID,
				TargetField:      spec.FieldHorizontal,
				ReasonCode:       spec.ReasonMirroredFrame,
				ProposedValue:    "right",
				RivalValue:       "left",
				SupportingRefs:   []string{tc.aRef},
				ConflictingRefs:  []string{},
				RemainingRounds:  0,
				ReplyDeadline:    500,
			}
			if err := viewpoint.ValidateChallenge(forged, viewpoint.Input{
				Plan:         &plan,
				Observations: tc.obs,
				Primary:      &prim,
				Alternate:    &alt,
			}); !errors.Is(err, viewpoint.ErrChallengeRejected) {
				t.Fatalf("ValidateChallenge must reject forged mirrored_frame on shared origin, got %v", err)
			}
		})
	}

	t.Run("same_observation_id_with_disagreement_remains_valid_and_fails_closed", func(t *testing.T) {
		obsSame := makeObs("obs-same", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, spec.DependencyLabels{Device: "cam-1"})
		prim := makeEst("est-p-same", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-same")
		alt := makeEst("est-a-same", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-same")
		res, err := viewpoint.Compare(plan, []spec.Observation{obsSame}, prim, alt)
		if err != nil {
			t.Fatalf("Compare same obs id failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonUnresolvedRival {
			t.Fatalf("same obs disagreement expected ReasonUnresolvedRival, got %+v", faH)
		}
		ch, ok := findChallenge(res, spec.FieldHorizontal)
		if !ok {
			t.Fatal("expected challenge for same obs disagreement")
		}
		if err := ch.Validate(); err != nil {
			t.Fatalf("challenge SupportingRefs/ConflictingRefs must stay disjoint: %v", err)
		}
	})

	t.Run("upstream_description_token_boundary_obs1_vs_obs10", func(t *testing.T) {
		obs1 := makeObs("obs-1", "root-1", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, spec.DependencyLabels{Device: "cam-1", Service: "svc-1"})
		obs2 := makeObs("obs-2", "root-2", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, spec.DependencyLabels{Device: "cam-2", Service: "svc-2", UpstreamDescription: "note-about-obs-10"})
		prim := makeEst("est-p-b", 1, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", "obs-1")
		alt := makeEst("est-a-b", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-2")
		res, err := viewpoint.Compare(plan, []spec.Observation{obs1, obs2}, prim, alt)
		if err != nil {
			t.Fatalf("Compare boundary failed: %v", err)
		}
		if res.SharedOrigin || !res.IndependentLineage {
			t.Fatalf("obs-1 must not false-match obs-10 in UpstreamDescription: %+v", res)
		}
		if !findField(t, res, spec.FieldHorizontal).Reconciled {
			t.Fatal("expected independent mirrored repair when UpstreamDescription mentions obs-10 not obs-1")
		}
	})
}

func TestMissingAndExpiredAlternateFailClosed(t *testing.T) {
	plan := basePlan(spec.ControlMask{ThreeSixty: true}, spec.ReviewPrivate, nil)
	depsMain := spec.DependencyLabels{Device: "cam-1", Service: "svc-1"}
	depsAlt := spec.DependencyLabels{Device: "cam-2", Service: "svc-2"}
	obsMain := makeObs("obs-main", "root-main", 2, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
	prim := makeEst("est-p-2", 2, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", "obs-main")

	t.Run("alternate_obs_status_missing", func(t *testing.T) {
		obsMiss := makeObs("obs-miss", "root-alt", 2, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		obsMiss.Status = spec.ObsMissing
		alt := makeEst("est-a-miss", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-miss")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsMiss}, prim, alt)
		if err != nil {
			t.Fatalf("Compare missing alt failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonRivalExplanation || faH.ProposedValue != "" {
			t.Fatalf("missing alternate must fail closed, got %+v", faH)
		}
		ch, ok := findChallenge(res, spec.FieldHorizontal)
		if !ok || len(ch.SupportingRefs) != 0 || !slices.Equal(ch.ConflictingRefs, []string{"obs-miss"}) {
			t.Fatalf("missing alt challenge refs unexpected: (%+v, %v)", ch, ok)
		}
	})

	t.Run("alternate_obs_expired_by_eval_time", func(t *testing.T) {
		obsExp := makeObs("obs-exp", "root-alt", 2, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		obsExp.ExpiryTime = 250
		alt := makeEst("est-a-exp", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-exp")

		res, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:           &plan,
			Observations:   []spec.Observation{obsMain, obsExp},
			Primary:        &prim,
			Alternate:      &alt,
			EvaluationTime: 300,
		})
		if err != nil {
			t.Fatalf("Evaluate expired alt failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonRivalExplanation {
			t.Fatalf("expired alternate must fail closed, got %+v", faH)
		}
		// Ensure ValidateChallenge rejects forged repair referencing expired obs.
		forged := spec.Challenge{
			ChallengeID:      "chal-forged-exp",
			EpisodeID:        prim.EpisodeID,
			SourceCheck:      spec.SwitchThreeSixty,
			TargetRevisionID: prim.RevisionID,
			TargetField:      spec.FieldHorizontal,
			ReasonCode:       spec.ReasonMirroredFrame,
			ProposedValue:    "right",
			RivalValue:       "left",
			SupportingRefs:   []string{"obs-exp"},
			ConflictingRefs:  []string{},
			RemainingRounds:  0,
			ReplyDeadline:    500,
		}
		if err := viewpoint.ValidateChallenge(forged, viewpoint.Input{
			Plan:           &plan,
			Observations:   []spec.Observation{obsMain, obsExp},
			Primary:        &prim,
			Alternate:      &alt,
			EvaluationTime: 300,
		}); !errors.Is(err, viewpoint.ErrChallengeRejected) {
			t.Fatalf("expected ErrChallengeRejected on expired supporting_ref, got %v", err)
		}
	})

	t.Run("alternate_unlisted_ref_never_fabricates_source_ids", func(t *testing.T) {
		altGhost := makeEst("est-a-ghost", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-nonexistent")
		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain}, prim, altGhost)
		if err != nil {
			t.Fatalf("Compare unlisted alt ref failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonRivalExplanation {
			t.Fatalf("unlisted alt ref must fail closed, got %+v", faH)
		}
		for _, ch := range res.Challenges {
			if slices.Contains(ch.SupportingRefs, "obs-nonexistent") || slices.Contains(ch.ConflictingRefs, "obs-nonexistent") {
				t.Fatalf("challenge fabricated/leaked unlisted ref: %+v", ch)
			}
		}
	})

	t.Run("alternate_absent_with_valid_primary_preserves_primary_without_false_challenge", func(t *testing.T) {
		primValid := makeEst("est-p-ok", 2, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		res, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain},
			Primary:      &primValid,
			Alternate:    nil,
		})
		if err != nil {
			t.Fatalf("Evaluate A-offline failed: %v", err)
		}
		if len(res.Challenges) != 0 {
			t.Fatalf("A-offline healthy primary should emit 0 contradiction challenges, got %+v", res.Challenges)
		}
		if len(res.Rivals) == 0 {
			t.Fatal("expected rival unavailability diagnostics recorded in Result.Rivals")
		}
	})
}

func TestAmbiguousMetadataAndAbsentMirrorFailClosed(t *testing.T) {
	plan := basePlan(spec.ControlMask{ThreeSixty: true}, spec.ReviewPrivate, nil)
	depsMain := spec.DependencyLabels{Device: "cam-1", Service: "svc-1"}
	depsAlt := spec.DependencyLabels{Device: "cam-2", Service: "svc-2"}
	obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)

	t.Run("absent_reflection_metadata_alternate_camera_disagreement", func(t *testing.T) {
		obsAltUnmirrored := makeObs("obs-alt-unm", "root-alt", 1, fari.FrameAlternateCamera, nil, []string{"raw_capture"}, depsAlt)
		prim := makeEst("est-p-unm", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		alt := makeEst("est-a-unm", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-alt-unm")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsAltUnmirrored}, prim, alt)
		if err != nil {
			t.Fatalf("Compare unmirrored disagreement failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonUnresolvedRival {
			t.Fatalf("absent mirror metadata must fail closed with ReasonUnresolvedRival, got %+v", faH)
		}
		if faH.Rival == nil || faH.Rival.TransformedAltValue != "left" || faH.Rival.ExplicitFrameMetadata {
			t.Fatalf("expected counterfactual ReflectHorizontal hypothesis with ExplicitFrameMetadata=false, got %+v", faH.Rival)
		}
	})

	ambigCases := []struct {
		name string
		obs  []spec.Observation
		aRef string
	}{
		{
			name: "frame_unknown",
			obs: []spec.Observation{
				obsMain,
				makeObs("obs-unk", "root-alt", 1, fari.FrameUnknown, nil, []string{"raw_capture"}, depsAlt),
			},
			aRef: "obs-unk",
		},
		{
			name: "empty_transform_lineage",
			obs: []spec.Observation{
				obsMain,
				makeObs("obs-empty-tl", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{}, depsAlt),
			},
			aRef: "obs-empty-tl",
		},
		{
			name: "contradictory_transform_mirror_vertical_on_mirrored_horizontal",
			obs: []spec.Observation{
				obsMain,
				makeObs("obs-bad-tl", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_vertical"}, depsAlt),
			},
			aRef: "obs-bad-tl",
		},
		{
			name: "double_mirror_cancels_out_contradicting_frame",
			obs: []spec.Observation{
				obsMain,
				makeObs("obs-dbl-tl", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal", "mirror_horizontal"}, depsAlt),
			},
			aRef: "obs-dbl-tl",
		},
		{
			name: "deceptive_child_drops_mirror_without_align",
			obs: []spec.Observation{
				obsMain,
				makeObs("obs-alt-parent", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt),
				makeObs("obs-alt-child", "root-alt", 1, fari.FrameMainCamera, []string{"obs-alt-parent"}, []string{"copy_record"}, depsAlt),
			},
			aRef: "obs-alt-child",
		},
		{
			name: "mixed_diamond_parents_without_rectify",
			obs: []spec.Observation{
				obsMain,
				makeObs("obs-a0", "root-alt", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsAlt),
				makeObs("obs-a1", "root-alt", 1, fari.FrameMirroredHorizontal, []string{"obs-a0"}, []string{"mirror_horizontal"}, depsAlt),
				makeObs("obs-a2", "root-alt", 1, fari.FrameMainCamera, []string{"obs-a0"}, []string{"copy_record"}, depsAlt),
				makeObs("obs-amix", "root-alt", 1, fari.FrameMirroredHorizontal, []string{"obs-a1", "obs-a2"}, []string{"merge"}, depsAlt),
			},
			aRef: "obs-amix",
		},
		{
			name: "ambiguous_transform_token",
			obs: []spec.Observation{
				obsMain,
				makeObs("obs-ambig-tok", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "uncalibrated"}, depsAlt),
			},
			aRef: "obs-ambig-tok",
		},
	}

	for _, tc := range ambigCases {
		t.Run(tc.name, func(t *testing.T) {
			prim := makeEst("est-p-amb", 1, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", "obs-main")
			alt := makeEst("est-a-amb", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", tc.aRef)

			res, err := viewpoint.Compare(plan, tc.obs, prim, alt)
			if err != nil {
				t.Fatalf("Compare(%s) failed: %v", tc.name, err)
			}
			faH := findField(t, res, spec.FieldHorizontal)
			if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonRivalExplanation || faH.ProposedValue != "" {
				t.Fatalf("%s must fail closed with ReasonRivalExplanation, got %+v", tc.name, faH)
			}
		})
	}

	t.Run("require_explicit_transform_rejects_raw_capture_only_mirrored_frame", func(t *testing.T) {
		obsRawOnly := makeObs("obs-raw-mir", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture"}, depsAlt)
		prim := makeEst("est-p-strict", 1, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", "obs-main")
		alt := makeEst("est-a-strict", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-raw-mir")

		res, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:                     &plan,
			Observations:             []spec.Observation{obsMain, obsRawOnly},
			Primary:                  &prim,
			Alternate:                &alt,
			RequireExplicitTransform: true,
		})
		if err != nil {
			t.Fatalf("Evaluate RequireExplicitTransform failed: %v", err)
		}
		faH := findField(t, res, spec.FieldHorizontal)
		if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonRivalExplanation {
			t.Fatalf("RequireExplicitTransform must reject raw_capture-only mirrored frame, got %+v", faH)
		}
	})
}

func TestReferentShiftAndReversedOrder(t *testing.T) {
	plan := basePlan(spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}, spec.ReviewOverlapping, nil)
	depsMain := spec.DependencyLabels{Device: "cam-1", Service: "svc-1"}
	depsAlt := spec.DependencyLabels{Device: "cam-2", Service: "svc-2"}

	t.Run("referent_shift_blocks_mirrored_reconciliation", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAlt := makeObs("obs-alt", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		prim := makeEst("est-p-ref", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		alt := makeEst("est-a-ref", 1, spec.RoleAlternate, "mug", "mug", "blue", "right", "bottom", "still", "obs-alt")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsAlt}, prim, alt)
		if err != nil {
			t.Fatalf("Compare referent shift failed: %v", err)
		}
		if !res.ReferentShifted {
			t.Fatal("expected ReferentShifted=true")
		}
		faH := findField(t, res, spec.FieldHorizontal)
		if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonReferentShift {
			t.Fatalf("referent shift must block mirror reconciliation on horizontal, got %+v", faH)
		}
		chObj, ok := findChallenge(res, spec.FieldObject)
		if !ok || chObj.ReasonCode != spec.ReasonReferentShift {
			t.Fatalf("expected ReasonReferentShift challenge on FieldObject, got (%+v, %v)", chObj, ok)
		}
	})

	t.Run("instance_subject_id_with_object_not_falsely_flagged", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAlt := makeObs("obs-alt", "root-alt", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		prim := makeEst("est-p-inst", 1, spec.RolePrimary, "cup-1", "cup", "blue", "left", "bottom", "still", "obs-main")
		alt := makeEst("est-a-inst", 1, spec.RoleAlternate, "cup-1", "cup", "blue", "right", "bottom", "still", "obs-alt")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsAlt}, prim, alt)
		if err != nil {
			t.Fatalf("Compare instance subject failed: %v", err)
		}
		if res.ReferentShifted || !findField(t, res, spec.FieldHorizontal).Reconciled {
			t.Fatalf("matching instance subject cup-1 should not trigger ReferentShift: %+v", res)
		}
	})

	t.Run("explicit_reversed_order_discriminated_vs_synchronized_unresolved", func(t *testing.T) {
		// 1. Explicit TransformLineage reverse_order with independent lineage -> ReasonReversedOrder.
		obsMain := makeObs("obs-main", "root-main", 2, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAltRev := makeObs("obs-alt-rev", "root-alt", 2, fari.FrameAlternateCamera, nil, []string{"raw_capture", "reverse_order"}, depsAlt)
		prim := makeEst("est-p-ord", 2, spec.RolePrimary, "cup", "cup", "blue", "right", "top", "raised", "obs-main")
		alt := makeEst("est-a-ord", 2, spec.RoleAlternate, "cup", "cup", "blue", "right", "top", "lowered", "obs-alt-rev")

		res, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsAltRev}, prim, alt)
		if err != nil {
			t.Fatalf("Compare explicit reverse_order failed: %v", err)
		}
		if !res.OrderReversed {
			t.Fatal("expected OrderReversed=true")
		}
		chAct, ok := findChallenge(res, spec.FieldAction)
		if !ok || chAct.ReasonCode != spec.ReasonReversedOrder || chAct.ProposedValue != "raised" || chAct.RivalValue != "lowered" {
			t.Fatalf("expected ReasonReversedOrder discriminating raised vs lowered, got (%+v, %v)", chAct, ok)
		}

		// 2. Synchronized opposite action WITHOUT order metadata -> ReasonUnresolvedRival (fail closed).
		obsAltSync := makeObs("obs-alt-sync", "root-alt", 2, fari.FrameAlternateCamera, nil, []string{"raw_capture"}, depsAlt)
		altSync := makeEst("est-a-sync", 2, spec.RoleAlternate, "cup", "cup", "blue", "right", "top", "lowered", "obs-alt-sync")
		resSync, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsAltSync}, prim, altSync)
		if err != nil {
			t.Fatalf("Compare sync opposite action failed: %v", err)
		}
		chSync, ok := findChallenge(resSync, spec.FieldAction)
		if !ok || chSync.ReasonCode != spec.ReasonUnresolvedRival {
			t.Fatalf("synchronized opposite action without order metadata expected ReasonUnresolvedRival, got (%+v, %v)", chSync, ok)
		}

		// 3. Causal time inversion in parent->child DAG blocks ReasonMirroredFrame on that DAG.
		obsParentLate := makeObs("obs-p-late", "root-alt", 3, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsAlt)
		obsParentLate.AcquisitionTime = 900
		obsChildEarly := makeObs("obs-c-early", "root-alt", 2, fari.FrameMirroredHorizontal, []string{"obs-p-late"}, []string{"mirror_horizontal"}, depsAlt)
		obsChildEarly.AcquisitionTime = 200
		primMiss := makeEst("est-p-inv", 2, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", "obs-main")
		altInv := makeEst("est-a-inv", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-c-early")

		resInv, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsParentLate, obsChildEarly}, primMiss, altInv)
		if err != nil {
			t.Fatalf("Compare causal DAG inversion failed: %v", err)
		}
		if !resInv.OrderReversed {
			t.Fatal("expected OrderReversed=true on parent>child AcquisitionTime/Turn inversion")
		}
		if findField(t, resInv, spec.FieldHorizontal).Reconciled {
			t.Fatal("causally inverted alternate DAG must not reconcile via ReasonMirroredFrame")
		}

		// 4. Multi-turn trajectory reversal: synchronized vs asynchronous.
		priorP := makeEst("est-p-t1", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "moving", "obs-main")
		priorA := makeEst("est-a-t1", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "moving", "obs-alt-sync")
		primT2 := makeEst("est-p-t2", 2, spec.RolePrimary, "cup", "cup", "blue", "right", "bottom", "moving", "obs-main")
		altT2 := makeEst("est-a-t2", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "moving", "obs-alt-sync")
		resTraj, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:           &plan,
			Observations:   []spec.Observation{obsMain, obsAltSync},
			Primary:        &primT2,
			Alternate:      &altT2,
			PriorPrimary:   []spec.Estimate{priorP},
			PriorAlternate: []spec.Estimate{priorA},
		})
		if err != nil {
			t.Fatalf("Evaluate trajectory reversal failed: %v", err)
		}
		if chTraj, ok := findChallenge(resTraj, spec.FieldHorizontal); !ok || chTraj.ReasonCode != spec.ReasonUnresolvedRival {
			t.Fatalf("synchronized trajectory reversal expected ReasonUnresolvedRival, got (%+v, %v)", chTraj, ok)
		}
	})
}

func TestPass2PeersDisabledBudgetsGoldenDeterminismAndRace(t *testing.T) {
	// 1. Disabled switch emits zero challenges.
	planOff := basePlan(spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: false}, spec.ReviewPrivate, nil)
	ep := spec.ReferenceSampleEpisode()
	resOff, err := viewpoint.Evaluate(viewpoint.Input{
		Plan:         &planOff,
		Observations: ep.Observations,
		Primary:      &ep.Estimates[0],
		Alternate:    &ep.Estimates[1],
	})
	if err != nil {
		t.Fatalf("Evaluate disabled failed: %v", err)
	}
	if !resOff.Disabled || len(resOff.Challenges) != 0 {
		t.Fatalf("disabled switch must emit 0 challenges, got %+v", resOff)
	}

	// 2. Private review rejects PeerChallenges.
	planPriv := basePlan(spec.ControlMask{Depth: true, ThreeSixty: true}, spec.ReviewPrivate, nil)
	if _, err := viewpoint.Evaluate(viewpoint.Input{
		Plan:           &planPriv,
		Observations:   ep.Observations,
		Primary:        &ep.Estimates[0],
		Alternate:      &ep.Estimates[1],
		PeerChallenges: ep.Challenges[:1],
	}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for PeerChallenges in ReviewPrivate, got %v", err)
	}

	// 3. Moving-cup golden fixture parity across all 6 turns and Pass 2 peer echoes.
	fix, err := fari.LoadGoldenFixture("../../fari/testdata/moving_cup_golden.json")
	if err != nil {
		t.Fatalf("LoadGoldenFixture: %v", err)
	}
	primByTurn := make(map[int]*spec.Estimate)
	altByTurn := make(map[int]*spec.Estimate)
	for i := range fix.Episode.Estimates {
		est := &fix.Episode.Estimates[i]
		if est.Role == spec.RolePrimary {
			primByTurn[est.Turn] = est
		} else if est.Role == spec.RoleAlternate {
			altByTurn[est.Turn] = est
		}
	}
	// Turn 2 with Pass-2 peer challenge chal-t2-l-dup-echo (blocks obs-t2-dup, keeps obs-t2-alt valid).
	resT2, err := viewpoint.Evaluate(viewpoint.Input{
		Plan:           &fix.Episode.Plan,
		Pass:           2,
		Observations:   fix.Episode.Observations,
		Primary:        primByTurn[2],
		Alternate:      altByTurn[2],
		PeerChallenges: fix.Episode.Challenges[:2], // D missing_dependency + L shared_origin_echo on obs-t2-dup
	})
	if err != nil {
		t.Fatalf("Evaluate golden Turn 2 Pass 2 failed: %v", err)
	}
	if ch, ok := findChallenge(resT2, spec.FieldHorizontal); !ok || ch.ReasonCode != spec.ReasonMirroredFrame || ch.ProposedValue != "right" || ch.RemainingRounds != 0 {
		t.Fatalf("golden Turn 2 Pass 2 mismatch: (%+v, %v)", ch, ok)
	}

	// If L instead flags obs-t2-alt as shared_origin_echo, Switch C fails closed on Pass 2!
	badAltEcho := fix.Episode.Challenges[1]
	badAltEcho.SupportingRefs = []string{"obs-t2-main"}
	badAltEcho.ConflictingRefs = []string{"obs-t2-alt"}
	resT2Blocked, err := viewpoint.Evaluate(viewpoint.Input{
		Plan:           &fix.Episode.Plan,
		Pass:           2,
		Observations:   fix.Episode.Observations,
		Primary:        primByTurn[2],
		Alternate:      altByTurn[2],
		PeerChallenges: []spec.Challenge{badAltEcho},
	})
	if err != nil {
		t.Fatalf("Evaluate golden Turn 2 blocked peer failed: %v", err)
	}
	if findField(t, resT2Blocked, spec.FieldHorizontal).Reconciled {
		t.Fatal("peer shared_origin_echo on obs-t2-alt must block mirror reconciliation")
	}

	// Turn 4 (alt missing, primary center flicker) must emit 0 contradiction challenges.
	resT4, err := viewpoint.Evaluate(viewpoint.Input{
		Plan:         &fix.Episode.Plan,
		Observations: fix.Episode.Observations,
		Primary:      primByTurn[4],
		Alternate:    altByTurn[4],
	})
	if err != nil {
		t.Fatalf("Evaluate golden Turn 4 failed: %v", err)
	}
	if len(resT4.Challenges) != 0 {
		t.Fatalf("golden Turn 4 expected 0 challenges, got %+v", resT4.Challenges)
	}

	// 4. Budget bounding + long RevisionID ChallengeID cap + shuffled determinism + concurrent -race.
	obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, spec.DependencyLabels{Device: "d1"})
	obsRot := makeObs("obs-rot", "root-alt", 1, fari.FrameRotated180, nil, []string{"raw_capture", "rotate_180"}, spec.DependencyLabels{Device: "d2"})
	longPrim := makeEst(strings.Repeat("p", 120), 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
	altRot := makeEst("est-a-rot", 1, spec.RoleAlternate, "cup", "cup", "blue", "right", "top", "still", "obs-rot")

	resCap, err := viewpoint.Evaluate(viewpoint.Input{
		Plan:          &planPriv,
		Observations:  []spec.Observation{obsMain, obsRot},
		Primary:       &longPrim,
		Alternate:     &altRot,
		MaxChallenges: 1,
	})
	if err != nil {
		t.Fatalf("Evaluate MaxChallenges=1 failed: %v", err)
	}
	if !resCap.BoundedByBudget || len(resCap.Challenges) != 1 || resCap.SuppressedChallenges != 1 {
		t.Fatalf("MaxChallenges=1 bounding mismatch: %+v", resCap)
	}
	if len(resCap.Challenges[0].ChallengeID) > spec.MaxIDLen || !spec.IsValidID(resCap.Challenges[0].ChallengeID) {
		t.Fatalf("ChallengeID length/format invalid: %q", resCap.Challenges[0].ChallengeID)
	}

	// Shuffled Observations determinism + concurrency under -race.
	revObs := slices.Clone(fix.Episode.Observations)
	slices.Reverse(revObs)
	refA, err := viewpoint.Evaluate(viewpoint.Input{
		Plan:         &fix.Episode.Plan,
		Observations: fix.Episode.Observations,
		Primary:      primByTurn[2],
		Alternate:    altByTurn[2],
	})
	if err != nil {
		t.Fatal(err)
	}
	wantBytes, _ := json.Marshal(refA)

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := range 16 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			obsIn := fix.Episode.Observations
			if idx%2 == 1 {
				obsIn = revObs
			}
			got, err := viewpoint.Evaluate(viewpoint.Input{
				Plan:         &fix.Episode.Plan,
				Observations: obsIn,
				Primary:      primByTurn[2],
				Alternate:    altByTurn[2],
			})
			if err != nil {
				errs <- err
				return
			}
			gotBytes, _ := json.Marshal(got)
			if !bytes.Equal(wantBytes, gotBytes) {
				errs <- errors.New("non-deterministic Evaluate output")
				return
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent determinism failed: %v", err)
	}

	// 5. Direct ConstructRival and VerifyTransformLineage tests.
	rH := viewpoint.ConstructRival(spec.FieldHorizontal, "left", "right", fari.FrameMainCamera, fari.FrameMirroredHorizontal)
	if rH.Outcome != viewpoint.RivalReconciled || rH.TransformedAltValue != "left" || rH.ReasonCode != spec.ReasonMirroredFrame {
		t.Fatalf("ConstructRival horizontal mismatch: %+v", rH)
	}
	rV := viewpoint.ConstructRival(spec.FieldVertical, "top", "bottom", fari.FrameMainCamera, fari.FrameMirroredVertical)
	if rV.Outcome != viewpoint.RivalReconciled || rV.TransformedAltValue != "top" || rV.ReasonCode != spec.ReasonMirroredFrame {
		t.Fatalf("ConstructRival vertical mismatch: %+v", rV)
	}
	fd, err := viewpoint.VerifyTransformLineage(fix.Episode.Observations, "obs-t2-alt", 200)
	if err != nil || !fd.FrameConsistent || !fd.HorizMirrored || fd.VertMirrored || !fd.LineageValid {
		t.Fatalf("VerifyTransformLineage(obs-t2-alt) unexpected: (%+v, %v)", fd, err)
	}
}

func TestAdditionalEdgeCasesAndValidateChallenge(t *testing.T) {
	plan := basePlan(spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}, spec.ReviewOverlapping, nil)
	depsMain := spec.DependencyLabels{Device: "cam-1", Service: "svc-1"}
	depsAlt := spec.DependencyLabels{Device: "cam-2", Service: "svc-2"}

	t.Run("unrectified_mirrored_primary_and_mixed_primary_refs_fail_closed", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsMirP := makeObs("obs-mir-p", "root-main", 1, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsMain)

		primMir := makeEst("est-p-mir", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-mir-p")
		resMirP, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMirP},
			Primary:      &primMir,
		})
		if err != nil {
			t.Fatalf("Evaluate mirrored primary failed: %v", err)
		}
		faH := findField(t, resMirP, spec.FieldHorizontal)
		if faH.Reconciled || !faH.FailedClosed || faH.ReasonCode != spec.ReasonRivalExplanation {
			t.Fatalf("unrectified mirrored primary must fail closed, got %+v", faH)
		}

		// Primary mixing main_camera and mirrored_horizontal refs.
		primMixed := makeEst("est-p-mixrefs", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main", "obs-mir-p")
		resMixed, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain, obsMirP},
			Primary:      &primMixed,
		})
		if err != nil {
			t.Fatalf("Evaluate mixed primary refs failed: %v", err)
		}
		if !findField(t, resMixed, spec.FieldHorizontal).FailedClosed {
			t.Fatal("mixed-frame primary SourceRefs must fail closed")
		}
	})

	t.Run("unknown_primary_with_expired_turn_alternate_and_nil_alt_estimate", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 4, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsExpAlt := makeObs("obs-t4-exp-alt", "root-alt", 4, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		obsExpAlt.Status = spec.ObsExpired
		primMiss := makeEst("est-p-miss4", 4, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", "obs-main")

		res, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain, obsExpAlt},
			Primary:      &primMiss,
			Alternate:    nil,
		})
		if err != nil {
			t.Fatalf("Evaluate nil alt with unknown primary failed: %v", err)
		}
		ch, ok := findChallenge(res, spec.FieldHorizontal)
		if !ok || ch.ReasonCode != spec.ReasonRivalExplanation || !slices.Equal(ch.ConflictingRefs, []string{"obs-t4-exp-alt"}) {
			t.Fatalf("expected ReasonRivalExplanation citing expired obs-t4-exp-alt, got (%+v, %v)", ch, ok)
		}
	})

	t.Run("referent_shift_variants_and_order_reversal_variants", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 2, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAlt := makeObs("obs-alt", "root-alt", 2, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		prim := makeEst("est-p-2", 2, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "raised", "obs-main")
		alt := makeEst("est-a-2", 2, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "raised", "obs-alt")

		// TargetSubject mismatch.
		resTS, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:          &plan,
			Observations:  []spec.Observation{obsMain, obsAlt},
			Primary:       &prim,
			Alternate:     &alt,
			TargetSubject: "bottle",
		})
		if err != nil || !resTS.ReferentShifted {
			t.Fatalf("TargetSubject mismatch expected ReferentShifted=true, got (%+v, %v)", resTS, err)
		}

		// ObservationSubjects mismatch.
		resOS, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:                &plan,
			Observations:        []spec.Observation{obsMain, obsAlt},
			Primary:             &prim,
			Alternate:           &alt,
			ObservationSubjects: map[string]string{"obs-alt": "bowl"},
		})
		if err != nil || !resOS.ReferentShifted {
			t.Fatalf("ObservationSubjects mismatch expected ReferentShifted=true, got (%+v, %v)", resOS, err)
		}

		// Temporal referent shift across PriorPrimary.
		priorWrongSubj := makeEst("est-p-1", 1, spec.RolePrimary, "mug", "mug", "blue", "left", "bottom", "still", "obs-main")
		resPriorSubj, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain, obsAlt},
			Primary:      &prim,
			Alternate:    &alt,
			PriorPrimary: []spec.Estimate{priorWrongSubj},
		})
		if err != nil || !resPriorSubj.ReferentShifted {
			t.Fatalf("PriorPrimary subject shift expected ReferentShifted=true, got (%+v, %v)", resPriorSubj, err)
		}

		// Pass-2 peer ReasonReferentShift with authorized L->C edge (and rejected without edge).
		peerShift := spec.Challenge{
			ChallengeID:      "chal-l-shift",
			EpisodeID:        prim.EpisodeID,
			SourceCheck:      spec.SwitchLateral,
			TargetRevisionID: prim.RevisionID,
			TargetField:      spec.FieldObject,
			ReasonCode:       spec.ReasonReferentShift,
			SupportingRefs:   []string{"obs-alt"},
			ConflictingRefs:  []string{"obs-main"},
			RemainingRounds:  0,
			ReplyDeadline:    500,
		}
		planWithLC := basePlan(spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}, spec.ReviewOverlapping, []spec.ChallengeEdge{
			{From: spec.SwitchLateral, To: spec.SwitchThreeSixty},
		})
		resPeerShift, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:           &planWithLC,
			Pass:           2,
			Observations:   []spec.Observation{obsMain, obsAlt},
			Primary:        &prim,
			Alternate:      &alt,
			PeerChallenges: []spec.Challenge{peerShift},
		})
		if err != nil || !resPeerShift.ReferentShifted || findField(t, resPeerShift, spec.FieldHorizontal).Reconciled {
			t.Fatalf("Pass-2 peer ReasonReferentShift must block mirror reconciliation, got (%+v, %v)", resPeerShift, err)
		}
		// Without an L->C edge in ChallengeEdges, unauthorized peer challenge is ignored.
		resUnauthPeer, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:           &plan,
			Pass:           2,
			Observations:   []spec.Observation{obsMain, obsAlt},
			Primary:        &prim,
			Alternate:      &alt,
			PeerChallenges: []spec.Challenge{peerShift},
		})
		if err != nil || resUnauthPeer.ReferentShifted || !findField(t, resUnauthPeer, spec.FieldHorizontal).Reconciled {
			t.Fatalf("unauthorized peer challenge without L->C edge must be ignored, got (%+v, %v)", resUnauthPeer, err)
		}

		// Asynchronous AcquisitionTime explaining raised vs lowered -> ReasonReversedOrder.
		obsOldAlt := makeObs("obs-alt-t1", "root-alt", 1, fari.FrameAlternateCamera, nil, []string{"raw_capture"}, depsAlt)
		altLowered := makeEst("est-a-t1-low", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "lowered", "obs-alt-t1")
		resAsync, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsOldAlt}, prim, altLowered)
		if err != nil || !resAsync.OrderReversed {
			t.Fatalf("asynchronous acquisition time opposite action expected OrderReversed=true, got (%+v, %v)", resAsync, err)
		}
		if ch, ok := findChallenge(resAsync, spec.FieldAction); !ok || ch.ReasonCode != spec.ReasonReversedOrder {
			t.Fatalf("expected ReasonReversedOrder on asynchronous action opposite, got (%+v, %v)", ch, ok)
		}

		// PriorPrimary EventTime inversion -> ReasonReversedOrder.
		priorLate := makeEst("est-p-t1-late", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		priorLate.EventTime = 900
		resPriorTime, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain},
			Primary:      &prim,
			PriorPrimary: []spec.Estimate{priorLate},
		})
		if err != nil || !resPriorTime.OrderReversed {
			t.Fatalf("PriorPrimary EventTime > Primary EventTime expected OrderReversed=true, got (%+v, %v)", resPriorTime, err)
		}

		// reverse_order on shared-origin fails closed as ReasonRivalExplanation.
		obsSharedRev := makeObs("obs-shared-rev", "root-main", 2, fari.FrameAlternateCamera, []string{"obs-main"}, []string{"reverse_order"}, depsAlt)
		altSharedRev := makeEst("est-a-shrev", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "lowered", "obs-shared-rev")
		resSharedRev, err := viewpoint.Compare(plan, []spec.Observation{obsMain, obsSharedRev}, prim, altSharedRev)
		if err != nil {
			t.Fatalf("Compare shared reverse_order failed: %v", err)
		}
		if ch, ok := findChallenge(resSharedRev, spec.FieldAction); !ok || ch.ReasonCode != spec.ReasonRivalExplanation {
			t.Fatalf("shared-origin reverse_order must fail closed as ReasonRivalExplanation, got (%+v, %v)", ch, ok)
		}
	})

	t.Run("all_golden_turns_and_reference_sample_episode", func(t *testing.T) {
		ep := spec.ReferenceSampleEpisode()
		resSample, err := viewpoint.Compare(ep.Plan, ep.Observations, ep.Estimates[0], ep.Estimates[1])
		if err != nil {
			t.Fatalf("Compare ReferenceSampleEpisode failed: %v", err)
		}
		if ch, ok := findChallenge(resSample, spec.FieldHorizontal); !ok || ch.ReasonCode != spec.ReasonMirroredFrame || ch.ProposedValue != "right" {
			t.Fatalf("ReferenceSampleEpisode expected mirrored right repair, got (%+v, %v)", ch, ok)
		}

		fix, err := fari.LoadGoldenFixture("../../fari/testdata/moving_cup_golden.json")
		if err != nil {
			t.Fatalf("LoadGoldenFixture: %v", err)
		}
		primByTurn := make(map[int]*spec.Estimate)
		altByTurn := make(map[int]*spec.Estimate)
		for i := range fix.Episode.Estimates {
			e := &fix.Episode.Estimates[i]
			if e.Role == spec.RolePrimary {
				primByTurn[e.Turn] = e
			} else if e.Role == spec.RoleAlternate {
				altByTurn[e.Turn] = e
			}
		}
		for _, turn := range []int{1, 2, 3, 5, 6} {
			res, err := viewpoint.Evaluate(viewpoint.Input{
				Plan:         &fix.Episode.Plan,
				Observations: fix.Episode.Observations,
				Primary:      primByTurn[turn],
				Alternate:    altByTurn[turn],
			})
			if err != nil {
				t.Fatalf("golden turn %d Evaluate failed: %v", turn, err)
			}
			faH := findField(t, res, spec.FieldHorizontal)
			if !faH.Reconciled || faH.ReasonCode != spec.ReasonMirroredFrame {
				t.Fatalf("golden turn %d expected horizontal ReasonMirroredFrame reconciliation, got %+v", turn, faH)
			}
		}
	})

	t.Run("validate_challenge_rejects_all_invalid_claims", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 2, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAlt := makeObs("obs-alt", "root-alt", 2, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		prim := makeEst("est-p-vc", 2, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", "obs-main")
		alt := makeEst("est-a-vc", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-alt")
		in := viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain, obsAlt},
			Primary:      &prim,
			Alternate:    &alt,
		}

		badCases := []struct {
			name string
			ch   spec.Challenge
		}{
			{
				name: "wrong_way_mirror_repair",
				ch: spec.Challenge{
					ChallengeID: "c-bad-1", EpisodeID: prim.EpisodeID, SourceCheck: spec.SwitchThreeSixty,
					TargetRevisionID: prim.RevisionID, TargetField: spec.FieldHorizontal, ReasonCode: spec.ReasonMirroredFrame,
					ProposedValue: "left", SupportingRefs: []string{"obs-alt"}, ConflictingRefs: []string{}, RemainingRounds: 0, ReplyDeadline: 500,
				},
			},
			{
				name: "fabricated_supporting_ref",
				ch: spec.Challenge{
					ChallengeID: "c-bad-2", EpisodeID: prim.EpisodeID, SourceCheck: spec.SwitchThreeSixty,
					TargetRevisionID: prim.RevisionID, TargetField: spec.FieldHorizontal, ReasonCode: spec.ReasonMirroredFrame,
					ProposedValue: "right", SupportingRefs: []string{"obs-fabricated"}, ConflictingRefs: []string{}, RemainingRounds: 0, ReplyDeadline: 500,
				},
			},
			{
				name: "non_spatial_mirrored_frame",
				ch: spec.Challenge{
					ChallengeID: "c-bad-3", EpisodeID: prim.EpisodeID, SourceCheck: spec.SwitchThreeSixty,
					TargetRevisionID: prim.RevisionID, TargetField: spec.FieldColor, ReasonCode: spec.ReasonMirroredFrame,
					ProposedValue: "blue", SupportingRefs: []string{"obs-alt"}, ConflictingRefs: []string{}, RemainingRounds: 0, ReplyDeadline: 500,
				},
			},
			{
				name: "spurious_fail_closed_on_reconciled_field",
				ch: spec.Challenge{
					ChallengeID: "c-bad-4", EpisodeID: prim.EpisodeID, SourceCheck: spec.SwitchThreeSixty,
					TargetRevisionID: prim.RevisionID, TargetField: spec.FieldHorizontal, ReasonCode: spec.ReasonRivalExplanation,
					SupportingRefs: []string{"obs-alt"}, ConflictingRefs: []string{}, RemainingRounds: 0, ReplyDeadline: 500,
				},
			},
			{
				name: "spurious_reversed_order",
				ch: spec.Challenge{
					ChallengeID: "c-bad-5", EpisodeID: prim.EpisodeID, SourceCheck: spec.SwitchThreeSixty,
					TargetRevisionID: prim.RevisionID, TargetField: spec.FieldAction, ReasonCode: spec.ReasonReversedOrder,
					SupportingRefs: []string{"obs-alt"}, ConflictingRefs: []string{}, RemainingRounds: 0, ReplyDeadline: 500,
				},
			},
			{
				name: "spurious_referent_shift",
				ch: spec.Challenge{
					ChallengeID: "c-bad-6", EpisodeID: prim.EpisodeID, SourceCheck: spec.SwitchThreeSixty,
					TargetRevisionID: prim.RevisionID, TargetField: spec.FieldObject, ReasonCode: spec.ReasonReferentShift,
					SupportingRefs: []string{"obs-alt"}, ConflictingRefs: []string{}, RemainingRounds: 0, ReplyDeadline: 500,
				},
			},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				if err := viewpoint.ValidateChallenge(tc.ch, in); !errors.Is(err, viewpoint.ErrChallengeRejected) {
					t.Fatalf("%s expected ErrChallengeRejected, got %v", tc.name, err)
				}
			})
		}
	})
}

func TestReworkRegressionDefects(t *testing.T) {
	plan := basePlan(spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}, spec.ReviewOverlapping, nil)
	depsMain := spec.DependencyLabels{Device: "cam-main", Service: "svc-main", ModelFamily: "qwen3-vl"}
	depsAlt := spec.DependencyLabels{Device: "cam-alt", Service: "svc-alt", ModelFamily: "gpt-6"}

	t.Run("defect1_abstained_empty_or_missing_primary_with_prior_primary_no_false_reversed_order", func(t *testing.T) {
		obs1 := makeObs("obs-1", "root-main", 1, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAlt := makeObs("obs-alt", "root-alt", 2, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)
		priorPrim := makeEst("est-p-t1", 1, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-1")
		alt := makeEst("est-a-t2", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-alt")

		// Subcase A: Turn 2 Primary abstained with empty SourceRefs -> mirrored Alternate repairs Horizontal.
		primEmpty := makeEst("est-p-t2-empty", 2, spec.RolePrimary, "cup", spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown)
		primEmpty.Status = spec.StatusAbstained
		resEmpty, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obs1, obsAlt},
			Primary:      &primEmpty,
			Alternate:    &alt,
			PriorPrimary: []spec.Estimate{priorPrim},
		})
		if err != nil {
			t.Fatalf("Evaluate empty abstained primary failed: %v", err)
		}
		if resEmpty.OrderReversed {
			t.Fatalf("empty abstained primary must not falsely trigger OrderReversed: %+v", resEmpty)
		}
		faH := findField(t, resEmpty, spec.FieldHorizontal)
		if !faH.Reconciled || faH.ReasonCode != spec.ReasonMirroredFrame || faH.ProposedValue != "right" {
			t.Fatalf("expected mirrored repair right when primary abstained with empty refs, got %+v", faH)
		}

		// Subcase B: Turn 2 Primary abstained with missing unlisted ref -> no false OrderReversed; fails closed as RivalExplanation without fabricating refs.
		primMiss := makeEst("est-p-t2-miss", 2, spec.RolePrimary, "cup", spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown, "obs-missing")
		primMiss.Status = spec.StatusAbstained
		resMiss, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obs1, obsAlt},
			Primary:      &primMiss,
			Alternate:    &alt,
			PriorPrimary: []spec.Estimate{priorPrim},
		})
		if err != nil {
			t.Fatalf("Evaluate unlisted ref primary failed: %v", err)
		}
		if resMiss.OrderReversed {
			t.Fatalf("unlisted primary ref must not falsely trigger OrderReversed: %+v", resMiss)
		}
		faHMiss := findField(t, resMiss, spec.FieldHorizontal)
		if faHMiss.Reconciled || !faHMiss.FailedClosed || faHMiss.ReasonCode != spec.ReasonRivalExplanation {
			t.Fatalf("expected ReasonRivalExplanation on unlisted primary ref, got %+v", faHMiss)
		}
		for _, ch := range resMiss.Challenges {
			if slices.Contains(ch.SupportingRefs, "obs-missing") || slices.Contains(ch.ConflictingRefs, "obs-missing") {
				t.Fatalf("challenge leaked unlisted ref obs-missing: %+v", ch)
			}
		}

		// Subcase C: PriorAlternate timestamp inversion IS detected when Alternate is active.
		obsMain2 := makeObs("obs-main-2", "root-main", 2, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAlt1 := makeObs("obs-alt-1", "root-alt", 1, fari.FrameAlternateCamera, nil, []string{"raw_capture"}, depsAlt)
		obsAlt1.AcquisitionTime = 500
		obsAlt2 := makeObs("obs-alt-2", "root-alt", 2, fari.FrameAlternateCamera, nil, []string{"raw_capture"}, depsAlt)
		obsAlt2.AcquisitionTime = 200
		prim2 := makeEst("est-p-2", 2, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "lowered", "obs-main-2")
		alt2 := makeEst("est-a-2", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "lowered", "obs-alt-2")
		priorAlt := makeEst("est-a-1", 1, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "raised", "obs-alt-1")
		priorAlt.EventTime = 500
		resPriorAlt, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:           &plan,
			Observations:   []spec.Observation{obsMain2, obsAlt1, obsAlt2},
			Primary:        &prim2,
			Alternate:      &alt2,
			PriorAlternate: []spec.Estimate{priorAlt},
		})
		if err != nil {
			t.Fatalf("Evaluate PriorAlternate inversion failed: %v", err)
		}
		if !resPriorAlt.OrderReversed {
			t.Fatalf("expected OrderReversed=true on PriorAlternate inversion: %+v", resPriorAlt)
		}
		if ch, ok := findChallenge(resPriorAlt, spec.FieldAction); !ok || ch.ReasonCode != spec.ReasonReversedOrder {
			t.Fatalf("expected ReasonReversedOrder on FieldAction for PriorAlternate inversion, got (%+v, %v)", ch, ok)
		}
	})

	t.Run("defect2_retracted_estimates_ignored_and_peer_target_revision_filtered", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 2, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsAlt := makeObs("obs-alt", "root-alt", 2, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)

		// Retracted Alternate with different subject/object + ObservationSubjects entry must NOT trigger ReferentShifted.
		primValid := makeEst("est-p-ok", 2, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		altRetracted := makeEst("est-a-ret", 2, spec.RoleAlternate, "mug", "mug", "red", "right", "top", "moving", "obs-alt")
		altRetracted.Status = spec.StatusRetracted

		resRetAlt, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:                &plan,
			Observations:        []spec.Observation{obsMain, obsAlt},
			Primary:             &primValid,
			Alternate:           &altRetracted,
			ObservationSubjects: map[string]string{"obs-alt": "mug"},
		})
		if err != nil {
			t.Fatalf("Evaluate retracted alternate failed: %v", err)
		}
		if resRetAlt.ReferentShifted || len(resRetAlt.Challenges) != 0 {
			t.Fatalf("retracted alternate must not trigger ReferentShifted or challenges, got %+v", resRetAlt)
		}

		// Retracted Primary with valid mirrored Alternate must NOT trigger ReferentShifted and must target active Alternate.
		primRetracted := makeEst("est-p-ret", 2, spec.RolePrimary, "mug", "mug", "red", "right", "top", "moving", "obs-main")
		primRetracted.Status = spec.StatusRetracted
		altValid := makeEst("est-a-ok", 2, spec.RoleAlternate, "cup", "cup", "blue", "left", "bottom", "still", "obs-alt")
		resRetPrim, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain, obsAlt},
			Primary:      &primRetracted,
			Alternate:    &altValid,
		})
		if err != nil {
			t.Fatalf("Evaluate retracted primary failed: %v", err)
		}
		if resRetPrim.ReferentShifted || resRetPrim.TargetRevisionID != altValid.RevisionID {
			t.Fatalf("retracted primary must yield TargetRevisionID=%q with ReferentShifted=false, got %+v", altValid.RevisionID, resRetPrim)
		}
		chMir, ok := findChallenge(resRetPrim, spec.FieldHorizontal)
		if !ok || chMir.TargetRevisionID != altValid.RevisionID || chMir.ReasonCode != spec.ReasonMirroredFrame || chMir.ProposedValue != "right" {
			t.Fatalf("expected mirrored challenge targeting active alternate, got (%+v, %v)", chMir, ok)
		}
		// ValidateChallenge must reject challenge targeting retracted Primary while accepting active Alternate.
		inRetPrim := viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain, obsAlt},
			Primary:      &primRetracted,
			Alternate:    &altValid,
		}
		if err := viewpoint.ValidateChallenge(chMir, inRetPrim); err != nil {
			t.Fatalf("ValidateChallenge rejected valid challenge on active alternate: %v", err)
		}
		chForRetPrim := chMir
		chForRetPrim.TargetRevisionID = primRetracted.RevisionID
		if err := viewpoint.ValidateChallenge(chForRetPrim, inRetPrim); !errors.Is(err, viewpoint.ErrChallengeRejected) {
			t.Fatalf("ValidateChallenge must reject challenge targeting retracted primary, got %v", err)
		}

		// Peer challenge targeting stale/wrong TargetRevisionID or retracted Alternate must be ignored.
		planWithLC := basePlan(spec.ControlMask{Lateral: true, ThreeSixty: true}, spec.ReviewOverlapping, []spec.ChallengeEdge{
			{From: spec.SwitchLateral, To: spec.SwitchThreeSixty},
		})
		stalePeerShift := spec.Challenge{
			ChallengeID:      "chal-l-stale-rev",
			EpisodeID:        primValid.EpisodeID,
			SourceCheck:      spec.SwitchLateral,
			TargetRevisionID: "est-other-turn",
			TargetField:      spec.FieldObject,
			ReasonCode:       spec.ReasonReferentShift,
			SupportingRefs:   []string{"obs-alt"},
			ConflictingRefs:  []string{"obs-main"},
			RemainingRounds:  0,
			ReplyDeadline:    500,
		}
		retractedAltEcho := spec.Challenge{
			ChallengeID:      "chal-l-ret-alt",
			EpisodeID:        primValid.EpisodeID,
			SourceCheck:      spec.SwitchLateral,
			TargetRevisionID: altRetracted.RevisionID,
			TargetField:      spec.FieldHorizontal,
			ReasonCode:       spec.ReasonSharedOriginEcho,
			SupportingRefs:   []string{"obs-main"},
			ConflictingRefs:  []string{"obs-alt"},
			RemainingRounds:  0,
			ReplyDeadline:    500,
		}
		primNeedRepair := makeEst("est-p-rep", 2, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", "obs-main")
		resPeerFilter, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:           &planWithLC,
			Pass:           2,
			Observations:   []spec.Observation{obsMain, obsAlt},
			Primary:        &primNeedRepair,
			Alternate:      &altValid,
			PeerChallenges: []spec.Challenge{stalePeerShift, retractedAltEcho},
		})
		if err != nil {
			t.Fatalf("Evaluate peer revision filtering failed: %v", err)
		}
		if resPeerFilter.ReferentShifted || !findField(t, resPeerFilter, spec.FieldHorizontal).Reconciled {
			t.Fatalf("stale/retracted TargetRevisionID peer challenges must be ignored, got %+v", resPeerFilter)
		}
	})

	t.Run("defect3_validate_challenge_partial_bad_primary_and_overlapping_edges", func(t *testing.T) {
		obsMain := makeObs("obs-main", "root-main", 2, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsExp := makeObs("obs-main-exp", "root-main", 2, fari.FrameMainCamera, nil, []string{"raw_capture"}, depsMain)
		obsExp.ExpiryTime = 150 // expired at EventTime/EvaluationTime=200
		obsAltUnm := makeObs("obs-alt-unm", "root-alt", 2, fari.FrameAlternateCamera, nil, []string{"raw_capture"}, depsAlt)
		obsAltMir := makeObs("obs-alt-mir", "root-alt", 2, fari.FrameMirroredHorizontal, nil, []string{"raw_capture", "mirror_horizontal"}, depsAlt)

		// 3(a): ValidateChallenge strict EpisodeID, TargetRevisionID, TargetField, and exact ReasonCode.
		primUnres := makeEst("est-p-unres", 2, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main")
		altUnres := makeEst("est-a-unres", 2, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-alt-unm")
		inUnres := viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain, obsAltUnm},
			Primary:      &primUnres,
			Alternate:    &altUnres,
			TargetFields: []spec.EstimateField{spec.FieldHorizontal},
		}
		resUnres, err := viewpoint.Evaluate(inUnres)
		if err != nil {
			t.Fatalf("Evaluate unresolved failed: %v", err)
		}
		chUnres, ok := findChallenge(resUnres, spec.FieldHorizontal)
		if !ok || chUnres.ReasonCode != spec.ReasonUnresolvedRival {
			t.Fatalf("expected ReasonUnresolvedRival, got (%+v, %v)", chUnres, ok)
		}
		if err := viewpoint.ValidateChallenge(chUnres, inUnres); err != nil {
			t.Fatalf("ValidateChallenge rejected valid ReasonUnresolvedRival: %v", err)
		}

		badValidate := []struct {
			name   string
			mutate func(*spec.Challenge)
		}{
			{
				name: "wrong_episode_id",
				mutate: func(c *spec.Challenge) {
					c.EpisodeID = "ep-wrong-episode"
				},
			},
			{
				name: "wrong_target_revision_id",
				mutate: func(c *spec.Challenge) {
					c.TargetRevisionID = "est-wrong-rev"
				},
			},
			{
				name: "non_targeted_field",
				mutate: func(c *spec.Challenge) {
					c.TargetField = spec.FieldColor
					c.ProposedValue = ""
					c.RivalValue = ""
				},
			},
			{
				name: "rival_explanation_on_unresolved_rival_field",
				mutate: func(c *spec.Challenge) {
					c.ReasonCode = spec.ReasonRivalExplanation
					c.ProposedValue = ""
					c.RivalValue = ""
				},
			},
		}
		for _, tc := range badValidate {
			t.Run(tc.name, func(t *testing.T) {
				badCh := chUnres
				tc.mutate(&badCh)
				if err := viewpoint.ValidateChallenge(badCh, inUnres); !errors.Is(err, viewpoint.ErrChallengeRejected) {
					t.Fatalf("%s expected ErrChallengeRejected, got %v", tc.name, err)
				}
			})
		}

		// 3(b): Primary mixing 1 valid main_camera ref + 1 expired ref MUST fail closed (never reconcile or confirm).
		primPartialExp := makeEst("est-p-partexp", 2, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main", "obs-main-exp")
		altMir := makeEst("est-a-mir", 2, spec.RoleAlternate, "cup", "cup", "blue", "right", "bottom", "still", "obs-alt-mir")
		resPartExp, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:           &plan,
			Observations:   []spec.Observation{obsMain, obsExp, obsAltMir},
			Primary:        &primPartialExp,
			Alternate:      &altMir,
			EvaluationTime: 200,
		})
		if err != nil {
			t.Fatalf("Evaluate partial expired primary failed: %v", err)
		}
		faHExp := findField(t, resPartExp, spec.FieldHorizontal)
		if faHExp.Reconciled || !faHExp.FailedClosed || faHExp.ReasonCode != spec.ReasonRivalExplanation {
			t.Fatalf("partial-expired primary must fail closed with ReasonRivalExplanation, got %+v", faHExp)
		}
		if !slices.Equal(faHExp.ConflictingRefs, []string{"obs-main-exp"}) {
			t.Fatalf("partial-expired primary expected ConflictingRefs=[obs-main-exp], got %v", faHExp.ConflictingRefs)
		}

		// Primary mixing 1 valid main_camera ref + 1 unlisted ref MUST fail closed without fabricating unlisted ID.
		primPartialMiss := makeEst("est-p-partmiss", 2, spec.RolePrimary, "cup", "cup", "blue", "left", "bottom", "still", "obs-main", "obs-ghost")
		resPartMiss, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:         &plan,
			Observations: []spec.Observation{obsMain, obsAltMir},
			Primary:      &primPartialMiss,
			Alternate:    &altMir,
		})
		if err != nil {
			t.Fatalf("Evaluate partial unlisted primary failed: %v", err)
		}
		faHMiss := findField(t, resPartMiss, spec.FieldHorizontal)
		if faHMiss.Reconciled || !faHMiss.FailedClosed || faHMiss.ReasonCode != spec.ReasonRivalExplanation || len(faHMiss.ConflictingRefs) != 0 {
			t.Fatalf("partial-unlisted primary must fail closed without fabricating refs, got %+v", faHMiss)
		}

		// 3(c): Plan==nil with ReviewMode==ReviewOverlapping and 0 ChallengeEdges MUST enforce edge policy and reject unauthorized peers.
		primRepair := makeEst("est-p-edge", 2, spec.RolePrimary, "cup", "cup", "blue", spec.Unknown, "bottom", "still", "obs-main")
		unauthPeer := spec.Challenge{
			ChallengeID:      "chal-l-unauth",
			EpisodeID:        primRepair.EpisodeID,
			SourceCheck:      spec.SwitchLateral,
			TargetRevisionID: primRepair.RevisionID,
			TargetField:      spec.FieldObject,
			ReasonCode:       spec.ReasonReferentShift,
			SupportingRefs:   []string{"obs-alt-mir"},
			ConflictingRefs:  []string{"obs-main"},
			RemainingRounds:  0,
			ReplyDeadline:    500,
		}
		resNoPlanNoEdges, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:           nil,
			ReviewMode:     spec.ReviewOverlapping,
			ChallengeEdges: nil,
			Pass:           2,
			Observations:   []spec.Observation{obsMain, obsAltMir},
			Primary:        &primRepair,
			Alternate:      &altMir,
			PeerChallenges: []spec.Challenge{unauthPeer},
		})
		if err != nil {
			t.Fatalf("Evaluate nil Plan ReviewOverlapping failed: %v", err)
		}
		if resNoPlanNoEdges.ReferentShifted || !findField(t, resNoPlanNoEdges, spec.FieldHorizontal).Reconciled {
			t.Fatalf("nil Plan + ReviewOverlapping with 0 edges must ignore unauthorized peer, got %+v", resNoPlanNoEdges)
		}

		// When an explicit L->C ChallengeEdge IS provided with Plan==nil + ReviewOverlapping, it IS accepted.
		resNoPlanWithEdge, err := viewpoint.Evaluate(viewpoint.Input{
			Plan:           nil,
			ReviewMode:     spec.ReviewOverlapping,
			ChallengeEdges: []spec.ChallengeEdge{{From: spec.SwitchLateral, To: spec.SwitchThreeSixty}},
			Pass:           2,
			Observations:   []spec.Observation{obsMain, obsAltMir},
			Primary:        &primRepair,
			Alternate:      &altMir,
			PeerChallenges: []spec.Challenge{unauthPeer},
		})
		if err != nil {
			t.Fatalf("Evaluate nil Plan ReviewOverlapping with L->C edge failed: %v", err)
		}
		if !resNoPlanWithEdge.ReferentShifted || findField(t, resNoPlanWithEdge, spec.FieldHorizontal).Reconciled {
			t.Fatalf("nil Plan + ReviewOverlapping with L->C edge must honor authorized peer, got %+v", resNoPlanWithEdge)
		}
	})
}

func TestViewpointIsolationASTAndZeroForbiddenMarkers(t *testing.T) {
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
			// (plus package viewpoint itself in *_test.go).
			if strings.Contains(p, ".") {
				allowed := p == "github.com/WillBeebe/cogitamus/lab/resilience/spec" ||
					p == "github.com/WillBeebe/cogitamus/lab/resilience/fari" ||
					(isTest && p == "github.com/WillBeebe/cogitamus/lab/resilience/control/viewpoint")
				if !allowed {
					t.Fatalf("import violation in %s: forbidden external/sibling package %q", entry.Name(), p)
				}
			}
			if p == "math/rand" || p == "math/rand/v2" {
				t.Fatalf("global RNG import violation in %s: %q", entry.Name(), p)
			}
		}
	}
	if goFiles < 4 {
		t.Fatalf("expected >= 4 Go files in lab/resilience/control/viewpoint, found %d", goFiles)
	}

	forbidden := []string{
		"expected", "truth", "ground_truth", "answer_key", "sealed_key",
		"hidden_cause", "common_cause", "fault", "corrupt", "offline",
		"grant", "permission", "capability", "lease", "authorize",
		"origin_count", "independent_origin", "root_count", "independent_count",
	}
	workerTypes := []reflect.Type{
		reflect.TypeFor[viewpoint.Input](),
		reflect.TypeFor[viewpoint.FrameDiagnostics](),
		reflect.TypeFor[viewpoint.RivalExplanation](),
		reflect.TypeFor[viewpoint.FieldAssessment](),
		reflect.TypeFor[viewpoint.Result](),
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
		if rt != typ && !strings.HasSuffix(rt.PkgPath(), "/viewpoint") {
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
