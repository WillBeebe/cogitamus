package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/cmplx"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/WillBeebe/cogitamus/base/channels"
)

const (
	// minPhaseFFT is the transform size for causal minimum-phase FIR design.
	minPhaseFFT = 256
	// minPhaseTaps is the causal FIR tap length used in zero-delay RestoreHop.
	minPhaseTaps = 128
)

var (
	// ErrInvalidConfig indicates an invalid Restorer configuration.
	ErrInvalidConfig = errors.New("audio: invalid restoration configuration")
	// ErrInvalidPCM indicates malformed, odd-channel, or non-finite PCM input.
	ErrInvalidPCM = errors.New("audio: invalid stereo PCM input")
)

// RestoreConfig configures bounded clipping repair, quiet-reference-gated
// spectral denoising, smooth transitions, and true-peak headroom protection.
type RestoreConfig struct {
	Enabled           bool
	ClipRepair        bool
	Denoise           bool
	SampleRate        int
	HopFrames         int
	MinClipLevel      float64
	RailClipLevel     float64
	MaxClipRun        int
	MaxRepairBoost    float64
	MaxOutputPeak     float64
	MaxBlockGainDB    float64
	MinSpectralGainDB float64
	MaxGainStepDB     float64
	OverSubtraction   float64
	TruePeakCeilingDB float64
}

// DefaultRestoreConfig returns the locked production audio restoration defaults
// read directly from channels.Production() (Enabled=true with working off-switch).
func DefaultRestoreConfig() RestoreConfig {
	prod := channels.Production()
	g := prod.Media.AudioGuards
	return RestoreConfig{
		Enabled:           prod.Target.Restore,
		ClipRepair:        true,
		Denoise:           true,
		SampleRate:        prod.Media.Rate,
		HopFrames:         prod.Media.Hop,
		MinClipLevel:      g.MinClipLevel,
		RailClipLevel:     g.RailClipLevel,
		MaxClipRun:        g.MaxClipRun,
		MaxRepairBoost:    g.MaxRepairBoost,
		MaxOutputPeak:     g.MaxOutputPeak,
		MaxBlockGainDB:    g.MaxBlockGainDB,
		MinSpectralGainDB: g.MinSpectralGainDB,
		MaxGainStepDB:     g.MaxGainStepDB,
		OverSubtraction:   g.OverSubtraction,
		TruePeakCeilingDB: g.TruePeakCeilingDB,
	}
}

// RestoreStats describes the restoration outcome for one buffer or hop.
type RestoreStats struct {
	Bypassed         bool
	BypassReason     string
	ClippedDetected  int
	ClippedRepaired  int
	Denoised         bool
	HeadroomLimited  bool
	TruePeakBeforeDB float64
	TruePeakAfterDB  float64
	GainAppliedDB    float64
	AddedDelayFrames int
}

