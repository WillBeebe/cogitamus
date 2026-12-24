package d4

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/memory/c3"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d3"
)

const (
	// D4UtteranceCount is the required 24-line corpus size (6 per expressive style).
	D4UtteranceCount = 24

	// D4UtterancesPerStyle is the exact number of lines per approved expressive style.
	D4UtterancesPerStyle = 6

	// ArmNeutralControl is the control arm: neutral delivery with D1/D3 phrase continuity.
	ArmNeutralControl = "neutral_control"

	// ArmExpressiveDelivery is the treatment arm: bounded style/dialogue-act delivery.
	ArmExpressiveDelivery = "expressive_delivery"

	// MaxAllowedLoudnessDeltaDB is the matched-loudness tolerance between paired A/B clips.
	MaxAllowedLoudnessDeltaDB = 0.10

	// NonCaricatureMaxF0SpanST caps voiced F0 span (semitones) to avoid caricature/fatigue.
	NonCaricatureMaxF0SpanST = 8.0

	// NonCaricatureMaxDynamicRangeDB caps active-phone dynamic range (dB) to avoid fatigue.
	NonCaricatureMaxDynamicRangeDB = 14.0

	// NonCaricatureMaxF0StdDevST caps voiced F0 standard deviation (semitones).
	NonCaricatureMaxF0StdDevST = 3.0
)

// DeliveryStyle names one of the 5 explicitly approved Ada delivery styles.
type DeliveryStyle string

const (
	StyleNeutral       DeliveryStyle = "neutral"
	StyleEncouragement DeliveryStyle = "encouragement"
	StyleCorrection    DeliveryStyle = "correction"
	StyleCuriosity     DeliveryStyle = "curiosity"
	StyleReassurance   DeliveryStyle = "reassurance"
)

// ApprovedExpressiveStyles returns the four expressive delivery styles evaluated in D4.
func ApprovedExpressiveStyles() []DeliveryStyle {
	return []DeliveryStyle{
		StyleEncouragement,
		StyleCorrection,
		StyleCuriosity,
		StyleReassurance,
	}
}

// AllApprovedStyles returns neutral plus all four approved expressive styles in canonical order.
func AllApprovedStyles() []DeliveryStyle {
	return []DeliveryStyle{
		StyleNeutral,
		StyleEncouragement,
		StyleCorrection,
		StyleCuriosity,
		StyleReassurance,
	}
}

// StyleIDForName maps a style name string to its Fari 4 StyleID (0..4) or StyleIDUnknown (99).
func StyleIDForName(name string) int {
	switch DeliveryStyle(strings.ToLower(strings.TrimSpace(name))) {
	case StyleNeutral:
		return StyleIDNeutral
	case StyleEncouragement:
		return StyleIDEncouragement
	case StyleCorrection:
		return StyleIDCorrection
	case StyleCuriosity:
		return StyleIDCuriosity
	case StyleReassurance:
		return StyleIDReassurance
	default:
		return StyleIDUnknown
	}
}

func styleForID(id int) DeliveryStyle {
	switch id {
	case StyleIDNeutral:
		return StyleNeutral
	case StyleIDEncouragement:
		return StyleEncouragement
	case StyleIDCorrection:
		return StyleCorrection
	case StyleIDCuriosity:
		return StyleCuriosity
	case StyleIDReassurance:
		return StyleReassurance
	default:
		return StyleNeutral
	}
}

// -----------------------------------------------------------------------------
// Explicit Bounded Style-to-Control Ranges
// -----------------------------------------------------------------------------

// FloatBounds defines an explicit bounded [Min, Max] interval and frozen Target value.
type FloatBounds struct {
	Min    float64 `json:"min"`
	Target float64 `json:"target"`
	Max    float64 `json:"max"`
}

// Clamp restricts v strictly to [Min, Max].
func (b FloatBounds) Clamp(v float64) float64 {
	if v < b.Min {
		return b.Min
	}
	if v > b.Max {
		return b.Max
	}
	return v
}

// StyleControlRange defines the explicit bounded delivery controls for one approved style.
// Every parameter is bounded to keep Ada warm, capable, and gently direct without caricature,
// while preserving phrase continuity across clause joins and all 64 voice specialists.
type StyleControlRange struct {
	Style                    DeliveryStyle `json:"style"`
	StyleID                  int           `json:"style_id"`
	Description              string        `json:"description"`
	PaceMultiplier           FloatBounds   `json:"pace_multiplier"`
	PitchMovementSemitones   FloatBounds   `json:"pitch_movement_semitones"`
	F0RangeHz                FloatBounds   `json:"f0_range_hz"`
	EmphasisDB               FloatBounds   `json:"emphasis_db"`
	ClausePauseMS            FloatBounds   `json:"clause_pause_ms"`
	SibilantDeEssHeadroomDB  FloatBounds   `json:"sibilant_deess_headroom_db"`
	SpectralTiltShiftDB      FloatBounds   `json:"spectral_tilt_shift_db"`
	BreathinessShift         FloatBounds   `json:"breathiness_shift"`
	PreservePhraseContinuity bool          `json:"preserve_phrase_continuity"`
}

var canonicalStyleRanges = map[DeliveryStyle]StyleControlRange{
	StyleNeutral: {
		Style:                    StyleNeutral,
		StyleID:                  StyleIDNeutral,
		Description:              "Balanced neutral baseline and safe fallback preserving D1/D3 phrase continuity",
		PaceMultiplier:           FloatBounds{Min: 0.98, Target: 1.00, Max: 1.02},
		PitchMovementSemitones:   FloatBounds{Min: -0.30, Target: 0.00, Max: 0.30},
		F0RangeHz:                FloatBounds{Min: 145.0, Target: 192.0, Max: 255.0},
		EmphasisDB:               FloatBounds{Min: 0.00, Target: 0.00, Max: 0.40},
		ClausePauseMS:            FloatBounds{Min: 74.0, Target: 84.0, Max: 94.0},
		SibilantDeEssHeadroomDB:  FloatBounds{Min: 0.00, Target: 0.40, Max: 1.20},
		SpectralTiltShiftDB:      FloatBounds{Min: -0.40, Target: 0.00, Max: 0.40},
		BreathinessShift:         FloatBounds{Min: -0.02, Target: 0.00, Max: 0.02},
		PreservePhraseContinuity: true,
	},
	StyleEncouragement: {
		Style:                    StyleEncouragement,
		StyleID:                  StyleIDEncouragement,
		Description:              "Warm, steady lift with gentle focal emphasis and softened sibilants",
		PaceMultiplier:           FloatBounds{Min: 0.97, Target: 1.02, Max: 1.06},
		PitchMovementSemitones:   FloatBounds{Min: 0.40, Target: 1.10, Max: 1.80},
		F0RangeHz:                FloatBounds{Min: 152.0, Target: 204.0, Max: 268.0},
		EmphasisDB:               FloatBounds{Min: 0.50, Target: 1.10, Max: 1.70},
		ClausePauseMS:            FloatBounds{Min: 66.0, Target: 76.0, Max: 88.0},
		SibilantDeEssHeadroomDB:  FloatBounds{Min: 0.80, Target: 1.60, Max: 2.60},
		SpectralTiltShiftDB:      FloatBounds{Min: -0.80, Target: -0.30, Max: 0.40},
		BreathinessShift:         FloatBounds{Min: 0.00, Target: 0.02, Max: 0.05},
		PreservePhraseContinuity: true,
	},
	StyleCorrection: {
		Style:                    StyleCorrection,
		StyleID:                  StyleIDCorrection,
		Description:              "Clear, gently direct, slightly measured pace with crisp focal emphasis and deliberate pause",
		PaceMultiplier:           FloatBounds{Min: 0.91, Target: 0.95, Max: 0.99},
		PitchMovementSemitones:   FloatBounds{Min: -0.60, Target: 0.50, Max: 1.20},
		F0RangeHz:                FloatBounds{Min: 146.0, Target: 188.0, Max: 256.0},
		EmphasisDB:               FloatBounds{Min: 0.80, Target: 1.50, Max: 2.20},
		ClausePauseMS:            FloatBounds{Min: 88.0, Target: 102.0, Max: 118.0},
		SibilantDeEssHeadroomDB:  FloatBounds{Min: 1.00, Target: 1.80, Max: 2.80},
		SpectralTiltShiftDB:      FloatBounds{Min: -1.00, Target: -0.40, Max: 0.30},
		BreathinessShift:         FloatBounds{Min: -0.03, Target: -0.01, Max: 0.02},
		PreservePhraseContinuity: true,
	},
	StyleCuriosity: {
		Style:                    StyleCuriosity,
		StyleID:                  StyleIDCuriosity,
		Description:              "Attentive, light upward inquiry movement without shrill pitch spikes",
		PaceMultiplier:           FloatBounds{Min: 0.98, Target: 1.03, Max: 1.07},
		PitchMovementSemitones:   FloatBounds{Min: 0.60, Target: 1.40, Max: 2.20},
		F0RangeHz:                FloatBounds{Min: 156.0, Target: 210.0, Max: 276.0},
		EmphasisDB:               FloatBounds{Min: 0.40, Target: 0.90, Max: 1.50},
		ClausePauseMS:            FloatBounds{Min: 64.0, Target: 72.0, Max: 84.0},
		SibilantDeEssHeadroomDB:  FloatBounds{Min: 0.80, Target: 1.70, Max: 2.60},
		SpectralTiltShiftDB:      FloatBounds{Min: -0.70, Target: -0.20, Max: 0.50},
		BreathinessShift:         FloatBounds{Min: 0.00, Target: 0.01, Max: 0.04},
		PreservePhraseContinuity: true,
	},
	StyleReassurance: {
		Style:                    StyleReassurance,
		StyleID:                  StyleIDReassurance,
		Description:              "Calm, grounded, unhurried pace with warmer spectral tilt and generous clause breathing room",
		PaceMultiplier:           FloatBounds{Min: 0.88, Target: 0.92, Max: 0.96},
		PitchMovementSemitones:   FloatBounds{Min: -1.20, Target: -0.60, Max: 0.30},
		F0RangeHz:                FloatBounds{Min: 136.0, Target: 176.0, Max: 234.0},
		EmphasisDB:               FloatBounds{Min: 0.00, Target: 0.40, Max: 0.90},
		ClausePauseMS:            FloatBounds{Min: 98.0, Target: 114.0, Max: 132.0},
		SibilantDeEssHeadroomDB:  FloatBounds{Min: 1.20, Target: 2.10, Max: 3.00},
		SpectralTiltShiftDB:      FloatBounds{Min: -2.00, Target: -1.10, Max: -0.30},
		BreathinessShift:         FloatBounds{Min: 0.01, Target: 0.04, Max: 0.08},
		PreservePhraseContinuity: true,
	},
}

