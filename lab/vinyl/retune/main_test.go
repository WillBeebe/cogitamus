package main

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
)

func TestNoAdvanceNotice(t *testing.T) {
	// Identical pixels throughout. Only the reference changes, making the
	// first possible commit with a new majority exactly predictable.
	r := vinyl.Reading{Valid: true}
	for i := range r.Velocity {
		r.Velocity[i] = math.Sin(.37 * float64(i))
	}
	seen, checked := -1, 0
	got, err := replay(3, func(i int) (vinyl.Reading, error) {
		seen = i
		return r, nil
	}, func(i int) []float64 {
		if i != checked || seen != min(blocks-1, i+vinyl.HalfTurn) {
			t.Fatalf("reference %d at observation %d", i, seen)
		}
		checked++
		if i < change {
			return r.Samples(3)
		}
		return r.Samples(newOffset)
	})
	if err != nil || checked != blocks {
		t.Fatalf("checked %d blocks, error %v", checked, err)
	}
	for _, arm := range got.Results {
		if arm.Window == 0 {
			if arm.LagMS != nil {
				t.Fatalf("fixed arm %s adapted", arm.Name)
			}
			continue
		}
		// A complete vote reaches us after 45 ticks. On the majority tick
		// the incumbent prediction is already sealed.
		lag := (vinyl.HalfTurn + arm.Window/2 + 1) * 1000 / hz
		if arm.LagMS == nil || *arm.LagMS != lag {
			t.Fatalf("%s must first change after %d ms", arm.Name, lag)
		}
		if arm.Before.Corr < .999 || arm.After.Corr >= .999 {
			t.Fatalf("%s revised the unsettled interval or corrupted the prefix", arm.Name)
		}
	}
}

func TestReplay(t *testing.T) {
	got, err := study("../memoria")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("results.json")
	if err != nil {
		t.Fatal(err)
	}
	var want report
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	// Allow for architecture-dependent rounding on full-waveform metrics.
	for _, r := range []*report{&got, &want} {
		for i := range r.Results {
			a := &r.Results[i]
			for _, s := range []*vinyl.Scores{&a.Before, &a.After} {
				if s.Blocks != change || s.Valid != change || math.Abs(s.MinLeadMS-880) > 1e-7 {
					t.Fatalf("unexpected coverage or clock in %s: %+v", a.Name, s)
				}
				s.MinLeadMS = math.Round(s.MinLeadMS)
				s.Corr = math.Round(s.Corr*1e7) / 1e7
				s.SNR = math.Round(s.SNR*1e7) / 1e7
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("replay differs from results.json: %+v", got)
	}
}
