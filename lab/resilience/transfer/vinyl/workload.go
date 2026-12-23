// Package vinyl implements the Pkg 12 delayed-verifier synthetic vinyl transfer
// workload, integrating github.com/WillBeebe/cogitamus/lab/vinyl with
// lab/resilience/model and lab/resilience/fari.
package vinyl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	labvinyl "github.com/WillBeebe/cogitamus/lab/vinyl"
)

const (
	// MinRequiredLeadMS is the strict 880ms commitment lead before stylus reveal
	// enforced by lab/vinyl.Verifier ((HalfTurn - 1) * Block / Rate * 1000).
	MinRequiredLeadMS = float64((labvinyl.HalfTurn-1)*labvinyl.Block) / labvinyl.Rate * 1000.0

	// FamiliarSongSeed is the seed for the familiar reference record Song(2, 12).
	FamiliarSongSeed = 2
	// WrongSongSeed is the seed for the wrong familiar record Song(9, 12).
	WrongSongSeed = 9
	// RecordDurationSec is the length in seconds of each synthetic record.
	RecordDurationSec = 12
)

// Strategy identifies one prediction strategy evaluated under the delayed verifier.
type Strategy string

const (
	StrategyOpticalOnly Strategy = "optical_only"
	StrategyStoredScore Strategy = "stored_score"
	StrategyHybrid      Strategy = "hybrid"
)

// AllStrategies returns the canonical ordered list of evaluated strategies.
func AllStrategies() []Strategy {
	return []Strategy{
		StrategyOpticalOnly,
		StrategyStoredScore,
		StrategyHybrid,
	}
}

// ConditionName identifies a synthetic transfer condition.
type ConditionName string

const (
	ConditionBaseline            ConditionName = "baseline"
	ConditionSilentGrooves       ConditionName = "silent_grooves"
	ConditionFrameDropout        ConditionName = "frame_dropout"
	ConditionSpeedChange         ConditionName = "speed_change"
	ConditionShiftedCamera       ConditionName = "shifted_camera"
	ConditionWrongFamiliarRecord ConditionName = "wrong_familiar_record"
)

// ConditionSpec configures one synthetic vinyl transfer condition.
type ConditionSpec struct {
	Name        ConditionName `json:"name"`
	Description string        `json:"description"`
	RecordSeed  int64         `json:"record_seed"`
	CameraSeed  uint64        `json:"camera_seed"`
	CameraShift int           `json:"camera_shift"`
	SecondCam   bool          `json:"second_cam,omitempty"`
	CoveredLens bool          `json:"covered_lens,omitempty"`
	DropoutMod  int           `json:"dropout_mod,omitempty"`
	DropoutRun  int           `json:"dropout_run,omitempty"`
	SpeedRatio  float64       `json:"speed_ratio,omitempty"`
}

// DefaultConditions returns the canonical Pkg 12 evaluation suite.
func DefaultConditions() []ConditionSpec {
	return []ConditionSpec{
		{
			Name:        ConditionBaseline,
			Description: "Familiar record Song(2,12) with calibrated camera offset (+3px) matching inherited lesson",
			RecordSeed:  FamiliarSongSeed,
			CameraSeed:  141,
			CameraShift: 3,
			SpeedRatio:  1.0,
		},
		{
			Name:        ConditionSilentGrooves,
			Description: "Covered lens (blank optical frames) over familiar record Song(2,12)",
			RecordSeed:  FamiliarSongSeed,
			CameraSeed:  141,
			CameraShift: 3,
			CoveredLens: true,
			SpeedRatio:  1.0,
		},
		{
			Name:        ConditionFrameDropout,
			Description: "Periodic 2-frame optical burst dropout (2 consecutive nil frames every 10 ticks)",
			RecordSeed:  FamiliarSongSeed,
			CameraSeed:  141,
			CameraShift: 3,
			DropoutMod:  10,
			DropoutRun:  2,
			SpeedRatio:  1.0,
		},
		{
			Name:        ConditionSpeedChange,
			Description: "Turntable speed drift (+3% faster playback) relative to nominal 33.33 rpm stored score",
			RecordSeed:  FamiliarSongSeed,
			CameraSeed:  141,
			CameraShift: 3,
			SpeedRatio:  1.03,
		},
		{
			Name:        ConditionShiftedCamera,
			Description: "Shifted camera crop (-3px) against inherited calibration lesson (+3px)",
			RecordSeed:  FamiliarSongSeed,
			CameraSeed:  239,
			CameraShift: -3,
			SecondCam:   true,
			SpeedRatio:  1.0,
		},
		{
			Name:        ConditionWrongFamiliarRecord,
			Description: "Wrong familiar record Song(9,12) on turntable while stored score expects Song(2,12)",
			RecordSeed:  WrongSongSeed,
			CameraSeed:  141,
			CameraShift: 3,
			SpeedRatio:  1.0,
		},
	}
}

