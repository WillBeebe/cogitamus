// Package audio implements production Channel 3 (Audio) and Channel 4 (Noise)
// stream processing, dynamically verified quiet-reference detection, default-on
// bounded audio restoration with original-PCM bypass, and channels.Session adapters.
package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"sync/atomic"
	"time"

	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/fari/wire/million"
)

const (
	// SampleRate is the locked production audio sample rate in Hz.
	SampleRate = spectral.SampleRate
	// HopFrames is the locked 512-frame audio hop cadence (11.61 ms at 44.1 kHz).
	HopFrames = spectral.HopFrames
	// WindowFrames is the 2048-frame spectral/noise analysis window.
	WindowFrames = spectral.WindowFrames
	// StereoFrameBytes is the byte width of one interleaved stereo float32 LE frame.
	StereoFrameBytes = spectral.StereoFrameBytes
	// SpectrumBins is the number of non-redundant frequency bins in a 2048-point real FFT.
	SpectrumBins = WindowFrames/2 + 1

	// QuietMaxDB is the -39 dBFS RMS threshold for candidate quiet passages.
	QuietMaxDB = -39.0
	// QuietMinDB prevents digital zero-padding (-inf dBFS) from locking a false noise profile.
	QuietMinDB = -110.0
	// QuietMinHops requires at least 3 consecutive stationary quiet hops (~35 ms)
	// before certifying a QuietReference.
	QuietMinHops = 3
	// QuietMaxPeak bounds peak amplitude during candidate quiet passages.
	QuietMaxPeak = 0.05
)

var (
	quietMaxRMS = math.Pow(10, QuietMaxDB/20.0)
	quietMinRMS = math.Pow(10, QuietMinDB/20.0)
)

// NoiseObservation is one 8-lane Channel 4 telemetry word aligned to sample index
// and ParentPTS. It is strictly descriptive and kept separate from QuietReference.
type NoiseObservation struct {
	Hop          uint64
	SampleIndex  uint64
	ParentPTS    time.Duration
	HasParentPTS bool
	WindowStart  uint64
	WindowEnd    uint64
	Lookahead    int
	Word         million.Word
	RMS          float64
	Peak         float64
	NearRail     float64
	QuietFloor   float64
}

// IDs returns the eight uint32 glyph IDs for channels.Result.
func (o NoiseObservation) IDs() []uint32 {
	out := make([]uint32, million.Lanes)
	for i, id := range o.Word {
		out[i] = uint32(id)
	}
	return out
}

// QuietReference stores a dynamically verified stationary noise-floor profile
// estimated strictly from live quiet passages in the current audio stream.
// It is decoupled from live Channel 4 noise indicators and never assumes fixed
// song duration or relies on another take.
type QuietReference struct {
	Verified       bool
	SampleIndex    uint64
	ParentPTS      time.Duration
	HopsUsed       uint64
	FramesAnalyzed uint64
	RMS            float64
	DB             float64
	BinPower       [SpectrumBins]float64
}

// Clone returns an independent value copy of QuietReference.
func (q QuietReference) Clone() QuietReference { return q }

// fftPlan provides precomputed radix-2 Cooley-Tukey FFT tables for real/complex transforms.
type fftPlan struct {
	n     int
	logN  int
	rev   []int
	roots []complex128
	hann  []float64
}

func newFFTPlan(n int) *fftPlan {
	logN := bits.TrailingZeros(uint(n))
	rev := make([]int, n)
	for k := range rev {
		rev[k] = int(bits.Reverse32(uint32(k)) >> (32 - logN))
	}
	roots := make([]complex128, n/2)
	for k := range roots {
		sin, cos := math.Sincos(-2 * math.Pi * float64(k) / float64(n))
		roots[k] = complex(cos, sin)
	}
	hann := make([]float64, n)
	for k := range hann {
		// Periodic Hann window satisfies COLA at 75% overlap (hop = N/4).
		hann[k] = 0.5 * (1.0 - math.Cos(2*math.Pi*float64(k)/float64(n)))
	}
	return &fftPlan{
		n:     n,
		logN:  logN,
		rev:   rev,
		roots: roots,
		hann:  hann,
	}
}

