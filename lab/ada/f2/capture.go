package f2

import (
	"fmt"
)

// CaptureMode distinguishes the historical Ada 06 sequential startup path
// from the decoupled F2 readiness-verified startup path.
type CaptureMode string

const (
	ModeBaselineAda06 CaptureMode = "baseline_ada06"
	ModeF2            CaptureMode = "f2"
)

// ProcessorKind identifies the Web Audio capture backend.
type ProcessorKind string

const (
	ProcessorAudioWorklet    ProcessorKind = "audio_worklet"
	ProcessorScriptProcessor ProcessorKind = "script_processor"
)

// LifecycleEvent enumerates page, permission, route, and user teardown triggers.
type LifecycleEvent string

const (
	EventEnd            LifecycleEvent = "end"
	EventTabHidden      LifecycleEvent = "tab_hidden"
	EventNavigation     LifecycleEvent = "navigation"
	EventRouteChange    LifecycleEvent = "route_change"
	EventPermissionLoss LifecycleEvent = "permission_loss"
	EventDeviceError    LifecycleEvent = "device_error"
	EventCancel         LifecycleEvent = "cancel"
)

// CaptureConfig controls capture startup, buffering, handshake, and lifecycle rules.
type CaptureConfig struct {
	Mode                CaptureMode     `json:"mode"`
	Category            StartupCategory `json:"category"`
	Processor           ProcessorKind   `json:"processor"`
	SampleRate          int             `json:"sample_rate"`
	FrameDurationMS     int             `json:"frame_duration_ms"`
	OnsetMarginMS       int             `json:"onset_margin_ms"`
	TurnLimitMS         int             `json:"turn_limit_ms"`
	StartupTimeoutMS    int             `json:"startup_timeout_ms"`
	ConfirmFrames       int             `json:"confirm_frames"`
	ProlongedZeroFrames int             `json:"prolonged_zero_frames"`
	ContinuousMode      bool            `json:"continuous_mode"`
	ContinuousConsent   bool            `json:"continuous_consent"`
	Cue                 CueConfig       `json:"cue"`
}

// DefaultCaptureConfig returns the recommended F2 configuration:
// AudioWorklet at 48 kHz, 20 ms frames, 220 ms onset margin, 20 s turn limit,
// 3 s bounded startup timeout, 2-frame handshake, and visual-only cue.
func DefaultCaptureConfig() CaptureConfig {
	return CaptureConfig{
		Mode:                ModeF2,
		Category:            StartupAlreadyGranted,
		Processor:           ProcessorAudioWorklet,
		SampleRate:          48000,
		FrameDurationMS:     20,
		OnsetMarginMS:       220,
		TurnLimitMS:         20000,
		StartupTimeoutMS:    3000,
		ConfirmFrames:       2,
		ProlongedZeroFrames: 10,
		Cue:                 DefaultCueConfig(),
	}
}

// StartupDelays injects independent millisecond delays at each startup stage.
type StartupDelays struct {
	PermissionMS    int `json:"permission_ms"`
	AudioContextMS  int `json:"audio_context_ms"`
	OutputMonitorMS int `json:"output_monitor_ms"`
	WorkletMS       int `json:"worklet_ms"`
	UnmuteMS        int `json:"unmute_ms"`
	FirstFrameMS    int `json:"first_frame_ms"`
	NetworkDelayMS  int `json:"network_delay_ms"`
}

// AudioContext models a browser AudioContext with per-context module reuse.
type AudioContext struct {
	ID                string
	Running           bool
	RegisteredModules map[ProcessorKind]bool
	ModuleLoadCount   int
}

// NewAudioContext creates a fresh suspended AudioContext.
func NewAudioContext(id string) *AudioContext {
	return &AudioContext{
		ID:                id,
		RegisteredModules: make(map[ProcessorKind]bool),
	}
}

// MediaTrack models a browser MediaStreamTrack with explicit stop tracking.
type MediaTrack struct {
	ID          string
	Epoch       uint64
	Live        bool
	Enabled     bool
	Muted       bool
	Stopped     bool
	CreatedAtNS int64
	StoppedAtNS *int64
}

