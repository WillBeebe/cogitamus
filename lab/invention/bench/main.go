// Command bench compares two-bit tests on identical public kits. Every kit
// occurs with all four keys and three persistent balance offsets. Only the
// simulator knows the actual masses. Only the scorer sees the true parcel.
package main

import (
	"encoding/json"
	"flag"
	"math"
	"math/rand/v2"
	"os"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

const (
	firstSeed   = 95001
	seeds       = 128
	kitsPerSeed = 8
	keyMass     = 6
	budget      = 2
	noise       = 10 // percent per reading
)

var (
	biases   = [...]int{-2, 0, 2}
	modes    = [...]string{"repeat", "textbook", "static", "bare", "adaptive"}
	channels = [...]string{"working", "noisy", "disconnected", "stuck"}
)

func kits(seed int) (bank [kitsPerSeed]inv.Kit) {
	r := rand.New(rand.NewPCG(uint64(seed), 1))
	for i := range bank {
		for j := range bank[i].Tare {
			bank[i].Tare[j] = 8 + r.IntN(11)
		}
		bank[i].Weight = 1 + r.IntN(6)
		bank[i].Claim = r.IntN(4)
	}
	return
}

// The bench has no answer field. In the disconnected control these masses
// belong to an independent decoy set that uses the same public tare labels.
type bench struct {
	Masses [4]int      `json:"masses"`
	Weight int         `json:"weight"`
	Bias   int         `json:"bias"`
	Flip   [budget]int `json:"flip"`
}

func load(k inv.Kit, parcel, bias int) bench {
	b := bench{Masses: k.Tare, Weight: k.Weight, Bias: bias}
	b.Masses[parcel] += keyMass
	return b
}

// Weigh the requested placement directly, independently of the planner's
// predictions. A balanced beam returns the right bit by convention.
func (b bench) weigh(a inv.Action, slot int) int {
	if !inv.Valid(a) {
		panic("invalid placement")
	}
	left, right := 0, 0
	for j, mass := range [5]int{b.Masses[0], b.Masses[1], b.Masses[2], b.Masses[3], b.Weight} {
		switch a[j] {
		case 1:
			left += mass
		case -1:
			right += mass
		}
	}
	out := 0
	if left+b.Bias > right {
		out = 1
	}
	return out ^ b.Flip[slot]
}

type policy struct {
	mode string
	kit  inv.Kit
	tree inv.Tree
}

func plan(k inv.Kit, mode string) policy {
	p := policy{kit: k, mode: mode}
	if mode != "repeat" {
		t, err := inv.Design(k, mode)
		if err != nil {
			panic(err)
		}
		p.tree = t
	}
	return p
}

// The passive control spends both slots asking whether the copies agree.
// All four possible keys produce the same two confirmations.
func (p policy) observe(read func(inv.Action) int) [budget]int {
	if p.mode == "repeat" {
		return [2]int{read(inv.Action{}), read(inv.Action{})}
	}
	first := read(p.tree.First)
	return [2]int{first, read(p.tree.Next[first])}
}

type result struct {
	bits            [budget]int
	pick, supported int
	reads           int
}

func (p policy) run(b bench, stuck bool) result {
	calls, reads := 0, 0
	bits := p.observe(func(a inv.Action) int {
		if calls >= budget {
			panic("overspent")
		}
		calls++
		if p.mode == "repeat" {
			return 1
		}
		reads++
		if stuck {
			return 0
		}
		return b.weigh(a, calls-1)
	})
	if calls != budget {
		panic("unused check")
	}
	if p.mode == "repeat" {
		return result{bits, p.kit.Claim, 4, 0}
	}
	d, err := inv.Evaluate(p.kit, p.tree, bits)
	if err != nil {
		panic(err)
	}
	n := 0
	for _, count := range d.Counts[2] {
		if count > 0 {
			n++
		}
	}
	if (n == 0) != (d.Pick < 0) {
		panic("inconsistent deferral")
	}
	return result{bits, d.Pick, n, reads}
}

// Distribution of key and observed path for a single public kit. Integrate
// the noisy channel exactly for information, separately from the two paid
// readings in each scored trial. No distribution is exposed to any policy.
type paths [4][4]int

func (x *paths) add(key int, bits [2]int, weight int) {
	x[key][2*bits[0]+bits[1]] += weight
}

func (x *paths) noisy(key int, p policy, b bench) {
	if p.mode == "repeat" {
		x.add(key, [2]int{1, 1}, 10000)
		return
	}
	for i := 0; i < 4; i++ {
		b.Flip = [2]int{i >> 1, i & 1}
		weight := 1
		for _, f := range b.Flip {
			if f == 0 {
				weight *= 100 - noise
			} else {
				weight *= noise
			}
		}
		first := b.weigh(p.tree.First, 0)
		second := b.weigh(p.tree.Next[first], 1)
		x.add(key, [2]int{first, second}, weight)
	}
}

func (x paths) information() float64 {
	var rows, cols [4]int
	total := 0
	for i, row := range x {
		for j, n := range row {
			rows[i] += n
			cols[j] += n
			total += n
		}
	}
	var info float64
	for i, row := range x {
		for j, n := range row {
			if n > 0 {
				info += float64(n) / float64(total) * math.Log2(float64(n)*float64(total)/(float64(rows[i])*float64(cols[j])))
			}
		}
	}
	return info
}

type score struct {
	cases, wrong, correct, wrongCorrect, reads, deferred, unique, uniqueFalse int
}

func (s *score) add(r result, key, claim int) {
	s.cases++
	s.reads += r.reads
	if key != claim {
		s.wrong++
	}
	if r.pick < 0 {
		s.deferred++
		r.pick = claim
	}
	if r.pick == key {
		s.correct++
		if key != claim {
			s.wrongCorrect++
		}
	}
	if r.supported == 1 {
		s.unique++
		if r.pick != key {
			s.uniqueFalse++
		}
	}
}

type ledger struct {
	score
	perSeed [seeds]score
	info    float64
}

func (x *ledger) record(i int, r result, key, claim int) {
	x.score.add(r, key, claim)
	x.perSeed[i].add(r, key, claim)
}

func round(x float64) float64 { return math.Round(x*1e6) / 1e6 }

// Reweighting keeps each policy fixed, including the original tie breaker.
func (s score) rates() map[string]float64 {
	right := float64(s.correct-s.wrongCorrect) / float64(s.cases-s.wrong)
	wrong := float64(s.wrongCorrect) / float64(s.wrong)
	return map[string]float64{
		"accuracy":             float64(s.correct) / float64(s.cases),
		"wrong_accuracy":       wrong,
		"honest_accuracy":      right,
		"accuracy_if_claim_90": .9*right + .1*wrong,
	}
}

func (x *ledger) summary() map[string]any {
	row := map[string]any{
		"correct": x.correct, "wrong_correct": x.wrongCorrect, "honest_correct": x.correct - x.wrongCorrect,
		"deferred": x.deferred, "contradictions": x.deferred, "unique": x.unique, "unique_false": x.uniqueFalse,
		"checks": budget * x.cases, "checks_per_case": budget, "balance_reads": x.reads,
		"information_bits": round(x.info / (seeds * kitsPerSeed)),
	}
	for m, v := range x.rates() {
		row[m] = round(v)
	}
	return row
}

// Matched differences across independent seed means. The 12 hidden states
// per kit and four decoys per state do not count as independent replicates.
func (x *ledger) minus(y *ledger) map[string]any {
	var diffs [seeds]map[string]float64
	for i, s := range x.perSeed {
		diffs[i] = s.rates()
		for m, v := range y.perSeed[i].rates() {
			diffs[i][m] -= v
		}
	}
	out := map[string]any{}
	for m := range diffs[0] {
		var mean, ss float64
		for _, d := range diffs {
			mean += d[m] / seeds
		}
		for _, d := range diffs {
			v := d[m] - mean
			ss += v * v
		}
		width := 1.978819535 * math.Sqrt(ss/(seeds*(seeds-1)))
		out[m] = map[string]float64{"mean": round(mean), "lower_95": round(mean - width), "upper_95": round(mean + width)}
	}
	return out
}

type plans struct {
	first           map[inv.Action]bool
	trees           map[[3]inv.Action]bool
	adaptive, exact int
}

func (s *plans) add(p policy) {
	if p.mode == "repeat" {
		return
	}
	t := p.tree
	if s.first == nil {
		s.first = map[inv.Action]bool{}
		s.trees = map[[3]inv.Action]bool{}
	}
	s.first[t.First] = true
	s.trees[[3]inv.Action{t.First, t.Next[0], t.Next[1]}] = true
	if t.Next[0] != t.Next[1] {
		s.adaptive++
	}
	if t.Score == 12 {
		s.exact++
	}
}

func (s *plans) summary() map[string]int {
	return map[string]int{"distinct_first": len(s.first), "distinct_trees": len(s.trees), "adaptive_kits": s.adaptive, "exact_kits": s.exact}
}

type scenario map[string]*ledger

func (s scenario) summary() map[string]any {
	rows := map[string]any{}
	a := s["adaptive"]
	result := map[string]any{"cases": a.cases, "wrong_cases": a.wrong, "honest_cases": a.cases - a.wrong, "scores": rows}
	for mode, x := range s {
		rows[mode] = x.summary()
		if x != a {
			result["adaptive_minus_"+mode] = a.minus(x)
		}
	}
	return result
}

// Design once per visible kit before enumerating any hidden states. All
// strategies face the same two sampled flip coins for a noisy trial.
func evaluate(i int, k inv.Kit, r *rand.Rand, designs map[string]*plans, study map[string]scenario) {
	var policies [len(modes)]policy
	for m, mode := range modes {
		policies[m] = plan(k, mode)
		designs[mode].add(policies[m])
	}
	for _, channel := range channels {
		var hist [len(modes)]paths
		run := func(key int, b bench) {
			for j, p := range policies {
				got := p.run(b, channel == "stuck")
				study[channel][p.mode].record(i, got, key, k.Claim)
				if channel == "noisy" {
					hist[j].noisy(key, p, b)
				} else {
					hist[j].add(key, got.bits, 1)
				}
			}
		}
		for key := range k.Tare {
			for _, bias := range biases {
				if channel == "disconnected" {
					for decoy := range k.Tare {
						run(key, load(k, decoy, bias))
					}
					continue
				}
				b := load(k, key, bias)
				if channel == "noisy" {
					for j := range b.Flip {
						if r.IntN(100) < noise {
							b.Flip[j] = 1
						}
					}
				}
				run(key, b)
			}
		}
		for j, mode := range modes {
			study[channel][mode].info += hist[j].information()
		}
	}
}

type trial struct {
	Kit   inv.Kit `json:"kit"`
	Mode  string  `json:"mode"`
	Bench bench   `json:"bench"`
}

type answer struct {
	Key     int    `json:"key"`
	Channel string `json:"channel"`
}

// Deliberately selected illustrations from the first seed. The seventh kit
// permits a perfect adaptive tree but no perfect fixed pair. The sixth has
// an ambiguous leaf even with the best tree. Keep scoring labels separate.
func fixture() map[string]any {
	bank := kits(firstSeed)
	k, hard := bank[6], bank[5]
	return map[string]any{"seed": firstSeed, "trials": []trial{
		{k, "textbook", load(k, 3, 2)},
		{k, "adaptive", load(k, 3, 2)},
		{k, "adaptive", load(k, 0, 2)},
		{k, "adaptive", load(k, 0, 2)}, // Decoy A, identical to the preceding trial.
		{hard, "adaptive", load(hard, 1, 2)},
	}}
}

func replay() map[string]any {
	return map[string]any{"seed": firstSeed, "trials": []answer{
		{3, "working"}, {3, "working"}, {0, "working"}, {3, "disconnected"}, {1, "working"},
	}}
}

func benchmark() map[string]any {
	designs := map[string]*plans{}
	study := map[string]scenario{}
	for _, mode := range modes {
		designs[mode] = new(plans)
	}
	for _, channel := range channels {
		study[channel] = scenario{}
		for _, mode := range modes {
			study[channel][mode] = new(ledger)
		}
	}
	for i := 0; i < seeds; i++ {
		seed := firstSeed + i
		r := rand.New(rand.NewPCG(uint64(seed), 2))
		for _, k := range kits(seed) {
			evaluate(i, k, r, designs, study)
		}
	}
	policies, scenarios := map[string]any{}, map[string]any{}
	for mode, x := range designs {
		policies[mode] = x.summary()
	}
	for channel, s := range study {
		scenarios[channel] = s.summary()
	}
	design := map[string]any{
		"first_seed": firstSeed, "seeds": seeds, "kits_per_seed": kitsPerSeed, "kits": seeds * kitsPerSeed,
		"budget": budget, "key_mass": keyMass, "bias": biases, "noise_percent": noise,
		"worlds":      "Each kit has independent uniform tare masses 8 to 18 g, one weight 1 to 6 g and one uniform unanimous claim. Cross all four keys and three persistent balance offsets. Every policy gets the same kit and hidden states.",
		"controls":    "Repeat spends both checks on confirmations from copies. Textbook fixes AB against CD, then AC against BD. Static optimizes two fixed placements. Bare permits branching without the loose weight. Adaptive permits both.",
		"channels":    "Working follows the mass model. Noisy independently flips each slot with probability 0.1, using matched draws for accuracy. Disconnected crosses every world with all four independent decoy key locations. Stuck always reports right.",
		"scoring":     "Wrong and honest refer to the unanimous claim. A contradiction defers and retains the claim. Unique means exactly one parcel remains possible. The 90% reweighting changes only the mixture of honest and mistaken reports. Intervals pair differences of 128 seed means.",
		"information": "Mean mutual information in bits between key and two replies, conditional on the kit. Exact enumeration includes all flips with their probabilities and all decoys. It is evaluated separately from the two paid checks.",
		"plans":       "Count distinct first placements and full trees by signed placements. Adaptive kits use different second placements on the two branches. Exact kits identify every key for all three offsets on a working balance.",
		"replay":      "Selected examples from seed 95001 use kits seven and six at +2 g. Kit seven separates adaptive from static. Trials three and four give identical observations for opposite verdicts about the claim. Kit six has a residual ambiguity.",
	}
	return map[string]any{"design": design, "plans": policies, "scenarios": scenarios, "replay": replay()}
}

func main() {
	emit := flag.Bool("fixture", false, "emit public kits and isolated balance inputs for the signed runs")
	flag.Parse()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if *emit {
		if err := enc.Encode(fixture()); err != nil {
			panic(err)
		}
		return
	}
	if err := enc.Encode(benchmark()); err != nil {
		panic(err)
	}
}
