package review_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/intervention"
	"github.com/WillBeebe/cogitamus/lab/investigation"
	"github.com/WillBeebe/cogitamus/lab/recursive/learn"
	"github.com/WillBeebe/cogitamus/lab/skepticism"
	"github.com/WillBeebe/cogitamus/lab/trust"
	"github.com/WillBeebe/cogitamus/lab/uncertainty"
	"github.com/WillBeebe/cogitamus/lab/verification"
	"github.com/WillBeebe/cogitamus/review"
)

// Recorded decisions are assertions only. No answers, simulator labels,
// final scores or private keys are needed by the rules being replayed.
func trace(t *testing.T, study string, dst any) {
	t.Helper()
	b, err := os.ReadFile("../lab/talk/" + study + "-evidence/trace.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, dst); err != nil {
		t.Fatal(study, err)
	}
}

func TestRecordedInquiry(t *testing.T) {
	var trustLog struct {
		Cases []struct{ Decision trust.Plan }
	}
	trace(t, "trust", &trustLog)
	if len(trustLog.Cases) != 160 {
		t.Fatal("incomplete trust trace")
	}
	for i, c := range trustLog.Cases {
		d := c.Decision
		if review.ShouldConsult(d.Conflict, d.Echo) != (d.Next >= 0) {
			t.Fatal("trust", i)
		}
	}
	var inquiry struct {
		Runs []struct{ Result investigation.Result }
	}
	trace(t, "investigation", &inquiry)
	if len(inquiry.Runs) != 4 {
		t.Fatal("incomplete inquiry trace")
	}
	for i, run := range inquiry.Runs {
		r := run.Result
		pick := -1
		if review.Supported(r.Prob[r.Best], r.Support) {
			pick = r.Best
		}
		if pick != r.Pick {
			t.Fatal("investigation", i)
		}
	}
	var confirmations struct {
		Runs []struct{ Verdict intervention.Verdict }
	}
	trace(t, "intervention", &confirmations)
	if len(confirmations.Runs) != 5 {
		t.Fatal("incomplete confirmation trace")
	}
	for i, run := range confirmations.Runs {
		v := run.Verdict
		if review.Exposed(v.Reversals, v.Replicated) != v.Exposed {
			t.Fatal("intervention", i)
		}
	}
}

func TestRecordedVerifier(t *testing.T) {
	var log struct {
		Sessions struct {
			Audit struct{ Decisions []verification.Verdict }
		}
	}
	trace(t, "verifier", &log)
	if len(log.Sessions.Audit.Decisions) != 64 {
		t.Fatal("incomplete audit trace")
	}
	var prev verification.Signal
	for i, d := range log.Sessions.Audit.Decisions {
		paired := !prev.Quarantined && review.Pair(prev.Streak)
		switchSource := prev.Quarantined || review.Quarantine(d.After.Streak, d.After.Conflicts)
		if prev != d.Signal || paired != d.Paired || switchSource != d.After.Quarantined {
			t.Fatal("verifier", i)
		}
		prev = d.After
	}
}

func TestRecordedReviews(t *testing.T) {
	var stages struct{ Runs []learn.Result }
	trace(t, "recursive", &stages)
	if len(stages.Runs) != 5 {
		t.Fatal("incomplete recursive trace")
	}
	for i, run := range stages.Runs {
		best := -1
		for j, s := range run.Stages {
			take := j == 0 || review.Accept(best, s.Errors, 64, learn.MinGain)
			if take != s.Accepted {
				t.Fatal("stage", i, j)
			}
			if take {
				best = s.Errors
			}
		}
		if best < 0 || review.Unresolved(best, learn.Tolerance) != run.Unresolved {
			t.Fatal("unresolved", i)
		}
	}
	var lessons struct {
		Runs []struct {
			Lesson uncertainty.Lesson
			Review *uncertainty.Decision
		}
	}
	trace(t, "uncertainty", &lessons)
	if len(lessons.Runs) != 5 {
		t.Fatal("incomplete lessons trace")
	}
	for i, run := range lessons.Runs {
		r := run.Review
		if run.Lesson.Review() != (r != nil) {
			t.Fatal("request", i)
		}
		if r != nil && review.Accept(r.Before, r.After, 32, uncertainty.MinGain) != r.Accepted {
			t.Fatal("replace", i)
		}
	}
}

func TestRecordedPurchases(t *testing.T) {
	var log struct {
		Sessions struct {
			Learn struct{ Decisions []skepticism.Verdict }
		}
	}
	trace(t, "skepticism", &log)
	if len(log.Sessions.Learn.Decisions) != skepticism.Rounds {
		t.Fatal("incomplete purchases trace")
	}
	var memory skepticism.Memory
	for i, d := range log.Sessions.Learn.Decisions {
		// Allocate using only prior purchases, with all lesson counts absent.
		p := memory.Plan("learn", i, [skepticism.Teachers]uncertainty.Lesson{})
		if p != d.Plan {
			t.Fatal("plan or memory", i)
		}
		for j := range skepticism.Teachers {
			h := review.History{Checks: memory.Seen[j], Conflicts: memory.Miss[j]}
			checked, disagrees := false, false
			for k, pick := range p.Picks {
				if pick == j {
					checked, disagrees = true, d.Disagree[k]
					memory.Seen[j]++
					if disagrees {
						memory.Miss[j]++
					}
				}
			}
			reverse, err := h.Reverse(checked, disagrees)
			if err != nil || reverse != d.Reverse[j] {
				t.Fatal("orientation", i, j, err)
			}
		}
	}
}
