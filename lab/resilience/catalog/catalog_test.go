package catalog

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
)

var (
	cachedTestCatOnce sync.Once
	cachedTestCat     *EvidenceCatalog
	cachedTestCatErr  error
)

func buildTestCatalog(t *testing.T) *EvidenceCatalog {
	t.Helper()
	cachedTestCatOnce.Do(func() {
		cachedTestCat, cachedTestCatErr = BuildCatalog(BuildOptions{})
	})
	if cachedTestCatErr != nil {
		t.Fatalf("BuildCatalog failed: %v", cachedTestCatErr)
	}
	return cachedTestCat
}

func assertNear(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Fatalf("%s = %.6f, want %.6f (tol %.6f)", name, got, want, tol)
	}
}

func TestBuildCatalogAndFastAudit(t *testing.T) {
	cat := buildTestCatalog(t)
	if err := cat.VerifyDigest(); err != nil {
		t.Fatalf("VerifyDigest failed: %v", err)
	}
	if cat.Schema != CatalogSchema {
		t.Fatalf("Schema = %q, want %q", cat.Schema, CatalogSchema)
	}
	if cat.ContractVersion != ContractVersion {
		t.Fatalf("ContractVersion = %q, want %q", cat.ContractVersion, ContractVersion)
	}
	if !cat.L0Audit.Passed {
		t.Fatalf("L0Audit.Passed = false: %+v", cat.L0Audit)
	}
	if cat.L0Audit.ASTViolations != 0 {
		t.Fatalf("ASTViolations = %d, want 0: %v", cat.L0Audit.ASTViolations, cat.L0Audit.ASTViolationDetails)
	}
	if cat.L0Audit.PythonFilesFound != 0 {
		t.Fatalf("PythonFilesFound = %d, want 0: %v", cat.L0Audit.PythonFilesFound, cat.L0Audit.PythonFiles)
	}
	if cat.L0Audit.GlobalMathRandFilesFound != 0 {
		t.Fatalf("GlobalMathRandFilesFound = %d, want 0: %v", cat.L0Audit.GlobalMathRandFilesFound, cat.L0Audit.GlobalMathRandFiles)
	}
	if !cat.L0Audit.SpecManifestVerified {
		t.Fatal("SpecManifestVerified = false")
	}
	if cat.L0Audit.SHA256ManifestsChecked < 14 {
		t.Fatalf("SHA256ManifestsChecked = %d, want >= 14", cat.L0Audit.SHA256ManifestsChecked)
	}
	if len(cat.L0Audit.SHA256Failures) != 0 {
		t.Fatalf("SHA256Failures = %v, want empty", cat.L0Audit.SHA256Failures)
	}
	if cat.L0Audit.SHA256FilesStatSkipped != 0 || cat.L0Audit.SHA256FilesHashed != cat.L0Audit.SHA256EntriesTotal {
		t.Fatalf("expected full checksum verification with 0 skipped, got hashed=%d total=%d skipped=%d paths=%v",
			cat.L0Audit.SHA256FilesHashed, cat.L0Audit.SHA256EntriesTotal, cat.L0Audit.SHA256FilesStatSkipped, cat.L0Audit.SHA256SkippedPaths)
	}
	if len(cat.L0Audit.CrossRepoResilienceTrees) < 1 {
		t.Fatal("expected CrossRepoResilienceTrees to record scanned resilience trees")
	}

	// Verify RepoPin accuracy against go.mod boundaries.
	pinByName := make(map[string]RepoPin, len(cat.RepoPins))
	for _, rp := range cat.RepoPins {
		pinByName[rp.ShortName] = rp
		if rp.ResilienceAddedDepCount != 0 {
			t.Fatalf("repo pin %q ResilienceAddedDepCount = %d, want 0", rp.ShortName, rp.ResilienceAddedDepCount)
		}
	}
	if p := pinByName["Catena/pgwire"]; p.ExternalDepCount != 0 || p.HasGoSum {
		t.Fatalf("pgwire pin unexpected: %+v", p)
	}
	if p := pinByName["Catena/memoria"]; p.ExternalDepCount != 0 || p.HasGoSum {
		t.Fatalf("memoria pin unexpected: %+v", p)
	}
	if p := pinByName["Catena/cogitamus"]; p.ExternalDepCount != 12 || len(p.DirectExternalRequires) != 4 || len(p.IndirectExternalRequires) != 8 {
		t.Fatalf("cogitamus pin unexpected: ext=%d dir=%d indir=%d", p.ExternalDepCount, len(p.DirectExternalRequires), len(p.IndirectExternalRequires))
	}
	if p := pinByName["Catena/nectere"]; p.Repo != "github.com/WillBeebe/nectere/v2" || p.ExternalDepCount != 29 || len(p.DirectExternalRequires) != 13 || len(p.IndirectExternalRequires) != 16 {
		t.Fatalf("nectere pin unexpected: repo=%q ext=%d dir=%d indir=%d", p.Repo, p.ExternalDepCount, len(p.DirectExternalRequires), len(p.IndirectExternalRequires))
	}
}

