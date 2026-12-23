package books

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
)

// DefaultScales are the required scaling tiers: 1 -> 1,000 -> 10,000 books.
var DefaultScales = []int{1, 1000, 10000}

// BytesMetrics reports corpus, index, and reader context bytes at one scale.
type BytesMetrics struct {
	CorpusBytes          int64   `json:"corpus_bytes"`
	IndexBytes           int64   `json:"index_bytes"`
	FixedContextCapBytes int     `json:"fixed_context_cap_bytes"`
	AvgContextBytes      float64 `json:"avg_context_bytes"`
	MaxContextBytes      int     `json:"max_context_bytes"`
}

// VisitMetrics reports candidate posting visits per query at one scale.
type VisitMetrics struct {
	TotalVisits       int     `json:"total_visits"`
	AvgVisitsPerQuery float64 `json:"avg_visits_per_query"`
	MaxVisitsPerQuery int     `json:"max_visits_per_query"`
}

// LatencyMetrics reports query latency (retrieval + AuditedInvoker) at one scale.
type LatencyMetrics struct {
	TotalQueryMs float64 `json:"total_query_ms"`
	AvgQueryMs   float64 `json:"avg_query_ms"`
	P95QueryMs   float64 `json:"p95_query_ms"`
	MaxQueryMs   float64 `json:"max_query_ms"`
}

// CitationMetrics reports citation accuracy and coverage at one scale.
type CitationMetrics struct {
	TotalCitations    int     `json:"total_citations"`
	ValidCitations    int     `json:"valid_citations"`
	ExpectedHit       int     `json:"expected_hit"`
	ExpectedTotal     int     `json:"expected_total"`
	CitationPrecision float64 `json:"citation_precision"`
}

// CategorySummary aggregates pass/fail counts for one workload category.
type CategorySummary struct {
	Category string  `json:"category"`
	Total    int     `json:"total"`
	Passed   int     `json:"passed"`
	PassRate float64 `json:"pass_rate"`
}

