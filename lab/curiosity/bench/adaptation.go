package main

import (
	"encoding/json"
	"os"

	"github.com/WillBeebe/cogitamus/base"
)

// This exploratory study follows the first five panels. New scripts only.
// No change point is passed to the adaptive predictor.
func adaptation(path string) {
	history, selected, err := base.Replay(os.Stdin, path)
	if err != nil {
		panic(err)
	}
	methods := []method{
		{"adapt", "Adaptive Base", selected},
		{"base", "Base alone", selected},
		{"adapt_shuffle", "Adaptive shuffled", history[len(history)-1].Shuffled},
		{"adapt_fixed", "Adaptive fixed", base.Model{Contrast: .8, Persistence: .9}},
		{"adapt_null", "Adaptive flat", base.Model{}},
		{"selective", "Selective curiosity", base.Model{}},
		{"cold", "Cold start", base.Model{}},
	}
	var panels []any
	for _, p := range []panel{
		{"Unannounced", "One reversal after 32 to 95 turns.", 20_170_000},
		{"Stable", "The same specialties throughout.", 21_170_000},
		{"Unpredictable", "Independent fair coin per reply.", 22_170_000},
	} {
		cases := make([]script, conversations)
		for i := range cases {
			cases[i] = dialogue(p, i)
		}
		var ref []performance
		var rows []any
		for _, method := range methods {
			a := make([]performance, conversations)
			w := 0.
			for i := range a {
				a[i] = testReader(method, &cases[i], nil)
				w += a[i].reliance
			}
			if ref == nil {
				ref = a
			}
			row := stats(method, ref, a)
			if openReader(method).mind != nil {
				row["final_prior_weight"] = round(w / conversations)
			}
			rows = append(rows, row)
		}
		panels = append(panels, map[string]any{"name": p.name, "first_seed": p.first, "description": p.description, "rows": rows})
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(map[string]any{"panels": panels, "worlds": conversations, "turns": turns, "gain": "Adaptive Base minus row, bits per question, paired by conversation."}); err != nil {
		panic(err)
	}
}
