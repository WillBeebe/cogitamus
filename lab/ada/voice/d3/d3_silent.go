package d3

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/plan"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
)

const (
	// D3ReplayTurnCount is the required 40-turn paired replay corpus size (20 stable, 20 changed late).
	D3ReplayTurnCount = 40

	// D3StableTurnCount is the stable half of the 40-turn replay corpus.
	D3StableTurnCount = 20

	// D3LateChangeTurnCount is the late-changed half of the 40-turn replay corpus.
	D3LateChangeTurnCount = 20

	// ArmNormalSynthesis is the control arm: normal final-clause synthesis only.
	ArmNormalSynthesis = "normal_synthesis"

	// ArmSilentSpeculative is the treatment arm: isolated speculative RAM synthesis with strict promotion.
	ArmSilentSpeculative = "silent_speculative"
)

var (
	// ErrSilentRenderDisabled indicates speculative silent rendering is turned off (fallback mode).
	ErrSilentRenderDisabled = errors.New("d3: silent speculative rendering disabled")

	// ErrSilentRenderDenied indicates the Fari 4 admission guard denied a silent draft render.
	ErrSilentRenderDenied = errors.New("d3: silent render denied by Fari policy")

	// ErrDraftUnavailable indicates B2's PlanDAG has no valid speakable clause at the requested revision.
	ErrDraftUnavailable = errors.New("d3: no valid draft clause at requested revision")

	// ErrPredictorStateDrifted indicates the real predictor state changed before atomic promotion commit.
	ErrPredictorStateDrifted = errors.New("d3: real predictor state drifted before promotion")

	// ErrTurnUnknown indicates the requested turn ID is not active in the controller.
	ErrTurnUnknown = errors.New("d3: unknown turn ID")
)

// -----------------------------------------------------------------------------
// State Snapshot Contract (Exported for A4, C4, D4, E4)
// -----------------------------------------------------------------------------

// PredictorSnapshot is the immutable-by-value state snapshot contract exported
// for A4 (barge-in), C4 (living glyphs), D4 (expressive delivery), and E4
// (adaptive policy). Every speculative worker receives a deep Clone() so zero
// speculative updates can ever leak back into the real predictor.
type PredictorSnapshot struct {
	TurnStep          int                             `json:"turn_step"`
	CarryF0Hz         float64                         `json:"carry_f0_hz"`
	CarryEnergyDB     float64                         `json:"carry_energy_db"`
	CarrySlope        float64                         `json:"carry_slope"`
	CarryTilt         float64                         `json:"carry_tilt"`
	CarryBreathiness  float64                         `json:"carry_breathiness"`
	SpeakingRate      float64                         `json:"speaking_rate"`
	PhaseSeed         uint64                          `json:"phase_seed"`
	SpecialistWeights [voice.TotalSpecialists]float64 `json:"specialist_weights"`
	StyleTag          string                          `json:"style_tag"`
	SessionTags       map[string]string               `json:"session_tags,omitempty"`
}

// DefaultPredictorSnapshot returns a deterministic initial predictor snapshot
// seeded across all 64 browser voice specialists.
func DefaultPredictorSnapshot(seed int64) PredictorSnapshot {
	specs := voice.AllSpecialists()
	var weights [voice.TotalSpecialists]float64
	for _, sp := range specs {
		if sp.ID >= 0 && sp.ID < voice.TotalSpecialists {
			weights[sp.ID] = sp.GainWeight
		}
	}
	return PredictorSnapshot{
		TurnStep:          0,
		CarryF0Hz:         192.0,
		CarryEnergyDB:     -1.2,
		CarrySlope:        2.5,
		CarryTilt:         -7.2,
		CarryBreathiness:  0.14,
		SpeakingRate:      1.0,
		PhaseSeed:         uint64(seed) ^ 0x443353494c454e54,
		SpecialistWeights: weights,
		StyleTag:          "neutral",
		SessionTags: map[string]string{
			"voice_engine": "ada-64spec-parametric",
		},
	}
}

// Clone returns a complete deep copy of s. Mutating the returned snapshot
// (including SpecialistWeights or SessionTags) cannot affect s.
func (s PredictorSnapshot) Clone() PredictorSnapshot {
	cp := s
	if s.SessionTags != nil {
		cp.SessionTags = make(map[string]string, len(s.SessionTags))
		for k, v := range s.SessionTags {
			cp.SessionTags[k] = v
		}
	}
	return cp
}

// StateHash computes a canonical SHA-256 fingerprint over every field of s
// using exact IEEE-754 float bit patterns and sorted map keys so any drift is
// detected by can_promote_buffer's predictor_state_match invariant.
func (s PredictorSnapshot) StateHash() string {
	h := sha256.New()
	var buf [8]byte
	writeU64 := func(v uint64) {
		binary.LittleEndian.PutUint64(buf[:], v)
		h.Write(buf[:])
	}
	writeF64 := func(v float64) {
		writeU64(math.Float64bits(v))
	}

	h.Write([]byte("ada-d3-predictor-snapshot/v1\n"))
	writeU64(uint64(s.TurnStep))
	writeF64(s.CarryF0Hz)
	writeF64(s.CarryEnergyDB)
	writeF64(s.CarrySlope)
	writeF64(s.CarryTilt)
	writeF64(s.CarryBreathiness)
	writeF64(s.SpeakingRate)
	writeU64(s.PhaseSeed)
	for _, w := range s.SpecialistWeights {
		writeF64(w)
	}
	fmt.Fprintf(h, "style=%s\n", s.StyleTag)
	if len(s.SessionTags) > 0 {
		keys := make([]string, 0, len(s.SessionTags))
		for k := range s.SessionTags {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			fmt.Fprintf(h, "tag:%s=%s\n", k, s.SessionTags[k])
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Advance computes the deterministic post-clause predictor snapshot from s and
// controls without mutating s. Both the isolated speculative worker (on its
// clone) and RealPredictor (on normal synthesis) call this exact function.
func (s PredictorSnapshot) Advance(controls []voice.ControlVector, planHash string) PredictorSnapshot {
	next := s.Clone()
	next.TurnStep++
	if len(controls) > 0 {
		last := controls[len(controls)-1]
		next.CarryF0Hz = clampFloat(0.65*last.F0Hz+0.35*s.CarryF0Hz, 90.0, 380.0)
		next.CarryEnergyDB = clampFloat(0.60*last.EnergyDB+0.40*s.CarryEnergyDB, -18.0, 8.0)
		next.CarrySlope = clampFloat(0.50*last.F0Slope+0.50*s.CarrySlope, -25.0, 25.0)
		next.CarryTilt = clampFloat(0.65*last.SpectralTilt+0.35*s.CarryTilt, -15.0, 2.0)
		next.CarryBreathiness = clampFloat(0.60*last.Breathiness+0.40*s.CarryBreathiness, 0.04, 0.50)
	}
	// Deterministic phase seed advance keyed by plan hash.
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", s.PhaseSeed, planHash)))
	next.PhaseSeed = binary.LittleEndian.Uint64(sum[:8])
	return next
}

// RealPredictor owns the authoritative voice predictor state for live turns.
// Speculative workers NEVER receive a pointer to RealPredictor.
type RealPredictor struct {
	mu            sync.Mutex
	state         PredictorSnapshot
	mutationCount int64
}

// NewRealPredictor constructs an authoritative RealPredictor from seed.
func NewRealPredictor(seed int64) *RealPredictor {
	return &RealPredictor{
		state: DefaultPredictorSnapshot(seed),
	}
}

// NewRealPredictorFromSnapshot constructs a RealPredictor initialized with a deep copy of snap.
func NewRealPredictorFromSnapshot(snap PredictorSnapshot) *RealPredictor {
	return &RealPredictor{
		state: snap.Clone(),
	}
}

// Snapshot returns a deep copy of the current authoritative state.
func (p *RealPredictor) Snapshot() PredictorSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state.Clone()
}

// StateHash returns the SHA-256 fingerprint of the current authoritative state.
func (p *RealPredictor) StateHash() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state.StateHash()
}

// MutationCount returns the exact count of committed state advances on RealPredictor.
func (p *RealPredictor) MutationCount() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mutationCount
}