// Restorer performs bounded clipping repair, quiet-reference-gated spectral
// denoising, and true-peak headroom protection while always preserving timing,
// sample count, and stereo channels—and returning exact original PCM on any
// disabled, unsafe, invalid, late, or cancelled edit.
type Restorer struct {
	cfg     RestoreConfig
	enabled atomic.Bool

	mu          sync.Mutex
	plan2048    *fftPlan
	plan256     *fftPlan
	prevGain    [SpectrumBins]float64
	haveGain    bool
	prevEnvGain float64

	// Streaming hop continuity state for RestoreHop (0 added sample delay).
	hopHistory   []float32 // up to WindowFrames*2 past post-clip samples
	clipTail     [8]float32
	clipTailLen  int
	prevFIR      [minPhaseTaps]float64
	havePrevFIR  bool
	firInputTail [minPhaseTaps * 2]float32
	haveFIRTail  bool
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// NewRestorer constructs a Restorer from cfg.
func NewRestorer(cfg RestoreConfig) (*Restorer, error) {
	if cfg.SampleRate <= 0 {
		cfg.SampleRate = SampleRate
	}
	if cfg.HopFrames <= 0 {
		cfg.HopFrames = HopFrames
	}
	if !(isFinite(cfg.MinClipLevel) && cfg.MinClipLevel > 0 && cfg.MinClipLevel <= 1) ||
		!(isFinite(cfg.RailClipLevel) && cfg.RailClipLevel > 0 && cfg.RailClipLevel <= 1) ||
		cfg.MaxClipRun <= 0 ||
		!(isFinite(cfg.MaxRepairBoost) && cfg.MaxRepairBoost > 0) ||
		!(isFinite(cfg.MaxOutputPeak) && cfg.MaxOutputPeak > 0) ||
		!(isFinite(cfg.MaxBlockGainDB) && cfg.MaxBlockGainDB > 0) ||
		!(isFinite(cfg.MinSpectralGainDB) && cfg.MinSpectralGainDB <= 0) ||
		!(isFinite(cfg.MaxGainStepDB) && cfg.MaxGainStepDB > 0) ||
		!(isFinite(cfg.OverSubtraction) && cfg.OverSubtraction >= 0) ||
		!(isFinite(cfg.TruePeakCeilingDB) && cfg.TruePeakCeilingDB <= 0) {
		return nil, ErrInvalidConfig
	}
	r := &Restorer{
		cfg:         cfg,
		plan2048:    newFFTPlan(WindowFrames),
		plan256:     newFFTPlan(minPhaseFFT),
		prevEnvGain: 1.0,
	}
	r.enabled.Store(cfg.Enabled)
	r.initGainState()
	return r, nil
}

func (r *Restorer) initGainState() {
	for i := range r.prevGain {
		r.prevGain[i] = 1.0
	}
	r.haveGain = false
	r.prevEnvGain = 1.0
	clear(r.prevFIR[:])
	r.prevFIR[0] = 1.0
	r.havePrevFIR = false
	clear(r.firInputTail[:])
	r.haveFIRTail = false
	r.hopHistory = r.hopHistory[:0]
	r.clipTailLen = 0
}

// Config returns a copy of the Restorer configuration.
func (r *Restorer) Config() RestoreConfig { return r.cfg }

// Enabled reports whether restoration is currently active.
func (r *Restorer) Enabled() bool { return r.enabled.Load() }

// SetEnabled toggles restoration live at the next safe sample block or hop.
func (r *Restorer) SetEnabled(on bool) { r.enabled.Store(on) }

// AddedDelayFrames returns the processing latency added to output PCM (0 frames).
func (r *Restorer) AddedDelayFrames() int { return 0 }

// Reset clears temporal gain/filter continuity (for example after a gap or new epoch).
func (r *Restorer) Reset() {
	r.mu.Lock()
	r.initGainState()
	r.mu.Unlock()
}

// Restore processes an interleaved stereo float32 PCM slice ([L0, R0, ...]),
// returning restored PCM with identical length and channel layout, or exact
// original PCM when bypassed, disabled, invalid, late, or cancelled.
func (r *Restorer) Restore(ctx context.Context, stereo []float32, qref *QuietReference) ([]float32, RestoreStats, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	orig := slices.Clone(stereo)
	stats := RestoreStats{AddedDelayFrames: 0}

	if err := checkPCMValid(stereo); err != nil {
		stats.Bypassed = true
		stats.BypassReason = "invalid"
		return orig, stats, err
	}
	if len(stereo) == 0 {
		stats.Bypassed = true
		stats.BypassReason = "empty"
		return orig, stats, nil
	}

	tpBefore := MeasureTruePeakLinear(stereo)
	stats.TruePeakBeforeDB = linearToDB(tpBefore)
	stats.TruePeakAfterDB = stats.TruePeakBeforeDB

	if err := ctx.Err(); err != nil {
		stats.Bypassed = true
		stats.BypassReason = bypassReasonForContext(err)
		return orig, stats, err
	}
	if !r.enabled.Load() {
		stats.Bypassed = true
		stats.BypassReason = "disabled"
		return orig, stats, nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	savedPrevGain := r.prevGain
	savedHaveGain := r.haveGain
	savedPrevEnvGain := r.prevEnvGain
	rollback := func() {
		r.prevGain = savedPrevGain
		r.haveGain = savedHaveGain
		r.prevEnvGain = savedPrevEnvGain
	}

	work := slices.Clone(stereo)
	edited := false

	// 1. Bounded clipping repair (runs even without QuietReference).
	if r.cfg.ClipRepair {
		det, rep := r.repairClipping(work, nil)
		stats.ClippedDetected = det
		stats.ClippedRepaired = rep
		if rep > 0 {
			edited = true
		}
	}

	if err := ctx.Err(); err != nil {
		rollback()
		return bypassOriginal(orig, bypassReasonForContext(err), tpBefore, err)
	}

	// 2. Spectral denoising strictly gated on a dynamically verified QuietReference.
	if r.cfg.Denoise && qref != nil && qref.Verified {
		denoised, err := r.denoiseWOLA(ctx, work, qref)
		if err != nil {
			rollback()
			return bypassOriginal(orig, bypassReasonForContext(err), tpBefore, err)
		}
		work = denoised
		stats.Denoised = true
		edited = true
	}

	// 3. True-peak headroom guard (engaged only when needed to maintain headroom).
	tpAfter := MeasureTruePeakLinear(work)
	ceiling := math.Pow(10, r.cfg.TruePeakCeilingDB/20.0)
	if tpAfter > ceiling && (tpAfter > tpBefore || tpAfter > 1.0) {
		r.applyTruePeakGuard(work, ceiling)
		stats.HeadroomLimited = true
		edited = true
		tpAfter = MeasureTruePeakLinear(work)
	}
	stats.TruePeakAfterDB = linearToDB(tpAfter)

	// 4. Final safety validation: never emit corrupt, unbounded, or late edits.
	if err := ctx.Err(); err != nil {
		rollback()
		return bypassOriginal(orig, bypassReasonForContext(err), tpBefore, err)
	}
	if len(work) != len(orig) || !r.isEditSafe(orig, work, tpBefore, ceiling, edited, 0) {
		rollback()
		return bypassOriginal(orig, "unsafe", tpBefore, nil)
	}

	rmsBefore := stereoRMS(orig)
	rmsAfter := stereoRMS(work)
	if rmsBefore > 1e-12 {
		stats.GainAppliedDB = 20 * math.Log10(max(1e-12, rmsAfter/rmsBefore))
	}
	return work, stats, nil
}

// RestoreHop restores a single streaming PCM block (typically 512 stereo frames)
// with zero added sample delay while maintaining smooth inter-hop continuity.
func (r *Restorer) RestoreHop(ctx context.Context, hopStereo []float32, qref *QuietReference) ([]float32, RestoreStats, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	orig := slices.Clone(hopStereo)
	stats := RestoreStats{AddedDelayFrames: 0}

	if err := checkPCMValid(hopStereo); err != nil {
		stats.Bypassed = true
		stats.BypassReason = "invalid"
		return orig, stats, err
	}
	if len(hopStereo) == 0 {
		stats.Bypassed = true
		stats.BypassReason = "empty"
		return orig, stats, nil
	}

	tpBefore := MeasureTruePeakLinear(hopStereo)
	stats.TruePeakBeforeDB = linearToDB(tpBefore)
	stats.TruePeakAfterDB = stats.TruePeakBeforeDB

	if err := ctx.Err(); err != nil {
		stats.Bypassed = true
		stats.BypassReason = bypassReasonForContext(err)
		return orig, stats, err
	}
	if !r.enabled.Load() {
		stats.Bypassed = true
		stats.BypassReason = "disabled"
		return orig, stats, nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	savedPrevGain := r.prevGain
	savedHaveGain := r.haveGain
	savedPrevEnvGain := r.prevEnvGain
	rollback := func() {
		r.prevGain = savedPrevGain
		r.haveGain = savedHaveGain
		r.prevEnvGain = savedPrevEnvGain
	}

	postClip := slices.Clone(hopStereo)
	edited := false

	if r.cfg.ClipRepair {
		var prefix []float32
		if r.clipTailLen > 0 {
			prefix = r.clipTail[:r.clipTailLen]
		}
		det, rep := r.repairClipping(postClip, prefix)
		stats.ClippedDetected = det
		stats.ClippedRepaired = rep
		if rep > 0 {
			edited = true
		}
	}

	if err := ctx.Err(); err != nil {
		rollback()
		return bypassOriginal(orig, bypassReasonForContext(err), tpBefore, err)
	}

	work := postClip
	var nextFIR [minPhaseTaps]float64
	if r.cfg.Denoise && qref != nil && qref.Verified {
		work, nextFIR = r.denoiseCausalHop(postClip, qref)
		stats.Denoised = true
		edited = true
	}

	tpAfter := MeasureTruePeakLinear(work)
	ceiling := math.Pow(10, r.cfg.TruePeakCeilingDB/20.0)
	if tpAfter > ceiling && (tpAfter > tpBefore || tpAfter > 1.0) {
		r.applyTruePeakGuard(work, ceiling)
		stats.HeadroomLimited = true
		edited = true
		tpAfter = MeasureTruePeakLinear(work)
	}
	stats.TruePeakAfterDB = linearToDB(tpAfter)

	var tailBoundSq float64
	if stats.Denoised && r.haveFIRTail && len(orig) > 0 {
		// By Parseval's theorem, a passive causal FIR (|H(w)| <= 1) ringing out
		// from firInputTail can contribute at most sumSq(firInputTail) energy into
		// the current hop (even for a coherent narrowband tone at a unity-gain bin).
		var tailSumSq float64
		for _, v := range r.firInputTail {
			f := float64(v)
			tailSumSq += f * f
		}
		tailBoundSq = tailSumSq / float64(len(orig))
	}

	if err := ctx.Err(); err != nil {
		rollback()
		return bypassOriginal(orig, bypassReasonForContext(err), tpBefore, err)
	}
	if len(work) != len(orig) || !r.isEditSafe(orig, work, tpBefore, ceiling, edited, tailBoundSq) {
		rollback()
		return bypassOriginal(orig, "unsafe", tpBefore, nil)
	}

	// Commit streaming continuity state only after all safety and deadline checks pass.
	r.updateClipTail(postClip)
	r.appendHopHistory(postClip)
	if stats.Denoised {
		r.prevFIR = nextFIR
		r.havePrevFIR = true
		r.updateFIRTail(postClip)
	}

	rmsBefore := stereoRMS(orig)
	rmsAfter := stereoRMS(work)
	if rmsBefore > 1e-12 {
		stats.GainAppliedDB = 20 * math.Log10(max(1e-12, rmsAfter/rmsBefore))
	}
	return work, stats, nil
}

// RestoreBytes decodes interleaved stereo float32 LE PCM bytes, restores them
// via Restore, and encodes back to bytes—returning exact original bytes on bypass.
func (r *Restorer) RestoreBytes(ctx context.Context, raw []byte, qref *QuietReference) ([]byte, RestoreStats, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	orig := slices.Clone(raw)
	if len(raw)%StereoFrameBytes != 0 {
		return orig, RestoreStats{Bypassed: true, BypassReason: "invalid"}, fmt.Errorf("%w: byte length %d not divisible by %d", ErrInvalidPCM, len(raw), StereoFrameBytes)
	}
	pcm := make([]float32, len(raw)/4)
	for i := range pcm {
		pcm[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
	}
	out, stats, err := r.Restore(ctx, pcm, qref)
	if stats.Bypassed || err != nil {
		return orig, stats, err
	}
	outBytes := make([]byte, len(raw))
	for i, v := range out {
		binary.LittleEndian.PutUint32(outBytes[4*i:], math.Float32bits(v))
	}
	return outBytes, stats, nil
}

func bypassOriginal(orig []float32, reason string, tpBefore float64, err error) ([]float32, RestoreStats, error) {
	db := linearToDB(tpBefore)
	return orig, RestoreStats{
		Bypassed:         true,
		BypassReason:     reason,
		TruePeakBeforeDB: db,
		TruePeakAfterDB:  db,
		AddedDelayFrames: 0,
	}, err
}

func bypassReasonForContext(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "late"
	}
	return "cancelled"
}

func checkPCMValid(stereo []float32) error {
	if len(stereo)%2 != 0 {
		return fmt.Errorf("%w: odd stereo float32 sample count %d", ErrInvalidPCM, len(stereo))
	}
	for _, v := range stereo {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("%w: non-finite sample", ErrInvalidPCM)
		}
	}
	return nil
}

func (r *Restorer) repairClipping(stereo []float32, leftPrefix []float32) (detected, repaired int) {
	frames := len(stereo) / 2
	prefixFrames := len(leftPrefix) / 2
	totalFrames := prefixFrames + frames
	if totalFrames < 5 {
		return 0, 0
	}

	var scratch []float64
	var predsBuf [64]float64
	preds := predsBuf[:]
	for ch := 0; ch < 2; ch++ {
		if cap(scratch) < totalFrames {
			scratch = make([]float64, totalFrames)
		} else {
			scratch = scratch[:totalFrames]
		}
		for i := 0; i < prefixFrames; i++ {
			scratch[i] = float64(leftPrefix[2*i+ch])
		}
		for i := 0; i < frames; i++ {
			scratch[prefixFrames+i] = float64(stereo[2*i+ch])
		}

		// Scan interior frames whose +/-2 sample boundary anchors exist.
		// Never mutate prefix frames; only write to current buffer [prefixFrames..totalFrames).
		i := max(2, prefixFrames)
		limit := totalFrames - 2
		for i < limit {
			v := scratch[i]
			av := math.Abs(v)
			if av < r.cfg.MinClipLevel {
				i++
				continue
			}
			flatTol := 1e-6
			if av >= r.cfg.RailClipLevel {
				flatTol = 5e-4
			}
			sign := 1.0
			if v < 0 {
				sign = -1.0
			}
			s := i
			e := i
			for e+1 < limit && math.Abs(scratch[e+1]-v) <= flatTol && scratch[e+1]*sign > 0 {
				e++
			}
			runLen := e - s + 1
			if runLen > r.cfg.MaxClipRun {
				i = e + 1
				continue
			}

			dropIn := (scratch[s] - scratch[s-1]) * sign
			dropOut := (scratch[e] - scratch[e+1]) * sign
			slopeIn := (scratch[s-1] - scratch[s-2]) * sign
			slopeOut := (scratch[e+2] - scratch[e+1]) * sign

			var validPlateau bool
			switch {
			case runLen == 1:
				validPlateau = av >= r.cfg.RailClipLevel && dropIn > 1e-3 && dropOut > 1e-3 && slopeIn > 1e-3 && slopeOut < -1e-3
			case runLen == 2:
				validPlateau = dropIn > 1e-4 && dropOut > 1e-4 && slopeIn > 1e-4 && slopeOut < -1e-4
			default:
				validPlateau = dropIn > 1e-5 && dropOut > 1e-5 && slopeIn > 0 && slopeOut < 0
			}
			if !validPlateau {
				i = e + 1
				continue
			}

			// Bounded cubic Hermite arc from unclipped neighbors [s-2, s-1] to [e+1, e+2].
			y0 := scratch[s-1]
			y1 := scratch[e+1]
			m0 := scratch[s-1] - scratch[s-2]
			m1 := scratch[e+2] - scratch[e+1]
			span := float64(runLen + 1)

			maxOver := 0.0
			if cap(preds) < runLen {
				preds = make([]float64, runLen)
			} else {
				preds = preds[:runLen]
			}
			for k := 0; k < runLen; k++ {
				u := float64(k+1) / span
				u2 := u * u
				u3 := u2 * u
				h00 := 2*u3 - 3*u2 + 1
				h10 := u3 - 2*u2 + u
				h01 := -2*u3 + 3*u2
				h11 := u3 - u2
				pred := h00*y0 + h10*(m0*span) + h01*y1 + h11*(m1*span)
				preds[k] = pred
				maxOver = max(maxOver, (pred-scratch[s+k])*sign)
			}

			// Reject clean unclipped symmetric crests on short 1-2 sample tops.
			if runLen <= 2 && maxOver < max(1e-3, 0.004*av) {
				i = e + 1
				continue
			}

			detected += runLen
			maxMag := min(r.cfg.MaxOutputPeak, av+r.cfg.MaxRepairBoost)
			for k := 0; k < runLen; k++ {
				idx := s + k - prefixFrames
				if idx < 0 || idx >= frames {
					continue
				}
				pred := preds[k]
				if (pred-scratch[s+k])*sign <= 0 {
					continue
				}
				clamped := sign * min(maxMag, pred*sign)
				stereo[2*idx+ch] = float32(clamped)
				repaired++
			}
			i = e + 1
		}
	}
	return detected, repaired
}

func (r *Restorer) updateClipTail(stereo []float32) {
	if len(stereo) >= len(r.clipTail) {
		copy(r.clipTail[:], stereo[len(stereo)-len(r.clipTail):])
		r.clipTailLen = len(r.clipTail)
		return
	}
	need := min(len(r.clipTail), r.clipTailLen+len(stereo))
	keep := need - len(stereo)
	if keep > 0 && r.clipTailLen >= keep {
		copy(r.clipTail[:keep], r.clipTail[r.clipTailLen-keep:r.clipTailLen])
	}
	copy(r.clipTail[keep:], stereo)
	r.clipTailLen = need
}

func (r *Restorer) appendHopHistory(stereo []float32) {
	maxFloats := WindowFrames * 2
	r.hopHistory = append(r.hopHistory, stereo...)
	if len(r.hopHistory) > maxFloats {
		drop := len(r.hopHistory) - maxFloats
		copy(r.hopHistory, r.hopHistory[drop:])
		r.hopHistory = r.hopHistory[:maxFloats]
	}
}

func (r *Restorer) computeSmoothedWienerGain(fftBuf *[WindowFrames]complex128, activeSamples int, qref *QuietReference) [SpectrumBins]float64 {
	var winEnergy float64
	denom := float64(WindowFrames)
	start := WindowFrames - activeSamples
	for n := start; n < WindowFrames; n++ {
		w := 0.5 * (1.0 - math.Cos(2*math.Pi*float64(n-start)/float64(max(1, activeSamples))))
		if activeSamples == WindowFrames {
			w = 0.5 * (1.0 - math.Cos(2*math.Pi*float64(n)/denom))
		}
		winEnergy += w * w
	}
	if winEnergy <= 0 {
		winEnergy = 1
	}

	r.plan2048.forward(fftBuf[:])

	var sigPower [SpectrumBins]float64
	scale0 := 1.0 / (2.0 * winEnergy)
	scale := 1.0 / (4.0 * winEnergy)
	a0 := fftBuf[0]
	sigPower[0] = (real(a0)*real(a0) + imag(a0)*imag(a0)) * scale0
	aN := fftBuf[WindowFrames/2]
	sigPower[WindowFrames/2] = (real(aN)*real(aN) + imag(aN)*imag(aN)) * scale0
	for k := 1; k < WindowFrames/2; k++ {
		a := fftBuf[k]
		b := fftBuf[WindowFrames-k]
		sigPower[k] = (real(a)*real(a) + imag(a)*imag(a) + real(b)*real(b) + imag(b)*imag(b)) * scale
	}

	minGain := math.Pow(10, r.cfg.MinSpectralGainDB/20.0)
	maxStepRatio := math.Pow(10, r.cfg.MaxGainStepDB/20.0)
	alpha := r.cfg.OverSubtraction

	var gain [SpectrumBins]float64
	for k := 0; k < SpectrumBins; k++ {
		p := sigPower[k]
		noiseP := qref.BinPower[k]
		var inst float64
		if p <= 1e-24 {
			inst = minGain
		} else {
			excess := max(0.0, p-alpha*noiseP)
			inst = max(minGain, min(1.0, math.Sqrt(excess/p)))
		}
		if r.haveGain {
			prev := r.prevGain[k]
			blended := 0.65*prev + 0.35*inst
			lo := prev / maxStepRatio
			hi := prev * maxStepRatio
			blended = max(minGain, min(1.0, max(lo, min(hi, blended))))
			gain[k] = blended
		} else {
			gain[k] = inst
		}
		r.prevGain[k] = gain[k]
	}
	r.haveGain = true
	return gain
}

// denoiseWOLA performs 2048-point 75%-overlap Hann WOLA spectral denoising with
// exact COLA normalization (0 sample timing shift).
func (r *Restorer) denoiseWOLA(ctx context.Context, stereo []float32, qref *QuietReference) ([]float32, error) {
	frames := len(stereo) / 2
	outL := make([]float64, frames)
	outR := make([]float64, frames)
	weightSum := make([]float64, frames)

	hop := r.cfg.HopFrames
	if hop <= 0 || hop > WindowFrames/2 {
		hop = HopFrames
	}

	var fftBuf [WindowFrames]complex128
	for start := -(WindowFrames - hop); start < frames; start += hop {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		clear(fftBuf[:])
		active := 0
		for n := 0; n < WindowFrames; n++ {
			idx := start + n
			if idx >= 0 && idx < frames {
				w := r.plan2048.hann[n]
				fftBuf[n] = complex(float64(stereo[2*idx])*w, float64(stereo[2*idx+1])*w)
				active++
			}
		}
		if active == 0 {
			continue
		}

		// Estimate bin power using actual active window energy so boundary frames are properly scaled.
		var activeWinEnergy float64
		for n := 0; n < WindowFrames; n++ {
			idx := start + n
			if idx >= 0 && idx < frames {
				w := r.plan2048.hann[n]
				activeWinEnergy += w * w
			}
		}
		r.plan2048.forward(fftBuf[:])

		scale0 := 1.0 / (2.0 * max(1e-12, activeWinEnergy))
		scale := 1.0 / (4.0 * max(1e-12, activeWinEnergy))
		minGain := math.Pow(10, r.cfg.MinSpectralGainDB/20.0)
		maxStepRatio := math.Pow(10, r.cfg.MaxGainStepDB/20.0)
		alpha := r.cfg.OverSubtraction

		var gain [SpectrumBins]float64
		for k := 0; k < SpectrumBins; k++ {
			var p float64
			if k == 0 || k == WindowFrames/2 {
				a := fftBuf[k]
				p = (real(a)*real(a) + imag(a)*imag(a)) * scale0
			} else {
				a := fftBuf[k]
				b := fftBuf[WindowFrames-k]
				p = (real(a)*real(a) + imag(a)*imag(a) + real(b)*real(b) + imag(b)*imag(b)) * scale
			}
			var inst float64
			if p <= 1e-24 {
				inst = minGain
			} else {
				excess := max(0.0, p-alpha*qref.BinPower[k])
				inst = max(minGain, min(1.0, math.Sqrt(excess/p)))
			}
			if r.haveGain {
				prev := r.prevGain[k]
				blended := 0.65*prev + 0.35*inst
				blended = max(minGain, min(1.0, max(prev/maxStepRatio, min(prev*maxStepRatio, blended))))
				gain[k] = blended
			} else {
				gain[k] = inst
			}
			r.prevGain[k] = gain[k]
		}
		r.haveGain = true

		// Apply symmetric real gain directly to packed L + i*R spectrum (preserves stereo balance & phase).
		fftBuf[0] *= complex(gain[0], 0)
		fftBuf[WindowFrames/2] *= complex(gain[WindowFrames/2], 0)
		for k := 1; k < WindowFrames/2; k++ {
			g := complex(gain[k], 0)
			fftBuf[k] *= g
			fftBuf[WindowFrames-k] *= g
		}
		r.plan2048.inverse(fftBuf[:])

		for n := 0; n < WindowFrames; n++ {
			idx := start + n
			if idx >= 0 && idx < frames {
				w := r.plan2048.hann[n]
				outL[idx] += real(fftBuf[n]) * w
				outR[idx] += imag(fftBuf[n]) * w
				weightSum[idx] += w * w
			}
		}
	}

	out := make([]float32, len(stereo))
	for i := 0; i < frames; i++ {
		if weightSum[i] > 1e-12 {
			inv := 1.0 / weightSum[i]
			out[2*i] = float32(outL[i] * inv)
			out[2*i+1] = float32(outR[i] * inv)
		} else {
			out[2*i] = stereo[2*i]
			out[2*i+1] = stereo[2*i+1]
		}
	}
	return out, nil
}

// denoiseCausalHop computes a causal minimum-phase FIR from the smoothed causal
// Wiener gain and applies it with smooth crossfade from the previous hop's FIR
// (zero added sample delay). It leaves streaming tail/FIR state unmodified so
// the caller can commit atomically after safety checks pass.
func (r *Restorer) denoiseCausalHop(hopStereo []float32, qref *QuietReference) ([]float32, [minPhaseTaps]float64) {
	maxFloats := WindowFrames * 2
	totalFloats := len(r.hopHistory) + len(hopStereo)
	useFloats := min(totalFloats, maxFloats)
	histFrames := useFloats / 2
	dropFloats := totalFloats - useFloats

	var fftBuf [WindowFrames]complex128
	start := WindowFrames - histFrames
	for n := 0; n < histFrames; n++ {
		w := 0.5 * (1.0 - math.Cos(2*math.Pi*float64(n)/float64(max(1, histFrames))))
		if histFrames == WindowFrames {
			w = r.plan2048.hann[n]
		}
		fIdx := dropFloats + 2*n
		var l, rr float32
		if fIdx < len(r.hopHistory) {
			l = r.hopHistory[fIdx]
			rr = r.hopHistory[fIdx+1]
		} else {
			off := fIdx - len(r.hopHistory)
			l = hopStereo[off]
			rr = hopStereo[off+1]
		}
		fftBuf[start+n] = complex(float64(l)*w, float64(rr)*w)
	}
	gain := r.computeSmoothedWienerGain(&fftBuf, histFrames, qref)
	currFIR := r.designMinPhaseFIR(gain)

	frames := len(hopStereo) / 2
	out := make([]float32, len(hopStereo))
	tailFrames := 0
	if r.haveFIRTail {
		tailFrames = minPhaseTaps
	}

	for i := 0; i < frames; i++ {
		var yCurrL, yCurrR, yPrevL, yPrevR float64
		for tap := 0; tap < minPhaseTaps; tap++ {
			idx := i - tap
			var xl, xr float64
			if idx >= 0 {
				xl = float64(hopStereo[2*idx])
				xr = float64(hopStereo[2*idx+1])
			} else {
				tailIdx := tailFrames + idx
				if tailIdx >= 0 && tailIdx < tailFrames {
					xl = float64(r.firInputTail[2*tailIdx])
					xr = float64(r.firInputTail[2*tailIdx+1])
				}
			}
			hc := currFIR[tap]
			yCurrL += hc * xl
			yCurrR += hc * xr
			if r.havePrevFIR {
				hp := r.prevFIR[tap]
				yPrevL += hp * xl
				yPrevR += hp * xr
			}
		}
		if r.havePrevFIR && frames > 1 {
			alpha := 0.5 * (1.0 - math.Cos(math.Pi*float64(i)/float64(frames-1)))
			out[2*i] = float32((1-alpha)*yPrevL + alpha*yCurrL)
			out[2*i+1] = float32((1-alpha)*yPrevR + alpha*yCurrR)
		} else {
			out[2*i] = float32(yCurrL)
			out[2*i+1] = float32(yCurrR)
		}
	}

	return out, currFIR
}

func (r *Restorer) updateFIRTail(stereo []float32) {
	needFloats := minPhaseTaps * 2
	if len(stereo) >= needFloats {
		copy(r.firInputTail[:], stereo[len(stereo)-needFloats:])
		r.haveFIRTail = true
		return
	}
	prevAvail := 0
	if r.haveFIRTail {
		prevAvail = needFloats
	}
	keep := min(prevAvail, needFloats-len(stereo))
	if keep > 0 {
		copy(r.firInputTail[:keep], r.firInputTail[needFloats-keep:needFloats])
	}
	copy(r.firInputTail[keep:], stereo)
	if keep+len(stereo) < needFloats {
		// Shift to right-align partial startup tail.
		shift := needFloats - (keep + len(stereo))
		copy(r.firInputTail[shift:], r.firInputTail[:keep+len(stereo)])
		clear(r.firInputTail[:shift])
	}
	r.haveFIRTail = true
}

// designMinPhaseFIR converts 1025-bin magnitude gains in [minGain, 1] into a
// causal minimum-phase FIR of length minPhaseTaps via real-cepstrum lifting.
func (r *Restorer) designMinPhaseFIR(gain [SpectrumBins]float64) [minPhaseTaps]float64 {
	const half = minPhaseFFT / 2 // 128
	const ratio = (SpectrumBins - 1) / half
	var work [minPhaseFFT]complex128
	for k := 0; k <= half; k++ {
		var gSum float64
		lo := k * ratio
		hi := min(SpectrumBins, lo+ratio)
		if k == half {
			gSum = gain[SpectrumBins-1]
		} else {
			for j := lo; j < hi; j++ {
				gSum += gain[j]
			}
			gSum /= float64(max(1, hi-lo))
		}
		lg := math.Log(max(1e-4, min(1.0, gSum)))
		work[k] = complex(lg, 0)
		if k > 0 && k < half {
			work[minPhaseFFT-k] = complex(lg, 0)
		}
	}

	r.plan256.inverse(work[:])
	// Causal cepstral window: 1 at 0 and N/2, 2 on 1..N/2-1, 0 on N/2+1..N-1.
	for n := 1; n < half; n++ {
		work[n] = complex(2*real(work[n]), 0)
	}
	work[0] = complex(real(work[0]), 0)
	work[half] = complex(real(work[half]), 0)
	for n := half + 1; n < minPhaseFFT; n++ {
		work[n] = 0
	}

	r.plan256.forward(work[:])
	for k := range work {
		work[k] = cmplx.Exp(work[k])
	}
	r.plan256.inverse(work[:])

	var h [minPhaseTaps]float64
	const fadeStart = minPhaseTaps * 3 / 4
	for i := 0; i < minPhaseTaps; i++ {
		v := real(work[i])
		if i >= fadeStart {
			u := float64(i-fadeStart) / float64(minPhaseTaps-fadeStart)
			v *= 0.5 * (1.0 + math.Cos(math.Pi*u))
		}
		h[i] = v
	}
	return h
}

// applyTruePeakGuard smoothly bounds gain so the 4x-oversampled true peak stays
// at or below ceiling without step clicks.
func (r *Restorer) applyTruePeakGuard(stereo []float32, ceiling float64) {
	tp := MeasureTruePeakLinear(stereo)
	if tp <= ceiling || tp <= 0 {
		r.prevEnvGain = 1.0
		return
	}
	targetGain := ceiling / tp
	frames := len(stereo) / 2
	startGain := r.prevEnvGain
	ramp := min(frames, 128)
	for i := 0; i < frames; i++ {
		g := targetGain
		if i < ramp && ramp > 1 {
			alpha := 0.5 * (1.0 - math.Cos(math.Pi*float64(i)/float64(ramp-1)))
			g = (1-alpha)*startGain + alpha*targetGain
		}
		// Never allow a partial ramp-down sample to exceed hard safety margin.
		if g > targetGain && (math.Abs(float64(stereo[2*i]))*g > ceiling || math.Abs(float64(stereo[2*i+1]))*g > ceiling) {
			g = targetGain
		}
		l := float64(stereo[2*i]) * g
		rr := float64(stereo[2*i+1]) * g
		stereo[2*i] = float32(softCeiling(l, ceiling))
		stereo[2*i+1] = float32(softCeiling(rr, ceiling))
	}
	r.prevEnvGain = targetGain

	// Re-check 4x inter-sample true peak; if inter-sample ringing slightly exceeds
	// ceiling, apply a uniform scalar trim so strict true-peak bound always holds.
	if tp2 := MeasureTruePeakLinear(stereo); tp2 > ceiling {
		trim := (ceiling * 0.999) / tp2
		for i := range stereo {
			stereo[i] = float32(float64(stereo[i]) * trim)
		}
		r.prevEnvGain *= trim
	}
}

func softCeiling(x, ceiling float64) float64 {
	if math.Abs(x) <= ceiling {
		return x
	}
	if x > 0 {
		return ceiling
	}
	return -ceiling
}

func (r *Restorer) isEditSafe(orig, cand []float32, tpBefore, ceiling float64, edited bool, passiveTailSq float64) bool {
	if len(orig) != len(cand) {
		return false
	}
	for _, v := range cand {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return false
		}
	}
	rmsBefore := stereoRMS(orig)
	rmsAfter := stereoRMS(cand)
	maxRatio := math.Pow(10, r.cfg.MaxBlockGainDB/20.0)
	refRMS := math.Sqrt(rmsBefore*rmsBefore + max(0.0, passiveTailSq))
	if refRMS > 1e-6 && rmsAfter > refRMS*maxRatio {
		return false
	}
	if refRMS <= 1e-9 && rmsAfter > 1e-6 {
		return false
	}
	if edited {
		tpAfter := MeasureTruePeakLinear(cand)
		if tpAfter > max(ceiling, tpBefore)*1.02 && tpAfter > ceiling*1.02 {
			return false
		}
	}
	return true
}

func stereoRMS(stereo []float32) float64 {
	if len(stereo) == 0 {
		return 0
	}
	var sum float64
	for _, v := range stereo {
		f := float64(v)
		sum += f * f
	}
	return math.Sqrt(sum / float64(len(stereo)))
}

func linearToDB(v float64) float64 {
	if v <= 1e-12 {
		return -240.0
	}
	return 20 * math.Log10(v)
}

// 4-phase, 12-tap windowed-sinc polyphase interpolation filter coefficients
// (ITU-R BS.1770-4 style 4x oversampling true-peak estimator).
var truePeakPolyphase = initTruePeakPolyphase()

func initTruePeakPolyphase() [4][12]float64 {
	var coeffs [4][12]float64
	const taps = 12
	const half = taps / 2 // 6
	for phase := 0; phase < 4; phase++ {
		frac := float64(phase) / 4.0
		var sum float64
		for k := 0; k < taps; k++ {
			t := float64(k-(half-1)) - frac
			var s float64
			if math.Abs(t) < 1e-12 {
				s = 1.0
			} else {
				s = math.Sin(math.Pi*t) / (math.Pi * t)
			}
			// Symmetric Hamming window centered at t = 0 over [-half, +half].
			w := 0.54 + 0.46*math.Cos(math.Pi*t/float64(half))
			coeffs[phase][k] = s * w
			sum += coeffs[phase][k]
		}
		if sum != 0 {
			for k := 0; k < taps; k++ {
				coeffs[phase][k] /= sum
			}
		}
	}
	return coeffs
}

// MeasureTruePeakLinear computes the 4x-oversampled inter-sample true peak
// across both stereo channels.
func MeasureTruePeakLinear(stereo []float32) float64 {
	frames := len(stereo) / 2
	if frames == 0 {
		return 0
	}
	var peak float64
	for ch := 0; ch < 2; ch++ {
		for i := 0; i < frames; i++ {
			peak = max(peak, math.Abs(float64(stereo[2*i+ch])))
			for phase := 1; phase < 4; phase++ {
				c := &truePeakPolyphase[phase]
				var acc float64
				for k := 0; k < 12; k++ {
					idx := i + k - 5
					if idx >= 0 && idx < frames {
						acc += float64(stereo[2*idx+ch]) * c[k]
					}
				}
				peak = max(peak, math.Abs(acc))
			}
		}
	}
	return peak
}

// MeasureTruePeakDB computes the 4x-oversampled true peak in dBTP.
func MeasureTruePeakDB(stereo []float32) float64 {
	return linearToDB(MeasureTruePeakLinear(stereo))
}