func (p *fftPlan) forward(buf []complex128) {
	n := p.n
	for i := 0; i < n; i++ {
		j := p.rev[i]
		if i < j {
			buf[i], buf[j] = buf[j], buf[i]
		}
	}
	for m := 1; m < n; m *= 2 {
		stride := n / (2 * m)
		for j := 0; j < n; j += 2 * m {
			for k := 0; k < m; k++ {
				a := buf[j+k]
				b := buf[j+k+m] * p.roots[k*stride]
				buf[j+k] = a + b
				buf[j+k+m] = a - b
			}
		}
	}
}

func (p *fftPlan) inverse(buf []complex128) {
	for i := range buf {
		buf[i] = complex(real(buf[i]), -imag(buf[i]))
	}
	p.forward(buf)
	inv := 1.0 / float64(p.n)
	for i := range buf {
		buf[i] = complex(real(buf[i])*inv, -imag(buf[i])*inv)
	}
}

// NoiseMonitor tracks live 8-lane Channel 4 noise words aligned to sample index
// and ParentPTS, while separately maintaining a dynamically verified QuietReference
// from stationary quiet passages in the live stream.
type NoiseMonitor struct {
	mode          spectral.Mode
	plan          *fftPlan
	fftWork       [WindowFrames]complex128
	buf           []float32
	bufStart      uint64
	totalSamples  uint64
	nextHopSample uint64
	hopCount      uint64
	hasData       bool
	flushed       bool
	rem           [StereoFrameBytes]byte
	remN          int

	// QuietReference dynamic detection state (strictly separate from emitted Words).
	quietConsec    uint64
	prevQuietRMS   float64
	accumPower     [SpectrumBins]float64
	accumRMS       float64
	accumHops      uint64
	accumFrames    uint64
	verifiedRef    atomic.Pointer[QuietReference]
	pendingSamples []float32
}

// NewNoiseMonitor creates a persistent per-stream Channel 4 noise monitor.
func NewNoiseMonitor(mode spectral.Mode) (*NoiseMonitor, error) {
	if mode != spectral.ModeCausal && mode != spectral.ModeCentered {
		return nil, fmt.Errorf("%w: %d", spectral.ErrInvalidMode, mode)
	}
	return &NoiseMonitor{
		mode: mode,
		plan: newFFTPlan(WindowFrames),
	}, nil
}

// Mode returns the configured analysis mode.
func (m *NoiseMonitor) Mode() spectral.Mode { return m.mode }

// Lookahead returns the future-frame lookahead required by the monitor's mode.
func (m *NoiseMonitor) Lookahead() int { return m.mode.LookaheadFrames() }

// SamplesPushed returns the absolute sample cursor reached by pushed frames.
func (m *NoiseMonitor) SamplesPushed() uint64 { return m.totalSamples }

// HopsEmitted returns the number of Channel 4 words emitted since Reset.
func (m *NoiseMonitor) HopsEmitted() uint64 { return m.hopCount }

// QuietRef returns the current dynamically verified QuietReference snapshot, if any.
// This read is lock-free and never blocks Channel 3 or Channel 4 workers.
func (m *NoiseMonitor) QuietRef() (QuietReference, bool) {
	p := m.verifiedRef.Load()
	if p == nil || !p.Verified {
		return QuietReference{}, false
	}
	return p.Clone(), true
}

// Reset clears all buffered samples, counters, and verified QuietReference state
// so the monitor can be cleanly reused across independent sessions or epochs.
func (m *NoiseMonitor) Reset() {
	m.buf = m.buf[:0]
	m.bufStart = 0
	m.totalSamples = 0
	m.nextHopSample = 0
	m.hopCount = 0
	m.hasData = false
	m.flushed = false
	m.remN = 0
	m.resetQuietCandidate()
	m.verifiedRef.Store(nil)
}

