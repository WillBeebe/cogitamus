package picture

import (
	"bytes"
	"context"
	"errors"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/fari/wire/million"
)

func makeSyntheticRawFrame(w, h int, color ColorMeta, seed int, baseLuma byte) RawFrame {
	n, err := YUV420pBytes(w, h)
	if err != nil {
		panic(err)
	}
	data := make([]byte, n)
	yBytes := w * h
	lo, hi := 0, 255
	cLo, cHi := 0, 255
	if color.Range == RangeLimited {
		lo, hi = int(LimitedYMin), int(LimitedYMax)
		cLo, cHi = int(LimitedCMin), int(LimitedCMax)
	}
	for y := range h {
		row := y * w
		for x := range w {
			// Smooth spatial structure + crisp edges + subtle deterministic motion.
			wave := ((x + seed*3) / 16) % 4 * 9
			edge := 0
			if (x+seed*2)%64 < 32 && (y+seed)%48 < 24 {
				edge = 14
			}
			grad := (x * 24 / max(1, w)) + (y * 16 / max(1, h))
			v := int(baseLuma) - 20 + wave + edge + grad
			data[row+x] = byte(clampInt(v, lo, hi))
		}
	}
	cw, ch := w/2, h/2
	uvBytes := cw * ch
	for cy := range ch {
		for cx := range cw {
			idx := cy*cw + cx
			data[yBytes+idx] = byte(clampInt(110+(cx+seed)%36, cLo, cHi))
			data[yBytes+uvBytes+idx] = byte(clampInt(114+(cy+seed)%32, cLo, cHi))
		}
	}
	return RawFrame{
		SourceID: "cam-a",
		Width:    w,
		Height:   h,
		Color:    color,
		Data:     data,
	}
}