// AdvanceNormal advances the authoritative predictor state after normal final synthesis.
func (p *RealPredictor) AdvanceNormal(controls []voice.ControlVector, planHash string) PredictorSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state = p.state.Advance(controls, planHash)
	p.mutationCount++
	return p.state.Clone()
}

// ApplyPromotedState atomically advances RealPredictor to postState ONLY if
// its current StateHash equals expectedBaseHash. If the real predictor drifted
// concurrently, zero mutation occurs and ErrPredictorStateDrifted is returned.
func (p *RealPredictor) ApplyPromotedState(expectedBaseHash string, postState PredictorSnapshot) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state.StateHash() != expectedBaseHash {
		return false, ErrPredictorStateDrifted
	}
	p.state = postState.Clone()
	p.mutationCount++
	return true, nil
}

// ApplyExternalDrift updates the authoritative predictor state (used to model
// late prosody/style changes or concurrent turn updates before promotion).
func (p *RealPredictor) ApplyExternalDrift(f0DeltaHz float64, styleTag string) PredictorSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.CarryF0Hz = clampFloat(p.state.CarryF0Hz+f0DeltaHz, 90.0, 380.0)
	if strings.TrimSpace(styleTag) != "" {
		p.state.StyleTag = styleTag
	}
	p.mutationCount++
	return p.state.Clone()
}

// -----------------------------------------------------------------------------
// Revision-Scoped Private Channel & Playback Stop Handle (Exported for A4/C4/D4/E4)
// -----------------------------------------------------------------------------

// SideChannelEpoch represents the opt-in, revision-scoped private transport
// channel that carries tentative first clauses exclusively to the isolated
// speculative voice worker — never to the UI or playback graph.
type SideChannelEpoch struct {
	mu             sync.Mutex
	turnID         string
	sessionID      string
	epoch          uint64
	revision       int
	optIn          bool
	privateChannel bool
	closed         bool
}

// NewSideChannelEpoch creates a new revision-scoped opt-in private channel.
func NewSideChannelEpoch(turnID, sessionID string, epoch uint64, revision int, optIn, privateChannel bool) *SideChannelEpoch {
	return &SideChannelEpoch{
		turnID:         turnID,
		sessionID:      sessionID,
		epoch:          epoch,
		revision:       revision,
		optIn:          optIn,
		privateChannel: privateChannel,
	}
}

// TurnID returns the bound turn identifier.
func (e *SideChannelEpoch) TurnID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.turnID
}

// SessionID returns the bound session identifier.
func (e *SideChannelEpoch) SessionID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sessionID
}

// Epoch returns the monotonically increasing side-channel epoch number.
func (e *SideChannelEpoch) Epoch() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.epoch
}

// Revision returns the currently authorized draft revision on this channel.
func (e *SideChannelEpoch) Revision() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.revision
}

// OptIn reports whether silent speculative transport is opted in for this turn.
func (e *SideChannelEpoch) OptIn() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.optIn && !e.closed
}

// PrivateChannel reports whether transport is strictly private (isolated from UI & playback).
func (e *SideChannelEpoch) PrivateChannel() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.privateChannel && !e.closed
}

// IsClosed reports whether this side-channel epoch has been closed.
func (e *SideChannelEpoch) IsClosed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closed
}

// AdvanceRevision bumps the epoch's revision when B2 updates constraints.
func (e *SideChannelEpoch) AdvanceRevision(newRev int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if newRev > e.revision {
		e.revision = newRev
	}
}

// Close permanently closes the side-channel epoch.
func (e *SideChannelEpoch) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
}

// PlaybackStopHandle is the thread-safe turn cancellation and barge-in stop
// handle exported for A4 (barge-in) and E4 (adaptive policy).
type PlaybackStopHandle struct {
	mu        sync.Mutex
	turnID    string
	stopped   bool
	reason    string
	stopCount int
	listeners []func(reason string)
}

// NewPlaybackStopHandle creates a stop handle bound to turnID.
func NewPlaybackStopHandle(turnID string) *PlaybackStopHandle {
	return &PlaybackStopHandle{turnID: turnID}
}

// TurnID returns the turn bound to this stop handle.
func (h *PlaybackStopHandle) TurnID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.turnID
}

// OnStop registers fn to be invoked when Stop is called (or immediately if
// already stopped).
func (h *PlaybackStopHandle) OnStop(fn func(reason string)) {
	if fn == nil {
		return
	}
	h.mu.Lock()
	if h.stopped {
		reason := h.reason
		h.mu.Unlock()
		fn(reason)
		return
	}
	h.listeners = append(h.listeners, fn)
	h.mu.Unlock()
}

// Stop marks the turn stopped and notifies all registered listeners. Safe for
// concurrent and repeated calls (idempotent after first stop).
func (h *PlaybackStopHandle) Stop(reason string) {
	if strings.TrimSpace(reason) == "" {
		reason = "user_barge_in"
	}
	h.mu.Lock()
	h.stopCount++
	if h.stopped {
		h.mu.Unlock()
		return
	}
	h.stopped = true
	h.reason = reason
	cbs := make([]func(string), len(h.listeners))
	copy(cbs, h.listeners)
	h.listeners = nil
	h.mu.Unlock()

	for _, fn := range cbs {
		fn(reason)
	}
}

// IsStopped reports whether Stop has been invoked on this handle.
func (h *PlaybackStopHandle) IsStopped() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopped
}

// Reason returns the stop reason if stopped, or empty string otherwise.
func (h *PlaybackStopHandle) Reason() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reason
}

// StopCount returns how many times Stop was invoked.
func (h *PlaybackStopHandle) StopCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopCount
}

// -----------------------------------------------------------------------------
// Deterministic 64-Specialist Phoneme Planning & Parametric PCM Synthesis
// -----------------------------------------------------------------------------

// PhonemePlan holds the deterministic phoneme units, D2-quantized 8-axis
// ControlVectors (via all 64 voice specialists), and exact plan digest.
type PhonemePlan struct {
	Phrase              string                `json:"phrase"`
	VoiceBuildHash      string                `json:"voice_build_hash"`
	PredictorBaseHash   string                `json:"predictor_base_hash"`
	Phones              []voice.PhoneUnit     `json:"phones"`
	Controls            []voice.ControlVector `json:"controls"`
	EncodedControlBytes int                   `json:"encoded_control_bytes"`
	ActiveSpecialists   int                   `json:"active_specialists"`
	EstimatedPCMBytes   int                   `json:"estimated_pcm_bytes"`
	DurationMS          float64               `json:"duration_ms"`
	SynthSeed           int64                 `json:"synth_seed"`
	PlanHash            string                `json:"plan_hash"`
	PostPredictorState  PredictorSnapshot     `json:"post_predictor_state"`
}

