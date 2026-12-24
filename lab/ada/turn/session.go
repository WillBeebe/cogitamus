package turn

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/f2"
)

const (
	// ProtocolVersion is disclosed by /health and checked on Ada 07 endpoints.
	ProtocolVersion = "ada07/v1"

	// DefaultPromptFingerprint identifies the frozen Ada 07 reply policy/settings.
	DefaultPromptFingerprint = "ada07-prompt-v1"

	// MaxSessionHistory preserves five acknowledged exchanges in RAM (matches Elora).
	MaxSessionHistory = f1.MaxAcknowledgedHistory

	// DefaultMaxConsecutiveDraftFailures degrades a session to S0 after repeated failures.
	DefaultMaxConsecutiveDraftFailures = 3
)

var (
	ErrDuplicateFinal      = errors.New("turn: duplicate final /ask for turn")
	ErrInvalidRequest      = errors.New("turn: invalid request")
	ErrUnsupportedModel    = errors.New("turn: model not allowed")
	ErrUnsupportedVersion  = errors.New("turn: unsupported protocol version")
	ErrAckRejected         = errors.New("turn: playback ack rejected")
	ErrPresentedRejected   = errors.New("turn: presentation event rejected")
	ErrDraftPresented      = errors.New("turn: draft cannot call /presented")
	ErrStaleEpoch          = errors.New("turn: stale conversation epoch")
	ErrTurnStopped         = errors.New("turn: turn stopped")
)

// NewUUID generates an unguessable RFC 4122 v4 UUID using crypto/rand.
func NewUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("turn.NewUUID: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// ValidateID checks that an opaque session or turn ID is non-empty, bounded,
// and free of control characters or whitespace.
func ValidateID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c <= 0x20 || c >= 0x7f || c == '/' || c == '\\' {
			return false
		}
	}
	return true
}

// EngineConfig configures the Ada 07 Coordinator/Engine and its explicit feature switches.
type EngineConfig struct {
	F1Enabled                   bool
	F2Enabled                   bool
	SpeculationEnabled          bool
	Arm                         capture.Arm
	Model                       string
	AllowedModels               []string
	PromptFingerprint           string
	MaxWAVBytes                 int
	MaxActiveDrafts             int
	MaxAttemptsPerTurn          int
	UnclaimedTTLNS              int64
	MaxBufferedBytes            int
	MaxAnswerTokens             int
	MaxFences                   int
	MaxConsecutiveDraftFailures int
	Clock                       Clock
	ASR                         ASRProvider
	LLM                         LLMProvider
}

// DefaultEngineConfig returns the standard Ada 07 candidate configuration with
// F1+F2 enabled, P300 arm, and deterministic fake providers if nil.
func DefaultEngineConfig() EngineConfig {
	return EngineConfig{
		F1Enabled:                   true,
		F2Enabled:                   true,
		SpeculationEnabled:          true,
		Arm:                         capture.ArmP300,
		Model:                       DefaultQwenModelID,
		AllowedModels:               []string{DefaultQwenModelID, "local", "elora"},
		PromptFingerprint:           DefaultPromptFingerprint,
		MaxWAVBytes:                 capture.DefaultMaxWAVBytes,
		MaxActiveDrafts:             MaxActiveDrafts,
		MaxAttemptsPerTurn:          MaxAttemptsPerTurn,
		UnclaimedTTLNS:              UnclaimedTTLNS,
		MaxBufferedBytes:            MaxBufferedBytes,
		MaxAnswerTokens:             MaxAnswerTokens,
		MaxFences:                   MaxFences,
		MaxConsecutiveDraftFailures: DefaultMaxConsecutiveDraftFailures,
	}
}

// PendingTurn holds a finished final turn waiting for confirmed playback ACK.
type PendingTurn struct {
	TurnID        string
	Epoch         uint64
	Generation    uint64
	UserText      string
	AssistantText string
}

// SessionInfo is a read-only snapshot of a session's versioned state.
type SessionInfo struct {
	SessionID           string
	UserID              string
	Generation          uint64
	Epoch               uint64
	HistoryVersion      uint64
	F1StateVersion      uint64
	Model               string
	PromptFingerprint   string
	HistoryCount        int
	PendingCount        int
	F2Ready             bool
	SpeculationDegraded bool
	Diagnostic          string
}

type sessionState struct {
	mu                  sync.Mutex
	sessionID           string
	userID              string
	generation          uint64
	historyVersion      uint64
	model               string
	promptFingerprint   string
	history             []Exchange
	pending             map[string]*PendingTurn
	ackedTurns          map[string]bool
	stoppedTurns        map[string]bool
	failedTurns         map[string]bool
	finalizedTurns      map[string]bool
	activeFinalTurn     string
	activeFinalCancel   context.CancelFunc
	activePromotedJob   *DraftJob
	cleared             bool
	f2Ready             bool
	f2Trace             *f2.Trace
	consecutiveFailures int
	specDegraded        bool
	diagnostic          string
	f1Mem               *f1.SessionMemory
}

// PreviewRequest models an incoming POST /preview request.
type PreviewRequest struct {
	Version   string
	UserID    string
	SessionID string
	TurnID    string
	Revision  int
	Arm       capture.Arm
	Model     string
	Source    string
	WAV       []byte
	SentAtNS  *int64
	Hint      string
}

// PreviewResponse summarizes whether the preview was admitted (202) or skipped (204).
type PreviewResponse struct {
	Admitted bool
	Attempt  int
	Reason   string
}

// RevokeRequest models POST /revoke.
type RevokeRequest struct {
	Version   string
	SessionID string
	TurnID    string
	Revision  int
}

// AskRequest models POST /ask.
type AskRequest struct {
	Version          string
	UserID           string
	SessionID        string
	TurnID           string
	Revision         *int // nullable eligible preview revision
	Arm              capture.Arm
	Model            string
	Source           string // "mic" or "typed"
	WAV              []byte
	Text             string // only for Source == "typed"
	Hint             string // optional test hint for FakeWhisper
	RunID            string
	TrialID          string
	ClipID           string
	SourceCluster    string
	BrowserTapNS     *int64
	BrowserUsableNS  *int64
	BrowserTriggerNS *int64
	BrowserResumeNS  *int64
	BrowserRevokeNS  *int64
	BrowserFinalNS   *int64
}

// PresentedRequest models POST /presented (F1 presentation suppression only).
type PresentedRequest struct {
	Version   string
	SessionID string
	TurnID    string
	Epoch     uint64
	Intent    string
	IsDraft   bool
}

// StopRequest models POST /stop.
type StopRequest struct {
	Version   string
	SessionID string
	TurnID    string
	Epoch     uint64
}

// AckRequest models POST /ack.
type AckRequest struct {
	Version    string
	SessionID  string
	TurnID     string
	Epoch      uint64
	PlaybackOK bool
}

// AckResponse reports the result of /ack.
type AckResponse struct {
	Committed bool `json:"committed"`
	Duplicate bool `json:"duplicate"`
}

// ClearResponse reports the new generation and epoch after /clear.
type ClearResponse struct {
	Epoch      uint64 `json:"epoch"`
	Generation uint64 `json:"generation"`
}

