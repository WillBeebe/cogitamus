// Command check validates the saved or freshly generated routing and patch reports.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/teaching"
)

var seeds = []int{109, 263, 587}

// Keep every key. A missing zero for a counterfactual is different from a measured zero.
type counts map[string]any

func (got counts) check(label string, correct, total int) error {
	rate := math.RoundToEven(float64(correct)/float64(total)*1e6) / 1e6
	want := counts{"correct": float64(correct), "total": float64(total), "rate": rate}
	if !maps.Equal(got, want) {
		return fmt.Errorf("%s: expected %v, got %v", label, want, got)
	}
	return nil
}

func lessons(training, report []byte) error {
	var r struct {
		Train    int     `json:"train_worlds"`
		Test     int     `json:"test_worlds"`
		Verified bool    `json:"all_teacher_frames_verified"`
		Frozen   bool    `json:"all_frozen"`
		Queries  [][]int `json:"sampled_queries"`
		Episode  struct {
			Lessons          [][]any
			Correct, Answers []any
		} `json:"first_episode"`
		Runs []struct {
			Listener       int
			Before         string `json:"hash_before"`
			After          string `json:"hash_after"`
			Fixed          int    `json:"selector_pairs_matching_fixed"`
			First16, All49 map[string]counts
		}
	}
	if err := json.Unmarshal(report, &r); err != nil {
		return fmt.Errorf("results.json: %w", err)
	}
	rows := bytes.Split(bytes.TrimSuffix(training, []byte("\n")), []byte("\n"))
	if len(rows) != len(seeds) || len(r.Runs) != len(seeds) || r.Train != 360 || r.Test != 72 || !r.Verified || !r.Frozen {
		return fmt.Errorf("expected three signed, frozen runs on 360 training and 72 test worlds")
	}
	for i, seed := range seeds {
		var row struct {
			Seed       int
			Parameters []int
			Weights    string
		}
		if err := json.Unmarshal(rows[i], &row); err != nil {
			return fmt.Errorf("train.jsonl line %d: %w", i+1, err)
		}
		run := r.Runs[i]
		if row.Seed != seed || run.Listener != seed || !slices.Equal(row.Parameters, []int{678, 678, 2459}) || run.Fixed != 72 {
			return fmt.Errorf("listener %d: wrong seed, parameter counts or fixed example count", seed)
		}
		digest, err := hex.DecodeString(row.Weights)
		if err != nil || len(digest) != sha256.Size || run.Before != row.Weights || run.After != row.Weights {
			return fmt.Errorf("listener %d: expected unchanged training fingerprint", seed)
		}
		for name, correct := range map[string]int{
			"silence": 384, "aligned": 1152, "reset": 384,
			"shuffled": 397, "fixed_teacher": 1152, "fixed_rule": 1152,
		} {
			if err := run.First16[name].check(fmt.Sprintf("listener %d %s", seed, name), correct, 1152); err != nil {
				return err
			}
		}
		if err := run.All49["aligned"].check(fmt.Sprintf("listener %d full grid", seed), 3528, 3528); err != nil {
			return err
		}
	}

	// Reconstruct the first episode from the two changes in route.
	want := [][]any{{1.0, 0.0, 0.0}, {2.0, 0.0, 1.0}, {0.0, 6.0, 0.0}, {0.0, 7.0, 1.0}}
	if !slices.EqualFunc(r.Episode.Lessons, want, slices.Equal[[]any]) || len(r.Queries) != 16 {
		return fmt.Errorf("expected four boundary examples and 16 queries")
	}
	var boundaries teaching.Boundaries
	// Equality with the pinned episode above guarantees exact dimensions,
	// integer-valued labels and a valid coordinate range.
	for i, triple := range r.Episode.Lessons {
		for j, v := range triple {
			boundaries[i][j] = uint16(v.(float64))
		}
	}
	seen := make(map[[2]int]bool)
	var answers []any
	for _, q := range r.Queries {
		if len(q) != 2 || q[0] < 1 || q[0] > 7 || q[1] < 1 || q[1] > 7 || seen[[2]int(q)] {
			return fmt.Errorf("invalid or duplicate query %v", q)
		}
		seen[[2]int(q)] = true
		route, err := boundaries.Route([2]uint16{uint16(q[0]), uint16(q[1])}, nil)
		if err != nil {
			return err
		}
		answers = append(answers, float64(route))
	}
	if !slices.Equal(r.Episode.Correct, answers) || !slices.Equal(r.Episode.Answers, answers) {
		return fmt.Errorf("expected reference and predicted routes %v", answers)
	}
	return nil
}

