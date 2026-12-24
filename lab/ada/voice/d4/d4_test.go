package d4

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/memory/c3"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d3"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d4/internal/d4policy"
)

func TestFariSourcePinAndCorpusAgreement(t *testing.T) {
	src, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(src)
	fileSHA := hex.EncodeToString(sum[:])
	if fileSHA != d4policy.SourceSHA256 || fileSHA != PolicySourceSHA256() {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s wrapper=%s (run go generate ./lab/ada/voice/d4/...)",
			fileSHA, d4policy.SourceSHA256, PolicySourceSHA256())
	}

	// 1. IsApprovedStyle Go-vs-Fari equivalence corpus.
	for _, styleID := range []int{0, 1, 2, 3, 4, 5, 10, 99, 100} {
		for _, trait := range []bool{false, true} {
			for _, mimic := range []bool{false, true} {
				want := isApprovedStyleRef(styleID, trait, mimic)
				gotGo := IsApprovedStyle(styleID, trait, mimic)
				gotFari, ferr := d4policy.IsApprovedStyle(uint64(styleID), trait, mimic)
				if ferr != nil {
					t.Fatalf("d4policy.IsApprovedStyle(%d,%v,%v) error: %v", styleID, trait, mimic, ferr)
				}
				if gotGo != want || gotFari != want {
					t.Fatalf("IsApprovedStyle mismatch (%d,%v,%v): go=%v fari=%v want=%v",
						styleID, trait, mimic, gotGo, gotFari, want)
				}
			}
		}
	}
	// Fail-closed checks on negative / out-of-range style IDs.
	if IsApprovedStyle(-1, false, false) {
		t.Fatal("negative style_id must fail closed")
	}
	if IsApprovedStyle(101, false, false) {
		t.Fatal("style_id > 100 must fail closed")
	}

	// 2. OfflineD4Ready & AcceptD4Advancement Go-vs-Fari equivalence corpus.
	for _, clipped := range []int{0, 1, 5} {
		for _, wordErr := range []int{0, 1} {
			for _, extraMS := range []int{0, 12, 40, 41, 100} {
				wantOff := offlineD4ReadyRef(clipped, wordErr, extraMS)
				gotOff := OfflineD4Ready(clipped, wordErr, extraMS)
				fariOff, ferr := d4policy.OfflineD4Ready(uint64(clipped), uint64(wordErr), uint64(extraMS))
				if ferr != nil {
					t.Fatalf("d4policy.OfflineD4Ready error: %v", ferr)
				}
				if gotOff != wantOff || fariOff != wantOff {
					t.Fatalf("OfflineD4Ready mismatch (%d,%d,%d): go=%v fari=%v want=%v",
						clipped, wordErr, extraMS, gotOff, fariOff, wantOff)
				}

				for _, listeners := range []int{0, 1, 2, 3, 5} {
					for _, wins := range []int{0, 15, 16, 20, 24} {
						want := acceptD4AdvancementRef(clipped, wordErr, extraMS, listeners, wins)
						gotGo := AcceptD4Advancement(clipped, wordErr, extraMS, listeners, wins)
						gotFari, aerr := d4policy.AcceptD4Advancement(
							uint64(clipped), uint64(wordErr), uint64(extraMS),
							uint64(listeners), uint64(wins),
						)
						if aerr != nil {
							t.Fatalf("d4policy.AcceptD4Advancement error: %v", aerr)
						}
						if gotGo != want || gotFari != want {
							t.Fatalf("AcceptD4Advancement mismatch (%d,%d,%d,%d,%d): go=%v fari=%v want=%v",
								clipped, wordErr, extraMS, listeners, wins, gotGo, gotFari, want)
						}
					}
				}
			}
		}
	}

	// Explicit gate boundary checks.
	if AcceptD4Advancement(0, 0, 10, 0, 0) {
		t.Fatal("AcceptD4Advancement must return false with 0 listeners")
	}
	if AcceptD4Advancement(0, 0, 10, 2, 24) {
		t.Fatal("AcceptD4Advancement must return false with < 3 listeners")
	}
	if AcceptD4Advancement(0, 0, 10, 3, 15) {
		t.Fatal("AcceptD4Advancement must return false with < 16/24 majority wins")
	}
	if AcceptD4Advancement(0, 0, 41, 3, 18) {
		t.Fatal("AcceptD4Advancement must return false when extra_gen_ms > 40")
	}
	if AcceptD4Advancement(1, 0, 10, 3, 18) {
		t.Fatal("AcceptD4Advancement must return false when clipped_samples > 0")
	}
	if AcceptD4Advancement(0, 1, 10, 3, 18) {
		t.Fatal("AcceptD4Advancement must return false when word_errors > 0")
	}
	if !AcceptD4Advancement(0, 0, 40, 3, 16) {
		t.Fatal("AcceptD4Advancement should accept exact boundary (0 clip, 0 err, 40ms, 3 listeners, 16/24)")
	}
	if AcceptD4Advancement(-1, 0, 10, 3, 20) || AcceptD4Advancement(0, 0, -5, 3, 20) {
		t.Fatal("negative metrics must fail closed")
	}
}

