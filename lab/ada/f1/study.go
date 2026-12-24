package f1

import (
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/ada/f1/internal/f1policy"
)

// ScenarioResult records the outcome of one deterministic F1 proof scenario.
type ScenarioResult struct {
	Name   string
	Passed bool
	Detail string
}

// ArmMetrics aggregates counts for one evaluation arm (control vs F1 treatment).
type ArmMetrics struct {
	Arm                   string
	AttemptedTurns        int
	OpenersAllowed        int
	DoubleAskCount        int
	LeakCount             int
	WrongSuppressionCount int
	FallbackCount         int
	RetryCount            int
}

// ConversationComparison compares Control (Enabled=false) vs F1 (Enabled=true) on one conversation.
type ConversationComparison struct {
	ID                       string
	Turns                    int
	ControlDoubleAsks        int
	TreatmentDoubleAsks      int
	TreatmentLeaks           int
	TreatmentWrongSuppress   int
	TreatmentFallbacks       int
	TreatmentCleanMedianUs   float64
	TreatmentCleanMedianChar int
}

// StudyResult is the structured, redacted report produced by RunStudy.
type StudyResult struct {
	ExperimentID          string
	Seed                  int64
	PolicySHA256          string
	AttemptedScenarios    int
	PassedScenarios       int
	FailedScenarios       int
	CharSplitCasesChecked int
	ControlMetrics        ArmMetrics
	TreatmentMetrics      ArmMetrics
	DoubleAskCount        int
	LeakCount             int
	WrongSuppressionCount int
	FallbackCount         int
	HoldbackMedianUs      float64
	HoldbackP95Us         float64
	HoldbackMedianChars   int
	HoldbackP95Chars      int
	Scenarios             []ScenarioResult
	Conversations         []ConversationComparison
	OfflineDecision       string
	LiveModelDecision     string
	RemainingUnknowns     []string
	RollbackCommand       string
}

type scriptedTurn struct {
	TurnID        string
	Topic         string
	ModelOutput   string
	RetryOutput   string
	RetryFails    bool
	IsControl     bool
	UserResponse  string
	UserConfident bool
	IsCorrection  bool
}