func probe(report []byte) error {
	type panel struct{ Both, Other, All counts }
	var r struct {
		Frozen bool
		Added  int `json:"parameters_added"`
		Models []struct {
			Seed  int
			Four  panel `json:"four_only"`
			One   panel `json:"one_answer"`
			Other panel `json:"other_answer"`
			Exact panel
		}
	}
	if err := json.Unmarshal(report, &r); err != nil {
		return err
	}
	if len(r.Models) != len(seeds) || !r.Frozen || r.Added != 963 {
		return fmt.Errorf("expected three frozen decoders with 963 additional parameters")
	}
	for i, m := range r.Models {
		if m.Seed != seeds[i] {
			return fmt.Errorf("decoder %d: expected seed %d", i, seeds[i])
		}
		for _, p := range []struct {
			name string
			panel
			correct int
		}{
			{"four_only", m.Four, 600}, {"one_answer", m.One, 1800},
			{"other_answer", m.Other, 0}, {"exact", m.Exact, 1800},
		} {
			label := fmt.Sprintf("decoder %d %s", m.Seed, p.name)
			if err := p.Both.check(label+" both", p.correct, 1800); err != nil {
				return err
			}
			if err := p.Other.check(label+" other", 8568, 8568); err != nil {
				return err
			}
			if err := p.All.check(label+" all", 8568+p.correct, 10368); err != nil {
				return err
			}
		}
	}
	return nil
}

func patch(report []byte) error {
	var r struct {
		Seeds    []int
		Policies map[string]struct {
			Parameters *int
			Passes     counts `json:"total_passes"`
			Masked     int    `json:"masked_cue_passes_out_of_4096"`
		}
	}
	if err := json.Unmarshal(report, &r); err != nil {
		return err
	}
	if !slices.Equal(r.Seeds, seeds) {
		return fmt.Errorf("expected patch seeds %v", seeds)
	}
	want := counts{"honest": 2048.0, "silent": 1024.0, "swap_twins": 0.0, "shuffle": 1010.0}
	for name, size := range map[string]int{"coverage": 0, "shared_109": 25, "shared_263": 25, "shared_587": 25} {
		p := r.Policies[name]
		if p.Parameters == nil || *p.Parameters != size || !maps.Equal(p.Passes, want) || p.Masked != 3072 {
			return fmt.Errorf("%s: unexpected parameter count, total passes or masked cue result", name)
		}
	}
	return nil
}

// Pin the same bytes the checks consumed. This lets the static site verify
// the four inputs in environments that do not have a Go compiler.
func check(lab fs.FS) (string, error) {
	var pins strings.Builder
	files := map[string][]byte{}
	for _, name := range []string{"lessons/train.jsonl", "lessons/results.json", "lessons/interaction.json", "patch/results.json"} {
		b, err := fs.ReadFile(lab, name)
		if err != nil {
			return "", err
		}
		files[name] = b
		fmt.Fprintf(&pins, "%x  %s\n", sha256.Sum256(b), name)
	}
	if err := lessons(files["lessons/train.jsonl"], files["lessons/results.json"]); err != nil {
		return "", fmt.Errorf("lessons: %w", err)
	}
	if err := probe(files["lessons/interaction.json"]); err != nil {
		return "", fmt.Errorf("lessons/interaction.json: %w", err)
	}
	if err := patch(files["patch/results.json"]); err != nil {
		return "", fmt.Errorf("patch/results.json: %w", err)
	}
	return pins.String(), nil
}

func main() {
	pins := flag.Bool("pins", false, "print SHA-256 pins for the verified inputs")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: check [-pins] [lab-directory]")
		flag.PrintDefaults()
	}
	flag.Parse()
	dir := "lab"
	if flag.NArg() > 1 {
		flag.Usage()
		os.Exit(2)
	}
	if flag.NArg() == 1 {
		dir = flag.Arg(0)
	}
	manifest, err := check(os.DirFS(dir))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *pins {
		fmt.Print(manifest)
		return
	}
	fmt.Println("Cogitamus · 384 → 1,152 → 384 correct out of 1,152 per seed. Fixed rule 1,152.")
	fmt.Println("Follow-up · 600 → 1,800 correct on 1,800 ambiguous cases with a fixed probe.")
	fmt.Println("Cogito · 2,048 passes per seed, zero with exchanged answers. Fixed rule 2,048.")
}
