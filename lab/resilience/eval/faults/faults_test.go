package faults_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func makeTwoCameraStream(episodeID string, turns int) []faults.ObservationInput {
	var out []faults.ObservationInput
	horizontals := []string{"left", "center", "right"}
	verticals := []string{"top", "center", "bottom"}
	colors := []string{"blue", "red", "green", "yellow", "black", "white"}
	actions := []string{"still", "moving", "held", "raised", "lowered", "open"}

	for t := 1; t <= turns; t++ {
		hMain := horizontals[(t-1)%len(horizontals)]
		hAlt := hMain
		if hMain == "left" {
			hAlt = "right"
		} else if hMain == "right" {
			hAlt = "left"
		}
		v := verticals[(t-1)%len(verticals)]
		c := colors[(t-1)%len(colors)]
		a := actions[(t-1)%len(actions)]

		obsP := spec.Observation{
			ID:               "obs-t" + strconv.Itoa(t) + "-p",
			SourceRoot:       "root-cam-main",
			ParentIDs:        []string{},
			TransformLineage: []string{"raw_capture"},
			EpisodeID:        episodeID,
			Turn:             t,
			AcquisitionTime:  int64(t * 100),
			ExpiryTime:       5000,
			CoordinateFrame:  "main_camera",
			FrameHashes:      []string{spec.SHA256Hex([]byte("frame-p-" + strconv.Itoa(t)))},
			PayloadDigest:    spec.SHA256Hex([]byte("payload-p-" + strconv.Itoa(t))),
			Dependencies: spec.DependencyLabels{
				Device:      "cam-main",
				Prompt:      "prompt-t" + strconv.Itoa(t),
				ModelFamily: "qwen3-vl",
				Service:     "local-vision",
			},
			Status: spec.ObsAvailable,
		}
		obsA := spec.Observation{
			ID:               "obs-t" + strconv.Itoa(t) + "-a",
			SourceRoot:       "root-cam-alt",
			ParentIDs:        []string{},
			TransformLineage: []string{"raw_capture", "mirror_horizontal"},
			EpisodeID:        episodeID,
			Turn:             t,
			AcquisitionTime:  int64(t * 100),
			ExpiryTime:       5000,
			CoordinateFrame:  "mirrored_horizontal",
			FrameHashes:      []string{spec.SHA256Hex([]byte("frame-a-" + strconv.Itoa(t)))},
			PayloadDigest:    spec.SHA256Hex([]byte("payload-a-" + strconv.Itoa(t))),
			Dependencies: spec.DependencyLabels{
				Device:      "cam-alt",
				Prompt:      "prompt-t" + strconv.Itoa(t),
				ModelFamily: "gpt-6",
				Service:     "alt-vision",
			},
			Status: spec.ObsAvailable,
		}

		out = append(out,
			faults.ObservationInput{
				Observation: obsP,
				Slot:        spec.SlotPrimary,
				SourceID:    "src-cam-main",
				Fields: map[spec.EstimateField]string{
					spec.FieldObject:     "cup",
					spec.FieldColor:      c,
					spec.FieldHorizontal: hMain,
					spec.FieldVertical:   v,
					spec.FieldAction:     a,
				},
			},
			faults.ObservationInput{
				Observation: obsA,
				Slot:        spec.SlotAlternate,
				SourceID:    "src-cam-alt",
				Fields: map[spec.EstimateField]string{
					spec.FieldObject:     "cup",
					spec.FieldColor:      c,
					spec.FieldHorizontal: hAlt,
					spec.FieldVertical:   v,
					spec.FieldAction:     a,
				},
			},
		)
	}
	return out
}

func TestImportBlindingAndNoGlobalRand(t *testing.T) {
	// 1. Live import blinding via sealed.CheckDir.
	resilienceRoot := filepath.Join("..", "..")
	violations, err := sealed.CheckDir(resilienceRoot)
	if err != nil {
		t.Fatalf("sealed.CheckDir(%q): %v", resilienceRoot, err)
	}
	if len(violations) != 0 {
		t.Fatalf("unexpected import blinding violations: %v", violations)
	}

	// 2. AST audit of all files in lab/resilience/eval/faults:
	//    - Production files import ONLY stdlib + spec + sealed (no control/* or world/*).
	//    - ZERO math/rand (v1) imports anywhere.
	//    - ZERO package-level global math/rand/v2 calls in production code.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	fset := token.NewFileSet()
	allowedExternal := map[string]bool{
		"github.com/WillBeebe/cogitamus/lab/resilience/spec":   true,
		"github.com/WillBeebe/cogitamus/lab/resilience/sealed": true,
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		isTest := strings.HasSuffix(entry.Name(), "_test.go")
		f, err := parser.ParseFile(fset, entry.Name(), nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}

		randV2Aliases := make(map[string]bool)
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", entry.Name(), err)
			}
			if p == "math/rand" {
				t.Fatalf("%s imports forbidden legacy math/rand", entry.Name())
			}
			if p == "math/rand/v2" {
				alias := "rand"
				if imp.Name != nil {
					alias = imp.Name.Name
				}
				randV2Aliases[alias] = true
			}
			if strings.Contains(p, "control") || strings.Contains(p, "world") {
				t.Fatalf("%s imports forbidden package %q", entry.Name(), p)
			}
			if !isTest {
				firstSeg, _, _ := strings.Cut(p, "/")
				if strings.Contains(firstSeg, ".") && !allowedExternal[p] {
					t.Fatalf("production file %s imports non-allowed package %q", entry.Name(), p)
				}
			}
		}

		if !isTest && len(randV2Aliases) > 0 {
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				ident, ok := sel.X.(*ast.Ident)
				if !ok || !randV2Aliases[ident.Name] {
					return true
				}
				// Allow only explicit local PRNG constructors/types from math/rand/v2.
				switch sel.Sel.Name {
				case "NewChaCha8", "New", "Rand", "ChaCha8":
				default:
					t.Fatalf("production file %s calls global math/rand/v2.%s", entry.Name(), sel.Sel.Name)
				}
				return true
			})
		}
	}
}