// Stop releases the underlying microphone track.
func (t *MediaTrack) Stop(nowNS int64) {
	if t == nil || t.Stopped {
		return
	}
	t.Stopped = true
	t.Live = false
	t.StoppedAtNS = Timestamp(nowNS)
}

// InputFrame represents one delivered audio callback buffer from AudioWorklet
// or ScriptProcessor.
type InputFrame struct {
	Epoch       uint64
	TurnID      uint64
	TimestampNS int64
	SampleRate  int
	Samples     []float32
}

// CaptureSession drives both the historical Ada 06 baseline and F2 capture
// startup, handshake, buffering, cue integration, and lifecycle cleanup.
type CaptureSession struct {
	cfg      CaptureConfig
	ctx      *AudioContext
	cue      *CueController
	epoch    uint64
	turnID   uint64
	trace    Trace
	active   bool
	ready    bool
	stuck    bool
	canceled bool
	denied   bool

	tapNS              int64
	turnClockStartNS   *int64
	graphConnected     bool
	moduleLoadedInTurn bool
	permissionResolved bool
	outputMonitorDone  bool
	reusedTrack        bool

	currentTrack *MediaTrack
	allTracks    []*MediaTrack
	trackSeq     int

	hasLastFrameTS     bool
	lastFrameTS        int64
	confirmedFrames    int
	consecutiveZeros   int
	hasAnyNonZero      bool
	prolongedZeroStall bool

	samples             []float32
	preRollSamples      []float32
	speechStarted       bool
	betweenTurnRetained int
	activeMicIndicator  bool

	prematureListeningCount int
}

// NewCaptureSession creates a new idle capture session with zero pre-click capture.
func NewCaptureSession(cfg CaptureConfig, ctx *AudioContext) *CaptureSession {
	if cfg.SampleRate <= 0 {
		cfg.SampleRate = 48000
	}
	if cfg.FrameDurationMS <= 0 {
		cfg.FrameDurationMS = 20
	}
	if cfg.OnsetMarginMS <= 0 {
		cfg.OnsetMarginMS = 220
	}
	if cfg.TurnLimitMS <= 0 {
		cfg.TurnLimitMS = 20000
	}
	if cfg.StartupTimeoutMS <= 0 {
		cfg.StartupTimeoutMS = 3000
	}
	if cfg.ConfirmFrames <= 0 {
		cfg.ConfirmFrames = 2
	}
	if cfg.ProlongedZeroFrames <= 0 {
		cfg.ProlongedZeroFrames = 10
	}
	if cfg.Mode == "" {
		cfg.Mode = ModeF2
	}
	if cfg.Processor == "" {
		cfg.Processor = ProcessorAudioWorklet
	}
	if cfg.Category == "" {
		cfg.Category = StartupAlreadyGranted
	}
	if ctx == nil {
		ctx = NewAudioContext("default")
	}
	return &CaptureSession{
		cfg: cfg,
		ctx: ctx,
		cue: NewCueController(cfg.Cue),
	}
}

func (s *CaptureSession) Config() CaptureConfig           { return s.cfg }
func (s *CaptureSession) Epoch() uint64                   { return s.epoch }
func (s *CaptureSession) TurnID() uint64                  { return s.turnID }
func (s *CaptureSession) Cue() *CueController             { return s.cue }
func (s *CaptureSession) Trace() Trace                    { return s.trace }
func (s *CaptureSession) IsReady() bool                   { return s.ready }
func (s *CaptureSession) IsStuck() bool                   { return s.stuck }
func (s *CaptureSession) ActiveMicIndicator() bool        { return s.activeMicIndicator }
func (s *CaptureSession) PrematureListeningCount() int    { return s.prematureListeningCount }
func (s *CaptureSession) BetweenTurnSamplesRetained() int { return s.betweenTurnRetained }
func (s *CaptureSession) ProlongedZeroStall() bool        { return s.prolongedZeroStall }