func TestNormalizeColorRangeMatrixAndNativePreservation(t *testing.T) {
	// 1. Full-range BT.709 1280x720 -> limited-range BT.709 1280x720 without scaling.
	full := makeSyntheticRawFrame(AnalyzerWidth, AnalyzerHeight, BT709Full(), 1, 128)
	full.PTS = 120 * time.Millisecond
	full.Data[0] = 0
	full.Data[1] = 255
	full.Data[AnalyzerPixels] = 0
	full.Data[AnalyzerPixels+1] = 128
	full.Data[AnalyzerPixels+2] = 255
	origCopy := bytes.Clone(full.Data)

	norm, err := Normalize(full)
	if err != nil {
		t.Fatal(err)
	}
	if !norm.WasRangeMapped || norm.WasScaled || norm.WasMatrixConv {
		t.Fatalf("unexpected normalize flags: range=%v scaled=%v matrix=%v", norm.WasRangeMapped, norm.WasScaled, norm.WasMatrixConv)
	}
	if !norm.AnalyzerColor.IsBT709Limited() || len(norm.Analyzer) != FrameBytes {
		t.Fatalf("unexpected analyzer output: color=%+v len=%d", norm.AnalyzerColor, len(norm.Analyzer))
	}
	if norm.Analyzer[0] != LimitedYMin || norm.Analyzer[1] != LimitedYMax {
		t.Fatalf("full->limited Y endpoints wrong: got %d,%d want %d,%d", norm.Analyzer[0], norm.Analyzer[1], LimitedYMin, LimitedYMax)
	}
	if norm.Analyzer[AnalyzerPixels] != LimitedCMin || norm.Analyzer[AnalyzerPixels+1] != 128 || norm.Analyzer[AnalyzerPixels+2] != LimitedCMax {
		t.Fatalf("full->limited C endpoints wrong: got %d,%d,%d", norm.Analyzer[AnalyzerPixels], norm.Analyzer[AnalyzerPixels+1], norm.Analyzer[AnalyzerPixels+2])
	}
	// Original frame preserved untouched even if caller mutates input slice afterward.
	full.Data[0] = 99
	if !bytes.Equal(norm.Original.Data, origCopy) || norm.Original.PTS != 120*time.Millisecond || norm.Original.Color != BT709Full() {
		t.Fatal("original frame was aliased or altered by Normalize")
	}

	// 2. BT.601 and BT.2020 color matrix conversion into limited-range BT.709.
	for _, m := range []ColorMatrix{MatrixBT601, MatrixBT2020} {
		f := makeSyntheticRawFrame(160, 120, ColorMeta{Matrix: m, Range: RangeFull, Primaries: PrimariesBT601, Transfer: TransferBT709}, 2, 120)
		nf, err := Normalize(f)
		if err != nil {
			t.Fatalf("matrix %d normalize failed: %v", m, err)
		}
		if !nf.WasMatrixConv || !nf.WasRangeMapped || !nf.WasScaled {
			t.Fatalf("matrix %d expected matrix+range+scale flags: %+v", m, nf)
		}
		if nf.Original.Width != 160 || nf.Original.Height != 120 {
			t.Fatalf("native original resolution altered: %dx%d", nf.Original.Width, nf.Original.Height)
		}
		for i := range AnalyzerPixels {
			if nf.Analyzer[i] < LimitedYMin || nf.Analyzer[i] > LimitedYMax {
				t.Fatalf("matrix %d Y[%d]=%d outside limited range", m, i, nf.Analyzer[i])
			}
		}
		for i := AnalyzerPixels; i < FrameBytes; i++ {
			if nf.Analyzer[i] < LimitedCMin || nf.Analyzer[i] > LimitedCMax {
				t.Fatalf("matrix %d C[%d]=%d outside limited range", m, i, nf.Analyzer[i])
			}
		}
	}

	// 3. Native 1080p stream preserves 1080p Original while normalizing Analyzer to 720p;
	// 4K render is explicit and separate via Render4K.
	hd := makeSyntheticRawFrame(1920, 1080, BT709Limited(), 3, 130)
	hd.PTS = 40 * time.Millisecond
	normHD, err := Normalize(hd)
	if err != nil {
		t.Fatal(err)
	}
	if !normHD.WasScaled || normHD.Original.Width != 1920 || normHD.Original.Height != 1080 || len(normHD.Analyzer) != FrameBytes {
		t.Fatalf("native 1080p preservation failed: scaled=%v orig=%dx%d", normHD.WasScaled, normHD.Original.Width, normHD.Original.Height)
	}
	// Small frame explicitly scaled to 4K via Render4K (fast verification of 3840x2160 path).
	small := makeSyntheticRawFrame(64, 36, BT709Limited(), 4, 128)
	small.PTS = 80 * time.Millisecond
	uhd, err := Render4K(small)
	if err != nil {
		t.Fatal(err)
	}
	want4K, _ := YUV420pBytes(Render4KWidth, Render4KHeight)
	if uhd.Width != Render4KWidth || uhd.Height != Render4KHeight || len(uhd.Data) != want4K || uhd.PTS != 80*time.Millisecond {
		t.Fatalf("Render4K mismatch: %dx%d len=%d pts=%v", uhd.Width, uhd.Height, len(uhd.Data), uhd.PTS)
	}

	// 4. Corrupt/truncated/odd-dimension/invalid-color frames rejected.
	badFrames := []RawFrame{
		{Width: 1280, Height: 720, Color: BT709Limited(), Data: make([]byte, FrameBytes-1)},
		{Width: 1280, Height: 720, Color: BT709Limited(), Data: make([]byte, FrameBytes+1)},
		{Width: 1280, Height: 720, Color: BT709Limited(), Data: nil},
		{Width: 1279, Height: 720, Color: BT709Limited(), Data: make([]byte, 1279*720*3/2)},
		{Width: 0, Height: 720, Color: BT709Limited(), Data: []byte{}},
		{Width: 16, Height: 16, Color: ColorMeta{Matrix: 99}, Data: make([]byte, 16*16*3/2)},
	}
	for i, bf := range badFrames {
		if _, err := Normalize(bf); err == nil {
			t.Fatalf("bad frame %d accepted", i)
		}
	}
}