func TestPRNGKeyDerivationAndDeterminism(t *testing.T) {
	base := faults.DrawKey{
		Seed:     42,
		WorldID:  "world-01",
		SourceID: "src-a",
		SlotID:   spec.SlotPrimary,
		Turn:     3,
		Purpose:  "noise_trigger",
	}

	s1 := faults.DeriveSeed(base)
	s2 := faults.DeriveSeed(base)
	if s1 != s2 {
		t.Fatalf("DeriveSeed not deterministic: %x != %x", s1, s2)
	}

	r1 := faults.NewRNG(base.Seed, base.WorldID, base.SourceID, base.SlotID, base.Turn, base.Purpose)
	r2 := faults.NewRNG(base.Seed, base.WorldID, base.SourceID, base.SlotID, base.Turn, base.Purpose)
	for i := range 10 {
		if a, b := r1.Uint64(), r2.Uint64(); a != b {
			t.Fatalf("step %d: RNG streams diverged (%d != %d)", i, a, b)
		}
	}

	variants := []struct {
		name string
		key  faults.DrawKey
	}{
		{"seed", faults.DrawKey{Seed: 43, WorldID: base.WorldID, SourceID: base.SourceID, SlotID: base.SlotID, Turn: base.Turn, Purpose: base.Purpose}},
		{"world", faults.DrawKey{Seed: base.Seed, WorldID: "world-02", SourceID: base.SourceID, SlotID: base.SlotID, Turn: base.Turn, Purpose: base.Purpose}},
		{"source", faults.DrawKey{Seed: base.Seed, WorldID: base.WorldID, SourceID: "src-b", SlotID: base.SlotID, Turn: base.Turn, Purpose: base.Purpose}},
		{"slot", faults.DrawKey{Seed: base.Seed, WorldID: base.WorldID, SourceID: base.SourceID, SlotID: spec.SlotAlternate, Turn: base.Turn, Purpose: base.Purpose}},
		{"turn", faults.DrawKey{Seed: base.Seed, WorldID: base.WorldID, SourceID: base.SourceID, SlotID: base.SlotID, Turn: 4, Purpose: base.Purpose}},
		{"purpose", faults.DrawKey{Seed: base.Seed, WorldID: base.WorldID, SourceID: base.SourceID, SlotID: base.SlotID, Turn: base.Turn, Purpose: "noise_field"}},
	}
	for _, tc := range variants {
		if faults.DeriveSeed(tc.key) == s1 {
			t.Fatalf("changing %s produced identical SHA-256 seed", tc.name)
		}
	}

	// Length-prefix collision resistance: ("a","bc") != ("ab","c").
	kA := faults.DeriveSeed(faults.DrawKey{Seed: 1, WorldID: "a", SourceID: "bc", SlotID: "P", Turn: 1, Purpose: "x"})
	kB := faults.DeriveSeed(faults.DrawKey{Seed: 1, WorldID: "ab", SourceID: "c", SlotID: "P", Turn: 1, Purpose: "x"})
	if kA == kB {
		t.Fatal("length-prefix collision between split world/source strings")
	}
}