func TestBuildCatalogFastCapSkipsOnlyLargeFiles(t *testing.T) {
	catFast, err := BuildCatalog(BuildOptions{MaxFastHashBytes: DefaultFastHashCapBytes})
	if err != nil {
		t.Fatalf("BuildCatalog(fast) failed: %v", err)
	}
	if !catFast.L0Audit.Passed {
		t.Fatalf("fast mode L0Audit.Passed = false: %+v", catFast.L0Audit)
	}
	if catFast.L0Audit.SHA256FilesStatSkipped != 0 {
		t.Fatalf("expected default fast cap to hash all tracked files after omitting screen113.json, got skipped=%d paths=%v",
			catFast.L0Audit.SHA256FilesStatSkipped, catFast.L0Audit.SHA256SkippedPaths)
	}
	catCapped, err := BuildCatalog(BuildOptions{MaxFastHashBytes: 20 << 20})
	if err != nil {
		t.Fatalf("BuildCatalog(20MiB) failed: %v", err)
	}
	if !catCapped.L0Audit.Passed {
		t.Fatalf("20MiB fast mode L0Audit.Passed = false: %+v", catCapped.L0Audit)
	}
	if catCapped.L0Audit.SHA256FilesStatSkipped != 1 || !slices.Contains(catCapped.L0Audit.SHA256SkippedPaths, "lab/resilience/study/results/matrix21/matrix21.json") {
		t.Fatalf("expected 20MiB cap to stat-skip only matrix21.json, got skipped=%d paths=%v",
			catCapped.L0Audit.SHA256FilesStatSkipped, catCapped.L0Audit.SHA256SkippedPaths)
	}
}