// ResetWindowAt clears sliding PCM window history after a stream discontinuity
// and aligns the sample index cursor to sampleIndex. It preserves an already
// verified QuietReference for the ongoing take unless Reset is called.
func (m *NoiseMonitor) ResetWindowAt(sampleIndex uint64) {
	m.buf = m.buf[:0]
	m.bufStart = sampleIndex
	m.totalSamples = sampleIndex
	m.nextHopSample = sampleIndex
	m.hasData = false
	m.flushed = false
	m.remN = 0
	m.resetQuietCandidate()
}

func (m *NoiseMonitor) resetQuietCandidate() {
	m.quietConsec = 0
	m.prevQuietRMS = 0
	clear(m.accumPower[:])
	m.accumRMS = 0
	m.accumHops = 0
	m.accumFrames = 0
}

// PushBytes ingests interleaved stereo float32 LE PCM bytes and emits all ready
// Channel 4 NoiseObservation words.
func (m *NoiseMonitor) PushBytes(raw []byte) ([]NoiseObservation, error) {
	if m.flushed {
		return nil, spectral.ErrStreamFlushed
	}
	if len(raw) == 0 {
		return nil, nil
	}

	totalBytes := m.remN + len(raw)
	fullFrames := totalBytes / StereoFrameBytes
	newRemN := totalBytes % StereoFrameBytes

	var parsed []float32
	if fullFrames > 0 {
		parsed = m.pendingSamples[:0]
		if cap(parsed) < fullFrames*2 {
			parsed = make([]float32, 0, fullFrames*2)
		}
		offset := 0
		if m.remN > 0 {
			var first [StereoFrameBytes]byte
			copy(first[:], m.rem[:m.remN])
			take := StereoFrameBytes - m.remN
			copy(first[m.remN:], raw[:take])
			l, r, err := parseStereoBytes(first[:])
			if err != nil {
				return nil, err
			}
			parsed = append(parsed, l, r)
			offset = take
		}
		for offset+StereoFrameBytes <= len(raw) {
			l, r, err := parseStereoBytes(raw[offset : offset+StereoFrameBytes])
			if err != nil {
				return nil, err
			}
			parsed = append(parsed, l, r)
			offset += StereoFrameBytes
		}
		m.pendingSamples = parsed
	}

	if newRemN > 0 {
		if fullFrames == 0 {
			copy(m.rem[m.remN:], raw)
		} else {
			tailStart := len(raw) - newRemN
			copy(m.rem[:], raw[tailStart:])
		}
	}
	m.remN = newRemN

	if len(parsed) == 0 {
		return nil, nil
	}
	return m.appendAndDrain(parsed)
}

// PushFrames ingests interleaved stereo float32 samples ([L0, R0, L1, R1, ...])
// and emits all ready Channel 4 NoiseObservation words.
func (m *NoiseMonitor) PushFrames(stereo []float32) ([]NoiseObservation, error) {
	if m.flushed {
		return nil, spectral.ErrStreamFlushed
	}
	if m.remN != 0 {
		return nil, fmt.Errorf("audio: unaligned byte remainder before PushFrames: %w", io.ErrUnexpectedEOF)
	}
	if len(stereo)%2 != 0 {
		return nil, errors.New("audio: odd stereo float32 sample count")
	}
	if len(stereo) == 0 {
		return nil, nil
	}
	for _, v := range stereo {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return nil, errors.New("audio: non-finite PCM sample")
		}
	}
	return m.appendAndDrain(stereo)
}

func (m *NoiseMonitor) appendAndDrain(stereo []float32) ([]NoiseObservation, error) {
	m.buf = append(m.buf, stereo...)
	m.totalSamples += uint64(len(stereo) / 2)
	m.hasData = true
	return m.drainReady(false)
}

// Flush finalizes the stream at EOF and emits any remaining centered or partial
// causal NoiseObservation words.
func (m *NoiseMonitor) Flush() ([]NoiseObservation, error) {
	if m.flushed {
		return nil, nil
	}
	if m.remN != 0 {
		return nil, fmt.Errorf("audio: partial stereo frame: %w", io.ErrUnexpectedEOF)
	}
	if !m.hasData {
		return nil, spectral.ErrEmptyStream
	}
	obs, err := m.drainReady(true)
	if err != nil {
		return nil, err
	}
	m.flushed = true
	m.buf = m.buf[:0]
	m.bufStart = m.totalSamples
	return obs, nil
}

