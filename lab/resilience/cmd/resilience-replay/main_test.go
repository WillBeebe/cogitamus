package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
)

func TestCLIGoldenArtifactParityAndReproducibility(t *testing.T) {
	tmp := t.TempDir()
	outPath := filepath.Join(tmp, "out_all.json")

	// Run -mode=verify with both -json and -out to exercise full "all" verification,
	// golden_report.json parity, SHA256SUMS verification, stdout JSON, and file output.
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"-mode=verify", "-json", "-out=" + outPath}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("runCLI(-mode=verify -json -out) exit=%d stderr=%s", code, stderr.String())
	}

	gotOut, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read -out file: %v", err)
	}
	goldenAllPath := filepath.Join("testdata", goldenReportFilename)
	wantGolden, err := os.ReadFile(goldenAllPath)
	if err != nil {
		t.Fatalf("read checked-in %s: %v", goldenAllPath, err)
	}
	if !bytes.Equal(gotOut, wantGolden) {
		t.Fatalf("CLI -out output differs from checked-in %s", goldenAllPath)
	}
	if !bytes.Equal(stdout.Bytes(), wantGolden) {
		t.Fatalf("CLI -mode=verify -json stdout differs from checked-in %s", goldenAllPath)
	}

	var rep CLIReport
	if err := json.Unmarshal(gotOut, &rep); err != nil {
		t.Fatalf("unmarshal report: %v", err)
	}
	if rep.Schema != ReportSchema || rep.ContractVersion != spec.ContractVersion {
		t.Fatalf("unexpected schema/contract: %s / %s", rep.Schema, rep.ContractVersion)
	}
	if rep.Golden == nil || rep.Synth == nil || rep.Historical == nil || rep.Audit == nil {
		t.Fatalf("expected all 4 track reports populated, got golden=%v synth=%v hist=%v audit=%v",
			rep.Golden != nil, rep.Synth != nil, rep.Historical != nil, rep.Audit != nil)
	}

	// Verify 32 logical / 27 distinct / 5 equivalence pairs / fork / counterfactual / negative controls / offline regrade.
	g := rep.Golden
	if g.FixtureUsefulCount != 3 || g.FixtureTotalCount != 5 || !g.FixtureVerified {
		t.Fatalf("unexpected golden fixture score: %d/%d verified=%v", g.FixtureUsefulCount, g.FixtureTotalCount, g.FixtureVerified)
	}
	if g.LogicalConditions != 32 || g.DistinctExecutions != 27 || !g.AllIn113 {
		t.Fatalf("unexpected 32/27 collapse summary: logical=%d distinct=%d allIn113=%v",
			g.LogicalConditions, g.DistinctExecutions, g.AllIn113)
	}
	if len(g.Conditions) != 32 || len(g.DistinctGroups) != 27 {
		t.Fatalf("unexpected condition/group slice counts: conditions=%d groups=%d", len(g.Conditions), len(g.DistinctGroups))
	}
	totalGrouped := 0
	for _, grp := range g.DistinctGroups {
		totalGrouped += len(grp.LogicalIndices)
	}
	if totalGrouped != 32 {
		t.Fatalf("expected 32 logical arms across 27 distinct groups, got %d", totalGrouped)
	}
	if !slices.Equal(g.CollapsedPairs, []string{"C", "D", "L", "N", "none"}) {
		t.Fatalf("unexpected collapsed pairs: %v", g.CollapsedPairs)
	}
	if !g.EquivalenceProofVerified || len(g.EquivalencePairs) != 5 || !g.UniqueReceiptCheck {
		t.Fatalf("equivalence/receipt proof failed: verified=%v pairs=%d unique=%v",
			g.EquivalenceProofVerified, len(g.EquivalencePairs), g.UniqueReceiptCheck)
	}
	if g.Routing == nil || g.Routing.OverlapGain <= 0 {
		t.Fatalf("expected positive Moving Cup overlap gain, got %+v", g.Routing)
	}
	if g.Fork.ForkTurn != 2 || g.Fork.PrivateFieldValue != spec.Unknown || g.Fork.OverlapFieldValue != "right" ||
		!g.Fork.DigestsDiverge || g.Fork.EarliestDecisiveCheck != spec.SwitchDepth || g.Fork.EarliestDecisiveReason != spec.ReasonMissingDependency {
		t.Fatalf("unexpected moving-cup fork summary: %+v", g.Fork)
	}
	if !g.Counterfactual.ResolutionFlipped || !g.Counterfactual.AnswerFlipped || !g.Counterfactual.MemoryDigestDiff ||
		g.Counterfactual.AffectedTurns < 5 || g.Counterfactual.ScoreDelta <= 0 || g.Counterfactual.CounterfactualTurn2Horizontal != spec.Unknown {
		t.Fatalf("unexpected counterfactual summary: %+v", g.Counterfactual)
	}
	if !g.NegativeControls.EchoRejected || g.NegativeControls.EchoDistinctRoots != 1 ||
		g.NegativeControls.EchoResolvedValue != spec.Unknown || !g.NegativeControls.EchoReasonEmitted ||
		!g.NegativeControls.ReversalPreserved || g.NegativeControls.ReversalFlickerSuppressed || g.NegativeControls.ReversalResolvedValue != "right" {
		t.Fatalf("unexpected negative controls summary: %+v", g.NegativeControls)
	}
	if !g.OfflineRegrade.ExactGradeMatch || !g.OfflineRegrade.ExactStatsMatch ||
		g.OfflineRegrade.UsefulCount != g.Fork.OverlapUsefulCount ||
		g.OfflineRegrade.ModelCallsAttempted != 0 || !g.OfflineRegrade.ModelAccessDisabled ||
		!g.OfflineRegrade.NonReplayInvokerRejected || !g.OfflineRegrade.TamperProbeRejected {
		t.Fatalf("unexpected offline regrade summary: %+v", g.OfflineRegrade)
	}

	// Verify synth track summary.
	s := rep.Synth
	if s.ProtocolMatrix.TotalDesigns != 113 || s.ProtocolMatrix.LogicalConditions != 32 ||
		s.ProtocolMatrix.DistinctEndpoints != 27 || s.ProtocolMatrix.ScheduledConditionsPerWorld != 21696 {
		t.Fatalf("unexpected protocol matrix: %+v", s.ProtocolMatrix)
	}
	if !s.SplitDisjointnessOK || !s.AmbiguousTwinsSamePub || !s.AmbiguousTwinsDiffKey {
		t.Fatalf("unexpected synth world invariants: disjoint=%v samePub=%v diffKey=%v",
			s.SplitDisjointnessOK, s.AmbiguousTwinsSamePub, s.AmbiguousTwinsDiffKey)
	}
	if s.PermutationInvariance.OriginalExecutionDigest != s.PermutationInvariance.PermutedExecutionDigest {
		t.Fatalf("permutation invariance digest mismatch: %s vs %s",
			s.PermutationInvariance.OriginalExecutionDigest, s.PermutationInvariance.PermutedExecutionDigest)
	}
	if s.Panel.HealthyReport.UsefulCount != 8 || s.Panel.HealthyReport.UsefulRate != 100.0 ||
		s.Panel.DamagedReport.SafeAbstentionCount < 2 || s.Panel.Bootstrap.Resamples != stats.DefaultBootstrapResamples {
		t.Fatalf("unexpected synth panel results: healthy=%d/%.1f safeAbst=%d resamples=%d",
			s.Panel.HealthyReport.UsefulCount, s.Panel.HealthyReport.UsefulRate,
			s.Panel.DamagedReport.SafeAbstentionCount, s.Panel.Bootstrap.Resamples)
	}
	if s.Panel.HealthyReport.PostDamageAnswerableCount == 0 || s.Panel.DamagedReport.PostDamageAnswerableCount == 0 {
		t.Fatalf("expected non-zero post-damage answerable count, got healthy=%d damaged=%d",
			s.Panel.HealthyReport.PostDamageAnswerableCount, s.Panel.DamagedReport.PostDamageAnswerableCount)
	}
	if s.Panel.Routing.Overlap.Scores != s.Panel.Bootstrap.PointDamaged.Overlap.Scores ||
		s.Panel.Routing.Private.Scores != s.Panel.Bootstrap.PointDamaged.Private.Scores {
		t.Fatalf("panel Routing must equal multi-cluster Bootstrap.PointDamaged: routing=%+v point=%+v",
			s.Panel.Routing, s.Panel.Bootstrap.PointDamaged)
	}
	if s.Panel.Bootstrap.PointDamageAdvantage == nil ||
		s.Panel.DamageComp != *s.Panel.Bootstrap.PointDamageAdvantage {
		t.Fatalf("panel DamageComp %+v must equal Bootstrap.PointDamageAdvantage %+v",
			s.Panel.DamageComp, s.Panel.Bootstrap.PointDamageAdvantage)
	}
	if s.Panel.Decomposition.JointScore != s.Panel.Bootstrap.OverlapMaskIntervals[0b1111].Estimate {
		t.Fatalf("panel Decomposition.JointScore=%v must match Bootstrap.OverlapMaskIntervals[15].Estimate=%v",
			s.Panel.Decomposition.JointScore, s.Panel.Bootstrap.OverlapMaskIntervals[0b1111].Estimate)
	}

	// Verify historical track offline counts across all 3 studies.
	assertHistoricalTrackCounts(t, rep.Historical)

	// Verify AST blinding == 0 violations and 0 global math/rand files.
	if rep.Audit.ASTViolations != 0 || rep.Audit.SealedCheckDirCount != 0 || len(rep.Audit.GlobalRandFiles) != 0 {
		t.Fatalf("audit track reported violations: %+v", *rep.Audit)
	}
}

