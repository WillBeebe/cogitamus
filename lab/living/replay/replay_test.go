package replay

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/lab/living/fixture"
)

func TestSummaryAccounting(t *testing.T) {
	var a accumulator
	for j := 100; j >= 1; j-- {
		a.add(sample{ids: 8, payload: 10, packet: 20, seal: 5, elapsed: time.Duration(j) * time.Millisecond, phrases: j%2 == 0})
	}
	got := a.summary()
	want := Summary{Windows: 100, IDs: 800, PhraseWindows: 50, PayloadBytes: 1000, PacketBytes: 2000, SealBytes: 500, SignedBytes: 2500, Seals: 100, P50MS: 50, P95MS: 95, P99MS: 99, MaxMS: 100, Misses: 89}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestRotationAndEndpointAgreement(t *testing.T) {
	windows, err := fixture.Load(nil, 0, 22, 1517)
	if err != nil {
		t.Fatal(err)
	}
	original := make([][]uint32, len(windows))
	total := 0
	for i, w := range windows {
		original[i] = slices.Clone(w.IDs)
		total += len(w.IDs)
	}
	for i := range profileNames {
		r, err := Run(uint8(i), windows)
		if err != nil {
			t.Fatal(i, err)
		}
		if _, err := json.Marshal(r); err != nil {
			t.Fatal(err)
		}
		s := r.Overall
		if s.Windows != 66 || s.IDs != total || s.Seals != 2 || s.SealBytes <= 0 || s.PayloadBytes >= s.PacketBytes || s.PacketBytes+s.SealBytes != s.SignedBytes || len(r.Occupancy) != 10 || len(r.ByKind) != 3 {
			t.Fatal(i, s)
		}
		if i < 2 && s.PhraseWindows != 0 {
			t.Fatal(i, s)
		}
		for j, point := range r.Occupancy {
			if point.Percent != 10*(j+1) || point.Windows != (66*(j+1)+9)/10 {
				t.Fatal(point)
			}
		}
		var sum Summary
		for k, v := range r.ByKind {
			if v.Windows != 22 || v.SignedBytes != v.PacketBytes+v.SealBytes || v.P50MS > v.P95MS || v.P95MS > v.P99MS || v.P99MS > v.MaxMS {
				t.Fatal(k, v)
			}
			sum.Seals += v.Seals
			sum.Misses += v.Misses
			sum.SignedBytes += v.SignedBytes
			sum.PayloadBytes += v.PayloadBytes
			sum.PhraseWindows += v.PhraseWindows
		}
		if sum.Seals != s.Seals || sum.Misses != s.Misses || sum.SignedBytes != s.SignedBytes || sum.PayloadBytes != s.PayloadBytes || sum.PhraseWindows != s.PhraseWindows {
			t.Fatal(i, sum, s)
		}
		for j, w := range windows {
			if !slices.Equal(w.IDs, original[j]) {
				t.Fatal("mutated input", i, j)
			}
		}
	}
}

func TestRejectInvalid(t *testing.T) {
	if _, err := Run(0, nil); err == nil {
		t.Fatal("empty stream accepted")
	}
	windows, err := fixture.Load(nil, 0, 1, 17)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(7, windows); err == nil {
		t.Fatal("unknown profile accepted")
	}
	windows[0].Kind = "invalid"
	if _, err := Run(0, windows); err == nil {
		t.Fatal("unknown observation accepted")
	}
}

func TestMaxMediaWordCountAndEscapes(t *testing.T) {
	ids := make([]uint32, 1152)
	for i := range ids {
		ids[i] = []uint32{0, 799998, 799999, 800000, 999999, 765, 800001, 777}[i%8]
	}
	windows := []fixture.Window{{Kind: "video", IDs: ids}, {Kind: "video", IDs: ids}}
	fixed, err := Run(0, windows)
	if err != nil {
		t.Fatal(err)
	}
	// The 144 words use two fixed blocks. Per window there are ten
	// header bytes, two lengths, two counts and 144 words of twenty bytes.
	if fixed.Overall.PayloadBytes != 2*(10+4+4+144*20) {
		t.Fatal(fixed.Overall)
	}
	packed, err := Run(1, windows)
	if err != nil {
		t.Fatal(err)
	}
	live, err := Run(4, windows)
	if err != nil {
		t.Fatal(err)
	}
	if live.Overall.PayloadBytes > packed.Overall.PayloadBytes || live.Overall.PhraseWindows != 1 {
		t.Fatal("expected exact repeated media observation to reuse phrases", packed.Overall, live.Overall)
	}
}
