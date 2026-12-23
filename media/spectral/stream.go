package spectral

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/WillBeebe/fari/wire/million"
)

const (
	// SampleRate is the expected audio sample rate in Hz.
	SampleRate = 44100
	// HopFrames is the stride between consecutive spectral hops in stereo frames.
	HopFrames = hopSize
	// WindowFrames is the FFT analysis window width in stereo frames.
	WindowFrames = fftWidth
	// CenteredLookahead is the number of future stereo frames required by ModeCentered.
	CenteredLookahead = fftWidth / 2
	// CausalLookahead is the number of future stereo frames required by ModeCausal.
	CausalLookahead = 0
	// StereoFrameBytes is the byte size of one interleaved float32 little-endian stereo frame.
	StereoFrameBytes = 8
)

var (
	// ErrEmptyStream is returned when Flush is called before any PCM frames are pushed.
	ErrEmptyStream = errors.New("spectral: empty PCM stream")
	// ErrStreamFlushed is returned when pushing samples after Flush without Reset.
	ErrStreamFlushed = errors.New("spectral: stream already flushed; call Reset")
	// ErrInvalidMode is returned when an unsupported Mode is supplied.
	ErrInvalidMode = errors.New("spectral: unsupported analysis mode")
)

// Mode selects how the 2048-frame spectral window aligns relative to each hop.
type Mode uint8

const (
	// ModeCentered centers the 2048-frame FFT window at hop*512, requiring 1024
	// future frames (23.22 ms at 44.1 kHz) and matching spectral.Analyze bit-for-bit.
	ModeCentered Mode = iota
	// ModeCausal aligns the 2048-frame FFT window to end at the current hop boundary,
	// requiring 0 future frames for low-delay monitoring.
	ModeCausal
)

// String returns a human-readable mode name.
func (m Mode) String() string {
	switch m {
	case ModeCentered:
		return "centered"
	case ModeCausal:
		return "causal"
	default:
		return fmt.Sprintf("Mode(%d)", uint8(m))
	}
}

// LookaheadFrames returns the future-frame lookahead required by m.
func (m Mode) LookaheadFrames() int {
	if m == ModeCausal {
		return CausalLookahead
	}
	return CenteredLookahead
}

// LookaheadDuration returns the future lookahead duration at SampleRate (44.1 kHz).
func (m Mode) LookaheadDuration() time.Duration {
	return time.Duration(m.LookaheadFrames()) * time.Second / SampleRate
}

// Hop is one emitted spectral observation with aligned sample indices.
type Hop struct {
	Hop         uint64
	SampleIndex uint64
	WindowStart uint64
	WindowEnd   uint64
	Lookahead   int
	Word        million.Word
	Levels      [24]float64
}

// StreamAnalyzer incrementally consumes interleaved stereo float32 PCM and
// emits 8-glyph Fari words per 512-frame hop in either ModeCentered or ModeCausal.
// It is persistent across hops within a stream and not safe for concurrent callers.
type StreamAnalyzer struct {
	mode          Mode
	spec          *spectrum
	buf           []float32
	bufStart      uint64
	totalSamples  uint64
	nextHopSample uint64
	hopCount      uint64
	hasData       bool
	flushed       bool
	rem           [StereoFrameBytes]byte
	remN          int
	window        [fftWidth * 2]float32
}

// NewStreamAnalyzer constructs a persistent streaming spectral analyzer for mode.
func NewStreamAnalyzer(mode Mode) (*StreamAnalyzer, error) {
	if mode != ModeCentered && mode != ModeCausal {
		return nil, fmt.Errorf("%w: %d", ErrInvalidMode, mode)
	}
	return &StreamAnalyzer{
		mode: mode,
		spec: newSpectrum(),
	}, nil
}

// Mode returns the configured analysis mode.
func (a *StreamAnalyzer) Mode() Mode { return a.mode }

// Lookahead returns the future-frame lookahead required by the analyzer's mode.
func (a *StreamAnalyzer) Lookahead() int { return a.mode.LookaheadFrames() }

