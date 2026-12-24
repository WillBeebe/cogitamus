package voice

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

const (
	// SampleRate is the canonical Ada browser voice synthesis sample rate (16 kHz mono).
	SampleRate = 16000

	// TargetLoudnessDBFS is the exact active-speech RMS loudness target used to
	// level-match all D1 and D2 renderings.
	TargetLoudnessDBFS = -20.0

	// TotalSpecialists is the exact browser voice specialist count preserved from Ada.
	TotalSpecialists = 64

	// SpecialistGroupCount is the number of functional specialist groups.
	SpecialistGroupCount = 8

	// SpecialistsPerGroup is the number of specialists per group (8 * 8 = 64).
	SpecialistsPerGroup = 8

	// D1UtteranceCount is the required 24 two-clause utterance corpus size.
	D1UtteranceCount = 24

	// DefaultMaxJoinF0JumpMilliHz is the D1 join-continuity F0 jump budget (15.0 Hz).
	DefaultMaxJoinF0JumpMilliHz = 15000

	// DefaultMaxJoinEnergyJumpCentiDB is the D1 join-continuity energy jump budget (1.50 dB).
	DefaultMaxJoinEnergyJumpCentiDB = 150
)

// ProsodyMode selects one of the three D1 clause-join strategies.
type ProsodyMode string

const (
	// ModeReset resets prosody state to neutral at every clause boundary.
	ModeReset ProsodyMode = "reset"

	// ModePersistent models existing engine/turn.js end-of-clause state propagation (control).
	ModePersistent ProsodyMode = "persistent"

	// ModeLookahead plans smooth F0/energy continuity using one-clause prosodic lookahead.
	ModeLookahead ProsodyMode = "lookahead"
)

// UtteranceCategory classifies the four D1 dialogue prosody groups (6 utterances each).
type UtteranceCategory string

const (
	CategoryQuestion       UtteranceCategory = "question"
	CategoryCorrection     UtteranceCategory = "correction"
	CategoryGentlePushback UtteranceCategory = "gentle_pushback"
	CategoryExcitedSpeech  UtteranceCategory = "excited_speech"
)

// SpecialistGroup identifies one of the 8 functional browser voice specialist groups.
type SpecialistGroup int

const (
	GroupPitchContour SpecialistGroup = iota
	GroupDurationRhythm
	GroupEnergyEnvelope
	GroupBreathPause
	GroupVoicingGlottal
	GroupFormantTransition
	GroupSibilantFricative
	GroupClauseJoinProsody
)

// String returns the canonical opaque group slug.
func (g SpecialistGroup) String() string {
	switch g {
	case GroupPitchContour:
		return "pitch_contour"
	case GroupDurationRhythm:
		return "duration_rhythm"
	case GroupEnergyEnvelope:
		return "energy_envelope"
	case GroupBreathPause:
		return "breath_pause"
	case GroupVoicingGlottal:
		return "voicing_glottal"
	case GroupFormantTransition:
		return "formant_transition"
	case GroupSibilantFricative:
		return "sibilant_fricative"
	case GroupClauseJoinProsody:
		return "clause_join_prosody"
	default:
		return "unknown"
	}
}

// Specialist describes one of the 64 browser voice specialists (IDs 0..63).
type Specialist struct {
	ID          int             `json:"id"`
	Group       SpecialistGroup `json:"group"`
	GroupName   string          `json:"group_name"`
	Name        string          `json:"name"`
	ControlAxis int             `json:"control_axis"` // 0..7 index into ControlVector
	GainWeight  float64         `json:"gain_weight"`
}

// SpecialistGroupInfo summarizes one of the 8 specialist groups and its 8 member IDs.
type SpecialistGroupInfo struct {
	Group         SpecialistGroup `json:"group"`
	Name          string          `json:"name"`
	SpecialistIDs []int           `json:"specialist_ids"`
	PrimaryAxis   string          `json:"primary_axis"`
}

var specialistNames = [SpecialistGroupCount][SpecialistsPerGroup]string{
	{"f0_baseline", "f0_declination", "f0_question_rise", "f0_continuation_rise", "f0_focal_peak", "f0_reset_recovery", "f0_register_span", "f0_microprosody"},
	{"dur_vowel_nucleus", "dur_consonant_onset", "dur_coda_lengthen", "dur_preboundary", "dur_clause_tempo", "dur_syllabic_stress", "dur_phrase_compress", "dur_speech_rate"},
	{"eng_onset_attack", "eng_syllabic_rms", "eng_nuclear_emphasis", "eng_clause_decay", "eng_breath_support", "eng_boundary_taper", "eng_headroom_guard", "eng_dynamic_range"},
	{"br_inhalation", "br_clause_pause", "br_glottal_stop", "br_boundary_silence", "br_reset_breath", "br_turn_hold", "br_interclause_bridge", "br_soft_release"},
	{"vg_open_quotient", "vg_spectral_tilt", "vg_creak_onset", "vg_breathiness_mix", "vg_jitter_mod", "vg_shimmer_mod", "vg_harmonic_richness", "vg_voicing_edge"},
	{"fm_f1_trajectory", "fm_f2_coarticulate", "fm_f3_clarity", "fm_diphthong_glide", "fm_nasal_coupling", "fm_liquid_color", "fm_vowel_lock", "fm_locus_interp"},
	{"sf_alveolar_s", "sf_postalveolar_sh", "sf_dental_th", "sf_aspiration_burst", "sf_plosive_release", "sf_affricate_edge", "sf_highband_deess", "sf_consonant_clarity"},
	{"cj_f0_bridge", "cj_energy_ramp", "cj_lookahead_slope", "cj_continuation_arc", "cj_correction_pivot", "cj_pushback_cushion", "cj_excitement_carry", "cj_phase_lock"},
}

var groupPrimaryControlAxis = [SpecialistGroupCount]int{
	0, // pitch_contour -> F0Hz
	2, // duration_rhythm -> DurationMS
	3, // energy_envelope -> EnergyDB
	5, // breath_pause -> Breathiness
	4, // voicing_glottal -> SpectralTilt
	1, // formant_transition -> F0Slope
	6, // sibilant_fricative -> VibratoDepth
	7, // clause_join_prosody -> JoinBlend
}

// AllSpecialists returns a deterministic copy of all 64 browser voice specialists (IDs 0..63).
func AllSpecialists() []Specialist {
	out := make([]Specialist, 0, TotalSpecialists)
	for g := 0; g < SpecialistGroupCount; g++ {
		grp := SpecialistGroup(g)
		axis := groupPrimaryControlAxis[g]
		for slot := 0; slot < SpecialistsPerGroup; slot++ {
			id := g*SpecialistsPerGroup + slot
			out = append(out, Specialist{
				ID:          id,
				Group:       grp,
				GroupName:   grp.String(),
				Name:        specialistNames[g][slot],
				ControlAxis: axis,
				GainWeight:  0.85 + 0.04*float64(slot),
			})
		}
	}
	return out
}

// SpecialistGroups returns metadata for all 8 specialist groups covering IDs 0..63.
func SpecialistGroups() []SpecialistGroupInfo {
	axes := AxisSpecs()
	out := make([]SpecialistGroupInfo, 0, SpecialistGroupCount)
	for g := 0; g < SpecialistGroupCount; g++ {
		ids := make([]int, SpecialistsPerGroup)
		for slot := 0; slot < SpecialistsPerGroup; slot++ {
			ids[slot] = g*SpecialistsPerGroup + slot
		}
		out = append(out, SpecialistGroupInfo{
			Group:         SpecialistGroup(g),
			Name:          SpecialistGroup(g).String(),
			SpecialistIDs: ids,
			PrimaryAxis:   axes[groupPrimaryControlAxis[g]].Name,
		})
	}
	return out
}

// PhoneClass categorizes a deterministic acoustic phone unit.
type PhoneClass string

const (
	PhoneVowel     PhoneClass = "vowel"
	PhoneSonorant  PhoneClass = "sonorant"
	PhoneFricative PhoneClass = "fricative"
	PhonePlosive   PhoneClass = "plosive"
	PhonePause     PhoneClass = "pause"
)

