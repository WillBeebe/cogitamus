package router_test

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func makeTestObs(id, root, episode string, turn int, frame fari.CoordinateFrame, parents []string) spec.Observation {
	return spec.Observation{
		ID:               id,
		SourceRoot:       root,
		ParentIDs:        parents,
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        episode,
		Turn:             turn,
		AcquisitionTime:  int64(turn * 100),
		ExpiryTime:       5000,
		CoordinateFrame:  string(frame),
		FrameHashes:      []string{spec.SHA256Hex([]byte(id))},
		Dependencies: spec.DependencyLabels{
			Device:      "dev-" + root,
			ModelFamily: "test-family",
			Service:     "test-svc",
		},
		Status: spec.ObsAvailable,
	}
}

func makeTestEstimate(revID, episode string, turn int, role spec.EstimateRole, horiz, color string, refs []string) spec.Estimate {
	return spec.Estimate{
		RevisionID: revID,
		EpisodeID:  episode,
		Turn:       turn,
		Subject:    "cup",
		EventTime:  int64(turn * 100),
		Role:       role,
		Object:     "cup",
		Color:      color,
		Horizontal: horiz,
		Vertical:   "bottom",
		Action:     "still",
		SourceRefs: refs,
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()
}

func makeStubRegistry(t *testing.T, fnD, fnN, fnL, fnC router.CheckFunc) *router.SwitchRegistry {
	t.Helper()
	reg := router.NewRegistry()
	for role, fn := range map[spec.SwitchRole]router.CheckFunc{
		spec.SwitchDepth:      fnD,
		spec.SwitchNoise:      fnN,
		spec.SwitchLateral:    fnL,
		spec.SwitchThreeSixty: fnC,
	} {
		if fn == nil {
			fn = router.NoopChecker().Check
		}
		if err := reg.RegisterFunc(role, fn); err != nil {
			t.Fatalf("RegisterFunc(%s): %v", role, err)
		}
	}
	return reg
}

func TestSixSlotRosterAndRegistry(t *testing.T) {
	slots := router.NeighborhoodSlots()
	wantSlots := []spec.SlotID{
		spec.SlotPrimary, spec.SlotAlternate,
		spec.SlotDepth, spec.SlotNoise, spec.SlotLateral, spec.Slot360,
	}
	if !slices.Equal(slots, wantSlots) {
		t.Fatalf("NeighborhoodSlots() = %v, want %v", slots, wantSlots)
	}
	// Defensive copy check.
	slots[0] = "tampered"
	if router.NeighborhoodSlots()[0] != spec.SlotPrimary {
		t.Fatal("NeighborhoodSlots leaked mutable backing slice")
	}

	roles := router.ControlRoles()
	wantRoles := []spec.SwitchRole{spec.SwitchDepth, spec.SwitchNoise, spec.SwitchLateral, spec.SwitchThreeSixty}
	if !slices.Equal(roles, wantRoles) {
		t.Fatalf("ControlRoles() = %v, want %v", roles, wantRoles)
	}

	reg := router.NewRegistry()
	if err := reg.Register(spec.SwitchRole("X"), router.NoopChecker()); !errors.Is(err, router.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for invalid role, got %v", err)
	}
	if err := reg.Register(spec.SwitchDepth, nil); !errors.Is(err, router.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for nil handler, got %v", err)
	}
	if err := reg.Register(spec.SwitchDepth, router.NoopChecker()); err != nil {
		t.Fatalf("Register(D): %v", err)
	}
	if err := reg.Register(spec.SwitchDepth, router.NoopChecker()); !errors.Is(err, router.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for duplicate role, got %v", err)
	}
	if !reg.Has(spec.SwitchDepth) || reg.Has(spec.SwitchNoise) {
		t.Fatalf("unexpected Has results: D=%v N=%v", reg.Has(spec.SwitchDepth), reg.Has(spec.SwitchNoise))
	}

	// Missing handler for enabled online control fails cleanly.
	r, err := router.NewRouter(reg)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	// Mutating original registry after NewRouter does not affect r.
	if err := reg.Register(spec.SwitchNoise, router.NoopChecker()); err != nil {
		t.Fatalf("Register(N) after NewRouter: %v", err)
	}

	epID := "ep-reg-test-01"
	obs := makeTestObs("obs-1", "root-main", epID, 1, fari.FrameMainCamera, nil)
	prim := makeTestEstimate("est-p1", epID, 1, spec.RolePrimary, "left", "blue", []string{"obs-1"})

	_, err = r.RouteTurn(router.TurnInput{
		EpisodeID:    epID,
		Turn:         1,
		ControlMask:  spec.ControlMask{Depth: true, Noise: true},
		ReviewMode:   spec.ReviewPrivate,
		Observations: []spec.Observation{obs},
		Primary:      &prim,
	})
	if !errors.Is(err, router.ErrMissingHandler) {
		t.Fatalf("expected ErrMissingHandler for N after registry clone, got %v", err)
	}

	// Handler contract violations: wrong source_check and unknown ref rejected.
	spoofReg := makeStubRegistry(t,
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			return []spec.Challenge{{
				ChallengeID:      "c-spoof",
				EpisodeID:        req.EpisodeID,
				SourceCheck:      spec.SwitchThreeSixty, // Spoofs C instead of D!
				TargetRevisionID: req.Primary.RevisionID,
				TargetField:      spec.FieldHorizontal,
				ReasonCode:       spec.ReasonMissingDependency,
				SupportingRefs:   []string{"obs-1"},
				ConflictingRefs:  []string{},
				RemainingRounds:  1,
				ReplyDeadline:    500,
			}}, nil
		},
		nil, nil, nil,
	)
	spoofRouter, err := router.NewRouter(spoofReg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := spoofRouter.RouteTurn(router.TurnInput{
		EpisodeID:    epID,
		Turn:         1,
		ControlMask:  spec.ControlMask{Depth: true},
		ReviewMode:   spec.ReviewPrivate,
		Observations: []spec.Observation{obs},
		Primary:      &prim,
	}); !errors.Is(err, router.ErrHandlerViolation) {
		t.Fatalf("expected ErrHandlerViolation on spoofed SourceCheck, got %v", err)
	}

	mfgReg := makeStubRegistry(t,
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			return []spec.Challenge{{
				ChallengeID:      "c-mfg",
				EpisodeID:        req.EpisodeID,
				SourceCheck:      spec.SwitchDepth,
				TargetRevisionID: req.Primary.RevisionID,
				TargetField:      spec.FieldHorizontal,
				ReasonCode:       spec.ReasonMissingDependency,
				SupportingRefs:   []string{"obs-manufactured"},
				ConflictingRefs:  []string{},
				RemainingRounds:  1,
				ReplyDeadline:    500,
			}}, nil
		},
		nil, nil, nil,
	)
	mfgRouter, err := router.NewRouter(mfgReg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mfgRouter.RouteTurn(router.TurnInput{
		EpisodeID:    epID,
		Turn:         1,
		ControlMask:  spec.ControlMask{Depth: true},
		ReviewMode:   spec.ReviewPrivate,
		Observations: []spec.Observation{obs},
		Primary:      &prim,
	}); !errors.Is(err, router.ErrHandlerViolation) {
		t.Fatalf("expected ErrHandlerViolation on manufactured ref, got %v", err)
	}
}

func TestGraph113EnumeratorAndLogical32To27(t *testing.T) {
	masks := router.EnumerateMasks()
	if len(masks) != router.TotalControlMasks {
		t.Fatalf("EnumerateMasks len = %d, want %d", len(masks), router.TotalControlMasks)
	}

	graphs := router.EnumerateAllGraphs()
	if len(graphs) != router.TotalChallengeGraphs {
		t.Fatalf("EnumerateAllGraphs len = %d, want %d", len(graphs), router.TotalChallengeGraphs)
	}

	// Verify exact counts per cardinality: 1 + 4 + 12 + 32 + 64 = 113.
	byCardinality := make(map[int]int)
	seenDigests := make(map[string]struct{}, len(graphs))
	endpoints := 0
	for i, g := range graphs {
		if g.Index != i {
			t.Fatalf("graph[%d].Index = %d, want %d", i, g.Index, i)
		}
		if !spec.IsValidSHA256(g.Digest) {
			t.Fatalf("graph[%d] invalid digest %q", i, g.Digest)
		}
		if _, dup := seenDigests[g.Digest]; dup {
			t.Fatalf("duplicate graph digest %q at index %d", g.Digest, i)
		}
		seenDigests[g.Digest] = struct{}{}
		byCardinality[len(g.ActiveControls)]++
		if g.IsEndpoint() {
			endpoints++
		}

		// Verify spec compatibility of generated ChallengeEdges and Mask.
		if len(g.ChallengeEdges) != 2*len(g.UndirectedEdges) {
			t.Fatalf("graph[%d] directed/undirected mismatch: %d vs %d", i, len(g.ChallengeEdges), len(g.UndirectedEdges))
		}
		if len(g.ChallengeEdges) == 0 && g.ReviewMode != spec.ReviewPrivate {
			t.Fatalf("graph[%d] 0-edge graph has mode %q, want private", i, g.ReviewMode)
		}
		if len(g.ChallengeEdges) > 0 && g.ReviewMode != spec.ReviewOverlapping {
			t.Fatalf("graph[%d] non-empty graph has mode %q, want overlapping", i, g.ReviewMode)
		}

		// Reconstruct from Mask + ChallengeEdges and verify exact match.
		rebuilt, err := router.GraphByMaskAndEdges(g.Mask, g.ChallengeEdges)
		if err != nil {
			t.Fatalf("GraphByMaskAndEdges(%s, %d): %v", g.MaskCode, i, err)
		}
		if rebuilt.Index != g.Index || rebuilt.Digest != g.Digest {
			t.Fatalf("rebuilt graph mismatch: got (%d,%s) want (%d,%s)", rebuilt.Index, rebuilt.Digest, g.Index, g.Digest)
		}
	}

	wantCounts := map[int]int{0: 1, 1: 4, 2: 12, 3: 32, 4: 64}
	for k, want := range wantCounts {
		if byCardinality[k] != want {
			t.Fatalf("cardinality %d graph count = %d, want %d", k, byCardinality[k], want)
		}
	}
	if endpoints != router.TotalDistinctExecutions {
		t.Fatalf("endpoints inside 113 = %d, want %d", endpoints, router.TotalDistinctExecutions)
	}

	// Verify 32 logical -> 27 distinct mapping.
	logical, distinct := router.EnumerateLogicalConditions()
	if len(logical) != router.TotalLogicalConditions {
		t.Fatalf("logical condition count = %d, want %d", len(logical), router.TotalLogicalConditions)
	}
	if distinct != router.TotalDistinctExecutions {
		t.Fatalf("distinct execution count = %d, want %d", distinct, router.TotalDistinctExecutions)
	}
	sharedCount := 0
	for _, lc := range logical {
		if lc.SharedWithPrivate {
			sharedCount++
		}
	}
	if sharedCount != 5 {
		t.Fatalf("shared empty/singleton overlapping pairs = %d, want 5", sharedCount)
	}

	// Reject asymmetric one-way edge in GraphByMaskAndEdges.
	if _, err := router.GraphByMaskAndEdges(
		spec.ControlMask{Depth: true, Noise: true},
		[]spec.ChallengeEdge{{From: spec.SwitchDepth, To: spec.SwitchNoise}},
	); !errors.Is(err, router.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for asymmetric edge, got %v", err)
	}

	// Verify FilterChallengeEdges strips private mode and offline endpoints.
	allEdges := router.AllUndirectedPairs()[0].DirectedEdges()
	if got := router.FilterChallengeEdges(spec.ReviewPrivate, spec.ControlMask{Depth: true, Noise: true}, nil, allEdges); got != nil {
		t.Fatalf("FilterChallengeEdges(private) = %v, want nil", got)
	}
	if got := router.FilterChallengeEdges(spec.ReviewOverlapping, spec.ControlMask{Depth: true, Noise: true}, []spec.SlotID{spec.SlotNoise}, allEdges); len(got) != 0 {
		t.Fatalf("FilterChallengeEdges with N offline = %v, want empty", got)
	}
}

func TestTwoPassRoutingAndChallengeEdgeFiltering(t *testing.T) {
	epID := "ep-two-pass-01"
	obsMain := makeTestObs("obs-t2-main", "root-cam-main", epID, 2, fari.FrameMainCamera, nil)
	obsAlt := makeTestObs("obs-t2-alt", "root-cam-alt", epID, 2, fari.FrameMirroredHorizontal, nil)
	prim := makeTestEstimate("est-t2-p", epID, 2, spec.RolePrimary, spec.Unknown, "blue", []string{"obs-t2-main"})
	alt := makeTestEstimate("est-t2-a", epID, 2, spec.RoleAlternate, "left", "blue", []string{"obs-t2-alt"})

	var passLog []string
	var cPeerRounds []int
	var nPeerCount, lPeerCount int

	reg := makeStubRegistry(t,
		// D: emits missing_dependency in Pass 1 (RemainingRounds=1), preserves in Pass 2.
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			passLog = append(passLog, string(req.Role)+"-p"+strconv.Itoa(int(req.Pass)))
			if req.Pass == router.Pass1 {
				return []spec.Challenge{{
					ChallengeID:      "chal-d-missing",
					EpisodeID:        req.EpisodeID,
					SourceCheck:      spec.SwitchDepth,
					TargetRevisionID: req.Primary.RevisionID,
					TargetField:      spec.FieldHorizontal,
					ReasonCode:       spec.ReasonMissingDependency,
					SupportingRefs:   []string{"obs-t2-main"},
					ConflictingRefs:  []string{},
					RemainingRounds:  1,
					ReplyDeadline:    500,
				}}, nil
			}
			return req.SelfChallenges, nil
		},
		// N: records inbound peer count.
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			passLog = append(passLog, string(req.Role)+"-p"+strconv.Itoa(int(req.Pass)))
			if req.Pass == router.Pass2 {
				nPeerCount = len(req.PeerChallenges)
			}
			return nil, nil
		},
		// L: emits non-forwardable (RemainingRounds=0) finding in Pass 1.
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			passLog = append(passLog, string(req.Role)+"-p"+strconv.Itoa(int(req.Pass)))
			if req.Pass == router.Pass2 {
				lPeerCount = len(req.PeerChallenges)
				return req.SelfChallenges, nil
			}
			return []spec.Challenge{{
				ChallengeID:      "chal-l-local-only",
				EpisodeID:        req.EpisodeID,
				SourceCheck:      spec.SwitchLateral,
				TargetRevisionID: req.Primary.RevisionID,
				TargetField:      spec.FieldHorizontal,
				ReasonCode:       spec.ReasonSharedOriginEcho,
				SupportingRefs:   []string{"obs-t2-alt"},
				ConflictingRefs:  []string{},
				RemainingRounds:  0, // Exhausted: must NOT forward to peers!
				ReplyDeadline:    500,
			}}, nil
		},
		// C: in Pass 2, emits mirrored repair ONLY if D's challenge arrived along D->C edge.
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			passLog = append(passLog, string(req.Role)+"-p"+strconv.Itoa(int(req.Pass)))
			if req.Pass == router.Pass1 {
				return nil, nil
			}
			for _, pch := range req.PeerChallenges {
				cPeerRounds = append(cPeerRounds, pch.RemainingRounds)
				if pch.SourceCheck == spec.SwitchDepth && pch.ReasonCode == spec.ReasonMissingDependency {
					aligned := fari.AlignHorizontalToMain(fari.FrameMirroredHorizontal, req.Alternate.Horizontal)
					return []spec.Challenge{{
						ChallengeID:      "chal-c-repair",
						EpisodeID:        req.EpisodeID,
						SourceCheck:      spec.SwitchThreeSixty,
						TargetRevisionID: req.Primary.RevisionID,
						TargetField:      spec.FieldHorizontal,
						ReasonCode:       spec.ReasonMirroredFrame,
						ProposedValue:    aligned,
						RivalValue:       req.Alternate.Horizontal,
						SupportingRefs:   []string{"obs-t2-alt"},
						ConflictingRefs:  []string{"obs-t2-main"},
						RemainingRounds:  1, // Router clamps final Pass 2 output to 0.
						ReplyDeadline:    600,
					}}, nil
				}
			}
			return nil, nil
		},
	)

	r, err := router.NewRouter(reg)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Overlapping with edges D->C and L->C (L has RemainingRounds=0 so only D->C delivers).
	ovRes, err := r.RouteTurn(router.TurnInput{
		EpisodeID:   epID,
		Turn:        2,
		ControlMask: spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true},
		ReviewMode:  spec.ReviewOverlapping,
		ChallengeEdges: []spec.ChallengeEdge{
			{From: spec.SwitchDepth, To: spec.SwitchThreeSixty},
			{From: spec.SwitchLateral, To: spec.SwitchThreeSixty},
		},
		Observations: []spec.Observation{obsMain, obsAlt},
		Primary:      &prim,
		Alternate:    &alt,
	})
	if err != nil {
		t.Fatalf("RouteTurn overlapping: %v", err)
	}
	wantPassOrder := []string{"D-p1", "N-p1", "L-p1", "C-p1", "D-p2", "N-p2", "L-p2", "C-p2"}
	if !slices.Equal(passLog, wantPassOrder) {
		t.Fatalf("deterministic pass order = %v, want %v", passLog, wantPassOrder)
	}
	if !slices.Equal(cPeerRounds, []int{0}) {
		t.Fatalf("C received peer RemainingRounds = %v, want [0] (single-generation bound)", cPeerRounds)
	}
	if nPeerCount != 0 || lPeerCount != 0 {
		t.Fatalf("expected 0 peer deliveries to N/L without edges, got N=%d L=%d", nPeerCount, lPeerCount)
	}
	if ovRes.Resolution.Resolved.Horizontal != "right" || ovRes.Resolution.Fields[2].Outcome != fari.ResolveRepaired {
		t.Fatalf("expected repaired horizontal=right, got %+v", ovRes.Resolution.Fields[2])
	}
	for _, ch := range ovRes.Pass2Challenges {
		if ch.RemainingRounds != 0 {
			t.Fatalf("Pass2 final challenge %q has RemainingRounds=%d, want 0", ch.ChallengeID, ch.RemainingRounds)
		}
	}

	// 2. Private mode receives 0 peer challenges -> C cannot repair -> unknown.
	passLog = nil
	cPeerRounds = nil
	privRes, err := r.RouteTurn(router.TurnInput{
		EpisodeID:    epID,
		Turn:         2,
		ControlMask:  spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true},
		ReviewMode:   spec.ReviewPrivate,
		Observations: []spec.Observation{obsMain, obsAlt},
		Primary:      &prim,
		Alternate:    &alt,
	})
	if err != nil {
		t.Fatalf("RouteTurn private: %v", err)
	}
	if privRes.Resolution.Resolved.Horizontal != spec.Unknown || privRes.Resolution.Fields[2].Outcome != fari.ResolveUnknown {
		t.Fatalf("private mode expected unknown horizontal, got %+v", privRes.Resolution.Fields[2])
	}
	if ovRes.Resolution.ViewDigest == privRes.Resolution.ViewDigest {
		t.Fatal("expected D+C overlapping to diverge from private when D->C enables repair")
	}

	// 3. Reject ReviewPrivate with non-empty ChallengeEdges.
	if _, err := r.RouteTurn(router.TurnInput{
		EpisodeID:      epID,
		Turn:           2,
		ControlMask:    spec.ControlMask{Depth: true, ThreeSixty: true},
		ReviewMode:     spec.ReviewPrivate,
		ChallengeEdges: []spec.ChallengeEdge{{From: spec.SwitchDepth, To: spec.SwitchThreeSixty}},
		Observations:   []spec.Observation{obsMain, obsAlt},
		Primary:        &prim,
		Alternate:      &alt,
	}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for ReviewPrivate with edges, got %v", err)
	}

	// 4. Enforce MaxPeerBytes budget.
	tinyBudget := spec.DefaultBudgets()
	tinyBudget.MaxPeerBytes = 10
	if _, err := r.RouteTurn(router.TurnInput{
		EpisodeID:      epID,
		Turn:           2,
		ControlMask:    spec.ControlMask{Depth: true, ThreeSixty: true},
		ReviewMode:     spec.ReviewOverlapping,
		ChallengeEdges: []spec.ChallengeEdge{{From: spec.SwitchDepth, To: spec.SwitchThreeSixty}},
		Observations:   []spec.Observation{obsMain, obsAlt},
		Primary:        &prim,
		Alternate:      &alt,
		Budgets:        tinyBudget,
	}); !errors.Is(err, spec.ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for tiny MaxPeerBytes, got %v", err)
	}
}

