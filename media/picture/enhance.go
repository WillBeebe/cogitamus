package picture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/channels"
)

const (
	// DefaultMaxPixelDelta bounds the maximum absolute per-pixel luma edit in 8-bit codes.
	DefaultMaxPixelDelta = 4
	// DefaultMaxMeanLumaBias is the strict ceiling on frame-mean luma bias (codes),
	// correcting the legacy Filter.Apply +6.97 code brightness shift.
	DefaultMaxMeanLumaBias = 0.5
	// DefaultSpatialStrength is the conservative zero-mean detail enhancement weight.
	DefaultSpatialStrength = 0.14
	// DefaultTemporalStrength stabilizes sub-threshold temporal luma jitter causally.
	DefaultTemporalStrength = 0.25
)

var (
	// ErrEnhancerUninitialized indicates a nil Enhancer receiver.
	ErrEnhancerUninitialized = errors.New("picture: nil enhancer")
	// ErrDimensionMismatch indicates comparison inputs do not share identical WxH.
	ErrDimensionMismatch = errors.New("picture: frame dimension mismatch")
)

// EnhanceConfig configures the default-on causal production picture Enhancer.
type EnhanceConfig struct {
	Enabled           bool
	SpatialStrength   float64 // conservative detail weight (default 0.14)
	TemporalStrength  float64 // causal micro-jitter stabilization (default 0.25)
	MaxPixelDelta     int     // hard cap on |outY - srcY| per pixel (default 4)
	MaxMeanLumaBias   float64 // hard guard on |mean(outY - srcY)| (default 0.5)
	SceneCutMovedFrac float64 // causal moved-pixel threshold for history reset
	SceneCutMAD       float64 // causal MAD threshold (codes) for history reset
	Clock             channels.Clock
}

// DefaultEnhanceConfig returns locked production defaults read directly from
// channels.Production().
func DefaultEnhanceConfig() EnhanceConfig {
	prod := channels.Production()
	g := prod.Media.VideoGuards
	return EnhanceConfig{
		Enabled:           prod.Target.Enhance,
		SpatialStrength:   g.SpatialStrength,
		TemporalStrength:  g.TemporalStrength,
		MaxPixelDelta:     g.MaxPixelDelta,
		MaxMeanLumaBias:   g.MaxMeanLumaBias,
		SceneCutMovedFrac: g.SceneCutMovedFrac,
		SceneCutMAD:       g.SceneCutMAD,
		Clock:             channels.SystemClock{},
	}
}

// EnhanceStats reports counts-only and quality-guard outcomes for one frame.
type EnhanceStats struct {
	Applied       bool
	Bypassed      bool
	BypassReason  string // "", "disabled", "late", "cancelled", "invalid", "guard"
	SceneCut      bool
	SourceChanged bool
	HistoryReset  bool
	MeanLumaBias  float64
	MaxPixelDelta int
	Elapsed       time.Duration
}

// Enhancer performs default-on, zero-bias causal luma enhancement at native
// resolution while preserving chroma U/V bit-exact, auto-resetting temporal
// history on scene cuts and source changes, and bypassing to the exact original
// frame on disabled, late, cancelled, invalid, or guard-violating edits.
type Enhancer struct {
	cfg     EnhanceConfig
	clock   channels.Clock
	enabled atomic.Bool

	mu           sync.Mutex
	prevY        []byte
	hasPrev      bool
	lastSourceID string
	lastW        int
	lastH        int
	lastRange    ColorRange
	sceneCuts    uint64
	resets       uint64
	bypasses     uint64
	applied      uint64
}