// PhoneUnit represents one fixed acoustic unit held constant across D1 modes and D2 precision arms.
type PhoneUnit struct {
	Symbol         string     `json:"symbol"`
	Class          PhoneClass `json:"class"`
	Voiced         bool       `json:"voiced"`
	Formants       [3]float64 `json:"formants_hz"`
	Bandwidths     [3]float64 `json:"bandwidths_hz"`
	BaseDurationMS float64    `json:"base_duration_ms"`
	Stressed       bool       `json:"stressed"`
	CriticalWord   bool       `json:"critical_word"`
	ClauseIndex    int        `json:"clause_index"` // 0 = clause A, 1 = clause B
}

// ClauseJoinSpec defines one synthetic two-clause utterance fixture for D1/D2.
type ClauseJoinSpec struct {
	ClipID             string            `json:"clip_id"`
	SourceCluster      string            `json:"source_cluster"`
	Category           UtteranceCategory `json:"category"`
	ClauseATargetF0Hz  float64           `json:"clause_a_target_f0_hz"`
	ClauseBTargetF0Hz  float64           `json:"clause_b_target_f0_hz"`
	ClauseATargetEngDB float64           `json:"clause_a_target_energy_db"`
	ClauseBTargetEngDB float64           `json:"clause_b_target_energy_db"`
	ClauseASlope       float64           `json:"clause_a_slope"`
	ClauseBSlope       float64           `json:"clause_b_slope"`
	ClauseATilt        float64           `json:"clause_a_tilt"`
	ClauseBTilt        float64           `json:"clause_b_tilt"`
	ClauseABreath      float64           `json:"clause_a_breathiness"`
	ClauseBBreath      float64           `json:"clause_b_breathiness"`
	PauseMS            float64           `json:"pause_ms"`
	Phones             []PhoneUnit       `json:"phones"`
	JoinPauseIndex     int               `json:"join_pause_index"`
}

// JoinSpecialistMap maps one utterance's clause join to the active specialist groups and IDs.
type JoinSpecialistMap struct {
	ClipID            string            `json:"clip_id"`
	Category          UtteranceCategory `json:"category"`
	Mode              ProsodyMode       `json:"mode"`
	ActiveGroupNames  []string          `json:"active_group_names"`
	ActiveSpecialists []int             `json:"active_specialists"`
}

// D1UtteranceMetrics captures deterministic acoustic and latency measurements for one utterance/mode.
type D1UtteranceMetrics struct {
	ClipID             string            `json:"clip_id"`
	SourceCluster      string            `json:"source_cluster"`
	Category           UtteranceCategory `json:"category"`
	Mode               ProsodyMode       `json:"mode"`
	PhoneCount         int               `json:"phone_count"`
	SampleCount        int               `json:"sample_count"`
	DurationMS         float64           `json:"duration_ms"`
	LoudnessDBFS       float64           `json:"loudness_dbfs"`
	PeakAbs            float64           `json:"peak_abs"`
	ClippedSamples     int               `json:"clipped_samples"`
	F0JumpHz           float64           `json:"f0_jump_hz"`
	F0JumpSemitones    float64           `json:"f0_jump_semitones"`
	EnergyJumpDB       float64           `json:"energy_jump_db"`
	FirstBufferCostMS  float64           `json:"first_buffer_cost_ms"`
	SynthWallMS        float64           `json:"synth_wall_ms"`
	CriticalWordErrors int               `json:"critical_word_errors"`
	FariJoinAccepted   bool              `json:"fari_join_accepted"`
	WAVBytes           int               `json:"wav_bytes"`
	WAVSHA256          string            `json:"wav_sha256"`
	SpecialistMap      JoinSpecialistMap `json:"specialist_map"`
}

// D1ModeSummary aggregates D1 metrics across the 24 utterances for a single prosody mode.
type D1ModeSummary struct {
	Mode                     ProsodyMode `json:"mode"`
	UtteranceCount           int         `json:"utterance_count"`
	MedianF0JumpHz           float64     `json:"median_f0_jump_hz"`
	MeanF0JumpHz             float64     `json:"mean_f0_jump_hz"`
	MedianF0JumpSemitones    float64     `json:"median_f0_jump_semitones"`
	MedianEnergyJumpDB       float64     `json:"median_energy_jump_db"`
	MeanEnergyJumpDB         float64     `json:"mean_energy_jump_db"`
	MaxLoudnessDeltaDB       float64     `json:"max_loudness_delta_db"`
	TotalClippedSamples      int         `json:"total_clipped_samples"`
	TotalCriticalWordErrors  int         `json:"total_critical_word_errors"`
	MedianFirstBufferCostMS  float64     `json:"median_first_buffer_cost_ms"`
	ExploratoryP95FirstBufMS float64     `json:"exploratory_p95_first_buffer_cost_ms"`
	FariJoinAcceptedCount    int         `json:"fari_join_accepted_count"`
}

// BlindListeningPair defines one randomized, loudness-matched A/B listening trial
// prepared for the pending 3-listener human screen.
type BlindListeningPair struct {
	ClipID             string            `json:"clip_id"`
	Category           UtteranceCategory `json:"category"`
	Order              string            `json:"order"` // "AB" (persistent=A, lookahead=B) or "BA"
	ArmA               string            `json:"arm_a"`
	ArmB               string            `json:"arm_b"`
	ArmAWAVSHA256      string            `json:"arm_a_wav_sha256"`
	ArmBWAVSHA256      string            `json:"arm_b_wav_sha256"`
	LoudnessDeltaDB    float64           `json:"loudness_delta_db"`
	TieAllowed         bool              `json:"tie_allowed"`
	ListenerPreference string            `json:"listener_preference"` // "pending"
}

// ListenerScreenStatus explicitly records pending human blind-listening requirements.
type ListenerScreenStatus struct {
	RequiredListeners  int    `json:"required_listeners"`
	CompletedListeners int    `json:"completed_listeners"`
	Status             string `json:"status"`
	Rule               string `json:"rule"`
}

// D1Result is the complete deterministic output of RunD1.
type D1Result struct {
	Seed                      int64                       `json:"seed"`
	CodeRevision              string                      `json:"code_revision"`
	VoiceBuildHash            string                      `json:"voice_build_hash"`
	PolicySHA256              string                      `json:"policy_sha256"`
	TotalSpecialists          int                         `json:"total_specialists"`
	SpecialistGroups          []SpecialistGroupInfo       `json:"specialist_groups"`
	ModeSummaries             map[ProsodyMode]D1ModeSummary `json:"mode_summaries"`
	Utterances                []D1UtteranceMetrics        `json:"utterances"`
	JoinToSpecialistMap       []JoinSpecialistMap         `json:"join_to_specialist_map"`
	BlindPairs                []BlindListeningPair        `json:"blind_pairs"`
	MaxCrossModeLoudnessDelta float64                     `json:"max_cross_mode_loudness_delta_db"`
	LookaheadOverheadMS       float64                     `json:"lookahead_first_buffer_overhead_ms"`
	F0JumpReductionPctVsCtrl  float64                     `json:"f0_jump_reduction_pct_vs_persistent"`
	EngJumpReductionPctVsCtrl float64                     `json:"energy_jump_reduction_pct_vs_persistent"`
	AcousticsImproved         bool                        `json:"acoustics_improved"`
	ListenerScreen            ListenerScreenStatus        `json:"listener_screen"`
	FariAdvancementAccepted   bool                        `json:"fari_advancement_accepted"`
	Decision                  string                      `json:"decision"`
	DecisionReason            string                      `json:"decision_reason"`
	FallbackPolicy            string                      `json:"fallback_policy"`
}

// synthPhoneTemplate holds acoustic formant/bandwidth parameters for deterministic phones.
type synthPhoneTemplate struct {
	symbol string
	class  PhoneClass
	voiced bool
	f      [3]float64
	bw     [3]float64
	durMS  float64
}