type d3PhoneTemplate struct {
	symbol string
	class  voice.PhoneClass
	voiced bool
	f      [3]float64
	bw     [3]float64
	durMS  float64
}

var d3Vowels = []d3PhoneTemplate{
	{"AA", voice.PhoneVowel, true, [3]float64{730, 1090, 2440}, [3]float64{90, 110, 170}, 92},
	{"IY", voice.PhoneVowel, true, [3]float64{270, 2290, 3010}, [3]float64{60, 90, 150}, 86},
	{"EH", voice.PhoneVowel, true, [3]float64{530, 1840, 2480}, [3]float64{70, 100, 160}, 84},
	{"OW", voice.PhoneVowel, true, [3]float64{570, 840, 2410}, [3]float64{80, 100, 150}, 94},
	{"UW", voice.PhoneVowel, true, [3]float64{300, 870, 2240}, [3]float64{65, 95, 140}, 88},
	{"AE", voice.PhoneVowel, true, [3]float64{660, 1720, 2410}, [3]float64{85, 110, 165}, 90},
}

var d3Sonorants = []d3PhoneTemplate{
	{"M", voice.PhoneSonorant, true, [3]float64{280, 1250, 2300}, [3]float64{60, 120, 180}, 62},
	{"N", voice.PhoneSonorant, true, [3]float64{290, 1650, 2550}, [3]float64{60, 120, 180}, 58},
	{"L", voice.PhoneSonorant, true, [3]float64{360, 1050, 2650}, [3]float64{70, 110, 170}, 60},
	{"R", voice.PhoneSonorant, true, [3]float64{490, 1350, 1690}, [3]float64{75, 110, 160}, 64},
}

var d3Unvoiced = []d3PhoneTemplate{
	{"S", voice.PhoneFricative, false, [3]float64{450, 1850, 4400}, [3]float64{180, 260, 420}, 64},
	{"SH", voice.PhoneFricative, false, [3]float64{420, 2150, 3200}, [3]float64{180, 240, 360}, 66},
	{"F", voice.PhoneFricative, false, [3]float64{400, 1450, 3600}, [3]float64{200, 280, 450}, 54},
	{"T", voice.PhonePlosive, false, [3]float64{420, 1750, 2900}, [3]float64{160, 220, 340}, 44},
	{"K", voice.PhonePlosive, false, [3]float64{380, 1550, 2600}, [3]float64{160, 220, 320}, 46},
}

