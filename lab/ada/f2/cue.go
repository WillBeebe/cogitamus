package f2

import (
	"math"
)

// UIStatus represents the user-visible microphone readiness state.
type UIStatus string

const (
	StatusIdle              UIStatus = ""
	StatusStartingMic       UIStatus = "Starting microphone…"
	StatusPermissionPending UIStatus = "Waiting for microphone permission — check the browser prompt"
	StatusListening         UIStatus = "Listening — speak now"
	StatusTimeoutRetry      UIStatus = "Microphone did not start in time — tap to retry"
	StatusPermissionDenied  UIStatus = "Microphone access denied"
	StatusError             UIStatus = "Microphone unavailable"
	StatusCanceled          UIStatus = "Canceled"
)

// AccessibleEvent records an ARIA-live status transition for assistive tech.
type AccessibleEvent struct {
	TimestampNS int64    `json:"timestamp_ns"`
	Epoch       uint64   `json:"epoch"`
	Status      UIStatus `json:"status"`
	Politeness  string   `json:"politeness"` // "polite" or "assertive"
}

// CueConfig configures the visual status and optional short quiet ready tone.
// Defaults to visual-only until speaker echo tests pass.
type CueConfig struct {
	ReadyToneEnabled bool    `json:"ready_tone_enabled"`
	ReadyToneMuted   bool    `json:"ready_tone_muted"`
	ToneFreqHz       float64 `json:"tone_freq_hz"`
	ToneDurationMS   int     `json:"tone_duration_ms"`
	ToneRampMS       int     `json:"tone_ramp_ms"`
	ToneAmplitude    float32 `json:"tone_amplitude"`
}

// DefaultCueConfig returns the safe F2 default: visual-only, with quiet gentle-ramp
// tone parameters ready if explicitly enabled and unmuted.
func DefaultCueConfig() CueConfig {
	return CueConfig{
		ReadyToneEnabled: false,
		ReadyToneMuted:   false,
		ToneFreqHz:       880.0,
		ToneDurationMS:   50,
		ToneRampMS:       12,
		ToneAmplitude:    0.015,
	}
}

// CueController manages synchronous tap feedback, permission prompts,
// confirmed "Listening — speak now" transition, live meter gating, accessible
// announcements, and optional quiet ready tone playback.
type CueController struct {
	cfg                         CueConfig
	status                      UIStatus
	activeEpoch                 uint64
	activeTurn                  bool
	canceled                    bool
	permissionDenied            bool
	cancelUsable                bool
	liveMeterActive             bool
	lastMeterLevel              float64
	retryAvailable              bool
	readyTonePlayed             bool
	readyToneCount              int
	lastToneOnsetNS             *int64
	cueExcludedFromReplyMetrics bool
	accessibleEvents            []AccessibleEvent
}

// NewCueController creates a cue controller initialized to StatusIdle.
func NewCueController(cfg CueConfig) *CueController {
	if cfg.ToneFreqHz <= 0 {
		cfg.ToneFreqHz = DefaultCueConfig().ToneFreqHz
	}
	if cfg.ToneDurationMS <= 0 {
		cfg.ToneDurationMS = DefaultCueConfig().ToneDurationMS
	}
	if cfg.ToneRampMS <= 0 {
		cfg.ToneRampMS = DefaultCueConfig().ToneRampMS
	}
	if cfg.ToneAmplitude <= 0 {
		cfg.ToneAmplitude = DefaultCueConfig().ToneAmplitude
	}
	return &CueController{
		cfg:                         cfg,
		status:                      StatusIdle,
		cueExcludedFromReplyMetrics: true,
	}
}

// Config returns the current cue configuration.
func (c *CueController) Config() CueConfig { return c.cfg }

// Status returns the current visible status string.
func (c *CueController) Status() UIStatus { return c.status }

// CancelUsable reports whether the Cancel control is active.
func (c *CueController) CancelUsable() bool { return c.cancelUsable }

// LiveMeterActive reports whether the live microphone level meter is visible.
func (c *CueController) LiveMeterActive() bool { return c.liveMeterActive }

// LastMeterLevel returns the most recent accepted meter RMS value.
func (c *CueController) LastMeterLevel() float64 { return c.lastMeterLevel }

