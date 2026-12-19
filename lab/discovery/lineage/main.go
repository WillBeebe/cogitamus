// Command lineage tests accumulation, transfer loss and the cost of discarding observations.
// The only state handed forward by each learner is a Fari WAV. This is
// an in-process simulation, separate from the signed physical-device run.
package main

import (
	"bytes"
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/discovery/checkpoint"
	"github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

const (
	first   = 97001
	sensors = 128
	stages  = 8
	chunk   = 32
	probes  = 256
	kits    = 4
)

func handoff(m d.Model) d.Model {
	var wav bytes.Buffer
	if err := checkpoint.Write(&wav, m); err != nil {
		panic(err)
	}
	got, err := checkpoint.Read(&wav)
	if err != nil || got != m {
		panic("lossy checkpoint")
	}
	return got
}

type counts struct {
	Bits int `json:"bits_correct"`
	Keys int `json:"keys_correct"`
	Miss int `json:"abstained"`
}

func (total *counts) add(c counts) {
	total.Bits += c.Bits
	total.Keys += c.Keys
	total.Miss += c.Miss
}

type evaluation struct {
	instrument sim.Sensor
	standards  []d.Sample
	inventory  [kits]inv.Kit
}

func testSet(seed int, s sim.Sensor) evaluation {
	rng := rand.New(rand.NewPCG(uint64(seed), 12))
	e := evaluation{instrument: s, standards: sim.Bench{Seed: seed + 500000, Sensor: s}.Calibration(probes)}
	for i := range e.inventory {
		k := &e.inventory[i]
		for j := range k.Tare {
			k.Tare[j] = 8 + rng.IntN(11)
		}
		k.Claim = rng.IntN(4)
		k.Weight = 1 + rng.IntN(6)
	}
	return e
}

// No scores, key labels or test examples feed back into a learner.
// An abstention always counts as a miss in this study.
func (e evaluation) score(m d.Model) (c counts) {
	for _, s := range e.standards {
		if (m.Score(s.Mass, s.Action) > 0) == (s.Bit == 1) {
			c.Bits++
		}
	}
	for _, k := range e.inventory {
		plan := d.Design(k, m)
		for key := range k.Tare {
			mass := [5]int{4: k.Weight}
			copy(mass[:], k.Tare[:])
			mass[key] += 6
			b := e.instrument.Read(mass, plan.First)
			bits := [2]int{b, e.instrument.Read(mass, plan.Next[b])}
			pick := d.Evaluate(k, m, plan, bits).Pick
			if pick == key {
				c.Keys++
			}
			if pick < 0 {
				c.Miss++
			}
		}
	}
	return
}

type deltas struct {
	sum, sq             int
	better, same, worse int
}

func (a *deltas) observe(diff int) {
	a.sum += diff
	a.sq += diff * diff
	switch {
	case diff > 0:
		a.better++
	case diff < 0:
		a.worse++
	default:
		a.same++
	}
}

func (a deltas) report() map[string]any {
	mean := float64(a.sum) / (sensors * kits * 4)
	se := math.Sqrt(float64(sensors*a.sq-a.sum*a.sum)/(sensors-1)) / (sensors * kits * 4)
	// Fix reported precision across architectures that may fuse a multiply-add.
	round := func(x float64) float64 { return math.Round(x*1e9) / 1e9 }
	return map[string]any{"mean": mean, "lower_95": round(mean - 1.978819535*se), "upper_95": round(mean + 1.978819535*se),
		"better": a.better, "tied": a.same, "worse": a.worse}
}

func main() {
	var chain, reset [stages]counts
	var pooled counts
	var vsReset, vsFirst, vsPooled deltas
	for seed := first; seed < first+sensors; seed++ {
		s := sim.Instrument(seed)
		rows := sim.Bench{Seed: seed, Sensor: s}.Calibration(stages * chunk)
		var state d.Model
		var inherited, fresh [stages]d.Model
		for j := range stages {
			batch := rows[j*chunk : (j+1)*chunk]
			state = handoff(d.Train(state, batch))
			inherited[j] = state
			fresh[j] = d.Train(d.Model{}, batch)
		}
		all := d.Train(d.Model{}, rows)
		e := testSet(seed, s)
		baseline := e.score(all)
		pooled.add(baseline)
		firstScore := 0
		for j := range stages {
			c, r := e.score(inherited[j]), e.score(fresh[j])
			chain[j].add(c)
			reset[j].add(r)
			if j == 0 {
				firstScore = c.Keys
			}
			if j == stages-1 {
				vsReset.observe(c.Keys - r.Keys)
				vsFirst.observe(c.Keys - firstScore)
				vsPooled.observe(c.Keys - baseline.Keys)
			}
		}
	}
	out := map[string]any{"first_seed": first, "instruments": sensors, "new_rows_per_stage": chunk,
		"bits_per_stage": sensors * probes, "keys_per_stage": sensors * kits * 4, "inherited": chain,
		"reset": reset, "pooled": pooled, "last_minus_reset": vsReset.report(),
		"last_minus_first": vsFirst.report(), "last_minus_pooled": vsPooled.report(), "revision": revision()}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		panic(err)
	}
}
