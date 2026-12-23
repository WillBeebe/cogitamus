package books

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
)

func TestTestdataIntegrity(t *testing.T) {
	manifest, err := VerifyTestdata("testdata")
	if err != nil {
		t.Fatalf("VerifyTestdata failed: %v", err)
	}
	if manifest.Schema != "cogitamus/resilience/transfer/books-fixture-manifest/v1" {
		t.Fatalf("unexpected manifest schema: %q", manifest.Schema)
	}
	queries, err := LoadConnectQueries("testdata")
	if err != nil {
		t.Fatalf("LoadConnectQueries failed: %v", err)
	}
	if len(queries) < 10 {
		t.Fatalf("expected >=10 real connect queries, got %d", len(queries))
	}
}

func TestScaleSuiteAndCategories(t *testing.T) {
	ctx := context.Background()
	report, err := RunScaleSuite(ctx, "testdata")
	if err != nil {
		t.Fatalf("RunScaleSuite failed: %v", err)
	}
	if len(report.Scales) != 3 {
		t.Fatalf("expected 3 scales (1, 1000, 10000), got %d", len(report.Scales))
	}

	wantScales := []int{1, 1000, 10000}
	var prevCorpusBytes int64
	for i, sm := range report.Scales {
		if sm.Scale != wantScales[i] {
			t.Fatalf("scale[%d] = %d, want %d", i, sm.Scale, wantScales[i])
		}
		if sm.PassedQueries != sm.QueryCount {
			t.Fatalf("scale %d: passed %d/%d queries", sm.Scale, sm.PassedQueries, sm.QueryCount)
		}
		if sm.Bytes.MaxContextBytes > report.FixedReaderBudget.MaxContextBytes {
			t.Fatalf("scale %d: max context bytes %d exceeded fixed cap %d", sm.Scale, sm.Bytes.MaxContextBytes, report.FixedReaderBudget.MaxContextBytes)
		}
		if sm.Bytes.CorpusBytes <= prevCorpusBytes {
			t.Fatalf("scale %d: corpus bytes %d did not grow over previous %d", sm.Scale, sm.Bytes.CorpusBytes, prevCorpusBytes)
		}
		prevCorpusBytes = sm.Bytes.CorpusBytes

		if sm.Indexing.IndexTerms == 0 || sm.Indexing.IndexBytes == 0 {
			t.Fatalf("scale %d: indexing stats empty: %+v", sm.Scale, sm.Indexing)
		}
		if sm.CandidateVisits.TotalVisits == 0 {
			t.Fatalf("scale %d: candidate_visits should be > 0", sm.Scale)
		}
		if sm.Citations.TotalCitations == 0 || sm.Citations.ValidCitations != sm.Citations.TotalCitations {
			t.Fatalf("scale %d: invalid citations: %+v", sm.Scale, sm.Citations)
		}
		if sm.Audit.Calls != sm.QueryCount || sm.Audit.Failed != 0 {
			t.Fatalf("scale %d: unexpected audit stats: %+v", sm.Scale, sm.Audit)
		}

		seenCats := make(map[string]bool)
		for _, cat := range sm.Categories {
			seenCats[cat.Category] = true
			if cat.Total == 0 || cat.Passed != cat.Total {
				t.Fatalf("scale %d category %s: passed %d/%d", sm.Scale, cat.Category, cat.Passed, cat.Total)
			}
		}
		for _, reqCat := range []string{"connect_real", "ambiguous_name", "two_room_join", "contradictory_edition", "retraction"} {
			if !seenCats[reqCat] {
				t.Fatalf("scale %d missing required category %q", sm.Scale, reqCat)
			}
		}
	}
}

func TestFixedContextBudgetFailClosed(t *testing.T) {
	budget := ReaderBudget{
		MaxContextBytes: 512,
		MaxInputTokens:  32,
		MaxOutputTokens: 64,
		MaxCandidates:   4,
	}
	_, invoker, err := NewModelStack(budget)
	if err != nil {
		t.Fatalf("NewModelStack failed: %v", err)
	}
	oversizedPrompt := strings.Repeat("word ", 200)
	_, err = invoker.Invoke(context.Background(), model.Invocation{
		Prompt:          oversizedPrompt,
		RequireJSON:     true,
		MaxOutputTokens: budget.MaxOutputTokens,
	})
	if err == nil {
		t.Fatalf("expected AuditedInvoker to reject oversized prompt exceeding MaxInputTokens=%d", budget.MaxInputTokens)
	}
}