// TurnTelemetry records redacted Elora and browser-side timing and resource
// counters for one turn. Unavailable timestamps are nil and never mapped to 0.
// Raw transcripts, audio hashes, and private addresses are excluded.
type TurnTelemetry struct {
	RunID              string      `json:"run_id,omitempty"`
	TrialID            string      `json:"trial_id,omitempty"`
	ClipID             string      `json:"clip_id,omitempty"`
	SourceCluster      string      `json:"source_cluster,omitempty"`
	SessionID          string      `json:"session_id"`
	TurnID             string      `json:"turn_id"`
	Arm                capture.Arm `json:"arm"`
	ModelID            string      `json:"model_id"`
	PromptFingerprint  string      `json:"prompt_fingerprint"`
	ProtocolVersion    string      `json:"protocol_version"`
	F1Enabled          bool        `json:"f1_enabled"`
	F2Enabled          bool        `json:"f2_enabled"`
	SpeculationEnabled bool        `json:"speculation_enabled"`
	FinalRevision      int         `json:"final_revision"`
	EligibleRevision   *int        `json:"eligible_revision,omitempty"`
	Disposition        string      `json:"disposition"`

	// Browser-side monotonic timestamps (nil when unavailable).
	TapNS                *int64 `json:"tap_ns,omitempty"`
	UsableFrameNS        *int64 `json:"usable_frame_ns,omitempty"`
	SpeculativeTriggerNS *int64 `json:"speculative_trigger_ns,omitempty"`
	ResumeNS             *int64 `json:"resume_ns,omitempty"`
	RevokeSentNS         *int64 `json:"revoke_sent_ns,omitempty"`
	FinalSendNS          *int64 `json:"final_send_ns,omitempty"`
	FirstHeardNS         *int64 `json:"first_heard_ns,omitempty"`
	FirstTextNS          *int64 `json:"first_text_ns,omitempty"`
	FirstClauseNS        *int64 `json:"first_clause_ns,omitempty"`
	AudioReceiptNS       *int64 `json:"audio_receipt_ns,omitempty"`
	ScheduledStartNS     *int64 `json:"scheduled_start_ns,omitempty"`
	DetectedOnsetNS      *int64 `json:"detected_onset_ns,omitempty"`
	PlaybackEndNS        *int64 `json:"playback_end_ns,omitempty"`
	AckNS                *int64 `json:"ack_ns,omitempty"`

	// Elora-side monotonic timestamps (nil when unavailable).
	PreviewArrivalNS   *int64 `json:"preview_arrival_ns,omitempty"`
	PreviewQueueNS     *int64 `json:"preview_queue_ns,omitempty"`
	PreviewASRStartNS  *int64 `json:"preview_asr_start_ns,omitempty"`
	PreviewASREndNS    *int64 `json:"preview_asr_end_ns,omitempty"`
	PreviewFirstQwenNS *int64 `json:"preview_first_qwen_ns,omitempty"`
	RevokeArrivalNS    *int64 `json:"revoke_arrival_ns,omitempty"`
	FinalArrivalNS     *int64 `json:"final_arrival_ns,omitempty"`
	FinalQueueNS       *int64 `json:"final_queue_ns,omitempty"`
	FinalASRStartNS    *int64 `json:"final_asr_start_ns,omitempty"`
	FinalASREndNS      *int64 `json:"final_asr_end_ns,omitempty"`
	FinalFirstQwenNS   *int64 `json:"final_first_qwen_ns,omitempty"`
	PromotionNS        *int64 `json:"promotion_ns,omitempty"`
	CancellationNS     *int64 `json:"cancellation_ns,omitempty"`
	SlotReleaseNS      *int64 `json:"slot_release_ns,omitempty"`
	FinalEndNS         *int64 `json:"final_end_ns,omitempty"`

	// Counters & resource metrics.
	PreviewAttempts     int     `json:"preview_attempts"`
	PreviewAdmitted     int     `json:"preview_admitted"`
	PreviewSkipped      int     `json:"preview_skipped"`
	PreviewRevoked      int     `json:"preview_revoked"`
	PreviewHit          bool    `json:"preview_hit"`
	Promoted            bool    `json:"promoted"`
	NoProgressPromotion bool    `json:"no_progress_promotion"`
	UsefulQwenLeadMS    float64 `json:"useful_qwen_lead_ms"`
	ASRBusyMS           float64 `json:"asr_busy_ms"`
	QwenBusyMS          float64 `json:"qwen_busy_ms"`
	DiscardedASRMS      float64 `json:"discarded_asr_ms"`
	DiscardedQwenMS     float64 `json:"discarded_qwen_ms"`
	SlotBlockingMS      float64 `json:"slot_blocking_ms"`
	InputWAVBytes       int     `json:"input_wav_bytes"`
	BufferedEventBytes  int     `json:"buffered_event_bytes"`
	PeakMemoryBytes     int64   `json:"peak_memory_bytes"`
	TokensEmitted       int     `json:"tokens_emitted"`
	GapsCount           int     `json:"gaps_count"`
	CutoffCount         int     `json:"cutoff_count"`
	ErrorCount          int     `json:"error_count"`
	RetryCount          int     `json:"retry_count"`
	F1SuppressedCount   int     `json:"f1_suppressed_count"`
	F1FallbackUsed      bool    `json:"f1_fallback_used"`
	F2Ready             bool    `json:"f2_ready"`
	SpeculationDegraded bool    `json:"speculation_degraded"`
	Diagnostic          string  `json:"diagnostic,omitempty"`
	ErrorCode           string  `json:"error_code,omitempty"`
}

// Engine is the Ada 07 server-side Coordinator integrating F1 Memoria, F2
// readiness tracking, isolated DraftRegistry speculation, and single-owner /ask execution.
type Engine struct {
	cfg           EngineConfig
	allowedModels map[string]bool
	clock         Clock
	asr           ASRProvider
	llm           LLMProvider
	f1Store       *f1.SessionStore
	registry      *DraftRegistry

	mu            sync.RWMutex
	sessions      map[string]*sessionState
	turnMeta      map[turnKey]*turnPreMeta
	telemetryLog  []TurnTelemetry
	telemetryByTK map[turnKey]TurnTelemetry
}

// turnPreMeta tracks per-turn preview/revoke stats before /ask runs.
type turnPreMeta struct {
	previewAttempts  int
	previewAdmitted  int
	previewSkipped   int
	previewRevoked   int
	previewArrivalNS *int64
	revokeArrivalNS  *int64
}

// NewEngine constructs an Ada 07 Engine with validated defaults.
func NewEngine(cfg EngineConfig) *Engine {
	if cfg.Arm == "" {
		if cfg.SpeculationEnabled {
			cfg.Arm = capture.ArmP300
		} else {
			cfg.Arm = capture.ArmS0
		}
	}
	if cfg.Model == "" {
		cfg.Model = DefaultQwenModelID
	}
	if cfg.PromptFingerprint == "" {
		cfg.PromptFingerprint = DefaultPromptFingerprint
	}
	if cfg.MaxWAVBytes <= 0 {
		cfg.MaxWAVBytes = capture.DefaultMaxWAVBytes
	}
	if cfg.MaxActiveDrafts <= 0 {
		cfg.MaxActiveDrafts = MaxActiveDrafts
	}
	if cfg.MaxAttemptsPerTurn <= 0 {
		cfg.MaxAttemptsPerTurn = MaxAttemptsPerTurn
	}
	if cfg.UnclaimedTTLNS <= 0 {
		cfg.UnclaimedTTLNS = UnclaimedTTLNS
	}
	if cfg.MaxBufferedBytes <= 0 {
		cfg.MaxBufferedBytes = MaxBufferedBytes
	}
	if cfg.MaxAnswerTokens <= 0 || cfg.MaxAnswerTokens > MaxAnswerTokens {
		cfg.MaxAnswerTokens = MaxAnswerTokens
	}
	if cfg.MaxFences <= 0 {
		cfg.MaxFences = MaxFences
	}
	if cfg.MaxConsecutiveDraftFailures <= 0 {
		cfg.MaxConsecutiveDraftFailures = DefaultMaxConsecutiveDraftFailures
	}
	if cfg.Clock == nil {
		cfg.Clock = NewVirtualClock(0)
	}
	if cfg.ASR == nil {
		cfg.ASR = NewFakeWhisper(cfg.Clock)
	}
	if cfg.LLM == nil {
		cfg.LLM = NewFakeQwen(cfg.Clock)
	}

	allowed := make(map[string]bool)
	if len(cfg.AllowedModels) == 0 {
		allowed[cfg.Model] = true
		allowed["local"] = true
		allowed["elora"] = true
	} else {
		for _, m := range cfg.AllowedModels {
			allowed[m] = true
		}
		allowed[cfg.Model] = true
	}

	reg := NewDraftRegistry(RegistryConfig{
		MaxActiveDrafts:    cfg.MaxActiveDrafts,
		MaxAttemptsPerTurn: cfg.MaxAttemptsPerTurn,
		UnclaimedTTLNS:     cfg.UnclaimedTTLNS,
		MaxBufferedBytes:   cfg.MaxBufferedBytes,
		MaxAnswerTokens:    cfg.MaxAnswerTokens,
		MaxFences:          cfg.MaxFences,
		MaxWAVBytes:        cfg.MaxWAVBytes,
		Clock:              cfg.Clock,
		ASR:                cfg.ASR,
		LLM:                cfg.LLM,
	})

	e := &Engine{
		cfg:           cfg,
		allowedModels: allowed,
		clock:         cfg.Clock,
		asr:           cfg.ASR,
		llm:           cfg.LLM,
		f1Store:       f1.NewSessionStore(),
		registry:      reg,
		sessions:      make(map[string]*sessionState),
		turnMeta:      make(map[turnKey]*turnPreMeta),
		telemetryByTK: make(map[turnKey]TurnTelemetry),
	}
	reg.onDraftFailure = e.recordDraftFailure
	return e
}