// SamplesPushed returns the absolute sample cursor reached by pushed frames.
func (a *StreamAnalyzer) SamplesPushed() uint64 { return a.totalSamples }

// HopsEmitted returns the number of hops emitted since the last Reset.
func (a *StreamAnalyzer) HopsEmitted() uint64 { return a.hopCount }

// NextSampleIndex returns the sample index that the next emitted hop will anchor on.
func (a *StreamAnalyzer) NextSampleIndex() uint64 { return a.nextHopSample }

// Reset clears all buffered audio, sample counters, and hop history so the
// analyzer can be reused for a fresh stream or epoch without reallocating FFT tables.
func (a *StreamAnalyzer) Reset() {
	a.buf = a.buf[:0]
	a.bufStart = 0
	a.totalSamples = 0
	a.nextHopSample = 0
	a.hopCount = 0
	a.hasData = false
	a.flushed = false
	a.remN = 0
	clear(a.window[:])
}

// ResetAt clears buffered window history after a stream discontinuity while
// aligning the sample cursor to sampleIndex and keeping hop indices monotonic.
func (a *StreamAnalyzer) ResetAt(sampleIndex uint64) {
	a.buf = a.buf[:0]
	a.bufStart = sampleIndex
	a.totalSamples = sampleIndex
	a.nextHopSample = sampleIndex
	a.hasData = false
	a.flushed = false
	a.remN = 0
	clear(a.window[:])
}

// PushBytes ingests headerless interleaved stereo float32 little-endian PCM bytes
// of arbitrary chunking and emits all spectral hops ready without exceeding the
// configured lookahead.
func (a *StreamAnalyzer) PushBytes(raw []byte) ([]Hop, error) {
	if a.flushed {
		return nil, ErrStreamFlushed
	}
	if len(raw) == 0 {
		return nil, nil
	}

	// Validate incoming bytes before mutating buffered state.
	totalBytes := a.remN + len(raw)
	fullFrames := totalBytes / StereoFrameBytes
	newRemN := totalBytes % StereoFrameBytes

	var parsed []float32
	if fullFrames > 0 {
		parsed = make([]float32, 0, fullFrames*2)
		offset := 0
		if a.remN > 0 {
			var first [StereoFrameBytes]byte
			copy(first[:], a.rem[:a.remN])
			take := StereoFrameBytes - a.remN
			copy(first[a.remN:], raw[:take])
			l, r, err := parseStereoFrame(first[:])
			if err != nil {
				return nil, err
			}
			parsed = append(parsed, l, r)
			offset = take
		}
		for offset+StereoFrameBytes <= len(raw) {
			l, r, err := parseStereoFrame(raw[offset : offset+StereoFrameBytes])
			if err != nil {
				return nil, err
			}
			parsed = append(parsed, l, r)
			offset += StereoFrameBytes
		}
	}

	if newRemN > 0 {
		if fullFrames == 0 {
			copy(a.rem[a.remN:], raw)
		} else {
			tailStart := len(raw) - newRemN
			copy(a.rem[:], raw[tailStart:])
		}
	}
	a.remN = newRemN

	if len(parsed) == 0 {
		return nil, nil
	}
	return a.appendAndDrain(parsed)
}

// PushFrames ingests interleaved stereo float32 samples (length must be even:
// [L0, R0, L1, R1, ...]) and emits all ready spectral hops.
func (a *StreamAnalyzer) PushFrames(stereo []float32) ([]Hop, error) {
	if a.flushed {
		return nil, ErrStreamFlushed
	}
	if a.remN != 0 {
		return nil, fmt.Errorf("spectral: unaligned byte remainder before PushFrames: %w", io.ErrUnexpectedEOF)
	}
	if len(stereo)%2 != 0 {
		return nil, errors.New("spectral: odd stereo float32 sample count")
	}
	if len(stereo) == 0 {
		return nil, nil
	}
	for _, v := range stereo {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return nil, errors.New("spectral: non-finite PCM sample")
		}
	}
	return a.appendAndDrain(stereo)
}

