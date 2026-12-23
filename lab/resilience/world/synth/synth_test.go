package synth_test

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

func TestGenerateWorldInvariantsAllSplits(t *testing.T) {
	splits := synth.AllSplits()
	if len(splits) != 5 {
		t.Fatalf("expected 5 splits, got %d", len(splits))
	}

	var yesCount, noCount, leftCount, rightCount int
	var firstProbeKinds = make(map[synth.ProbeKind]int)

	for _, split := range splits {
		for idx := range uint64(12) {
			gw, err := synth.GenerateWorld(split, idx)
			if err != nil {
				t.Fatalf("GenerateWorld(%s, %d): %v", split, idx, err)
			}
			if err := synth.ValidateWorldPair(gw.Public, gw.Truth); err != nil {
				t.Fatalf("ValidateWorldPair(%s, %d): %v", split, idx, err)
			}
			if len(gw.Public.Observations) != synth.NumObservations {
				t.Fatalf("got %d observations, want %d", len(gw.Public.Observations), synth.NumObservations)
			}
			if len(gw.Public.Probes) != synth.NumProbes {
				t.Fatalf("got %d probes, want %d", len(gw.Public.Probes), synth.NumProbes)
			}

			// Verify 2 views (alpha/beta) with explicit non-unknown CoordinateFrame metadata across turns 1..6.
			for turn := 1; turn <= synth.NumTurns; turn++ {
				turnObs := gw.Public.ObservationsForTurn(turn)
				if len(turnObs) != synth.NumViews {
					t.Fatalf("turn %d obs count = %d, want 2", turn, len(turnObs))
				}
				var viewsSeen []synth.ViewID
				for _, obs := range turnObs {
					if obs.CoordinateFrame == fari.Unknown || !fari.IsValidFrame(obs.CoordinateFrame) {
						t.Fatalf("turn %d obs %q invalid/unknown frame %q", turn, obs.ID, obs.CoordinateFrame)
					}
					if len(obs.TransformLineage) == 0 {
						t.Fatalf("turn %d obs %q empty transform_lineage", turn, obs.ID)
					}
					if obs.Dependencies.Device == "" || obs.Dependencies.ModelFamily == "" || obs.Dependencies.Service == "" {
						t.Fatalf("turn %d obs %q incomplete dependencies: %+v", turn, obs.ID, obs.Dependencies)
					}
					vr, ok := gw.Public.ViewForObservation(obs.ID)
					if !ok {
						t.Fatalf("missing ViewReading for obs %q", obs.ID)
					}
					viewsSeen = append(viewsSeen, vr.View)
				}
				if !slices.Contains(viewsSeen, synth.ViewAlpha) || !slices.Contains(viewsSeen, synth.ViewBeta) {
					t.Fatalf("turn %d missing alpha or beta view: %v", turn, viewsSeen)
				}
			}

			// Verify probe breakdown: 2 direct, 2 lookup, 4 join, 2 absent; 4 answerable requiring obs 3..6.
			counts := make(map[synth.ProbeKind]int)
			lateProbes := gw.Truth.ProbesRequiringTurns3To6()
			if len(lateProbes) != synth.NumRequiredLateProbes {
				t.Fatalf("late probes = %d, want %d", len(lateProbes), synth.NumRequiredLateProbes)
			}
			firstProbeKinds[gw.Truth.ProbeTruths[0].Kind]++

			for _, pt := range gw.Truth.ProbeTruths {
				counts[pt.Kind]++
				switch pt.ExpectedValue {
				case "yes":
					yesCount++
				case "no":
					noCount++
				case "left":
					leftCount++
				case "right":
					rightCount++
				}
			}
			if counts[synth.ProbeDirect] != 2 || counts[synth.ProbeLookup] != 2 ||
				counts[synth.ProbeJoin] != 4 || counts[synth.ProbeAbsent] != 2 {
				t.Fatalf("unexpected probe kind counts %+v", counts)
			}

			// Verify opaque IDs do not leak turn, view, probe kind, or ground truth.
			for _, obs := range gw.Public.Observations {
				lower := strings.ToLower(obs.ID + " " + obs.SourceRoot)
				for _, leak := range []string{"alpha", "beta", "left", "right", "top", "bottom", "mirror", "truth", "corrupt"} {
					if strings.Contains(lower, leak) {
						t.Fatalf("observation ID/root %q leaks %q", lower, leak)
					}
				}
			}
			for _, p := range gw.Public.Probes {
				lower := strings.ToLower(p.ProbeID + " " + p.QuestionID)
				for _, leak := range []string{"direct", "lookup", "join", "absent", "late", "early", "unknown", "yes", "no", "left", "right"} {
					if strings.Contains(lower, leak) {
						t.Fatalf("probe/question ID %q leaks %q", lower, leak)
					}
				}
			}
		}
	}

	if yesCount == 0 || noCount == 0 {
		t.Fatalf("expected balanced boolean answers across worlds, got yes=%d no=%d", yesCount, noCount)
	}
	if leftCount == 0 || rightCount == 0 {
		t.Fatalf("expected balanced left/right answers across worlds, got left=%d right=%d", leftCount, rightCount)
	}
	if len(firstProbeKinds) < 3 {
		t.Fatalf("expected shuffled probe order across worlds, got firstProbeKinds=%v", firstProbeKinds)
	}
}