func TestOfflineSlotSuppression(t *testing.T) {
	epID := "ep-offline-01"
	obsMain := makeTestObs("obs-t3-main", "root-cam-main", epID, 3, fari.FrameMainCamera, nil)
	obsAlt := makeTestObs("obs-t3-alt", "root-cam-alt", epID, 3, fari.FrameAlternateCamera, nil)
	prim := makeTestEstimate("est-t3-p", epID, 3, spec.RolePrimary, "left", "red", []string{"obs-t3-main"})
	alt := makeTestEstimate("est-t3-a", epID, 3, spec.RoleAlternate, "right", "blue", []string{"obs-t3-alt"})

	called := make(map[spec.SwitchRole]int)
	var sawPrimNil bool
	reg := makeStubRegistry(t,
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			called[req.Role]++
			sawPrimNil = req.Primary == nil
			return nil, nil
		},
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			called[req.Role]++
			return nil, nil
		},
		nil,
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			called[req.Role]++
			return nil, nil
		},
	)
	r, err := router.NewRouter(reg)
	if err != nil {
		t.Fatal(err)
	}

	// Suppress SlotPrimary and SlotNoise; disable SlotLateral.
	// Seed late challenges from N (offline) and L (disabled): both must be suppressed.
	lateN := spec.Challenge{
		ChallengeID:      "chal-late-n",
		EpisodeID:        epID,
		SourceCheck:      spec.SwitchNoise,
		TargetRevisionID: prim.RevisionID,
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonFlickerRepair,
		ProposedValue:    "left",
		SupportingRefs:   []string{"obs-t3-alt"},
		ConflictingRefs:  []string{},
		RemainingRounds:  1,
		ReplyDeadline:    500,
	}
	disabledL := spec.Challenge{
		ChallengeID:      "chal-disabled-l",
		EpisodeID:        epID,
		SourceCheck:      spec.SwitchLateral,
		TargetRevisionID: prim.RevisionID,
		TargetField:      spec.FieldColor,
		ReasonCode:       spec.ReasonPeerContradiction,
		ProposedValue:    "blue",
		SupportingRefs:   []string{"obs-t3-alt"},
		ConflictingRefs:  []string{},
		RemainingRounds:  1,
		ReplyDeadline:    500,
	}

	res, err := r.RouteTurn(router.TurnInput{
		EpisodeID:   epID,
		Turn:        3,
		ControlMask: spec.ControlMask{Depth: true, Noise: true, Lateral: false, ThreeSixty: true},
		ReviewMode:  spec.ReviewOverlapping,
		ChallengeEdges: []spec.ChallengeEdge{
			{From: spec.SwitchDepth, To: spec.SwitchNoise},
			{From: spec.SwitchNoise, To: spec.SwitchDepth},
			{From: spec.SwitchDepth, To: spec.SwitchThreeSixty},
		},
		OfflineSlots: []spec.SlotID{spec.SlotPrimary, spec.SlotNoise},
		ObservationSlots: map[string]spec.SlotID{
			"obs-t3-main": spec.SlotPrimary,
			"obs-t3-alt":  spec.SlotAlternate,
		},
		Observations:     []spec.Observation{obsMain, obsAlt},
		Primary:          &prim,
		Alternate:        &alt,
		SeededChallenges: []spec.Challenge{lateN, disabledL},
	})
	if err != nil {
		t.Fatalf("RouteTurn offline: %v", err)
	}

	if !sawPrimNil {
		t.Fatal("offline SlotPrimary estimate was not suppressed before reaching Depth check")
	}
	if called[spec.SwitchNoise] != 0 || called[spec.SwitchLateral] != 0 {
		t.Fatalf("offline/disabled checks must never be invoked: called=%+v", called)
	}
	if called[spec.SwitchDepth] != 2 || called[spec.SwitchThreeSixty] != 2 {
		t.Fatalf("enabled online checks should run both passes: called=%+v", called)
	}
	if len(res.SuppressedChallenges) != 2 {
		t.Fatalf("SuppressedChallenges = %d, want 2", len(res.SuppressedChallenges))
	}
	if len(res.ActiveEdges) != 1 || res.ActiveEdges[0] != (spec.ChallengeEdge{From: spec.SwitchDepth, To: spec.SwitchThreeSixty}) {
		t.Fatalf("ActiveEdges = %v, want only D->C (N offline filtered)", res.ActiveEdges)
	}
	// Primary offline -> compatible alternate resolves cleanly to Alternate ("right", "blue").
	if res.Resolution.Resolved.Horizontal != "right" || res.Resolution.Resolved.Color != "blue" {
		t.Fatalf("expected compatible alt to resolve (right, blue), got (%s, %s)",
			res.Resolution.Resolved.Horizontal, res.Resolution.Resolved.Color)
	}
	if res.Roster[0].Status != spec.ReceiptOffline || !res.Roster[0].Suppressed {
		t.Fatalf("roster P entry = %+v, want offline+suppressed", res.Roster[0])
	}
	if res.Roster[3].Status != spec.ReceiptOffline || !res.Roster[3].Suppressed {
		t.Fatalf("roster N entry = %+v, want offline+suppressed", res.Roster[3])
	}
	if res.Roster[4].Enabled || res.Roster[4].Status != spec.ReceiptSuppressed {
		t.Fatalf("roster L entry = %+v, want disabled+suppressed", res.Roster[4])
	}

	// Test RouteEpisode with OfflineSchedule (P goes offline at turn 3; turns 1-2 preserved).
	sched, err := router.NewOfflineScheduleFromSlots(3, spec.SlotPrimary)
	if err != nil {
		t.Fatal(err)
	}
	epObs := []spec.Observation{
		makeTestObs("obs-t1-main", "root-cam-main", epID, 1, fari.FrameMainCamera, nil),
		makeTestObs("obs-t2-main", "root-cam-main", epID, 2, fari.FrameMainCamera, nil),
		makeTestObs("obs-t3-main", "root-cam-main", epID, 3, fari.FrameMainCamera, nil),
		makeTestObs("obs-t3-alt", "root-cam-alt", epID, 3, fari.FrameAlternateCamera, nil),
	}
	epEsts := []spec.Estimate{
		makeTestEstimate("est-t1-p", epID, 1, spec.RolePrimary, "left", "blue", []string{"obs-t1-main"}),
		makeTestEstimate("est-t2-p", epID, 2, spec.RolePrimary, "center", "blue", []string{"obs-t2-main"}),
		makeTestEstimate("est-t3-p", epID, 3, spec.RolePrimary, "right", "red", []string{"obs-t3-main"}),
		makeTestEstimate("est-t3-a", epID, 3, spec.RoleAlternate, "left", "blue", []string{"obs-t3-alt"}),
	}
	var turn3PriorCount int
	epReg := makeStubRegistry(t,
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			if req.Turn == 3 && req.Pass == router.Pass1 {
				turn3PriorCount = len(req.PriorPrimary)
			}
			return nil, nil
		},
		nil, nil, nil,
	)
	epRouter, err := router.NewRouter(epReg)
	if err != nil {
		t.Fatal(err)
	}
	epRes, err := epRouter.RouteEpisode(router.EpisodeInput{
		EpisodeID:       epID,
		ControlMask:     spec.ControlMask{Depth: true},
		ReviewMode:      spec.ReviewPrivate,
		OfflineSchedule: sched,
		ObservationSlots: map[string]spec.SlotID{
			"obs-t1-main": spec.SlotPrimary,
			"obs-t2-main": spec.SlotPrimary,
			"obs-t3-main": spec.SlotPrimary,
			"obs-t3-alt":  spec.SlotAlternate,
		},
		Observations: epObs,
		Estimates:    epEsts,
	})
	if err != nil {
		t.Fatalf("RouteEpisode: %v", err)
	}
	if len(epRes.Turns) != 3 {
		t.Fatalf("RouteEpisode turns = %d, want 3", len(epRes.Turns))
	}
	if turn3PriorCount != 2 {
		t.Fatalf("expected turns 1-2 preserved in PriorPrimary when P fails at turn 3, got %d", turn3PriorCount)
	}
	if epRes.Turns[0].Resolution.Resolved.Horizontal != "left" || epRes.Turns[2].Resolution.Resolved.Horizontal != "left" {
		t.Fatalf("unexpected episode turn resolutions: t1=%s t3=%s",
			epRes.Turns[0].Resolution.Resolved.Horizontal, epRes.Turns[2].Resolution.Resolved.Horizontal)
	}
	if mem0, ok := epRes.Memory.Recall(0); !ok || mem0.Horizontal != "left" {
		t.Fatalf("Memory.Recall(0) = (%+v, %v)", mem0, ok)
	}
}