func (a *StreamAnalyzer) appendAndDrain(stereo []float32) ([]Hop, error) {
	a.buf = append(a.buf, stereo...)
	a.totalSamples += uint64(len(stereo) / 2)
	a.hasData = true
	return a.drainReady(false)
}

// Flush finalizes the stream at EOF, emitting any remaining centered hops
// (including a hop centered exactly at EOF in ModeCentered, zero-padded on the right)
// or any trailing partial hop in ModeCausal.
func (a *StreamAnalyzer) Flush() ([]Hop, error) {
	if a.flushed {
		return nil, nil
	}
	if a.remN != 0 {
		return nil, fmt.Errorf("spectral: partial stereo frame: %w", io.ErrUnexpectedEOF)
	}
	if !a.hasData {
		return nil, ErrEmptyStream
	}
	hops, err := a.drainReady(true)
	if err != nil {
		return nil, err
	}
	a.flushed = true
	a.buf = a.buf[:0]
	a.bufStart = a.totalSamples
	return hops, nil
}

// WindowBounds describes the aligned analysis window for a single emitted hop.
type WindowBounds struct {
	SampleIndex uint64
	WindowStart int64
	WindowEnd   int64
	Lookahead   int
}

// NextWindowBounds computes the aligned analysis window for the next hop at
// nextHopSample given totalSamples pushed so far and whether EOF is reached.
// It returns false when more samples are required or no further hops remain.
func NextWindowBounds(mode Mode, nextHopSample, totalSamples uint64, eof bool) (WindowBounds, bool) {
	switch mode {
	case ModeCentered:
		if !eof {
			if totalSamples < nextHopSample || totalSamples-nextHopSample < CenteredLookahead {
				return WindowBounds{}, false
			}
		} else if nextHopSample > totalSamples {
			return WindowBounds{}, false
		}
		lookahead := 0
		if totalSamples > nextHopSample {
			lookahead = int(min(uint64(CenteredLookahead), totalSamples-nextHopSample))
		}
		center := int64(nextHopSample)
		return WindowBounds{
			SampleIndex: nextHopSample,
			WindowStart: center - CenteredLookahead,
			WindowEnd:   center + CenteredLookahead,
			Lookahead:   lookahead,
		}, true
	case ModeCausal:
		if !eof {
			if totalSamples < nextHopSample || totalSamples-nextHopSample < HopFrames {
				return WindowBounds{}, false
			}
			end := int64(nextHopSample + HopFrames)
			return WindowBounds{
				SampleIndex: nextHopSample,
				WindowStart: end - WindowFrames,
				WindowEnd:   end,
				Lookahead:   0,
			}, true
		}
		if nextHopSample >= totalSamples {
			return WindowBounds{}, false
		}
		endUint := totalSamples
		if totalSamples-nextHopSample > HopFrames {
			endUint = nextHopSample + HopFrames
		}
		end := int64(endUint)
		return WindowBounds{
			SampleIndex: nextHopSample,
			WindowStart: end - WindowFrames,
			WindowEnd:   end,
			Lookahead:   0,
		}, true
	default:
		return WindowBounds{}, false
	}
}

// RetainHistoryStart returns the earliest sample index that must remain buffered
// after a drain. In ModeCausal it retains up to WindowFrames frames so an EOF
// at the earliest possible next endpoint keeps full support, clipped to
// [bufStart, totalSamples]. ModeCentered retains from nextHopSample-CenteredLookahead.
func RetainHistoryStart(mode Mode, bufStart, totalSamples, nextHopSample uint64) uint64 {
	if totalSamples <= bufStart {
		return bufStart
	}
	var minNeeded uint64
	switch mode {
	case ModeCentered:
		if nextHopSample > CenteredLookahead {
			minNeeded = nextHopSample - CenteredLookahead
		}
	case ModeCausal:
		if totalSamples > WindowFrames {
			minNeeded = totalSamples - WindowFrames
		}
	default:
		return bufStart
	}
	if minNeeded <= bufStart {
		return bufStart
	}
	return min(minNeeded, totalSamples)
}