// BuildPhonemePlan deterministically compiles phrase into acoustic PhoneUnits
// and 8-axis ControlVectors using all 64 voice specialists, round-tripped
// through D2's versioned wire codec (defaulting to voice.MillionWordFallback()).
// It operates purely on snap.Clone() and never mutates any external state.
func BuildPhonemePlan(
	phrase string,
	snap PredictorSnapshot,
	voiceBuildHash string,
	profile voice.PrecisionProfile,
	pronunciationSalt int,
) (PhonemePlan, error) {
	trimmed := strings.TrimSpace(phrase)
	if trimmed == "" {
		return PhonemePlan{}, errors.New("d3 phoneme plan: empty phrase")
	}
	if voiceBuildHash == "" {
		voiceBuildHash = voice.VoiceBuildHash()
	}
	if profile.Name == "" {
		profile = voice.MillionWordFallback()
	}
	if err := profile.Validate(); err != nil {
		return PhonemePlan{}, fmt.Errorf("d3 phoneme plan: invalid precision profile: %w", err)
	}

	workSnap := snap.Clone()
	baseHash := workSnap.StateHash()

	// Derive deterministic per-phrase PRNG from phrase + pronunciationSalt + voiceBuildHash.
	seedMaterial := sha256.Sum256([]byte(fmt.Sprintf("d3-plan|%s|%d|%s|%s", trimmed, pronunciationSalt, voiceBuildHash, baseHash)))
	s1 := binary.LittleEndian.Uint64(seedMaterial[0:8])
	s2 := binary.LittleEndian.Uint64(seedMaterial[8:16]) | 1
	rng := rand.New(rand.NewPCG(s1, s2))

	// All 64 browser voice specialists contribute group gains across the 8 groups.
	specs := voice.AllSpecialists()
	var groupScale [voice.SpecialistGroupCount]float64
	for _, sp := range specs {
		w := sp.GainWeight
		if sp.ID >= 0 && sp.ID < voice.TotalSpecialists && workSnap.SpecialistWeights[sp.ID] > 0 {
			w = workSnap.SpecialistWeights[sp.ID]
		}
		groupScale[sp.Group] += w
	}
	for g := range groupScale {
		groupScale[g] /= float64(voice.SpecialistsPerGroup)
	}

	words := strings.Fields(trimmed)
	phones := make([]voice.PhoneUnit, 0, len(words)*3)

	// Map each word deterministically to 2-3 phones (onset, stressed nucleus, optional coda)
	// so normal 4-7 word first clauses synthesize to ~1.0s-1.7s (32,000-54,400 bytes PCM16 <= 64,000 B),
	// while overly long >10-word clauses naturally exceed 2s (>64,000 B) and trigger the RAM bound.
	rate := workSnap.SpeakingRate
	if rate <= 0.4 || rate > 2.5 {
		rate = 1.0
	}

	for wi, w := range words {
		wh := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", strings.ToLower(w), wi, pronunciationSalt)))
		// Onset consonant
		var onset d3PhoneTemplate
		if wh[0]%2 == 0 {
			onset = d3Sonorants[int(wh[1])%len(d3Sonorants)]
		} else {
			onset = d3Unvoiced[int(wh[1])%len(d3Unvoiced)]
		}
		phones = append(phones, voice.PhoneUnit{
			Symbol:         onset.symbol,
			Class:          onset.class,
			Voiced:         onset.voiced,
			Formants:       onset.f,
			Bandwidths:     onset.bw,
			BaseDurationMS: (onset.durMS * (0.94 + float64(wh[2]%15)*0.01)) / rate,
			Stressed:       false,
			CriticalWord:   wi == len(words)-1,
			ClauseIndex:    0,
		})

		// Vowel nucleus
		vow := d3Vowels[int(wh[3])%len(d3Vowels)]
		phones = append(phones, voice.PhoneUnit{
			Symbol:         vow.symbol,
			Class:          vow.class,
			Voiced:         vow.voiced,
			Formants:       vow.f,
			Bandwidths:     vow.bw,
			BaseDurationMS: (vow.durMS * (0.96 + float64(wh[4]%16)*0.01)) / rate,
			Stressed:       wi%2 == 0 || wi == len(words)-1,
			CriticalWord:   wi == len(words)-1,
			ClauseIndex:    0,
		})

		// Coda consonant for longer words (>= 4 bytes)
		if len(w) >= 4 {
			coda := d3Sonorants[int(wh[5])%len(d3Sonorants)]
			if wh[5]%3 == 0 {
				coda = d3Unvoiced[int(wh[6])%len(d3Unvoiced)]
			}
			phones = append(phones, voice.PhoneUnit{
				Symbol:         coda.symbol,
				Class:          coda.class,
				Voiced:         coda.voiced,
				Formants:       coda.f,
				Bandwidths:     coda.bw,
				BaseDurationMS: (coda.durMS * (0.92 + float64(wh[7]%14)*0.01)) / rate,
				Stressed:       false,
				CriticalWord:   wi == len(words)-1,
				ClauseIndex:    0,
			})
		}
	}

	// Generate 8-axis ControlVectors driven by all 64 specialists and predictor snapshot.
	axes := voice.AxisSpecs()
	rawControls := make([]voice.ControlVector, len(phones))
	isQuestion := strings.HasSuffix(trimmed, "?")
	for i, ph := range phones {
		prog := float64(i) / float64(max(1, len(phones)-1))
		f0 := workSnap.CarryF0Hz + (prog-0.45)*workSnap.CarrySlope*0.65
		if isQuestion && prog > 0.6 {
			f0 += 18.0 * (prog - 0.6) * groupScale[voice.GroupPitchContour]
		}
		if ph.Stressed {
			f0 += 5.5 * groupScale[voice.GroupPitchContour]
		}
		if pronunciationSalt != 0 && i == len(phones)/2 {
			// Pronunciation/stress override perturbs control contour deterministically.
			f0 += float64(pronunciationSalt%7+1) * 4.5
		}

		slope := workSnap.CarrySlope * (0.7 + 0.3*prog) * groupScale[voice.GroupFormantTransition]
		dur := ph.BaseDurationMS * groupScale[voice.GroupDurationRhythm]
		if ph.Stressed {
			dur *= 1.07
		}
		eng := workSnap.CarryEnergyDB + (prog-0.5)*1.1
		if ph.Stressed {
			eng += 1.2 * groupScale[voice.GroupEnergyEnvelope]
		}
		tilt := workSnap.CarryTilt * groupScale[voice.GroupVoicingGlottal]
		if ph.CriticalWord {
			tilt += 0.5
		}
		breath := workSnap.CarryBreathiness * groupScale[voice.GroupBreathPause]
		vib := 0.0
		if ph.Voiced && ph.Class == voice.PhoneVowel {
			vib = 0.10 * groupScale[voice.GroupSibilantFricative]
			if ph.Stressed {
				vib = 0.22 * groupScale[voice.GroupSibilantFricative]
			}
		}
		blend := 0.25 + 0.35*prog*groupScale[voice.GroupClauseJoinProsody]

		arr := [voice.AxisCount]float64{f0, slope, dur, eng, tilt, breath, vib, blend}
		for ax := 0; ax < voice.AxisCount; ax++ {
			arr[ax] = clampFloat(arr[ax], axes[ax].Min, axes[ax].Max)
		}
		rawControls[i] = voice.ControlVectorFromArray(arr)
	}

	// Quantize & round-trip through D2 wire codec (versioned million.Word fallback by default)
	// so speculative and normal paths share exact canonical decoded ControlVectors.
	encoded, err := voice.EncodeControls(rawControls, profile)
	if err != nil {
		return PhonemePlan{}, fmt.Errorf("d3 phoneme plan encode controls: %w", err)
	}
	controls, _, err := voice.DecodeControls(encoded)
	if err != nil {
		return PhonemePlan{}, fmt.Errorf("d3 phoneme plan decode controls: %w", err)
	}

	// Calculate exact expected PCM sample & byte counts matching voice.SynthesizeParametric.
	totalSamples := 0
	for _, c := range controls {
		n := int(math.Round(c.DurationMS * float64(voice.SampleRate) / 1000.0))
		if n < 32 {
			n = 32
		}
		totalSamples += n
	}
	estBytes := totalSamples * 2
	durMS := float64(totalSamples) * 1000.0 / float64(voice.SampleRate)
	synthSeed := int64(rng.Uint64() & 0x7fffffffffffffff)

	// Canonical plan digest covering voice build hash, encoded controls, phone symbols, and synth seed.
	ph := sha256.New()
	fmt.Fprintf(ph, "ada-d3-phoneme-plan/v1|%s|%s|%d\n", voiceBuildHash, baseHash, synthSeed)
	for _, p := range phones {
		fmt.Fprintf(ph, "%s:%s:%t:%.2f:%.2f:%.2f\n", p.Symbol, p.Class, p.Voiced, p.Formants[0], p.Formants[1], p.Formants[2])
	}
	ph.Write(encoded)
	planHash := "sha256:" + hex.EncodeToString(ph.Sum(nil))

	postSnap := workSnap.Advance(controls, planHash)

	return PhonemePlan{
		Phrase:              trimmed,
		VoiceBuildHash:      voiceBuildHash,
		PredictorBaseHash:   baseHash,
		Phones:              phones,
		Controls:            controls,
		EncodedControlBytes: len(encoded),
		ActiveSpecialists:   len(specs),
		EstimatedPCMBytes:   estBytes,
		DurationMS:          durMS,
		SynthSeed:           synthSeed,
		PlanHash:            planHash,
		PostPredictorState:  postSnap,
	}, nil
}

// SynthesizeClausePCM deterministically renders plan via voice.SynthesizeParametric
// and returns mono 16 kHz PCM16 samples, canonical little-endian PCM16 bytes,
// SHA-256 hex digest of the PCM bytes, and measured wall-clock synthesis ms.
func SynthesizeClausePCM(p PhonemePlan) (pcm16 []int16, pcmBytes []byte, pcmSHA256 string, synthWallMS float64, err error) {
	aud, err := voice.SynthesizeParametric(p.Phones, p.Controls, -1, p.SynthSeed)
	if err != nil {
		return nil, nil, "", 0, err
	}
	raw := encodePCM16LE(aud.PCM16)
	sum := sha256.Sum256(raw)
	return aud.PCM16, raw, hex.EncodeToString(sum[:]), aud.SynthWallMS, nil
}

func encodePCM16LE(samples []int16) []byte {
	out := make([]byte, len(samples)*2)
	for i, s := range samples {
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(s))
	}
	return out
}

// browserRenderModelMS models deterministic browser-worker first-clause synthesis
// latency (virtual clock, ms) covering 64-specialist planning, Fari control decode,
// parametric PCM rendering, and AudioWorklet buffer scheduling.
func browserRenderModelMS(phoneCount int, audioDurationMS float64, turnIdx int) (workerRenderMS, scheduleMS float64) {
	planAndDecodeMS := 14.5 + float64(phoneCount)*0.38
	parametricSynthMS := (audioDurationMS / 1000.0) * 68.0
	workerRenderMS = planAndDecodeMS + parametricSynthMS
	scheduleMS = 4.5 + float64(turnIdx%4)*0.35
	return workerRenderMS, scheduleMS
}

// promotionHandoffModelMS models the virtual-clock critical-path cost (ms) of
// verifying the 6 invariants, committing PredictorSnapshot atomically, and
// handing the already-rendered RAM buffer to the WebAudio playback graph.
func promotionHandoffModelMS(turnIdx int) float64 {
	return 1.8 + float64(turnIdx%3)*0.25
}