func TestAll64OutageSubsetsAndTurnWindow(t *testing.T) {
	subsets := faults.AllOutageSubsets()
	if len(subsets) != 64 {
		t.Fatalf("expected 64 outage subsets, got %d", len(subsets))
	}

	seen := make(map[string]struct{}, 64)
	stream := makeTwoCameraStream("ep-outage-64", 6)

	for mask := range uint8(faults.OutageSubsetCount) {
		subset := subsets[mask]
		gotMask, err := faults.MaskForOutageSubset(subset)
		if err != nil || gotMask != mask {
			t.Fatalf("mask %d round-trip failed: got (%d, %v)", mask, gotMask, err)
		}

		var keyParts []string
		for _, s := range subset {
			keyParts = append(keyParts, string(s))
		}
		key := strings.Join(keyParts, ",")
		if _, dup := seen[key]; dup {
			t.Fatalf("duplicate subset %q at mask %d", key, mask)
		}
		seen[key] = struct{}{}

		res, err := faults.Inject(faults.Config{
			WorldID:      "world-outage-64",
			Seed:         77,
			Regime:       spec.NoiseClean,
			OfflineSlots: subset,
		}, stream)
		if err != nil {
			t.Fatalf("mask %d Inject failed: %v", mask, err)
		}
		if err := res.Truth.Validate(); err != nil {
			t.Fatalf("mask %d Truth.Validate: %v", mask, err)
		}
		if len(res.Schedule.Events) != len(subset) {
			t.Fatalf("mask %d: expected %d outage events, got %d", mask, len(subset), len(res.Schedule.Events))
		}
		if !slices.Equal(res.Truth.OfflineSlots, subset) {
			t.Fatalf("mask %d: offline slots %v != %v", mask, res.Truth.OfflineSlots, subset)
		}
		if err := faults.VerifyScheduleCommitment(res.Schedule, res.ScheduleDigest); err != nil {
			t.Fatalf("mask %d commitment failed: %v", mask, err)
		}

		for _, obs := range res.Observations {
			slotOffline := slices.Contains(subset, obs.Slot)
			shouldBeOffline := slotOffline && obs.Observation.Turn >= 3 && obs.Observation.Turn <= 6
			if obs.Offline != shouldBeOffline {
				t.Fatalf("mask %d obs %s turn %d slot %s: Offline=%v, want %v",
					mask, obs.Observation.ID, obs.Observation.Turn, obs.Slot, obs.Offline, shouldBeOffline)
			}
			if shouldBeOffline {
				if obs.Observation.Status != spec.ObsMissing {
					t.Fatalf("mask %d obs %s: Status=%q, want missing", mask, obs.Observation.ID, obs.Observation.Status)
				}
				if len(obs.Observation.FrameHashes) != 0 || obs.Observation.PayloadDigest != "" {
					t.Fatalf("mask %d obs %s: expected cleared frame hashes/payload on offline record", mask, obs.Observation.ID)
				}
				for f, val := range obs.Fields {
					if val != spec.Unknown {
						t.Fatalf("mask %d obs %s field %s=%q, want unknown", mask, obs.Observation.ID, f, val)
					}
				}
			} else {
				if obs.Observation.Status != spec.ObsAvailable {
					t.Fatalf("mask %d obs %s turn %d: Status=%q, want available", mask, obs.Observation.ID, obs.Observation.Turn, obs.Observation.Status)
				}
			}
		}
	}
}