// NewEnhancer constructs a production Enhancer. Zero/unset numeric parameters
// fall back to DefaultEnhanceConfig().
func NewEnhancer(cfg EnhanceConfig) *Enhancer {
	def := DefaultEnhanceConfig()
	if cfg.SpatialStrength <= 0 || cfg.SpatialStrength > 0.5 {
		cfg.SpatialStrength = def.SpatialStrength
	}
	if cfg.TemporalStrength < 0 || cfg.TemporalStrength > 0.5 {
		cfg.TemporalStrength = def.TemporalStrength
	}
	if cfg.MaxPixelDelta <= 0 || cfg.MaxPixelDelta > 16 {
		cfg.MaxPixelDelta = def.MaxPixelDelta
	}
	if cfg.MaxMeanLumaBias <= 0 || cfg.MaxMeanLumaBias > 1.0 {
		cfg.MaxMeanLumaBias = def.MaxMeanLumaBias
	}
	if cfg.SceneCutMovedFrac <= 0 {
		cfg.SceneCutMovedFrac = def.SceneCutMovedFrac
	}
	if cfg.SceneCutMAD <= 0 {
		cfg.SceneCutMAD = def.SceneCutMAD
	}
	clk := cfg.Clock
	if clk == nil {
		clk = channels.SystemClock{}
	}
	e := &Enhancer{
		cfg:   cfg,
		clock: clk,
	}
	e.enabled.Store(cfg.Enabled)
	return e
}

// Enabled reports whether causal enhancement is currently active.
func (e *Enhancer) Enabled() bool {
	if e == nil {
		return false
	}
	return e.enabled.Load()
}

// SetEnabled toggles causal enhancement live at the next safe frame boundary.
func (e *Enhancer) SetEnabled(enabled bool) {
	if e == nil {
		return
	}
	e.enabled.Store(enabled)
}

// Reset clears causal temporal history (e.g., on stream switch or discontinuity).
func (e *Enhancer) Reset() {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.hasPrev = false
	e.lastSourceID = ""
	e.lastW = 0
	e.lastH = 0
	e.prevY = nil
	e.resets++
	e.mu.Unlock()
}