// AllTracks returns every track ever acquired during this session.
func (s *CaptureSession) AllTracks() []*MediaTrack {
	out := make([]*MediaTrack, len(s.allTracks))
	copy(out, s.allTracks)
	return out
}

// ActiveTracks returns tracks that are still live / unstopped.
func (s *CaptureSession) ActiveTracks() []*MediaTrack {
	var out []*MediaTrack
	for _, tr := range s.allTracks {
		if !tr.Stopped {
			out = append(out, tr)
		}
	}
	return out
}

// LeakedTrackCount returns the count of unstopped tracks.
func (s *CaptureSession) LeakedTrackCount() int {
	return len(s.ActiveTracks())
}

// CapturedSamples returns a copy of buffered turn PCM samples.
func (s *CaptureSession) CapturedSamples() []float32 {
	out := make([]float32, len(s.samples))
	copy(out, s.samples)
	return out
}

// PreRollSamples returns a copy of the retained pre-roll margin samples.
func (s *CaptureSession) PreRollSamples() []float32 {
	out := make([]float32, len(s.preRollSamples))
	copy(out, s.preRollSamples)
	return out
}

// EffectiveTurnElapsedMS returns elapsed active turn duration in milliseconds,
// keeping silent startup wait completely separate from the 20-second turn limit.
func (s *CaptureSession) EffectiveTurnElapsedMS(nowNS int64) float64 {
	if s.turnClockStartNS == nil || nowNS < *s.turnClockStartNS {
		return 0
	}
	return float64(nowNS-*s.turnClockStartNS) / 1e6
}

// TurnLimitRemainingMS returns remaining turn budget in milliseconds.
func (s *CaptureSession) TurnLimitRemainingMS(nowNS int64) float64 {
	rem := float64(s.cfg.TurnLimitMS) - s.EffectiveTurnElapsedMS(nowNS)
	if rem < 0 {
		return 0
	}
	return rem
}

// Tap begins capture strictly under a user gesture (zero pre-click capture).
// Synchronously transitions UI to "Starting microphone…" with Cancel usable.
func (s *CaptureSession) Tap(nowNS int64, delays StartupDelays, permissionGranted bool) error {
	if nowNS < 0 {
		return fmt.Errorf("negative gesture timestamp %d", nowNS)
	}
	s.epoch++
	s.turnID++
	s.active = true
	s.ready = false
	s.stuck = false
	s.canceled = false
	s.denied = false
	s.tapNS = nowNS
	s.turnClockStartNS = nil
	s.graphConnected = false
	s.moduleLoadedInTurn = false
	s.permissionResolved = false
	s.outputMonitorDone = false
	s.reusedTrack = false
	s.hasLastFrameTS = false
	s.lastFrameTS = 0
	s.confirmedFrames = 0
	s.consecutiveZeros = 0
	s.hasAnyNonZero = false
	s.prolongedZeroStall = false
	s.samples = nil
	s.preRollSamples = nil
	s.speechStarted = false

	s.trace = Trace{
		Category:      s.cfg.Category,
		Mode:          s.cfg.Mode,
		Processor:     s.cfg.Processor,
		SampleRate:    s.cfg.SampleRate,
		Epoch:         s.epoch,
		TurnID:        s.turnID,
		UserGestureNS: Timestamp(nowNS),
		TapFeedbackNS: Timestamp(nowNS),
	}

	// Synchronous visual feedback on tap with Cancel usable.
	s.cue.OnTap(nowNS, s.epoch)

	// Continuous reopen: reuse existing live consented track if present.
	if s.cfg.Mode == ModeF2 && s.cfg.ContinuousMode && s.cfg.ContinuousConsent && s.currentTrack != nil && !s.currentTrack.Stopped && s.currentTrack.Live {
		s.reusedTrack = true
		s.currentTrack.Epoch = s.epoch
		s.permissionResolved = true
		s.trace.PermissionRequestedNS = Timestamp(nowNS)
		s.trace.PermissionResolvedNS = Timestamp(nowNS)
		s.activeMicIndicator = true
	} else if s.cfg.Mode == ModeF2 {
		// Under the same user gesture, request permission promptly (concurrent with resume & module prep).
		s.trace.PermissionRequestedNS = Timestamp(nowNS)
	}

	// Advance zero-delay milestones immediately at tap time if applicable.
	s.AdvanceStartup(nowNS, delays, permissionGranted)
	return nil
}

