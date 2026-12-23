package audio

import (
	"errors"
	"fmt"
	"io"
	"math"
	"testing"

	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/fari/wire/million"
)

func noiseCausalEOFLeftOnlyClip(totalFrames, nonzeroUntil int) []float32 {
	out := make([]float32, totalFrames*2)
	for i := range min(totalFrames, nonzeroUntil) {
		out[2*i] = float32(0.55*math.Sin(2*math.Pi*440*float64(i)/SampleRate) + 0.15)
	}
	return out
}

func noiseCausalEOFExpectedObs(stereo []float32, baseSample, baseHop uint64) []NoiseObservation {
	totalFrames := len(stereo) / 2
	var want []NoiseObservation
	for h := 0; h*HopFrames < totalFrames; h++ {
		start := baseSample + uint64(h*HopFrames)
		end := min(start+HopFrames, baseSample+uint64(totalFrames))
		lo := baseSample
		if end-baseSample > WindowFrames {
			lo = end - WindowFrames
		}
		loRel := int(lo - baseSample)
		hiRel := int(end - baseSample)
		word, rms, peak, rail, qfloor := computeNoiseTexture(stereo[2*loRel:2*hiRel], 0)
		want = append(want, NoiseObservation{
			Hop:          baseHop + uint64(h),
			SampleIndex:  start,
			ParentPTS:    SampleIndexToPTS(start, SampleRate),
			HasParentPTS: true,
			WindowStart:  lo,
			WindowEnd:    end,
			Lookahead:    0,
			Word:         word,
			RMS:          rms,
			Peak:         peak,
			NearRail:     rail,
			QuietFloor:   qfloor,
		})
	}
	return want
}

func noiseCausalEOFFormatObs(o NoiseObservation) string {
	return fmt.Sprintf("NoiseObs{Hop:%d SampleIndex:%d Window:[%d,%d) Lookahead:%d Word:%v RMS:%.6g}",
		o.Hop, o.SampleIndex, o.WindowStart, o.WindowEnd, o.Lookahead, o.Word, o.RMS)
}

func noiseCausalEOFAssertObsEqual(t *testing.T, got, want []NoiseObservation) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("observation count mismatch: got %d, want %d", len(got), len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Hop != w.Hop ||
			g.SampleIndex != w.SampleIndex ||
			g.ParentPTS != w.ParentPTS ||
			g.HasParentPTS != w.HasParentPTS ||
			g.WindowStart != w.WindowStart ||
			g.WindowEnd != w.WindowEnd ||
			g.Lookahead != w.Lookahead ||
			g.Word != w.Word ||
			g.RMS != w.RMS ||
			g.Peak != w.Peak ||
			g.NearRail != w.NearRail ||
			g.QuietFloor != w.QuietFloor {
			t.Fatalf("observation %d mismatch:\n  got:  %s\n  want: %s",
				i, noiseCausalEOFFormatObs(g), noiseCausalEOFFormatObs(w))
		}
	}
}