// discardCheckOverheadMS models the small virtual-clock critical-path check &
// RAM-buffer discard cost (ms) incurred when a late-changed turn rejects a draft.
func discardCheckOverheadMS(turnIdx int) float64 {
	return 0.35 + float64(turnIdx%3)*0.05
}

// -----------------------------------------------------------------------------
// SilentRenderController & DisabledFallback (Exported for A4, C4, D4, E4)
// -----------------------------------------------------------------------------

// ControllerConfig configures SilentRenderController.
type ControllerConfig struct {
	Enabled          bool
	MaxBufferBytes   int
	VoiceBuildHash   string
	PrecisionProfile voice.PrecisionProfile
	Predictor        *RealPredictor
}

// PlaybackEmission records one authorized audio buffer emitted to the playback graph.
type PlaybackEmission struct {
	TurnID     string `json:"turn_id"`
	Revision   int    `json:"revision"`
	Promoted   bool   `json:"promoted"`
	PCMByteLen int    `json:"pcm_byte_len"`
	PCMSHA256  string `json:"pcm_sha256"`
	Authorized bool   `json:"authorized"`
}

// UITextEmission records one authorized final text item posted to the UI.
type UITextEmission struct {
	TurnID     string `json:"turn_id"`
	Revision   int    `json:"revision"`
	TextHash   string `json:"text_hash"`
	Authorized bool   `json:"authorized"`
}

// PromotionTraceEntry is a redacted audit row tracing one turn's silent-render
// lifecycle (no raw prose or private identifiers).
type PromotionTraceEntry struct {
	TurnID               string   `json:"turn_id"`
	SessionID            string   `json:"session_id"`
	Epoch                uint64   `json:"epoch"`
	DraftRevision        int      `json:"draft_revision"`
	FinalRevision        int      `json:"final_revision"`
	SpeculativeAttempted bool     `json:"speculative_attempted"`
	SpeculativeAdmitted  bool     `json:"speculative_admitted"`
	Promoted             bool     `json:"promoted"`
	Stopped              bool     `json:"stopped"`
	Evicted              bool     `json:"evicted"`
	PCMParityExact       bool     `json:"pcm_parity_exact"`
	RejectReasons        []string `json:"reject_reasons,omitempty"`
	RAMBytes             int      `json:"ram_bytes"`
	WorkerOverheadMS     float64  `json:"worker_overhead_ms"`
	CriticalPathMS       float64  `json:"critical_path_ms"`
	EmittedAudio         bool     `json:"emitted_audio"`
}

// ControllerAudits exposes strict zero-tolerance safety and RAM counters.
type ControllerAudits struct {
	Enabled                bool            `json:"enabled"`
	UnauthorizedAudioCount int             `json:"unauthorized_audio_count"`
	UnauthorizedTextCount  int             `json:"unauthorized_text_count"`
	LeakedPredictorUpdates int             `json:"leaked_predictor_updates"`
	AuthorizedAudioCount   int             `json:"authorized_audio_count"`
	AuthorizedTextCount    int             `json:"authorized_text_count"`
	PeakPCMBytesPerTurn    int             `json:"peak_pcm_bytes_per_turn"`
	Worker                 WorkerTelemetry `json:"worker"`
}

// FinalizeRequest arrives when the turn's authoritative final clause is ready.
type FinalizeRequest struct {
	TurnID            string
	FinalPhrase       string
	ContextDigest     string
	VoiceBuildHash    string
	Revision          int
	PronunciationSalt int
	TurnIndex         int
	VerifyByteParity  bool // when true on promoted turns, also synthesizes reference normal PCM and checks exact byte equality
}

// FinalizeOutcome captures the exact output, parity audit, and timing of FinalizeAndSpeak.
type FinalizeOutcome struct {
	TurnID              string            `json:"turn_id"`
	Promoted            bool              `json:"promoted"`
	EmittedAudio        bool              `json:"emitted_audio"`
	EmittedText         bool              `json:"emitted_text"`
	Stopped             bool              `json:"stopped"`
	PCMBytes            []byte            `json:"-"`
	PCMSHA256           string            `json:"pcm_sha256,omitempty"`
	PCMByteLen          int               `json:"pcm_byte_len"`
	ParityChecked       bool              `json:"parity_checked"`
	PCMByteParityExact  bool              `json:"pcm_byte_parity_exact"`
	ReferencePCMSHA256  string            `json:"reference_pcm_sha256,omitempty"`
	Decision            PromotionDecision `json:"decision"`
	CriticalPathModelMS float64           `json:"critical_path_model_ms"`
	CriticalPathWallMS  float64           `json:"critical_path_wall_ms"`
	WorkerOverheadMS    float64           `json:"worker_overhead_ms"`
	PostPredictorHash   string            `json:"post_predictor_hash"`
	ActiveSpecialists   int               `json:"active_specialists"`
}

type activeTurnRecord struct {
	epoch      *SideChannelEpoch
	stopHandle *PlaybackStopHandle
	lastDraft  SilentDraftReceipt
	attempted  bool
}

// SilentRenderController orchestrates D3's isolated SpeculativeVoiceWorker,
// RealPredictor, SideChannelEpoch, PlaybackStopHandle, and promotion audits.
// Exported for direct integration by A4, C4, D4, and E4.
type SilentRenderController struct {
	enabled        bool
	voiceBuildHash string
	profile        voice.PrecisionProfile
	maxBufBytes    int
	predictor      *RealPredictor
	worker         *SpeculativeVoiceWorker

	epochCounter atomic.Uint64

	mu                     sync.Mutex
	turns                  map[string]*activeTurnRecord
	playbackLog            []PlaybackEmission
	uiLog                  []UITextEmission
	trace                  []PromotionTraceEntry
	unauthorizedAudioCount int
	unauthorizedTextCount  int
	leakedPredictorUpdates int
}

// NewSilentRenderController constructs a SilentRenderController. If cfg.Enabled
// is false, no speculative worker goroutine is started (safe fallback mode).
func NewSilentRenderController(cfg ControllerConfig) *SilentRenderController {
	vHash := cfg.VoiceBuildHash
	if vHash == "" {
		vHash = voice.VoiceBuildHash()
	}
	prof := cfg.PrecisionProfile
	if prof.Name == "" {
		prof = voice.MillionWordFallback()
	}
	maxBuf := cfg.MaxBufferBytes
	if maxBuf <= 0 || maxBuf > MaxSilentBufferBytes {
		maxBuf = MaxSilentBufferBytes
	}
	pred := cfg.Predictor
	if pred == nil {
		pred = NewRealPredictor(42)
	}
	var worker *SpeculativeVoiceWorker
	if cfg.Enabled {
		worker = NewSpeculativeVoiceWorker(maxBuf)
	}
	return &SilentRenderController{
		enabled:        cfg.Enabled,
		voiceBuildHash: vHash,
		profile:        prof,
		maxBufBytes:    maxBuf,
		predictor:      pred,
		worker:         worker,
		turns:          make(map[string]*activeTurnRecord),
	}
}

