package vinyl

import (
	"bytes"
	"encoding/json"
	"image"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/fari/wire/compiler"
)

func TestAdmissionPolicy(t *testing.T) {
	src, err := os.ReadFile("accept.fari")
	if err != nil {
		t.Fatal(err)
	}
	expected, err := compiler.CompileGoLibrary(src, compiler.GoLibraryOptions{Package: "vinyl", Function: "Accept", Route: "/accept"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("accept_gen.go")
	if err != nil || !bytes.Equal(expected, got) {
		t.Fatal("run go generate ./lab/vinyl")
	}
	for i := range 3 {
		for c := range 1001 {
			accepted, err := Accept(AcceptInput{uint64(i), uint64(c)})
			if err != nil || accepted != (i == 1 && c >= 400) {
				t.Fatalf("bad policy at %d %d", i, c)
			}
		}
	}
}

func TestStudy(t *testing.T) {
	var want Report
	raw, err := os.ReadFile("results.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	events, err := Practice()
	if err != nil || len(events) != 120 {
		t.Fatal(len(events), err)
	}
	measured, err := memoria.Events(events)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := memoria.ReadEvents("memoria", Room, want.Lesson.Pin)
	if err != nil || counts != measured {
		t.Fatal("practice changed", err)
	}
	l, err := Learn(counts)
	if err != nil || l != want.Lesson || l.Shift != 3 {
		t.Fatal(l, err)
	}
	report, err := Study(l)
	if err != nil || len(report.Conditions) != 9 || len(want.Conditions) != len(report.Conditions) {
		t.Fatal("incomplete study", err)
	}
	for i, got := range report.Conditions {
		old := want.Conditions[i]
		if got.Name != old.Name || got.Valid != old.Valid || got.Blocks != 600 ||
			math.Abs(got.MinLeadMS-880) > 1e-7 || math.Abs(got.Corr-old.Corr) > 1e-7 || math.Abs(got.SNR-old.SNR) > 1e-5 {
			t.Errorf("changed result %+v vs %+v", got, old)
		}
	}
	a := report.Conditions
	if a[0].Corr < .98 || a[0].Corr <= a[1].Corr || a[3].Valid != 0 || math.Abs(a[4].Corr) > .1 || a[7].Corr >= a[8].Corr {
		t.Fatal("unexpected calibration or control outcome", a)
	}
}

func TestReferenceCannotChangePredictions(t *testing.T) {
	song := Song(2, 2)
	run := func(truth []float64) ([]float64, Scores) {
		t.Helper()
		var result []float64
		checked := 0
		score, err := (trial{camera: Cut(song, 4), blocks: 100}).run(truth, func(i int, _ Reading, pcm []float64) {
			if checked != max(0, i-HalfTurn) {
				t.Fatal("unreleased check affected prediction")
			}
			result = append(result, pcm...)
		}, func(i int, _ Reading, _ []float64, _ Check) {
			if len(result)/Block != min(100, i+HalfTurn+1) {
				t.Fatal("early or late check")
			}
			checked++
		})
		if err != nil || checked != 100 {
			t.Fatal(err, checked)
		}
		return result, score
	}
	a, score := run(song)
	b, blank := run(make([]float64, len(song)))
	if !slices.Equal(a, b) || blank.Corr != 0 || score.Corr < .98 {
		t.Fatal(score, blank)
	}
}

func TestReaderRejectsInvalidEvidence(t *testing.T) {
	r := new(Reader)
	if _, err := r.Push(image.NewGray(image.Rect(0, 0, Width-1, Height)), 40); err == nil {
		t.Fatal("accepted invalid dimensions")
	}
	if v, err := r.Push(nil, 40); err != nil || v.Valid {
		t.Fatal("played a missing frame")
	}
	if _, err := Learn(memoria.Counts{}); err == nil {
		t.Fatal("empty room")
	}
	if _, ok := BestShift(Reading{Valid: true}, make([]float64, Block)); ok {
		t.Fatal("voted on silence")
	}
}

func TestReplay(t *testing.T) {
	d, err := Replay(Song(12, 1), Lesson{Shift: 3}, true)
	if err != nil || len(d.Centers) != 10 || len(d.Optical.Notes) != 50 || len(d.Notes) != 50 || d.Lead != 880 ||
		len(d.Frames) == 0 || d.Covered.Score.Valid != 0 || d.Optical.Score.Corr < .98 {
		t.Fatal("replay", err)
	}
	for _, p := range [][]byte{d.Optical.PCM, d.Unadjusted.PCM, d.Covered.PCM} {
		if bytes.Equal(d.Truth, p) || len(d.Truth) != len(p) {
			t.Fatal("audio mismatch or copied source")
		}
	}
}

func BenchmarkReader(b *testing.B) {
	img := Cut(Song(2, 1), 771).Frame(0)
	r := new(Reader)
	b.ReportAllocs()
	for b.Loop() {
		if v, err := r.Push(img, 40); err != nil || !v.Valid {
			b.Fatal("lost lock", err)
		}
	}
}