func (e *Engine) Config() EngineConfig       { return e.cfg }
func (e *Engine) Registry() *DraftRegistry   { return e.registry }
func (e *Engine) F1Store() *f1.SessionStore  { return e.f1Store }
func (e *Engine) Clock() Clock               { return e.clock }

// NewSession allocates a fresh session with an unguessable UUID.
func (e *Engine) NewSession(userID string) (sessionID string, epoch uint64, generation uint64) {
	if userID == "" {
		userID = "user-local"
	}
	sid := NewUUID()
	s := e.getOrCreateSession(userID, sid)
	s.mu.Lock()
	defer s.mu.Unlock()
	return sid, s.f1Mem.Epoch(), s.generation
}

func (e *Engine) getOrCreateSession(userID, sessionID string) *sessionState {
	if userID == "" {
		userID = "user-local"
	}
	e.mu.RLock()
	if s, ok := e.sessions[sessionID]; ok {
		e.mu.RUnlock()
		return s
	}
	e.mu.RUnlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if s, ok := e.sessions[sessionID]; ok {
		return s
	}
	f1Mem := e.f1Store.GetOrCreate(userID, sessionID)
	f1Mem.SetModel(e.cfg.Model)
	s := &sessionState{
		sessionID:         sessionID,
		userID:            userID,
		generation:        1,
		historyVersion:    1,
		model:             e.cfg.Model,
		promptFingerprint: e.cfg.PromptFingerprint,
		pending:           make(map[string]*PendingTurn),
		ackedTurns:        make(map[string]bool),
		stoppedTurns:      make(map[string]bool),
		failedTurns:       make(map[string]bool),
		finalizedTurns:    make(map[string]bool),
		f2Ready:           !e.cfg.F2Enabled, // when F2 is disabled, readiness gate is bypassed
		f1Mem:             f1Mem,
	}
	e.sessions[sessionID] = s
	return s
}

func (e *Engine) getSession(sessionID string) (*sessionState, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	s, ok := e.sessions[sessionID]
	return s, ok
}

