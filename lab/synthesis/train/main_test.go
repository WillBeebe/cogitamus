package main

import (
	"testing"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/synthesis"
)

func TestProfile(t *testing.T) {
	m := synthesis.Model{
		Names: map[string]int{"a": 5, "b": 3, "c": 1},
		Next: map[string]map[string]int{
			"a": {"a": 2, "b": 1},
			"b": {"a": 1},
		},
	}
	got, err := memoria.Events(profile(m))
	want := memoria.Counts{0: 2, 1: 1, 3: 2, 4: 1, 9: 2, 10: 1, 12: 2, 13: 1}
	if err != nil || got != want {
		t.Fatal(got, err)
	}
}

func TestTrainingRoom(t *testing.T) {
	counts := memoria.Counts{0: 81, 1: 294, 3: 192, 4: 183, 9: 75, 10: 300, 12: 188, 13: 187}
	pin, err := memoria.PinEvents(room, "", counts)
	if err != nil {
		t.Fatal(err)
	}
	if recorded, err := memoria.ReadEvents("../memoria", room, pin); err != nil || recorded != counts {
		t.Fatal(recorded, err)
	}
}