func TestBlindedResolverAndOriginDeduplication(t *testing.T) {
	epID := "ep-resolve-01"
	obsMain := makeTestObs("obs-t2-main", "root-cam-main", epID, 2, fari.FrameMainCamera, nil)
	obsAlt := makeTestObs("obs-t2-alt", "root-cam-alt", epID, 2, fari.FrameMirroredHorizontal, nil)
	obsDup := makeTestObs("obs-t2-dup", "root-cam-main", epID, 2, fari.FrameMainCamera, []string{"obs-t2-main"})
	obsExpired := makeTestObs("obs-t2-exp", "root-cam-exp", epID, 2, fari.FrameMainCamera, nil)
	obsExpired.ExpiryTime = 250

	// 1. Duplicate-root echo counted only once via spec.DerivedRoots.
	primEcho := makeTestEstimate("est-p-echo", epID, 2, spec.RolePrimary, "left", "blue", []string{"obs-t2-main"})
	altEcho := makeTestEstimate("est-a-echo", epID, 2, spec.RoleAlternate, "left", "blue", []string{"obs-t2-dup"})
	resEcho, err := router.ResolveBounded(router.BlindedResolveInput{
		EpisodeID:    epID,
		Turn:         2,
		Observations: []spec.Observation{obsMain, obsDup},
		Primary:      &primEcho,
		Alternate:    &altEcho,
	})
	if err != nil {
		t.Fatalf("ResolveBounded echo: %v", err)
	}
	if resEcho.DistinctRoots != 1 || !slices.Equal(resEcho.Roots, []string{"root-cam-main"}) {
		t.Fatalf("duplicate root not deduplicated: distinct=%d roots=%v", resEcho.DistinctRoots, resEcho.Roots)
	}
	if slices.Contains(resEcho.Resolved.SourceRefs, "obs-t2-dup") {
		t.Fatalf("expected obs-t2-dup filtered from Resolved.SourceRefs: %v", resEcho.Resolved.SourceRefs)
	}

	// 2. Expired observation rejected when ReferenceTime >= ExpiryTime.
	primExp := makeTestEstimate("est-p-exp", epID, 2, spec.RolePrimary, "left", "blue", []string{"obs-t2-exp"})
	resExp, err := router.ResolveBounded(router.BlindedResolveInput{
		EpisodeID:     epID,
		Turn:          2,
		ReferenceTime: 300,
		Observations:  []spec.Observation{obsExpired},
		Primary:       &primExp,
	})
	if err != nil {
		t.Fatalf("ResolveBounded expired: %v", err)
	}
	if resExp.Resolved.Horizontal != spec.Unknown || resExp.Resolved.Color != spec.Unknown {
		t.Fatalf("expected expired obs to resolve unknown, got %+v", resExp.Resolved)
	}

	// 3. Wrong-way flicker repair on sustained A-B-B transition rejected via fari.ClassifyNoise.
	obsT1 := makeTestObs("obs-t1-main", "root-cam-main", epID, 1, fari.FrameMainCamera, nil)
	obsT3 := makeTestObs("obs-t3-main", "root-cam-main", epID, 3, fari.FrameMainCamera, nil)
	pT1 := makeTestEstimate("est-t1-p", epID, 1, spec.RolePrimary, "left", "blue", []string{"obs-t1-main"})
	pT2 := makeTestEstimate("est-t2-p", epID, 2, spec.RolePrimary, "right", "blue", []string{"obs-t2-main"})
	pT3 := makeTestEstimate("est-t3-p", epID, 3, spec.RolePrimary, "right", "blue", []string{"obs-t3-main"})
	badFlicker := spec.Challenge{
		ChallengeID:      "chal-bad-flicker",
		EpisodeID:        epID,
		SourceCheck:      spec.SwitchNoise,
		TargetRevisionID: pT2.RevisionID,
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonFlickerRepair,
		ProposedValue:    "left", // Wrong-way: T1->T2->T3 is left->right->right (sustained change)!
		RivalValue:       "right",
		SupportingRefs:   []string{"obs-t1-main", "obs-t3-main"},
		ConflictingRefs:  []string{},
		RemainingRounds:  0,
		ReplyDeadline:    500,
	}
	resSustained, err := router.ResolveBounded(router.BlindedResolveInput{
		EpisodeID:    epID,
		Turn:         2,
		Observations: []spec.Observation{obsT1, obsMain, obsT3},
		Primary:      &pT2,
		PriorPrimary: []spec.Estimate{pT1, pT3},
		Proposals:    []spec.Challenge{badFlicker},
	})
	if err != nil {
		t.Fatalf("ResolveBounded sustained: %v", err)
	}
	if resSustained.Resolved.Horizontal != "right" || resSustained.Fields[2].Outcome != fari.ResolvePrimary {
		t.Fatalf("wrong-way flicker repair must not overwrite sustained ABB change: got %+v", resSustained.Fields[2])
	}

	// 4. Competing conflicting repairs tie cleanly to unknown.
	pMissing := makeTestEstimate("est-t2-miss", epID, 2, spec.RolePrimary, spec.Unknown, "blue", []string{"obs-t2-main"})
	altMirror := makeTestEstimate("est-t2-alt-m", epID, 2, spec.RoleAlternate, "left", "blue", []string{"obs-t2-alt"})
	repRight := spec.Challenge{
		ChallengeID:      "chal-c-right",
		EpisodeID:        epID,
		SourceCheck:      spec.SwitchThreeSixty,
		TargetRevisionID: pMissing.RevisionID,
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonMirroredFrame,
		ProposedValue:    "right",
		SupportingRefs:   []string{"obs-t2-alt"},
		ConflictingRefs:  []string{},
		RemainingRounds:  0,
		ReplyDeadline:    500,
	}
	repCenter := spec.Challenge{
		ChallengeID:      "chal-n-center",
		EpisodeID:        epID,
		SourceCheck:      spec.SwitchNoise,
		TargetRevisionID: pMissing.RevisionID,
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonFlickerRepair,
		ProposedValue:    "center",
		SupportingRefs:   []string{"obs-t1-main", "obs-t3-main"},
		ConflictingRefs:  []string{},
		RemainingRounds:  0,
		ReplyDeadline:    500,
	}
	resTie, err := router.ResolveBounded(router.BlindedResolveInput{
		EpisodeID:    epID,
		Turn:         2,
		Observations: []spec.Observation{obsT1, obsMain, obsAlt, obsT3},
		Primary:      &pMissing,
		Alternate:    &altMirror,
		Proposals:    []spec.Challenge{repRight, repCenter},
	})
	if err != nil {
		t.Fatalf("ResolveBounded tie: %v", err)
	}
	if resTie.Resolved.Horizontal != spec.Unknown || resTie.Fields[2].ConflictResolved {
		t.Fatalf("competing repairs must stay unresolved unknown, got %+v", resTie.Fields[2])
	}

	// 5. Lineage cycle / root mismatch safely drops estimate to unknown.
	badChild := obsMain
	badChild.ID = "obs-forged"
	badChild.SourceRoot = "root-forged"
	badChild.ParentIDs = []string{"obs-t2-main"}
	primForged := makeTestEstimate("est-forged", epID, 2, spec.RolePrimary, "left", "blue", []string{"obs-forged"})
	resForged, err := router.ResolveBounded(router.BlindedResolveInput{
		EpisodeID:    epID,
		Turn:         2,
		Observations: []spec.Observation{obsMain, badChild},
		Primary:      &primForged,
	})
	if err != nil {
		t.Fatalf("ResolveBounded forged root: %v", err)
	}
	if resForged.Resolved.Horizontal != spec.Unknown || resForged.Fields[2].LineageValid {
		t.Fatalf("expected forged child root to fail lineage validation, got %+v", resForged.Fields[2])
	}

	// 6. Subject mismatch prevents alternate from silently filling primary.
	altDiffSubj := makeTestEstimate("est-a-other", epID, 2, spec.RoleAlternate, "left", "red", []string{"obs-t1-main"})
	altDiffSubj.Subject = "book"
	resSubj, err := router.ResolveBounded(router.BlindedResolveInput{
		EpisodeID:    epID,
		Turn:         2,
		Observations: []spec.Observation{obsT1, obsMain},
		Primary:      &pMissing,
		Alternate:    &altDiffSubj,
	})
	if err != nil {
		t.Fatalf("ResolveBounded subject mismatch: %v", err)
	}
	if resSubj.Resolved.Horizontal != spec.Unknown {
		t.Fatalf("different-subject alternate must not fill missing primary, got %s", resSubj.Resolved.Horizontal)
	}

	// 7. Depth invalidation (ReasonStaleReference) drops primary and falls back to compatible alternate.
	altCompat := makeTestEstimate("est-t2-a-compat", epID, 2, spec.RoleAlternate, "right", "blue", []string{"obs-t1-main"})
	primValid := makeTestEstimate("est-t2-p-stale", epID, 2, spec.RolePrimary, "left", "blue", []string{"obs-t2-main"})
	staleChal := spec.Challenge{
		ChallengeID:      "chal-d-stale",
		EpisodeID:        epID,
		SourceCheck:      spec.SwitchDepth,
		TargetRevisionID: primValid.RevisionID,
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonStaleReference,
		SupportingRefs:   []string{"obs-t1-main"},
		ConflictingRefs:  []string{"obs-t2-main"},
		RemainingRounds:  0,
		ReplyDeadline:    500,
	}
	resStaleFallback, err := router.NewBlindedResolver().ResolveBounded(router.BlindedResolveInput{
		EpisodeID:    epID,
		Turn:         2,
		Observations: []spec.Observation{obsT1, obsMain},
		Primary:      &primValid,
		Alternate:    &altCompat,
		Proposals:    []spec.Challenge{staleChal},
	})
	if err != nil {
		t.Fatalf("ResolveBounded stale fallback: %v", err)
	}
	if resStaleFallback.Resolved.Horizontal != "right" || resStaleFallback.Fields[2].Outcome != fari.ResolveAlternate {
		t.Fatalf("expected stale primary to fall back to compatible alternate right, got %+v", resStaleFallback.Fields[2])
	}

	// 8. Wrong-way mirrored repair (unmirrored observation or unflipped value) rejected.
	badMirrorSame := spec.Challenge{
		ChallengeID:      "chal-c-unmirrored",
		EpisodeID:        epID,
		SourceCheck:      spec.SwitchThreeSixty,
		TargetRevisionID: pMissing.RevisionID,
		TargetField:      spec.FieldHorizontal,
		ReasonCode:       spec.ReasonMirroredFrame,
		ProposedValue:    "left", // Did not invert alt's mirrored "left"!
		SupportingRefs:   []string{"obs-t2-alt"},
		ConflictingRefs:  []string{},
		RemainingRounds:  0,
		ReplyDeadline:    500,
	}
	resBadMirror, err := router.ResolveBounded(router.BlindedResolveInput{
		EpisodeID:    epID,
		Turn:         2,
		Observations: []spec.Observation{obsMain, obsAlt},
		Primary:      &pMissing,
		Alternate:    &altMirror,
		Proposals:    []spec.Challenge{badMirrorSame},
	})
	if err != nil {
		t.Fatalf("ResolveBounded bad mirror: %v", err)
	}
	if resBadMirror.Resolved.Horizontal != spec.Unknown {
		t.Fatalf("wrong-way mirrored repair must be rejected, got %s", resBadMirror.Resolved.Horizontal)
	}

	// 9. Lineage cycle safely resolves to unknown without failing.
	cycA := makeTestObs("obs-cyc-a", "root-c", epID, 2, fari.FrameMainCamera, []string{"obs-cyc-b"})
	cycB := makeTestObs("obs-cyc-b", "root-c", epID, 2, fari.FrameMainCamera, []string{"obs-cyc-a"})
	primCyc := makeTestEstimate("est-cyc", epID, 2, spec.RolePrimary, "left", "blue", []string{"obs-cyc-a"})
	resCyc, err := router.ResolveBounded(router.BlindedResolveInput{
		EpisodeID:    epID,
		Turn:         2,
		Observations: []spec.Observation{cycA, cycB},
		Primary:      &primCyc,
	})
	if err != nil {
		t.Fatalf("ResolveBounded cycle: %v", err)
	}
	if resCyc.Resolved.Horizontal != spec.Unknown || resCyc.Fields[2].LineageValid {
		t.Fatalf("cyclic lineage must fail validation to unknown, got %+v", resCyc.Fields[2])
	}
}