// SessionInfo returns a read-only snapshot of session metadata and versions.
func (e *Engine) SessionInfo(sessionID string) (SessionInfo, bool) {
	s, ok := e.getSession(sessionID)
	if !ok {
		return SessionInfo{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return SessionInfo{
		SessionID:           s.sessionID,
		UserID:              s.userID,
		Generation:          s.generation,
		Epoch:               s.f1Mem.Epoch(),
		HistoryVersion:      s.historyVersion,
		F1StateVersion:      s.f1Mem.StateVersion(),
		Model:               s.model,
		PromptFingerprint:   s.promptFingerprint,
		HistoryCount:        len(s.history),
		PendingCount:        len(s.pending),
		F2Ready:             s.f2Ready,
		SpeculationDegraded: s.specDegraded,
		Diagnostic:          s.diagnostic,
	}, true
}

// SetSessionModel updates the resolved model for sessionID, bumping F1 state version.
func (e *Engine) SetSessionModel(sessionID, model string) error {
	resolved, err := e.resolveModel(model)
	if err != nil {
		return err
	}
	s := e.getOrCreateSession("", sessionID)
	s.mu.Lock()
	s.model = resolved
	s.f1Mem.SetModel(resolved)
	s.mu.Unlock()
	return nil
}

// SetSessionPromptFingerprint updates the prompt/settings fingerprint for sessionID.
func (e *Engine) SetSessionPromptFingerprint(sessionID, fp string) {
	s := e.getOrCreateSession("", sessionID)
	s.mu.Lock()
	s.promptFingerprint = fp
	s.mu.Unlock()
}

// SetF2Readiness records F2 microphone readiness state and optional trace for sessionID.
func (e *Engine) SetF2Readiness(sessionID string, ready bool, trace *f2.Trace) {
	s := e.getOrCreateSession("", sessionID)
	s.mu.Lock()
	s.f2Ready = ready
	if trace != nil {
		cp := *trace
		s.f2Trace = &cp
	}
	s.mu.Unlock()
}

// History returns a copy of the acknowledged conversation exchanges (max 5).
func (e *Engine) History(sessionID string) []Exchange {
	s, ok := e.getSession(sessionID)
	if !ok {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]Exchange, len(s.history))
	copy(cp, s.history)
	return cp
}

// HasPending reports whether turnID currently has an unacknowledged pending exchange.
func (e *Engine) HasPending(sessionID, turnID string) bool {
	s, ok := e.getSession(sessionID)
	if !ok {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok = s.pending[turnID]
	return ok
}

func (e *Engine) recordDraftFailure(sessionID string, reason string) {
	s, ok := e.getSession(sessionID)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.consecutiveFailures++
	if s.consecutiveFailures >= e.cfg.MaxConsecutiveDraftFailures && !s.specDegraded {
		s.specDegraded = true
		s.diagnostic = fmt.Sprintf("speculation_fallback_s0: repeated draft failures (%s)", reason)
	}
}

func (e *Engine) resolveModel(model string) (string, error) {
	m := strings.TrimSpace(model)
	if m == "" {
		return e.cfg.Model, nil
	}
	if m == "elora" || m == "local" {
		return e.cfg.Model, nil
	}
	if !e.allowedModels[m] {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedModel, m)
	}
	return m, nil
}

func (e *Engine) checkVersion(v string) error {
	if v != "" && v != ProtocolVersion {
		return fmt.Errorf("%w: %q", ErrUnsupportedVersion, v)
	}
	return nil
}

func (e *Engine) getOrCreateMeta(sessionID, turnID string) *turnPreMeta {
	tk := turnKey{sessionID: sessionID, turnID: turnID}
	e.mu.Lock()
	defer e.mu.Unlock()
	m, ok := e.turnMeta[tk]
	if !ok {
		m = &turnPreMeta{}
		e.turnMeta[tk] = m
	}
	return m
}

// Preview handles POST /preview: reads an immutable snapshot of acknowledged
// history + F1 state (zero mutation!) and reserves a bounded speculative draft.
func (e *Engine) Preview(req PreviewRequest) (PreviewResponse, error) {
	if err := e.checkVersion(req.Version); err != nil {
		return PreviewResponse{Reason: "unsupported_version"}, err
	}
	if !ValidateID(req.SessionID) || !ValidateID(req.TurnID) || req.Revision < 0 {
		return PreviewResponse{Reason: "invalid_request"}, ErrInvalidRequest
	}
	if req.Source != "mic" {
		return PreviewResponse{Admitted: false, Reason: "non_mic_source"}, nil
	}
	arm := req.Arm
	if arm == "" {
		arm = e.cfg.Arm
	}
	if !capture.ValidArm(arm) {
		return PreviewResponse{Reason: "invalid_arm"}, ErrInvalidRequest
	}
	resolvedModel, err := e.resolveModel(req.Model)
	if err != nil {
		return PreviewResponse{Reason: "unsupported_model"}, err
	}

	nowNS := e.clock.NowNS()
	meta := e.getOrCreateMeta(req.SessionID, req.TurnID)
	e.mu.Lock()
	meta.previewAttempts++
	if meta.previewArrivalNS == nil {
		meta.previewArrivalNS = tsPtr(nowNS)
	}
	e.mu.Unlock()

	s := e.getOrCreateSession(req.UserID, req.SessionID)

	// Read immutable snapshot under session lock, NEVER mutating session or F1 state!
	s.mu.Lock()
	finalOrAckPending := s.activeFinalTurn != "" || len(s.pending) > 0 || s.finalizedTurns[req.TurnID] || s.stoppedTurns[req.TurnID]
	specEnabled := e.cfg.SpeculationEnabled && arm != capture.ArmS0 && !s.specDegraded
	f1Snap := s.f1Mem.Snapshot()
	histCopy := make([]Exchange, len(s.history))
	copy(histCopy, s.history)
	binding := ContextBinding{
		SessionID:         s.sessionID,
		SessionGeneration: s.generation,
		Epoch:             f1Snap.Epoch,
		HistoryVersion:    s.historyVersion,
		F1StateVersion:    f1Snap.StateVersion,
		Model:             resolvedModel,
		PromptFingerprint: s.promptFingerprint,
		Arm:               arm,
		F1Enabled:         e.cfg.F1Enabled,
		F2Enabled:         e.cfg.F2Enabled,
	}
	// If F2 is enabled and session is explicitly marked not ready, do not speculate.
	if e.cfg.F2Enabled && !s.f2Ready {
		specEnabled = false
	}
	s.mu.Unlock()

	admitRes, err := e.registry.AdmitPreview(
		specEnabled,
		finalOrAckPending,
		DraftSnapshot{
			Binding:    binding,
			History:    histCopy,
			F1Snapshot: f1Snap,
		},
		req.TurnID,
		req.Revision,
		req.WAV,
		req.SentAtNS,
		req.Hint,
	)

	e.mu.Lock()
	if admitRes.Admitted {
		meta.previewAdmitted++
	} else {
		meta.previewSkipped++
	}
	e.mu.Unlock()

	return PreviewResponse{
		Admitted: admitRes.Admitted,
		Attempt:  admitRes.Attempt,
		Reason:   admitRes.Reason,
	}, err
}

// Revoke handles POST /revoke: idempotently fences revision and all older
// revisions of (sessionID, turnID), even if no preview has arrived yet.
func (e *Engine) Revoke(req RevokeRequest) error {
	if err := e.checkVersion(req.Version); err != nil {
		return err
	}
	if !ValidateID(req.SessionID) || !ValidateID(req.TurnID) || req.Revision < 0 {
		return ErrInvalidRequest
	}
	nowNS := e.clock.NowNS()
	n, err := e.registry.Revoke(req.SessionID, req.TurnID, req.Revision)
	if err != nil {
		return err
	}
	meta := e.getOrCreateMeta(req.SessionID, req.TurnID)
	e.mu.Lock()
	meta.previewRevoked += n
	if meta.revokeArrivalNS == nil {
		meta.revokeArrivalNS = tsPtr(nowNS)
	}
	e.mu.Unlock()
	return nil
}

// AskToSink runs Ask and streams every final event directly into a RendererSink.
func (e *Engine) AskToSink(ctx context.Context, req AskRequest, sink *RendererSink) (TurnTelemetry, error) {
	if sink == nil {
		return TurnTelemetry{}, ErrInvalidRequest
	}
	return e.Ask(ctx, req, sink.Accept)
}

// Ask handles POST /ask: single final owner per turn, atomic draft claim/promotion,
// strict sequence ordering, F1 output guarding, pending-until-ACK history semantics,
// and at-most-once fresh retry if an adopted draft fails before the first outward event.
func (e *Engine) Ask(ctx context.Context, req AskRequest, emit func(StreamEvent) error) (TurnTelemetry, error) {
	arrivalNS := e.clock.NowNS()
	arm := req.Arm
	if arm == "" {
		arm = e.cfg.Arm
	}
	tel := TurnTelemetry{
		RunID:                req.RunID,
		TrialID:              req.TrialID,
		ClipID:               req.ClipID,
		SourceCluster:        req.SourceCluster,
		SessionID:            req.SessionID,
		TurnID:               req.TurnID,
		Arm:                  arm,
		ModelID:              e.cfg.Model,
		PromptFingerprint:    e.cfg.PromptFingerprint,
		ProtocolVersion:      ProtocolVersion,
		F1Enabled:            e.cfg.F1Enabled,
		F2Enabled:            e.cfg.F2Enabled,
		SpeculationEnabled:   e.cfg.SpeculationEnabled && arm != capture.ArmS0,
		EligibleRevision:     copyIntPtr(req.Revision),
		TapNS:                copyTS(req.BrowserTapNS),
		UsableFrameNS:        copyTS(req.BrowserUsableNS),
		SpeculativeTriggerNS: copyTS(req.BrowserTriggerNS),
		ResumeNS:             copyTS(req.BrowserResumeNS),
		RevokeSentNS:         copyTS(req.BrowserRevokeNS),
		FinalSendNS:          copyTS(req.BrowserFinalNS),
		FinalArrivalNS:       tsPtr(arrivalNS),
		InputWAVBytes:        len(req.WAV),
	}
	if req.Revision != nil {
		tel.FinalRevision = *req.Revision
	}

	if err := e.checkVersion(req.Version); err != nil {
		tel.Disposition = "error"
		tel.ErrorCount++
		tel.ErrorCode = "unsupported_version"
		return tel, err
	}
	if !ValidateID(req.SessionID) || !ValidateID(req.TurnID) || emit == nil {
		tel.Disposition = "error"
		tel.ErrorCount++
		tel.ErrorCode = "invalid_request"
		return tel, ErrInvalidRequest
	}
	if !capture.ValidArm(arm) {
		tel.Disposition = "error"
		tel.ErrorCount++
		tel.ErrorCode = "invalid_arm"
		return tel, ErrInvalidRequest
	}
	resolvedModel, err := e.resolveModel(req.Model)
	if err != nil {
		tel.Disposition = "error"
		tel.ErrorCount++
		tel.ErrorCode = "unsupported_model"
		return tel, err
	}
	tel.ModelID = resolvedModel

	source := req.Source
	if source == "" {
		source = "mic"
	}
	if source != "mic" && source != "typed" {
		tel.Disposition = "error"
		tel.ErrorCount++
		tel.ErrorCode = "invalid_source"
		return tel, ErrInvalidRequest
	}
	if source == "mic" {
		if _, _, wavErr := capture.DecodeAndValidateWAVPCM16(req.WAV, e.cfg.MaxWAVBytes); wavErr != nil || len(req.WAV) <= capture.WAVHeaderBytes {
			tel.Disposition = "error"
			tel.ErrorCount++
			tel.ErrorCode = "invalid_wav"
			return tel, ErrInvalidWAV
		}
	} else if strings.TrimSpace(req.Text) == "" {
		tel.Disposition = "error"
		tel.ErrorCount++
		tel.ErrorCode = "empty_typed_text"
		return tel, ErrInvalidRequest
	}

	s := e.getOrCreateSession(req.UserID, req.SessionID)

	// Merge pre-turn preview/revoke telemetry.
	tk := turnKey{sessionID: req.SessionID, turnID: req.TurnID}
	e.mu.RLock()
	if meta, ok := e.turnMeta[tk]; ok {
		tel.PreviewAttempts = meta.previewAttempts
		tel.PreviewAdmitted = meta.previewAdmitted
		tel.PreviewSkipped = meta.previewSkipped
		tel.PreviewRevoked = meta.previewRevoked
		tel.PreviewArrivalNS = copyTS(meta.previewArrivalNS)
		tel.RevokeArrivalNS = copyTS(meta.revokeArrivalNS)
	}
	e.mu.RUnlock()

	turnCtx, turnCancel := context.WithCancel(ctx)
	defer turnCancel()

	// Atomically claim single final ownership per turn under session lock.
	s.mu.Lock()
	if s.finalizedTurns[req.TurnID] {
		s.mu.Unlock()
		tel.Disposition = "duplicate"
		tel.ErrorCode = "duplicate_final"
		return tel, ErrDuplicateFinal
	}
	if s.stoppedTurns[req.TurnID] {
		s.mu.Unlock()
		tel.Disposition = "stopped"
		tel.ErrorCode = "turn_stopped"
		return tel, ErrTurnStopped
	}
	s.finalizedTurns[req.TurnID] = true
	s.activeFinalTurn = req.TurnID
	s.activeFinalCancel = turnCancel
	startGen := s.generation
	f1Snap := s.f1Mem.Snapshot()
	histCopy := make([]Exchange, len(s.history))
	copy(histCopy, s.history)
	tel.PromptFingerprint = s.promptFingerprint
	tel.F2Ready = s.f2Ready
	tel.SpeculationDegraded = s.specDegraded
	tel.Diagnostic = s.diagnostic
	binding := ContextBinding{
		SessionID:         s.sessionID,
		SessionGeneration: s.generation,
		Epoch:             f1Snap.Epoch,
		HistoryVersion:    s.historyVersion,
		F1StateVersion:    f1Snap.StateVersion,
		Model:             resolvedModel,
		PromptFingerprint: s.promptFingerprint,
		Arm:               arm,
		F1Enabled:         e.cfg.F1Enabled,
		F2Enabled:         e.cfg.F2Enabled,
	}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.activeFinalTurn == req.TurnID {
			s.activeFinalTurn = ""
			s.activeFinalCancel = nil
			s.activePromotedJob = nil
		}
		s.mu.Unlock()
		tel.PeakMemoryBytes = e.registry.PeakMemoryBytes()
		discASR, discLLM := e.registry.DiscardedWorkMS()
		tel.DiscardedASRMS = discASR
		tel.DiscardedQwenMS = discLLM
		e.recordTelemetry(tk, tel)
	}()

	// Atomic /ask claim in DraftRegistry (only for mic turns; typed turns seal & never promote).
	var claimRev *int
	if source == "mic" && e.cfg.SpeculationEnabled && arm != capture.ArmS0 && !tel.SpeculationDegraded {
		claimRev = req.Revision
	}
	claim, claimErr := e.registry.ClaimFinal(binding, req.TurnID, claimRev, req.WAV)
	if claimErr != nil {
		tel.Disposition = "error"
		tel.ErrorCount++
		tel.ErrorCode = "fence_capacity_full"
		return tel, claimErr
	}

	outwardSeq := 0
	outwardCount := 0
	retriesUsed := 0

	sendOutward := func(typ EventType, text, errMsg, code string, rev int) error {
		outwardSeq++
		nowNS := e.clock.NowNS()
		ev := StreamEvent{
			Seq:         outwardSeq,
			Type:        typ,
			SessionID:   req.SessionID,
			TurnID:      req.TurnID,
			Revision:    rev,
			Text:        text,
			Error:       errMsg,
			Code:        code,
			TimestampNS: nowNS,
			Final:       true,
			IsDraft:     false,
		}
		switch typ {
		case EventHeard:
			if tel.FirstHeardNS == nil {
				tel.FirstHeardNS = tsPtr(nowNS)
			}
		case EventDelta:
			if tel.FirstTextNS == nil {
				tel.FirstTextNS = tsPtr(nowNS)
			}
		case EventPhrase:
			if tel.FirstClauseNS == nil {
				tel.FirstClauseNS = tsPtr(nowNS)
			}
		case EventEnd:
			tel.FinalEndNS = tsPtr(nowNS)
		}
		if err := emit(ev); err != nil {
			return err
		}
		outwardCount++
		return nil
	}

	// Helper to commit pending exchange right before emitting EventEnd.
	finalizePendingAndEnd := func(userText, assistantText string, rev int) error {
		s.mu.Lock()
		stopped := s.stoppedTurns[req.TurnID] || s.generation != startGen || turnCtx.Err() != nil
		if stopped {
			s.failedTurns[req.TurnID] = true
			s.mu.Unlock()
			if e.cfg.F1Enabled {
				_, _ = s.f1Mem.DiscardUnseenReservation(binding.Epoch, req.TurnID, f1.IntentOpenTopic)
			}
			return ErrTurnStopped
		}
		s.pending[req.TurnID] = &PendingTurn{
			TurnID:        req.TurnID,
			Epoch:         binding.Epoch,
			Generation:    startGen,
			UserText:      userText,
			AssistantText: assistantText,
		}
		if e.cfg.F1Enabled {
			_ = s.f1Mem.RecordPendingExchange(binding.Epoch, req.TurnID, "", userText, false)
		}
		s.mu.Unlock()
		return sendOutward(EventEnd, "", "", "", rev)
	}

	markFailedNoAck := func(code, msg string, rev int) {
		s.mu.Lock()
		s.failedTurns[req.TurnID] = true
		delete(s.pending, req.TurnID)
		s.mu.Unlock()
		if e.cfg.F1Enabled {
			_, _ = s.f1Mem.DiscardUnseenReservation(binding.Epoch, req.TurnID, f1.IntentOpenTopic)
		}
		tel.ErrorCount++
		tel.ErrorCode = code
		_ = sendOutward(EventError, "", msg, code, rev)
	}

	// Reset consecutive draft failure counter on successful promotion.
	if claim.Promoted && claim.Job != nil {
		job := claim.Job
		defer e.registry.ReleaseJobMemory(job)

		s.mu.Lock()
		s.activePromotedJob = job
		s.consecutiveFailures = 0
		s.mu.Unlock()

		tel.Promoted = true
		tel.PreviewHit = true
		tel.FinalRevision = job.Revision()
		js := job.Stats()
		tel.PromotionNS = copyTS(js.PromotedAtNS)
		tel.PreviewQueueNS = copyTS(js.QueueNS)
		tel.PreviewASRStartNS = copyTS(js.ASRStartNS)
		tel.PreviewASREndNS = copyTS(js.ASREndNS)
		tel.PreviewFirstQwenNS = copyTS(js.FirstQwenNS)

		if job.Arm() == capture.ArmR300 || job.Arm() == capture.ArmR400 {
			tel.Disposition = "promoted_asr"
			asrRes, asrErr := job.WaitASR(turnCtx)
			js = job.Stats()
			tel.PreviewASRStartNS = copyTS(js.ASRStartNS)
			tel.PreviewASREndNS = copyTS(js.ASREndNS)
			tel.ASRBusyMS += float64(asrRes.BusyNS) / 1e6
			tel.SlotBlockingMS += float64(asrRes.SlotWaitNS) / 1e6
			if js.ASREndNS == nil || (js.PromotedAtNS != nil && *js.ASREndNS > *js.PromotedAtNS) {
				tel.NoProgressPromotion = true
			}

			if asrErr != nil {
				if turnCtx.Err() != nil {
					tel.Disposition = "stopped"
					tel.CancellationNS = tsPtr(e.clock.NowNS())
					markFailedNoAck("canceled", turnCtx.Err().Error(), job.Revision())
					return tel, turnCtx.Err()
				}
				if CanRetryAdopted(outwardCount > 0, retriesUsed) {
					retriesUsed++
					tel.RetryCount++
					tel.Disposition = "fresh_retry"
					tel.Promoted = false
					// Fall through to fresh execution below.
					goto freshPath
				}
				tel.Disposition = "error"
				markFailedNoAck("adopted_asr_error", asrErr.Error(), job.Revision())
				return tel, asrErr
			}

			// Emit heard from adopted ASR, then run Qwen fresh on final path.
			if err := sendOutward(EventHeard, asrRes.Transcript, "", "", job.Revision()); err != nil {
				markFailedNoAck("sink_error", err.Error(), job.Revision())
				return tel, err
			}
			assistantText, qErr := e.runFinalLLM(turnCtx, s, binding, req.TurnID, job.Revision(), asrRes.Transcript, histCopy, f1Snap, &tel, sendOutward)
			if qErr != nil {
				if errors.Is(qErr, context.Canceled) || errors.Is(qErr, context.DeadlineExceeded) {
					tel.Disposition = "stopped"
					tel.CancellationNS = tsPtr(e.clock.NowNS())
				} else {
					tel.Disposition = "error"
				}
				markFailedNoAck("llm_error", qErr.Error(), job.Revision())
				return tel, qErr
			}
			if err := finalizePendingAndEnd(asrRes.Transcript, assistantText, job.Revision()); err != nil {
				tel.Disposition = "stopped"
				markFailedNoAck("stopped_before_end", err.Error(), job.Revision())
				return tel, err
			}
			return tel, nil
		}

		// P arm (P300 / P400): drain buffered events then live tail in strict sequence order.
		tel.Disposition = "promoted_qwen"
		openerReserved := false
		var transcript string
		idx := 0
		for {
			ev, ok, nextErr := job.NextEvent(turnCtx, idx)
			if nextErr != nil {
				if turnCtx.Err() != nil {
					job.CancelPromoted(e.clock.NowNS(), turnCtx.Err())
					tel.Disposition = "stopped"
					tel.CancellationNS = tsPtr(e.clock.NowNS())
					markFailedNoAck("canceled", turnCtx.Err().Error(), job.Revision())
					return tel, turnCtx.Err()
				}
				if CanRetryAdopted(outwardCount > 0, retriesUsed) {
					retriesUsed++
					tel.RetryCount++
					tel.Disposition = "fresh_retry"
					tel.Promoted = false
					goto freshPath
				}
				tel.Disposition = "error"
				markFailedNoAck("adopted_stream_error", nextErr.Error(), job.Revision())
				return tel, nextErr
			}
			if !ok {
				break
			}
			idx++

			if ev.Type == EventHeard {
				transcript = ev.Text
			}
			if ev.Type == EventError {
				if CanRetryAdopted(outwardCount > 0, retriesUsed) {
					retriesUsed++
					tel.RetryCount++
					tel.Disposition = "fresh_retry"
					tel.Promoted = false
					goto freshPath
				}
				tel.Disposition = "error"
				markFailedNoAck(ev.Code, ev.Error, job.Revision())
				return tel, fmt.Errorf("%s: %s", ev.Code, ev.Error)
			}
			if ev.Type == EventEnd {
				// Before emitting EventEnd, populate stats and record Pending!
				js = job.Stats()
				if e.cfg.F1Enabled && js.OpenerAllowed && !openerReserved {
					if okRes, _ := s.f1Mem.Reserve(binding.Epoch, req.TurnID, f1.IntentOpenTopic, false); !okRes {
						if CanRetryAdopted(outwardCount > 0, retriesUsed) {
							retriesUsed++
							tel.RetryCount++
							tel.Disposition = "fresh_retry"
							tel.Promoted = false
							goto freshPath
						}
						tel.Disposition = "error"
						markFailedNoAck("f1_reserve_conflict", "opener reservation conflict", job.Revision())
						return tel, ErrTurnStopped
					}
					openerReserved = true
				}
				e.populatePromotedPTelemetry(&tel, js)
				if err := finalizePendingAndEnd(transcript, js.AcceptedText, job.Revision()); err != nil {
					tel.Disposition = "stopped"
					markFailedNoAck("stopped_before_end", err.Error(), job.Revision())
					return tel, err
				}
				return tel, nil
			}

			// If F1 is enabled and this delta/phrase contains an allowed opener, atomically reserve
			// against session memory BEFORE first visible emission!
			if e.cfg.F1Enabled && !openerReserved && (ev.Type == EventDelta || ev.Type == EventPhrase) {
				if f1.MatchIntent(ev.Text).Class == f1.ClassBlockOpener {
					okRes, rErr := s.f1Mem.Reserve(binding.Epoch, req.TurnID, f1.IntentOpenTopic, false)
					if rErr != nil || !okRes {
						if CanRetryAdopted(outwardCount > 0, retriesUsed) {
							retriesUsed++
							tel.RetryCount++
							tel.Disposition = "fresh_retry"
							tel.Promoted = false
							goto freshPath
						}
						tel.Disposition = "error"
						markFailedNoAck("f1_reserve_conflict", "opener already reserved", job.Revision())
						return tel, ErrTurnStopped
					}
					openerReserved = true
				}
			}

			if err := sendOutward(ev.Type, ev.Text, ev.Error, ev.Code, job.Revision()); err != nil {
				job.CancelPromoted(e.clock.NowNS(), err)
				tel.Disposition = "error"
				markFailedNoAck("sink_error", err.Error(), job.Revision())
				return tel, err
			}
		}

		// Producer exited without EventEnd (unexpected abnormal end).
		js = job.Stats()
		e.populatePromotedPTelemetry(&tel, js)
		if CanRetryAdopted(outwardCount > 0, retriesUsed) {
			retriesUsed++
			tel.RetryCount++
			tel.Disposition = "fresh_retry"
			tel.Promoted = false
			goto freshPath
		}
		tel.Disposition = "error"
		markFailedNoAck("incomplete_draft", "adopted draft ended without terminal end", job.Revision())
		return tel, ErrDraftFailed
	}

freshPath:
	if tel.Disposition == "" {
		tel.Disposition = "fresh"
	}
	finalRev := tel.FinalRevision

	// Step 1 (fresh): ASR for mic turns, or direct text for typed turns.
	var transcript string
	if source == "typed" {
		transcript = req.Text
	} else {
		asrRes, asrErr := e.asr.Recognize(turnCtx, ASRRequest{
			SessionID: req.SessionID,
			TurnID:    req.TurnID,
			Revision:  finalRev,
			IsDraft:   false,
			WAV:       req.WAV,
			Hint:      req.Hint,
		})
		tel.FinalQueueNS = tsPtr(asrRes.QueueStartNS)
		if asrRes.StartNS > 0 {
			tel.FinalASRStartNS = tsPtr(asrRes.StartNS)
		}
		if asrRes.EndNS > 0 {
			tel.FinalASREndNS = tsPtr(asrRes.EndNS)
		}
		tel.ASRBusyMS += float64(asrRes.BusyNS) / 1e6
		tel.SlotBlockingMS += float64(asrRes.SlotWaitNS) / 1e6
		if asrErr != nil {
			if errors.Is(asrErr, context.Canceled) || errors.Is(asrErr, context.DeadlineExceeded) {
				tel.Disposition = "stopped"
				tel.CancellationNS = tsPtr(e.clock.NowNS())
			} else {
				tel.Disposition = "error"
			}
			markFailedNoAck("asr_error", asrErr.Error(), finalRev)
			return tel, asrErr
		}
		transcript = asrRes.Transcript
	}

	if err := sendOutward(EventHeard, transcript, "", "", finalRev); err != nil {
		tel.Disposition = "error"
		markFailedNoAck("sink_error", err.Error(), finalRev)
		return tel, err
	}

	// Step 2 (fresh): Qwen + F1 StreamGuard (IsDraft=false, live SessionMemory).
	assistantText, llmErr := e.runFinalLLM(turnCtx, s, binding, req.TurnID, finalRev, transcript, histCopy, f1Snap, &tel, sendOutward)
	if llmErr != nil {
		if errors.Is(llmErr, context.Canceled) || errors.Is(llmErr, context.DeadlineExceeded) {
			tel.Disposition = "stopped"
			tel.CancellationNS = tsPtr(e.clock.NowNS())
		} else {
			tel.Disposition = "error"
		}
		markFailedNoAck("llm_error", llmErr.Error(), finalRev)
		return tel, llmErr
	}

	if err := finalizePendingAndEnd(transcript, assistantText, finalRev); err != nil {
		tel.Disposition = "stopped"
		markFailedNoAck("stopped_before_end", err.Error(), finalRev)
		return tel, err
	}
	return tel, nil
}