func TestNoiseCleanIndependentAndShared(t *testing.T) {
	stream := makeTwoCameraStream("ep-noise-test", 6)

	// 1. NoiseClean produces zero corruptions and zero hidden causes.
	cleanRes, err := faults.Inject(faults.Config{
		WorldID:        "world-clean",
		Seed:           123,
		Regime:         spec.NoiseClean,
		CorruptionRate: 0.20, // explicitly ignored under NoiseClean
		OfflineSlots:   []spec.SlotID{spec.SlotDepth},
	}, stream)
	if err != nil {
		t.Fatalf("NoiseClean Inject: %v", err)
	}
	if len(cleanRes.Truth.CorruptedObservations) != 0 || len(cleanRes.Truth.HiddenCauses) != 0 {
		t.Fatalf("NoiseClean produced unexpected corruptions/causes: %+v", cleanRes.Truth)
	}
	for i, d := range cleanRes.Observations {
		if d.Corrupted {
			t.Fatalf("NoiseClean marked obs %d corrupted", i)
		}
		if !maps.Equal(d.Fields, stream[i].Fields) {
			t.Fatalf("NoiseClean altered fields on obs %d: got %v want %v", i, d.Fields, stream[i].Fields)
		}
	}

	// 2. Statistical verification across 500 worlds (3,000 turns, 6,000 source-turns):
	//    - NoiseIndependent: ~20% per source, independent across P and A, zero HiddenCauses.
	//    - NoiseShared: ~20% marginal per source, 100% coincident across P and A with identical
	//      field and coherent wrong target, non-empty HiddenCauses passing Validate().
	const numWorlds = 500
	var indP, indA, indBoth int
	var sharedP, sharedA, sharedBoth, sharedTotalTurns int

	for w := range numWorlds {
		worldID := "world-stat-" + strconv.Itoa(w)

		indRes, err := faults.Inject(faults.Config{
			WorldID: worldID,
			Seed:    9001,
			Regime:  spec.NoiseIndependent,
		}, stream)
		if err != nil {
			t.Fatalf("world %d NoiseIndependent: %v", w, err)
		}
		if err := indRes.Truth.Validate(); err != nil {
			t.Fatalf("world %d ind Truth.Validate: %v", w, err)
		}
		if len(indRes.Truth.HiddenCauses) != 0 {
			t.Fatalf("world %d NoiseIndependent emitted HiddenCauses: %+v", w, indRes.Truth.HiddenCauses)
		}
		for i := 0; i < len(indRes.Observations); i += 2 {
			pObs := indRes.Observations[i]
			aObs := indRes.Observations[i+1]
			if pObs.Corrupted {
				indP++
				assertValidCorruption(t, stream[i], pObs, indRes.Truth)
			}
			if aObs.Corrupted {
				indA++
				assertValidCorruption(t, stream[i+1], aObs, indRes.Truth)
			}
			if pObs.Corrupted && aObs.Corrupted {
				indBoth++
			}
		}

		shRes, err := faults.Inject(faults.Config{
			WorldID: worldID,
			Seed:    9001,
			Regime:  spec.NoiseShared,
		}, stream)
		if err != nil {
			t.Fatalf("world %d NoiseShared: %v", w, err)
		}
		if err := shRes.Truth.Validate(); err != nil {
			t.Fatalf("world %d shared Truth.Validate: %v", w, err)
		}
		causesByTurn := make(map[string]spec.HiddenCause, len(shRes.Truth.HiddenCauses))
		for _, hc := range shRes.Truth.HiddenCauses {
			causesByTurn[hc.CauseID] = hc
		}
		corruptedTurns := 0
		for i := 0; i < len(shRes.Observations); i += 2 {
			sharedTotalTurns++
			pObs := shRes.Observations[i]
			aObs := shRes.Observations[i+1]
			if pObs.Corrupted != aObs.Corrupted {
				t.Fatalf("world %d turn %d: NoiseShared mismatched corruption P=%v A=%v",
					w, pObs.Observation.Turn, pObs.Corrupted, aObs.Corrupted)
			}
			if pObs.Corrupted {
				sharedP++
				sharedA++
				sharedBoth++
				corruptedTurns++
				assertValidCorruption(t, stream[i], pObs, shRes.Truth)
				assertValidCorruption(t, stream[i+1], aObs, shRes.Truth)

				// Both sources must share the exact same corrupted field and coherent wrong target.
				fP := corruptedFieldsFor(shRes.Truth, pObs.Observation.ID)
				fA := corruptedFieldsFor(shRes.Truth, aObs.Observation.ID)
				if !slices.Equal(fP, fA) || len(fP) != 1 {
					t.Fatalf("world %d turn %d: shared fields mismatch P=%v A=%v", w, pObs.Observation.Turn, fP, fA)
				}
				field := fP[0]
				if pObs.Fields[field] != aObs.Fields[field] {
					t.Fatalf("world %d turn %d field %s: non-coherent targets P=%q A=%q",
						w, pObs.Observation.Turn, field, pObs.Fields[field], aObs.Fields[field])
				}

				causeID := "hc-shared-t" + strconv.Itoa(pObs.Observation.Turn)
				hc, ok := causesByTurn[causeID]
				if !ok {
					t.Fatalf("world %d turn %d: missing HiddenCause %q", w, pObs.Observation.Turn, causeID)
				}
				wantAffected := []string{aObs.Observation.ID, pObs.Observation.ID}
				slices.Sort(wantAffected)
				if !slices.Equal(hc.AffectedObservations, wantAffected) {
					t.Fatalf("world %d turn %d: HiddenCause affected=%v, want %v", w, pObs.Observation.Turn, hc.AffectedObservations, wantAffected)
				}
			}
		}
		if len(shRes.Truth.HiddenCauses) != corruptedTurns {
			t.Fatalf("world %d: HiddenCauses len %d != corruptedTurns %d", w, len(shRes.Truth.HiddenCauses), corruptedTurns)
		}
	}

	totalDraws := float64(sharedTotalTurns)
	rateIndP := float64(indP) / totalDraws
	rateIndA := float64(indA) / totalDraws
	rateIndBoth := float64(indBoth) / totalDraws
	rateSharedP := float64(sharedP) / totalDraws
	rateSharedA := float64(sharedA) / totalDraws
	rateSharedBoth := float64(sharedBoth) / totalDraws

	for name, rate := range map[string]float64{
		"ind_P":    rateIndP,
		"ind_A":    rateIndA,
		"shared_P": rateSharedP,
		"shared_A": rateSharedA,
	} {
		if rate < 0.17 || rate > 0.23 {
			t.Fatalf("marginal corruption rate %s=%.4f outside [0.17, 0.23]", name, rate)
		}
	}
	if rateIndBoth < 0.02 || rateIndBoth > 0.06 {
		t.Fatalf("NoiseIndependent joint rate %.4f not near independent 0.04", rateIndBoth)
	}
	if rateSharedBoth != rateSharedP || rateSharedBoth != rateSharedA {
		t.Fatalf("NoiseShared joint rate %.4f != marginals (P=%.4f, A=%.4f)", rateSharedBoth, rateSharedP, rateSharedA)
	}
}

