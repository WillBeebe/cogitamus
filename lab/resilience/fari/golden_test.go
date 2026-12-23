package fari_test

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/fari/wire/compiler"
)

func TestGeneratedFariParity(t *testing.T) {
	rules := []struct {
		name     string
		function string
	}{
		{name: "resolve", function: "ResolveRoute"},
		{name: "noise", function: "NoiseRoute"},
		{name: "abstain", function: "AbstainRoute"},
	}
	for _, rule := range rules {
		t.Run(rule.name, func(t *testing.T) {
			src, err := os.ReadFile(rule.name + ".fari")
			if err != nil {
				t.Fatalf("read %s.fari: %v", rule.name, err)
			}
			want, err := compiler.CompileGoLibrary(src, compiler.GoLibraryOptions{
				Package:  "fari",
				Function: rule.function,
				Route:    "/" + rule.name,
			})
			if err != nil {
				t.Fatalf("CompileGoLibrary(%s.fari): %v", rule.name, err)
			}
			got, err := os.ReadFile(rule.name + "_gen.go")
			if err != nil {
				t.Fatalf("read %s_gen.go: %v", rule.name, err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("compiled %s_gen.go does not match %s.fari; run go generate ./lab/resilience/fari", rule.name, rule.name)
			}
		})
	}
}

func TestVocabulariesAndDepth8Session(t *testing.T) {
	if fari.Depth != 8 {
		t.Fatalf("Depth = %d, want 8", fari.Depth)
	}
	if fari.Unknown != "unknown" || fari.UnknownIndex != 0 {
		t.Fatalf("unexpected Unknown=%q UnknownIndex=%d", fari.Unknown, fari.UnknownIndex)
	}

	// Verify closed vocabularies match spec with "unknown" at index 0 and uint8 bounds.
	checks := []struct {
		name string
		got  []string
		want []string
	}{
		{"objects", fari.Objects(), spec.Objects()},
		{"colors", fari.Colors(), spec.Colors()},
		{"positions", fari.Positions(), spec.Positions()},
		{"horizontals", fari.Horizontals(), spec.Horizontals()},
		{"verticals", fari.Verticals(), spec.Verticals()},
		{"actions", fari.Actions(), spec.Actions()},
		{"booleans", fari.Booleans(), spec.Booleans()},
	}
	for _, tc := range checks {
		if len(tc.got) == 0 || tc.got[0] != fari.Unknown {
			t.Fatalf("%s[0] = %v, want %q", tc.name, tc.got, fari.Unknown)
		}
		if len(tc.got) > 256 {
			t.Fatalf("%s length %d exceeds uint8 bound", tc.name, len(tc.got))
		}
		if !slices.Equal(tc.got, tc.want) {
			t.Fatalf("%s mismatch vs spec", tc.name)
		}
		// Defensive copy check.
		tc.got[0] = "tampered"
		if fari.SceneVocabulary()[strings.TrimSuffix(tc.name, "s")][0] != fari.Unknown {
			// SceneVocabulary keys use singular names; check directly below.
			t.Fatalf("%s leaked mutable slice", tc.name)
		}
	}
	for k, vals := range fari.SceneVocabulary() {
		if vals[0] != fari.Unknown || !slices.Equal(vals, spec.SceneVocabulary()[k]) {
			t.Fatalf("SceneVocabulary[%q] mismatch vs spec", k)
		}
	}

	// Verify ControlID D/N/L/C.
	ctrls := fari.Controls()
	if !slices.Equal(ctrls, []fari.ControlID{fari.ControlD, fari.ControlN, fari.ControlL, fari.ControlC}) {
		t.Fatalf("Controls() = %v", ctrls)
	}
	for _, c := range ctrls {
		if !c.Valid() || !c.SwitchRole().Valid() || !c.SlotID().Valid() {
			t.Fatalf("invalid ControlID %q", c)
		}
		gotC, ok := fari.ControlFromSwitchRole(c.SwitchRole())
		if !ok || gotC != c {
			t.Fatalf("ControlFromSwitchRole(%q) = (%q, %v)", c.SwitchRole(), gotC, ok)
		}
	}
	if fari.ControlID("X").Valid() {
		t.Fatal("invalid ControlID X reported valid")
	}

	// Verify frames and coordinate reflection.
	frames := fari.Frames()
	if len(frames) == 0 || frames[0] != fari.Unknown {
		t.Fatalf("Frames() must start with %q, got %v", fari.Unknown, frames)
	}
	if got := fari.AlignHorizontalToMain(fari.FrameMirroredHorizontal, "left"); got != "right" {
		t.Fatalf("AlignHorizontalToMain(mirrored_horizontal, left) = %q, want right", got)
	}
	if got := fari.AlignHorizontalToMain(fari.FrameMirroredHorizontal, "right"); got != "left" {
		t.Fatalf("AlignHorizontalToMain(mirrored_horizontal, right) = %q, want left", got)
	}
	if got := fari.AlignHorizontalToMain(fari.FrameMirroredHorizontal, "center"); got != "center" {
		t.Fatalf("AlignHorizontalToMain(mirrored_horizontal, center) = %q, want center", got)
	}
	if got := fari.AlignVerticalToMain(fari.FrameRotated180, "top"); got != "bottom" {
		t.Fatalf("AlignVerticalToMain(rotated_180, top) = %q, want bottom", got)
	}
	if fari.IsFrameCompatibleWithMain(fari.FrameMirroredHorizontal, spec.FieldHorizontal) {
		t.Fatal("mirrored_horizontal must not be directly compatible on FieldHorizontal")
	}
	if !fari.IsFrameCompatibleWithMain(fari.FrameMirroredHorizontal, spec.FieldVertical) {
		t.Fatal("mirrored_horizontal should remain compatible on FieldVertical")
	}

	// Verify Reason* and Abstain* closed vocabularies start with unknown at index 0.
	if reasons := fari.Reasons(); len(reasons) != 19 || reasons[0] != fari.Unknown {
		t.Fatalf("unexpected Reasons(): len=%d first=%q", len(reasons), reasons[0])
	}
	for _, r := range fari.ChallengeReasons() {
		if !r.Valid() || !fari.IsValidReason(string(r)) || fari.DecodeReason(fari.EncodeReason(string(r))) != string(r) {
			t.Fatalf("reason round-trip failed for %q", r)
		}
	}
	if abstains := fari.Abstentions(); len(abstains) != 10 || abstains[0] != fari.Unknown {
		t.Fatalf("unexpected Abstentions(): len=%d first=%q", len(abstains), abstains[0])
	}
	for _, a := range fari.AbstentionReasons() {
		if !a.Valid() || !fari.IsValidAbstention(string(a)) || fari.DecodeAbstention(fari.EncodeAbstention(string(a))) != string(a) {
			t.Fatalf("abstention round-trip failed for %q", a)
		}
	}

	// Verify Depth=8 ring advances on abstentions, finds latest match, and evicts oldest.
	var s fari.Session
	s.Remember(fari.SceneEstimate{Object: "cup", Color: "red", Horizontal: "left", Vertical: "bottom", Action: "still"})
	// Advance time with an all-unknown abstention so slot 0 is empty and cup shifts to offset 1.
	s.Remember(fari.SceneEstimate{Object: "unicorn", Color: "unknown", Horizontal: "invalid", Vertical: "", Action: ""})
	if got, ok := s.Recall(0); ok || got.Object != fari.Unknown {
		t.Fatalf("Recall(0) after unknown abstention = (%+v, %v), want unknown/false", got, ok)
	}
	if got, ok := s.Recall(1); !ok || got.Object != "cup" || got.Color != "red" {
		t.Fatalf("Recall(1) = (%+v, %v), want cup/red", got, ok)
	}
	for range fari.Depth {
		s.Remember(fari.SceneEstimate{Object: "book", Color: "blue", Horizontal: "center", Vertical: "top", Action: "still"})
	}
	if _, ok := s.Find("cup"); ok {
		t.Fatal("cup should have been evicted after Depth=8 pushes")
	}
	if got, ok := s.Find("book"); !ok || got.Color != "blue" {
		t.Fatalf("Find(book) = (%+v, %v)", got, ok)
	}
	if _, ok := s.Find(fari.Unknown); ok {
		t.Fatal("Find(unknown) must return false")
	}
	s.Clear()
	if _, ok := s.Recall(0); ok {
		t.Fatal("Recall(0) after Clear must return false")
	}
}

func TestFariDecisionRules(t *testing.T) {
	// 1. resolve.fari cases.
	resolveCases := []struct {
		name string
		in   fari.ResolveRouteInput
		want fari.ResolveOutcome
	}{
		{
			name: "invalid_lineage",
			in:   fari.ResolveRouteInput{ValidLineage: false, DistinctRoots: 1, PrimaryKnown: true},
			want: fari.ResolveUnknown,
		},
		{
			name: "zero_distinct_roots",
			in:   fari.ResolveRouteInput{ValidLineage: true, DistinctRoots: 0, PrimaryKnown: true},
			want: fari.ResolveUnknown,
		},
		{
			name: "evidenced_repair_resolved",
			in:   fari.ResolveRouteInput{ValidLineage: true, DistinctRoots: 2, PrimaryKnown: false, AltKnown: true, EvidencedRepair: true, ConflictResolved: true},
			want: fari.ResolveRepaired,
		},
		{
			name: "primary_only",
			in:   fari.ResolveRouteInput{ValidLineage: true, DistinctRoots: 1, PrimaryKnown: true},
			want: fari.ResolvePrimary,
		},
		{
			name: "primary_alt_agree",
			in:   fari.ResolveRouteInput{ValidLineage: true, DistinctRoots: 2, PrimaryKnown: true, AltKnown: true, Agrees: true},
			want: fari.ResolvePrimary,
		},
		{
			name: "missing_primary_compatible_alt",
			in:   fari.ResolveRouteInput{ValidLineage: true, DistinctRoots: 1, PrimaryKnown: false, AltKnown: true, AltCompatible: true},
			want: fari.ResolveAlternate,
		},
		{
			name: "missing_primary_mirrored_alt_without_repair",
			in:   fari.ResolveRouteInput{ValidLineage: true, DistinctRoots: 1, PrimaryKnown: false, AltKnown: true, AltCompatible: false},
			want: fari.ResolveUnknown,
		},
		{
			name: "unresolved_peer_contradiction",
			in:   fari.ResolveRouteInput{ValidLineage: true, DistinctRoots: 2, PrimaryKnown: true, AltKnown: true, Agrees: false},
			want: fari.ResolveUnknown,
		},
	}
	for _, tc := range resolveCases {
		if got := fari.Resolve(tc.in); got != tc.want {
			t.Fatalf("Resolve(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}

	// 2. noise.fari cases (ABA flicker vs ABB sustained change vs AAA stable vs ABC disputed).
	noiseCases := []struct {
		name string
		in   fari.NoiseRouteInput
		want fari.NoiseVerdict
	}{
		{
			name: "aba_flicker_repair",
			in:   fari.NoiseRouteInput{SameSubject: true, WindowSpan: 2, MaxSpan: 2, PrevKnown: true, CurrKnown: true, NextKnown: true, PrevEqCurr: false, PrevEqNext: true, CurrEqNext: false},
			want: fari.NoiseFlickerRepair,
		},
		{
			name: "abb_sustained_change",
			in:   fari.NoiseRouteInput{SameSubject: true, WindowSpan: 2, MaxSpan: 2, PrevKnown: true, CurrKnown: true, NextKnown: true, PrevEqCurr: false, PrevEqNext: false, CurrEqNext: true},
			want: fari.NoiseSustainedChange,
		},
		{
			name: "aaa_stable",
			in:   fari.NoiseRouteInput{SameSubject: true, WindowSpan: 2, MaxSpan: 2, PrevKnown: true, CurrKnown: true, NextKnown: true, PrevEqCurr: true, PrevEqNext: true, CurrEqNext: true},
			want: fari.NoiseStable,
		},
		{
			name: "abc_disputed",
			in:   fari.NoiseRouteInput{SameSubject: true, WindowSpan: 2, MaxSpan: 2, PrevKnown: true, CurrKnown: true, NextKnown: true, PrevEqCurr: false, PrevEqNext: false, CurrEqNext: false},
			want: fari.NoiseDisputed,
		},
		{
			name: "window_span_exceeds_max",
			in:   fari.NoiseRouteInput{SameSubject: true, WindowSpan: 3, MaxSpan: 2, PrevKnown: true, CurrKnown: true, NextKnown: true, PrevEqNext: true},
			want: fari.NoiseUnreliableWindow,
		},
		{
			name: "different_subject",
			in:   fari.NoiseRouteInput{SameSubject: false, WindowSpan: 2, MaxSpan: 2, PrevKnown: true, CurrKnown: true, NextKnown: true, PrevEqNext: true},
			want: fari.NoiseUnreliableWindow,
		},
	}
	for _, tc := range noiseCases {
		if got := fari.ClassifyNoise(tc.in); got != tc.want {
			t.Fatalf("ClassifyNoise(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}

	// 3. abstain.fari cases (all 9 AbstentionReasons + "answer").
	base := fari.AbstainRouteInput{InScope: true, Observed: true, SupportCount: 2, Sufficient: true}
	if got := fari.DecideAbstain(base); got != "" {
		t.Fatalf("DecideAbstain(valid) = %q, want empty", got)
	}
	abstainCases := []struct {
		name   string
		mutate func(*fari.AbstainRouteInput)
		want   spec.AbstentionReason
	}{
		{"unauthorized", func(in *fari.AbstainRouteInput) { in.InScope = false }, fari.AbstainUnauthorizedScope},
		{"timeout", func(in *fari.AbstainRouteInput) { in.TimedOut = true }, fari.AbstainTimeout},
		{"unavailable", func(in *fari.AbstainRouteInput) { in.Unavailable = true }, fari.AbstainUnavailable},
		{"malformed", func(in *fari.AbstainRouteInput) { in.Malformed = true }, fari.AbstainMalformed},
		{"not_observed", func(in *fari.AbstainRouteInput) { in.Observed = false }, fari.AbstainNotObserved},
		{"missing_source", func(in *fari.AbstainRouteInput) { in.SupportCount = 0 }, fari.AbstainMissingSource},
		{"stale", func(in *fari.AbstainRouteInput) { in.Stale = true }, fari.AbstainStaleEvidence},
		{"conflicting", func(in *fari.AbstainRouteInput) { in.Conflicting = true }, fari.AbstainConflictingEvidence},
		{"insufficient", func(in *fari.AbstainRouteInput) { in.Sufficient = false }, fari.AbstainInsufficientEvidence},
	}
	for _, tc := range abstainCases {
		in := base
		tc.mutate(&in)
		if got := fari.DecideAbstain(in); got != tc.want {
			t.Fatalf("DecideAbstain(%s) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMovingCupGoldenEpisode(t *testing.T) {
	fixPath := filepath.Join("testdata", "moving_cup_golden.json")
	fix, err := fari.LoadGoldenFixture(fixPath)
	if err != nil {
		t.Fatalf("LoadGoldenFixture(%s): %v", fixPath, err)
	}

	// Verify PolicyVersions digests match the checked-in .fari sources.
	wantDigests := make(map[string]string, 3)
	for _, name := range []string{"resolve", "noise", "abstain"} {
		raw, err := os.ReadFile(name + ".fari")
		if err != nil {
			t.Fatalf("read %s.fari: %v", name, err)
		}
		wantDigests["fari-"+name+"-v2"] = spec.SHA256Hex(raw)
	}
	for _, pv := range fix.Episode.Plan.PolicyVersions {
		want, ok := wantDigests[pv.Name]
		if !ok {
			t.Fatalf("unexpected policy pin %q", pv.Name)
		}
		if pv.Digest != want {
			t.Fatalf("policy pin %q digest %s != %s", pv.Name, pv.Digest, want)
		}
	}

	// Run worker-side controls with zero access to Rubric.
	report, err := fari.EvaluateEpisodeControls(fix.Episode)
	if err != nil {
		t.Fatalf("EvaluateEpisodeControls: %v", err)
	}
	if len(report.Turns) != 6 {
		t.Fatalf("expected 6 turns, got %d", len(report.Turns))
	}

	// Check Turn 2: missing estimate + duplicate-root dedup + reflection correction.
	t2 := report.Turns[1]
	if !t2.MissingPrimaryAxis || !t2.DuplicateFiltered || !t2.ReflectedFromAlt {
		t.Fatalf("Turn 2 flags mismatch: %+v", t2)
	}
	if t2.Resolved.Horizontal != "right" || t2.DistinctRoots != 2 {
		t.Fatalf("Turn 2 resolution mismatch: horizontal=%q roots=%d", t2.Resolved.Horizontal, t2.DistinctRoots)
	}
	rootsDup, err := spec.DerivedRoots(fix.Episode.Observations, "obs-t2-main", "obs-t2-dup")
	if err != nil || !slices.Equal(rootsDup, []string{"root-cam-main"}) {
		t.Fatalf("DerivedRoots(obs-t2-main, obs-t2-dup) = (%v, %v), want [root-cam-main]", rootsDup, err)
	}
	if slices.Contains(t2.Resolved.SourceRefs, "obs-t2-dup") {
		t.Fatalf("Turn 2 resolved SourceRefs must deduplicate obs-t2-dup: %v", t2.Resolved.SourceRefs)
	}

	// Check Turn 4: ABA flicker repair (right -> center -> right).
	t4 := report.Turns[3]
	if t4.TemporalVerdict != fari.NoiseFlickerRepair || !t4.FlickerRepaired || t4.Resolved.Horizontal != "right" {
		t.Fatalf("Turn 4 ABA flicker repair mismatch: %+v", t4)
	}

	// Check Turn 5: unresolved color conflict preserved as unknown; horizontal stays right.
	t5 := report.Turns[4]
	if t5.Resolved.Color != fari.Unknown || t5.Resolved.Horizontal != "right" {
		t.Fatalf("Turn 5 resolution mismatch: color=%q horiz=%q", t5.Resolved.Color, t5.Resolved.Horizontal)
	}

	// Check Turn 6: vertical + action transition.
	t6 := report.Turns[5]
	if t6.Resolved.Horizontal != "left" || t6.Resolved.Vertical != "top" || t6.Resolved.Action != "raised" {
		t.Fatalf("Turn 6 resolution mismatch: %+v", t6.Resolved)
	}

	// Check Depth=8 sliding ring contains all 6 turns in reverse chronological order.
	if mem0, ok := report.Memory.Recall(0); !ok || mem0.Vertical != "top" || mem0.Horizontal != "left" {
		t.Fatalf("Memory.Recall(0) = (%+v, %v), want Turn 6 top-left", mem0, ok)
	}
	if mem5, ok := report.Memory.Recall(5); !ok || mem5.Horizontal != "left" || mem5.Vertical != "bottom" || mem5.Action != "still" {
		t.Fatalf("Memory.Recall(5) = (%+v, %v), want Turn 1", mem5, ok)
	}
	if _, ok := report.Memory.Recall(6); ok {
		t.Fatal("Memory.Recall(6) must be empty after 6 turns")
	}

	// Full golden verification: checks useful=3/5, late-answer penalty, and all digests.
	scorecard, err := fari.VerifyGoldenFixture(fix)
	if err != nil {
		t.Fatalf("VerifyGoldenFixture: %v", err)
	}
	if scorecard.UsefulCount != 3 || scorecard.TotalCount != 5 {
		t.Fatalf("useful score = %d/%d, want 3/5", scorecard.UsefulCount, scorecard.TotalCount)
	}
	if scorecard.ProbeScores[3].FailureCategory != spec.FailureLateAnswer || !scorecard.ProbeScores[3].Correct || scorecard.ProbeScores[3].OnTime || scorecard.ProbeScores[3].Useful {
		t.Fatalf("probe 4 late-answer penalty mismatch: %+v", scorecard.ProbeScores[3])
	}
	if !scorecard.ProbeScores[4].Abstained || scorecard.ProbeScores[4].Useful {
		t.Fatalf("probe 5 abstention mismatch: %+v", scorecard.ProbeScores[4])
	}

	// Negative tests: tampering late answer, duplicate citation, or control mask fails verification.
	t.Run("rejects_duplicate_citation_without_alt", func(t *testing.T) {
		badFix := fix
		badAnswers := slices.Clone(fix.Episode.Answers)
		badAnswers[0].AuthorizedEvidenceIDs = []string{"obs-t2-main", "obs-t2-dup"}
		badAnswers[0].Citations = []string{"obs-t2-main", "obs-t2-dup"}
		badFix.Episode.Answers = badAnswers
		if _, err := fari.VerifyGoldenFixture(badFix); err == nil {
			t.Fatal("expected duplicate-root citation to fail golden verification")
		}
	})

	t.Run("disabling_reflection_control_breaks_turn2_repair", func(t *testing.T) {
		noC := fix
		noC.Episode.Plan.ControlMask.ThreeSixty = false
		noC.Episode.Challenges = slices.Clone(fix.Episode.Challenges)
		noC.Episode.Plan.ChallengeEdges = nil
		noC.Episode.Plan.ReviewMode = spec.ReviewPrivate
		if _, err := fari.EvaluateEpisodeControls(noC.Episode); err == nil {
			// Challenge chal-t2-c-mirror-repair uses disabled C, so validation rejects it.
			t.Fatal("expected disabled ControlC with active C challenge to be rejected")
		}
	})

	t.Run("rejects_unknown_json_fields", func(t *testing.T) {
		raw, err := os.ReadFile(fixPath)
		if err != nil {
			t.Fatal(err)
		}
		smuggled := bytes.Replace(raw, []byte(`"turn": 1,`), []byte(`"turn": 1, "secret_answer_key": "left",`), 1)
		if _, err := fari.DecodeGoldenFixture(smuggled); err == nil {
			t.Fatal("expected unknown field in fixture JSON to be rejected")
		}
	})
}

func TestWorkerFacingIsolationAndASTBlinding(t *testing.T) {
	// 1. AST blinding check: zero files in lab/resilience/fari may import sealed or eval.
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
		}
	}
	if goFiles == 0 {
		t.Fatal("expected Go files in lab/resilience/fari")
	}

	// 2. Worker-facing struct field isolation check: zero sealed/truth/fault/grant fields.
	forbidden := []string{
		"expected", "truth", "ground_truth", "answer_key", "sealed_key",
		"hidden_cause", "common_cause", "fault", "corrupt", "offline",
		"grant", "permission", "capability", "lease", "authorize",
		"origin_count", "independent_origin", "root_count", "independent_count",
	}
	workerTypes := []reflect.Type{
		reflect.TypeFor[fari.PublicProbe](),
		reflect.TypeFor[fari.TurnControlResult](),
		reflect.TypeFor[fari.ProbeControlResult](),
		reflect.TypeFor[fari.EpisodeControlReport](),
		reflect.TypeFor[fari.ResolveRouteInput](),
		reflect.TypeFor[fari.NoiseRouteInput](),
		reflect.TypeFor[fari.AbstainRouteInput](),
		reflect.TypeFor[fari.SceneEstimate](),
		reflect.TypeFor[fari.Session](),
	}
	for _, rt := range workerTypes {
		assertNoForbiddenTags(t, rt, forbidden)
	}
	// Verify embedded spec contracts enforce their own isolation boundaries.
	assertNoForbiddenTags(t, reflect.TypeFor[spec.Challenge](), []string{
		"grant", "permission", "capability", "lease", "authorize",
		"origin_count", "independent_origin", "root_count", "independent_count",
	})
	assertNoForbiddenTags(t, reflect.TypeFor[spec.ViewAnswer](), []string{
		"worker", "actor", "slot", "model", "provider",
		"expected", "truth", "ground_truth", "answer_key",
		"fault", "noise", "corrupt", "offline", "hidden_cause",
	})
	assertNoForbiddenTags(t, reflect.TypeFor[spec.Observation](), []string{
		"hidden_cause", "common_cause", "fault_truth", "answer_key", "ground_truth",
	})
	assertNoForbiddenTags(t, reflect.TypeFor[spec.Estimate](), []string{
		"worker", "model", "provider", "explanation", "transcript", "prompt", "answer_key", "fault",
	})
	assertNoForbiddenTags(t, reflect.TypeFor[spec.RunPlan](), []string{
		"expected_value", "answer_key", "fault_truth", "hidden_causes", "corrupted_observations",
	})
	epType := reflect.TypeFor[fari.WorkerEpisode]()
	for i := range epType.NumField() {
		f := epType.Field(i)
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		for _, cand := range []string{strings.ToLower(f.Name), strings.ToLower(tag)} {
			for _, bad := range forbidden {
				if strings.Contains(cand, bad) {
					t.Fatalf("WorkerEpisode field %s (%q) contains forbidden marker %q", f.Name, tag, bad)
				}
			}
		}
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
