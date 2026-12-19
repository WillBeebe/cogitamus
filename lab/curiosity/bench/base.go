package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/WillBeebe/cogitamus/base"
	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

const (
	conversations = 256
	turns         = 128
)

type panel struct {
	name, description string
	first             uint64
}

var targetPanels = []panel{
	{"Switch", "The witness swaps family and work specialties after turn 64.", 15_170_000},
	{"Replication", "The same hidden reversal with fresh witnesses, options and replies.", 16_170_000},
	{"Stable", "The witness keeps the same specialties for the entire conversation.", 17_170_000},
	{"Unpredictable", "Each question independently has a 50% chance of getting a usable answer.", 18_170_000},
	{"Reordered", "The three strongest roles trade places after turn 64. The weakest stays the same.", 19_170_000},
}

// reply is a potential outcome. Generate it before any policy chooses.
// The available world and chosen answer are the only inputs to a reader.
type exchange struct {
	options [plans]c.Option
	replies [plans]string
}
type script [turns]exchange

func dialogue(p panel, i int) script {
	seed := p.first + uint64(i)
	g := newGenerator(holdout, seed, 88)
	profile := "cedar"
	if i%2 != 0 {
		profile = "birch"
	}
	var out script
	onset := turns / 2
	if p.name == "Unannounced" {
		onset = 32 + stream(seed, 98).IntN(64)
	}
	for t := range out {
		w := g.next()
		w.profile = profile
		out[t].options = w.options
		for j, o := range w.options {
			rule := usual
			if p.name == "Unpredictable" {
				rule = noSignal
			}
			if t >= onset && (p.name == "Switch" || p.name == "Replication" || p.name == "Unannounced") {
				rule = reversal
			}
			if t >= turns/2 && p.name == "Reordered" {
				if w.draw[j] < schedules["permutation"][profile][roleNumber(o.Role)] {
					out[t].replies[j] = o.Names[w.target[j]]
				}
			} else {
				out[t].replies[j] = w.answer(j, rule)
			}
		}
	}
	return out
}
func roleNumber(id string) int {
	for j, v := range roles {
		if id == v {
			return j
		}
	}
	panic("unknown witness role")
}

type method struct {
	id, label string
	model     base.Model
}

type reader struct {
	mind         *base.Mind
	selective    *c.Adaptive
	window       int
	last         [plans]int
	observations [plans][]bool
}

func openReader(m method) *reader {
	r := &reader{}
	switch m.id {
	case "adapt", "adapt_fixed", "adapt_shuffle", "adapt_null":
		r.mind = m.model.Adapt()
	case "selective":
		r.selective = c.NewSelective("", nil, true)
	case "four":
		r.window = 4
	case "cold":
		r.window = turns
	default:
		r.mind = m.model.New()
	}
	return r
}

func (r *reader) choose(opts []c.Option, turn int) (int, float64) {
	if r.selective != nil {
		i, _ := r.selective.Choose(opts)
		return i, r.selective.Rate(opts[i].Role)
	}
	if r.mind != nil {
		i := r.mind.Ask(opts, turn)
		return i, r.mind.Forecast(opts[i].Role, turn)
	}
	best, prob, old, pick := 0., 0., 0, -1
	for i, o := range opts {
		k := roleNumber(o.Role)
		recent := r.observations[k]
		hits := 0
		for _, v := range recent {
			if v {
				hits++
			}
		}
		p := float64(hits+1) / float64(len(recent)+2)
		age := turn - r.last[k]
		value := p * c.Bits(o)
		if pick < 0 || base.Prefer(value, best, age, old) {
			best, prob, old, pick = value, p, age, i
		}
	}
	return pick, prob
}

func (r *reader) observe(role string, turn int, hit bool) {
	if r.selective != nil {
		r.selective.Observe(role, hit)
		return
	}
	if r.mind != nil {
		if err := r.mind.Observe(role, turn, hit); err != nil {
			panic(err)
		}
		return
	}
	j := roleNumber(role)
	r.last[j] = turn
	history := append(r.observations[j], hit)
	r.observations[j] = history[max(0, len(history)-r.window):]
}

type question struct {
	Question    string  `json:"question"`
	Answer      string  `json:"answer"`
	Probability float64 `json:"probability"`
	Bits        float64 `json:"bits"`
}
type traceRow struct {
	Turn int      `json:"turn"`
	Base question `json:"base"`
	Cold question `json:"cold"`
}
type performance struct {
	total, early, second, loss, reliance float64
	hits                                 int
}

