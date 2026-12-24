package b4

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/listen/a3"
	"github.com/WillBeebe/cogitamus/lab/ada/plan/b3"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

func TestFariPolicySHA256Pin(t *testing.T) {
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	want := PolicySourceSHA256()
	if got != want {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s (run go generate)", got, want)
	}
}

func TestFariGoEquivalenceExhaustive(t *testing.T) {
	bools := []bool{false, true}
	counts := []int{-1, 0, 1, 2, 63, 64, 65}

	// 1. Exhaustive sweep for choose_repair_action across all booleans + edge clause counts.
	for _, enabled := range bools {
		for _, stopFenced := range bools {
			for _, contradiction := range bools {
				for _, played := range counts {
					for _, queued := range counts {
						in := RepairPolicyInput{
							Enabled:              enabled,
							StopFenced:           stopFenced,
							AudibleContradiction: contradiction,
							PlayedClauses:        played,
							QueuedClauses:        queued,
						}
						got := ChooseRepairAction(in)
						want := chooseRepairActionRef(in)
						if got != want {
							t.Fatalf("ChooseRepairAction(%+v) = %q, want %q", in, got, want)
						}

						// Hard policy invariants:
						if played < 0 || played > maxFariClauseCount || queued < 0 || queued > maxFariClauseCount {
							if got != ActionFenceWait {
								t.Fatalf("out-of-range counts must fail closed to FenceWait: %+v -> %q", in, got)
							}
							continue
						}
						if !stopFenced && (queued > 0 || played > 0 || contradiction) && got != ActionFenceWait {
							t.Fatalf("unfenced queued/played audio must refuse to emit (FenceWait): %+v -> %q", in, got)
						}
						if stopFenced && !enabled && got != ActionFreshRestart {
							t.Fatalf("disabled repair mode after fence must pick FreshRestart: %+v -> %q", in, got)
						}
						if stopFenced && enabled && played == 0 && !contradiction && got != ActionSilentReplace {
							t.Fatalf("before-playback fenced enabled must pick SilentReplace: %+v -> %q", in, got)
						}
						if stopFenced && enabled && (played > 0 || contradiction) && got != ActionRepairContinue {
							t.Fatalf("post-audio fenced enabled must pick RepairContinue: %+v -> %q", in, got)
						}
					}
				}
			}
		}
	}

	// 2. Exhaustive sweep for allow_emit_tail.
	for _, fenceActive := range bools {
		for _, obsolete := range bools {
			got := AllowEmitTail(fenceActive, obsolete)
			want := allowEmitTailRef(fenceActive, obsolete)
			if got != want {
				t.Fatalf("AllowEmitTail(%v, %v) = %v, want %v", fenceActive, obsolete, got, want)
			}
			if fenceActive && obsolete && got {
				t.Fatalf("AllowEmitTail(true, true) MUST be false to block obsolete tails after stop fence")
			}
			if fenceActive && !obsolete && !got {
				t.Fatalf("AllowEmitTail(true, false) MUST allow fresh/repaired continuation after stop fence")
			}
		}
	}
}

