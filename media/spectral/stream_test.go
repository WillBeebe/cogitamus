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
	"testing/iotest"
	"time"

	"github.com/WillBeebe/fari/wire/million"
)

func collectCenteredRef(t *testing.T, raw []byte) []million.Word {
	t.Helper()
	var ref []million.Word
	if err := Analyze(bytes.NewReader(raw), func(hop uint64, w million.Word) error {
		if hop != uint64(len(ref)) {
			t.Fatalf("unexpected ref hop %d", hop)
		}
		ref = append(ref, w)
		return nil
	}); err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	return ref
}

func bytesToStereoFloat32(raw []byte) []float32 {
	out := make([]float32, len(raw)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
	}
	return out
}

func TestStreamCenteredBitIdentical(t *testing.T) {
	lengths := []int{1, 511, 512, 513, 1023, 1024, 1025, 1536, 2047, 2048, 2049, 2309, 44100}
	for _, n := range lengths {
		t.Run(fmt.Sprintf("len=%d", n), func(t *testing.T) {
			raw := testStereo(n)
			want := collectCenteredRef(t, raw)

			for _, chunkBytes := range []int{len(raw), hopSize * StereoFrameBytes, StereoFrameBytes, 7, 1} {
				sa, err := NewStreamAnalyzer(ModeCentered)
				if err != nil {
					t.Fatal(err)
				}
				if sa.Lookahead() != CenteredLookahead || sa.Mode() != ModeCentered {
					t.Fatalf("unexpected mode/lookahead: %v / %d", sa.Mode(), sa.Lookahead())
				}
				var got []million.Word
				var hops []Hop
				for off := 0; off < len(raw); off += chunkBytes {
					end := min(len(raw), off+chunkBytes)
					emitted, err := sa.PushBytes(raw[off:end])
					if err != nil {
						t.Fatalf("chunk=%d PushBytes failed: %v", chunkBytes, err)
					}
					for _, h := range emitted {
						got = append(got, h.Word)
						hops = append(hops, h)
					}
				}
				tail, err := sa.Flush()
				if err != nil {
					t.Fatalf("chunk=%d Flush failed: %v", chunkBytes, err)
				}
				for _, h := range tail {
					got = append(got, h.Word)
					hops = append(hops, h)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("chunk=%d centered mismatch:\ngot  %v\nwant %v", chunkBytes, got, want)
				}
				for idx, h := range hops {
					if h.Hop != uint64(idx) || h.SampleIndex != uint64(idx)*HopFrames {
						t.Fatalf("chunk=%d bad sample tracking at %d: %+v", chunkBytes, idx, h)
					}
				}
				if sa.SamplesPushed() != uint64(n) || sa.HopsEmitted() != uint64(len(want)) {
					t.Fatalf("counters mismatch: samples=%d/%d hops=%d/%d", sa.SamplesPushed(), n, sa.HopsEmitted(), len(want))
				}
			}

			// Also verify PushFrames matches bit-for-bit.
			sa, err := NewStreamAnalyzer(ModeCentered)
			if err != nil {
				t.Fatal(err)
			}
			f32 := bytesToStereoFloat32(raw)
			emitted, err := sa.PushFrames(f32)
			if err != nil {
				t.Fatal(err)
			}
			tail, err := sa.Flush()
			if err != nil {
				t.Fatal(err)
			}
			all := append(emitted, tail...)
			got := make([]million.Word, len(all))
			for i, h := range all {
				got[i] = h.Word
			}
			if !slices.Equal(got, want) {
				t.Fatalf("PushFrames mismatch: got %v want %v", got, want)
			}
		})
	}
}

func TestStreamCenteredLookaheadAndEOF(t *testing.T) {
	raw := testStereo(2048)
	sa, err := NewStreamAnalyzer(ModeCentered)
	if err != nil {
		t.Fatal(err)
	}
	// First 512 frames: insufficient lookahead (< 1024).
	hops, err := sa.PushBytes(raw[:512*8])
	if err != nil || len(hops) != 0 {
		t.Fatalf("expected 0 hops before 1024 lookahead, got %d, %v", len(hops), err)
	}
	// Next 512 frames (total 1024): hop 0 becomes ready with 1024 lookahead!
	hops, err = sa.PushBytes(raw[512*8 : 1024*8])
	if err != nil || len(hops) != 1 {
		t.Fatalf("expected 1 hop at 1024 frames, got %d, %v", len(hops), err)
	}
	if hops[0].SampleIndex != 0 || hops[0].WindowStart != 0 || hops[0].WindowEnd != 1024 || hops[0].Lookahead != 1024 {
		t.Fatalf("unexpected centered hop 0 metadata: %+v", hops[0])
	}
	if sa.Mode().LookaheadDuration() != time.Duration(1024)*time.Second/SampleRate {
		t.Fatalf("unexpected lookahead duration: %v", sa.Mode().LookaheadDuration())
	}
}