func TestCommittedResultsIntegrity(t *testing.T) {
	sumsPath := filepath.Join("results", "SHA256SUMS")
	f, err := os.Open(sumsPath)
	if err != nil {
		t.Fatalf("open results/SHA256SUMS: %v", err)
	}
	defer f.Close()

	checked := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("malformed results/SHA256SUMS line: %q", line)
		}
		gotHex, _, err := sha256File(filepath.Join("results", fields[1]))
		if err != nil {
			t.Fatalf("hash results/%s: %v", fields[1], err)
		}
		if gotHex != strings.ToLower(fields[0]) {
			t.Fatalf("results/%s sha256 mismatch: got %s want %s", fields[1], gotHex, fields[0])
		}
		checked++
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan results/SHA256SUMS: %v", err)
	}
	if checked != 2 {
		t.Fatalf("expected 2 entries in results/SHA256SUMS (books_scale.json, report.md), got %d", checked)
	}
}

func TestEvaluatePayloadEdgeCases(t *testing.T) {
	t.Run("retraction_filters_by_target", func(t *testing.T) {
		ans := evaluatePayload(ReaderPromptPayload{
			Rule:   "retraction",
			Target: "EntityA",
			Records: []BookRecord{
				{RecordID: "ret-b", Kind: KindRetraction, Entity: "EntityB", Retracts: "rec-b"},
			},
		})
		if ans.Status != "not_found" || ans.Retracted {
			t.Fatalf("expected not_found when only EntityB is retracted for Target=EntityA, got %+v", ans)
		}
	})

	t.Run("contradiction_skips_retracted_edition", func(t *testing.T) {
		ans := evaluatePayload(ReaderPromptPayload{
			Rule:   "contradiction",
			Target: "AlderBridge",
			Records: []BookRecord{
				{RecordID: "ed-1", Kind: KindEdition, Entity: "AlderBridge", Edition: 1, Value: 1885},
				{RecordID: "ed-2", Kind: KindEdition, Entity: "AlderBridge", Edition: 2, Value: 1889},
				{RecordID: "ret-1", Kind: KindRetraction, Entity: "AlderBridge", Retracts: "ed-1"},
			},
		})
		if ans.Status != "not_found" || ans.Contradiction {
			t.Fatalf("expected not_found when conflicting edition is retracted, got %+v", ans)
		}
	})

	t.Run("disambiguate_skips_retraction_record", func(t *testing.T) {
		ans := evaluatePayload(ReaderPromptPayload{
			Rule:      "disambiguate",
			Target:    "Springfield",
			Qualifier: "Illinois",
			Records: []BookRecord{
				{RecordID: "ret-1", Kind: KindRetraction, Entity: "Springfield", Qualifier: "Illinois", Retracts: "rec-1"},
			},
		})
		if ans.Status != "not_found" {
			t.Fatalf("expected not_found when only KindRetraction matches Entity/Qualifier, got %+v", ans)
		}
	})
}

func TestReaderBudgetValidation(t *testing.T) {
	invalid := []ReaderBudget{
		{},
		{MaxContextBytes: 0, MaxInputTokens: 100, MaxOutputTokens: 100, MaxCandidates: 4},
		{MaxContextBytes: 100, MaxInputTokens: 0, MaxOutputTokens: 100, MaxCandidates: 4},
		{MaxContextBytes: 100, MaxInputTokens: 100, MaxOutputTokens: -1, MaxCandidates: 4},
		{MaxContextBytes: 100, MaxInputTokens: 100, MaxOutputTokens: 100, MaxCandidates: -2},
	}
	for i, b := range invalid {
		if err := b.Validate(); err == nil {
			t.Fatalf("case %d: expected Validate error for %+v", i, b)
		}
		if _, _, err := NewModelStack(b); err == nil {
			t.Fatalf("case %d: expected NewModelStack error for %+v", i, b)
		}
		if _, err := PackBoundedContext(ReaderPromptPayload{QueryID: "q1"}, b); err == nil {
			t.Fatalf("case %d: expected PackBoundedContext error for %+v", i, b)
		}
	}
}

