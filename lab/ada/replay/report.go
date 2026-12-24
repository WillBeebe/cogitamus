package replay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Int64Ptr returns a pointer to v, for populating nullable monotonic timestamp
// or optional metric fields.
func Int64Ptr(v int64) *int64 {
	return &v
}

// Float64Ptr returns a pointer to v, for populating nullable latency fields.
func Float64Ptr(v float64) *float64 {
	return &v
}

// SameClockDeltaMS computes (endNS - startNS) in milliseconds on the same host
// monotonic clock. Returns (0, false) if either timestamp is nil (unavailable)
// or <= 0. Never pass timestamps from two different hosts.
func SameClockDeltaMS(startNS, endNS *int64) (float64, bool) {
	if startNS == nil || endNS == nil || *startNS <= 0 || *endNS <= 0 {
		return 0, false
	}
	return float64(*endNS-*startNS) / float64(time.Millisecond), true
}

// ClientClockNS holds local monotonic timestamps captured on the client/browser
// host. Every field is a pointer so unavailable timestamps serialize as JSON
// null and are never mapped to zero.
type ClientClockNS struct {
	TapNS                *int64 `json:"tap_ns"`
	UsableFrameNS        *int64 `json:"usable_frame_ns"`
	SpeculativeTriggerNS *int64 `json:"speculative_trigger_ns"`
	ResumeNS             *int64 `json:"resume_ns"`
	RevokeNS             *int64 `json:"revoke_ns"`
	FinalSendNS          *int64 `json:"final_send_ns"`
	AnnotatedSpeechEndNS *int64 `json:"annotated_speech_end_ns"`
	DetectorLastVoiceNS  *int64 `json:"detector_last_voice_ns"`
	DetectorEndpointNS   *int64 `json:"detector_endpoint_ns"`
	FirstHeardNS         *int64 `json:"first_heard_ns"`
	FirstTextNS          *int64 `json:"first_text_ns"`
	FirstClauseNS        *int64 `json:"first_clause_ns"`
	AudioReceiptNS       *int64 `json:"audio_receipt_ns"`
	ScheduledStartNS     *int64 `json:"scheduled_start_ns"`
	DetectedWebAudioNS   *int64 `json:"detected_web_audio_ns"`
	PlaybackEndNS        *int64 `json:"playback_end_ns"`
	AckNS                *int64 `json:"ack_ns"`
}

// ServerClockNS holds local monotonic timestamps captured on the inference host
// (Elora). Kept strictly separate from ClientClockNS so unsynchronized host
// clocks are never subtracted. Unavailable timestamps serialize as JSON null.
type ServerClockNS struct {
	ArrivalNS      *int64 `json:"arrival_ns"`
	QueueEnterNS   *int64 `json:"queue_enter_ns"`
	ASRStartNS     *int64 `json:"asr_start_ns"`
	ASREndNS       *int64 `json:"asr_end_ns"`
	FirstQwenNS    *int64 `json:"first_qwen_ns"`
	PromotionNS    *int64 `json:"promotion_ns"`
	CancellationNS *int64 `json:"cancellation_ns"`
	SlotReleaseNS  *int64 `json:"slot_release_ns"`
}