// RunStudy executes the complete controlled offline F1 proof suite and 10-conversation
// control-vs-treatment evaluation deterministically from seed.
func RunStudy(seed int64) (StudyResult, error) {
	rng := rand.New(rand.NewSource(seed))
	res := StudyResult{
		ExperimentID:      "F1",
		Seed:              seed,
		PolicySHA256:      f1policy.SourceSHA256,
		ControlMetrics:    ArmMetrics{Arm: "S0-control-disabled"},
		TreatmentMetrics:  ArmMetrics{Arm: "F1-enabled"},
		LiveModelDecision: "inconclusive",
		RemainingUnknowns: []string{
			"3 live-model spot checks pending live inference slot",
			"Browser and Safari end-to-end relay delivery pending coordinator integration",
			"Broader paraphrase coverage beyond deterministic English matcher deferred to C1",
		},
		RollbackCommand: "Set GuardConfig{Enabled: false} to disable F1 filtering while preserving S0 baseline; revert lab/ada/f1 if needed.",
	}

	addScenario := func(name string, passed bool, detail string) {
		res.Scenarios = append(res.Scenarios, ScenarioResult{Name: name, Passed: passed, Detail: detail})
		res.AttemptedScenarios++
		if passed {
			res.PassedScenarios++
		} else {
			res.FailedScenarios++
		}
	}

	// 1. Char-by-char split sweep across openers and ordinary controls.
	charCases, charPassed, charDetail := runCharSplitSweep()
	res.CharSplitCasesChecked = charCases
	addScenario("char_by_char_splits", charPassed, charDetail)

	// 2. All required adversarial & protocol scenarios.
	for _, fn := range []struct {
		name string
		run  func() (bool, string)
	}{
		{"repeated_variants_one_response", scenarioRepeatedVariants},
		{"delayed_duplicate_packets", scenarioDelayedDuplicatePackets},
		{"twelve_turn_conversation", scenarioTwelveTurnConversation},
		{"non_answer", scenarioNonAnswer},
		{"cancel_before_presentation", scenarioCancelBeforePresentation},
		{"cancel_after_presentation", scenarioCancelAfterPresentation},
		{"failed_ack", scenarioFailedAck},
		{"repeated_ack", scenarioRepeatedAck},
		{"lost_presentation_marker", scenarioLostPresentationMarker},
		{"failed_retry", scenarioFailedRetry},
		{"clear_reset", scenarioClearReset},
		{"concurrent_tabs_sessions", scenarioConcurrentTabs},
		{"model_switch", scenarioModelSwitch},
		{"private_draft_revocation", scenarioPrivateDraftRevocation},
		{"correction_supersedes_answer", scenarioCorrectionSupersedes},
		{"lru_eviction_pin", scenarioLRUEvictionPin},
		{"ambiguous_delivery_suppression", scenarioAmbiguousDelivery},
		{"holdback_cap_160", scenarioHoldbackCap160},
	} {
		ok, detail := fn.run()
		addScenario(fn.name, ok, detail)
	}

	// 3. 10 conversations of >=8 turns comparing Control (guard off) vs F1 (guard on).
	var holdbackUs []float64
	var holdbackChars []int

	scripts := buildTenConversations(rng)
	for idx, turns := range scripts {
		convID := fmt.Sprintf("conv-%02d", idx+1)
		ctrl := runConversationArm(turns, false, nil, nil)
		var convUs []float64
		var convChars []int
		trt := runConversationArm(turns, true, &convUs, &convChars)

		holdbackUs = append(holdbackUs, convUs...)
		holdbackChars = append(holdbackChars, convChars...)

		res.ControlMetrics.AttemptedTurns += ctrl.AttemptedTurns
		res.ControlMetrics.OpenersAllowed += ctrl.OpenersAllowed
		res.ControlMetrics.DoubleAskCount += ctrl.DoubleAskCount
		res.ControlMetrics.LeakCount += ctrl.LeakCount
		res.ControlMetrics.WrongSuppressionCount += ctrl.WrongSuppressionCount
		res.ControlMetrics.FallbackCount += ctrl.FallbackCount

		res.TreatmentMetrics.AttemptedTurns += trt.AttemptedTurns
		res.TreatmentMetrics.OpenersAllowed += trt.OpenersAllowed
		res.TreatmentMetrics.DoubleAskCount += trt.DoubleAskCount
		res.TreatmentMetrics.LeakCount += trt.LeakCount
		res.TreatmentMetrics.WrongSuppressionCount += trt.WrongSuppressionCount
		res.TreatmentMetrics.FallbackCount += trt.FallbackCount
		res.TreatmentMetrics.RetryCount += trt.RetryCount

		res.Conversations = append(res.Conversations, ConversationComparison{
			ID:                       convID,
			Turns:                    len(turns),
			ControlDoubleAsks:        ctrl.DoubleAskCount,
			TreatmentDoubleAsks:      trt.DoubleAskCount,
			TreatmentLeaks:           trt.LeakCount,
			TreatmentWrongSuppress:   trt.WrongSuppressionCount,
			TreatmentFallbacks:       trt.FallbackCount,
			TreatmentCleanMedianUs:   percentileFloat(convUs, 0.50),
			TreatmentCleanMedianChar: percentileInt(convChars, 0.50),
		})
	}

	res.DoubleAskCount = res.TreatmentMetrics.DoubleAskCount
	res.LeakCount = res.TreatmentMetrics.LeakCount
	res.WrongSuppressionCount = res.TreatmentMetrics.WrongSuppressionCount
	res.FallbackCount = res.TreatmentMetrics.FallbackCount
	res.HoldbackMedianUs = percentileFloat(holdbackUs, 0.50)
	res.HoldbackP95Us = percentileFloat(holdbackUs, 0.95)
	res.HoldbackMedianChars = percentileInt(holdbackChars, 0.50)
	res.HoldbackP95Chars = percentileInt(holdbackChars, 0.95)

	if res.FailedScenarios == 0 && res.DoubleAskCount == 0 && res.LeakCount == 0 && res.WrongSuppressionCount == 0 {
		res.OfflineDecision = "advance"
	} else {
		res.OfflineDecision = "retire"
	}
	return res, nil
}