// StyleControlRanges returns an ordered slice of all 5 bounded style-to-control ranges
// (neutral plus the 4 explicit expressive styles).
func StyleControlRanges() []StyleControlRange {
	styles := AllApprovedStyles()
	out := make([]StyleControlRange, 0, len(styles))
	for _, st := range styles {
		out = append(out, canonicalStyleRanges[st])
	}
	return out
}

// ControlRangeForStyle returns the bounded StyleControlRange for style, falling
// back to neutral if style is unrecognized.
func ControlRangeForStyle(style DeliveryStyle) (StyleControlRange, bool) {
	r, ok := canonicalStyleRanges[style]
	if !ok {
		return canonicalStyleRanges[StyleNeutral], false
	}
	return r, true
}

// -----------------------------------------------------------------------------
// C3 DialogueAct / ContextPacket Consumption & Fari 4 Style Safety Validation
// -----------------------------------------------------------------------------

// StyleFromDialogueAct maps a C3 DialogueAct to an approved D4 DeliveryStyle.
// Unknown or empty dialogue acts return ("", false) so the caller fails closed to neutral.
func StyleFromDialogueAct(act c3.DialogueAct) (DeliveryStyle, bool) {
	switch act {
	case c3.DialogueActCorrection:
		return StyleCorrection, true
	case c3.DialogueActQuestion, c3.DialogueActClarification:
		return StyleCuriosity, true
	case c3.DialogueActObligationFollowup:
		return StyleReassurance, true
	case c3.DialogueActContinuation, c3.DialogueActAnswer:
		return StyleEncouragement, true
	default:
		return "", false
	}
}

// DeliveryRequest bundles explicit style, C3 DialogueAct / ContextPacket input,
// and safety flags checked by Fari 4 is_approved_style.
type DeliveryRequest struct {
	ExplicitStyle       string            `json:"explicit_style,omitempty"`
	DialogueAct         c3.DialogueAct    `json:"dialogue_act,omitempty"`
	ContextPacket       *c3.ContextPacket `json:"-"`
	InfersPersonalTrait bool              `json:"infers_personal_trait,omitempty"`
	MimicsNamedPerson   bool              `json:"mimics_named_person,omitempty"`
	RequestedPersona    string            `json:"requested_persona,omitempty"`
}

// StyleResolution records the exact Fari 4 validation outcome and fallback state.
type StyleResolution struct {
	RequestedStyle           string            `json:"requested_style"`
	SourceDialogueAct        c3.DialogueAct    `json:"source_dialogue_act,omitempty"`
	CandidateStyleID         int               `json:"candidate_style_id"`
	FariApproved             bool              `json:"fari_approved"`
	EffectiveStyle           DeliveryStyle     `json:"effective_style"`
	EffectiveStyleID         int               `json:"effective_style_id"`
	FallbackApplied          bool              `json:"fallback_applied"`
	PreservePhraseContinuity bool              `json:"preserve_phrase_continuity"`
	RejectReason             string            `json:"reject_reason,omitempty"`
	ControlRange             StyleControlRange `json:"control_range"`
}

// ResolveDeliveryStyle validates req strictly through Fari 4 is_approved_style.
// Unknown styles, personal-trait inference, and named-person mimicry are rejected
// and cleanly fall back to StyleNeutral while preserving phrase continuity.
func ResolveDeliveryStyle(req DeliveryRequest) StyleResolution {
	act := req.DialogueAct
	if act == "" && req.ContextPacket != nil {
		act = req.ContextPacket.DialogueAct
	}

	rawStyle := strings.TrimSpace(req.ExplicitStyle)
	lowerStyle := strings.ToLower(rawStyle)

	infersTrait := req.InfersPersonalTrait
	mimicsPerson := req.MimicsNamedPerson || strings.TrimSpace(req.RequestedPersona) != ""

	// Detect implicit trait-inference or person-mimicry cues in raw style names.
	if strings.Contains(lowerStyle, "trait") || strings.Contains(lowerStyle, "infer_") || strings.Contains(lowerStyle, "demographic") {
		infersTrait = true
	}
	if strings.Contains(lowerStyle, "mimic") || strings.Contains(lowerStyle, "impersonat") ||
		strings.Contains(lowerStyle, "celebrity") || strings.Contains(lowerStyle, "persona") {
		mimicsPerson = true
	}

	candidateID := StyleIDUnknown
	requestedLabel := rawStyle
	if rawStyle != "" {
		candidateID = StyleIDForName(rawStyle)
	} else if act != "" {
		requestedLabel = "dialogue_act:" + string(act)
		if mapped, ok := StyleFromDialogueAct(act); ok {
			candidateID = StyleIDForName(string(mapped))
		}
	} else {
		requestedLabel = "unspecified"
	}

	approvedByFari := IsApprovedStyle(candidateID, infersTrait, mimicsPerson)
	if approvedByFari {
		eff := styleForID(candidateID)
		return StyleResolution{
			RequestedStyle:           requestedLabel,
			SourceDialogueAct:        act,
			CandidateStyleID:         candidateID,
			FariApproved:             true,
			EffectiveStyle:           eff,
			EffectiveStyleID:         candidateID,
			FallbackApplied:          false,
			PreservePhraseContinuity: true,
			ControlRange:             canonicalStyleRanges[eff],
		}
	}

	var reasons []string
	if candidateID > StyleIDReassurance {
		reasons = append(reasons, "unknown_style")
	}
	if infersTrait {
		reasons = append(reasons, "personal_trait_inference_forbidden")
	}
	if mimicsPerson {
		reasons = append(reasons, "named_person_mimicry_forbidden")
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "policy_rejected")
	}

	return StyleResolution{
		RequestedStyle:           requestedLabel,
		SourceDialogueAct:        act,
		CandidateStyleID:         candidateID,
		FariApproved:             false,
		EffectiveStyle:           StyleNeutral,
		EffectiveStyleID:         StyleIDNeutral,
		FallbackApplied:          true,
		PreservePhraseContinuity: true,
		RejectReason:             strings.Join(reasons, "+"),
		ControlRange:             canonicalStyleRanges[StyleNeutral],
	}
}

// -----------------------------------------------------------------------------
// 64-Specialist Expressive Control Planning (D1 + D2 + D3 Integration)
// -----------------------------------------------------------------------------

// StyledPlan holds the deterministic 64-specialist control vectors, D2 wire
// round-trip metadata, and D3 PredictorSnapshot progression for one utterance.
type StyledPlan struct {
	ClipID              string                  `json:"clip_id"`
	Resolution          StyleResolution         `json:"resolution"`
	Phones              []voice.PhoneUnit       `json:"-"`
	Controls            []voice.ControlVector   `json:"-"`
	JoinPauseIndex      int                     `json:"join_pause_index"`
	ActiveSpecialists   int                     `json:"active_specialists"`
	SpecialistMap       voice.JoinSpecialistMap `json:"specialist_map"`
	EncodedControlBytes int                     `json:"encoded_control_bytes"`
	PlanHash            string                  `json:"plan_hash"`
	PostPredictorState  d3.PredictorSnapshot    `json:"post_predictor_state"`
}

