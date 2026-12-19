package main

import (
	"encoding/json"

	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

// Exploratory comparisons on the original generation-eight assessment.
// Each pair is one mean Brier score per reader on an entire lineage.
type lossPair struct {
	atlas, comparator float64
}

type matchedLosses struct {
	one, same, random, misdirected lossPair
}

func matchedAssessment(l m.Lesson, cases *exam) matchedLosses {
	// The random mode in assess uses the probe supplied in the case,
	// regardless of the reader's own plan. Set it before looking up replies.
	chosen, rotated := *cases, *cases
	for i, t := range cases {
		chosen[i].randomProbe, _ = l.Plan(t.context, t.reference)
		rotated[i].randomProbe, _ = l.Plan((t.context+1)%3, t.reference)
	}
	blank := m.Uniform()
	selected, control := assess(l, random, &chosen), assess(blank, random, &chosen)
	return matchedLosses{
		one:    lossPair{selected.one, control.one},
		same:   lossPair{selected.two, control.two},
		random: lossPair{assess(l, random, cases).two, assess(blank, random, cases).two},
		// Change the planning context only. Both readers interpret the
		// selected reading with Atlas's own prior for the actual context.
		misdirected: lossPair{selected.two, assess(l, random, &rotated).two},
	}
}

type matchedResult struct {
	Atlas      float64 `json:"atlas"`
	Comparator float64 `json:"comparator"`
	interval
}

func matchedSummary(values [worlds]lossPair) matchedResult {
	var a, b float64
	var diff [worlds]float64
	for i, x := range values {
		a += x.atlas
		b += x.comparator
		diff[i] = x.comparator - x.atlas
	}
	return matchedResult{round(a / worlds), round(b / worlds), paired(diff)}
}

type matchedPanel struct {
	ID          string        `json:"id"`
	One         matchedResult `json:"one"`
	Same        matchedResult `json:"same"`
	Random      matchedResult `json:"random"`
	Misdirected matchedResult `json:"misdirected"`
}

func matchedStudy(out *json.Encoder) error {
	var panels []matchedPanel
	for _, p := range conditions {
		var one, same, randomProbe, misdirected [worlds]lossPair
		for i := range worlds {
			s := newSchool(p, i)
			set := s.practice()
			lesson := train(&set, atlas, nil)[generations]
			cases := s.assessment(s.panel == "reversal")
			loss := matchedAssessment(lesson, &cases)
			one[i], same[i] = loss.one, loss.same
			randomProbe[i], misdirected[i] = loss.random, loss.misdirected
		}
		panels = append(panels, matchedPanel{
			ID: p.ID, One: matchedSummary(one), Same: matchedSummary(same),
			Random: matchedSummary(randomProbe), Misdirected: matchedSummary(misdirected),
		})
	}
	return out.Encode(map[string]any{
		"analysis": "exploratory", "generation": generations, "worlds": worlds,
		"units": units, "prompts": prompts, "panels": panels,
	})
}