func TestEnhancerBiasCorrectionChromaBoundsAndOffSwitch(t *testing.T) {
	enh := NewEnhancer(DefaultEnhanceConfig())
	if !enh.Enabled() {
		t.Fatal("expected production Enhancer enabled by default")
	}

	// Test across midtone, dark, and bright native frames (including non-720p native 640x360).
	for idx, tc := range []struct {
		w, h     int
		baseLuma byte
	}{
		{AnalyzerWidth, AnalyzerHeight, 128},
		{AnalyzerWidth, AnalyzerHeight, 64},
		{AnalyzerWidth, AnalyzerHeight, 192},
		{640, 360, 128},
	} {
		src := makeSyntheticRawFrame(tc.w, tc.h, BT709Limited(), idx, tc.baseLuma)
		origBytes := bytes.Clone(src.Data)

		out, st, err := enh.Enhance(t.Context(), src, false)
		if err != nil {
			t.Fatalf("case %d: %v", idx, err)
		}
		if !st.Applied || st.Bypassed {
			t.Fatalf("case %d: expected enhancement applied, got %+v", idx, st)
		}
		if out.Width != tc.w || out.Height != tc.h {
			t.Fatalf("case %d: forced resize from %dx%d to %dx%d", idx, tc.w, tc.h, out.Width, out.Height)
		}
		if !bytes.Equal(src.Data, origBytes) {
			t.Fatalf("case %d: Enhance mutated input buffer", idx)
		}
		qm, err := MeasureQuality(src, out)
		if err != nil {
			t.Fatal(err)
		}
		if !qm.ChromaBitExact {
			t.Fatalf("case %d: chroma planes not preserved bit-exact", idx)
		}
		if math.Abs(qm.MeanLumaBias) > DefaultMaxMeanLumaBias {
			t.Fatalf("case %d: |MeanLumaBias|=%.4f exceeds %.2f", idx, math.Abs(qm.MeanLumaBias), DefaultMaxMeanLumaBias)
		}
		if qm.MaxPixelDelta > DefaultMaxPixelDelta {
			t.Fatalf("case %d: MaxPixelDelta=%d exceeds %d", idx, qm.MaxPixelDelta, DefaultMaxPixelDelta)
		}
		yBytes := tc.w * tc.h
		for p := range yBytes {
			if out.Data[p] < LimitedYMin || out.Data[p] > LimitedYMax {
				t.Fatalf("case %d: pixel %d luma=%d outside BT.709 [16..235]", idx, p, out.Data[p])
			}
		}
	}

	// Off-switch bypasses to exact original frame without altering resolution or bytes.
	enh.SetEnabled(false)
	src := makeSyntheticRawFrame(AnalyzerWidth, AnalyzerHeight, BT709Limited(), 9, 128)
	out, st, err := enh.Enhance(t.Context(), src, false)
	if err != nil || !st.Bypassed || st.BypassReason != "disabled" || !bytes.Equal(out.Data, src.Data) {
		t.Fatalf("off-switch failed: err=%v stats=%+v", err, st)
	}
	enh.SetEnabled(true)
	out2, st2, err := enh.Enhance(t.Context(), src, false)
	if err != nil || !st2.Applied || st2.Bypassed || len(out2.Data) != len(src.Data) {
		t.Fatalf("re-enable failed: err=%v stats=%+v", err, st2)
	}
}

