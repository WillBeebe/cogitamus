package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/fari/wire/million"
)

var (
	// ErrLookaheadPending indicates ModeCentered received a valid hop block
	// before accumulating the 1024-frame lookahead required by centered FFT.
	ErrLookaheadPending = errors.New("audio: centered analysis requires 1024-frame lookahead")
	// ErrNilPipeline indicates an uninitialized Pipeline.
	ErrNilPipeline = errors.New("audio: nil pipeline")
	// ErrPartialSubmit indicates that the first submission (Noise) in SubmitHop
	// succeeded while the second (Audio) failed, leaving no valid pair.
	ErrPartialSubmit = errors.New("audio: partial hop submission (noise accepted, audio failed)")
	// ErrChunkerFlushed indicates pushing chunks after Flush without Reset.
	ErrChunkerFlushed = errors.New("audio: chunk adapter already flushed")
)

// HopSubmitError describes an explicit partial-pair failure during SubmitHop
// when Noise succeeded and Audio failed. Callers must not perform a duplicate
// retry of both domains or fabricate a pair across mismatched indices.
type HopSubmitError struct {
	Seq           uint64
	SampleIndex   uint64
	ParentPTS     time.Duration
	Frames        int
	NoiseAccepted bool
	AudioAccepted bool
	OriginalPCM   []byte
	Err           error
}

func (e *HopSubmitError) Error() string {
	return fmt.Sprintf("audio: partial SubmitHop seq=%d sample=%d noise_accepted=%v audio_accepted=%v: %v",
		e.Seq, e.SampleIndex, e.NoiseAccepted, e.AudioAccepted, e.Err)
}

func (e *HopSubmitError) Unwrap() error { return e.Err }

func (e *HopSubmitError) Is(target error) bool {
	return target == ErrPartialSubmit
}

// HopDisposition captures the explicit per-hop identity, timing alignment,
// preserved original PCM, pairing status, and optional analyzer observations.
type HopDisposition struct {
	Hop           uint64
	Seq           uint64
	SampleIndex   uint64
	ParentPTS     time.Duration
	HasParentPTS  bool
	Mode          spectral.Mode
	ShortHop      bool
	Frames        int
	Lookahead     int
	NoiseAccepted bool
	AudioAccepted bool
	Paired        bool
	Waiting       bool
	PendingFrames int
	OriginalPCM   []byte
	Word          million.Word
	Audio         *AudioObservation
	Noise         *NoiseObservation
	Err           error
}

// Config configures a paired Channel 3 (Audio) and Channel 4 (Noise) pipeline.
type Config struct {
	Mode          spectral.Mode
	Restore       RestoreConfig
	SampleRate    int
	HopFrames     int
	ListenerModel *base.Model
}

// DefaultConfig returns the locked production defaults derived directly from
// channels.Production() (causal audio analysis mode and restoration enabled).
func DefaultConfig() Config {
	cfg := channels.Production()
	mode := spectral.ModeCausal
	if cfg.Media.AudioMode == "centered" {
		mode = spectral.ModeCentered
	}
	return Config{
		Mode:       mode,
		Restore:    DefaultRestoreConfig(),
		SampleRate: cfg.Media.Rate,
		HopFrames:  cfg.Media.Hop,
	}
}

// AudioObservation records the latest Channel 3 spectral word, aligned sample
// index / ParentPTS, optional listener controls, and restored playback outcome.
type AudioObservation struct {
	Seq             uint64
	Hop             uint64
	SampleIndex     uint64
	ParentPTS       time.Duration
	HasParentPTS    bool
	Mode            spectral.Mode
	LookaheadFrames int
	AddedDelay      time.Duration
	Word            million.Word
	Controls        *[9]float64
	Restored        []float32
	RestoreStats    RestoreStats
}

// Pipeline manages persistent independent Channel 3 (Audio) and Channel 4
// (Noise) analyzers plus default-on bounded audio restoration for one stream.
// Channel 3 and Channel 4 never share a blocking mutex so neither can stall the other.
type Pipeline struct {
	cfg        Config
	sampleRate int
	hopFrames  int

	// Channel 3 (Audio + Restoration) state.
	audioMu       sync.Mutex
	spec          *spectral.StreamAnalyzer
	restorer      *Restorer
	listenerModel *base.Model
	listener      *spectral.Listener
	listenerHop   uint64
	lastAudio     *AudioObservation

	// Channel 4 (Noise + lock-free atomic QuietReference) state.
	noiseMu   sync.Mutex
	noise     *NoiseMonitor
	lastNoise *NoiseObservation
}

