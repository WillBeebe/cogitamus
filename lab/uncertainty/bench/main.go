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
// one-based. The paired runs differ only in the presence of the teacher's monitor count.
var examples = []struct {
	family, mode         string
	seed, inventory, key int
}{
	{"five", "masked", 113002, 1, 0},
	{"five", "report", 113002, 1, 0},
	{"linear", "report", 103001, 1, 0},
	{"five", "report", 113006, 1, 0},
	{"five", "report", 113002, 1, 1},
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

func collect(offset int) []record {
	records := make([]record, len(groups)*seeds)
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 12) {
		workers.Go(func() {
			for i := range jobs {
				g := groups[i/seeds]
				records[i] = experiment(g.name, g.first+offset+i%seeds)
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

func benchmark(offset int) map[string]any {
	records := collect(offset)
	allocation := reallocate(records, 130001+offset)
	families := map[string]any{}
	for i, g := range groups {
		f := summarize(records[i*seeds : (i+1)*seeds])
		f["first_seed"] = g.first + offset
		families[g.name] = f
	}
	result := map[string]any{
		"priority": priority(records),
		"families": families, "budget": allocation, "aggregate": summarize(records),
		"design": map[string]any{
			"seed_offset": offset, "seeds": seeds, "kits_per_seed": kitsPerSeed, "kits": seeds * kitsPerSeed,
			"calibration": calibration, "bit_probes": probes, "budget": budget, "key_mass": keyMass,
			"standards": standards, "fit": 96, "validation": 32,
			"families":   "Same six populations as recursive discovery. Each instrument has eight inventories and four possible key locations per inventory. Independent streams supply teacher calibration, receiver standards and scoring probes.",
			"report":     "The signed teaching format adds a monitor count. More than ten misses out of 64 requests a review. The receiver fits on 96 new standards, then replaces the model only if at least four errors disappear on 32 reserved standards.",
			"controls":   "Masked removes the count and skips review. Always reviews every instrument with a veto. Scratch trains a new model only when warned and replaces the inherited model unconditionally. Restart tests that same scratch proposal against the inherited model with the usual veto. Forced takes the proposal without a veto only when warned. Ungated takes it on every instrument. Disconnected crosses every key with all four decoys under the report policy. All teaching messages round-trip through Fari tokens.",
			"review":     "Keys and probes count instruments better, unchanged or worse than masked among accepted revisions. The warned and clear subsets separately measure automatic replacement (proposal) and replacement with validation (after_veto) if all instruments in that subset were reviewed. Empty subsets are null.",
			"scoring":    "Two tests per hidden key. Accuracy retains the public claim on abstention. Strict accuracy counts any abstention as a miss. Paired differences use descriptive 95% t intervals over instrument means. Probe accuracy concerns known standards measured independently of the unknown load, including in the disconnected control.",
			"allocation": "Pool instruments, shuffle the warning flags with PCG(first_seed,31), and honor the assigned flags. Each of 2,000 draws preserves the review budget exactly across families. Matched is the first permutation. The central 95% range measures variation over assignments.",
		},
	}
	if offset == 0 {
		result["replay"] = replay()
	}
	return result
}

func main() {
	inputs := flag.Bool("fixture", false, "emit only device inputs")
	fresh := flag.Bool("holdout", false, "repeat on a second population")
	noisy := flag.Bool("stress", false, "stress both learners at the same four-slot limit")
	flag.Parse()
	var out map[string]any
	switch {
	case *inputs && *fresh, *noisy && (*fresh || *inputs):
		flag.Usage()
		os.Exit(2)
	case *noisy:
		out = stress()
	case *inputs:
		out = fixture()
	case *fresh:
		out = benchmark(holdoutOffset)
	default:
		out = benchmark(0)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		panic(err)
	}
}