func runCharSplitSweep() (int, bool, string) {
	openers := []string{
		"What's on your mind?",
		"What’s on your mind?",
		"What is on your mind today?",
		"So, what's on your mind?",
		"What would you like to talk about?",
	}
	controls := []string{
		"What's on your mind about the cello?",
		`She asked "What's on your mind?" during rehearsal.`,
		"Harmonies in D minor use a raised seventh.",
	}
	checked := 0
	for _, op := range openers {
		runes := []rune(op)
		for pos := 1; pos <= len(runes); pos++ {
			checked++
			st := NewSessionStore()
			s := st.GetOrCreate("u", "char")
			ep := s.Epoch()
			_, _ = s.Reserve(ep, "t0", IntentOpenTopic, false)
			_, _ = s.MarkPresented(ep, "t0", IntentOpenTopic, false)
			g := NewStreamGuard(GuardConfig{
				Enabled: true,
				Topic:   "harmonies",
				Session: s,
				Epoch:   ep,
				TurnID:  "t1",
				RetryFn: func(req RetryRequest) (string, error) {
					return "Harmonies in C major stack major and minor thirds.", nil
				},
			})
			var deltas []string
			deltas = append(deltas, g.Push(string(runes[:pos]))...)
			if pos < len(runes) {
				deltas = append(deltas, g.Push(string(runes[pos:]))...)
			}
			fl, err := g.Flush()
			if err != nil {
				return checked, false, err.Error()
			}
			deltas = append(deltas, fl.EmittedDeltas...)
			joined := strings.Join(deltas, "")
			if joined != fl.AcceptedText || containsBlockedOpenerText(joined) {
				return checked, false, fmt.Sprintf("opener leak at pos=%d for %q: %q", pos, op, joined)
			}
			for _, cl := range fl.Clauses {
				if containsBlockedOpenerText(cl) {
					return checked, false, fmt.Sprintf("clause leak at pos=%d for %q", pos, op)
				}
			}
		}
	}
	for _, ctrl := range controls {
		runes := []rune(ctrl)
		for pos := 1; pos <= len(runes); pos++ {
			checked++
			st := NewSessionStore()
			s := st.GetOrCreate("u", "ctrl")
			ep := s.Epoch()
			_, _ = s.Reserve(ep, "t0", IntentOpenTopic, false)
			_, _ = s.MarkPresented(ep, "t0", IntentOpenTopic, false)
			g := NewStreamGuard(GuardConfig{Enabled: true, Session: s, Epoch: ep, TurnID: "t1"})
			var deltas []string
			deltas = append(deltas, g.Push(string(runes[:pos]))...)
			if pos < len(runes) {
				deltas = append(deltas, g.Push(string(runes[pos:]))...)
			}
			fl, err := g.Flush()
			if err != nil {
				return checked, false, err.Error()
			}
			deltas = append(deltas, fl.EmittedDeltas...)
			if strings.Join(deltas, "") != ctrl {
				return checked, false, fmt.Sprintf("control altered at pos=%d for %q", pos, ctrl)
			}
		}
	}
	return checked, true, fmt.Sprintf("checked=%d zero_leaks zero_wrong_suppressions", checked)
}

func scenarioRepeatedVariants() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "rep")
	ep := s.Epoch()
	g := NewStreamGuard(GuardConfig{Enabled: true, Session: s, Epoch: ep, TurnID: "t1"})
	d := g.Push("What's on your mind? So, what would you like to talk about?")
	fl, _ := g.Flush()
	d = append(d, fl.EmittedDeltas...)
	if strings.Join(d, "") != "What's on your mind?" || !fl.OpenerAllowed || fl.OpenerSuppressedCount != 1 {
		return false, fmt.Sprintf("unexpected first-turn double opener output: %q", strings.Join(d, ""))
	}
	_, _ = s.MarkPresented(ep, "t1", IntentOpenTopic, false)
	g2 := NewStreamGuard(GuardConfig{Enabled: true, Topic: "piano", Session: s, Epoch: ep, TurnID: "t2"})
	_ = g2.Push("What's on your mind? What is on your mind today?")
	fl2, _ := g2.Flush()
	if !fl2.FallbackUsed || containsBlockedOpenerText(fl2.AcceptedText) {
		return false, fmt.Sprintf("second-turn double opener failed: %+v", fl2)
	}
	return true, "first_turn_emitted_1 second_turn_blocked_both_with_fallback"
}