func (e *Engine) populatePromotedPTelemetry(tel *TurnTelemetry, js DraftStats) {
	tel.PreviewQueueNS = copyTS(js.QueueNS)
	tel.PreviewASRStartNS = copyTS(js.ASRStartNS)
	tel.PreviewASREndNS = copyTS(js.ASREndNS)
	tel.PreviewFirstQwenNS = copyTS(js.FirstQwenNS)
	tel.FinalFirstQwenNS = copyTS(js.FirstQwenNS)
	tel.SlotReleaseNS = copyTS(js.SlotReleaseNS)
	tel.ASRBusyMS += float64(js.ASRRes.BusyNS) / 1e6
	tel.QwenBusyMS += float64(js.LLMRes.BusyNS) / 1e6
	tel.SlotBlockingMS += float64(js.ASRRes.SlotWaitNS+js.LLMRes.SlotWaitNS) / 1e6
	tel.BufferedEventBytes = js.PeakBufferedBytes
	tel.TokensEmitted = js.LLMRes.TokensEmitted
	tel.F1SuppressedCount = js.F1SuppressedCount
	tel.F1FallbackUsed = js.F1FallbackUsed

	if js.PromotedAtNS != nil {
		if js.FirstQwenNS != nil && *js.FirstQwenNS < *js.PromotedAtNS {
			tel.UsefulQwenLeadMS = float64(*js.PromotedAtNS-*js.FirstQwenNS) / 1e6
		} else if js.ASREndNS == nil || *js.ASREndNS > *js.PromotedAtNS {
			tel.NoProgressPromotion = true
		}
	}
}