func TestDigestAndCrossRepoReceiptParity(t *testing.T) {
	cat := buildTestCatalog(t)

	wantReceipts := map[string]struct {
		commit string
		swarm  string
		digest string
		pkgs   int
	}{
		"pgwire-pkg00": {
			commit: "573138acf15c46a2db79eab4bfab34d28eb2f77e",
			swarm:  "swm-20261223-021117-bcad8116",
			digest: "sha256:1174e2ee9b0384edd2261a2762da2190bc1905b7a569dc44caa6c5044fd2b56b",
			pkgs:   11,
		},
		"cogitamus-pkg00-04": {
			commit: "a1a5c91bb414e558dbb10b40f13f98183cac83a9",
			swarm:  "swm-20261223-023620-735dc501",
			digest: "sha256:94fc8783e6185ff0a8c673af2589c437560d9138373944cf950d08b03bc7e3fd",
			pkgs:   16,
		},
		"cogitamus-pkg05-07": {
			commit: "81691540ee6a760e6e006a91d4748332fb593426",
			swarm:  "swm-20261223-091611-52c7da37",
			digest: "sha256:ce94b93a5c39ef6b7f6eb92a6e87ea4c42a5bb00c1dd34a48d57cd4aa353453f",
			pkgs:   25,
		},
		"nectere-pkg06-09-11": {
			commit: "08404214867d7c09deb62afcd3eba54f78d2c376",
			swarm:  "swm-20261223-091842-c77649ff",
			digest: "sha256:25502cc263e86fa36fdba5d85e77df91499b318cee59776a18981770362499a0",
			pkgs:   1,
		},
		"nectere-eventumd-phase0": {
			commit: "fe69af7b626a1b709b114c33741a41b730c8b9eb",
			swarm:  "swm-20261223-143642-8c71361d",
			digest: "sha256:541c93ddaf8e0e11f083a0687b89a2dd24923b19ef9e3f8b4a92ac2123acdc54",
			pkgs:   1,
		},
		"memoria-pkg10": {
			commit: "976a8608c854c69241d1e5c9379972cc8aee5a7a",
			swarm:  "swm-20261223-145718-3694a998",
			digest: "sha256:0149a365b9e0d7f5a4683f743ed812b048ff6d89d1c4e94051adea21b3e0c8f6",
			pkgs:   5,
		},
		"cogitamus-pkg08-12": {
			commit: "e11512aaa27992b99de5346fa2242bab8fc9dc71",
			swarm:  "swm-20261223-213602-15048215",
			digest: "sha256:b1c899226be56a621f22860239dac6d80afdb3f862ef1f4d3d9b08ddf09b07cb",
			pkgs:   5,
		},
	}

	gotByID := make(map[string]PackageReceipt, len(cat.PackageReceipts))
	for _, pr := range cat.PackageReceipts {
		gotByID[pr.ID] = pr
	}
	for id, want := range wantReceipts {
		got, ok := gotByID[id]
		if !ok {
			t.Fatalf("missing package receipt %q", id)
		}
		if got.Commit != want.commit || got.ChildSwarmID != want.swarm || got.ReportDigest != want.digest || got.PackagesPassed != want.pkgs {
			t.Fatalf("receipt %q mismatch: got=%+v want=%+v", id, got, want)
		}
	}

	// Verify key primary on-disk artifact digests match pinned values.
	digestByPath := make(map[string]ArtifactDigest)
	for _, pr := range cat.PackageReceipts {
		for _, ad := range pr.ArtifactDigests {
			digestByPath[ad.Path] = ad
		}
	}
	wantArtifactSHA := map[string]string{
		"lab/resilience/cmd/resilience-replay/testdata/golden_report.json":           "a7187628a744f63399a696e560198d08cce6728b6612f348a05b5c7aa95b91a1",
		"lab/resilience/study/results/matrix21/matrix21.canonical.json":              "aa60ad137cf3a4be90b34f331a2bb6276c5ed13c8155468a32118c85ea304dca",
		"lab/resilience/study/results/screen113/design_summary.csv":                  "e86c8f6b28ab8642da1a34347d3930f0cc6ad0a8ad5cc4717d6327d2aa16300a",
		"lab/resilience/topology/results/trefoil18/trefoil18.canonical.json":         "11f211513bb09bee09a1aa2481fbd230f50592cef4783548437876b48a111ee1",
		"lab/resilience/study/results/manifest/confirmation_manifest.canonical.json": "190cc3d933d03a056422ce6bf530ea889f51320e82cf4faeb202b0c48e50ef2b",
	}
	for path, wantHex := range wantArtifactSHA {
		ad, ok := digestByPath[path]
		if !ok {
			t.Fatalf("missing artifact digest %q", path)
		}
		if ad.SHA256 != wantHex {
			t.Fatalf("artifact %q sha256 = %s, want %s", path, ad.SHA256, wantHex)
		}
	}
	if got := digestByPath["lab/resilience/study/results/baselines/baselines.canonical.json"].CanonicalDigest; got != "d6ada7b8510eaf91926fdfded036f26a0ad82ec161c846dfa4f27ab617ac3694" {
		t.Fatalf("baselines report digest = %s", got)
	}
	if got := digestByPath["lab/resilience/study/results/manifest/confirmation_manifest.canonical.json"].CanonicalDigest; got != "e86db6ec6c7f1642eac7311129284408cca41208de7eb2db0a95761069f0ee61" {
		t.Fatalf("manifest canonical digest = %s", got)
	}
	if got := digestByPath["lab/resilience/topology/results/capacity/capacity.canonical.json"].CanonicalDigest; got != "082307dd4548a6cc615b5fe4e9ef48137537f7aa246b92ec63537d2314ade788" {
		t.Fatalf("capacity canonical digest = %s", got)
	}
}

