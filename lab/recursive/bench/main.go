package main

import (
	"encoding/json"
	"flag"
	"os"
	"runtime"
	"sync"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
)

type trial struct {
	Kit   inv.Kit   `json:"kit"`
	Mode  string    `json:"mode"`
	Bench sim.Bench `json:"bench"`
}

type answer struct {
	Key       int    `json:"key"`
	Channel   string `json:"channel"`
	Family    string `json:"family"`
	Inventory int    `json:"inventory"`
}

// Chosen illustrations from the full evaluation. Inventory numbers are
// one-based. The paired runs differ only in the learner's stopping rule.
var examples = []struct {
	family, mode         string
	seed, inventory, key int
}{
	{"triple", "frozen", 106008, 1, 2},
	{"triple", "adaptive", 106008, 1, 2},
	{"four", "adaptive", 112001, 1, 0},
	{"linear", "adaptive", 103001, 1, 0},
	{"five", "adaptive", 113002, 1, 0},
}

func fixture() map[string]any {
	var trials []trial
	for _, x := range examples {
		k := kits(x.seed)[x.inventory-1]
		b := sim.Bench{Sensor: sim.Instrument(x.seed, x.family), Seed: x.seed, Masses: masses(k, x.key)}
		trials = append(trials, trial{k, x.mode, b})
	}
	return map[string]any{"trials": trials}
}

func replay() map[string]any {
	var trials []answer
	for _, x := range examples {
		trials = append(trials, answer{x.key, "working", x.family, x.inventory})
	}
	return map[string]any{"trials": trials}
}

func collect(run func(string, int) record, offset int) []record {
	records := make([]record, len(groups)*seeds)
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 12) {
		workers.Go(func() {
			for i := range jobs {
				g := groups[i/seeds]
				records[i] = run(g.name, g.first+offset+i%seeds)
			}
		})
	}
	for i := range records {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	return records
}

func benchmark() map[string]any {
	records := collect(experiment, 0)
	allocation := reallocate(records)
	families := map[string]any{}
	for i, g := range groups {
		families[g.name] = family(records[i*seeds:(i+1)*seeds], g.first)
	}
	return map[string]any{
		"families": families, "budget": allocation, "replay": replay(),
		"design": map[string]any{
			"seeds": seeds, "kits_per_seed": kitsPerSeed, "kits": seeds * kitsPerSeed,
			"calibration": calibration, "bit_probes": probes, "budget": budget, "key_mass": keyMass,
			"families":   "128 simulated instruments per family, eight inventories each, four possible key locations per inventory. Linear, composite and triple reuse the original settings. Mixed alternates (presence AND threshold) XOR threshold and (threshold XOR threshold) AND presence. Four alternates parity and (A AND B) XOR (C XOR D) over permuted thresholds. Five requires four thresholds and loose weight presence, all joined by XOR.",
			"controls":   "Prior reproduces the earlier two-condition search. Frozen uses the new learner capped at two conditions. Adaptive opens larger expressions on demand. Always opens all stages, retaining the same acceptance rule. Disconnected pairs each key with every unrelated load. All models round-trip through Fari tokens before independent probes and two tests per unknown load.",
			"recovery":   "Functional recovery compares switches on all 54 legal placements and all 256 mass regions, independent of weights. Adopted counts instruments accepting any expansion. Opened and accepted counts refer to individual stages. Candidate counts measure expressions screened, not runtime.",
			"scoring":    "Accuracy retains the public claim on abstention. Strict accuracy counts any abstention as a miss. Bit probes use a separate stream per instrument. Paired differences use descriptive 95% t intervals over 128 instrument means per family.",
			"allocation": "Shuffle the adaptive search caps across all instruments with PCG(120001,27). Matched reports the first permutation. The mean and central 95% range summarize 2000 draws, not sampling uncertainty. Each draw preserves the pooled candidate count exactly. Per-family costs can differ.",
			"replay":     "Illustrative cases only. The benchmark reports all sampled inventories. Inventory numbers begin at one, key indices at zero.",
		},
	}
}

func main() {
	inputs := flag.Bool("fixture", false, "emit only device inputs")
	fresh := flag.Bool("holdout", false, "confirm stopping on fresh seeds through the device learner")
	flag.Parse()
	generate := benchmark
	if *inputs {
		generate = fixture
	} else if *fresh {
		generate = holdout
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(generate()); err != nil {
		panic(err)
	}
}