func (e *Engine) runFinalLLM(
	ctx context.Context,
	s *sessionState,
	binding ContextBinding,
	turnID string,
	rev int,
	transcript string,
	history []Exchange,
	f1Snap f1.MemorySnapshot,
	tel *TurnTelemetry,
	sendOutward func(typ EventType, text, errMsg, code string, rev int) error,
) (string, error) {
	pctx := f1.BuildProviderContext(f1Snap)
	guard := f1.NewStreamGuard(f1.GuardConfig{
		Enabled: binding.F1Enabled,
		Topic:   transcript,
		Session: s.f1Mem,
		Epoch:   binding.Epoch,
		TurnID:  turnID,
		IsDraft: false,
		RetryFn: func(req f1.RetryRequest) (string, error) {
			var b strings.Builder
			rRes, rErr := e.llm.Stream(ctx, LLMRequest{
				SessionID:         binding.SessionID,
				TurnID:            turnID,
				Revision:          rev,
				IsDraft:           false,
				Model:             binding.Model,
				PromptFingerprint: binding.PromptFingerprint,
				Transcript:        transcript,
				History:           history,
				ProviderContext:   pctx,
				RetryInstruction:  req.Instruction,
				MaxTokens:         e.cfg.MaxAnswerTokens,
			}, func(tok string) error {
				b.WriteString(tok)
				return nil
			})
			tel.QwenBusyMS += float64(rRes.BusyNS) / 1e6
			tel.TokensEmitted += rRes.TokensEmitted
			return b.String(), rErr
		},
	})

	clauseSplitter := &incrementalClauseEmitter{}
	llmRes, llmErr := e.llm.Stream(ctx, LLMRequest{
		SessionID:         binding.SessionID,
		TurnID:            turnID,
		Revision:          rev,
		IsDraft:           false,
		Model:             binding.Model,
		PromptFingerprint: binding.PromptFingerprint,
		Transcript:        transcript,
		History:           history,
		ProviderContext:   pctx,
		MaxTokens:         e.cfg.MaxAnswerTokens,
	}, func(tok string) error {
		if tel.FinalFirstQwenNS == nil {
			tel.FinalFirstQwenNS = tsPtr(e.clock.NowNS())
		}
		accepted := guard.Push(tok)
		for _, delta := range accepted {
			if err := sendOutward(EventDelta, delta, "", "", rev); err != nil {
				return err
			}
			for _, phrase := range clauseSplitter.Push(delta) {
				if err := sendOutward(EventPhrase, phrase, "", "", rev); err != nil {
					return err
				}
			}
		}
		return nil
	})

	tel.QwenBusyMS += float64(llmRes.BusyNS) / 1e6
	tel.SlotBlockingMS += float64(llmRes.SlotWaitNS) / 1e6
	tel.TokensEmitted += llmRes.TokensEmitted
	if llmRes.SlotReleasedNS > 0 {
		tel.SlotReleaseNS = tsPtr(llmRes.SlotReleasedNS)
	}
	if llmRes.CanceledAtNS != nil {
		tel.CancellationNS = copyTS(llmRes.CanceledAtNS)
	}
	if llmErr != nil {
		return "", llmErr
	}

	flushRes, flushErr := guard.Flush()
	if flushErr != nil {
		return "", flushErr
	}
	tel.F1SuppressedCount = flushRes.OpenerSuppressedCount
	tel.F1FallbackUsed = flushRes.FallbackUsed

	for _, delta := range flushRes.EmittedDeltas {
		if err := sendOutward(EventDelta, delta, "", "", rev); err != nil {
			return "", err
		}
		for _, phrase := range clauseSplitter.Push(delta) {
			if err := sendOutward(EventPhrase, phrase, "", "", rev); err != nil {
				return "", err
			}
		}
	}
	if tail := clauseSplitter.Flush(); tail != "" {
		if err := sendOutward(EventPhrase, tail, "", "", rev); err != nil {
			return "", err
		}
	}
	if flushRes.Status == f1.GuardRequestRetry {
		return "", fmt.Errorf("f1 guard requested retry: no non-repetitive answer available")
	}
	return flushRes.AcceptedText, nil
}