// TrialResult records delayed-verifier metrics and failure mode for one
// (condition, strategy) pair.
type TrialResult struct {
	Condition    ConditionName   `json:"condition"`
	Strategy     Strategy        `json:"strategy"`
	Scores       labvinyl.Scores `json:"scores"`
	Abstained    int             `json:"abstained"`
	Bridged      int             `json:"bridged,omitempty"`
	AdaptedShift int             `json:"adapted_shift"`
	ModelCalls   int             `json:"model_calls"`
	FailureMode  string          `json:"failure_mode"`
}

// StrategySummary aggregates metrics for one strategy across all conditions.
type StrategySummary struct {
	Strategy      Strategy `json:"strategy"`
	MeanCorr      float64  `json:"mean_corr"`
	MinCorr       float64  `json:"min_corr"`
	MeanSNR       float64  `json:"mean_snr"`
	MinLeadMS     float64  `json:"min_lead_ms"`
	TotalBlocks   int      `json:"total_blocks"`
	TotalValid    int      `json:"total_valid"`
	TotalAbstains int      `json:"total_abstains"`
}

// TransferReport is the complete deterministic output of the Pkg 12 workload.
type TransferReport struct {
	Workload          string            `json:"workload"`
	MinRequiredLeadMS float64           `json:"min_required_lead_ms"`
	Lesson            labvinyl.Lesson   `json:"lesson"`
	Conditions        []ConditionSpec   `json:"conditions"`
	Results           []TrialResult     `json:"results"`
	Summaries         []StrategySummary `json:"summaries"`
}

// Calibrate runs lab/vinyl.Practice and lab/vinyl.Learn to produce the inherited
// optical-offset lesson (+3px).
func Calibrate() (labvinyl.Lesson, error) {
	events, err := labvinyl.Practice()
	if err != nil {
		return labvinyl.Lesson{}, fmt.Errorf("practice: %w", err)
	}
	counts, err := memoria.Events(events)
	if err != nil {
		return labvinyl.Lesson{}, fmt.Errorf("memoria events: %w", err)
	}
	lesson, err := labvinyl.Learn(counts)
	if err != nil {
		return labvinyl.Lesson{}, fmt.Errorf("learn: %w", err)
	}
	return lesson, nil
}

func tickClock(tick int) float64 {
	return float64(tick*labvinyl.Block) / labvinyl.Rate
}

// resampleLinear stretches or compresses an audio signal by speedRatio using
// deterministic linear interpolation, preserving output length.
func resampleLinear(src []float64, speedRatio float64) []float64 {
	if speedRatio == 1.0 || speedRatio <= 0 || len(src) == 0 {
		out := make([]float64, len(src))
		copy(out, src)
		return out
	}
	out := make([]float64, len(src))
	last := float64(len(src) - 1)
	for i := range out {
		pos := float64(i) * speedRatio
		if pos >= last {
			out[i] = 0
			continue
		}
		idx := int(pos)
		frac := pos - float64(idx)
		out[i] = (1-frac)*src[idx] + frac*src[idx+1]
	}
	return out
}