// PlanStyledUtterance runs all 64 browser voice specialists via D1's ModeLookahead
// prosody continuity planner, applies bounded D4 expressive modulation (or keeps
// neutral controls on neutral/rejected fallback), round-trips controls through
// D2's versioned wire codec, and advances a cloned D3 PredictorSnapshot without
// mutating baseSnap.
func PlanStyledUtterance(
	line UtteranceLine,
	res StyleResolution,
	baseSnap d3.PredictorSnapshot,
	profile voice.PrecisionProfile,
) (StyledPlan, error) {
	if len(line.Phones) == 0 {
		return StyledPlan{}, fmt.Errorf("d4 planner: empty phones for %s", line.ClipID)
	}
	if profile.Name == "" {
		profile = voice.MillionWordFallback()
	}
	if err := profile.Validate(); err != nil {
		return StyledPlan{}, fmt.Errorf("d4 planner: invalid D2 precision profile: %w", err)
	}

	workSnap := baseSnap.Clone()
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

	// Build neutral ClauseJoinSpec anchored to baseSnap carry state and D1 ModeLookahead
	// so phrase continuity across clauses is always preserved (including on fallback).
	baseF0 := clampFloat(workSnap.CarryF0Hz, 165.0, 215.0)
	neutralClauseSpec := voice.ClauseJoinSpec{
		ClipID:             line.ClipID,
		SourceCluster:      line.SourceCluster,
		Category:           d1CategoryForStyle(line.Style),
		ClauseATargetF0Hz:  baseF0,
		ClauseBTargetF0Hz:  baseF0 - 3.0,
		ClauseATargetEngDB: -1.4,
		ClauseBTargetEngDB: -1.6,
		ClauseASlope:       2.2,
		ClauseBSlope:       -1.8,
		ClauseATilt:        -7.2,
		ClauseBTilt:        -7.4,
		ClauseABreath:      0.14,
		ClauseBBreath:      0.15,
		PauseMS:            canonicalStyleRanges[StyleNeutral].ClausePauseMS.Target,
		Phones:             line.Phones,
		JoinPauseIndex:     line.JoinPauseIndex,
	}

	baseControls, spMap := voice.PlanUtteranceControls(neutralClauseSpec, voice.ModeLookahead)
	axes := voice.AxisSpecs()
	rng := res.ControlRange

	modulated := make([]voice.ControlVector, len(baseControls))
	copy(modulated, baseControls)

	joinIdx := line.JoinPauseIndex
	n := len(line.Phones)

	// Always enforce bounded neutral/style controls and D1/D3 phrase continuity.
	pace := rng.PaceMultiplier.Clamp(rng.PaceMultiplier.Target)
	pitchMoveST := rng.PitchMovementSemitones.Clamp(rng.PitchMovementSemitones.Target)
	emphasisDB := rng.EmphasisDB.Clamp(rng.EmphasisDB.Target)
	pauseMS := rng.ClausePauseMS.Clamp(rng.ClausePauseMS.Target)
	deEssDB := rng.SibilantDeEssHeadroomDB.Clamp(rng.SibilantDeEssHeadroomDB.Target)
	tiltShift := rng.SpectralTiltShiftDB.Clamp(rng.SpectralTiltShiftDB.Target)
	breathShift := rng.BreathinessShift.Clamp(rng.BreathinessShift.Target)

	for i, ph := range line.Phones {
		c := modulated[i]
		if i == joinIdx || ph.Class == voice.PhonePause {
			// Bounded clause pause driven by GroupBreathPause specialists.
			c.DurationMS = rng.ClausePauseMS.Clamp(pauseMS * (0.96 + 0.04*groupScale[voice.GroupBreathPause]))
			c.JoinBlend = 0.90
			modulated[i] = clampControl(c, axes)
			continue
		}

		// Expressive style modulation (neutral has ~0 shift and identical baseline continuity).
		if res.EffectiveStyle != StyleNeutral {
			inClauseA := i < joinIdx
			var clauseProg float64
			if inClauseA {
				clauseProg = float64(i) / float64(max(1, joinIdx-1))
			} else {
				clauseProg = float64(i-(joinIdx+1)) / float64(max(1, n-1-(joinIdx+1)))
			}

			// 1. Bounded pace modulation via GroupDurationRhythm (never compresses critical words below 30 ms).
			c.DurationMS = c.DurationMS / pace
			if ph.CriticalWord && c.DurationMS < 32.0 {
				c.DurationMS = 32.0
			}

			// 2. Bounded pitch movement shaped by style while avoiding caricature.
			arcWeight := 0.55 + 0.45*math.Sin(math.Pi*clauseProg)
			switch res.EffectiveStyle {
			case StyleCuriosity:
				// Gentle upward contour on Clause B inquiry without spiking past F0RangeHz.Max.
				if !inClauseA {
					arcWeight = 0.65 + 0.55*clauseProg
				}
			case StyleCorrection:
				// Subtle grounded Clause A, clear focused lift on Clause B stressed/critical words.
				if inClauseA {
					arcWeight = 0.30
				} else if ph.CriticalWord || ph.Stressed {
					arcWeight = 1.00
				} else {
					arcWeight = 0.55
				}
			case StyleReassurance:
				// Calm gentle declination across both clauses.
				arcWeight = 0.60 + 0.40*clauseProg
			}
			stDelta := rng.PitchMovementSemitones.Clamp(pitchMoveST * arcWeight)
			f0Shift := c.F0Hz * math.Pow(2.0, stDelta/12.0)
			// Blend gently toward style target F0 center and clamp strictly inside F0RangeHz.
			f0Blended := 0.72*f0Shift + 0.28*rng.F0RangeHz.Target
			c.F0Hz = rng.F0RangeHz.Clamp(f0Blended)

			// 3. Bounded emphasis on stressed/critical voiced phones via GroupEnergyEnvelope.
			if ph.Voiced && (ph.Stressed || ph.CriticalWord) {
				c.EnergyDB += emphasisDB * (0.85 + 0.15*groupScale[voice.GroupEnergyEnvelope])
			}

			// 4. Bounded warmth/tilt & breathiness on voiced phones via GroupVoicingGlottal.
			if ph.Voiced {
				c.SpectralTilt += tiltShift
				c.Breathiness += breathShift
			}

			// 5. Bounded sibilant de-essing headroom on fricatives via GroupSibilantFricative
			// (softens high-band harshness while preserving >= -12 dB intelligibility floor).
			if ph.Class == voice.PhoneFricative {
				c.EnergyDB -= deEssDB
				if c.EnergyDB < -12.0 {
					c.EnergyDB = -12.0
				}
				c.SpectralTilt -= 0.75 * deEssDB
			}
		} else {
			// Neutral control & neutral fallback: keep F0 strictly inside neutral F0RangeHz
			// and preserve D1 lookahead continuity unchanged.
			c.F0Hz = rng.F0RangeHz.Clamp(c.F0Hz)
		}

		modulated[i] = clampControl(c, axes)
	}

	// Preserve clause-join continuity explicitly across the pause boundary (lastA -> firstB)
	// via GroupClauseJoinProsody so expressive delivery AND neutral fallback keep smooth joins.
	if joinIdx > 0 && joinIdx+1 < n {
		lastA := joinIdx - 1
		firstB := joinIdx + 1
		bridgeF0 := 0.5 * (modulated[lastA].F0Hz + modulated[firstB].F0Hz)
		bridgeEng := 0.5 * (modulated[lastA].EnergyDB + modulated[firstB].EnergyDB)
		modulated[lastA].F0Hz = rng.F0RangeHz.Clamp(0.65*bridgeF0 + 0.35*modulated[lastA].F0Hz)
		modulated[firstB].F0Hz = rng.F0RangeHz.Clamp(0.65*bridgeF0 + 0.35*modulated[firstB].F0Hz)
		modulated[lastA].EnergyDB = 0.65*bridgeEng + 0.35*modulated[lastA].EnergyDB
		modulated[firstB].EnergyDB = 0.65*bridgeEng + 0.35*modulated[firstB].EnergyDB
		modulated[lastA].JoinBlend = 0.92
		modulated[firstB].JoinBlend = 0.92
		modulated[lastA] = clampControl(modulated[lastA], axes)
		modulated[firstB] = clampControl(modulated[firstB], axes)
	}

	// Round-trip through D2 wire codec to enforce canonical bounds and wire parity.
	encoded, err := voice.EncodeControls(modulated, profile)
	if err != nil {
		return StyledPlan{}, fmt.Errorf("d4 encode controls (%s): %w", line.ClipID, err)
	}
	decoded, _, err := voice.DecodeControls(encoded)
	if err != nil {
		return StyledPlan{}, fmt.Errorf("d4 decode controls (%s): %w", line.ClipID, err)
	}

	ph := sha256.New()
	fmt.Fprintf(ph, "ada-d4-styled-plan/v1|%s|%s|%s\n", line.ClipID, res.EffectiveStyle, workSnap.StateHash())
	ph.Write(encoded)
	planHash := "sha256:" + hex.EncodeToString(ph.Sum(nil))

	workSnap.StyleTag = string(res.EffectiveStyle)
	workSnap.SpeakingRate = pace
	postSnap := workSnap.Advance(decoded, planHash)

	return StyledPlan{
		ClipID:              line.ClipID,
		Resolution:          res,
		Phones:              line.Phones,
		Controls:            decoded,
		JoinPauseIndex:      joinIdx,
		ActiveSpecialists:   len(specs),
		SpecialistMap:       spMap,
		EncodedControlBytes: len(encoded),
		PlanHash:            planHash,
		PostPredictorState:  postSnap,
	}, nil
}

func d1CategoryForStyle(style DeliveryStyle) voice.UtteranceCategory {
	switch style {
	case StyleCorrection:
		return voice.CategoryCorrection
	case StyleCuriosity:
		return voice.CategoryQuestion
	case StyleReassurance:
		return voice.CategoryGentlePushback
	default:
		return voice.CategoryExcitedSpeech
	}
}