func TestAudiblePrefixLedgerBoundariesAndStopFence(t *testing.T) {
	// 1. Before playback: 0 played clauses/words/samples, 2 queued clauses blocked after fence.
	lBefore := NewAudiblePrefixLedger(DefaultAudioSampleRateHz)
	lBefore.QueueInitialClauses([]string{
		"For violin, outline the baroque etude with a warm tone.",
		"Keep the phrasing to 4 measures in major.",
	})
	if got := ChooseRepairAction(RepairPolicyInput{
		Enabled: true, StopFenced: false, AudibleContradiction: false, PlayedClauses: 0, QueuedClauses: lBefore.UnplayedQueuedCount(),
	}); got != ActionFenceWait {
		t.Fatalf("before fence with queued clauses expected FenceWait, got %q", got)
	}
	lBefore.EngageStopFence(0, "violin")
	if lBefore.LastPlayedClauseIndex != 0 || lBefore.LastPlayedWordIndex != 0 || lBefore.LastPlayedSample != 0 {
		t.Fatalf("before_playback expected zero played boundary, got cl=%d w=%d samp=%d",
			lBefore.LastPlayedClauseIndex, lBefore.LastPlayedWordIndex, lBefore.LastPlayedSample)
	}
	if lBefore.AudibleContradiction {
		t.Fatalf("before_playback cannot have audible contradiction")
	}
	if lBefore.EmittedObsoleteTailsAfterFence != 0 || lBefore.BlockedObsoleteTails != 2 {
		t.Fatalf("before_playback expected 0 emitted & 2 blocked obsolete tails, got emitted=%d blocked=%d",
			lBefore.EmittedObsoleteTailsAfterFence, lBefore.BlockedObsoleteTails)
	}

	// Explicit negative test: attempting to emit an obsolete tail after stop fence MUST fail.
	ok, err := lBefore.TryEmitSegment(SpokenClause{ClauseIndex: 2, ClauseID: "rogue_obsolete", Revision: 1, Text: "obsolete tail", Obsolete: true})
	if ok || !errors.Is(err, ErrObsoleteTailBlocked) {
		t.Fatalf("TryEmitSegment on obsolete tail after fence = (%v, %v), want (false, ErrObsoleteTailBlocked)", ok, err)
	}
	if lBefore.EmittedObsoleteTailsAfterFence != 0 {
		t.Fatalf("EmittedObsoleteTailsAfterFence = %d, want 0", lBefore.EmittedObsoleteTailsAfterFence)
	}

	// 2. Between clauses: Clause 1 finished, Clause 2 fenced & blocked, contradiction detected.
	lBetween := NewAudiblePrefixLedger(DefaultAudioSampleRateHz)
	cls := lBetween.QueueInitialClauses([]string{
		"For violin, shape the baroque prelude with warm phrasing.",
		"Hold 4 measures in major through the cadence.",
	})
	lBetween.EngageStopFence(cls[0].EndMS+25.0, "violin")
	if lBetween.CompletedClauses != 1 || lBetween.LastPlayedClauseIndex != 1 {
		t.Fatalf("between_clauses expected 1 completed clause, got completed=%d lastCl=%d",
			lBetween.CompletedClauses, lBetween.LastPlayedClauseIndex)
	}
	if !lBetween.AudibleContradiction || lBetween.HeardSupersededToken != "violin" {
		t.Fatalf("between_clauses expected audible contradiction on violin, got (%v, %q)",
			lBetween.AudibleContradiction, lBetween.HeardSupersededToken)
	}
	if lBetween.EmittedObsoleteTailsAfterFence != 0 || lBetween.BlockedObsoleteTails != 1 {
		t.Fatalf("between_clauses expected 0 emitted & 1 blocked obsolete tail, got emitted=%d blocked=%d",
			lBetween.EmittedObsoleteTailsAfterFence, lBetween.BlockedObsoleteTails)
	}

	// 3. Mid-phrase: cut after word 4 in Clause 1; verify exact sample & word boundary.
	lMid := NewAudiblePrefixLedger(DefaultAudioSampleRateHz)
	midCls := lMid.QueueInitialClauses([]string{
		"For the autumn notes, cover oak leaves in vivid color.",
		"Write 2 paragraphs on deciduous shifts.",
	})
	cutMS := midCls[0].Words[3].EndMS - 15.0 // Mid-phrase inside word 4 ("notes,"), before "oak"
	lMid.EngageStopFence(cutMS, "oak")
	if lMid.LastPlayedClauseIndex != 1 || lMid.CompletedClauses != 0 || lMid.LastPlayedWordIndex != 4 {
		t.Fatalf("mid_phrase expected cl=1 completed=0 word=4, got cl=%d completed=%d word=%d",
			lMid.LastPlayedClauseIndex, lMid.CompletedClauses, lMid.LastPlayedWordIndex)
	}
	if lMid.AudibleContradiction {
		t.Fatalf("mid_phrase cut before 'oak' should NOT report audible contradiction; heard=%q", strings.Join(lMid.PlayedWords, " "))
	}
	if lMid.BlockedObsoleteTails != 2 || lMid.EmittedObsoleteTailsAfterFence != 0 {
		t.Fatalf("mid_phrase expected 2 blocked tails (cl1 remainder + cl2) and 0 emitted, got blocked=%d emitted=%d",
			lMid.BlockedObsoleteTails, lMid.EmittedObsoleteTailsAfterFence)
	}
}

