package spectral

import (
	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/fari/wire/million"
	"math"
	"testing"
)

func TestListener(t *testing.T) {
	for _, m := range []base.Model{{Contrast: 1}, {Persistence: math.NaN()}, {Persistence: -1}} {
		if _, err := NewListener(m); err == nil {
			t.Fatal("invalid model")
		}
	}
	model := base.Model{Contrast: .7, Persistence: .98}
	a, err := NewListener(model)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewListener(model)
	if err != nil {
		t.Fatal(err)
	}
	w := million.Word{999999, 888888, 777777, 666666, 555555, 444444, 333333, 222222}
	bad := w
	bad[7] = million.Count
	if _, err := a.Consume(0, bad); err == nil {
		t.Fatal("reserved ID accepted")
	}
	if _, err := a.Consume(1, w); err == nil {
		t.Fatal("gap accepted")
	}
	for i := uint64(0); i < 1030; i++ {
		got, err := a.Consume(i, w)
		if err != nil {
			t.Fatal(err)
		}
		want, err := b.Consume(i, w)
		if err != nil || got != want {
			t.Fatal("history changed")
		}
		for _, x := range got {
			if !(x >= 0 && x <= 1) {
				t.Fatal("control outside unit interval")
			}
		}
		if _, err := a.Consume(i, w); err == nil {
			t.Fatal("duplicate accepted")
		}
	}
}