func TestStreamCausalZeroLookaheadAndComparison(t *testing.T) {
	// Construct 4096 frames: silence for [0..1024), strong burst in [1024..4096).
	// ModeCentered sees the future burst at hop 0 (center=0, window [-1024..1024))
	// and hop 1 (center=512, window [-512..1536)), whereas ModeCausal has ZERO
	// future lookahead so hops 0 and 1 stay silent!
	pcm := make([]float32, 4096*2)
	for i := 1024; i < 4096; i++ {
		v := float32(0.6 * math.Sin(2*math.Pi*1000*float64(i)/SampleRate))
		pcm[2*i] = v
		pcm[2*i+1] = v
	}

	causal, err := NewStreamAnalyzer(ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	if causal.Lookahead() != 0 || causal.Mode().LookaheadDuration() != 0 {
		t.Fatalf("expected 0 causal lookahead, got %d / %v", causal.Lookahead(), causal.Mode().LookaheadDuration())
	}

	// Push 512 frames at a time: each push immediately emits 1 hop with 0 future delay.
	var causalHops []Hop
	for h := 0; h < 8; h++ {
		emitted, err := causal.PushFrames(pcm[h*512*2 : (h+1)*512*2])
		if err != nil {
			t.Fatal(err)
		}
		if len(emitted) != 1 {
			t.Fatalf("hop %d: expected immediate 1 causal hop, got %d", h, len(emitted))
		}
		got := emitted[0]
		if got.Hop != uint64(h) || got.SampleIndex != uint64(h)*512 || got.WindowEnd != uint64(h+1)*512 || got.Lookahead != 0 {
			t.Fatalf("hop %d bad causal metadata: %+v", h, got)
		}
		causalHops = append(causalHops, got)
	}
	tail, err := causal.Flush()
	if err != nil || len(tail) != 0 {
		t.Fatalf("expected 0 extra tail hops after exact 512-frame boundary, got %d, %v", len(tail), err)
	}

	// Hops 0 and 1 in causal mode only saw [0..512) and [0..1024) which are pure silence.
	if causalHops[0].Word != (million.Word{}) || causalHops[1].Word != (million.Word{}) {
		t.Fatalf("causal leaked future burst into silent prefix: hop0=%v hop1=%v", causalHops[0].Word, causalHops[1].Word)
	}
	// Hop 2 ([1024..1536)) immediately observes the burst!
	if causalHops[2].Word == (million.Word{}) {
		t.Fatal("causal missed burst at hop 2")
	}

	// Centered mode has 1024-sample lookahead so hop 1 (center=512, window up to 1536) sees the burst early.
	centered, err := NewStreamAnalyzer(ModeCentered)
	if err != nil {
		t.Fatal(err)
	}
	cHops, err := centered.PushFrames(pcm)
	if err != nil {
		t.Fatal(err)
	}
	cTail, err := centered.Flush()
	if err != nil {
		t.Fatal(err)
	}
	cHops = append(cHops, cTail...)
	if cHops[1].Word == (million.Word{}) {
		t.Fatal("centered mode hop 1 should include [1024..1536) lookahead")
	}

	// Once steady state is reached in [1024..4096), both causal (hop 6: [1536..3584))
	// and centered (hop 5: [1536..3584)) analyze the EXACT same 2048-frame steady tone!
	if causalHops[6].Word != cHops[5].Word {
		t.Fatalf("same steady 2048-frame window should match: causal[6]=%v centered[5]=%v", causalHops[6].Word, cHops[5].Word)
	}

	// Verify causal partial trailing flush (e.g., 513 frames -> 2 hops, 1 frame -> 1 hop).
	for _, tc := range []struct {
		frames int
		want   int
	}{
		{1, 1}, {511, 1}, {512, 1}, {513, 2}, {1024, 2}, {1025, 3},
	} {
		sa, _ := NewStreamAnalyzer(ModeCausal)
		h1, err := sa.PushBytes(testStereo(tc.frames))
		if err != nil {
			t.Fatal(err)
		}
		h2, err := sa.Flush()
		if err != nil {
			t.Fatal(err)
		}
		if len(h1)+len(h2) != tc.want {
			t.Fatalf("causal frames=%d: got %d hops, want %d", tc.frames, len(h1)+len(h2), tc.want)
		}
	}
}

func TestStreamResetAndResetAt(t *testing.T) {
	sa, err := NewStreamAnalyzer(ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	loud := make([]float32, 2048*2)
	for i := range loud {
		loud[i] = 0.7 * float32(math.Sin(0.1*float64(i)))
	}
	if _, err := sa.PushFrames(loud); err != nil {
		t.Fatal(err)
	}
	if _, err := sa.Flush(); err != nil {
		t.Fatal(err)
	}
	// Reset clears all state and allows clean reuse.
	sa.Reset()
	if sa.SamplesPushed() != 0 || sa.HopsEmitted() != 0 || sa.NextSampleIndex() != 0 {
		t.Fatalf("Reset did not zero counters")
	}
	silent := make([]float32, 512*2)
	hops, err := sa.PushFrames(silent)
	if err != nil || len(hops) != 1 || hops[0].Word != (million.Word{}) || hops[0].Hop != 0 {
		t.Fatalf("Reset leaked previous audio: hops=%+v err=%v", hops, err)
	}

	// ResetAt jumps across a gap cleanly without bleeding old window energy into new hops.
	if _, err := sa.PushFrames(loud); err != nil {
		t.Fatal(err)
	}
	sa.ResetAt(4096)
	if sa.SamplesPushed() != 4096 || sa.NextSampleIndex() != 4096 {
		t.Fatalf("ResetAt failed to align sample index: pushed=%d next=%d", sa.SamplesPushed(), sa.NextSampleIndex())
	}
	hops, err = sa.PushFrames(silent)
	if err != nil || len(hops) != 1 {
		t.Fatalf("post-gap push failed: %v", err)
	}
	if hops[0].SampleIndex != 4096 || hops[0].Word != (million.Word{}) {
		t.Fatalf("post-gap hop leaked history or misaligned index: %+v", hops[0])
	}
}

func TestAnalyzeModeAndErrors(t *testing.T) {
	raw := testStereo(2309)
	want := collectCenteredRef(t, raw)

	for name, r := range map[string]io.Reader{
		"contiguous":   bytes.NewReader(raw),
		"fragmented":   iotest.OneByteReader(bytes.NewReader(raw)),
		"data_and_eof": iotest.DataErrReader(bytes.NewReader(raw)),
	} {
		t.Run(name, func(t *testing.T) {
			var got []million.Word
			err := AnalyzeMode(r, ModeCentered, func(h Hop) error {
				got = append(got, h.Word)
				return nil
			})
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("AnalyzeMode %s mismatch: %v", name, err)
			}
		})
	}

	if _, err := NewStreamAnalyzer(Mode(99)); !errors.Is(err, ErrInvalidMode) {
		t.Fatalf("expected ErrInvalidMode, got %v", err)
	}
	sa, _ := NewStreamAnalyzer(ModeCentered)
	if _, err := sa.Flush(); !errors.Is(err, ErrEmptyStream) {
		t.Fatalf("expected ErrEmptyStream, got %v", err)
	}
	if _, err := sa.PushBytes([]byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := sa.PushFrames([]float32{0, 0}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected ErrUnexpectedEOF on unaligned remainder, got %v", err)
	}
	if _, err := sa.Flush(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected ErrUnexpectedEOF on partial flush, got %v", err)
	}

	sa.Reset()
	if _, err := sa.PushFrames([]float32{0}); err == nil {
		t.Fatal("accepted odd stereo float32 slice")
	}
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		if _, err := sa.PushFrames([]float32{0, bad}); err == nil {
			t.Fatalf("accepted non-finite float32 %v", bad)
		}
		var b [8]byte
		binary.LittleEndian.PutUint32(b[4:], math.Float32bits(bad))
		if _, err := sa.PushBytes(b[:]); err == nil {
			t.Fatalf("accepted non-finite bytes %v", bad)
		}
	}

	if _, err := sa.PushFrames(make([]float32, 512*2)); err != nil {
		t.Fatal(err)
	}
	if _, err := sa.Flush(); err != nil {
		t.Fatal(err)
	}
	// Idempotent second Flush returns nil; pushing after Flush requires Reset.
	if h, err := sa.Flush(); err != nil || len(h) != 0 {
		t.Fatalf("second Flush got %v, %v", h, err)
	}
	if _, err := sa.PushFrames([]float32{0, 0}); !errors.Is(err, ErrStreamFlushed) {
		t.Fatalf("expected ErrStreamFlushed, got %v", err)
	}

	stop := errors.New("stop")
	if err := AnalyzeMode(failedBlock{stop}, ModeCausal, func(Hop) error {
		t.Fatal("emitted failed block")
		return nil
	}); !errors.Is(err, stop) {
		t.Fatalf("expected stop, got %v", err)
	}
}