func TestStyleControlRangesAnd64SpecialistsPreserved(t *testing.T) {
	specs := voice.AllSpecialists()
	if len(specs) != voice.TotalSpecialists || voice.TotalSpecialists != 64 {
		t.Fatalf("expected 64 browser voice specialists preserved, got %d", len(specs))
	}

	ranges := StyleControlRanges()
	if len(ranges) != 5 {
		t.Fatalf("expected 5 style control ranges (neutral + 4 styles), got %d", len(ranges))
	}
	axes := voice.AxisSpecs()
	f0Axis := axes[0]

	seenStyles := make(map[DeliveryStyle]bool, 5)
	for _, r := range ranges {
		seenStyles[r.Style] = true
		if !r.PreservePhraseContinuity {
			t.Fatalf("style %s must preserve phrase continuity", r.Style)
		}
		if r.PaceMultiplier.Min > r.PaceMultiplier.Target || r.PaceMultiplier.Target > r.PaceMultiplier.Max {
			t.Fatalf("style %s invalid pace bounds: %+v", r.Style, r.PaceMultiplier)
		}
		if r.PitchMovementSemitones.Min > r.PitchMovementSemitones.Target || r.PitchMovementSemitones.Target > r.PitchMovementSemitones.Max {
			t.Fatalf("style %s invalid pitch movement bounds: %+v", r.Style, r.PitchMovementSemitones)
		}
		if r.F0RangeHz.Min < f0Axis.Min || r.F0RangeHz.Max > f0Axis.Max || r.F0RangeHz.Min >= r.F0RangeHz.Max {
			t.Fatalf("style %s F0 range %+v outside physical axis [%v,%v]", r.Style, r.F0RangeHz, f0Axis.Min, f0Axis.Max)
		}
		if r.EmphasisDB.Min > r.EmphasisDB.Target || r.EmphasisDB.Target > r.EmphasisDB.Max {
			t.Fatalf("style %s invalid emphasis bounds: %+v", r.Style, r.EmphasisDB)
		}
		if r.ClausePauseMS.Min > r.ClausePauseMS.Target || r.ClausePauseMS.Target > r.ClausePauseMS.Max {
			t.Fatalf("style %s invalid clause pause bounds: %+v", r.Style, r.ClausePauseMS)
		}
		if r.SibilantDeEssHeadroomDB.Min > r.SibilantDeEssHeadroomDB.Target || r.SibilantDeEssHeadroomDB.Target > r.SibilantDeEssHeadroomDB.Max {
			t.Fatalf("style %s invalid de-essing bounds: %+v", r.Style, r.SibilantDeEssHeadroomDB)
		}
	}
	for _, st := range AllApprovedStyles() {
		if !seenStyles[st] {
			t.Fatalf("missing required style control range: %s", st)
		}
	}
}