// ExpectedGraphConnectNS returns the monotonic timestamp at which the audio
// capture graph becomes connected under the configured mode and delays.
func (s *CaptureSession) ExpectedGraphConnectNS(delays StartupDelays) int64 {
	const ms = int64(1_000_000)
	if s.cfg.Mode == ModeBaselineAda06 {
		// Historical Ada 06: sequential startAudio(ctx + outputMonitor) -> getUserMedia -> worklet.
		total := int64(delays.AudioContextMS+delays.OutputMonitorMS+delays.PermissionMS+delays.WorkletMS) * ms
		return s.tapNS + total
	}
	// F2: concurrent AudioContext.resume, getUserMedia, input processor prep.
	// Decoupled from optional output monitor and never gated on network.
	ctxDone := s.tapNS
	if !s.ctx.Running {
		ctxDone += int64(delays.AudioContextMS) * ms
	}
	permDone := s.tapNS
	if !s.reusedTrack {
		permDone += int64(delays.PermissionMS) * ms
	}
	modDone := s.tapNS
	if !s.ctx.RegisteredModules[s.cfg.Processor] {
		modDone += int64(delays.WorkletMS) * ms
	}
	return max(ctxDone, max(permDone, modDone))
}

// ExpectedTrackUnmuteNS returns when the acquired track becomes unmuted.
func (s *CaptureSession) ExpectedTrackUnmuteNS(delays StartupDelays) int64 {
	const ms = int64(1_000_000)
	if s.reusedTrack {
		return s.tapNS
	}
	if s.cfg.Mode == ModeBaselineAda06 {
		permDone := s.tapNS + int64(delays.AudioContextMS+delays.OutputMonitorMS+delays.PermissionMS)*ms
		return permDone + int64(delays.UnmuteMS)*ms
	}
	permDone := s.tapNS + int64(delays.PermissionMS)*ms
	return permDone + int64(delays.UnmuteMS)*ms
}

// AdvanceStartup steps the deterministic startup state machine to nowNS.
func (s *CaptureSession) AdvanceStartup(nowNS int64, delays StartupDelays, permissionGranted bool) {
	if !s.active || s.canceled || s.denied {
		return
	}
	const ms = int64(1_000_000)
	elapsedMS := int((nowNS - s.tapNS) / ms)

	// Bounded permission/device timeout in F2.
	if s.cfg.Mode == ModeF2 && ShouldTimeoutStartup(elapsedMS, s.cfg.StartupTimeoutMS, s.ready, s.canceled) {
		s.releaseAllTracks(nowNS)
		s.samples = nil
		s.preRollSamples = nil
		s.active = false
		s.stuck = false
		s.cue.OnTimeout(nowNS, s.epoch)
		return
	}

	if s.cfg.Mode == ModeBaselineAda06 {
		s.advanceBaseline(nowNS, delays, permissionGranted)
		return
	}
	s.advanceF2(nowNS, delays, permissionGranted)
}

