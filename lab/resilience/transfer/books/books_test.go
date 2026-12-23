package books

import (
	"bufio"
	"context"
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
