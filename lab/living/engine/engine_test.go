package engine

import (
	"encoding/binary"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

func TestCausalLearnReuseAndExpiry(t *testing.T) {
	v, err := NewVocab(Config{Slots: 4, Policy: Cog, Minimum: 1})
	if err != nil {
		t.Fatal(err)
	}
	phrase := []uint32{17, 45, 62}
	raw, _ := v.Encode(phrase)
	if !slices.Equal(raw, phrase) || v.Stats.Admitted != 0 {
		t.Fatal("learned during current encode")
	}
	v.Observe(raw, phrase)
	next, _ := v.Encode(phrase)
	if len(next) != 1 || next[0] < Million-4 {
		t.Fatal(next)
	}
	back, err := v.Expand(next)
	if err != nil || !slices.Equal(phrase, back) {
		t.Fatal("unknown mapping")
	}
	v.Observe(next, phrase)
	if v.Stats.Matched != 1 {
		t.Fatal("expected exactly one reused live ID")
	}
	for i := 0; i < 300000; i++ {
		a := []uint32{uint32(500 + i), uint32(1500 + i)}
		ids, _ := v.Encode(a)
		v.Observe(ids, a)
	}
	if v.Stats.Occupied != 4 || v.Stats.Admitted-v.Stats.Evicted != 4 || v.Stats.Updates != v.Stats.Evicted {
		t.Fatal("wrong counters")
	}
	if v.Predictions()[0] >= .5 {
		t.Fatal("forecast ignored failed reuse")
	}
	raw, _ = v.Encode(phrase)
	if !slices.Equal(raw, phrase) {
		t.Fatal("old phrase not retired")
	}
}

func TestWholeReplay(t *testing.T) {
	rng := rand.New(rand.NewPCG(1001, 30))
	for _, p := range []Policy{Frozen, Cog, LRU, Score, Selective, SelectiveBlind, FIFO} {
		for _, dynamic := range []bool{false, true} {
			n := 4096
			if p == Frozen {
				n = 0
			}
			cfg := Config{Slots: n, Policy: p, Minimum: 1, Dynamic: dynamic}
			s, err := New(cfg, 4)
			if err != nil {
				t.Fatal(err)
			}
			for j := 0; j < 21; j++ {
				in := make([]uint32, 50+rng.IntN(2300))
				for i := range in {
					in[i] = uint32(i % 18)
					if i%4 == 0 {
						in[i] = rng.Uint32N(400000)
					}
				}
				out, e := s.Step(in, []int{256, 512, 1024, 2048, 4096}, j == 20)
				if e != nil || !slices.Equal(in, out) {
					t.Fatal(j, e)
				}
				if s.Tx.stamp != s.Rx.stamp || s.Tx.Stats != s.Rx.Stats || s.Tx.Predictions() != s.Rx.Predictions() || !slices.Equal(s.Tx.table, s.Rx.table) {
					t.Fatal("diverged")
				}
			}
			m := s.Report()
			if m.MaxPayload > 4096 || m.Wire <= m.Payload || m.Payload != m.Inner+9*m.Packets+2*m.Fragments+32*m.Seals || m.Seals != (m.Packets+3)/4 {
				t.Fatal(m)
			}
			if _, e := s.Step([]uint32{7}, []int{90}, false); e == nil {
				t.Fatal("closed stream accepted")
			}
		}
	}
}
func TestPinsAndState(t *testing.T) {
	s, _ := New(Config{Slots: 64, Policy: Cog, Minimum: 1, Dynamic: true}, 4)
	b := make([]byte, header)
	b[0] = 0xA1
	b = append(b, s.profile[:]...)
	b = binary.BigEndian.AppendUint16(b, 5)
	b = append(b, 0x10, 1, 0, 0, 0)
	if _, last, e := s.receive(b); e != nil || !last {
		t.Fatal(e)
	}
	for _, idx := range []int{0, 1, 5, 9, 37, 42, 43} {
		test := slices.Clone(b)
		test[idx] ^= 0x80
		if _, _, e := s.receive(test); e == nil {
			t.Fatal("malformed data accepted", idx)
		}
	}
	for j := 0; j < len(b); j++ {
		if _, _, e := s.receive(b[:j]); e == nil {
			t.Fatal(j)
		}
	}
	if _, e := s.Rx.Expand([]uint32{999999}); e == nil {
		t.Fatal("uninitialized slot")
	}
	if _, e := s.Tx.Encode([]uint32{999999}); e == nil {
		t.Fatal("alias")
	}
	if _, e := s.Step([]uint32{1}, []int{41}, false); e == nil {
		t.Fatal("invalid budget")
	}
	if _, e := s.Step([]uint32{1}, []int{512}, true); e == nil {
		t.Fatal("failed session reused")
	}
}
func TestEntryMemory(t *testing.T) {
	t.Logf("One entry %d B, 65536 slots %d B per endpoint", reflect.TypeOf(Entry{}).Size(), 65536*reflect.TypeOf(Entry{}).Size())
}

func TestInvalidObservationIsAtomic(t *testing.T) {
	v, _ := NewVocab(Config{Slots: 4, Policy: Cog, Minimum: 1})
	for _, ids := range [][]uint32{{Million}, {Million - 1}, {11}} {
		if v.Observe(ids, []uint32{10}) == nil || v.Stats != (Counts{}) || v.clock != 0 {
			t.Fatal("invalid observation changed state")
		}
	}
}
