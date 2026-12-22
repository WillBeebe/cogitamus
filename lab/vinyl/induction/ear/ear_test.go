package ear_test

import (
	"math"
	"reflect"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/ear"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
	"github.com/WillBeebe/cogitamus/lab/vinyl/position/score"
)

func TestVaryingDurationsAndVoices(t *testing.T) {
	want := []sound.Event{
		{Blocks: 10, Tones: []sound.Tone{{Freq: 2783, Amp: 128, Decay: 20, Phase: 48}}},
		{Blocks: 17, Tones: []sound.Tone{{Freq: 6731, Amp: 156, Decay: 16, Phase: 15}}},
		{Blocks: 26, Tones: []sound.Tone{
			{Freq: 7335, Amp: 119, Decay: 10, Phase: 6},
			{Freq: 2573, Amp: 45, Decay: 21, Phase: 9},
		}},
	}
	got, err := ear.Hear(sound.Render(want))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("recovered %v, err %v", got, err)
	}
}

func TestSilenceAndInvalidInput(t *testing.T) {
	pcm := make([]float64, sound.Block)
	got, err := ear.Hear(pcm)
	if err != nil || len(got) != 1 || got[0].Blocks != 1 || len(got[0].Tones) != 0 {
		t.Fatalf("silence yielded %v, err %v", got, err)
	}
	for _, bad := range [][]float64{nil, pcm[:len(pcm)-1], make([]float64, 60*sound.Rate+sound.Block)} {
		if _, err := ear.Hear(bad); err == nil {
			t.Errorf("accepted %d samples", len(bad))
		}
	}
	for _, bad := range []float64{math.NaN(), math.Inf(1), -9} {
		pcm[0] = bad
		if _, err := ear.Hear(pcm); err == nil {
			t.Errorf("accepted sample %g", bad)
		}
	}
}

// Only the fixture has the score and playback speed. The learner receives
// mono samples from grayscale groove observations on a 20 ms grid.
func TestOptical(t *testing.T) {
	original := score.Original()
	for _, test := range []struct {
		name                  string
		step                  int // source samples per camera frame
		seed                  uint64
		second                bool
		minOptical, minSource float64
	}{
		{"nominal", 320, 1101, false, .98, .99},
		{"slow", 312, 1102, true, .97, .98},
		{"fast", 328, 1102, true, .97, .98},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := make([]float64, len(original)/test.step*sound.Block)
			for i := range source {
				j := i * test.step / sound.Block
				z := float64(i*test.step%sound.Block) / sound.Block
				source[i] = (1-z)*original[j] + z*original[min(j+1, len(original)-1)]
			}
			camera := vinyl.Cut(source, test.seed)
			camera.Second = test.second
			var reader vinyl.Reader
			var pcm []float64
			for i := range len(source) / vinyl.Block {
				read, err := reader.Push(camera.Frame(i), vinyl.Height/2)
				if err != nil || !read.Valid {
					t.Fatalf("frame %d invalid, err %v", i, err)
				}
				pcm = append(pcm, read.Samples(0)...)
			}

			events, err := ear.Hear(pcm)
			if err != nil || len(events) != 24 {
				t.Fatalf("got %d events, err %v", len(events), err)
			}
			blocks := 0
			for i, event := range events {
				want := float64(i*25*sound.Block) / float64(test.step)
				if math.Abs(float64(blocks)-want) > 1 || len(event.Tones) == 0 || len(event.Tones) > 6 {
					t.Fatalf("event %d at block %d, expected near %.2f, got %v", i, blocks, want, event)
				}
				blocks += event.Blocks
			}
			out := sound.Render(events)
			if len(out) != len(source) {
				t.Fatalf("rendered %d samples, want %d", len(out), len(source))
			}
			optical, clean := corr(pcm, out), corr(source, out)
			t.Logf("r optical %.6f, source %.6f", optical, clean)
			if !(optical >= test.minOptical && clean >= test.minSource) {
				t.Error("render fell below the correlation targets")
			}
		})
	}
}

func corr(a, b []float64) float64 {
	var xx, yy, xy, sx, sy float64
	for i, x := range a {
		y := b[i]
		xx += x * x
		yy += y * y
		xy += x * y
		sx += x
		sy += y
	}
	n := float64(len(a))
	return (xy - sx*sy/n) / math.Sqrt((xx-sx*sx/n)*(yy-sy*sy/n))
}
