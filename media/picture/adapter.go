package picture

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/fari/wire/million"
)

const (
	// VideoWordIDs is the exact ID count for one 144-tile Video or Still observation (144 * 8 = 1152).
	VideoWordIDs = Tiles * million.Lanes
)

var (
	// ErrNilPipeline indicates an uninitialized picture Pipeline.
	ErrNilPipeline = errors.New("picture: nil pipeline")
)

// DefaultModel returns the production Base picture model parameters (contrast
// 0.694810, persistence 0.980004) used when PipelineConfig.Model is zero.
func DefaultModel() base.Model {
	return base.Model{
		Contrast:    0.694810,
		Persistence: 0.980004,
	}
}

// PipelineConfig configures the paired Channel 5 (Video), Channel 6 (Motion),
// and Channel 7 (Still) production picture pipeline.
type PipelineConfig struct {
	Model   base.Model
	Enhance EnhanceConfig
}

// DefaultPipelineConfig returns locked production defaults with enhancement on.
func DefaultPipelineConfig() PipelineConfig {
	return PipelineConfig{
		Model:   DefaultModel(),
		Enhance: DefaultEnhanceConfig(),
	}
}

// VideoObservation records one completed Channel 5 (Video) observation: all
// 144 tile words assembled atomically, preserved original native frame,
// causal enhancement result (or exact original bypass), and timing metadata.
type VideoObservation struct {
	Seq           uint64
	SourceID      string
	PTS           time.Duration
	ParentPTS     time.Duration
	HasParentPTS  bool
	Words         Words
	Original      RawFrame
	Enhanced      RawFrame
	EnhanceStats  EnhanceStats
	HistoryReset  bool
	SceneCut      bool
	Discontinuity bool
}

// StillObservation records one completed Channel 7 (Still) observation computed
// from a fresh independent analyzer state with zero carryover.
type StillObservation struct {
	Seq      uint64
	SourceID string
	PTS      time.Duration
	Words    Words
	Original RawFrame
}

// Pipeline manages independent Channel 5 (Video + causal Enhancement),
// Channel 6 (Motion), and Channel 7 (Still) analyzers for one session.
// Each channel holds its own mutex so a slow or blocked lane never stalls another.
type Pipeline struct {
	model base.Model

	// Channel 5 (Video + Enhancer) state.
	videoMu       sync.Mutex
	videoFilter   *Filter
	videoPrevY    []byte
	videoHasPrev  bool
	videoSourceID string
	enhancer      *Enhancer
	lastVideo     *VideoObservation

	// Channel 6 (Motion) state.
	motionMu   sync.Mutex
	motion     *MotionAnalyzer
	lastMotion *MotionObservation

	// Channel 7 (Still) state — every still uses a fresh Filter (zero carryover).
	stillMu   sync.Mutex
	lastStill *StillObservation
}

// NewPipeline initializes a Channels 5/6/7 production picture Pipeline.
func NewPipeline(cfg PipelineConfig) (*Pipeline, error) {
	model := cfg.Model
	if model == (base.Model{}) {
		model = DefaultModel()
	}
	vf, err := New(model)
	if err != nil {
		return nil, err
	}
	return &Pipeline{
		model:       model,
		videoFilter: vf,
		videoPrevY:  make([]byte, AnalyzerPixels),
		enhancer:    NewEnhancer(cfg.Enhance),
		motion:      NewMotionAnalyzer(),
	}, nil
}

// Enhancer returns the Channel 5 causal Enhancer.
func (p *Pipeline) Enhancer() *Enhancer {
	if p == nil {
		return nil
	}
	return p.enhancer
}

// Motion returns the Channel 6 MotionAnalyzer.
func (p *Pipeline) Motion() *MotionAnalyzer {
	if p == nil {
		return nil
	}
	return p.motion
}

// Reset clears Video, Enhancer, Motion, and cached observations cleanly.
func (p *Pipeline) Reset() {
	if p == nil {
		return
	}
	p.videoMu.Lock()
	if vf, err := New(p.model); err == nil {
		p.videoFilter = vf
	}
	p.videoHasPrev = false
	p.videoSourceID = ""
	clear(p.videoPrevY)
	p.enhancer.Reset()
	p.lastVideo = nil
	p.videoMu.Unlock()

	p.motionMu.Lock()
	p.motion.Reset()
	p.lastMotion = nil
	p.motionMu.Unlock()

	p.stillMu.Lock()
	p.lastStill = nil
	p.stillMu.Unlock()
}