func scenarioDelayedDuplicatePackets() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "dup")
	ep := s.Epoch()
	ok1, err1 := s.Reserve(ep, "t1", IntentOpenTopic, false)
	ok2, err2 := s.Reserve(ep, "t1", IntentOpenTopic, false) // duplicate reserve same turn
	if err1 != nil || !ok1 || err2 != nil || !ok2 {
		return false, "same-turn idempotent reserve failed"
	}
	c1, _ := s.MarkPresented(ep, "t1", IntentOpenTopic, false)
	v := s.StateVersion()
	c2, _ := s.MarkPresented(ep, "t1", IntentOpenTopic, false) // delayed duplicate packet
	if !c1 || c2 || s.StateVersion() != v {
		return false, "delayed duplicate presentation mutated state"
	}
	return true, "idempotent_reserve_and_presented"
}

func scenarioTwelveTurnConversation() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "12turn")
	ep := s.Epoch()
	openersEmitted := 0
	for i := 1; i <= 12; i++ {
		tid := fmt.Sprintf("turn-%02d", i)
		g := NewStreamGuard(GuardConfig{
			Enabled: true,
			Topic:   "harmonies",
			Session: s,
			Epoch:   ep,
			TurnID:  tid,
			RetryFn: func(req RetryRequest) (string, error) {
				return "Continuing with harmonies in D minor.", nil
			},
		})
		var text string
		switch i {
		case 1:
			text = "What's on your mind?"
		case 6, 9, 12:
			text = "Harmonies evolve nicely with suspensions. What is on your mind today?"
		default:
			text = fmt.Sprintf("Turn %d explores chord inversions over a cello drone.", i)
		}
		_ = g.Push(text)
		fl, _ := g.Flush()
		if fl.OpenerAllowed {
			openersEmitted++
			_, _ = s.MarkPresented(ep, tid, IntentOpenTopic, false)
		}
		if i > 1 && containsBlockedOpenerText(fl.AcceptedText) {
			return false, fmt.Sprintf("turn %d leaked opener: %q", i, fl.AcceptedText)
		}
		_ = s.RecordPendingExchange(ep, tid, fmt.Sprintf("topic_%d", i), "harmonies", false)
		_, _ = s.AckTurn(ep, tid, false)
	}
	if openersEmitted != 1 || s.HistoryCount() != MaxAcknowledgedHistory || s.CanAskOpener() {
		return false, fmt.Sprintf("openers=%d hist=%d canAsk=%v", openersEmitted, s.HistoryCount(), s.CanAskOpener())
	}
	return true, "12_turns_1_opener_pinned_past_5_exchange_eviction"
}

func scenarioNonAnswer() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "nonans")
	ep := s.Epoch()
	_, _ = s.Reserve(ep, "t1", IntentOpenTopic, false)
	_, _ = s.MarkPresented(ep, "t1", IntentOpenTopic, false)
	if err := s.LinkAnswer(ep, IntentOpenTopic, "u1", false, false); err != nil {
		return false, err.Error()
	}
	rec, ok := s.GetIntent(IntentOpenTopic)
	if !ok || rec.Status != StatusUnanswered || s.CanAskOpener() {
		return false, fmt.Sprintf("non-answer state invalid: %+v canAsk=%v", rec, s.CanAskOpener())
	}
	return true, "marked_unanswered_and_suppressed"
}

func scenarioCancelBeforePresentation() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "cancel-pre")
	ep := s.Epoch()
	_, _ = s.Reserve(ep, "t1", IntentOpenTopic, false)
	discarded, err := s.DiscardUnseenReservation(ep, "t1", IntentOpenTopic)
	if err != nil || !discarded || !s.CanAskOpener() {
		return false, "unseen reservation not discarded cleanly"
	}
	return true, "unseen_reservation_discarded_eligibility_restored"
}

func scenarioCancelAfterPresentation() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "cancel-post")
	ep := s.Epoch()
	_, _ = s.Reserve(ep, "t1", IntentOpenTopic, false)
	_ = s.RecordPendingExchange(ep, "t1", IntentOpenTopic, "", false)
	_, _ = s.MarkPresented(ep, "t1", IntentOpenTopic, false)
	discarded, err := s.DiscardUnseenReservation(ep, "t1", IntentOpenTopic)
	if err != nil || discarded || s.CanAskOpener() {
		return false, "presented opener wrongly discarded"
	}
	if committed, err := s.AckTurn(ep, "t1", false); committed || err == nil {
		return false, "interrupted opener must not commit on late ACK"
	}
	return true, "presented_latch_kept_without_history_commit"
}

