package picture

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"
)

const (
	// AnalyzerWidth and AnalyzerHeight are the canonical dimensions expected by
	// the 144-tile 80x80 picture analyzer (base/channels/inputs.json).
	AnalyzerWidth  = width
	AnalyzerHeight = height
	// AnalyzerPixels is the number of luma samples in one 1280x720 frame.
	AnalyzerPixels = pixels
	// AnalyzerChromaBytes is the size in bytes of each quarter-resolution chroma plane.
	AnalyzerChromaBytes = pixels / 4

	// Render4KWidth and Render4KHeight are the explicit separate 4K render dimensions.
	// Native-resolution streams are never forced to 4K automatically.
	Render4KWidth  = 3840
	Render4KHeight = 2160

	// Limited-range BT.709 code bounds.
	LimitedYMin byte = 16
	LimitedYMax byte = 235
	LimitedCMin byte = 16
	LimitedCMax byte = 240
)

var (
	// ErrCorruptFrame indicates truncated, oversized, empty, or malformed frame bytes.
	ErrCorruptFrame = errors.New("picture: corrupt or truncated frame")
	// ErrInvalidDimensions indicates odd, non-positive, or overflowing frame dimensions.
	ErrInvalidDimensions = errors.New("picture: invalid frame dimensions")
	// ErrUnsupportedColor indicates an unrecognized ColorMeta tag.
	ErrUnsupportedColor = errors.New("picture: unsupported color metadata")
)

// ColorMatrix identifies the YCbCr color matrix of a planar YUV420p frame.
type ColorMatrix uint8

const (
	MatrixBT709 ColorMatrix = iota
	MatrixBT601
	MatrixBT2020
)

// ColorRange identifies studio/limited vs PC/full sample range.
type ColorRange uint8

const (
	RangeLimited ColorRange = iota // Y [16..235], U/V [16..240]
	RangeFull                      // Y/U/V [0..255]
)

// ColorPrimaries identifies color gamut primaries.
type ColorPrimaries uint8

const (
	PrimariesBT709 ColorPrimaries = iota
	PrimariesBT601
	PrimariesBT2020
)

// TransferCharacteristics identifies the electro-optical transfer function.
type TransferCharacteristics uint8

const (
	TransferBT709 TransferCharacteristics = iota
	TransferSRGB
	TransferPQ
)

// ColorMeta tags a frame's color space, range, primaries, and transfer function.
type ColorMeta struct {
	Matrix    ColorMatrix
	Range     ColorRange
	Primaries ColorPrimaries
	Transfer  TransferCharacteristics
}

// BT709Limited returns the canonical limited-range BT.709 color tags.
func BT709Limited() ColorMeta {
	return ColorMeta{
		Matrix:    MatrixBT709,
		Range:     RangeLimited,
		Primaries: PrimariesBT709,
		Transfer:  TransferBT709,
	}
}

// BT709Full returns full-range BT.709 color tags.
func BT709Full() ColorMeta {
	return ColorMeta{
		Matrix:    MatrixBT709,
		Range:     RangeFull,
		Primaries: PrimariesBT709,
		Transfer:  TransferBT709,
	}
}

// Valid reports whether all color tags hold recognized enum values.
func (c ColorMeta) Valid() bool {
	return c.Matrix <= MatrixBT2020 &&
		c.Range <= RangeFull &&
		c.Primaries <= PrimariesBT2020 &&
		c.Transfer <= TransferPQ
}

// IsBT709Limited reports whether c already matches limited-range BT.709.
func (c ColorMeta) IsBT709Limited() bool {
	return c.Matrix == MatrixBT709 && c.Range == RangeLimited
}

// RawFrame represents one planar 8-bit YUV420p video frame or still image at
// its native resolution with preserved timestamps, source ID, and color tags.
type RawFrame struct {
	SourceID  string
	Seq       uint64
	PTS       time.Duration
	ParentPTS time.Duration
	HasParent bool
	Deadline  time.Time
	Width     int
	Height    int
	Color     ColorMeta
	Data      []byte
}

// Clone returns a deep copy of f with an independent pixel buffer.
func (f RawFrame) Clone() RawFrame {
	cp := f
	cp.Data = slices.Clone(f.Data)
	return cp
}