// LastVideo returns a defensive snapshot of the most recent Channel 5 observation.
func (p *Pipeline) LastVideo() (VideoObservation, bool) {
	p.videoMu.Lock()
	defer p.videoMu.Unlock()
	if p.lastVideo == nil {
		return VideoObservation{}, false
	}
	cp := *p.lastVideo
	cp.Original = cp.Original.Clone()
	cp.Enhanced = cp.Enhanced.Clone()
	return cp, true
}

// LastMotion returns a snapshot of the most recent Channel 6 observation.
func (p *Pipeline) LastMotion() (MotionObservation, bool) {
	p.motionMu.Lock()
	defer p.motionMu.Unlock()
	if p.lastMotion == nil {
		return MotionObservation{}, false
	}
	return *p.lastMotion, true
}

// LastStill returns a defensive snapshot of the most recent Channel 7 observation.
func (p *Pipeline) LastStill() (StillObservation, bool) {
	p.stillMu.Lock()
	defer p.stillMu.Unlock()
	if p.lastStill == nil {
		return StillObservation{}, false
	}
	cp := *p.lastStill
	cp.Original = cp.Original.Clone()
	return cp, true
}

// FlattenWords atomically packs all 144 tile words into 1,152 validated token IDs.
func FlattenWords(words Words) ([]uint32, error) {
	ids := make([]uint32, VideoWordIDs)
	off := 0
	for _, w := range words {
		for _, id := range w {
			if uint32(id) >= million.Count {
				return nil, fmt.Errorf("%w: token ID %d out of range", ErrCorruptFrame, id)
			}
			ids[off] = uint32(id)
			off++
		}
	}
	return ids, nil
}

// resolveFrameInput extracts a NormalizedFrame from the Ledger InputHandle.Ref
// when available (preserving native resolution, color tags, and SourceID), or
// normalizes raw 1280x720 Frame.Data directly.
func resolveFrameInput(ctx context.Context, f channels.Frame) (*NormalizedFrame, bool, time.Duration, error) {
	entry, hasEntry := channels.EntryFromContext(ctx)
	parentPTS := f.PTS
	hasParent := false
	if hasEntry && entry.HasParentPTS {
		parentPTS = entry.ParentPTS
		hasParent = true
	}

	if hasEntry && entry.Input.Ref != nil {
		switch v := entry.Input.Ref.(type) {
		case *NormalizedFrame:
			if v != nil && len(v.Analyzer) == FrameBytes && ValidateRawFrame(v.Original) == nil {
				cp := *v
				cp.Original = v.Original.Clone()
				cp.Original.Seq = f.Seq
				cp.Original.PTS = f.PTS
				cp.Original.Deadline = f.Deadline
				if hasParent {
					cp.Original.HasParent = true
					cp.Original.ParentPTS = parentPTS
				}
				return &cp, hasParent, parentPTS, nil
			}
		case NormalizedFrame:
			if len(v.Analyzer) == FrameBytes && ValidateRawFrame(v.Original) == nil {
				cp := v
				cp.Original = v.Original.Clone()
				cp.Original.Seq = f.Seq
				cp.Original.PTS = f.PTS
				cp.Original.Deadline = f.Deadline
				if hasParent {
					cp.Original.HasParent = true
					cp.Original.ParentPTS = parentPTS
				}
				return &cp, hasParent, parentPTS, nil
			}
		case *RawFrame:
			if v != nil {
				rf := v.Clone()
				rf.Seq = f.Seq
				rf.PTS = f.PTS
				rf.Deadline = f.Deadline
				if hasParent {
					rf.HasParent = true
					rf.ParentPTS = parentPTS
				}
				norm, err := Normalize(rf)
				return norm, hasParent, parentPTS, err
			}
		case RawFrame:
			rf := v.Clone()
			rf.Seq = f.Seq
			rf.PTS = f.PTS
			rf.Deadline = f.Deadline
			if hasParent {
				rf.HasParent = true
				rf.ParentPTS = parentPTS
			}
			norm, err := Normalize(rf)
			return norm, hasParent, parentPTS, err
		}
	}

	// Raw 1280x720 limited-range BT.709 YUV420p fallback (exact FrameBytes).
	if len(f.Data) != FrameBytes {
		return nil, hasParent, parentPTS, fmt.Errorf("%w: expected %d bytes, got %d", ErrCorruptFrame, FrameBytes, len(f.Data))
	}
	rf := RawFrame{
		Seq:       f.Seq,
		PTS:       f.PTS,
		ParentPTS: parentPTS,
		HasParent: hasParent,
		Deadline:  f.Deadline,
		Width:     AnalyzerWidth,
		Height:    AnalyzerHeight,
		Color:     BT709Limited(),
		Data:      slices.Clone(f.Data),
	}
	norm, err := Normalize(rf)
	return norm, hasParent, parentPTS, err
}

