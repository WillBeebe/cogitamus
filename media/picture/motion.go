package picture

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/fari/wire/million"
)

const (
	motionStride      = 4
	motionSampleCount = (AnalyzerWidth / motionStride) * (AnalyzerHeight / motionStride) // 320 * 180 = 57,600

	// DefaultSceneCutMovedFrac and DefaultSceneCutMAD are causal thresholds for
	// detecting abrupt scene cuts from temporal luma change alone.
	DefaultSceneCutMovedFrac = 0.40
	DefaultSceneCutMAD       = 28.0
)

// MotionObservation records one Channel 6 (Motion) 8-lane observation aligned
// to a Video frame via shared ParentPTS, plus causal scene-cut diagnostics.
//
// Lane definitions (each quantized to 0..999,999):
//   - 0: mean normalized limited-range luma (Y-16)/219
//   - 1: 2 * standard deviation of normalized luma
//   - 2: fraction of dark samples (Y < 42)
//   - 3: fraction of highlight samples (Y > 217)
//   - 4: mean absolute temporal luma change / 219
//   - 5: fraction of moved samples (|deltaY| > 12)
//   - 6: mean positive temporal luma change / 219
//   - 7: mean negative temporal luma change / 219
type MotionObservation struct {
	Seq           uint64
	SourceID      string
	PTS           time.Duration
	ParentPTS     time.Duration
	HasParentPTS  bool
	Word          million.Word
	MeanLuma      float64
	MeanAbsDiff   float64
	MovedFraction float64
	SceneCut      bool
	Discontinuity bool
}

// IDs returns the 8 quantized token IDs for this motion observation.
func (o MotionObservation) IDs() []uint32 {
	ids := make([]uint32, million.Lanes)
	for i, w := range o.Word {
		ids[i] = uint32(w)
	}
	return ids
}

// MotionAnalyzer implements the Channel 6 (Motion) 8-lane temporal and luma
// statistics analyzer with explicit Reset() and source-change history isolation.
type MotionAnalyzer struct {
	mu          sync.Mutex
	last        [motionSampleCount]byte
	ready       bool
	sourceID    string
	cutMoved    float64
	cutMAD      float64
	framesSeen  uint64
	sceneCutCnt uint64
}

// NewMotionAnalyzer creates a fresh Channel 6 MotionAnalyzer using scene-cut
// thresholds from channels.Production().Media.VideoGuards.
func NewMotionAnalyzer() *MotionAnalyzer {
	g := channels.Production().Media.VideoGuards
	return &MotionAnalyzer{
		cutMoved: g.SceneCutMovedFrac,
		cutMAD:   g.SceneCutMAD,
	}
}

// Reset clears temporal frame history so the next frame starts cleanly with
// zero temporal delta (used after scene cuts, source changes, or queue drops).
func (m *MotionAnalyzer) Reset() {
	m.mu.Lock()
	m.ready = false
	m.sourceID = ""
	clear(m.last[:])
	m.mu.Unlock()
}

// SceneCuts returns the cumulative count of detected scene cuts.
func (m *MotionAnalyzer) SceneCuts() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sceneCutCnt
}

// Observe computes one Channel 6 Motion 8-lane word from a 1280x720 YUV420p
// analyzer frame (exact FrameBytes). If sourceID changes compared to the
// previous non-empty sourceID, temporal history automatically resets before
// computing temporal deltas.
func (m *MotionAnalyzer) Observe(analyzerFrame []byte, sourceID string, seq uint64, pts, parentPTS time.Duration, hasParent bool, discontinuity bool) (MotionObservation, error) {
	if len(analyzerFrame) != FrameBytes {
		return MotionObservation{}, fmt.Errorf("%w: motion expects %d bytes, got %d", ErrCorruptFrame, FrameBytes, len(analyzerFrame))
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if discontinuity || (sourceID != "" && m.sourceID != "" && sourceID != m.sourceID) {
		m.ready = false
		clear(m.last[:])
	}
	if sourceID != "" {
		m.sourceID = sourceID
	}

	var sum, sumSq, dark, light, positive, negative, moved int64
	idx := 0
	for y := motionStride / 2; y < AnalyzerHeight; y += motionStride {
		row := y * AnalyzerWidth
		for x := motionStride / 2; x < AnalyzerWidth; x += motionStride {
			l := min(LimitedYMax, max(LimitedYMin, analyzerFrame[row+x]))
			v := int64(l) - int64(LimitedYMin)
			sum += v
			sumSq += v * v
			if l < 42 {
				dark++
			}
			if l > 217 {
				light++
			}
			if m.ready {
				d := int64(l) - int64(m.last[idx])
				if d > 0 {
					positive += d
				} else {
					negative -= d
				}
				if d > 12 || d < -12 {
					moved++
				}
			}
			m.last[idx] = l
			idx++
		}
	}

	wasReady := m.ready
	m.ready = true
	m.framesSeen++

	const total = float64(motionSampleCount) * 219.0
	meanNorm := float64(sum) / total
	variance := max(0.0, float64(sumSq)/(total*219.0)-meanNorm*meanNorm)
	meanAbsDiff := float64(positive+negative) / float64(motionSampleCount)
	movedFrac := float64(moved) / float64(motionSampleCount)
	sceneCut := wasReady && (movedFrac >= m.cutMoved || meanAbsDiff >= m.cutMAD)
	if sceneCut {
		m.sceneCutCnt++
	}

	lanes := [million.Lanes]float64{
		meanNorm,
		2.0 * math.Sqrt(variance),
		float64(dark) / float64(motionSampleCount),
		float64(light) / float64(motionSampleCount),
		float64(positive+negative) / total,
		movedFrac,
		float64(positive) / total,
		float64(negative) / total,
	}

	var word million.Word
	const scale = float64(million.Count - 1)
	for i, v := range lanes {
		word[i] = million.ID(math.Round(sat(v) * scale))
	}

	return MotionObservation{
		Seq:           seq,
		SourceID:      sourceID,
		PTS:           pts,
		ParentPTS:     parentPTS,
		HasParentPTS:  hasParent,
		Word:          word,
		MeanLuma:      16.0 + meanNorm*219.0,
		MeanAbsDiff:   meanAbsDiff,
		MovedFraction: movedFrac,
		SceneCut:      sceneCut,
		Discontinuity: discontinuity,
	}, nil
}
