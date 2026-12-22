package vinyl

import (
	"errors"
	"image"

	"github.com/WillBeebe/cogitamus/base/memoria"
)

const Room = "optical-offset-v1"

// Lesson is the only state transferred across recordings.
type Lesson struct {
	Pin   string `json:"pin"`
	Votes [9]int `json:"votes"`
	Shift int    `json:"shift"`
}

func Learn(counts memoria.Counts) (Lesson, error) {
	var l Lesson
	best := 0
	for k := range l.Votes {
		l.Votes[k] = counts[3*k+1]
		if l.Votes[k] > best {
			best = l.Votes[k]
			l.Shift = k - 4
		}
	}
	if best == 0 {
		return l, errors.New("no calibration votes")
	}
	pin, err := memoria.PinEvents(Room, "", counts)
	l.Pin = pin
	return l, err
}

func clock(tick int) float64 { return float64(tick*Block) / Rate }

type trial struct {
	camera *Camera
	blocks int
	mask   bool
	single bool
	shift  int
}

// Only the evaluator can release reference samples. Keeping the observations
// in a ring allows practice to compare candidates after a full block arrives.
func (t trial) run(truth []float64, predict func(int, Reading, []float64), verified func(int, Reading, []float64, Check)) (Scores, error) {
	if t.blocks < 1 || t.blocks > len(truth)/Block || t.shift < -4 || t.shift > 4 {
		return Scores{}, errors.New("invalid trial length or alignment")
	}
	var v Verifier
	reader := Reader{Single: t.single}
	var pending [HalfTurn + 1]Reading
	blank := image.NewGray(image.Rect(0, 0, Width, Height))
	for tick := 0; tick < t.blocks+HalfTurn; tick++ {
		if tick < t.blocks {
			frame := blank
			if !t.mask {
				frame = t.camera.Frame(tick)
			}
			r, err := reader.Push(frame, Height/2)
			if err != nil {
				return Scores{}, err
			}
			samples := r.Samples(t.shift)
			if err = v.Commit(tick, clock(tick), clock(tick+HalfTurn-1), samples, r.Valid); err != nil {
				return Scores{}, err
			}
			if predict != nil {
				predict(tick, r, samples)
			}
			r.Trace = TraceResult{}
			if verified != nil {
				pending[tick%len(pending)] = r
			}
		}
		if i := tick - HalfTurn; i >= 0 {
			ref := truth[i*Block : (i+1)*Block]
			c, err := v.Reveal(i, clock(tick), ref)
			if err != nil {
				return Scores{}, err
			}
			if verified != nil {
				verified(i, pending[i%len(pending)], ref, c)
			}
		}
	}
	return v.Summary(), nil
}

// Practice yields only evidence from completed stylus checks. The reference
// and all optical samples stay out of the room.
func Practice() ([]memoria.Event, error) {
	src := Song(17, 3)
	cam := Cut(src, 71)
	cam.Offset = 3
	events := make([]memoria.Event, 0, 120)
	_, err := (trial{camera: cam, blocks: 120}).run(src, nil, func(_ int, r Reading, y []float64, c Check) {
		shift, ok := BestShift(r, y)
		if !c.Valid || !ok {
			return
		}
		winner := shift + 4
		events = append(events, memoria.Event{X: winner / 3, Y: winner % 3, Bit: 1})
	})
	return events, err
}

// BestShift scores one finished practice block, never a future check.
// It returns a signed correction in pixels, or false if the evidence is absent.
func BestShift(r Reading, reference []float64) (int, bool) {
	if !r.Valid || !audioBlock(reference) {
		return 0, false
	}
	energy := 0.
	for _, v := range reference {
		energy += v * v
	}
	if energy < 1e-9 {
		return 0, false
	}
	winner, best := 0, 1e100
	for k := range 9 {
		var loss float64
		for j, x := range r.Samples(k - 4) {
			d := x - reference[j]
			loss += d * d
		}
		if loss < best {
			best = loss
			winner = k
		}
	}
	return winner - 4, true
}

type Condition struct {
	Name string `json:"name"`
	Scores
}

type Report struct {
	Lesson     Lesson      `json:"lesson"`
	Conditions []Condition `json:"conditions"`
}

func Study(l Lesson) (Report, error) {
	ref := Song(2, 12)
	a := Cut(ref, 141)
	a.Offset = 3
	other := Cut(Song(9, 12), 141)
	other.Offset = 3
	b := Cut(ref, 239)
	b.Offset, b.Second = 3, true
	moved := *b
	moved.Offset = -3
	report := Report{Lesson: l}
	for _, arm := range []struct {
		name         string
		cam          *Camera
		shift        int
		mask, single bool
	}{
		{"calibrated", a, l.Shift, false, false},
		{"unadjusted", a, 0, false, false},
		{"single frame", a, l.Shift, false, true},
		{"covered", a, l.Shift, true, false},
		{"wrong record", other, l.Shift, false, false},
		{"second camera", b, l.Shift, false, false},
		{"second unadjusted", b, 0, false, false},
		{"moved camera", &moved, l.Shift, false, false},
		{"moved unadjusted", &moved, 0, false, false},
	} {
		score, err := (trial{camera: arm.cam, blocks: len(ref) / Block, mask: arm.mask, single: arm.single, shift: arm.shift}).run(ref, nil, nil)
		if err != nil {
			return Report{}, err
		}
		report.Conditions = append(report.Conditions, Condition{arm.name, score})
	}
	return report, nil
}