// TrialRow is the strict redacted JSONL record written per trial (matching
// SWARM.md "Minimum evidence per trial"). Raw transcripts, private URLs,
// private IPs, credentials, and machine-specific home paths are forbidden.
type TrialRow struct {
	RunID           string `json:"run_id"`
	ExperimentID    string `json:"experiment_id"`
	ClipID          string `json:"clip_id"`
	SourceCluster   string `json:"source_cluster"`
	TrialID         string `json:"trial_id"`
	Arm             string `json:"arm"`
	Order           int    `json:"order"`
	PairOrder       string `json:"pair_order,omitempty"`
	Category        string `json:"category,omitempty"`
	InputProvenance string `json:"input_provenance"`
	BackendMode     string `json:"backend_mode"`
	ClockMode       string `json:"clock_mode"`
	CodeRevision    string `json:"code_revision"`
	ModelID         string `json:"model_id"`
	VoiceHash       string `json:"voice_hash"`

	ClientClockNS ClientClockNS `json:"client_clock_ns"`
	ServerClockNS ServerClockNS `json:"server_clock_ns"`

	EventSequence    []string `json:"event_sequence"`
	Revision         int      `json:"revision"`
	FinalDisposition string   `json:"final_disposition"`
	QueueWaitMS      float64  `json:"queue_wait_ms"`
	InputBytes       int64    `json:"input_bytes"`
	ASRBusyMS        float64  `json:"asr_busy_ms"`
	LLMBusyMS        float64  `json:"llm_busy_ms"`
	DiscardedASRMS   float64  `json:"discarded_asr_ms"`
	DiscardedLLMMS   float64  `json:"discarded_llm_ms"`
	SlotBlockingMS   float64  `json:"slot_blocking_ms"`
	PeakMemoryBytes  int64    `json:"peak_memory_bytes"`
	GapCount         int      `json:"gap_count"`
	CutoffCount      int      `json:"cutoff_count"`
	DriftFlagged     bool     `json:"drift_flagged"`
	MaxDriftMS       float64  `json:"max_drift_ms,omitempty"`
	CorrectnessLabel string   `json:"correctness_label"`
	LatencyMS        *float64 `json:"latency_ms"`
	SafetyViolation  string   `json:"safety_violation"`

	// Optional speculation & token telemetry fields.
	PreviewAttempted    bool    `json:"preview_attempted,omitempty"`
	PreviewHit          bool    `json:"preview_hit,omitempty"`
	PreviewRevoked      bool    `json:"preview_revoked,omitempty"`
	NoProgressPromotion bool    `json:"no_progress_promotion,omitempty"`
	UsefulQwenLeadMS    float64 `json:"useful_qwen_lead_ms,omitempty"`
	MeasuredTokens      *int64  `json:"measured_tokens,omitempty"`
}

// IsValidOutcome reports whether this trial completed cleanly with a valid
// measured latency and no safety violation.
func (r TrialRow) IsValidOutcome() bool {
	if r.LatencyMS == nil || *r.LatencyMS < 0 {
		return false
	}
	if r.SafetyViolation != "" {
		return false
	}
	switch r.FinalDisposition {
	case "completed", "promoted", "fresh_final":
		// valid final dispositions
	default:
		return false
	}
	switch r.CorrectnessLabel {
	case "failed", "timeout", "false_final", "stale_answer", "missed_fact", "error":
		return false
	}
	return true
}

var (
	rePrivateURL      = regexp.MustCompile(`(?i)\b(?:https?|wss?|ssh)://`)
	rePrivateIPPrefix = regexp.MustCompile(`(?:^|[^0-9.])(?:100\.|192\.168\.|10\.|127\.|172\.(?:1[6-9]|2[0-9]|3[0-1])\.)[0-9]+`)
	rePrivateIPv4     = regexp.MustCompile(`(?:^|[^0-9.])(?:192\.168\.[0-9]{1,3}(?:\.[0-9]{1,3})?|(?:100|10|127)\.[0-9]{1,3}\.[0-9]{1,3}(?:\.[0-9]{1,3})?|172\.(?:1[6-9]|2[0-9]|3[0-1])\.[0-9]{1,3}\.[0-9]{1,3})(?:$|[^0-9.])`)
	reLocalDomain     = regexp.MustCompile(`(?i)[a-z0-9_-]+\.local(?:$|[/:?\s])|(?i)\.local(?:$|[/:?\s])`)
	reTailnetDomain   = regexp.MustCompile(`(?i)[a-z0-9_-]+\.ts\.net(?:$|[/:?\s])`)
	reHomePath        = regexp.MustCompile(`(?i)(?:/home/|/users/|c:\\users\\)`)
	reTranscriptCue   = regexp.MustCompile(`(?i)\b(?:transcript|utterance|user said|assistant said)\s*[:=]`)
	reSecretMaterial  = regexp.MustCompile(`(?i)(?:-----BEGIN [A-Z ]*PRIVATE KEY-----|bearer\s+[a-z0-9._-]{8,}|ghp_[a-z0-9]{10,}|sk-[a-z0-9]{10,})`)
	reOpaqueSlug      = regexp.MustCompile(`^[A-Za-z0-9._:@/+=-]+$`)
)

