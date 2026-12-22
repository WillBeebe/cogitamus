package vinyl

import (
	"math"
	"slices"
	"testing"
)

func testWave() []float64 {
	s := make([]float64, Block)
	for i := range s {
		s[i] = []float64{1, 1, -1, -1}[i%4]
	}
	return s
}

func TestVerifierCausality(t *testing.T) {
	var v Verifier
	s := testWave()
	reject := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("accepted invalid event")
		}
	}
	rejectCheck := func(_ Check, err error) {
		t.Helper()
		reject(err)
	}
	rejectCheck(v.Reveal(0, 1, s))
	reject(v.Commit(1, 0, 1, s, true))
	reject(v.Commit(0, 1, 1, s, true))
	reject(v.Commit(0, 2, 1, s, true))
	forecast := slices.Clone(s)
	if err := v.Commit(0, .1, 1, forecast, true); err != nil {
		t.Fatal(err)
	}
	clear(forecast)
	reject(v.Commit(0, .2, 1, forecast, true))
	reject(v.Commit(1, 0, 2, s, true))
	reject(v.Commit(1, .2, 1, s, true))
	if err := v.Commit(1, .2, 2, s, true); err != nil {
		t.Fatal(err)
	}
	rejectCheck(v.Reveal(1, 2, s))
	rejectCheck(v.Reveal(0, math.Nextafter(1, 0), s))
	if got := v.Summary(); got != (Scores{}) {
		t.Fatal("scored unrevealed audio", got)
	}
	c, err := v.Reveal(0, 2.1, s)
	if err != nil || !c.Valid || c.LeadMS != 900 || c.Corr < .999999 {
		t.Fatal(c, err)
	}
	rejectCheck(v.Reveal(0, 2.1, s))
	rejectCheck(v.Reveal(1, 2, s))
	reject(v.Commit(2, 2, 3, s, true))
	if _, err := v.Reveal(1, 2.1, s); err != nil {
		t.Fatal(err)
	}
}

func TestVerifierRejectsMalformedInput(t *testing.T) {
	var v Verifier
	s := testWave()
	for _, x := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1} {
		if v.Commit(0, x, 1, s, true) == nil || v.Commit(0, 0, x, s, true) == nil {
			t.Fatal("invalid clock", x)
		}
	}
	bad := [][]float64{nil, s[:Block-1], make([]float64, Block+1)}
	for _, x := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64} {
		b := slices.Clone(s)
		b[Block-1] = x
		bad = append(bad, b)
	}
	for _, b := range bad {
		if v.Commit(0, 0, 1, b, true) == nil || len(b) > 0 && v.Commit(0, 0, 1, b, false) == nil {
			t.Fatal("invalid prediction")
		}
	}
	if err := v.Commit(0, 0, 1, nil, false); err != nil {
		t.Fatal(err)
	}
	for _, x := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := v.Reveal(0, x, s); err == nil {
			t.Fatal("invalid reveal time", x)
		}
	}
	for _, b := range bad {
		if _, err := v.Reveal(0, 1, b); err == nil {
			t.Fatal("invalid reference")
		}
	}
	if _, err := v.Reveal(0, 1, s); err != nil {
		t.Fatal(err)
	}
	if got := v.Summary(); got.Corr != 0 || got.SNR != -120 || got.Valid != 0 || got.Blocks != 1 {
		t.Fatal(got)
	}
}

func TestVerifierScoresUnshiftedWaveform(t *testing.T) {
	var v Verifier
	s := testWave()
	for i := range 2 {
		if err := v.Commit(i, float64(i)/2, 1+.25*float64(i), s, i == 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := v.Reveal(0, 1, s); err != nil {
		t.Fatal(err)
	}
	c, err := v.Reveal(1, 1.25, s)
	if err != nil || c.Valid || c.Corr != 0 {
		t.Fatal(c, err)
	}
	// The second forecast supplied perfect samples but marked itself invalid.
	// Masking it leaves half the energy and gives 0 dB over both blocks.
	got := v.Summary()
	if got.Blocks != 2 || got.Valid != 1 || got.MinLeadMS != 750 ||
		math.Abs(got.Corr-math.Sqrt(.5)) > 1e-12 || math.Abs(got.SNR) > 1e-10 {
		t.Fatal(got)
	}
	// A quarter-period shift is orthogonal. A half-period shift flips
	// polarity, which SI-SNR alone cannot distinguish from a perfect match.
	for shift, want := range []struct{ corr, snr float64 }{{1, 120}, {0, -120}, {-1, 120}} {
		var u Verifier
		b := slices.Clone(s)
		for i := range b {
			b[i] = 3 + .25*s[(i+shift)%Block]
		}
		if err := u.Commit(0, 0, 1, b, true); err != nil {
			t.Fatal(err)
		}
		check, err := u.Reveal(0, 1, s)
		m := u.Summary()
		if err != nil || math.Abs(check.Corr-want.corr) > 1e-12 || math.Abs(m.Corr-want.corr) > 1e-12 ||
			m.SNR != want.snr {
			t.Fatal(shift, check, m, err)
		}
	}
}

func TestVerifierBoundedQueue(t *testing.T) {
	var v Verifier
	s := testWave()
	n := len(v.queue)
	for i := range n {
		if err := v.Commit(i, 0, float64(i+1), s, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.Commit(n, 0, float64(n+1), nil, false); err == nil {
		t.Fatal("queue overrun")
	}
	for i := range n + 1 {
		c, err := v.Reveal(i, float64(i+1), s)
		if err != nil || c.Valid != (i < n) || i < n && c.Corr < .999999 || i == n && c.Corr != 0 {
			t.Fatal(i, c, err)
		}
		if i == 0 {
			if err := v.Commit(n, 1, float64(n+1), nil, false); err != nil {
				t.Fatal(err)
			}
		}
	}
}