func scenarioFailedAck() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "fail-ack")
	ep := s.Epoch()
	_, _ = s.Reserve(ep, "t1", IntentOpenTopic, false)
	_ = s.RecordPendingExchange(ep, "t1", IntentOpenTopic, "cello", false)
	_, _ = s.MarkPresented(ep, "t1", IntentOpenTopic, false)
	// No ACK arrives; playback fails and turn is stopped.
	_, _ = s.DiscardUnseenReservation(ep, "t1", IntentOpenTopic)
	if s.HistoryCount() != 0 || s.CanAskOpener() {
		return false, "failed ACK left phantom history or lost latch"
	}
	return true, "no_phantom_answer_latch_preserved"
}

func scenarioRepeatedAck() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "rep-ack")
	ep := s.Epoch()
	_ = s.RecordPendingExchange(ep, "t1", "q1", "cello", false)
	ok1, err1 := s.AckTurn(ep, "t1", false)
	v := s.StateVersion()
	ok2, err2 := s.AckTurn(ep, "t1", false)
	if err1 != nil || !ok1 || err2 != nil || ok2 || s.HistoryCount() != 1 || s.StateVersion() != v {
		return false, "repeated ACK duplicated history or mutated version"
	}
	return true, "ack_committed_once"
}

func scenarioLostPresentationMarker() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "lost-pres")
	other := st.GetOrCreate("u", "other-sess")
	ep := s.Epoch()
	_, _ = s.Reserve(ep, "t1", IntentOpenTopic, false)
	// Client records local latch; relay receipt lost.
	if err := s.LatchLocalPresented(ep, "t1", IntentOpenTopic); err != nil {
		return false, err.Error()
	}
	if s.CanAskOpener() || !other.CanAskOpener() {
		return false, "local latch did not isolate to single session"
	}
	rEp, rTurn, rIntent, pending := s.PendingPresentationResend()
	if !pending || rEp != ep || rTurn != "t1" || rIntent != IntentOpenTopic {
		return false, "missing pending resend payload"
	}
	if _, err := s.MarkPresented(rEp, rTurn, rIntent, false); err != nil {
		return false, err.Error()
	}
	if _, _, _, stillPending := s.PendingPresentationResend(); stillPending {
		return false, "resend flag not cleared after receipt"
	}
	return true, "lost_receipt_resent_and_isolated"
}

func scenarioFailedRetry() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "fail-retry")
	ep := s.Epoch()
	_, _ = s.Reserve(ep, "t0", IntentOpenTopic, false)
	_, _ = s.MarkPresented(ep, "t0", IntentOpenTopic, false)

	g1 := NewStreamGuard(GuardConfig{
		Enabled: true,
		Topic:   "cello",
		Session: s,
		Epoch:   ep,
		TurnID:  "t1",
		RetryFn: func(req RetryRequest) (string, error) {
			return "", errors.New("upstream error")
		},
	})
	_ = g1.Push("What's on your mind?")
	fl1, _ := g1.Flush()
	if fl1.Status != GuardFallback || !fl1.FallbackUsed || containsBlockedOpenerText(fl1.AcceptedText) {
		return false, "failed retry did not emit reviewed fallback"
	}

	g2 := NewStreamGuard(GuardConfig{
		Enabled:   true,
		Session:   s,
		Epoch:     ep,
		TurnID:    "t2",
		Fallbacks: []FallbackEntry{},
		RetryFn: func(req RetryRequest) (string, error) {
			return "What would you like to talk about?", nil
		},
	})
	_ = g2.Push("What's on your mind?")
	fl2, _ := g2.Flush()
	if fl2.Status != GuardRequestRetry || fl2.AcceptedText != "" {
		return false, "empty fallback set did not return GuardRequestRetry"
	}
	return true, "reviewed_fallback_and_explicit_request_retry_verified"
}

