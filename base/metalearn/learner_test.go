package metalearn_test

import (
	"math"
	"testing"

	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

// Joint posterior from all 3 favorites × 3 active inputs × 2 polarities.
// Use the individual observation likelihoods directly, without the learner's
// collapsed agreement likelihoods. A negative probe stops at the reference.
type posterior struct {
	mass                          float64
	favorite, active, coefficient [3]float64
}

func enumerate(row [3]float64, reference, probe, bit int) (out posterior) {
	likelihood := func(sign, y int) float64 {
		if (sign > 0) == (y == 1) {
			return .9
		}
		return .1
	}
	for favorite, weight := range row {
		for input := range 3 {
			activation := .1
			if favorite == input {
				activation = .8
			}
			for _, sign := range []int{-1, 1} {
				mass := weight * activation * .5 * likelihood(sign, reference)
				if probe >= 0 {
					atProbe := sign
					if input == probe {
						atProbe = -sign
					}
					mass *= likelihood(atProbe, bit)
				}
				out.mass += mass
				out.favorite[favorite] += mass
				out.active[input] += mass
				out.coefficient[input] += mass * (.9 - .5) * float64(sign)
			}
		}
	}
	for i := range 3 {
		out.favorite[i] /= out.mass
		out.active[i] /= out.mass
		out.coefficient[i] /= out.mass
	}
	return out
}

func entropy(p [3]float64) float64 {
	h := 0.
	for _, v := range p {
		if v > 0 {
			h -= v * math.Log2(v)
		}
	}
	return h
}

func TestInferenceByEnumeration(t *testing.T) {
	check := func(name string, got, want [3]float64) {
		t.Helper()
		for i, value := range got {
			if !(math.Abs(value-want[i]) < 1e-12) {
				t.Fatalf("%s: got %v, want %v", name, got, want)
			}
		}
	}
	for _, lesson := range []m.Lesson{
		m.Uniform(),
		{{1, 0, 0}, {0, .8, .2}, {.075, .225, .7}},
		{{.23, .42, .35}, {.35, .23, .42}, {.42, .35, .23}},
	} {
		for context, row := range lesson {
			for ref := range 2 {
				first := enumerate(row, ref, -1, 0)
				check("prior over active input", lesson.Trust(context), first.active)
				check("reference coefficients", lesson.First(context, ref), first.coefficient)
				probe, p := lesson.Plan(context, ref)
				if uint(probe) >= 3 {
					t.Fatal("invalid probe", probe)
				}
				var info [3]float64
				for j := range 3 {
					info[j] = entropy(first.active)
					for bit := range 2 {
						post := enumerate(row, ref, j, bit)
						chance := post.mass / first.mass
						info[j] -= chance * entropy(post.active)
						if j == probe && bit == 1 && !(math.Abs(p-chance) < 1e-12) {
							t.Fatalf("wrong forecast for reference %d probe %d: %g want %g", ref, j, p, chance)
						}
						forecast, next := lesson.Learn(context, ref, j, bit)
						check("two observations", forecast, post.coefficient)
						sticky := lesson.Update(context, ref, j, bit, true)
						check("posterior without mixing", sticky[context], post.favorite)
						var mixed [3]float64
						best := 0
						for i, w := range post.favorite {
							mixed[i] = .95*w + .05/3
							if post.active[i] > post.active[best]+1e-12 {
								best = i
							}
						}
						check("posterior with mixing", next[context], mixed)
						for k := range lesson {
							if k != context && (next[k] != lesson[k] || sticky[k] != lesson[k]) {
								t.Fatal("feedback changed another context")
							}
						}
						var hard [3]float64
						hard[best] = post.coefficient[best] / post.active[best]
						check("most likely active input", lesson.Predict(context, ref, j, bit, true), hard)
					}
				}
				for j, gain := range info {
					if gain > info[probe]+1e-12 {
						t.Fatalf("context %d chose %d over %d, gains %v", context, probe, j, info)
					}
				}
			}
		}
	}
}

func TestProbeTies(t *testing.T) {
	// A one-millionth difference in prior mass need not register as a
	// millionth difference in predicted response. Preserve input order.
	l := m.Lesson{{.35, .350001, .299999}, {.1, .45, .45}, {.45, .1, .45}}
	for context, want := range []int{0, 1, 0} {
		for reference := range 2 {
			if got, _ := l.Plan(context, reference); got != want {
				t.Fatalf("context %d: got %d, want %d", context, got, want)
			}
		}
	}
}