func (s *CaptureSession) advanceBaseline(nowNS int64, delays StartupDelays, permissionGranted bool) {
	const ms = int64(1_000_000)
	// Step 1: startAudio() waits for AudioContext + output monitor.
	startAudioDone := s.tapNS + int64(delays.AudioContextMS+delays.OutputMonitorMS)*ms
	if nowNS >= startAudioDone {
		s.ctx.Running = true
		s.outputMonitorDone = true
		if s.trace.AudioContextRunningNS == nil {
			s.trace.AudioContextRunningNS = Timestamp(startAudioDone)
		}
		if s.trace.PermissionRequestedNS == nil {
			s.trace.PermissionRequestedNS = Timestamp(startAudioDone)
		}
	} else {
		return
	}

	// Step 2: getUserMedia() sequentially after startAudio().
	permDone := startAudioDone + int64(delays.PermissionMS)*ms
	if nowNS < permDone {
		return
	}
	if !permissionGranted {
		s.denied = true
		s.active = false
		s.cue.OnPermissionDenied(permDone, s.epoch)
		return
	}
	if !s.permissionResolved {
		s.permissionResolved = true
		s.trace.PermissionResolvedNS = Timestamp(permDone)
		s.acquireTrack(permDone, delays.UnmuteMS > 0)
	}

	// Track unmute timing.
	unmuteAt := permDone + int64(delays.UnmuteMS)*ms
	if s.currentTrack != nil && nowNS >= unmuteAt && s.currentTrack.Muted {
		s.currentTrack.Muted = false
		s.trace.TrackUnmutedNS = Timestamp(unmuteAt)
	} else if s.currentTrack != nil && !s.currentTrack.Muted && s.trace.TrackUnmutedNS == nil {
		s.trace.TrackUnmutedNS = Timestamp(permDone)
	}

	// Step 3: worklet/processor setup sequentially after getUserMedia().
	modDone := permDone + int64(delays.WorkletMS)*ms
	if nowNS < modDone {
		return
	}
	if !s.moduleLoadedInTurn {
		s.moduleLoadedInTurn = true
		s.ctx.RegisteredModules[s.cfg.Processor] = true
		s.ctx.ModuleLoadCount++
		s.trace.InputModuleReadyNS = Timestamp(modDone)
	}

	// Step 4: graph connected -> Baseline Ada 06 declares "Listening" IMMEDIATELY
	// without verifying track unmute or frame arrival!
	if !s.graphConnected {
		s.graphConnected = true
		s.trace.GraphConnectedNS = Timestamp(modDone)
		if s.cue.OnBaselinePrematureListening(modDone, s.epoch) {
			s.trace.VisualReadyCueNS = Timestamp(modDone)
			// Premature whenever no verified frames have arrived yet!
			if s.trace.FirstVerifiedFrameNS == nil {
				s.prematureListeningCount++
			}
			s.turnClockStartNS = Timestamp(modDone)
		}
	}
}

func (s *CaptureSession) advanceF2(nowNS int64, delays StartupDelays, permissionGranted bool) {
	const ms = int64(1_000_000)

	// 1. AudioContext.resume runs concurrently from tap.
	ctxDone := s.tapNS
	if !s.ctx.Running {
		ctxDone = s.tapNS + int64(delays.AudioContextMS)*ms
	}
	if nowNS >= ctxDone {
		s.ctx.Running = true
		if s.trace.AudioContextRunningNS == nil {
			s.trace.AudioContextRunningNS = Timestamp(ctxDone)
		}
	}

	// 2. Input processor module prep runs concurrently; reuses registered module per context!
	var modDone int64
	if s.ctx.RegisteredModules[s.cfg.Processor] {
		modDone = s.tapNS
		if s.trace.InputModuleReadyNS == nil {
			s.trace.InputModuleReadyNS = Timestamp(modDone)
		}
		s.moduleLoadedInTurn = true
	} else {
		modDone = s.tapNS + int64(delays.WorkletMS)*ms
		if nowNS >= modDone && !s.moduleLoadedInTurn {
			s.moduleLoadedInTurn = true
			s.ctx.RegisteredModules[s.cfg.Processor] = true
			s.ctx.ModuleLoadCount++
			s.trace.InputModuleReadyNS = Timestamp(modDone)
		}
	}

	// 3. Permission request runs concurrently from tap.
	permDone := s.tapNS
	if !s.reusedTrack {
		permDone = s.tapNS + int64(delays.PermissionMS)*ms
	}
	if !s.permissionResolved {
		if nowNS < permDone {
			if (s.cfg.Category == StartupFirstPermission || delays.PermissionMS >= 100) && nowNS > s.tapNS {
				s.cue.OnPermissionPending(nowNS, s.epoch)
			}
		} else {
			if !permissionGranted {
				s.denied = true
				s.active = false
				s.releaseAllTracks(permDone)
				s.cue.OnPermissionDenied(permDone, s.epoch)
				return
			}
			s.permissionResolved = true
			s.trace.PermissionResolvedNS = Timestamp(permDone)
			s.acquireTrack(permDone, delays.UnmuteMS > 0)
			// Restore "Starting microphone…" while waiting for unmute/frames.
			if s.cue.Status() == StatusPermissionPending {
				s.cue.OnTap(permDone, s.epoch)
			}
		}
	}

	// 4. Track unmute progression.
	if s.currentTrack != nil {
		unmuteAt := permDone + int64(delays.UnmuteMS)*ms
		if s.reusedTrack {
			unmuteAt = s.tapNS
		}
		if nowNS >= unmuteAt {
			s.currentTrack.Muted = false
			if s.trace.TrackUnmutedNS == nil {
				s.trace.TrackUnmutedNS = Timestamp(unmuteAt)
			}
		}
	}

	// 5. Graph connection happens as soon as ctx running + perm resolved + module ready.
	// Note: NEVER gated on OutputMonitorMS or NetworkDelayMS!
	if !s.graphConnected && s.ctx.Running && s.permissionResolved && s.moduleLoadedInTurn {
		connectAt := max(ctxDone, max(permDone, modDone))
		if nowNS >= connectAt {
			s.graphConnected = true
			s.trace.GraphConnectedNS = Timestamp(connectAt)
		}
	}
}