// Counters returns cumulative applied, bypassed, scene-cut, and reset counts.
func (e *Enhancer) Counters() (applied, bypassed, sceneCuts, resets uint64) {
	if e == nil {
		return 0, 0, 0, 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.applied, e.bypasses, e.sceneCuts, e.resets
}

// Enhance processes src causally at its native resolution without mutating src.
// On disabled, late, cancelled, or guard-violating edits it returns an exact
// byte-identical clone of src with Bypassed=true.
func (e *Enhancer) Enhance(ctx context.Context, src RawFrame, discontinuity bool) (RawFrame, EnhanceStats, error) {
	if e == nil {
		return RawFrame{}, EnhanceStats{Bypassed: true, BypassReason: "invalid"}, ErrEnhancerUninitialized
	}
	if ctx == nil {
		ctx = context.Background()
	}
	start := e.clock.Now()

	if err := ValidateRawFrame(src); err != nil {
		e.mu.Lock()
		e.bypasses++
		e.mu.Unlock()
		return RawFrame{}, EnhanceStats{Bypassed: true, BypassReason: "invalid"}, err
	}

	bypass := func(reason string, sceneCut, srcChanged, histReset bool) (RawFrame, EnhanceStats, error) {
		e.mu.Lock()
		e.bypasses++
		e.mu.Unlock()
		return src.Clone(), EnhanceStats{
			Applied:       false,
			Bypassed:      true,
			BypassReason:  reason,
			SceneCut:      sceneCut,
			SourceChanged: srcChanged,
			HistoryReset:  histReset,
			Elapsed:       e.clock.Now().Sub(start),
		}, nil
	}

	if err := ctx.Err(); err != nil {
		return bypass("cancelled", false, false, false)
	}
	if !src.Deadline.IsZero() && !e.clock.Now().Before(src.Deadline) {
		return bypass("late", false, false, false)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	w, h := src.Width, src.Height
	yBytes := w * h
	srcY := src.Data[:yBytes]

	// Determine source/geometry change or causal scene cut BEFORE touching output.
	srcChanged := (src.SourceID != "" && e.lastSourceID != "" && src.SourceID != e.lastSourceID) ||
		(e.hasPrev && (w != e.lastW || h != e.lastH || src.Color.Range != e.lastRange))
	histReset := discontinuity || srcChanged
	sceneCut := false

	if !histReset && e.hasPrev && len(e.prevY) == yBytes {
		movedFrac, mad := estimateFrameDiff(e.prevY, srcY, w, h)
		if movedFrac >= e.cfg.SceneCutMovedFrac || mad >= e.cfg.SceneCutMAD {
			sceneCut = true
			histReset = true
			e.sceneCuts++
		}
	}
	if histReset {
		e.hasPrev = false
		e.resets++
	}

	// Keep causal input history aligned to the source stream even when disabled
	// so re-enabling enhancement live starts from accurate temporal history.
	savePrev := func() {
		if len(e.prevY) != yBytes {
			e.prevY = make([]byte, yBytes)
		}
		copy(e.prevY, srcY)
		e.hasPrev = true
		if src.SourceID != "" {
			e.lastSourceID = src.SourceID
		}
		e.lastW = w
		e.lastH = h
		e.lastRange = src.Color.Range
	}

	if !e.enabled.Load() {
		savePrev()
		e.bypasses++
		return src.Clone(), EnhanceStats{
			Applied:       false,
			Bypassed:      true,
			BypassReason:  "disabled",
			SceneCut:      sceneCut,
			SourceChanged: srcChanged,
			HistoryReset:  histReset,
			Elapsed:       e.clock.Now().Sub(start),
		}, nil
	}

	// Prepare output buffer with chroma U/V copied bit-exact from src.
	outData := make([]byte, len(src.Data))
	copy(outData[yBytes:], src.Data[yBytes:])
	outY := outData[:yBytes]

	yLo, yHi := 0, 255
	if src.Color.Range == RangeLimited {
		yLo, yHi = int(LimitedYMin), int(LimitedYMax)
	}

	usePrev := e.hasPrev && len(e.prevY) == yBytes
	prevY := e.prevY
	maxDelta := e.cfg.MaxPixelDelta
	sWeight := int(math.Round(e.cfg.SpatialStrength * 256.0))
	tWeight := int(math.Round(e.cfg.TemporalStrength * 256.0))

	var aborted atomic.Bool
	runBands(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			if y&31 == 0 {
				if ctx.Err() != nil || (!src.Deadline.IsZero() && !e.clock.Now().Before(src.Deadline)) {
					aborted.Store(true)
					return
				}
			}
			yUp := max(0, y-1) * w
			yMid := y * w
			yDn := min(h-1, y+1) * w
			for x := 0; x < w; x++ {
				xm := max(0, x-1)
				xp := min(w-1, x+1)
				c := int(srcY[yMid+x])

				// 3x3 box average for local zero-mean detail residual.
				sum9 := int(srcY[yUp+xm]) + int(srcY[yUp+x]) + int(srcY[yUp+xp]) +
					int(srcY[yMid+xm]) + c + int(srcY[yMid+xp]) +
					int(srcY[yDn+xm]) + int(srcY[yDn+x]) + int(srcY[yDn+xp])
				avg := (sum9 + 4) / 9
				detail := c - avg

				delta := 0
				// Mild edge-preserving spatial detail boost on real structure (3..20),
				// tapered near black/white limits to prevent clipping or haloing.
				ad := abs(detail)
				if ad >= 3 && ad <= 20 {
					headroom := min(c-yLo, yHi-c)
					if headroom > 4 {
						taper := min(16, headroom-4)
						d := (detail * sWeight * taper) >> 12
						delta += d
					}
				}

				// Gentle causal temporal stabilization for small sub-threshold jitter only.
				if usePrev {
					td := int(prevY[yMid+x]) - c
					if td >= -4 && td <= 4 && td != 0 {
						tBoost := (td * tWeight) >> 8
						delta += tBoost
					}
				}

				delta = clampInt(delta, -maxDelta, maxDelta)
				lo := min(c, yLo)
				hi := max(c, yHi)
				outY[yMid+x] = byte(clampInt(c+delta, lo, hi))
			}
		}
	})

	// Check cancellation / late deadline BEFORE committing the edit.
	if aborted.Load() || ctx.Err() != nil {
		savePrev()
		e.bypasses++
		reason := "late"
		if ctx.Err() != nil {
			reason = "cancelled"
		}
		return src.Clone(), EnhanceStats{
			Bypassed:      true,
			BypassReason:  reason,
			SceneCut:      sceneCut,
			SourceChanged: srcChanged,
			HistoryReset:  histReset,
			Elapsed:       e.clock.Now().Sub(start),
		}, nil
	}
	if !src.Deadline.IsZero() && !e.clock.Now().Before(src.Deadline) {
		savePrev()
		e.bypasses++
		return src.Clone(), EnhanceStats{
			Bypassed:      true,
			BypassReason:  "late",
			SceneCut:      sceneCut,
			SourceChanged: srcChanged,
			HistoryReset:  histReset,
			Elapsed:       e.clock.Now().Sub(start),
		}, nil
	}

	// Measure exact frame mean luma shift and cancel any residual DC bias so
	// |MeanLumaBias| stays strictly <= MaxMeanLumaBias (0.5 codes).
	var sumShift int64
	maxSeenDelta := 0
	for i := range yBytes {
		d := int(outY[i]) - int(srcY[i])
		sumShift += int64(d)
		if ad := abs(d); ad > maxSeenDelta {
			maxSeenDelta = ad
		}
	}
	meanBias := float64(sumShift) / float64(yBytes)
	if math.Abs(meanBias) > e.cfg.MaxMeanLumaBias*0.5 {
		step := 1
		if meanBias > 0 {
			step = -1
		}
		target := int64(math.Round(float64(yBytes) * e.cfg.MaxMeanLumaBias * 0.25))
		for i := range yBytes {
			if sumShift <= target && sumShift >= -target {
				break
			}
			c := int(srcY[i])
			nv := int(outY[i]) + step
			lo := min(c, yLo)
			hi := max(c, yHi)
			if nv >= lo && nv <= hi && abs(nv-c) <= maxDelta {
				outY[i] = byte(nv)
				sumShift += int64(step)
			}
		}
		meanBias = float64(sumShift) / float64(yBytes)
		maxSeenDelta = 0
		for i := range yBytes {
			if ad := abs(int(outY[i]) - int(srcY[i])); ad > maxSeenDelta {
				maxSeenDelta = ad
			}
		}
	}

	// Final safety guards: chroma bit-exact, bounded delta, zero brightness bias.
	if !bytes.Equal(outData[yBytes:], src.Data[yBytes:]) ||
		maxSeenDelta > maxDelta ||
		math.Abs(meanBias) > e.cfg.MaxMeanLumaBias {
		savePrev()
		e.bypasses++
		return src.Clone(), EnhanceStats{
			Bypassed:      true,
			BypassReason:  "guard",
			SceneCut:      sceneCut,
			SourceChanged: srcChanged,
			HistoryReset:  histReset,
			MeanLumaBias:  meanBias,
			MaxPixelDelta: maxSeenDelta,
			Elapsed:       e.clock.Now().Sub(start),
		}, nil
	}

	savePrev()
	e.applied++
	out := src
	out.Data = outData
	return out, EnhanceStats{
		Applied:       true,
		SceneCut:      sceneCut,
		SourceChanged: srcChanged,
		HistoryReset:  histReset,
		MeanLumaBias:  meanBias,
		MaxPixelDelta: maxSeenDelta,
		Elapsed:       e.clock.Now().Sub(start),
	}, nil
}