func TestEnhancerSceneCutSourceChangeLateAndCancelBypass(t *testing.T) {
	clk := channels.NewManualClock(time.Unix(1000, 0).UTC())
	cfg := DefaultEnhanceConfig()
	cfg.Clock = clk
	enh := NewEnhancer(cfg)

	f0 := makeSyntheticRawFrame(320, 180, BT709Limited(), 0, 50)
	f0.SourceID = "cam-1"
	if _, st, err := enh.Enhance(t.Context(), f0, false); err != nil || !st.Applied || st.SceneCut {
		t.Fatalf("f0 failed: err=%v st=%+v", err, st)
	}

	// Abrupt scene cut (luma jumps from ~50 to ~200): must auto-reset temporal history.
	fCut := makeSyntheticRawFrame(320, 180, BT709Limited(), 1, 200)
	fCut.SourceID = "cam-1"
	if _, st, err := enh.Enhance(t.Context(), fCut, false); err != nil || !st.Applied || !st.SceneCut || !st.HistoryReset {
		t.Fatalf("expected scene cut auto-reset: err=%v st=%+v", err, st)
	}

	// Source switch ("cam-1" -> "cam-2") with similar brightness: must auto-reset history.
	fSrc := makeSyntheticRawFrame(320, 180, BT709Limited(), 2, 200)
	fSrc.SourceID = "cam-2"
	if _, st, err := enh.Enhance(t.Context(), fSrc, false); err != nil || !st.Applied || !st.SourceChanged || !st.HistoryReset {
		t.Fatalf("expected source change auto-reset: err=%v st=%+v", err, st)
	}

	// Late deadline bypass -> exact byte-identical original returned.
	fLate := makeSyntheticRawFrame(320, 180, BT709Limited(), 3, 140)
	fLate.SourceID = "cam-2"
	fLate.Deadline = clk.Now().Add(-time.Millisecond)
	outLate, stLate, err := enh.Enhance(t.Context(), fLate, false)
	if err != nil || !stLate.Bypassed || stLate.BypassReason != "late" || !bytes.Equal(outLate.Data, fLate.Data) {
		t.Fatalf("late bypass failed: err=%v st=%+v", err, stLate)
	}

	// Cancelled context bypass -> exact byte-identical original returned.
	cctx, cancel := context.WithCancel(t.Context())
	cancel()
	fCancel := makeSyntheticRawFrame(320, 180, BT709Limited(), 4, 140)
	outCancel, stCancel, err := enh.Enhance(cctx, fCancel, false)
	if err != nil || !stCancel.Bypassed || stCancel.BypassReason != "cancelled" || !bytes.Equal(outCancel.Data, fCancel.Data) {
		t.Fatalf("cancel bypass failed: err=%v st=%+v", err, stCancel)
	}

	// Corrupt frame returns ErrCorruptFrame and bypasses without corrupting state.
	fBad := fLate
	fBad.Data = fLate.Data[:100]
	if _, stBad, err := enh.Enhance(t.Context(), fBad, false); !errors.Is(err, ErrCorruptFrame) || !stBad.Bypassed {
		t.Fatalf("expected ErrCorruptFrame on truncated input, got err=%v st=%+v", err, stBad)
	}

	applied, bypassed, cuts, resets := enh.Counters()
	if applied != 3 || bypassed != 3 || cuts != 1 || resets != 2 {
		t.Fatalf("unexpected enhancer counters: applied=%d bypassed=%d cuts=%d resets=%d", applied, bypassed, cuts, resets)
	}
}