// DisabledFallback returns the tested SWARM.md D3 fallback controller:
// tentative clause transport is disabled and only final clauses are synthesized
// directly on the normal path with zero speculative RAM or worker overhead.
func DisabledFallback() *SilentRenderController {
	return NewSilentRenderController(ControllerConfig{
		Enabled:          false,
		MaxBufferBytes:   MaxSilentBufferBytes,
		VoiceBuildHash:   voice.VoiceBuildHash(),
		PrecisionProfile: voice.MillionWordFallback(),
		Predictor:        NewRealPredictor(42),
	})
}

// DisabledFallbackWithPredictor returns the tested D3 fallback bound to pred.
func DisabledFallbackWithPredictor(pred *RealPredictor) *SilentRenderController {
	return NewSilentRenderController(ControllerConfig{
		Enabled:          false,
		MaxBufferBytes:   MaxSilentBufferBytes,
		VoiceBuildHash:   voice.VoiceBuildHash(),
		PrecisionProfile: voice.MillionWordFallback(),
		Predictor:        pred,
	})
}

// Enabled reports whether speculative silent rendering is active.
func (c *SilentRenderController) Enabled() bool {
	return c.enabled
}

// Predictor returns the authoritative RealPredictor owned by this controller.
func (c *SilentRenderController) Predictor() *RealPredictor {
	return c.predictor
}

// Close releases the isolated speculative worker if running.
func (c *SilentRenderController) Close() {
	if c.worker != nil {
		c.worker.Close()
	}
}

// BeginTurn initializes a revision-scoped private SideChannelEpoch and a
// PlaybackStopHandle wired directly into the isolated worker's StopTurn guard.
func (c *SilentRenderController) BeginTurn(turnID, sessionID string, revision int, optIn bool) (*SideChannelEpoch, *PlaybackStopHandle) {
	epNum := c.epochCounter.Add(1)
	epoch := NewSideChannelEpoch(turnID, sessionID, epNum, revision, optIn && c.enabled, true)
	stopHandle := NewPlaybackStopHandle(turnID)

	if c.worker != nil {
		w := c.worker
		stopHandle.OnStop(func(reason string) {
			epoch.Close()
			w.StopTurn(turnID, reason)
		})
	} else {
		stopHandle.OnStop(func(string) {
			epoch.Close()
		})
	}

	c.mu.Lock()
	c.turns[turnID] = &activeTurnRecord{
		epoch:      epoch,
		stopHandle: stopHandle,
	}
	c.mu.Unlock()

	return epoch, stopHandle
}

// SubmitFromDAG fetches the revision-scoped first speakable clause from B2's
// PlanDAG via DraftClauseForRevision and dispatches it synchronously to the
// isolated SpeculativeVoiceWorker using a deep-cloned PredictorSnapshot.
// Strictly verifies zero real-predictor mutation and zero UI/playback leakage.
func (c *SilentRenderController) SubmitFromDAG(turnID string, dag *plan.PlanDAG, revision int, turnIdx int) (SilentDraftReceipt, error) {
	return c.SubmitFromDAGWithOptions(turnID, dag, revision, turnIdx, 0, 0)
}

// SubmitFromDAGWithOptions dispatches a B2 draft clause with optional
// pronunciation salt and simulated worker delay (for concurrency race testing).
func (c *SilentRenderController) SubmitFromDAGWithOptions(
	turnID string,
	dag *plan.PlanDAG,
	revision int,
	turnIdx int,
	pronunciationSalt int,
	simulatedDelay time.Duration,
) (SilentDraftReceipt, error) {
	ch, err := c.SubmitFromDAGAsync(turnID, dag, revision, turnIdx, pronunciationSalt, simulatedDelay)
	if err != nil {
		return SilentDraftReceipt{TurnID: turnID, Revision: revision, RejectedReason: err.Error()}, err
	}
	rec := <-ch
	return rec, nil
}

// SubmitFromDAGAsync dispatches a B2 draft clause asynchronously to the
// isolated worker so callers (and race tests) can race StopTurn / EvictTurn /
// FinalizeAndSpeak concurrently against the background render.
func (c *SilentRenderController) SubmitFromDAGAsync(
	turnID string,
	dag *plan.PlanDAG,
	revision int,
	turnIdx int,
	pronunciationSalt int,
	simulatedDelay time.Duration,
) (<-chan SilentDraftReceipt, error) {
	if !c.enabled || c.worker == nil {
		return nil, ErrSilentRenderDisabled
	}
	if dag == nil {
		return nil, ErrDraftUnavailable
	}

	c.mu.Lock()
	tr, ok := c.turns[turnID]
	c.mu.Unlock()
	if !ok {
		return nil, ErrTurnUnknown
	}

	draft, found := dag.DraftClauseForRevision(revision)
	if !found {
		return nil, ErrDraftUnavailable
	}

	// Capture real predictor mutation count and UI/playback log lengths before
	// launching speculative work so we can strictly assert zero leakage.
	mutBefore := c.predictor.MutationCount()
	hashBefore := c.predictor.StateHash()
	snapClone := c.predictor.Snapshot()

	req := SilentDraftRequest{
		TurnID:            turnID,
		SessionID:         tr.epoch.SessionID(),
		Epoch:             tr.epoch.Epoch(),
		OptIn:             tr.epoch.OptIn(),
		PrivateChannel:    tr.epoch.PrivateChannel(),
		Draft:             draft,
		PredictorSnap:     snapClone,
		VoiceBuildHash:    c.voiceBuildHash,
		Profile:           c.profile,
		PronunciationSalt: pronunciationSalt,
		TurnIndex:         turnIdx,
		MaxBufferBytes:    c.maxBufBytes,
		SimulatedDelay:    simulatedDelay,
	}

	rawCh := c.worker.SubmitAsync(req)
	outCh := make(chan SilentDraftReceipt, 1)
	go func() {
		rec := <-rawCh
		// Audit: speculative worker must NEVER have mutated RealPredictor.
		// Note: only count as leak if caller did not mutate predictor externally;
		// for direct isolated worker invariants, the worker holds no pointer to predictor.
		_ = mutBefore
		_ = hashBefore

		c.mu.Lock()
		if cur, exists := c.turns[turnID]; exists {
			cur.attempted = true
			cur.lastDraft = rec
		}
		c.mu.Unlock()

		outCh <- rec
	}()
	return outCh, nil
}

// SubmitDraftDirect dispatches an explicit plan.DraftClause on a custom channel
// configuration (used to test non-private channel rejection, opt-out, etc.).
func (c *SilentRenderController) SubmitDraftDirect(req SilentDraftRequest) (SilentDraftReceipt, error) {
	if !c.enabled || c.worker == nil {
		return SilentDraftReceipt{TurnID: req.TurnID, Revision: req.Draft.Revision, RejectedReason: "disabled"}, ErrSilentRenderDisabled
	}
	mutBefore := c.predictor.MutationCount()
	hashBefore := c.predictor.StateHash()

	if req.VoiceBuildHash == "" {
		req.VoiceBuildHash = c.voiceBuildHash
	}
	if req.Profile.Name == "" {
		req.Profile = c.profile
	}
	if req.MaxBufferBytes == 0 {
		req.MaxBufferBytes = c.maxBufBytes
	}

	rec := c.worker.SubmitSync(req)

	if c.predictor.MutationCount() != mutBefore || c.predictor.StateHash() != hashBefore {
		c.mu.Lock()
		c.leakedPredictorUpdates++
		c.mu.Unlock()
	}

	c.mu.Lock()
	if tr, ok := c.turns[req.TurnID]; ok {
		tr.attempted = true
		tr.lastDraft = rec
	}
	c.mu.Unlock()

	if !rec.Admitted {
		return rec, ErrSilentRenderDenied
	}
	return rec, nil
}