// RetryAvailable reports whether a retry affordance is shown.
func (c *CueController) RetryAvailable() bool { return c.retryAvailable }

// ReadyTonePlayed reports whether the optional ready tone played on the current turn.
func (c *CueController) ReadyTonePlayed() bool { return c.readyTonePlayed }

// ReadyToneCount returns total ready tones played across the session.
func (c *CueController) ReadyToneCount() int { return c.readyToneCount }

// SetReadyToneEnabled enables or disables the optional ready tone.
func (c *CueController) SetReadyToneEnabled(enabled bool) { c.cfg.ReadyToneEnabled = enabled }

// SetReadyToneMuted toggles the visible mute control for the ready tone.
func (c *CueController) SetReadyToneMuted(muted bool) { c.cfg.ReadyToneMuted = muted }

// AccessibleEvents returns a copy of all emitted accessible status announcements.
func (c *CueController) AccessibleEvents() []AccessibleEvent {
	out := make([]AccessibleEvent, len(c.accessibleEvents))
	copy(out, c.accessibleEvents)
	return out
}

// OnTap synchronously transitions to "Starting microphone…" with Cancel usable.
func (c *CueController) OnTap(nowNS int64, epoch uint64) {
	c.activeEpoch = epoch
	c.activeTurn = true
	c.canceled = false
	c.permissionDenied = false
	c.cancelUsable = true
	c.liveMeterActive = false
	c.lastMeterLevel = 0
	c.retryAvailable = false
	c.readyTonePlayed = false
	c.lastToneOnsetNS = nil
	c.setStatus(nowNS, epoch, StatusStartingMic, "polite")
}

// OnPermissionPending explains the browser permission prompt while keeping Cancel usable.
func (c *CueController) OnPermissionPending(nowNS int64, epoch uint64) {
	if epoch != c.activeEpoch || !c.activeTurn || c.canceled {
		return
	}
	c.cancelUsable = true
	c.liveMeterActive = false
	c.setStatus(nowNS, epoch, StatusPermissionPending, "polite")
}

// OnPermissionDenied transitions to denied state and guarantees no ready tone plays.
func (c *CueController) OnPermissionDenied(nowNS int64, epoch uint64) {
	if epoch != c.activeEpoch {
		return
	}
	c.permissionDenied = true
	c.activeTurn = false
	c.cancelUsable = false
	c.liveMeterActive = false
	c.retryAvailable = true
	c.setStatus(nowNS, epoch, StatusPermissionDenied, "assertive")
}

// OnCancel cancels the active turn and guarantees no ready tone plays.
func (c *CueController) OnCancel(nowNS int64, epoch uint64) {
	if epoch != c.activeEpoch {
		return
	}
	c.canceled = true
	c.activeTurn = false
	c.cancelUsable = false
	c.liveMeterActive = false
	c.retryAvailable = false
	c.setStatus(nowNS, epoch, StatusCanceled, "polite")
}

// OnTimeout handles bounded startup timeout and exposes a retry control.
func (c *CueController) OnTimeout(nowNS int64, epoch uint64) {
	if epoch != c.activeEpoch || c.canceled {
		return
	}
	c.activeTurn = false
	c.cancelUsable = false
	c.liveMeterActive = false
	c.retryAvailable = true
	c.setStatus(nowNS, epoch, StatusTimeoutRetry, "assertive")
}

// OnDeviceError handles device errors, permission loss, or route failure.
func (c *CueController) OnDeviceError(nowNS int64, epoch uint64) {
	if epoch != c.activeEpoch {
		return
	}
	c.activeTurn = false
	c.cancelUsable = false
	c.liveMeterActive = false
	c.retryAvailable = true
	c.setStatus(nowNS, epoch, StatusError, "assertive")
}