// ValidateRedacted verifies that a TrialRow contains only opaque identifiers
// and redacted telemetry: no private URLs, private IP addresses, .local hosts,
// home paths, secret material, raw transcript leakage, or missing timestamps
// mapped to zero.
func ValidateRedacted(row TrialRow) error {
	// Required opaque identifiers.
	required := []struct {
		name string
		val  string
	}{
		{"run_id", row.RunID},
		{"experiment_id", row.ExperimentID},
		{"clip_id", row.ClipID},
		{"source_cluster", row.SourceCluster},
		{"trial_id", row.TrialID},
		{"arm", row.Arm},
		{"input_provenance", row.InputProvenance},
		{"backend_mode", row.BackendMode},
		{"clock_mode", row.ClockMode},
		{"code_revision", row.CodeRevision},
	}
	for _, f := range required {
		if strings.TrimSpace(f.val) == "" {
			return fmt.Errorf("redaction validation: missing required field %s", f.name)
		}
	}

	if row.ClockMode != ClockModeVirtual && row.ClockMode != ClockModePacedRealtime {
		return fmt.Errorf("redaction validation: invalid clock_mode %q (want %q or %q)", row.ClockMode, ClockModeVirtual, ClockModePacedRealtime)
	}

	// Strictly opaque single-token fields (must not contain prose or spaces).
	opaqueFields := []struct {
		name string
		val  string
	}{
		{"run_id", row.RunID},
		{"experiment_id", row.ExperimentID},
		{"clip_id", row.ClipID},
		{"source_cluster", row.SourceCluster},
		{"trial_id", row.TrialID},
		{"arm", row.Arm},
		{"pair_order", row.PairOrder},
		{"category", row.Category},
		{"input_provenance", row.InputProvenance},
		{"backend_mode", row.BackendMode},
		{"clock_mode", row.ClockMode},
		{"code_revision", row.CodeRevision},
		{"voice_hash", row.VoiceHash},
		{"final_disposition", row.FinalDisposition},
		{"correctness_label", row.CorrectnessLabel},
		{"safety_violation", row.SafetyViolation},
	}
	for _, f := range opaqueFields {
		if f.val == "" {
			continue
		}
		if err := validateNoSensitiveLeak(f.name, f.val); err != nil {
			return err
		}
		if err := validateOpaqueIdentifier(f.name, f.val); err != nil {
			return err
		}
	}

	// ModelID may contain benign version separators (e.g. "qwen3-1.7b" or "Qwen3 1.7B")
	// but must never leak URLs, paths, or multi-word transcript prose.
	if row.ModelID != "" {
		if err := validateNoSensitiveLeak("model_id", row.ModelID); err != nil {
			return err
		}
		if err := validateNoTranscriptProse("model_id", row.ModelID, 3); err != nil {
			return err
		}
	}

	// Validate event sequence labels as opaque event tokens.
	for i, ev := range row.EventSequence {
		field := fmt.Sprintf("event_sequence[%d]", i)
		if err := validateNoSensitiveLeak(field, ev); err != nil {
			return err
		}
		if err := validateOpaqueIdentifier(field, ev); err != nil {
			return err
		}
	}

	// Validate nullable timestamps: never map missing timestamps to zero.
	if err := validateClientTimestamps(row.ClientClockNS); err != nil {
		return err
	}
	if err := validateServerTimestamps(row.ServerClockNS); err != nil {
		return err
	}

	// Latency, if present, must be non-negative.
	if row.LatencyMS != nil && *row.LatencyMS < 0 {
		return fmt.Errorf("redaction validation: negative latency_ms %.3f", *row.LatencyMS)
	}

	return nil
}

func validateNoSensitiveLeak(field, s string) error {
	return validateSensitivePatterns(field, s, true)
}