func TestGoldenMovingCupReplayParity(t *testing.T) {
	fixPath := filepath.Join("..", "..", "fari", "testdata", "moving_cup_golden.json")
	fix, err := fari.LoadGoldenFixture(fixPath)
	if err != nil {
		t.Fatalf("LoadGoldenFixture(%s): %v", fixPath, err)
	}

	// Register C reconciliation on turns where primary & mirrored alt both present,
	// plus PassthroughChecker to carry golden pre-seeded challenges through Pass 2.
	reg := makeStubRegistry(t,
		router.PassthroughChecker().Check,
		router.PassthroughChecker().Check,
		router.PassthroughChecker().Check,
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			if req.Pass == router.Pass2 {
				return req.SelfChallenges, nil
			}
			if req.Primary != nil && req.Alternate != nil &&
				req.Primary.Horizontal != spec.Unknown && req.Alternate.Horizontal != spec.Unknown {
				aligned := fari.AlignHorizontalToMain(fari.FrameMirroredHorizontal, req.Alternate.Horizontal)
				if aligned == req.Primary.Horizontal {
					return []spec.Challenge{{
						ChallengeID:      "chal-c-reconcile-t" + strconv.Itoa(req.Turn),
						EpisodeID:        req.EpisodeID,
						SourceCheck:      spec.SwitchThreeSixty,
						TargetRevisionID: req.Primary.RevisionID,
						TargetField:      spec.FieldHorizontal,
						ReasonCode:       spec.ReasonMirroredFrame,
						ProposedValue:    aligned,
						SupportingRefs:   slices.Clone(req.Alternate.SourceRefs),
						ConflictingRefs:  []string{},
						RemainingRounds:  1,
						ReplyDeadline:    500,
					}}, nil
				}
			}
			return nil, nil
		},
	)
	r, err := router.NewRouter(reg)
	if err != nil {
		t.Fatal(err)
	}

	epRes, err := r.RouteEpisode(router.EpisodeInput{
		EpisodeID:        fix.Episode.Observations[0].EpisodeID,
		ControlMask:      fix.Episode.Plan.ControlMask,
		ReviewMode:       fix.Episode.Plan.ReviewMode,
		ChallengeEdges:   fix.Episode.Plan.ChallengeEdges,
		Observations:     fix.Episode.Observations,
		Estimates:        fix.Episode.Estimates,
		SeededChallenges: fix.Episode.Challenges,
		Budgets:          fix.Episode.Plan.Budgets,
	})
	if err != nil {
		t.Fatalf("RouteEpisode golden: %v", err)
	}
	if len(epRes.Turns) != len(fix.Rubric.TurnExpectations) {
		t.Fatalf("turn count = %d, want %d", len(epRes.Turns), len(fix.Rubric.TurnExpectations))
	}
	for i, want := range fix.Rubric.TurnExpectations {
		got := epRes.Turns[i].Resolution.Resolved
		if got.Subject != want.Subject || got.Object != want.Object || got.Color != want.Color ||
			got.Horizontal != want.Horizontal || got.Vertical != want.Vertical || got.Action != want.Action {
			t.Fatalf("golden turn %d mismatch:\n got: %+v\nwant: %+v", want.Turn, got, want)
		}
	}
}