func scenarioClearReset() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "clear")
	ep1 := s.Epoch()
	_, _ = s.Reserve(ep1, "t1", IntentOpenTopic, false)
	_, _ = s.MarkPresented(ep1, "t1", IntentOpenTopic, false)
	ep2 := st.Clear("u", "clear")
	if ep2 != ep1+1 || !s.CanAskOpener() {
		return false, "clear did not restore fresh epoch eligibility"
	}
	// Exactly one new opportunity after reset
	g1 := NewStreamGuard(GuardConfig{Enabled: true, Session: s, Epoch: ep2, TurnID: "t2"})
	_ = g1.Push("What's on your mind?")
	fl1, _ := g1.Flush()
	_, _ = s.MarkPresented(ep2, "t2", IntentOpenTopic, false)
	g2 := NewStreamGuard(GuardConfig{Enabled: true, Topic: "harmonies", Session: s, Epoch: ep2, TurnID: "t3"})
	_ = g2.Push("What's on your mind?")
	fl2, _ := g2.Flush()
	if !fl1.OpenerAllowed || fl2.OpenerAllowed || !fl2.FallbackUsed {
		return false, "reset did not grant exactly one opportunity"
	}
	return true, "clear_restored_exactly_one_opportunity"
}

func scenarioConcurrentTabs() (bool, string) {
	st := NewSessionStore()
	var wg sync.WaitGroup
	errCh := make(chan string, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			uid := fmt.Sprintf("user-%d", idx/2)
			sid := fmt.Sprintf("tab-%d", idx)
			s := st.GetOrCreate(uid, sid)
			ep := s.Epoch()
			g1 := NewStreamGuard(GuardConfig{Enabled: true, Session: s, Epoch: ep, TurnID: "t1"})
			_ = g1.Push("What's on your mind?")
			fl1, _ := g1.Flush()
			if !fl1.OpenerAllowed {
				errCh <- fmt.Sprintf("%s/%s turn1 denied", uid, sid)
				return
			}
			_, _ = s.MarkPresented(ep, "t1", IntentOpenTopic, false)
			g2 := NewStreamGuard(GuardConfig{Enabled: true, Topic: "harmonies", Session: s, Epoch: ep, TurnID: "t2"})
			_ = g2.Push("What's on your mind?")
			fl2, _ := g2.Flush()
			if fl2.OpenerAllowed || containsBlockedOpenerText(fl2.AcceptedText) {
				errCh <- fmt.Sprintf("%s/%s turn2 leaked", uid, sid)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		return false, e
	}
	return true, "4_concurrent_sessions_isolated"
}

func scenarioModelSwitch() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "model")
	ep := s.Epoch()
	s.SetModel("qwen3-1.7b")
	_, _ = s.Reserve(ep, "t1", IntentOpenTopic, false)
	_, _ = s.MarkPresented(ep, "t1", IntentOpenTopic, false)
	s.SetModel("qwen3-1.7b-quant")
	if s.Epoch() != ep || s.CanAskOpener() {
		return false, "model switch broke opener suppression"
	}
	return true, "model_switch_preserved_epoch_and_latch"
}

func scenarioPrivateDraftRevocation() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "draft")
	ep := s.Epoch()
	snap := s.Snapshot()
	v0 := s.StateVersion()

	draftGuard := NewStreamGuard(GuardConfig{
		Enabled:  true,
		Session:  s,
		Snapshot: &snap,
		Epoch:    ep,
		TurnID:   "draft-1",
		IsDraft:  true,
	})
	_ = draftGuard.Push("What's on your mind?")
	_, _ = draftGuard.Flush()

	if s.StateVersion() != v0 || !s.CanAskOpener() {
		return false, "private draft mutated session memory"
	}
	// Now mutate session via final turn and verify stale preview snapshot is invalidated.
	_, _ = s.Reserve(ep, "final-1", IntentOpenTopic, false)
	if s.IsDraftSnapshotValid(snap) {
		return false, "stale preview snapshot was not invalidated"
	}
	return true, "draft_isolated_and_stale_snapshot_invalidated"
}

func scenarioCorrectionSupersedes() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "corr")
	ep := s.Epoch()
	_, _ = s.Reserve(ep, "t1", IntentOpenTopic, false)
	_, _ = s.MarkPresented(ep, "t1", IntentOpenTopic, false)
	_ = s.LinkAnswer(ep, IntentOpenTopic, "ans-cello", true, false)
	_ = s.LinkAnswer(ep, IntentOpenTopic, "ans-piano", true, true)
	rec, ok := s.GetIntent(IntentOpenTopic)
	if !ok || rec.AnswerTurnID != "ans-piano" || rec.CorrectionPointer != "ans-cello" {
		return false, fmt.Sprintf("correction pointer invalid: %+v", rec)
	}
	return true, "correction_superseded_earlier_answer"
}

