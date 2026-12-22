package position

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
	"github.com/WillBeebe/cogitamus/lab/vinyl/position/score"
)

func TestGateWaitsForCumulativeEvidence(t *testing.T) {
	// A unique address with error 0.081 for two frames and then zero.
	// The tighter limit should retain this candidate while it waits.
	memory := make([]float64, 5*block)
	for i := range memory {
		memory[i] = .5
	}
	for _, tc := range []struct {
		limit float64
		tick  int
	}{{.12, 1}, {.05, 3}} {
		s := search{song: memory, remaining: []candidate{{cursor: cursor{step: block}}}}
		for i, amplitude := range []float64{.33, .33, .5, .5} {
			r := vinyl.Reading{Valid: true}
			for j := range r.Velocity {
				r.Velocity[j] = amplitude
			}
			s.pushWithLimit(&r, tc.limit)
			if s.found != (i >= tc.tick) || s.found && s.where.start != tc.tick*block {
				t.Fatalf("limit %.2f, frame %d, found %v at %d", tc.limit, i, s.found, s.where.start)
			}
		}
	}
}

func TestGateOriginal(t *testing.T) {
	memory, err := score.Load("score/memoria")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("results.json")
	if err != nil {
		t.Fatal(err)
	}
	var saved []Result
	if err := json.Unmarshal(b, &saved); err != nil || len(saved) != len(panels) {
		t.Fatalf("original trials: %d rows, error %v", len(saved), err)
	}
	g := gatePanel("original")
	for i, p := range panels {
		src := score.Original()
		if p.wrong {
			src = vinyl.Song(29, 12)
		}
		if err := g.trial(p, src, memory, 731+uint64(i)); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(g.Arms[0].LockMS[i], saved[i].Lock) {
			t.Errorf("baseline time changed on %s", p.name)
		}
		if p.wrong {
			if g.Arms[1].LockMS[i] != nil {
				t.Error("strict search accepted the wrong record")
			}
		} else if !reflect.DeepEqual(g.Arms[1].LockMS[i], saved[i].Lock) {
			t.Errorf("strict time changed on %s", p.name)
		}
	}
	if g.Arms[0].True != 5 || g.Arms[0].False != 1 || g.Arms[1].True != 5 || g.Arms[1].Rejected != 1 {
		t.Fatalf("original classifications: %+v", g.Arms)
	}
}
