// Trace one literal phrase using the real vocabulary process. Use the same
// input IDs as Native.prefix(934464).encode(" crystal clear audio").
package main

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/living/engine"
)

type event struct {
	Turn      int
	Action    string
	IDs       []uint32
	Evictions uint64
}

func main() {
	v, e := engine.NewVocab(engine.Config{Slots: 65536, Policy: engine.Cog, Minimum: 1, Dynamic: true})
	if e != nil {
		panic(e)
	}
	phrase := []uint32{559667, 11468, 11971, 3224}
	events := []event{}
	turn := 0
	observe := func(in []uint32, what string) {
		turn++
		ids, e := v.Encode(in)
		if e != nil {
			panic(e)
		}
		plain, e := v.Expand(ids)
		if e != nil || !slices.Equal(plain, in) {
			panic("wrong expansion")
		}
		if what != "" {
			events = append(events, event{turn, what, ids, v.Stats.Evicted})
		}
		if err := v.Observe(ids, plain); err != nil {
			panic(err)
		}
	}
	observe(phrase, "first")
	observe(phrase, "reuse")
	rng := rand.New(rand.NewPCG(991, 51))
	for i := 0; i < 5000; i++ {
		distractor := make([]uint32, 256)
		for j := range distractor {
			distractor[j] = rng.Uint32N(900000)
		}
		observe(distractor, "")
		ids, _ := v.Encode(phrase)
		if slices.Equal(phrase, ids) {
			observe(phrase, "forgotten")
			observe(phrase, "relearned")
			break
		}
	}
	if len(events) != 4 || len(events[1].IDs) != 1 || len(events[3].IDs) != 1 {
		panic("expected reuse/expiry/relearning")
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if e := out.Encode(events); e != nil {
		panic(e)
	}
}
