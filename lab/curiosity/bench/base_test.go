package main

import (
	"testing"

	"github.com/WillBeebe/cogitamus/base"
)

// Perturb every answer that a reader did not buy. The whole trajectory
// must remain identical, including the private weights of the mixture.
func TestOnlyPurchasedDialogue(t *testing.T) {
	for _, id := range []string{"adapt", "base", "cold", "four", "selective"} {
		m := method{id, "", base.Model{Contrast: .68, Persistence: .98}}
		cases := dialogue(targetPanels[0], 13)
		original := testReader(m, &cases, nil)
		reader := openReader(m)
		for i := range cases {
			x := &cases[i]
			j, _ := reader.choose(x.options[:], i+1)
			reader.observe(x.options[j].Role, i+1, x.replies[j] != "")
			for k := range x.replies {
				if k == j {
					continue
				}
				if x.replies[k] == "" {
					x.replies[k] = x.options[k].Names[0]
				} else {
					x.replies[k] = ""
				}
			}
		}
		if changed := testReader(m, &cases, nil); changed != original {
			t.Fatalf("%s saw unpurchased answers", id)
		}
	}
}

func TestNoSwitchCue(t *testing.T) {
	p := targetPanels[0]
	changed := dialogue(p, 0)
	p.name = "Stable"
	stable := dialogue(p, 0)
	differs := false
	for i, x := range changed {
		if i < 64 && x.replies != stable[i].replies {
			t.Fatal("different pre-switch draws")
		}
		if x.replies != stable[i].replies {
			differs = true
		}
		for j, o := range x.options {
			other := stable[i].options[j]
			if o.Role != other.Role || o.Actor != other.Actor || o.Item != other.Item || len(o.Names) != len(other.Names) {
				t.Fatal("visible cue")
			}
			for k, s := range o.Names {
				if other.Names[k] != s {
					t.Fatal("changed candidate set")
				}
			}
		}
	}
	if !differs {
		t.Fatal("missing switch")
	}
}

func TestPairedByConversation(t *testing.T) {
	a, b := make([]performance, 256), make([]performance, 256)
	for i := range a {
		a[i].total = turns
	}
	row := stats(method{}, a, b)
	for _, k := range []string{"gain", "low", "high"} {
		if row[k] != 1. {
			t.Fatalf("%s should be one bit: %v", k, row)
		}
	}
}