func estimateFrameDiff(prevY, curY []byte, w, h int) (movedFrac, mad float64) {
	stride := 4
	if w < 16 || h < 16 {
		stride = 1
	}
	var sumAbs, moved, count int64
	for y := stride / 2; y < h; y += stride {
		row := y * w
		for x := stride / 2; x < w; x += stride {
			d := abs(int(curY[row+x]) - int(prevY[row+x]))
			sumAbs += int64(d)
			if d > 12 {
				moved++
			}
			count++
		}
	}
	if count == 0 {
		return 0, 0
	}
	return float64(moved) / float64(count), float64(sumAbs) / float64(count)
}

// QualityMetrics captures aligned luma quality and chroma preservation metrics
// between a reference frame and a candidate processed frame.
type QualityMetrics struct {
	PSNR           float64
	SSIM           float64
	MeanLumaBias   float64
	MaxPixelDelta  int
	ChromaBitExact bool
}

// TemporalMetrics captures frame-to-frame temporal consistency against a
// reference sequence (lower MeanFlicker / MaxFlicker is better).
type TemporalMetrics struct {
	MeanFlicker float64
	MaxFlicker  float64
	Pairs       int
}

// ComparisonReport compares matched plain scaling, the legacy Filter.Apply,
// and the production causal Enhancer over aligned reference frames.
type ComparisonReport struct {
	Frames               int
	PlainScaler          QualityMetrics
	LegacyFilter         QualityMetrics
	CandidateEnhancer    QualityMetrics
	LegacyTemporal       TemporalMetrics
	CandidateTemporal    TemporalMetrics
	CandidateBeatsLegacy bool
}