func (a *StreamAnalyzer) drainReady(eof bool) ([]Hop, error) {
	var out []Hop
	for {
		bounds, ok := NextWindowBounds(a.mode, a.nextHopSample, a.totalSamples, eof)
		if !ok {
			break
		}

		hop, err := a.measureWindow(bounds.SampleIndex, bounds.WindowStart, bounds.WindowEnd, bounds.Lookahead)
		if err != nil {
			return out, err
		}
		out = append(out, hop)
		a.nextHopSample += hopSize
		a.hopCount++
	}
	a.trimBuffer()
	return out, nil
}

func (a *StreamAnalyzer) measureWindow(sampleIdx uint64, winStartSigned, winEndSigned int64, lookahead int) (Hop, error) {
	clear(a.window[:])
	lo := max(int64(a.bufStart), winStartSigned)
	hi := min(int64(a.totalSamples), winEndSigned)
	if lo < hi {
		dstOff := int(lo - winStartSigned)
		srcOff := int(lo - int64(a.bufStart))
		count := int(hi - lo)
		copy(a.window[2*dstOff:2*(dstOff+count)], a.buf[2*srcOff:2*(srcOff+count)])
	}

	levels := a.spec.measure(&a.window)
	var word million.Word
	for j := range word {
		id, err := million.EncodeBands([3]float64(levels[3*j : 3*j+3]))
		if err != nil {
			return Hop{}, fmt.Errorf("spectral: hop %d: %w", a.hopCount, err)
		}
		word[j] = id
	}

	var ws, we uint64
	if lo < hi {
		ws = uint64(lo)
		we = uint64(hi)
	} else {
		ws = sampleIdx
		we = sampleIdx
	}

	return Hop{
		Hop:         a.hopCount,
		SampleIndex: sampleIdx,
		WindowStart: ws,
		WindowEnd:   we,
		Lookahead:   lookahead,
		Word:        word,
		Levels:      levels,
	}, nil
}

func (a *StreamAnalyzer) trimBuffer() {
	keepFrom := RetainHistoryStart(a.mode, a.bufStart, a.totalSamples, a.nextHopSample)
	if keepFrom <= a.bufStart {
		return
	}
	drop := int(keepFrom - a.bufStart)
	if drop <= 0 {
		return
	}
	remSamples := len(a.buf) - 2*drop
	if remSamples > 0 {
		copy(a.buf[:remSamples], a.buf[2*drop:])
		a.buf = a.buf[:remSamples]
	} else {
		a.buf = a.buf[:0]
	}
	a.bufStart = keepFrom
}

func parseStereoFrame(b []byte) (float32, float32, error) {
	l := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
	r := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
	if math.IsNaN(float64(l)) || math.IsInf(float64(l), 0) ||
		math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) {
		return 0, 0, errors.New("non-finite PCM sample")
	}
	return l, r, nil
}

// AnalyzeMode streams interleaved stereo float32 LE PCM from r using mode and
// invokes emit synchronously for each Hop.
func AnalyzeMode(r io.Reader, mode Mode, emit func(Hop) error) error {
	if r == nil || emit == nil {
		return errors.New("spectral: reader and callback are required")
	}
	sa, err := NewStreamAnalyzer(mode)
	if err != nil {
		return err
	}
	var chunk [hopSize * StereoFrameBytes]byte
	stalls := 0
	for {
		n, readErr := r.Read(chunk[:])
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
		if n > 0 {
			stalls = 0
			hops, err := sa.PushBytes(chunk[:n])
			if err != nil {
				return err
			}
			for _, h := range hops {
				if err := emit(h); err != nil {
					return err
				}
			}
		} else if readErr == nil {
			stalls++
			if stalls >= 100 {
				return io.ErrNoProgress
			}
		}
		if readErr == io.EOF {
			hops, err := sa.Flush()
			if err != nil {
				return err
			}
			for _, h := range hops {
				if err := emit(h); err != nil {
					return err
				}
			}
			return nil
		}
	}
}