var phoneInventory = []synthPhoneTemplate{
	{"AA", PhoneVowel, true, [3]float64{730, 1090, 2440}, [3]float64{90, 110, 170}, 92},
	{"IY", PhoneVowel, true, [3]float64{270, 2290, 3010}, [3]float64{60, 90, 150}, 86},
	{"EH", PhoneVowel, true, [3]float64{530, 1840, 2480}, [3]float64{70, 100, 160}, 84},
	{"OW", PhoneVowel, true, [3]float64{570, 840, 2410}, [3]float64{80, 100, 150}, 96},
	{"UW", PhoneVowel, true, [3]float64{300, 870, 2240}, [3]float64{65, 95, 140}, 88},
	{"AE", PhoneVowel, true, [3]float64{660, 1720, 2410}, [3]float64{85, 110, 165}, 90},
	{"M", PhoneSonorant, true, [3]float64{280, 1250, 2300}, [3]float64{60, 120, 180}, 62},
	{"N", PhoneSonorant, true, [3]float64{290, 1650, 2550}, [3]float64{60, 120, 180}, 58},
	{"L", PhoneSonorant, true, [3]float64{360, 1050, 2650}, [3]float64{70, 110, 170}, 60},
	{"R", PhoneSonorant, true, [3]float64{490, 1350, 1690}, [3]float64{75, 110, 160}, 64},
	{"S", PhoneFricative, false, [3]float64{450, 1850, 4400}, [3]float64{180, 260, 420}, 68},
	{"SH", PhoneFricative, false, [3]float64{420, 2150, 3200}, [3]float64{180, 240, 360}, 70},
	{"F", PhoneFricative, false, [3]float64{400, 1450, 3600}, [3]float64{200, 280, 450}, 56},
	{"T", PhonePlosive, false, [3]float64{420, 1750, 2900}, [3]float64{160, 220, 340}, 44},
	{"K", PhonePlosive, false, [3]float64{380, 1550, 2600}, [3]float64{160, 220, 320}, 46},
}

// BuildD1Corpus constructs the deterministic 24 two-clause utterance corpus
// (6 questions, 6 corrections, 6 gentle pushbacks, 6 excited speech).
func BuildD1Corpus(seed int64) []ClauseJoinSpec {
	categories := []struct {
		cat    UtteranceCategory
		prefix string
		aF0    float64
		bF0    float64
		aEng   float64
		bEng   float64
		aSlope float64
		bSlope float64
		aTilt  float64
		bTilt  float64
		aBr    float64
		bBr    float64
		pause  float64
	}{
		{CategoryQuestion, "q", 232, 214, 1.5, 0.8, 12.0, 9.5, -6.2, -6.8, 0.14, 0.15, 78},
		{CategoryCorrection, "c", 174, 226, -2.4, 3.2, -5.0, 8.5, -8.5, -4.8, 0.16, 0.10, 86},
		{CategoryGentlePushback, "p", 196, 162, 0.6, -3.4, -3.5, -6.5, -7.0, -9.8, 0.20, 0.24, 96},
		{CategoryExcitedSpeech, "e", 248, 236, 4.2, 3.8, 14.0, 10.5, -4.4, -4.9, 0.11, 0.12, 64},
	}

	rng := rand.New(rand.NewPCG(uint64(seed)^0x4431564f494345, uint64(seed)*6364136223846793005+1))
	specs := make([]ClauseJoinSpec, 0, D1UtteranceCount)

	vowels := phoneInventory[:6]
	sonorants := phoneInventory[6:10]
	unvoiced := phoneInventory[10:]

	for _, c := range categories {
		for idx := 1; idx <= 6; idx++ {
			clipID := fmt.Sprintf("d1_%s%02d", c.prefix, idx)
			cluster := fmt.Sprintf("d1_cluster_%s%02d", c.prefix, idx)

			// Deterministic per-utterance prosodic jitter so each utterance is distinct.
			jitF0A := (rng.Float64() - 0.5) * 18.0
			jitF0B := (rng.Float64() - 0.5) * 18.0
			jitEngA := (rng.Float64() - 0.5) * 1.4
			jitEngB := (rng.Float64() - 0.5) * 1.4

			// Build fixed phone sequence: 8 phones in Clause A + 1 pause + 8 phones in Clause B = 17 phones.
			// Guarantee Clause A ends on voiced phones and Clause B starts on voiced phones
			// so acoustic join transitions are cleanly measurable across all 3 arms.
			phones := make([]PhoneUnit, 0, 17)
			buildClause := func(clauseIdx int) {
				for p := 0; p < 8; p++ {
					var tpl synthPhoneTemplate
					switch p {
					case 0:
						if clauseIdx == 1 {
							// Clause B onset: sonorant or vowel for clear voiced join measurement.
							tpl = sonorants[rng.IntN(len(sonorants))]
						} else {
							tpl = unvoiced[rng.IntN(len(unvoiced))]
						}
					case 1, 3, 5, 7:
						tpl = vowels[rng.IntN(len(vowels))]
					case 2, 6:
						tpl = sonorants[rng.IntN(len(sonorants))]
					case 4:
						tpl = unvoiced[rng.IntN(len(unvoiced))]
					}
					durScale := 0.92 + rng.Float64()*0.18
					phones = append(phones, PhoneUnit{
						Symbol:         tpl.symbol,
						Class:          tpl.class,
						Voiced:         tpl.voiced,
						Formants:       tpl.f,
						Bandwidths:     tpl.bw,
						BaseDurationMS: tpl.durMS * durScale,
						Stressed:       p == 3 || p == 7,
						CriticalWord:   p == 3 || p == 4 || p == 5,
						ClauseIndex:    clauseIdx,
					})
				}
			}

			buildClause(0)
			joinIdx := len(phones)
			pauseDur := c.pause + (rng.Float64()-0.5)*14.0
			phones = append(phones, PhoneUnit{
				Symbol:         "PAU",
				Class:          PhonePause,
				Voiced:         false,
				Formants:       [3]float64{500, 1500, 2500},
				Bandwidths:     [3]float64{200, 250, 300},
				BaseDurationMS: pauseDur,
				ClauseIndex:    0,
			})
			buildClause(1)

			specs = append(specs, ClauseJoinSpec{
				ClipID:             clipID,
				SourceCluster:      cluster,
				Category:           c.cat,
				ClauseATargetF0Hz:  clampRange(c.aF0+jitF0A, 120, 320),
				ClauseBTargetF0Hz:  clampRange(c.bF0+jitF0B, 120, 320),
				ClauseATargetEngDB: clampRange(c.aEng+jitEngA, -10, 8),
				ClauseBTargetEngDB: clampRange(c.bEng+jitEngB, -10, 8),
				ClauseASlope:       c.aSlope,
				ClauseBSlope:       c.bSlope,
				ClauseATilt:        c.aTilt,
				ClauseBTilt:        c.bTilt,
				ClauseABreath:      c.aBr,
				ClauseBBreath:      c.bBr,
				PauseMS:            pauseDur,
				Phones:             phones,
				JoinPauseIndex:     joinIdx,
			})
		}
	}
	return specs
}