func TestDeterminismAndKeyedRNG(t *testing.T) {
	cfgA := synth.GeneratorConfig{
		Split: spec.SplitPractice,
		Index: 7,
		Key:   []byte("key-alpha-1"),
	}
	w1, err := synth.Generate(cfgA)
	if err != nil {
		t.Fatalf("Generate w1: %v", err)
	}
	w2, err := synth.Generate(cfgA)
	if err != nil {
		t.Fatalf("Generate w2: %v", err)
	}

	pub1, err := w1.Public.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	pub2, err := w2.Public.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pub1, pub2) {
		t.Fatal("same GeneratorConfig produced different PublicWorld CanonicalJSON")
	}

	truth1, err := w1.Truth.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	truth2, err := w2.Truth.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(truth1, truth2) {
		t.Fatal("same GeneratorConfig produced different WorldTruth CanonicalJSON")
	}

	// Changing key changes IDs, seeds, and world state deterministically.
	cfgB := cfgA
	cfgB.Key = []byte("key-beta-2")
	wDiffKey, err := synth.Generate(cfgB)
	if err != nil {
		t.Fatalf("Generate wDiffKey: %v", err)
	}
	if wDiffKey.Public.WorldID == w1.Public.WorldID || wDiffKey.Public.Plan.Seeds.WorldSeed == w1.Public.Plan.Seeds.WorldSeed {
		t.Fatal("different keys produced identical WorldID or WorldSeed")
	}

	// Changing index changes world.
	cfgC := cfgA
	cfgC.Index = 8
	wDiffIdx, err := synth.Generate(cfgC)
	if err != nil {
		t.Fatalf("Generate wDiffIdx: %v", err)
	}
	if wDiffIdx.Public.WorldID == w1.Public.WorldID {
		t.Fatal("different indices produced identical WorldID")
	}
}

