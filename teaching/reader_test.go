package teaching_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/WillBeebe/cogitamus/teaching"
)

func TestRecordedReader(t *testing.T) {
	b, err := os.ReadFile("../lab/talk/pointer.json")
	if err != nil {
		t.Fatal(err)
	}
	var model struct{ Weights []int32 }
	if err := json.Unmarshal(b, &model); err != nil {
		t.Fatal(err)
	}
	r, err := teaching.NewReader(model.Weights)
	if err != nil {
		t.Fatal(err)
	}
	model.Weights[0] = 0
	if _, err := teaching.NewReader(model.Weights); err == nil {
		t.Fatal("accepted ambiguous addresses")
	}
	facts := map[uint16]uint16{100: 101, 101: 102}
	if _, ok := r.Lookup(facts, 102); ok {
		t.Fatal("invented edge")
	}
	facts[101] = 103
	for k, want := range facts {
		if got, ok := r.Lookup(facts, k); !ok || got != want {
			t.Fatal(k, got, ok)
		}
	}
}