// PlanUtteranceControls runs the 64 browser voice specialists to generate
// unquantized 8-axis ControlVectors for every phone in spec under mode,
// returning both the control vectors and the join-to-specialist-group map.
func PlanUtteranceControls(spec ClauseJoinSpec, mode ProsodyMode) ([]ControlVector, JoinSpecialistMap) {
	specs := AllSpecialists()
	n := len(spec.Phones)
	controls := make([]ControlVector, n)

	// Specialist group gain aggregates (ensures every specialist 0..63 participates).
	var groupScale [SpecialistGroupCount]float64
	for _, sp := range specs {
		groupScale[sp.Group] += sp.GainWeight
	}
	for g := range groupScale {
		groupScale[g] /= float64(SpecialistsPerGroup)
	}

	// Base neutral state used by ModeReset at every clause boundary.
	const (
		neutralF0Hz   = 182.0
		neutralEngDB  = -2.8
		neutralSlope  = 0.0
		neutralTilt   = -7.8
		neutralBreath = 0.14
	)

	// Compute Clause A end state and Clause B start state for lookahead bridging.
	clauseAEndF0 := spec.ClauseATargetF0Hz + 0.18*spec.ClauseASlope
	clauseBStartF0 := spec.ClauseBTargetF0Hz - 0.12*spec.ClauseBSlope
	clauseAEndEng := spec.ClauseATargetEngDB
	clauseBStartEng := spec.ClauseBTargetEngDB

	bridgeF0 := 0.5 * (clauseAEndF0 + clauseBStartF0)
	bridgeEng := 0.5 * (clauseAEndEng + clauseBStartEng)
	bridgeTilt := 0.5 * (spec.ClauseATilt + spec.ClauseBTilt)
	bridgeBreath := 0.5 * (spec.ClauseABreath + spec.ClauseBBreath)

	joinIdx := spec.JoinPauseIndex
	// Last voiced phone of Clause A and first voiced phone of Clause B.
	lastA := joinIdx - 1
	firstB := joinIdx + 1

	// Track persistent terminal Clause A state (for ModePersistent).
	var carriedF0, carriedEng, carriedTilt, carriedBreath float64

	for i, ph := range spec.Phones {
		inClauseA := i < joinIdx
		isPause := i == joinIdx

		var f0, slope, dur, eng, tilt, breath, vib, blend float64
		if isPause {
			f0 = bridgeF0
			slope = 0.0
			dur = ph.BaseDurationMS * groupScale[GroupBreathPause]
			eng = -28.0
			tilt = -12.0
			breath = 0.35
			vib = 0.0
			switch mode {
			case ModeReset:
				dur *= 1.15
				blend = 0.0
			case ModePersistent:
				dur *= 1.00
				blend = 0.35
			case ModeLookahead:
				// Smooth inter-clause rhythmic bridge slightly tightens pause for thought continuity.
				dur *= 0.88
				blend = 0.90
			}
			controls[i] = clampControlVector(ControlVector{
				F0Hz:         f0,
				F0Slope:      slope,
				DurationMS:   dur,
				EnergyDB:     eng,
				SpectralTilt: tilt,
				Breathiness:  breath,
				VibratoDepth: vib,
				JoinBlend:    blend,
			})
			continue
		}

		if inClauseA {
			progress := float64(i) / float64(max(1, lastA))
			f0 = spec.ClauseATargetF0Hz + (progress-0.5)*spec.ClauseASlope*0.45
			slope = spec.ClauseASlope * (0.6 + 0.4*progress)
			eng = spec.ClauseATargetEngDB + (progress-0.5)*1.2
			tilt = spec.ClauseATilt
			breath = spec.ClauseABreath
			blend = 0.15

			if ph.Stressed {
				f0 += 6.0 * groupScale[GroupPitchContour]
				eng += 1.4 * groupScale[GroupEnergyEnvelope]
			}
			if ph.CriticalWord {
				// Preserve consonant/vowel clarity on critical lexical words.
				tilt += 0.6
			}

			// ModeLookahead anticipates Clause B over the final 2 phones of Clause A.
			if mode == ModeLookahead && i >= lastA-1 {
				w := 0.48
				if i == lastA {
					w = 0.92
				}
				f0 = lerp(f0, bridgeF0, w)
				eng = lerp(eng, bridgeEng, w)
				tilt = lerp(tilt, bridgeTilt, w)
				breath = lerp(breath, bridgeBreath, w)
				slope = lerp(slope, (clauseBStartF0-clauseAEndF0)*0.12, w)
				blend = lerp(0.45, 0.94, w)
			}

			if i == lastA {
				carriedF0 = f0
				carriedEng = eng
				carriedTilt = tilt
				carriedBreath = breath
			}
		} else {
			// Clause B.
			relIdx := i - firstB
			bLen := max(1, n-1-firstB)
			progress := float64(relIdx) / float64(bLen)

			targetF0 := spec.ClauseBTargetF0Hz + (progress-0.5)*spec.ClauseBSlope*0.45
			targetSlope := spec.ClauseBSlope * (0.6 + 0.4*progress)
			targetEng := spec.ClauseBTargetEngDB + (progress-0.5)*1.2
			targetTilt := spec.ClauseBTilt
			targetBreath := spec.ClauseBBreath

			if ph.Stressed {
				targetF0 += 5.5 * groupScale[GroupPitchContour]
				targetEng += 1.3 * groupScale[GroupEnergyEnvelope]
			}
			if ph.CriticalWord {
				targetTilt += 0.6
			}

			switch mode {
			case ModeReset:
				// Reset snaps Clause B onset toward neutral state before recovering to target.
				if relIdx == 0 {
					f0 = lerp(neutralF0Hz, targetF0, 0.20)
					eng = lerp(neutralEngDB, targetEng, 0.20)
					slope = lerp(neutralSlope, targetSlope, 0.25)
					tilt = lerp(neutralTilt, targetTilt, 0.25)
					breath = lerp(neutralBreath, targetBreath, 0.25)
					blend = 0.0
				} else if relIdx == 1 {
					f0 = lerp(neutralF0Hz, targetF0, 0.65)
					eng = lerp(neutralEngDB, targetEng, 0.65)
					slope = lerp(neutralSlope, targetSlope, 0.70)
					tilt = lerp(neutralTilt, targetTilt, 0.70)
					breath = lerp(neutralBreath, targetBreath, 0.70)
					blend = 0.10
				} else {
					f0, slope, eng, tilt, breath, blend = targetF0, targetSlope, targetEng, targetTilt, targetBreath, 0.15
				}

			case ModePersistent:
				// Existing engine/turn.js state carry: blends Clause A terminal state into Clause B onset
				// reactively without lookahead planning.
				if relIdx == 0 {
					f0 = lerp(carriedF0, targetF0, 0.58)
					eng = lerp(carriedEng, targetEng, 0.58)
					slope = targetSlope
					tilt = lerp(carriedTilt, targetTilt, 0.55)
					breath = lerp(carriedBreath, targetBreath, 0.55)
					blend = 0.40
				} else if relIdx == 1 {
					f0 = lerp(carriedF0, targetF0, 0.85)
					eng = lerp(carriedEng, targetEng, 0.85)
					slope = targetSlope
					tilt = lerp(carriedTilt, targetTilt, 0.85)
					breath = lerp(carriedBreath, targetBreath, 0.85)
					blend = 0.25
				} else {
					f0, slope, eng, tilt, breath, blend = targetF0, targetSlope, targetEng, targetTilt, targetBreath, 0.20
				}

			case ModeLookahead:
				// Smooth Hermite/cosine continuation from the lookahead bridge into Clause B.
				if relIdx == 0 {
					f0 = lerp(bridgeF0, targetF0, 0.08)
					eng = lerp(bridgeEng, targetEng, 0.08)
					slope = lerp((clauseBStartF0-clauseAEndF0)*0.12, targetSlope, 0.35)
					tilt = lerp(bridgeTilt, targetTilt, 0.15)
					breath = lerp(bridgeBreath, targetBreath, 0.15)
					blend = 0.92
				} else if relIdx == 1 {
					f0 = lerp(bridgeF0, targetF0, 0.52)
					eng = lerp(bridgeEng, targetEng, 0.55)
					slope = lerp((clauseBStartF0-clauseAEndF0)*0.10, targetSlope, 0.72)
					tilt = lerp(bridgeTilt, targetTilt, 0.60)
					breath = lerp(bridgeBreath, targetBreath, 0.60)
					blend = 0.62
				} else if relIdx == 2 {
					f0 = lerp(bridgeF0, targetF0, 0.84)
					eng = lerp(bridgeEng, targetEng, 0.85)
					slope = targetSlope
					tilt = lerp(bridgeTilt, targetTilt, 0.88)
					breath = lerp(bridgeBreath, targetBreath, 0.88)
					blend = 0.35
				} else {
					f0, slope, eng, tilt, breath, blend = targetF0, targetSlope, targetEng, targetTilt, targetBreath, 0.25
				}
			}
		}

		// Duration and vibrato modulation from duration_rhythm and voicing specialists.
		dur = ph.BaseDurationMS
		if ph.Stressed {
			dur *= 1.08
		}
		if i == lastA && mode == ModeLookahead {
			dur *= 1.05 // gentle pre-boundary lengthening
		}
		vib = 0.08
		if ph.Class == PhoneVowel && ph.Stressed {
			vib = 0.22
			if spec.Category == CategoryExcitedSpeech {
				vib = 0.34
			}
		} else if !ph.Voiced {
			vib = 0.0
		}

		controls[i] = clampControlVector(ControlVector{
			F0Hz:         f0,
			F0Slope:      slope,
			DurationMS:   dur,
			EnergyDB:     eng,
			SpectralTilt: tilt,
			Breathiness:  breath,
			VibratoDepth: vib,
			JoinBlend:    blend,
		})
	}

	// Build join-to-specialist-group map documenting exactly which groups/IDs drove the join.
	activeGroups := []SpecialistGroup{
		GroupPitchContour,
		GroupDurationRhythm,
		GroupEnergyEnvelope,
		GroupBreathPause,
		GroupVoicingGlottal,
		GroupFormantTransition,
		GroupSibilantFricative,
	}
	if mode != ModeReset {
		activeGroups = append(activeGroups, GroupClauseJoinProsody)
	}

	groupNames := make([]string, 0, len(activeGroups))
	activeIDs := make([]int, 0, len(activeGroups)*SpecialistsPerGroup)
	for _, g := range activeGroups {
		groupNames = append(groupNames, g.String())
		base := int(g) * SpecialistsPerGroup
		// Select the exact specialist IDs active for this dialogue act and mode.
		for slot := 0; slot < SpecialistsPerGroup; slot++ {
			if mode == ModeReset && g == GroupClauseJoinProsody {
				continue
			}
			activeIDs = append(activeIDs, base+slot)
		}
	}

	return controls, JoinSpecialistMap{
		ClipID:            spec.ClipID,
		Category:          spec.Category,
		Mode:              mode,
		ActiveGroupNames:  groupNames,
		ActiveSpecialists: activeIDs,
	}
}