// VideoAnalyzer returns the Channel 5 (channels.Video) analyzer callback.
// It normalizes to limited-range BT.709 1280x720 for 144-tile atomic analysis,
// resets temporal state on discontinuities/cuts/source changes, honors live
// MediaControl.Enhance toggles, and runs causal enhancement at native resolution
// with exact original bypass on late/invalid/cancelled/disabled edits.
func (p *Pipeline) VideoAnalyzer() channels.Analyze {
	return func(ctx context.Context, f channels.Frame) ([]uint32, error) {
		if p == nil {
			return nil, ErrNilPipeline
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		norm, hasParent, parentPTS, err := resolveFrameInput(ctx, f)
		if err != nil {
			return nil, err
		}

		if mc, ok := channels.MediaControlFromContext(ctx); ok {
			p.enhancer.SetEnabled(mc.Enhance)
		}
		disc := channels.DiscontinuityFromContext(ctx)

		p.videoMu.Lock()
		defer p.videoMu.Unlock()

		srcChanged := norm.Original.SourceID != "" && p.videoSourceID != "" && norm.Original.SourceID != p.videoSourceID
		sceneCut := false
		if !disc && !srcChanged && p.videoHasPrev {
			movedFrac, mad := estimateFrameDiff(p.videoPrevY, norm.Analyzer[:AnalyzerPixels], AnalyzerWidth, AnalyzerHeight)
			if movedFrac >= p.enhancer.cfg.SceneCutMovedFrac || mad >= p.enhancer.cfg.SceneCutMAD {
				sceneCut = true
			}
		}
		histReset := disc || srcChanged || sceneCut
		if histReset {
			fresh, nerr := New(p.model)
			if nerr != nil {
				return nil, nerr
			}
			p.videoFilter = fresh
		}

		words, err := p.videoFilter.Analyze(norm.Analyzer)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ids, err := FlattenWords(words)
		if err != nil {
			return nil, err
		}

		// Enhance the native-resolution Original frame (never forcing resize);
		// bypasses to exact Original on disabled/late/cancelled/guard conditions.
		enhanced, estats, _ := p.enhancer.Enhance(ctx, norm.Original, histReset)
		if estats.Bypassed && len(enhanced.Data) == 0 {
			enhanced = norm.Original.Clone()
		}

		copy(p.videoPrevY, norm.Analyzer[:AnalyzerPixels])
		p.videoHasPrev = true
		if norm.Original.SourceID != "" {
			p.videoSourceID = norm.Original.SourceID
		}

		p.lastVideo = &VideoObservation{
			Seq:           f.Seq,
			SourceID:      norm.Original.SourceID,
			PTS:           f.PTS,
			ParentPTS:     parentPTS,
			HasParentPTS:  hasParent,
			Words:         words,
			Original:      norm.Original.Clone(),
			Enhanced:      enhanced,
			EnhanceStats:  estats,
			HistoryReset:  histReset || estats.HistoryReset,
			SceneCut:      sceneCut || estats.SceneCut,
			Discontinuity: disc,
		}
		return ids, nil
	}
}

// MotionAnalyzer returns the Channel 6 (channels.Motion) analyzer callback.
// It runs independently from Channel 5 and Channel 7 with zero shared locks.
func (p *Pipeline) MotionAnalyzer() channels.Analyze {
	return func(ctx context.Context, f channels.Frame) ([]uint32, error) {
		if p == nil {
			return nil, ErrNilPipeline
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		norm, hasParent, parentPTS, err := resolveFrameInput(ctx, f)
		if err != nil {
			return nil, err
		}
		disc := channels.DiscontinuityFromContext(ctx)

		p.motionMu.Lock()
		defer p.motionMu.Unlock()

		obs, err := p.motion.Observe(norm.Analyzer, norm.Original.SourceID, f.Seq, f.PTS, parentPTS, hasParent, disc)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.lastMotion = &obs
		return obs.IDs(), nil
	}
}

// StillAnalyzer returns the Channel 7 (channels.Still) analyzer callback.
// Every still image uses a brand-new independent Filter state (zero carryover
// across repeated or consecutive stills) and returns all 144 tile words atomically.
func (p *Pipeline) StillAnalyzer() channels.Analyze {
	return func(ctx context.Context, f channels.Frame) ([]uint32, error) {
		if p == nil {
			return nil, ErrNilPipeline
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		norm, _, _, err := resolveFrameInput(ctx, f)
		if err != nil {
			return nil, err
		}

		// Fresh independent picture state per still image: zero carryover.
		fresh, err := New(p.model)
		if err != nil {
			return nil, err
		}
		words, err := fresh.Analyze(norm.Analyzer)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ids, err := FlattenWords(words)
		if err != nil {
			return nil, err
		}

		p.stillMu.Lock()
		p.lastStill = &StillObservation{
			Seq:      f.Seq,
			SourceID: norm.Original.SourceID,
			PTS:      f.PTS,
			Words:    words,
			Original: norm.Original.Clone(),
		}
		p.stillMu.Unlock()
		return ids, nil
	}
}

// Attach binds Channel 5 (Video), Channel 6 (Motion), and Channel 7 (Still)
// analyzers into analyzers.
func (p *Pipeline) Attach(analyzers *[channels.Count]channels.Analyze) {
	if p == nil || analyzers == nil {
		return
	}
	analyzers[channels.Video] = p.VideoAnalyzer()
	analyzers[channels.Motion] = p.MotionAnalyzer()
	analyzers[channels.Still] = p.StillAnalyzer()
}

// SubmitVideoFrame validates and normalizes raw (preserving its native
// resolution and color metadata inside the Ledger InputHandle) and submits
// paired Channel 5 (Video) and Channel 6 (Motion) observations linked by shared
// ParentPTS = raw.PTS.
func SubmitVideoFrame(s *channels.Session, seq uint64, raw RawFrame, playoutBudget time.Duration) error {
	if s == nil {
		return channels.ErrInput
	}
	norm, err := Normalize(raw)
	if err != nil {
		return err
	}
	deadline := raw.Deadline
	if deadline.IsZero() && playoutBudget > 0 {
		deadline = s.PlayoutClock().DeadlineFor(raw.PTS, playoutBudget)
	}
	handle := channels.InputHandle{
		ID:   seq,
		Size: len(norm.Original.Data),
		Ref:  norm,
	}

	motionSub := channels.Submission{
		Frame: channels.Frame{
			Domain:   channels.Motion,
			Seq:      seq,
			PTS:      raw.PTS,
			Deadline: deadline,
			Data:     norm.Analyzer,
		},
		HasParentPTS: true,
		ParentPTS:    raw.PTS,
		Input:        handle,
	}
	videoSub := channels.Submission{
		Frame: channels.Frame{
			Domain:   channels.Video,
			Seq:      seq,
			PTS:      raw.PTS,
			Deadline: deadline,
			Data:     norm.Analyzer,
		},
		HasParentPTS: true,
		ParentPTS:    raw.PTS,
		Input:        handle,
	}

	if err := s.Submit(motionSub); err != nil {
		return err
	}
	return s.Submit(videoSub)
}

// SubmitStill validates and normalizes raw (preserving the original image in
// the Ledger InputHandle) and submits it to Channel 7 (Still).
func SubmitStill(s *channels.Session, seq uint64, raw RawFrame, playoutBudget time.Duration) error {
	if s == nil {
		return channels.ErrInput
	}
	norm, err := Normalize(raw)
	if err != nil {
		return err
	}
	deadline := raw.Deadline
	if deadline.IsZero() && playoutBudget > 0 {
		deadline = s.PlayoutClock().DeadlineFor(raw.PTS, playoutBudget)
	}
	return s.Submit(channels.Submission{
		Frame: channels.Frame{
			Domain:   channels.Still,
			Seq:      seq,
			PTS:      raw.PTS,
			Deadline: deadline,
			Data:     norm.Analyzer,
		},
		Input: channels.InputHandle{
			ID:   seq,
			Size: len(norm.Original.Data),
			Ref:  norm,
		},
	})
}