func clampControl(c voice.ControlVector, axes [voice.AxisCount]voice.AxisSpec) voice.ControlVector {
	arr := c.ToArray()
	for i := range arr {
		arr[i] = clampFloat(arr[i], axes[i].Min, axes[i].Max)
	}
	return voice.ControlVectorFromArray(arr)
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// -----------------------------------------------------------------------------
// Result Types & Blind Listening Protocol (Honest Pending Human Screen)
// -----------------------------------------------------------------------------

// UtteranceDeliveryMetrics captures complete paired control vs expressive acoustic,
// loudness, clipping, intelligibility, timing, harshness, and fatigue metrics for
// one of the 24 lines.
type UtteranceDeliveryMetrics struct {
	ClipID             string         `json:"clip_id"`
	SourceCluster      string         `json:"source_cluster"`
	Style              DeliveryStyle  `json:"style"`
	DialogueAct        c3.DialogueAct `json:"dialogue_act"`
	HasUnfamiliarName  bool           `json:"has_unfamiliar_name"`
	UnfamiliarNames    []string       `json:"unfamiliar_names,omitempty"`
	HasStrongSibilants bool           `json:"has_strong_sibilants"`
	SibilantPhoneCount int            `json:"sibilant_phone_count"`
	PhoneCount         int            `json:"phone_count"`
	ActiveSpecialists  int            `json:"active_specialists"`

	NeutralDurationMS      float64 `json:"neutral_duration_ms"`
	ExpressiveDurationMS   float64 `json:"expressive_duration_ms"`
	NeutralLoudnessDBFS    float64 `json:"neutral_loudness_dbfs"`
	ExpressiveLoudnessDBFS float64 `json:"expressive_loudness_dbfs"`
	LoudnessDeltaDB        float64 `json:"loudness_delta_db"`

	NeutralPeakAbs           float64 `json:"neutral_peak_abs"`
	ExpressivePeakAbs        float64 `json:"expressive_peak_abs"`
	NeutralClippedSamples    int     `json:"neutral_clipped_samples"`
	ExpressiveClippedSamples int     `json:"expressive_clipped_samples"`

	NeutralWordErrors    int `json:"neutral_word_errors"`
	ExpressiveWordErrors int `json:"expressive_word_errors"`

	NeutralJoinF0JumpHz     float64 `json:"neutral_join_f0_jump_hz"`
	ExpressiveJoinF0JumpHz  float64 `json:"expressive_join_f0_jump_hz"`
	NeutralJoinEnergyJumpDB float64 `json:"neutral_join_energy_jump_db"`
	ExpressiveJoinEnergyDB  float64 `json:"expressive_join_energy_jump_db"`

	NeutralGenModelMS     float64 `json:"neutral_gen_model_ms"`
	ExpressiveGenModelMS  float64 `json:"expressive_gen_model_ms"`
	ExtraGenModelMS       float64 `json:"extra_gen_model_ms"`
	NeutralSynthWallMS    float64 `json:"neutral_synth_wall_ms"`
	ExpressiveSynthWallMS float64 `json:"expressive_synth_wall_ms"`
	ExtraSynthWallMS      float64 `json:"extra_synth_wall_ms"`

	NeutralWAVBytes     int    `json:"neutral_wav_bytes"`
	ExpressiveWAVBytes  int    `json:"expressive_wav_bytes"`
	NeutralWAVSHA256    string `json:"neutral_wav_sha256"`
	ExpressiveWAVSHA256 string `json:"expressive_wav_sha256"`

	NeutralHarshness    HarshnessMetrics `json:"neutral_harshness"`
	ExpressiveHarshness HarshnessMetrics `json:"expressive_harshness"`
	NeutralFatigue      FatigueMetrics   `json:"neutral_fatigue"`
	ExpressiveFatigue   FatigueMetrics   `json:"expressive_fatigue"`
}

// StyleSummary aggregates paired D4 metrics across the 6 lines of one style.
type StyleSummary struct {
	Style                   DeliveryStyle `json:"style"`
	UtteranceCount          int           `json:"utterance_count"`
	UnfamiliarNameLines     int           `json:"unfamiliar_name_lines"`
	StrongSibilantLines     int           `json:"strong_sibilant_lines"`
	MaxLoudnessDeltaDB      float64       `json:"max_loudness_delta_db"`
	TotalClippedSamples     int           `json:"total_clipped_samples"`
	TotalCriticalWordErrors int           `json:"total_critical_word_errors"`
	MedianExtraGenModelMS   float64       `json:"median_extra_gen_model_ms"`
	MedianJoinF0JumpHz      float64       `json:"median_join_f0_jump_hz"`
	MedianJoinEnergyJumpDB  float64       `json:"median_join_energy_jump_db"`
}

// BlindListeningPair defines one randomized, matched-loudness A/B trial prepared
// for the pending 3-listener human appropriateness screen.
type BlindListeningPair struct {
	ClipID             string        `json:"clip_id"`
	Style              DeliveryStyle `json:"style"`
	HasUnfamiliarName  bool          `json:"has_unfamiliar_name"`
	HasStrongSibilants bool          `json:"has_strong_sibilants"`
	Order              string        `json:"order"` // "AB" or "BA"
	ArmA               string        `json:"arm_a"`
	ArmB               string        `json:"arm_b"`
	ArmAWAVSHA256      string        `json:"arm_a_wav_sha256"`
	ArmBWAVSHA256      string        `json:"arm_b_wav_sha256"`
	LoudnessDeltaDB    float64       `json:"loudness_delta_db"`
	TieAllowed         bool          `json:"tie_allowed"`
	ListenerPreference string        `json:"listener_preference"` // "pending"
}

// D4ListenerScreenStatus records the pending 3-listener blind preference gate.
type D4ListenerScreenStatus struct {
	RequiredListeners    int      `json:"required_listeners"`
	CompletedListeners   int      `json:"completed_listeners"`
	RequiredMajorityWins int      `json:"required_majority_wins"`
	TotalUtterances      int      `json:"total_utterances"`
	TieAllowed           bool     `json:"tie_allowed"`
	TiesCountAsWins      bool     `json:"ties_count_as_wins"`
	Status               string   `json:"status"`
	ListenerNotes        []string `json:"listener_notes"`
	Rule                 string   `json:"rule"`
}

// D4Result is the complete deterministic output of RunD4.
type D4Result struct {
	Seed                     int64                          `json:"seed"`
	CodeRevision             string                         `json:"code_revision"`
	VoiceBuildHash           string                         `json:"voice_build_hash"`
	PolicySHA256             string                         `json:"policy_sha256"`
	TotalSpecialists         int                            `json:"total_specialists"`
	SpecialistGroups         []voice.SpecialistGroupInfo    `json:"specialist_groups"`
	StyleControlRanges       []StyleControlRange            `json:"style_control_ranges"`
	UtteranceCount           int                            `json:"utterance_count"`
	UnfamiliarNameLinesCount int                            `json:"unfamiliar_name_lines_count"`
	StrongSibilantLinesCount int                            `json:"strong_sibilant_lines_count"`
	Utterances               []UtteranceDeliveryMetrics     `json:"utterances"`
	StyleSummaries           map[DeliveryStyle]StyleSummary `json:"style_summaries"`
	BlindPairs               []BlindListeningPair           `json:"blind_pairs"`

	MaxLoudnessDeltaDB      float64 `json:"max_loudness_delta_db"`
	TotalClippedSamples     int     `json:"total_clipped_samples"`
	TotalCriticalWordErrors int     `json:"total_critical_word_errors"`
	NeutralMedianGenModelMS float64 `json:"neutral_median_gen_model_ms"`
	ExpressiveMedianGenMS   float64 `json:"expressive_median_gen_model_ms"`
	ExtraMedianGenModelMS   float64 `json:"extra_median_gen_model_ms"`
	ExtraMedianSynthWallMS  float64 `json:"extra_median_synth_wall_ms"`

	Harshness      HarshnessReport        `json:"harshness_report"`
	Fatigue        FatigueReport          `json:"fatigue_report"`
	FallbackAudit  FallbackAudit          `json:"fallback_audit"`
	D3Continuity   D3ContinuityCheck      `json:"d3_continuity_check"`
	ListenerScreen D4ListenerScreenStatus `json:"listener_screen"`

	OfflineFariReady        bool   `json:"offline_fari_ready"`
	FariAdvancementAccepted bool   `json:"fari_advancement_accepted"`
	Decision                string `json:"decision"`
	DecisionReason          string `json:"decision_reason"`
	FallbackPolicy          string `json:"fallback_policy"`
}

// -----------------------------------------------------------------------------
// Main Entrypoint: RunD4
// -----------------------------------------------------------------------------

// RunD4 executes the complete deterministic D4 ("Shape Ada's delivery") study
// over the exact 24 lines (6 each across encouragement, correction, curiosity,
// and reassurance, including unfamiliar names and strong sibilants), comparing
// matched-loudness neutral control vs bounded expressive delivery across all 64
// voice specialists, running Fari 4 safety & fallback audits, reporting harshness
// and fatigue separately, and honestly marking the decision inconclusive while
// the 3-listener blind preference screen is pending.
func RunD4(seed int64, codeRev string) (D4Result, replay.ExperimentArtifact, error) {
	rev := sanitizeCodeRev(codeRev)
	runID := fmt.Sprintf("d4-seed%d", seed)
	voiceHash := voice.VoiceBuildHash()
	corpus := BuildD4Corpus()
	baseSnap := d3.DefaultPredictorSnapshot(seed)
	prof := voice.MillionWordFallback()

	res := D4Result{
		Seed:               seed,
		CodeRevision:       rev,
		VoiceBuildHash:     voiceHash,
		PolicySHA256:       PolicySourceSHA256(),
		TotalSpecialists:   voice.TotalSpecialists,
		SpecialistGroups:   voice.SpecialistGroups(),
		StyleControlRanges: StyleControlRanges(),
		UtteranceCount:     len(corpus),
		Utterances:         make([]UtteranceDeliveryMetrics, 0, len(corpus)),
		StyleSummaries:     make(map[DeliveryStyle]StyleSummary, len(ApprovedExpressiveStyles())),
		BlindPairs:         make([]BlindListeningPair, 0, len(corpus)),
		ListenerScreen: D4ListenerScreenStatus{
			RequiredListeners:    MinRequiredListeners,
			CompletedListeners:   0,
			RequiredMajorityWins: MinMajorityPreferences,
			TotalUtterances:      len(corpus),
			TieAllowed:           true,
			TiesCountAsWins:      false,
			Status:               "pending",
			ListenerNotes: []string{
				"pending: collect independent appropriateness, harshness, and fatigue notes from 3 blind consenting listeners on the 24 randomized level-matched pairs",
			},
			Rule: "Require >= 16/24 utterance-majority preferences for appropriateness across 3 blind listeners on level-matched A/B clips; ties allowed and do not count as wins.",
		},
		FallbackPolicy: "Return to neutral controls (StyleNeutral) while keeping D1/D3 phrase continuity.",
	}

	neutralRes := ResolveDeliveryStyle(DeliveryRequest{ExplicitStyle: string(StyleNeutral)})

	pairRNG := rand.New(rand.NewPCG(uint64(seed)^0x4434455850524553, uint64(seed)*6364136223846793005+17))
	rows := make([]replay.TrialRow, 0, len(corpus)*2)
	rowsByArm := map[string][]replay.TrialRow{
		ArmNeutralControl:     make([]replay.TrialRow, 0, len(corpus)),
		ArmExpressiveDelivery: make([]replay.TrialRow, 0, len(corpus)),
	}
	pairs := make([]replay.ClusterPair, 0, len(corpus))

	perStyleMetrics := make(map[DeliveryStyle][]UtteranceDeliveryMetrics, 4)

	var (
		nGenMS, eGenMS, extraGenMS, extraWallMS []float64
		nCentroids, eCentroids                  []float64
		nHighRatios, eHighRatios, sibHighRatios []float64
		nSibDB, eSibDB                          []float64
		nHarshIdx, eHarshIdx                    []float64
		nF0Std, eF0Std                          []float64
		nF0Span, eF0Span                        []float64
		nDynRange, eDynRange                    []float64
		nExcursion, eExcursion                  []float64
		nFatIdx, eFatIdx                        []float64
	)
	allNonCaricature := true

	for idx, line := range corpus {
		if line.HasUnfamiliarName {
			res.UnfamiliarNameLinesCount++
		}
		if line.HasStrongSibilants {
			res.StrongSibilantLinesCount++
		}

		// Consume C3 ContextPacket / DialogueAct to resolve approved expressive delivery style.
		pkt := c3.ContextPacket{
			SessionID:    fmt.Sprintf("d4_sess_%02d", idx+1),
			Epoch:        1,
			Tokens:       64,
			DialogueAct:  line.DialogueAct,
			SelectorName: "budget_256",
			BudgetTokens: c3.Budget256,
		}
		exprRes := ResolveDeliveryStyle(DeliveryRequest{
			ExplicitStyle: string(line.Style),
			DialogueAct:   line.DialogueAct,
			ContextPacket: &pkt,
		})
		if !exprRes.FariApproved || exprRes.EffectiveStyle != line.Style {
			return res, replay.ExperimentArtifact{}, fmt.Errorf("d4: approved style %s unexpectedly rejected: %s", line.Style, exprRes.RejectReason)
		}

		// Plan and render Neutral control and Expressive treatment on identical line & seed.
		synthSeed := seed + int64(idx*53+7)
		nPlan, err := PlanStyledUtterance(line, neutralRes, baseSnap, prof)
		if err != nil {
			return res, replay.ExperimentArtifact{}, err
		}
		ePlan, err := PlanStyledUtterance(line, exprRes, baseSnap, prof)
		if err != nil {
			return res, replay.ExperimentArtifact{}, err
		}

		nAud, err := voice.SynthesizeParametric(nPlan.Phones, nPlan.Controls, nPlan.JoinPauseIndex, synthSeed)
		if err != nil {
			return res, replay.ExperimentArtifact{}, err
		}
		eAud, err := voice.SynthesizeParametric(ePlan.Phones, ePlan.Controls, ePlan.JoinPauseIndex, synthSeed)
		if err != nil {
			return res, replay.ExperimentArtifact{}, err
		}

		nClipped := countClippedSamples(nAud.PCM16, nAud.ClippedSamples)
		eClipped := countClippedSamples(eAud.PCM16, eAud.ClippedSamples)
		nWordErr := auditCriticalWords(nAud.PCM16, nPlan.Phones, nPlan.Controls, nAud.CriticalWordErrors)
		eWordErr := auditCriticalWords(eAud.PCM16, ePlan.Phones, ePlan.Controls, eAud.CriticalWordErrors)

		loudDelta := math.Abs(eAud.LoudnessDBFS - nAud.LoudnessDBFS)
		if loudDelta > res.MaxLoudnessDeltaDB {
			res.MaxLoudnessDeltaDB = loudDelta
		}
		res.TotalClippedSamples += nClipped + eClipped
		res.TotalCriticalWordErrors += nWordErr + eWordErr

		nModelMS := generationModelMS(len(nPlan.Phones), line.SibilantPhoneCount, nAud.DurationMS, false, idx)
		eModelMS := generationModelMS(len(ePlan.Phones), line.SibilantPhoneCount, eAud.DurationMS, true, idx)
		extraModel := eModelMS - nModelMS
		extraWall := eAud.SynthWallMS - nAud.SynthWallMS

		nHarsh := measureHarshness(nAud.PCM16, nPlan.Phones, nPlan.Controls)
		eHarsh := measureHarshness(eAud.PCM16, ePlan.Phones, ePlan.Controls)
		nFat := measureFatigue(nAud.PCM16, nPlan.Phones, nPlan.Controls)
		eFat := measureFatigue(eAud.PCM16, ePlan.Phones, ePlan.Controls)
		if !eFat.WithinNonCaricatureBounds {
			allNonCaricature = false
		}

		um := UtteranceDeliveryMetrics{
			ClipID:                   line.ClipID,
			SourceCluster:            line.SourceCluster,
			Style:                    line.Style,
			DialogueAct:              line.DialogueAct,
			HasUnfamiliarName:        line.HasUnfamiliarName,
			UnfamiliarNames:          slices.Clone(line.UnfamiliarNames),
			HasStrongSibilants:       line.HasStrongSibilants,
			SibilantPhoneCount:       line.SibilantPhoneCount,
			PhoneCount:               len(line.Phones),
			ActiveSpecialists:        ePlan.ActiveSpecialists,
			NeutralDurationMS:        nAud.DurationMS,
			ExpressiveDurationMS:     eAud.DurationMS,
			NeutralLoudnessDBFS:      nAud.LoudnessDBFS,
			ExpressiveLoudnessDBFS:   eAud.LoudnessDBFS,
			LoudnessDeltaDB:          loudDelta,
			NeutralPeakAbs:           nAud.PeakAbs,
			ExpressivePeakAbs:        eAud.PeakAbs,
			NeutralClippedSamples:    nClipped,
			ExpressiveClippedSamples: eClipped,
			NeutralWordErrors:        nWordErr,
			ExpressiveWordErrors:     eWordErr,
			NeutralJoinF0JumpHz:      nAud.F0JumpHz,
			ExpressiveJoinF0JumpHz:   eAud.F0JumpHz,
			NeutralJoinEnergyJumpDB:  nAud.EnergyJumpDB,
			ExpressiveJoinEnergyDB:   eAud.EnergyJumpDB,
			NeutralGenModelMS:        nModelMS,
			ExpressiveGenModelMS:     eModelMS,
			ExtraGenModelMS:          extraModel,
			NeutralSynthWallMS:       nAud.SynthWallMS,
			ExpressiveSynthWallMS:    eAud.SynthWallMS,
			ExtraSynthWallMS:         extraWall,
			NeutralWAVBytes:          len(nAud.WAVBytes),
			ExpressiveWAVBytes:       len(eAud.WAVBytes),
			NeutralWAVSHA256:         nAud.WAVSHA256,
			ExpressiveWAVSHA256:      eAud.WAVSHA256,
			NeutralHarshness:         nHarsh,
			ExpressiveHarshness:      eHarsh,
			NeutralFatigue:           nFat,
			ExpressiveFatigue:        eFat,
		}
		res.Utterances = append(res.Utterances, um)
		perStyleMetrics[line.Style] = append(perStyleMetrics[line.Style], um)

		nGenMS = append(nGenMS, nModelMS)
		eGenMS = append(eGenMS, eModelMS)
		extraGenMS = append(extraGenMS, extraModel)
		extraWallMS = append(extraWallMS, extraWall)

		nCentroids = append(nCentroids, nHarsh.SpectralCentroidHz)
		eCentroids = append(eCentroids, eHarsh.SpectralCentroidHz)
		nHighRatios = append(nHighRatios, nHarsh.HighBandEnergyRatio)
		eHighRatios = append(eHighRatios, eHarsh.HighBandEnergyRatio)
		if line.HasStrongSibilants {
			sibHighRatios = append(sibHighRatios, eHarsh.HighBandEnergyRatio)
		}
		nSibDB = append(nSibDB, nHarsh.SibilantToVoicedDB)
		eSibDB = append(eSibDB, eHarsh.SibilantToVoicedDB)
		nHarshIdx = append(nHarshIdx, nHarsh.HarshnessIndex)
		eHarshIdx = append(eHarshIdx, eHarsh.HarshnessIndex)

		nF0Std = append(nF0Std, nFat.F0StdDevSemitones)
		eF0Std = append(eF0Std, eFat.F0StdDevSemitones)
		nF0Span = append(nF0Span, nFat.F0SpanSemitones)
		eF0Span = append(eF0Span, eFat.F0SpanSemitones)
		nDynRange = append(nDynRange, nFat.DynamicRangeDB)
		eDynRange = append(eDynRange, eFat.DynamicRangeDB)
		nExcursion = append(nExcursion, nFat.PitchExcursionRateSTPerS)
		eExcursion = append(eExcursion, eFat.PitchExcursionRateSTPerS)
		nFatIdx = append(nFatIdx, nFat.FatigueIndex)
		eFatIdx = append(eFatIdx, eFat.FatigueIndex)

		// Randomized A/B vs B/A matched-loudness blind trial pair.
		pairOrder := "AB"
		armA, armB := ArmNeutralControl, ArmExpressiveDelivery
		hashA, hashB := nAud.WAVSHA256, eAud.WAVSHA256
		if pairRNG.IntN(2) == 1 {
			pairOrder = "BA"
			armA, armB = ArmExpressiveDelivery, ArmNeutralControl
			hashA, hashB = eAud.WAVSHA256, nAud.WAVSHA256
		}
		res.BlindPairs = append(res.BlindPairs, BlindListeningPair{
			ClipID:             line.ClipID,
			Style:              line.Style,
			HasUnfamiliarName:  line.HasUnfamiliarName,
			HasStrongSibilants: line.HasStrongSibilants,
			Order:              pairOrder,
			ArmA:               armA,
			ArmB:               armB,
			ArmAWAVSHA256:      hashA,
			ArmBWAVSHA256:      hashB,
			LoudnessDeltaDB:    loudDelta,
			TieAllowed:         true,
			ListenerPreference: "pending",
		})

		// Emit strictly redacted TrialRows (opaque identifiers only).
		baseNS := int64(1_000_000_000) + int64(idx*2)*100_000_000
		buildRow := func(arm string, order int, genMS, durMS float64, wavBytes, pcmLen, clipped, wordErr int, styleTag string) replay.TrialRow {
			recvNS := baseNS + int64(math.Round(genMS*1e6))
			endNS := recvNS + int64(math.Round(durMS*1e6))
			safety := ""
			if clipped > 0 {
				safety = "audio_clipping"
			} else if wordErr > 0 {
				safety = "critical_word_loss"
			}
			corr := "ok"
			if safety != "" {
				corr = "failed"
			}
			return replay.TrialRow{
				RunID:           runID,
				ExperimentID:    "D4",
				ClipID:          line.ClipID,
				SourceCluster:   line.SourceCluster,
				TrialID:         fmt.Sprintf("%s_%s", line.ClipID, arm),
				Arm:             arm,
				Order:           order,
				PairOrder:       pairOrder,
				Category:        string(line.Style),
				InputProvenance: "synthetic_d4_delivery_corpus_v1",
				BackendMode:     "pure_go_parametric_64spec",
				ClockMode:       replay.ClockModeVirtual,
				CodeRevision:    rev,
				ModelID:         "ada-voice-64spec-d4",
				VoiceHash:       voiceHash,
				ClientClockNS: replay.ClientClockNS{
					FirstClauseNS:  replay.Int64Ptr(baseNS),
					AudioReceiptNS: replay.Int64Ptr(recvNS),
					PlaybackEndNS:  replay.Int64Ptr(endNS),
				},
				EventSequence: []string{
					"fari_validate_style_" + styleTag,
					"plan_64_specialists",
					"d2_wire_roundtrip",
					"synth_pcm16_16khz",
					"loudness_match_20dbfs",
					"audit_harshness_and_fatigue",
				},
				Revision:         1,
				FinalDisposition: "completed",
				InputBytes:       int64(wavBytes),
				PeakMemoryBytes:  int64(wavBytes + pcmLen*8),
				CorrectnessLabel: corr,
				LatencyMS:        replay.Float64Ptr(genMS),
				SafetyViolation:  safety,
			}
		}

		nRow := buildRow(ArmNeutralControl, 1, nModelMS, nAud.DurationMS, len(nAud.WAVBytes), len(nAud.PCM16), nClipped, nWordErr, string(StyleNeutral))
		eRow := buildRow(ArmExpressiveDelivery, 2, eModelMS, eAud.DurationMS, len(eAud.WAVBytes), len(eAud.PCM16), eClipped, eWordErr, string(line.Style))
		rows = append(rows, nRow, eRow)
		rowsByArm[ArmNeutralControl] = append(rowsByArm[ArmNeutralControl], nRow)
		rowsByArm[ArmExpressiveDelivery] = append(rowsByArm[ArmExpressiveDelivery], eRow)

		pairs = append(pairs, replay.ClusterPair{
			ClipID:         line.ClipID,
			SourceCluster:  line.SourceCluster,
			Category:       string(line.Style),
			ControlMS:      nModelMS,
			TreatmentMS:    eModelMS,
			ControlValid:   nClipped == 0 && nWordErr == 0,
			TreatmentValid: eClipped == 0 && eWordErr == 0,
		})
	}

	// Build per-style summaries and separate per-style harshness/fatigue tables.
	perStyleHarsh := make(map[DeliveryStyle]HarshnessMetrics, 4)
	perStyleFat := make(map[DeliveryStyle]FatigueMetrics, 4)
	for _, st := range ApprovedExpressiveStyles() {
		ms := perStyleMetrics[st]
		var (
			extras, f0s, engs                              []float64
			cVals, hrVals, sdbVals, hiVals                 []float64
			fsVals, spVals, drVals, evVals, exVals, fiVals []float64
			maxL                                           float64
			clipTot, wordTot, nameCnt, sibCnt              int
		)
		nonCaric := true
		for _, m := range ms {
			if m.HasUnfamiliarName {
				nameCnt++
			}
			if m.HasStrongSibilants {
				sibCnt++
			}
			if m.LoudnessDeltaDB > maxL {
				maxL = m.LoudnessDeltaDB
			}
			clipTot += m.ExpressiveClippedSamples
			wordTot += m.ExpressiveWordErrors
			extras = append(extras, m.ExtraGenModelMS)
			f0s = append(f0s, m.ExpressiveJoinF0JumpHz)
			engs = append(engs, m.ExpressiveJoinEnergyDB)

			cVals = append(cVals, m.ExpressiveHarshness.SpectralCentroidHz)
			hrVals = append(hrVals, m.ExpressiveHarshness.HighBandEnergyRatio)
			sdbVals = append(sdbVals, m.ExpressiveHarshness.SibilantToVoicedDB)
			hiVals = append(hiVals, m.ExpressiveHarshness.HarshnessIndex)

			fsVals = append(fsVals, m.ExpressiveFatigue.F0StdDevSemitones)
			spVals = append(spVals, m.ExpressiveFatigue.F0SpanSemitones)
			drVals = append(drVals, m.ExpressiveFatigue.DynamicRangeDB)
			evVals = append(evVals, m.ExpressiveFatigue.EnergyVarianceDB2)
			exVals = append(exVals, m.ExpressiveFatigue.PitchExcursionRateSTPerS)
			fiVals = append(fiVals, m.ExpressiveFatigue.FatigueIndex)
			if !m.ExpressiveFatigue.WithinNonCaricatureBounds {
				nonCaric = false
			}
		}
		res.StyleSummaries[st] = StyleSummary{
			Style:                   st,
			UtteranceCount:          len(ms),
			UnfamiliarNameLines:     nameCnt,
			StrongSibilantLines:     sibCnt,
			MaxLoudnessDeltaDB:      maxL,
			TotalClippedSamples:     clipTot,
			TotalCriticalWordErrors: wordTot,
			MedianExtraGenModelMS:   replay.EmpiricalQuantile(extras, 0.5),
			MedianJoinF0JumpHz:      replay.EmpiricalQuantile(f0s, 0.5),
			MedianJoinEnergyJumpDB:  replay.EmpiricalQuantile(engs, 0.5),
		}
		perStyleHarsh[st] = HarshnessMetrics{
			SpectralCentroidHz:  replay.EmpiricalQuantile(cVals, 0.5),
			HighBandEnergyRatio: replay.EmpiricalQuantile(hrVals, 0.5),
			SibilantToVoicedDB:  replay.EmpiricalQuantile(sdbVals, 0.5),
			HarshnessIndex:      replay.EmpiricalQuantile(hiVals, 0.5),
		}
		perStyleFat[st] = FatigueMetrics{
			F0StdDevSemitones:         replay.EmpiricalQuantile(fsVals, 0.5),
			F0SpanSemitones:           replay.EmpiricalQuantile(spVals, 0.5),
			DynamicRangeDB:            replay.EmpiricalQuantile(drVals, 0.5),
			EnergyVarianceDB2:         replay.EmpiricalQuantile(evVals, 0.5),
			PitchExcursionRateSTPerS:  replay.EmpiricalQuantile(exVals, 0.5),
			FatigueIndex:              replay.EmpiricalQuantile(fiVals, 0.5),
			WithinNonCaricatureBounds: nonCaric,
		}
	}

	res.NeutralMedianGenModelMS = replay.EmpiricalQuantile(nGenMS, 0.5)
	res.ExpressiveMedianGenMS = replay.EmpiricalQuantile(eGenMS, 0.5)
	res.ExtraMedianGenModelMS = replay.EmpiricalQuantile(extraGenMS, 0.5)
	res.ExtraMedianSynthWallMS = replay.EmpiricalQuantile(extraWallMS, 0.5)

	nMedCent := replay.EmpiricalQuantile(nCentroids, 0.5)
	eMedCent := replay.EmpiricalQuantile(eCentroids, 0.5)
	nMedSibDB := replay.EmpiricalQuantile(nSibDB, 0.5)
	eMedSibDB := replay.EmpiricalQuantile(eSibDB, 0.5)

	res.Harshness = HarshnessReport{
		Axis:                               "harshness_high_frequency_and_sibilants",
		NeutralMedianCentroidHz:            nMedCent,
		ExpressiveMedianCentroidHz:         eMedCent,
		CentroidDeltaHz:                    eMedCent - nMedCent,
		NeutralMedianHighBandRatio:         replay.EmpiricalQuantile(nHighRatios, 0.5),
		ExpressiveMedianHighBandRatio:      replay.EmpiricalQuantile(eHighRatios, 0.5),
		NeutralMedianSibilantToVoicedDB:    nMedSibDB,
		ExpressiveMedianSibilantToVoicedDB: eMedSibDB,
		DeEssingSibilantReductionDB:        nMedSibDB - eMedSibDB,
		StrongSibilantLinesCount:           len(sibHighRatios),
		StrongSibilantExpressiveRatio:      replay.EmpiricalQuantile(sibHighRatios, 0.5),
		NeutralMedianHarshnessIndex:        replay.EmpiricalQuantile(nHarshIdx, 0.5),
		ExpressiveMedianHarshnessIndex:     replay.EmpiricalQuantile(eHarshIdx, 0.5),
		PerStyleExpressive:                 perStyleHarsh,
		MethodologyNote:                    "Reported strictly separately from fatigue. Measures 256-pt Hann FFT spectral centroid, >=3 kHz energy ratio, and fricative-to-voiced RMS dB directly on level-matched 16 kHz PCM16 waveforms; objective acoustic proxy only, pending 3-listener human notes.",
	}

	res.Fatigue = FatigueReport{
		Axis:                                 "fatigue_f0_variance_and_dynamic_range",
		NeutralMedianF0StdDevST:              replay.EmpiricalQuantile(nF0Std, 0.5),
		ExpressiveMedianF0StdDevST:           replay.EmpiricalQuantile(eF0Std, 0.5),
		NeutralMedianF0SpanST:                replay.EmpiricalQuantile(nF0Span, 0.5),
		ExpressiveMedianF0SpanST:             replay.EmpiricalQuantile(eF0Span, 0.5),
		ExpressiveMaxF0SpanST:                maxFloat(eF0Span),
		NeutralMedianDynamicRangeDB:          replay.EmpiricalQuantile(nDynRange, 0.5),
		ExpressiveMedianDynamicRangeDB:       replay.EmpiricalQuantile(eDynRange, 0.5),
		ExpressiveMaxDynamicRangeDB:          maxFloat(eDynRange),
		NeutralMedianPitchExcursionSTPerS:    replay.EmpiricalQuantile(nExcursion, 0.5),
		ExpressiveMedianPitchExcursionSTPerS: replay.EmpiricalQuantile(eExcursion, 0.5),
		NeutralMedianFatigueIndex:            replay.EmpiricalQuantile(nFatIdx, 0.5),
		ExpressiveMedianFatigueIndex:         replay.EmpiricalQuantile(eFatIdx, 0.5),
		AllWithinNonCaricatureBounds:         allNonCaricature,
		PerStyleExpressive:                   perStyleFat,
		MethodologyNote:                      "Reported strictly separately from harshness. Measures voiced F0 standard deviation/span (semitones), pitch excursion rate (st/s), and active-phone dynamic range (p95-p10 dB); objective prosodic proxy only, pending 3-listener human fatigue notes.",
	}

	// Run unknown-style, trait-inference, and named-person mimicry fallback audit.
	fbAudit, err := RunFallbackSafetyAudit(corpus, seed)
	if err != nil {
		return res, replay.ExperimentArtifact{}, err
	}
	res.FallbackAudit = fbAudit

	// Run D3 continuity & snapshot isolation verification.
	d3Check, err := runD3ContinuityCheck(corpus[0], seed)
	if err != nil {
		return res, replay.ExperimentArtifact{}, err
	}
	res.D3Continuity = d3Check

	// Evaluate Fari 4 offline readiness vs full advancement gate.
	extraGenCeilMS := int(math.Ceil(math.Max(0, res.ExtraMedianGenModelMS)))
	res.OfflineFariReady = OfflineD4Ready(res.TotalClippedSamples, res.TotalCriticalWordErrors, extraGenCeilMS)
	// MUST return false because CompletedListeners == 0 (< 3)!
	res.FariAdvancementAccepted = AcceptD4Advancement(
		res.TotalClippedSamples,
		res.TotalCriticalWordErrors,
		extraGenCeilMS,
		res.ListenerScreen.CompletedListeners,
		0,
	)

	offlineChecksPassed := res.OfflineFariReady &&
		res.MaxLoudnessDeltaDB < MaxAllowedLoudnessDeltaDB &&
		res.FallbackAudit.AllPassed &&
		res.D3Continuity.ZeroLeakedMutations &&
		res.D3Continuity.FallbackControllerOK &&
		res.Fatigue.AllWithinNonCaricatureBounds

	if offlineChecksPassed && !res.FariAdvancementAccepted {
		res.Decision = replay.DecisionInconclusive
		res.DecisionReason = fmt.Sprintf(
			"Offline acoustics and safety passed across 24 lines (0 clipped samples, 0 critical-word errors, max loudness delta %.4f dB < 0.1 dB, extra median generation %.2f ms <= 40 ms, sibilant de-essing reduced sibilant-to-voiced ratio by %.2f dB, all %d/%d unknown-style/trait/mimicry fallbacks preserved neutral continuity), but 3-listener blind preference screen (>= 16/24 appropriateness) is pending.",
			res.MaxLoudnessDeltaDB,
			res.ExtraMedianGenModelMS,
			res.Harshness.DeEssingSibilantReductionDB,
			res.FallbackAudit.PassedCases,
			res.FallbackAudit.TotalCases,
		)
	} else if !offlineChecksPassed {
		res.Decision = replay.DecisionRetire
		res.DecisionReason = "Offline acoustic, clipping, intelligibility, generation-time, or safety fallback gate failed; return to neutral controls while keeping phrase continuity."
	} else {
		res.Decision = replay.DecisionAdvance
		res.DecisionReason = "All offline gates and 3-listener blind preference gates passed."
	}

	// Build redacted replay.ExperimentArtifact.
	boot := replay.ClusterPairedBootstrapCI(pairs, 2000, seed)
	catBoots := replay.ClusterBootstrapByCategory(pairs, 2000, seed)
	armSummaries := map[string]replay.ArmSummary{
		ArmNeutralControl:     replay.SummarizeArm(ArmNeutralControl, rowsByArm[ArmNeutralControl], 0),
		ArmExpressiveDelivery: replay.SummarizeArm(ArmExpressiveDelivery, rowsByArm[ArmExpressiveDelivery], 0),
	}

	frozenPayload, err := json.Marshal(struct {
		Experiment         string              `json:"experiment"`
		Specialists        int                 `json:"specialists"`
		UtteranceCount     int                 `json:"utterance_count"`
		SampleRateHz       int                 `json:"sample_rate_hz"`
		TargetLoudnessDBFS float64             `json:"target_loudness_dbfs"`
		MaxExtraGenMS      int                 `json:"max_extra_gen_ms"`
		PolicySHA256       string              `json:"policy_sha256"`
		StyleControlRanges []StyleControlRange `json:"style_control_ranges"`
	}{
		Experiment:         "D4",
		Specialists:        voice.TotalSpecialists,
		UtteranceCount:     len(corpus),
		SampleRateHz:       voice.SampleRate,
		TargetLoudnessDBFS: voice.TargetLoudnessDBFS,
		MaxExtraGenMS:      MaxExtraMedianGenMS,
		PolicySHA256:       res.PolicySHA256,
		StyleControlRanges: res.StyleControlRanges,
	})
	if err != nil {
		return res, replay.ExperimentArtifact{}, err
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "D4",
			RunID:           runID,
			CodeRevision:    rev,
			ModelID:         "ada-voice-64spec-d4",
			VoiceHash:       voiceHash,
			Seed:            seed,
			InputProvenance: "synthetic_d4_delivery_corpus_v1",
			BackendMode:     "pure_go_parametric_64spec",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "neutral_control_vs_bounded_expressive_delivery_24_lines",
			Arms:            []string{ArmNeutralControl, ArmExpressiveDelivery},
			FrozenManifest:  frozenPayload,
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion:      replay.ArtifactSchemaVersion,
			ExperimentID:       "D4",
			RunID:              runID,
			Decision:           res.Decision,
			ControlArm:         ArmNeutralControl,
			ChosenArm:          "",
			ChosenReason:       res.DecisionReason,
			Arms:               armSummaries,
			Bootstrap:          &boot,
			CategoryBootstraps: catBoots,
			PendingChecks: []string{
				"3-listener blind A/B appropriateness preference screen over 24 randomized level-matched WAV pairs (>= 16/24 utterance-majority required; ties allowed and do not count as wins)",
				"Independent human listener notes for harshness and fatigue (reported separately from acoustic proxies)",
			},
			RemainingUnknowns: []string{
				"Human perceptual appropriateness preference across encouragement, correction, curiosity, and reassurance without caricature",
				"Human perceptual ratings of sibilant harshness and multi-turn listening fatigue on unfamiliar names and sibilant-heavy lines",
			},
			NextEligibleIDs:     []string{"terminal_study"},
			ReproductionCommand: "go test -race -mod=readonly -count=1 -v ./lab/ada/voice/d4/...",
			RollbackCommand:     "return to neutral controls (StyleNeutral) while keeping D1/D3 phrase continuity",
		},
	}
	art.ReportMarkdown = renderD4Report(res, art)

	return res, art, nil
}