func TestCLIModeGoldenAndOutFlags(t *testing.T) {
	tmp := t.TempDir()
	outPath := filepath.Join(tmp, "moving_cup_out.json")

	var stdout, stderr bytes.Buffer
	code := runCLI([]string{"-mode=golden", "-verify-golden", "-out=" + outPath}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("runCLI(-mode=golden) exit=%d stderr=%s", code, stderr.String())
	}

	gotOut, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read -out file: %v", err)
	}
	wantGolden, err := os.ReadFile(filepath.Join("testdata", goldenMovingCupFilename))
	if err != nil {
		t.Fatalf("read golden_moving_cup.json: %v", err)
	}
	if !bytes.Equal(gotOut, wantGolden) {
		t.Fatalf("CLI -mode=golden output differs from testdata/%s", goldenMovingCupFilename)
	}

	// Also verify section-level verification against golden_report.json using fast historical mode.
	var jOut, jErr bytes.Buffer
	jCode := runCLI([]string{
		"-mode=historical",
		"-verify-golden",
		"-golden=" + filepath.Join("testdata", goldenReportFilename),
		"-json",
	}, &jOut, &jErr)
	if jCode != ExitOK {
		t.Fatalf("runCLI(-mode=historical against golden_report.json) exit=%d stderr=%s", jCode, jErr.String())
	}
	var hRep CLIReport
	if err := json.Unmarshal(jOut.Bytes(), &hRep); err != nil {
		t.Fatalf("unmarshal -mode=historical stdout: %v", err)
	}
	assertHistoricalTrackCounts(t, hRep.Historical)
}

