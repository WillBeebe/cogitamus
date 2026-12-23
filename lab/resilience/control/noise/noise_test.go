package noise_test

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/noise"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const testEpisodeID = "ep-noise-test-01"

func makeObs(id, root string, turn int, acq, exp int64, frame string, status spec.ObservationStatus, parents ...string) spec.Observation {
	return spec.Observation{
		ID:               id,
		SourceRoot:       root,
		ParentIDs:        parents,
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        testEpisodeID,
		Turn:             turn,
		AcquisitionTime:  acq,
		ExpiryTime:       exp,
		CoordinateFrame:  frame,
		FrameHashes:      []string{spec.SHA256Hex([]byte(id))},
		Status:           status,
	}
}

func makeEst(revID string, turn int, eventTime int64, subject string, role spec.EstimateRole, horiz, vert, color string, refs ...string) spec.Estimate {
	if horiz == "" {
		horiz = spec.Unknown
	}
	if vert == "" {
		vert = spec.Unknown
	}
	if color == "" {
		color = spec.Unknown
	}
	return spec.Estimate{
		RevisionID: revID,
		EpisodeID:  testEpisodeID,
		Turn:       turn,
		Subject:    subject,
		EventTime:  eventTime,
		Role:       role,
		Object:     "cup",
		Color:      color,
		Horizontal: horiz,
		Vertical:   vert,
		Action:     "still",
		SourceRefs: refs,
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()
}

func obsMap(obs ...spec.Observation) map[string]spec.Observation {
	m := make(map[string]spec.Observation, len(obs))
	for _, o := range obs {
		m[o.ID] = o
	}
	return m
}

func TestCheckNoiseBounded_AllFariVerdictsAndBoundaries(t *testing.T) {
	o1 := makeObs("obs-1", "root-main", 1, 100, 10000, "main_camera", spec.ObsAvailable)
	o2 := makeObs("obs-2", "root-main", 2, 200, 10000, "main_camera", spec.ObsAvailable)
	o3 := makeObs("obs-3", "root-main", 3, 300, 10000, "main_camera", spec.ObsAvailable)
	oMirrored := makeObs("obs-mir", "root-main", 2, 200, 10000, "mirrored_horizontal", spec.ObsAvailable)

	obs := obsMap(o1, o2, o3, oMirrored)

	cases := []struct {
		name         string
		in           noise.WindowInput
		wantVerdict  fari.NoiseVerdict
		wantWinSpan  uint64
		wantMaxSpan  uint64
		wantTurnSpan uint64
		wantTimeMs   uint64
	}{
		{
			name: "aaa_stable",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 200, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 300, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseStable,
			wantWinSpan:  200,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   200,
		},
		{
			name: "aba_flicker_within_bounds",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 200, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 300, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseFlickerRepair,
			wantWinSpan:  200,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   200,
		},
		{
			name: "aba_exact_max_flicker_ms_boundary_inclusive",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 600, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 1100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseFlickerRepair,
			wantWinSpan:  1000,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   1000,
		},
		{
			name: "aba_exceeds_max_flicker_ms_by_1ms",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 600, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 1101, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseUnreliableWindow,
			wantWinSpan:  1001,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   1001,
		},
		{
			name: "aba_exceeds_max_turn_span",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 200, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 4, 300, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseUnreliableWindow,
			wantWinSpan:  3,
			wantMaxSpan:  2,
			wantTurnSpan: 3,
			wantTimeMs:   200,
		},
		{
			name: "abb_sustained_change",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 200, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 300, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseSustainedChange,
			wantWinSpan:  200,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   200,
		},
		{
			name: "abc_disputed",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 200, "cup", spec.RolePrimary, "center", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 300, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseDisputed,
			wantWinSpan:  200,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   200,
		},
		{
			name: "aab_disputed_pre_transition",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 200, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 300, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseDisputed,
			wantWinSpan:  200,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   200,
		},
		{
			name: "zero_window_span_simultaneous_timestamps",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 100, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseUnreliableWindow,
			wantWinSpan:  0,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   0,
		},
		{
			name: "zero_event_times_falls_back_to_turn_span",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 0, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 0, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 0, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseFlickerRepair,
			wantWinSpan:  2,
			wantMaxSpan:  2,
			wantTurnSpan: 2,
			wantTimeMs:   0,
		},
		{
			name: "same_turn_advancing_event_times",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 1, 200, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 1, 300, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseFlickerRepair,
			wantWinSpan:  200,
			wantMaxSpan:  1000,
			wantTurnSpan: 0,
			wantTimeMs:   200,
		},
		{
			name: "subject_mismatch_rejected",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 200, "mug", spec.RolePrimary, "right", "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 300, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseUnreliableWindow,
			wantWinSpan:  200,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   200,
		},
		{
			name: "unknown_middle_reading_unreliable",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 200, "cup", spec.RolePrimary, spec.Unknown, "bottom", "blue", "obs-2"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 300, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseUnreliableWindow,
			wantWinSpan:  200,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   200,
		},
		{
			name: "coordinate_frame_switch_unreliable",
			in: noise.WindowInput{
				Prev:         makeEst("e1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
				HasPrev:      true,
				Curr:         makeEst("e2", 2, 200, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-mir"),
				HasCurr:      true,
				Next:         makeEst("e3", 3, 300, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-3"),
				HasNext:      true,
				Field:        spec.FieldHorizontal,
				Observations: obs,
				MaxTurnSpan:  2,
				MaxFlickerMs: 1000,
			},
			wantVerdict:  fari.NoiseUnreliableWindow,
			wantWinSpan:  200,
			wantMaxSpan:  1000,
			wantTurnSpan: 2,
			wantTimeMs:   200,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := noise.CheckNoiseBounded(tc.in)
			if err != nil {
				t.Fatalf("CheckNoiseBounded: %v", err)
			}
			if got.Verdict != tc.wantVerdict ||
				got.WindowSpan != tc.wantWinSpan ||
				got.MaxSpan != tc.wantMaxSpan ||
				got.TurnSpan != tc.wantTurnSpan ||
				got.TimeSpanMs != tc.wantTimeMs {
				t.Fatalf("got=%+v, want verdict=%q winSpan=%d maxSpan=%d turnSpan=%d timeMs=%d",
					got, tc.wantVerdict, tc.wantWinSpan, tc.wantMaxSpan, tc.wantTurnSpan, tc.wantTimeMs)
			}
		})
	}
}

func TestEvaluate_ABAFlickerAndTransientOutlier(t *testing.T) {
	obs := []spec.Observation{
		makeObs("obs-1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-3", "root-main", 3, 300, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-4", "root-main", 4, 400, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-5", "root-main", 5, 500, 5000, "main_camera", spec.ObsAvailable),
	}
	ests := []spec.Estimate{
		makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-1"),
		makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-2"),
		makeEst("est-3", 3, 300, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-3"),
		makeEst("est-4", 4, 400, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-4"),
		makeEst("est-5", 5, 500, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-5"),
	}

	mask := spec.ControlMask{Noise: true}
	res, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         mask,
		Observations: obs,
		Estimates:    ests,
	})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if !res.Active || res.FlickerRepairs != 1 {
		t.Fatalf("unexpected result summary: %+v", res)
	}
	if len(res.Challenges) != 1 {
		t.Fatalf("expected 1 challenge, got %d: %+v", len(res.Challenges), res.Challenges)
	}
	ch := res.Challenges[0]
	if ch.SourceCheck != spec.SwitchNoise ||
		ch.TargetRevisionID != "est-3" ||
		ch.TargetField != spec.FieldHorizontal ||
		ch.ReasonCode != spec.ReasonFlickerRepair ||
		ch.ProposedValue != "left" ||
		ch.RivalValue != "right" ||
		!slices.Equal(ch.SupportingRefs, []string{"obs-2", "obs-4"}) ||
		!slices.Equal(ch.ConflictingRefs, []string{"obs-3"}) {
		t.Fatalf("unexpected flicker challenge: %+v", ch)
	}
	if err := noise.ValidateChallenge(ch, mask, obs, ests, noise.DefaultConfig()); err != nil {
		t.Fatalf("ValidateChallenge failed: %v", err)
	}

	// Verify ReasonTransientOutlier mode works identically.
	cfgOutlier := noise.DefaultConfig()
	cfgOutlier.FlickerReason = spec.ReasonTransientOutlier
	resOutlier, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         mask,
		Observations: obs,
		Estimates:    ests,
		Config:       cfgOutlier,
	})
	if err != nil {
		t.Fatalf("Evaluate(ReasonTransientOutlier): %v", err)
	}
	if len(resOutlier.Challenges) != 1 || resOutlier.Challenges[0].ReasonCode != spec.ReasonTransientOutlier {
		t.Fatalf("expected ReasonTransientOutlier challenge, got %+v", resOutlier.Challenges)
	}
	if err := noise.ValidateChallenge(resOutlier.Challenges[0], mask, obs, ests, cfgOutlier); err != nil {
		t.Fatalf("ValidateChallenge(ReasonTransientOutlier): %v", err)
	}
}

func TestEvaluate_PreservesSustainedMotionAndTrueReversals(t *testing.T) {
	obs := []spec.Observation{
		makeObs("obs-1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-3", "root-main", 3, 300, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-4", "root-main", 4, 400, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-5", "root-main", 5, 500, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-6", "root-main", 6, 600, 5000, "main_camera", spec.ObsAvailable),
	}

	// 1. A -> B -> B sustained motion: zero false repair, ReasonSustainedChange emitted.
	abbEsts := []spec.Estimate{
		makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1"),
		makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-2"),
		makeEst("est-3", 3, 300, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-3"),
	}
	resABB, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		Observations: obs[:3],
		Estimates:    abbEsts,
	})
	if err != nil {
		t.Fatalf("Evaluate(ABB): %v", err)
	}
	if resABB.FlickerRepairs != 0 || resABB.SustainedChanges != 1 {
		t.Fatalf("ABB counts mismatch: %+v", resABB)
	}
	if len(resABB.Challenges) != 1 {
		t.Fatalf("expected 1 ReasonSustainedChange challenge, got %+v", resABB.Challenges)
	}
	chABB := resABB.Challenges[0]
	if chABB.ReasonCode != spec.ReasonSustainedChange || chABB.ProposedValue != "" || chABB.TargetRevisionID != "est-2" {
		t.Fatalf("ABB challenge must preserve without false repair, got %+v", chABB)
	}
	if !slices.Equal(chABB.SupportingRefs, []string{"obs-2", "obs-3"}) || len(chABB.ConflictingRefs) != 0 {
		t.Fatalf("unexpected ABB refs: %+v", chABB)
	}
	if err := noise.ValidateChallenge(chABB, spec.ControlMask{Noise: true}, obs[:3], abbEsts, noise.DefaultConfig()); err != nil {
		t.Fatalf("ValidateChallenge(ABB): %v", err)
	}

	// 2. True step reversal: A -> A -> B -> B -> A -> A (zero false flicker repair!).
	revEsts := []spec.Estimate{
		makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1"),
		makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-2"),
		makeEst("est-3", 3, 300, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-3"),
		makeEst("est-4", 4, 400, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-4"),
		makeEst("est-5", 5, 500, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-5"),
		makeEst("est-6", 6, 600, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-6"),
	}
	resRev, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		Observations: obs,
		Estimates:    revEsts,
	})
	if err != nil {
		t.Fatalf("Evaluate(step reversal): %v", err)
	}
	if resRev.FlickerRepairs != 0 || resRev.SustainedChanges != 2 || resRev.DisputedWindows != 2 {
		t.Fatalf("step reversal counts mismatch: %+v", resRev)
	}
	for _, ch := range resRev.Challenges {
		if ch.ReasonCode != spec.ReasonSustainedChange || ch.ProposedValue != "" {
			t.Fatalf("unexpected repair/reason during true step reversal: %+v", ch)
		}
	}
}

func TestEvaluate_NegativeControls_StaleMissingDuplicatedAndGaps(t *testing.T) {
	t.Run("expired_neighbor_flagged_unreliable", func(t *testing.T) {
		obs := []spec.Observation{
			makeObs("obs-1", "root-main", 1, 100, 250, "main_camera", spec.ObsAvailable), // expires before t3 (300)
			makeObs("obs-2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
			makeObs("obs-3", "root-main", 3, 300, 5000, "main_camera", spec.ObsAvailable),
		}
		ests := []spec.Estimate{
			makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1"),
			makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-2"),
			makeEst("est-3", 3, 300, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-3"),
		}
		res, err := noise.Evaluate(noise.Request{
			EpisodeID:    testEpisodeID,
			Mask:         spec.ControlMask{Noise: true},
			Observations: obs,
			Estimates:    ests,
		})
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if res.FlickerRepairs != 0 || len(res.Challenges) != 1 || res.Challenges[0].ReasonCode != spec.ReasonUnreliableWindow {
			t.Fatalf("expected ReasonUnreliableWindow for stale obs-1, got %+v", res)
		}
	})

	t.Run("missing_status_flagged_unreliable", func(t *testing.T) {
		obs := []spec.Observation{
			makeObs("obs-1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable),
			makeObs("obs-2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
			makeObs("obs-3", "root-main", 3, 300, 5000, "main_camera", spec.ObsMissing),
		}
		ests := []spec.Estimate{
			makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1"),
			makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-2"),
			makeEst("est-3", 3, 300, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-3"),
		}
		res, err := noise.Evaluate(noise.Request{
			EpisodeID:    testEpisodeID,
			Mask:         spec.ControlMask{Noise: true},
			Observations: obs,
			Estimates:    ests,
		})
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if res.FlickerRepairs != 0 || len(res.Challenges) != 1 || res.Challenges[0].ReasonCode != spec.ReasonUnreliableWindow {
			t.Fatalf("expected ReasonUnreliableWindow for missing obs-3, got %+v", res)
		}
	})

	t.Run("duplicated_derived_observation_cannot_corroborate", func(t *testing.T) {
		obs := []spec.Observation{
			makeObs("obs-1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable),
			makeObs("obs-2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
			makeObs("obs-3-dup", "root-main", 3, 300, 5000, "main_camera", spec.ObsAvailable, "obs-1"),
		}
		ests := []spec.Estimate{
			makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1"),
			makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-2"),
			makeEst("est-3", 3, 300, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-3-dup"),
		}
		res, err := noise.Evaluate(noise.Request{
			EpisodeID:    testEpisodeID,
			Mask:         spec.ControlMask{Noise: true},
			Observations: obs,
			Estimates:    ests,
		})
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if res.FlickerRepairs != 0 || len(res.Challenges) != 1 || res.Challenges[0].ReasonCode != spec.ReasonUnreliableWindow {
			t.Fatalf("expected ReasonUnreliableWindow when next is copied from prev, got %+v", res)
		}
	})

	t.Run("shared_with_echo_cannot_corroborate", func(t *testing.T) {
		obs3 := makeObs("obs-3", "root-main", 3, 300, 5000, "main_camera", spec.ObsAvailable)
		obs3.Dependencies.SharedWith = []string{"obs-1"}
		obs := []spec.Observation{
			makeObs("obs-1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable),
			makeObs("obs-2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
			obs3,
		}
		ests := []spec.Estimate{
			makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1"),
			makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-2"),
			makeEst("est-3", 3, 300, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-3"),
		}
		res, err := noise.Evaluate(noise.Request{
			EpisodeID:    testEpisodeID,
			Mask:         spec.ControlMask{Noise: true},
			Observations: obs,
			Estimates:    ests,
		})
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if res.FlickerRepairs != 0 || len(res.Challenges) != 1 || res.Challenges[0].ReasonCode != spec.ReasonUnreliableWindow {
			t.Fatalf("expected ReasonUnreliableWindow for SharedWith echo, got %+v", res)
		}
	})

	t.Run("incomplete_stream_under_3_readings", func(t *testing.T) {
		obs := []spec.Observation{
			makeObs("obs-1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable),
			makeObs("obs-2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
		}
		ests := []spec.Estimate{
			makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1"),
			makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-2"),
		}
		res, err := noise.Evaluate(noise.Request{
			EpisodeID:    testEpisodeID,
			Mask:         spec.ControlMask{Noise: true},
			Observations: obs,
			Estimates:    ests,
		})
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if res.UnreliableWindows != 1 || len(res.Challenges) != 1 || res.Challenges[0].ReasonCode != spec.ReasonUnreliableWindow {
			t.Fatalf("expected ReasonUnreliableWindow for 2-reading incomplete stream, got %+v", res)
		}
	})

	t.Run("retracted_estimate_ignored_leaving_incomplete_stream", func(t *testing.T) {
		obs := []spec.Observation{
			makeObs("obs-1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable),
			makeObs("obs-2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
			makeObs("obs-3", "root-main", 3, 300, 5000, "main_camera", spec.ObsAvailable),
		}
		est2 := makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-2")
		est2.Status = spec.StatusRetracted
		ests := []spec.Estimate{
			makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1"),
			est2,
			makeEst("est-3", 3, 300, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-3"),
		}
		res, err := noise.Evaluate(noise.Request{
			EpisodeID:    testEpisodeID,
			Mask:         spec.ControlMask{Noise: true},
			Observations: obs,
			Estimates:    ests,
		})
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if res.FlickerRepairs != 0 || len(res.Challenges) != 1 || res.Challenges[0].ReasonCode != spec.ReasonUnreliableWindow {
			t.Fatalf("expected ReasonUnreliableWindow when middle estimate is retracted, got %+v", res)
		}
	})
}

func TestEvaluate_DisabledMaskAndPrivateOverlapParity(t *testing.T) {
	obs := []spec.Observation{
		makeObs("obs-1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-3", "root-main", 3, 300, 5000, "main_camera", spec.ObsAvailable),
	}
	ests := []spec.Estimate{
		makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1"),
		makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-2"),
		makeEst("est-3", 3, 300, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-3"),
	}

	// Disabled Noise switch emits zero challenges and zero assessments.
	disabled, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Depth: true, Noise: false, Lateral: true, ThreeSixty: true},
		Observations: obs,
		Estimates:    ests,
	})
	if err != nil {
		t.Fatalf("Evaluate(disabled): %v", err)
	}
	if disabled.Active || len(disabled.Windows) != 0 || len(disabled.Challenges) != 0 {
		t.Fatalf("disabled Noise switch must emit nothing, got %+v", disabled)
	}

	// Singleton Noise switch produces identical canonical JSON across private and overlapping modes.
	priv, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		ReviewMode:   spec.ReviewPrivate,
		Observations: obs,
		Estimates:    ests,
	})
	if err != nil {
		t.Fatalf("Evaluate(private): %v", err)
	}
	over, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		ReviewMode:   spec.ReviewOverlapping,
		Observations: obs,
		Estimates:    ests,
	})
	if err != nil {
		t.Fatalf("Evaluate(overlapping singleton): %v", err)
	}
	privBytes, _ := json.Marshal(priv)
	overBytes, _ := json.Marshal(over)
	if !bytes.Equal(privBytes, overBytes) {
		t.Fatalf("singleton private vs overlapping mismatch:\npriv=%s\nover=%s", privBytes, overBytes)
	}

	// Pass 2 overlapping with authorized D->N stale-reference challenge downgrades FlickerRepair to UnreliableWindow.
	peerStale := spec.Challenge{
		ChallengeID:      "chal-d-stale-obs3",
		EpisodeID:        testEpisodeID,
		SourceCheck:      spec.SwitchDepth,
		TargetRevisionID: "est-3",
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonStaleReference,
		SupportingRefs:   []string{},
		ConflictingRefs:  []string{"obs-3"},
		RemainingRounds:  0,
		ReplyDeadline:    350,
	}
	revised, err := noise.Evaluate(noise.Request{
		EpisodeID:      testEpisodeID,
		Mask:           spec.ControlMask{Depth: true, Noise: true},
		ReviewMode:     spec.ReviewOverlapping,
		ChallengeEdges: []spec.ChallengeEdge{{From: spec.SwitchDepth, To: spec.SwitchNoise}},
		Observations:   obs,
		Estimates:      ests,
		PeerChallenges: []spec.Challenge{peerStale},
	})
	if err != nil {
		t.Fatalf("Evaluate(overlapping pass2): %v", err)
	}
	if revised.FlickerRepairs != 0 || len(revised.Challenges) != 1 || revised.Challenges[0].ReasonCode != spec.ReasonUnreliableWindow || revised.Challenges[0].ProposedValue != "" {
		t.Fatalf("expected peer stale challenge to retract flicker repair, got %+v", revised)
	}

	// Private mode ignores peer challenges even if passed.
	privWithPeer, err := noise.Evaluate(noise.Request{
		EpisodeID:      testEpisodeID,
		Mask:           spec.ControlMask{Depth: true, Noise: true},
		ReviewMode:     spec.ReviewPrivate,
		Observations:   obs,
		Estimates:      ests,
		PeerChallenges: []spec.Challenge{peerStale},
	})
	if err != nil {
		t.Fatalf("Evaluate(private with peer): %v", err)
	}
	if privWithPeer.FlickerRepairs != 1 {
		t.Fatalf("private mode must ignore peer challenges, got %+v", privWithPeer)
	}
}

func TestEvaluate_PermutationInvarianceAndBudgetCap(t *testing.T) {
	obs := []spec.Observation{
		makeObs("obs-c1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-c2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-c3", "root-main", 3, 300, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-c4", "root-main", 4, 400, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-c5", "root-main", 5, 500, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-c6", "root-main", 6, 600, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-c7", "root-main", 7, 700, 5000, "main_camera", spec.ObsAvailable),
	}
	ests := []spec.Estimate{
		// Subject "cup": flicker at turn 2 (Horizontal), sustained change at turn 5 (Horizontal).
		makeEst("est-cup-1", 1, 100, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-c1"),
		makeEst("est-cup-2", 2, 200, "cup", spec.RolePrimary, "center", "bottom", "blue", "obs-c2"),
		makeEst("est-cup-3", 3, 300, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-c3"),
		makeEst("est-cup-4", 4, 400, "cup", spec.RolePrimary, "left", "bottom", "blue", "obs-c4"),
		makeEst("est-cup-5", 5, 500, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-c5"),
		makeEst("est-cup-6", 6, 600, "cup", spec.RolePrimary, "right", "bottom", "blue", "obs-c6"),
		// Subject "mug": flicker at turn 2 (Vertical), sustained change at turn 4 (Vertical), unreliable unknown at turn 6.
		makeEst("est-mug-1", 1, 100, "mug", spec.RolePrimary, "left", "top", "red", "obs-c1"),
		makeEst("est-mug-2", 2, 200, "mug", spec.RolePrimary, "left", "bottom", "red", "obs-c2"),
		makeEst("est-mug-3", 3, 300, "mug", spec.RolePrimary, "left", "top", "red", "obs-c3"),
		makeEst("est-mug-4", 4, 400, "mug", spec.RolePrimary, "left", "bottom", "red", "obs-c4"),
		makeEst("est-mug-5", 5, 500, "mug", spec.RolePrimary, "left", "bottom", "red", "obs-c5"),
		makeEst("est-mug-6", 6, 600, "mug", spec.RolePrimary, "left", spec.Unknown, "red", "obs-c6"),
		makeEst("est-mug-7", 7, 700, "mug", spec.RolePrimary, "left", "bottom", "red", "obs-c7"),
	}

	req := noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		Observations: obs,
		Estimates:    ests,
	}
	base, err := noise.Evaluate(req)
	if err != nil {
		t.Fatalf("base Evaluate: %v", err)
	}
	// Budget cap MaxChallengesPerCheck == 4 must retain priority repairs and sustained changes over unreliable.
	if len(base.Challenges) != spec.DefaultBudgets().MaxChallengesPerCheck {
		t.Fatalf("expected budget-capped 4 challenges, got %d", len(base.Challenges))
	}
	flickerCount := 0
	sustainedCount := 0
	for _, ch := range base.Challenges {
		switch ch.ReasonCode {
		case spec.ReasonFlickerRepair:
			flickerCount++
		case spec.ReasonSustainedChange:
			sustainedCount++
		case spec.ReasonUnreliableWindow:
			t.Fatalf("priority cap should have retained flickers and sustained changes over unreliable: %+v", base.Challenges)
		}
	}
	if flickerCount != 2 || sustainedCount != 2 {
		t.Fatalf("expected 2 flicker repairs + 2 sustained changes under budget cap, got flicker=%d sustained=%d", flickerCount, sustainedCount)
	}
	baseJSON, err := json.Marshal(base)
	if err != nil {
		t.Fatalf("marshal base: %v", err)
	}

	// Shuffle observations and estimates with 16 deterministic local PRNG seeds (zero global math/rand).
	for seed := uint64(1); seed <= 16; seed++ {
		rng := newSplitMix64(seed * 0x9e3779b97f4a7c15)
		shufObs := slices.Clone(obs)
		shufEst := slices.Clone(ests)
		shuffleSlice(&rng, shufObs)
		shuffleSlice(&rng, shufEst)

		got, err := noise.Evaluate(noise.Request{
			EpisodeID:    testEpisodeID,
			Mask:         spec.ControlMask{Noise: true},
			Observations: shufObs,
			Estimates:    shufEst,
		})
		if err != nil {
			t.Fatalf("seed %d Evaluate: %v", seed, err)
		}
		gotJSON, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("marshal seed %d: %v", seed, err)
		}
		if !bytes.Equal(gotJSON, baseJSON) {
			t.Fatalf("permutation seed %d produced different output:\ngot:  %s\nwant: %s", seed, gotJSON, baseJSON)
		}
	}

	// Long RevisionID fallback produces bounded valid ChallengeID <= spec.MaxIDLen.
	longID := strings.Repeat("a", 120)
	longEsts := []spec.Estimate{
		makeEst("e-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-c1"),
		makeEst(longID, 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-c2"),
		makeEst("e-3", 3, 300, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-c3"),
	}
	longRes, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		Observations: obs[:3],
		Estimates:    longEsts,
	})
	if err != nil || len(longRes.Challenges) != 1 {
		t.Fatalf("long RevisionID Evaluate = (%+v, %v)", longRes, err)
	}
	if err := longRes.Challenges[0].Validate(); err != nil {
		t.Fatalf("long RevisionID challenge failed Validate: %v", err)
	}
}

func TestEvaluate_FlickerFollowedBySustainedAndMultiRole(t *testing.T) {
	obs := []spec.Observation{
		makeObs("obs-p1", "root-main", 1, 100, 10000, "main_camera", spec.ObsAvailable),
		makeObs("obs-p2", "root-main", 2, 200, 10000, "main_camera", spec.ObsAvailable),
		makeObs("obs-p3", "root-main", 3, 300, 10000, "main_camera", spec.ObsAvailable),
		makeObs("obs-p4", "root-main", 4, 400, 10000, "main_camera", spec.ObsAvailable),
		makeObs("obs-p5", "root-main", 5, 500, 10000, "main_camera", spec.ObsAvailable),
		makeObs("obs-a1", "root-alt", 1, 100, 10000, "mirrored_horizontal", spec.ObsAvailable),
		makeObs("obs-a2", "root-alt", 2, 200, 10000, "mirrored_horizontal", spec.ObsAvailable),
		makeObs("obs-a3", "root-alt", 3, 300, 10000, "mirrored_horizontal", spec.ObsAvailable),
	}

	// Primary: A -> B -> A -> B -> B (flicker repair at turn 2, disputed at turn 3, sustained change at turn 4).
	// Alternate: right -> left -> left (sustained change in mirrored coordinates, isolated from primary).
	ests := []spec.Estimate{
		makeEst("est-p1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-p1"),
		makeEst("est-p2", 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-p2"),
		makeEst("est-p3", 3, 300, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-p3"),
		makeEst("est-p4", 4, 400, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-p4"),
		makeEst("est-p5", 5, 500, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-p5"),
		makeEst("est-a1", 1, 100, "cup", spec.RoleAlternate, "right", "unknown", "unknown", "obs-a1"),
		makeEst("est-a2", 2, 200, "cup", spec.RoleAlternate, "left", "unknown", "unknown", "obs-a2"),
		makeEst("est-a3", 3, 300, "cup", spec.RoleAlternate, "left", "unknown", "unknown", "obs-a3"),
	}

	cfg := noise.DefaultConfig()
	cfg.Roles = []spec.EstimateRole{spec.RolePrimary, spec.RoleAlternate}
	res, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		Observations: obs,
		Estimates:    ests,
		Config:       cfg,
	})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if res.FlickerRepairs != 1 || res.SustainedChanges != 2 || res.DisputedWindows != 1 {
		t.Fatalf("unexpected counts (want flicker=1 sustained=2 disputed=1): %+v", res)
	}

	// Slow reversal exceeding MaxFlickerMs flags UnreliableWindow with zero false repair.
	slowEsts := []spec.Estimate{
		makeEst("est-s1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-p1"),
		makeEst("est-s2", 2, 1500, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-p2"),
		makeEst("est-s3", 3, 3000, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-p3"),
	}
	slowCfg := noise.DefaultConfig()
	slowCfg.MaxFlickerMs = 1000
	slowRes, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		Observations: obs[:3],
		Estimates:    slowEsts,
		Config:       slowCfg,
	})
	if err != nil {
		t.Fatalf("Evaluate(slow reversal): %v", err)
	}
	if slowRes.FlickerRepairs != 0 || len(slowRes.Challenges) != 1 || slowRes.Challenges[0].ReasonCode != spec.ReasonUnreliableWindow {
		t.Fatalf("expected slow reversal to yield ReasonUnreliableWindow without repair, got %+v", slowRes)
	}
}

func TestConfigAndInputValidationErrors(t *testing.T) {
	obs := makeObs("obs-1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable)
	est := makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1")

	badCfgCases := []struct {
		name string
		cfg  noise.Config
	}{
		{"invalid_field", noise.Config{Fields: []spec.EstimateField{"depth"}}},
		{"invalid_role", noise.Config{Roles: []spec.EstimateRole{"oracle"}}},
		{"invalid_flicker_reason", noise.Config{FlickerReason: spec.ReasonMirroredFrame}},
		{"excess_max_challenges", noise.Config{MaxChallenges: 99}},
		{"excess_remaining_rounds", noise.Config{RemainingRounds: 5}},
		{"negative_reply_deadline", noise.Config{ReplyDeadline: -1}},
	}
	for _, tc := range badCfgCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := noise.Evaluate(noise.Request{
				EpisodeID:    testEpisodeID,
				Mask:         spec.ControlMask{Noise: true},
				Observations: []spec.Observation{obs},
				Estimates:    []spec.Estimate{est},
				Config:       tc.cfg,
			}); err == nil {
				t.Fatalf("expected config error for %s", tc.name)
			}
		})
	}

	// Duplicate observation ID, duplicate revision ID, mixed episode ID, lineage cycle.
	if _, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		Observations: []spec.Observation{obs, obs},
		Estimates:    []spec.Estimate{est},
	}); err == nil {
		t.Fatal("expected error for duplicate observation ID")
	}
	if _, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		Observations: []spec.Observation{obs},
		Estimates:    []spec.Estimate{est, est},
	}); err == nil {
		t.Fatal("expected error for duplicate revision ID")
	}
	otherEst := est
	otherEst.RevisionID = "est-2"
	otherEst.EpisodeID = "ep-other"
	if _, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		Observations: []spec.Observation{obs},
		Estimates:    []spec.Estimate{est, otherEst},
	}); err == nil {
		t.Fatal("expected error for mixed episode ID")
	}
	cycA := makeObs("cyc-a", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable, "cyc-b")
	cycB := makeObs("cyc-b", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable, "cyc-a")
	if _, err := noise.Evaluate(noise.Request{
		EpisodeID:    testEpisodeID,
		Mask:         spec.ControlMask{Noise: true},
		Observations: []spec.Observation{cycA, cycB},
		Estimates:    []spec.Estimate{est},
	}); err == nil {
		t.Fatal("expected error for observation lineage cycle")
	}
}

func TestValidateChallenge_WrongWayRejection(t *testing.T) {
	obs := []spec.Observation{
		makeObs("obs-1", "root-main", 1, 100, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-2", "root-main", 2, 200, 5000, "main_camera", spec.ObsAvailable),
		makeObs("obs-3", "root-main", 3, 300, 5000, "main_camera", spec.ObsAvailable),
	}
	abbEsts := []spec.Estimate{
		makeEst("est-1", 1, 100, "cup", spec.RolePrimary, "left", "unknown", "unknown", "obs-1"),
		makeEst("est-2", 2, 200, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-2"),
		makeEst("est-3", 3, 300, "cup", spec.RolePrimary, "right", "unknown", "unknown", "obs-3"),
	}

	wrongWay := spec.Challenge{
		ChallengeID:      "chal-wrong-way",
		EpisodeID:        testEpisodeID,
		SourceCheck:      spec.SwitchNoise,
		TargetRevisionID: "est-2",
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonFlickerRepair,
		ProposedValue:    "left",
		RivalValue:       "right",
		SupportingRefs:   []string{"obs-1", "obs-3"},
		ConflictingRefs:  []string{"obs-2"},
		RemainingRounds:  0,
		ReplyDeadline:    400,
	}
	if err := noise.ValidateChallenge(wrongWay, spec.ControlMask{Noise: true}, obs, abbEsts, noise.DefaultConfig()); err == nil {
		t.Fatal("expected wrong-way FlickerRepair on A->B->B to be rejected")
	}

	if err := noise.ValidateChallenge(wrongWay, spec.ControlMask{Noise: false}, obs, abbEsts, noise.DefaultConfig()); err == nil {
		t.Fatal("expected disabled ControlMask.Noise to reject challenge")
	}

	badSustained := spec.Challenge{
		ChallengeID:      "chal-bad-sustained",
		EpisodeID:        testEpisodeID,
		SourceCheck:      spec.SwitchNoise,
		TargetRevisionID: "est-2",
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonSustainedChange,
		ProposedValue:    "left",
		RivalValue:       "right",
		SupportingRefs:   []string{"obs-2", "obs-3"},
		ConflictingRefs:  []string{},
		RemainingRounds:  0,
		ReplyDeadline:    400,
	}
	if err := noise.ValidateChallenge(badSustained, spec.ControlMask{Noise: true}, obs, abbEsts, noise.DefaultConfig()); err == nil {
		t.Fatal("expected SustainedChange altering curr value to be rejected")
	}
}

func TestMovingCupGoldenIntegration(t *testing.T) {
	fixPath := filepath.Join("..", "..", "fari", "testdata", "moving_cup_golden.json")
	fix, err := fari.LoadGoldenFixture(fixPath)
	if err != nil {
		t.Fatalf("LoadGoldenFixture(%s): %v", fixPath, err)
	}

	res, err := noise.EvaluateEpisode(fix.Episode.Plan, fix.Episode.Observations, fix.Episode.Estimates, noise.DefaultConfig())
	if err != nil {
		t.Fatalf("EvaluateEpisode(golden): %v", err)
	}
	if !res.Active || res.FlickerRepairs != 1 {
		t.Fatalf("unexpected golden result summary: %+v", res)
	}

	// Verify Horizontal verdicts across all 6 turns match moving_cup_golden.json TurnExpectations.
	horizByTurn := make(map[int]noise.WindowAssessment)
	for _, w := range res.Windows {
		if w.Field == spec.FieldHorizontal {
			horizByTurn[w.Turn] = w
		} else if w.Field == spec.FieldVertical && w.Repaired {
			t.Fatalf("unexpected Vertical repair on moving_cup_golden: %+v", w)
		}
	}
	for _, want := range fix.Rubric.TurnExpectations {
		got, ok := horizByTurn[want.Turn]
		if !ok {
			t.Fatalf("missing Horizontal window assessment for turn %d", want.Turn)
		}
		if got.Verdict != want.TemporalVerdict {
			t.Fatalf("turn %d TemporalVerdict = %q, want %q", want.Turn, got.Verdict, want.TemporalVerdict)
		}
	}

	// Verify Turn 4 FlickerRepair challenge matches the golden fixture's repair semantics.
	var t4Flicker *spec.Challenge
	for i := range res.Challenges {
		ch := &res.Challenges[i]
		if ch.TargetRevisionID == "est-t4-primary" && ch.ReasonCode == spec.ReasonFlickerRepair {
			t4Flicker = ch
			break
		}
	}
	if t4Flicker == nil {
		t.Fatalf("missing Turn 4 FlickerRepair challenge in %+v", res.Challenges)
	}
	if t4Flicker.ProposedValue != "right" ||
		t4Flicker.RivalValue != "center" ||
		!slices.Equal(t4Flicker.SupportingRefs, []string{"obs-t3-main", "obs-t5-main"}) ||
		!slices.Equal(t4Flicker.ConflictingRefs, []string{"obs-t4-main"}) {
		t.Fatalf("Turn 4 FlickerRepair mismatch: %+v", *t4Flicker)
	}
}

func TestASTImportIsolationAndForbiddenFieldTags(t *testing.T) {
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
			if p == "math/rand" || strings.HasPrefix(p, "math/rand/") {
				t.Fatalf("forbidden math/rand import %q in %s", p, entry.Name())
			}
			if strings.Contains(p, ".") {
				if p != "github.com/WillBeebe/cogitamus/lab/resilience/spec" &&
					p != "github.com/WillBeebe/cogitamus/lab/resilience/fari" &&
					p != "github.com/WillBeebe/cogitamus/lab/resilience/control/noise" {
					t.Fatalf("blinding violation: %s imports non-allowed external/sibling package %q", entry.Name(), p)
				}
			}
		}
	}
	if goFiles == 0 {
		t.Fatal("expected Go files in lab/resilience/control/noise")
	}

	forbidden := []string{
		"expected", "truth", "ground_truth", "answer_key", "sealed_key",
		"hidden_cause", "common_cause", "fault", "corrupt", "offline",
		"grant", "permission", "capability", "lease", "authorize",
		"origin_count", "independent_origin", "root_count", "independent_count",
	}
	for _, rt := range []reflect.Type{
		reflect.TypeFor[noise.Config](),
		reflect.TypeFor[noise.Request](),
		reflect.TypeFor[noise.WindowInput](),
		reflect.TypeFor[noise.WindowCheck](),
		reflect.TypeFor[noise.WindowAssessment](),
		reflect.TypeFor[noise.Result](),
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
			walk(f.Type, prefix+f.Name+".")
		}
	}
	walk(typ, "")
}

type splitMix64 uint64

func newSplitMix64(seed uint64) splitMix64 {
	return splitMix64(seed)
}

func (s *splitMix64) next() uint64 {
	*s += 0x9e3779b97f4a7c15
	z := uint64(*s)
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func shuffleSlice[T any](rng *splitMix64, s []T) {
	for i := len(s) - 1; i > 0; i-- {
		j := int(rng.next() % uint64(i+1))
		s[i], s[j] = s[j], s[i]
	}
}