// MeasureQuality computes luma PSNR (dB), 8x8 windowed SSIM, MeanLumaBias
// (mean(cand - ref)), MaxPixelDelta, and bit-exact chroma equality.
func MeasureQuality(ref, cand RawFrame) (QualityMetrics, error) {
	if err := ValidateRawFrame(ref); err != nil {
		return QualityMetrics{}, err
	}
	if err := ValidateRawFrame(cand); err != nil {
		return QualityMetrics{}, err
	}
	if ref.Width != cand.Width || ref.Height != cand.Height {
		return QualityMetrics{}, fmt.Errorf("%w: ref %dx%d != cand %dx%d", ErrDimensionMismatch, ref.Width, ref.Height, cand.Width, cand.Height)
	}
	w, h := ref.Width, ref.Height
	yBytes := w * h
	refY := ref.Data[:yBytes]
	candY := cand.Data[:yBytes]

	var sumSq float64
	var sumBias int64
	maxDelta := 0
	for i := range yBytes {
		d := int(candY[i]) - int(refY[i])
		sumBias += int64(d)
		sumSq += float64(d * d)
		if ad := abs(d); ad > maxDelta {
			maxDelta = ad
		}
	}
	mse := sumSq / float64(yBytes)
	psnr := math.Inf(1)
	if mse > 0 {
		psnr = 10.0 * math.Log10((255.0*255.0)/mse)
	}
	ssim := computeWindowedSSIM(refY, candY, w, h)
	return QualityMetrics{
		PSNR:           psnr,
		SSIM:           ssim,
		MeanLumaBias:   float64(sumBias) / float64(yBytes),
		MaxPixelDelta:  maxDelta,
		ChromaBitExact: bytes.Equal(ref.Data[yBytes:], cand.Data[yBytes:]),
	}, nil
}

func computeWindowedSSIM(a, b []byte, w, h int) float64 {
	const (
		win = 8
		c1  = (0.01 * 255.0) * (0.01 * 255.0)
		c2  = (0.03 * 255.0) * (0.03 * 255.0)
	)
	if w < win || h < win {
		return blockSSIM(a, b, w, 0, 0, w, h, c1, c2)
	}
	var sum float64
	blocks := 0
	for y := 0; y+win <= h; y += win {
		for x := 0; x+win <= w; x += win {
			sum += blockSSIM(a, b, w, x, y, win, win, c1, c2)
			blocks++
		}
	}
	if blocks == 0 {
		return 1.0
	}
	return sum / float64(blocks)
}