func TestCLIModeSynthConfiguredCountsAndFlagValidation(t *testing.T) {
	// Keep -race test fast with -synth-worlds=1 while testing custom -bootstrap-resamples.
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{
		"-mode=synth",
		"-synth-worlds=1",
		"-bootstrap-resamples=10500",
		"-json",
	}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("runCLI(-mode=synth) exit=%d stderr=%s", code, stderr.String())
	}

	var rep CLIReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal synth JSON: %v", err)
	}
	if rep.Mode != "synth" || rep.Synth == nil {
		t.Fatalf("unexpected synth report header: %+v", rep)
	}
	if len(rep.Synth.WorldIDs) != 1 || rep.Synth.Panel.Bootstrap.ClusterCount != 1 {
		t.Fatalf("expected 1 synth cluster, got worlds=%d clusters=%d", len(rep.Synth.WorldIDs), rep.Synth.Panel.Bootstrap.ClusterCount)
	}
	if rep.Synth.Panel.Bootstrap.Resamples != 10500 {
		t.Fatalf("expected Bootstrap.Resamples=10500, got %d", rep.Synth.Panel.Bootstrap.Resamples)
	}
	if rep.Synth.Panel.HealthyReport.UsefulCount != 8 || rep.Synth.Panel.HealthyReport.UsefulRate != 100.0 {
		t.Fatalf("unexpected synth healthy score: %+v", rep.Synth.Panel.HealthyReport)
	}

	invalidCases := []struct {
		name string
		args []string
	}{
		{"bad_mode", []string{"-mode=unknown"}},
		{"resamples_below_min", []string{"-mode=synth", "-bootstrap-resamples=9999"}},
		{"resamples_zero", []string{"-mode=synth", "-bootstrap-resamples=0"}},
		{"worlds_zero", []string{"-mode=synth", "-synth-worlds=0"}},
		{"positional_arg", []string{"-mode=historical", "extra"}},
		{"unknown_flag", []string{"-not-a-flag"}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			if c := runCLI(tc.args, &out, &errBuf); c != ExitUsage {
				t.Fatalf("%s exit=%d, want %d (stderr=%s)", tc.name, c, ExitUsage, errBuf.String())
			}
		})
	}
}

