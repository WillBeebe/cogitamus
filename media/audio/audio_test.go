package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/fari/wire/million"
)

func encodeStereoBytes(stereo []float32) []byte {
	b := make([]byte, len(stereo)*4)
	for i, v := range stereo {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return b
}

func makeDeterministicStereo(frames int) []float32 {
	out := make([]float32, frames*2)
	for i := range frames {
		out[2*i] = float32(i*43%257-128) / 128
		out[2*i+1] = float32(i*109%113-56) / 64
	}
	return out
}

func makeSineStereo(frames int, freq, amp float64) []float32 {
	out := make([]float32, frames*2)
	for i := range frames {
		v := float32(amp * math.Sin(2*math.Pi*freq*float64(i)/SampleRate))
		out[2*i] = v
		out[2*i+1] = v
	}
	return out
}

func addWhiteNoise(dst []float32, seed uint64, rms float64) {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	// Uniform[-sqrt(3)*rms, +sqrt(3)*rms] has exact variance rms^2.
	scale := math.Sqrt(3.0) * rms
	for i := range dst {
		dst[i] += float32((rng.Float64()*2 - 1) * scale)
	}
}

func squaredError(a, b []float32) float64 {
	var sum float64
	for i := range a {
		d := float64(a[i]) - float64(b[i])
		sum += d * d
	}
	return sum / float64(max(1, len(a)))
}

func TestChannel4NoiseTextureAndAlignment(t *testing.T) {
	frames := WindowFrames + HopFrames + 1
	stereo := make([]float32, frames*2)
	for i := range frames {
		v := float32(0.5)
		if i >= WindowFrames {
			v = -1.0
		}
		stereo[2*i] = v
		stereo[2*i+1] = -v
	}
	raw := encodeStereoBytes(stereo)

	for _, chunkBytes := range []int{len(raw), HopFrames * StereoFrameBytes, 7, 1} {
		nm, err := NewNoiseMonitor(spectral.ModeCentered)
		if err != nil {
			t.Fatal(err)
		}
		var obs []NoiseObservation
		for off := 0; off < len(raw); off += chunkBytes {
			end := min(len(raw), off+chunkBytes)
			got, err := nm.PushBytes(raw[off:end])
			if err != nil {
				t.Fatalf("chunk=%d PushBytes failed: %v", chunkBytes, err)
			}
			obs = append(obs, got...)
		}
		tail, err := nm.Flush()
		if err != nil {
			t.Fatalf("chunk=%d Flush failed: %v", chunkBytes, err)
		}
		obs = append(obs, tail...)

		wantHops := frames/HopFrames + 1
		if len(obs) != wantHops {
			t.Fatalf("chunk=%d got %d hops, want %d", chunkBytes, len(obs), wantHops)
		}
		for h, o := range obs {
			mid := h * HopFrames
			lo := max(0, mid-WindowFrames/2)
			hi := min(frames, mid+WindowFrames/2)
			left := max(0, WindowFrames/2-mid)
			wantWord, _, _, _, _ := computeNoiseTexture(stereo[2*lo:2*hi], left)
			if o.Word != wantWord {
				t.Fatalf("chunk=%d hop=%d word=%v want=%v", chunkBytes, h, o.Word, wantWord)
			}
			if o.Hop != uint64(h) || o.SampleIndex != uint64(mid) || !o.HasParentPTS || o.ParentPTS != SampleIndexToPTS(uint64(mid), SampleRate) {
				t.Fatalf("chunk=%d hop=%d bad alignment metadata: %+v", chunkBytes, h, o)
			}
			if h == 0 {
				// First window has constant +0.5/-0.5, zero sign changes, zero rail.
				if o.Word[0] != 500000 || o.Word[1] != 500000 || o.Word[2] != 500000 || o.Word[5] != 0 || o.Word[7] != 500000 {
					t.Fatalf("unexpected first-window noise word: %v", o.Word)
				}
			}
		}
	}
}

func TestCausalVsCenteredNoiseAndDelay(t *testing.T) {
	pcm := make([]float32, 4096*2)
	for i := 1024; i < 4096; i++ {
		v := float32(0.55 * math.Sin(2*math.Pi*880*float64(i)/SampleRate))
		pcm[2*i] = v
		pcm[2*i+1] = v
	}

	causal, err := NewNoiseMonitor(spectral.ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	centered, err := NewNoiseMonitor(spectral.ModeCentered)
	if err != nil {
		t.Fatal(err)
	}
	if causal.Lookahead() != 0 || centered.Lookahead() != 1024 {
		t.Fatalf("unexpected lookaheads: causal=%d centered=%d", causal.Lookahead(), centered.Lookahead())
	}

	var causalObs []NoiseObservation
	for h := 0; h < 8; h++ {
		got, err := causal.PushFrames(pcm[h*HopFrames*2 : (h+1)*HopFrames*2])
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Lookahead != 0 {
			t.Fatalf("causal hop %d expected immediate 0-lookahead emission, got %+v", h, got)
		}
		causalObs = append(causalObs, got[0])
	}
	if causalObs[0].Word != (million.Word{}) || causalObs[1].Word != (million.Word{}) {
		t.Fatalf("causal leaked future burst into silent prefix: hop0=%v hop1=%v", causalObs[0].Word, causalObs[1].Word)
	}
	if causalObs[2].Word == (million.Word{}) {
		t.Fatal("causal missed burst at hop 2")
	}

	centeredObs, err := centered.PushFrames(pcm)
	if err != nil {
		t.Fatal(err)
	}
	cTail, err := centered.Flush()
	if err != nil {
		t.Fatal(err)
	}
	centeredObs = append(centeredObs, cTail...)
	if centeredObs[1].Word == (million.Word{}) {
		t.Fatal("centered hop 1 should anticipate [1024..1536) via 1024-sample lookahead")
	}

	pCausal, _ := NewPipeline(DefaultConfig())
	ccfg := DefaultConfig()
	ccfg.Mode = spectral.ModeCentered
	pCentered, _ := NewPipeline(ccfg)
	if pCausal.AddedDelaySamples() != 0 || pCausal.AddedDelay() != 0 {
		t.Fatalf("expected 0 causal added delay, got %d / %v", pCausal.AddedDelaySamples(), pCausal.AddedDelay())
	}
	if pCentered.AddedDelaySamples() != 1024 || pCentered.AddedDelay() == 0 {
		t.Fatalf("expected 1024 centered added delay, got %d / %v", pCentered.AddedDelaySamples(), pCentered.AddedDelay())
	}
}

func TestSilenceNoFalseQuietRefAndZeroEdits(t *testing.T) {
	nm, err := NewNoiseMonitor(spectral.ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRestorer(DefaultRestoreConfig())
	if err != nil {
		t.Fatal(err)
	}
	silence := make([]float32, HopFrames*10*2)
	obs, err := nm.PushFrames(silence)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range obs {
		if o.Word != (million.Word{}) {
			t.Fatalf("non-zero noise word for pure silence: %v", o.Word)
		}
	}
	if _, ok := nm.QuietRef(); ok {
		t.Fatal("digital silence must not verify a QuietReference")
	}

	out, stats, err := r.Restore(context.Background(), silence, nil)
	if err != nil || stats.Denoised || stats.ClippedRepaired != 0 || !slices.Equal(out, silence) {
		t.Fatalf("silence altered: stats=%+v err=%v", stats, err)
	}
}

func TestLoudOpeningWithoutQuietRefAndDynamicMidStreamQuietRef(t *testing.T) {
	nm, err := NewNoiseMonitor(spectral.ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRestorer(DefaultRestoreConfig())
	if err != nil {
		t.Fatal(err)
	}

	// Simulate 520 loud opening hops (exceeding Recording B's 495 opening windows)
	// with no quiet passage and moderate background hiss (-46 dBFS).
	loudHops := 520
	noiseRMS := math.Pow(10, -46.0/20.0)
	loudClean := makeSineStereo(loudHops*HopFrames, 440, 0.70)
	addWhiteNoise(loudClean, 77, noiseRMS)
	loudClipped := slices.Clone(loudClean)
	for i := range loudClipped {
		if loudClipped[i] > 0.50 {
			loudClipped[i] = 0.50
		} else if loudClipped[i] < -0.50 {
			loudClipped[i] = -0.50
		}
	}

	obs, err := nm.PushFrames(loudClipped[:500*HopFrames*2])
	if err != nil {
		t.Fatal(err)
	}
	if len(obs) != 500 {
		t.Fatalf("expected 500 live noise observations, got %d", len(obs))
	}
	if _, ok := nm.QuietRef(); ok {
		t.Fatal("loud opening must not yield a verified QuietReference")
	}

	// Without QuietReference, Restorer cleanly skips denoising while STILL repairing clipping!
	restoredOpen, statsOpen, err := r.Restore(context.Background(), loudClipped[:16*HopFrames*2], nil)
	if err != nil {
		t.Fatal(err)
	}
	if statsOpen.Bypassed || statsOpen.Denoised || statsOpen.ClippedRepaired == 0 {
		t.Fatalf("loud opening should skip denoising and retain clipping repair: %+v", statsOpen)
	}
	mseBefore := squaredError(loudClipped[:16*HopFrames*2], loudClean[:16*HopFrames*2])
	mseAfter := squaredError(restoredOpen, loudClean[:16*HopFrames*2])
	if mseAfter >= mseBefore {
		t.Fatalf("clipping repair on loud opening failed to reduce squared error: before=%g after=%g", mseBefore, mseAfter)
	}

	// Now a dynamic quiet passage (8 hops of -46 dBFS noise) arrives later in the same stream.
	quietMid := make([]float32, 8*HopFrames*2)
	addWhiteNoise(quietMid, 99, noiseRMS)
	if _, err := nm.PushFrames(quietMid); err != nil {
		t.Fatal(err)
	}
	qref, ok := nm.QuietRef()
	if !ok || !qref.Verified {
		t.Fatal("expected dynamically detected QuietReference from mid-stream quiet passage")
	}
	if math.Abs(qref.DB-(-46.0)) > 2.0 {
		t.Fatalf("unexpected QuietReference dB: got %.2f dB, want ~-46 dB", qref.DB)
	}

	// Subsequent noisy tone + quiet gap now gets denoised using the dynamically verified QuietReference.
	noisyTone := makeSineStereo(16*HopFrames, 880, 0.35)
	addWhiteNoise(noisyTone, 123, noiseRMS)
	restoredLater, statsLater, err := r.Restore(context.Background(), noisyTone, &qref)
	if err != nil {
		t.Fatal(err)
	}
	if !statsLater.Denoised || len(restoredLater) != len(noisyTone) {
		t.Fatalf("expected denoising after dynamic QuietReference: %+v", statsLater)
	}
}

func TestKnownClippingRecallMSEAndUnaffectedSamples(t *testing.T) {
	frames := 24 * HopFrames
	clean := make([]float32, frames*2)
	for i := range frames {
		tSec := float64(i) / SampleRate
		// Complex multi-tone below -1.0 dBTP peak (~0.84) clipped hard at +/-0.55.
		v := 0.50*math.Sin(2*math.Pi*330*tSec) + 0.34*math.Sin(2*math.Pi*770*tSec+0.4)
		clean[2*i] = float32(v)
		clean[2*i+1] = float32(0.8 * v)
	}
	const clipLevel = 0.55
	clipped := slices.Clone(clean)
	var clippedMask []bool
	clippedMask = make([]bool, len(clipped))
	clippedCount := 0
	for i, v := range clean {
		if v > clipLevel {
			clipped[i] = clipLevel
			clippedMask[i] = true
			clippedCount++
		} else if v < -clipLevel {
			clipped[i] = -clipLevel
			clippedMask[i] = true
			clippedCount++
		}
	}
	if clippedCount == 0 {
		t.Fatal("test fixture produced 0 clipped samples")
	}

	r, err := NewRestorer(DefaultRestoreConfig())
	if err != nil {
		t.Fatal(err)
	}
	restored, stats, err := r.Restore(context.Background(), clipped, nil)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Bypassed || stats.Denoised {
		t.Fatalf("unexpected bypass/denoise: %+v", stats)
	}

	recalled := 0
	unaffectedChanged := 0
	unaffectedTotal := 0
	for i := range clipped {
		changed := math.Abs(float64(restored[i]-clipped[i])) > 1e-6
		if clippedMask[i] {
			if changed {
				recalled++
			}
		} else {
			unaffectedTotal++
			if changed {
				unaffectedChanged++
			}
		}
	}
	recall := float64(recalled) / float64(clippedCount)
	unaffectedFrac := float64(unaffectedChanged) / float64(unaffectedTotal)
	mseBefore := squaredError(clipped, clean)
	mseAfter := squaredError(restored, clean)

	if recall < 0.80 {
		t.Fatalf("clipping recall too low: %.2f%% (%d/%d)", recall*100, recalled, clippedCount)
	}
	if unaffectedFrac > 0.001 {
		t.Fatalf("too many unaffected samples edited: %.4f%% (%d/%d)", unaffectedFrac*100, unaffectedChanged, unaffectedTotal)
	}
	if mseAfter >= mseBefore*0.5 {
		t.Fatalf("squared error reduction insufficient: before=%g after=%g", mseBefore, mseAfter)
	}

	// Verify streaming RestoreHop also repairs clipped peaks across 512-frame hops with 0 delay.
	r.Reset()
	var hopOut []float32
	for off := 0; off < len(clipped); off += HopFrames * 2 {
		part, hstats, err := r.RestoreHop(context.Background(), clipped[off:off+HopFrames*2], nil)
		if err != nil || hstats.AddedDelayFrames != 0 {
			t.Fatalf("RestoreHop failed: stats=%+v err=%v", hstats, err)
		}
		hopOut = append(hopOut, part...)
	}
	if len(hopOut) != len(clipped) {
		t.Fatalf("hopOut len=%d want %d", len(hopOut), len(clipped))
	}
	if squaredError(hopOut, clean) >= mseBefore*0.6 {
		t.Fatalf("streaming RestoreHop failed to reduce squared error: before=%g after=%g", mseBefore, squaredError(hopOut, clean))
	}
}

func TestCleanPassageAndImpulseUntouched(t *testing.T) {
	r, err := NewRestorer(DefaultRestoreConfig())
	if err != nil {
		t.Fatal(err)
	}

	clean := makeSineStereo(8*HopFrames, 440, 0.75)
	outClean, statsClean, err := r.Restore(context.Background(), clean, nil)
	if err != nil {
		t.Fatal(err)
	}
	if statsClean.ClippedRepaired != 0 || !slices.Equal(outClean, clean) {
		t.Fatalf("clean passage was modified: stats=%+v", statsClean)
	}

	// Sharp single-sample impulse on L and R must not be mistaken for clipping or smeared.
	impulse := make([]float32, 4*HopFrames*2)
	impulse[500*2] = 0.92
	impulse[500*2+1] = -0.88
	impulse[900*2] = 1.0 // rail-height single impulse with zero neighbor slope
	outImp, statsImp, err := r.Restore(context.Background(), impulse, nil)
	if err != nil {
		t.Fatal(err)
	}
	if statsImp.ClippedRepaired != 0 || !slices.Equal(outImp, impulse) {
		t.Fatalf("clean impulse altered: stats=%+v l=%v/%v r=%v/%v rail=%v/%v",
			statsImp, outImp[500*2], impulse[500*2], outImp[500*2+1], impulse[500*2+1], outImp[900*2], impulse[900*2])
	}
}

func TestDenoisingNoiseFloorAndHeadroomGuard(t *testing.T) {
	nm, err := NewNoiseMonitor(spectral.ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	noiseRMS := math.Pow(10, -45.0/20.0)
	quiet := make([]float32, 8*HopFrames*2)
	addWhiteNoise(quiet, 2026, noiseRMS)
	if _, err := nm.PushFrames(quiet); err != nil {
		t.Fatal(err)
	}
	qref, ok := nm.QuietRef()
	if !ok {
		t.Fatal("failed to verify quiet reference")
	}

	// Signal = 12 hops tone+noise followed by 12 hops noise-only gap.
	tone := makeSineStereo(12*HopFrames, 1000, 0.45)
	gap := make([]float32, 12*HopFrames*2)
	sig := append(tone, gap...)
	addWhiteNoise(sig, 555, noiseRMS)

	r, err := NewRestorer(DefaultRestoreConfig())
	if err != nil {
		t.Fatal(err)
	}
	out, stats, err := r.Restore(context.Background(), sig, &qref)
	if err != nil || !stats.Denoised {
		t.Fatalf("expected denoising to run: stats=%+v err=%v", stats, err)
	}

	// Noise floor in the quiet gap (interior to avoid boundary fade) must drop substantially.
	inGapRMS := stereoRMS(sig[14*HopFrames*2 : 22*HopFrames*2])
	outGapRMS := stereoRMS(out[14*HopFrames*2 : 22*HopFrames*2])
	dropDB := 20 * math.Log10(inGapRMS/max(1e-12, outGapRMS))
	if dropDB < 8.0 {
		t.Fatalf("expected >= 8 dB noise floor drop, got %.2f dB (in=%g out=%g)", dropDB, inGapRMS, outGapRMS)
	}

	// Tone energy in [2..10] hops must remain closely preserved.
	inToneRMS := stereoRMS(sig[2*HopFrames*2 : 10*HopFrames*2])
	outToneRMS := stereoRMS(out[2*HopFrames*2 : 10*HopFrames*2])
	toneLossDB := 20 * math.Log10(inToneRMS/max(1e-12, outToneRMS))
	if math.Abs(toneLossDB) > 0.75 {
		t.Fatalf("tone amplitude changed too much during denoising: %.2f dB", toneLossDB)
	}

	// Streaming RestoreHop must also suppress noise floor cleanly with smooth boundaries.
	r.Reset()
	var hopOut []float32
	for off := 0; off < len(sig); off += HopFrames * 2 {
		part, _, err := r.RestoreHop(context.Background(), sig[off:off+HopFrames*2], &qref)
		if err != nil {
			t.Fatal(err)
		}
		hopOut = append(hopOut, part...)
	}
	hopGapRMS := stereoRMS(hopOut[15*HopFrames*2 : 22*HopFrames*2])
	hopDropDB := 20 * math.Log10(inGapRMS/max(1e-12, hopGapRMS))
	if hopDropDB < 5.0 {
		t.Fatalf("expected >= 5 dB streaming RestoreHop noise floor drop, got %.2f dB", hopDropDB)
	}

	// Test true-peak headroom guard when clipping repair overshoots +1 dBTP.
	over := makeSineStereo(8*HopFrames, 600, 1.35)
	for i := range over {
		if over[i] > 0.99 {
			over[i] = 0.99
		} else if over[i] < -0.99 {
			over[i] = -0.99
		}
	}
	r.Reset()
	guarded, gstats, err := r.Restore(context.Background(), over, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !gstats.HeadroomLimited {
		t.Fatalf("expected true-peak headroom guard to engage: %+v", gstats)
	}
	tpDB := MeasureTruePeakDB(guarded)
	if tpDB > r.Config().TruePeakCeilingDB+0.05 {
		t.Fatalf("true peak exceeded ceiling: got %.2f dBTP, want <= %.2f dBTP", tpDB, r.Config().TruePeakCeilingDB)
	}
}

func TestBypassOffSwitchCancelLateUnsafeAndInvalid(t *testing.T) {
	sig := makeSineStereo(4*HopFrames, 500, 0.8)
	for i := range sig {
		if sig[i] > 0.6 {
			sig[i] = 0.6
		}
	}

	// 1. Working off-switch via config and live SetEnabled(false).
	offCfg := DefaultRestoreConfig()
	offCfg.Enabled = false
	rOff, err := NewRestorer(offCfg)
	if err != nil {
		t.Fatal(err)
	}
	out, stats, err := rOff.Restore(context.Background(), sig, nil)
	if err != nil || !stats.Bypassed || stats.BypassReason != "disabled" || !slices.Equal(out, sig) {
		t.Fatalf("off-switch config bypass failed: stats=%+v err=%v", stats, err)
	}

	rLive, _ := NewRestorer(DefaultRestoreConfig())
	rLive.SetEnabled(false)
	out, stats, err = rLive.RestoreHop(context.Background(), sig[:HopFrames*2], nil)
	if err != nil || !stats.Bypassed || stats.BypassReason != "disabled" || !slices.Equal(out, sig[:HopFrames*2]) {
		t.Fatalf("live off-switch bypass failed: stats=%+v err=%v", stats, err)
	}

	// 2. Cancelled context returns exact original PCM.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	rLive.SetEnabled(true)
	out, stats, err = rLive.Restore(cctx, sig, nil)
	if !errors.Is(err, context.Canceled) || !stats.Bypassed || stats.BypassReason != "cancelled" || !slices.Equal(out, sig) {
		t.Fatalf("cancelled bypass failed: stats=%+v err=%v", stats, err)
	}

	// 3. Expired deadline (late edit) returns exact original PCM.
	dctx, dcancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer dcancel()
	out, stats, err = rLive.Restore(dctx, sig, nil)
	if !errors.Is(err, context.DeadlineExceeded) || !stats.Bypassed || stats.BypassReason != "late" || !slices.Equal(out, sig) {
		t.Fatalf("late bypass failed: stats=%+v err=%v", stats, err)
	}

	// 4. Invalid PCM (odd length, NaN, Inf, bad bytes) returns exact original input.
	odd := []float32{0.1, 0.2, 0.3}
	if outOdd, stOdd, errOdd := rLive.Restore(context.Background(), odd, nil); !errors.Is(errOdd, ErrInvalidPCM) || !stOdd.Bypassed || !slices.Equal(outOdd, odd) {
		t.Fatalf("odd stereo bypass failed: %+v err=%v", stOdd, errOdd)
	}
	nanSig := slices.Clone(sig)
	nanSig[10] = float32(math.NaN())
	outNan, stNan, errNan := rLive.Restore(context.Background(), nanSig, nil)
	if !errors.Is(errNan, ErrInvalidPCM) || !stNan.Bypassed || !math.IsNaN(float64(outNan[10])) {
		t.Fatalf("NaN bypass failed: %+v err=%v", stNan, errNan)
	}
	badBytes := []byte{1, 2, 3}
	if outB, stB, errB := rLive.RestoreBytes(context.Background(), badBytes, nil); !errors.Is(errB, ErrInvalidPCM) || !stB.Bypassed || !slices.Equal(outB, badBytes) {
		t.Fatalf("bad bytes bypass failed: %+v err=%v", stB, errB)
	}

	// 5. Unsafe edit bound (tiny MaxBlockGainDB on boosted clip repair) returns exact original PCM.
	tightCfg := DefaultRestoreConfig()
	tightCfg.MaxBlockGainDB = 0.001
	rTight, err := NewRestorer(tightCfg)
	if err != nil {
		t.Fatal(err)
	}
	outTight, stTight, errTight := rTight.Restore(context.Background(), sig, nil)
	if errTight != nil || !stTight.Bypassed || stTight.BypassReason != "unsafe" || !slices.Equal(outTight, sig) {
		t.Fatalf("unsafe edit bound bypass failed: stats=%+v err=%v", stTight, errTight)
	}
}

func TestChannelsSessionIntegrationParentPTSAndLiveToggle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	cfg := DefaultConfig()
	cfg.ListenerModel = &base.Model{Contrast: 0.694810, Persistence: 0.980004}
	pipe, err := NewPipeline(cfg)
	if err != nil {
		t.Fatal(err)
	}

	var analyzers [channels.Count]channels.Analyze
	prod := channels.Production()
	for d := range channels.Count {
		words := max(1, prod.Sources[d].Words)
		analyzers[d] = func(_ context.Context, _ channels.Frame) ([]uint32, error) {
			return make([]uint32, words*million.Lanes), nil
		}
	}
	pipe.Attach(&analyzers)

	var mu sync.Mutex
	parentByDomainSeq := make(map[channels.EntryKey]time.Duration)
	sampleByDomainSeq := make(map[channels.EntryKey]uint64)
	var audioDone, noiseDone atomic.Int32

	s, err := channels.StartSession(ctx, analyzers, func(cctx context.Context, r channels.Result) error {
		if r.Err != nil {
			return r.Err
		}
		if entry, ok := channels.EntryFromContext(cctx); ok {
			mu.Lock()
			if entry.HasParentPTS {
				parentByDomainSeq[entry.Key] = entry.ParentPTS
			}
			if entry.HasSampleIndex {
				sampleByDomainSeq[entry.Key] = entry.SampleIndex
			}
			mu.Unlock()
		}
		if r.Domain == channels.Audio {
			audioDone.Add(1)
		} else if r.Domain == channels.Noise {
			noiseDone.Add(1)
		}
		return nil
	}, channels.SessionOptions{Epoch: 1})
	if err != nil {
		t.Fatal(err)
	}

	// Send 5 quiet hops (verify QuietReference), then 3 clipped noisy hops,
	// then disable restoration live via Session.SetAudioRestoration(false) and send 2 more.
	noiseRMS := math.Pow(10, -45.0/20.0)
	for seq := uint64(0); seq < 10; seq++ {
		var hopPCM []float32
		if seq < 5 {
			hopPCM = make([]float32, HopFrames*2)
			addWhiteNoise(hopPCM, 300+seq, noiseRMS)
		} else {
			hopPCM = makeSineStereo(HopFrames, 550, 0.70)
			addWhiteNoise(hopPCM, 300+seq, noiseRMS)
			for i := range hopPCM {
				if hopPCM[i] > 0.55 {
					hopPCM[i] = 0.55
				} else if hopPCM[i] < -0.55 {
					hopPCM[i] = -0.55
				}
			}
		}
		// Keep queue depth (4) bounded below saturation during burst submission.
		for int(seq)-int(audioDone.Load()) >= 4 || int(seq)-int(noiseDone.Load()) >= 4 {
			time.Sleep(time.Millisecond)
		}
		if seq == 8 {
			// Wait for seq 0..7 to drain before flipping live off-switch so seq 8..9 see Restore=false.
			for i := 0; i < 500 && (audioDone.Load() < 8 || noiseDone.Load() < 8); i++ {
				time.Sleep(time.Millisecond)
			}
			if s.SetAudioRestoration(false) {
				t.Fatal("expected audio restoration disabled live")
			}
		}
		if seq == 9 {
			s.RecordDiscontinuity(channels.Audio)
			s.RecordDiscontinuity(channels.Noise)
		}
		if err := SubmitHop(s, seq, encodeStereoBytes(hopPCM), 100*time.Millisecond); err != nil {
			t.Fatalf("SubmitHop seq=%d failed: %v", seq, err)
		}
	}

	s.Close()
	if err := s.Wait(); err != nil {
		t.Fatal(err)
	}
	if s.Ledger().Len() != 0 {
		t.Fatalf("ledger leak: %d", s.Ledger().Len())
	}
	if audioDone.Load() != 10 || noiseDone.Load() != 10 {
		t.Fatalf("unexpected completions: audio=%d noise=%d", audioDone.Load(), noiseDone.Load())
	}

	mu.Lock()
	for seq := uint64(0); seq < 10; seq++ {
		ka := channels.EntryKey{Epoch: 1, Domain: channels.Audio, Seq: seq}
		kn := channels.EntryKey{Epoch: 1, Domain: channels.Noise, Seq: seq}
		pa, okA := parentByDomainSeq[ka]
		pn, okN := parentByDomainSeq[kn]
		if !okA || !okN || pa != pn {
			t.Fatalf("ParentPTS mismatch at seq %d: audio=(%v,%v) noise=(%v,%v)", seq, pa, okA, pn, okN)
		}
		sa, okSA := sampleByDomainSeq[ka]
		sn, okSN := sampleByDomainSeq[kn]
		if !okSA || !okSN || sa != sn || sa != seq*HopFrames {
			t.Fatalf("SampleIndex mismatch at seq %d: audio=(%d,%v) noise=(%d,%v)", seq, sa, okSA, sn, okSN)
		}
	}
	mu.Unlock()

	qref, ok := pipe.QuietRef()
	if !ok || !qref.Verified {
		t.Fatal("expected verified QuietReference in Pipeline")
	}
	lastA, okA := pipe.LastAudio()
	lastN, okN := pipe.LastNoise()
	if !okA || !okN || lastA.ParentPTS != lastN.ParentPTS || lastA.SampleIndex != lastN.SampleIndex {
		t.Fatalf("last observations misaligned: audio=%+v noise=%+v", lastA, lastN)
	}
	if !lastA.RestoreStats.Bypassed || lastA.RestoreStats.BypassReason != "disabled" {
		t.Fatalf("expected live SetAudioRestoration(false) bypass on final hop, got %+v", lastA.RestoreStats)
	}
	if lastA.Controls == nil {
		t.Fatal("expected optional Listener controls to be populated")
	}

	pipe.Reset()
	if _, ok := pipe.QuietRef(); ok {
		t.Fatal("Pipeline.Reset did not clear QuietReference")
	}
}

func TestCenteredPipelineLookaheadAndChannelIndependence(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Mode = spectral.ModeCentered
	pipe, err := NewPipeline(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if pipe.AddedDelaySamples() != 1024 {
		t.Fatalf("expected 1024 centered delay samples, got %d", pipe.AddedDelaySamples())
	}

	audioFn := pipe.AudioAnalyzer()
	noiseFn := pipe.NoiseAnalyzer()
	pcm := encodeStereoBytes(makeSineStereo(HopFrames, 440, 0.4))

	// First 512-frame push in ModeCentered lacks 1024-sample lookahead -> ErrLookaheadPending.
	if _, err := audioFn(context.Background(), channels.Frame{Domain: channels.Audio, Seq: 0, Data: pcm}); !errors.Is(err, ErrLookaheadPending) {
		t.Fatalf("expected ErrLookaheadPending on centered hop 0, got %v", err)
	}
	if _, err := noiseFn(context.Background(), channels.Frame{Domain: channels.Noise, Seq: 0, Data: pcm}); !errors.Is(err, ErrLookaheadPending) {
		t.Fatalf("expected ErrLookaheadPending on centered noise hop 0, got %v", err)
	}

	// Second 512-frame push (total 1024 frames) immediately emits centered hop 0 on both channels!
	idsA, err := audioFn(context.Background(), channels.Frame{Domain: channels.Audio, Seq: 1, Data: pcm})
	if err != nil || len(idsA) != million.Lanes {
		t.Fatalf("centered audio hop 1 failed: ids=%v err=%v", idsA, err)
	}
	idsN, err := noiseFn(context.Background(), channels.Frame{Domain: channels.Noise, Seq: 1, Data: pcm})
	if err != nil || len(idsN) != million.Lanes {
		t.Fatalf("centered noise hop 1 failed: ids=%v err=%v", idsN, err)
	}

	// Verify Channel 3 and Channel 4 run independently in parallel without lock contention.
	causalPipe, err := NewPipeline(DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	aFn, nFn := causalPipe.AudioAnalyzer(), causalPipe.NoiseAnalyzer()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := uint64(0); i < 32; i++ {
			if _, err := aFn(context.Background(), channels.Frame{Domain: channels.Audio, Seq: i, Data: pcm}); err != nil {
				t.Errorf("audio worker err: %v", err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := uint64(0); i < 32; i++ {
			if _, err := nFn(context.Background(), channels.Frame{Domain: channels.Noise, Seq: i, Data: pcm}); err != nil {
				t.Errorf("noise worker err: %v", err)
				return
			}
		}
	}()
	wg.Wait()
}

func TestMaxClipRunExceeds64NoPanic(t *testing.T) {
	for _, tc := range []struct {
		name         string
		maxClipRun   int
		plateauLen   int
		plateauLevel float32
		anchor1      float32
		anchor2      float32
	}{
		{"repro_80_70_high", 80, 70, 0.80, 0.72, 0.60},
		{"repro_80_70_under_ceiling", 80, 70, 0.45, 0.42, 0.38},
		{"large_200_100", 200, 100, 0.45, 0.42, 0.38},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultRestoreConfig()
			cfg.MaxClipRun = tc.maxClipRun
			r, err := NewRestorer(cfg)
			if err != nil {
				t.Fatalf("NewRestorer(%+v) failed: %v", cfg, err)
			}

			// Build stereo PCM containing a plateau of plateauLen samples on left
			// channel surrounded by rising/falling slopes (both >= 2 anchors).
			const totalFrames = 256
			pcm := make([]float32, totalFrames*2)
			start := 40
			end := start + tc.plateauLen // exclusive
			pcm[2*(start-2)] = tc.anchor2
			pcm[2*(start-1)] = tc.anchor1
			for i := start; i < end; i++ {
				pcm[2*i] = tc.plateauLevel
			}
			pcm[2*end] = tc.anchor1
			pcm[2*(end+1)] = tc.anchor2

			out, stats, err := r.Restore(context.Background(), pcm, nil)
			if err != nil {
				t.Fatalf("Restore returned unexpected err: %v", err)
			}
			if stats.Bypassed {
				t.Fatalf("Restore unexpectedly bypassed: %+v", stats)
			}
			if stats.ClippedDetected != tc.plateauLen || stats.ClippedRepaired == 0 {
				t.Fatalf("expected detected=%d and repaired>0, got %+v", tc.plateauLen, stats)
			}
			// Right channel remained zero and untouched.
			for i := 0; i < totalFrames; i++ {
				if out[2*i+1] != 0 {
					t.Fatalf("right channel altered at frame %d: %v", i, out[2*i+1])
				}
			}
			if stats.HeadroomLimited {
				if tp := MeasureTruePeakDB(out); tp > cfg.TruePeakCeilingDB+0.05 {
					t.Fatalf("headroom guard failed: got %.2f dBTP want <= %.2f", tp, cfg.TruePeakCeilingDB)
				}
			} else {
				for i := 0; i < totalFrames; i++ {
					if (i < start || i >= end) && out[2*i] != pcm[2*i] {
						t.Fatalf("unaffected left sample %d altered: got %v want %v", i, out[2*i], pcm[2*i])
					}
				}
			}

			// Also verify streaming RestoreHop does not panic on plateauLen > 64.
			r.Reset()
			hopOut, hopStats, err := r.RestoreHop(context.Background(), pcm, nil)
			if err != nil || hopStats.Bypassed || hopStats.ClippedDetected != tc.plateauLen || len(hopOut) != len(pcm) {
				t.Fatalf("RestoreHop failed on plateauLen=%d: stats=%+v err=%v", tc.plateauLen, hopStats, err)
			}
		})
	}
}

func TestInvalidRestoreConfigRejected(t *testing.T) {
	cases := []func(*RestoreConfig){
		func(c *RestoreConfig) { c.MaxClipRun = 0 },
		func(c *RestoreConfig) { c.MinClipLevel = math.NaN() },
		func(c *RestoreConfig) { c.RailClipLevel = math.Inf(1) },
		func(c *RestoreConfig) { c.MaxRepairBoost = math.Inf(1) },
		func(c *RestoreConfig) { c.MaxOutputPeak = math.NaN() },
		func(c *RestoreConfig) { c.MaxBlockGainDB = math.Inf(1) },
		func(c *RestoreConfig) { c.MinSpectralGainDB = math.Inf(-1) },
		func(c *RestoreConfig) { c.MaxGainStepDB = math.NaN() },
		func(c *RestoreConfig) { c.OverSubtraction = math.NaN() },
		func(c *RestoreConfig) { c.TruePeakCeilingDB = math.NaN() },
	}
	for i, mutate := range cases {
		cfg := DefaultRestoreConfig()
		mutate(&cfg)
		if _, err := NewRestorer(cfg); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestRestorerRollbackOnBypassAndCancel(t *testing.T) {
	nm, err := NewNoiseMonitor(spectral.ModeCausal)
	if err != nil {
		t.Fatal(err)
	}
	noiseRMS := math.Pow(10, -45.0/20.0)
	quiet := make([]float32, 6*HopFrames*2)
	addWhiteNoise(quiet, 9001, noiseRMS)
	if _, err := nm.PushFrames(quiet); err != nil {
		t.Fatal(err)
	}
	qref, ok := nm.QuietRef()
	if !ok {
		t.Fatal("expected verified QuietReference")
	}

	hop1 := makeSineStereo(HopFrames, 440, 0.4)
	addWhiteNoise(hop1, 101, noiseRMS)
	hopBad := makeSineStereo(HopFrames, 880, 0.85)
	for i := range hopBad {
		if hopBad[i] > 0.55 {
			hopBad[i] = 0.55
		} else if hopBad[i] < -0.55 {
			hopBad[i] = -0.55
		}
	}
	hop2 := makeSineStereo(HopFrames, 440, 0.4)
	addWhiteNoise(hop2, 102, noiseRMS)

	ref, _ := NewRestorer(DefaultRestoreConfig())
	cand, _ := NewRestorer(DefaultRestoreConfig())

	// Both process hop1 identically.
	outRef1, _, err := ref.RestoreHop(context.Background(), hop1, &qref)
	if err != nil {
		t.Fatal(err)
	}
	outCand1, _, err := cand.RestoreHop(context.Background(), hop1, &qref)
	if err != nil || !slices.Equal(outRef1, outCand1) {
		t.Fatalf("hop1 divergence: err=%v", err)
	}

	// Interrupt cand with a cancelled hop; state must remain completely untouched.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	outCancel, stCancel, errCancel := cand.RestoreHop(cctx, hopBad, &qref)
	if !errors.Is(errCancel, context.Canceled) || !stCancel.Bypassed || !slices.Equal(outCancel, hopBad) {
		t.Fatalf("cancelled hop did not bypass cleanly: stats=%+v err=%v", stCancel, errCancel)
	}

	// Next valid hop2 on cand must match uninterrupted ref bit-for-bit.
	outRef2, _, err := ref.RestoreHop(context.Background(), hop2, &qref)
	if err != nil {
		t.Fatal(err)
	}
	outCand2, _, err := cand.RestoreHop(context.Background(), hop2, &qref)
	if err != nil || !slices.Equal(outRef2, outCand2) {
		t.Fatalf("cancelled hop corrupted subsequent RestoreHop state: err=%v", err)
	}

	// Also verify post-edit "unsafe" rejection rolls back prevGain/prevFIR/hopHistory/clipTail.
	tight := DefaultRestoreConfig()
	tight.MaxBlockGainDB = 0.001
	refU, _ := NewRestorer(tight)
	candU, _ := NewRestorer(tight)
	if _, _, err := refU.RestoreHop(context.Background(), hop1, &qref); err != nil {
		t.Fatal(err)
	}
	if _, _, err := candU.RestoreHop(context.Background(), hop1, &qref); err != nil {
		t.Fatal(err)
	}
	outUnsafe, stUnsafe, errUnsafe := candU.RestoreHop(context.Background(), hopBad, &qref)
	if errUnsafe != nil || !stUnsafe.Bypassed || stUnsafe.BypassReason != "unsafe" || !slices.Equal(outUnsafe, hopBad) {
		t.Fatalf("unsafe hop did not bypass cleanly: stats=%+v err=%v", stUnsafe, errUnsafe)
	}
	outRefU2, _, err := refU.RestoreHop(context.Background(), hop2, &qref)
	if err != nil {
		t.Fatal(err)
	}
	outCandU2, _, err := candU.RestoreHop(context.Background(), hop2, &qref)
	if err != nil || !slices.Equal(outRefU2, outCandU2) {
		t.Fatalf("unsafe hop rollback failed; subsequent hop diverged: err=%v", err)
	}
}


