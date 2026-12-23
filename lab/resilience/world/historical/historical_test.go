package historical_test

import (
	"bytes"
	"errors"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
)

func TestVerifyTestdataAndNegativeCases(t *testing.T) {
	v, err := historical.VerifyTestdata(historical.DefaultTestdataDir)
	if err != nil {
		t.Fatalf("VerifyTestdata: %v", err)
	}
	if v.ManifestSHA256 != spec.HistoricalManifestSHA256 {
		t.Fatalf("ManifestSHA256 = %s, want %s", v.ManifestSHA256, spec.HistoricalManifestSHA256)
	}
	if v.VerifiedFiles != spec.HistoricalFileCount || len(v.Checksums) != spec.HistoricalFileCount {
		t.Fatalf("VerifiedFiles=%d Checksums=%d, want %d", v.VerifiedFiles, len(v.Checksums), spec.HistoricalFileCount)
	}

	if _, err := historical.VerifyTestdata(""); !errors.Is(err, historical.ErrInvalidArchive) {
		t.Fatalf("expected ErrInvalidArchive for empty path, got %v", err)
	}

	// Copy testdata into a temp directory for tamper tests without modifying checked-in testdata.
	t.Run("tamper_manifest", func(t *testing.T) {
		tmp := copyTreeToTemp(t, historical.DefaultTestdataDir)
		p := filepath.Join(tmp, "MANIFEST.json")
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, append(raw, ' '), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := historical.VerifyTestdata(tmp); !errors.Is(err, spec.ErrManifestMismatch) {
			t.Fatalf("expected ErrManifestMismatch, got %v", err)
		}
	})

	t.Run("tamper_sha256sums", func(t *testing.T) {
		tmp := copyTreeToTemp(t, historical.DefaultTestdataDir)
		p := filepath.Join(tmp, "SHA256SUMS")
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(raw), "\n")
		lines[0] = strings.Repeat("0", 64) + lines[0][64:]
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := historical.VerifyTestdata(tmp); !errors.Is(err, historical.ErrChecksumMismatch) {
			t.Fatalf("expected ErrChecksumMismatch, got %v", err)
		}
	})

	t.Run("tamper_data_file", func(t *testing.T) {
		tmp := copyTreeToTemp(t, historical.DefaultTestdataDir)
		p := filepath.Join(tmp, "visual-memory-transfer", "results.json")
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, bytes.Replace(raw, []byte("14"), []byte("15"), 1), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := historical.VerifyTestdata(tmp); !errors.Is(err, historical.ErrChecksumMismatch) {
			t.Fatalf("expected ErrChecksumMismatch, got %v", err)
		}
	})

	t.Run("missing_data_file", func(t *testing.T) {
		tmp := copyTreeToTemp(t, historical.DefaultTestdataDir)
		if err := os.Remove(filepath.Join(tmp, "memoria-scene", "README.md")); err != nil {
			t.Fatal(err)
		}
		if _, err := historical.VerifyTestdata(tmp); !errors.Is(err, historical.ErrChecksumMismatch) {
			t.Fatalf("expected ErrChecksumMismatch, got %v", err)
		}
	})

	t.Run("unlisted_file", func(t *testing.T) {
		tmp := copyTreeToTemp(t, historical.DefaultTestdataDir)
		if err := os.WriteFile(filepath.Join(tmp, "extra.txt"), []byte("unexpected"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := historical.VerifyTestdata(tmp); !errors.Is(err, historical.ErrInvalidArchive) {
			t.Fatalf("expected ErrInvalidArchive, got %v", err)
		}
	})

	t.Run("symlink_rejected", func(t *testing.T) {
		tmp := copyTreeToTemp(t, historical.DefaultTestdataDir)
		target := filepath.Join(tmp, "visual-memory-transfer", "results.json")
		if err := os.Symlink(target, filepath.Join(tmp, "link.json")); err != nil {
			t.Fatal(err)
		}
		if _, err := historical.VerifyTestdata(tmp); !errors.Is(err, historical.ErrInvalidArchive) {
			t.Fatalf("expected ErrInvalidArchive for symlink, got %v", err)
		}
	})
}

func TestLoadArchiveAndExactHistoricalCounts(t *testing.T) {
	arch, err := historical.LoadArchive(historical.DefaultTestdataDir)
	if err != nil {
		t.Fatalf("LoadArchive: %v", err)
	}

	wantOriginal := historical.StudyResults{
		Writers: []historical.WriterSummary{
			{Model: "qwen", Object: 27, Color: 29, Position: 20, Action: 21, All: 14, Views: 30, Failures: 0},
			{Model: "luna", Object: 29, Color: 30, Position: 30, Action: 28, All: 27, Views: 30, Failures: 0},
		},
		Readers: []historical.ReaderSummary{
			{Memory: "qwen", Correct: 16, Cited: 12, Direct: 7, Lookup: 1, Join: 3, Absent: 5, Failures: 0, Total: 50},
			{Memory: "luna", Correct: 22, Cited: 18, Direct: 9, Lookup: 1, Join: 7, Absent: 5, Failures: 0, Total: 50},
			{Memory: "oracle", Correct: 23, Cited: 16, Direct: 10, Lookup: 1, Join: 7, Absent: 5, Failures: 0, Total: 50},
			{Memory: "empty", Correct: 5, Cited: 5, Direct: 0, Lookup: 0, Join: 0, Absent: 5, Failures: 0, Total: 50},
		},
		Paired: historical.PairedSummary{LunaOnly: 6, QwenOnly: 0, Both: 16, Neither: 28},
	}
	wantHorizontal := historical.StudyResults{
		Writers: []historical.WriterSummary{
			{Model: "qwen", Object: 28, Color: 29, Position: 30, Action: 25, All: 24, Views: 30, Failures: 0},
			{Model: "luna", Object: 28, Color: 30, Position: 30, Action: 27, All: 25, Views: 30, Failures: 0},
		},
		Readers: []historical.ReaderSummary{
			{Memory: "qwen", Correct: 20, Cited: 14, Direct: 8, Lookup: 1, Join: 6, Absent: 5, Failures: 0, Total: 50},
			{Memory: "luna", Correct: 21, Cited: 15, Direct: 9, Lookup: 0, Join: 7, Absent: 5, Failures: 0, Total: 50},
			{Memory: "oracle", Correct: 23, Cited: 16, Direct: 10, Lookup: 1, Join: 7, Absent: 5, Failures: 0, Total: 50},
			{Memory: "empty", Correct: 5, Cited: 5, Direct: 0, Lookup: 0, Join: 0, Absent: 5, Failures: 0, Total: 50},
		},
		Paired: historical.PairedSummary{LunaOnly: 3, QwenOnly: 2, Both: 18, Neither: 27},
	}
	wantReview := historical.StudyResults{
		Writers: []historical.WriterSummary{
			{Model: "qwen", Object: 27, Color: 29, Position: 20, Action: 23, All: 15, Views: 30, Failures: 0},
			{Model: "luna", Object: 27, Color: 29, Position: 24, Action: 25, All: 17, Views: 30, Failures: 0},
		},
		Readers: []historical.ReaderSummary{
			{Memory: "qwen", Correct: 14, Cited: 12, Direct: 7, Lookup: 1, Join: 1, Absent: 5, Failures: 0, Total: 50},
			{Memory: "luna", Correct: 16, Cited: 10, Direct: 8, Lookup: 1, Join: 2, Absent: 5, Failures: 0, Total: 50},
			{Memory: "oracle", Correct: 23, Cited: 16, Direct: 10, Lookup: 1, Join: 7, Absent: 5, Failures: 0, Total: 50},
			{Memory: "empty", Correct: 5, Cited: 5, Direct: 0, Lookup: 0, Join: 0, Absent: 5, Failures: 0, Total: 50},
		},
		Paired: historical.PairedSummary{LunaOnly: 2, QwenOnly: 0, Both: 14, Neither: 34},
	}

	checks := []struct {
		id   historical.StudyID
		want historical.StudyResults
	}{
		{historical.StudyOriginal, wantOriginal},
		{historical.StudyHorizontal, wantHorizontal},
		{historical.StudyReview, wantReview},
	}
	for _, tc := range checks {
		st, err := arch.Study(tc.id)
		if err != nil {
			t.Fatalf("arch.Study(%s): %v", tc.id, err)
		}
		if !reflect.DeepEqual(st.Results, tc.want) {
			t.Fatalf("study %s results.json = %+v, want %+v", tc.id, st.Results, tc.want)
		}
		computed, err := historical.ComputeStudyResults(st)
		if err != nil {
			t.Fatalf("ComputeStudyResults(%s): %v", tc.id, err)
		}
		if !reflect.DeepEqual(computed, tc.want) {
			t.Fatalf("study %s computed = %+v, want %+v", tc.id, computed, tc.want)
		}
	}

	// Verify original luna-join-results.json counts.
	orig, err := arch.Study(historical.StudyOriginal)
	if err != nil {
		t.Fatal(err)
	}
	wantJoins := []historical.JoinSummary{
		{Reader: "qwen", Memory: "qwen", Correct: 3, Cited: 3, Failures: 0, Total: 15},
		{Reader: "qwen", Memory: "luna", Correct: 7, Cited: 5, Failures: 0, Total: 15},
		{Reader: "qwen", Memory: "oracle", Correct: 7, Cited: 5, Failures: 0, Total: 15},
		{Reader: "luna", Memory: "qwen", Correct: 12, Cited: 9, Failures: 0, Total: 15},
		{Reader: "luna", Memory: "luna", Correct: 15, Cited: 14, Failures: 0, Total: 15},
		{Reader: "luna", Memory: "oracle", Correct: 15, Cited: 10, Failures: 0, Total: 15},
	}
	gotJoins, err := historical.ComputeJoinResults(orig)
	if err != nil {
		t.Fatalf("ComputeJoinResults: %v", err)
	}
	if !slices.Equal(gotJoins, wantJoins) || !slices.Equal(orig.LunaJoinResults, wantJoins) {
		t.Fatalf("luna-join counts got=%+v recorded=%+v want=%+v", gotJoins, orig.LunaJoinResults, wantJoins)
	}

	// Verify review-receipts.json proposal and fallback counts.
	rev, err := arch.Study(historical.StudyReview)
	if err != nil {
		t.Fatal(err)
	}
	revSummary, err := historical.SummarizeReviewReceipts(rev)
	if err != nil {
		t.Fatalf("SummarizeReviewReceipts: %v", err)
	}
	wantRevSummary := []historical.ReviewReceiptSummary{
		{Reviewer: "qwen", Total: 30, Changed: 2, Retained: 28, Failures: 0, FallbackUsed: 0},
		{Reviewer: "luna", Total: 30, Changed: 10, Retained: 20, Failures: 4, FallbackUsed: 4},
	}
	if !slices.Equal(revSummary, wantRevSummary) {
		t.Fatalf("SummarizeReviewReceipts = %+v, want %+v", revSummary, wantRevSummary)
	}
}

func TestMemoriaSceneSessionAndFariMapping(t *testing.T) {
	if historical.LegacySceneDepth != 8 || fari.Depth != 8 {
		t.Fatalf("unexpected scene depth %d/%d", historical.LegacySceneDepth, fari.Depth)
	}

	// Verify memoria/scene 8-entry session semantics: abstention advances time,
	// no substitution in Find, eviction after 8 turns, and Clear().
	var a, b historical.LegacySceneSession
	mug := historical.RawSceneRecord{Object: "mug", Color: "blue", Action: "held"}
	a.Remember(mug)
	a.Remember(historical.RawSceneRecord{Object: "phone", Position: "right"})
	a.Remember(historical.RawSceneRecord{Object: "not an object", Color: "private words", Action: "unknown"})
	if _, ok := a.Recall(0); ok {
		t.Fatal("abstention reused prior scene")
	}
	if e, ok := a.Recall(1); !ok || e.Position != "right" || e.Color != "" {
		t.Fatalf("Recall(1) = (%+v, %v)", e, ok)
	}
	if e, ok := a.Find("mug"); !ok || e != mug {
		t.Fatalf("Find(mug) = (%+v, %v)", e, ok)
	}
	if _, ok := a.Find("book"); ok {
		t.Fatal("Find(book) substituted another object")
	}
	if _, ok := a.Find(spec.Unknown); ok {
		t.Fatal("Find(unknown) must return false")
	}

	// Map into fari.Session and verify exact slot parity across all 8 entries.
	fs, err := a.ToFariSession()
	if err != nil {
		t.Fatalf("ToFariSession: %v", err)
	}
	if got, ok := fs.Recall(0); ok || got.Object != spec.Unknown {
		t.Fatalf("fari.Session.Recall(0) = (%+v, %v), want unknown/false", got, ok)
	}
	if got, ok := fs.Recall(1); !ok || got.Object != "phone" || got.Horizontal != "right" || got.Vertical != spec.Unknown {
		t.Fatalf("fari.Session.Recall(1) = (%+v, %v)", got, ok)
	}
	if got, ok := fs.Find("mug"); !ok || got.Object != "mug" || got.Color != "blue" || got.Action != "held" {
		t.Fatalf("fari.Session.Find(mug) = (%+v, %v)", got, ok)
	}

	// Evict mug by pushing 6 more entries (total 9 turns).
	for range historical.LegacySceneDepth - 2 {
		a.Remember(historical.RawSceneRecord{Color: "red", Position: "bottom"})
	}
	if _, ok := a.Find("mug"); ok {
		t.Fatal("mug should have expired after Depth=8 entries")
	}
	fsEvicted, err := a.ToFariSession()
	if err != nil {
		t.Fatalf("ToFariSession after eviction: %v", err)
	}
	if _, ok := fsEvicted.Find("mug"); ok {
		t.Fatal("fari.Session retained evicted mug")
	}
	if got, ok := fsEvicted.Recall(0); !ok || got.Color != "red" || got.Horizontal != spec.Unknown || got.Vertical != "bottom" {
		t.Fatalf("fari.Session.Recall(0) after bottom entry = (%+v, %v)", got, ok)
	}

	a.Clear()
	if a != b {
		t.Fatal("Clear did not zero session")
	}

	// Verify failed enrollment turn preserves turn alignment (abstention slot).
	partialMem := historical.RawMemory{
		History: 1,
		Writer:  "qwen",
		Entries: []historical.RawMemoryEntry{
			{Observation: 1, RawSceneRecord: historical.RawSceneRecord{Object: "mug", Color: "red", Position: "left", Action: "still"}},
			{Observation: 3, RawSceneRecord: historical.RawSceneRecord{Object: "book", Color: "blue", Position: "right", Action: "moving"}},
		},
	}
	legPartial, fariPartial, err := historical.ReplayMemoryIntoSessions(partialMem)
	if err != nil {
		t.Fatalf("ReplayMemoryIntoSessions(partial): %v", err)
	}
	if _, ok := legPartial.Recall(1); ok {
		t.Fatal("skipped turn 2 must remain abstained in LegacySceneSession")
	}
	if _, ok := fariPartial.Recall(1); ok {
		t.Fatal("skipped turn 2 must remain abstained in fari.Session")
	}
	if got, ok := fariPartial.Recall(2); !ok || got.Object != "mug" {
		t.Fatalf("turn 1 shifted after skipped turn 2: (%+v, %v)", got, ok)
	}
	slotEsts, err := legPartial.ToSpecEstimates("ep-partial-h1", 3, spec.RolePrimary, "p", map[int]string{
		1: "obs-partial-h1-t1",
		3: "obs-partial-h1-t3",
	})
	if err != nil {
		t.Fatalf("ToSpecEstimates(partial): %v", err)
	}
	if slotEsts[1].Status != spec.StatusAbstained || len(slotEsts[1].SourceRefs) != 0 {
		t.Fatalf("skipped turn 2 spec.Estimate = %+v, want abstained with empty refs", slotEsts[1])
	}
	if slotEsts[2].Status != spec.StatusTentative || slotEsts[2].Object != "mug" {
		t.Fatalf("turn 1 spec.Estimate = %+v, want mug tentative", slotEsts[2])
	}
}

func TestMemoriaSceneArchiveVocabParity(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(historical.DefaultTestdataDir, "memoria-scene", "session.go"))
	if err != nil {
		t.Fatalf("read memoria-scene/session.go: %v", err)
	}
	src := string(raw)
	if !strings.Contains(src, "const Depth = 8") {
		t.Fatal("memoria-scene/session.go missing const Depth = 8")
	}
	for _, tc := range []struct {
		name string
		vals []string
	}{
		{"objects", fari.Objects()},
		{"colors", fari.Colors()},
		{"positions", fari.Positions()},
		{"actions", fari.Actions()},
	} {
		wantLiteral := `strings.Fields("` + strings.Join(tc.vals, " ") + `")`
		if !strings.Contains(src, wantLiteral) {
			t.Fatalf("memoria-scene/session.go %s vocabulary mismatch vs fari/spec", tc.name)
		}
	}
}

