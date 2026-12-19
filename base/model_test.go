package base_test

import (
	"math"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/curiosity"
)

func TestFit(t *testing.T) {
	// Exact three-bit distribution for a symmetric source. The 128 triples
	// have 72/128 equal adjacent pairs at each lag-one position and 68/128
	// equal endpoints. The correlations are 1/8 and 1/16 respectively.
	counts := memoria.Counts{0: 21, 1: 15, 3: 13, 4: 15, 9: 15, 10: 13, 12: 15, 13: 21}
	want := base.Model{Contrast: .5, Persistence: .5}
	for _, scale := range []int{1, 21} {
		c := counts
		for i := range c {
			c[i] *= scale
		}
		if got := base.Fit(c); got != want {
			t.Errorf("scale %d: got %+v, want %+v", scale, got, want)
		}
	}
	for label, c := range map[string]memoria.Counts{
		"empty":        {},
		"alternating":  {3: 42, 10: 42},
		"negative far": {0: 28, 1: 56},
	} {
		if got := base.Fit(c); got != (base.Model{}) {
			t.Errorf("%s should abstain, got %+v", label, got)
		}
	}
	if got := base.Fit(memoria.Counts{0: 84}); got != (base.Model{Contrast: .999, Persistence: 1}) {
		t.Fatalf("consistent source did not retain residual uncertainty: %+v", got)
	}
}

func TestModelWire(t *testing.T) {
	m := base.Model{Contrast: .999, Persistence: 1}
	want := []uint16{529, 1, 4, 999, 3, 1000, 2}
	if !slices.Equal(m.Tokens(), want) {
		t.Fatalf("unexpected token convention %v", m.Tokens())
	}
	for _, model := range []base.Model{{}, m, {Contrast: .001, Persistence: .001001}, {Contrast: .742069, Persistence: .007}} {
		tokens := model.Tokens()
		got, err := base.Decode(tokens)
		if err != nil || got != model {
			t.Errorf("round trip %v: %+v, %v", tokens, got, err)
		}
	}
	bad := [][]uint16{nil, want[:6], append(slices.Clone(want), 1)}
	for i, token := range []uint16{530, 2, 1, 0, 1002, 65535, 0} {
		bad = append(bad, slices.Clone(want))
		bad[len(bad)-1][i] = token
	}
	for _, tokens := range append(bad,
		[]uint16{529, 1, 4, 999, 4, 1000, 2}, // contrast exceeds .999
		[]uint16{529, 1, 4, 999, 3, 1000, 3}, // persistence exceeds 1
	) {
		if _, err := base.Decode(tokens); err == nil {
			t.Errorf("accepted incompatible lesson %v", tokens)
		}
	}
}

func observe(t *testing.T, mind *base.Mind, id string, turn int, hit bool) {
	t.Helper()
	if err := mind.Observe(id, turn, hit); err != nil {
		t.Fatal(err)
	}
}

func TestElapsedTurns(t *testing.T) {
	// A four-turn correlation of 1/16 halves the state signal each turn.
	model := base.Model{Contrast: .75, Persistence: .0625}
	mind := model.New()
	observe(t, mind, "teacher", 10, true)
	observe(t, mind, "other", 10, false)
	for _, test := range []struct {
		turn int
		want float64
	}{{11, .640625}, {14, .517578}, {18, .501099}} {
		p, q := mind.Forecast("teacher", test.turn), mind.Forecast("other", test.turn)
		if p != test.want || math.Abs(p+q-1) > 1e-12 {
			t.Errorf("turn %d: forecasts %v, %v, want %v and its complement", test.turn, p, q, test.want)
		}
	}
	// Forecasting hypothetical gaps must not update the clock or posterior.
	direct := model.New()
	observe(t, direct, "teacher", 10, true)
	observe(t, direct, "teacher", 18, false)
	observe(t, mind, "teacher", 18, false)
	if got := mind.Forecast("teacher", 19); got != direct.Forecast("teacher", 19) || got >= .5 {
		t.Errorf("missing turns acted as observations or suppressed a real update: %g", got)
	}
	if model.New().Forecast("teacher", 19) != .5 || mind.Forecast("unseen", 19) != .5 {
		t.Fatal("source history leaked between minds or sources")
	}
}