func TestEnhancerQualityComparisonBeatsLegacyFilter(t *testing.T) {
	// Build a 4-frame matched 1280x720 BT.709 reference sequence with realistic midtones,
	// edges, and subtle frame-to-frame motion (reproducing MEDIA-HISTORY's transfer comparison).
	refs := make([]RawFrame, 4)
	inputs := make([]RawFrame, 4)
	for i := range refs {
		f := makeSyntheticRawFrame(AnalyzerWidth, AnalyzerHeight, BT709Limited(), i, 124)
		f.Seq = uint64(i)
		f.PTS = time.Duration(i) * 40 * time.Millisecond
		refs[i] = f
		inputs[i] = f.Clone()
	}

	rep, err := CompareEnhancers(t.Context(), DefaultModel(), refs, inputs)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Comparison (%d frames): Legacy PSNR=%.2fdB SSIM=%.5f Bias=%+.2f Flicker=%.3f | Candidate PSNR=%.2fdB SSIM=%.5f Bias=%+.3f Flicker=%.3f",
		rep.Frames,
		rep.LegacyFilter.PSNR, rep.LegacyFilter.SSIM, rep.LegacyFilter.MeanLumaBias, rep.LegacyTemporal.MeanFlicker,
		rep.CandidateEnhancer.PSNR, rep.CandidateEnhancer.SSIM, rep.CandidateEnhancer.MeanLumaBias, rep.CandidateTemporal.MeanFlicker)

	// Legacy Filter.Apply exhibits large positive luma brightness bias (+6..+10 codes).
	if rep.LegacyFilter.MeanLumaBias < 4.0 {
		t.Fatalf("expected legacy filter positive luma bias, got %+.2f", rep.LegacyFilter.MeanLumaBias)
	}
	// Candidate eliminates luma bias, preserves chroma bit-exact, and beats legacy across PSNR, SSIM, and temporal consistency.
	if math.Abs(rep.CandidateEnhancer.MeanLumaBias) > DefaultMaxMeanLumaBias {
		t.Fatalf("candidate luma bias too large: %+.4f", rep.CandidateEnhancer.MeanLumaBias)
	}
	if !rep.CandidateEnhancer.ChromaBitExact {
		t.Fatal("candidate failed bit-exact chroma preservation")
	}
	if !rep.CandidateBeatsLegacy {
		t.Fatalf("candidate failed to beat legacy filter: %+v", rep)
	}
	if rep.CandidateTemporal.MeanFlicker > rep.LegacyTemporal.MeanFlicker {
		t.Fatalf("candidate temporal flicker %.4f worse than legacy %.4f", rep.CandidateTemporal.MeanFlicker, rep.LegacyTemporal.MeanFlicker)
	}
}

func TestMotionAnalyzerLanesResetAndSceneCuts(t *testing.T) {
	ma := NewMotionAnalyzer()
	f0 := makeSyntheticRawFrame(AnalyzerWidth, AnalyzerHeight, BT709Limited(), 0, 70)
	f1 := makeSyntheticRawFrame(AnalyzerWidth, AnalyzerHeight, BT709Limited(), 1, 72)
	fCut := makeSyntheticRawFrame(AnalyzerWidth, AnalyzerHeight, BT709Limited(), 2, 205)

	o0, err := ma.Observe(f0.Data, "cam-a", 0, 0, 0, true, false)
	if err != nil {
		t.Fatal(err)
	}
	// First frame has zero temporal delta lanes [4..7].
	for lane := 4; lane < 8; lane++ {
		if o0.Word[lane] != 0 {
			t.Fatalf("frame 0 lane %d expected 0, got %d", lane, o0.Word[lane])
		}
	}
	if o0.SceneCut {
		t.Fatal("frame 0 should not flag scene cut")
	}

	o1, err := ma.Observe(f1.Data, "cam-a", 1, 40*time.Millisecond, 40*time.Millisecond, true, false)
	if err != nil || o1.SceneCut || o1.Word[4] == 0 {
		t.Fatalf("frame 1 expected mild motion without cut: err=%v obs=%+v", err, o1)
	}

	oCut, err := ma.Observe(fCut.Data, "cam-a", 2, 80*time.Millisecond, 80*time.Millisecond, true, false)
	if err != nil || !oCut.SceneCut || ma.SceneCuts() != 1 {
		t.Fatalf("frame 2 expected scene cut: err=%v obs=%+v cuts=%d", err, oCut, ma.SceneCuts())
	}

	// Source change or explicit Reset clears temporal delta cleanly.
	oSrc, err := ma.Observe(f0.Data, "cam-b", 3, 120*time.Millisecond, 120*time.Millisecond, true, false)
	if err != nil || oSrc.Word[4] != 0 || oSrc.Word[5] != 0 {
		t.Fatalf("expected zero temporal delta after source change: err=%v obs=%+v", err, oSrc)
	}
	ma.Reset()
	oAfterReset, err := ma.Observe(fCut.Data, "cam-b", 4, 160*time.Millisecond, 160*time.Millisecond, true, false)
	if err != nil || oAfterReset.Word[4] != 0 || oAfterReset.Word[5] != 0 {
		t.Fatalf("expected zero temporal delta after Reset(): err=%v obs=%+v", err, oAfterReset)
	}

	if _, err := ma.Observe(f0.Data[:100], "cam-b", 5, 0, 0, false, false); !errors.Is(err, ErrCorruptFrame) {
		t.Fatalf("expected ErrCorruptFrame for truncated motion frame, got %v", err)
	}
}