func TestPositionCollapseAndContractReconstruction(t *testing.T) {
	// Unit checks for ClassifyPositionCollapse and fari.SplitPosition/PackEstimate.
	posCases := []struct {
		truth string
		est   string
		mode  historical.PositionCollapseMode
		h, v  string
	}{
		{"left", "left", historical.PositionExactMatch, "left", spec.Unknown},
		{"left", "bottom", historical.PositionAxisCollapsed, spec.Unknown, "bottom"},
		{"right", "bottom", historical.PositionAxisCollapsed, spec.Unknown, "bottom"},
		{"left", "right", historical.PositionHorizontalWrong, "right", spec.Unknown},
		{"top", "bottom", historical.PositionVerticalWrong, spec.Unknown, "bottom"},
		{"center", "", historical.PositionAbstained, spec.Unknown, spec.Unknown},
	}
	for _, tc := range posCases {
		got, err := historical.ClassifyPositionCollapse(tc.truth, tc.est)
		if err != nil {
			t.Fatalf("ClassifyPositionCollapse(%q,%q): %v", tc.truth, tc.est, err)
		}
		if got.Mode != tc.mode || got.EstimateHorizontal != tc.h || got.EstimateVertical != tc.v {
			t.Fatalf("ClassifyPositionCollapse(%q,%q) = %+v", tc.truth, tc.est, got)
		}
	}
	if _, err := historical.ClassifyPositionCollapse("left", "diagonal"); !errors.Is(err, spec.ErrInvalidVocab) {
		t.Fatalf("expected ErrInvalidVocab for invalid position, got %v", err)
	}

	arch, err := historical.LoadArchive(historical.DefaultTestdataDir)
	if err != nil {
		t.Fatalf("LoadArchive: %v", err)
	}

	// Verify exact position collapse distributions across all 3 studies.
	origStudy, _ := arch.Study(historical.StudyOriginal)
	origCollapse, err := historical.SummarizeStudyPositionCollapse(origStudy)
	if err != nil {
		t.Fatal(err)
	}
	if origCollapse["qwen"][historical.PositionAxisCollapsed] != 10 || origCollapse["qwen"][historical.PositionExactMatch] != 20 {
		t.Fatalf("original qwen collapse = %+v", origCollapse["qwen"])
	}
	if origCollapse["luna"][historical.PositionExactMatch] != 30 || origCollapse["luna"][historical.PositionAxisCollapsed] != 0 {
		t.Fatalf("original luna collapse = %+v", origCollapse["luna"])
	}

	horizStudy, _ := arch.Study(historical.StudyHorizontal)
	horizCollapse, err := historical.SummarizeStudyPositionCollapse(horizStudy)
	if err != nil {
		t.Fatal(err)
	}
	if horizCollapse["qwen"][historical.PositionExactMatch] != 30 || horizCollapse["luna"][historical.PositionExactMatch] != 30 {
		t.Fatalf("horizontal collapse = %+v", horizCollapse)
	}

	revStudy, _ := arch.Study(historical.StudyReview)
	revCollapse, err := historical.SummarizeStudyPositionCollapse(revStudy)
	if err != nil {
		t.Fatal(err)
	}
	if revCollapse["luna"][historical.PositionExactMatch] != 24 ||
		revCollapse["luna"][historical.PositionAxisCollapsed] != 2 ||
		revCollapse["luna"][historical.PositionHorizontalWrong] != 4 {
		t.Fatalf("review luna collapse = %+v", revCollapse["luna"])
	}

	// Reconstruct every study into spec + fari records and verify canonical validation and grading.
	for _, id := range historical.AllStudies() {
		st, err := arch.Study(id)
		if err != nil {
			t.Fatal(err)
		}
		rs, err := historical.ReconstructStudy(st)
		if err != nil {
			t.Fatalf("ReconstructStudy(%s): %v", id, err)
		}
		if len(rs.Histories) != 5 {
			t.Fatalf("study %s histories=%d, want 5", id, len(rs.Histories))
		}
		for _, h := range rs.Histories {
			if len(h.Observations) != 6 || len(h.Probes) != 10 {
				t.Fatalf("study %s history %d obs/probes=%d/%d", id, h.HistoryID, len(h.Observations), len(h.Probes))
			}
			for _, obs := range h.Observations {
				if roots, err := spec.DerivedRoots(h.Observations, obs.ID); err != nil || len(roots) != 1 {
					t.Fatalf("DerivedRoots(%s) = (%v, %v)", obs.ID, roots, err)
				}
				assertCanonicalRoundTrip(t, obs, func(b []byte) error {
					var dst spec.Observation
					return spec.DecodeCanonical(b, &dst)
				})
			}
			for _, arm := range []string{"qwen", "luna", "oracle", "empty"} {
				sess := h.Sessions[arm]
				if len(sess.SlotEstimates) != 8 {
					t.Fatalf("study %s h%d arm %s slots=%d, want 8", id, h.HistoryID, arm, len(sess.SlotEstimates))
				}
				for offset := range historical.LegacySceneDepth {
					legRec, legOK := sess.Legacy.Recall(offset)
					fariRec, fariOK := sess.Fari.Recall(offset)
					if legOK != fariOK {
						t.Fatalf("session parity mismatch (%s,h%d,%s,o%d): %v != %v", id, h.HistoryID, arm, offset, legOK, fariOK)
					}
					wantFari, _, err := historical.ConvertSceneSlot(legRec)
					if err != nil {
						t.Fatal(err)
					}
					if fariRec != wantFari {
						t.Fatalf("session slot mismatch: %+v != %+v", fariRec, wantFari)
					}
					assertCanonicalRoundTrip(t, sess.SlotEstimates[offset], func(b []byte) error {
						var dst spec.Estimate
						return spec.DecodeCanonical(b, &dst)
					})
				}
				for _, recEst := range h.Estimates[arm] {
					assertCanonicalRoundTrip(t, recEst.Estimate, func(b []byte) error {
						var dst spec.Estimate
						return spec.DecodeCanonical(b, &dst)
					})
				}
				for _, ans := range h.Answers[arm] {
					assertCanonicalRoundTrip(t, ans, func(b []byte) error {
						var dst spec.ViewAnswer
						return spec.DecodeCanonical(b, &dst)
					})
				}
			}
			for _, rp := range h.Probes {
				if rp.Resolution.Split != spec.SplitDevelopment {
					t.Fatalf("Resolution.Split = %q, want development", rp.Resolution.Split)
				}
				assertCanonicalRoundTrip(t, rp.Resolution, func(b []byte) error {
					var dst spec.Resolution
					return spec.DecodeCanonical(b, &dst)
				})
			}
		}

		graded, err := historical.GradeReconstructedStudy(rs)
		if err != nil {
			t.Fatalf("GradeReconstructedStudy(%s): %v", id, err)
		}
		if !reflect.DeepEqual(graded, st.Results) {
			t.Fatalf("graded reconstructed study %s = %+v, want %+v", id, graded, st.Results)
		}
		if id == historical.StudyOriginal {
			gradedJoins, err := historical.GradeReconstructedJoins(rs)
			if err != nil {
				t.Fatalf("GradeReconstructedJoins: %v", err)
			}
			if !slices.Equal(gradedJoins, st.LunaJoinResults) {
				t.Fatalf("graded reconstructed joins = %+v, want %+v", gradedJoins, st.LunaJoinResults)
			}
		}
	}
}