func renderD4Report(res D4Result, art replay.ExperimentArtifact) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))

	b.WriteString("\n## D4 Style-to-Control Ranges (Bounded, 64 Specialists Preserved)\n\n")
	b.WriteString("| Style | ID | Pace Mult | Pitch Move (st) | F0 Range (Hz) | Emphasis (dB) | Clause Pause (ms) | Sibilant De-Ess (dB) | Phrase Continuity |\n")
	b.WriteString("|---|---:|---|---|---|---|---|---|---|\n")
	for _, r := range res.StyleControlRanges {
		fmt.Fprintf(&b, "| %s | %d | [%.2f, %.2f] (%.2f) | [%.2f, %.2f] (%.2f) | [%.0f, %.0f] (%.0f) | [%.2f, %.2f] (%.2f) | [%.0f, %.0f] (%.0f) | [%.2f, %.2f] (%.2f) | %t |\n",
			r.Style, r.StyleID,
			r.PaceMultiplier.Min, r.PaceMultiplier.Max, r.PaceMultiplier.Target,
			r.PitchMovementSemitones.Min, r.PitchMovementSemitones.Max, r.PitchMovementSemitones.Target,
			r.F0RangeHz.Min, r.F0RangeHz.Max, r.F0RangeHz.Target,
			r.EmphasisDB.Min, r.EmphasisDB.Max, r.EmphasisDB.Target,
			r.ClausePauseMS.Min, r.ClausePauseMS.Max, r.ClausePauseMS.Target,
			r.SibilantDeEssHeadroomDB.Min, r.SibilantDeEssHeadroomDB.Max, r.SibilantDeEssHeadroomDB.Target,
			r.PreservePhraseContinuity,
		)
	}

	b.WriteString("\n## D4 Per-Style Acoustic, Intelligibility & Timing Audit\n\n")
	b.WriteString("| Style | Lines | Unfamiliar Names | Strong Sibilants | Max Loudness Delta (dB) | Clipped | Word Errors | Median Extra Gen (ms) | Median Join F0 Jump (Hz) | Median Join Eng Jump (dB) |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, st := range ApprovedExpressiveStyles() {
		s := res.StyleSummaries[st]
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %.4f | %d | %d | %.2f | %.2f | %.2f |\n",
			s.Style, s.UtteranceCount, s.UnfamiliarNameLines, s.StrongSibilantLines,
			s.MaxLoudnessDeltaDB, s.TotalClippedSamples, s.TotalCriticalWordErrors,
			s.MedianExtraGenModelMS, s.MedianJoinF0JumpHz, s.MedianJoinEnergyJumpDB,
		)
	}
	fmt.Fprintf(&b, "\n- **Extra median generation time (model):** `%.2f ms` (gate `<= 40 ms`); wall-clock delta: `%.3f ms`\n",
		res.ExtraMedianGenModelMS, res.ExtraMedianSynthWallMS)
	fmt.Fprintf(&b, "- **Max A/B loudness mismatch:** `%.4f dB` (limit `< 0.1 dB`, matched at `-20.0 dBFS`)\n", res.MaxLoudnessDeltaDB)
	fmt.Fprintf(&b, "- **Total clipped samples:** `%d` · **Total critical-word errors:** `%d`\n", res.TotalClippedSamples, res.TotalCriticalWordErrors)
	fmt.Fprintf(&b, "- **Browser specialists preserved:** `%d` across `%d` groups\n", res.TotalSpecialists, len(res.SpecialistGroups))

	b.WriteString("\n## D4 Harshness Report (Reported Separately from Fatigue)\n\n")
	fmt.Fprintf(&b, "- **Neutral median spectral centroid:** `%.1f Hz` vs **Expressive:** `%.1f Hz` (delta `%.1f Hz`)\n",
		res.Harshness.NeutralMedianCentroidHz, res.Harshness.ExpressiveMedianCentroidHz, res.Harshness.CentroidDeltaHz)
	fmt.Fprintf(&b, "- **Neutral median >=3 kHz high-band ratio:** `%.4f` vs **Expressive:** `%.4f`\n",
		res.Harshness.NeutralMedianHighBandRatio, res.Harshness.ExpressiveMedianHighBandRatio)
	fmt.Fprintf(&b, "- **Sibilant-to-voiced RMS ratio:** Neutral `%.2f dB` vs Expressive `%.2f dB` (de-essing reduction `%.2f dB`)\n",
		res.Harshness.NeutralMedianSibilantToVoicedDB, res.Harshness.ExpressiveMedianSibilantToVoicedDB, res.Harshness.DeEssingSibilantReductionDB)
	fmt.Fprintf(&b, "- **Strong-sibilant lines (`%d`):** expressive median >=3 kHz ratio `%.4f`\n",
		res.Harshness.StrongSibilantLinesCount, res.Harshness.StrongSibilantExpressiveRatio)
	fmt.Fprintf(&b, "- **Harshness index (0..1 proxy):** Neutral `%.4f` vs Expressive `%.4f`\n",
		res.Harshness.NeutralMedianHarshnessIndex, res.Harshness.ExpressiveMedianHarshnessIndex)
	fmt.Fprintf(&b, "- **Note:** %s\n", res.Harshness.MethodologyNote)

	b.WriteString("\n## D4 Fatigue Report (Reported Separately from Harshness)\n\n")
	fmt.Fprintf(&b, "- **Voiced F0 std-dev:** Neutral `%.3f st` vs Expressive `%.3f st`\n",
		res.Fatigue.NeutralMedianF0StdDevST, res.Fatigue.ExpressiveMedianF0StdDevST)
	fmt.Fprintf(&b, "- **Voiced F0 span:** Neutral `%.3f st` vs Expressive median `%.3f st` (max `%.3f st`, bound `<= %.1f st`)\n",
		res.Fatigue.NeutralMedianF0SpanST, res.Fatigue.ExpressiveMedianF0SpanST, res.Fatigue.ExpressiveMaxF0SpanST, NonCaricatureMaxF0SpanST)
	fmt.Fprintf(&b, "- **Active dynamic range (p95-p10):** Neutral `%.2f dB` vs Expressive median `%.2f dB` (max `%.2f dB`, bound `<= %.1f dB`)\n",
		res.Fatigue.NeutralMedianDynamicRangeDB, res.Fatigue.ExpressiveMedianDynamicRangeDB, res.Fatigue.ExpressiveMaxDynamicRangeDB, NonCaricatureMaxDynamicRangeDB)
	fmt.Fprintf(&b, "- **Pitch excursion rate:** Neutral `%.2f st/s` vs Expressive `%.2f st/s`\n",
		res.Fatigue.NeutralMedianPitchExcursionSTPerS, res.Fatigue.ExpressiveMedianPitchExcursionSTPerS)
	fmt.Fprintf(&b, "- **Fatigue index (0..1 proxy):** Neutral `%.4f` vs Expressive `%.4f` · All within non-caricature bounds: `%t`\n",
		res.Fatigue.NeutralMedianFatigueIndex, res.Fatigue.ExpressiveMedianFatigueIndex, res.Fatigue.AllWithinNonCaricatureBounds)
	fmt.Fprintf(&b, "- **Note:** %s\n", res.Fatigue.MethodologyNote)

	b.WriteString("\n## D4 Unknown-Style, Trait-Inference & Mimicry Fallback Audit\n\n")
	b.WriteString("| Case ID | Fari Approved | Effective Style | Reject Reason | Neutral WAV Match | Join F0 Jump (Hz) | Continuity Preserved | Pass |\n")
	b.WriteString("|---|---|---|---|---|---:|---|---|\n")
	for _, c := range res.FallbackAudit.Cases {
		fmt.Fprintf(&b, "| %s | %t | %s | %s | %t | %.2f | %t | %t |\n",
			c.CaseID, c.Resolution.FariApproved, c.Resolution.EffectiveStyle,
			c.Resolution.RejectReason, c.MatchedNeutralWAV, c.ClauseJoinF0JumpHz,
			c.ContinuityPreserved, c.Passed,
		)
	}

	b.WriteString("\n## D4 Blind Listener Screen Status\n\n")
	fmt.Fprintf(&b, "- **Status:** `%s` (`%d/%d` blind listeners completed; requires `>= %d/%d` utterance-majority preferences for appropriateness; ties allowed and do not count as wins)\n",
		res.ListenerScreen.Status, res.ListenerScreen.CompletedListeners, res.ListenerScreen.RequiredListeners,
		res.ListenerScreen.RequiredMajorityWins, res.ListenerScreen.TotalUtterances)
	fmt.Fprintf(&b, "- **Fari offline readiness:** `%t` · **Fari full advancement gate:** `%t` · **Decision:** `%s`\n",
		res.OfflineFariReady, res.FariAdvancementAccepted, res.Decision)

	return b.String()
}

func maxFloat(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	m := xs[0]
	for _, x := range xs[1:] {
		if x > m {
			m = x
		}
	}
	return m
}

func sanitizeCodeRev(rev string) string {
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return "dev"
	}
	var out strings.Builder
	for _, r := range rev {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '-' || r == ':' {
			out.WriteRune(r)
		}
	}
	if out.Len() == 0 {
		return "dev"
	}
	return out.String()
}