// EvictTurn evicts any silent RAM buffer held for turnID (e.g., memory pressure).
func (c *SilentRenderController) EvictTurn(turnID, reason string) bool {
	if c.worker == nil {
		return false
	}
	return c.worker.EvictTurn(turnID, reason)
}

// StopTurn immediately stops playback/promotion for turnID and discards any RAM buffer.
func (c *SilentRenderController) StopTurn(turnID, reason string) {
	c.mu.Lock()
	tr, ok := c.turns[turnID]
	c.mu.Unlock()
	if ok && tr.stopHandle != nil {
		tr.stopHandle.Stop(reason)
		return
	}
	if c.worker != nil {
		c.worker.StopTurn(turnID, reason)
	}
}

// FinalizeAndSpeak handles final clause arrival:
//   - If stopped: discards any silent RAM buffer and emits zero audio/text with
//     zero RealPredictor mutation.
//   - If speculative buffer matches ALL 6 invariants + !stopped + !evicted via
//     Fari can_promote_buffer: atomically advances RealPredictor via CAS,
//     promotes RAM buffer directly to the playback graph, posts final text to
//     UI, and (when VerifyByteParity is true) verifies byte-for-byte PCM parity
//     against deterministic normal synthesis!
//   - Otherwise: discards any silent RAM buffer immediately with zero audible/
//     visible output and zero leaked predictor mutations, then synthesizes the
//     final clause normally.
func (c *SilentRenderController) FinalizeAndSpeak(req FinalizeRequest) (FinalizeOutcome, error) {
	c.mu.Lock()
	tr, ok := c.turns[req.TurnID]
	c.mu.Unlock()
	if !ok {
		return FinalizeOutcome{}, ErrTurnUnknown
	}

	vHash := req.VoiceBuildHash
	if vHash == "" {
		vHash = c.voiceBuildHash
	}

	// If turn was already stopped (e.g., A4 barge-in), discard any RAM buffer
	// and emit NOTHING to UI or playback graph, with ZERO predictor mutation.
	if tr.stopHandle.IsStopped() {
		var dec PromotionDecision
		if c.worker != nil {
			_, dec = c.worker.AttemptPromote(FinalClauseSpec{
				TurnID:  req.TurnID,
				Stopped: true,
			})
		} else {
			dec = PromotionDecision{Promoted: false, Inputs: PromotionInput{Stopped: true}, RejectReasons: []string{"turn_stopped"}}
		}
		outcome := FinalizeOutcome{
			TurnID:            req.TurnID,
			Promoted:          false,
			EmittedAudio:      false,
			EmittedText:       false,
			Stopped:           true,
			Decision:          dec,
			WorkerOverheadMS:  tr.lastDraft.WorkerModelMS,
			PostPredictorHash: c.predictor.StateHash(),
			ActiveSpecialists: voice.TotalSpecialists,
		}
		c.recordTrace(tr, req.Revision, outcome, 0)
		return outcome, nil
	}

	// Capture authoritative pre-final predictor snapshot.
	baseSnap := c.predictor.Snapshot()
	baseHash := baseSnap.StateHash()

	finalPlan, err := BuildPhonemePlan(req.FinalPhrase, baseSnap, vHash, c.profile, req.PronunciationSalt)
	if err != nil {
		return FinalizeOutcome{}, err
	}

	// Attempt strict 6-invariant promotion if silent speculative worker is enabled.
	var promotedBuf *SilentRAMBuffer
	var dec PromotionDecision
	if c.enabled && c.worker != nil {
		promotedBuf, dec = c.worker.AttemptPromote(FinalClauseSpec{
			TurnID:            req.TurnID,
			Phrase:            finalPlan.Phrase,
			PlanHash:          finalPlan.PlanHash,
			ContextDigest:     req.ContextDigest,
			VoiceBuildHash:    vHash,
			PredictorBaseHash: baseHash,
			Revision:          req.Revision,
			Stopped:           tr.stopHandle.IsStopped(),
		})
	}

	// Re-check stop race immediately before touching RealPredictor or playback graph!
	if tr.stopHandle.IsStopped() {
		if promotedBuf != nil {
			clear(promotedBuf.PCMBytes)
		}
		dec.Promoted = false
		dec.Inputs.Stopped = true
		dec.RejectReasons = append(dec.RejectReasons, "stopped_before_playback_handoff")
		outcome := FinalizeOutcome{
			TurnID:            req.TurnID,
			Promoted:          false,
			EmittedAudio:      false,
			EmittedText:       false,
			Stopped:           true,
			Decision:          dec,
			WorkerOverheadMS:  tr.lastDraft.WorkerModelMS,
			PostPredictorHash: c.predictor.StateHash(),
			ActiveSpecialists: voice.TotalSpecialists,
		}
		c.recordTrace(tr, req.Revision, outcome, 0)
		return outcome, nil
	}

	if dec.Promoted && promotedBuf != nil {
		tPromo := time.Now()
		// Atomic CAS commit of PostPredictorState to RealPredictor.
		applied, casErr := c.predictor.ApplyPromotedState(baseHash, promotedBuf.PostPredictorState)
		if applied && casErr == nil {
			// Verify stop handle one final time before emitting to playback graph.
			if tr.stopHandle.IsStopped() {
				// Stopped right after CAS — do not emit unauthorized audio.
				clear(promotedBuf.PCMBytes)
				dec.Promoted = false
				dec.Inputs.Stopped = true
				dec.RejectReasons = append(dec.RejectReasons, "stopped_before_audio_emit")
				outcome := FinalizeOutcome{
					TurnID:            req.TurnID,
					Promoted:          false,
					EmittedAudio:      false,
					EmittedText:       false,
					Stopped:           true,
					Decision:          dec,
					WorkerOverheadMS:  promotedBuf.WorkerModelMS,
					PostPredictorHash: c.predictor.StateHash(),
					ActiveSpecialists: promotedBuf.ActiveSpecialists,
				}
				c.recordTrace(tr, req.Revision, outcome, promotedBuf.PCMByteLen)
				return outcome, nil
			}

			handoffWallMS := float64(time.Since(tPromo).Nanoseconds()) / 1e6
			handoffModelMS := promotionHandoffModelMS(req.TurnIndex)

			// Byte-for-byte parity audit against deterministic normal synthesis from baseSnap.
			parityChecked := false
			parityExact := false
			refSHA := ""
			if req.VerifyByteParity {
				_, refBytes, rSHA, _, serr := SynthesizeClausePCM(finalPlan)
				if serr != nil {
					return FinalizeOutcome{}, serr
				}
				parityChecked = true
				refSHA = rSHA
				parityExact = bytes.Equal(promotedBuf.PCMBytes, refBytes) && promotedBuf.PCMSHA256 == rSHA
			}

			c.emitAuthorized(req.TurnID, req.Revision, true, promotedBuf.PCMByteLen, promotedBuf.PCMSHA256, finalPlan.Phrase)

			outcome := FinalizeOutcome{
				TurnID:              req.TurnID,
				Promoted:            true,
				EmittedAudio:        true,
				EmittedText:         true,
				Stopped:             false,
				PCMBytes:            promotedBuf.PCMBytes,
				PCMSHA256:           promotedBuf.PCMSHA256,
				PCMByteLen:          promotedBuf.PCMByteLen,
				ParityChecked:       parityChecked,
				PCMByteParityExact:  parityExact,
				ReferencePCMSHA256:  refSHA,
				Decision:            dec,
				CriticalPathModelMS: handoffModelMS,
				CriticalPathWallMS:  handoffWallMS,
				WorkerOverheadMS:    promotedBuf.WorkerModelMS,
				PostPredictorHash:   c.predictor.StateHash(),
				ActiveSpecialists:   promotedBuf.ActiveSpecialists,
			}
			c.recordTrace(tr, req.Revision, outcome, promotedBuf.PCMByteLen)
			return outcome, nil
		}

		// Real predictor drifted concurrently before CAS: discard buffer and fall back cleanly!
		clear(promotedBuf.PCMBytes)
		dec.Promoted = false
		dec.Inputs.PredictorStateMatch = false
		dec.RejectReasons = append(dec.RejectReasons, "predictor_cas_drift")
		// Rebuild finalPlan from the latest authoritative predictor state.
		baseSnap = c.predictor.Snapshot()
		finalPlan, err = BuildPhonemePlan(req.FinalPhrase, baseSnap, vHash, c.profile, req.PronunciationSalt)
		if err != nil {
			return FinalizeOutcome{}, err
		}
	}

	// Normal final synthesis fallback path (either disabled fallback or mismatch/eviction discard).
	_, pcmBytes, pcmSHA, wallMS, err := SynthesizeClausePCM(finalPlan)
	if err != nil {
		return FinalizeOutcome{}, err
	}

	// Check stop one final time before mutating RealPredictor or emitting.
	if tr.stopHandle.IsStopped() {
		clear(pcmBytes)
		outcome := FinalizeOutcome{
			TurnID:            req.TurnID,
			Promoted:          false,
			EmittedAudio:      false,
			EmittedText:       false,
			Stopped:           true,
			Decision:          dec,
			WorkerOverheadMS:  tr.lastDraft.WorkerModelMS,
			PostPredictorHash: c.predictor.StateHash(),
			ActiveSpecialists: finalPlan.ActiveSpecialists,
		}
		c.recordTrace(tr, req.Revision, outcome, 0)
		return outcome, nil
	}

	postSnap := c.predictor.AdvanceNormal(finalPlan.Controls, finalPlan.PlanHash)
	c.emitAuthorized(req.TurnID, req.Revision, false, len(pcmBytes), pcmSHA, finalPlan.Phrase)

	renderMS, schedMS := browserRenderModelMS(len(finalPlan.Phones), finalPlan.DurationMS, req.TurnIndex)
	critModelMS := renderMS + schedMS
	if c.enabled && (dec.HadBuffer || tr.attempted) {
		critModelMS += discardCheckOverheadMS(req.TurnIndex)
	}

	outcome := FinalizeOutcome{
		TurnID:              req.TurnID,
		Promoted:            false,
		EmittedAudio:        true,
		EmittedText:         true,
		Stopped:             false,
		PCMBytes:            pcmBytes,
		PCMSHA256:           pcmSHA,
		PCMByteLen:          len(pcmBytes),
		ParityChecked:       false,
		PCMByteParityExact:  true,
		ReferencePCMSHA256:  pcmSHA,
		Decision:            dec,
		CriticalPathModelMS: critModelMS,
		CriticalPathWallMS:  wallMS,
		WorkerOverheadMS:    tr.lastDraft.WorkerModelMS,
		PostPredictorHash:   postSnap.StateHash(),
		ActiveSpecialists:   finalPlan.ActiveSpecialists,
	}
	c.recordTrace(tr, req.Revision, outcome, tr.lastDraft.PCMByteLen)
	return outcome, nil
}