func TestNegativeResultRetentionVerbatim(t *testing.T) {
	cat := buildTestCatalog(t)
	byID := make(map[string]OutcomeEntry, len(cat.Outcomes))
	for _, o := range cat.Outcomes {
		byID[o.ID] = o
	}

	for _, reqID := range DefaultRequiredNegativeIDs() {
		o, ok := byID[reqID]
		if !ok {
			t.Fatalf("required negative/inconclusive/counterexample outcome %q missing", reqID)
		}
		if !o.PreservationRequired {
			t.Fatalf("outcome %q must have PreservationRequired=true", reqID)
		}
		if o.Kind == OutcomeWin {
			t.Fatalf("outcome %q cannot be classified as OutcomeWin", reqID)
		}
	}

	// Spot-check exact verbatim negative metrics from Acceptance Criterion #3.
	if byID["matrix21_worth_advancing_false"].Flags["worth_advancing"] {
		t.Fatal("matrix21 worth_advancing must be false")
	}
	assertNear(t, "matrix21 S(ovl)", byID["matrix21_dnlc_negative_surplus"].Metrics["surplus_ovl_pp"], -5.1215, 0.01)
	assertNear(t, "matrix21 R", byID["matrix21_damage_advantage_negative"].Metrics["damage_advantage_r_pp"], -1.1285, 0.01)
	assertNear(t, "placebo moving_cup", byID["baselines_placebo_moving_cup_zero"].Metrics["placebo_gain_pp"], 0.0, 1e-6)
	assertNear(t, "placebo synth", byID["baselines_placebo_synth_zero"].Metrics["placebo_gain_pp"], 0.0, 1e-6)
	assertNear(t, "mismatch moving_cup", byID["baselines_mismatch_moving_cup_harm"].Metrics["drop_pp"], -40.0, 0.01)
	assertNear(t, "mismatch synth", byID["baselines_mismatch_synth_harm"].Metrics["drop_pp"], -27.0833, 0.01)
	assertNear(t, "copied obs", byID["baselines_copied_obs_harm"].Metrics["impact_vs_intact_pp"], -23.9583, 0.01)
	assertNear(t, "shuffled history", byID["baselines_shuffled_history_harm"].Metrics["drop_pp"], -87.50, 0.01)
	assertNear(t, "capacity dep-shared-vision-svc", byID["capacity_shared_vision_svc_counterexample"].Metrics["supported_answers"], 0, 1e-6)
	if !byID["capacity_shared_vision_svc_counterexample"].Flags["connected"] {
		t.Fatal("capacity_shared_vision_svc_counterexample connected flag must be true")
	}
	assertNear(t, "capacity hub_congestion probes", byID["capacity_hub_congestion_failure"].Metrics["succeeded_probes"], 0, 1e-6)
	assertNear(t, "capacity hub_congestion dropped", byID["capacity_hub_congestion_failure"].Metrics["dropped_bytes"], 1536, 1e-6)
	if !byID["capacity_hub_congestion_failure"].Flags["connected"] {
		t.Fatal("capacity_hub_congestion_failure connected flag must be true")
	}
	if !strings.Contains(byID["capacity_hub_congestion_failure"].Summary, "connected=true") {
		t.Fatalf("capacity_hub_congestion_failure summary missing connected=true: %s", byID["capacity_hub_congestion_failure"].Summary)
	}
	assertNear(t, "trefoil18 central hub blocked", byID["trefoil18_central_hub_spof"].Metrics["congestion_blocked"], 12, 1e-6)
	if byID["memoria_k4_zero_claim_ties"].Flags["learning_claim_granted"] {
		t.Fatal("memoria K=4 LearningClaimGranted must be false")
	}
	assertNear(t, "memoria random_edit recalled", byID["memoria_random_edit_harm"].Metrics["random_edit_recalled"], 52, 1e-6)
	assertNear(t, "memoria fixed recalled", byID["memoria_random_edit_harm"].Metrics["fixed_recalled"], 53, 1e-6)
	assertNear(t, "memoria recall drop", byID["memoria_random_edit_harm"].Metrics["recall_drop"], 1, 1e-6)
	assertNear(t, "memoria shrinkage", byID["memoria_shrinkage_floor_breach"].Metrics["observed_1_64"], 0.0333, 1e-4)
	if byID["visual_live_probe_blocked"].Flags["reachable"] {
		t.Fatal("visual live probe reachable must be false")
	}
	assertNear(t, "scenes LC Bonf lower", byID["scenes_lc_private_inconclusive"].Metrics["bonf_lower_pp"], -0.3472, 0.02)
	assertNear(t, "vinyl optical shifted", byID["vinyl_optical_only_shifted_camera_drop"].Metrics["shifted_camera_corr"], 0.4919, 0.001)
	assertNear(t, "vinyl stored silent", byID["vinyl_stored_score_silent_hallucination"].Metrics["silent_hallucinated_blocks"], 600, 1e-6)
	assertNear(t, "vinyl stored wrong", byID["vinyl_stored_score_wrong_record_harm"].Metrics["wrong_record_corr"], -0.0139, 0.001)
	assertNear(t, "runtime unfenced", byID["runtime_stale_replica_unfenced_harm"].Metrics["unfenced_accuracy"], 0.250, 1e-6)
	assertNear(t, "runtime domain_shift", byID["runtime_rt_domain_shift_prior_inversion"].Metrics["transfer_gain"], -0.625, 1e-6)

	if len(cat.FailureTraces) < 7 {
		t.Fatalf("expected >= 7 retained track defect/block traces, got %d", len(cat.FailureTraces))
	}
}