// newStoredScoreAdapter wires the memorized familiar score Song(2, 12) through
// lab/resilience/model.DeterministicAdapter so every stored-score lookup is
// attested with a SHA-256 input/output digest.
func newStoredScoreAdapter(familiar []float64) (*model.DeterministicAdapter, error) {
	blocks := len(familiar) / labvinyl.Block
	card := model.ModelCard{
		Identity: model.ModelIdentity{
			ID:      "vinyl-stored-score-v1",
			Version: "1.0.0",
		},
		Domain: model.FailureDomain{
			Provider:        "local-synthetic",
			ServiceEndpoint: "inproc://vinyl-stored-score",
			ModelFamily:     "deterministic-score-memory",
			HostCluster:     "local-worktree",
		},
		Capabilities: []model.Capability{
			model.CapabilityAudio,
			model.CapabilityStructuredJSON,
			model.CapabilityDeterministicSeed,
		},
	}
	fixedNow := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	return model.NewDeterministicAdapter(model.DeterministicConfig{
		Card: card,
		Now:  func() time.Time { return fixedNow },
		Handler: func(_ context.Context, inv model.Invocation) (model.AttestedReply, error) {
			var req struct {
				Tick int `json:"tick"`
			}
			if err := json.Unmarshal([]byte(inv.Prompt), &req); err != nil {
				return model.AttestedReply{}, fmt.Errorf("decode score request: %w", err)
			}
			if req.Tick < 0 || req.Tick >= blocks {
				return model.AttestedReply{}, fmt.Errorf("tick %d out of range [0,%d)", req.Tick, blocks)
			}
			slice := familiar[req.Tick*labvinyl.Block : (req.Tick+1)*labvinyl.Block]
			payload, err := json.Marshal(slice)
			if err != nil {
				return model.AttestedReply{}, err
			}
			return model.AttestedReply{
				Text:         string(payload),
				ParsedJSON:   payload,
				FinishReason: "stop",
			}, nil
		},
	})
}

func invokeStoredScore(ctx context.Context, adapter *model.DeterministicAdapter, tick int) ([]float64, error) {
	prompt := fmt.Sprintf(`{"tick":%d}`, tick)
	reply, err := adapter.Invoke(ctx, model.Invocation{
		Model:       adapter.Card().Identity.ID,
		Prompt:      prompt,
		RequireJSON: true,
	})
	if err != nil {
		return nil, err
	}
	var samples []float64
	if err := json.Unmarshal(reply.ParsedJSON, &samples); err != nil {
		return nil, fmt.Errorf("unmarshal stored score block %d: %w", tick, err)
	}
	return samples, nil
}

func blockCorr(a, b []float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var meanA, meanB float64
	for i := range a {
		meanA += a[i]
		meanB += b[i]
	}
	n := float64(len(a))
	meanA /= n
	meanB /= n
	var aa, bb, ab float64
	for i := range a {
		da := a[i] - meanA
		db := b[i] - meanB
		aa += da * da
		bb += db * db
		ab += da * db
	}
	if aa <= 1e-12 || bb <= 1e-12 {
		return 0
	}
	return max(-1, min(1, ab/math.Sqrt(aa*bb)))
}