func TestCorpus24LinesUnfamiliarNamesAndStrongSibilants(t *testing.T) {
	corpus := BuildD4Corpus()
	if len(corpus) != D4UtteranceCount || D4UtteranceCount != 24 {
		t.Fatalf("expected 24 lines, got %d", len(corpus))
	}

	styleCounts := make(map[DeliveryStyle]int)
	foundNames := make(map[string]bool)
	strongSibilantLines := 0
	hasShimmerPhrase := false

	for _, line := range corpus {
		styleCounts[line.Style]++
		for _, nm := range line.UnfamiliarNames {
			foundNames[nm] = true
		}
		if line.HasStrongSibilants {
			strongSibilantLines++
		}
		full := strings.ToLower(line.ClauseA + " " + line.ClauseB)
		if strings.Contains(full, "soft silver strings shimmer smoothly") {
			hasShimmerPhrase = true
		}
		if line.JoinPauseIndex <= 0 || line.JoinPauseIndex+1 >= len(line.Phones) {
			t.Fatalf("line %s has invalid join pause index %d (phones=%d)", line.ClipID, line.JoinPauseIndex, len(line.Phones))
		}
		if line.Phones[line.JoinPauseIndex].Class != voice.PhonePause {
			t.Fatalf("line %s join index is not PhonePause", line.ClipID)
		}
		if !line.Phones[line.JoinPauseIndex-1].Voiced || !line.Phones[line.JoinPauseIndex+1].Voiced {
			t.Fatalf("line %s join boundary must be voiced on both sides for continuity audit", line.ClipID)
		}
	}

	for _, st := range ApprovedExpressiveStyles() {
		if styleCounts[st] != D4UtterancesPerStyle {
			t.Fatalf("style %s count = %d, want %d", st, styleCounts[st], D4UtterancesPerStyle)
		}
	}

	requiredNames := []string{"Dvořák", "Szymanowski", "Krzysztof", "Tchaikovsky", "Oaxaca", "Nectere"}
	for _, nm := range requiredNames {
		if !foundNames[nm] {
			t.Fatalf("required unfamiliar name %q missing from D4 24-line corpus", nm)
		}
	}
	if !hasShimmerPhrase {
		t.Fatal("expected strong-sibilant phrase 'soft silver strings shimmer smoothly' in D4 corpus")
	}
	if strongSibilantLines < 12 {
		t.Fatalf("expected broad strong-sibilant coverage across corpus, got %d lines", strongSibilantLines)
	}
}

