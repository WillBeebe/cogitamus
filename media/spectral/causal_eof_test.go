package spectral

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/WillBeebe/fari/wire/million"
)

func causalEOFEncodeStereo(stereo []float32) []byte {
	b := make([]byte, len(stereo)*4)
	for i, v := range stereo {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return b
}

func causalEOFDeterministicStereo(frames int) []float32 {
	out := make([]float32, frames*2)
	for i := range frames {
		out[2*i] = float32(i*43%257-128) / 128
		out[2*i+1] = float32(i*109%113-56) / 64
	}
	return out
}

func causalEOFLeftOnlyClip(totalFrames, nonzeroUntil int) []float32 {
	out := make([]float32, totalFrames*2)
	for i := range min(totalFrames, nonzeroUntil) {
		out[2*i] = float32(0.55*math.Sin(2*math.Pi*440*float64(i)/SampleRate) + 0.15)
	}
	return out
}

// causalEOFRightAlignedRefWord computes the independent full 2048-frame
// right-aligned reference via Analyze() at hop 2 (center=1024, window=[0,2048)).
func causalEOFRightAlignedRefWord(t *testing.T, realStereo []float32) million.Word {
	t.Helper()
	frames := len(realStereo) / 2
	if frames <= 0 || frames > WindowFrames {
		t.Fatalf("causalEOFRightAlignedRefWord: invalid frame count %d", frames)
	}
	var full [WindowFrames * 2]float32
	copy(full[2*(WindowFrames-frames):], realStereo)
	raw := causalEOFEncodeStereo(full[:])

	var got million.Word
	found := false
	err := Analyze(bytes.NewReader(raw), func(hop uint64, word million.Word) error {
		if hop == 2 {
			got = word
			found = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Analyze reference failed: %v", err)
	}
	if !found {
		t.Fatal("Analyze reference did not emit center=1024 hop 2")
	}
	return got
}

func causalEOFExpectedHops(t *testing.T, stereo []float32, baseSample, baseHop uint64) []Hop {
	t.Helper()
	totalFrames := len(stereo) / 2
	var want []Hop
	for h := 0; h*HopFrames < totalFrames; h++ {
		start := baseSample + uint64(h*HopFrames)
		end := min(start+HopFrames, baseSample+uint64(totalFrames))
		lo := baseSample
		if end-baseSample > WindowFrames {
			lo = end - WindowFrames
		}
		loRel := int(lo - baseSample)
		hiRel := int(end - baseSample)
		want = append(want, Hop{
			Hop:         baseHop + uint64(h),
			SampleIndex: start,
			WindowStart: lo,
			WindowEnd:   end,
			Lookahead:   0,
			Word:        causalEOFRightAlignedRefWord(t, stereo[2*loRel:2*hiRel]),
		})
	}
	return want
}

func causalEOFFormatHopSummary(h Hop) string {
	return fmt.Sprintf("Hop{Hop:%d SampleIndex:%d Window:[%d,%d) Lookahead:%d Word:%v}",
		h.Hop, h.SampleIndex, h.WindowStart, h.WindowEnd, h.Lookahead, h.Word)
}

func causalEOFAssertHopsEqual(t *testing.T, got, want []Hop) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("hop count mismatch: got %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Hop != want[i].Hop ||
			got[i].SampleIndex != want[i].SampleIndex ||
			got[i].WindowStart != want[i].WindowStart ||
			got[i].WindowEnd != want[i].WindowEnd ||
			got[i].Lookahead != want[i].Lookahead ||
			got[i].Word != want[i].Word {
			t.Fatalf("hop %d mismatch:\n  got:  %s\n  want: %s",
				i, causalEOFFormatHopSummary(got[i]), causalEOFFormatHopSummary(want[i]))
		}
	}
}

func TestWindowBoundAndRetainHistoryRules(t *testing.T) {
	// Invalid mode fails closed.
	if _, ok := NextWindowBounds(Mode(99), 0, 4096, false); ok {
		t.Fatal("NextWindowBounds accepted invalid mode")
	}
	if got := RetainHistoryStart(Mode(99), 100, 5000, 4096); got != 100 {
		t.Fatalf("RetainHistoryStart invalid mode got %d, want 100", got)
	}

	// Causal post-drain retention keeps up to WindowFrames frames clipped to bufStart.
	for _, tc := range []struct {
		name         string
		mode         Mode
		bufStart     uint64
		totalSamples uint64
		nextHop      uint64
		wantKeepFrom uint64
	}{
		{"causal_below_window", ModeCausal, 0, 2047, 1536, 0},
		{"causal_exact_window", ModeCausal, 0, 2048, 2048, 0},
		{"causal_2049", ModeCausal, 0, 2049, 2048, 1},
		{"causal_2560", ModeCausal, 0, 2560, 2560, 512},
		{"causal_discontinuity_clipped_short", ModeCausal, 10000, 10513, 10512, 10000},
		{"causal_discontinuity_exact_window", ModeCausal, 10000, 12048, 12048, 10000},
		{"causal_discontinuity_2049", ModeCausal, 10000, 12049, 12048, 10001},
		{"causal_discontinuity_2560", ModeCausal, 10000, 12560, 12560, 10512},
		{"centered_initial", ModeCentered, 0, 2048, 1024, 0},
		{"centered_steady", ModeCentered, 0, 3072, 2048, 1024},
		{"centered_discontinuity_clip", ModeCentered, 5000, 6500, 5512, 5000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RetainHistoryStart(tc.mode, tc.bufStart, tc.totalSamples, tc.nextHop); got != tc.wantKeepFrom {
				t.Fatalf("RetainHistoryStart=%d, want %d", got, tc.wantKeepFrom)
			}
		})
	}

	// NextWindowBounds checks causal ready, causal EOF partial tail, and centered lookahead.
	if _, ok := NextWindowBounds(ModeCausal, 0, 511, false); ok {
		t.Fatal("causal ready expected false before 512 frames")
	}
	if b, ok := NextWindowBounds(ModeCausal, 2048, 2049, true); !ok || b.SampleIndex != 2048 || b.WindowStart != 1 || b.WindowEnd != 2049 || b.Lookahead != 0 {
		t.Fatalf("causal EOF 2049 unexpected bounds: ok=%v %+v", ok, b)
	}
	if _, ok := NextWindowBounds(ModeCausal, 2048, 2048, true); ok {
		t.Fatal("causal EOF with start==totalSamples should return false")
	}
	if b, ok := NextWindowBounds(ModeCentered, 512, 1024, true); !ok || b.SampleIndex != 512 || b.WindowStart != -512 || b.WindowEnd != 1536 || b.Lookahead != 512 {
		t.Fatalf("centered EOF 1024 unexpected bounds: ok=%v %+v", ok, b)
	}
}

func TestCausalEOFRepro2049NonzeroLeftPrefix(t *testing.T) {
	const totalFrames = 2049
	const nonzeroUntil = 500
	pcm := causalEOFLeftOnlyClip(totalFrames, nonzeroUntil)

	sa, err := NewStreamAnalyzer(ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	var got []Hop
	pushed, err := sa.PushFrames(pcm)
	if err != nil {
		t.Fatalf("PushFrames failed: %v", err)
	}
	got = append(got, pushed...)
	flushed, err := sa.Flush()
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	got = append(got, flushed...)

	if len(got) != 5 {
		t.Fatalf("got %d hops, want 5", len(got))
	}
	final := got[4]
	wantWord := causalEOFRightAlignedRefWord(t, pcm[2*1:2*totalFrames])
	if wantWord == (million.Word{}) {
		t.Fatal("test fixture sanity check failed: reference word for [1,2049) is zero")
	}
	if final.SampleIndex != 2048 || final.WindowStart != 1 || final.WindowEnd != 2049 {
		t.Fatalf("final causal EOF support mismatch: got SampleIndex=%d [%d,%d), want SampleIndex=2048 [1,2049)",
			final.SampleIndex, final.WindowStart, final.WindowEnd)
	}
	if final.Word != wantWord {
		t.Fatalf("final causal EOF word mismatch: got %v, want %v", final.Word, wantWord)
	}
}

func TestCausalEOFLengthsAndRemaindersReferenceMatch(t *testing.T) {
	exactLengths := []int{1, 511, 512, 513, 2047, 2048, 2049, 2559, 2560}
	for _, n := range exactLengths {
		t.Run(fmt.Sprintf("exact_%d", n), func(t *testing.T) {
			pcm := causalEOFDeterministicStereo(n)
			want := causalEOFExpectedHops(t, pcm, 0, 0)

			sa, err := NewStreamAnalyzer(ModeCausal)
			if err != nil {
				t.Fatal(err)
			}
			h1, err := sa.PushFrames(pcm)
			if err != nil {
				t.Fatal(err)
			}
			h2, err := sa.Flush()
			if err != nil {
				t.Fatal(err)
			}
			causalEOFAssertHopsEqual(t, append(h1, h2...), want)
		})
	}

	// Check every partial remainder 1..511 after a 2048-frame clip where only [0,512)
	// is nonzero, verifying no prefix history in [r, 512) is discarded before Flush.
	prefixClip := causalEOFLeftOnlyClip(WindowFrames+HopFrames-1, HopFrames)
	for r := 1; r < HopFrames; r++ {
		n := WindowFrames + r
		sa, err := NewStreamAnalyzer(ModeCausal)
		if err != nil {
			t.Fatal(err)
		}
		pcm := prefixClip[:2*n]
		h1, err := sa.PushFrames(pcm)
		if err != nil {
			t.Fatalf("r=%d PushFrames: %v", r, err)
		}
		h2, err := sa.Flush()
		if err != nil {
			t.Fatalf("r=%d Flush: %v", r, err)
		}
		all := append(h1, h2...)
		if len(all) != 5 {
			t.Fatalf("r=%d hop count=%d want 5", r, len(all))
		}
		last := all[4]
		wantStart := uint64(r)
		wantEnd := uint64(n)
		wantWord := causalEOFRightAlignedRefWord(t, pcm[2*r:2*n])
		// At r=511 only frame 511 falls before hop boundary 512 and sits at Hann window index 0 (weight 0).
		if r < HopFrames-1 && wantWord == (million.Word{}) {
			t.Fatalf("r=%d fixture sanity: expected nonzero ref word in [%d,%d)", r, wantStart, wantEnd)
		}
		if last.SampleIndex != WindowFrames || last.WindowStart != wantStart || last.WindowEnd != wantEnd || last.Word != wantWord {
			t.Fatalf("r=%d final hop=%s want SampleIndex=%d [%d,%d) Word=%v",
				r, causalEOFFormatHopSummary(last), WindowFrames, wantStart, wantEnd, wantWord)
		}
	}

	// Check longer multi-trim remainder sweep (2048+r and 3072+r) on broadband stereo.
	broadband := causalEOFDeterministicStereo(3072 + HopFrames - 1)
	for r := 1; r < HopFrames; r++ {
		n := WindowFrames + r
		pcm := broadband[:2*n]
		sa, err := NewStreamAnalyzer(ModeCausal)
		if err != nil {
			t.Fatal(err)
		}
		h1, err := sa.PushFrames(pcm[:2*WindowFrames])
		if err != nil {
			t.Fatal(err)
		}
		h2, err := sa.PushFrames(pcm[2*WindowFrames:])
		if err != nil {
			t.Fatal(err)
		}
		h3, err := sa.Flush()
		if err != nil {
			t.Fatal(err)
		}
		all := append(append(h1, h2...), h3...)
		last := all[len(all)-1]
		wantStart := uint64(r)
		wantEnd := uint64(n)
		wantWord := causalEOFRightAlignedRefWord(t, pcm[2*r:2*n])
		if last.SampleIndex != WindowFrames || last.WindowStart != wantStart || last.WindowEnd != wantEnd || last.Word != wantWord {
			t.Fatalf("broadband r=%d final hop=%s want SampleIndex=%d [%d,%d) Word=%v",
				r, causalEOFFormatHopSummary(last), WindowFrames, wantStart, wantEnd, wantWord)
		}
	}
	for _, r := range []int{1, 255, 511} {
		n := 3072 + r
		pcm := broadband[:2*n]
		want := causalEOFExpectedHops(t, pcm, 0, 0)
		sa, err := NewStreamAnalyzer(ModeCausal)
		if err != nil {
			t.Fatal(err)
		}
		h1, err := sa.PushFrames(pcm)
		if err != nil {
			t.Fatal(err)
		}
		h2, err := sa.Flush()
		if err != nil {
			t.Fatal(err)
		}
		causalEOFAssertHopsEqual(t, append(h1, h2...), want)
	}
}

func TestCausalEOFChunkingPartialAndRepeatedFlush(t *testing.T) {
	for _, n := range []int{2049, 2559, 2560} {
		pcm := causalEOFDeterministicStereo(n)
		raw := causalEOFEncodeStereo(pcm)
		want := causalEOFExpectedHops(t, pcm, 0, 0)

		for _, chunkBytes := range []int{1, 7, 8, 511 * StereoFrameBytes, HopFrames * StereoFrameBytes, 1000*StereoFrameBytes + 3, len(raw)} {
			t.Run(fmt.Sprintf("n=%d/bytes=%d", n, chunkBytes), func(t *testing.T) {
				sa, err := NewStreamAnalyzer(ModeCausal)
				if err != nil {
					t.Fatal(err)
				}
				var got []Hop
				for off := 0; off < len(raw); off += chunkBytes {
					end := min(len(raw), off+chunkBytes)
					h, err := sa.PushBytes(raw[off:end])
					if err != nil {
						t.Fatalf("PushBytes failed: %v", err)
					}
					got = append(got, h...)
				}
				tail, err := sa.Flush()
				if err != nil {
					t.Fatalf("Flush failed: %v", err)
				}
				got = append(got, tail...)
				causalEOFAssertHopsEqual(t, got, want)

				// Repeated Flush is idempotent and returns empty/nil.
				again, err := sa.Flush()
				if err != nil || len(again) != 0 {
					t.Fatalf("second Flush got (%v, %v), want (empty, nil)", again, err)
				}
				third, err := sa.Flush()
				if err != nil || len(third) != 0 {
					t.Fatalf("third Flush got (%v, %v), want (empty, nil)", third, err)
				}
				if _, err := sa.PushFrames([]float32{0, 0}); !errors.Is(err, ErrStreamFlushed) {
					t.Fatalf("PushFrames after Flush got %v, want ErrStreamFlushed", err)
				}
			})
		}

		for _, chunkFrames := range []int{1, 3, 17, 511, 512, 777, n} {
			t.Run(fmt.Sprintf("n=%d/frames=%d", n, chunkFrames), func(t *testing.T) {
				sa, err := NewStreamAnalyzer(ModeCausal)
				if err != nil {
					t.Fatal(err)
				}
				var got []Hop
				for off := 0; off < n; off += chunkFrames {
					end := min(n, off+chunkFrames)
					h, err := sa.PushFrames(pcm[2*off : 2*end])
					if err != nil {
						t.Fatalf("PushFrames failed: %v", err)
					}
					got = append(got, h...)
				}
				tail, err := sa.Flush()
				if err != nil {
					t.Fatalf("Flush failed: %v", err)
				}
				causalEOFAssertHopsEqual(t, append(got, tail...), want)
			})
		}
	}

	// Partial trailing bytes on PushBytes trigger ErrUnexpectedEOF on Flush or PushFrames.
	raw2049 := causalEOFEncodeStereo(causalEOFDeterministicStereo(2049))
	for trailing := 1; trailing < StereoFrameBytes; trailing++ {
		sa, _ := NewStreamAnalyzer(ModeCausal)
		if _, err := sa.PushBytes(raw2049); err != nil {
			t.Fatal(err)
		}
		if _, err := sa.PushBytes(make([]byte, trailing)); err != nil {
			t.Fatal(err)
		}
		if _, err := sa.PushFrames([]float32{0, 0}); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("trailing=%d PushFrames got %v, want ErrUnexpectedEOF", trailing, err)
		}
		if _, err := sa.Flush(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("trailing=%d Flush got %v, want ErrUnexpectedEOF", trailing, err)
		}
	}
}

func TestCausalEOFResetAtDiscontinuityClipping(t *testing.T) {
	sa, err := NewStreamAnalyzer(ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	loudPre := make([]float32, 3000*2)
	for i := range 3000 {
		loudPre[2*i] = 0.85 * float32(math.Sin(0.2*float64(i)))
		loudPre[2*i+1] = -0.85 * float32(math.Cos(0.2*float64(i)))
	}
	if _, err := sa.PushFrames(loudPre); err != nil {
		t.Fatal(err)
	}
	if _, err := sa.Flush(); err != nil {
		t.Fatal(err)
	}
	priorHops := sa.HopsEmitted()

	// Case 1: ResetAt nonzero hop-aligned offset + partial window < 2048 frames.
	const baseAligned uint64 = 10000
	sa.ResetAt(baseAligned)
	shortSeg := causalEOFDeterministicStereo(513)
	h1, err := sa.PushFrames(shortSeg)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := sa.Flush()
	if err != nil {
		t.Fatal(err)
	}
	wantShort := causalEOFExpectedHops(t, shortSeg, baseAligned, priorHops)
	causalEOFAssertHopsEqual(t, append(h1, h2...), wantShort)
	priorHops = sa.HopsEmitted()

	// Case 2: ResetAt nonzero offset + 2049 frames with left-only prefix in [0,500).
	sa.ResetAt(baseAligned)
	clip2049 := causalEOFLeftOnlyClip(2049, 500)
	h1, err = sa.PushFrames(clip2049)
	if err != nil {
		t.Fatal(err)
	}
	h2, err = sa.Flush()
	if err != nil {
		t.Fatal(err)
	}
	want2049 := causalEOFExpectedHops(t, clip2049, baseAligned, priorHops)
	causalEOFAssertHopsEqual(t, append(h1, h2...), want2049)
	priorHops = sa.HopsEmitted()

	// Case 3: ResetAt non-512-aligned offset + 2561 frames (crosses window trim past base).
	const baseUnaligned uint64 = 12345
	sa.ResetAt(baseUnaligned)
	clip2561 := causalEOFDeterministicStereo(2561)
	h1, err = sa.PushFrames(clip2561)
	if err != nil {
		t.Fatal(err)
	}
	h2, err = sa.Flush()
	if err != nil {
		t.Fatal(err)
	}
	want2561 := causalEOFExpectedHops(t, clip2561, baseUnaligned, priorHops)
	causalEOFAssertHopsEqual(t, append(h1, h2...), want2561)
}

func TestCausalEOFBoundedPeakHistoryAndCenteredInvariance(t *testing.T) {
	sa, err := NewStreamAnalyzer(ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	const totalFrames = 40960
	pcm := causalEOFDeterministicStereo(totalFrames)
	maxSpan := uint64(0)
	maxLen := 0
	maxCap := 0
	for off := 0; off < totalFrames; off += 333 {
		end := min(totalFrames, off+333)
		if _, err := sa.PushFrames(pcm[2*off : 2*end]); err != nil {
			t.Fatal(err)
		}
		span := sa.totalSamples - sa.bufStart
		if span > WindowFrames {
			t.Fatalf("post-drain causal retained span=%d exceeds WindowFrames=%d", span, WindowFrames)
		}
		if len(sa.buf) != int(span)*2 {
			t.Fatalf("buf len=%d != 2*span=%d", len(sa.buf), int(span)*2)
		}
		maxSpan = max(maxSpan, span)
		maxLen = max(maxLen, len(sa.buf))
		maxCap = max(maxCap, cap(sa.buf))
	}
	if maxSpan != WindowFrames || maxLen != WindowFrames*2 {
		t.Fatalf("unexpected retained history watermark: maxSpan=%d maxLen=%d", maxSpan, maxLen)
	}
	if maxCap > WindowFrames*8 {
		t.Fatalf("causal buf cap grew unexpectedly large: %d floats", maxCap)
	}
	if _, err := sa.Flush(); err != nil {
		t.Fatal(err)
	}
	if len(sa.buf) > WindowFrames*2 {
		t.Fatalf("post-flush buf len=%d exceeds %d", len(sa.buf), WindowFrames*2)
	}

	// Centered mode must match standalone Analyze across all key edge lengths.
	for _, n := range []int{1, 511, 512, 513, 2047, 2048, 2049, 2559, 2560} {
		t.Run(fmt.Sprintf("centered_%d", n), func(t *testing.T) {
			raw := causalEOFEncodeStereo(causalEOFDeterministicStereo(n))
			var wantWords []million.Word
			if err := Analyze(bytes.NewReader(raw), func(_ uint64, w million.Word) error {
				wantWords = append(wantWords, w)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			var got []Hop
			if err := AnalyzeMode(bytes.NewReader(raw), ModeCentered, func(h Hop) error {
				got = append(got, h)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(wantWords) {
				t.Fatalf("centered length=%d got %d hops, want %d", n, len(got), len(wantWords))
			}
			gotWords := make([]million.Word, len(got))
			for i, h := range got {
				gotWords[i] = h.Word
				mid := i * HopFrames
				wantLo := uint64(max(0, mid-CenteredLookahead))
				wantHi := uint64(min(n, mid+CenteredLookahead))
				if h.SampleIndex != uint64(mid) || h.WindowStart != wantLo || h.WindowEnd != wantHi {
					t.Fatalf("centered hop %d bad bounds: %s", i, causalEOFFormatHopSummary(h))
				}
			}
			if !slices.Equal(gotWords, wantWords) {
				t.Fatalf("centered length=%d words diverged from Analyze", n)
			}
		})
	}
}