func assertValidCorruption(t *testing.T, orig faults.ObservationInput, damaged faults.DamagedObservation, truth spec.FaultTruth) {
	t.Helper()
	fields := corruptedFieldsFor(truth, damaged.Observation.ID)
	if len(fields) != 1 {
		t.Fatalf("obs %s: expected 1 corrupted field in truth, got %v", damaged.Observation.ID, fields)
	}
	f := fields[0]
	if damaged.Fields[f] == orig.Fields[f] || damaged.Fields[f] == spec.Unknown {
		t.Fatalf("obs %s field %s: damaged value %q invalid vs original %q",
			damaged.Observation.ID, f, damaged.Fields[f], orig.Fields[f])
	}
	if err := spec.ValidateSceneField(f, damaged.Fields[f]); err != nil {
		t.Fatalf("obs %s field %s damaged value %q failed vocab validation: %v",
			damaged.Observation.ID, f, damaged.Fields[f], err)
	}
	if damaged.Observation.PayloadDigest == orig.Observation.PayloadDigest {
		t.Fatalf("obs %s PayloadDigest unchanged after corruption", damaged.Observation.ID)
	}
	if len(orig.Observation.FrameHashes) > 0 && slices.Equal(damaged.Observation.FrameHashes, orig.Observation.FrameHashes) {
		t.Fatalf("obs %s FrameHashes unchanged after corruption", damaged.Observation.ID)
	}
}

func corruptedFieldsFor(truth spec.FaultTruth, obsID string) []spec.EstimateField {
	for _, co := range truth.CorruptedObservations {
		if co.ObservationID == obsID {
			return co.Fields
		}
	}
	return nil
}

func TestPermutationAndBranchOrderInvariance(t *testing.T) {
	baseStream := makeTwoCameraStream("ep-perm", 6)
	// Add a derived copy observation in turn 2 to exercise lineage invariance under shuffling.
	dupObs := spec.Observation{
		ID:               "obs-t2-p-dup",
		SourceRoot:       "root-cam-main",
		ParentIDs:        []string{"obs-t2-p"},
		TransformLineage: []string{"copy_record"},
		EpisodeID:        "ep-perm",
		Turn:             2,
		AcquisitionTime:  205,
		ExpiryTime:       5000,
		CoordinateFrame:  "main_camera",
		FrameHashes:      slices.Clone(baseStream[2].Observation.FrameHashes),
		PayloadDigest:    baseStream[2].Observation.PayloadDigest,
		Dependencies: spec.DependencyLabels{
			Device:     "cam-main",
			SharedWith: []string{"obs-t2-p"},
		},
		Status: spec.ObsAvailable,
	}
	baseStream = append(baseStream, faults.ObservationInput{
		Observation: dupObs,
		Slot:        spec.SlotLateral,
		Fields:      maps.Clone(baseStream[2].Fields),
	})

	for _, regime := range []spec.NoiseRegime{spec.NoiseClean, spec.NoiseIndependent, spec.NoiseShared} {
		t.Run(string(regime), func(t *testing.T) {
			refCfg := faults.Config{
				WorldID:        "world-perm-01",
				Salt:           "salt-perm",
				Seed:           20261223,
				Regime:         regime,
				CorruptionRate: 0.35,
				OfflineSlots:   []spec.SlotID{spec.SlotPrimary, spec.SlotLateral, spec.Slot360},
			}
			refRes, err := faults.Inject(refCfg, baseStream)
			if err != nil {
				t.Fatalf("reference Inject: %v", err)
			}
			refSchedBytes, err := json.Marshal(refRes.Schedule)
			if err != nil {
				t.Fatal(err)
			}
			refTruthBytes, err := spec.CanonicalJSON(refRes.Truth)
			if err != nil {
				t.Fatal(err)
			}
			refObsByID := indexDamagedByID(t, refRes.Observations)

			// Shuffle observation slice, offline slot order, target fields, and
			// concurrent branch execution order across 24 goroutines.
			const branches = 24
			var wg sync.WaitGroup
			errs := make(chan error, branches)

			for b := range branches {
				wg.Add(1)
				go func(branchIdx int) {
					defer wg.Done()
					localRNG := rand.New(rand.NewChaCha8([32]byte{byte(branchIdx + 1), 7, 9}))

					shuffledStream := make([]faults.ObservationInput, len(baseStream))
					for i, item := range baseStream {
						clonedFields := make(map[spec.EstimateField]string, len(item.Fields))
						keys := make([]spec.EstimateField, 0, len(item.Fields))
						for k := range item.Fields {
							keys = append(keys, k)
						}
						localRNG.Shuffle(len(keys), func(x, y int) { keys[x], keys[y] = keys[y], keys[x] })
						for _, k := range keys {
							clonedFields[k] = item.Fields[k]
						}
						shuffledStream[i] = faults.ObservationInput{
							Observation: item.Observation,
							Slot:        item.Slot,
							SourceID:    item.SourceID,
							Fields:      clonedFields,
						}
					}
					localRNG.Shuffle(len(shuffledStream), func(i, j int) {
						shuffledStream[i], shuffledStream[j] = shuffledStream[j], shuffledStream[i]
					})

					shuffledOffline := slices.Clone(refCfg.OfflineSlots)
					localRNG.Shuffle(len(shuffledOffline), func(i, j int) {
						shuffledOffline[i], shuffledOffline[j] = shuffledOffline[j], shuffledOffline[i]
					})

					shuffledTargets := []spec.EstimateField{
						spec.FieldAction, spec.FieldVertical, spec.FieldHorizontal, spec.FieldColor, spec.FieldObject,
					}
					localRNG.Shuffle(len(shuffledTargets), func(i, j int) {
						shuffledTargets[i], shuffledTargets[j] = shuffledTargets[j], shuffledTargets[i]
					})

					gotRes, err := faults.Inject(faults.Config{
						WorldID:        refCfg.WorldID,
						Salt:           refCfg.Salt,
						Seed:           refCfg.Seed,
						Regime:         regime,
						CorruptionRate: refCfg.CorruptionRate,
						OfflineSlots:   shuffledOffline,
						TargetFields:   shuffledTargets,
					}, shuffledStream)
					if err != nil {
						errs <- err
						return
					}
					if gotRes.ScheduleDigest != refRes.ScheduleDigest {
						errs <- errors.New("ScheduleDigest differed across shuffled branch/observations")
						return
					}
					gotSchedBytes, err := json.Marshal(gotRes.Schedule)
					if err != nil {
						errs <- err
						return
					}
					if !bytes.Equal(gotSchedBytes, refSchedBytes) {
						errs <- errors.New("SealedFaultSchedule bytes differed")
						return
					}
					gotTruthBytes, err := spec.CanonicalJSON(gotRes.Truth)
					if err != nil {
						errs <- err
						return
					}
					if !bytes.Equal(gotTruthBytes, refTruthBytes) {
						errs <- errors.New("FaultTruth canonical JSON differed")
						return
					}

					gotByID := indexDamagedByID(t, gotRes.Observations)
					if len(gotByID) != len(refObsByID) {
						errs <- errors.New("damaged observation count mismatch")
						return
					}
					for id, wantBytes := range refObsByID {
						if !bytes.Equal(gotByID[id], wantBytes) {
							errs <- errors.New("damaged observation " + id + " bytes differed")
							return
						}
					}
				}(b)
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				t.Fatal(err)
			}
		})
	}
}

