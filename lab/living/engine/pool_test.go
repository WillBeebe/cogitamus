package engine

import (
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/living/poolwire"
)

func TestPoolDomainIsolationAndEscape(t *testing.T) {
	p, err := NewPool(PoolShared)
	if err != nil {
		t.Fatal(err)
	}
	ref := []uint32{0, 799998, 799999, 800000, 850000, 999999, 65536, 15}
	a, err := p.Offer("video", ref)
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Offer("video", ref)
	if err != nil || !slices.Equal(a, b) || p.seq != 0 {
		t.Fatal("offer mutated state")
	}
	if _, _, err = p.Accept(a); err != nil {
		t.Fatal(err)
	}
	ids := p.compress(5, ref)
	if len(ids) != 1 || ids[0] <= escape {
		t.Fatal(ids)
	}
	escaped := []uint32{escape, 0, escape, 1, escape, 200000, 10, 11, 12, 13, 14}
	out, _, err := p.expand(5, escaped)
	if err != nil || !slices.Equal(out, []uint32{799999, 800000, 999999, 10, 11, 12, 13, 14}) {
		t.Fatal(out, err)
	}
	before, tag := p.Stats(), p.Tag()
	if _, _, err = p.Accept(b); err == nil {
		t.Fatal("accepted stale frame")
	}
	for _, bad := range [][]uint32{ids, {escape}, {escape, 200001}, {0}} {
		pkt, err := poolwire.Pack(poolwire.Header{Domain: 0, Profile: PoolShared, Sequence: 1, State: p.Tag(), Phrases: true}, bad)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = p.Accept(pkt); err == nil {
			t.Fatal("accepted foreign, malformed or partial phrase")
		}
	}
	if !maps.Equal(before, p.Stats()) || tag != p.Tag() || p.seq != 1 {
		t.Fatal("invalid input mutated state")
	}
	if _, err := p.Offer("other", ref); err == nil {
		t.Fatal("unknown domain")
	}
	if _, err := NewPool(7); err == nil {
		t.Fatal("unknown profile")
	}
}

func TestPoolCapacityAndExactness(t *testing.T) {
	for _, profile := range []uint8{PoolEqual, PoolShared, PoolSharedGated, PoolEqualGated, PoolBlind} {
		rng := rand.New(rand.NewPCG(913, 444))
		p, err := NewPool(profile)
		if err != nil {
			t.Fatal(err)
		}
		for n := 0; n < 13; n++ {
			ids := make([]uint32, 1152)
			for j := range ids {
				ids[j] = rng.Uint32N(Million)
			}
			kind := "video"
			if n > 10 {
				kind = "still"
			}
			payload, err := p.Offer(kind, ids)
			if err != nil {
				t.Fatal(err)
			}
			name, got, err := p.Accept(payload)
			if err != nil || name != kind || !slices.Equal(ids, got) {
				t.Fatal(n, profile, err)
			}
		}
		total := 0
		for _, st := range p.Stats() {
			if st.Occupied != st.Admitted-st.Evicted || st.Occupied < 0 || st.Peak < st.Occupied {
				t.Fatal(st)
			}
			if profile != PoolBlind && st.Updates != st.Evicted {
				t.Fatal("lost feedback")
			}
			if (profile == PoolEqual || profile == PoolEqualGated) && st.Peak > PoolSlots/8 {
				t.Fatal("exceeded quota")
			}
			total += st.Occupied
		}
		if total > PoolSlots || total == 0 {
			t.Fatal(total)
		}
		if profile == PoolShared && p.Stats()["video"].Peak <= PoolSlots/8 {
			t.Fatal("could not borrow")
		}
	}
}