func TestNoiseCausalEOFRepro2049NonzeroLeftPrefix(t *testing.T) {
	const totalFrames = 2049
	const nonzeroUntil = 500
	pcm := noiseCausalEOFLeftOnlyClip(totalFrames, nonzeroUntil)

	nm, err := NewNoiseMonitor(spectral.ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	var got []NoiseObservation
	pushed, err := nm.PushFrames(pcm)
	if err != nil {
		t.Fatalf("PushFrames failed: %v", err)
	}
	got = append(got, pushed...)
	flushed, err := nm.Flush()
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	got = append(got, flushed...)

	if len(got) != 5 {
		t.Fatalf("got %d observations, want 5", len(got))
	}
	final := got[4]
	wantWord, wantRMS, _, _, _ := computeNoiseTexture(pcm[2*1:2*totalFrames], 0)
	if wantWord == (million.Word{}) {
		t.Fatal("test fixture sanity check failed: reference word for [1,2049) is zero")
	}
	if final.SampleIndex != 2048 || final.WindowStart != 1 || final.WindowEnd != 2049 {
		t.Fatalf("final causal EOF support mismatch: got SampleIndex=%d [%d,%d), want SampleIndex=2048 [1,2049)",
			final.SampleIndex, final.WindowStart, final.WindowEnd)
	}
	if final.Word != wantWord || final.RMS != wantRMS {
		t.Fatalf("final causal EOF mismatch: got (Word=%v RMS=%g), want (Word=%v RMS=%g)",
			final.Word, final.RMS, wantWord, wantRMS)
	}
}

func TestNoiseCausalEOFLengthsAndRemaindersReferenceMatch(t *testing.T) {
	exactLengths := []int{1, 511, 512, 513, 2047, 2048, 2049, 2559, 2560}
	for _, n := range exactLengths {
		t.Run(fmt.Sprintf("exact_%d", n), func(t *testing.T) {
			pcm := makeDeterministicStereo(n)
			want := noiseCausalEOFExpectedObs(pcm, 0, 0)

			nm, err := NewNoiseMonitor(spectral.ModeCausal)
			if err != nil {
				t.Fatal(err)
			}
			o1, err := nm.PushFrames(pcm)
			if err != nil {
				t.Fatal(err)
			}
			o2, err := nm.Flush()
			if err != nil {
				t.Fatal(err)
			}
			noiseCausalEOFAssertObsEqual(t, append(o1, o2...), want)
		})
	}

	// Sweep all remainders 1..511 after 2048 frames where only [0,512) is nonzero.
	prefixClip := noiseCausalEOFLeftOnlyClip(WindowFrames+HopFrames-1, HopFrames)
	for r := 1; r < HopFrames; r++ {
		n := WindowFrames + r
		pcm := prefixClip[:2*n]
		nm, err := NewNoiseMonitor(spectral.ModeCausal)
		if err != nil {
			t.Fatal(err)
		}
		o1, err := nm.PushFrames(pcm)
		if err != nil {
			t.Fatalf("r=%d PushFrames: %v", r, err)
		}
		o2, err := nm.Flush()
		if err != nil {
			t.Fatalf("r=%d Flush: %v", r, err)
		}
		all := append(o1, o2...)
		if len(all) != 5 {
			t.Fatalf("r=%d obs count=%d want 5", r, len(all))
		}
		last := all[4]
		wantStart := uint64(r)
		wantEnd := uint64(n)
		wantWord, _, _, _, _ := computeNoiseTexture(pcm[2*r:2*n], 0)
		if wantWord == (million.Word{}) {
			t.Fatalf("r=%d fixture sanity: expected nonzero ref word in [%d,%d)", r, wantStart, wantEnd)
		}
		if last.SampleIndex != WindowFrames || last.WindowStart != wantStart || last.WindowEnd != wantEnd || last.Word != wantWord {
			t.Fatalf("r=%d final obs=%s want SampleIndex=%d [%d,%d) Word=%v",
				r, noiseCausalEOFFormatObs(last), WindowFrames, wantStart, wantEnd, wantWord)
		}
	}

	// Broadband remainder sweep 1..511 after 2048 frames plus multi-trim 3072+r samples.
	broadband := makeDeterministicStereo(3072 + HopFrames - 1)
	for r := 1; r < HopFrames; r++ {
		n := WindowFrames + r
		pcm := broadband[:2*n]
		nm, err := NewNoiseMonitor(spectral.ModeCausal)
		if err != nil {
			t.Fatal(err)
		}
		o1, err := nm.PushFrames(pcm[:2*WindowFrames])
		if err != nil {
			t.Fatal(err)
		}
		o2, err := nm.PushFrames(pcm[2*WindowFrames:])
		if err != nil {
			t.Fatal(err)
		}
		o3, err := nm.Flush()
		if err != nil {
			t.Fatal(err)
		}
		all := append(append(o1, o2...), o3...)
		last := all[len(all)-1]
		wantStart := uint64(r)
		wantEnd := uint64(n)
		wantWord, wantRMS, _, _, _ := computeNoiseTexture(pcm[2*r:2*n], 0)
		if last.SampleIndex != WindowFrames || last.WindowStart != wantStart || last.WindowEnd != wantEnd || last.Word != wantWord || last.RMS != wantRMS {
			t.Fatalf("broadband r=%d final obs=%s want SampleIndex=%d [%d,%d) Word=%v RMS=%g",
				r, noiseCausalEOFFormatObs(last), WindowFrames, wantStart, wantEnd, wantWord, wantRMS)
		}
	}
	for _, r := range []int{1, 255, 511} {
		n := 3072 + r
		pcm := broadband[:2*n]
		want := noiseCausalEOFExpectedObs(pcm, 0, 0)
		nm, err := NewNoiseMonitor(spectral.ModeCausal)
		if err != nil {
			t.Fatal(err)
		}
		o1, err := nm.PushFrames(pcm)
		if err != nil {
			t.Fatal(err)
		}
		o2, err := nm.Flush()
		if err != nil {
			t.Fatal(err)
		}
		noiseCausalEOFAssertObsEqual(t, append(o1, o2...), want)
	}
}

func TestNoiseCausalEOFChunkingPartialAndRepeatedFlush(t *testing.T) {
	for _, n := range []int{2049, 2559, 2560} {
		pcm := makeDeterministicStereo(n)
		raw := encodeStereoBytes(pcm)
		want := noiseCausalEOFExpectedObs(pcm, 0, 0)

		for _, chunkBytes := range []int{1, 7, 8, 511 * StereoFrameBytes, HopFrames * StereoFrameBytes, 1000*StereoFrameBytes + 3, len(raw)} {
			t.Run(fmt.Sprintf("n=%d/bytes=%d", n, chunkBytes), func(t *testing.T) {
				nm, err := NewNoiseMonitor(spectral.ModeCausal)
				if err != nil {
					t.Fatal(err)
				}
				var got []NoiseObservation
				for off := 0; off < len(raw); off += chunkBytes {
					end := min(len(raw), off+chunkBytes)
					o, err := nm.PushBytes(raw[off:end])
					if err != nil {
						t.Fatalf("PushBytes failed: %v", err)
					}
					got = append(got, o...)
				}
				tail, err := nm.Flush()
				if err != nil {
					t.Fatalf("Flush failed: %v", err)
				}
				noiseCausalEOFAssertObsEqual(t, append(got, tail...), want)

				again, err := nm.Flush()
				if err != nil || len(again) != 0 {
					t.Fatalf("second Flush got (%v, %v), want (empty, nil)", again, err)
				}
				third, err := nm.Flush()
				if err != nil || len(third) != 0 {
					t.Fatalf("third Flush got (%v, %v), want (empty, nil)", third, err)
				}
				if _, err := nm.PushFrames([]float32{0, 0}); !errors.Is(err, spectral.ErrStreamFlushed) {
					t.Fatalf("PushFrames after Flush got %v, want spectral.ErrStreamFlushed", err)
				}
			})
		}

		for _, chunkFrames := range []int{1, 3, 17, 511, 512, 777, n} {
			t.Run(fmt.Sprintf("n=%d/frames=%d", n, chunkFrames), func(t *testing.T) {
				nm, err := NewNoiseMonitor(spectral.ModeCausal)
				if err != nil {
					t.Fatal(err)
				}
				var got []NoiseObservation
				for off := 0; off < n; off += chunkFrames {
					end := min(n, off+chunkFrames)
					o, err := nm.PushFrames(pcm[2*off : 2*end])
					if err != nil {
						t.Fatalf("PushFrames failed: %v", err)
					}
					got = append(got, o...)
				}
				tail, err := nm.Flush()
				if err != nil {
					t.Fatal(err)
				}
				noiseCausalEOFAssertObsEqual(t, append(got, tail...), want)
			})
		}
	}

	emptyNM, _ := NewNoiseMonitor(spectral.ModeCausal)
	if _, err := emptyNM.Flush(); !errors.Is(err, spectral.ErrEmptyStream) {
		t.Fatalf("empty Flush got %v, want spectral.ErrEmptyStream", err)
	}

	raw2049 := encodeStereoBytes(makeDeterministicStereo(2049))
	for trailing := 1; trailing < StereoFrameBytes; trailing++ {
		nm, _ := NewNoiseMonitor(spectral.ModeCausal)
		if _, err := nm.PushBytes(raw2049); err != nil {
			t.Fatal(err)
		}
		if _, err := nm.PushBytes(make([]byte, trailing)); err != nil {
			t.Fatal(err)
		}
		if _, err := nm.PushFrames([]float32{0, 0}); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("trailing=%d PushFrames got %v, want ErrUnexpectedEOF", trailing, err)
		}
		if _, err := nm.Flush(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("trailing=%d Flush got %v, want ErrUnexpectedEOF", trailing, err)
		}
	}
}

