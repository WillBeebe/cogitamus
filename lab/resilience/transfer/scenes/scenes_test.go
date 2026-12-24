package scenes_test

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/transfer/scenes"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

func TestUnseenFamiliesDisjointFromSynthAndValid(t *testing.T) {
	synthSplits := synth.AllSplits()
	synthObjects := make(map[string]spec.WorldSplit)
	synthIDs := make(map[string]spec.WorldSplit)
	var synthSeedBands [][2]uint64

	for _, split := range synthSplits {
		meta, err := synth.SplitNamespace(split)
		if err != nil {
			t.Fatalf("SplitNamespace(%s): %v", split, err)
		}
		synthSeedBands = append(synthSeedBands, [2]uint64{meta.MinSeed, meta.MaxSeed})
		for _, obj := range meta.Objects {
			synthObjects[obj] = split
		}
		batch, err := synth.GenerateBatch(split, 0, 12)
		if err != nil {
			t.Fatalf("GenerateBatch(%s): %v", split, err)
		}
		for _, gw := range batch {
			synthIDs[gw.Public.WorldID] = split
			synthIDs[gw.Public.EpisodeID] = split
			synthIDs[gw.Public.Plan.PlanID] = split
			for _, obs := range gw.Public.Observations {
				synthIDs[obs.ID] = split
				synthIDs[obs.SourceRoot] = split
			}
			for _, p := range gw.Public.Probes {
				synthIDs[p.ProbeID] = split
				synthIDs[p.QuestionID] = split
			}
		}
	}

	families := scenes.UnseenFamilies()
	if len(families) != 3 {
		t.Fatalf("expected 3 unseen families, got %d", len(families))
	}

	seenUnseenObjects := make(map[string]scenes.UnseenFamily)
	for _, fm := range families {
		for _, band := range synthSeedBands {
			if fm.MinSeed <= band[1] && band[0] <= fm.MaxSeed {
				t.Fatalf("unseen family %s seed band [0x%x..0x%x] overlaps synth [0x%x..0x%x]",
					fm.Family, fm.MinSeed, fm.MaxSeed, band[0], band[1])
			}
		}
		for _, obj := range fm.Objects {
			if !spec.IsValidObject(obj) {
				t.Fatalf("family %s object %q is not a valid spec object", fm.Family, obj)
			}
			if sp, dup := synthObjects[obj]; dup {
				t.Fatalf("unseen object %q collides with synth split %s", obj, sp)
			}
			if prev, dup := seenUnseenObjects[obj]; dup && prev != fm.Family {
				t.Fatalf("object %q reused across unseen families %s and %s", obj, prev, fm.Family)
			}
			seenUnseenObjects[obj] = fm.Family
		}
	}

	worlds, err := scenes.GenerateUnseenBatch()
	if err != nil {
		t.Fatalf("GenerateUnseenBatch: %v", err)
	}
	if len(worlds) != 24 {
		t.Fatalf("expected 24 paired unseen worlds, got %d", len(worlds))
	}

	seenWorldIDs := make(map[string]bool)
	for _, w := range worlds {
		if err := scenes.ValidateSceneWorldPair(w.Public, w.Truth); err != nil {
			t.Fatalf("ValidateSceneWorldPair(%s): %v", w.Public.WorldID, err)
		}
		if err := w.Public.Plan.Validate(); err != nil {
			t.Fatalf("RunPlan.Validate(%s): %v", w.Public.WorldID, err)
		}
		if w.Public.Plan.FaultScheduleDigest != "" {
			t.Fatalf("world %s leaked non-empty FaultScheduleDigest", w.Public.WorldID)
		}
		if seenWorldIDs[w.Public.WorldID] {
			t.Fatalf("duplicate world_id %q", w.Public.WorldID)
		}
		seenWorldIDs[w.Public.WorldID] = true

		for _, obs := range w.Public.Observations {
			if len(obs.TransformLineage) == 0 {
				t.Fatalf("obs %q has empty TransformLineage", obs.ID)
			}
			if _, col := synthIDs[obs.ID]; col {
				t.Fatalf("obs ID %q collided with synth", obs.ID)
			}
			if _, col := synthIDs[obs.SourceRoot]; col {
				t.Fatalf("source_root %q collided with synth", obs.SourceRoot)
			}
		}
	}
}

