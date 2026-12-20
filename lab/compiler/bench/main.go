// Command bench fits Cogito on recorded Fari syntax trees. It writes a report
// to stdout. Optional repair mode reads a masked policy and emits source only.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/base/memoria"
	lab "github.com/WillBeebe/cogitamus/lab/compiler"
	"github.com/WillBeebe/cogitamus/lab/compiler/internal/policy"
)

const room = "fari-infix-v1"

// The entire third level is absent from practice. The reserved spellings
// are available to the teacher and grader, never to the scorer.
var known = map[string]int{"or": 1, "and": 2, "==": 4, "!=": 4, "<": 4, ">": 4, "<=": 4, ">=": 4, "+": 5, "*": 6, "/": 6, "mod": 6}
var seeds = [...]uint64{109, 263, 587}
var hidden = []string{"-", "contains", "percent_of", "prefer"}

type pair struct{ left, right string }
type table map[pair]bool

func readTable(raw []byte) (table, error) {
	var rows map[string]string
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	names := append(slices.Sorted(maps.Keys(known)), hidden...)
	slices.Sort(names)
	if len(rows) != len(names) {
		return nil, errors.New("wrong number of operators")
	}
	all := table{}
	for _, a := range names {
		row := rows[a]
		if len(row) != len(names) || strings.Trim(row, "01") != "" {
			return nil, fmt.Errorf("invalid grouping bits for %q", a)
		}
		for i, b := range names {
			all[pair{a, b}] = row[i] == '1'
		}
	}
	return all, nil
}

func practice(t table) ([]lab.Sample, []memoria.Event) {
	var train []lab.Sample
	var events []memoria.Event
	names := slices.Sorted(maps.Keys(known))
	for _, a := range names {
		for _, b := range names {
			right := t[pair{a, b}]
			train = append(train, lab.Sample{LeftLevel: known[a], RightLevel: known[b], Right: right})
			// The room records only bands (1–2, 3–4, 5–6) and AST direction.
			e := memoria.Event{X: (known[a] - 1) / 2, Y: (known[b] - 1) / 2}
			if right {
				e.Bit = 1
			}
			events = append(events, e)
		}
	}
	return train, events
}

func anchors() []lab.Question {
	var list []lab.Question
	for _, op := range []string{"or", "and", "==", "+", "*"} {
		for _, first := range []bool{false, true} {
			list = append(list, lab.Question{Anchor: op, Level: known[op], UnknownFirst: first})
		}
	}
	return list
}

type score struct {
	Correct      int `json:"correct_rules"`
	Abstain      int `json:"abstentions"`
	Questions    int `json:"questions"`
	CorrectPairs int `json:"correct_unasked_pairs"`
	Unasked      int `json:"unasked_pairs"`
}

type run struct {
	Seed      uint64                  `json:"seed"`
	Model     lab.Model               `json:"weights_millionths"`
	Results   score                   `json:"results"`
	Proposals map[string]lab.Proposal `json:"proposals"`
}
type report struct {
	Samples    int    `json:"training_pairs"`
	Pin        string `json:"training_room_pin"`
	Runs       []run  `json:"runs"`
	Fixed      score  `json:"fixed_rule"`
	Sequential score  `json:"first_split"`
	Cold       score  `json:"zero_weights"`
	Inverted   score  `json:"reversed_answers"`
}

func fixed(left, right int) bool {
	answer, err := policy.RightFirst(uint64(left), uint64(right))
	if err != nil {
		panic(err)
	}
	return answer
}

// Freeze a fresh search for each missing operator. No proposal or test
// outcome from one search can inform another.
func propose(t table, p lab.Predictor, balanced, invert bool) map[string]lab.Proposal {
	proposals := map[string]lab.Proposal{}
	for _, name := range hidden {
		proposals[name] = lab.Infer(p, anchors(), 3, balanced, func(q lab.Question) bool {
			probe := pair{q.Anchor, name}
			if q.UnknownFirst {
				probe = pair{name, q.Anchor}
			}
			return t[probe] != invert
		})
	}

	return proposals
}