func (m *NoiseMonitor) drainReady(eof bool) ([]NoiseObservation, error) {
	var out []NoiseObservation
	for {
		var winStartSigned, winEndSigned int64
		var sampleIdx uint64
		var lookahead int

		if m.mode == spectral.ModeCentered {
			center := m.nextHopSample
			if !eof {
				if m.totalSamples < center+spectral.CenteredLookahead {
					break
				}
			} else if center > m.totalSamples {
				break
			}
			sampleIdx = center
			winStartSigned = int64(center) - spectral.CenteredLookahead
			winEndSigned = int64(center) + spectral.CenteredLookahead
			if m.totalSamples > center {
				lookahead = int(min(uint64(spectral.CenteredLookahead), m.totalSamples-center))
			}
		} else {
			start := m.nextHopSample
			end := start + HopFrames
			if !eof {
				if m.totalSamples < end {
					break
				}
			} else {
				if start >= m.totalSamples {
					break
				}
				end = m.totalSamples
			}
			sampleIdx = start
			winEndSigned = int64(end)
			winStartSigned = winEndSigned - WindowFrames
			lookahead = 0
		}

		obs := m.observeWindow(sampleIdx, winStartSigned, winEndSigned, lookahead)
		out = append(out, obs)
		m.nextHopSample += HopFrames
		m.hopCount++
	}
	m.trimBuffer()
	return out, nil
}

func (m *NoiseMonitor) observeWindow(sampleIdx uint64, winStartSigned, winEndSigned int64, lookahead int) NoiseObservation {
	lo := max(int64(m.bufStart), winStartSigned)
	hi := min(int64(m.totalSamples), winEndSigned)

	var realStereo []float32
	if lo < hi {
		srcLo := int(lo - int64(m.bufStart))
		srcHi := int(hi - int64(m.bufStart))
		realStereo = m.buf[2*srcLo : 2*srcHi]
	}

	left := 0
	if m.mode == spectral.ModeCentered && lo > winStartSigned {
		left = int(lo - winStartSigned)
	}

	word, rms, peak, rail, floor := computeNoiseTexture(realStereo, left)

	var ws, we uint64
	if lo < hi {
		ws = uint64(lo)
		we = uint64(hi)
	} else {
		ws = sampleIdx
		we = sampleIdx
	}

	// Evaluate the latest hop slice cleanly for dynamic QuietReference certification
	// without mixing pre-existing loud frames from the 2048-sample context window.
	hopLo := max(int64(m.bufStart), int64(sampleIdx))
	hopHi := min(int64(m.totalSamples), int64(sampleIdx)+HopFrames)
	if hopLo < hopHi {
		s0 := int(hopLo - int64(m.bufStart))
		s1 := int(hopHi - int64(m.bufStart))
		m.updateQuietReference(sampleIdx, m.buf[2*s0:2*s1])
	}

	return NoiseObservation{
		Hop:          m.hopCount,
		SampleIndex:  sampleIdx,
		ParentPTS:    SampleIndexToPTS(sampleIdx, SampleRate),
		HasParentPTS: true,
		WindowStart:  ws,
		WindowEnd:    we,
		Lookahead:    lookahead,
		Word:         word,
		RMS:          rms,
		Peak:         peak,
		NearRail:     rail,
		QuietFloor:   floor,
	}
}