func validateSensitivePatterns(field, s string, strictIPPrefix bool) error {
	if rePrivateURL.MatchString(s) {
		return fmt.Errorf("redaction validation: field %s contains disallowed URL scheme", field)
	}
	if strictIPPrefix {
		if rePrivateIPPrefix.MatchString(s) {
			return fmt.Errorf("redaction validation: field %s contains disallowed private/loopback IP", field)
		}
	} else if rePrivateIPv4.MatchString(s) {
		return fmt.Errorf("redaction validation: field %s contains disallowed private/loopback IP", field)
	}
	if reLocalDomain.MatchString(s) || reTailnetDomain.MatchString(s) {
		return fmt.Errorf("redaction validation: field %s contains disallowed private host domain", field)
	}
	if reHomePath.MatchString(s) {
		return fmt.Errorf("redaction validation: field %s contains disallowed machine home path", field)
	}
	if reSecretMaterial.MatchString(s) {
		return fmt.Errorf("redaction validation: field %s contains disallowed credential/secret material", field)
	}
	if reTranscriptCue.MatchString(s) {
		return fmt.Errorf("redaction validation: field %s contains raw transcript marker", field)
	}
	return nil
}

func validateOpaqueIdentifier(field, s string) error {
	if len(s) > 128 {
		return fmt.Errorf("redaction validation: field %s exceeds opaque length limit (%d > 128)", field, len(s))
	}
	if strings.ContainsAny(s, " \t\r\n\"'?!“”‘’") {
		return fmt.Errorf("redaction validation: field %s contains whitespace or prose punctuation (possible transcript leak)", field)
	}
	if !reOpaqueSlug.MatchString(s) {
		return fmt.Errorf("redaction validation: field %s contains non-opaque characters", field)
	}
	return nil
}

func validateNoTranscriptProse(field, s string, maxWords int) error {
	if len(s) > 128 {
		return fmt.Errorf("redaction validation: field %s exceeds length limit (%d > 128)", field, len(s))
	}
	if strings.ContainsAny(s, "\r\n\"'?!“”‘’") {
		return fmt.Errorf("redaction validation: field %s contains prose punctuation (possible transcript leak)", field)
	}
	if len(strings.Fields(s)) > maxWords {
		return fmt.Errorf("redaction validation: field %s has too many words (possible transcript leak)", field)
	}
	return nil
}

func validateClientTimestamps(c ClientClockNS) error {
	fields := []struct {
		name string
		ts   *int64
	}{
		{"client_clock_ns.tap_ns", c.TapNS},
		{"client_clock_ns.usable_frame_ns", c.UsableFrameNS},
		{"client_clock_ns.speculative_trigger_ns", c.SpeculativeTriggerNS},
		{"client_clock_ns.resume_ns", c.ResumeNS},
		{"client_clock_ns.revoke_ns", c.RevokeNS},
		{"client_clock_ns.final_send_ns", c.FinalSendNS},
		{"client_clock_ns.annotated_speech_end_ns", c.AnnotatedSpeechEndNS},
		{"client_clock_ns.detector_last_voice_ns", c.DetectorLastVoiceNS},
		{"client_clock_ns.detector_endpoint_ns", c.DetectorEndpointNS},
		{"client_clock_ns.first_heard_ns", c.FirstHeardNS},
		{"client_clock_ns.first_text_ns", c.FirstTextNS},
		{"client_clock_ns.first_clause_ns", c.FirstClauseNS},
		{"client_clock_ns.audio_receipt_ns", c.AudioReceiptNS},
		{"client_clock_ns.scheduled_start_ns", c.ScheduledStartNS},
		{"client_clock_ns.detected_web_audio_ns", c.DetectedWebAudioNS},
		{"client_clock_ns.playback_end_ns", c.PlaybackEndNS},
		{"client_clock_ns.ack_ns", c.AckNS},
	}
	for _, f := range fields {
		if f.ts != nil && *f.ts <= 0 {
			return fmt.Errorf("redaction validation: timestamp %s is %d (must be nil when unavailable, never 0)", f.name, *f.ts)
		}
	}
	return nil
}

