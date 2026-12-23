package spec_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func TestSceneVocabulary(t *testing.T) {
	vocab := spec.SceneVocabulary()
	wantKeys := []string{"object", "color", "horizontal", "vertical", "position", "action", "boolean"}
	if len(vocab) != len(wantKeys) {
		t.Fatalf("unexpected vocab count %d", len(vocab))
	}
	for _, k := range wantKeys {
		vals, ok := vocab[k]
		if !ok || len(vals) == 0 || vals[0] != spec.Unknown {
			t.Fatalf("vocab %q missing or does not start with %q: %v", k, spec.Unknown, vals)
		}
		if len(vals) > 256 {
			t.Fatalf("vocab %q exceeds uint8 index bound: %d", k, len(vals))
		}
		// Mutate returned slice and confirm package state is unaffected.
		vals[0] = "tampered"
		if spec.SceneVocabulary()[k][0] != spec.Unknown {
			t.Fatalf("vocab %q leaked mutable backing slice", k)
		}
	}

	if !spec.IsValidObject("mug") || !spec.IsValidObject(spec.Unknown) || spec.IsValidObject("unicorn") || spec.IsValidObject("") {
		t.Fatal("IsValidObject check failed")
	}
	if !spec.IsValidColor("teal") || spec.IsValidColor("chartreuse") {
		t.Fatal("IsValidColor check failed")
	}
	if !spec.IsValidHorizontal("left") || spec.IsValidHorizontal("bottom") {
		t.Fatal("IsValidHorizontal check failed")
	}
	if !spec.IsValidVertical("bottom") || spec.IsValidVertical("left") {
		t.Fatal("IsValidVertical check failed")
	}
	if !spec.IsValidPosition("bottom") || !spec.IsValidPosition("left") || spec.IsValidPosition("diagonal") {
		t.Fatal("IsValidPosition check failed")
	}
	if !spec.IsValidAction("moving") || spec.IsValidAction("jumping") {
		t.Fatal("IsValidAction check failed")
	}
	if !spec.IsValidBoolean("yes") || !spec.IsValidBoolean("no") || spec.IsValidBoolean("maybe") {
		t.Fatal("IsValidBoolean check failed")
	}
	if !spec.IsValidAnswer("yes") || !spec.IsValidAnswer("blue") || !spec.IsValidAnswer("cup") || !spec.IsValidAnswer("unknown") || spec.IsValidAnswer("freeform sentence") {
		t.Fatal("IsValidAnswer check failed")
	}

	for _, tc := range []struct {
		in   string
		h, v string
		err  bool
	}{
		{"", spec.Unknown, spec.Unknown, false},
		{spec.Unknown, spec.Unknown, spec.Unknown, false},
		{"left", "left", spec.Unknown, false},
		{"right", "right", spec.Unknown, false},
		{"center", "center", spec.Unknown, false},
		{"top", spec.Unknown, "top", false},
		{"bottom", spec.Unknown, "bottom", false},
		{"invalid", "", "", true},
	} {
		h, v, err := spec.SplitPosition(tc.in)
		if (err != nil) != tc.err || (!tc.err && (h != tc.h || v != tc.v)) {
			t.Fatalf("SplitPosition(%q) = (%q,%q,%v), want (%q,%q,err=%v)", tc.in, h, v, err, tc.h, tc.v, tc.err)
		}
	}
}