// RunTrial executes one (condition, strategy) pair under the strict 880ms
// lab/vinyl.Verifier Commit-before-Reveal discipline.
func RunTrial(ctx context.Context, cond ConditionSpec, strat Strategy, lesson labvinyl.Lesson, familiar []float64, scoreAdapter *model.DeterministicAdapter) (TrialResult, error) {
	if lesson.Shift < -4 || lesson.Shift > 4 {
		return TrialResult{}, fmt.Errorf("lesson shift %d out of range [-4, 4]", lesson.Shift)
	}
	if cond.SpeedRatio < 0 {
		return TrialResult{}, fmt.Errorf("negative speed ratio %v", cond.SpeedRatio)
	}
	if (strat == StrategyStoredScore || strat == StrategyHybrid) && scoreAdapter == nil {
		return TrialResult{}, fmt.Errorf("strategy %q requires non-nil scoreAdapter", strat)
	}

	rawTruth := labvinyl.Song(cond.RecordSeed, RecordDurationSec)
	speed := cond.SpeedRatio
	if speed == 0 {
		speed = 1.0
	}
	truth := resampleLinear(rawTruth, speed)
	blocks := len(truth) / labvinyl.Block
	if blocks < 1 {
		return TrialResult{}, errors.New("empty truth audio")
	}

	cam := labvinyl.Cut(truth, cond.CameraSeed)
	cam.Offset = cond.CameraShift
	cam.Second = cond.SecondCam

	var verifier labvinyl.Verifier
	var reader labvinyl.Reader
	blank := image.NewGray(image.Rect(0, 0, labvinyl.Width, labvinyl.Height))

	// Ring buffer of optical readings for strictly causal delayed stylus review.
	var pending [labvinyl.HalfTurn + 1]labvinyl.Reading
	align := labvinyl.NewAlignment(lesson.Shift, 15)
	var abstained int
	var bridged int
	var modelCalls int
	var recentAgree [3]bool
	var agreeCount int
	var agreeStreak int
	var dropoutRun int
	lastNoiseVerdict := fari.NoiseUnreliableWindow

	for tick := 0; tick < blocks+labvinyl.HalfTurn; tick++ {
		if tick < blocks {
			var frame *image.Gray
			switch {
			case cond.CoveredLens:
				frame = blank
			case cond.DropoutMod > 0 && (tick%cond.DropoutMod) < cond.DropoutRun:
				frame = nil
			default:
				frame = cam.Frame(tick)
			}

			r, err := reader.Push(frame, labvinyl.Height/2)
			if err != nil {
				return TrialResult{}, fmt.Errorf("reader push tick %d: %w", tick, err)
			}

			var pred []float64
			var valid bool

			switch strat {
			case StrategyOpticalOnly:
				if r.Valid {
					pred = r.Samples(lesson.Shift)
					valid = true
				} else {
					abstained++
				}

			case StrategyStoredScore:
				stored, err := invokeStoredScore(ctx, scoreAdapter, tick)
				if err != nil {
					return TrialResult{}, err
				}
				modelCalls++
				pred = stored
				valid = true

			case StrategyHybrid:
				if r.Valid {
					dropoutRun = 0
					opt := r.Samples(align.Shift())
					stored, err := invokeStoredScore(ctx, scoreAdapter, tick)
					if err != nil {
						return TrialResult{}, err
					}
					modelCalls++
					agrees := blockCorr(opt, stored) >= 0.70
					if agrees {
						agreeStreak++
					} else {
						agreeStreak = 0
					}

					// Track 3-turn temporal noise window via Fari NoiseRoute.
					prevAgree := recentAgree[1]
					currAgree := recentAgree[2]
					recentAgree[0], recentAgree[1], recentAgree[2] = prevAgree, currAgree, agrees
					agreeCount++
					lastNoiseVerdict = fari.ClassifyNoise(fari.NoiseRouteInput{
						SameSubject: true,
						WindowSpan:  2,
						MaxSpan:     2,
						PrevKnown:   agreeCount >= 3,
						CurrKnown:   agreeCount >= 2,
						NextKnown:   true,
						PrevEqCurr:  recentAgree[0] == recentAgree[1],
						PrevEqNext:  recentAgree[0] == recentAgree[2],
						CurrEqNext:  recentAgree[1] == recentAgree[2],
					})

					repaired := align.Shift() != lesson.Shift
					outcome := fari.Resolve(fari.ResolveRouteInput{
						ValidLineage:     true,
						DistinctRoots:    2,
						PrimaryKnown:     true,
						AltKnown:         agrees,
						AltCompatible:    agrees,
						Agrees:           agrees,
						EvidencedRepair:  repaired,
						ConflictResolved: repaired,
					})
					switch outcome {
					case fari.ResolvePrimary, fari.ResolveRepaired:
						pred = opt
						valid = true
					case fari.ResolveAlternate:
						pred = stored
						valid = true
						bridged++
					default:
						abstained++
						valid = false
					}
				} else {
					dropoutRun++
					// Bridge only short transient dropouts (<=2 ticks) when prior
					// optical observations established stable agreement with the
					// stored score; silent grooves and unconfirmed dropouts abstain.
					canBridge := dropoutRun <= 2 && agreeStreak >= 3 && lastNoiseVerdict == fari.NoiseStable
					abstainReason := fari.DecideAbstain(fari.AbstainRouteInput{
						InScope:      true,
						Unavailable:  !canBridge,
						Observed:     canBridge,
						SupportCount: uint64(agreeStreak),
						Sufficient:   canBridge,
					})
					if abstainReason != "" {
						abstained++
						valid = false
					} else {
						stored, err := invokeStoredScore(ctx, scoreAdapter, tick)
						if err != nil {
							return TrialResult{}, err
						}
						modelCalls++
						outcome := fari.Resolve(fari.ResolveRouteInput{
							ValidLineage:     true,
							DistinctRoots:    2,
							PrimaryKnown:     false,
							AltKnown:         true,
							AltCompatible:    true,
							Agrees:           false,
							EvidencedRepair:  false,
							ConflictResolved: false,
						})
						switch outcome {
						case fari.ResolveAlternate:
							pred = stored
							valid = true
							bridged++
						default:
							abstained++
							valid = false
						}
					}
				}
			default:
				return TrialResult{}, fmt.Errorf("unknown strategy %q", strat)
			}

			// Enforce strict 880ms lead Commit strictly before stylus reveal.
			seenAt := tickClock(tick)
			dueAt := tickClock(tick + labvinyl.HalfTurn - 1)
			if err := verifier.Commit(tick, seenAt, dueAt, pred, valid); err != nil {
				return TrialResult{}, fmt.Errorf("commit tick %d: %w", tick, err)
			}
			r.Trace = labvinyl.TraceResult{}
			pending[tick%len(pending)] = r
		}

		if i := tick - labvinyl.HalfTurn; i >= 0 {
			ref := truth[i*labvinyl.Block : (i+1)*labvinyl.Block]
			check, err := verifier.Reveal(i, tickClock(tick), ref)
			if err != nil {
				return TrialResult{}, fmt.Errorf("reveal block %d: %w", i, err)
			}
			// Strictly causal shift adaptation for Hybrid: only uses already-revealed
			// stylus reference blocks (never future blocks).
			if strat == StrategyHybrid && check.Valid {
				if bestShift, ok := labvinyl.BestShift(pending[i%len(pending)], ref); ok {
					align.Observe(bestShift)
				}
			}
		}
	}

	scores := verifier.Summary()
	if scores.MinLeadMS < MinRequiredLeadMS-1e-6 {
		return TrialResult{}, fmt.Errorf("lead time %.3fms below required %.3fms", scores.MinLeadMS, MinRequiredLeadMS)
	}

	adaptedShift := align.Shift()
	return TrialResult{
		Condition:    cond.Name,
		Strategy:     strat,
		Scores:       scores,
		Abstained:    abstained,
		Bridged:      bridged,
		AdaptedShift: adaptedShift,
		ModelCalls:   modelCalls,
		FailureMode:  classifyFailureMode(cond.Name, strat, scores, abstained, bridged, adaptedShift, lesson.Shift),
	}, nil
}