func TestModeLabelAndNegativePreservationGuardrails(t *testing.T) {
	cat := buildTestCatalog(t)
	root, err := ResolveRepoRoot("")
	if err != nil {
		t.Fatalf("ResolveRepoRoot: %v", err)
	}

	for _, o := range cat.Outcomes {
		if !o.ExecutionMode.Valid() {
			t.Fatalf("invalid ExecutionMode %q on outcome %q", o.ExecutionMode, o.ID)
		}
		if o.Attributes["model_execution_claim"] == "live-cpu-qwen3" {
			t.Fatalf("unrun live-cpu-qwen3 claim found on outcome %q", o.ID)
		}
	}

	// Negative test 1: deleting a negative entry must fail RunL0Audit closed.
	dropped := *cat
	dropped.Outcomes = make([]OutcomeEntry, 0, len(cat.Outcomes)-1)
	for _, o := range cat.Outcomes {
		if o.ID == "matrix21_worth_advancing_false" {
			continue
		}
		dropped.Outcomes = append(dropped.Outcomes, o)
	}
	if _, err := RunL0Audit(&dropped, AuditConfig{RepoRoot: root}); err == nil {
		t.Fatal("expected RunL0Audit to reject catalog missing matrix21_worth_advancing_false")
	}

	// Negative test 2: mislabeling an outcome as unrun live-cpu-qwen3 must fail RunL0Audit closed.
	spoofed := *cat
	spoofed.Outcomes = slices.Clone(cat.Outcomes)
	for i := range spoofed.Outcomes {
		if spoofed.Outcomes[i].ID == "visual_archived_pilot_metrics" {
			cp := spoofed.Outcomes[i]
			cp.ExecutionMode = ExecExecutionLiveSpoof()
			spoofed.Outcomes[i] = cp
			break
		}
	}
	if _, err := RunL0Audit(&spoofed, AuditConfig{RepoRoot: root}); err == nil {
		t.Fatal("expected RunL0Audit to reject unrun live mode label on visual outcome")
	}
}

func ExecExecutionLiveSpoof() ExecutionMode {
	return ExecutionMode("live-cpu-qwen3")
}

func TestASTBlindingSealedCheckDir(t *testing.T) {
	root, err := ResolveRepoRoot("")
	if err != nil {
		t.Fatalf("ResolveRepoRoot: %v", err)
	}
	violations, err := sealed.CheckDir(filepath.Join(root, "lab", "resilience"))
	if err != nil {
		t.Fatalf("sealed.CheckDir: %v", err)
	}
	if len(violations) > 0 {
		t.Fatalf("expected 0 AST blinding violations, got %v", violations)
	}
}

