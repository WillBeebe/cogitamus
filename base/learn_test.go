package base_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/forgetting"
)

const (
	dev         = `{"stage":"dev","tapes":["1111111111111111"]}` + "\n"
	steady      = "0000000000000000"
	alternating = "0101010101010101"
)

func block(bitString string) string {
	return `{"stage":"train","tapes":["` + strings.Repeat(bitString+`","`, 5) + bitString + `"]}` + "\n"
}

func generations(t *testing.T, input, pool, cli string) []base.Generation {
	t.Helper()
	var history []base.Generation
	if err := base.Train(strings.NewReader(input), pool, cli, func(g base.Generation) error {
		history = append(history, g)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return history
}

func TestContinuousLearning(t *testing.T) {
	two := dev + block(steady) + block(alternating)
	prior := generations(t, two, "", "")
	input := two + block(steady)
	h := generations(t, input, "", "")
	if len(h) != 3 || !slices.Equal(prior, h[:2]) {
		t.Fatal("extending the log changed an earlier checkpoint")
	}
	if !h[0].Accepted || h[1].Accepted || h[1].Validation != .25 || h[1].Model != (base.Model{}) || h[1].Incumbent != h[0].Model {
		t.Fatalf("a rejected model displaced the previous best: %+v", h)
	}
	// Each six-tape group contributes 84 triples. The rejected group's 42
	// ABA and 42 BAB observations still contribute to the third fit.
	parent := ""
	for i, counts := range []memoria.Counts{
		{0: 84}, {0: 84, 3: 42, 10: 42}, {0: 168, 3: 42, 10: 42},
	} {
		g := h[i]
		pin, err := memoria.Pin(base.Room, parent, counts)
		if err != nil || g.Number != i+1 || g.Parent != parent || g.Pin != pin ||
			g.Tapes != 6*(i+1) || g.Observations != 96*(i+1) || g.Model != base.Fit(counts) {
			t.Fatalf("wrong state after block %d: %+v, %v", i+1, g, err)
		}
		parent = pin
	}
	if h[2].Latest != h[0].Model || h[2].Latest == h[2].Model {
		t.Fatal("latest-only and pooled controls did not separate")
	}
	// Changing the reserved cases should affect selection only.
	other := generations(t, strings.Replace(input, "1111111111111111", alternating, 1), "", "")
	for i, g := range other {
		if g.Pin != h[i].Pin || g.Model != h[i].Model || g.Latest != h[i].Latest {
			t.Fatalf("development history changed training at generation %d", i+1)
		}
	}
	if other[0].Accepted || other[0].Incumbent != (base.Model{}) {
		t.Fatal("failed to reject the first model on an incompatible development set")
	}
}

func TestMemoriaContinuation(t *testing.T) {
	cli := os.Getenv("MEMORIA")
	if cli == "" {
		t.Skip("set MEMORIA to the native Memoria executable")
	}
	pool := t.TempDir()
	first := dev + block(steady)
	both := first + block(alternating)
	generations(t, first, pool, cli)
	// Restart from the log, reuse the persisted prefix and append one block.
	published := generations(t, both, pool, cli)
	if !slices.Equal(published, generations(t, both, pool, "")) ||
		!slices.Equal(published, generations(t, both, "", "")) {
		t.Fatal("publisher, offline room and in-memory history differ")
	}
	last := filepath.Join(pool, base.Room, published[1].Pin+".json")
	if err := os.WriteFile(last, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	n := 0
	err := base.Train(strings.NewReader(both), pool, cli, func(base.Generation) error {
		n++
		return nil
	})
	if err == nil || n != 1 {
		t.Fatalf("expected to stop at damaged pin, emitted %d generations, error %v", n, err)
	}
}

func TestInvalidTraining(t *testing.T) {
	for _, input := range []string{
		"", dev, block(steady), dev + dev, dev + "{", dev + `{"stage":"train","tapes":[]}`,
		dev + block("1"), dev + block(steady+"1"), dev + block("2"+steady[1:]),
		dev + strings.Replace(block(steady), "train", "eval", 1),
		dev + strings.Replace(block(steady), "{", `{"score":1,`, 1),
		dev + strings.Replace(block(steady), "{", `{"stage":"eval",`, 1),
		dev + strings.Replace(block(steady), "{", `{"tapes":[],`, 1),
	} {
		err := base.Train(strings.NewReader(input), "", "", func(base.Generation) error {
			t.Fatal("emitted an invalid generation")
			return nil
		})
		if err == nil {
			t.Fatalf("accepted invalid input %q", input)
		}
	}
	stop := errors.New("stop")
	n := 0
	err := base.Train(strings.NewReader(dev+block(steady)+block(alternating)), "", "", func(base.Generation) error {
		n++
		return stop
	})
	if !errors.Is(err, stop) || n != 1 {
		t.Fatal("trainer ignored the consumer error")
	}
}

func TestRetryFailedBlock(t *testing.T) {
	var tape forgetting.Tape
	l, err := base.NewLearner([]forgetting.Tape{tape})
	if err != nil {
		t.Fatal(err)
	}
	tapes := make([]forgetting.Tape, 6)
	if _, err := l.Learn(tapes[:5], "", ""); err == nil {
		t.Fatal("accepted incomplete writer group")
	}
	if _, err := l.Learn(tapes, t.TempDir(), ""); err == nil {
		t.Fatal("silently ignored a missing offline snapshot")
	}
	got, err := l.Learn(tapes, "", "")
	if err != nil || got != generations(t, dev+block(steady), "", "")[0] {
		t.Fatalf("failure mutated the learner: %+v, %v", got, err)
	}
}

func manifest(t *testing.T, h []base.Generation) *bytes.Buffer {
	t.Helper()
	buf := new(bytes.Buffer)
	enc := json.NewEncoder(buf)
	for _, g := range h {
		if err := enc.Encode(g); err != nil {
			t.Fatal(err)
		}
	}
	return buf
}

func TestReplay(t *testing.T) {
	h := generations(t, dev+block(steady)+block(alternating), "", "")
	selected := h[1].Incumbent
	path := filepath.Join(t.TempDir(), "teach.json")
	write := func(data []byte, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(handoff.Seal(selected.Tokens()))
	got, model, err := base.Replay(manifest(t, h), path)
	if err != nil || !slices.Equal(h, got) || model != selected {
		t.Fatalf("replay mismatch: %+v, %+v, %v", got, model, err)
	}
	for _, change := range []func(*base.Generation){
		func(g *base.Generation) { g.Number++ },
		func(g *base.Generation) { g.Pin = "" },
		func(g *base.Generation) { g.Pin = strings.Repeat("z", 64) },
		func(g *base.Generation) { g.Tapes++; g.Observations += 16 },
		func(g *base.Generation) { g.Observations++ },
		func(g *base.Generation) { g.Validation = 1.01 },
		func(g *base.Generation) { g.Contrast = 1.01 },
		func(g *base.Generation) { g.Latest.Persistence = -1 },
		func(g *base.Generation) { g.Shuffled.Persistence = 1.2 },
		func(g *base.Generation) { g.Parent = g.Pin },
		func(g *base.Generation) { g.Accepted = true },
		func(g *base.Generation) { g.Incumbent = g.Model },
	} {
		bad := slices.Clone(h)
		change(&bad[1])
		if _, _, err := base.Replay(manifest(t, bad), path); err == nil {
			t.Fatalf("accepted damaged manifest %+v", bad[1])
		}
	}
	// The last candidate has a valid signature but was rejected.
	write(handoff.Seal(h[1].Model.Tokens()))
	if _, _, err := base.Replay(manifest(t, h), path); err == nil {
		t.Fatal("accepted the rejected candidate as the selected policy")
	}
	write([]byte("{}"), nil)
	if _, _, err := base.Replay(manifest(t, h), path); err == nil {
		t.Fatal("accepted damaged lesson")
	}
}