func TestConnectQueryValidation(t *testing.T) {
	invalid := []ConnectQuery{
		{ID: "", Rule: "min", Parts: []ConnectPart{{Book: 1, Value: 10}}},
		{ID: "q-nil-parts", Rule: "min", Parts: nil},
		{ID: "q-bad-rule", Rule: "avg", Parts: []ConnectPart{{Book: 1, Value: 10}}},
	}
	for i, q := range invalid {
		if err := q.Validate(); err == nil {
			t.Fatalf("case %d: expected ConnectQuery.Validate error for %+v", i, q)
		}
		if _, err := buildEvalCases([]ConnectQuery{q}); err == nil {
			t.Fatalf("case %d: expected buildEvalCases error for %+v", i, q)
		}
	}

	tmp := t.TempDir()
	connectDir := filepath.Join(tmp, "connect", "learn")
	if err := os.MkdirAll(connectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	badJSON, _ := json.Marshal([]ConnectQuery{{ID: "q1", Rule: "invalid", Parts: []ConnectPart{{Book: 1, Value: 1}}}})
	if err := os.WriteFile(filepath.Join(connectDir, "test.json"), badJSON, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConnectQueries(tmp); err == nil {
		t.Fatalf("expected LoadConnectQueries to reject invalid rule")
	}
}

func TestVerifyTestdataHardening(t *testing.T) {
	if _, err := VerifyTestdata(""); err == nil {
		t.Fatalf("expected VerifyTestdata to reject empty directory")
	}
	if _, err := LoadConnectQueries(""); err == nil {
		t.Fatalf("expected LoadConnectQueries to reject empty directory")
	}

	t.Run("rejects_path_traversal", func(t *testing.T) {
		tmp := t.TempDir()
		sums := fmt.Sprintf("%s  ../escape.txt\n", strings.Repeat("a", 64))
		if err := os.WriteFile(filepath.Join(tmp, "SHA256SUMS"), []byte(sums), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyTestdata(tmp); err == nil {
			t.Fatalf("expected VerifyTestdata to reject path traversal in SHA256SUMS")
		}
	})

	t.Run("rejects_missing_manifest_in_sha256sums", func(t *testing.T) {
		tmp := t.TempDir()
		data := []byte("hello")
		if err := os.WriteFile(filepath.Join(tmp, "a.txt"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		m := FixtureManifest{
			Schema: "test",
			Files:  []FixtureFileEntry{{Path: "a.txt", Bytes: int64(len(data)), SHA256: sha256Hex(data)}},
		}
		mBytes, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(tmp, "MANIFEST.json"), mBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		sums := fmt.Sprintf("%s  a.txt\n", sha256Hex(data))
		if err := os.WriteFile(filepath.Join(tmp, "SHA256SUMS"), []byte(sums), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyTestdata(tmp); err == nil {
			t.Fatalf("expected VerifyTestdata to fail when SHA256SUMS omits MANIFEST.json")
		}
	})

	t.Run("rejects_symlink", func(t *testing.T) {
		tmp := t.TempDir()
		target := filepath.Join(tmp, "real.txt")
		if err := os.WriteFile(target, []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(tmp, "link.txt")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink not supported: %v", err)
		}
		sums := fmt.Sprintf("%s  link.txt\n", sha256Hex([]byte("hello")))
		if err := os.WriteFile(filepath.Join(tmp, "SHA256SUMS"), []byte(sums), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyTestdata(tmp); err == nil {
			t.Fatalf("expected VerifyTestdata to reject symlink entry")
		}
	})
}

func TestCountUniqueValidCitationsDeduplicates(t *testing.T) {
	cands := []BookRecord{{RecordID: "rec-1"}, {RecordID: "rec-2"}}
	uniqTotal, uniqValid := countUniqueValidCitations([]string{"rec-1", "rec-1", "rec-1"}, cands)
	if uniqTotal != 1 || uniqValid != 1 {
		t.Fatalf("expected deduplicated (1, 1), got (%d, %d)", uniqTotal, uniqValid)
	}
}

func TestAllowedImportsOnly(t *testing.T) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	allowedNonStd := map[string]bool{
		"github.com/WillBeebe/cogitamus/lab/resilience/model": true,
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") {
			continue
		}
		isTestFile := strings.HasSuffix(ent.Name(), "_test.go")
		fileAST, err := parser.ParseFile(fset, ent.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse imports of %s: %v", ent.Name(), err)
		}
		for _, imp := range fileAST.Imports {
			pathVal := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(pathVal, "sealed") {
				t.Fatalf("%s imports forbidden sealed package %q", ent.Name(), pathVal)
			}
			if pathVal == "math/rand" || pathVal == "math/rand/v2" {
				t.Fatalf("%s imports forbidden global math/rand package %q", ent.Name(), pathVal)
			}
			if strings.Contains(pathVal, ".") {
				if isTestFile && pathVal == "github.com/WillBeebe/cogitamus/lab/resilience/transfer/books" {
					continue
				}
				if !allowedNonStd[pathVal] {
					t.Fatalf("%s imports disallowed non-stdlib package %q", ent.Name(), pathVal)
				}
			}
		}
	}
}