func blockSSIM(a, b []byte, stride, x0, y0, bw, bh int, c1, c2 float64) float64 {
	n := float64(bw * bh)
	var sumA, sumB, sumAA, sumBB, sumAB float64
	for y := y0; y < y0+bh; y++ {
		off := y*stride + x0
		for x := range bw {
			va := float64(a[off+x])
			vb := float64(b[off+x])
			sumA += va
			sumB += vb
			sumAA += va * va
			sumBB += vb * vb
			sumAB += va * vb
		}
	}
	muA := sumA / n
	muB := sumB / n
	varA := max(0.0, sumAA/n-muA*muA)
	varB := max(0.0, sumBB/n-muB*muB)
	covAB := sumAB/n - muA*muB
	num := (2*muA*muB + c1) * (2*covAB + c2)
	den := (muA*muA + muB*muB + c1) * (varA + varB + c2)
	if den == 0 {
		return 1.0
	}
	return num / den
}

// MeasureTemporalConsistency computes frame-to-frame temporal residual error
// between consecutive candidate frames and consecutive reference frames.
func MeasureTemporalConsistency(refs, cands []RawFrame) (TemporalMetrics, error) {
	if len(refs) != len(cands) || len(refs) < 2 {
		return TemporalMetrics{}, fmt.Errorf("%w: need >=2 aligned frames, got %d vs %d", ErrCorruptFrame, len(refs), len(cands))
	}
	var totalFlicker, maxFlicker float64
	pairs := len(refs) - 1
	for i := 1; i < len(refs); i++ {
		if err := ValidateRawFrame(refs[i]); err != nil {
			return TemporalMetrics{}, err
		}
		if err := ValidateRawFrame(cands[i]); err != nil {
			return TemporalMetrics{}, err
		}
		if refs[i].Width != cands[i].Width || refs[i].Height != cands[i].Height ||
			refs[i].Width != refs[i-1].Width || refs[i].Height != refs[i-1].Height {
			return TemporalMetrics{}, ErrDimensionMismatch
		}
		yBytes := refs[i].Width * refs[i].Height
		var sumDiff int64
		for p := range yBytes {
			refStep := int(refs[i].Data[p]) - int(refs[i-1].Data[p])
			candStep := int(cands[i].Data[p]) - int(cands[i-1].Data[p])
			sumDiff += int64(abs(candStep - refStep))
		}
		f := float64(sumDiff) / float64(yBytes)
		totalFlicker += f
		if f > maxFlicker {
			maxFlicker = f
		}
	}
	return TemporalMetrics{
		MeanFlicker: totalFlicker / float64(pairs),
		MaxFlicker:  maxFlicker,
		Pairs:       pairs,
	}, nil
}

