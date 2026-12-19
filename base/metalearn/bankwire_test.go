package metalearn_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/base/handoff"
	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

func bankFixture() m.Bank {
	return m.Bank{
		Rules: [3]m.Lesson{
			{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}},
			m.Uniform(),
			{{.25, .25, .5}, {.6, .3, .1}, {.000001, 0, .999999}},
		},
		// All four remainders are exactly 1/2. The first two win.
		Weights: [4]float64{1. / 128, 1. / 128, 1. / 128, 125. / 128},
	}
}

func TestBankWire(t *testing.T) {
	b := bankFixture()
	want := b
	for i := range want.Rules[1] {
		want.Rules[1][i] = [3]float64{.333334, .333333, .333333}
	}
	want.Weights = [4]float64{.007813, .007813, .007812, .976562}
	tokens, err := b.Tokens()
	if err != nil || len(tokens) != 64 || tokens[0] != 532 || tokens[1] != 1 {
		t.Fatalf("wire shape %v: %v", tokens, err)
	}
	// Check order and both limbs independently of DecodeBank.
	ppm := []int{
		1000000, 0, 0, 0, 1000000, 0, 0, 0, 1000000,
		333334, 333333, 333333, 333334, 333333, 333333, 333334, 333333, 333333,
		250000, 250000, 500000, 600000, 300000, 100000, 1, 0, 999999,
		7813, 7813, 7812, 976562,
	}
	for i, n := range ppm {
		a, b := tokens[2+2*i], tokens[3+2*i]
		if a == 0 || b == 0 || b > 1001 || (int(a)-1)*1001+int(b)-1 != n {
			t.Fatalf("weight %d: limbs (%d, %d), want %d ppm", i, a, b, n)
		}
	}
	envelope, err := handoff.Seal(tokens)
	if err != nil {
		t.Fatal(err)
	}
	received, err := handoff.Open(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.DecodeBank(received); err != nil || got != want || b.Quantized() != want {
		t.Fatalf("received %+v, want %+v: %v", got, want, err)
	}
}

func TestBankPrecision(t *testing.T) {
	b := bankFixture()
	r := rand.New(rand.NewPCG(532, 1))
	for range 256 {
		cuts := []float64{0, r.Float64(), r.Float64(), r.Float64(), 1}
		slices.Sort(cuts)
		for i := range b.Weights {
			b.Weights[i] = cuts[i+1] - cuts[i]
		}
		tokens, err := b.Tokens()
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.DecodeBank(tokens)
		if err != nil || got != b.Quantized() || got.Quantized() != got {
			t.Fatalf("non-idempotent quantization of %v: %v", b.Weights, err)
		}
		total := 0
		for i, x := range got.Weights {
			if math.Abs(x-b.Weights[i]) > 1e-6 {
				t.Fatal("excessive rounding error")
			}
			total += int(math.Round(x * 1e6))
		}
		if total != 1_000_000 {
			t.Fatal("incorrect mixture mass", total)
		}
	}
}

func TestInvalidBank(t *testing.T) {
	for _, w := range [][4]float64{{}, {1.1}, {0, .4, .5, 0}, {1, 0, 0, -1e-12}, {math.NaN()}, {math.Inf(1)}} {
		b := bankFixture()
		b.Weights = w
		if got, err := b.Tokens(); err == nil || got != nil {
			t.Fatal("accepted invalid mixture", w)
		}
	}
	b := bankFixture()
	b.Rules[2][2][2] = math.Inf(-1)
	if got, err := b.Tokens(); err == nil || got != nil {
		t.Fatal("accepted invalid last rule")
	}

	v, err := bankFixture().Tokens()
	if err != nil {
		t.Fatal(err)
	}
	reject := func(tokens []uint16) {
		t.Helper()
		if got, err := m.DecodeBank(tokens); err == nil || got != (m.Bank{}) {
			t.Fatal("accepted malformed bank", tokens)
		}
	}
	reject(nil)
	reject(v[:63])
	reject(append(slices.Clone(v), 1))
	for i := range v {
		for _, x := range []uint16{0, v[i] + 1, 65535} {
			bad := slices.Clone(v)
			bad[i] = x
			reject(bad)
		}
	}
	alias := slices.Clone(v)
	alias[56]--
	alias[57] += 1001 // same mass, noncanonical low limb
	reject(alias)
	shift := slices.Clone(v)
	shift[3]--
	shift[63]++ // same grand total, mass moved from rule to mixture
	reject(shift)
}