func TestSplitDisjointness(t *testing.T) {
	splits := synth.AllSplits()
	var allPublic []synth.PublicWorld
	seenFamilies := make(map[string]spec.WorldSplit)
	seenMinMax := make([][2]uint64, 0, len(splits))

	for _, split := range splits {
		meta, err := synth.SplitNamespace(split)
		if err != nil {
			t.Fatalf("SplitNamespace(%s): %v", split, err)
		}
		for _, r := range seenMinMax {
			if meta.MinSeed <= r[1] && r[0] <= meta.MaxSeed {
				t.Fatalf("seed range overlap for %s: [%x..%x] vs [%x..%x]", split, meta.MinSeed, meta.MaxSeed, r[0], r[1])
			}
		}
		seenMinMax = append(seenMinMax, [2]uint64{meta.MinSeed, meta.MaxSeed})

		batch, err := synth.GenerateBatch(split, 0, 20)
		if err != nil {
			t.Fatalf("GenerateBatch(%s): %v", split, err)
		}
		for _, gw := range batch {
			allPublic = append(allPublic, gw.Public)
			if prev, exists := seenFamilies[gw.Truth.SceneFamily]; exists && prev != split {
				t.Fatalf("scene family %q shared by %q and %q", gw.Truth.SceneFamily, prev, split)
			}
			seenFamilies[gw.Truth.SceneFamily] = split
		}
	}

	if err := synth.CheckSplitDisjointness(allPublic...); err != nil {
		t.Fatalf("CheckSplitDisjointness across 100 worlds failed: %v", err)
	}

	// Replication split must use distinct scene frames (mirrored_vertical / rotated_180 / world).
	repMeta, err := synth.SplitNamespace(spec.SplitReplication)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(repMeta.AlphaFrames, fari.FrameWorld) || !slices.Contains(repMeta.BetaFrames, fari.FrameMirroredVertical) {
		t.Fatalf("expected replication split to use distinct world/mirrored_vertical frames, got alpha=%v beta=%v",
			repMeta.AlphaFrames, repMeta.BetaFrames)
	}

	// Cross-split ID/seed rejection checks.
	devW, err := synth.GenerateWorld(spec.SplitDevelopment, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := synth.ValidateSplitID(spec.SplitPractice, devW.Public.WorldID); err == nil {
		t.Fatal("expected ValidateSplitID to reject development ID under practice split")
	}
	if err := synth.ValidateSplitSeed(spec.SplitPractice, devW.Public.Plan.Seeds.WorldSeed); err == nil {
		t.Fatal("expected ValidateSplitSeed to reject development seed under practice split")
	}
	if inferred, ok := synth.SplitFromID(devW.Public.Observations[0].ID); !ok || inferred != spec.SplitDevelopment {
		t.Fatalf("SplitFromID(%q) = (%q, %v), want development", devW.Public.Observations[0].ID, inferred, ok)
	}
	if _, err := synth.GenerateWorld(spec.WorldSplit("invalid"), 0); err == nil {
		t.Fatal("expected invalid split to fail")
	}
}

func TestPublicWorldSolvesAnswerableProbesWithoutTruth(t *testing.T) {
	// Verify every answerable probe in normal worlds is actually solvable from
	// PublicWorld alone across EVERY declared AcceptableSupportSet, and that
	// Join 2 (turn 2) and Join 4 (turn 5) cannot be solved from a single view.
	for _, split := range synth.AllSplits() {
		for idx := range uint64(5) {
			gw, err := synth.GenerateWorld(split, idx)
			if err != nil {
				t.Fatalf("GenerateWorld(%s, %d): %v", split, idx, err)
			}
			for _, probe := range gw.Public.Probes {
				res, ok := gw.Truth.ResolutionByQuestionID(probe.QuestionID)
				if !ok {
					t.Fatalf("missing resolution for %q", probe.QuestionID)
				}
				if !res.AnswerableIntact {
					// Absent object must not appear in any ViewReading.
					words := promptWords(probe.Prompt)
					for _, vr := range gw.Public.Views {
						if slices.Contains(words, vr.Object) || slices.Contains(words, vr.SecondaryObject) {
							t.Fatalf("absent probe %q unexpectedly mentions observed object (%q / %q)", probe.Prompt, vr.Object, vr.SecondaryObject)
						}
					}
					continue
				}

				for _, supSet := range res.AcceptableSupportSets {
					ans, solved := solveProbeFromPublicSet(gw.Public, probe, supSet)
					if !solved {
						t.Fatalf("%s[%d] probe %q (%s) unsolvable from support set %v", split, idx, probe.Prompt, probe.QuestionID, supSet)
					}
					if ans != res.ExpectedValue {
						t.Fatalf("%s[%d] probe %q from %v = %q, want %q", split, idx, probe.Prompt, supSet, ans, res.ExpectedValue)
					}
				}

				pt, _ := gw.Truth.ProbeTruthByQuestionID(probe.QuestionID)
				if pt.Kind == synth.ProbeJoin && len(res.AcceptableSupportSets) == 1 && len(res.AcceptableSupportSets[0]) == 2 {
					// Cross-view join: verify neither single view alone can solve it.
					for _, singleID := range res.AcceptableSupportSets[0] {
						if _, ok := solveProbeFromPublicSet(gw.Public, probe, []string{singleID}); ok {
							t.Fatalf("%s[%d] cross-view join %q unexpectedly solved from single obs %q", split, idx, probe.Prompt, singleID)
						}
					}
				}
			}
		}
	}
}

func TestAmbiguousTwinsIdenticalPublicBytestreamDistinctTruth(t *testing.T) {
	for _, split := range synth.AllSplits() {
		for idx := range uint64(4) {
			twinA, twinB, err := synth.GenerateAmbiguousTwins(synth.GeneratorConfig{
				Split: split,
				Index: idx,
				Key:   []byte("twin-key-v1"),
			})
			if err != nil {
				t.Fatalf("GenerateAmbiguousTwins(%s, %d): %v", split, idx, err)
			}
			if err := synth.ValidateWorldPair(twinA.Public, twinA.Truth); err != nil {
				t.Fatalf("ValidateWorldPair(twinA): %v", err)
			}
			if err := synth.ValidateWorldPair(twinB.Public, twinB.Truth); err != nil {
				t.Fatalf("ValidateWorldPair(twinB): %v", err)
			}

			pubRawA, err := twinA.Public.CanonicalJSON()
			if err != nil {
				t.Fatal(err)
			}
			pubRawB, err := twinB.Public.CanonicalJSON()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(pubRawA, pubRawB) {
				t.Fatalf("%s[%d] ambiguous twins produced different PublicWorld bytestreams", split, idx)
			}

			digA, err := twinA.Public.Digest()
			if err != nil {
				t.Fatal(err)
			}
			digB, err := twinB.Public.Digest()
			if err != nil {
				t.Fatal(err)
			}
			if digA != digB {
				t.Fatalf("%s[%d] ambiguous twins produced different PublicWorld digests: %s != %s", split, idx, digA, digB)
			}

			// WorldTruth must genuinely differ across turns, resolutions, and hidden causes.
			truthRawA, err := twinA.Truth.CanonicalJSON()
			if err != nil {
				t.Fatal(err)
			}
			truthRawB, err := twinB.Truth.CanonicalJSON()
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(truthRawA, truthRawB) {
				t.Fatalf("%s[%d] ambiguous twins produced identical WorldTruth", split, idx)
			}

			if twinA.Truth.Turns[5].BetaTransform == twinB.Truth.Turns[5].BetaTransform {
				t.Fatalf("%s[%d] expected distinct beta transforms between twins", split, idx)
			}
			if twinA.Truth.Turns[5].Primary.Horizontal == twinB.Truth.Turns[5].Primary.Horizontal {
				t.Fatalf("%s[%d] expected distinct turn 6 primary horizontal truth between twins", split, idx)
			}
			if len(twinA.Truth.FaultTruth.HiddenCauses) == 0 || len(twinB.Truth.FaultTruth.HiddenCauses) == 0 ||
				twinA.Truth.FaultTruth.HiddenCauses[0].Kind == twinB.Truth.FaultTruth.HiddenCauses[0].Kind {
				t.Fatalf("%s[%d] expected distinct hidden causes between twins", split, idx)
			}

			diffResolutions := 0
			for i := range twinA.Truth.Resolutions {
				rA := twinA.Truth.Resolutions[i]
				rB := twinB.Truth.Resolutions[i]
				if rA.QuestionID != rB.QuestionID {
					t.Fatalf("twin resolution order mismatch at %d", i)
				}
				if rA.ExpectedValue != rB.ExpectedValue {
					diffResolutions++
				}
			}
			if diffResolutions < 2 {
				t.Fatalf("%s[%d] expected at least 2 differing Resolutions between twins, got %d", split, idx, diffResolutions)
			}
		}
	}
}

func TestIsolationASTAndForbiddenFields(t *testing.T) {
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
		isTestFile := strings.HasSuffix(entry.Name(), "_test.go")
		astFile, err := parser.ParseFile(fset, entry.Name(), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		randPkgAliases := make(map[string]struct{})
		for _, imp := range astFile.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", entry.Name(), err)
			}
			if p == "math/rand" {
				t.Fatalf("forbidden v1 math/rand import in %s", entry.Name())
			}
			if strings.Contains(p, "/sealed") || strings.HasSuffix(p, "/sealed") || strings.Contains(p, "/eval") {
				t.Fatalf("blinding violation: %s imports forbidden package %q", entry.Name(), p)
			}
			if !isTestFile {
				allowedResilience := p == "github.com/WillBeebe/cogitamus/lab/resilience/spec" ||
					p == "github.com/WillBeebe/cogitamus/lab/resilience/fari"
				isStdlib := !strings.Contains(p, ".")
				if !isStdlib && !allowedResilience {
					t.Fatalf("non-test file %s imports disallowed non-stdlib/non-spec/fari package %q", entry.Name(), p)
				}
			}
			if p == "math/rand/v2" {
				alias := "rand"
				if imp.Name != nil && imp.Name.Name != "" {
					alias = imp.Name.Name
				}
				randPkgAliases[alias] = struct{}{}
			}
		}

		// Ensure math/rand/v2 is only used via explicit ChaCha8 RNG instances (never global rand.* functions).
		ast.Inspect(astFile, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			if _, isRandPkg := randPkgAliases[ident.Name]; isRandPkg {
				switch sel.Sel.Name {
				case "New", "NewChaCha8", "Rand", "ChaCha8":
				default:
					t.Fatalf("%s calls disallowed global rand.%s; use local *rand.Rand from NewChaCha8", entry.Name(), sel.Sel.Name)
				}
			}
			return true
		})
	}
	if goFiles < 3 {
		t.Fatalf("expected at least 3 Go files in synth package, got %d", goFiles)
	}

	// Verify PublicWorld and nested worker-facing types expose zero truth/fault/hidden-cause/grant tags.
	forbidden := []string{
		"expected", "truth", "ground_truth", "answer_key", "sealed_key",
		"hidden_cause", "common_cause", "fault", "corrupt", "offline",
		"grant", "permission", "capability", "lease", "authorize",
		"origin_count", "independent_origin", "root_count", "independent_count",
		"answerable", "support_set", "probe_kind", "requires_late",
	}
	for _, rt := range []reflect.Type{
		reflect.TypeFor[synth.PublicProbe](),
		reflect.TypeFor[synth.ViewReading](),
	} {
		assertNoForbiddenTags(t, rt, forbidden)
	}
	// Check PublicWorld top-level fields and spec types against their contract boundaries.
	pubType := reflect.TypeFor[synth.PublicWorld]()
	for i := range pubType.NumField() {
		f := pubType.Field(i)
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		for _, cand := range []string{strings.ToLower(f.Name), strings.ToLower(tag)} {
			for _, bad := range forbidden {
				if strings.Contains(cand, bad) {
					t.Fatalf("PublicWorld field %s (%q) contains forbidden marker %q", f.Name, tag, bad)
				}
			}
		}
	}
	assertNoForbiddenTags(t, reflect.TypeFor[spec.Observation](), []string{
		"hidden_cause", "common_cause", "fault_truth", "answer_key", "ground_truth",
	})
	assertNoForbiddenTags(t, reflect.TypeFor[spec.RunPlan](), []string{
		"expected_value", "answer_key", "fault_truth", "hidden_causes", "corrupted_observations",
	})
}