func TestEmptySingletonEquivalenceProof(t *testing.T) {
	epID := "ep-equiv-proof-01"
	obsMain := makeTestObs("obs-t2-main", "root-cam-main", epID, 2, fari.FrameMainCamera, nil)
	obsAlt := makeTestObs("obs-t2-alt", "root-cam-alt", epID, 2, fari.FrameMirroredHorizontal, nil)
	obsDup := makeTestObs("obs-t2-dup", "root-cam-main", epID, 2, fari.FrameMainCamera, []string{"obs-t2-main"})
	obsT1 := makeTestObs("obs-t1-main", "root-cam-main", epID, 1, fari.FrameMainCamera, nil)
	obsT3 := makeTestObs("obs-t3-main", "root-cam-main", epID, 3, fari.FrameMainCamera, nil)

	prim := makeTestEstimate("est-t2-p", epID, 2, spec.RolePrimary, spec.Unknown, "red", []string{"obs-t2-main"})
	alt := makeTestEstimate("est-t2-a", epID, 2, spec.RoleAlternate, "left", "green", []string{"obs-t2-alt"})
	pT1 := makeTestEstimate("est-t1-p", epID, 1, spec.RolePrimary, "right", "blue", []string{"obs-t1-main"})
	pT3 := makeTestEstimate("est-t3-p", epID, 3, spec.RolePrimary, "right", "blue", []string{"obs-t3-main"})

	// Non-trivial handlers for all four switches D, N, L, C.
	reg := makeStubRegistry(t,
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			if req.Pass == router.Pass2 {
				return req.SelfChallenges, nil
			}
			if req.Primary != nil && req.Primary.Horizontal == spec.Unknown {
				return []spec.Challenge{{
					ChallengeID:      "chal-d-1",
					EpisodeID:        req.EpisodeID,
					SourceCheck:      spec.SwitchDepth,
					TargetRevisionID: req.Primary.RevisionID,
					TargetField:      spec.FieldHorizontal,
					ReasonCode:       spec.ReasonMissingDependency,
					SupportingRefs:   []string{"obs-t2-main"},
					ConflictingRefs:  []string{},
					RemainingRounds:  1,
					ReplyDeadline:    500,
				}}, nil
			}
			return nil, nil
		},
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			if req.Pass == router.Pass2 {
				return req.SelfChallenges, nil
			}
			if req.Primary != nil {
				return []spec.Challenge{{
					ChallengeID:      "chal-n-1",
					EpisodeID:        req.EpisodeID,
					SourceCheck:      spec.SwitchNoise,
					TargetRevisionID: req.Primary.RevisionID,
					TargetField:      spec.FieldHorizontal,
					ReasonCode:       spec.ReasonFlickerRepair,
					ProposedValue:    "right",
					SupportingRefs:   []string{"obs-t1-main", "obs-t3-main"},
					ConflictingRefs:  []string{},
					RemainingRounds:  1,
					ReplyDeadline:    500,
				}}, nil
			}
			return nil, nil
		},
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			if req.Pass == router.Pass2 {
				return req.SelfChallenges, nil
			}
			if req.Primary != nil && req.Alternate != nil && req.Primary.Color != req.Alternate.Color {
				return []spec.Challenge{{
					ChallengeID:      "chal-l-1",
					EpisodeID:        req.EpisodeID,
					SourceCheck:      spec.SwitchLateral,
					TargetRevisionID: req.Primary.RevisionID,
					TargetField:      spec.FieldColor,
					ReasonCode:       spec.ReasonPeerContradiction,
					ProposedValue:    req.Alternate.Color,
					RivalValue:       req.Primary.Color,
					SupportingRefs:   []string{"obs-t2-alt"},
					ConflictingRefs:  []string{"obs-t2-main"},
					RemainingRounds:  1,
					ReplyDeadline:    500,
				}}, nil
			}
			return nil, nil
		},
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			if req.Pass == router.Pass2 {
				return req.SelfChallenges, nil
			}
			if req.Primary != nil && req.Alternate != nil {
				aligned := fari.AlignHorizontalToMain(fari.FrameMirroredHorizontal, req.Alternate.Horizontal)
				return []spec.Challenge{{
					ChallengeID:      "chal-c-1",
					EpisodeID:        req.EpisodeID,
					SourceCheck:      spec.SwitchThreeSixty,
					TargetRevisionID: req.Primary.RevisionID,
					TargetField:      spec.FieldHorizontal,
					ReasonCode:       spec.ReasonMirroredFrame,
					ProposedValue:    aligned,
					RivalValue:       req.Alternate.Horizontal,
					SupportingRefs:   []string{"obs-t2-alt"},
					ConflictingRefs:  []string{"obs-t2-main"},
					RemainingRounds:  1,
					ReplyDeadline:    500,
				}}, nil
			}
			return nil, nil
		},
	)

	r, err := router.NewRouter(reg)
	if err != nil {
		t.Fatal(err)
	}

	// Prove across healthy baseline AND with offline slots (P offline, N offline).
	cases := []struct {
		name    string
		offline []spec.SlotID
	}{
		{name: "healthy", offline: nil},
		{name: "primary_offline", offline: []spec.SlotID{spec.SlotPrimary}},
		{name: "noise_offline", offline: []spec.SlotID{spec.SlotNoise}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			proof, err := router.ProveEmptySingletonEquivalence(r, router.TurnInput{
				EpisodeID:    epID,
				Turn:         2,
				OfflineSlots: tc.offline,
				Observations: []spec.Observation{obsT1, obsMain, obsAlt, obsDup, obsT3},
				Primary:      &prim,
				Alternate:    &alt,
				PriorPrimary: []spec.Estimate{pT1, pT3},
			})
			if err != nil {
				t.Fatalf("ProveEmptySingletonEquivalence(%s): %v", tc.name, err)
			}
			if proof.LogicalConditions != 32 || proof.DistinctCounts != 27 {
				t.Fatalf("unexpected condition counts: %d -> %d", proof.LogicalConditions, proof.DistinctCounts)
			}
			if len(proof.Pairs) != 5 {
				t.Fatalf("expected 5 empty/singleton pairs, got %d", len(proof.Pairs))
			}
			wantCodes := []string{"none", "D", "N", "L", "C"}
			for i, pair := range proof.Pairs {
				if pair.MaskCode != wantCodes[i] {
					t.Fatalf("pair[%d].MaskCode = %q, want %q", i, pair.MaskCode, wantCodes[i])
				}
				if !pair.IdenticalPass2 || !pair.IdenticalResolved || !pair.IdenticalExecution {
					t.Fatalf("pair %s failed equivalence: %+v", pair.MaskCode, pair)
				}
				if pair.PrivateDigest != pair.OverlappingDigest {
					t.Fatalf("pair %s digest mismatch: %s != %s", pair.MaskCode, pair.PrivateDigest, pair.OverlappingDigest)
				}
			}
		})
	}
}