// CompareEnhancers evaluates matched plain scaling, legacy Filter.Apply, and
// the production causal Enhancer over aligned frames (e.g. 720p inputs against
// matched 720p or 1080p reference frames).
func CompareEnhancers(ctx context.Context, model base.Model, refs []RawFrame, inputs []RawFrame) (ComparisonReport, error) {
	if len(refs) == 0 || len(refs) != len(inputs) {
		return ComparisonReport{}, fmt.Errorf("%w: mismatched frame counts %d vs %d", ErrCorruptFrame, len(refs), len(inputs))
	}
	legacy, err := New(model)
	if err != nil {
		return ComparisonReport{}, err
	}
	candEnh := NewEnhancer(DefaultEnhanceConfig())

	var plainList, legacyList, candList []RawFrame
	var plainAgg, legacyAgg, candAgg QualityMetrics
	plainAgg.ChromaBitExact = true
	legacyAgg.ChromaBitExact = true
	candAgg.ChromaBitExact = true

	accum := func(dst *QualityMetrics, m QualityMetrics) {
		if math.IsInf(m.PSNR, 1) {
			dst.PSNR += 100.0
		} else {
			dst.PSNR += m.PSNR
		}
		dst.SSIM += m.SSIM
		dst.MeanLumaBias += m.MeanLumaBias
		if m.MaxPixelDelta > dst.MaxPixelDelta {
			dst.MaxPixelDelta = m.MaxPixelDelta
		}
		dst.ChromaBitExact = dst.ChromaBitExact && m.ChromaBitExact
	}

	legacyBuf := make([]byte, FrameBytes)
	for i := range inputs {
		ref := refs[i]
		in := inputs[i]

		// 1. Plain scaler baseline (Catmull-Rom cubic scaling to ref WxH, or clone if same size).
		plainOut, err := ScaleYUV420p(in, ref.Width, ref.Height)
		if err != nil {
			return ComparisonReport{}, err
		}
		qmPlain, err := MeasureQuality(ref, plainOut)
		if err != nil {
			return ComparisonReport{}, err
		}
		accum(&plainAgg, qmPlain)
		plainList = append(plainList, plainOut)

		// 2. Legacy Filter.Apply (operates at 1280x720, then scaled to ref WxH if needed).
		norm, err := Normalize(in)
		if err != nil {
			return ComparisonReport{}, err
		}
		if _, err := legacy.Apply(norm.Analyzer, legacyBuf); err != nil {
			return ComparisonReport{}, err
		}
		legacy720 := RawFrame{
			SourceID: in.SourceID,
			Seq:      in.Seq,
			PTS:      in.PTS,
			Width:    AnalyzerWidth,
			Height:   AnalyzerHeight,
			Color:    BT709Limited(),
			Data:     slices.Clone(legacyBuf),
		}
		legacyOut, err := ScaleYUV420p(legacy720, ref.Width, ref.Height)
		if err != nil {
			return ComparisonReport{}, err
		}
		qmLegacy, err := MeasureQuality(ref, legacyOut)
		if err != nil {
			return ComparisonReport{}, err
		}
		accum(&legacyAgg, qmLegacy)
		legacyList = append(legacyList, legacyOut)

		// 3. Candidate causal Enhancer (at native resolution, then scaled to ref WxH if needed).
		enhOut, _, err := candEnh.Enhance(ctx, in, false)
		if err != nil {
			return ComparisonReport{}, err
		}
		candOut, err := ScaleYUV420p(enhOut, ref.Width, ref.Height)
		if err != nil {
			return ComparisonReport{}, err
		}
		qmCand, err := MeasureQuality(ref, candOut)
		if err != nil {
			return ComparisonReport{}, err
		}
		accum(&candAgg, qmCand)
		candList = append(candList, candOut)
	}

	n := float64(len(refs))
	finalize := func(m *QualityMetrics) {
		m.PSNR /= n
		m.SSIM /= n
		m.MeanLumaBias /= n
	}
	finalize(&plainAgg)
	finalize(&legacyAgg)
	finalize(&candAgg)

	rep := ComparisonReport{
		Frames:            len(refs),
		PlainScaler:       plainAgg,
		LegacyFilter:      legacyAgg,
		CandidateEnhancer: candAgg,
		CandidateBeatsLegacy: candAgg.PSNR > legacyAgg.PSNR &&
			candAgg.SSIM > legacyAgg.SSIM &&
			math.Abs(candAgg.MeanLumaBias) < math.Abs(legacyAgg.MeanLumaBias),
	}
	if len(refs) >= 2 {
		if rep.LegacyTemporal, err = MeasureTemporalConsistency(refs, legacyList); err != nil {
			return ComparisonReport{}, err
		}
		if rep.CandidateTemporal, err = MeasureTemporalConsistency(refs, candList); err != nil {
			return ComparisonReport{}, err
		}
	}
	_ = plainList
	return rep, nil
}
