package cue_test

import (
	"math"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/cue"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/ear"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
	"github.com/WillBeebe/cogitamus/lab/vinyl/position/score"
)

func TestStudy(t *testing.T) {
	original := score.Original()
	events, err := ear.Hear(optical(t, original, 1101, false))
	if err != nil {
		t.Fatal(err)
	}
	observed := optical(t, original, 2151, true)
	wrong := optical(t, vinyl.Song(29, 12), 2151, true)
	for _, song := range [][]float64{original, sound.Render(events)} {
		results := cue.Study(song, observed, wrong)
		if len(results) != 8 {
			t.Fatalf("got %d probes", len(results))
		}
		for _, r := range results {
			if r.WrongSong || r.CueMS == 1500 {
				if r.FoundMS != nil {
					t.Errorf("spurious lock at %d ms for %+v", *r.FoundMS, r)
				}
			} else if r.FoundMS == nil || *r.FoundMS != r.StartMS {
				t.Errorf("failed to locate %+v", r)
			}
		}
	}
	if cue.Study(original, observed, nil) != nil {
		t.Error("missing control")
	}
}

func optical(t *testing.T, song []float64, seed uint64, second bool) []float64 {
	t.Helper()
	camera := vinyl.Cut(song, seed)
	camera.Second = second
	var reader vinyl.Reader
	var observed []float64
	for i := range len(song) / vinyl.Block {
		r, err := reader.Push(camera.Frame(i), 40)
		if err != nil || !r.Valid {
			t.Fatalf("frame %d invalid, error %v", i, err)
		}
		observed = append(observed, r.Samples(0)...)
	}
	return observed
}

func TestGainBiasAndShift(t *testing.T) {
	song := vinyl.Song(10, 3)
	const start = 97
	var x [][]float64
	for i := start; i < len(song)/vinyl.Block; i++ {
		block := make([]float64, vinyl.Block)
		for j := range block {
			k := i*vinyl.Block + j
			block[j] = .3*song[k-2] + .13 + .005*math.Sin(float64(k))
		}
		x = append(x, block)
	}
	if at, ok := cue.Locate(song, x); !ok || at != start {
		t.Fatalf("got (%d, %v), want (%d, true)", at, ok, start)
	}
}

func TestAbstain(t *testing.T) {
	a := vinyl.Song(10, 1)[:vinyl.Block]
	bad := append([]float64(nil), a...)
	bad[0] = math.NaN()
	for _, blocks := range [][][]float64{nil, {a, a}, {a[1:]}, {bad}, {make([]float64, vinyl.Block)}} {
		if _, ok := cue.Locate(a, blocks); ok {
			t.Error("invalid excerpt accepted")
		}
	}
	for _, song := range [][]float64{nil, a[1:], bad, append(append([]float64(nil), a...), a...)} {
		if _, ok := cue.Locate(song, [][]float64{a}); ok {
			t.Error("invalid or ambiguous song accepted")
		}
	}
}