// OnReadyConfirmed gates transition to "Listening — speak now", live meter,
// accessible status announcement, and optional quiet ready tone via Fari policy.
// A delayed callback with a stale epoch is rejected and cannot relight Listening.
func (c *CueController) OnReadyConfirmed(nowNS int64, epoch uint64, captureLive bool) (visualCueNS int64, audibleCueNS *int64, shown bool) {
	epochMatch := epoch == c.activeEpoch
	if !CanShowListening(true, c.canceled, c.permissionDenied, epochMatch, c.activeTurn) {
		return 0, nil, false
	}
	c.liveMeterActive = true
	c.cancelUsable = true
	c.setStatus(nowNS, epoch, StatusListening, "polite")
	visualCueNS = nowNS

	if CanPlayReadyTone(c.cfg.ReadyToneEnabled, c.cfg.ReadyToneMuted, true, captureLive, c.canceled, c.permissionDenied, epochMatch) {
		c.readyTonePlayed = true
		c.readyToneCount++
		c.lastToneOnsetNS = Timestamp(nowNS)
		audibleCueNS = Timestamp(nowNS)
	}
	return visualCueNS, audibleCueNS, true
}

// OnBaselinePrematureListening models the historical Ada 06 path where the UI
// showed "Listening" immediately on graph connect before frames were verified.
func (c *CueController) OnBaselinePrematureListening(nowNS int64, epoch uint64) bool {
	if epoch != c.activeEpoch || !c.activeTurn || c.canceled || c.permissionDenied {
		return false
	}
	c.liveMeterActive = true
	c.setStatus(nowNS, epoch, StatusListening, "polite")
	return true
}

// OnMeterSample updates the live meter only when actively listening on the current epoch.
func (c *CueController) OnMeterSample(_ int64, epoch uint64, rms float64) bool {
	if epoch != c.activeEpoch || !c.liveMeterActive || c.status != StatusListening {
		return false
	}
	c.lastMeterLevel = rms
	return true
}

// OnTurnEnd clears active listening state at normal turn completion.
func (c *CueController) OnTurnEnd(nowNS int64, epoch uint64) {
	if epoch != c.activeEpoch {
		return
	}
	c.activeTurn = false
	c.liveMeterActive = false
	c.cancelUsable = false
	c.setStatus(nowNS, epoch, StatusIdle, "polite")
}

// ReadyToneSamples synthesizes the short, quiet, gentle-ramp ready tone at sampleRate.
func (c *CueController) ReadyToneSamples(sampleRate int) []float32 {
	return SynthesizeReadyTone(c.cfg, sampleRate)
}

// ReplyMetricsLatencyMS computes reply latency strictly from speechEndNS to
// replyStartNS, explicitly excluding ready-cue duration and cue onset.
func (c *CueController) ReplyMetricsLatencyMS(speechEndNS, replyStartNS int64) float64 {
	if replyStartNS < speechEndNS {
		return 0
	}
	return float64(replyStartNS-speechEndNS) / 1e6
}

func (c *CueController) setStatus(nowNS int64, epoch uint64, st UIStatus, politeness string) {
	if c.status == st && st != StatusStartingMic {
		return
	}
	c.status = st
	c.accessibleEvents = append(c.accessibleEvents, AccessibleEvent{
		TimestampNS: nowNS,
		Epoch:       epoch,
		Status:      st,
		Politeness:  politeness,
	})
}

// SynthesizeReadyTone produces a short, quiet sinusoid with a gentle raised-cosine
// fade-in and fade-out ramp so there are zero onset/offset clicks.
func SynthesizeReadyTone(cfg CueConfig, sampleRate int) []float32 {
	if sampleRate <= 0 {
		sampleRate = 48000
	}
	n := sampleRate * cfg.ToneDurationMS / 1000
	if n <= 0 {
		return nil
	}
	ramp := sampleRate * cfg.ToneRampMS / 1000
	if ramp*2 > n {
		ramp = n / 2
	}
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		env := 1.0
		if ramp > 0 && i < ramp {
			env = 0.5 * (1.0 - math.Cos(math.Pi*float64(i)/float64(ramp)))
		} else if ramp > 0 && i >= n-ramp {
			rem := n - 1 - i
			env = 0.5 * (1.0 - math.Cos(math.Pi*float64(rem)/float64(ramp)))
		}
		t := float64(i) / float64(sampleRate)
		out[i] = float32(float64(cfg.ToneAmplitude) * env * math.Sin(2.0*math.Pi*cfg.ToneFreqHz*t))
	}
	return out
}