func classifyFailureMode(cond ConditionName, strat Strategy, s labvinyl.Scores, abstained, bridged, adaptedShift, inheritedShift int) string {
	switch cond {
	case ConditionSilentGrooves:
		if s.Valid == 0 && abstained == s.Blocks {
			return "safe_abstention: covered lens detected; emitted silence rather than hallucinating"
		}
		return "silent_groove_hallucination: emitted stored score with zero optical evidence"
	case ConditionWrongFamiliarRecord:
		if strat == StrategyStoredScore || s.Corr < 0.25 {
			return "wrong_record_hallucination: played memorized Song(2,12) while stylus revealed Song(9,12)"
		}
		return "none: optical groove tracking followed Song(9,12) despite stored-score conflict"
	case ConditionSpeedChange:
		if strat == StrategyStoredScore || s.Corr < 0.25 {
			return "speed_drift_desync: fixed-tempo stored score drifted out of phase with +3% turntable"
		}
		return "none: optical groove tracking stayed phase-locked to +3% turntable speed"
	case ConditionShiftedCamera:
		if strat == StrategyHybrid && adaptedShift != inheritedShift && s.Corr >= 0.85 {
			return fmt.Sprintf("recovered_via_causal_shift: adapted shift %+dpx -> %+dpx from delayed stylus reveals", inheritedShift, adaptedShift)
		}
		if strat == StrategyOpticalOnly && s.Corr < 0.70 {
			return fmt.Sprintf("crop_shift_phase_lag: inherited %+dpx shift mismatched -3px camera crop", inheritedShift)
		}
		if strat == StrategyStoredScore {
			return "ignored_camera_oracle: relied purely on memorized score without optical grounding"
		}
	case ConditionFrameDropout:
		if strat == StrategyHybrid && bridged > 0 && s.Corr >= 0.90 {
			return fmt.Sprintf("bridged_transient_dropout: bridged %d dropped blocks via ResolveAlternate, abstained on %d unconfirmed blocks", bridged, abstained)
		}
		if abstained > 0 && s.Corr >= 0.80 {
			return fmt.Sprintf("partial_dropout_abstention: abstained on %d/%d unbridged burst-dropout blocks", abstained, s.Blocks)
		}
	}
	if s.Corr >= 0.90 {
		return "none"
	}
	if s.Corr >= 0.50 {
		return "degraded_correlation"
	}
	return "severe_degradation"
}