func (s *CaptureSession) acquireTrack(atNS int64, startMuted bool) {
	s.trackSeq++
	tr := &MediaTrack{
		ID:          fmt.Sprintf("track-%d", s.trackSeq),
		Epoch:       s.epoch,
		Live:        true,
		Enabled:     true,
		Muted:       startMuted,
		CreatedAtNS: atNS,
	}
	s.currentTrack = tr
	s.allTracks = append(s.allTracks, tr)
	s.activeMicIndicator = true
}

// DeliverFrame processes one audio callback buffer from AudioWorklet or ScriptProcessor.
// Returns (accepted, readyNow) where readyNow is true on the exact frame that
// transitions F2 to confirmed readiness.
func (s *CaptureSession) DeliverFrame(frame InputFrame) (accepted bool, readyNow bool) {
	// Continuous mode between-turn drop: drop audio immediately, retain 0 samples.
	if !s.active && ShouldDropBetweenTurnAudio(s.cfg.ContinuousMode, true) {
		return false, false
	}

	// Strict epoch and turn fencing: delayed callbacks from a previous turn
	// can NEVER be accepted or relight "Listening".
	epochMatch := frame.Epoch == s.epoch && frame.TurnID == s.turnID
	if !s.active || s.canceled || s.denied || !epochMatch {
		return false, false
	}
	if !s.graphConnected || s.currentTrack == nil || s.currentTrack.Stopped {
		return false, false
	}

	if s.cfg.Mode == ModeBaselineAda06 {
		return s.deliverBaselineFrame(frame)
	}
	return s.deliverF2Frame(frame)
}

func (s *CaptureSession) deliverBaselineFrame(frame InputFrame) (bool, bool) {
	if s.currentTrack.Muted {
		return false, false
	}
	if s.trace.FirstInputCallbackNS == nil {
		s.trace.FirstInputCallbackNS = Timestamp(frame.TimestampNS)
	}
	// Historical Ada 06 does not preserve pre-roll before voice onset or
	// verify readiness before showing Listening; it only appends frames
	// after speech energy activates VAD, losing leading onset frames.
	rec := RecognizePCM(frame.Samples, frame.SampleRate, s.cfg.Cue)
	if !s.speechStarted {
		if rec.SpeechFrameCount > 0 {
			s.speechStarted = true
			if s.trace.FirstSpeechFrameNS == nil {
				s.trace.FirstSpeechFrameNS = Timestamp(frame.TimestampNS)
			}
			// Drop leading activation frame to model missing pre-roll / late start.
			return true, false
		}
		return true, false
	}
	s.samples = append(s.samples, frame.Samples...)
	if s.trace.FirstCapturedPhonemeNS == nil && rec.SpeechFrameCount > 0 {
		s.trace.FirstCapturedPhonemeNS = Timestamp(frame.TimestampNS)
	}
	return true, false
}