// NewPipeline initializes a paired Channel 3 & Channel 4 pipeline.
func NewPipeline(cfg Config) (*Pipeline, error) {
	if cfg.SampleRate <= 0 {
		cfg.SampleRate = SampleRate
	}
	if cfg.HopFrames <= 0 {
		cfg.HopFrames = HopFrames
	}
	if cfg.Mode != spectral.ModeCausal && cfg.Mode != spectral.ModeCentered {
		return nil, fmt.Errorf("%w: %d", spectral.ErrInvalidMode, cfg.Mode)
	}
	spec, err := spectral.NewStreamAnalyzer(cfg.Mode)
	if err != nil {
		return nil, err
	}
	noise, err := NewNoiseMonitor(cfg.Mode)
	if err != nil {
		return nil, err
	}
	rcfg := cfg.Restore
	if rcfg.SampleRate <= 0 {
		rcfg.SampleRate = cfg.SampleRate
	}
	if rcfg.HopFrames <= 0 {
		rcfg.HopFrames = cfg.HopFrames
	}
	restorer, err := NewRestorer(rcfg)
	if err != nil {
		return nil, err
	}
	var listener *spectral.Listener
	var modelCopy *base.Model
	if cfg.ListenerModel != nil {
		m := *cfg.ListenerModel
		modelCopy = &m
		listener, err = spectral.NewListener(m)
		if err != nil {
			return nil, err
		}
	}
	return &Pipeline{
		cfg:           cfg,
		sampleRate:    cfg.SampleRate,
		hopFrames:     cfg.HopFrames,
		spec:          spec,
		restorer:      restorer,
		listenerModel: modelCopy,
		listener:      listener,
		noise:         noise,
	}, nil
}

// Mode returns the configured spectral analysis mode (ModeCausal or ModeCentered).
func (p *Pipeline) Mode() spectral.Mode { return p.cfg.Mode }

// AddedDelaySamples returns the analysis lookahead delay in stereo frames
// (0 for ModeCausal, 1024 for ModeCentered).
func (p *Pipeline) AddedDelaySamples() int { return p.cfg.Mode.LookaheadFrames() }

// AddedDelay returns the analysis lookahead delay as a time.Duration.
func (p *Pipeline) AddedDelay() time.Duration {
	return time.Duration(p.AddedDelaySamples()) * time.Second / time.Duration(p.sampleRate)
}

// QuietRef returns Channel 4's latest dynamically verified QuietReference without blocking.
func (p *Pipeline) QuietRef() (QuietReference, bool) {
	if p == nil || p.noise == nil {
		return QuietReference{}, false
	}
	return p.noise.QuietRef()
}

// Restorer returns the pipeline's audio restoration processor.
func (p *Pipeline) Restorer() *Restorer {
	if p == nil {
		return nil
	}
	return p.restorer
}

// Reset resets Channel 3, Channel 4, QuietReference, and Restorer state cleanly
// for a new session, epoch, or source switch.
func (p *Pipeline) Reset() {
	if p == nil {
		return
	}
	p.audioMu.Lock()
	p.spec.Reset()
	p.restorer.Reset()
	if p.listenerModel != nil {
		if l, err := spectral.NewListener(*p.listenerModel); err == nil {
			p.listener = l
			p.listenerHop = 0
		}
	}
	p.lastAudio = nil
	p.audioMu.Unlock()

	p.noiseMu.Lock()
	p.noise.Reset()
	p.lastNoise = nil
	p.noiseMu.Unlock()
}

// LastAudio returns a snapshot of the most recent Channel 3 observation.
func (p *Pipeline) LastAudio() (AudioObservation, bool) {
	p.audioMu.Lock()
	defer p.audioMu.Unlock()
	if p.lastAudio == nil {
		return AudioObservation{}, false
	}
	cp := *p.lastAudio
	if cp.Controls != nil {
		c := *cp.Controls
		cp.Controls = &c
	}
	if cp.Restored != nil {
		cp.Restored = append([]float32(nil), cp.Restored...)
	}
	return cp, true
}

// LastNoise returns a snapshot of the most recent Channel 4 observation.
func (p *Pipeline) LastNoise() (NoiseObservation, bool) {
	p.noiseMu.Lock()
	defer p.noiseMu.Unlock()
	if p.lastNoise == nil {
		return NoiseObservation{}, false
	}
	return *p.lastNoise, true
}

// RestoreSegment runs full-buffer restoration using Channel 4's verified
// QuietReference (if available), falling back to exact original PCM on any
// unsafe, invalid, late, cancelled, or disabled edit.
func (p *Pipeline) RestoreSegment(ctx context.Context, stereo []float32) ([]float32, RestoreStats, error) {
	if p == nil {
		return nil, RestoreStats{Bypassed: true, BypassReason: "invalid"}, ErrNilPipeline
	}
	var qptr *QuietReference
	if q, ok := p.noise.QuietRef(); ok {
		qptr = &q
	}
	return p.restorer.Restore(ctx, stereo, qptr)
}

func (p *Pipeline) validateLiveCallbackBlock(raw []byte) ([]float32, error) {
	wantBytes := p.hopFrames * StereoFrameBytes
	if len(raw) != wantBytes {
		return nil, fmt.Errorf("%w: live callback requires exactly %d stereo frames (%d bytes), got %d bytes", ErrInvalidPCM, p.hopFrames, wantBytes, len(raw))
	}
	return decodeStereoBytes(raw)
}

