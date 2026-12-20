package async

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/base/memoria"
)

func TestDisjointSchedulesAndBalancedCorpus(t *testing.T) {
	orders := schedules()
	if len(orders) != 180 {
		t.Fatal(len(orders))
	}
	seen := make(map[[6]int]bool)
	for _, s := range orders {
		if seen[s] || slices.Index(s[:], 2) > slices.Index(s[:], 3) || slices.Index(s[:], 4) > slices.Index(s[:], 5) {
			t.Fatalf("repeated or inverted interleaving: %v", s)
		}
		seen[s] = true
	}
	unique := map[string]bool{}
	epochs := map[uint64]bool{}
	for split, cases := range [][]Candidate{Practice(), HeldOut()} {
		var cells [3][3]int
		for _, c := range cases {
			raw, err := json.Marshal(c.Trace)
			if err != nil || unique[string(raw)] || len(c.Trace.Events) != 9 {
				t.Fatalf("trace %s, err %v", raw, err)
			}
			unique[string(raw)] = true
			if split == 0 {
				epochs[c.Trace.Epoch] = true
			} else if epochs[c.Trace.Epoch] {
				t.Fatal("practice epoch in test")
			}
			cells[c.distance][c.delivery]++
		}
		for _, row := range cells {
			for _, n := range row {
				if n != []int{24, 36}[split] {
					t.Fatal(cells)
				}
			}
		}
	}
}

func TestLearnerFollowsOnlyPracticeOutcomes(t *testing.T) {
	// Reassign the measured successes to a different cell. The fixed
	// baselines must keep their rankings while Cogito follows the data.
	learn := func(x, y int) []selection {
		var events []memoria.Event
		for _, c := range Practice() {
			e := memoria.Event{X: c.distance, Y: c.delivery}
			if e.X == x && e.Y == y {
				e.Bit = 1
			}
			events = append(events, e)
		}
		counts, err := memoria.Events(events)
		if err != nil {
			t.Fatal(err)
		}
		m := Fit(counts)
		if m[x][y] != 961538 {
			t.Fatal(m)
		}
		plan := Plan(m)
		var expected []Trace
		for _, c := range HeldOut() {
			if c.distance == x && c.delivery == y {
				expected = append(expected, c.Trace)
			}
		}
		if len(plan) != 3 || !reflect.DeepEqual(plan[0].traces, expected) {
			t.Fatal("did not select the high-rate cell")
		}
		for _, s := range plan {
			if len(s.traces) != Budget {
				t.Fatal(s.name, len(s.traces))
			}
		}
		return plan
	}
	a, b := learn(exact, ordered), learn(far, interrupted)
	if !reflect.DeepEqual(a[1:], b[1:]) {
		t.Fatal("practice influenced a fixed baseline")
	}
}

func TestRecordedPlansOverlap(t *testing.T) {
	// Count each input once across strategies. The trained policy happened
	// to choose exactly the same traces as the hand-written boundary rule.
	b, err := os.ReadFile("results.json")
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Model Model `json:"rates_millionths"`
	}
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	plan := Plan(saved.Model)
	seen := map[string]bool{}
	for _, s := range plan {
		for _, trace := range s.traces {
			raw, err := json.Marshal(trace)
			if err != nil {
				t.Fatal(err)
			}
			seen[string(raw)] = true
		}
	}
	if len(seen) != 64 || !reflect.DeepEqual(plan[0].traces, plan[2].traces) {
		t.Fatalf("recheck strategy overlap, found %d distinct traces", len(seen))
	}
}

// The two fake runners disagree on an intermediate event but agree by the
// last event. Neither status is a final verdict.
func temporaryDifference(ts []Trace) ([]Pair, error) {
	out := make([]Pair, len(ts))
	for i, t := range ts {
		heard := false
		for _, e := range t.Events {
			goReply := Reply{State: "waiting"}
			otpReply := goReply
			if heard && e.Lane == "Video" {
				otpReply.State = "duplicate"
			}
			if e.Lane == "Cue" {
				heard = true
			}
			out[i].Go = append(out[i].Go, goReply)
			out[i].OTP = append(out[i].OTP, otpReply)
		}
	}
	return out, nil
}

func TestMinimizeIntermediateDifference(t *testing.T) {
	input := Trace{Epoch: 2, Events: []Event{
		{Lane: "Still", Epoch: 2}, {Lane: "Cue", Epoch: 2}, {Lane: "Audio", Epoch: 2},
		{Lane: "Video", Epoch: 2}, {Lane: "Seal", Epoch: 2},
	}}
	plan := []selection{{name: "test", traces: []Trace{input}}}
	res, err := Search(temporaryDifference, plan)
	if err != nil {
		t.Fatal(err)
	}
	w := res.Witness
	want := Trace{Epoch: 2, Events: []Event{input.Events[1], input.Events[3]}}
	if w == nil || !reflect.DeepEqual(w.Trace, want) || w.Go.State != "waiting" || w.OTP.State != "duplicate" || w.Replays < 2 {
		t.Fatalf("wrong witness: %+v", w)
	}
	// Failure to reproduce the divergence on a fresh actor fails the run.
	attempts := 0
	flaky := func(ts []Trace) ([]Pair, error) {
		pairs, err := temporaryDifference(ts)
		attempts++
		if attempts > 1 {
			for i := range pairs {
				pairs[i].OTP = pairs[i].Go
			}
		}
		return pairs, err
	}
	if _, err := Search(flaky, plan); err == nil {
		t.Fatal("accepted flaky evidence")
	}
}

func TestBrokenRunnerIsNotEvidence(t *testing.T) {
	for _, runner := range []Runner{
		func([]Trace) ([]Pair, error) { return nil, errors.New("timeout") },
		func([]Trace) ([]Pair, error) { return nil, nil },
		func(ts []Trace) ([]Pair, error) { return make([]Pair, len(ts)), nil },
	} {
		if events, err := PracticeEvents(runner); err == nil || len(events) != 0 {
			t.Fatal("accepted broken training data")
		}
		if res, err := Search(runner, Plan(Model{})); err == nil || res.Witness != nil {
			t.Fatal("accepted broken evaluation")
		}
	}
}

func TestEquivalentRejectsSharedSemanticChange(t *testing.T) {
	same := func(state string) Runner {
		return func(traces []Trace) ([]Pair, error) {
			if len(traces) != 324 {
				t.Fatalf("incomplete audit: %d", len(traces))
			}
			pairs := make([]Pair, len(traces))
			for i, tr := range traces {
				replies := make([]Reply, len(tr.Events))
				replies[0].State = state
				pairs[i] = Pair{Go: replies, OTP: replies}
			}
			return pairs, nil
		}
	}
	if err := CheckEquivalent(same("ready"), same("ready")); err != nil {
		t.Fatal(err)
	}
	if err := CheckEquivalent(same("ready"), same("waiting")); err == nil {
		t.Fatal("two backends agreed independently on incompatible spellings")
	}
}
