// Package verify implements independent end-to-end eight-channel verification,
// fault injection, matched profile 0/1/4/5 comparison, quality regression
// evaluation, isolated Memoria training-counter export, and reproducible
// evidence reporting for the Cogitamus production runtime.
package verify

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/cogitamus/base/memoria"
)

const (
	// DefaultTrainingRoom is the dedicated isolated Memoria room for verified
	// production training counters (strictly separate from held-out evaluation).
	DefaultTrainingRoom = "channels-prod-train-v1"

	// ProcessingGoalMS is the locked 11 ms local processing target per observation.
	ProcessingGoalMS = 11.0

	memoriaBoardSchema = "tell-abc-v1-eaf8b3fb40684c9f6c4bd9aa15f3c431c1500c30dce6e5c6a5483dd3afb5388f"
	memoriaBoardFormat = "cogitamus-board-v1"
	memoriaPerWriter   = 12
)

var (
	// ErrHeldOutLeak indicates an attempt to export held-out/evaluation data
	// into a Memoria training room.
	ErrHeldOutLeak = errors.New("verify: held-out or evaluation data forbidden in training room")
	// ErrInvalidTrainingRoom indicates a disallowed or malformed room name.
	ErrInvalidTrainingRoom = errors.New("verify: invalid isolated training room")
)

// LatencySummary reports nearest-rank latency percentiles in milliseconds.
type LatencySummary struct {
	Count        int     `json:"count"`
	P50MS        float64 `json:"p50_ms"`
	P95MS        float64 `json:"p95_ms"`
	P99MS        float64 `json:"p99_ms"`
	MaxMS        float64 `json:"max_ms"`
	OverGoal11MS int     `json:"over_goal_11ms"`
}

// ComputeLatencySummary computes p50/p95/p99/max in milliseconds from durations
// using channels.Production().Scheduling.GoalMS as the default target ceiling.
func ComputeLatencySummary(samples []time.Duration) LatencySummary {
	goal := float64(channels.Production().Scheduling.GoalMS)
	if goal <= 0 {
		goal = ProcessingGoalMS
	}
	return ComputeLatencySummaryWithGoal(samples, goal)
}

// ComputeLatencySummaryWithGoal computes p50/p95/p99/max in milliseconds and
// counts samples exceeding goalMS.
func ComputeLatencySummaryWithGoal(samples []time.Duration, goalMS float64) LatencySummary {
	if len(samples) == 0 {
		return LatencySummary{}
	}
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	toMS := func(d time.Duration) float64 {
		return float64(d) / float64(time.Millisecond)
	}
	quantile := func(p int) float64 {
		idx := (len(sorted)*p - 1) / 100
		if idx < 0 {
			idx = 0
		}
		if idx >= len(sorted) {
			idx = len(sorted) - 1
		}
		return toMS(sorted[idx])
	}
	over := 0
	for _, d := range sorted {
		if toMS(d) > goalMS {
			over++
		}
	}
	return LatencySummary{
		Count:        len(sorted),
		P50MS:        quantile(50),
		P95MS:        quantile(95),
		P99MS:        quantile(99),
		MaxMS:        quantile(100),
		OverGoal11MS: over,
	}
}

// DomainReport combines counts-only channel metrics, latency quantiles, and
// living-pool slot statistics for one of the eight sources.
type DomainReport struct {
	Domain          channels.Domain `json:"domain"`
	Name            string          `json:"name"`
	Submitted       uint64          `json:"submitted"`
	Accepted        uint64          `json:"accepted"`
	Retried         uint64          `json:"retried"`
	Bypassed        uint64          `json:"bypassed"`
	Discarded       uint64          `json:"discarded"`
	Dropped         uint64          `json:"dropped"`
	Delivered       uint64          `json:"delivered"`
	Failed          uint64          `json:"failed"`
	RejectedInput   uint64          `json:"rejected_input"`
	QueueFull       uint64          `json:"queue_full"`
	DeadlineMisses  uint64          `json:"deadline_misses"`
	AnalyzeMisses   uint64          `json:"analyze_misses"`
	CommitMisses    uint64          `json:"commit_misses"`
	Discontinuities uint64          `json:"discontinuities"`
	QueueHighWater  uint64          `json:"queue_high_water"`
	Processing      LatencySummary  `json:"processing"`
	EndToEnd        LatencySummary  `json:"end_to_end"`
	PoolOccupied    uint64          `json:"pool_occupied"`
	PoolPeak        uint64          `json:"pool_peak"`
	PoolAdmits      uint64          `json:"pool_admits"`
	PoolHits        uint64          `json:"pool_hits"`
	PoolEvicts      uint64          `json:"pool_evicts"`
	PoolSkipped     uint64          `json:"pool_skipped"`
	PoolUpdates     uint64          `json:"pool_updates"`
}

