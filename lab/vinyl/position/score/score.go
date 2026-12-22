// Package score recalls a complete symbolic performance from Memoria.
package score

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/WillBeebe/cogitamus/base/memoria"
)

const (
	Rate  = 16000
	Slots = 24
	Step  = Rate / 2
)

//go:embed memoria/pins.json
var pinsJSON []byte

type event [4]int // lead, harmony, timbre and dynamics, each in 0..7

func room(i int) string { return fmt.Sprintf("vinyl-score-v1-%02d", i) }

// The high bit selects one of two addresses per field. The other two
// bits give the number of thresholds crossed within that group.
func measure(e event) []memoria.Event {
	events := make([]memoria.Event, 0, 12)
	for i, v := range e {
		at := 2*i + v/4
		for k := range 3 {
			point := memoria.Event{X: at / 3, Y: at % 3}
			if v%4 > k {
				point.Bit = 1
			}
			events = append(events, point)
		}
	}
	return events
}

func decode(c memoria.Counts) (event, error) {
	var e event
	for i := range e {
		at := 6 * i
		if c[at]+c[at+1] == 3 {
			e[i] = c[at+1]
		} else {
			e[i] = 4 + c[at+4]
		}
		if e[i] < 0 || e[i] > 7 {
			return event{}, errors.New("invalid score level")
		}
	}
	want, err := memoria.Events(measure(e))
	if err != nil || want != c {
		return event{}, errors.New("invalid score counts")
	}
	return e, nil
}

// Load verifies all 24 pinned rooms before rendering the first sample.
func Load(pool string) ([]float64, error) {
	var pins []string
	if err := json.Unmarshal(pinsJSON, &pins); err != nil || len(pins) != Slots {
		return nil, errors.New("invalid score pins")
	}
	var song [Slots]event
	for i, pin := range pins {
		c, err := memoria.ReadEvents(pool, room(i), pin)
		if err != nil {
			return nil, fmt.Errorf("beat %d: %w", i, err)
		}
		song[i], err = decode(c)
		if err != nil {
			return nil, fmt.Errorf("beat %d: %w", i, err)
		}
	}
	return render(song), nil
}

// The instrument resets at every attack. Its parameters depend only on the
// current event, so matching phrases produce identical samples at any beat.
func render(song [Slots]event) []float64 {
	out := make([]float64, Slots*Step)
	scale := [...]int{65, 67, 69, 70, 72, 74, 76, 77} // F major
	angular := func(midi int) float64 { return 2 * math.Pi * 440 * math.Exp2(float64(midi-69)/12) }
	for beat, e := range song {
		lead, bass := angular(scale[e[0]]), angular(scale[e[1]]-12)
		color, touch := float64(e[2])/7, float64(e[3])/7
		for j := range Step {
			t := float64(j) / Rate
			env := (1 - math.Exp(-520*t)) * min(1, float64(Step-1-j)/480)
			wobble := (.12 + .18*color) * math.Sin(2*math.Pi*(4+touch)*t)
			p := lead*t + wobble
			bright := (.12 + .24*color) * math.Exp(-6*t)
			key := math.Sin(p) + bright*math.Sin(2*p) + .13*math.Exp(-8*t)*math.Sin(3*p)
			body := math.Sin(bass*t) + .18*math.Sin(2*bass*t)
			out[beat*Step+j] = env * ((.26+.22*touch)*math.Exp(-2.7*t)*key + .13*math.Exp(-3.5*t)*body)
		}
	}
	return out
}