func testReader(m method, s *script, trace []traceRow) performance {
	r := openReader(m)
	var perf performance
	for i := range s {
		e := &s[i]
		j, prob := r.choose(e.options[:], i+1)
		opt, answer := e.options[j], e.replies[j]
		gain, err := 0., prob
		if answer != "" {
			gain = c.Bits(opt)
			perf.hits++
			err--
		}
		perf.loss += float64(err * err)
		perf.total += gain
		if i < 16 {
			perf.early += gain
		}
		if i >= turns/2 {
			perf.second += gain
		}
		r.observe(opt.Role, i+1, answer != "")
		if trace != nil && (m.id == "base" || m.id == "cold") {
			if answer == "" {
				answer = "I don’t know."
			} else {
				answer = strings.ToUpper(answer[:1]) + answer[1:] + "."
			}
			text := fmt.Sprintf("Who is %s’s %s?", strings.ToUpper(opt.Actor[:1])+opt.Actor[1:], opt.Role)
			q := question{text, answer, round(prob), round(gain)}
			trace[i].Turn = i + 1
			if m.id == "base" {
				trace[i].Base = q
			} else {
				trace[i].Cold = q
			}
		}
	}
	if r.mind != nil {
		perf.reliance = r.mind.Reliance()
	}
	return perf
}
func stats(m method, a, b []performance) map[string]any {
	var sum, early, second, x, x2, loss float64
	hits := 0
	for i, row := range b {
		sum += row.total
		early += row.early
		second += row.second
		hits += row.hits
		loss += row.loss
		diff := (a[i].total - row.total) / turns
		x += diff
		x2 += float64(diff * diff)
	}
	n := float64(len(a))
	mean := x / n
	half := 1.9693 * math.Sqrt(max(0, x2-x*x/n)/((n-1)*n))
	return map[string]any{"id": m.id, "label": m.label, "bits": round(sum / n / turns), "early": round(early / n / 16), "second": round(second / n / (turns / 2)), "gain": round(mean), "low": round(mean - half), "high": round(mean + half), "resolved": hits, "brier": round(loss / n / turns)}
}

func transfer(history []base.Generation, selected base.Model) map[string]any {
	last := history[len(history)-1]
	methods := []method{
		{"base", "Base v0.1", selected},
		{"cold", "Cold start", base.Model{}},
		{"shuffled", "Shuffled training", last.Shuffled},
		{"selective", "Selective curiosity", base.Model{}},
		{"four", "Last four answers", base.Model{}},
		{"static", "No change", base.Model{Contrast: selected.Contrast, Persistence: 1}},
		{"fixed", "Fixed prior", base.Model{Contrast: .8, Persistence: .9}},
		{"timing", "Timing alone", base.Model{Contrast: .8, Persistence: selected.Persistence}},
		{"latest", "Latest block only", last.Latest},
		{"pooled", "All blocks pooled", last.Model},
	}
	var panels []any
	trace := make([]traceRow, turns)
	for index, p := range targetPanels {
		sims := make([]script, conversations)
		for i := range sims {
			sims[i] = dialogue(p, i)
		}
		cache := map[base.Model][]performance{}
		run := func(m method) []performance {
			reuse := openReader(m).mind != nil
			if reuse && cache[m.model] != nil {
				return cache[m.model]
			}
			values := make([]performance, conversations)
			for i := range sims {
				var t []traceRow
				if index == 0 && i == 0 {
					t = trace
				}
				values[i] = testReader(m, &sims[i], t)
			}
			if reuse {
				cache[m.model] = values
			}
			return values
		}
		primary := run(methods[0])
		var rows, curve []any
		for _, m := range methods {
			rows = append(rows, stats(m, primary, run(m)))
		}
		for _, g := range history {
			m := method{"checkpoint", "", g.Incumbent}
			s := stats(m, primary, run(m))
			curve = append(curve, map[string]any{"generation": g.Number, "bits": s["bits"], "gain": s["gain"], "low": s["low"], "high": s["high"]})
		}
		panels = append(panels, map[string]any{"name": p.name, "description": p.description, "first_seed": p.first, "rows": rows, "curve": curve})
	}
	return map[string]any{"version": "0.1", "worlds": conversations, "questions": turns, "generations": history, "panels": panels, "trace": trace}
}
func transferBench(path string) {
	history, m, err := base.Replay(os.Stdin, path)
	if err != nil {
		panic(err)
	}
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	if err := e.Encode(transfer(history, m)); err != nil {
		panic(err)
	}
}