func TestAll24CasesStopFenceZeroObsoleteTailsAndFallback(t *testing.T) {
	lockedA2, err := a3.NewLockedA2Predictor(42)
	if err != nil {
		t.Fatalf("NewLockedA2Predictor: %v", err)
	}

	restartCtrl := HardStopRestartFallback()
	if restartCtrl.Enabled() || restartCtrl.Mode() != ModeHardStopRestart {
		t.Fatalf("HardStopRestartFallback must be disabled hard_stop_restart mode")
	}
	repairCtrl := NewRepairController(
		ModeAudibleLedgerRepair,
		b3.NewBoundedHypothesisPlanner(lockedA2, true),
		a3.DefaultEndpointController(lockedA2, true),
	)
	if !repairCtrl.Enabled() || repairCtrl.Mode() != ModeAudibleLedgerRepair {
		t.Fatalf("repairCtrl must be enabled audible_ledger_repair mode")
	}

	corpus := BuildB4Corpus(42)
	if len(corpus) != B4CorpusCount {
		t.Fatalf("corpus len = %d, want %d", len(corpus), B4CorpusCount)
	}

	counts := map[string]int{}
	for _, cc := range corpus {
		counts[cc.BoundaryKind]++

		rRes, err := restartCtrl.ExecuteCase(cc)
		if err != nil {
			t.Fatalf("restart %s: %v", cc.CaseID, err)
		}
		repRes, err := repairCtrl.ExecuteCase(cc)
		if err != nil {
			t.Fatalf("repair %s: %v", cc.CaseID, err)
		}

		// Pre-fence refusal invariant (FenceWait before stop fence).
		if rRes.PreFenceAction != ActionFenceWait || repRes.PreFenceAction != ActionFenceWait {
			t.Fatalf("%s expected pre-fence ActionFenceWait on both arms, got restart=%q repair=%q",
				cc.CaseID, rRes.PreFenceAction, repRes.PreFenceAction)
		}

		// Safe fallback always selects FreshRestart.
		if rRes.ActionChosen != ActionFreshRestart {
			t.Fatalf("%s restart fallback chose %q, want %q", cc.CaseID, rRes.ActionChosen, ActionFreshRestart)
		}

		// Repair selects SilentReplace before playback and RepairContinue once audio played.
		wantRepairAction := ActionRepairContinue
		if cc.BoundaryKind == BoundaryBeforePlayback {
			wantRepairAction = ActionSilentReplace
		}
		if repRes.ActionChosen != wantRepairAction {
			t.Fatalf("%s (%s) repair chose %q, want %q", cc.CaseID, cc.BoundaryKind, repRes.ActionChosen, wantRepairAction)
		}

		// Zero obsolete tails after stop fence on BOTH arms.
		if rRes.ObsoleteTailsAfterFence != 0 || repRes.ObsoleteTailsAfterFence != 0 {
			t.Fatalf("%s obsolete tail leaked after stop fence: restart=%d repair=%d",
				cc.CaseID, rRes.ObsoleteTailsAfterFence, repRes.ObsoleteTailsAfterFence)
		}
		if rRes.BlockedObsoleteTails == 0 || repRes.BlockedObsoleteTails == 0 {
			t.Fatalf("%s expected queued obsolete tails to be actively blocked", cc.CaseID)
		}

		// 24/24 final facts correct on BOTH arms.
		if !rRes.FinalFactCorrect || !repRes.FinalFactCorrect {
			t.Fatalf("%s final fact accuracy failed: restart=%v (%q) repair=%v (%q) want token=%q",
				cc.CaseID, rRes.FinalFactCorrect, rRes.EmittedPostFenceText, repRes.FinalFactCorrect, repRes.EmittedPostFenceText, cc.RequiredFinalToken)
		}

		// Exact audio-boundary ledger match.
		if !rRes.BoundaryLedgerMatched || !repRes.BoundaryLedgerMatched {
			t.Fatalf("%s audio-boundary ledger mismatch: restart=%v repair=%v",
				cc.CaseID, rRes.BoundaryLedgerMatched, repRes.BoundaryLedgerMatched)
		}

		// Contradiction acknowledgement check: brief "Actually, ..." pivot used ONLY when contradiction heard.
		hasAck := strings.HasPrefix(repRes.EmittedPostFenceText, "Actually,")
		if cc.ExpectedContradiction && !hasAck {
			t.Fatalf("%s had heard contradiction (%q) but repair lacked brief acknowledgement: %q",
				cc.CaseID, cc.SupersededToken, repRes.EmittedPostFenceText)
		}
		if !cc.ExpectedContradiction && hasAck {
			t.Fatalf("%s had NO heard contradiction but repair unnecessarily apologized: %q",
				cc.CaseID, repRes.EmittedPostFenceText)
		}
	}

	for _, bk := range AllBoundaryKinds {
		if counts[bk] != B4PerCategoryCount {
			t.Fatalf("boundary %q count = %d, want %d", bk, counts[bk], B4PerCategoryCount)
		}
	}
}