// NormalizedFrame holds BOTH the immutable original native-resolution frame
// (never resized or overwritten) and the 1280x720 limited-range BT.709 YUV420p
// byte slice prepared for the 144-tile analyzer.
type NormalizedFrame struct {
	Original       RawFrame
	Analyzer       []byte
	AnalyzerColor  ColorMeta
	WasScaled      bool
	WasRangeMapped bool
	WasMatrixConv  bool
}

// YUV420pBytes computes the exact byte length of a planar 8-bit YUV420p frame
// of dimensions w x h. Both w and h must be positive even integers.
func YUV420pBytes(w, h int) (int, error) {
	if w < 2 || h < 2 || w%2 != 0 || h%2 != 0 {
		return 0, fmt.Errorf("%w: %dx%d must be positive even dimensions", ErrInvalidDimensions, w, h)
	}
	const maxDim = 16384
	if w > maxDim || h > maxDim {
		return 0, fmt.Errorf("%w: %dx%d exceeds maximum %d", ErrInvalidDimensions, w, h, maxDim)
	}
	yBytes := w * h
	uvBytes := (w / 2) * (h / 2)
	return yBytes + 2*uvBytes, nil
}

// ValidateRawFrame verifies that f has valid even dimensions, recognized color
// metadata, and an exact-length YUV420p buffer (rejecting corrupt/truncated data).
func ValidateRawFrame(f RawFrame) error {
	if !f.Color.Valid() {
		return fmt.Errorf("%w: %+v", ErrUnsupportedColor, f.Color)
	}
	want, err := YUV420pBytes(f.Width, f.Height)
	if err != nil {
		return err
	}
	if len(f.Data) != want {
		return fmt.Errorf("%w: %dx%d expects %d bytes, got %d", ErrCorruptFrame, f.Width, f.Height, want, len(f.Data))
	}
	return nil
}

var (
	fullToLimitedY [256]byte
	fullToLimitedC [256]byte
)

func init() {
	for i := range 256 {
		y := int(math.Round(16.0 + float64(i)*219.0/255.0))
		fullToLimitedY[i] = byte(min(235, max(16, y)))
		c := int(math.Round(128.0 + (float64(i)-128.0)*224.0/255.0))
		fullToLimitedC[i] = byte(min(240, max(16, c)))
	}
}

// FullToLimitedY maps one full-range [0..255] luma sample to limited-range [16..235].
func FullToLimitedY(y byte) byte { return fullToLimitedY[y] }

// FullToLimitedC maps one full-range [0..255] chroma sample to limited-range [16..240].
func FullToLimitedC(c byte) byte { return fullToLimitedC[c] }

// Normalize validates src, preserves an immutable copy of Original at its
// native resolution/timestamps/tags, and produces a tagged limited-range BT.709
// 1280x720 YUV420p frame for the 144-tile analyzer. Native output resolution is
// never forced to change.
func Normalize(src RawFrame) (*NormalizedFrame, error) {
	if err := ValidateRawFrame(src); err != nil {
		return nil, err
	}
	orig := src.Clone()
	out := &NormalizedFrame{
		Original:      orig,
		AnalyzerColor: BT709Limited(),
	}

	// Step 1: convert color to limited-range BT.709 at native resolution (or copy).
	work := orig.Data
	if orig.Color.Matrix != MatrixBT709 {
		converted, err := convertMatrixToBT709Limited(orig)
		if err != nil {
			return nil, err
		}
		work = converted
		out.WasMatrixConv = true
		out.WasRangeMapped = orig.Color.Range == RangeFull
	} else if orig.Color.Range == RangeFull {
		work = convertFullToLimitedBT709(orig.Width, orig.Height, orig.Data)
		out.WasRangeMapped = true
	}

	// Step 2: produce 1280x720 analyzer buffer without altering Original.
	if orig.Width == AnalyzerWidth && orig.Height == AnalyzerHeight {
		if &work[0] == &orig.Data[0] {
			out.Analyzer = slices.Clone(work)
		} else {
			out.Analyzer = work
		}
		return out, nil
	}

	scaledFrame, err := ScaleYUV420p(RawFrame{
		SourceID:  orig.SourceID,
		Seq:       orig.Seq,
		PTS:       orig.PTS,
		ParentPTS: orig.ParentPTS,
		HasParent: orig.HasParent,
		Deadline:  orig.Deadline,
		Width:     orig.Width,
		Height:    orig.Height,
		Color:     BT709Limited(),
		Data:      work,
	}, AnalyzerWidth, AnalyzerHeight)
	if err != nil {
		return nil, err
	}
	out.Analyzer = scaledFrame.Data
	out.WasScaled = true
	return out, nil
}

