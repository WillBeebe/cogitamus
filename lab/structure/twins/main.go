// Command twins isolates two kinds of information in the transmitted
// model. Three instruments share physical inputs. Fit each independently
// before revealing any probe. Compare exact payload collisions, without
// editing any checkpoint or assuming a particular rule was recovered.
package main

import (
	"bytes"
	"encoding/json"
	"os"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	s "github.com/WillBeebe/cogitamus/lab/structure"
	"github.com/WillBeebe/cogitamus/lab/structure/learn"
	"github.com/WillBeebe/cogitamus/lab/structure/scorefile"
	"github.com/WillBeebe/cogitamus/lab/structure/sim"
)

const first = 110001
const count = 128

type paired struct {
	Matched    int `json:"shared_component"`
	Different  int `json:"different_answers"`
	SameInputs int `json:"paired_probes"`
	Correct    int `json:"correct_on_differences"`
	CorrectAll int `json:"correct_overall"`
}

// Count both members of each disagreement. A predictor seeing only the
// common component and this probe has the same input on the two members.
// Giving a single bit answer then earns exactly one of the two points.
func (p *paired) compare(sensor [2]sim.Sensor, model [2]s.Model, probes []d.Sample) {
	p.Matched++
	for _, x := range probes {
		a, b := sensor[0].Read(x.Mass, x.Action), sensor[1].Read(x.Mass, x.Action)
		n := 0
		if (model[0].Score(x.Mass, x.Action) > 0) == (a == 1) {
			n++
		}
		if (model[1].Score(x.Mass, x.Action) > 0) == (b == 1) {
			n++
		}
		p.SameInputs++
		p.CorrectAll += n
		if a != b {
			p.Different++
			p.Correct += n
		}
	}
}

func fit(sensor sim.Sensor, seed int) s.Model {
	x := sim.Bench{Sensor: sensor, Seed: seed}.Calibration(256)
	m := learn.Fit(x)
	var wav bytes.Buffer
	if err := scorefile.Write(&wav, m); err != nil {
		panic(err)
	}
	pupil, err := scorefile.Read(&wav)
	if err != nil || pupil != m {
		panic("model changed during transfer")
	}
	return pupil
}

func main() {
	var weights, program paired
	for seed := first; seed < first+count; seed++ {
		plain := sim.Instrument(seed, "linear")
		switched := sim.Instrument(seed, "composite")
		reversed := switched
		for j := range reversed.Left {
			reversed.Left[j] *= -1
			reversed.Right[j] *= -1
		}
		reversed.Offset *= -1
		a, b, c := fit(plain, seed), fit(switched, seed), fit(reversed, seed)
		probes := sim.Bench{Sensor: plain, Seed: seed + 300000}.Calibration(256)
		if a.Weights == b.Weights {
			weights.compare([2]sim.Sensor{plain, switched}, [2]s.Model{a, b}, probes)
		}
		if b.Gate == c.Gate {
			program.compare([2]sim.Sensor{switched, reversed}, [2]s.Model{b, c}, probes)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"first_seed": first, "trios": count, "probes_per_pair": 256,
		"identical_weights": weights, "identical_program": program}); err != nil {
		panic(err)
	}
}