func (m *NoiseMonitor) updateQuietReference(sampleIdx uint64, hopStereo []float32) {
	frames := len(hopStereo) / 2
	if frames < HopFrames/2 {
		return
	}
	_, rms, peak, rail, floor := computeNoiseTexture(hopStereo, 0)
	if rms <= quietMinRMS || rms > quietMaxRMS || peak > QuietMaxPeak || rail > 0 {
		m.resetQuietCandidate()
		return
	}
	// Reject abrupt transition hops (half quiet, half signal) using block floor uniformity.
	if floor > 0 && rms > 3.5*floor {
		m.resetQuietCandidate()
		return
	}
	if m.quietConsec > 0 && m.prevQuietRMS > 0 {
		ratio := rms / m.prevQuietRMS
		if ratio < 0.35 || ratio > 2.85 {
			m.resetQuietCandidate()
		}
	}

	// Measure Hann-windowed per-channel power spectrum on the verified quiet hop
	// (using the most recent WindowFrames real samples when they are all quiet).
	// Compute on real hopStereo padded/windowed cleanly and normalized by window energy.
	var binPower [SpectrumBins]float64
	m.measureHopSpectrum(hopStereo, &binPower)

	m.quietConsec++
	m.prevQuietRMS = rms
	for k := range binPower {
		m.accumPower[k] += binPower[k]
	}
	m.accumRMS += rms
	m.accumHops++
	m.accumFrames += uint64(frames)

	if m.quietConsec < QuietMinHops {
		return
	}

	inv := 1.0 / float64(m.accumHops)
	candRMS := m.accumRMS * inv
	var candPower [SpectrumBins]float64
	for k := range candPower {
		candPower[k] = m.accumPower[k] * inv
	}

	existing := m.verifiedRef.Load()
	if existing != nil && existing.Verified {
		// Never pollute an existing quiet profile with noisier audio; only refine
		// if the newly verified segment is comparable or cleaner.
		if candRMS > existing.RMS*1.25 {
			return
		}
		if candRMS >= existing.RMS*0.85 {
			const alpha = 0.25
			for k := range candPower {
				candPower[k] = (1-alpha)*existing.BinPower[k] + alpha*candPower[k]
			}
			candRMS = (1-alpha)*existing.RMS + alpha*candRMS
		}
	}

	ref := &QuietReference{
		Verified:       true,
		SampleIndex:    sampleIdx,
		ParentPTS:      SampleIndexToPTS(sampleIdx, SampleRate),
		HopsUsed:       m.accumHops,
		FramesAnalyzed: m.accumFrames,
		RMS:            candRMS,
		DB:             20 * math.Log10(max(1e-12, candRMS)),
		BinPower:       candPower,
	}
	m.verifiedRef.Store(ref)
}

// measureHopSpectrum estimates per-channel PSD normalized by window energy so
// Parseval's scaling matches any real frame length <= WindowFrames.
func (m *NoiseMonitor) measureHopSpectrum(stereo []float32, out *[SpectrumBins]float64) {
	frames := min(len(stereo)/2, WindowFrames)
	if frames == 0 {
		return
	}
	clear(m.fftWork[:])
	// Use a Hann window matched to `frames` so every sample inside the quiet hop
	// contributes evenly and DC/leakage remain minimal.
	var winEnergy float64
	denom := float64(max(1, frames))
	for k := 0; k < frames; k++ {
		w := 0.5 * (1.0 - math.Cos(2*math.Pi*float64(k)/denom))
		winEnergy += w * w
		m.fftWork[k] = complex(float64(stereo[2*k])*w, float64(stereo[2*k+1])*w)
	}
	if winEnergy <= 0 {
		return
	}
	m.plan.forward(m.fftWork[:])

	// Scale so expected bin power equals mean single-channel noise variance sigma^2:
	// for k=0 and k=N/2, |X[k]|^2 = |L[k]|^2 + |R[k]|^2 (divide by 2*winEnergy);
	// for 1<=k<N/2, |X[k]|^2 + |X[N-k]|^2 = 2*(|L[k]|^2 + |R[N-k]|^2) (divide by 4*winEnergy).
	scale0 := 1.0 / (2.0 * winEnergy)
	scale := 1.0 / (4.0 * winEnergy)
	a0 := m.fftWork[0]
	out[0] = (real(a0)*real(a0) + imag(a0)*imag(a0)) * scale0
	aN := m.fftWork[WindowFrames/2]
	out[WindowFrames/2] = (real(aN)*real(aN) + imag(aN)*imag(aN)) * scale0
	for k := 1; k < WindowFrames/2; k++ {
		a := m.fftWork[k]
		b := m.fftWork[WindowFrames-k]
		out[k] = (real(a)*real(a) + imag(a)*imag(a) + real(b)*real(b) + imag(b)*imag(b)) * scale
	}
}

