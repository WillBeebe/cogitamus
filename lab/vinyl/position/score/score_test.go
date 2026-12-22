package score

import (
	"encoding/json"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/base/memoria"
)

func TestFullPerformance(t *testing.T) {
	got, err := Load("memoria")
	if err != nil {
		t.Fatal(err)
	}
	want := Original()
	if len(got) != 12*16000 || len(got) != len(want) {
		t.Fatal("wrong performance length", len(got), len(want))
	}
	for i, x := range got {
		if !(math.Abs(x) < 1) || math.Float64bits(x) != math.Float64bits(want[i]) {
			t.Fatalf("sample %d: recalled %g, original %g", i, x, want[i])
		}
	}
	for i := range Slots {
		a := got[i*Step : (i+1)*Step]
		if a[0] != 0 || a[Step-1] != 0 || slices.Max(a) < .2 {
			t.Fatalf("silent or untapered beat %d", i)
		}
		for j := i + 1; j < Slots; j++ {
			identical := slices.Equal(a, got[j*Step:(j+1)*Step])
			if identical != (i >= 2 && i < 5 && j == i+12) {
				t.Fatalf("beats %d and %d: identical = %v", i, j, identical)
			}
		}
	}
	if out, err := Load(t.TempDir()); err == nil || out != nil {
		t.Fatal("played without a room")
	}
}

func TestAllEventValues(t *testing.T) {
	for n := range 4096 {
		e := event{n & 7, (n >> 3) & 7, (n >> 6) & 7, n >> 9}
		c, err := memoria.Events(measure(e))
		if err != nil {
			t.Fatal(err)
		}
		got, err := decode(c)
		if err != nil || got != e {
			t.Fatalf("decoded %v as %v: %v", e, got, err)
		}
	}
	// A packet may total twelve while splitting one field across both
	// addresses. No single performance event can produce such a packet.
	bad := memoria.Counts{0: 2, 3: 1, 6: 3, 12: 3, 18: 3}
	if _, err := decode(bad); err == nil {
		t.Fatal("accepted ambiguous event")
	}
}

func TestRepublish(t *testing.T) {
	cli := os.Getenv("MEMORIA")
	if cli == "" {
		t.Skip("set MEMORIA to the native publisher")
	}
	pool := t.TempDir()
	got, err := Publish(cli, pool)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	if err := json.Unmarshal(pinsJSON, &want); err != nil || !slices.Equal(got, want) {
		t.Fatal("fresh snapshots differ", err)
	}
	out, err := Load(pool)
	if err != nil || !slices.Equal(out, Original()) {
		t.Fatal("failed to replay fresh snapshots", err)
	}
}