func indexDamagedByID(t *testing.T, items []faults.DamagedObservation) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte, len(items))
	for _, item := range items {
		obsRaw, err := item.Observation.CanonicalJSON()
		if err != nil {
			t.Fatalf("obs %s CanonicalJSON: %v", item.Observation.ID, err)
		}
		combined, err := spec.CanonicalJSON(struct {
			Obs       json.RawMessage                `json:"obs"`
			Slot      spec.SlotID                    `json:"slot"`
			Fields    map[spec.EstimateField]string `json:"fields"`
			Corrupted bool                           `json:"corrupted"`
			Offline   bool                           `json:"offline"`
		}{
			Obs:       obsRaw,
			Slot:      item.Slot,
			Fields:    item.Fields,
			Corrupted: item.Corrupted,
			Offline:   item.Offline,
		})
		if err != nil {
			t.Fatal(err)
		}
		out[item.Observation.ID] = combined
	}
	return out
}

func TestScheduleCommitmentVerificationAndTamperDetection(t *testing.T) {
	stream := makeTwoCameraStream("ep-commit", 6)
	res, err := faults.Inject(faults.Config{
		ScheduleID:     "sched-commit-01",
		WorldID:        "world-commit-01",
		Salt:           "nonce-commit",
		Seed:           555,
		Regime:         spec.NoiseShared,
		CorruptionRate: 1.0, // guarantee noise events on all 6 turns
		OfflineSlots:   []spec.SlotID{spec.SlotPrimary, spec.Slot360},
	}, stream)
	if err != nil {
		t.Fatalf("Inject: %v", err)
	}

	if err := faults.VerifyScheduleCommitment(res.Schedule, res.ScheduleDigest); err != nil {
		t.Fatalf("VerifyScheduleCommitment failed on valid schedule: %v", err)
	}
	if !res.Schedule.VerifySchedule(res.ScheduleDigest) {
		t.Fatal("Schedule.VerifySchedule returned false")
	}

	// SealedBundle compatibility check.
	bundle := sealed.SealedBundle{
		BundleID:      "bundle-commit-01",
		WorldID:       "world-commit-01",
		FaultSchedule: res.Schedule,
	}
	if err := bundle.Validate(); err != nil {
		t.Fatalf("SealedBundle.Validate: %v", err)
	}

	// Any tamper must invalidate commitment.
	tamperCases := []struct {
		name string
		edit func(*sealed.SealedFaultSchedule)
	}{
		{"salt", func(s *sealed.SealedFaultSchedule) { s.Salt = "tampered" }},
		{"regime", func(s *sealed.SealedFaultSchedule) { s.Regime = "clean" }},
		{"event_kind", func(s *sealed.SealedFaultSchedule) { s.Events[0].Kind = "delay" }},
		{"event_slot", func(s *sealed.SealedFaultSchedule) { s.Events[0].TargetSlot = "D" }},
		{"event_start_tick", func(s *sealed.SealedFaultSchedule) { s.Events[0].StartTick = 1 }},
		{"event_severity", func(s *sealed.SealedFaultSchedule) { s.Events[0].Severity = 0.5 }},
		{"event_param", func(s *sealed.SealedFaultSchedule) { s.Events[2].Params["target"] = "tampered" }},
	}
	for _, tc := range tamperCases {
		mut := res.Schedule.Clone()
		tc.edit(&mut)
		if err := faults.VerifyScheduleCommitment(mut, res.ScheduleDigest); !errors.Is(err, faults.ErrScheduleMismatch) {
			t.Fatalf("tamper %q: expected ErrScheduleMismatch, got %v", tc.name, err)
		}
	}
	if err := faults.VerifyScheduleCommitment(res.Schedule, "bad"); !errors.Is(err, faults.ErrScheduleMismatch) {
		t.Fatalf("expected ErrScheduleMismatch for malformed digest, got %v", err)
	}
}