func TestChronologyAndLongHistory(t *testing.T) {
	m := (base.Model{Contrast: .999, Persistence: 1}).New()
	for turn := 1; turn <= 64; turn++ {
		observe(t, m, "same", turn, true)
		p := m.Forecast("same", turn+1)
		if math.IsNaN(p) || p < .99 || p >= 1 {
			t.Fatalf("turn %d: unexpected probability %g", turn, p)
		}
	}
	before := m.Forecast("same", 65)
	for _, turn := range []int{-1, 0, 19, 64} {
		if err := m.Observe("same", turn, false); err == nil {
			t.Errorf("accepted turn %d", turn)
		}
	}
	if m.Observe("", 65, true) == nil || m.Forecast("same", 65) != before {
		t.Fatal("invalid observation was accepted or changed the posterior")
	}
}

func TestMicrobitTie(t *testing.T) {
	if base.Prefer(.5000004, .5, 1, 2) || !base.Prefer(.5000006, .5, 1, 2) {
		t.Fatal("a fractional microbit should break the age tie only when rounded up")
	}
}

func TestAsk(t *testing.T) {
	m := (base.Model{Contrast: .8, Persistence: 1}).New()
	pair := []string{"Pat", "Lee"}
	if got := m.Ask([]curiosity.Option{{Names: pair}, {Role: "friend", Names: pair[:1]}}, 1); got != -1 {
		t.Fatalf("selected unusable option %d", got)
	}
	options := []curiosity.Option{
		{Role: "family", Names: pair},
		{Role: "work", Names: pair},
	}
	if m.Ask(options, 1) != 0 {
		t.Fatal("exact tie did not preserve the first role")
	}
	observe(t, m, "work", 1, true)
	observe(t, m, "family", 2, true)
	if m.Ask(options, 3) != 1 {
		t.Fatal("equal payoffs should favor the less recently asked role")
	}
	observe(t, m, "family", 3, false)
	if m.Ask(options, 4) != 1 {
		t.Fatal("equal candidate counts should favor the more useful source")
	}
	options[0].Names = []string{"A", "B", "C", "D"}
	if m.Ask(options, 4) != 0 {
		t.Fatal("expected one bit of utility from family vs .82 bits from work")
	}
}

func TestChecks(t *testing.T) {
	m := (base.Model{Contrast: .75, Persistence: .8}).New()
	ids := []string{"A", "B", "C", "D", "E", "F", "G", "H"}
	observe(t, m, "A", 1, true)
	observe(t, m, "C", 1, false)
	if got := m.Checks(ids, 2, 2); !slices.Equal(got, []int{1, 3}) {
		t.Fatalf("expected the two most uncertain teachers, got %v", got)
	}
	for turn := 3; turn <= 64; turn++ {
		picks := m.Checks(ids, turn, 2)
		if len(picks) != 2 || picks[0] == picks[1] || turn%2 == 1 && picks[0] != turn/2%len(ids) {
			t.Fatalf("turn %d: wrong budget, duplicate or missed rotation %v", turn, picks)
		}
		for _, j := range picks {
			observe(t, m, ids[j], turn, true)
		}
	}
	for _, x := range []struct {
		ids          []string
		turn, budget int
	}{
		{ids, 0, 2}, {ids, 65, 0}, {ids, 65, 9}, {nil, 65, 1},
		{[]string{"", "A"}, 65, 2}, {[]string{"A", "A"}, 65, 2},
	} {
		if got := m.Checks(x.ids, x.turn, x.budget); got != nil {
			t.Errorf("accepted invalid request %+v: %v", x, got)
		}
	}
}

func TestFixedStateLongReversal(t *testing.T) {
	for _, a := range []float64{.566947, .69481, .999} {
		m := (base.Model{Contrast: a, Persistence: 1}).New()
		for i := range 80 {
			observe(t, m, "a", i+1, i < 40)
		}
		if m.Forecast("a", 81) != .5 {
			t.Fatal("equal evidence after a long streak must restore equal odds")
		}
	}
}

func TestAdaptiveReliance(t *testing.T) {
	model := base.Model{Contrast: .89, Persistence: .97}
	trust, doubt := model.Adapt(), model.Adapt()
	for i := range 48 {
		observe(t, trust, "role", i+1, i%12 < 6)
		observe(t, doubt, "role", i+1, i%2 == 0)
	}
	if trust.Reliance() <= doubt.Reliance() || doubt.Reliance() >= .1 {
		t.Fatal("failed to discount transferred prior", trust.Reliance(), doubt.Reliance())
	}
	v := trust.Reliance()
	if trust.Observe("other", 48, true) == nil || trust.Reliance() != v {
		t.Fatal("updated twice on same turn")
	}
	if model.Adapt().Reliance() != 1./3 {
		t.Fatal("session leaked into next witness")
	}
}