// MarkPresented handles POST /presented for F1 presentation suppression only.
// Drafts are strictly rejected.
func (e *Engine) MarkPresented(req PresentedRequest) (bool, error) {
	if err := e.checkVersion(req.Version); err != nil {
		return false, err
	}
	if !ValidateID(req.SessionID) {
		return false, ErrInvalidRequest
	}
	turnValid := ValidateID(req.TurnID)
	intent := strings.TrimSpace(req.Intent)
	if intent == "" {
		intent = f1.IntentOpenTopic
	}

	s, ok := e.getSession(req.SessionID)
	if !ok {
		if req.IsDraft {
			return false, ErrDraftPresented
		}
		return false, ErrStaleEpoch
	}

	s.mu.Lock()
	curEpoch := s.f1Mem.Epoch()
	epochMatch := req.Epoch == 0 || req.Epoch == curEpoch
	if req.Epoch > 0 {
		epochMatch = req.Epoch == curEpoch
	}
	effectiveEpoch := curEpoch
	if req.Epoch > 0 {
		effectiveEpoch = req.Epoch
	}
	s.mu.Unlock()

	if !CanAcceptPresented(req.IsDraft, epochMatch, turnValid) {
		if req.IsDraft {
			return false, ErrDraftPresented
		}
		if !epochMatch {
			return false, ErrStaleEpoch
		}
		return false, ErrPresentedRejected
	}

	return s.f1Mem.MarkPresented(effectiveEpoch, req.TurnID, intent, false)
}