func TestManifestAndHistoricalPin(t *testing.T) {
	if err := spec.VerifyEmbeddedManifest(); err != nil {
		t.Fatalf("VerifyEmbeddedManifest: %v", err)
	}
	m := spec.DefaultManifest()
	if err := spec.VerifyManifest(m); err != nil {
		t.Fatalf("VerifyManifest(DefaultManifest): %v", err)
	}
	if m.ContractVersion != "resilience-v1" {
		t.Fatalf("unexpected contract version %q", m.ContractVersion)
	}
	if m.Historical.ManifestSHA256 != spec.HistoricalManifestSHA256 {
		t.Fatalf("unexpected historical sha256 %q", m.Historical.ManifestSHA256)
	}

	// Verify actual checked-in manifests at repo root.
	repoRoot := filepath.Join("..", "..", "..")
	if err := spec.VerifyRepoManifests(repoRoot); err != nil {
		t.Fatalf("VerifyRepoManifests(%q): %v", repoRoot, err)
	}

	// Check historical MANIFEST.json bytes directly.
	histBytes, err := os.ReadFile(filepath.Join(repoRoot, spec.HistoricalManifestPath))
	if err != nil {
		t.Fatalf("read historical manifest: %v", err)
	}
	if err := spec.VerifyHistoricalManifestBytes(histBytes); err != nil {
		t.Fatalf("VerifyHistoricalManifestBytes: %v", err)
	}
	tamperedHist := append(bytes.Clone(histBytes), ' ')
	if err := spec.VerifyHistoricalManifestBytes(tamperedHist); !errors.Is(err, spec.ErrManifestMismatch) {
		t.Fatalf("expected ErrManifestMismatch for tampered historical bytes, got %v", err)
	}

	// VerifyManifest rejects contract version, budget, and SHA-256 tampering.
	badVersion := m
	badVersion.ContractVersion = "resilience-v2"
	if err := spec.VerifyManifest(badVersion); !errors.Is(err, spec.ErrManifestMismatch) {
		t.Fatalf("expected ErrManifestMismatch on version change, got %v", err)
	}

	badBudget := m
	badBudget.Budgets.MaxCalls = 999
	if err := spec.VerifyManifest(badBudget); !errors.Is(err, spec.ErrManifestMismatch) {
		t.Fatalf("expected ErrManifestMismatch on budget change, got %v", err)
	}

	badHistSHA := m
	badHistSHA.Historical.ManifestSHA256 = strings.Repeat("0", 64)
	if err := spec.VerifyManifest(badHistSHA); !errors.Is(err, spec.ErrManifestMismatch) {
		t.Fatalf("expected ErrManifestMismatch on historical digest change, got %v", err)
	}

	badBoundary := m
	badBoundary.VerificationBoundary.ViewAnswerNoAnswerKey = false
	if err := spec.VerifyManifest(badBoundary); !errors.Is(err, spec.ErrManifestMismatch) {
		t.Fatalf("expected ErrManifestMismatch on boundary weakening, got %v", err)
	}

	// VerifyRepoManifests bounds file reads with io.LimitReader and rejects oversized manifests.
	tmpRoot := t.TempDir()
	specDir := filepath.Join(tmpRoot, filepath.Dir(spec.SpecManifestRelPath))
	histDir := filepath.Join(tmpRoot, filepath.Dir(spec.HistoricalManifestPath))
	if err := os.MkdirAll(specDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(histDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oversizedSpec := bytes.Repeat([]byte(" "), spec.MaxContractBytes+1)
	if err := os.WriteFile(filepath.Join(tmpRoot, spec.SpecManifestRelPath), oversizedSpec, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := spec.VerifyRepoManifests(tmpRoot); !errors.Is(err, spec.ErrManifestMismatch) || !errors.Is(err, spec.ErrBudgetExceeded) {
		t.Fatalf("expected ErrManifestMismatch + ErrBudgetExceeded on oversized spec manifest, got %v", err)
	}

	specBytes, err := os.ReadFile(filepath.Join(repoRoot, spec.SpecManifestRelPath))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpRoot, spec.SpecManifestRelPath), specBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	oversizedHist := bytes.Repeat([]byte(" "), 256*1024+1)
	if err := os.WriteFile(filepath.Join(tmpRoot, spec.HistoricalManifestPath), oversizedHist, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := spec.VerifyRepoManifests(tmpRoot); !errors.Is(err, spec.ErrManifestMismatch) || !errors.Is(err, spec.ErrBudgetExceeded) {
		t.Fatalf("expected ErrManifestMismatch + ErrBudgetExceeded on oversized historical manifest, got %v", err)
	}
	if err := spec.VerifyHistoricalManifestBytes(oversizedHist); !errors.Is(err, spec.ErrManifestMismatch) || !errors.Is(err, spec.ErrBudgetExceeded) {
		t.Fatalf("expected ErrManifestMismatch + ErrBudgetExceeded in VerifyHistoricalManifestBytes, got %v", err)
	}

	// VerifyRepoManifests rejects empty root and symlinked manifest files via os.OpenRoot + Lstat.
	if err := spec.VerifyRepoManifests(""); !errors.Is(err, spec.ErrInvalidInputPath) {
		t.Fatalf("expected ErrInvalidInputPath for empty repoRoot, got %v", err)
	}
	symRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(symRoot, filepath.Dir(spec.SpecManifestRelPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(symRoot, filepath.Dir(spec.HistoricalManifestPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	targetSpec := filepath.Join(symRoot, "real-manifest.json")
	if err := os.WriteFile(targetSpec, specBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	symSpecPath := filepath.Join(symRoot, spec.SpecManifestRelPath)
	if err := os.Symlink(targetSpec, symSpecPath); err != nil {
		t.Fatal(err)
	}
	if err := spec.VerifyRepoManifests(symRoot); !errors.Is(err, spec.ErrManifestMismatch) {
		t.Fatalf("expected ErrManifestMismatch for symlinked spec manifest, got %v", err)
	}
	if err := os.Remove(symSpecPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(symSpecPath, specBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	targetHist := filepath.Join(symRoot, "real-historical.json")
	if err := os.WriteFile(targetHist, histBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(targetHist, filepath.Join(symRoot, spec.HistoricalManifestPath)); err != nil {
		t.Fatal(err)
	}
	if err := spec.VerifyRepoManifests(symRoot); !errors.Is(err, spec.ErrManifestMismatch) {
		t.Fatalf("expected ErrManifestMismatch for symlinked historical manifest, got %v", err)
	}
}

func TestDerivedRootsAndObservationIsolation(t *testing.T) {
	ep := spec.ReferenceSampleEpisode()
	obs := ep.Observations

	// Deduplication: obs-t2-dup inherits root-cam-main from obs-t2-main.
	roots, err := spec.DerivedRoots(obs, "obs-t2-main", "obs-t2-dup")
	if err != nil {
		t.Fatalf("DerivedRoots deduplication failed: %v", err)
	}
	if !reflect.DeepEqual(roots, []string{"root-cam-main"}) {
		t.Fatalf("expected deduplicated [root-cam-main], got %v", roots)
	}

	// Independent roots return sorted union.
	roots, err = spec.DerivedRoots(obs, "obs-t2-dup", "obs-t2-alt")
	if err != nil {
		t.Fatalf("DerivedRoots union failed: %v", err)
	}
	if !reflect.DeepEqual(roots, []string{"root-cam-alt", "root-cam-main"}) {
		t.Fatalf("expected [root-cam-alt root-cam-main], got %v", roots)
	}

	// Empty references fail.
	if _, err := spec.DerivedRoots(obs); !errors.Is(err, spec.ErrMissingRoot) {
		t.Fatalf("expected ErrMissingRoot for empty refs, got %v", err)
	}

	// Missing observation reference fails.
	if _, err := spec.DerivedRoots(obs, "obs-does-not-exist"); !errors.Is(err, spec.ErrMissingRoot) {
		t.Fatalf("expected ErrMissingRoot for missing ref, got %v", err)
	}

	// Missing parent fails.
	missingParent := obs[0]
	missingParent.ID = "obs-orphan"
	missingParent.ParentIDs = []string{"missing-parent"}
	if _, err := spec.DerivedRoots(append(obs, missingParent), "obs-orphan"); !errors.Is(err, spec.ErrMissingRoot) {
		t.Fatalf("expected ErrMissingRoot for missing parent, got %v", err)
	}

	// Empty source_root fails.
	emptyRoot := obs[0]
	emptyRoot.ID = "obs-empty-root"
	emptyRoot.SourceRoot = ""
	if _, err := spec.DerivedRoots(append(obs, emptyRoot), "obs-empty-root"); !errors.Is(err, spec.ErrMissingRoot) {
		t.Fatalf("expected ErrMissingRoot for empty source_root, got %v", err)
	}

	// Forged root on child observation fails with ErrRootMismatch.
	forgedChild := obs[3]
	forgedChild.ID = "obs-forged-child"
	forgedChild.SourceRoot = "root-cam-forged"
	forgedChild.ParentIDs = []string{"obs-t2-main"}
	if _, err := spec.DerivedRoots(append(obs, forgedChild), "obs-forged-child"); !errors.Is(err, spec.ErrRootMismatch) {
		t.Fatalf("expected ErrRootMismatch for forged child root, got %v", err)
	}

	// Self-cycle fails with ErrLineageCycle.
	selfCycle := obs[0]
	selfCycle.ID = "obs-self-cycle"
	selfCycle.ParentIDs = []string{"obs-self-cycle"}
	if err := selfCycle.Validate(); !errors.Is(err, spec.ErrLineageCycle) {
		t.Fatalf("expected ErrLineageCycle on self.Validate(), got %v", err)
	}
	if _, err := spec.DerivedRoots([]spec.Observation{selfCycle}, "obs-self-cycle"); !errors.Is(err, spec.ErrLineageCycle) {
		t.Fatalf("expected ErrLineageCycle on self cycle, got %v", err)
	}

	// Multi-hop cycle fails with ErrLineageCycle.
	cycA := obs[0]
	cycA.ID = "obs-cyc-a"
	cycA.ParentIDs = []string{"obs-cyc-b"}
	cycB := obs[0]
	cycB.ID = "obs-cyc-b"
	cycB.ParentIDs = []string{"obs-cyc-a"}
	if _, err := spec.DerivedRoots([]spec.Observation{cycA, cycB}, "obs-cyc-a"); !errors.Is(err, spec.ErrLineageCycle) {
		t.Fatalf("expected ErrLineageCycle on 2-node cycle, got %v", err)
	}

	// Diamond DAG shares ancestor without triggering false cycle error.
	diamA := obs[0]
	diamA.ID = "diam-a"
	diamA.SourceRoot = "root-diam"
	diamA.ParentIDs = nil
	diamB := obs[0]
	diamB.ID = "diam-b"
	diamB.SourceRoot = "root-diam"
	diamB.ParentIDs = []string{"diam-a"}
	diamC := obs[0]
	diamC.ID = "diam-c"
	diamC.SourceRoot = "root-diam"
	diamC.ParentIDs = []string{"diam-a"}
	diamD := obs[0]
	diamD.ID = "diam-d"
	diamD.SourceRoot = "root-diam"
	diamD.ParentIDs = []string{"diam-b", "diam-c"}
	diamRoots, err := spec.DerivedRoots([]spec.Observation{diamA, diamB, diamC, diamD}, "diam-d")
	if err != nil || !reflect.DeepEqual(diamRoots, []string{"root-diam"}) {
		t.Fatalf("diamond DAG DerivedRoots = (%v, %v), want [root-diam]", diamRoots, err)
	}

	// Hidden cause marker in dependency label is rejected.
	leaky := obs[0]
	leaky.Dependencies.UpstreamDescription = "hidden_cause_shared_blur"
	if err := leaky.Validate(); !errors.Is(err, spec.ErrHiddenCauseLeak) {
		t.Fatalf("expected ErrHiddenCauseLeak, got %v", err)
	}
}

func TestIsolationBoundaries(t *testing.T) {
	assertNoForbiddenFieldTags(t, reflect.TypeFor[spec.Challenge](), []string{
		"grant", "permission", "capability", "lease", "authorize",
		"origin_count", "independent_origin", "root_count", "independent_count",
	})
	assertNoForbiddenFieldTags(t, reflect.TypeFor[spec.ViewAnswer](), []string{
		"worker", "actor", "slot", "model", "provider",
		"expected", "truth", "ground_truth", "answer_key",
		"fault", "noise", "corrupt", "offline", "hidden_cause",
	})
	assertNoForbiddenFieldTags(t, reflect.TypeFor[spec.Observation](), []string{
		"hidden_cause", "common_cause", "fault_truth", "answer_key", "ground_truth",
	})
	assertNoForbiddenFieldTags(t, reflect.TypeFor[spec.Estimate](), []string{
		"worker", "model", "provider", "explanation", "transcript", "prompt", "answer_key", "fault",
	})
	assertNoForbiddenFieldTags(t, reflect.TypeFor[spec.RunPlan](), []string{
		"expected_value", "answer_key", "fault_truth", "hidden_causes", "corrupted_observations",
	})
	assertNoForbiddenFieldTags(t, reflect.TypeFor[spec.PracticeOutcome](), []string{
		"transcript", "prompt", "raw_response", "forecast", "hidden_causes",
	})

	// Attempting to smuggle forbidden JSON fields via DecodeCanonical / DecodeValidated fails.
	ep := spec.ReferenceSampleEpisode()

	obsRaw, err := ep.Observations[0].CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	smuggledObs := injectJSONField(t, obsRaw, "hidden_causes", []string{"hc-1"})
	var obsDst spec.Observation
	if err := spec.DecodeValidated(smuggledObs, &obsDst); err == nil {
		t.Fatal("expected unknown hidden_causes field on Observation to be rejected")
	}

	chalRaw, err := ep.Challenges[0].CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"permission_grant", "independent_origin_count"} {
		smuggled := injectJSONField(t, chalRaw, field, 2)
		var dst spec.Challenge
		if err := spec.DecodeValidated(smuggled, &dst); err == nil {
			t.Fatalf("expected unknown field %q on Challenge to be rejected", field)
		}
	}

	ansRaw, err := ep.Answers[0].CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"worker_id", "expected_value", "fault_label"} {
		smuggled := injectJSONField(t, ansRaw, field, "leak")
		var dst spec.ViewAnswer
		if err := spec.DecodeValidated(smuggled, &dst); err == nil {
			t.Fatalf("expected unknown field %q on ViewAnswer to be rejected", field)
		}
	}
}

func TestReferenceSampleEpisodeAndContracts(t *testing.T) {
	ep := spec.ReferenceSampleEpisode()

	checkContractRoundTrip(t, "RunPlan", ep.Plan, func(b []byte) error {
		var dst spec.RunPlan
		return spec.DecodeCanonical(b, &dst)
	})
	for i, o := range ep.Observations {
		checkContractRoundTrip(t, "Observation", o, func(b []byte) error {
			var dst spec.Observation
			return spec.DecodeCanonical(b, &dst)
		})
		_ = i
	}
	for _, e := range ep.Estimates {
		checkContractRoundTrip(t, "Estimate", e, func(b []byte) error {
			var dst spec.Estimate
			return spec.DecodeCanonical(b, &dst)
		})
	}
	for _, c := range ep.Challenges {
		checkContractRoundTrip(t, "Challenge", c, func(b []byte) error {
			var dst spec.Challenge
			return spec.DecodeCanonical(b, &dst)
		})
	}
	for _, a := range ep.Answers {
		checkContractRoundTrip(t, "ViewAnswer", a, func(b []byte) error {
			var dst spec.ViewAnswer
			return spec.DecodeCanonical(b, &dst)
		})
	}
	for _, r := range ep.Receipts {
		checkContractRoundTrip(t, "Receipt", r, func(b []byte) error {
			var dst spec.Receipt
			return spec.DecodeCanonical(b, &dst)
		})
	}
	for _, res := range ep.Resolutions {
		checkContractRoundTrip(t, "Resolution", res, func(b []byte) error {
			var dst spec.Resolution
			return spec.DecodeCanonical(b, &dst)
		})
	}
	for _, po := range ep.PracticeOutcomes {
		checkContractRoundTrip(t, "PracticeOutcome", po, func(b []byte) error {
			var dst spec.PracticeOutcome
			return spec.DecodeCanonical(b, &dst)
		})
	}

	// Verify sample covers: missing estimate, valid correction, duplicate root, late answer.
	if ep.Estimates[0].Horizontal != spec.Unknown || !ep.Estimates[0].Unknowns.Horizontal {
		t.Fatal("sample must include a missing horizontal estimate")
	}
	if ep.Challenges[2].ProposedValue != ep.Resolutions[0].ExpectedValue {
		t.Fatal("sample valid correction must match resolution expected value")
	}
	if !ep.Answers[0].OnTime() {
		t.Fatal("sample answer 0 must be on time")
	}
	if ep.Answers[1].OnTime() {
		t.Fatal("sample answer 1 must be late")
	}
	if !ep.PracticeOutcomes[0].Useful || ep.PracticeOutcomes[1].Useful || ep.PracticeOutcomes[1].FailureCategory != spec.FailureLateAnswer {
		t.Fatal("sample practice outcomes must distinguish timely success from late failure")
	}
}

func TestContractValidationNegativeCases(t *testing.T) {
	ep := spec.ReferenceSampleEpisode()

	// nil vs empty slice canonical equality.
	estA := ep.Estimates[0]
	estA.Object, estA.Color, estA.Horizontal, estA.Vertical, estA.Action = spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown
	estA = estA.WithSyncedUnknowns()
	estA.Status = spec.StatusAbstained
	estA.SourceRefs = nil

	estB := estA
	estB.SourceRefs = []string{}

	rawA, err := estA.CanonicalJSON()
	if err != nil {
		t.Fatalf("estA CanonicalJSON: %v", err)
	}
	rawB, err := estB.CanonicalJSON()
	if err != nil {
		t.Fatalf("estB CanonicalJSON: %v", err)
	}
	if !bytes.Equal(rawA, rawB) {
		t.Fatalf("nil vs empty SourceRefs produced different CanonicalJSON:\n%s\nvs\n%s", rawA, rawB)
	}

	// Estimate: mismatched FieldUnknowns rejected.
	badUnknowns := ep.Estimates[0]
	badUnknowns.Unknowns.Horizontal = false
	if err := badUnknowns.Validate(); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract on mismatched unknowns, got %v", err)
	}

	// Estimate: known field without source refs rejected.
	noRefs := ep.Estimates[1]
	noRefs.SourceRefs = nil
	if err := noRefs.Validate(); !errors.Is(err, spec.ErrMissingRoot) {
		t.Fatalf("expected ErrMissingRoot on known estimate without refs, got %v", err)
	}

	// Challenge: wrong vocab for target field rejected.
	badChallenge := ep.Challenges[2]
	badChallenge.ProposedValue = "mug" // not a horizontal value
	if err := badChallenge.Validate(); !errors.Is(err, spec.ErrInvalidVocab) {
		t.Fatalf("expected ErrInvalidVocab on mismatched target vocab, got %v", err)
	}

	// Challenge: overlapping supporting and conflicting refs rejected.
	overlapChallenge := ep.Challenges[2]
	overlapChallenge.ConflictingRefs = []string{"obs-t2-alt"}
	if err := overlapChallenge.Validate(); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract on overlapping refs, got %v", err)
	}

	// RunPlan: private review with challenge edges rejected.
	badPlan := ep.Plan
	badPlan.ReviewMode = spec.ReviewPrivate
	if err := badPlan.Validate(); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for private plan with edges, got %v", err)
	}

	// RunPlan: inactive switch in edge rejected.
	badPlan2 := ep.Plan
	badPlan2.ControlMask.ThreeSixty = false
	if err := badPlan2.Validate(); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for edge with inactive switch, got %v", err)
	}

	// ViewAnswer: abstention vs failure invariants.
	abstained := ep.Answers[0]
	abstained.Answer = spec.Unknown
	abstained.AbstentionReason = spec.AbstainInsufficientEvidence
	if err := abstained.Validate(); err != nil {
		t.Fatalf("valid abstained ViewAnswer failed: %v", err)
	}
	timedOut := ep.Answers[0]
	timedOut.Answer = ""
	timedOut.AbstentionReason = spec.AbstainTimeout
	if err := timedOut.Validate(); err != nil {
		t.Fatalf("valid timeout ViewAnswer failed: %v", err)
	}
	badAnswer := ep.Answers[0]
	badAnswer.Answer = spec.Unknown
	badAnswer.AbstentionReason = ""
	if err := badAnswer.Validate(); !errors.Is(err, spec.ErrInvalidVocab) {
		t.Fatalf("expected ErrInvalidVocab for unknown without reason, got %v", err)
	}

	// Receipt: offline without OutputDigest allowed; ok without OutputDigest rejected.
	offlineRcpt := ep.Receipts[0]
	offlineRcpt.Status = spec.ReceiptOffline
	offlineRcpt.OutputDigest = ""
	if err := offlineRcpt.Validate(); err != nil {
		t.Fatalf("valid offline receipt failed: %v", err)
	}
	missingOut := ep.Receipts[0]
	missingOut.OutputDigest = ""
	if err := missingOut.Validate(); !errors.Is(err, spec.ErrInvalidDigest) {
		t.Fatalf("expected ErrInvalidDigest for ok receipt missing OutputDigest, got %v", err)
	}

	// Resolution: unanswerable probe rules.
	unanswerable := ep.Resolutions[0]
	unanswerable.AnswerableIntact = false
	unanswerable.ExpectedValue = spec.Unknown
	unanswerable.AcceptableSupportSets = nil
	if err := unanswerable.Validate(); err != nil {
		t.Fatalf("valid unanswerable resolution failed: %v", err)
	}
	badUnanswerable := unanswerable
	badUnanswerable.ExpectedValue = "right"
	if err := badUnanswerable.Validate(); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for unanswerable expecting non-unknown, got %v", err)
	}

	// PracticeOutcome: reject non-practice splits and unverified outcomes.
	for _, split := range []spec.WorldSplit{spec.SplitDevelopment, spec.SplitSelection, spec.SplitConfirmation, spec.SplitReplication} {
		badPO := ep.PracticeOutcomes[0]
		badPO.Split = split
		if err := badPO.Validate(); !errors.Is(err, spec.ErrInvalidSplit) {
			t.Fatalf("expected ErrInvalidSplit for split %q, got %v", split, err)
		}
	}
	unverifiedPO := ep.PracticeOutcomes[0]
	unverifiedPO.Verified = false
	if err := unverifiedPO.Validate(); !errors.Is(err, spec.ErrUnverifiedOutcome) {
		t.Fatalf("expected ErrUnverifiedOutcome, got %v", err)
	}
	contradictPO := ep.PracticeOutcomes[0]
	contradictPO.OnTime = false
	if err := contradictPO.Validate(); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract when Useful && !OnTime, got %v", err)
	}
}

func TestDecodeCanonicalStrictness(t *testing.T) {
	ep := spec.ReferenceSampleEpisode()
	raw, err := ep.Answers[0].CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}

	// Duplicate keys rejected.
	dupJSON := []byte(`{"answer":"blue","answer":"red"}`)
	var dst spec.ViewAnswer
	if err := spec.DecodeCanonical(dupJSON, &dst); !errors.Is(err, spec.ErrDuplicateKey) {
		t.Fatalf("expected ErrDuplicateKey, got %v", err)
	}

	// Non-canonical whitespace / unsorted keys rejected by DecodeCanonical.
	pretty := append([]byte(" "), raw...)
	if err := spec.DecodeCanonical(pretty, &dst); !errors.Is(err, spec.ErrNonCanonical) {
		t.Fatalf("expected ErrNonCanonical for whitespace, got %v", err)
	}

	// Unnecessary unicode escape in string rejected by DecodeCanonical.
	escaped := bytes.Replace(raw, []byte(`"right"`), []byte(`"\u0072ight"`), 1)
	if err := spec.DecodeCanonical(escaped, &dst); !errors.Is(err, spec.ErrNonCanonical) {
		t.Fatalf("expected ErrNonCanonical for unnecessary unicode escape, got %v", err)
	}

	// Negative zero rejected by DecodeCanonical.
	negZero := bytes.Replace(raw, []byte(`"retrieved_bytes":512`), []byte(`"retrieved_bytes":-0`), 1)
	if err := spec.DecodeCanonical(negZero, &dst); !errors.Is(err, spec.ErrNonCanonical) {
		t.Fatalf("expected ErrNonCanonical for -0, got %v", err)
	}

	// Trailing garbage rejected.
	trailing := append(bytes.Clone(raw), []byte("{}")...)
	if err := spec.DecodeCanonical(trailing, &dst); !errors.Is(err, spec.ErrNonCanonical) {
		t.Fatalf("expected ErrNonCanonical for trailing tokens, got %v", err)
	}

	// Oversized payload rejected.
	huge := bytes.Repeat([]byte(" "), spec.MaxContractBytes+1)
	if err := spec.DecodeCanonical(huge, &dst); !errors.Is(err, spec.ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded for oversized input, got %v", err)
	}

	// JSON null payload rejected even when dst is pre-populated with a valid contract.
	prePopulated := ep.Answers[0]
	if err := spec.DecodeValidated([]byte("null"), &prePopulated); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for DecodeValidated(null) on pre-populated dst, got %v", err)
	}
	if err := spec.DecodeCanonical([]byte("null"), &prePopulated); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for DecodeCanonical(null) on pre-populated dst, got %v", err)
	}

	// Empty JSON object cannot inherit pre-populated fields on dst.
	if err := spec.DecodeValidated([]byte("{}"), &prePopulated); !errors.Is(err, spec.ErrInvalidID) {
		t.Fatalf("expected ErrInvalidID for DecodeValidated({}) on pre-populated dst, got %v", err)
	}

	// Null sub-object on pre-populated dst cannot reuse prior valid fields.
	planRaw, err := ep.Plan.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	nullBudgetsRaw := injectJSONField(t, planRaw, "budgets", nil)
	prePopPlan := ep.Plan
	if err := spec.DecodeValidated(nullBudgetsRaw, &prePopPlan); !errors.Is(err, spec.ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded when decoding null budgets onto pre-populated RunPlan, got %v", err)
	}

	// Invalid destination pointers rejected cleanly without panicking.
	if err := spec.DecodeValidated(raw, nil); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for nil dst, got %v", err)
	}
	if err := spec.DecodeValidated(raw, (*spec.ViewAnswer)(nil)); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for typed nil dst, got %v", err)
	}
	if err := spec.DecodeValidated(raw, spec.ViewAnswer{}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for non-pointer dst, got %v", err)
	}

	// CanonicalJSON and CanonicalDigest reject nil and typed-nil pointers without panicking.
	if _, err := spec.CanonicalJSON(nil); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for CanonicalJSON(nil), got %v", err)
	}
	if _, err := spec.CanonicalJSON((*spec.RunPlan)(nil)); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for CanonicalJSON((*RunPlan)(nil)), got %v", err)
	}
	if _, err := spec.CanonicalDigest((*spec.RunPlan)(nil)); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for CanonicalDigest((*RunPlan)(nil)), got %v", err)
	}
	var nilPlanPtr *spec.RunPlan
	if _, err := spec.CanonicalJSON(&nilPlanPtr); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("expected ErrInvalidContract for CanonicalJSON(&nilPlanPtr), got %v", err)
	}
	ptrRaw, err := spec.CanonicalJSON(&ep.Plan)
	if err != nil {
		t.Fatalf("CanonicalJSON(&ep.Plan) failed: %v", err)
	}
	if !bytes.Equal(ptrRaw, planRaw) {
		t.Fatalf("CanonicalJSON(&ep.Plan) mismatch vs ep.Plan.CanonicalJSON()")
	}
}