func validateServerTimestamps(s ServerClockNS) error {
	fields := []struct {
		name string
		ts   *int64
	}{
		{"server_clock_ns.arrival_ns", s.ArrivalNS},
		{"server_clock_ns.queue_enter_ns", s.QueueEnterNS},
		{"server_clock_ns.asr_start_ns", s.ASRStartNS},
		{"server_clock_ns.asr_end_ns", s.ASREndNS},
		{"server_clock_ns.first_qwen_ns", s.FirstQwenNS},
		{"server_clock_ns.promotion_ns", s.PromotionNS},
		{"server_clock_ns.cancellation_ns", s.CancellationNS},
		{"server_clock_ns.slot_release_ns", s.SlotReleaseNS},
	}
	for _, f := range fields {
		if f.ts != nil && *f.ts <= 0 {
			return fmt.Errorf("redaction validation: timestamp %s is %d (must be nil when unavailable, never 0)", f.name, *f.ts)
		}
	}
	return nil
}

// ValidateRedactedText checks free-form text artifacts (manifest, summary,
// report.md) for disallowed private URLs, private IPs, home paths, and secrets.
func ValidateRedactedText(label, text string) error {
	return validateSensitivePatterns(label, text, false)
}

// ArtifactManifest is persisted as manifest.json inside results/<ID>/<run-id>/.
type ArtifactManifest struct {
	SchemaVersion   string          `json:"schema_version"`
	ExperimentID    string          `json:"experiment_id"`
	RunID           string          `json:"run_id"`
	CodeRevision    string          `json:"code_revision"`
	ModelID         string          `json:"model_id"`
	VoiceHash       string          `json:"voice_hash"`
	Seed            int64           `json:"seed"`
	InputProvenance string          `json:"input_provenance"`
	BackendMode     string          `json:"backend_mode"`
	ClockMode       string          `json:"clock_mode"`
	Condition       string          `json:"condition,omitempty"`
	Arms            []string        `json:"arms"`
	CreatedAtUTC    string          `json:"created_at_utc,omitempty"`
	FrozenManifest  json.RawMessage `json:"frozen_manifest,omitempty"`
}

// ArtifactSchemaVersion is the current schema version for experiment artifacts.
const ArtifactSchemaVersion = "ada-experiment-artifact/v1"

// ExperimentSummary is persisted as summary.json inside results/<ID>/<run-id>/.
type ExperimentSummary struct {
	SchemaVersion       string                     `json:"schema_version"`
	ExperimentID        string                     `json:"experiment_id"`
	RunID               string                     `json:"run_id"`
	Decision            string                     `json:"decision"`
	ControlArm          string                     `json:"control_arm"`
	ChosenArm           string                     `json:"chosen_arm,omitempty"`
	ChosenReason        string                     `json:"chosen_reason,omitempty"`
	Arms                map[string]ArmSummary      `json:"arms"`
	Bootstrap           *BootstrapResult           `json:"bootstrap,omitempty"`
	CategoryBootstraps  map[string]BootstrapResult `json:"category_bootstraps,omitempty"`
	Safety              SafetyCounts               `json:"safety"`
	Gate                *GateDecision              `json:"gate,omitempty"`
	CandidateSelection  *CandidateSelection        `json:"candidate_selection,omitempty"`
	FailureTraceIDs     []string                   `json:"failure_trace_ids,omitempty"`
	Errors              []string                   `json:"errors,omitempty"`
	PendingChecks       []string                   `json:"pending_checks,omitempty"`
	RemainingUnknowns   []string                   `json:"remaining_unknowns,omitempty"`
	NextEligibleIDs     []string                   `json:"next_eligible_ids,omitempty"`
	ReproductionCommand string                     `json:"reproduction_command,omitempty"`
	RollbackCommand     string                     `json:"rollback_command,omitempty"`
}

// ExperimentArtifact bundles all four standard files saved under
// results/<ID>/<run-id>/: manifest.json, rows.jsonl, summary.json, and report.md.
type ExperimentArtifact struct {
	Manifest       ArtifactManifest  `json:"manifest"`
	Rows           []TrialRow        `json:"rows"`
	Summary        ExperimentSummary `json:"summary"`
	ReportMarkdown string            `json:"report_markdown"`
}

