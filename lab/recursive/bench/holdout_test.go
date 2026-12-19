package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestHoldout(t *testing.T) {
	var records []record
	for _, g := range groups {
		seed := g.first + holdoutOffset
		x := confirm(g.name, seed)
		// Compare the real device path with the shared-prefix shortcut on the
		// same inputs. No shortcut or counterfactual enters the holdout run.
		y := experiment(g.name, seed)
		if !reflect.DeepEqual(x.stages, y.stages) || x.unresolved != y.unresolved || x.functional != y.functional {
			t.Fatal(g.name, "device diagnostics differ")
		}
		for _, mode := range []string{"adaptive", "frozen"} {
			if x.scores[mode] != y.scores[mode] {
				t.Fatal(g.name, mode, "device predictions differ")
			}
		}
		records = append(records, x)
	}
	one := confirmation(records[:1])
	if _, err := json.Marshal(one); err != nil {
		t.Fatal("empty warning group produced an invalid rate", err)
	}
	total := confirmation(records)
	parts := total["by_warning"].(map[string]any)
	flagged, clear := parts["unresolved"].(map[string]any), parts["clear"].(map[string]any)
	if flagged["instruments"] != total["growth"].(map[string]any)["unresolved"] {
		t.Fatal("incorrect warning count")
	}
	for _, key := range []string{"instruments", "functional", "correct", "cases", "strict_correct", "bit_correct", "bit_cases", "candidates"} {
		if flagged[key].(int)+clear[key].(int) != total["adaptive"].(map[string]any)[key] {
			t.Fatal("groups do not partition", key)
		}
	}
}