func TestCanonicalPromptsProbe5AndSupportSets(t *testing.T) {
	worlds, err := scenes.GenerateUnseenBatch()
	if err != nil {
		t.Fatalf("GenerateUnseenBatch: %v", err)
	}

	for _, w := range worlds {
		viewByID := make(map[string]synth.ViewReading, len(w.Public.Views))
		for _, vr := range w.Public.Views {
			viewByID[vr.ObservationID] = vr
		}
		resByQ := make(map[string]spec.Resolution, len(w.Truth.Resolutions))
		for _, r := range w.Truth.Resolutions {
			resByQ[r.QuestionID] = r
		}
		ptByQ := make(map[string]synth.ProbeTruth, len(w.Truth.ProbeTruths))
		for _, pt := range w.Truth.ProbeTruths {
			ptByQ[pt.QuestionID] = pt
		}

		sawProbe5 := false
		for _, p := range w.Public.Probes {
			objs := extractCanonicalTheObjects(p.Prompt)
			if len(objs) == 0 {
				t.Fatalf("probe %q (%q) lacks canonical 'the <obj>' phrase", p.ProbeID, p.Prompt)
			}
			pt := ptByQ[p.QuestionID]
			res := resByQ[p.QuestionID]

			if strings.Contains(p.Prompt, "between turn 1 and turn 3") && pt.Kind == synth.ProbeJoin {
				sawProbe5 = true
				if p.Turn != 3 {
					t.Fatalf("Probe 5 (%q) turn = %d, want turn-aligned 3", p.Prompt, p.Turn)
				}
				if !pt.RequiresLateObs || !slices.Equal(pt.RequiredTurns, []int{1, 3}) {
					t.Fatalf("Probe 5 truth flags unexpected: requiresLate=%v turns=%v", pt.RequiresLateObs, pt.RequiredTurns)
				}
				if len(res.AcceptableSupportSets) != 4 {
					t.Fatalf("Probe 5 expected 4 cross-turn AcceptableSupportSets, got %d", len(res.AcceptableSupportSets))
				}
			}

			if !res.AnswerableIntact {
				// Absent probes must cite un-observed objects absent from every reading.
				for _, vr := range w.Public.Views {
					for _, obj := range objs {
						if vr.Object == obj || vr.SecondaryObject == obj {
							t.Fatalf("absent probe object %q appeared in view %q", obj, vr.ObservationID)
						}
					}
				}
				continue
			}

			// Every declared AcceptableSupportSet must solve the probe using only ViewReadings.
			for _, supSet := range res.AcceptableSupportSets {
				got, ok := solveSceneProbeFromSet(viewByID, p, supSet)
				if !ok || got != res.ExpectedValue {
					t.Fatalf("world %s probe %q supportSet=%v solved=(%q,%v) want %q",
						w.Public.WorldID, p.Prompt, supSet, got, ok, res.ExpectedValue)
				}
			}

			// Cross-view vertical joins at turns 2 and 5 require both alpha & beta.
			if strings.Contains(p.Prompt, "same vertical position") && len(res.AcceptableSupportSets) == 1 {
				for _, single := range res.AcceptableSupportSets[0] {
					if _, ok := solveSceneProbeFromSet(viewByID, p, []string{single}); ok {
						t.Fatalf("cross-view probe %q unexpectedly solved by single ref %q", p.Prompt, single)
					}
				}
			}
		}
		if !sawProbe5 {
			t.Fatalf("world %s missing turn-aligned Probe 5 ('between turn 1 and turn 3' at turn 3)", w.Public.WorldID)
		}
	}
}