// ProfileReport summarizes one complete matched run under a wire profile (0, 1, 4, or 5).
type ProfileReport struct {
	Profile            uint8                        `json:"profile"`
	Name               string                       `json:"name"`
	DisableMask        channels.Features            `json:"disable_mask"`
	Windows            uint64                       `json:"windows"`
	DirectWindows      uint64                       `json:"direct_windows"`
	PhraseWindows      uint64                       `json:"phrase_windows"`
	Packets            uint64                       `json:"packets"`
	Seals              uint64                       `json:"seals"`
	SignedBytes        uint64                       `json:"signed_bytes"`
	FixedBaselineBytes uint64                       `json:"fixed_baseline_bytes"`
	CompressionRatio   float64                      `json:"compression_ratio"`
	ByteSavingsPct     float64                      `json:"byte_savings_pct"`
	PoolMemoryBytes    int64                        `json:"pool_memory_bytes"`
	TotalAdmits        uint64                       `json:"total_admits"`
	TotalHits          uint64                       `json:"total_hits"`
	TotalEvicts        uint64                       `json:"total_evicts"`
	TotalSkipped       uint64                       `json:"total_skipped"`
	Processing         LatencySummary               `json:"processing"`
	EndToEnd           LatencySummary               `json:"end_to_end"`
	AudioFallbackRate  float64                      `json:"audio_fallback_rate"`
	VideoFallbackRate  float64                      `json:"video_fallback_rate"`
	ExactIDMatches     uint64                       `json:"exact_id_matches"`
	MissingCount       uint64                       `json:"missing_count"`
	DuplicateCount     uint64                       `json:"duplicate_count"`
	TagMatched         bool                         `json:"tag_matched"`
	LedgerActiveAfter  uint64                       `json:"ledger_active_after"`
	ByDomain           [channels.Count]DomainReport `json:"by_domain"`
}

// AudioQualitySummary records verified Channel 3/4 restoration and latency metrics.
type AudioQualitySummary struct {
	ClippedDetected           int     `json:"clipped_detected"`
	ClippedRepaired           int     `json:"clipped_repaired"`
	ClippingRecall            float64 `json:"clipping_recall"`
	UnaffectedEditedFrac      float64 `json:"unaffected_edited_frac"`
	SqErrorReductionDB        float64 `json:"sq_error_reduction_db"`
	NoiseFloorBeforeDB        float64 `json:"noise_floor_before_db"`
	NoiseFloorAfterDB         float64 `json:"noise_floor_after_db"`
	TruePeakBeforeDB          float64 `json:"true_peak_before_db"`
	TruePeakAfterDB           float64 `json:"true_peak_after_db"`
	GainAppliedDB             float64 `json:"gain_applied_db"`
	CausalAddedDelayMS        float64 `json:"causal_added_delay_ms"`
	CenteredLookaheadMS       float64 `json:"centered_lookahead_ms"`
	LoudOpeningNoQuietRefSafe bool    `json:"loud_opening_no_quiet_ref_safe"`
	BypassBitExact            bool    `json:"bypass_bit_exact"`
}

// VideoQualitySummary records verified Channel 5/6/7 enhancement and quality metrics.
type VideoQualitySummary struct {
	Frames               int     `json:"frames"`
	PlainPSNR            float64 `json:"plain_psnr_db"`
	PlainSSIM            float64 `json:"plain_ssim"`
	LegacyPSNR           float64 `json:"legacy_psnr_db"`
	LegacySSIM           float64 `json:"legacy_ssim"`
	LegacyMeanLumaBias   float64 `json:"legacy_mean_luma_bias"`
	LegacyFlicker        float64 `json:"legacy_flicker"`
	CandidatePSNR        float64 `json:"candidate_psnr_db"`
	CandidateSSIM        float64 `json:"candidate_ssim"`
	CandidateLumaBias    float64 `json:"candidate_mean_luma_bias"`
	CandidateFlicker     float64 `json:"candidate_flicker"`
	ChromaBitExact       bool    `json:"chroma_bit_exact"`
	CandidateBeatsLegacy bool    `json:"candidate_beats_legacy"`
}

// EvidenceReport aggregates all reproducible measurements required by
// base/channels/SWARM.md and TEMP-SWARM-PROMPT.md (strictly counts-only; zero
// private traffic, weights, recordings, or bare temporary IDs).
type EvidenceReport struct {
	WordProfile      string              `json:"word_profile"`
	TokenizerSHA256  string              `json:"tokenizer_sha256"`
	LessonSHA256     string              `json:"lesson_sha256"`
	Profiles         []ProfileReport     `json:"profiles"`
	AudioQuality     AudioQualitySummary `json:"audio_quality"`
	VideoQuality     VideoQualitySummary `json:"video_quality"`
	TrainingRoom     string              `json:"training_room"`
	TrainingPin      string              `json:"training_pin"`
	TrainingCounts   memoria.Counts      `json:"training_counts"`
	TrainingVerified bool                `json:"training_verified"`
}

