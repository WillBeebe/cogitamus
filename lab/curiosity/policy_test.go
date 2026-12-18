package curiosity

import (
	"math"
	"testing"
)

func TestLearnFromChosenAnswers(t *testing.T) {
	var m Model
	options := []Option{{Role: "friend", Names: []string{"a", "b", "c", "d"}}, {Role: "brother", Names: []string{"e", "f"}}}
	if m.Choose("new", nil) != -1 || m.Choose("new", options) != 0 {
		t.Fatal("bad cold policy")
	}
	for range 3 {
		m.Observe("new", "friend", false)
	}
	if m.Rate("new", "friend") != .2 || m.Rate("new", "brother") != .5 {
		t.Fatal("unasked role changed")
	}
	if m.Choose("new", options) != 1 || m.Choose("another", options) != 0 {
		t.Fatal("context not learned independently")
	}
	m.Observe("new", "friend", true)
	if m.Choose("new", options) != 0 || math.Abs(m.Rate("new", "friend")-1.0/3) > 1e-12 {
		t.Fatal("should trade off rate and bits")
	}
	if m.Choose("new", []Option{{Role: "friend", Names: []string{"a"}}}) != -1 {
		t.Fatal("queried a known value")
	}
}