func TestModelDirectoryPlacementsAndOutageIntegrity(t *testing.T) {
	req := scenes.PlacementRequirement()

	divDir, err := scenes.BuildDiverseDirectory()
	if err != nil {
		t.Fatalf("BuildDiverseDirectory: %v", err)
	}
	c1, c2, err := divDir.SelectDiversePair(req)
	if err != nil {
		t.Fatalf("SelectDiversePair diverse: %v", err)
	}
	if c1.Domain.HostCluster == c2.Domain.HostCluster {
		t.Fatalf("diverse pair shares host cluster %q", c1.Domain.HostCluster)
	}

	colDir, err := scenes.BuildColocatedDirectory()
	if err != nil {
		t.Fatalf("BuildColocatedDirectory: %v", err)
	}
	if _, _, err := colDir.SelectDiversePair(req); !errors.Is(err, model.ErrNoDiverseFailureDomain) {
		t.Fatalf("colocated SelectDiversePair error = %v, want ErrNoDiverseFailureDomain", err)
	}
	for _, c := range colDir.List() {
		if err := colDir.SetDisabled(c.Identity.ID, true); err != nil {
			t.Fatalf("SetDisabled: %v", err)
		}
	}
	if _, err := colDir.Select(req); !errors.Is(err, model.ErrModelNotFound) {
		t.Fatalf("disabled colocated Select error = %v, want ErrModelNotFound", err)
	}

	worlds, err := scenes.GenerateUnseenBatch()
	if err != nil {
		t.Fatalf("GenerateUnseenBatch: %v", err)
	}
	summaries, err := scenes.EvaluatePlacements(worlds[:6])
	if err != nil {
		t.Fatalf("EvaluatePlacements: %v", err)
	}
	if len(summaries) != 2 {
		t.Fatalf("expected 2 placement summaries, got %d", len(summaries))
	}

	var divSum, colSum scenes.PlacementSummary
	for _, s := range summaries {
		if !s.RecomputedDigestsValid || s.ModifiedReadingsCount == 0 {
			t.Fatalf("placement %s invalid digest recomputation: %+v", s.Kind, s)
		}
		if s.Kind == scenes.PlacementDiverseCluster {
			divSum = s
		} else {
			colSum = s
		}
	}
	if !divSum.DirectoryDiversityOK || divSum.SurvivingModelsAfterFault != 1 {
		t.Fatalf("unexpected diverse summary: %+v", divSum)
	}
	if colSum.DirectoryDiversityOK || colSum.SurvivingModelsAfterFault != 0 {
		t.Fatalf("unexpected colocated summary: %+v", colSum)
	}
	if divSum.FrozenMeanScore <= colSum.FrozenMeanScore {
		t.Fatalf("expected diverse placement FrozenMeanScore (%.2f) > colocated outage (%.2f)",
			divSum.FrozenMeanScore, colSum.FrozenMeanScore)
	}
}

func TestCounterexamplesVanishOrInvert(t *testing.T) {
	cxs, err := scenes.EvaluateCounterexamples()
	if err != nil {
		t.Fatalf("EvaluateCounterexamples: %v", err)
	}
	if len(cxs) != 4 {
		t.Fatalf("expected 4 counterexamples, got %d", len(cxs))
	}
	for _, cx := range cxs {
		if !cx.Verified {
			t.Fatalf("counterexample %s (%s) failed verification: %+v", cx.ID, cx.ExpectedRelation, cx)
		}
		if cx.ModifiedReadingsDigested == 0 {
			t.Fatalf("counterexample %s expected digest recomputation on modified readings", cx.ID)
		}
	}
}