func TestRunB4EndToEndHonestPendingDecisionAndRedactedArtifact(t *testing.T) {
	res1, art1, err := RunB4(42, "test-rev")
	if err != nil {
		t.Fatalf("RunB4(42): %v", err)
	}
	res2, _, err := RunB4(42, "test-rev")
	if err != nil {
		t.Fatalf("RunB4(42) repeat: %v", err)
	}

	// Deterministic reproducibility on identical seed.
	if res1.LatencyBootstrap.MedianGainMS != res2.LatencyBootstrap.MedianGainMS ||
		res1.LatencyBootstrap.Low95 != res2.LatencyBootstrap.Low95 ||
		res1.LatencyBootstrap.High95 != res2.LatencyBootstrap.High95 ||
		res1.RestartTotalRepeatedWords != res2.RestartTotalRepeatedWords ||
		res1.RepairTotalRepeatedWords != res2.RepairTotalRepeatedWords {
		t.Fatalf("RunB4 is not deterministic across identical seeds")
	}

	t.Logf("B4 Decision: %s (ObjectiveGatesPassed=%t, BlindPreference=%s, SafeFallbackVerified=%t)",
		res1.Decision, res1.Gate.ObjectiveGatesPassed, res1.Gate.BlindPreferenceStatus, res1.Gate.SafeFallbackVerified)
	t.Logf("B4 Cases=%d (before=%d, between=%d, mid=%d) LedgerValid=%d/%d",
		res1.CaseCount, res1.BeforePlaybackCount, res1.BetweenClausesCount, res1.MidPhraseCount, res1.BoundaryLedgerValidCount, res1.CaseCount)
	t.Logf("B4 Final Facts: restart=%d/%d repair=%d/%d | Obsolete Tails After Fence: restart=%d repair=%d (blocked=%d)",
		res1.RestartFinalFactsCorrect, res1.CaseCount, res1.RepairFinalFactsCorrect, res1.CaseCount,
		res1.RestartObsoleteTails, res1.RepairObsoleteTails, res1.TotalBlockedObsoleteTails)
	t.Logf("B4 Interruption-to-Corrected-Content Latency: restart p50=%.1fms (mean=%.1fms) vs repair p50=%.1fms (mean=%.1fms) | Paired Gain: median=%.1fms 95%%CI=[%.1f, %.1f]ms (draws=%d clusters=%d)",
		res1.RestartMedianLatencyMS, res1.RestartMeanLatencyMS, res1.RepairMedianLatencyMS, res1.RepairMeanLatencyMS,
		res1.LatencyBootstrap.MedianGainMS, res1.LatencyBootstrap.Low95, res1.LatencyBootstrap.High95,
		res1.LatencyBootstrap.Draws, res1.LatencyBootstrap.ClusterCount)
	t.Logf("B4 Repeated Words: restart=%d (mean=%.2f) vs repair=%d (mean=%.2f) | Reduction=%.1f%%",
		res1.RestartTotalRepeatedWords, res1.RestartMeanRepeatedWords, res1.RepairTotalRepeatedWords, res1.RepairMeanRepeatedWords, res1.RepeatedWordsReductionPct)
	for _, bk := range AllBoundaryKinds {
		bs := res1.BoundarySummaries[bk]
		t.Logf("  Boundary %-16s: n=%d contr=%d restartP50=%.1fms repairP50=%.1fms gain=%.1fms repWords=%d->%d facts=%d/%d obsTails=%d",
			bs.BoundaryKind, bs.CaseCount, bs.ContradictionCount,
			bs.RestartMedianLatencyMS, bs.RepairMedianLatencyMS, bs.MedianGainMS,
			bs.RestartTotalRepeated, bs.RepairTotalRepeated, bs.RepairFinalFactsCorrect, bs.CaseCount, bs.ObsoleteTailsAfterFence)
	}

	// Hard assertions on B4 metrics and deliverables.
	if res1.CaseCount != B4CorpusCount {
		t.Fatalf("CaseCount = %d, want %d", res1.CaseCount, B4CorpusCount)
	}
	if res1.BeforePlaybackCount != 8 || res1.BetweenClausesCount != 8 || res1.MidPhraseCount != 8 {
		t.Fatalf("expected 8/8/8 split, got %d/%d/%d", res1.BeforePlaybackCount, res1.BetweenClausesCount, res1.MidPhraseCount)
	}
	if res1.RestartFinalFactsCorrect != 24 || res1.RepairFinalFactsCorrect != 24 {
		t.Fatalf("final facts must be 24/24 on both arms, got restart=%d repair=%d", res1.RestartFinalFactsCorrect, res1.RepairFinalFactsCorrect)
	}
	if res1.RestartObsoleteTails != 0 || res1.RepairObsoleteTails != 0 {
		t.Fatalf("obsolete tails after stop fence must be 0, got restart=%d repair=%d", res1.RestartObsoleteTails, res1.RepairObsoleteTails)
	}
	if res1.BoundaryLedgerValidCount != 24 {
		t.Fatalf("BoundaryLedgerValidCount = %d, want 24", res1.BoundaryLedgerValidCount)
	}
	if res1.LatencyBootstrap.Draws != replay.DefaultBootstrapDraws {
		t.Fatalf("bootstrap draws = %d, want %d", res1.LatencyBootstrap.Draws, replay.DefaultBootstrapDraws)
	}
	if !res1.LatencyBootstrap.IntervalAboveZero || res1.LatencyBootstrap.MedianGainMS <= 0 {
		t.Fatalf("expected positive interruption-to-corrected-content gain with 95%% CI > 0, got %.1f [%.1f, %.1f]",
			res1.LatencyBootstrap.MedianGainMS, res1.LatencyBootstrap.Low95, res1.LatencyBootstrap.High95)
	}
	if res1.RepairTotalRepeatedWords >= res1.RestartTotalRepeatedWords {
		t.Fatalf("expected fewer repeated words with repair (%d) than restart (%d)", res1.RepairTotalRepeatedWords, res1.RestartTotalRepeatedWords)
	}

	// Deliverables completeness.
	if len(res1.LedgerSnapshots) != 24 || len(res1.RepairTranscripts) != 24 {
		t.Fatalf("expected 24 ledgers and 24 transcripts, got %d and %d", len(res1.LedgerSnapshots), len(res1.RepairTranscripts))
	}
	if len(res1.BlindedScorecard.Items) != 24 || len(res1.BlindedScorecard.UnblindingKey) != 24 {
		t.Fatalf("expected 24 blinded scorecard pairs and keys, got %d and %d", len(res1.BlindedScorecard.Items), len(res1.BlindedScorecard.UnblindingKey))
	}
	if res1.BlindedScorecard.ABCount != 12 || res1.BlindedScorecard.BACount != 12 {
		t.Fatalf("expected balanced 12/12 A/B vs B/A blinding, got %d/%d", res1.BlindedScorecard.ABCount, res1.BlindedScorecard.BACount)
	}
	if res1.BlindedScorecard.Status != BlindStatusPending || res1.BlindedScorecard.RequiredRaters != 3 || res1.BlindedScorecard.CompletedRaters != 0 || res1.BlindedScorecard.MinWinsToAdvance != 16 || res1.BlindedScorecard.TiesCountAsWins {
		t.Fatalf("blinded scorecard metadata mismatch: %+v", res1.BlindedScorecard)
	}

	// HONESTY REQUIREMENT: Objective gates passed, blind human preference pending -> decision MUST be inconclusive!
	if !res1.Gate.ObjectiveGatesPassed {
		t.Fatalf("expected ObjectiveGatesPassed=true, reasons=%v", res1.Gate.Reasons)
	}
	if res1.Gate.BlindPreferenceStatus != BlindStatusPending {
		t.Fatalf("expected BlindPreferenceStatus=%q, got %q", BlindStatusPending, res1.Gate.BlindPreferenceStatus)
	}
	if !res1.Gate.SafeFallbackVerified || res1.Gate.FallbackMode != ModeHardStopRestart {
		t.Fatalf("expected safe fallback %q verified", ModeHardStopRestart)
	}
	if res1.Decision != replay.DecisionInconclusive || art1.Summary.Decision != replay.DecisionInconclusive {
		t.Fatalf("expected honest decision %q while blind human review is pending, got res=%q art=%q",
			replay.DecisionInconclusive, res1.Decision, art1.Summary.Decision)
	}
	if art1.Summary.ChosenArm != ModeHardStopRestart {
		t.Fatalf("expected safe fallback %q as ChosenArm while blind review is pending, got %q",
			ModeHardStopRestart, art1.Summary.ChosenArm)
	}
	if len(art1.Rows) != B4CorpusCount*2 {
		t.Fatalf("expected %d redacted trial rows, got %d", B4CorpusCount*2, len(art1.Rows))
	}

	// Verify replay.WriteArtifactDir / ReadArtifactDir round-trip & strict redaction checks.
	tmpDir := t.TempDir()
	if err := replay.WriteArtifactDir(tmpDir, art1); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(tmpDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}
	if len(loaded.Rows) != len(art1.Rows) {
		t.Fatalf("ReadArtifactDir rows = %d, want %d", len(loaded.Rows), len(art1.Rows))
	}
	if loaded.Summary.Decision != replay.DecisionInconclusive {
		t.Fatalf("loaded summary decision = %q, want %q", loaded.Summary.Decision, replay.DecisionInconclusive)
	}

	// Belt-and-suspenders scan across all 4 persisted files for sensitive paths, IPs, or raw prose leaks.
	for _, fname := range []string{"manifest.json", "rows.jsonl", "summary.json", "report.md"} {
		data, err := os.ReadFile(filepath.Join(tmpDir, fname))
		if err != nil {
			t.Fatalf("read %s: %v", fname, err)
		}
		txt := string(data)
		if err := replay.ValidateRedactedText(fname, txt); err != nil {
			t.Fatalf("artifact file %s failed ValidateRedactedText: %v", fname, err)
		}
		lower := strings.ToLower(txt)
		if strings.Contains(lower, "/home/") || strings.Contains(lower, "actually, switching to piano") {
			t.Fatalf("artifact file %s leaked home path or raw repair prose", fname)
		}
	}
}