func (m *NoiseMonitor) trimBuffer() {
	var minNeeded int64
	if m.mode == spectral.ModeCentered {
		minNeeded = int64(m.nextHopSample) - spectral.CenteredLookahead
	} else {
		minNeeded = int64(m.nextHopSample) + HopFrames - WindowFrames
	}
	if minNeeded <= int64(m.bufStart) {
		return
	}
	keepFrom := min(uint64(minNeeded), m.totalSamples)
	drop := int(keepFrom - m.bufStart)
	if drop <= 0 {
		return
	}
	remSamples := len(m.buf) - 2*drop
	if remSamples > 0 {
		copy(m.buf[:remSamples], m.buf[2*drop:])
		m.buf = m.buf[:remSamples]
	} else {
		m.buf = m.buf[:0]
	}
	m.bufStart = keepFrom
}

// computeNoiseTexture computes the exact 8-lane Channel 4 noise indicator word
// over real stereo samples (matching lab/living/senses texture definition without
// zero-padding bias).
func computeNoiseTexture(stereo []float32, left int) (word million.Word, rms, peak, railFrac, quietFloor float64) {
	frames := len(stereo) / 2
	if frames == 0 {
		return million.Word{}, 0, 0, 0, 0
	}
	var energy, side, d1, d2 float64
	var changes, rail int
	var prev, prevD [2]float64
	var block [8]float64
	var samples [8]int
	const blockWidth = WindowFrames / len(block)

	for i := range frames {
		var pair [2]float64
		for c := range pair {
			x := float64(stereo[2*i+c])
			pair[c] = x
			peak = max(peak, math.Abs(x))
			if math.Abs(x) >= 0.999 {
				rail++
			}
			energy += x * x
			b := min(len(block)-1, max(0, (i+left)/blockWidth))
			block[b] += x * x
			samples[b]++
			if i > 0 {
				delta := x - prev[c]
				d1 += delta * delta
				if (x < 0) != (prev[c] < 0) {
					changes++
				}
				if i > 1 {
					change := delta - prevD[c]
					d2 += change * change
				}
				prevD[c] = delta
			}
			prev[c] = x
		}
		halfDiff := (pair[0] - pair[1]) * 0.5
		side += halfDiff * halfDiff
	}

	floor := math.Inf(1)
	for i, n := range samples {
		if n > 0 {
			floor = min(floor, block[i]/float64(n))
		}
	}
	if math.IsInf(floor, 1) {
		floor = 0
	}

	rms = math.Sqrt(energy / float64(2*frames))
	railFrac = float64(rail) / float64(2*frames)
	quietFloor = math.Sqrt(floor)
	pairs := float64(2 * max(1, frames-1))

	feats := [million.Lanes]float64{
		rms,
		peak,
		math.Sqrt(side / float64(frames)),
		math.Sqrt(d1/pairs) * 0.5,
		math.Sqrt(d2/float64(2*max(1, frames-2))) * 0.25,
		float64(changes) / pairs,
		railFrac,
		quietFloor,
	}
	for i, v := range feats {
		word[i] = million.ID(math.Round(max(0., min(v, 1.)) * float64(million.Count-1)))
	}
	return word, rms, peak, railFrac, quietFloor
}

// SampleIndexToPTS converts a stereo sample index into a time.Duration PTS
// without int64 overflow (matching channels.SampleClock.PTSFor).
func SampleIndexToPTS(sampleIndex uint64, sampleRate int) time.Duration {
	if sampleRate <= 0 {
		sampleRate = SampleRate
	}
	sr := uint64(sampleRate)
	sec := sampleIndex / sr
	rem := sampleIndex % sr
	return time.Duration(sec)*time.Second + time.Duration(rem)*time.Second/time.Duration(sr)
}

func parseStereoBytes(b []byte) (float32, float32, error) {
	l := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
	r := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
	if math.IsNaN(float64(l)) || math.IsInf(float64(l), 0) ||
		math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) {
		return 0, 0, errors.New("audio: non-finite PCM sample")
	}
	return l, r, nil
}