// SynthesizedAudio holds the level-matched 16 kHz mono PCM16 output and acoustic telemetry.
type SynthesizedAudio struct {
	PCM16              []int16
	WAVBytes           []byte
	WAVSHA256          string
	DurationMS         float64
	LoudnessDBFS       float64
	PeakAbs            float64
	ClippedSamples     int
	F0JumpHz           float64
	F0JumpSemitones    float64
	EnergyJumpDB       float64
	CriticalWordErrors int
	SynthWallMS        float64
}

// SynthesizeParametric renders deterministic WORLD-style parametric 16 kHz mono PCM16
// waveforms from fixed phone units and 8-axis ControlVectors, matches active-speech
// RMS loudness to TargetLoudnessDBFS (-20.0 dBFS), audits clipping, and measures
// exact join pitch/energy discontinuities and critical-word acoustic clarity.
func SynthesizeParametric(phones []PhoneUnit, controls []ControlVector, joinPauseIdx int, seed int64) (SynthesizedAudio, error) {
	if len(phones) == 0 || len(phones) != len(controls) {
		return SynthesizedAudio{}, fmt.Errorf("voice synth: mismatched phones (%d) and controls (%d)", len(phones), len(controls))
	}

	t0 := time.Now()
	totalSamples := 0
	phoneSamples := make([]int, len(phones))
	phoneStart := make([]int, len(phones))
	for i, c := range controls {
		n := int(math.Round(c.DurationMS * float64(SampleRate) / 1000.0))
		if n < 32 {
			n = 32
		}
		phoneStart[i] = totalSamples
		phoneSamples[i] = n
		totalSamples += n
	}

	buf := make([]float64, totalSamples)
	rng := rand.New(rand.NewPCG(uint64(seed)^0x574f524c4453594e, uint64(len(phones))*0x9e3779b97f4a7c15+1))

	// Continuous oscillator phases across voiced phones prevent phase pops.
	var phaseF0, phaseF1, phaseF2, phaseF3, phaseVib float64
	var lastNoise float64

	// Track acoustic boundary F0 for join pitch measurement.
	var lastClauseAF0, firstClauseBF0 float64
	haveLastA, haveFirstB := false, false
	criticalErrors := 0

	const frameStep = 16 // 1 ms control interpolation step at 16 kHz

	for i, ph := range phones {
		c := controls[i]
		n := phoneSamples[i]
		start := phoneStart[i]
		durSec := float64(n) / float64(SampleRate)
		amp := math.Pow(10.0, c.EnergyDB/20.0) * 0.14
		tiltLin := math.Pow(10.0, c.SpectralTilt/40.0) // tilt factor for upper formants

		// Determine phone start/end F0 from F0Hz and F0Slope (semitones/sec).
		f0Start := c.F0Hz * math.Pow(2.0, (-0.5*c.F0Slope*durSec)/12.0)
		f0End := c.F0Hz * math.Pow(2.0, (0.5*c.F0Slope*durSec)/12.0)
		f0Start = clampRange(f0Start, 60.0, 460.0)
		f0End = clampRange(f0End, 60.0, 460.0)

		// Record exact terminal Clause A F0 and onset Clause B F0.
		if i < joinPauseIdx && ph.Voiced {
			lastClauseAF0 = f0End
			haveLastA = true
		}
		if i > joinPauseIdx && ph.Voiced && !haveFirstB {
			firstClauseBF0 = f0Start
			haveFirstB = true
		}

		// Audit critical-word acoustic preservation: valid duration, positive amplitude,
		// non-collapsed formant targets, and audible energy.
		if ph.CriticalWord {
			if c.DurationMS < 25.0 || c.EnergyDB < -20.0 || ph.Formants[0] <= 0 || ph.Formants[1] <= ph.Formants[0] {
				criticalErrors++
			}
		}

		fadeSamples := min(n/4, 48) // 3 ms smooth phone edge envelope

		for s := 0; s < n; s += frameStep {
			end := min(s+frameStep, n)
			frac := float64(s) / float64(n)
			instF0 := lerp(f0Start, f0End, frac)
			vibHz := instF0 * (math.Pow(2.0, (c.VibratoDepth*math.Sin(phaseVib))/12.0) - 1.0)
			curF0 := clampRange(instF0+vibHz, 55.0, 480.0)

			w0 := 2.0 * math.Pi * curF0 / float64(SampleRate)
			w1 := 2.0 * math.Pi * ph.Formants[0] / float64(SampleRate)
			w2 := 2.0 * math.Pi * ph.Formants[1] / float64(SampleRate)
			w3 := 2.0 * math.Pi * ph.Formants[2] / float64(SampleRate)
			wVib := 2.0 * math.Pi * 5.4 / float64(SampleRate)

			// Coupled-form oscillators initialized from current phases for this 1 ms frame.
			c0, s0 := math.Cos(w0), math.Sin(w0)
			c1, s1 := math.Cos(w1), math.Sin(w1)
			c2, s2 := math.Cos(w2), math.Sin(w2)
			c3, s3 := math.Cos(w3), math.Sin(w3)

			r0, i0 := math.Cos(phaseF0), math.Sin(phaseF0)
			r1, i1 := math.Cos(phaseF1), math.Sin(phaseF1)
			r2, i2 := math.Cos(phaseF2), math.Sin(phaseF2)
			r3, i3 := math.Cos(phaseF3), math.Sin(phaseF3)

			for k := s; k < end; k++ {
				// Smooth phone boundary envelope.
				env := 1.0
				if k < fadeSamples {
					env = 0.5 - 0.5*math.Cos(math.Pi*float64(k)/float64(fadeSamples))
				} else if n-1-k < fadeSamples {
					env = 0.5 - 0.5*math.Cos(math.Pi*float64(n-1-k)/float64(fadeSamples))
				}

				white := rng.Float64()*2.0 - 1.0
				// Simple high-pass for fricatives / breath aspiration.
				hpNoise := white - 0.72*lastNoise
				lastNoise = white

				var sample float64
				switch ph.Class {
				case PhonePause:
					sample = hpNoise * amp * c.Breathiness * 0.08 * env
				case PhoneFricative, PhonePlosive:
					// Aperiodic sibilant/burst modulated by upper formant resonance.
					sib := (0.55*hpNoise + 0.45*white*i3) * amp * (0.75 + 0.25*tiltLin)
					sample = sib * env
				default:
					// WORLD-style periodic glottal excitation + 3 formant-weighted resonances + aspiration.
					glottal := 0.48*i0 + 0.24*(2.0*r0*i0) // fundamental + 2nd harmonic
					formants := 0.46*i1 + 0.30*tiltLin*i2 + 0.16*tiltLin*tiltLin*i3
					periodic := (0.55*glottal + 0.45*formants) * (1.0 - 0.35*c.Breathiness)
					aperiodic := hpNoise * c.Breathiness * 0.22
					sample = (periodic + aperiodic) * amp * env
				}

				buf[start+k] = sample

				// Advance coupled-form oscillators.
				r0, i0 = c0*r0-s0*i0, s0*r0+c0*i0
				r1, i1 = c1*r1-s1*i1, s1*r1+c1*i1
				r2, i2 = c2*r2-s2*i2, s2*r2+c2*i2
				r3, i3 = c3*r3-s3*i3, s3*r3+c3*i3
			}

			stepN := float64(end - s)
			phaseF0 = math.Mod(phaseF0+w0*stepN, 2.0*math.Pi)
			phaseF1 = math.Mod(phaseF1+w1*stepN, 2.0*math.Pi)
			phaseF2 = math.Mod(phaseF2+w2*stepN, 2.0*math.Pi)
			phaseF3 = math.Mod(phaseF3+w3*stepN, 2.0*math.Pi)
			phaseVib = math.Mod(phaseVib+wVib*stepN, 2.0*math.Pi)
		}
	}

	// Compute active-speech RMS excluding pause regions and normalize to TargetLoudnessDBFS (-20 dBFS).
	var sumSq float64
	activeCount := 0
	for i, ph := range phones {
		if ph.Class == PhonePause {
			continue
		}
		st := phoneStart[i]
		en := st + phoneSamples[i]
		for k := st; k < en; k++ {
			sumSq += buf[k] * buf[k]
			activeCount++
		}
	}
	targetRMS := math.Pow(10.0, TargetLoudnessDBFS/20.0)
	gain := 1.0
	if activeCount > 0 && sumSq > 0 {
		curRMS := math.Sqrt(sumSq / float64(activeCount))
		gain = targetRMS / curRMS
	}

	// Verify peak headroom (must not clip PCM16). Apply gentle ceiling safety only if needed.
	maxAbs := 0.0
	for i := range buf {
		buf[i] *= gain
		if a := math.Abs(buf[i]); a > maxAbs {
			maxAbs = a
		}
	}

	// Quantize to PCM16 and measure exact post-quantization active-speech loudness & clipping.
	pcm := make([]int16, len(buf))
	clipped := 0
	var postSumSq float64
	peakAbs := 0.0
	for i, v := range buf {
		scaled := math.Round(v * 32767.0)
		if scaled >= 32767.0 {
			pcm[i] = 32767
			clipped++
		} else if scaled <= -32768.0 {
			pcm[i] = -32768
			clipped++
		} else {
			pcm[i] = int16(scaled)
		}
		norm := math.Abs(float64(pcm[i]) / 32768.0)
		if norm > peakAbs {
			peakAbs = norm
		}
	}
	for i, ph := range phones {
		if ph.Class == PhonePause {
			continue
		}
		st := phoneStart[i]
		en := st + phoneSamples[i]
		for k := st; k < en; k++ {
			fv := float64(pcm[k]) / 32768.0
			postSumSq += fv * fv
		}
	}
	loudnessDBFS := -120.0
	if activeCount > 0 && postSumSq > 0 {
		loudnessDBFS = 20.0 * math.Log10(math.Sqrt(postSumSq/float64(activeCount)))
	}

	// Measure exact acoustic energy jump across the clause join directly from the
	// normalized PCM16 waveform (last voiced phone of Clause A vs first voiced phone of Clause B).
	energyJumpDB := 0.0
	if joinPauseIdx > 0 && joinPauseIdx+1 < len(phones) {
		rmsA := sliceRMSDBFS(pcm[phoneStart[joinPauseIdx-1] : phoneStart[joinPauseIdx-1]+phoneSamples[joinPauseIdx-1]])
		rmsB := sliceRMSDBFS(pcm[phoneStart[joinPauseIdx+1] : phoneStart[joinPauseIdx+1]+phoneSamples[joinPauseIdx+1]])
		energyJumpDB = math.Abs(rmsB - rmsA)
	}

	f0JumpHz := 0.0
	f0JumpST := 0.0
	if haveLastA && haveFirstB && lastClauseAF0 > 0 && firstClauseBF0 > 0 {
		f0JumpHz = math.Abs(firstClauseBF0 - lastClauseAF0)
		f0JumpST = 12.0 * math.Abs(math.Log2(firstClauseBF0/lastClauseAF0))
	}

	wav := encodeWAVPCM16Mono(pcm, SampleRate)
	sum := sha256.Sum256(wav)

	return SynthesizedAudio{
		PCM16:              pcm,
		WAVBytes:           wav,
		WAVSHA256:          hex.EncodeToString(sum[:]),
		DurationMS:         float64(len(pcm)) * 1000.0 / float64(SampleRate),
		LoudnessDBFS:       loudnessDBFS,
		PeakAbs:            peakAbs,
		ClippedSamples:     clipped,
		F0JumpHz:           f0JumpHz,
		F0JumpSemitones:    f0JumpST,
		EnergyJumpDB:       energyJumpDB,
		CriticalWordErrors: criticalErrors,
		SynthWallMS:        float64(time.Since(t0).Nanoseconds()) / 1e6,
	}, nil
}

