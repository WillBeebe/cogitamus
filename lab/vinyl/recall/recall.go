// Package recall is the familiar-record control. Its memory is never passed to
// the optical reader. Each room measures one pitch on an external beat grid.
package recall

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/vinyl"
)

const (
	Slots = 8
	Cue   = 4
	step  = 3 * vinyl.Rate / 8 // one eighth note at 80 bpm
	low   = 36                 // MIDI C2, six bits through D#7
)

type Melody [Slots]int
type Pins [Slots]string

var errUnconfirmed = errors.New("incomplete or unconfirmed optical transcription")

// Observe takes only the requested prefix of an optical scan.
func Observe(camera *vinyl.Camera, slots int) ([]int, error) {
	if slots < 1 || slots > Slots || camera == nil {
		return nil, errors.New("invalid scan")
	}
	var r vinyl.Reader
	var audio []float64
	for i := 0; len(audio) < slots*step; i++ {
		frame, err := r.Push(camera.Frame(i), vinyl.Height/2)
		if err != nil {
			return nil, err
		}
		if !frame.Valid {
			return nil, fmt.Errorf("missing optical block %d", i)
		}
		audio = append(audio, frame.Samples(0)...)
	}
	return pitches(audio[:slots*step])
}

// Require a majority among five 40 ms windows beginning 80 ms into the slot.
func pitches(audio []float64) ([]int, error) {
	const window = vinyl.Rate / 25
	names := [...]string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}
	out := make([]int, len(audio)/step)
	for i := range out {
		votes := make(map[string]int)
		for j := range 5 {
			start := i*step + (j+2)*window
			votes[vinyl.Note(audio[start:start+window])]++
		}
		for m := low; m < low+64; m++ {
			if votes[fmt.Sprintf("%s%d", names[m%12], m/12-1)] >= 3 {
				out[i] = m
				break
			}
		}
		if out[i] == 0 {
			return nil, fmt.Errorf("uncertain pitch at slot %d", i)
		}
	}
	return out, nil
}

func room(id string, i int) string { return fmt.Sprintf("vinyl-pitch-v1-%s-%d", id, i) }

func observations(a, b int) []memoria.Event {
	events := make([]memoria.Event, 0, 12)
	for _, m := range []int{a, b} {
		for k := range 6 {
			events = append(events, memoria.Event{X: k / 3, Y: k % 3, Bit: ((m - low) >> k) & 1})
		}
	}
	return events
}

// Store accepts only independently rescanned pitches confirmed by the
// reference audio. The reference can veto a write but never repair a pitch.
func Store(cli, pool, id string, first, second, ref []int) (Pins, error) {
	if len(first) != Slots || !slices.Equal(first, second) || !slices.Equal(first, ref) {
		return Pins{}, errUnconfirmed
	}
	for _, m := range first {
		if m < low || m >= low+64 {
			return Pins{}, errors.New("unrepresentable pitch")
		}
	}
	var pins Pins
	for i := range pins {
		pin, _, err := memoria.PublishEvents(cli, pool, room(id, i), "", 0, observations(first[i], second[i]))
		if err != nil {
			return Pins{}, err
		}
		pins[i] = pin
	}
	return pins, nil
}

// Load reconstructs the pitches solely from pinned Memoria counts.
func Load(pool, id string, pins Pins) (Melody, error) {
	var song Melody
	for i, pin := range pins {
		c, err := memoria.ReadEvents(pool, room(id, i), pin)
		if err != nil {
			return Melody{}, err
		}
		pitch := low
		for k := range 6 {
			if c[3*k+1] == 2 {
				pitch += 1 << k
			}
		}
		want, err := memoria.Events(observations(pitch, pitch))
		if err != nil || c != want {
			return Melody{}, fmt.Errorf("inconsistent pitch counts at slot %d", i)
		}
		song[i] = pitch
	}
	return song, nil
}

// Match abstains on an unknown or ambiguous four-note cue.
func Match(cue []int, catalog []Melody) int {
	match := -1
	for i, song := range catalog {
		if slices.Equal(cue, song[:Cue]) {
			if match >= 0 {
				return -1
			}
			match = i
		}
	}
	return match
}

// Play gives neighboring equal pitches one continuous attack and release.
func (song Melody) Play() []float64 {
	out := make([]float64, Slots*step)
	for start := 0; start < Slots; {
		end := start + 1
		for end < Slots && song[end] == song[start] {
			end++
		}
		omega := 2 * math.Pi * 440 * math.Exp2(float64(song[start]-69)/12) / vinyl.Rate
		note := out[start*step : end*step]
		for i := range note {
			phase := float64(i) * omega
			env := min(1, float64(i)/80, float64(len(note)-1-i)/400) * math.Exp(-2*float64(i)/vinyl.Rate)
			note[i] = env * (.6*math.Sin(phase) + .12*math.Sin(2*phase))
		}
		start = end
	}
	return out
}