func TestScanDetectsGlobalMathRandV2(t *testing.T) {
	tmp := t.TempDir()
	goodPath := filepath.Join(tmp, "seeded_ok.go")
	if err := os.WriteFile(goodPath, []byte("package p\nimport \"math/rand/v2\"\nfunc f() uint64 { return rand.New(rand.NewPCG(1, 2)).Uint64() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, randFiles, err := scanPythonAndGlobalRand(tmp)
	if err != nil {
		t.Fatalf("scanPythonAndGlobalRand(good): %v", err)
	}
	if len(randFiles) != 0 {
		t.Fatalf("expected seeded math/rand/v2 to be allowed, got %v", randFiles)
	}

	badPath := filepath.Join(tmp, "global_bad.go")
	if err := os.WriteFile(badPath, []byte("package p\nimport \"math/rand/v2\"\nfunc f() int { return rand.IntN(10) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, randFiles, err = scanPythonAndGlobalRand(tmp)
	if err != nil {
		t.Fatalf("scanPythonAndGlobalRand(bad): %v", err)
	}
	if !slices.Equal(randFiles, []string{"global_bad.go"}) {
		t.Fatalf("expected global_bad.go flagged for global math/rand/v2, got %v", randFiles)
	}
}

func TestRecommendationsCompleteness(t *testing.T) {
	cat := buildTestCatalog(t)
	wantEnvs := TargetEnvironments()
	if len(cat.Recommendations) != len(wantEnvs) {
		t.Fatalf("Recommendations len = %d, want %d", len(cat.Recommendations), len(wantEnvs))
	}
	gotEnvs := make([]string, len(cat.Recommendations))
	for i, r := range cat.Recommendations {
		gotEnvs[i] = r.Environment
		if err := r.Validate(); err != nil {
			t.Fatalf("recommendation %q invalid: %v", r.Environment, err)
		}
		if r.Environment == "live-cpu-llm-gate" && r.Status != "hold_gate" {
			t.Fatalf("live-cpu-llm-gate Status = %q, want hold_gate", r.Status)
		}
	}
	if !slices.Equal(gotEnvs, wantEnvs) {
		t.Fatalf("environments = %v, want %v", gotEnvs, wantEnvs)
	}
}

func TestCheckedInResultsParity(t *testing.T) {
	root, err := ResolveRepoRoot("")
	if err != nil {
		t.Fatalf("ResolveRepoRoot: %v", err)
	}
	resultsDir := filepath.Join(root, "lab", "resilience", "catalog", "results")

	if err := VerifyOutputChecksums(root, "lab/resilience/catalog/results"); err != nil {
		t.Fatalf("VerifyOutputChecksums: %v", err)
	}

	cat := buildTestCatalog(t)
	wantJSON, err := MarshalCatalogJSON(cat)
	if err != nil {
		t.Fatalf("MarshalCatalogJSON: %v", err)
	}
	gotJSON, err := os.ReadFile(filepath.Join(resultsDir, "evidence_catalog.json"))
	if err != nil {
		t.Fatalf("read checked-in evidence_catalog.json: %v", err)
	}
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatal("checked-in results/evidence_catalog.json differs from deterministic build")
	}

	var decoded EvidenceCatalog
	if err := json.Unmarshal(gotJSON, &decoded); err != nil {
		t.Fatalf("unmarshal evidence_catalog.json: %v", err)
	}
	if err := decoded.VerifyDigest(); err != nil {
		t.Fatalf("decoded VerifyDigest: %v", err)
	}

	wantMD, err := RenderMarkdownReport(cat)
	if err != nil {
		t.Fatalf("RenderMarkdownReport: %v", err)
	}
	gotMD, err := os.ReadFile(filepath.Join(resultsDir, "report.md"))
	if err != nil {
		t.Fatalf("read checked-in report.md: %v", err)
	}
	if !bytes.Equal(gotMD, wantMD) {
		t.Fatal("checked-in results/report.md differs from deterministic render")
	}
}
