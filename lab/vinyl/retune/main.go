// Command retune replays an unannounced camera movement with delayed feedback.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/vinyl"
)

const (
	pin        = "5e4c0e8f2929ae1bd97210e11b7429cb29fe0148754c02b37dcde85f11550404"
	songSeed   = 46
	cameraSeed = 482
	hz         = vinyl.Rate / vinyl.Block
	blocks     = 12 * hz
	change     = blocks / 2
	newOffset  = -3
	streak     = 10
)

type result struct {
	Name    string       `json:"name"`
	Initial int          `json:"initialShift"`
	Window  int          `json:"window"`
	LagMS   *int         `json:"recoveryMs"`
	Before  vinyl.Scores `json:"before"`
	After   vinyl.Scores `json:"after"`
}

type report struct {
	Pin        string   `json:"pin"`
	SongSeed   int      `json:"songSeed"`
	CameraSeed int      `json:"cameraSeed"`
	Change     int      `json:"changeBlock"`
	Results    []result `json:"results"`
}

func clock(tick int) float64 { return float64(tick) / hz }

func replay(initial int, observe func(int) (vinyl.Reading, error), stylus func(int) []float64) (report, error) {
	results := []result{
		{Name: "fixed lesson", Initial: initial},
		{Name: "fixed zero"},
		{Name: "short memory", Initial: initial, Window: 15},
		{Name: "long memory", Initial: initial, Window: 151},
	}
	policies := make([]*vinyl.Alignment, len(results))
	for k, r := range results {
		policies[k] = vinyl.NewAlignment(r.Initial, r.Window)
	}
	// Splitting the score at the change leaves the reader, pending checks
	// and policies intact. Each verifier uses an independent local index.
	checks := make([][2]vinyl.Verifier, len(results))
	runs := make([]int, len(results))
	var pending [vinyl.HalfTurn + 1]vinyl.Reading
	for tick := 0; tick < blocks+vinyl.HalfTurn; tick++ {
		if tick < blocks {
			r, err := observe(tick)
			if err != nil {
				return report{}, err
			}
			r.Trace = vinyl.TraceResult{}
			pending[tick%len(pending)] = r
			for k := range policies {
				shift := policies[k].Shift()
				v := &checks[k][tick/change]
				if err := v.Commit(tick%change, clock(tick), clock(tick+vinyl.HalfTurn-1), r.Samples(shift), r.Valid); err != nil {
					return report{}, err
				}
				// Only this diagnostic and the fixture know the new offset.
				if tick >= change && r.Valid && shift == newOffset {
					runs[k]++
					if runs[k] == streak && results[k].LagMS == nil {
						delay := (tick - streak + 1 - change) * 1000 / hz
						results[k].LagMS = &delay
					}
				} else {
					runs[k] = 0
				}
			}
		}
		i := tick - vinyl.HalfTurn
		if i < 0 {
			continue
		}
		// All arms have committed for this tick before the stylus can speak.
		ref := stylus(i)
		for k := range policies {
			if _, err := checks[k][i/change].Reveal(i%change, clock(tick), ref); err != nil {
				return report{}, err
			}
		}
		if winner, ok := vinyl.BestShift(pending[i%len(pending)], ref); ok {
			for k := range policies {
				policies[k].Observe(winner)
			}
		}
	}
	for k := range results {
		results[k].Before = checks[k][0].Summary()
		results[k].After = checks[k][1].Summary()
	}
	return report{pin, songSeed, cameraSeed, change, results}, nil
}

func study(pool string) (report, error) {
	counts, err := memoria.ReadEvents(pool, vinyl.Room, pin)
	if err != nil {
		return report{}, err
	}
	lesson, err := vinyl.Learn(counts)
	if err != nil {
		return report{}, err
	}
	x := vinyl.Song(songSeed, blocks/hz)
	cam := vinyl.Cut(x, cameraSeed)
	cam.Offset = 3
	var reader vinyl.Reader
	return replay(lesson.Shift, func(i int) (vinyl.Reading, error) {
		if i == change {
			cam.Offset, cam.Second = newOffset, true
		}
		return reader.Push(cam.Frame(i), vinyl.Height/2)
	}, func(i int) []float64 {
		return x[i*vinyl.Block : (i+1)*vinyl.Block]
	})
}

func main() {
	pool := flag.String("pool", "lab/vinyl/memoria", "directory containing the pinned practice room")
	flag.Parse()
	r, err := study(*pool)
	if err == nil {
		out := json.NewEncoder(os.Stdout)
		out.SetIndent("", "  ")
		err = out.Encode(r)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
