package uncertainty

import (
	"reflect"
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	r "github.com/WillBeebe/cogitamus/lab/recursive"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
)

func TestReportSemantics(t *testing.T) {
	model := r.Model{Program: []uint16{r.Off}, Weights: d.Model{2: 123}}
	bare, err := model.Tokens()
	if err != nil {
		t.Fatal(err)
	}
	for count := -1; count <= Monitor; count++ {
		l := Lesson{Model: model, Misses: count}
		p, err := l.Tokens()
		if err != nil || !slices.Equal(bare, p[3:]) || int(p[2]) != count+2 {
			t.Fatal(count, err)
		}
		got, err := Decode(p)
		clear(p)
		if err != nil || !reflect.DeepEqual(l, got) || got.Review() != (count > 10) {
			t.Fatal(count, got, err)
		}
	}
	for _, i := range []int{-2, 65} {
		if _, err := (Lesson{Model: model, Misses: i}).Tokens(); err == nil {
			t.Fatal(i)
		}
	}
	for _, prefix := range [][]uint16{nil, {526, 1, 0}, {526, 1, 67}, {526, 2, 3}, {524, 1, 31}} {
		if _, err := Decode(slices.Concat(prefix, bare)); err == nil {
			t.Fatal(prefix)
		}
	}
	if _, err := Decode([]uint16{526, 1, 31}); err == nil {
		t.Fatal("missing model")
	}
}

func TestReviewIsolation(t *testing.T) {
	b := sim.Bench{Seed: 113002, Sensor: sim.Instrument(113002, "five")}
	l := Teach(b.Calibration(256), true)
	packet, _ := l.Tokens()
	b.Seed += Offset
	rows := b.Calibration(Standards)
	saved := slices.Clone(rows)
	x := Repair(l, rows)
	if !x.Accepted || x.Before != 16 || x.After != 5 {
		t.Fatal(x)
	}
	if p, _ := l.Tokens(); !slices.Equal(packet, p) || !slices.Equal(rows, saved) {
		t.Fatal("changed initial lesson or standards")
	}
	// Counts route reviews. They do not identify a correction or influence
	// the proposal if a review is forced on exactly the same evidence.
	l.Misses = Masked
	if !reflect.DeepEqual(Repair(l, rows), x) {
		t.Fatal("report changed the candidate")
	}
	// Intervene only on the reserved rows. Demand a different decision
	// without changing a single coefficient in the proposal.
	for i := FitRows; i < len(rows); i++ {
		rows[i].Bit = 0
		if l.Model.Score(rows[i].Mass, rows[i].Action) > 0 {
			rows[i].Bit = 1
		}
	}
	y := Repair(l, rows)
	if y.Accepted || y.Before != 0 || !reflect.DeepEqual(x.Proposal, y.Proposal) || !reflect.DeepEqual(y.Model, l.Model) {
		t.Fatal("validation leaked into fitting")
	}
	clear(y.Model.Program)
	clear(x.Model.Program)
	if !reflect.DeepEqual(x.Proposal, y.Proposal) || l.Model.Program[0] != r.Test {
		t.Fatal("aliased checkpoints")
	}
}

func TestIndependentBatch(t *testing.T) {
	raw := []uint16{528}
	for range Standards {
		raw = append(raw, 12, 13, 14, 15, 1, 3, 1, 2, 2, 2, 1)
	}
	if _, err := StandardsFromTokens(raw); err != nil {
		t.Fatal(err)
	}
	for i, bad := range map[int]uint16{0: 512, 1: 7, 5: 8, 6: 4, 11: 3} {
		tkn := slices.Clone(raw)
		tkn[i] = bad
		if _, err := StandardsFromTokens(tkn); err == nil {
			t.Fatal("invalid batch", i)
		}
	}
	if _, err := StandardsFromTokens(raw[0 : len(raw)-11]); err == nil {
		t.Fatal("one missing row")
	}
}