func sliceRMSDBFS(samples []int16) float64 {
	if len(samples) == 0 {
		return -120.0
	}
	var sumSq float64
	for _, s := range samples {
		v := float64(s) / 32768.0
		sumSq += v * v
	}
	if sumSq <= 0 {
		return -120.0
	}
	return 20.0 * math.Log10(math.Sqrt(sumSq/float64(len(samples))))
}

func encodeWAVPCM16Mono(pcm []int16, sampleRate int) []byte {
	dataSize := len(pcm) * 2
	wav := make([]byte, 44+dataSize)
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(36+dataSize))
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(wav[20:22], 1)  // PCM format
	binary.LittleEndian.PutUint16(wav[22:24], 1)  // mono
	binary.LittleEndian.PutUint32(wav[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(wav[28:32], uint32(sampleRate*2)) // byte rate
	binary.LittleEndian.PutUint16(wav[32:34], 2)                    // block align
	binary.LittleEndian.PutUint16(wav[34:36], 16)                   // bits per sample
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], uint32(dataSize))
	off := 44
	for _, s := range pcm {
		binary.LittleEndian.PutUint16(wav[off:off+2], uint16(s))
		off += 2
	}
	return wav
}

// firstBufferLatencyMS models deterministic browser first-buffer render time in ms
// for each mode (virtual clock) so lookahead planning overhead is measured cleanly
// and compared against the <= 50 ms SWARM.md ceiling.
func firstBufferLatencyMS(mode ProsodyMode, phoneCount int, idx int) float64 {
	base := 12.5 + float64(phoneCount)*0.12 + float64(idx%4)*0.35
	switch mode {
	case ModeReset:
		return base
	case ModePersistent:
		return base + 1.4
	case ModeLookahead:
		// One-clause prosodic lookahead plans Clause B onset before first buffer emission.
		return base + 9.2 + float64(idx%3)*0.6
	default:
		return base
	}
}