func TestAllowedImportsOnly(t *testing.T) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	allowedNonStd := map[string]bool{
		"github.com/WillBeebe/cogitamus/lab/resilience/spec": true,
		"github.com/WillBeebe/cogitamus/lab/resilience/fari": true,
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
				if isTestFile && pathVal == "github.com/WillBeebe/cogitamus/lab/resilience/world/historical" {
					continue
				}
				if !allowedNonStd[pathVal] {
					t.Fatalf("%s imports disallowed non-stdlib package %q", ent.Name(), pathVal)
				}
			}
		}
	}
}

func assertCanonicalRoundTrip(t *testing.T, v interface{ CanonicalJSON() ([]byte, error) }, decode func([]byte) error) {
	t.Helper()
	raw, err := v.CanonicalJSON()
	if err != nil {
		t.Fatalf("CanonicalJSON(%T): %v", v, err)
	}
	if err := decode(raw); err != nil {
		t.Fatalf("DecodeCanonical(%T): %v\nraw=%s", v, err, raw)
	}
}

func copyTreeToTemp(t *testing.T, srcDir string) string {
	t.Helper()
	dstDir := t.TempDir()
	err := filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dstPath, 0o755)
		}
		srcFile, err := os.Open(p)
		if err != nil {
			return err
		}
		defer srcFile.Close()
		dstFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(dstFile, srcFile)
		closeErr := dstFile.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if err != nil {
		t.Fatalf("copyTreeToTemp: %v", err)
	}
	return dstDir
}