func TestC3ContextPacketAndStyleSafetyFallback(t *testing.T) {
	// 1. Verify C3 ContextPacket DialogueAct mapping resolves to approved styles.
	actCases := []struct {
		act  c3.DialogueAct
		want DeliveryStyle
	}{
		{c3.DialogueActCorrection, StyleCorrection},
		{c3.DialogueActQuestion, StyleCuriosity},
		{c3.DialogueActClarification, StyleCuriosity},
		{c3.DialogueActObligationFollowup, StyleReassurance},
		{c3.DialogueActAnswer, StyleEncouragement},
		{c3.DialogueActContinuation, StyleEncouragement},
	}
	for _, tc := range actCases {
		pkt := c3.ContextPacket{
			SessionID:   "d4_sess_ctx",
			Epoch:       1,
			DialogueAct: tc.act,
		}
		res := ResolveDeliveryStyle(DeliveryRequest{ContextPacket: &pkt})
		if !res.FariApproved || res.FallbackApplied || res.EffectiveStyle != tc.want {
			t.Fatalf("C3 dialogue act %q resolved to %+v, want approved %q", tc.act, res, tc.want)
		}
	}

	// 2. Verify unknown styles, personal-trait inference, and mimicry fall back to
	// exact neutral controls while preserving clause-join phrase continuity!
	corpus := BuildD4Corpus()
	audit, err := RunFallbackSafetyAudit(corpus, 77)
	if err != nil {
		t.Fatalf("RunFallbackSafetyAudit error: %v", err)
	}
	if !audit.AllPassed || audit.PassedCases != audit.TotalCases || audit.TotalCases < 5 {
		t.Fatalf("fallback safety audit failed: passed %d/%d (%+v)", audit.PassedCases, audit.TotalCases, audit.Cases)
	}
	for _, c := range audit.Cases {
		if c.Resolution.FariApproved {
			t.Fatalf("case %s should NOT be Fari-approved", c.CaseID)
		}
		if c.Resolution.EffectiveStyle != StyleNeutral || !c.Resolution.FallbackApplied {
			t.Fatalf("case %s did not fall back to StyleNeutral: %+v", c.CaseID, c.Resolution)
		}
		if !c.MatchedNeutralWAV {
			t.Fatalf("case %s fallback WAV %s != neutral WAV %s", c.CaseID, c.FallbackWAVSHA256, c.NeutralWAVSHA256)
		}
		if !c.ContinuityPreserved {
			t.Fatalf("case %s lost phrase continuity (f0=%.2f Hz, eng=%.2f dB)",
				c.CaseID, c.ClauseJoinF0JumpHz, c.ClauseJoinEnergyDB)
		}
	}

	// Verify explicit trait-name and persona-name triggers also fail closed.
	traitRes := ResolveDeliveryStyle(DeliveryRequest{ExplicitStyle: "infer_user_age_warm"})
	if traitRes.FariApproved || traitRes.EffectiveStyle != StyleNeutral || !strings.Contains(traitRes.RejectReason, "personal_trait_inference_forbidden") {
		t.Fatalf("expected trait inference rejection, got %+v", traitRes)
	}
	personaRes := ResolveDeliveryStyle(DeliveryRequest{
		ExplicitStyle:    string(StyleCuriosity),
		RequestedPersona: "named_narrator",
	})
	if personaRes.FariApproved || personaRes.EffectiveStyle != StyleNeutral || !strings.Contains(personaRes.RejectReason, "named_person_mimicry_forbidden") {
		t.Fatalf("expected named persona mimicry rejection, got %+v", personaRes)
	}

	// Verify D3 PredictorSnapshot is never mutated by PlanStyledUtterance.
	baseSnap := d3.DefaultPredictorSnapshot(123)
	baseHash := baseSnap.StateHash()
	_, err = PlanStyledUtterance(corpus[0], ResolveDeliveryStyle(DeliveryRequest{ExplicitStyle: "encouragement"}), baseSnap, voice.MillionWordFallback())
	if err != nil {
		t.Fatalf("PlanStyledUtterance error: %v", err)
	}
	if baseSnap.StateHash() != baseHash {
		t.Fatal("PlanStyledUtterance mutated caller's d3.PredictorSnapshot")
	}
}