func TestIsolationASTAndBlinding(t *testing.T) {
	// 1. AST import check: zero sealed, eval, sibling control/*, math/rand, or new deps.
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
			if strings.Contains(p, "/sealed") || strings.HasSuffix(p, "/sealed") || strings.Contains(p, "/eval") {
				t.Fatalf("blinding violation: %s imports forbidden package %q", entry.Name(), p)
			}
			if strings.Contains(p, "math/rand") {
				t.Fatalf("determinism violation: %s imports %q", entry.Name(), p)
			}
			if strings.Contains(p, "lab/resilience/control/") && p != "github.com/WillBeebe/cogitamus/lab/resilience/control/router" {
				t.Fatalf("Wave 1 isolation violation: %s imports sibling control package %q", entry.Name(), p)
			}
			if strings.Contains(p, ".") &&
				!strings.HasPrefix(p, "github.com/WillBeebe/cogitamus/lab/resilience/spec") &&
				!strings.HasPrefix(p, "github.com/WillBeebe/cogitamus/lab/resilience/fari") &&
				p != "github.com/WillBeebe/cogitamus/lab/resilience/control/router" {
				t.Fatalf("unexpected external dependency in %s: %q", entry.Name(), p)
			}
		}
	}
	if goFiles < 5 {
		t.Fatalf("expected >= 5 Go files in router package, found %d", goFiles)
	}

	// 2. Reflection tag check: zero worker, model, treatment, truth, or fault labels on
	// CheckRequest and BlindedResolver types (allowing spec.Observation's dependency label ModelFamily).
	forbiddenBlinded := []string{
		"worker", "model", "provider", "principal", "treatment",
		"control_mask", "review_mode", "challenge_edges",
		"expected", "truth", "ground_truth", "answer_key", "sealed_key",
		"hidden_cause", "common_cause", "fault", "corrupt", "offline",
		"grant", "permission", "capability", "lease", "authorize",
		"origin_count", "independent_origin", "root_count", "independent_count",
	}
	for _, rt := range []reflect.Type{
		reflect.TypeFor[router.CheckRequest](),
		reflect.TypeFor[router.BlindedResolveInput](),
		reflect.TypeFor[router.BlindedResolution](),
		reflect.TypeFor[router.ResolvedField](),
	} {
		assertNoForbiddenTags(t, rt, forbiddenBlinded, map[reflect.Type]bool{
			reflect.TypeFor[spec.Observation](): true,
		})
	}
	assertNoForbiddenTags(t, reflect.TypeFor[spec.Observation](), []string{
		"hidden_cause", "common_cause", "fault_truth", "answer_key", "ground_truth",
		"worker", "principal", "treatment", "control_mask", "review_mode",
	}, nil)
}

