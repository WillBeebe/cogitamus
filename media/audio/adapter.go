package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/fari/wire/million"
)

var (
	// ErrLookaheadPending indicates ModeCentered received a partial hop chunk
	// before accumulating the 1024-frame lookahead required by centered FFT.
	ErrLookaheadPending = errors.New("audio: centered analysis requires 1024-frame lookahead")
	// ErrNilPipeline indicates an uninitialized Pipeline.
	ErrNilPipeline = errors.New("audio: nil pipeline")
)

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

// AudioAnalyzer returns the Channel 3 (channels.Audio) analyzer callback.
func (p *Pipeline) AudioAnalyzer() channels.Analyze {
	return func(ctx context.Context, f channels.Frame) ([]uint32, error) {
		if p == nil {
			return nil, ErrNilPipeline
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		pcm, err := decodeStereoBytes(f.Data)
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
		hop := hops[len(hops)-1]
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		var controlsPtr *[9]float64
		if p.listener != nil {
			ctrl, lerr := p.listener.Consume(p.listenerHop, hop.Word)
			if lerr == nil {
				p.listenerHop++
				controlsPtr = &ctrl
			}
		}

		restored, rstats, _ := p.restorer.RestoreHop(ctx, pcm, qptr)
		alignedSample := hop.SampleIndex
		if hasSample && p.cfg.Mode == spectral.ModeCausal {
			alignedSample = sampleIdx
		}
		if !hasParent {
			parentPTS = SampleIndexToPTS(alignedSample, p.sampleRate)
		}

		p.lastAudio = &AudioObservation{
			Seq:             f.Seq,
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

		ids := make([]uint32, million.Lanes)
		for i, id := range hop.Word {
			ids[i] = uint32(id)
		}
		return ids, nil
	}
}

// NoiseAnalyzer returns the Channel 4 (channels.Noise) analyzer callback.
// It runs independently from Channel 3 without shared blocking locks.
func (p *Pipeline) NoiseAnalyzer() channels.Analyze {
	return func(ctx context.Context, f channels.Frame) ([]uint32, error) {
		if p == nil {
			return nil, ErrNilPipeline
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		pcm, err := decodeStereoBytes(f.Data)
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
		obs := obsList[len(obsList)-1]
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
// one stereo PCM block into s with identical SampleIndex and shared ParentPTS,
// preserving an immutable original handle for immediate fallback.
func SubmitHop(s *channels.Session, seq uint64, pcmBytes []byte, playoutBudget time.Duration) error {
	if s == nil {
		return channels.ErrInput
	}
	if len(pcmBytes) == 0 || len(pcmBytes)%StereoFrameBytes != 0 {
		return ErrInvalidPCM
	}
	frames := len(pcmBytes) / StereoFrameBytes
	sc := s.SampleClock()
	sampleIdx := sc.Position()
	pts := sc.PTSFor(sampleIdx)
	var deadline time.Time
	if playoutBudget > 0 {
		deadline = s.PlayoutClock().DeadlineFor(pts, playoutBudget)
	}
	origHandle := channels.NewBytesHandle(seq, pcmBytes, nil, nil)

	audioSub := channels.Submission{
		Frame: channels.Frame{
			Domain:   channels.Audio,
			Seq:      seq,
			PTS:      pts,
			Deadline: deadline,
			Data:     pcmBytes,
		},
		HasParentPTS:   true,
		ParentPTS:      pts,
		HasSampleIndex: true,
		SampleIndex:    sampleIdx,
		Input:          origHandle,
		HopFrames:      frames,
	}
	noiseSub := channels.Submission{
		Frame: channels.Frame{
			Domain:   channels.Noise,
			Seq:      seq,
			PTS:      pts,
			Deadline: deadline,
			Data:     pcmBytes,
		},
		HasParentPTS:   true,
		ParentPTS:      pts,
		HasSampleIndex: true,
		SampleIndex:    sampleIdx,
		Input:          origHandle,
		HopFrames:      frames,
	}

	if err := s.Submit(noiseSub); err != nil {
		return err
	}
	return s.Submit(audioSub)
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
