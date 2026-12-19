package forgetting

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
)

func TestFrozenPredictions(t *testing.T) {
	raw, err := os.ReadFile("../talk/forgetting-dynamics.json")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != "3efbdcd536ca6a02351509d7a71bbd01c8241f1f3dd8d9abad187e81f5fa8867" {
		t.Fatal("changed study export")
	}
	var report struct{ Models struct{ Learned Dynamics } }
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Models.Learned != Frozen() {
		t.Fatal("frozen parameters differ from the recorded fit")
	}
	h := sha256.New()
	// Shared with the independent Nectere port. Enumerate all 131,071
	// possible prefixes, oldest observation in the least significant bit.
	for n := 0; n <= len(Tape{}); n++ {
		tape := make([]bool, n)
		for mask := 0; mask < 1<<n; mask++ {
			for i := range tape {
				tape[i] = mask&(1<<i) != 0
			}
			f := Predict(tape)
			if f.Checks != n || f.Check != (f.RiskPPM > 500000) || f.RiskBPS != (f.RiskPPM+50)/100 {
				t.Fatalf("wrong decision for %v: %+v", tape, f)
			}
			h.Write(binary.LittleEndian.AppendUint32(nil, uint32(f.RiskPPM)))
		}
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != "f4de26a80a375e8213a01ff0926b03850160e6022e273443aefb75976681ceeb" {
		t.Fatal("disagreement forecasts changed")
	}
}

func TestSlidingWindow(t *testing.T) {
	cold := Predict(nil)
	if cold.Check || cold.Checks != 0 || cold.FourBPS != 3333 || cold.AdaptiveBPS != 3333 {
		t.Fatal(cold)
	}
	var tape Tape
	for i := len(tape) / 2; i < len(tape); i++ {
		tape[i] = true
	}
	saved := tape
	if f := Predict(tape[:]); !f.Check || f.FourBPS != 7143 || tape != saved || f != Predict(append([]bool{true, true}, tape[:]...)) {
		t.Fatal(f)
	}
	slices.Reverse(tape[:])
	if f := Predict(tape[:]); f.Check || f.FourBPS != 1429 {
		t.Fatal(f)
	}
}