// Stop handles POST /stop: cancels any active final or promoted draft, fences
// the turn in DraftRegistry, discards pending history (even after server end
// before playback!), and discards unseen F1 reservations while keeping presented latches.
func (e *Engine) Stop(req StopRequest) error {
	if err := e.checkVersion(req.Version); err != nil {
		return err
	}
	if !ValidateID(req.SessionID) || !ValidateID(req.TurnID) {
		return ErrInvalidRequest
	}
	nowNS := e.clock.NowNS()
	e.registry.StopTurn(req.SessionID, req.TurnID)

	s, ok := e.getSession(req.SessionID)
	if !ok {
		return nil
	}

	var cancelFn context.CancelFunc
	var promotedJob *DraftJob
	s.mu.Lock()
	s.stoppedTurns[req.TurnID] = true
	delete(s.pending, req.TurnID)
	if s.activeFinalTurn == req.TurnID {
		cancelFn = s.activeFinalCancel
		promotedJob = s.activePromotedJob
	}
	epoch := s.f1Mem.Epoch()
	s.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	if promotedJob != nil {
		promotedJob.CancelPromoted(nowNS, ErrTurnStopped)
	}
	if e.cfg.F1Enabled {
		_, _ = s.f1Mem.DiscardUnseenReservation(epoch, req.TurnID, f1.IntentOpenTopic)
	}
	return nil
}

// Clear handles POST /clear: cancels active work, releases all session drafts/PCM,
// clears history and pending exchanges, and bumps generation + F1 epoch.
func (e *Engine) Clear(sessionID string) (ClearResponse, error) {
	if !ValidateID(sessionID) {
		return ClearResponse{}, ErrInvalidRequest
	}
	nowNS := e.clock.NowNS()
	e.registry.ClearSession(sessionID)

	s := e.getOrCreateSession("", sessionID)
	var cancelFn context.CancelFunc
	var promotedJob *DraftJob

	s.mu.Lock()
	cancelFn = s.activeFinalCancel
	promotedJob = s.activePromotedJob
	s.generation++
	s.historyVersion++
	s.history = nil
	s.pending = make(map[string]*PendingTurn)
	s.ackedTurns = make(map[string]bool)
	s.stoppedTurns = make(map[string]bool)
	s.failedTurns = make(map[string]bool)
	s.finalizedTurns = make(map[string]bool)
	s.activeFinalTurn = ""
	s.activeFinalCancel = nil
	s.activePromotedJob = nil
	s.cleared = true
	s.consecutiveFailures = 0
	s.specDegraded = false
	s.diagnostic = ""
	newEpoch := s.f1Mem.Clear()
	newGen := s.generation
	s.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	if promotedJob != nil {
		promotedJob.CancelPromoted(nowNS, ErrTurnStopped)
	}
	return ClearResponse{
		Epoch:      newEpoch,
		Generation: newGen,
	}, nil
}

// Ack handles POST /ack: commits a pending exchange once ONLY on confirmed
// playback, using Fari CanCommitAck. Duplicate ACKs are idempotent no-ops;
// ACKs after stop, clear, failed playback, or stale epoch are rejected.
func (e *Engine) Ack(req AckRequest) (AckResponse, error) {
	if err := e.checkVersion(req.Version); err != nil {
		return AckResponse{}, err
	}
	if !ValidateID(req.SessionID) || !ValidateID(req.TurnID) {
		return AckResponse{}, ErrInvalidRequest
	}
	s, ok := e.getSession(req.SessionID)
	if !ok {
		return AckResponse{}, ErrAckRejected
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	curEpoch := s.f1Mem.Epoch()
	epochMatch := req.Epoch == 0 || req.Epoch == curEpoch
	if req.Epoch > 0 {
		epochMatch = req.Epoch == curEpoch
	}

	alreadyAcked := s.ackedTurns[req.TurnID]
	stopped := s.stoppedTurns[req.TurnID] || s.failedTurns[req.TurnID]
	pending, hasPending := s.pending[req.TurnID]
	cleared := false
	if hasPending && (pending.Generation != s.generation || pending.Epoch != curEpoch) {
		cleared = true
	}
	if !hasPending && !alreadyAcked && s.cleared {
		cleared = true
	}

	// Duplicate ACK for an already-committed turn in the same epoch is an idempotent no-op.
	if alreadyAcked && epochMatch && !stopped {
		return AckResponse{Committed: false, Duplicate: true}, nil
	}

	canCommit := CanCommitAck(hasPending, req.PlaybackOK, alreadyAcked, stopped, cleared, epochMatch)
	if !canCommit {
		// Failed playback discards pending so it cannot be retried into history.
		if !req.PlaybackOK && hasPending {
			delete(s.pending, req.TurnID)
		}
		if !epochMatch || cleared {
			return AckResponse{}, ErrStaleEpoch
		}
		if stopped {
			return AckResponse{}, ErrTurnStopped
		}
		return AckResponse{}, ErrAckRejected
	}

	delete(s.pending, req.TurnID)
	s.ackedTurns[req.TurnID] = true
	s.cleared = false
	s.history = append(s.history, Exchange{
		Epoch:         pending.Epoch,
		TurnID:        pending.TurnID,
		UserText:      pending.UserText,
		AssistantText: pending.AssistantText,
	})
	if len(s.history) > MaxSessionHistory {
		s.history = s.history[len(s.history)-MaxSessionHistory:]
	}
	s.historyVersion++

	if e.cfg.F1Enabled {
		_, _ = s.f1Mem.AckTurn(pending.Epoch, pending.TurnID, false)
	}

	// Update recorded telemetry ACK timestamp if present.
	ackNS := e.clock.NowNS()
	tk := turnKey{sessionID: req.SessionID, turnID: req.TurnID}
	e.mu.Lock()
	if tel, exists := e.telemetryByTK[tk]; exists {
		tel.AckNS = tsPtr(ackNS)
		e.telemetryByTK[tk] = tel
	}
	e.mu.Unlock()

	return AckResponse{Committed: true, Duplicate: false}, nil
}

func (e *Engine) recordTelemetry(tk turnKey, tel TurnTelemetry) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.telemetryByTK[tk] = tel
	e.telemetryLog = append(e.telemetryLog, tel)
}

// LastTelemetry returns the redacted telemetry recorded for (sessionID, turnID).
func (e *Engine) LastTelemetry(sessionID, turnID string) (TurnTelemetry, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	t, ok := e.telemetryByTK[turnKey{sessionID: sessionID, turnID: turnID}]
	return t, ok
}

// AllTelemetry returns a copy of all redacted turn telemetry records.
func (e *Engine) AllTelemetry() []TurnTelemetry {
	e.mu.RLock()
	defer e.mu.RUnlock()
	cp := make([]TurnTelemetry, len(e.telemetryLog))
	copy(cp, e.telemetryLog)
	return cp
}

func copyIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