// AuditSummary mirrors AuditedInvoker stats for one scale.
type AuditSummary struct {
	ModelID      string `json:"model_id"`
	Calls        int    `json:"calls"`
	Succeeded    int    `json:"succeeded"`
	Failed       int    `json:"failed"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	TotalTokens  int    `json:"total_tokens"`
}

// ScaleMetrics holds all separated measurements for a single book scale.
type ScaleMetrics struct {
	Scale           int               `json:"scale"`
	QueryCount      int               `json:"query_count"`
	PassedQueries   int               `json:"passed_queries"`
	Bytes           BytesMetrics      `json:"bytes"`
	Indexing        IndexStats        `json:"indexing"`
	CandidateVisits VisitMetrics      `json:"candidate_visits"`
	Latency         LatencyMetrics    `json:"latency"`
	Citations       CitationMetrics   `json:"citations"`
	Categories      []CategorySummary `json:"categories"`
	Audit           AuditSummary      `json:"audit"`
}

// ScaleReport is the top-level artifact written to results/books_scale.json.
type ScaleReport struct {
	Schema            string           `json:"schema"`
	FixtureManifest   *FixtureManifest `json:"fixture_manifest"`
	FixedReaderBudget ReaderBudget     `json:"fixed_reader_budget"`
	ConnectQueryCount int              `json:"connect_query_count"`
	Scales            []ScaleMetrics   `json:"scales"`
}

type evalCase struct {
	ID            string
	Category      string
	Rule          string
	Target        string
	Qualifier     string
	Ask           string
	SearchTerms   []string
	ExpectedValue int
	ExpectStatus  string
	ExpectCites   int
}

// RunScaleSuite executes the 1 -> 1,000 -> 10,000 multi-room books scaling suite
// with a strictly fixed ReaderBudget via ModelDirectory + AuditedInvoker.
func RunScaleSuite(ctx context.Context, testdataDir string) (*ScaleReport, error) {
	manifest, err := VerifyTestdata(testdataDir)
	if err != nil {
		return nil, fmt.Errorf("verify testdata: %w", err)
	}
	connectQueries, err := LoadConnectQueries(testdataDir)
	if err != nil {
		return nil, fmt.Errorf("load connect queries: %w", err)
	}
	budget := DefaultReaderBudget()

	report := &ScaleReport{
		Schema:            "cogitamus/resilience/transfer/books-scale-report/v1",
		FixtureManifest:   manifest,
		FixedReaderBudget: budget,
		ConnectQueryCount: len(connectQueries),
		Scales:            make([]ScaleMetrics, 0, len(DefaultScales)),
	}

	cases, err := buildEvalCases(connectQueries)
	if err != nil {
		return nil, fmt.Errorf("build eval cases: %w", err)
	}
	for _, scale := range DefaultScales {
		sm, err := runSingleScale(ctx, scale, connectQueries, cases, budget)
		if err != nil {
			return nil, fmt.Errorf("scale %d: %w", scale, err)
		}
		report.Scales = append(report.Scales, sm)
	}
	return report, nil
}

func buildEvalCases(connectQueries []ConnectQuery) ([]evalCase, error) {
	cases := make([]evalCase, 0, len(connectQueries)+5)
	// Real queries from testdata/connect/learn/test.json (multi-room two-room joins).
	for i, q := range connectQueries {
		if err := q.Validate(); err != nil {
			return nil, fmt.Errorf("connectQueries[%d]: %w", i, err)
		}
		best := q.Parts[0].Value
		terms := make([]string, 0, len(q.Parts))
		for pi, p := range q.Parts {
			terms = append(terms, fmt.Sprintf("%s_part_%d", q.ID, pi+1))
			if q.Rule == "min" && p.Value < best {
				best = p.Value
			}
			if q.Rule == "max" && p.Value > best {
				best = p.Value
			}
		}
		cases = append(cases, evalCase{
			ID:            q.ID,
			Category:      "connect_real",
			Rule:          q.Rule,
			Ask:           q.Ask,
			SearchTerms:   terms,
			ExpectedValue: best,
			ExpectStatus:  "ok",
			ExpectCites:   len(q.Parts),
		})
	}

	// Deterministic multi-room edge cases:
	cases = append(cases,
		evalCase{
			ID:            "ambig-springfield-il",
			Category:      "ambiguous_name",
			Rule:          "disambiguate",
			Target:        "Springfield",
			Qualifier:     "Illinois",
			Ask:           "When was Springfield (Illinois) settled?",
			SearchTerms:   []string{"Springfield", "Illinois"},
			ExpectedValue: 1819,
			ExpectStatus:  "ok",
			ExpectCites:   1,
		},
		evalCase{
			ID:            "ambig-springfield-ma",
			Category:      "ambiguous_name",
			Rule:          "disambiguate",
			Target:        "Springfield",
			Qualifier:     "Massachusetts",
			Ask:           "When was Springfield (Massachusetts) founded?",
			SearchTerms:   []string{"Springfield", "Massachusetts"},
			ExpectedValue: 1636,
			ExpectStatus:  "ok",
			ExpectCites:   1,
		},
		evalCase{
			ID:            "join-meridian-observatory",
			Category:      "two_room_join",
			Rule:          "max",
			Target:        "MeridianObservatory",
			Ask:           "What is the largest aperture across MeridianObservatory North and South domes?",
			SearchTerms:   []string{"MeridianObservatory"},
			ExpectedValue: 104,
			ExpectStatus:  "ok",
			ExpectCites:   2,
		},
		evalCase{
			ID:            "contradiction-alderbridge",
			Category:      "contradictory_edition",
			Rule:          "contradiction",
			Target:        "AlderBridge",
			Ask:           "Detect contradictory editions for AlderBridge completion year.",
			SearchTerms:   []string{"AlderBridge"},
			ExpectedValue: 1889,
			ExpectStatus:  "contradiction",
			ExpectCites:   2,
		},
		evalCase{
			ID:            "retraction-veridiancanal",
			Category:      "retraction",
			Rule:          "retraction",
			Target:        "VeridianCanal",
			Ask:           "Check whether the VeridianCanal opening claim has been retracted.",
			SearchTerms:   []string{"VeridianCanal"},
			ExpectedValue: 0,
			ExpectStatus:  "retracted",
			ExpectCites:   1,
		},
	)
	return cases, nil
}

func runSingleScale(ctx context.Context, scale int, connectQueries []ConnectQuery, cases []evalCase, budget ReaderBudget) (ScaleMetrics, error) {
	corpus, indexStats, err := BuildCorpus(scale, connectQueries)
	if err != nil {
		return ScaleMetrics{}, err
	}
	_, invoker, err := NewModelStack(budget)
	if err != nil {
		return ScaleMetrics{}, err
	}

	var (
		totalContextBytes int
		maxContextBytes   int
		totalVisits       int
		maxVisits         int
		latenciesMs       = make([]float64, 0, len(cases))
		totalLatencyMs    float64
		maxLatencyMs      float64
		totalCites        int
		validCites        int
		expectedHit       int
		expectedTotal     int
		passedQueries     int
	)

	catOrder := []string{"connect_real", "ambiguous_name", "two_room_join", "contradictory_edition", "retraction"}
	catTotal := make(map[string]int, len(catOrder))
	catPassed := make(map[string]int, len(catOrder))

	for _, tc := range cases {
		catTotal[tc.Category]++
		expectedTotal += tc.ExpectCites

		qStart := time.Now()
		candidates, visits := corpus.Search(tc.SearchTerms, budget.MaxCandidates)
		payload := ReaderPromptPayload{
			QueryID:   tc.ID,
			Category:  tc.Category,
			Rule:      tc.Rule,
			Target:    tc.Target,
			Qualifier: tc.Qualifier,
			Ask:       tc.Ask,
			Records:   candidates,
		}
		packed, err := PackBoundedContext(payload, budget)
		if err != nil {
			return ScaleMetrics{}, fmt.Errorf("pack context for %s: %w", tc.ID, err)
		}
		reply, err := invoker.Invoke(ctx, model.Invocation{
			Prompt:          string(packed),
			RequireJSON:     true,
			MaxOutputTokens: budget.MaxOutputTokens,
		})
		qMs := float64(time.Since(qStart).Nanoseconds()) / 1e6
		if err != nil {
			return ScaleMetrics{}, fmt.Errorf("invoke reader for %s: %w", tc.ID, err)
		}

		var ans ReaderAnswer
		if err := json.Unmarshal(reply.ParsedJSON, &ans); err != nil {
			return ScaleMetrics{}, fmt.Errorf("unmarshal reader answer for %s: %w", tc.ID, err)
		}

		totalContextBytes += len(packed)
		if len(packed) > maxContextBytes {
			maxContextBytes = len(packed)
		}
		totalVisits += visits
		if visits > maxVisits {
			maxVisits = visits
		}
		latenciesMs = append(latenciesMs, qMs)
		totalLatencyMs += qMs
		if qMs > maxLatencyMs {
			maxLatencyMs = qMs
		}

		// Verify deduplicated citations against retrieved candidate set.
		totalForQuery, validForQuery := countUniqueValidCitations(ans.Citations, candidates)
		totalCites += totalForQuery
		validCites += validForQuery
		if validForQuery >= tc.ExpectCites {
			expectedHit += tc.ExpectCites
		} else {
			expectedHit += validForQuery
		}

		ok := ans.Status == tc.ExpectStatus &&
			ans.AnswerValue == tc.ExpectedValue &&
			validForQuery >= tc.ExpectCites
		if ok {
			passedQueries++
			catPassed[tc.Category]++
		}
	}

	slices.Sort(latenciesMs)
	p95Idx := int(float64(len(latenciesMs)-1) * 0.95)
	p95Ms := latenciesMs[p95Idx]

	categories := make([]CategorySummary, 0, len(catOrder))
	for _, cat := range catOrder {
		tot := catTotal[cat]
		pass := catPassed[cat]
		rate := 0.0
		if tot > 0 {
			rate = float64(pass) / float64(tot)
		}
		categories = append(categories, CategorySummary{
			Category: cat,
			Total:    tot,
			Passed:   pass,
			PassRate: rate,
		})
	}

	precision := 0.0
	if totalCites > 0 {
		precision = float64(validCites) / float64(totalCites)
	}
	auditStats := invoker.Stats()

	return ScaleMetrics{
		Scale:         scale,
		QueryCount:    len(cases),
		PassedQueries: passedQueries,
		Bytes: BytesMetrics{
			CorpusBytes:          indexStats.CorpusBytes,
			IndexBytes:           indexStats.IndexBytes,
			FixedContextCapBytes: budget.MaxContextBytes,
			AvgContextBytes:      float64(totalContextBytes) / float64(len(cases)),
			MaxContextBytes:      maxContextBytes,
		},
		Indexing: indexStats,
		CandidateVisits: VisitMetrics{
			TotalVisits:       totalVisits,
			AvgVisitsPerQuery: float64(totalVisits) / float64(len(cases)),
			MaxVisitsPerQuery: maxVisits,
		},
		Latency: LatencyMetrics{
			TotalQueryMs: totalLatencyMs,
			AvgQueryMs:   totalLatencyMs / float64(len(cases)),
			P95QueryMs:   p95Ms,
			MaxQueryMs:   maxLatencyMs,
		},
		Citations: CitationMetrics{
			TotalCitations:    totalCites,
			ValidCitations:    validCites,
			ExpectedHit:       expectedHit,
			ExpectedTotal:     expectedTotal,
			CitationPrecision: precision,
		},
		Categories: categories,
		Audit: AuditSummary{
			ModelID:      invoker.Card().Identity.ID,
			Calls:        auditStats.Calls,
			Succeeded:    auditStats.Succeeded,
			Failed:       auditStats.Failed,
			InputTokens:  auditStats.InputTokens,
			OutputTokens: auditStats.OutputTokens,
			TotalTokens:  auditStats.TotalTokens,
		},
	}, nil
}

func countUniqueValidCitations(citations []string, candidates []BookRecord) (uniqueTotal, uniqueValid int) {
	candIDs := make(map[string]struct{}, len(candidates))
	for _, c := range candidates {
		candIDs[c.RecordID] = struct{}{}
	}
	seen := make(map[string]struct{}, len(citations))
	for _, cite := range citations {
		if _, dup := seen[cite]; dup {
			continue
		}
		seen[cite] = struct{}{}
		uniqueTotal++
		if _, ok := candIDs[cite]; ok {
			uniqueValid++
		}
	}
	return uniqueTotal, uniqueValid
}

// WriteResults writes books_scale.json, report.md, and SHA256SUMS into resultsDir.
func WriteResults(resultsDir string, report *ScaleReport) error {
	if err := os.MkdirAll(resultsDir, 0o755); err != nil {
		return fmt.Errorf("mkdir results dir: %w", err)
	}

	jsonBytes, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal books_scale.json: %w", err)
	}
	jsonBytes = append(jsonBytes, '\n')
	jsonPath := filepath.Join(resultsDir, "books_scale.json")
	if err := os.WriteFile(jsonPath, jsonBytes, 0o644); err != nil {
		return fmt.Errorf("write books_scale.json: %w", err)
	}

	mdBytes := []byte(RenderMarkdownReport(report))
	mdPath := filepath.Join(resultsDir, "report.md")
	if err := os.WriteFile(mdPath, mdBytes, 0o644); err != nil {
		return fmt.Errorf("write report.md: %w", err)
	}

	jsonSum := sha256.Sum256(jsonBytes)
	mdSum := sha256.Sum256(mdBytes)
	sumsContent := fmt.Sprintf("%s  books_scale.json\n%s  report.md\n",
		hex.EncodeToString(jsonSum[:]),
		hex.EncodeToString(mdSum[:]),
	)
	sumsPath := filepath.Join(resultsDir, "SHA256SUMS")
	if err := os.WriteFile(sumsPath, []byte(sumsContent), 0o644); err != nil {
		return fmt.Errorf("write SHA256SUMS: %w", err)
	}
	return nil
}

// RenderMarkdownReport formats a human-readable summary of the scaling run.
func RenderMarkdownReport(r *ScaleReport) string {
	var b strings.Builder
	b.WriteString("# Pkg 12 Multi-Room Books Transfer & Scaling Report\n\n")
	fmt.Fprintf(&b, "- Schema: `%s`\n", r.Schema)
	fmt.Fprintf(&b, "- Fixture source: `%s` @ `%s`\n", r.FixtureManifest.SourceRepo, r.FixtureManifest.SourceRev)
	fmt.Fprintf(&b, "- Real connect queries loaded: `%d`\n", r.ConnectQueryCount)
	fmt.Fprintf(&b, "- Fixed reader context budget: `max_context_bytes=%d`, `max_input_tokens=%d`, `max_output_tokens=%d`, `max_candidates=%d`\n\n",
		r.FixedReaderBudget.MaxContextBytes,
		r.FixedReaderBudget.MaxInputTokens,
		r.FixedReaderBudget.MaxOutputTokens,
		r.FixedReaderBudget.MaxCandidates,
	)

	b.WriteString("## Scaling Summary (1 -> 1,000 -> 10,000 Books)\n\n")
	b.WriteString("| Scale | Passed | Corpus Bytes | Index Bytes | Index Build (ms) | Max Ctx Bytes (Cap) | Avg Visits | Avg Latency (ms) | Citations (Valid/Total) | Audit Calls (OK/Total) |\n")
	b.WriteString("| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, s := range r.Scales {
		fmt.Fprintf(&b, "| %d | %d/%d | %d | %d | %.3f | %d (%d) | %.2f | %.3f | %d/%d (%.1f%%) | %d/%d |\n",
			s.Scale,
			s.PassedQueries, s.QueryCount,
			s.Bytes.CorpusBytes,
			s.Bytes.IndexBytes,
			s.Indexing.BuildMs,
			s.Bytes.MaxContextBytes, s.Bytes.FixedContextCapBytes,
			s.CandidateVisits.AvgVisitsPerQuery,
			s.Latency.AvgQueryMs,
			s.Citations.ValidCitations, s.Citations.TotalCitations, s.Citations.CitationPrecision*100,
			s.Audit.Succeeded, s.Audit.Calls,
		)
	}

	b.WriteString("\n## Workload Categories\n\n")
	b.WriteString("| Scale | Category | Passed | Total | Pass Rate |\n")
	b.WriteString("| ---: | :--- | ---: | ---: | ---: |\n")
	for _, s := range r.Scales {
		for _, c := range s.Categories {
			fmt.Fprintf(&b, "| %d | `%s` | %d | %d | %.1f%% |\n",
				s.Scale, c.Category, c.Passed, c.Total, c.PassRate*100,
			)
		}
	}
	return b.String()
}
