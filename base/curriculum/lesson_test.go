package curriculum_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	c "github.com/WillBeebe/cogitamus/base/curriculum"
	"github.com/WillBeebe/cogitamus/base/handoff"
)

func TestApportion(t *testing.T) {
	p := c.Uniform()
	q := p.Quantized()
	for i := range p {
		want := .041667
		if i >= 16 {
			want = .041666
		}
		if p[i] != 1.0/24 || q[i] != want {
			t.Fatalf("direction %d: uniform %g, apportioned %g", i, p[i], q[i])
		}
	}
	// Two remaining units go to the .8 remainder and then the first .6.
	p = c.Prior{.0000006, .0000006, .0000008, .999998}
	if got := p.Quantized(); got != (c.Prior{.000001, 0, .000001, .999998}) {
		t.Fatalf("wrong remainder order %v", got)
	}
	if got := (c.Prior{.5, .500000005}).Quantized(); got != (c.Prior{.5, .5}) {
		t.Fatalf("failed to normalize small drift: %v", got)
	}
}

func TestSignedPrior(t *testing.T) {
	p := c.Prior{0: 1}
	tokens, err := p.Tokens()
	if err != nil || len(tokens) != 50 || !slices.Equal(tokens[:6], []uint16{530, 1, 1000, 2, 1, 1}) {
		t.Fatalf("wrong lesson %v: %v", tokens, err)
	}
	envelope, err := handoff.Seal(tokens)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := handoff.Open(envelope)
	if err != nil || !slices.Equal(raw, tokens) {
		t.Fatal("signed lesson changed", err)
	}
	if got, err := c.Decode(raw); err != nil || got != p {
		t.Fatalf("decoded %v: %v", got, err)
	}
}

func TestQuantizedParity(t *testing.T) {
	rng := rand.New(rand.NewPCG(530, 1))
	for range 512 {
		var p c.Prior
		sum := 0.
		for i := range p {
			p[i] = rng.Float64()
			sum += p[i]
		}
		for i := range p {
			p[i] /= sum
		}
		tokens, err := p.Tokens()
		if err != nil {
			t.Fatal(err)
		}
		q, err := c.Decode(tokens)
		if err != nil || q != p.Quantized() || q.Quantized() != q {
			t.Fatalf("transfer mismatch %v: %v", q, err)
		}
		again, err := q.Tokens()
		if err != nil || !slices.Equal(again, tokens) {
			t.Fatal("re-encoding changed a lesson", err)
		}
		for i := range q {
			if math.Abs(p[i]-q[i]) > .000001 {
				t.Fatalf("excess error at %d", i)
			}
		}
	}
}

func TestRejectInvalidPrior(t *testing.T) {
	for _, p := range []c.Prior{{}, {.99999}, {.5, .500001}, {1, -1e-12}, {math.NaN()}, {math.Inf(1)}} {
		if tokens, err := p.Tokens(); err == nil || tokens != nil {
			t.Fatalf("accepted invalid prior %v", p)
		}
	}
	valid, err := (c.Prior{1}).Tokens()
	if err != nil {
		t.Fatal(err)
	}
	bad := [][]uint16{nil, valid[:49], append(slices.Clone(valid), 1)}
	for _, edit := range [][2]uint16{
		{0, 529}, {1, 2}, {2, 0}, {3, 0}, {2, 65535}, {3, 1}, {5, 2},
	} {
		v := slices.Clone(valid)
		v[edit[0]] = edit[1]
		bad = append(bad, v)
	}
	// Same numeric count in noncanonical limbs.
	alias := slices.Clone(valid)
	alias[2]--
	alias[3] += 1001
	for _, v := range append(bad, alias) {
		if p, err := c.Decode(v); err == nil || p != (c.Prior{}) {
			t.Fatalf("accepted malformed symbols %v", v)
		}
	}
}