func TestConcurrentRoutingAndValidationErrors(t *testing.T) {
	epID := "ep-conc-01"
	obsMain := makeTestObs("obs-t2-main", "root-cam-main", epID, 2, fari.FrameMainCamera, nil)
	obsAlt := makeTestObs("obs-t2-alt", "root-cam-alt", epID, 2, fari.FrameMirroredHorizontal, nil)
	prim := makeTestEstimate("est-t2-p", epID, 2, spec.RolePrimary, spec.Unknown, "blue", []string{"obs-t2-main"})
	alt := makeTestEstimate("est-t2-a", epID, 2, spec.RoleAlternate, "left", "blue", []string{"obs-t2-alt"})

	reg := makeStubRegistry(t,
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			if req.Pass == router.Pass1 {
				return []spec.Challenge{{
					ChallengeID:      "chal-d-conc",
					EpisodeID:        req.EpisodeID,
					SourceCheck:      spec.SwitchDepth,
					TargetRevisionID: req.Primary.RevisionID,
					TargetField:      spec.FieldHorizontal,
					ReasonCode:       spec.ReasonMissingDependency,
					SupportingRefs:   []string{"obs-t2-main"},
					ConflictingRefs:  []string{},
					RemainingRounds:  1,
					ReplyDeadline:    500,
				}}, nil
			}
			return req.SelfChallenges, nil
		},
		nil, nil,
		func(req router.CheckRequest) ([]spec.Challenge, error) {
			if req.Pass == router.Pass2 && len(req.PeerChallenges) > 0 {
				return []spec.Challenge{{
					ChallengeID:      "chal-c-conc",
					EpisodeID:        req.EpisodeID,
					SourceCheck:      spec.SwitchThreeSixty,
					TargetRevisionID: req.Primary.RevisionID,
					TargetField:      spec.FieldHorizontal,
					ReasonCode:       spec.ReasonMirroredFrame,
					ProposedValue:    "right",
					SupportingRefs:   []string{"obs-t2-alt"},
					ConflictingRefs:  []string{},
					RemainingRounds:  0,
					ReplyDeadline:    500,
				}}, nil
			}
			return nil, nil
		},
	)
	r, err := router.NewRouter(reg)
	if err != nil {
		t.Fatal(err)
	}

	// Negative boundary checks on RouteTurn.
	if _, err := r.RouteTurn(router.TurnInput{
		EpisodeID:    epID,
		Turn:         2,
		ControlMask:  spec.ControlMask{Depth: true},
		ReviewMode:   spec.ReviewPrivate,
		OfflineSlots: []spec.SlotID{spec.SlotResolver}, // Not a 6-neighborhood slot!
		Observations: []spec.Observation{obsMain},
		Primary:      &prim,
	}); !errors.Is(err, router.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for non-neighborhood offline slot, got %v", err)
	}
	if _, err := r.RouteTurn(router.TurnInput{
		EpisodeID:      epID,
		Turn:           2,
		ControlMask:    spec.ControlMask{Depth: true},
		ReviewMode:     spec.ReviewOverlapping,
		ChallengeEdges: []spec.ChallengeEdge{{From: spec.SwitchDepth, To: spec.SwitchThreeSixty}}, // C disabled!
		Observations:   []spec.Observation{obsMain},
		Primary:        &prim,
	}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for edge touching disabled switch, got %v", err)
	}

	// Concurrent RouteTurn + EnumerateAllGraphs across all 113 graphs under -race.
	graphs := router.EnumerateAllGraphs()
	errs := make(chan error, len(graphs))
	for _, g := range graphs {
		go func(g router.ChallengeGraph) {
			res, err := r.RouteTurn(router.TurnInput{
				EpisodeID:      epID,
				Turn:           2,
				ControlMask:    g.Mask,
				ReviewMode:     g.ReviewMode,
				ChallengeEdges: g.ChallengeEdges,
				Observations:   []spec.Observation{obsMain, obsAlt},
				Primary:        &prim,
				Alternate:      &alt,
			})
			if err != nil {
				errs <- err
				return
			}
			rebuilt, err := router.GraphByMaskAndEdges(g.Mask, res.ActiveEdges)
			if err != nil {
				errs <- err
				return
			}
			if rebuilt.Digest != g.Digest {
				errs <- errors.New("graph digest mismatch")
				return
			}
			errs <- nil
		}(g)
	}
	for range graphs {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent 113-graph routing error: %v", err)
		}
	}
}