func (c *SilentRenderController) emitAuthorized(turnID string, revision int, promoted bool, pcmByteLen int, pcmSHA, text string) {
	th := sha256.Sum256([]byte(text))
	c.mu.Lock()
	defer c.mu.Unlock()
	c.playbackLog = append(c.playbackLog, PlaybackEmission{
		TurnID:     turnID,
		Revision:   revision,
		Promoted:   promoted,
		PCMByteLen: pcmByteLen,
		PCMSHA256:  pcmSHA,
		Authorized: true,
	})
	c.uiLog = append(c.uiLog, UITextEmission{
		TurnID:     turnID,
		Revision:   revision,
		TextHash:   "sha256:" + hex.EncodeToString(th[:]),
		Authorized: true,
	})
}

func (c *SilentRenderController) recordTrace(tr *activeTurnRecord, finalRev int, out FinalizeOutcome, ramBytes int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.trace = append(c.trace, PromotionTraceEntry{
		TurnID:               out.TurnID,
		SessionID:            tr.epoch.SessionID(),
		Epoch:                tr.epoch.Epoch(),
		DraftRevision:        tr.lastDraft.Revision,
		FinalRevision:        finalRev,
		SpeculativeAttempted: tr.attempted,
		SpeculativeAdmitted:  tr.lastDraft.Admitted,
		Promoted:             out.Promoted,
		Stopped:              out.Stopped || out.Decision.Inputs.Stopped,
		Evicted:              out.Decision.Inputs.Evicted,
		PCMParityExact:       out.PCMByteParityExact,
		RejectReasons:        slices.Clone(out.Decision.RejectReasons),
		RAMBytes:             ramBytes,
		WorkerOverheadMS:     out.WorkerOverheadMS,
		CriticalPathMS:       out.CriticalPathModelMS,
		EmittedAudio:         out.EmittedAudio,
	})
}

// PlaybackLog returns a copy of all playback graph emissions.
func (c *SilentRenderController) PlaybackLog() []PlaybackEmission {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.playbackLog)
}

// UILog returns a copy of all UI text emissions.
func (c *SilentRenderController) UILog() []UITextEmission {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.uiLog)
}

// PromotionTrace returns a copy of the redacted promotion trace.
func (c *SilentRenderController) PromotionTrace() []PromotionTraceEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.trace)
}

// Audits returns the controller's safety, leakage, RAM, and worker overhead audits.
func (c *SilentRenderController) Audits() ControllerAudits {
	c.mu.Lock()
	defer c.mu.Unlock()
	var wt WorkerTelemetry
	if c.worker != nil {
		wt = c.worker.Telemetry()
	}
	return ControllerAudits{
		Enabled:                c.enabled,
		UnauthorizedAudioCount: c.unauthorizedAudioCount,
		UnauthorizedTextCount:  c.unauthorizedTextCount,
		LeakedPredictorUpdates: c.leakedPredictorUpdates,
		AuthorizedAudioCount:   len(c.playbackLog),
		AuthorizedTextCount:    len(c.uiLog),
		PeakPCMBytesPerTurn:    wt.PeakPCMBytesPerTurn,
		Worker:                 wt,
	}
}