func (s *CaptureSession) deliverF2Frame(frame InputFrame) (bool, bool) {
	if s.trace.FirstInputCallbackNS == nil {
		s.trace.FirstInputCallbackNS = Timestamp(frame.TimestampNS)
	}

	// Verify strictly advancing input timestamps.
	timestampsAdvancing := !s.hasLastFrameTS || frame.TimestampNS > s.lastFrameTS
	if timestampsAdvancing {
		s.hasLastFrameTS = true
		s.lastFrameTS = frame.TimestampNS
	}

	// Immediately buffer samples from frame 1, preserving the configured onset margin
	// (220 ms default, or 400 ms ring comparison option) with zero dropped frames during handshake.
	s.bufferFrame(frame)

	// Check non-zero progression (never a voice amplitude threshold!).
	nonZero := FrameHasNonZeroSignal(frame.Samples)
	if nonZero {
		s.hasAnyNonZero = true
		s.consecutiveZeros = 0
		s.prolongedZeroStall = false
	} else {
		s.consecutiveZeros++
		if IsProlongedZeroStall(s.consecutiveZeros, s.cfg.ProlongedZeroFrames, s.hasAnyNonZero) {
			s.prolongedZeroStall = true
		}
	}

	// Track speech / phoneme milestones (ignoring pure cue echo).
	rec := RecognizePCM(frame.Samples, frame.SampleRate, s.cfg.Cue)
	if rec.SpeechFrameCount > 0 {
		if !s.speechStarted {
			s.speechStarted = true
			s.trace.FirstSpeechFrameNS = Timestamp(frame.TimestampNS)
		}
		if s.trace.FirstCapturedPhonemeNS == nil {
			s.trace.FirstCapturedPhonemeNS = Timestamp(frame.TimestampNS)
		}
	}

	// First-frame handshake (both AudioWorklet and ScriptProcessor fallback).
	if !s.ready {
		if s.currentTrack.Live && s.currentTrack.Enabled && !s.currentTrack.Muted && s.ctx.Running && timestampsAdvancing && nonZero {
			s.confirmedFrames++
		}
		if CanConfirmReady(
			s.currentTrack.Live,
			s.currentTrack.Enabled,
			!s.currentTrack.Muted,
			s.ctx.Running,
			timestampsAdvancing,
			s.confirmedFrames,
			s.cfg.ConfirmFrames,
			s.hasAnyNonZero,
			s.canceled,
			true,
		) {
			s.ready = true
			s.trace.FirstVerifiedFrameNS = Timestamp(frame.TimestampNS)
			// Turn 20-second limit starts ONLY after readiness, excluding silent startup wait!
			s.turnClockStartNS = Timestamp(frame.TimestampNS)
			visNS, audNS, shown := s.cue.OnReadyConfirmed(frame.TimestampNS, s.epoch, true)
			if shown {
				s.trace.VisualReadyCueNS = Timestamp(visNS)
				s.trace.AudibleCueOnsetNS = audNS
			}
			s.cue.OnMeterSample(frame.TimestampNS, s.epoch, FrameRMS(frame.Samples))
			return true, true
		}
		return true, false
	}

	// Already ready: update live meter.
	s.cue.OnMeterSample(frame.TimestampNS, s.epoch, FrameRMS(frame.Samples))
	return true, false
}

func (s *CaptureSession) bufferFrame(frame InputFrame) {
	marginSamples := s.cfg.SampleRate * s.cfg.OnsetMarginMS / 1000
	if !s.speechStarted {
		// Retain frames from frame 1 in the onset ring up to OnsetMarginMS.
		s.preRollSamples = append(s.preRollSamples, frame.Samples...)
		if marginSamples > 0 && len(s.preRollSamples) > marginSamples {
			excess := len(s.preRollSamples) - marginSamples
			if excess > 0 {
				s.preRollSamples = append([]float32(nil), s.preRollSamples[excess:]...)
			}
		}
		s.samples = append([]float32(nil), s.preRollSamples...)
		return
	}
	s.samples = append(s.samples, frame.Samples...)
}

