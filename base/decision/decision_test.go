package decision

import (
	"bytes"
	"math"
	"os"
	"testing"

	"github.com/WillBeebe/fari/wire/compiler"
)

// Rebuild both routes with the module-pinned compiler. Byte equality checks
// the source SHA-256 in each header as well as the actual executable code.
func TestGenerated(t *testing.T) {
	for _, rule := range []struct{ name, function string }{
		{"prefer", "PreferRoute"},
		{"reverse", "ReverseRoute"},
	} {
		t.Run(rule.name, func(t *testing.T) {
			src, err := os.ReadFile(rule.name + ".fari")
			if err != nil {
				t.Fatal(err)
			}
			want, err := compiler.CompileGoLibrary(src, compiler.GoLibraryOptions{
				Package: "decision", Function: rule.function, Route: "/" + rule.name,
			})
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(rule.name + "_gen.go")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatal("compiled policy is stale, run go generate ./base/decision")
			}
		})
	}
}

func TestPrefer(t *testing.T) {
	// Include distinct payoffs that would tie if converted to float64.
	values := []uint64{0, 1, 2, 1_000_000, 1 << 53, 1<<53 + 1, math.MaxUint64}
	for _, a := range values {
		for _, b := range values {
			for _, ageA := range values {
				for _, ageB := range values {
					want := a > b || (a == b && ageA > ageB)
					if Prefer(a, b, ageA, ageB) != want {
						t.Fatalf("Prefer(%d, %d, %d, %d) want %v", a, b, ageA, ageB, want)
					}
				}
			}
		}
	}
}

func TestReverse(t *testing.T) {
	for p := uint64(0); p <= 1_000_000; p++ {
		if Reverse(p) != (p > 500_000) {
			t.Fatalf("wrong decision at %d millionths", p)
		}
	}
}
