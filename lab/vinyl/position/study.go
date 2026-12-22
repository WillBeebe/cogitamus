package position

import (
	"errors"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
	"github.com/WillBeebe/cogitamus/lab/vinyl/position/score"
)

const frames = 200

type Arm struct {
	Name          string    `json:"name"`
	Located       int       `json:"memoryBlocks"`
	ExactPosition int       `json:"exactPositionAndSpeed"`
	Identical     int       `json:"identicalBlocks"`
	Corr          float64   `json:"r"`
	Later         float64   `json:"secondHalfR"`
	Output        []float64 `json:"-"`
}
type Result struct {
	Scenario     string    `json:"scenario"`
	StartMS      int       `json:"startMs"`
	Speed        float64   `json:"speed"`
	LaterSpeed   float64   `json:"secondHalfSpeed"`
	Lock         *int      `json:"cameraLockMs"`
	Stylus       *int      `json:"stylusLockMs"`
	FirstCorrect bool      `json:"correctLock"`
	Arms         []Arm     `json:"arms"`
	Reference    []float64 `json:"-"`
}
type panel struct {
	name                 string
	begin, first, second int
	wrong                bool
}

var panels = []panel{
	{"Steady", 157, 320, 320, false},
	{"Fast", 216, 328, 328, false},
	{"Repeat A", 50, 320, 320, false},
	{"Repeat B", 350, 320, 320, false},
	{"Speed change", 137, 320, 312, false},
	{"Wrong record", 157, 320, 320, true},
}

func Study(pool string) ([]Result, error) {
	song, err := score.Load(pool)
	if err != nil {
		return nil, err
	}
	original := score.Original()
	if !slices.Equal(original, song) {
		return nil, errors.New("performance changed through Memoria")
	}
	var results []Result
	for i, p := range panels {
		src := original
		if p.wrong {
			src = vinyl.Song(29, 12)
		}
		result, err := run(p, src, song, 731+uint64(i))
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, nil
}

func milliseconds(frame int) *int { v := frame * 20; return &v }
func timeAt(i int) float64        { return float64(i) / 50 }

func run(p panel, source, memory []float64, seed uint64) (Result, error) {
	result := Result{Scenario: p.name, StartMS: p.begin * 20, Speed: float64(p.first) / block, LaterSpeed: float64(p.second) / block,
		Arms: []Arm{{Name: "Learn"}, {Name: "Full memory"}, {Name: "Memory + video"}}}
	// The fixture alone knows the actual trajectory.
	var address [frames]cursor
	actual := cursor{start: p.begin * block, step: p.first}
	for i := range frames {
		if i == frames/2 {
			actual.step = p.second
		}
		address[i] = actual
		if !actual.available(source) {
			return result, errors.New("excerpt outside record")
		}
		result.Reference = append(result.Reference, actual.render(source)...)
		actual = actual.next()
	}
	camera := vinyl.Cut(result.Reference, seed)
	camera.Offset, camera.Second = 3, true
	var reader vinyl.Reader
	var pending [vinyl.HalfTurn + 1]vinyl.Reading
	checks := make([][2]vinyl.Verifier, len(result.Arms))
	alignment := vinyl.NewAlignment(0, 15)
	visual, stylus := newSearch(memory), newSearch(memory)
	var fixed, adaptive cursor
	for tick := 0; tick < frames+vinyl.HalfTurn; tick++ {
		if tick < frames {
			r, err := reader.Push(camera.Frame(tick), 40)
			if err != nil {
				return result, err
			}
			r.Trace = vinyl.TraceResult{}
			pending[tick%len(pending)] = r
			fallback := r.Samples(alignment.Shift())
			trackOK := false
			if !visual.found {
				visual.push(&r)
				if visual.found {
					fixed, adaptive, trackOK = visual.where, visual.where, true
					result.Lock = milliseconds(tick)
					result.FirstCorrect = !p.wrong && fixed.start == address[tick].start && fixed.step == address[tick].step
				}
			} else {
				fixed = fixed.next()
				adaptive, trackOK = follow(memory, adaptive.next(), &r)
			}
			for k := range result.Arms {
				arm := &result.Arms[k]
				pcm, valid := fallback, r.Valid
				c, recall := fixed, k == 1 && visual.found && fixed.available(memory)
				if k == 2 {
					c, recall = adaptive, trackOK
				}
				if recall {
					pcm, valid = c.render(memory), true
				}
				now, due := timeAt(tick), timeAt(tick+vinyl.HalfTurn-1)
				if err = checks[k][0].Commit(tick, now, due, pcm, valid); err != nil {
					return result, err
				}
				if tick >= frames/2 {
					if err = checks[k][1].Commit(tick-frames/2, now, due, pcm, valid); err != nil {
						return result, err
					}
				}
				arm.Output = append(arm.Output, pcm...)
				if recall {
					arm.Located++
					if !p.wrong && c.start == address[tick].start && c.step == address[tick].step {
						arm.ExactPosition++
					}
				}
			}
		}
		i := tick - vinyl.HalfTurn
		if i < 0 {
			continue
		}
		ref := result.Reference[i*block : (i+1)*block]
		for k := range result.Arms {
			if _, err := checks[k][0].Reveal(i, timeAt(tick), ref); err != nil {
				return result, err
			}
			if i >= frames/2 {
				if _, err := checks[k][1].Reveal(i-frames/2, timeAt(tick), ref); err != nil {
					return result, err
				}
			}
			a := &result.Arms[k]
			if slices.Equal(a.Output[i*block:(i+1)*block], ref) {
				a.Identical++
			}
		}
		if winner, ok := vinyl.BestShift(pending[i%len(pending)], ref); ok {
			alignment.Observe(winner)
		}
		if !stylus.found {
			var clean vinyl.Reading
			clean.Valid = true
			copy(clean.Velocity[4:], ref)
			stylus.push(&clean)
			if stylus.found {
				result.Stylus = milliseconds(tick)
			}
		}
	}
	for k := range result.Arms {
		result.Arms[k].Corr = checks[k][0].Summary().Corr
		result.Arms[k].Later = checks[k][1].Summary().Corr
	}
	return result, nil
}