func (p *Pipeline) recordAudioObservationLocked(ctx context.Context, seq uint64, hop spectral.Hop, hopPCM []float32, alignedSample uint64, parentPTS time.Duration, hasParent bool, qptr *QuietReference) AudioObservation {
	var controlsPtr *[9]float64
	if p.listener != nil {
		ctrl, lerr := p.listener.Consume(p.listenerHop, hop.Word)
		if lerr == nil {
			p.listenerHop++
			controlsPtr = &ctrl
		}
	}
	restored, rstats, _ := p.restorer.RestoreHop(ctx, hopPCM, qptr)
	obs := AudioObservation{
		Seq:             seq,
		Hop:             hop.Hop,
		SampleIndex:     alignedSample,
		ParentPTS:       parentPTS,
		HasParentPTS:    hasParent,
		Mode:            p.cfg.Mode,
		LookaheadFrames: hop.Lookahead,
		AddedDelay:      p.AddedDelay(),
		Word:            hop.Word,
		Controls:        controlsPtr,
		Restored:        restored,
		RestoreStats:    rstats,
	}
	p.lastAudio = &obs
	return obs
}

// AudioAnalyzer returns the single-hop Channel 3 (channels.Audio) live callback.
// Callers must pass exactly one HopFrames (512) stereo float32 block (4,096 B);
// arbitrary chunk sizes are rejected before mutating analyzer state. Use
// NewChunkAdapter for arbitrary chunking, final short hops, or centered buffering.
func (p *Pipeline) AudioAnalyzer() channels.Analyze {
	return func(ctx context.Context, f channels.Frame) ([]uint32, error) {
		if p == nil {
			return nil, ErrNilPipeline
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		pcm, err := p.validateLiveCallbackBlock(f.Data)
		if err != nil {
			return nil, err
		}

		entry, hasEntry := channels.EntryFromContext(ctx)
		if mc, ok := channels.MediaControlFromContext(ctx); ok {
			p.restorer.SetEnabled(mc.Restore)
		}

		sampleIdx := uint64(0)
		hasSample := false
		parentPTS := f.PTS
		hasParent := false
		if hasEntry {
			if entry.HasSampleIndex {
				sampleIdx = entry.SampleIndex
				hasSample = true
			}
			if entry.HasParentPTS {
				parentPTS = entry.ParentPTS
				hasParent = true
			}
		}

		// Lock-free read of Channel 4's dynamically verified QuietReference.
		var qptr *QuietReference
		if q, ok := p.noise.QuietRef(); ok {
			qptr = &q
		}

		p.audioMu.Lock()
		defer p.audioMu.Unlock()

		if channels.DiscontinuityFromContext(ctx) {
			if hasSample {
				p.spec.ResetAt(sampleIdx)
			} else {
				p.spec.ResetAt(p.spec.SamplesPushed())
			}
			p.restorer.Reset()
			if p.listenerModel != nil {
				if l, lerr := spectral.NewListener(*p.listenerModel); lerr == nil {
					p.listener = l
					p.listenerHop = 0
				}
			}
		}

		hops, err := p.spec.PushFrames(pcm)
		if err != nil {
			return nil, err
		}
		if len(hops) == 0 {
			return nil, ErrLookaheadPending
		}
		if len(hops) != 1 {
			return nil, fmt.Errorf("%w: expected 1 hop from %d-frame callback block, got %d", ErrInvalidPCM, p.hopFrames, len(hops))
		}
		hop := hops[0]
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		alignedSample := hop.SampleIndex
		if hasSample && p.cfg.Mode == spectral.ModeCausal {
			alignedSample = sampleIdx
		}
		if !hasParent {
			parentPTS = SampleIndexToPTS(alignedSample, p.sampleRate)
		}

		p.recordAudioObservationLocked(ctx, f.Seq, hop, pcm, alignedSample, parentPTS, hasParent, qptr)

		ids := make([]uint32, million.Lanes)
		for i, id := range hop.Word {
			ids[i] = uint32(id)
		}
		return ids, nil
	}
}

// NoiseAnalyzer returns the single-hop Channel 4 (channels.Noise) live callback.
// Callers must pass exactly one HopFrames (512) stereo float32 block (4,096 B);
// arbitrary chunk sizes are rejected before mutating monitor state.
func (p *Pipeline) NoiseAnalyzer() channels.Analyze {
	return func(ctx context.Context, f channels.Frame) ([]uint32, error) {
		if p == nil {
			return nil, ErrNilPipeline
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		pcm, err := p.validateLiveCallbackBlock(f.Data)
		if err != nil {
			return nil, err
		}

		entry, hasEntry := channels.EntryFromContext(ctx)
		sampleIdx := uint64(0)
		hasSample := false
		parentPTS := f.PTS
		hasParent := false
		if hasEntry {
			if entry.HasSampleIndex {
				sampleIdx = entry.SampleIndex
				hasSample = true
			}
			if entry.HasParentPTS {
				parentPTS = entry.ParentPTS
				hasParent = true
			}
		}

		p.noiseMu.Lock()
		defer p.noiseMu.Unlock()

		if channels.DiscontinuityFromContext(ctx) {
			if hasSample {
				p.noise.ResetWindowAt(sampleIdx)
			} else {
				p.noise.ResetWindowAt(p.noise.SamplesPushed())
			}
		}

		obsList, err := p.noise.PushFrames(pcm)
		if err != nil {
			return nil, err
		}
		if len(obsList) == 0 {
			return nil, ErrLookaheadPending
		}
		if len(obsList) != 1 {
			return nil, fmt.Errorf("%w: expected 1 noise observation from %d-frame callback block, got %d", ErrInvalidPCM, p.hopFrames, len(obsList))
		}
		obs := obsList[0]
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if hasSample && p.cfg.Mode == spectral.ModeCausal {
			obs.SampleIndex = sampleIdx
		}
		if hasParent {
			obs.ParentPTS = parentPTS
			obs.HasParentPTS = true
		} else {
			obs.ParentPTS = SampleIndexToPTS(obs.SampleIndex, p.sampleRate)
		}
		p.lastNoise = &obs
		return obs.IDs(), nil
	}
}

// Attach binds Channel 3 (Audio) and Channel 4 (Noise) analyzers into analyzers.
func (p *Pipeline) Attach(analyzers *[channels.Count]channels.Analyze) {
	if p == nil || analyzers == nil {
		return
	}
	analyzers[channels.Audio] = p.AudioAnalyzer()
	analyzers[channels.Noise] = p.NoiseAnalyzer()
}

// SubmitHop submits paired Channel 3 (Audio) and Channel 4 (Noise) frames for
// exactly one stereo PCM hop block (512 frames / 4,096 bytes) into s with
// identical SampleIndex and shared ParentPTS, preserving immutable original PCM.
// Rejects bad block sizes before submitting either half; partial failures (Noise
// accepted, Audio failed) return *HopSubmitError wrapping ErrPartialSubmit without
// retrying either domain or creating a false pair.
func SubmitHop(s *channels.Session, seq uint64, pcmBytes []byte, playoutBudget time.Duration) error {
	_, err := SubmitHopWithDisposition(s, seq, pcmBytes, playoutBudget)
	return err
}

// SubmitHopWithDisposition behaves identically to SubmitHop and returns an
// explicit HopDisposition describing pairing status, aligned sample/PTS, and
// preserved immutable original bytes.
func SubmitHopWithDisposition(s *channels.Session, seq uint64, pcmBytes []byte, playoutBudget time.Duration) (HopDisposition, error) {
	if s == nil {
		return HopDisposition{Seq: seq, Err: channels.ErrInput}, channels.ErrInput
	}
	hopFrames := s.SampleClock().HopFrames()
	if hopFrames <= 0 {
		hopFrames = HopFrames
	}
	wantBytes := hopFrames * StereoFrameBytes
	if len(pcmBytes) != wantBytes {
		err := fmt.Errorf("%w: SubmitHop requires exactly %d stereo frames (%d bytes), got %d bytes", ErrInvalidPCM, hopFrames, wantBytes, len(pcmBytes))
		return HopDisposition{Seq: seq, Frames: len(pcmBytes) / StereoFrameBytes, Err: err}, err
	}

	origBytes := slices.Clone(pcmBytes)
	sc := s.SampleClock()
	sampleIdx := sc.Position()
	pts := sc.PTSFor(sampleIdx)
	var deadline time.Time
	if playoutBudget > 0 {
		deadline = s.PlayoutClock().DeadlineFor(pts, playoutBudget)
	}

	noiseHandle := channels.NewBytesHandle(seq, slices.Clone(origBytes), nil, nil)
	audioHandle := channels.NewBytesHandle(seq, slices.Clone(origBytes), nil, nil)

	noiseSub := channels.Submission{
		Frame: channels.Frame{
			Domain:   channels.Noise,
			Seq:      seq,
			PTS:      pts,
			Deadline: deadline,
			Data:     slices.Clone(origBytes),
		},
		HasParentPTS:   true,
		ParentPTS:      pts,
		HasSampleIndex: true,
		SampleIndex:    sampleIdx,
		Input:          noiseHandle,
		HopFrames:      hopFrames,
	}
	audioSub := channels.Submission{
		Frame: channels.Frame{
			Domain:   channels.Audio,
			Seq:      seq,
			PTS:      pts,
			Deadline: deadline,
			Data:     slices.Clone(origBytes),
		},
		HasParentPTS:   true,
		ParentPTS:      pts,
		HasSampleIndex: true,
		SampleIndex:    sampleIdx,
		Input:          audioHandle,
		HopFrames:      hopFrames,
	}

	disp := HopDisposition{
		Hop:          seq,
		Seq:          seq,
		SampleIndex:  sampleIdx,
		ParentPTS:    pts,
		HasParentPTS: true,
		Frames:       hopFrames,
		OriginalPCM:  origBytes,
	}
	if err := s.Submit(noiseSub); err != nil {
		disp.Err = err
		return disp, err
	}
	disp.NoiseAccepted = true

	if err := s.Submit(audioSub); err != nil {
		s.RecordDiscontinuity(channels.Audio)
		partial := &HopSubmitError{
			Seq:           seq,
			SampleIndex:   sampleIdx,
			ParentPTS:     pts,
			Frames:        hopFrames,
			NoiseAccepted: true,
			AudioAccepted: false,
			OriginalPCM:   slices.Clone(origBytes),
			Err:           err,
		}
		disp.Err = partial
		return disp, partial
	}
	disp.AudioAccepted = true
	disp.Paired = true
	return disp, nil
}

// ChunkBatch captures the emitted hops and explicit buffering/wait disposition
// returned by ChunkAdapter.PushBytes, PushFrames, or Flush.
type ChunkBatch struct {
	Mode          spectral.Mode
	Hops          []HopDisposition
	Waiting       bool
	PendingFrames int
	PendingBytes  int
}

type pcmByteAssembler struct {
	rem    [StereoFrameBytes]byte
	remLen int
}

// feedBytes validates all newly completed 8-byte stereo frames BEFORE mutating
// assembler state, returning decoded float32 samples and exact raw frame bytes.
func (a *pcmByteAssembler) feedBytes(raw []byte) ([]float32, []byte, error) {
	if len(raw) == 0 {
		return nil, nil, nil
	}
	totalBytes := a.remLen + len(raw)
	fullFrames := totalBytes / StereoFrameBytes
	newRemLen := totalBytes % StereoFrameBytes

	var pcm []float32
	var frameBytes []byte
	if fullFrames > 0 {
		pcm = make([]float32, 0, fullFrames*2)
		frameBytes = make([]byte, 0, fullFrames*StereoFrameBytes)
		offset := 0
		if a.remLen > 0 {
			var first [StereoFrameBytes]byte
			copy(first[:], a.rem[:a.remLen])
			take := StereoFrameBytes - a.remLen
			copy(first[a.remLen:], raw[:take])
			parsed, err := decodeStereoBytes(first[:])
			if err != nil {
				return nil, nil, err
			}
			pcm = append(pcm, parsed...)
			frameBytes = append(frameBytes, first[:]...)
			offset = take
		}
		if avail := ((len(raw) - offset) / StereoFrameBytes) * StereoFrameBytes; avail > 0 {
			slice := raw[offset : offset+avail]
			parsed, err := decodeStereoBytes(slice)
			if err != nil {
				return nil, nil, err
			}
			pcm = append(pcm, parsed...)
			frameBytes = append(frameBytes, slice...)
		}
	}

	if newRemLen > 0 {
		if fullFrames == 0 {
			copy(a.rem[a.remLen:], raw)
		} else {
			copy(a.rem[:], raw[len(raw)-newRemLen:])
		}
	}
	a.remLen = newRemLen
	return pcm, frameBytes, nil
}

func (p *Pipeline) recordPairedObservationLocked(seq uint64, hop spectral.Hop, nobs NoiseObservation, hopPCM []float32, shortHop bool, frames int, origPCM []byte, qptr *QuietReference) HopDisposition {
	pts := SampleIndexToPTS(hop.SampleIndex, p.sampleRate)
	audioObs := p.recordAudioObservationLocked(context.Background(), seq, hop, hopPCM, hop.SampleIndex, pts, true, qptr)
	nobs.ParentPTS = pts
	nobs.HasParentPTS = true
	p.noiseMu.Lock()
	nobsCopy := nobs
	p.lastNoise = &nobsCopy
	p.noiseMu.Unlock()

	return HopDisposition{
		Hop:           hop.Hop,
		Seq:           seq,
		SampleIndex:   hop.SampleIndex,
		ParentPTS:     pts,
		HasParentPTS:  true,
		Mode:          p.cfg.Mode,
		ShortHop:      shortHop,
		Frames:        frames,
		Lookahead:     hop.Lookahead,
		NoiseAccepted: true,
		AudioAccepted: true,
		Paired:        true,
		OriginalPCM:   origPCM,
		Word:          hop.Word,
		Audio:         &audioObs,
		Noise:         &nobsCopy,
	}
}

// ChunkAdapter feeds arbitrary-length PCM chunks into a Pipeline's Audio and
// Noise analyzers without dropping intermediate hops or advancing state on bad
// inputs. It supports ModeCausal deliberate final-short-hop Flush and
// ModeCentered lookahead buffering/Flush.
type ChunkAdapter struct {
	mu   sync.Mutex
	pipe *Pipeline

	nextSeq       uint64
	asm           pcmByteAssembler
	rawBuf        []byte
	rawBaseSample uint64
	totalFrames   uint64
	hasData       bool
	flushed       bool
}

// NewChunkAdapter returns a separate arbitrary-chunking adapter over p.
func (p *Pipeline) NewChunkAdapter() (*ChunkAdapter, error) {
	if p == nil {
		return nil, ErrNilPipeline
	}
	return &ChunkAdapter{pipe: p}, nil
}

// PendingFrames returns the number of complete stereo frames currently buffered
// awaiting either a full 512-frame block or centered lookahead completion.
func (c *ChunkAdapter) PendingFrames() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pendingFramesLocked()
}

func (c *ChunkAdapter) pendingFramesLocked() int {
	emitted := c.pipe.spec.NextSampleIndex()
	if c.totalFrames <= emitted {
		return 0
	}
	return int(c.totalFrames - emitted)
}

// PushBytes ingests arbitrarily chunked stereo float32 LE PCM bytes, validates
// incoming frames before mutating state, emits all ready hops, and retains any
// incomplete block or centered lookahead tail with Waiting=true.
func (c *ChunkAdapter) PushBytes(raw []byte) (ChunkBatch, error) {
	if c == nil || c.pipe == nil {
		return ChunkBatch{}, ErrNilPipeline
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.flushed {
		return ChunkBatch{}, ErrChunkerFlushed
	}
	if len(raw) == 0 {
		return ChunkBatch{
			Mode:          c.pipe.cfg.Mode,
			Waiting:       c.totalFrames > c.pipe.spec.NextSampleIndex() || c.asm.remLen > 0,
			PendingFrames: c.pendingFramesLocked(),
			PendingBytes:  c.asm.remLen,
		}, nil
	}

	pcm, frameBytes, err := c.asm.feedBytes(raw)
	if err != nil {
		return ChunkBatch{}, err
	}
	if len(pcm) == 0 {
		return ChunkBatch{
			Mode:          c.pipe.cfg.Mode,
			Waiting:       true,
			PendingFrames: c.pendingFramesLocked(),
			PendingBytes:  c.asm.remLen,
		}, nil
	}
	return c.pushValidFramesLocked(pcm, frameBytes)
}

// PushFrames ingests interleaved finite stereo float32 samples ([L0, R0, ...])
// of arbitrary frame count and emits all ready hops cleanly.
func (c *ChunkAdapter) PushFrames(stereo []float32) (ChunkBatch, error) {
	if c == nil || c.pipe == nil {
		return ChunkBatch{}, ErrNilPipeline
	}
	if len(stereo)%2 != 0 {
		return ChunkBatch{}, fmt.Errorf("%w: odd stereo float32 sample count %d", ErrInvalidPCM, len(stereo))
	}
	raw := make([]byte, len(stereo)*4)
	for i, s := range stereo {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			return ChunkBatch{}, fmt.Errorf("%w: non-finite sample", ErrInvalidPCM)
		}
		binary.LittleEndian.PutUint32(raw[4*i:], math.Float32bits(s))
	}
	return c.PushBytes(raw)
}

func (c *ChunkAdapter) pushValidFramesLocked(pcm []float32, frameBytes []byte) (ChunkBatch, error) {
	addedFrames := uint64(len(pcm) / 2)
	c.rawBuf = append(c.rawBuf, frameBytes...)
	c.totalFrames += addedFrames
	c.hasData = true

	var qptr *QuietReference
	if q, ok := c.pipe.noise.QuietRef(); ok {
		qptr = &q
	}

	c.pipe.noiseMu.Lock()
	noiseObs, errN := c.pipe.noise.PushFrames(pcm)
	c.pipe.noiseMu.Unlock()
	if errN != nil {
		return ChunkBatch{}, errN
	}

	c.pipe.audioMu.Lock()
	defer c.pipe.audioMu.Unlock()
	specHops, errA := c.pipe.spec.PushFrames(pcm)
	if errA != nil {
		return ChunkBatch{}, errA
	}
	if q, ok := c.pipe.noise.QuietRef(); ok {
		qptr = &q
	}

	emitted, err := c.pairEmissionsLocked(specHops, noiseObs, qptr)
	if err != nil {
		return ChunkBatch{}, err
	}
	pending := c.pendingFramesLocked()
	return ChunkBatch{
		Mode:          c.pipe.cfg.Mode,
		Hops:          emitted,
		Waiting:       len(emitted) == 0 || pending > 0 || c.asm.remLen > 0,
		PendingFrames: pending,
		PendingBytes:  c.asm.remLen,
	}, nil
}

// Flush finalizes the chunked stream, emitting any buffered ModeCentered
// lookahead hops or ModeCausal deliberate final short hop (< 512 frames).
func (c *ChunkAdapter) Flush() (ChunkBatch, error) {
	if c == nil || c.pipe == nil {
		return ChunkBatch{}, ErrNilPipeline
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.flushed {
		return ChunkBatch{Mode: c.pipe.cfg.Mode}, nil
	}
	if c.asm.remLen != 0 {
		return ChunkBatch{}, fmt.Errorf("%w: incomplete trailing stereo frame (%d bytes): %w", ErrInvalidPCM, c.asm.remLen, io.ErrUnexpectedEOF)
	}
	if !c.hasData {
		return ChunkBatch{}, spectral.ErrEmptyStream
	}

	c.pipe.noiseMu.Lock()
	noiseObs, errN := c.pipe.noise.Flush()
	c.pipe.noiseMu.Unlock()
	if errN != nil {
		return ChunkBatch{}, errN
	}

	var qptr *QuietReference
	if q, ok := c.pipe.noise.QuietRef(); ok {
		qptr = &q
	}

	c.pipe.audioMu.Lock()
	defer c.pipe.audioMu.Unlock()
	specHops, errA := c.pipe.spec.Flush()
	if errA != nil {
		return ChunkBatch{}, errA
	}

	emitted, err := c.pairEmissionsLocked(specHops, noiseObs, qptr)
	if err != nil {
		return ChunkBatch{}, err
	}
	c.flushed = true
	c.rawBuf = nil
	c.rawBaseSample = c.totalFrames
	return ChunkBatch{
		Mode: c.pipe.cfg.Mode,
		Hops: emitted,
	}, nil
}

func (c *ChunkAdapter) pairEmissionsLocked(specHops []spectral.Hop, noiseObs []NoiseObservation, qptr *QuietReference) ([]HopDisposition, error) {
	if len(specHops) != len(noiseObs) {
		return nil, fmt.Errorf("%w: analyzer hop count mismatch audio=%d noise=%d", ErrInvalidPCM, len(specHops), len(noiseObs))
	}
	out := make([]HopDisposition, 0, len(specHops))
	for i := range specHops {
		hop := specHops[i]
		nobs := noiseObs[i]
		if hop.SampleIndex != nobs.SampleIndex {
			return nil, fmt.Errorf("%w: analyzer sample mismatch audio=%d noise=%d", ErrInvalidPCM, hop.SampleIndex, nobs.SampleIndex)
		}

		availFrames := 0
		if c.totalFrames > hop.SampleIndex {
			availFrames = int(min(uint64(c.pipe.hopFrames), c.totalFrames-hop.SampleIndex))
		}
		origBytes := c.sliceRawRangeLocked(hop.SampleIndex, availFrames)
		hopPCM, err := decodeStereoOptionalEmpty(origBytes)
		if err != nil {
			return nil, err
		}

		seq := c.nextSeq
		c.nextSeq++
		shortHop := c.pipe.cfg.Mode == spectral.ModeCausal && availFrames > 0 && availFrames < c.pipe.hopFrames
		out = append(out, c.pipe.recordPairedObservationLocked(seq, hop, nobs, hopPCM, shortHop, availFrames, origBytes, qptr))
	}
	c.trimRawBufLocked()
	return out, nil
}

func (c *ChunkAdapter) sliceRawRangeLocked(startSample uint64, frameCount int) []byte {
	if frameCount <= 0 || startSample < c.rawBaseSample {
		return nil
	}
	relStart := int(startSample - c.rawBaseSample)
	byteOff := relStart * StereoFrameBytes
	byteEnd := byteOff + frameCount*StereoFrameBytes
	if byteOff < 0 || byteEnd > len(c.rawBuf) {
		return nil
	}
	return slices.Clone(c.rawBuf[byteOff:byteEnd])
}

func (c *ChunkAdapter) trimRawBufLocked() {
	nextSample := c.pipe.spec.NextSampleIndex()
	if nextSample <= c.rawBaseSample {
		return
	}
	if nextSample >= c.totalFrames {
		c.rawBuf = c.rawBuf[:0]
		c.rawBaseSample = c.totalFrames
		return
	}
	dropBytes := int(nextSample-c.rawBaseSample) * StereoFrameBytes
	if dropBytes > 0 && dropBytes <= len(c.rawBuf) {
		copy(c.rawBuf, c.rawBuf[dropBytes:])
		c.rawBuf = c.rawBuf[:len(c.rawBuf)-dropBytes]
		c.rawBaseSample = nextSample
	}
}

func decodeStereoOptionalEmpty(raw []byte) ([]float32, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	return decodeStereoBytes(raw)
}

// SessionChunkResult reports the submitted full-hop dispositions and any
// remaining buffered frames waiting in a SessionChunker.
type SessionChunkResult struct {
	Submitted     []HopDisposition
	Waiting       bool
	PendingFrames int
	PendingBytes  int
}

// SessionChunker adapts arbitrary byte/frame chunks onto a live causal
// channels.Session using strict HopFrames (512-frame) paired SubmitHop calls,
// keeping incomplete blocks buffered until completed or flushed at EOF.
type SessionChunker struct {
	mu      sync.Mutex
	sess    *channels.Session
	budget  time.Duration
	seq     uint64
	asm     pcmByteAssembler
	buf     []byte
	flushed bool
}

// NewSessionChunker constructs an arbitrary-chunk feeder over live session s.
func NewSessionChunker(s *channels.Session, playoutBudget time.Duration) (*SessionChunker, error) {
	if s == nil {
		return nil, channels.ErrInput
	}
	return &SessionChunker{
		sess:   s,
		budget: playoutBudget,
		seq:    s.NextSeq(channels.Audio),
	}, nil
}

// PushBytes buffers arbitrary stereo float32 LE PCM chunks (validating finite
// samples before buffering) and submits each complete HopFrames block as one
// paired hop without advancing on partial tails.
func (sc *SessionChunker) PushBytes(raw []byte) (SessionChunkResult, error) {
	if sc == nil || sc.sess == nil {
		return SessionChunkResult{}, channels.ErrInput
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.flushed {
		return SessionChunkResult{}, ErrChunkerFlushed
	}

	hopFrames := sc.sess.SampleClock().HopFrames()
	if hopFrames <= 0 {
		hopFrames = HopFrames
	}
	hopBytes := hopFrames * StereoFrameBytes

	if len(raw) > 0 {
		_, alignedBytes, err := sc.asm.feedBytes(raw)
		if err != nil {
			return SessionChunkResult{}, err
		}
		sc.buf = append(sc.buf, alignedBytes...)
	}

	var submitted []HopDisposition
	for len(sc.buf) >= hopBytes {
		block := slices.Clone(sc.buf[:hopBytes])
		disp, err := SubmitHopWithDisposition(sc.sess, sc.seq, block, sc.budget)
		if err != nil {
			if errors.Is(err, ErrPartialSubmit) {
				sc.seq++
				sc.buf = sc.buf[hopBytes:]
				submitted = append(submitted, disp)
			}
			return SessionChunkResult{
				Submitted:     submitted,
				Waiting:       len(sc.buf) > 0 || sc.asm.remLen > 0,
				PendingFrames: len(sc.buf) / StereoFrameBytes,
				PendingBytes:  sc.asm.remLen,
			}, err
		}
		sc.seq++
		sc.buf = sc.buf[hopBytes:]
		submitted = append(submitted, disp)
	}

	return SessionChunkResult{
		Submitted:     submitted,
		Waiting:       len(sc.buf) > 0 || sc.asm.remLen > 0,
		PendingFrames: len(sc.buf) / StereoFrameBytes,
		PendingBytes:  sc.asm.remLen,
	}, nil
}

// FlushShortHop processes an explicit deliberate final short hop (< HopFrames)
// accumulated at stream EOF against p after all full hops have been drained.
func (sc *SessionChunker) FlushShortHop(p *Pipeline) (*HopDisposition, error) {
	if sc == nil || sc.sess == nil {
		return nil, channels.ErrInput
	}
	if p == nil {
		return nil, ErrNilPipeline
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.flushed {
		return nil, nil
	}
	if sc.asm.remLen != 0 {
		return nil, fmt.Errorf("%w: incomplete trailing stereo frame (%d bytes): %w", ErrInvalidPCM, sc.asm.remLen, io.ErrUnexpectedEOF)
	}
	sc.flushed = true
	if len(sc.buf) == 0 {
		return nil, nil
	}

	origPCM := slices.Clone(sc.buf)
	pcm, err := decodeStereoBytes(origPCM)
	if err != nil {
		return nil, err
	}
	sc.buf = nil

	p.noiseMu.Lock()
	noisePush, errN := p.noise.PushFrames(pcm)
	if errN == nil {
		noiseFlush, errNF := p.noise.Flush()
		noisePush = append(noisePush, noiseFlush...)
		errN = errNF
	}
	p.noiseMu.Unlock()
	if errN != nil {
		return nil, errN
	}

	var qptr *QuietReference
	if q, ok := p.noise.QuietRef(); ok {
		qptr = &q
	}

	p.audioMu.Lock()
	defer p.audioMu.Unlock()
	specPush, errA := p.spec.PushFrames(pcm)
	if errA == nil {
		specFlush, errAF := p.spec.Flush()
		specPush = append(specPush, specFlush...)
		errA = errAF
	}
	if errA != nil {
		return nil, errA
	}
	if len(specPush) != 1 || len(noisePush) != 1 {
		return nil, fmt.Errorf("%w: expected 1 final short hop, got audio=%d noise=%d", ErrInvalidPCM, len(specPush), len(noisePush))
	}

	hop := specPush[0]
	nobs := noisePush[0]
	seq := sc.seq
	sc.seq++
	disp := p.recordPairedObservationLocked(seq, hop, nobs, pcm, true, len(pcm)/2, origPCM, qptr)
	return &disp, nil
}

func decodeStereoBytes(raw []byte) ([]float32, error) {
	if len(raw) == 0 || len(raw)%StereoFrameBytes != 0 {
		return nil, fmt.Errorf("%w: byte length %d must be non-empty multiple of %d", ErrInvalidPCM, len(raw), StereoFrameBytes)
	}
	pcm := make([]float32, len(raw)/4)
	for i := range pcm {
		v := math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return nil, fmt.Errorf("%w: non-finite sample", ErrInvalidPCM)
		}
		pcm[i] = v
	}
	return pcm, nil
}