// JSON marshals EvidenceReport as indented deterministic JSON.
func (r EvidenceReport) JSON() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

// Summary renders a concise human-readable summary table for test logs and reports.
func (r EvidenceReport) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "EvidenceReport word=%s tokenizer=%s.. lesson=%s..\n",
		r.WordProfile, shortHex(r.TokenizerSHA256), shortHex(r.LessonSHA256))
	for _, p := range r.Profiles {
		fmt.Fprintf(&b, "  Profile %d (%-12s): windows=%d pkts=%d seals=%d signed=%dB ratio=%.3f savings=%+.2f%% mem=%dB proc_p50/p95/p99/max=%.2f/%.2f/%.2f/%.2fms e2e_p50/p95/p99/max=%.2f/%.2f/%.2f/%.2fms admits=%d hits=%d evicts=%d exact=%d missing=%d dup=%d tag=%v\n",
			p.Profile, p.Name, p.Windows, p.Packets, p.Seals, p.SignedBytes,
			p.CompressionRatio, p.ByteSavingsPct, p.PoolMemoryBytes,
			p.Processing.P50MS, p.Processing.P95MS, p.Processing.P99MS, p.Processing.MaxMS,
			p.EndToEnd.P50MS, p.EndToEnd.P95MS, p.EndToEnd.P99MS, p.EndToEnd.MaxMS,
			p.TotalAdmits, p.TotalHits, p.TotalEvicts,
			p.ExactIDMatches, p.MissingCount, p.DuplicateCount, p.TagMatched)
	}
	fmt.Fprintf(&b, "  AudioQuality: clip_recall=%.2f%% sq_err_red=%.2fdB clean_edited=%.4f%% noise_floor=%.2f->%.2fdB true_peak=%.2f->%.2fdBTP causal_delay=%.2fms centered_lookahead=%.2fms bypass=%v\n",
		r.AudioQuality.ClippingRecall*100, r.AudioQuality.SqErrorReductionDB, r.AudioQuality.UnaffectedEditedFrac*100,
		r.AudioQuality.NoiseFloorBeforeDB, r.AudioQuality.NoiseFloorAfterDB,
		r.AudioQuality.TruePeakBeforeDB, r.AudioQuality.TruePeakAfterDB,
		r.AudioQuality.CausalAddedDelayMS, r.AudioQuality.CenteredLookaheadMS, r.AudioQuality.BypassBitExact)
	fmt.Fprintf(&b, "  VideoQuality: legacy(PSNR=%.2fdB SSIM=%.5f bias=%+.2f flicker=%.3f) vs candidate(PSNR=%.2fdB SSIM=%.5f bias=%+.3f flicker=%.3f) chroma_exact=%v beats_legacy=%v\n",
		r.VideoQuality.LegacyPSNR, r.VideoQuality.LegacySSIM, r.VideoQuality.LegacyMeanLumaBias, r.VideoQuality.LegacyFlicker,
		r.VideoQuality.CandidatePSNR, r.VideoQuality.CandidateSSIM, r.VideoQuality.CandidateLumaBias, r.VideoQuality.CandidateFlicker,
		r.VideoQuality.ChromaBitExact, r.VideoQuality.CandidateBeatsLegacy)
	fmt.Fprintf(&b, "  MemoriaTraining: room=%s pin=%s.. verified=%v\n",
		r.TrainingRoom, shortHex(r.TrainingPin), r.TrainingVerified)
	return b.String()
}

func shortHex(s string) string {
	if len(s) <= 12 {
		return s
	}
	return s[:12]
}

// TrainingCounterBatch packages strictly verified training-only binary counter
// observations destined for an isolated Memoria room. Held-out evaluation data
// is explicitly rejected.
type TrainingCounterBatch struct {
	Room      string
	IsHeldOut bool
	Events    []memoria.Event
}

// MemoriaExportResult reports the verified offline Memoria snapshot pin and counts.
type MemoriaExportResult struct {
	Room         string         `json:"room"`
	Pin          string         `json:"pin"`
	SnapshotPath string         `json:"snapshot_path"`
	Counts       memoria.Counts `json:"counts"`
	Writers      int            `json:"writers"`
	Verified     bool           `json:"verified"`
}

type memoriaSnapshot struct {
	Schema   string         `json:"schema"`
	Group    string         `json:"group"`
	Previous *string        `json:"previous"`
	Writers  int            `json:"writers"`
	Counts   memoria.Counts `json:"counts"`
	Registry string         `json:"registry"`
}