func TestRunD4FullStudyAndHonestInconclusiveDecision(t *testing.T) {
	res1, art1, err := RunD4(42, "d4-rev-1")
	if err != nil {
		t.Fatalf("RunD4(42) error: %v", err)
	}
	res2, _, err := RunD4(42, "d4-rev-1")
	if err != nil {
		t.Fatalf("second RunD4(42) error: %v", err)
	}

	// Determinism check across runs.
	if len(res1.Utterances) != D4UtteranceCount || len(res2.Utterances) != D4UtteranceCount {
		t.Fatalf("expected 24 utterances, got %d and %d", len(res1.Utterances), len(res2.Utterances))
	}
	for i := range res1.Utterances {
		u1, u2 := res1.Utterances[i], res2.Utterances[i]
		if u1.NeutralWAVSHA256 != u2.NeutralWAVSHA256 || u1.ExpressiveWAVSHA256 != u2.ExpressiveWAVSHA256 {
			t.Fatalf("non-deterministic WAV digest on %s", u1.ClipID)
		}
		if u1.NeutralWAVSHA256 == u1.ExpressiveWAVSHA256 {
			t.Fatalf("expressive WAV must differ from neutral control on %s (%s)", u1.ClipID, u1.Style)
		}
		if u1.LoudnessDeltaDB >= MaxAllowedLoudnessDeltaDB {
			t.Fatalf("loudness mismatch on %s: %.4f dB >= %.2f dB", u1.ClipID, u1.LoudnessDeltaDB, MaxAllowedLoudnessDeltaDB)
		}
		if math.Abs(u1.NeutralLoudnessDBFS-voice.TargetLoudnessDBFS) >= 0.1 ||
			math.Abs(u1.ExpressiveLoudnessDBFS-voice.TargetLoudnessDBFS) >= 0.1 {
			t.Fatalf("utterance %s loudness off target -20 dBFS: neutral=%.3f expressive=%.3f",
				u1.ClipID, u1.NeutralLoudnessDBFS, u1.ExpressiveLoudnessDBFS)
		}
		if u1.ActiveSpecialists != voice.TotalSpecialists {
			t.Fatalf("utterance %s active specialists = %d, want 64", u1.ClipID, u1.ActiveSpecialists)
		}
	}

	// Hard acoustic, clipping, intelligibility, and generation-time gates.
	if res1.TotalClippedSamples != 0 {
		t.Fatalf("expected 0 clipped samples, got %d", res1.TotalClippedSamples)
	}
	if res1.TotalCriticalWordErrors != 0 {
		t.Fatalf("expected 0 critical-word errors, got %d", res1.TotalCriticalWordErrors)
	}
	if res1.MaxLoudnessDeltaDB >= MaxAllowedLoudnessDeltaDB {
		t.Fatalf("max loudness delta %.4f dB >= 0.1 dB", res1.MaxLoudnessDeltaDB)
	}
	if res1.ExtraMedianGenModelMS > float64(MaxExtraMedianGenMS) {
		t.Fatalf("extra median generation time %.2f ms > %d ms limit", res1.ExtraMedianGenModelMS, MaxExtraMedianGenMS)
	}

	// Separate Harshness & Fatigue reports verification.
	if res1.Harshness.Axis == res1.Fatigue.Axis || res1.Harshness.Axis == "" || res1.Fatigue.Axis == "" {
		t.Fatalf("harshness (%q) and fatigue (%q) must be reported on separate axes", res1.Harshness.Axis, res1.Fatigue.Axis)
	}
	if res1.Harshness.DeEssingSibilantReductionDB <= 0 {
		t.Fatalf("expected expressive sibilant de-essing to reduce sibilant-to-voiced ratio, got %.3f dB",
			res1.Harshness.DeEssingSibilantReductionDB)
	}
	if !res1.Fatigue.AllWithinNonCaricatureBounds {
		t.Fatalf("expressive delivery exceeded non-caricature fatigue bounds: maxSpan=%.2f st, maxDynRange=%.2f dB",
			res1.Fatigue.ExpressiveMaxF0SpanST, res1.Fatigue.ExpressiveMaxDynamicRangeDB)
	}
	if len(res1.Harshness.PerStyleExpressive) != 4 || len(res1.Fatigue.PerStyleExpressive) != 4 {
		t.Fatalf("expected per-style breakdowns for all 4 styles in both harshness and fatigue reports")
	}

	// Fallback & D3 continuity verification.
	if !res1.FallbackAudit.AllPassed {
		t.Fatalf("fallback audit failed: %+v", res1.FallbackAudit)
	}
	if !res1.D3Continuity.ZeroLeakedMutations || !res1.D3Continuity.FallbackControllerOK || res1.D3Continuity.ActiveSpecialists != 64 {
		t.Fatalf("D3 continuity check failed: %+v", res1.D3Continuity)
	}

	// Honest pending 3-listener screen & inconclusive decision check.
	if res1.ListenerScreen.RequiredListeners != 3 || res1.ListenerScreen.CompletedListeners != 0 || res1.ListenerScreen.Status != "pending" {
		t.Fatalf("unexpected listener screen status: %+v", res1.ListenerScreen)
	}
	if !res1.OfflineFariReady {
		t.Fatal("expected OfflineFariReady == true when offline gates pass")
	}
	if res1.FariAdvancementAccepted {
		t.Fatal("FariAdvancementAccepted MUST be false while 3 human listeners are pending")
	}
	if res1.Decision != replay.DecisionInconclusive || art1.Summary.Decision != replay.DecisionInconclusive {
		t.Fatalf("expected honest decision %q while listeners pending, got result=%q summary=%q",
			replay.DecisionInconclusive, res1.Decision, art1.Summary.Decision)
	}
	if len(res1.BlindPairs) != D4UtteranceCount {
		t.Fatalf("expected 24 blind listening pairs, got %d", len(res1.BlindPairs))
	}
	abCount, baCount := 0, 0
	for _, bp := range res1.BlindPairs {
		if bp.Order == "AB" {
			abCount++
		} else if bp.Order == "BA" {
			baCount++
		} else {
			t.Fatalf("unexpected blind pair order %q", bp.Order)
		}
		if !bp.TieAllowed || bp.ListenerPreference != "pending" {
			t.Fatalf("blind pair %s must allow ties and mark preference pending: %+v", bp.ClipID, bp)
		}
		if bp.LoudnessDeltaDB >= MaxAllowedLoudnessDeltaDB {
			t.Fatalf("blind pair %s loudness mismatch %.4f dB", bp.ClipID, bp.LoudnessDeltaDB)
		}
	}
	if abCount == 0 || baCount == 0 {
		t.Fatalf("blind pair order should be randomized across AB (%d) and BA (%d)", abCount, baCount)
	}

	t.Logf("D4 summary: decision=%s offline_ready=%v fari_advance=%v extra_gen_ms=%.2f max_loudness_delta_db=%.4f clipped=%d word_err=%d deess_reduction_db=%.2f max_f0_span_st=%.2f max_dyn_range_db=%.2f fallbacks=%d/%d",
		res1.Decision, res1.OfflineFariReady, res1.FariAdvancementAccepted,
		res1.ExtraMedianGenModelMS, res1.MaxLoudnessDeltaDB,
		res1.TotalClippedSamples, res1.TotalCriticalWordErrors,
		res1.Harshness.DeEssingSibilantReductionDB,
		res1.Fatigue.ExpressiveMaxF0SpanST, res1.Fatigue.ExpressiveMaxDynamicRangeDB,
		res1.FallbackAudit.PassedCases, res1.FallbackAudit.TotalCases)
}

