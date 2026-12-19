package metalearn_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/base/handoff"
	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

func TestLessonWire(t *testing.T) {
	source := m.Uniform()
	source[1] = [3]float64{0, 1, 0}
	source[2] = [3]float64{.0000001, .0000008, .9999991}
	want := m.Lesson{{.333334, .333333, .333333}, {0, 1, 0}, {0, .000001, .999999}}
	tokens, err := source.Tokens()
	if err != nil || len(tokens) != 20 || tokens[0] != 531 || tokens[1] != 1 ||
		!slices.Equal(tokens[8:14], []uint16{1, 1, 1000, 2, 1, 1}) {
		t.Fatalf("bad wire shape %v: %v", tokens, err)
	}
	packet, err := handoff.Seal(tokens)
	if err != nil {
		t.Fatal(err)
	}
	received, err := handoff.Open(packet)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Decode(received); err != nil || got != want || source.Quantized() != want {
		t.Fatalf("received %+v, want %+v: %v", got, want, err)
	}
}

func TestLessonPrecision(t *testing.T) {
	r := rand.New(rand.NewPCG(531, 1))
	for range 512 {
		l := m.Lesson{}
		for i := range l {
			a, b := r.Float64(), r.Float64()
			l[i] = [3]float64{min(a, b), math.Abs(a - b), 1 - max(a, b)}
		}
		tokens, err := l.Tokens()
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.Decode(tokens)
		if err != nil || got != l.Quantized() || got.Quantized() != got {
			t.Fatalf("non-idempotent quantization of %+v: %v", l, err)
		}
		for i, row := range got {
			for j, v := range row {
				if math.Abs(v-l[i][j]) > 1e-6 {
					t.Fatal("excessive quantization error", v, l[i][j])
				}
			}
		}
	}
}

func TestInvalidLesson(t *testing.T) {
	for _, bad := range [][3]float64{{}, {1.1}, {.49, .5}, {1, -1e-12}, {math.NaN()}, {math.Inf(1)}} {
		l := m.Uniform()
		l[2] = bad
		if got, err := l.Tokens(); err == nil || got != nil {
			t.Fatalf("accepted invalid row %v", bad)
		}
	}
	v, err := m.Uniform().Tokens()
	if err != nil {
		t.Fatal(err)
	}
	shift := slices.Clone(v)
	shift[3]--
	shift[9]++ // Same grand total, incorrect per-context mass.
	bad := [][]uint16{nil, v[:19], append(slices.Clone(v), 1), shift}
	for _, edit := range [][2]uint16{{0, 530}, {1, 2}, {2, 0}, {3, 0}, {8, 65535}, {19, 1002}} {
		alias := slices.Clone(v)
		alias[edit[0]] = edit[1]
		bad = append(bad, alias)
	}
	for _, raw := range bad {
		if got, err := m.Decode(raw); err == nil || got != (m.Lesson{}) {
			t.Fatal("accepted malformed Fari lesson", raw)
		}
	}
}