// RenderReportMarkdown builds a crisp, redacted human-readable Markdown report
// covering code/model versions, attempted counts, paired values, resource cost,
// errors, remaining unknowns, decision, next eligible IDs, and exact
// reproduction and rollback commands.
func RenderReportMarkdown(art ExperimentArtifact) string {
	var b strings.Builder

	expID := art.Manifest.ExperimentID
	if expID == "" {
		expID = art.Summary.ExperimentID
	}
	runID := art.Manifest.RunID
	if runID == "" {
		runID = art.Summary.RunID
	}

	fmt.Fprintf(&b, "# Experiment Report: %s (%s)\n\n", expID, runID)
	fmt.Fprintf(&b, "- **Decision:** `%s`\n", fallbackStr(art.Summary.Decision, DecisionInconclusive))
	if art.Summary.ChosenArm != "" {
		fmt.Fprintf(&b, "- **Chosen arm:** `%s` — %s\n", art.Summary.ChosenArm, art.Summary.ChosenReason)
	} else if art.Summary.ChosenReason != "" {
		fmt.Fprintf(&b, "- **Selection note:** %s\n", art.Summary.ChosenReason)
	}
	fmt.Fprintf(&b, "- **Code revision:** `%s`\n", fallbackStr(art.Manifest.CodeRevision, "unavailable"))
	fmt.Fprintf(&b, "- **Model ID:** `%s`\n", fallbackStr(art.Manifest.ModelID, "unavailable"))
	fmt.Fprintf(&b, "- **Voice hash:** `%s`\n", fallbackStr(art.Manifest.VoiceHash, "unavailable"))
	fmt.Fprintf(&b, "- **Seed:** `%d`\n", art.Manifest.Seed)
	fmt.Fprintf(&b, "- **Input provenance:** `%s`\n", fallbackStr(art.Manifest.InputProvenance, "unavailable"))
	fmt.Fprintf(&b, "- **Backend mode:** `%s`\n", fallbackStr(art.Manifest.BackendMode, "unavailable"))
	fmt.Fprintf(&b, "- **Clock mode:** `%s`\n\n", fallbackStr(art.Manifest.ClockMode, "unavailable"))

	// Per-arm metrics table.
	if len(art.Summary.Arms) > 0 {
		b.WriteString("## Arm Summary\n\n")
		b.WriteString("| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")

		armNames := make([]string, 0, len(art.Summary.Arms))
		for name := range art.Summary.Arms {
			armNames = append(armNames, name)
		}
		slices.Sort(armNames)
		for _, name := range armNames {
			a := art.Summary.Arms[name]
			fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %.1f | %.1f | %.1f | %.1f | %.1f | %.2fx | %.1f%% | %.1f%% | %d | %d |\n",
				a.Arm, a.AttemptedCount, a.ValidCount, a.FailureCount, a.TimeoutCount,
				a.P50MS, a.ExploratoryP95MS, a.MeanMS, a.MaxMS,
				a.MedianCombinedBusyMS, a.CombinedBusyRatioVsS0,
				a.PreviewHitRate*100, a.RevokedFraction*100,
				a.AudibleGaps, a.CutoffCount,
			)
		}
		b.WriteString("\n_*p95 is exploratory on small N._\n\n")

		b.WriteString("## Resource & Workload Proxy Cost\n\n")
		b.WriteString("| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, name := range armNames {
			a := art.Summary.Arms[name]
			fmt.Fprintf(&b, "| %s | %.1f | %.1f | %.1f | %.1f | %.1f | %d | %d | %.1f | %d |\n",
				a.Arm, a.MeanCombinedBusyMS, a.MaxCombinedBusyMS,
				a.DiscardedASRMS, a.DiscardedQwenMS, a.UsefulQwenLeadMS,
				a.NoProgressPromotions, a.InputBytes, a.SlotBlockingMS, a.PeakRAMBytes,
			)
		}
		b.WriteString("\n")
	}

	// Paired bootstrap comparison.
	if boot := art.Summary.Bootstrap; boot != nil {
		b.WriteString("## Paired Comparison (S0 minus Treatment)\n\n")
		fmt.Fprintf(&b, "- **Pairs / Clusters:** %d pairs across %d source clusters (%d bootstrap draws, seed `%d`)\n",
			boot.PairCount, boot.ClusterCount, boot.Draws, boot.Seed)
		fmt.Fprintf(&b, "- **Primary (failure penalty %.0f ms):** median `%.1f ms`, 95%% CI `[%.1f, %.1f] ms`, mean `%.1f ms`, min `%.1f ms`, max `%.1f ms`, interval > 0: `%t`\n",
			boot.FailurePenaltyMS, boot.MedianGainMS, boot.Low95, boot.High95, boot.MeanGainMS, boot.MinGainMS, boot.MaxGainMS, boot.IntervalAboveZero)
		fmt.Fprintf(&b, "- **Valid-pairs-only sensitivity:** %d pairs (%d clusters), median `%.1f ms`, 95%% CI `[%.1f, %.1f] ms`, interval > 0: `%t`\n\n",
			boot.ValidPairsOnly.PairCount, boot.ValidPairsOnly.ClusterCount, boot.ValidPairsOnly.MedianGainMS,
			boot.ValidPairsOnly.Low95, boot.ValidPairsOnly.High95, boot.ValidPairsOnly.IntervalAboveZero)
	}

	// Gate evaluation.
	if g := art.Summary.Gate; g != nil {
		b.WriteString("## Gate Evaluation\n\n")
		fmt.Fprintf(&b, "- **Passed:** `%t` (`%s`)\n", g.Passed, g.Decision)
		fmt.Fprintf(&b, "- **Checks:** safety=`%t`, reliability=`%t`, speed=`%t`, tail=`%t`, workload=`%t`\n",
			g.SafetyPassed, g.ReliabilityPassed, g.SpeedPassed, g.TailPassed, g.WorkloadPassed)
		if g.StopAndRollbackRequired {
			b.WriteString("- **Action:** STOP AND ROLLBACK REQUIRED (safety invariant violated)\n")
		}
		for _, r := range g.Reasons {
			fmt.Fprintf(&b, "- %s\n", r)
		}
		b.WriteString("\n")
	}

	// Errors & failure trace IDs.
	if len(art.Summary.FailureTraceIDs) > 0 || len(art.Summary.Errors) > 0 {
		b.WriteString("## Errors & Failure Trace IDs\n\n")
		if len(art.Summary.FailureTraceIDs) > 0 {
			fmt.Fprintf(&b, "- **Failure trace IDs:** %s\n", strings.Join(art.Summary.FailureTraceIDs, ", "))
		}
		for _, e := range art.Summary.Errors {
			fmt.Fprintf(&b, "- %s\n", e)
		}
		b.WriteString("\n")
	}

	// Pending checks & remaining unknowns.
	if len(art.Summary.PendingChecks) > 0 || len(art.Summary.RemainingUnknowns) > 0 {
		b.WriteString("## Pending Checks & Remaining Unknowns\n\n")
		for _, p := range art.Summary.PendingChecks {
			fmt.Fprintf(&b, "- Pending: %s\n", p)
		}
		for _, u := range art.Summary.RemainingUnknowns {
			fmt.Fprintf(&b, "- Unknown: %s\n", u)
		}
		b.WriteString("\n")
	}

	// Next eligible IDs.
	b.WriteString("## Next Eligible IDs\n\n")
	if len(art.Summary.NextEligibleIDs) == 0 {
		b.WriteString("- None\n\n")
	} else {
		fmt.Fprintf(&b, "- %s\n\n", strings.Join(art.Summary.NextEligibleIDs, ", "))
	}

	// Reproduction & rollback commands.
	b.WriteString("## Reproduction & Rollback\n\n")
	fmt.Fprintf(&b, "### Reproduce\n\n```sh\n%s\n```\n\n", fallbackStr(art.Summary.ReproductionCommand, "# unavailable"))
	fmt.Fprintf(&b, "### Rollback\n\n```sh\n%s\n```\n", fallbackStr(art.Summary.RollbackCommand, "# disable speculation flag and fall back to S0"))

	return b.String()
}