// RunAll executes the full Pkg 12 delayed-verifier vinyl transfer matrix.
func RunAll(ctx context.Context) (TransferReport, error) {
	lesson, err := Calibrate()
	if err != nil {
		return TransferReport{}, err
	}
	familiar := labvinyl.Song(FamiliarSongSeed, RecordDurationSec)
	scoreAdapter, err := newStoredScoreAdapter(familiar)
	if err != nil {
		return TransferReport{}, err
	}

	conditions := DefaultConditions()
	strategies := AllStrategies()
	results := make([]TrialResult, 0, len(conditions)*len(strategies))

	for _, cond := range conditions {
		for _, strat := range strategies {
			res, err := RunTrial(ctx, cond, strat, lesson, familiar, scoreAdapter)
			if err != nil {
				return TransferReport{}, fmt.Errorf("condition=%s strategy=%s: %w", cond.Name, strat, err)
			}
			results = append(results, res)
		}
	}

	summaries := summarizeStrategies(results, strategies)
	return TransferReport{
		Workload:          "pkg12-vinyl-transfer-v2",
		MinRequiredLeadMS: MinRequiredLeadMS,
		Lesson:            lesson,
		Conditions:        conditions,
		Results:           results,
		Summaries:         summaries,
	}, nil
}

func summarizeStrategies(results []TrialResult, strategies []Strategy) []StrategySummary {
	out := make([]StrategySummary, 0, len(strategies))
	for _, strat := range strategies {
		var sum StrategySummary
		sum.Strategy = strat
		var n int
		for _, r := range results {
			if r.Strategy != strat {
				continue
			}
			if n == 0 || r.Scores.Corr < sum.MinCorr {
				sum.MinCorr = r.Scores.Corr
			}
			if n == 0 || r.Scores.MinLeadMS < sum.MinLeadMS {
				sum.MinLeadMS = r.Scores.MinLeadMS
			}
			sum.MeanCorr += r.Scores.Corr
			sum.MeanSNR += r.Scores.SNR
			sum.TotalBlocks += r.Scores.Blocks
			sum.TotalValid += r.Scores.Valid
			sum.TotalAbstains += r.Abstained
			n++
		}
		if n > 0 {
			sum.MeanCorr /= float64(n)
			sum.MeanSNR /= float64(n)
		}
		out = append(out, sum)
	}
	return out
}