// Grade only after every proposal is sealed. An abstention counts as a
// miss. Evaluate the proposed rules under the grammar's fixed associativity.
func grade(t table, proposals map[string]lab.Proposal) score {
	asked := map[pair]bool{}
	for name, proposal := range proposals {
		for _, r := range proposal.Readings {
			probe := pair{r.Anchor, name}
			if r.UnknownFirst {
				probe = pair{name, r.Anchor}
			}
			asked[probe] = true
		}
	}

	truth := map[string]int{"-": 5, "contains": 4, "percent_of": 6, "prefer": 3}
	levels := maps.Clone(known)
	var s score
	for name, proposal := range proposals {
		levels[name] = proposal.Level
		s.Questions += len(proposal.Readings)
		if proposal.Level == 0 {
			s.Abstain++
		} else if proposal.Level == truth[name] {
			s.Correct++
		}
	}
	for key, right := range t {
		if known[key.left] != 0 && known[key.right] != 0 || asked[key] {
			continue
		}
		s.Unasked++
		a, b := levels[key.left], levels[key.right]
		if a != 0 && b != 0 && fixed(a, b) == right {
			s.CorrectPairs++
		}
	}
	return s
}

func trainRuns(t table, train []lab.Sample) []run {
	var runs []run
	for _, seed := range seeds {
		m := lab.Fit(train, seed)
		runs = append(runs, run{Seed: seed, Model: m, Proposals: propose(t, m.RightFirst, true, false)})
	}
	return runs
}

func study(t table, samples int, pin string, runs []run) report {
	out := report{Samples: samples, Pin: pin, Runs: slices.Clone(runs)}
	for i, r := range runs {
		out.Runs[i].Results = grade(t, r.Proposals)
	}
	out.Fixed = grade(t, propose(t, fixed, true, false))
	out.Sequential = grade(t, propose(t, fixed, false, false))
	out.Cold = grade(t, propose(t, lab.Model{}.RightFirst, true, false))
	out.Inverted = grade(t, propose(t, runs[0].Model.RightFirst, true, true))
	return out
}

// No free-form edits. Only four named, single-digit holes can be filled,
// and independent training seeds must agree. Verification is external.
func recoverRows(mask []byte, runs []run) ([]byte, error) {
	if len(runs) != len(seeds) {
		return nil, errors.New("missing training runs")
	}
	if bytes.Count(mask, []byte("?")) != len(hidden) {
		return nil, errors.New("expected exactly four holes")
	}
	mask = bytes.Clone(mask)
	seen := map[string]bool{}
	lines := bytes.Split(mask, []byte("\n"))
	for _, line := range lines {
		if !bytes.HasSuffix(line, []byte("-> ?")) {
			continue
		}
		fields := strings.Fields(string(line))
		if len(fields) != 3 || fields[1] != "->" || fields[2] != "?" {
			return nil, errors.New("invalid hole")
		}
		name := strings.Trim(fields[0], "\"")
		if !slices.Contains(hidden, name) || seen[name] || fields[0] != fmt.Sprintf("%q", name) {
			return nil, fmt.Errorf("unexpected hole %q", name)
		}
		seen[name] = true
		n := runs[0].Proposals[name].Level
		for i, r := range runs {
			if r.Seed != seeds[i] || n < 1 || n > 6 || r.Proposals[name].Level != n {
				return nil, fmt.Errorf("no consensus on %q", name)
			}
		}
		line[len(line)-1] = '0' + byte(n)
	}
	if len(seen) != len(hidden) {
		return nil, errors.New("missing hole")
	}
	return mask, nil
}

func main() {
	input := flag.String("input", "testdata/teacher.json", "observations from the Fari parser")
	pool := flag.String("pool", "memoria", "local Memoria pool")
	publish := flag.String("publish", "", "Memoria CLI for a fresh, empty training room")
	mask := flag.String("mask", "", "emit proposed source for this masked file instead of a report")
	flag.Parse()
	check := func(err error) {
		if err != nil {
			log.Fatal(err)
		}
	}
	raw, err := os.ReadFile(*input)
	check(err)
	t, err := readTable(raw)
	check(err)
	train, events := practice(t)
	counts, err := memoria.Events(events)
	check(err)
	pin, err := memoria.PinEvents(room, "", counts)
	check(err)
	if *publish != "" {
		got, _, err := memoria.PublishEvents(*publish, *pool, room, "", 0, events)
		check(err)
		if got != pin {
			log.Fatal("wrong training pin")
		}
	}
	stored, err := memoria.ReadEvents(*pool, room, pin)
	check(err)
	if stored != counts {
		log.Fatal("room disagrees with training observations")
	}
	runs := trainRuns(t, train)
	if *mask != "" {
		source, err := os.ReadFile(*mask)
		check(err)
		proposal, err := recoverRows(source, runs)
		check(err)
		_, err = os.Stdout.Write(proposal)
		check(err)
		return
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	check(enc.Encode(study(t, len(train), pin, runs)))
}
