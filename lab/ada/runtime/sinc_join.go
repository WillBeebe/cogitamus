package runtime

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
)

const e2SincZeroCrossings = 12

// ResampleJoinContext preserves the exact Blackman-windowed sinc boundary state
// across a preview -> final join so incremental tail resampling matches
// capture.BuildCanonicalWAV byte-for-byte.
type ResampleJoinContext struct {
	SrcRate          int       `json:"src_rate"`
	DstRate          int       `json:"dst_rate"`
	PrefixSrcLen     int       `json:"prefix_src_len"`
	PreviewOutLen    int       `json:"preview_out_len"`
	SafePrefixOutLen int       `json:"safe_prefix_out_len"`
	ContextStartIdx  int       `json:"context_start_idx"`
	OverlapSamples   []float32 `json:"-"`
	PrefixSrcHash    string    `json:"prefix_src_hash"`
	SafePrefixSHA256 string    `json:"safe_prefix_sha256"`
	FullPreviewHash  string    `json:"full_preview_hash"`
	Valid            bool      `json:"valid"`
}

type sincPhaseKernel struct {
	baseOffset int
	kMin       int
	weights    []float64
	invWsum    float64
}

func gcdIntE2(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func sincBlackmanWeightE2(x, cutoff, radius, invTwoRadius float64) float64 {
	if math.Abs(x) > radius {
		return 0
	}
	u := x * cutoff
	var s float64
	if math.Abs(u) < 1e-12 {
		s = 1.0
	} else {
		pu := math.Pi * u
		s = math.Sin(pu) / pu
	}
	t := (x + radius) * invTwoRadius
	w := 0.42 - 0.5*math.Cos(2.0*math.Pi*t) + 0.08*math.Cos(4.0*math.Pi*t)
	return s * w
}

type polyphaseCacheEntry struct {
	up, down                     int
	cutoff, radius, invTwoRadius float64
	phases                       []sincPhaseKernel
}

var polyphaseCache sync.Map // map[[2]int]polyphaseCacheEntry

func buildPolyphaseKernels(srcRate, dstRate int) (up, down int, cutoff, radius, invTwoRadius float64, phases []sincPhaseKernel) {
	key := [2]int{srcRate, dstRate}
	if v, ok := polyphaseCache.Load(key); ok {
		e := v.(polyphaseCacheEntry)
		return e.up, e.down, e.cutoff, e.radius, e.invTwoRadius, e.phases
	}
	cutoff = float64(dstRate) / float64(srcRate)
	if cutoff > 1.0 {
		cutoff = 1.0
	}
	radius = float64(e2SincZeroCrossings) / cutoff
	invTwoRadius = 1.0 / (2.0 * radius)
	g := gcdIntE2(srcRate, dstRate)
	up = dstRate / g
	down = srcRate / g
	if up > 1024 {
		entry := polyphaseCacheEntry{up: up, down: down, cutoff: cutoff, radius: radius, invTwoRadius: invTwoRadius}
		polyphaseCache.Store(key, entry)
		return up, down, cutoff, radius, invTwoRadius, nil
	}
	phases = make([]sincPhaseKernel, up)
	for p := 0; p < up; p++ {
		baseOffset := (p * down) / up
		frac := float64((p*down)%up) / float64(up)
		kMin := int(math.Floor(frac - radius))
		kMax := int(math.Ceil(frac + radius))
		weights := make([]float64, kMax-kMin+1)
		var wsum float64
		for k := kMin; k <= kMax; k++ {
			x := float64(k) - frac
			w := sincBlackmanWeightE2(x, cutoff, radius, invTwoRadius)
			weights[k-kMin] = w
			wsum += w
		}
		var invWsum float64
		if math.Abs(wsum) > 1e-12 {
			invWsum = 1.0 / wsum
		}
		phases[p] = sincPhaseKernel{
			baseOffset: baseOffset,
			kMin:       kMin,
			weights:    weights,
			invWsum:    invWsum,
		}
	}
	polyphaseCache.Store(key, polyphaseCacheEntry{
		up: up, down: down, cutoff: cutoff, radius: radius, invTwoRadius: invTwoRadius, phases: phases,
	})
	return up, down, cutoff, radius, invTwoRadius, phases
}

func encodePCM16Bytes(samples []float32) ([]byte, error) {
	buf := make([]byte, len(samples)*2)
	offset := 0
	for i, s := range samples {
		v := float64(s)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("invalid non-finite sample at index %d", i)
		}
		var q int16
		switch {
		case v >= 1.0:
			q = 32767
		case v <= -1.0:
			q = -32768
		default:
			q = int16(math.Round(v * 32767.0))
		}
		binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(q))
		offset += 2
	}
	return buf, nil
}

