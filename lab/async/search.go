package async

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/WillBeebe/cogitamus/base/decision"
	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/curiosity"
)

type Runner func([]Trace) ([]Pair, error)

// CheckEquivalent is a separate post-repair check. Never use the results
// to select probes or update the frozen model. All four executions (two
// spellings on two backends) must agree, including on intermediate events.
func CheckEquivalent(original, equivalent Runner) error {
	var traces []Trace
	for _, c := range HeldOut() {
		traces = append(traces, c.Trace)
	}
	a, err := run(original, traces)
	if err != nil {
		return err
	}
	b, err := run(equivalent, traces)
	if err != nil {
		return err
	}
	for i, tr := range traces {
		for j := range tr.Events {
			want := a[i].Go[j]
			if a[i].OTP[j] != want || b[i].Go[j] != want || b[i].OTP[j] != want {
				return fmt.Errorf("candidate %d, event %d: original Go/OTP %v/%v, variant %v/%v, trace %+v",
					i, j, want, a[i].OTP[j], b[i].Go[j], b[i].OTP[j], tr)
			}
		}
	}
	return nil
}

// Check every turn, including rejections, cancellation and late events.
// An incomplete or malformed run is a harness error, never training data.
func run(r Runner, traces []Trace) ([]Pair, error) {
	pairs, err := r(traces)
	if err != nil {
		return nil, err
	}
	if len(pairs) != len(traces) {
		return nil, fmt.Errorf("expected %d trace pairs, got %d", len(traces), len(pairs))
	}
	for i, p := range pairs {
		if len(p.Go) != len(traces[i].Events) || len(p.OTP) != len(traces[i].Events) {
			return nil, fmt.Errorf("trace %d: expected %d replies, got Go %d OTP %d", i, len(traces[i].Events), len(p.Go), len(p.OTP))
		}
	}
	return pairs, nil
}

// PracticeEvents observes only the training runner's binary disagreement
// signal. The event payload, response text and lane identity stay local.
func PracticeEvents(r Runner) ([]memoria.Event, error) {
	inputs := Practice()
	traces := make([]Trace, len(inputs))
	for i, c := range inputs {
		traces[i] = c.Trace
	}
	pairs, err := run(r, traces)
	if err != nil {
		return nil, err
	}
	events := make([]memoria.Event, len(inputs))
	for i, c := range inputs {
		events[i] = memoria.Event{X: c.distance, Y: c.delivery}
		if !slices.Equal(pairs[i].Go, pairs[i].OTP) {
			events[i].Bit = 1
		}
	}
	return events, nil
}

// Model estimates P(disagreement | distance, delivery) from a pinned practice
// room. For each cell the Cogitamus curiosity learner updates a Beta(1,1)
// prior from observed successes and failures. Scores are in millionths.
type Model [3][3]uint64

func Fit(counts memoria.Counts) Model {
	var m curiosity.Model
	var scores Model
	for x, dist := range []string{"exact", "adjacent", "far"} {
		for y, order := range []string{"noisy", "ordered", "interrupted"} {
			for bit := range 2 {
				for range counts[9*x+3*y+bit] {
					m.Observe(dist, order, bit == 1)
				}
			}
			scores[x][y] = uint64(math.Round(m.Rate(dist, order) * 1e6))
		}
	}
	return scores
}

type selection struct {
	name   string
	traces []Trace
}

// Freeze every ranking before either evaluation process can supply feedback.
// The Fari comparison preserves the original order on equal estimated payoffs.
func Plan(scores Model) []selection {
	candidates := HeldOut()
	var choices []selection
	for _, name := range []string{"cogito", "coverage", "boundary_first"} {
		ranked := slices.Clone(candidates)
		value := func(c Candidate) uint64 {
			switch name {
			case "cogito":
				return scores[c.distance][c.delivery]
			case "boundary_first":
				if c.distance == exact && c.delivery != interrupted {
					return 1
				}
			}
			return 0
		}
		slices.SortStableFunc(ranked, func(a, b Candidate) int {
			if decision.Prefer(value(a), value(b), 0, 0) {
				return -1
			}
			if decision.Prefer(value(b), value(a), 0, 0) {
				return 1
			}
			return 0
		})
		s := selection{name: name}
		for _, c := range ranked[:Budget] {
			s.traces = append(s.traces, c.Trace)
		}
		choices = append(choices, s)
	}
	return choices
}

type Score struct {
	Differences int `json:"different_traces"`
	First       int `json:"first_probe,omitempty"`
}

type Witness struct {
	Policy  string `json:"policy"`
	Trace   Trace  `json:"trace"`
	Go      Reply  `json:"go"`
	OTP     Reply  `json:"otp"`
	Replays int    `json:"reduction_replays"`
}

type Result struct {
	Scores  map[string]Score `json:"scores"`
	Witness *Witness         `json:"witness,omitempty"`
}

func Search(r Runner, choices []selection) (Result, error) {
	res := Result{Scores: make(map[string]Score)}
	var requests []Trace
	for _, s := range choices {
		requests = append(requests, s.traces...)
	}
	pairs, err := run(r, requests)
	if err != nil {
		return Result{}, err
	}
	for _, s := range choices {
		var score Score
		for i, t := range s.traces {
			p := pairs[i]
			if slices.Equal(p.Go, p.OTP) {
				continue
			}
			score.Differences++
			if score.First == 0 {
				score.First = i + 1
			}
			if res.Witness == nil {
				w, err := minimize(r, t, p)
				if err != nil {
					return Result{}, err
				}
				w.Policy = s.name
				res.Witness = &w
			}
		}
		res.Scores[s.name] = score
		pairs = pairs[len(s.traces):]
	}
	return res, nil
}

// Reduce to the first differing prefix, then try all single-event deletions.
// Preserve the triggering final event and both first-differing replies.
// Independent replay of the result is mandatory, including after truncation.
func minimize(r Runner, t Trace, p Pair) (Witness, error) {
	i := 0
	for p.Go[i] == p.OTP[i] {
		i++
	}
	w := Witness{Trace: Trace{Epoch: t.Epoch, Events: t.Events[:i+1]}, Go: p.Go[i], OTP: p.OTP[i]}
	matches := func(p Pair) bool {
		k := len(p.Go) - 1
		return p.Go[k] == w.Go && p.OTP[k] == w.OTP && slices.Equal(p.Go[:k], p.OTP[:k])
	}
	for {
		batch := []Trace{w.Trace}
		for j := 0; j < len(w.Trace.Events)-1; j++ {
			events := slices.Delete(slices.Clone(w.Trace.Events), j, j+1)
			batch = append(batch, Trace{Epoch: t.Epoch, Events: events})
		}
		resp, err := run(r, batch)
		if err != nil {
			return Witness{}, err
		}
		w.Replays += len(batch)
		if !matches(resp[0]) {
			return Witness{}, errors.New("first difference did not reproduce")
		}
		best := slices.IndexFunc(resp[1:], matches)
		if best < 0 {
			return w, nil
		}
		w.Trace = batch[1+best]
	}
}