// DeliverLateTrack handles a permission resolution arriving after cancel,
// epoch change, or session end. Stops the late track immediately.
func (s *CaptureSession) DeliverLateTrack(track *MediaTrack, nowNS int64) (stopped bool) {
	if track == nil {
		return false
	}
	s.allTracks = append(s.allTracks, track)
	if ShouldStopLateTrack(s.canceled, track.Epoch == s.epoch, s.active) {
		track.Stop(nowNS)
		return true
	}
	return false
}

// CompleteTurn finishes the current turn cleanly.
// Stops tracks for single turns (and unconsented continuous mode).
// Keeps the live track with visible active-mic indicator ONLY in explicitly
// consented continuous mode, while dropping turn/between-turn audio immediately.
func (s *CaptureSession) CompleteTurn(nowNS int64) {
	s.active = false
	s.ready = false
	s.samples = nil
	s.preRollSamples = nil
	s.betweenTurnRetained = 0

	if ShouldReleaseTracks(true, s.cfg.ContinuousMode, s.cfg.ContinuousConsent, false, false, false, false, false, false, false) {
		s.releaseAllTracks(nowNS)
		s.activeMicIndicator = false
		s.epoch++ // fence any delayed callbacks from completed turn
	} else {
		// Consented continuous mode: keep active-mic indicator visible.
		s.activeMicIndicator = true
	}
	s.cue.OnTurnEnd(nowNS, s.epoch)
}

// HandleLifecycle enforces immediate track and buffer release across End,
// hidden tab, navigation, route change, permission loss, device error, and Cancel.
// Always increments epoch so no delayed callback can ever relight "Listening".
func (s *CaptureSession) HandleLifecycle(ev LifecycleEvent, nowNS int64) {
	release := ShouldReleaseTracks(
		false,
		s.cfg.ContinuousMode,
		s.cfg.ContinuousConsent,
		ev == EventEnd,
		ev == EventTabHidden,
		ev == EventNavigation,
		ev == EventRouteChange,
		ev == EventPermissionLoss,
		ev == EventDeviceError,
		ev == EventCancel,
	)
	if ev == EventCancel {
		s.canceled = true
		s.cue.OnCancel(nowNS, s.epoch)
	} else if ev == EventPermissionLoss || ev == EventDeviceError {
		s.cue.OnDeviceError(nowNS, s.epoch)
	} else {
		s.cue.OnTurnEnd(nowNS, s.epoch)
	}
	s.active = false
	s.ready = false
	s.samples = nil
	s.preRollSamples = nil
	s.betweenTurnRetained = 0
	if release {
		s.releaseAllTracks(nowNS)
		s.activeMicIndicator = false
	}
	// Fence epoch so delayed callbacks from the old turn never relight Listening.
	s.epoch++
}

func (s *CaptureSession) releaseAllTracks(nowNS int64) {
	for _, tr := range s.allTracks {
		tr.Stop(nowNS)
	}
	s.currentTrack = nil
}

// CanSubmitCapturedAudio evaluates the buffered turn PCM through the
// deterministic acoustic recognizer and Fari turn-submission policy.
// Proves cue echo alone cannot submit a turn, appear in ASR, or cancel a preview.
func (s *CaptureSession) CanSubmitCapturedAudio() (canSubmit bool, cancelsPreview bool, recognizedWord string) {
	rec := RecognizePCM(s.samples, s.cfg.SampleRate, s.cfg.Cue)
	canSubmit = CanSubmitTurn(rec.HasUserSpeech, rec.CueEchoOnly, s.ready, s.canceled, true)
	cancelsPreview = rec.HasUserSpeech && !rec.CueEchoOnly
	if canSubmit {
		recognizedWord = rec.Word
	}
	return canSubmit, cancelsPreview, recognizedWord
}