func TestNoiseCausalEOFResetWindowAtDiscontinuityClipping(t *testing.T) {
	nm, err := NewNoiseMonitor(spectral.ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	loudPre := make([]float32, 3000*2)
	for i := range 3000 {
		loudPre[2*i] = 0.85 * float32(math.Sin(0.2*float64(i)))
		loudPre[2*i+1] = -0.85 * float32(math.Cos(0.2*float64(i)))
	}
	if _, err := nm.PushFrames(loudPre); err != nil {
		t.Fatal(err)
	}
	if _, err := nm.Flush(); err != nil {
		t.Fatal(err)
	}
	priorHops := nm.HopsEmitted()

	const baseAligned uint64 = 10000
	nm.ResetWindowAt(baseAligned)
	shortSeg := makeDeterministicStereo(513)
	o1, err := nm.PushFrames(shortSeg)
	if err != nil {
		t.Fatal(err)
	}
	o2, err := nm.Flush()
	if err != nil {
		t.Fatal(err)
	}
	noiseCausalEOFAssertObsEqual(t, append(o1, o2...), noiseCausalEOFExpectedObs(shortSeg, baseAligned, priorHops))
	priorHops = nm.HopsEmitted()

	nm.ResetWindowAt(baseAligned)
	clip2049 := noiseCausalEOFLeftOnlyClip(2049, 500)
	o1, err = nm.PushFrames(clip2049)
	if err != nil {
		t.Fatal(err)
	}
	o2, err = nm.Flush()
	if err != nil {
		t.Fatal(err)
	}
	noiseCausalEOFAssertObsEqual(t, append(o1, o2...), noiseCausalEOFExpectedObs(clip2049, baseAligned, priorHops))
	priorHops = nm.HopsEmitted()

	const baseUnaligned uint64 = 12345
	nm.ResetWindowAt(baseUnaligned)
	clip2561 := makeDeterministicStereo(2561)
	o1, err = nm.PushFrames(clip2561)
	if err != nil {
		t.Fatal(err)
	}
	o2, err = nm.Flush()
	if err != nil {
		t.Fatal(err)
	}
	noiseCausalEOFAssertObsEqual(t, append(o1, o2...), noiseCausalEOFExpectedObs(clip2561, baseUnaligned, priorHops))
}

func TestNoiseCausalEOFBoundedPeakHistoryAndCenteredInvariance(t *testing.T) {
	nm, err := NewNoiseMonitor(spectral.ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	const totalFrames = 40960
	pcm := makeDeterministicStereo(totalFrames)
	maxSpan := uint64(0)
	maxLen := 0
	maxCap := 0
	for off := 0; off < totalFrames; off += 333 {
		end := min(totalFrames, off+333)
		if _, err := nm.PushFrames(pcm[2*off : 2*end]); err != nil {
			t.Fatal(err)
		}
		span := nm.totalSamples - nm.bufStart
		if span > WindowFrames {
			t.Fatalf("post-drain causal retained span=%d exceeds WindowFrames=%d", span, WindowFrames)
		}
		if len(nm.buf) != int(span)*2 {
			t.Fatalf("buf len=%d != 2*span=%d", len(nm.buf), int(span)*2)
		}
		maxSpan = max(maxSpan, span)
		maxLen = max(maxLen, len(nm.buf))
		maxCap = max(maxCap, cap(nm.buf))
	}
	if maxSpan != WindowFrames || maxLen != WindowFrames*2 {
		t.Fatalf("unexpected retained history watermark: maxSpan=%d maxLen=%d", maxSpan, maxLen)
	}
	if maxCap > WindowFrames*8 {
		t.Fatalf("causal buf cap grew unexpectedly large: %d floats", maxCap)
	}
	if _, err := nm.Flush(); err != nil {
		t.Fatal(err)
	}
	if len(nm.buf) > WindowFrames*2 {
		t.Fatalf("post-flush buf len=%d exceeds %d", len(nm.buf), WindowFrames*2)
	}

	// Centered mode remains completely unchanged across boundary lengths.
	for _, n := range []int{1, 511, 512, 513, 2047, 2048, 2049, 2559, 2560} {
		t.Run(fmt.Sprintf("centered_%d", n), func(t *testing.T) {
			pcm := makeDeterministicStereo(n)
			cnm, err := NewNoiseMonitor(spectral.ModeCentered)
			if err != nil {
				t.Fatal(err)
			}
			o1, err := cnm.PushFrames(pcm)
			if err != nil {
				t.Fatal(err)
			}
			o2, err := cnm.Flush()
			if err != nil {
				t.Fatal(err)
			}
			got := append(o1, o2...)
			wantHops := n/HopFrames + 1
			if len(got) != wantHops {
				t.Fatalf("centered length=%d got %d obs, want %d", n, len(got), wantHops)
			}
			for h, o := range got {
				mid := h * HopFrames
				lo := max(0, mid-WindowFrames/2)
				hi := min(n, mid+WindowFrames/2)
				left := max(0, WindowFrames/2-mid)
				wantWord, wantRMS, wantPeak, wantRail, wantFloor := computeNoiseTexture(pcm[2*lo:2*hi], left)
				if o.Hop != uint64(h) ||
					o.SampleIndex != uint64(mid) ||
					o.WindowStart != uint64(lo) ||
					o.WindowEnd != uint64(hi) ||
					o.Word != wantWord ||
					o.RMS != wantRMS ||
					o.Peak != wantPeak ||
					o.NearRail != wantRail ||
					o.QuietFloor != wantFloor {
					t.Fatalf("centered length=%d hop=%d mismatch: got %s", n, h, noiseCausalEOFFormatObs(o))
				}
			}
		})
	}
}
