// Package async ranks and minimizes traces for a pair of compiled actors.
// Inputs are bounded measurements. Both actors receive the same event order.
package async

import (
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"slices"
)

type Trace struct {
	Epoch  uint64  `json:"epoch"`
	Events []Event `json:"events"`
}

type Event struct {
	Lane    string `json:"lane"`
	Epoch   uint64 `json:"epoch"`
	Seq     uint64 `json:"seq,omitempty"`
	Level   uint64 `json:"level,omitempty"`
	Cue     string `json:"cue,omitempty"`
	Invalid bool   `json:"invalid,omitempty"`
}

type Reply struct {
	State   string `json:"state"`
	Verdict string `json:"verdict"`
}

type Pair struct {
	Go  []Reply `json:"go"`
	OTP []Reply `json:"otp"`
}

const (
	practiceSchedules = 24
	testSchedules     = 36
	Budget            = 36
)

// Each candidate carries two public generator settings. No actor outputs,
// lane identity or schedule ID enter the learner.
type Candidate struct {
	Trace              Trace
	distance, delivery int
}

const (
	exact = iota
	adjacent
	far
)
const (
	noisy = iota
	ordered
	interrupted
)

// Each schedule merges six events while preserving the two timed lane orders.
func schedules() [][6]int {
	var orders [][6]int
	var visit func([6]int, int, int)
	visit = func(order [6]int, index, mask int) {
		if index == len(order) {
			orders = append(orders, order)
			return
		}
		for i := range order {
			if mask&(1<<i) != 0 || ((i == 3 || i == 5) && mask&(1<<(i-1)) == 0) {
				continue
			}
			order[index] = i
			visit(order, index+1, mask|1<<i)
		}
	}
	visit([6]int{}, 0, 0)
	rng := rand.New(rand.NewPCG(109, 1))
	rng.Shuffle(len(orders), func(i, j int) { orders[i], orders[j] = orders[j], orders[i] })
	return orders
}

// Practice and HeldOut have disjoint lane interleavings, epochs and reference
// brightnesses. Every nine traces exercise each pair of settings once.
func Practice() []Candidate { return corpus(0, practiceSchedules) }
func HeldOut() []Candidate  { return corpus(practiceSchedules, testSchedules) }

func corpus(offset, n int) []Candidate {
	orders := schedules()
	inputs := make([]Candidate, 0, 9*n)
	for i := range n {
		for cell := range 9 {
			// Rotate the schedule within a cell. Equal budgets cover more
			// than one presentation of the same four threshold positions.
			j := offset + (i+cell*4)%n
			d, delivery := cell/3, cell%3
			inputs = append(inputs, Candidate{makeTrace(j, orders[j], d, delivery), d, delivery})
		}
	}
	return inputs
}

func makeTrace(i int, order [6]int, distance, delivery int) Trace {
	epoch, ref := uint64(100+i), uint64(50+i)
	cue := [2]string{"together", "apart"}[(i/4)%2]
	// Each timed lane initially has one low and one high observation.
	// Choose the closest sample in rotation across all four positions.
	levels := [4]uint64{ref - 32, ref + 32, 0, 2000}
	if i&4 != 0 {
		levels[0], levels[1] = levels[1], levels[0]
	}
	if i&8 != 0 {
		levels[2], levels[3] = levels[3], levels[2]
	}
	k := i % 4
	threshold := [4]uint64{ref, ref, 1000, 1000}[k]
	switch distance {
	case exact:
		levels[k] = threshold
	case adjacent:
		levels[k] = threshold - 1
		if i&4 != 0 {
			levels[k] = threshold + 1
		}
	}
	input := [6]Event{
		{Lane: "Cue", Epoch: epoch, Cue: cue},
		{Lane: "Still", Epoch: epoch, Level: ref},
		{Lane: "Video", Epoch: epoch, Level: levels[0]},
		{Lane: "Video", Epoch: epoch, Seq: 1, Level: levels[1]},
		{Lane: "Audio", Epoch: epoch, Level: levels[2]},
		{Lane: "Audio", Epoch: epoch, Seq: 1, Level: levels[3]},
	}
	seal, stop := Event{Lane: "Seal", Epoch: epoch}, Event{Lane: "Stop", Epoch: epoch}
	events := make([]Event, 0, 9)
	for _, p := range order {
		events = append(events, input[p])
	}
	events = append(events, seal, stop)
	switch delivery {
	case noisy:
		switch (i / 4) % 4 {
		case 0:
			events = slices.Insert(events, 0, Event{Lane: "Stop", Epoch: epoch - 1})
		case 1:
			events = slices.Insert(events, 0, Event{Lane: "Video", Epoch: epoch, Seq: math.MaxUint64})
		case 2:
			events = slices.Insert(events, 1, events[0])
		case 3:
			events = slices.Insert(events, 0, Event{Lane: "Audio", Epoch: epoch, Invalid: true})
		}
	case ordered:
		events = append(events, seal)
	case interrupted:
		events = slices.Insert(events, 3, [2]Event{seal, stop}[(i/4)%2])
	}
	return Trace{Epoch: epoch, Events: events}
}

// A missing verdict differs from an explicitly empty one. Refuse malformed
// host replies before they can supply a training signal or a witness.
func (r *Reply) UnmarshalJSON(raw []byte) error {
	var fields map[string]*string
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if len(fields) != 2 || fields["state"] == nil || *fields["state"] == "" || fields["verdict"] == nil {
		return errors.New("expected state and verdict strings")
	}
	r.State, r.Verdict = *fields["state"], *fields["verdict"]
	return nil
}