func TestD4ArtifactWriteReadAndRedaction(t *testing.T) {
	_, art, err := RunD4(99, "d4-redaction-test")
	if err != nil {
		t.Fatalf("RunD4 error: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "results", "D4", "d4-seed99")
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir failed (redaction or write error): %v", err)
	}

	loaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir failed: %v", err)
	}
	if loaded.Manifest.ExperimentID != "D4" || loaded.Summary.Decision != replay.DecisionInconclusive {
		t.Fatalf("loaded artifact metadata mismatch: exp=%s decision=%s", loaded.Manifest.ExperimentID, loaded.Summary.Decision)
	}
	if len(loaded.Rows) != D4UtteranceCount*2 {
		t.Fatalf("expected %d redacted rows, got %d", D4UtteranceCount*2, len(loaded.Rows))
	}

	// Verify report.md includes separate Harshness and Fatigue sections and zero home paths.
	if !strings.Contains(loaded.ReportMarkdown, "## D4 Harshness Report (Reported Separately from Fatigue)") {
		t.Fatal("report.md missing separate Harshness report section")
	}
	if !strings.Contains(loaded.ReportMarkdown, "## D4 Fatigue Report (Reported Separately from Harshness)") {
		t.Fatal("report.md missing separate Fatigue report section")
	}
	if strings.Contains(strings.ToLower(loaded.ReportMarkdown), "/home/") {
		t.Fatal("report.md leaked a /home/ path")
	}

	// Verify raw prose / line transcripts never appear in rows.jsonl.
	rowsBytes, err := os.ReadFile(filepath.Join(outDir, "rows.jsonl"))
	if err != nil {
		t.Fatalf("read rows.jsonl: %v", err)
	}
	rowsText := strings.ToLower(string(rowsBytes))
	for _, forbidden := range []string{"shimmer smoothly", "dvořák", "szymanowski", "/home/"} {
		if strings.Contains(rowsText, forbidden) {
			t.Fatalf("rows.jsonl leaked forbidden text %q", forbidden)
		}
	}
}