func convertFullToLimitedBT709(w, h int, data []byte) []byte {
	yBytes := w * h
	out := make([]byte, len(data))
	for i := range yBytes {
		out[i] = fullToLimitedY[data[i]]
	}
	for i := yBytes; i < len(data); i++ {
		out[i] = fullToLimitedC[data[i]]
	}
	return out
}

func matrixCoeffs(m ColorMatrix) (kr, kb float64) {
	switch m {
	case MatrixBT601:
		return 0.299, 0.114
	case MatrixBT2020:
		return 0.2627, 0.0593
	default: // MatrixBT709
		return 0.2126, 0.0722
	}
}

func convertMatrixToBT709Limited(src RawFrame) ([]byte, error) {
	w, h := src.Width, src.Height
	yBytes := w * h
	cw, ch := w/2, h/2
	uvBytes := cw * ch
	out := make([]byte, len(src.Data))

	srcKr, srcKb := matrixCoeffs(src.Color.Matrix)
	srcKg := 1.0 - srcKr - srcKb
	const dstKr = 0.2126
	const dstKb = 0.0722
	const dstKg = 1.0 - dstKr - dstKb

	full := src.Color.Range == RangeFull
	uSrc := src.Data[yBytes : yBytes+uvBytes]
	vSrc := src.Data[yBytes+uvBytes:]
	uDst := out[yBytes : yBytes+uvBytes]
	vDst := out[yBytes+uvBytes:]

	decodeY := func(b byte) float64 {
		if full {
			return float64(b) / 255.0
		}
		return sat((float64(b) - 16.0) / 219.0)
	}
	decodeC := func(b byte) float64 {
		if full {
			return (float64(b) - 128.0) / 255.0
		}
		return min(0.5, max(-0.5, (float64(b)-128.0)/224.0))
	}

	for y := range h {
		cy := y / 2
		rowOff := y * w
		cRowOff := cy * cw
		for x := range w {
			cx := x / 2
			yn := decodeY(src.Data[rowOff+x])
			cb := decodeC(uSrc[cRowOff+cx])
			cr := decodeC(vSrc[cRowOff+cx])

			r := sat(yn + 2.0*(1.0-srcKr)*cr)
			b := sat(yn + 2.0*(1.0-srcKb)*cb)
			g := sat((yn - srcKr*r - srcKb*b) / srcKg)

			y709 := dstKr*r + dstKg*g + dstKb*b
			yi := int(math.Round(16.0 + y709*219.0))
			out[rowOff+x] = byte(min(235, max(16, yi)))

			if y%2 == 0 && x%2 == 0 {
				cb709 := (b - y709) / (2.0 * (1.0 - dstKb))
				cr709 := (r - y709) / (2.0 * (1.0 - dstKr))
				ui := int(math.Round(128.0 + cb709*224.0))
				vi := int(math.Round(128.0 + cr709*224.0))
				uDst[cRowOff+cx] = byte(min(240, max(16, ui)))
				vDst[cRowOff+cx] = byte(min(240, max(16, vi)))
			}
		}
	}
	return out, nil
}

// Render4K explicitly scales src to 3840x2160 YUV420p using a separable
// Catmull-Rom cubic scaler while preserving timestamps, SourceID, and ColorMeta.
// A 4K render is always an explicit separate choice and never forced on native streams.
func Render4K(src RawFrame) (RawFrame, error) {
	return ScaleYUV420p(src, Render4KWidth, Render4KHeight)
}