// ExportTrainingCounters validates that batch contains strictly training-only
// counts (zero held-out data, isolated room name), computes the canonical
// Memoria board snapshot pin via base/memoria.PinEvents, writes the counts-only
// JSON snapshot into poolDir/<room>/<pin>.json, and verifies it offline using
// base/memoria.ReadEvents.
func ExportTrainingCounters(poolDir string, batch TrainingCounterBatch) (MemoriaExportResult, error) {
	if batch.IsHeldOut {
		return MemoriaExportResult{}, ErrHeldOutLeak
	}
	room := strings.TrimSpace(batch.Room)
	if room == "" {
		room = DefaultTrainingRoom
	}
	lower := strings.ToLower(room)
	if strings.Contains(lower, "held") || strings.Contains(lower, "eval") || strings.Contains(lower, "test-set") || room == "living-pool-v1" {
		return MemoriaExportResult{}, fmt.Errorf("%w: room %q is reserved or non-training", ErrInvalidTrainingRoom, room)
	}
	if strings.TrimSpace(poolDir) == "" {
		return MemoriaExportResult{}, errors.New("verify: empty Memoria pool directory")
	}

	counts, err := memoria.Events(batch.Events)
	if err != nil {
		return MemoriaExportResult{}, err
	}
	pin, err := memoria.PinEvents(room, "", counts)
	if err != nil {
		return MemoriaExportResult{}, err
	}

	writers := len(batch.Events) / memoriaPerWriter
	ids := make([]string, writers)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s-%06d", memoriaBoardFormat, i)
	}
	regRaw, err := json.Marshal(ids)
	if err != nil {
		return MemoriaExportResult{}, err
	}
	regDigest := fmt.Sprintf("%x", sha256.Sum256(regRaw))
	snap := memoriaSnapshot{
		Schema:   memoriaBoardSchema,
		Group:    room,
		Previous: nil,
		Writers:  writers,
		Counts:   counts,
		Registry: regDigest,
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return MemoriaExportResult{}, err
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != pin {
		return MemoriaExportResult{}, fmt.Errorf("verify: snapshot digest %s != PinEvents %s", got, pin)
	}

	roomDir := filepath.Join(poolDir, room)
	if err := os.MkdirAll(roomDir, 0o700); err != nil {
		return MemoriaExportResult{}, err
	}
	snapPath := filepath.Join(roomDir, pin+".json")
	if err := os.WriteFile(snapPath, raw, 0o600); err != nil {
		return MemoriaExportResult{}, err
	}

	// Independent offline verification through base/memoria.ReadEvents.
	verifiedCounts, err := memoria.ReadEvents(poolDir, room, pin)
	if err != nil {
		return MemoriaExportResult{}, fmt.Errorf("verify: memoria offline read failed: %w", err)
	}
	if verifiedCounts != counts {
		return MemoriaExportResult{}, errors.New("verify: verified Memoria counts mismatch")
	}

	return MemoriaExportResult{
		Room:         room,
		Pin:          pin,
		SnapshotPath: snapPath,
		Counts:       verifiedCounts,
		Writers:      writers,
		Verified:     true,
	}, nil
}

// BuildTrainingCounterEvents constructs strictly counts-only binary training
// observations comparing adaptive living Profile 4 against direct Profile 1 on
// a dedicated training corpus (12-event aligned packets, zero held-out data).
func BuildTrainingCounterEvents(profile1Bytes, profile4Bytes [3][]int) ([]memoria.Event, error) {
	var events []memoria.Event
	for x := range 3 {
		p1 := profile1Bytes[x]
		p4 := profile4Bytes[x]
		if len(p1) == 0 || len(p1) != len(p4) || len(p1)%memoriaPerWriter != 0 {
			return nil, fmt.Errorf("verify: training source %d needs positive multiple of %d samples (got %d vs %d)", x, memoriaPerWriter, len(p1), len(p4))
		}
		blocks := len(p1) / memoriaPerWriter
		for i := range p1 {
			y := min(2, i/max(1, (blocks*memoriaPerWriter+2)/3))
			bit := 0
			if p4[i] < p1[i] {
				bit = 1
			}
			events = append(events, memoria.Event{X: x, Y: y, Bit: bit})
		}
	}
	return events, nil
}

// ProfileDisableMask returns the canonical deny-only channels.Features mask
// that selects wire profile 0, 1, 4, or 5.
func ProfileDisableMask(profile uint8) (channels.Features, error) {
	switch profile {
	case codec.ProfileFixed:
		return channels.Features{Packing: true}, nil
	case codec.ProfilePacked:
		return channels.Features{Living: true}, nil
	case codec.ProfileEqualGated:
		return channels.Features{Shared: true}, nil
	case codec.ProfileSharedGated:
		return channels.Features{}, nil
	default:
		return channels.Features{}, fmt.Errorf("%w: unsupported comparison profile %d", codec.ErrInvalidProfile, profile)
	}
}
