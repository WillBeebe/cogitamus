package main

import (
	"math/rand/v2"

	f "github.com/WillBeebe/cogitamus/lab/forgetting"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
)

// Reduce a training episode to the 128 purchased disagreements. No key,
// test schedule, hidden rate, change time or unpurchased bit enters Train.
func collectPaid(e *episode) [n]f.Tape {
	var out [n]f.Tape
	for i := range e {
		r := &e[i]
		for k := range s.Budget {
			j := (s.Budget*i + k) % n
			out[j][i*s.Budget/n] = s.Disagrees(r.Lessons[j], r.Checks[j])
		}
	}
	return out
}

func trainFilters(b *bank) map[string]*f.Dynamics {
	var paid []f.Tape
	for i := range schedules {
		rows := collectPaid(schedule(b, forgetBase+i, "partial"))
		paid = append(paid, rows[:]...)
	}
	ordered := f.Train(paid).Rounded()
	perm := rand.New(rand.NewPCG(forgetBase, 111))
	for i := range paid {
		x := &paid[i]
		perm.Shuffle(len(x), func(j, k int) { x[j], x[k] = x[k], x[j] })
	}
	shuffled := f.Train(paid).Rounded()
	stationary := ordered
	for i := range stationary.Transition {
		stationary.Transition[i] = [3]float64{}
		stationary.Transition[i][i] = 1
	}
	return map[string]*f.Dynamics{"learned": &ordered, "shuffled": &shuffled, "stationary": &stationary}
}

func dynamicsStudy(training *bank) map[string]any {
	const third = 8_170_000
	const fourth = 9_170_000
	filters := trainFilters(training)
	modes := []string{"learned", "shuffled", "stationary", "adaptive", "full", "four", "two", "eight", "decay"}
	test := prepare(third)
	blocks := map[string]any{}
	for _, name := range []string{"partial", "stable", "transient", "repeat"} {
		blocks[name] = memoryCompare(test, third, name, modes, "learned", filters)
	}
	blocks["unfamiliar"] = memoryCompare(prepare(fourth), fourth, "unfamiliar", modes, "learned", filters)
	return map[string]any{"models": filters, "scenarios": blocks, "design": map[string]any{
		"teachers": n, "rounds": s.Rounds, "checks": s.Budget, "schedules": schedules, "instruments": size,
		"training_seed": forgetBase, "test_seed": third, "unfamiliar_seed": fourth,
		"training": "Exploratory follow-up. Train a three-state Bernoulli hidden Markov model for 40 EM iterations on 1,024 sixteen-check sequences from the original partial schedules. No labels, key feedback, scores, actual rate values or change times are inputs. Freeze parameters at eight decimals. Filter each teacher from scratch at test time using just its purchased prefix.",
		"controls": "Shuffled randomizes time order separately within each training tape before fitting. Stationary uses the learned initial and emission probabilities with all transitions disabled. Both see chronological evidence at test time. Paired differences are learned minus comparator.",
		"transfer": "The third pool uses the same schedule families and new instruments. The fourth uses initial rates 8,12,16,22,38,61,79,88 percent in random order. Rates 8,16,79,88 independently switch to their complements once at rounds sampled uniformly from 13 through 40.",
	}}
}