// ScaleYUV420p resamples a planar YUV420p RawFrame to dstW x dstH using a
// separable Catmull-Rom cubic spline filter, preserving timestamps, SourceID,
// and ColorMeta. It never mutates src.Data.
func ScaleYUV420p(src RawFrame, dstW, dstH int) (RawFrame, error) {
	if err := ValidateRawFrame(src); err != nil {
		return RawFrame{}, err
	}
	dstBytes, err := YUV420pBytes(dstW, dstH)
	if err != nil {
		return RawFrame{}, err
	}
	out := src
	out.Width = dstW
	out.Height = dstH
	if src.Width == dstW && src.Height == dstH {
		out.Data = slices.Clone(src.Data)
		return out, nil
	}

	out.Data = make([]byte, dstBytes)
	srcYBytes := src.Width * src.Height
	srcUVBytes := (src.Width / 2) * (src.Height / 2)
	dstYBytes := dstW * dstH
	dstUVBytes := (dstW / 2) * (dstH / 2)

	yMin, yMax := 0, 255
	cMin, cMax := 0, 255
	if src.Color.Range == RangeLimited {
		yMin, yMax = int(LimitedYMin), int(LimitedYMax)
		cMin, cMax = int(LimitedCMin), int(LimitedCMax)
	}

	scalePlaneCubic(src.Data[:srcYBytes], src.Width, src.Height, out.Data[:dstYBytes], dstW, dstH, yMin, yMax)
	scalePlaneCubic(src.Data[srcYBytes:srcYBytes+srcUVBytes], src.Width/2, src.Height/2, out.Data[dstYBytes:dstYBytes+dstUVBytes], dstW/2, dstH/2, cMin, cMax)
	scalePlaneCubic(src.Data[srcYBytes+srcUVBytes:], src.Width/2, src.Height/2, out.Data[dstYBytes+dstUVBytes:], dstW/2, dstH/2, cMin, cMax)
	return out, nil
}

type cubicTap struct {
	idx [4]int
	w   [4]float64
}

func buildCubicTaps(srcN, dstN int) []cubicTap {
	taps := make([]cubicTap, dstN)
	scale := float64(srcN) / float64(dstN)
	for i := range dstN {
		pos := (float64(i)+0.5)*scale - 0.5
		base := int(math.Floor(pos))
		t := pos - float64(base)
		t2 := t * t
		t3 := t2 * t
		// Catmull-Rom cubic spline (a = -0.5): exact partition of unity (sum == 1.0).
		taps[i] = cubicTap{
			idx: [4]int{
				clampInt(base-1, 0, srcN-1),
				clampInt(base, 0, srcN-1),
				clampInt(base+1, 0, srcN-1),
				clampInt(base+2, 0, srcN-1),
			},
			w: [4]float64{
				-0.5*t + t2 - 0.5*t3,
				1.0 - 2.5*t2 + 1.5*t3,
				0.5*t + 2.0*t2 - 1.5*t3,
				-0.5*t2 + 0.5*t3,
			},
		}
	}
	return taps
}

func scalePlaneCubic(src []byte, srcW, srcH int, dst []byte, dstW, dstH int, lo, hi int) {
	xTaps := buildCubicTaps(srcW, dstW)
	yTaps := buildCubicTaps(srcH, dstH)
	tmp := make([]float64, srcH*dstW)

	// Horizontal pass across rows in parallel bands.
	runBands(srcH, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			sRow := src[y*srcW : (y+1)*srcW]
			tRow := tmp[y*dstW : (y+1)*dstW]
			for x, tap := range xTaps {
				tRow[x] = tap.w[0]*float64(sRow[tap.idx[0]]) +
					tap.w[1]*float64(sRow[tap.idx[1]]) +
					tap.w[2]*float64(sRow[tap.idx[2]]) +
					tap.w[3]*float64(sRow[tap.idx[3]])
			}
		}
	})

	// Vertical pass across output rows in parallel bands.
	runBands(dstH, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			tap := yTaps[y]
			r0 := tmp[tap.idx[0]*dstW : (tap.idx[0]+1)*dstW]
			r1 := tmp[tap.idx[1]*dstW : (tap.idx[1]+1)*dstW]
			r2 := tmp[tap.idx[2]*dstW : (tap.idx[2]+1)*dstW]
			r3 := tmp[tap.idx[3]*dstW : (tap.idx[3]+1)*dstW]
			dRow := dst[y*dstW : (y+1)*dstW]
			w0, w1, w2, w3 := tap.w[0], tap.w[1], tap.w[2], tap.w[3]
			for x := range dstW {
				v := int(math.Round(w0*r0[x] + w1*r1[x] + w2*r2[x] + w3*r3[x]))
				dRow[x] = byte(clampInt(v, lo, hi))
			}
		}
	})
}

func runBands(rows int, fn func(y0, y1 int)) {
	const workers = 3
	if rows < workers*16 {
		fn(0, rows)
		return
	}
	var wg sync.WaitGroup
	wg.Add(workers - 1)
	for j := 1; j < workers; j++ {
		y0 := j * rows / workers
		y1 := (j + 1) * rows / workers
		go func() {
			defer wg.Done()
			fn(y0, y1)
		}()
	}
	fn(0, rows/workers)
	wg.Wait()
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