func TestAlternateNoiseLookaheadAndBlindedResolverPriorAlternate(t *testing.T) {
	epID := "ep-alt-flicker-lookahead"
	reg := router.NewRegistry()
	if err := reg.RegisterFunc(spec.SwitchNoise, func(req router.CheckRequest) ([]spec.Challenge, error) {
		if req.Primary != nil || req.Alternate == nil {
			return nil, nil
		}
		var prevEst, nextEst *spec.Estimate
		for i := range req.PriorAlternate {
			e := req.PriorAlternate[i]
			if e.Turn == req.Turn-1 {
				prevEst = &e
			} else if e.Turn == req.Turn+1 {
				nextEst = &e
			}
		}
		if prevEst == nil || nextEst == nil {
			return nil, nil
		}
		if prevEst.Horizontal == nextEst.Horizontal && req.Alternate.Horizontal != prevEst.Horizontal {
			return []spec.Challenge{{
				ChallengeID:      fmt.Sprintf("ch-alt-flicker-t%d", req.Turn),
				EpisodeID:        req.EpisodeID,
				SourceCheck:      spec.SwitchNoise,
				TargetRevisionID: req.Alternate.RevisionID,
				TargetField:      spec.FieldHorizontal,
				ReasonCode:       spec.ReasonFlickerRepair,
				ProposedValue:    prevEst.Horizontal,
				SupportingRefs:   []string{prevEst.SourceRefs[0], req.Alternate.SourceRefs[0], nextEst.SourceRefs[0]},
				ConflictingRefs:  []string{},
				RemainingRounds:  1,
				ReplyDeadline:    500,
			}}, nil
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := router.NewRouter(reg)
	if err != nil {
		t.Fatal(err)
	}

	var obs []spec.Observation
	var ests []spec.Estimate
	slots := make(map[string]spec.SlotID)
	horizVals := []string{"left", "left", "left", "right", "left"}
	for turn := 1; turn <= 5; turn++ {
		pObs := spec.Observation{
			ID:               fmt.Sprintf("obs-altf-p%d", turn),
			SourceRoot:       "root-altf-p",
			ParentIDs:        []string{},
			TransformLineage: []string{"raw_capture"},
			EpisodeID:        epID,
			Turn:             turn,
			AcquisitionTime:  int64(turn) * 100,
			ExpiryTime:       5000,
			CoordinateFrame:  "main_camera",
			FrameHashes:      []string{spec.SHA256Hex([]byte(fmt.Sprintf("p%d", turn)))},
			Status:           spec.ObsAvailable,
		}
		aObs := spec.Observation{
			ID:               fmt.Sprintf("obs-altf-a%d", turn),
			SourceRoot:       "root-altf-a",
			ParentIDs:        []string{},
			TransformLineage: []string{"raw_capture"},
			EpisodeID:        epID,
			Turn:             turn,
			AcquisitionTime:  int64(turn)*100 + 5,
			ExpiryTime:       5000,
			CoordinateFrame:  "main_camera",
			FrameHashes:      []string{spec.SHA256Hex([]byte(fmt.Sprintf("a%d", turn)))},
			Status:           spec.ObsAvailable,
		}
		obs = append(obs, pObs, aObs)
		slots[pObs.ID] = spec.SlotPrimary
		slots[aObs.ID] = spec.SlotAlternate
		ests = append(ests,
			spec.Estimate{
				RevisionID: fmt.Sprintf("est-altf-p%d", turn),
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
				RevisionID: fmt.Sprintf("est-altf-a%d", turn),
				EpisodeID:  epID,
				Turn:       turn,
				Subject:    "cup",
				EventTime:  int64(turn)*100 + 5,
				Role:       spec.RoleAlternate,
				Object:     "cup",
				Color:      "blue",
				Horizontal: horizVals[turn-1],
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
	if t4.Resolution.Resolved.Horizontal != "left" {
		t.Fatalf("turn 4 resolved horizontal = %q, want %q (Alternate ABA flicker repair via turn+1 lookahead and PriorAlternate)",
			t4.Resolution.Resolved.Horizontal, "left")
	}
}

func assertNoForbiddenTags(t *testing.T, typ reflect.Type, forbidden []string, skipTypes map[reflect.Type]bool) {
	t.Helper()
	visited := make(map[reflect.Type]bool)
	var walk func(rt reflect.Type, prefix string)
	walk = func(rt reflect.Type, prefix string) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct || visited[rt] || skipTypes[rt] {
			return
		}
		visited[rt] = true
		for i := range rt.NumField() {
			f := rt.Field(i)
			tag := strings.Split(f.Tag.Get("json"), ",")[0]
			for _, cand := range []string{strings.ToLower(f.Name), strings.ToLower(tag)} {
				for _, bad := range forbidden {
					if strings.Contains(cand, bad) {
						t.Fatalf("blinded type %s field %s%s (%q) contains forbidden marker %q",
							typ.Name(), prefix, f.Name, tag, bad)
					}
				}
			}
			walk(f.Type, prefix+f.Name+".")
		}
	}
	walk(typ, "")
}
