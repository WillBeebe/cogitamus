package spectral

import (
	"errors"
	"math"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/fari/wire/million"
)

// Listener tracks eight triples of relative band levels and a single
// body/air decision. Give each continuous source its own serial listener.
type Listener struct {
	voices    [8]*base.Mind
	conductor *base.Mind
	next      uint64
}

// NewListener initializes the concert controls from a validated Base lesson.
func NewListener(model base.Model) (*Listener, error) {
	if !(model.Contrast >= 0 && model.Contrast <= .999 && model.Persistence >= 0 && model.Persistence <= 1) {
		return nil, errors.New("spectral: invalid Base model")
	}
	s := &Listener{conductor: model.New()}
	for i := range s.voices {
		s.voices[i] = model.New()
	}
	return s, nil
}

// Consume accepts one verified or locally generated word. Hop zero is the
// first observation. Invalid words and out-of-order hops leave history intact.
// The nine returned scores are descriptive controls, not repaired audio.
func (s *Listener) Consume(hop uint64, w million.Word) ([9]float64, error) {
	var a [9]float64
	if s == nil || s.conductor == nil || hop != s.next || hop >= uint64(math.MaxInt-1) {
		return a, errors.New("spectral: invalid listener or unexpected hop")
	}
	var values [8]float64
	for j, g := range w {
		db, err := g.Bands()
		if err != nil {
			return a, err
		}
		values[j] = (db[0] + db[1] + db[2]) / 3
	}
	center := [8]float64{-2.17, -8.9, -20, -25.9, -27.5, -31, -42, -44.4}
	spread := [8]float64{4, 6, 10, 10, 12, 15, 15, 15}
	t := int(hop) + 1
	for j, d := range values {
		if err := s.voices[j].Observe("band", t, d > center[j]); err != nil {
			return [9]float64{}, err
		}
		p := s.voices[j].Forecast("band", t+1)
		a[j] = .58*min(1., max(0., .5+(d-center[j])/spread[j])) + .42*p
	}
	body := .28*a[1] + .32*a[2] + .21*a[0] + .19*a[3]
	air := .23*a[4] + .27*a[5] + .22*a[6] + .28*a[7]
	if err := s.conductor.Observe("forward", t, base.Prefer(body, air, 0, 0)); err != nil {
		return [9]float64{}, err
	}
	a[8] = s.conductor.Forecast("forward", t+1)
	s.next++
	return a, nil
}