func checkContractRoundTrip(t *testing.T, name string, v interface {
	Validate() error
	CanonicalJSON() ([]byte, error)
	Digest() (string, error)
}, decode func([]byte) error) {
	t.Helper()
	if err := v.Validate(); err != nil {
		t.Fatalf("%s.Validate(): %v", name, err)
	}
	raw1, err := v.CanonicalJSON()
	if err != nil {
		t.Fatalf("%s.CanonicalJSON(): %v", name, err)
	}
	raw2, err := spec.CanonicalJSON(v)
	if err != nil {
		t.Fatalf("spec.CanonicalJSON(%s): %v", name, err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("%s method vs package CanonicalJSON mismatch", name)
	}
	d1, err := v.Digest()
	if err != nil {
		t.Fatalf("%s.Digest(): %v", name, err)
	}
	if !spec.IsValidSHA256(d1) || d1 != spec.SHA256Hex(raw1) {
		t.Fatalf("%s invalid digest %q", name, d1)
	}
	if err := decode(raw1); err != nil {
		t.Fatalf("%s DecodeCanonical round-trip failed: %v", name, err)
	}
}

func assertNoForbiddenFieldTags(t *testing.T, typ reflect.Type, forbidden []string) {
	t.Helper()
	var walk func(t reflect.Type, prefix string)
	walk = func(rt reflect.Type, prefix string) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Array {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct {
			return
		}
		for i := range rt.NumField() {
			f := rt.Field(i)
			tag := strings.Split(f.Tag.Get("json"), ",")[0]
			checkNames := []string{strings.ToLower(f.Name), strings.ToLower(tag)}
			for _, cand := range checkNames {
				for _, bad := range forbidden {
					if strings.Contains(cand, bad) {
						t.Fatalf("type %s field %s%s (%q) matches forbidden marker %q", typ.Name(), prefix, f.Name, tag, bad)
					}
				}
			}
			walk(f.Type, prefix+f.Name+".")
		}
	}
	walk(typ, "")
}

func injectJSONField(t *testing.T, raw []byte, key string, val any) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m[key] = val
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