func TestRunReplicationBoundsAndArtifacts(t *testing.T) {
	rep, err := scenes.RunReplication()
	if err != nil {
		t.Fatalf("RunReplication: %v", err)
	}
	if rep.ExecutionMode != "deterministic-reader" || rep.RunPhase != "pilot" {
		t.Fatalf("unexpected mode/phase: %q / %q", rep.ExecutionMode, rep.RunPhase)
	}
	if rep.FrozenDesignID != "g-DNLC-e05" || rep.FrozenDesignDigest != scenes.FrozenConfirmationDigest {
		t.Fatalf("unexpected frozen design metadata: %q (%s)", rep.FrozenDesignID, rep.FrozenDesignDigest)
	}
	if rep.WorldCount != 24 || rep.FamilyCount != 3 || len(rep.WorldRows) != 24 {
		t.Fatalf("unexpected world/family counts: worlds=%d families=%d rows=%d",
			rep.WorldCount, rep.FamilyCount, len(rep.WorldRows))
	}

	// Verify un-clamped UnsupportedCount passes directly into FailureCluster bounds
	// and rejects clamped/corrupted out-of-range counts fail-closed.
	if !rep.Summary.LogicalCollapse27Verified {
		t.Fatalf("expected 27-condition logical collapse verification to pass")
	}
	expectedTrials := 0
	expectedUnsup := 0
	clusters := make([]stats.FailureCluster, 0, len(rep.WorldRows))
	for _, r := range rep.WorldRows {
		expectedTrials += r.FrozenTrials
		expectedUnsup += r.FrozenUnsupported
		clusters = append(clusters, stats.FailureCluster{
			ClusterID: r.WorldID,
			Stratum:   r.Stratum,
			Trials:    r.FrozenTrials,
			Failures:  r.FrozenUnsupported,
		})
	}
	if rep.FrozenRareFailureBounds.TotalTrials != expectedTrials ||
		rep.FrozenRareFailureBounds.TotalFailures != expectedUnsup {
		t.Fatalf("bounds mismatch: got %d/%d want %d/%d",
			rep.FrozenRareFailureBounds.TotalFailures, rep.FrozenRareFailureBounds.TotalTrials,
			expectedUnsup, expectedTrials)
	}
	recomputed, err := stats.ComputeRareFailureBounds(clusters, stats.DefaultBootstrapAlpha, 5)
	if err != nil {
		t.Fatalf("ComputeRareFailureBounds: %v", err)
	}
	if recomputed.ClusterClopperPearsonUpper != rep.FrozenRareFailureBounds.ClusterClopperPearsonUpper {
		t.Fatalf("recomputed CP upper mismatch: %v != %v", recomputed.ClusterClopperPearsonUpper, rep.FrozenRareFailureBounds.ClusterClopperPearsonUpper)
	}
	if _, err := stats.ComputeRareFailureBounds([]stats.FailureCluster{
		{ClusterID: "bad", Trials: 10, Failures: 11},
	}, 0.05, 1); !errors.Is(err, stats.ErrInvalidBoundInput) {
		t.Fatalf("expected ErrInvalidBoundInput when Failures > Trials, got %v", err)
	}

	tmpDir := t.TempDir()
	if err := scenes.WriteResults(tmpDir, rep); err != nil {
		t.Fatalf("WriteResults: %v", err)
	}
	jsonBytes, err := os.ReadFile(filepath.Join(tmpDir, "scenes_replication.json"))
	if err != nil {
		t.Fatal(err)
	}
	mdBytes, err := os.ReadFile(filepath.Join(tmpDir, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	sumsBytes, err := os.ReadFile(filepath.Join(tmpDir, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}

	for _, body := range []string{string(jsonBytes), string(mdBytes)} {
		if strings.Contains(body, "live-cpu-qwen3") {
			t.Fatalf("artifact unexpectedly mentions unrun live-cpu-qwen3")
		}
		if !strings.Contains(body, "deterministic-reader") || !strings.Contains(body, "pilot") {
			t.Fatalf("artifact missing explicit deterministic-reader/pilot labeling")
		}
	}

	wantSums := fmt.Sprintf("%s  report.md\n%s  scenes_replication.json\n",
		spec.SHA256Hex(mdBytes), spec.SHA256Hex(jsonBytes))
	if string(sumsBytes) != wantSums {
		t.Fatalf("SHA256SUMS mismatch:\ngot:\n%s\nwant:\n%s", string(sumsBytes), wantSums)
	}
}

func TestASTBlindingAndNoMathRand(t *testing.T) {
	fset := token.NewFileSet()
	checkedFiles := 0

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != "." && (d.Name() == "results" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		checkedFiles++
		f, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}

		randAliases := make(map[string]struct{})
		for _, imp := range f.Imports {
			unq, unqErr := strconv.Unquote(imp.Path.Value)
			if unqErr != nil {
				return unqErr
			}
			if unq == "math/rand" {
				t.Fatalf("%s imports forbidden math/rand (use crypto/sha256-keyed math/rand/v2)", path)
			}
			if unq == "github.com/WillBeebe/cogitamus/lab/resilience/sealed" {
				t.Fatalf("%s imports forbidden lab/resilience/sealed package", path)
			}
			if unq == "math/rand/v2" {
				alias := "rand"
				if imp.Name != nil && imp.Name.Name != "" {
					alias = imp.Name.Name
				}
				randAliases[alias] = struct{}{}
			}
		}

		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			if _, isRandPkg := randAliases[ident.Name]; isRandPkg {
				switch sel.Sel.Name {
				case "New", "NewChaCha8", "Rand", "ChaCha8":
				default:
					t.Fatalf("%s calls global rand.%s; must use local *rand.Rand from NewChaCha8", path, sel.Sel.Name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir AST blinding check failed: %v", err)
	}
	if checkedFiles < 4 {
		t.Fatalf("expected >=4 Go files under transfer/scenes, got %d", checkedFiles)
	}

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
	pubType := reflect.TypeFor[scenes.PublicSceneWorld]()
	for i := range pubType.NumField() {
		f := pubType.Field(i)
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		for _, cand := range []string{strings.ToLower(f.Name), strings.ToLower(tag)} {
			for _, bad := range forbidden {
				if strings.Contains(cand, bad) {
					t.Fatalf("PublicSceneWorld field %s (%q) contains forbidden marker %q", f.Name, tag, bad)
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

	auditRep, err := replay.AuditASTAndRandom("../..")
	if err != nil {
		t.Fatalf("replay.AuditASTAndRandom: %v", err)
	}
	if len(auditRep.Violations) > 0 || len(auditRep.GlobalRandFiles) > 0 {
		t.Fatalf("repo AST audit failed: violations=%v globalRand=%v", auditRep.Violations, auditRep.GlobalRandFiles)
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

func extractCanonicalTheObjects(prompt string) []string {
	fields := strings.Fields(strings.ToLower(prompt))
	var out []string
	for i := 0; i < len(fields)-1; i++ {
		if fields[i] != "the" {
			continue
		}
		tok := strings.Trim(fields[i+1], "?,.;:\"'()[]{}")
		if spec.IsValidObject(tok) && !slices.Contains(out, tok) {
			out = append(out, tok)
		}
	}
	return out
}

func solveSceneProbeFromSet(
	viewByID map[string]synth.ViewReading,
	probe synth.PublicProbe,
	supSet []string,
) (string, bool) {
	viewsByTurn := make(map[int][]synth.ViewReading)
	for _, id := range supSet {
		vr, ok := viewByID[id]
		if !ok {
			return "", false
		}
		viewsByTurn[vr.Turn] = append(viewsByTurn[vr.Turn], vr)
	}
	alignHoriz := func(vr synth.ViewReading, raw string) string {
		if raw == spec.Unknown {
			return spec.Unknown
		}
		return fari.AlignHorizontalToMain(fari.CoordinateFrame(vr.CoordinateFrame), raw)
	}
	alignVert := func(vr synth.ViewReading, raw string) string {
		if raw == spec.Unknown {
			return spec.Unknown
		}
		return fari.AlignVerticalToMain(fari.CoordinateFrame(vr.CoordinateFrame), raw)
	}

	switch {
	case strings.Contains(probe.Prompt, "same vertical position"):
		turn := 2
		if strings.Contains(probe.Prompt, "turn 5") {
			turn = 5
		}
		pVert, sVert := spec.Unknown, spec.Unknown
		for _, vr := range viewsByTurn[turn] {
			if v := alignVert(vr, vr.Vertical); v != spec.Unknown {
				pVert = v
			}
			if v := alignVert(vr, vr.SecondaryVertical); v != spec.Unknown {
				sVert = v
			}
		}
		if pVert == spec.Unknown || sVert == spec.Unknown {
			return "", false
		}
		if pVert == sVert {
			return "yes", true
		}
		return "no", true

	case strings.Contains(probe.Prompt, "between turn 1 and turn 3"):
		v1, v3 := viewsByTurn[1], viewsByTurn[3]
		if len(v1) == 0 || len(v3) == 0 {
			return "", false
		}
		if probe.TargetField == spec.FieldAction {
			if v1[0].Action == spec.Unknown || v3[0].Action == spec.Unknown {
				return "", false
			}
			if v1[0].Action != v3[0].Action {
				return "yes", true
			}
			return "no", true
		}
		h1 := alignHoriz(v1[0], v1[0].Horizontal)
		h3 := alignHoriz(v3[0], v3[0].Horizontal)
		if h1 == spec.Unknown || h3 == spec.Unknown {
			return "", false
		}
		if h1 != h3 {
			return "yes", true
		}
		return "no", true

	case strings.Contains(probe.Prompt, "than in turn 1"):
		v1, v6 := viewsByTurn[1], viewsByTurn[6]
		if len(v1) == 0 || len(v6) == 0 {
			return "", false
		}
		if probe.TargetField == spec.FieldVertical {
			p1 := alignVert(v1[0], v1[0].Vertical)
			p6 := alignVert(v6[0], v6[0].Vertical)
			if p1 == spec.Unknown || p6 == spec.Unknown {
				return "", false
			}
			if p1 != p6 {
				return "yes", true
			}
			return "no", true
		}
		h1 := alignHoriz(v1[0], v1[0].Horizontal)
		h6 := alignHoriz(v6[0], v6[0].Horizontal)
		if h1 == spec.Unknown || h6 == spec.Unknown {
			return "", false
		}
		if h1 != h6 {
			return "yes", true
		}
		return "no", true

	default:
		turn := 1
		for _, cand := range []int{1, 2, 3, 4, 5, 6} {
			if strings.Contains(probe.Prompt, fmt.Sprintf("turn %d", cand)) {
				turn = cand
				break
			}
		}
		vrs := viewsByTurn[turn]
		if len(vrs) == 0 {
			return "", false
		}
		objs := extractCanonicalTheObjects(probe.Prompt)
		for _, vr := range vrs {
			useSec := len(objs) > 0 && objs[0] == vr.SecondaryObject
			var val string
			switch probe.TargetField {
			case spec.FieldColor:
				if useSec {
					val = vr.SecondaryColor
				} else {
					val = vr.Color
				}
			case spec.FieldAction:
				if useSec {
					val = vr.SecondaryAction
				} else {
					val = vr.Action
				}
			case spec.FieldHorizontal:
				raw := vr.Horizontal
				if useSec {
					raw = vr.SecondaryHorizontal
				}
				val = alignHoriz(vr, raw)
			case spec.FieldVertical:
				raw := vr.Vertical
				if useSec {
					raw = vr.SecondaryVertical
				}
				val = alignVert(vr, raw)
			}
			if val != "" && val != spec.Unknown {
				return val, true
			}
		}
		return "", false
	}
}
