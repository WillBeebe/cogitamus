package position

import (
	"errors"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
	"github.com/WillBeebe/cogitamus/lab/vinyl/position/score"
)

// GateScores counts the first lock on each clip. A nil time means the
// reader never locked. FalseRows indexes incorrect decisions in LockMS.
type GateScores struct {
	Limit     float64 `json:"meanLossLimit"`
	True      int     `json:"trueLocks"`
	False     int     `json:"falseLocks"`
	Missed    int     `json:"misses"`
	Rejected  int     `json:"correctRejections"`
	LockMS    []*int  `json:"lockMs"`
	FalseRows []int   `json:"falseRows,omitempty"`
}

type GatePanel struct {
	Group string        `json:"group"`
	Arms  [2]GateScores `json:"arms"`
}

func gatePanel(name string) GatePanel {
	return GatePanel{Group: name, Arms: [2]GateScores{{Limit: .12}, {Limit: .05}}}
}

// GateStudy keeps the original six trials separate from the new paired
// probes. Each pair shares the same hidden start, playback rate and noise.
func GateStudy(pool string) ([]GatePanel, error) {
	memory, err := score.Load(pool)
	if err != nil {
		return nil, err
	}
	original := score.Original()
	if !slices.Equal(memory, original) {
		return nil, errors.New("performance changed through Memoria")
	}
	same := gatePanel("original")
	for i, p := range panels {
		src := original
		if p.wrong {
			src = vinyl.Song(29, 12)
		}
		if err := same.trial(p, src, memory, 731+uint64(i)); err != nil {
			return nil, err
		}
	}
	known, unseen := gatePanel("fresh starts"), gatePanel("unseen songs")
	for i := range 16 {
		rate := rates[i%len(rates)]
		p := panel{begin: 11 + 23*i, first: rate, second: rate}
		cameraSeed := uint64(930 + i)
		if err := known.trial(p, original, memory, cameraSeed); err != nil {
			return nil, err
		}
		p.wrong = true
		if err := unseen.trial(p, vinyl.Song(int64(9301+i), 12), memory, cameraSeed); err != nil {
			return nil, err
		}
	}
	return []GatePanel{same, known, unseen}, nil
}

func (g *GatePanel) trial(p panel, source, memory []float64, seed uint64) error {
	// Match the original camera fixture. Only the evaluator sees the
	// actual addresses or knows if the song is in memory.
	var address [frames]cursor
	at := cursor{start: p.begin * block, step: p.first}
	clip := make([]float64, 0, frames*block)
	for i := range frames {
		if i == frames/2 {
			at.step = p.second
		}
		if !at.available(source) {
			return errors.New("excerpt outside record")
		}
		address[i] = at
		clip = append(clip, at.render(source)...)
		at = at.next()
	}
	cam := vinyl.Cut(clip, seed)
	cam.Offset, cam.Second = 3, true
	var reader vinyl.Reader
	searches := [2]*search{newSearch(memory), newSearch(memory)}
	var lock [2]*int
	for i := range frames {
		r, err := reader.Push(cam.Frame(i), 40)
		if err != nil {
			return err
		}
		active := false
		for k, s := range searches {
			if s.found {
				continue
			}
			s.pushWithLimit(&r, g.Arms[k].Limit)
			if s.found {
				lock[k] = milliseconds(i)
			} else if len(s.remaining) > 0 {
				active = true
			}
		}
		if !active {
			break
		}
	}
	for k, s := range searches {
		a := &g.Arms[k]
		switch {
		case !s.found && p.wrong:
			a.Rejected++
		case !s.found:
			a.Missed++
		case !p.wrong && s.where.start == address[s.ticks-1].start && s.where.step == address[s.ticks-1].step:
			a.True++
		default:
			a.False++
			a.FalseRows = append(a.FalseRows, len(a.LockMS))
		}
		a.LockMS = append(a.LockMS, lock[k])
	}
	return nil
}