// RenderMarkdown formats a deterministic Markdown report summarizing all
// conditions, strategies, lead times, and failure modes.
func RenderMarkdown(report TransferReport) string {
	var b strings.Builder
	b.WriteString("# Pkg 12 Delayed-Verifier Synthetic Vinyl Transfer Report\n\n")
	fmt.Fprintf(&b, "- **Workload:** `%s`\n", report.Workload)
	fmt.Fprintf(&b, "- **Enforced Commit-Before-Reveal Lead:** `%.1f ms` (`HalfTurn=%d`, `Block=%d`, `Rate=%d Hz`)\n",
		report.MinRequiredLeadMS, labvinyl.HalfTurn, labvinyl.Block, labvinyl.Rate)
	fmt.Fprintf(&b, "- **Inherited Calibration Lesson:** `shift=%+d px`, `pin=%s`\n\n", report.Lesson.Shift, report.Lesson.Pin)

	b.WriteString("## Strategy Summary\n\n")
	b.WriteString("| Strategy | Mean Corr | Min Corr | Mean SNR (dB) | Min Lead (ms) | Valid / Blocks | Abstained |\n")
	b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, s := range report.Summaries {
		fmt.Fprintf(&b, "| `%s` | %.4f | %.4f | %.2f | %.1f | %d / %d | %d |\n",
			s.Strategy, s.MeanCorr, s.MinCorr, s.MeanSNR, s.MinLeadMS, s.TotalValid, s.TotalBlocks, s.TotalAbstains)
	}

	b.WriteString("\n## Per-Condition Results\n\n")
	b.WriteString("| Condition | Strategy | Corr | SNR (dB) | Valid / Blocks | Min Lead (ms) | Failure Mode |\n")
	b.WriteString("| --- | --- | ---: | ---: | ---: | ---: | --- |\n")
	for _, r := range report.Results {
		fmt.Fprintf(&b, "| `%s` | `%s` | %.4f | %.2f | %d / %d | %.1f | %s |\n",
			r.Condition, r.Strategy, r.Scores.Corr, r.Scores.SNR, r.Scores.Valid, r.Scores.Blocks, r.Scores.MinLeadMS, r.FailureMode)
	}
	b.WriteString("\n")
	return b.String()
}

// WriteResults writes vinyl_transfer.json, report.md, and SHA256SUMS into dir.
func WriteResults(dir string, report TransferReport) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	jsonBytes, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	jsonBytes = append(jsonBytes, '\n')
	mdBytes := []byte(RenderMarkdown(report))

	files := map[string][]byte{
		"vinyl_transfer.json": jsonBytes,
		"report.md":           mdBytes,
	}
	names := make([]string, 0, len(files))
	for name, data := range files {
		names = append(names, name)
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	sort.Strings(names)

	var sums bytes.Buffer
	for _, name := range names {
		h := sha256.Sum256(files[name])
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), name)
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS"), sums.Bytes(), 0o644)
}