func TestNoInputMutationAndWorkerBlinding(t *testing.T) {
	stream := makeTwoCameraStream("ep-nomutate", 6)
	offline := []spec.SlotID{spec.SlotPrimary}
	targets := []spec.EstimateField{spec.FieldHorizontal, spec.FieldColor}
	cfg := faults.Config{
		WorldID:        "world-nomutate",
		Seed:           42,
		Regime:         spec.NoiseShared,
		CorruptionRate: 1.0,
		OfflineSlots:   offline,
		TargetFields:   targets,
	}

	origStreamBytes, err := json.Marshal(stream)
	if err != nil {
		t.Fatal(err)
	}
	origOffline := slices.Clone(offline)
	origTargets := slices.Clone(targets)

	res, err := faults.Inject(cfg, stream)
	if err != nil {
		t.Fatalf("Inject: %v", err)
	}

	afterStreamBytes, err := json.Marshal(stream)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(origStreamBytes, afterStreamBytes) {
		t.Fatal("Inject mutated input observation stream")
	}
	if !slices.Equal(offline, origOffline) || !slices.Equal(targets, origTargets) {
		t.Fatal("Inject mutated input config slices")
	}

	// Mutating WorkerObservations or DamagedObservation must not affect Truth/Schedule or inputs.
	workerObs := res.WorkerObservations()
	if len(workerObs) != len(stream) {
		t.Fatalf("WorkerObservations len=%d, want %d", len(workerObs), len(stream))
	}
	workerObs[0].TransformLineage[0] = "tampered-by-worker"
	if res.Observations[0].Observation.TransformLineage[0] == "tampered-by-worker" {
		t.Fatal("WorkerObservations shared slice backing with InjectionResult")
	}
	if stream[0].Observation.TransformLineage[0] == "tampered-by-worker" {
		t.Fatal("WorkerObservations shared slice backing with input stream")
	}

	// Ensure zero evaluator/hidden-cause markers appear anywhere in worker-facing observations.
	workerJSON, err := json.Marshal(workerObs)
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(string(workerJSON))
	for _, secret := range []string{"hidden_cause", "common_cause", "fault_truth", "worker_loss", "hc-shared", "shared_observation_corruption"} {
		if strings.Contains(lower, secret) {
			t.Fatalf("worker observation JSON leaked forbidden token %q", secret)
		}
	}
}

func TestReferenceSampleEpisodeAndInjectObservations(t *testing.T) {
	ep := spec.ReferenceSampleEpisode()
	cfg := faults.ConfigFromRunPlan(ep.Plan, spec.NoiseIndependent, []spec.SlotID{spec.SlotDepth})
	cfg.CorruptionRate = 1.0 // force deterministic corruption on obs1, obs2Main, obs2Alt; obs2Dup inherits obs2Main

	slotByKey := map[string]spec.SlotID{
		"root-cam-main": spec.SlotPrimary,
		"root-cam-alt":  spec.SlotAlternate,
	}
	res, err := faults.InjectObservations(cfg, ep.Observations, slotByKey)
	if err != nil {
		t.Fatalf("InjectObservations: %v", err)
	}
	if err := res.Truth.Validate(); err != nil {
		t.Fatalf("Truth.Validate: %v", err)
	}
	if len(res.Observations) != len(ep.Observations) {
		t.Fatalf("expected %d damaged observations, got %d", len(ep.Observations), len(res.Observations))
	}
	// obs-t2-main (idx 1) and obs-t2-dup (idx 3) share same-turn parent lineage and must inherit identical corrupted field.
	fMain := corruptedFieldsFor(res.Truth, "obs-t2-main")
	fDup := corruptedFieldsFor(res.Truth, "obs-t2-dup")
	if !slices.Equal(fMain, fDup) || len(fMain) != 1 {
		t.Fatalf("expected obs-t2-dup to inherit parent field corruption %v, got %v", fMain, fDup)
	}
	if res.Observations[1].Observation.PayloadDigest != res.Observations[3].Observation.PayloadDigest {
		// Note: PayloadDigest starts empty on both and FrameHashes[0] is identical in sample.go, so propagated corruption produces identical digests.
		t.Fatalf("expected matching propagated payload digest for identical copied frames")
	}
}