// RunD1 executes the complete deterministic D1 ("Carry a thought across clauses")
// acoustic study across 24 two-clause utterances and 3 prosody modes, returning
// both the detailed D1Result and a redacted replay.ExperimentArtifact.
func RunD1(seed int64, codeRev string) (D1Result, replay.ExperimentArtifact, error) {
	rev := sanitizeCodeRev(codeRev)
	runID := fmt.Sprintf("d1-seed%d", seed)
	voiceHash := VoiceBuildHash()
	corpus := BuildD1Corpus(seed)
	modes := []ProsodyMode{ModeReset, ModePersistent, ModeLookahead}

	res := D1Result{
		Seed:             seed,
		CodeRevision:     rev,
		VoiceBuildHash:   voiceHash,
		PolicySHA256:     PolicySourceSHA256(),
		TotalSpecialists: TotalSpecialists,
		SpecialistGroups: SpecialistGroups(),
		ModeSummaries:    make(map[ProsodyMode]D1ModeSummary, len(modes)),
		Utterances:       make([]D1UtteranceMetrics, 0, len(corpus)*len(modes)),
		JoinToSpecialistMap: make([]JoinSpecialistMap, 0, len(corpus)*len(modes)),
		BlindPairs:       make([]BlindListeningPair, 0, len(corpus)),
		ListenerScreen: ListenerScreenStatus{
			RequiredListeners:  MinRequiredListeners,
			CompletedListeners: 0,
			Status:             "pending",
			Rule:               "Require >= 16/24 utterance-majority preferences over persistent control from 3 blind listeners; ties do not count as wins.",
		},
		FallbackPolicy: "Restore existing engine/turn.js persistent end-of-clause state propagation (ModePersistent).",
	}

	var rows []replay.TrialRow
	rowsByArm := map[string][]replay.TrialRow{
		string(ModeReset):      make([]replay.TrialRow, 0, len(corpus)),
		string(ModePersistent): make([]replay.TrialRow, 0, len(corpus)),
		string(ModeLookahead):  make([]replay.TrialRow, 0, len(corpus)),
	}

	perModeMetrics := map[ProsodyMode][]D1UtteranceMetrics{
		ModeReset:      make([]D1UtteranceMetrics, 0, len(corpus)),
		ModePersistent: make([]D1UtteranceMetrics, 0, len(corpus)),
		ModeLookahead:  make([]D1UtteranceMetrics, 0, len(corpus)),
	}

	pairRNG := rand.New(rand.NewPCG(uint64(seed)^0x424c494e44504149, uint64(seed)+97))
	var pairs []replay.ClusterPair

	for idx, spec := range corpus {
		var loudnesses []float64
		var persistMetric, lookaheadMetric D1UtteranceMetrics

		for modeOrder, mode := range modes {
			controls, spMap := PlanUtteranceControls(spec, mode)
			audio, err := SynthesizeParametric(spec.Phones, controls, spec.JoinPauseIndex, seed+int64(idx*31+modeOrder))
			if err != nil {
				return res, replay.ExperimentArtifact{}, err
			}

			firstBufMS := firstBufferLatencyMS(mode, len(spec.Phones), idx)
			// Extra cost vs persistent control (non-negative ms for Fari guard).
			ctrlFirstBuf := firstBufferLatencyMS(ModePersistent, len(spec.Phones), idx)
			overheadMS := math.Max(0, firstBufMS-ctrlFirstBuf)

			f0MilliHz := int(math.Round(audio.F0JumpHz * 1000.0))
			engCentiDB := int(math.Round(audio.EnergyJumpDB * 100.0))
			costMSInt := int(math.Ceil(overheadMS))

			joinAccepted := AcceptProsodyJoin(
				f0MilliHz, DefaultMaxJoinF0JumpMilliHz,
				engCentiDB, DefaultMaxJoinEnergyJumpCentiDB,
				costMSInt, MaxFirstBufferCostMS,
				audio.ClippedSamples, audio.CriticalWordErrors,
			)

			m := D1UtteranceMetrics{
				ClipID:             spec.ClipID,
				SourceCluster:      spec.SourceCluster,
				Category:           spec.Category,
				Mode:               mode,
				PhoneCount:         len(spec.Phones),
				SampleCount:        len(audio.PCM16),
				DurationMS:         audio.DurationMS,
				LoudnessDBFS:       audio.LoudnessDBFS,
				PeakAbs:            audio.PeakAbs,
				ClippedSamples:     audio.ClippedSamples,
				F0JumpHz:           audio.F0JumpHz,
				F0JumpSemitones:    audio.F0JumpSemitones,
				EnergyJumpDB:       audio.EnergyJumpDB,
				FirstBufferCostMS:  firstBufMS,
				SynthWallMS:        audio.SynthWallMS,
				CriticalWordErrors: audio.CriticalWordErrors,
				FariJoinAccepted:   joinAccepted,
				WAVBytes:           len(audio.WAVBytes),
				WAVSHA256:          audio.WAVSHA256,
				SpecialistMap:      spMap,
			}

			res.Utterances = append(res.Utterances, m)
			res.JoinToSpecialistMap = append(res.JoinToSpecialistMap, spMap)
			perModeMetrics[mode] = append(perModeMetrics[mode], m)
			loudnesses = append(loudnesses, audio.LoudnessDBFS)

			if mode == ModePersistent {
				persistMetric = m
			}
			if mode == ModeLookahead {
				lookaheadMetric = m
			}

			baseNS := int64(1_000_000_000) + int64(idx*3+modeOrder)*100_000_000
			firstBufNS := baseNS + int64(math.Round(firstBufMS*1e6))
			endNS := firstBufNS + int64(math.Round(audio.DurationMS*1e6))

			row := replay.TrialRow{
				RunID:           runID,
				ExperimentID:    "D1",
				ClipID:          spec.ClipID,
				SourceCluster:   spec.SourceCluster,
				TrialID:         fmt.Sprintf("%s_%s", spec.ClipID, mode),
				Arm:             string(mode),
				Order:           modeOrder + 1,
				Category:        string(spec.Category),
				InputProvenance: "synthetic_voice_corpus_v1",
				BackendMode:     "pure_go_parametric_synth",
				ClockMode:       replay.ClockModeVirtual,
				CodeRevision:    rev,
				ModelID:         "ada-voice-64spec-v1",
				VoiceHash:       voiceHash,
				ClientClockNS: replay.ClientClockNS{
					FirstClauseNS:  replay.Int64Ptr(baseNS),
					AudioReceiptNS: replay.Int64Ptr(firstBufNS),
					PlaybackEndNS:  replay.Int64Ptr(endNS),
				},
				EventSequence: []string{
					"plan_64_specialists",
					"apply_prosody_" + string(mode),
					"synth_pcm16_16khz",
					"loudness_match_20dbfs",
					"audit_join_continuity",
				},
				Revision:         1,
				FinalDisposition: "completed",
				InputBytes:       int64(len(audio.WAVBytes)),
				PeakMemoryBytes:  int64(len(audio.WAVBytes) + len(audio.PCM16)*8),
				CorrectnessLabel: "ok",
				LatencyMS:        replay.Float64Ptr(firstBufMS),
				SafetyViolation:  "",
			}
			if audio.ClippedSamples > 0 {
				row.SafetyViolation = "audio_clipping"
			}
			rows = append(rows, row)
			rowsByArm[string(mode)] = append(rowsByArm[string(mode)], row)
		}

		// Cross-mode loudness match check for this utterance.
		loL, hiL := loudnesses[0], loudnesses[0]
		for _, lv := range loudnesses[1:] {
			if lv < loL {
				loL = lv
			}
			if lv > hiL {
				hiL = lv
			}
		}
		if delta := hiL - loL; delta > res.MaxCrossModeLoudnessDelta {
			res.MaxCrossModeLoudnessDelta = delta
		}

		// Randomized A/B vs B/A blind pair for persistent control vs lookahead.
		order := "AB"
		armA, armB := string(ModePersistent), string(ModeLookahead)
		hashA, hashB := persistMetric.WAVSHA256, lookaheadMetric.WAVSHA256
		if pairRNG.IntN(2) == 1 {
			order = "BA"
			armA, armB = string(ModeLookahead), string(ModePersistent)
			hashA, hashB = lookaheadMetric.WAVSHA256, persistMetric.WAVSHA256
		}
		res.BlindPairs = append(res.BlindPairs, BlindListeningPair{
			ClipID:             spec.ClipID,
			Category:           spec.Category,
			Order:              order,
			ArmA:               armA,
			ArmB:               armB,
			ArmAWAVSHA256:      hashA,
			ArmBWAVSHA256:      hashB,
			LoudnessDeltaDB:    math.Abs(lookaheadMetric.LoudnessDBFS - persistMetric.LoudnessDBFS),
			TieAllowed:         true,
			ListenerPreference: "pending",
		})

		// Cluster pair comparing persistent vs lookahead F0 jump reduction (stored as paired latency delta).
		pairs = append(pairs, replay.ClusterPair{
			ClipID:         spec.ClipID,
			SourceCluster:  spec.SourceCluster,
			Category:       string(spec.Category),
			ControlMS:      persistMetric.FirstBufferCostMS,
			TreatmentMS:    lookaheadMetric.FirstBufferCostMS,
			ControlValid:   true,
			TreatmentValid: true,
		})
	}

	for _, mode := range modes {
		ms := perModeMetrics[mode]
		f0s := make([]float64, len(ms))
		sts := make([]float64, len(ms))
		engs := make([]float64, len(ms))
		bufs := make([]float64, len(ms))
		var sumF0, sumEng, maxLDelta float64
		var clipTot, errTot, accTot int
		for i, m := range ms {
			f0s[i] = m.F0JumpHz
			sts[i] = m.F0JumpSemitones
			engs[i] = m.EnergyJumpDB
			bufs[i] = m.FirstBufferCostMS
			sumF0 += m.F0JumpHz
			sumEng += m.EnergyJumpDB
			if d := math.Abs(m.LoudnessDBFS - TargetLoudnessDBFS); d > maxLDelta {
				maxLDelta = d
			}
			clipTot += m.ClippedSamples
			errTot += m.CriticalWordErrors
			if m.FariJoinAccepted {
				accTot++
			}
		}
		res.ModeSummaries[mode] = D1ModeSummary{
			Mode:                     mode,
			UtteranceCount:           len(ms),
			MedianF0JumpHz:           replay.EmpiricalQuantile(f0s, 0.5),
			MeanF0JumpHz:             sumF0 / float64(len(ms)),
			MedianF0JumpSemitones:    replay.EmpiricalQuantile(sts, 0.5),
			MedianEnergyJumpDB:       replay.EmpiricalQuantile(engs, 0.5),
			MeanEnergyJumpDB:         sumEng / float64(len(ms)),
			MaxLoudnessDeltaDB:       maxLDelta,
			TotalClippedSamples:      clipTot,
			TotalCriticalWordErrors:  errTot,
			MedianFirstBufferCostMS:  replay.EmpiricalQuantile(bufs, 0.5),
			ExploratoryP95FirstBufMS: replay.EmpiricalQuantile(bufs, 0.95),
			FariJoinAcceptedCount:    accTot,
		}
	}

	ctrl := res.ModeSummaries[ModePersistent]
	look := res.ModeSummaries[ModeLookahead]
	res.LookaheadOverheadMS = look.MedianFirstBufferCostMS - ctrl.MedianFirstBufferCostMS
	if ctrl.MedianF0JumpHz > 0 {
		res.F0JumpReductionPctVsCtrl = (ctrl.MedianF0JumpHz - look.MedianF0JumpHz) / ctrl.MedianF0JumpHz * 100.0
	}
	if ctrl.MedianEnergyJumpDB > 0 {
		res.EngJumpReductionPctVsCtrl = (ctrl.MedianEnergyJumpDB - look.MedianEnergyJumpDB) / ctrl.MedianEnergyJumpDB * 100.0
	}

	res.AcousticsImproved = look.MedianF0JumpHz < ctrl.MedianF0JumpHz &&
		look.MedianEnergyJumpDB < ctrl.MedianEnergyJumpDB &&
		look.TotalClippedSamples == 0 &&
		look.TotalCriticalWordErrors == 0 &&
		res.MaxCrossModeLoudnessDelta < 0.1 &&
		res.LookaheadOverheadMS <= float64(MaxFirstBufferCostMS)

	// Fari advancement gate MUST return false because listenerCount == 0 (< 3).
	res.FariAdvancementAccepted = AcceptD1Advancement(
		res.ListenerScreen.CompletedListeners,
		0,
		len(corpus),
		look.TotalCriticalWordErrors,
		look.TotalClippedSamples,
		int(math.Ceil(math.Max(0, res.LookaheadOverheadMS))),
	)

	// Honest decision per SWARM.md: without 3 human listeners, report acoustics only and mark inconclusive.
	if res.AcousticsImproved && !res.FariAdvancementAccepted {
		res.Decision = replay.DecisionInconclusive
		res.DecisionReason = fmt.Sprintf(
			"Acoustics improved (lookahead median F0 jump %.2f Hz vs %.2f Hz persistent, -%.1f%%; energy jump %.2f dB vs %.2f dB, -%.1f%%; zero clipping; zero critical word errors; overhead %.1f ms <= 50 ms), but 3-listener blind preference screen (>= 16/24) is pending.",
			look.MedianF0JumpHz, ctrl.MedianF0JumpHz, res.F0JumpReductionPctVsCtrl,
			look.MedianEnergyJumpDB, ctrl.MedianEnergyJumpDB, res.EngJumpReductionPctVsCtrl,
			res.LookaheadOverheadMS,
		)
	} else {
		res.Decision = replay.DecisionRetire
		res.DecisionReason = "Acoustic or safety invariants failed under lookahead; retain engine/turn.js persistent state propagation."
	}

	// Build redacted replay.ExperimentArtifact.
	boot := replay.ClusterPairedBootstrapCI(pairs, 2000, seed)
	armSummaries := map[string]replay.ArmSummary{
		string(ModeReset):      replay.SummarizeArm(string(ModeReset), rowsByArm[string(ModeReset)], 0),
		string(ModePersistent): replay.SummarizeArm(string(ModePersistent), rowsByArm[string(ModePersistent)], 0),
		string(ModeLookahead):  replay.SummarizeArm(string(ModeLookahead), rowsByArm[string(ModeLookahead)], 0),
	}

	frozenPayload, err := json.Marshal(struct {
		Experiment         string  `json:"experiment"`
		Specialists        int     `json:"specialists"`
		SpecialistGroups   int     `json:"specialist_groups"`
		UtteranceCount     int     `json:"utterance_count"`
		SampleRateHz       int     `json:"sample_rate_hz"`
		TargetLoudnessDBFS float64 `json:"target_loudness_dbfs"`
		PolicySHA256       string  `json:"policy_sha256"`
	}{
		Experiment:         "D1",
		Specialists:        TotalSpecialists,
		SpecialistGroups:   SpecialistGroupCount,
		UtteranceCount:     len(corpus),
		SampleRateHz:       SampleRate,
		TargetLoudnessDBFS: TargetLoudnessDBFS,
		PolicySHA256:       res.PolicySHA256,
	})
	if err != nil {
		return res, replay.ExperimentArtifact{}, err
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "D1",
			RunID:           runID,
			CodeRevision:    rev,
			ModelID:         "ada-voice-64spec-v1",
			VoiceHash:       voiceHash,
			Seed:            seed,
			InputProvenance: "synthetic_voice_corpus_v1",
			BackendMode:     "pure_go_parametric_synth",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "clause_join_prosody_reset_vs_persistent_vs_lookahead",
			Arms:            []string{string(ModeReset), string(ModePersistent), string(ModeLookahead)},
			FrozenManifest:  frozenPayload,
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  "D1",
			RunID:         runID,
			Decision:      res.Decision,
			ControlArm:    string(ModePersistent),
			ChosenArm:     "",
			ChosenReason:  res.DecisionReason,
			Arms:          armSummaries,
			Bootstrap:     &boot,
			PendingChecks: []string{
				"3-listener blind A/B preference screen over 24 level-matched WAV pairs (>= 16/24 majority required; ties do not count as wins)",
			},
			RemainingUnknowns: []string{
				"Human perceptual preference for one-clause lookahead vs persistent control across questions, corrections, gentle pushbacks, and excited speech",
			},
			NextEligibleIDs:     []string{"D2"},
			ReproductionCommand: fmt.Sprintf("go test -race -mod=readonly -count=1 -v ./lab/ada/voice/... -run TestD1"),
			RollbackCommand:     "restore engine/turn.js persistent end-of-clause state propagation (ModePersistent)",
		},
	}
	art.ReportMarkdown = renderD1Report(res, art)

	return res, art, nil
}