func wrapCanonicalWAV(pcm16 []byte) ([]byte, error) {
	if len(pcm16)%2 != 0 {
		return nil, fmt.Errorf("odd PCM16 byte length %d", len(pcm16))
	}
	dataSize64 := int64(len(pcm16))
	if dataSize64 < 0 || dataSize64 > math.MaxUint32-36 {
		return nil, fmt.Errorf("PCM16 byte length %d exceeds WAV limits", len(pcm16))
	}
	dataSize := uint32(dataSize64)
	buf := make([]byte, capture.WAVHeaderBytes+len(pcm16))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(capture.CanonicalSampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(capture.CanonicalSampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)
	copy(buf[capture.WAVHeaderBytes:], pcm16)
	return buf, nil
}

func hashFloat32Slice(xs []float32) string {
	h := sha256.New()
	var tmp [4]byte
	for _, x := range xs {
		binary.LittleEndian.PutUint32(tmp[:], math.Float32bits(x))
		h.Write(tmp[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// IncrementalSincPreview resamples previewSamples to canonical 16 kHz PCM16 bytes
// and captures the exact ResampleJoinContext needed to compute any future appended
// tail byte-for-byte identically to capture.BuildCanonicalWAV.
func IncrementalSincPreview(previewSamples []float32, srcRate int) (previewPCM16 []byte, ctx ResampleJoinContext, err error) {
	if srcRate <= 0 {
		return nil, ResampleJoinContext{}, fmt.Errorf("invalid source sample rate %d", srcRate)
	}
	dstRate := capture.CanonicalSampleRate
	resampled := capture.ResampleSinc(previewSamples, srcRate, dstRate)
	previewPCM16, err = encodePCM16Bytes(resampled)
	if err != nil {
		return nil, ResampleJoinContext{}, err
	}

	pLen := len(previewSamples)
	outLen := len(resampled)
	ctx = ResampleJoinContext{
		SrcRate:         srcRate,
		DstRate:         dstRate,
		PrefixSrcLen:    pLen,
		PreviewOutLen:   outLen,
		PrefixSrcHash:   hashFloat32Slice(previewSamples),
		FullPreviewHash: sha256Hex(previewPCM16),
		Valid:           true,
	}

	if srcRate == dstRate {
		ctx.SafePrefixOutLen = outLen
		ctx.ContextStartIdx = pLen
		ctx.SafePrefixSHA256 = sha256Hex(previewPCM16)
		return previewPCM16, ctx, nil
	}

	up, down, _, radius, _, phases := buildPolyphaseKernels(srcRate, dstRate)
	safeOut := 0
	if len(phases) > 0 {
		for i := 0; i < outLen; i++ {
			q := i / up
			p := i % up
			ph := &phases[p]
			base := q*down + ph.baseOffset + ph.kMin
			if base+len(ph.weights) > pLen {
				break
			}
			safeOut = i + 1
		}
		ctxStart := pLen
		checkLimit := safeOut + up
		if checkLimit < outLen+up {
			checkLimit = outLen + up
		}
		for i := safeOut; i < checkLimit; i++ {
			q := i / up
			p := i % up
			ph := &phases[p]
			base := q*down + ph.baseOffset + ph.kMin
			if base < ctxStart {
				ctxStart = base
			}
		}
		if ctxStart < 0 {
			ctxStart = 0
		}
		if ctxStart > pLen {
			ctxStart = pLen
		}
		ctx.SafePrefixOutLen = safeOut
		ctx.ContextStartIdx = ctxStart
		ctx.OverlapSamples = make([]float32, pLen-ctxStart)
		copy(ctx.OverlapSamples, previewSamples[ctxStart:pLen])
	} else {
		step := float64(srcRate) / float64(dstRate)
		for i := 0; i < outLen; i++ {
			center := float64(i) * step
			jEnd := int(math.Ceil(center + radius))
			if jEnd >= pLen {
				break
			}
			safeOut = i + 1
		}
		ctxStart := int(math.Floor(float64(safeOut)*step - radius))
		if ctxStart < 0 {
			ctxStart = 0
		}
		if ctxStart > pLen {
			ctxStart = pLen
		}
		ctx.SafePrefixOutLen = safeOut
		ctx.ContextStartIdx = ctxStart
		ctx.OverlapSamples = make([]float32, pLen-ctxStart)
		copy(ctx.OverlapSamples, previewSamples[ctxStart:pLen])
	}

	ctx.SafePrefixSHA256 = sha256Hex(previewPCM16[:ctx.SafePrefixOutLen*2])
	return previewPCM16, ctx, nil
}

// IncrementalSincTail computes ONLY the boundary-corrected tail PCM16 bytes
// [ctx.SafePrefixOutLen, finalOutLen) from the carried-over ResampleJoinContext
// and newly appended source samples newTailSrc (finalSrc[P:N]).
// Splicing previewPCM16[:ctx.SafePrefixOutLen*2] + tailPCM16 + canonical WAV header
// reproduces capture.BuildCanonicalWAV(finalSrc, srcRate) BYTE-FOR-BYTE.
func IncrementalSincTail(ctx ResampleJoinContext, newTailSrc []float32) (tailPCM16 []byte, finalOutLen int, err error) {
	if !ctx.Valid || ctx.SrcRate <= 0 || ctx.DstRate != capture.CanonicalSampleRate {
		return nil, 0, errors.New("invalid resample join context")
	}
	totalSrcLen := ctx.PrefixSrcLen + len(newTailSrc)
	if totalSrcLen == 0 {
		return nil, 0, nil
	}
	if ctx.SrcRate == ctx.DstRate {
		tailPCM16, err = encodePCM16Bytes(newTailSrc)
		return tailPCM16, totalSrcLen, err
	}

	finalOutLen = int(math.Round(float64(totalSrcLen) * float64(ctx.DstRate) / float64(ctx.SrcRate)))
	if finalOutLen <= ctx.SafePrefixOutLen {
		return nil, finalOutLen, nil
	}

	window := make([]float32, len(ctx.OverlapSamples)+len(newTailSrc))
	copy(window, ctx.OverlapSamples)
	copy(window[len(ctx.OverlapSamples):], newTailSrc)

	tailLen := finalOutLen - ctx.SafePrefixOutLen
	tailOut := make([]float32, tailLen)

	up, down, cutoff, radius, invTwoRadius, phases := buildPolyphaseKernels(ctx.SrcRate, ctx.DstRate)
	if len(phases) > 0 {
		for idxOut := 0; idxOut < tailLen; idxOut++ {
			i := ctx.SafePrefixOutLen + idxOut
			q := i / up
			p := i % up
			ph := &phases[p]
			base := q*down + ph.baseOffset + ph.kMin
			if base >= 0 && base+len(ph.weights) <= totalSrcLen {
				var sum float64
				winBase := base - ctx.ContextStartIdx
				for k, w := range ph.weights {
					sum += float64(window[winBase+k]) * w
				}
				tailOut[idxOut] = float32(sum * ph.invWsum)
				continue
			}
			var sum, wsum float64
			for k, w := range ph.weights {
				j := base + k
				if j < 0 || j >= totalSrcLen {
					continue
				}
				sum += float64(window[j-ctx.ContextStartIdx]) * w
				wsum += w
			}
			if math.Abs(wsum) > 1e-12 {
				tailOut[idxOut] = float32(sum / wsum)
			}
		}
	} else {
		step := float64(ctx.SrcRate) / float64(ctx.DstRate)
		for idxOut := 0; idxOut < tailLen; idxOut++ {
			i := ctx.SafePrefixOutLen + idxOut
			center := float64(i) * step
			jStart := int(math.Floor(center - radius))
			if jStart < 0 {
				jStart = 0
			}
			jEnd := int(math.Ceil(center + radius))
			if jEnd >= totalSrcLen {
				jEnd = totalSrcLen - 1
			}
			var sum, wsum float64
			for j := jStart; j <= jEnd; j++ {
				x := float64(j) - center
				w := sincBlackmanWeightE2(x, cutoff, radius, invTwoRadius)
				if w == 0 {
					continue
				}
				sum += float64(window[j-ctx.ContextStartIdx]) * w
				wsum += w
			}
			if math.Abs(wsum) > 1e-12 {
				tailOut[idxOut] = float32(sum / wsum)
			}
		}
	}

	tailPCM16, err = encodePCM16Bytes(tailOut)
	return tailPCM16, finalOutLen, err
}