func fallbackStr(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// WriteArtifactDir validates redaction on all rows and text fields, then writes
// manifest.json, rows.jsonl, summary.json, and report.md into dir.
func WriteArtifactDir(dir string, art ExperimentArtifact) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("artifact directory must not be empty")
	}

	if art.Manifest.SchemaVersion == "" {
		art.Manifest.SchemaVersion = ArtifactSchemaVersion
	}
	if art.Summary.SchemaVersion == "" {
		art.Summary.SchemaVersion = ArtifactSchemaVersion
	}

	// Validate every trial row before writing anything to disk.
	var rowsBuf bytes.Buffer
	for i, row := range art.Rows {
		if err := ValidateRedacted(row); err != nil {
			return fmt.Errorf("row[%d] (%s): %w", i, row.TrialID, err)
		}
		line, err := json.Marshal(row)
		if err != nil {
			return fmt.Errorf("marshal row[%d]: %w", i, err)
		}
		rowsBuf.Write(line)
		rowsBuf.WriteByte('\n')
	}

	manifestBytes, err := json.MarshalIndent(art.Manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest.json: %w", err)
	}
	manifestBytes = append(manifestBytes, '\n')
	if err := ValidateRedactedText("manifest.json", string(manifestBytes)); err != nil {
		return err
	}

	summaryBytes, err := json.MarshalIndent(art.Summary, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal summary.json: %w", err)
	}
	summaryBytes = append(summaryBytes, '\n')
	if err := ValidateRedactedText("summary.json", string(summaryBytes)); err != nil {
		return err
	}

	reportMD := art.ReportMarkdown
	if strings.TrimSpace(reportMD) == "" {
		reportMD = RenderReportMarkdown(art)
	}
	if err := ValidateRedactedText("report.md", reportMD); err != nil {
		return err
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create artifact dir: %w", err)
	}

	files := []struct {
		name string
		data []byte
	}{
		{"manifest.json", manifestBytes},
		{"rows.jsonl", rowsBuf.Bytes()},
		{"summary.json", summaryBytes},
		{"report.md", []byte(reportMD)},
	}
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		if err := os.WriteFile(path, f.data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", f.name, err)
		}
	}
	return nil
}