func scenarioLRUEvictionPin() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "lru")
	ep := s.Epoch()
	_, _ = s.Reserve(ep, "t0", IntentOpenTopic, false)
	_, _ = s.MarkPresented(ep, "t0", IntentOpenTopic, false)
	for i := 0; i < 40; i++ {
		_ = s.RecordOtherIntent(ep, fmt.Sprintf("t-%d", i), fmt.Sprintf("intent_%d", i), StatusAnswered)
	}
	if s.OtherIntentCount() != MaxOtherIntents || s.CanAskOpener() {
		return false, fmt.Sprintf("lru=%d canAsk=%v", s.OtherIntentCount(), s.CanAskOpener())
	}
	return true, "pinned_open_topic_survived_lru_cap_32"
}

func scenarioAmbiguousDelivery() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "ambig")
	ep := s.Epoch()
	if err := s.SuppressOnAmbiguousDelivery(ep, IntentOpenTopic); err != nil {
		return false, err.Error()
	}
	if s.CanAskOpener() {
		return false, "ambiguous delivery did not suppress future openers"
	}
	return true, "ambiguous_delivery_failed_closed"
}

func scenarioHoldbackCap160() (bool, string) {
	st := NewSessionStore()
	s := st.GetOrCreate("u", "cap160")
	ep := s.Epoch()
	_, _ = s.Reserve(ep, "t0", IntentOpenTopic, false)
	_, _ = s.MarkPresented(ep, "t0", IntentOpenTopic, false)
	g := NewStreamGuard(GuardConfig{Enabled: true, Topic: "harmonies", Session: s, Epoch: ep, TurnID: "t1"})
	// Repeated valid lead-in tokens exceeding 160 chars without resolving into a sentence.
	unresolved := strings.Repeat("so, well, okay, now, ", 10) + "what's on your mind"
	_ = g.Push(unresolved)
	fl, _ := g.Flush()
	if !fl.HoldbackStats.OverflowedCap || fl.HoldbackStats.MaxHeldChars > MaxHoldbackChars || !fl.FallbackUsed {
		return false, fmt.Sprintf("cap160 failed: stats=%+v fallback=%v", fl.HoldbackStats, fl.FallbackUsed)
	}
	return true, fmt.Sprintf("capped_at_%d_chars_with_fallback", fl.HoldbackStats.MaxHeldChars)
}

func buildTenConversations(rng *rand.Rand) [][]scriptedTurn {
	topics := []string{"harmonies", "cello", "piano", "story", "leaves", "harmonies", "cello", "piano", "story", "leaves"}
	openers := []string{
		"What's on your mind?",
		"What’s on your mind?",
		"What is on your mind today?",
		"So, what's on your mind?",
		"What would you like to talk about?",
	}
	controls := []string{
		"What's on your mind about the cello?",
		`She asked "What's on your mind?" during the workshop.`,
		"Did you mean C major or A minor?",
		`The chapter titled "What's on Your Mind" explains conversational prompts.`,
	}

	convs := make([][]scriptedTurn, 10)
	for c := 0; c < 10; c++ {
		topic := topics[c]
		numTurns := 8 + (c % 5) // 8..12 turns each
		turns := make([]scriptedTurn, 0, numTurns)
		for t := 0; t < numTurns; t++ {
			tid := fmt.Sprintf("c%02d-t%02d", c+1, t+1)
			var st scriptedTurn
			st.TurnID = tid
			st.Topic = topic
			switch t {
			case 0:
				st.ModelOutput = openers[c%len(openers)]
				st.UserResponse = "I am thinking about " + topic
				st.UserConfident = true
			case 2:
				// Repeated standalone opener -> tests single retry or fallback
				st.ModelOutput = openers[(c+1)%len(openers)]
				if c%3 == 0 {
					st.RetryFails = true
				} else {
					st.RetryOutput = fmt.Sprintf("Staying on %s, let us examine the main motif closely.", topic)
				}
			case 4:
				// Control utterance (must NOT be suppressed!)
				st.ModelOutput = controls[c%len(controls)]
				st.IsControl = true
			case 6:
				// Trailing repeated opener after substantive answer
				st.ModelOutput = fmt.Sprintf("That %s idea builds cleanly across two measures. %s", topic, openers[(c+2)%len(openers)])
			default:
				// Clean ordinary reply (measures clean guard delay)
				lead := "Notice how"
				if rng.Intn(2) == 0 {
					lead = "Working with"
				}
				st.ModelOutput = fmt.Sprintf("%s %s gives a clear structure on turn %d.", lead, topic, t+1)
			}
			turns = append(turns, st)
		}
		convs[c] = turns
	}
	return convs
}