func TestValidationErrors(t *testing.T) {
	validStream := makeTwoCameraStream("ep-val", 2)

	badConfigs := []struct {
		name string
		cfg  faults.Config
		err  error
	}{
		{"empty_world", faults.Config{Regime: spec.NoiseClean}, faults.ErrInvalidConfig},
		{"bad_regime", faults.Config{WorldID: "w1", Regime: spec.NoiseRegime("bad")}, faults.ErrInvalidConfig},
		{"negative_rate", faults.Config{WorldID: "w1", Regime: spec.NoiseIndependent, CorruptionRate: -0.1}, faults.ErrInvalidConfig},
		{"over_one_rate", faults.Config{WorldID: "w1", Regime: spec.NoiseIndependent, CorruptionRate: 1.1}, faults.ErrInvalidConfig},
		{"nan_rate", faults.Config{WorldID: "w1", Regime: spec.NoiseIndependent, CorruptionRate: math.NaN()}, faults.ErrInvalidConfig},
		{"non_neighborhood_slot", faults.Config{WorldID: "w1", Regime: spec.NoiseClean, OfflineSlots: []spec.SlotID{spec.SlotReader}}, faults.ErrInvalidConfig},
		{"duplicate_offline_slot", faults.Config{WorldID: "w1", Regime: spec.NoiseClean, OfflineSlots: []spec.SlotID{spec.SlotPrimary, spec.SlotPrimary}}, faults.ErrInvalidConfig},
		{"bad_outage_window", faults.Config{WorldID: "w1", Regime: spec.NoiseClean, OutageStartTurn: 5, OutageEndTurn: 3}, faults.ErrInvalidConfig},
		{"bad_target_field", faults.Config{WorldID: "w1", Regime: spec.NoiseIndependent, TargetFields: []spec.EstimateField{"unknown_field"}}, faults.ErrInvalidConfig},
		{"dup_target_field", faults.Config{WorldID: "w1", Regime: spec.NoiseIndependent, TargetFields: []spec.EstimateField{spec.FieldColor, spec.FieldColor}}, faults.ErrInvalidConfig},
	}
	for _, tc := range badConfigs {
		if _, err := faults.Inject(tc.cfg, validStream); !errors.Is(err, tc.err) {
			t.Errorf("%s: expected %v, got %v", tc.name, tc.err, err)
		}
	}

	// Duplicate observation IDs.
	dupStream := []faults.ObservationInput{validStream[0], validStream[0]}
	if _, err := faults.Inject(faults.Config{WorldID: "w1", Regime: spec.NoiseClean}, dupStream); !errors.Is(err, faults.ErrInvalidInput) {
		t.Fatalf("duplicate obs ID: expected ErrInvalidInput, got %v", err)
	}

	// Invalid field vocabulary.
	badFieldStream := []faults.ObservationInput{{
		Observation: validStream[0].Observation,
		Slot:        spec.SlotPrimary,
		Fields:      map[spec.EstimateField]string{spec.FieldColor: "chartreuse"},
	}}
	if _, err := faults.Inject(faults.Config{WorldID: "w1", Regime: spec.NoiseClean}, badFieldStream); !errors.Is(err, faults.ErrInvalidInput) {
		t.Fatalf("invalid field vocab: expected ErrInvalidInput, got %v", err)
	}

	// Lineage cycle across two observations.
	cycA := validStream[0]
	cycB := validStream[1]
	cycA.Observation.ParentIDs = []string{cycB.Observation.ID}
	cycB.Observation.ParentIDs = []string{cycA.Observation.ID}
	if _, err := faults.Inject(faults.Config{WorldID: "w1", Regime: spec.NoiseClean}, []faults.ObservationInput{cycA, cycB}); !errors.Is(err, faults.ErrInvalidInput) {
		t.Fatalf("lineage cycle: expected ErrInvalidInput, got %v", err)
	}

	// Pre-existing missing/expired observations are not corrupted by noise.
	obsMissing := validStream[0]
	obsMissing.Observation.Status = spec.ObsMissing
	obsExpired := validStream[1]
	obsExpired.Observation.Status = spec.ObsExpired
	skipRes, err := faults.Inject(faults.Config{
		WorldID:        "w-skip-unavail",
		Seed:           99,
		Regime:         spec.NoiseShared,
		CorruptionRate: 1.0,
	}, []faults.ObservationInput{obsMissing, obsExpired})
	if err != nil {
		t.Fatalf("unavailable stream Inject: %v", err)
	}
	if len(skipRes.Truth.CorruptedObservations) != 0 || len(skipRes.Truth.HiddenCauses) != 0 {
		t.Fatalf("expected unavailable observations not to be corrupted, got %+v", skipRes.Truth)
	}
	if skipRes.Observations[0].Observation.Status != spec.ObsMissing || skipRes.Observations[1].Observation.Status != spec.ObsExpired {
		t.Fatalf("expected original unavailable statuses preserved")
	}

	// Outage mask bounds.
	if _, err := faults.OutageSubsetForMask(64); !errors.Is(err, faults.ErrInvalidConfig) {
		t.Fatalf("mask 64: expected ErrInvalidConfig, got %v", err)
	}
}