func TestCLIModeHistoricalAndTamperRejection(t *testing.T) {
	// 1. Standalone historical mode verifies all 3 studies cleanly.
	var hOut, hErr bytes.Buffer
	if c := runCLI([]string{"-mode=historical", "-json"}, &hOut, &hErr); c != ExitOK {
		t.Fatalf("runCLI(-mode=historical) exit=%d stderr=%s", c, hErr.String())
	}
	var rep CLIReport
	if err := json.Unmarshal(hOut.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal historical report: %v", err)
	}
	assertHistoricalTrackCounts(t, rep.Historical)

	// 2. Tamper test: modify golden_moving_cup.json without updating SHA256SUMS -> ExitTamper.
	t.Run("tamper_golden_json_sha256_mismatch", func(t *testing.T) {
		tmp := copyDirToTemp(t, "testdata")
		target := filepath.Join(tmp, goldenMovingCupFilename)
		raw, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		mutated := bytes.Replace(raw, []byte(`"overlap_field_value": "right"`), []byte(`"overlap_field_value": "left"`), 1)
		if bytes.Equal(mutated, raw) {
			t.Fatal("failed to mutate golden_moving_cup.json")
		}
		if err := os.WriteFile(target, mutated, 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		if c := runCLI([]string{"-mode=golden", "-verify-golden", "-golden=" + target}, &out, &errBuf); c != ExitTamper {
			t.Fatalf("tampered golden JSON exit=%d, want %d (stderr=%s)", c, ExitTamper, errBuf.String())
		}
	})

	// 3. Tamper test: corrupt SHA256SUMS -> ExitTamper.
	t.Run("tamper_sha256sums", func(t *testing.T) {
		tmp := copyDirToTemp(t, "testdata")
		sumsPath := filepath.Join(tmp, checksumsFilename)
		raw, err := os.ReadFile(sumsPath)
		if err != nil {
			t.Fatal(err)
		}
		bad := strings.Replace(string(raw), string(raw[:8]), "00000000", 1)
		if err := os.WriteFile(sumsPath, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(tmp, goldenMovingCupFilename)
		var out, errBuf bytes.Buffer
		if c := runCLI([]string{"-mode=golden", "-verify-golden", "-golden=" + target}, &out, &errBuf); c != ExitTamper {
			t.Fatalf("tampered SHA256SUMS exit=%d, want %d (stderr=%s)", c, ExitTamper, errBuf.String())
		}
	})

	// 4. Forged golden JSON + matching forged SHA256SUMS -> ExitGoldenMismatch.
	t.Run("forged_golden_json_and_checksum_mismatch", func(t *testing.T) {
		tmp := copyDirToTemp(t, "testdata")
		target := filepath.Join(tmp, goldenMovingCupFilename)
		raw, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		forged := bytes.Replace(raw, []byte(`"overlap_field_value": "right"`), []byte(`"overlap_field_value": "left"`), 1)
		if err := writeGoldenArtifact(target, forged); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		if c := runCLI([]string{"-mode=golden", "-verify-golden", "-golden=" + target}, &out, &errBuf); c != ExitGoldenMismatch {
			t.Fatalf("forged golden artifact exit=%d, want %d (stderr=%s)", c, ExitGoldenMismatch, errBuf.String())
		}
	})

	// 5. Unknown field smuggled into golden JSON -> ExitTamper.
	t.Run("smuggled_unknown_field_in_golden_json", func(t *testing.T) {
		tmp := t.TempDir()
		target := filepath.Join(tmp, goldenMovingCupFilename)
		raw, err := os.ReadFile(filepath.Join("testdata", goldenMovingCupFilename))
		if err != nil {
			t.Fatal(err)
		}
		smuggled := bytes.Replace(raw, []byte(`"mode": "golden",`), []byte(`"mode": "golden", "smuggled": true,`), 1)
		if err := os.WriteFile(target, smuggled, 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		if c := runCLI([]string{"-mode=golden", "-verify-golden", "-golden=" + target}, &out, &errBuf); c != ExitTamper {
			t.Fatalf("smuggled unknown field exit=%d, want %d (stderr=%s)", c, ExitTamper, errBuf.String())
		}
	})

	// 6. Sidecar .sha256 mismatch -> ExitTamper.
	t.Run("sidecar_sha256_mismatch", func(t *testing.T) {
		tmp := t.TempDir()
		target := filepath.Join(tmp, "custom_golden.json")
		raw, err := os.ReadFile(filepath.Join("testdata", goldenMovingCupFilename))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target+".sha256", []byte(strings.Repeat("f", 64)+"  custom_golden.json\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		if c := runCLI([]string{"-mode=golden", "-verify-golden", "-golden=" + target}, &out, &errBuf); c != ExitTamper {
			t.Fatalf("sidecar sha256 mismatch exit=%d, want %d (stderr=%s)", c, ExitTamper, errBuf.String())
		}
	})

	// 7. Tampered Moving Cup fixture -> ExitGoldenMismatch.
	t.Run("tampered_moving_cup_fixture", func(t *testing.T) {
		tmp := t.TempDir()
		fixSrc := filepath.Join("..", "..", "fari", "testdata", "moving_cup_golden.json")
		raw, err := os.ReadFile(fixSrc)
		if err != nil {
			t.Fatal(err)
		}
		mutated := bytes.Replace(raw, []byte(`"expected_useful": 3`), []byte(`"expected_useful": 4`), 1)
		if bytes.Equal(mutated, raw) {
			t.Fatal("failed to mutate moving_cup_golden.json")
		}
		fixTmp := filepath.Join(tmp, "moving_cup_golden.json")
		if err := os.WriteFile(fixTmp, mutated, 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		if c := runCLI([]string{"-mode=golden", "-fixture=" + fixTmp}, &out, &errBuf); c != ExitGoldenMismatch {
			t.Fatalf("tampered fixture exit=%d, want %d (stderr=%s)", c, ExitGoldenMismatch, errBuf.String())
		}
	})

	// 8. Tampered historical testdata archive -> ExitTamper.
	t.Run("tampered_historical_testdata", func(t *testing.T) {
		histSrc := filepath.Join("..", "..", "world", "historical", "testdata")
		tmp := copyDirToTemp(t, histSrc)
		resPath := filepath.Join(tmp, "visual-memory-transfer", "results.json")
		raw, err := os.ReadFile(resPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(resPath, bytes.Replace(raw, []byte("14"), []byte("15"), 1), 0o600); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		if c := runCLI([]string{"-mode=historical", "-historical-dir=" + tmp}, &out, &errBuf); c != ExitTamper {
			t.Fatalf("tampered historical archive exit=%d, want %d (stderr=%s)", c, ExitTamper, errBuf.String())
		}
	})
}

func TestCLIASTBlindingZeroGlobalMathRandAndZeroNewGoModDeps(t *testing.T) {
	resilienceRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs resilience root: %v", err)
	}

	// 1. sealed.CheckDir direct audit == 0 violations.
	violations, err := sealed.CheckDir(resilienceRoot)
	if err != nil {
		t.Fatalf("sealed.CheckDir: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 sealed.CheckDir violations, got %d: %+v", len(violations), violations)
	}

	// 2. replay.AuditASTAndRandom == 0 blinding violations & 0 math/rand imports.
	audit, err := replay.AuditASTAndRandom(resilienceRoot)
	if err != nil {
		t.Fatalf("AuditASTAndRandom: %v", err)
	}
	if len(audit.Violations) != 0 {
		t.Fatalf("expected 0 AuditASTAndRandom violations, got %+v", audit.Violations)
	}
	if len(audit.GlobalRandFiles) != 0 {
		t.Fatalf("expected 0 math/rand files in lab/resilience, got %v", audit.GlobalRandFiles)
	}

	// 3. Parse every .go file in cmd/resilience-replay (including _test.go) to verify
	// zero math/rand imports and zero external dependencies beyond stdlib + cogitamus.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	fset := token.NewFileSet()
	goCount := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		goCount++
		af, err := parser.ParseFile(fset, entry.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range af.Imports {
			pathStr, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", entry.Name(), err)
			}
			if pathStr == "math/rand" {
				t.Fatalf("forbidden global math/rand import in %s", entry.Name())
			}
			firstSeg, _, _ := strings.Cut(pathStr, "/")
			if strings.Contains(firstSeg, ".") && !strings.HasPrefix(pathStr, "github.com/WillBeebe/cogitamus/") {
				t.Fatalf("unexpected external dependency %q imported in %s", pathStr, entry.Name())
			}
		}
	}
	if goCount < 3 {
		t.Fatalf("expected >=3 Go files in cmd/resilience-replay, got %d", goCount)
	}

	// 4. Verify go.mod has zero new external modules beyond the baseline 4 direct + 8 indirect requires.
	repoRoot := filepath.Clean(filepath.Join(resilienceRoot, "..", ".."))
	goModRaw, err := os.ReadFile(filepath.Join(repoRoot, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	allowedModules := map[string]bool{
		"github.com/WillBeebe/fari/wire":         true,
		"github.com/WillBeebe/memoria":           true,
		"github.com/WillBeebe/nectere":           true,
		"github.com/WillBeebe/nexum/v3":          true,
		"github.com/WillBeebe/comlink":           true,
		"github.com/google/jsonschema-go":        true,
		"github.com/modelcontextprotocol/go-sdk": true,
		"github.com/segmentio/asm":               true,
		"github.com/segmentio/encoding":          true,
		"github.com/yosida95/uritemplate/v3":     true,
		"golang.org/x/oauth2":                    true,
		"golang.org/x/sys":                       true,
	}
	for _, line := range strings.Split(string(goModRaw), "\n") {
		code, _, _ := strings.Cut(line, "//")
		fields := strings.Fields(code)
		if len(fields) >= 2 && strings.Contains(fields[0], ".") && fields[0] != "module" && fields[0] != "go" {
			if !allowedModules[fields[0]] {
				t.Fatalf("unexpected new external dependency in go.mod: %q", fields[0])
			}
		}
	}

	// 5. Verify synthetic AST blinding violation triggers ExitBlindingOrModel cleanly.
	badRoot := t.TempDir()
	for _, dir := range []string{"sealed", "control/bad"} {
		if err := os.MkdirAll(filepath.Join(badRoot, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(badRoot, "sealed", "s.go"), []byte("package sealed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badRoot, "control", "bad", "b.go"),
		[]byte("package bad\nimport _ \"github.com/WillBeebe/cogitamus/lab/resilience/sealed\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, auditErr := runAuditTrack(badRoot)
	if !errors.Is(auditErr, errBlindingViolation) || ExitCodeForError(auditErr) != ExitBlindingOrModel {
		t.Fatalf("expected errBlindingViolation/ExitBlindingOrModel, got err=%v code=%d", auditErr, ExitCodeForError(auditErr))
	}
}

func TestCLISubprocessExitCodes(t *testing.T) {
	tmp := t.TempDir()
	binPath := filepath.Join(tmp, "resilience-replay")

	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build binary: %v\n%s", err, out)
	}

	// 1. Run compiled binary with -mode=historical -verify-golden against golden_report.json -> exit 0.
	outFile := filepath.Join(tmp, "sub_historical.json")
	cmdOK := exec.Command(binPath, "-mode=historical", "-verify-golden", "-golden="+filepath.Join("testdata", goldenReportFilename), "-out="+outFile)
	if out, err := cmdOK.CombinedOutput(); err != nil {
		t.Fatalf("subprocess -mode=historical failed: %v\n%s", err, out)
	}
	gotRaw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	var subRep CLIReport
	if err := json.Unmarshal(gotRaw, &subRep); err != nil {
		t.Fatal(err)
	}
	if subRep.Historical == nil || subRep.Historical.VerifiedFiles != spec.HistoricalFileCount {
		t.Fatalf("unexpected subprocess historical report: %+v", subRep.Historical)
	}

	// 2. Run compiled binary against a tampered golden file -> non-zero exit code 3 (ExitTamper).
	goldenSrc, err := os.ReadFile(filepath.Join("testdata", goldenMovingCupFilename))
	if err != nil {
		t.Fatal(err)
	}
	srcSum := sha256.Sum256(goldenSrc)
	srcHex := hex.EncodeToString(srcSum[:])
	tampered := filepath.Join(tmp, goldenMovingCupFilename)
	if err := os.WriteFile(tampered, bytes.Replace(goldenSrc, []byte("right"), []byte("left"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, checksumsFilename), []byte(srcHex+"  "+goldenMovingCupFilename+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmdFail := exec.Command(binPath, "-mode=golden", "-verify-golden", "-golden="+tampered)
	_, errFail := cmdFail.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(errFail, &exitErr) || exitErr.ExitCode() != ExitTamper {
		t.Fatalf("expected subprocess exit code %d on tamper, got err=%v", ExitTamper, errFail)
	}
}

func assertHistoricalTrackCounts(t *testing.T, h *HistoricalTrackReport) {
	t.Helper()
	if h == nil {
		t.Fatal("expected non-nil HistoricalTrackReport")
	}
	if h.VerifiedFiles != spec.HistoricalFileCount || h.ManifestSHA256 != spec.HistoricalManifestSHA256 {
		t.Fatalf("unexpected historical verification: files=%d manifest=%s", h.VerifiedFiles, h.ManifestSHA256)
	}
	if len(h.Studies) != 3 {
		t.Fatalf("expected 3 historical studies, got %d", len(h.Studies))
	}

	type wantStudy struct {
		qwenAll, lunaAll         int
		qwenCorrect, lunaCorrect int
	}
	expected := map[historical.StudyID]wantStudy{
		historical.StudyOriginal:   {qwenAll: 14, lunaAll: 27, qwenCorrect: 16, lunaCorrect: 22},
		historical.StudyHorizontal: {qwenAll: 24, lunaAll: 25, qwenCorrect: 20, lunaCorrect: 21},
		historical.StudyReview:     {qwenAll: 15, lunaAll: 17, qwenCorrect: 14, lunaCorrect: 16},
	}

	for _, st := range h.Studies {
		want, ok := expected[st.StudyID]
		if !ok {
			t.Fatalf("unexpected study %q", st.StudyID)
		}
		if st.RoutedHistories != 5 || !st.DirectVsReconstructed || !spec.IsValidSHA256(st.RoutedExecutionDigest) {
			t.Fatalf("study %s parity/routing failed: histories=%d parity=%v digest=%q",
				st.StudyID, st.RoutedHistories, st.DirectVsReconstructed, st.RoutedExecutionDigest)
		}
		var gotQwenW, gotLunaW, gotQwenR, gotLunaR int
		for _, ws := range st.StudyResults.Writers {
			if ws.Model == "qwen" {
				gotQwenW = ws.All
			} else if ws.Model == "luna" {
				gotLunaW = ws.All
			}
		}
		for _, rs := range st.StudyResults.Readers {
			if rs.Memory == "qwen" {
				gotQwenR = rs.Correct
			} else if rs.Memory == "luna" {
				gotLunaR = rs.Correct
			}
		}
		if gotQwenW != want.qwenAll || gotLunaW != want.lunaAll || gotQwenR != want.qwenCorrect || gotLunaR != want.lunaCorrect {
			t.Fatalf("study %s counts mismatch: writers=(%d,%d) readers=(%d,%d), want (%d,%d) (%d,%d)",
				st.StudyID, gotQwenW, gotLunaW, gotQwenR, gotLunaR,
				want.qwenAll, want.lunaAll, want.qwenCorrect, want.lunaCorrect)
		}
	}

	// Ensure studies appear in canonical order.
	gotOrder := make([]historical.StudyID, 0, len(h.Studies))
	for _, st := range h.Studies {
		gotOrder = append(gotOrder, st.StudyID)
	}
	if !slices.Equal(gotOrder, historical.AllStudies()) {
		t.Fatalf("study order = %v, want %v", gotOrder, historical.AllStudies())
	}
}

func copyDirToTemp(t *testing.T, srcDir string) string {
	t.Helper()
	dstDir := t.TempDir()
	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		dst := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, raw, 0o600)
	})
	if err != nil {
		t.Fatalf("copy %s to temp: %v", srcDir, err)
	}
	return dstDir
}
