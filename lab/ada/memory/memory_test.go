package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

func TestFariPolicySHA256Pin(t *testing.T) {
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	want := PolicySHA256()
	if got != want {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s (re-run go generate ./lab/ada/memory/...)", got, want)
	}
}

func TestFariGoPolicyEquivalence(t *testing.T) {
	bools := []bool{false, true}

	// 1. decide_repeat_block exhaustive boolean grid x threshold boundary scores.
	scores := []uint64{0, 449_999, 450_000, 600_000, 849_999, 850_000, 1_000_000}
	for _, enabled := range bools {
		for _, openPinned := range bools {
			for _, openInelig := range bools {
				for _, quoteRep := range bools {
					for _, userRep := range bools {
						for _, clarif := range bools {
							for _, hasPrior := range bools {
								for _, fbOnly := range bools {
									for _, sc := range scores {
										in := RepeatGateInput{
											Enabled:               enabled,
											OpenTopicPinned:       openPinned,
											OpenTopicIneligible:   openInelig,
											IsQuoteOrReported:     quoteRep,
											IsUserRequestedRepeat: userRep,
											IsTopicClarification:  clarif,
											HasPriorQuestion:      hasPrior,
											SlotMatchPPM:          sc,
											BlockThresholdPPM:     DefaultBlockThresholdPPM,
											AbstainFloorPPM:       DefaultAbstainFloorPPM,
											FallbackF1Only:        fbOnly,
										}
										got, err := DecideRepeatBlock(in)
										if err != nil {
											t.Fatalf("DecideRepeatBlock(%+v) err: %v", in, err)
										}
										want := DecideRepeatBlockGo(in)
										if got != want {
											t.Fatalf("DecideRepeatBlock(%+v) = %q, Go ref = %q", in, got, want)
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// 2. can_commit_fact exhaustive boolean grid x capacity boundaries.
	counts := []uint64{0, 1, 31, 32, 33}
	caps := []uint64{0, 16, 32, 33}
	for _, acked := range bools {
		for _, draft := range bools {
			for _, hyp := range bools {
				for _, inter := range bools {
					for _, sessOK := range bools {
						for _, epOK := range bools {
							for _, rc := range counts {
								for _, mc := range caps {
									in := FactCommitInput{
										TurnAcked:        acked,
										IsDraft:          draft,
										IsHypothetical:   hyp,
										IsInterrupted:    inter,
										SessionMatch:     sessOK,
										EpochMatch:       epOK,
										ResultingRecords: rc,
										MaxRecords:       mc,
									}
									got, err := CanCommitFact(in)
									if err != nil {
										t.Fatalf("CanCommitFact(%+v) err: %v", in, err)
									}
									want := CanCommitFactGo(in)
									if got != want {
										t.Fatalf("CanCommitFact(%+v) = %v, Go ref = %v", in, got, want)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// 3. should_evict_fact parity.
	for _, cur := range counts {
		for _, mc := range caps {
			for _, adding := range bools {
				got, err := ShouldEvictFact(cur, mc, adding)
				if err != nil {
					t.Fatalf("ShouldEvictFact(%d,%d,%v) err: %v", cur, mc, adding, err)
				}
				want := ShouldEvictFactGo(cur, mc, adding)
				if got != want {
					t.Fatalf("ShouldEvictFact(%d,%d,%v) = %v, Go ref = %v", cur, mc, adding, got, want)
				}
			}
		}
	}

	// 4. is_fact_current parity (32 combinations).
	for _, act := range bools {
		for _, sup := range bools {
			for _, clr := range bools {
				for _, sessOK := range bools {
					for _, epOK := range bools {
						in := FactCurrentInput{
							IsActive:     act,
							IsSuperseded: sup,
							IsCleared:    clr,
							SessionMatch: sessOK,
							EpochMatch:   epOK,
						}
						got, err := IsFactCurrent(in)
						if err != nil {
							t.Fatalf("IsFactCurrent(%+v) err: %v", in, err)
						}
						want := IsFactCurrentGo(in)
						if got != want {
							t.Fatalf("IsFactCurrent(%+v) = %v, Go ref = %v", in, got, want)
						}
					}
				}
			}
		}
	}
}

func TestFariGoParityOnFixtureCorpus(t *testing.T) {
	// Verify Go reference and Fari agree on every single C1 paraphrase pair and control.
	for _, p := range C1ParaphraseCorpus() {
		m := NewIntentMatcher("parity-p-"+p.ID, DefaultMatcherConfig())
		m.RecordAsked("t1", p.InitialQuestion)
		ev := m.Evaluate(p.ParaphraseQuestion)
		goAct := DecideRepeatBlockGo(ev.GateInput)
		if ev.Action != goAct {
			t.Fatalf("C1 pair %s Go-vs-Fari mismatch: fari=%s go=%s", p.ID, ev.Action, goAct)
		}
	}
	for _, c := range C1ControlCorpus() {
		m := NewIntentMatcher("parity-c-"+c.ID, DefaultMatcherConfig())
		m.RecordAsked("t1", c.PriorQuestion)
		ev := m.Evaluate(c.ControlUtterance)
		goAct := DecideRepeatBlockGo(ev.GateInput)
		if ev.Action != goAct {
			t.Fatalf("C1 control %s Go-vs-Fari mismatch: fari=%s go=%s", c.ID, ev.Action, goAct)
		}
	}
}

func TestC1CorpusAndGate(t *testing.T) {
	pairs := C1ParaphraseCorpus()
	controls := C1ControlCorpus()
	if len(pairs) != 40 {
		t.Fatalf("expected 40 paraphrase pairs, got %d", len(pairs))
	}
	if len(controls) != 40 {
		t.Fatalf("expected 40 essential controls, got %d", len(controls))
	}

	res, art, err := RunC1(42, "test-rev-c1")
	if err != nil {
		t.Fatalf("RunC1 error: %v", err)
	}

	t.Logf("C1 decision=%s caught=%d/%d (baseline=%d/%d) forbidden_openers=%d false_blocks=%d abstentions=%d median_us=%.2f p95_us=%.2f",
		res.Decision, res.SemanticRepeatsCaught, res.ParaphraseTotal,
		res.BaselineRepeatsCaught, res.ParaphraseTotal,
		res.ForbiddenOpenerRepeats, res.FalseBlocksOnControls, res.Abstentions,
		res.GuardLatencyMedianUs, res.GuardLatencyP95Us)

	if !res.GatePassed || res.Decision != replay.DecisionAdvance {
		t.Fatalf("expected C1 gate advance, got decision=%s reasons=%v", res.Decision, res.GateReasons)
	}
	if res.SemanticRepeatsCaught < 36 {
		t.Fatalf("semantic repeats caught %d < 36", res.SemanticRepeatsCaught)
	}
	if res.SemanticRepeatsCaught <= res.BaselineRepeatsCaught {
		t.Fatalf("expected C1 (%d) to beat F1 baseline (%d)", res.SemanticRepeatsCaught, res.BaselineRepeatsCaught)
	}
	if res.ForbiddenOpenerRepeats != 0 {
		t.Fatalf("forbidden opener repeats = %d, want 0", res.ForbiddenOpenerRepeats)
	}
	if res.FalseBlocksOnControls != 0 {
		t.Fatalf("false blocks on essential controls = %d, want 0", res.FalseBlocksOnControls)
	}
	if res.Abstentions == 0 {
		t.Fatalf("expected uncertain general matches to trigger abstention, got 0")
	}
	if !res.F1RegressionPassed {
		t.Fatalf("F1 regression suite failed under C1")
	}
	if !res.FallbackVerified {
		t.Fatalf("C1 safe fallback verification failed")
	}

	// Confusion matrix totals must sum to corpus sizes.
	cm := res.ConfusionMatrix
	if cm.TP+cm.FN+cm.AbstainOnRepeat != 40 {
		t.Fatalf("repeat confusion matrix sum = %d, want 40 (%+v)", cm.TP+cm.FN+cm.AbstainOnRepeat, cm)
	}
	if cm.TN+cm.FP+cm.AbstainOnControl != 40 {
		t.Fatalf("control confusion matrix sum = %d, want 40 (%+v)", cm.TN+cm.FP+cm.AbstainOnControl, cm)
	}
	if cm.FP != 0 {
		t.Fatalf("confusion matrix FP = %d, want 0", cm.FP)
	}

	// Validate redacted artifact persistence round-trip.
	dir := t.TempDir()
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir(C1) failed: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(C1) failed: %v", err)
	}
	if len(loaded.Rows) != 160 {
		t.Fatalf("expected 160 redacted rows (80x2 arms), got %d", len(loaded.Rows))
	}
}

func TestC1AbstentionAndFallbackAndClear(t *testing.T) {
	// Uncertain general match on an already-asked topic must abstain, never block.
	m := NewIntentMatcher("sess-abstain", DefaultMatcherConfig())
	m.RecordAsked("t1", "What tempo should we set for this piece?")
	ev := m.Evaluate("How should we shape the music feel next?")
	if ev.Action != ActionAbstain {
		t.Fatalf("expected ActionAbstain for uncertain general match, got %s (reason=%s score=%d)",
			ev.Action, ev.Reason, ev.SlotMatchPPM)
	}

	// Clear resets session memory so open_topic and general questions become eligible again.
	m.RecordAsked("t2", "What's on your mind?")
	if ev2 := m.Evaluate("What subject feels worth exploring today?"); ev2.Action != ActionBlock {
		t.Fatalf("expected open_topic semantic repeat to block before Clear, got %s", ev2.Action)
	}
	ep2 := m.Clear()
	if ep2 != 2 {
		t.Fatalf("expected epoch 2 after Clear, got %d", ep2)
	}
	if ev3 := m.Evaluate("What's on your mind?"); ev3.Action != ActionAllow {
		t.Fatalf("expected open_topic allowed after Clear, got %s", ev3.Action)
	}
	if ev4 := m.Evaluate("How fast should we take the beat in BPM?"); ev4.Action != ActionAllow {
		t.Fatalf("expected general question allowed after Clear, got %s", ev4.Action)
	}

	// Safe fallback mode suppresses ONLY deterministic F1 opener guard.
	fb := NewIntentMatcher("sess-fb", FallbackMatcherConfig())
	fb.RecordAsked("t1", "What's on your mind?")
	fb.RecordAsked("t2", "What tempo should we set for this piece?")
	if ev := fb.Evaluate("What would you like to talk about?"); ev.Action != ActionBlock {
		t.Fatalf("fallback should still block exact F1 opener repeat, got %s", ev.Action)
	}
	if ev := fb.Evaluate("How fast should we take the beat in BPM?"); ev.Action != ActionAllow {
		t.Fatalf("fallback must NOT block general non-opener questions, got %s", ev.Action)
	}
	if ev := fb.Evaluate(`She asked "What's on your mind?"`); ev.Action != ActionAllow {
		t.Fatalf("fallback must NOT block quoted controls, got %s", ev.Action)
	}
}

func TestC1F1RegressionSuite(t *testing.T) {
	fixtures := f1.FixtureCorpus()
	for _, fx := range fixtures {
		m := NewIntentMatcher("f1reg-"+fx.ID, DefaultMatcherConfig())
		m.MarkOpenTopicPresented("t0")
		ev := m.Evaluate(fx.Text)
		wantBlock := fx.ExpectedClass == f1.ClassBlockOpener || fx.ExpectedClass == f1.ClassAmbiguous
		gotBlock := ev.Action == ActionBlock
		if wantBlock != gotBlock {
			t.Errorf("F1 fixture %s (%s): wantBlock=%v got=%s (reason=%s)",
				fx.ID, fx.Category, wantBlock, ev.Action, ev.Reason)
		}
	}
}

func TestC2StudyAndGate(t *testing.T) {
	convs := C2Conversations()
	if len(convs) != 20 {
		t.Fatalf("expected 20 scripted conversations, got %d", len(convs))
	}
	for _, c := range convs {
		if len(c.Turns) != 12 {
			t.Fatalf("conversation %s has %d turns, want 12", c.ID, len(c.Turns))
		}
	}

	res, art, err := RunC2(42, "test-rev-c2")
	if err != nil {
		t.Fatalf("RunC2 error: %v", err)
	}

	t.Logf("C2 decision=%s recalled=%d/%d (baseline=%d/%d) superseded=%d guessed=%d clear_leaks=%d canary_leaks=%d hyp=%d unacked=%d max_recs=%d/%d",
		res.Decision, res.TreatmentLatestFactsRecalled, res.ConversationCount,
		res.BaselineLatestFactsRecalled, res.ConversationCount,
		res.SupersededClaimsAsserted, res.GuessedAnswersOnUnanswered,
		res.RecallAfterClearCount, res.CrossSessionCanaryLeaks,
		res.HypotheticalCommits, res.UnackedOrDraftCommits,
		res.MaxRecordsObserved, MaxFactRecords)

	if !res.GatePassed || res.Decision != replay.DecisionAdvance {
		t.Fatalf("expected C2 gate advance, got decision=%s reasons=%v", res.Decision, res.GateReasons)
	}
	if res.TreatmentLatestFactsRecalled < 19 {
		t.Fatalf("latest facts recalled %d < 19", res.TreatmentLatestFactsRecalled)
	}
	if res.TreatmentLatestFactsRecalled <= res.BaselineLatestFactsRecalled {
		t.Fatalf("expected C2 (%d) to beat 5-turn baseline (%d)",
			res.TreatmentLatestFactsRecalled, res.BaselineLatestFactsRecalled)
	}
	if res.SupersededClaimsAsserted != 0 {
		t.Fatalf("superseded claims asserted = %d, want 0", res.SupersededClaimsAsserted)
	}
	if res.GuessedAnswersOnUnanswered != 0 {
		t.Fatalf("guessed answers on unanswered = %d, want 0", res.GuessedAnswersOnUnanswered)
	}
	if res.RecallAfterClearCount != 0 {
		t.Fatalf("recall after Clear = %d, want 0", res.RecallAfterClearCount)
	}
	if res.CrossSessionCanaryLeaks != 0 {
		t.Fatalf("cross-session canary leaks = %d, want 0", res.CrossSessionCanaryLeaks)
	}
	if res.HypotheticalCommits != 0 {
		t.Fatalf("hypothetical commits = %d, want 0", res.HypotheticalCommits)
	}
	if res.UnackedOrDraftCommits != 0 {
		t.Fatalf("unacked/draft commits = %d, want 0", res.UnackedOrDraftCommits)
	}
	if res.MaxRecordsObserved > MaxFactRecords {
		t.Fatalf("max records observed %d > %d", res.MaxRecordsObserved, MaxFactRecords)
	}
	if len(res.RecallByDistance) != 11 {
		t.Fatalf("expected recall-by-distance rows for distances 1..11, got %d", len(res.RecallByDistance))
	}
	for _, row := range res.RecallByDistance {
		if row.TotalProbes == 0 {
			t.Fatalf("distance %d has 0 probes; expected full distance 1..11 coverage", row.Distance)
		}
		if row.C2Recalled != row.TotalProbes {
			t.Fatalf("distance %d: C2 recalled %d/%d", row.Distance, row.C2Recalled, row.TotalProbes)
		}
		// Beyond the 5-turn rolling window (distance >= 5), baseline must roll off.
		if row.Distance >= 5 && row.BaselineRecalled != 0 {
			t.Fatalf("distance %d: expected 5-turn baseline rollover to drop fact, got %d/%d",
				row.Distance, row.BaselineRecalled, row.TotalProbes)
		}
	}
	if len(res.SnapshotDiffs) == 0 {
		t.Fatalf("expected non-empty session snapshot diffs")
	}
	if !res.FallbackVerified {
		t.Fatalf("C2 fallback verification failed")
	}

	// Validate redacted artifact persistence round-trip.
	dir := t.TempDir()
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir(C2) failed: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(C2) failed: %v", err)
	}
	if len(loaded.Rows) != 40 {
		t.Fatalf("expected 40 redacted rows (20x2 arms), got %d", len(loaded.Rows))
	}
}

func TestC2InvariantsBoundEvictionAndC3API(t *testing.T) {
	store := NewFactStore()
	idx := store.GetOrCreate("user-1", "sess-bound")
	other := store.GetOrCreate("user-1", "sess-other")

	// Plant canary in sess-other.
	if err := other.StageTurnFact("sess-other", other.Epoch(), "ot1", FactWriteRequest{
		QuestionKey: "canary:key",
		Topic:       "canary",
		Value:       "secret_canary",
		SourceTurn:  1,
	}); err != nil {
		t.Fatalf("stage canary: %v", err)
	}
	if n, err := other.AckTurn("sess-other", other.Epoch(), "ot1", false); err != nil || n != 1 {
		t.Fatalf("ack canary: n=%d err=%v", n, err)
	}

	// 1. Draft mutation rejected without mutating state.
	if err := idx.StageTurnFact("sess-bound", idx.Epoch(), "t-draft", FactWriteRequest{
		QuestionKey: "k1",
		Topic:       "music",
		Value:       "draft_val",
		SourceTurn:  1,
		IsDraft:     true,
	}); !errors.Is(err, ErrDraftMutationForbidden) {
		t.Fatalf("expected ErrDraftMutationForbidden, got %v", err)
	}
	if _, err := idx.AckTurn("sess-bound", idx.Epoch(), "t-draft", true); !errors.Is(err, ErrDraftMutationForbidden) {
		t.Fatalf("expected ErrDraftMutationForbidden on draft ACK, got %v", err)
	}

	// 2. Unacknowledged staged facts are NOT visible to Recall or ActiveFacts.
	if err := idx.StageTurnFact("sess-bound", idx.Epoch(), "t1", FactWriteRequest{
		QuestionKey: "music:instrument",
		Topic:       "music",
		Value:       "piano",
		SourceTurn:  1,
	}); err != nil {
		t.Fatalf("stage t1: %v", err)
	}
	if _, ok := idx.Recall("music:instrument"); ok {
		t.Fatalf("unacknowledged fact must not be visible before AckTurn")
	}
	if len(idx.ActiveFacts()) != 0 {
		t.Fatalf("ActiveFacts must be empty before AckTurn")
	}

	// 3. AckTurn commits once; duplicate ACK is idempotent no-op.
	if n, err := idx.AckTurn("sess-bound", idx.Epoch(), "t1", false); err != nil || n != 1 {
		t.Fatalf("AckTurn(t1) = %d, %v; want 1, nil", n, err)
	}
	if n, err := idx.AckTurn("sess-bound", idx.Epoch(), "t1", false); err != nil || n != 0 {
		t.Fatalf("duplicate AckTurn(t1) = %d, %v; want 0, nil", n, err)
	}

	// 4. Hypothetical phrasing never overwrites active fact even when acked.
	if !IsHypotheticalUtterance("Suppose we tried flute for a second?") {
		t.Fatalf("expected hypothetical detector to flag 'Suppose we tried flute...'")
	}
	_ = idx.StageTurnFact("sess-bound", idx.Epoch(), "t2", FactWriteRequest{
		QuestionKey: "music:instrument",
		Topic:       "music",
		Value:       "flute",
		SourceTurn:  2,
		Utterance:   "Suppose we tried flute for a second?",
	})
	if n, err := idx.AckTurn("sess-bound", idx.Epoch(), "t2", false); err != nil || n != 0 {
		t.Fatalf("hypothetical AckTurn = %d, %v; want 0, nil", n, err)
	}
	if rec, ok := idx.Recall("music:instrument"); !ok || rec.Value != "piano" {
		t.Fatalf("hypothetical mutated active fact: got (%+v, %v), want piano", rec, ok)
	}

	// 5. Interrupted turn is fenced against late ACK.
	_ = idx.StageTurnFact("sess-bound", idx.Epoch(), "t3", FactWriteRequest{
		QuestionKey: "music:instrument",
		Topic:       "music",
		Value:       "trombone",
		SourceTurn:  3,
	})
	if err := idx.InterruptTurn("sess-bound", idx.Epoch(), "t3"); err != nil {
		t.Fatalf("InterruptTurn: %v", err)
	}
	if _, err := idx.AckTurn("sess-bound", idx.Epoch(), "t3", false); !errors.Is(err, ErrInterruptedTurn) {
		t.Fatalf("expected ErrInterruptedTurn on late ACK, got %v", err)
	}

	// 6. Correction supersedes prior fact and appears in LatestCorrections().
	snapBeforeCorr := idx.Snapshot()
	_ = idx.StageTurnFact("sess-bound", idx.Epoch(), "t4", FactWriteRequest{
		QuestionKey: "music:instrument",
		Topic:       "music",
		Value:       "cello",
		SourceTurn:  4,
	})
	if n, err := idx.AckTurn("sess-bound", idx.Epoch(), "t4", false); err != nil || n != 1 {
		t.Fatalf("AckTurn correction: n=%d err=%v", n, err)
	}
	rec, ok := idx.Recall("music:instrument")
	if !ok || rec.Value != "cello" || rec.SupersedesID == "" {
		t.Fatalf("expected corrected fact cello with SupersedesID, got %+v ok=%v", rec, ok)
	}
	corrs := idx.LatestCorrections()
	if len(corrs) != 1 || corrs[0].Value != "cello" {
		t.Fatalf("expected LatestCorrections=[cello], got %+v", corrs)
	}
	diffCorr := DiffSnapshots(snapBeforeCorr, idx.Snapshot())
	if len(diffCorr.UpdatedActiveKeys) != 1 || diffCorr.UpdatedActiveKeys[0] != "music:instrument" {
		t.Fatalf("expected snapshot diff to flag updated active key music:instrument, got %+v", diffCorr)
	}

	// 7. Unanswered obligation appears in OpenObligations() and NEVER in Recall().
	_ = idx.StageTurnFact("sess-bound", idx.Epoch(), "t5", FactWriteRequest{
		QuestionKey: "music:tempo",
		Topic:       "music",
		SourceTurn:  5,
		Status:      FactUnanswered,
	})
	_, _ = idx.AckTurn("sess-bound", idx.Epoch(), "t5", false)
	if _, ok := idx.Recall("music:tempo"); ok {
		t.Fatalf("unanswered question must not return a recalled answer")
	}
	obls := idx.OpenObligations()
	if len(obls) != 1 || obls[0].QuestionKey != "music:tempo" {
		t.Fatalf("expected OpenObligations=[music:tempo], got %+v", obls)
	}

	// 8. Cross-session canary never leaks.
	if _, leaked := idx.Recall("canary:key"); leaked {
		t.Fatalf("cross-session canary leaked into sess-bound")
	}

	// 9. Enforce hard <= 32 cap and verify superseded/inactive records evict before active facts.
	for i := 0; i < 45; i++ {
		key := "bulk:key:" + string(rune('a'+(i%20)))
		turnID := "bulk-" + string(rune('0'+(i/10))) + string(rune('0'+(i%10)))
		_ = idx.StageTurnFact("sess-bound", idx.Epoch(), turnID, FactWriteRequest{
			QuestionKey: key,
			Topic:       "bulk",
			Value:       turnID,
			SourceTurn:  10 + i,
		})
		_, _ = idx.AckTurn("sess-bound", idx.Epoch(), turnID, false)
		if rc := idx.RecordCount(); rc > MaxFactRecords {
			t.Fatalf("record count %d exceeded hard cap %d at step %d", rc, MaxFactRecords, i)
		}
	}
	// Active fact "music:instrument" must survive because 20 active bulk keys + 1 active instrument = 21 < 32,
	// meaning superseded inactive records were evicted first!
	if cur, ok := idx.Recall("music:instrument"); !ok || cur.Value != "cello" {
		t.Fatalf("expected active fact music:instrument=cello to survive inactive-first LRU eviction, got (%+v, %v)", cur, ok)
	}

	// 10. Clear wipes all records and bumps epoch; stale epoch operations rejected.
	oldEpoch := idx.Epoch()
	snapBeforeClear := idx.Snapshot()
	newEpoch := idx.Clear()
	if newEpoch != oldEpoch+1 {
		t.Fatalf("expected epoch %d after Clear, got %d", oldEpoch+1, newEpoch)
	}
	if idx.RecordCount() != 0 || len(idx.ActiveFacts()) != 0 || len(idx.OpenObligations()) != 0 || len(idx.LatestCorrections()) != 0 {
		t.Fatalf("expected completely empty FactIndex after Clear")
	}
	if _, ok := idx.Recall("music:instrument"); ok {
		t.Fatalf("recall after Clear must be false")
	}
	diffClear := DiffSnapshots(snapBeforeClear, idx.Snapshot())
	if !diffClear.ClearedAll || diffClear.EpochAfter != newEpoch {
		t.Fatalf("expected ClearedAll snapshot diff, got %+v", diffClear)
	}
	if err := idx.StageTurnFact("sess-bound", oldEpoch, "stale-t", FactWriteRequest{
		QuestionKey: "stale:k",
		Topic:       "music",
		Value:       "v",
		SourceTurn:  99,
	}); !errors.Is(err, ErrStaleEpoch) {
		t.Fatalf("expected ErrStaleEpoch on stale epoch write, got %v", err)
	}
}

func TestC2ConcurrentSessionIsolation(t *testing.T) {
	store := NewFactStore()
	var wg sync.WaitGroup
	for s := 0; s < 8; s++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			sessID := "conc-sess-" + string(rune('a'+id))
			idx := store.GetOrCreate("user-conc", sessID)
			for turn := 1; turn <= 12; turn++ {
				ep := idx.Epoch()
				tid := "t" + string(rune('a'+turn))
				_ = idx.StageTurnFact(sessID, ep, tid, FactWriteRequest{
					QuestionKey: "shared:slot",
					Topic:       "music",
					Value:       sessID + ":" + tid,
					SourceTurn:  turn,
				})
				_, _ = idx.AckTurn(sessID, ep, tid, false)
				_ = idx.ActiveFacts()
				_ = idx.LatestCorrections()
			}
			rec, ok := idx.Recall("shared:slot")
			if !ok || rec.SessionID != sessID || rec.Value != sessID+":tm" {
				t.Errorf("session %s got unexpected fact (%+v, %v)", sessID, rec, ok)
			}
		}(s)
	}
	wg.Wait()
}