// ReadArtifactDir loads manifest.json, rows.jsonl, summary.json, and report.md
// from dir and validates all TrialRow records against redaction rules.
func ReadArtifactDir(dir string) (ExperimentArtifact, error) {
	var art ExperimentArtifact

	manifestRaw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return art, fmt.Errorf("read manifest.json: %w", err)
	}
	if err := json.Unmarshal(manifestRaw, &art.Manifest); err != nil {
		return art, fmt.Errorf("parse manifest.json: %w", err)
	}

	summaryRaw, err := os.ReadFile(filepath.Join(dir, "summary.json"))
	if err != nil {
		return art, fmt.Errorf("read summary.json: %w", err)
	}
	if err := json.Unmarshal(summaryRaw, &art.Summary); err != nil {
		return art, fmt.Errorf("parse summary.json: %w", err)
	}

	rowsRaw, err := os.ReadFile(filepath.Join(dir, "rows.jsonl"))
	if err != nil {
		return art, fmt.Errorf("read rows.jsonl: %w", err)
	}
	scanner := bufio.NewScanner(bytes.NewReader(rowsRaw))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var row TrialRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return art, fmt.Errorf("parse rows.jsonl line %d: %w", lineNum, err)
		}
		if err := ValidateRedacted(row); err != nil {
			return art, fmt.Errorf("rows.jsonl line %d: %w", lineNum, err)
		}
		art.Rows = append(art.Rows, row)
	}
	if err := scanner.Err(); err != nil {
		return art, fmt.Errorf("scan rows.jsonl: %w", err)
	}

	reportRaw, err := os.ReadFile(filepath.Join(dir, "report.md"))
	if err != nil {
		return art, fmt.Errorf("read report.md: %w", err)
	}
	art.ReportMarkdown = string(reportRaw)

	return art, nil
}