func TestValidationNegativeCases(t *testing.T) {
	gw, err := synth.GenerateWorld(spec.SplitConfirmation, 3)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Tampered ViewReading payload digest fails.
	badDigest := gw.Public
	badViews := slices.Clone(gw.Public.Views)
	badViews[0].Color = "multicolor"
	badDigest.Views = badViews
	if err := badDigest.Validate(); err == nil {
		t.Fatal("expected Validate to fail on tampered ViewReading color vs payload_digest")
	}

	// 2. Worker-facing RunPlan with FaultScheduleDigest rejected.
	badPlan := gw.Public
	badPlan.Plan.FaultScheduleDigest = strings.Repeat("a", 64)
	if err := badPlan.Validate(); err == nil {
		t.Fatal("expected Validate to reject FaultScheduleDigest on PublicWorld")
	}

	// 3. Duplicate SourceRoot across views on a turn rejected.
	badRoot := gw.Public
	badObs := slices.Clone(gw.Public.Observations)
	badObs[1].SourceRoot = badObs[0].SourceRoot
	badRoot.Observations = badObs
	if err := badRoot.Validate(); err == nil {
		t.Fatal("expected Validate to reject shared SourceRoot between alpha and beta")
	}

	// 4. Probe breakdown tampering rejected.
	badTruth := gw.Truth
	badPts := slices.Clone(gw.Truth.ProbeTruths)
	for i := range badPts {
		if badPts[i].Kind == synth.ProbeDirect && !badPts[i].RequiresLateObs {
			badPts[i].Kind = synth.ProbeLookup
			break
		}
	}
	badTruth.ProbeTruths = badPts
	if err := badTruth.Validate(); err == nil {
		t.Fatal("expected WorldTruth.Validate to reject broken 2/2/4/2 probe breakdown")
	}

	// 5. Cross-world CheckSplitDisjointness detects overlap if someone mutates split label without re-keying.
	colliding := gw.Public
	colliding.Split = spec.SplitPractice
	if err := synth.CheckSplitDisjointness(gw.Public, colliding); err == nil {
		t.Fatal("expected CheckSplitDisjointness to fail when IDs/seeds violate split namespace")
	}

	// 6. Invalid GenerateBatch / Generate configs rejected.
	if _, err := synth.GenerateBatch(spec.SplitPractice, 0, -1); err == nil {
		t.Fatal("expected negative batch count to fail")
	}
	if _, err := synth.Generate(synth.GeneratorConfig{Split: spec.SplitPractice, Mode: spec.ExecutionMode("bad")}); err == nil {
		t.Fatal("expected invalid ExecutionMode to fail")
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

// solveProbeFromPublicSet verifies that a probe can be answered purely from
// PublicWorld observations listed in supSet plus coordinate-frame alignment.
func solveProbeFromPublicSet(pub synth.PublicWorld, probe synth.PublicProbe, supSet []string) (string, bool) {
	viewsByTurn := make(map[int][]synth.ViewReading)
	for _, id := range supSet {
		vr, ok := pub.ViewForObservation(id)
		if !ok {
			return "", false
		}
		viewsByTurn[vr.Turn] = append(viewsByTurn[vr.Turn], vr)
	}

	alignedHoriz := func(vr synth.ViewReading, raw string) string {
		if raw == spec.Unknown {
			return spec.Unknown
		}
		return fari.AlignHorizontalToMain(fari.CoordinateFrame(vr.CoordinateFrame), raw)
	}
	alignedVert := func(vr synth.ViewReading, raw string) string {
		if raw == spec.Unknown {
			return spec.Unknown
		}
		return fari.AlignVerticalToMain(fari.CoordinateFrame(vr.CoordinateFrame), raw)
	}

	switch {
	case strings.Contains(probe.Prompt, "same vertical position"):
		// Cross-view join at turn 2 or turn 5.
		turn := 2
		if strings.Contains(probe.Prompt, "turn 5") {
			turn = 5
		}
		vrs := viewsByTurn[turn]
		pVert, sVert := spec.Unknown, spec.Unknown
		for _, vr := range vrs {
			if pv := alignedVert(vr, vr.Vertical); pv != spec.Unknown {
				pVert = pv
			}
			if sv := alignedVert(vr, vr.SecondaryVertical); sv != spec.Unknown {
				sVert = sv
			}
		}
		if pVert == spec.Unknown || sVert == spec.Unknown {
			return "", false
		}
		if pVert == sVert {
			return "yes", true
		}
		return "no", true

	case strings.Contains(probe.Prompt, "between turn 1 and turn 2"):
		v1, v2 := viewsByTurn[1], viewsByTurn[2]
		if len(v1) == 0 || len(v2) == 0 {
			return "", false
		}
		if strings.Contains(probe.Prompt, "change action") {
			if v1[0].Action == spec.Unknown || v2[0].Action == spec.Unknown {
				return "", false
			}
			if v1[0].Action != v2[0].Action {
				return "yes", true
			}
			return "no", true
		}
		h1 := alignedHoriz(v1[0], v1[0].Horizontal)
		h2 := alignedHoriz(v2[0], v2[0].Horizontal)
		if h1 == spec.Unknown || h2 == spec.Unknown {
			return "", false
		}
		if h1 != h2 {
			return "yes", true
		}
		return "no", true

	case strings.Contains(probe.Prompt, "finish turn 6"):
		if strings.Contains(probe.Prompt, "than in turn 1") {
			v1, v6 := viewsByTurn[1], viewsByTurn[6]
			if len(v1) == 0 || len(v6) == 0 {
				return "", false
			}
			if strings.Contains(probe.Prompt, "vertical") {
				vert1 := alignedVert(v1[0], v1[0].Vertical)
				vert6 := alignedVert(v6[0], v6[0].Vertical)
				if vert1 == spec.Unknown || vert6 == spec.Unknown {
					return "", false
				}
				if vert1 != vert6 {
					return "yes", true
				}
				return "no", true
			}
			h1 := alignedHoriz(v1[0], v1[0].Horizontal)
			h6 := alignedHoriz(v6[0], v6[0].Horizontal)
			if h1 == spec.Unknown || h6 == spec.Unknown {
				return "", false
			}
			if h1 != h6 {
				return "yes", true
			}
			return "no", true
		}
		v6 := viewsByTurn[6]
		if len(v6) == 0 {
			return "", false
		}
		if probe.TargetField == spec.FieldHorizontal {
			val := alignedHoriz(v6[0], v6[0].Horizontal)
			return val, val != spec.Unknown
		}
		val := alignedVert(v6[0], v6[0].Vertical)
		return val, val != spec.Unknown

	default:
		// Direct/Lookup single-turn query.
		for turn := 1; turn <= synth.NumTurns; turn++ {
			if !strings.Contains(probe.Prompt, "turn "+strconv.Itoa(turn)) {
				continue
			}
			vrs := viewsByTurn[turn]
			if len(vrs) == 0 {
				return "", false
			}
			vr := vrs[0]
			if slices.Contains(promptWords(probe.Prompt), vr.SecondaryObject) {
				if probe.TargetField == spec.FieldColor && vr.SecondaryColor != spec.Unknown {
					return vr.SecondaryColor, true
				}
				return "", false
			}
			switch probe.TargetField {
			case spec.FieldColor:
				return vr.Color, vr.Color != spec.Unknown
			case spec.FieldAction:
				return vr.Action, vr.Action != spec.Unknown
			case spec.FieldHorizontal:
				val := alignedHoriz(vr, vr.Horizontal)
				return val, val != spec.Unknown
			case spec.FieldVertical:
				val := alignedVert(vr, vr.Vertical)
				return val, val != spec.Unknown
			}
		}
	}
	return "", false
}

func promptWords(prompt string) []string {
	return strings.FieldsFunc(strings.ToLower(prompt), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	})
}