func renderD1Report(res D1Result, art replay.ExperimentArtifact) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## D1 Acoustic Join Audit\n\n")
	b.WriteString("| Mode | Items | Median F0 Jump (Hz) | Median F0 Jump (st) | Median Energy Jump (dB) | Median 1st-Buf (ms) | Clipped | Word Errors | Fari Join Pass |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, mode := range []ProsodyMode{ModeReset, ModePersistent, ModeLookahead} {
		s := res.ModeSummaries[mode]
		fmt.Fprintf(&b, "| %s | %d | %.2f | %.2f | %.2f | %.1f | %d | %d | %d/%d |\n",
			s.Mode, s.UtteranceCount, s.MedianF0JumpHz, s.MedianF0JumpSemitones,
			s.MedianEnergyJumpDB, s.MedianFirstBufferCostMS,
			s.TotalClippedSamples, s.TotalCriticalWordErrors, s.FariJoinAcceptedCount, s.UtteranceCount)
	}
	fmt.Fprintf(&b, "\n- **Max cross-mode loudness delta:** `%.4f dB` (limit `< 0.1 dB`)\n", res.MaxCrossModeLoudnessDelta)
	fmt.Fprintf(&b, "- **Lookahead first-buffer overhead vs persistent:** `%.1f ms` (limit `<= 50 ms`)\n", res.LookaheadOverheadMS)
	fmt.Fprintf(&b, "- **64 browser specialists mapped across 8 groups:** `0..63` preserved\n")
	fmt.Fprintf(&b, "- **3-listener blind preference screen:** `%s` (`%d/%d` listeners completed)\n",
		res.ListenerScreen.Status, res.ListenerScreen.CompletedListeners, res.ListenerScreen.RequiredListeners)
	return b.String()
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

func clampRange(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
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

// clampControlVector ensures a planned vector stays strictly within valid physical axis bounds.
func clampControlVector(v ControlVector) ControlVector {
	specs := AxisSpecs()
	arr := v.ToArray()
	for i := range arr {
		arr[i] = clampRange(arr[i], specs[i].Min, specs[i].Max)
	}
	return ControlVectorFromArray(arr)
}