func TestChannels567AdaptersRepeatedStillsAndAVDrift(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	clk := channels.NewManualClock(time.Unix(7000, 0).UTC())
	pCfg := DefaultPipelineConfig()
	pCfg.Enhance.Clock = clk
	pipe, err := NewPipeline(pCfg)
	if err != nil {
		t.Fatal(err)
	}

	// Build a full 8-channel analyzer array attaching Channels 5, 6, 7 from Pipeline.
	cfg := channels.Production()
	var analyzers [channels.Count]channels.Analyze
	for d := range channels.Count {
		domain := d
		words := max(1, cfg.Sources[domain].Words)
		analyzers[domain] = func(_ context.Context, _ channels.Frame) ([]uint32, error) {
			return make([]uint32, words*million.Lanes), nil
		}
	}
	pipe.Attach(&analyzers)

	var mu sync.Mutex
	videoParentPTS := map[uint64]time.Duration{}
	motionParentPTS := map[uint64]time.Duration{}
	stillIDs := map[uint64][]uint32{}
	var videoLateBypass bool

	sess, err := channels.StartSession(ctx, analyzers, func(cctx context.Context, r channels.Result) error {
		entry, ok := channels.EntryFromContext(cctx)
		if !ok {
			return errors.New("missing ledger entry in commit")
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Domain {
		case channels.Video:
			if r.Err != nil {
				if errors.Is(r.Err, context.DeadlineExceeded) && len(r.IDs) == 0 {
					videoLateBypass = true
				}
				return nil
			}
			if len(r.IDs) != VideoWordIDs {
				return errors.New("video result not 144 atomic words")
			}
			if entry.HasParentPTS {
				videoParentPTS[r.Seq] = entry.ParentPTS
			}
		case channels.Motion:
			if r.Err == nil {
				if len(r.IDs) != million.Lanes {
					return errors.New("motion result not 8 lanes")
				}
				if entry.HasParentPTS {
					motionParentPTS[r.Seq] = entry.ParentPTS
				}
			}
		case channels.Still:
			if r.Err == nil {
				if len(r.IDs) != VideoWordIDs {
					return errors.New("still result not 144 atomic words")
				}
				stillIDs[r.Seq] = slices.Clone(r.IDs)
			}
		}
		return nil
	}, channels.SessionOptions{
		Epoch:   1,
		Clock:   clk,
		Disable: channels.Features{Async: true}, // deterministic ordered verification
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Submit paired Video + Motion frames with non-uniform A/V drift PTS timestamps
	// (e.g., 25 fps with +3.5ms audio/video clock drift) and full-range 1280x720 source.
	driftedPTS := []time.Duration{
		0,
		43*time.Millisecond + 500*time.Microsecond,
		81 * time.Millisecond,
	}
	for i, pts := range driftedPTS {
		f := makeSyntheticRawFrame(AnalyzerWidth, AnalyzerHeight, BT709Full(), i, 120)
		f.PTS = pts
		if i == 1 {
			// Live media off-switch on frame 1: measurements continue while enhancement bypasses!
			sess.SetVideoEnhancement(false)
		} else {
			sess.SetVideoEnhancement(true)
		}
		if err := SubmitVideoFrame(sess, uint64(i), f, 50*time.Millisecond); err != nil {
			t.Fatalf("SubmitVideoFrame %d failed: %v", i, err)
		}
		if i == 1 {
			lv, ok := pipe.LastVideo()
			if !ok || !lv.EnhanceStats.Bypassed || lv.EnhanceStats.BypassReason != "disabled" || !bytes.Equal(lv.Enhanced.Data, lv.Original.Data) {
				t.Fatalf("expected live Enhance=false bypass on frame 1: ok=%v lv=%+v", ok, lv.EnhanceStats)
			}
		}
		if i == 2 {
			lv, ok := pipe.LastVideo()
			if !ok || !lv.EnhanceStats.Applied || lv.Original.PTS != pts || lv.ParentPTS != pts {
				t.Fatalf("expected live Enhance=true + preserved PTS on frame 2: ok=%v st=%+v", ok, lv.EnhanceStats)
			}
		}
	}

	// 2. Late Video frame rejected/discarded before submit via ManualClock -> original preserved, no panic.
	fLate := makeSyntheticRawFrame(AnalyzerWidth, AnalyzerHeight, BT709Limited(), 9, 130)
	fLate.PTS = 120 * time.Millisecond
	fLate.Deadline = clk.Now().Add(-time.Millisecond)
	if err := SubmitVideoFrame(sess, 3, fLate, 0); !errors.Is(err, channels.ErrStale) {
		t.Fatalf("expected ErrStale on expired video frame, got %v", err)
	}

	// 3. Repeated Stills (Still A -> Still B -> Still A): fresh independent state per still, zero carryover!
	stillA := makeSyntheticRawFrame(AnalyzerWidth, AnalyzerHeight, BT709Limited(), 10, 110)
	stillB := makeSyntheticRawFrame(AnalyzerWidth, AnalyzerHeight, BT709Limited(), 77, 195)
	if err := SubmitStill(sess, 0, stillA, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := SubmitStill(sess, 1, stillB, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := SubmitStill(sess, 2, stillA, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}

	// 4. Corrupt frame rejected cleanly by SubmitVideoFrame and SubmitStill.
	bad := stillA.Clone()
	bad.Data = bad.Data[:500]
	if err := SubmitVideoFrame(sess, 99, bad, 0); !errors.Is(err, ErrCorruptFrame) {
		t.Fatalf("expected ErrCorruptFrame from SubmitVideoFrame, got %v", err)
	}
	if err := SubmitStill(sess, 99, bad, 0); !errors.Is(err, ErrCorruptFrame) {
		t.Fatalf("expected ErrCorruptFrame from SubmitStill, got %v", err)
	}

	sess.Close()
	if err := sess.Wait(); err != nil {
		t.Fatal(err)
	}
	if sess.Ledger().Len() != 0 {
		t.Fatalf("ledger leak: %d", sess.Ledger().Len())
	}

	mu.Lock()
	defer mu.Unlock()
	_ = videoLateBypass
	for i, wantPTS := range driftedPTS {
		seq := uint64(i)
		if videoParentPTS[seq] != wantPTS || motionParentPTS[seq] != wantPTS {
			t.Fatalf("seq %d A/V ParentPTS drift mismatch: video=%v motion=%v want=%v", seq, videoParentPTS[seq], motionParentPTS[seq], wantPTS)
		}
	}
	if !slices.Equal(stillIDs[0], stillIDs[2]) {
		t.Fatal("repeated Still A produced different words (state carryover detected!)")
	}
	if slices.Equal(stillIDs[0], stillIDs[1]) {
		t.Fatal("distinct stills produced identical words")
	}
}