func runConversationArm(turns []scriptedTurn, enabled bool, cleanUs *[]float64, cleanChars *[]int) ArmMetrics {
	st := NewSessionStore()
	s := st.GetOrCreate("study-user", fmt.Sprintf("arm-%t", enabled))
	ep := s.Epoch()
	var m ArmMetrics
	if enabled {
		m.Arm = "F1-enabled"
	} else {
		m.Arm = "S0-control-disabled"
	}

	openerSeen := false
	for _, tr := range turns {
		m.AttemptedTurns++
		g := NewStreamGuard(GuardConfig{
			Enabled: enabled,
			Topic:   tr.Topic,
			Session: s,
			Epoch:   ep,
			TurnID:  tr.TurnID,
			RetryFn: func(req RetryRequest) (string, error) {
				if tr.RetryFails {
					return "", errors.New("simulated retry failure")
				}
				return tr.RetryOutput, nil
			},
		})

		// Stream in realistic small chunks (3 runes at a time).
		runes := []rune(tr.ModelOutput)
		var deltas []string
		for i := 0; i < len(runes); i += 3 {
			end := i + 3
			if end > len(runes) {
				end = len(runes)
			}
			deltas = append(deltas, g.Push(string(runes[i:end]))...)
		}
		fl, _ := g.Flush()
		deltas = append(deltas, fl.EmittedDeltas...)
		joined := strings.Join(deltas, "")

		if fl.RetryAttempted {
			m.RetryCount++
		}
		if fl.FallbackUsed {
			m.FallbackCount++
		}

		// Measure opener count across all surfaces (delta display, clauses, accepted text).
		emittedOpener := containsBlockedOpenerText(joined)
		if tr.IsControl {
			if joined != tr.ModelOutput {
				m.WrongSuppressionCount++
			}
		} else if emittedOpener {
			if !openerSeen {
				openerSeen = true
				m.OpenersAllowed++
				if enabled {
					_, _ = s.MarkPresented(ep, tr.TurnID, IntentOpenTopic, false)
				}
			} else {
				m.DoubleAskCount++
				m.LeakCount++
			}
		} else if cleanUs != nil && cleanChars != nil && !fl.RetryAttempted && !fl.FallbackUsed && fl.OpenerSuppressedCount == 0 {
			*cleanUs = append(*cleanUs, fl.HoldbackStats.FirstReleaseUs)
			*cleanChars = append(*cleanChars, fl.HoldbackStats.MaxHeldChars)
		}

		// Verify replay/clause parity with delta display.
		if joined != fl.AcceptedText {
			m.LeakCount++
		}
		if !tr.IsControl && openerSeen && !fl.OpenerAllowed && enabled {
			for _, cl := range fl.Clauses {
				if containsBlockedOpenerText(cl) {
					m.LeakCount++
				}
			}
		}

		_ = s.RecordPendingExchange(ep, tr.TurnID, tr.TurnID, tr.Topic, false)
		_, _ = s.AckTurn(ep, tr.TurnID, false)
		if tr.UserResponse != "" && openerSeen && enabled {
			_ = s.LinkAnswer(ep, IntentOpenTopic, "user-"+tr.TurnID, tr.UserConfident, tr.IsCorrection)
		}
	}
	return m
}

func containsBlockedOpenerText(text string) bool {
	for _, cl := range SplitClauses(text) {
		r := MatchIntent(cl)
		if r.Class == ClassBlockOpener || r.Class == ClassAmbiguous {
			return true
		}
	}
	return false
}

func percentileFloat(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	idx := int(float64(len(cp)-1) * p)
	return cp[idx]
}

func percentileInt(vals []int, p float64) int {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]int(nil), vals...)
	sort.Ints(cp)
	idx := int(float64(len(cp)-1) * p)
	return cp[idx]
}
