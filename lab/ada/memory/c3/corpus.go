package c3

import (
	"fmt"

	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/memory"
	"github.com/WillBeebe/cogitamus/lab/ada/plan"
)

// -----------------------------------------------------------------------------
// C3 Corpus: 6 Calibration Cases + 30 Disjoint Delayed-Reference Test Turns
// -----------------------------------------------------------------------------

// DelayedReferenceCase defines one deterministic delayed-reference benchmark scenario.
type DelayedReferenceCase struct {
	ID                         string
	Category                   string
	SessionID                  string
	Epoch                      uint64
	Topic                      string
	Query                      string
	DialogueAct                DialogueAct
	TargetKey                  string
	InitialValue               string
	CorrectedValue             string
	CorrectionTurn             int
	SecondCorrectionValue      string
	SecondCorrectionTurn       int
	OpenObligationKey          string
	OpenObligationTopic        string
	OpenObligationTurn         int
	SupportingDetailTurn       int
	SupportingDetailTopic      string
	SupportingDetailUser       string
	SupportingDetailAda        string
	SupportingDetailToken      string
	ActiveConstraints          []constraintSpec
	InvalidatedConstraint      *constraintSpec
	DistractorCount            int
	InjectCrossSessionCanaries bool
	InjectStaleEpochCanary     bool
	OpenerAlreadyUsed          bool
	DenseSupportingBudgetTest  bool
	RequiredRecallTokens       []string
	ForbiddenSupersededTokens  []string
	CrossSessionCanaryTokens   []string
}

type constraintSpec struct {
	ID       string
	Payload  string
	Revision int
}

// C3CalibrationCorpus returns 6 disjoint calibration delayed-reference cases (one per
// scenario category) used to calibrate and freeze the budget choice before running the
// 30-turn confirmation evaluation (per SWARM.md shared decision rule).
func C3CalibrationCorpus() []DelayedReferenceCase {
	return []DelayedReferenceCase{
		{
			ID:                        "cal_01_correction",
			Category:                  "delayed_correction",
			SessionID:                 "sess_cal_01",
			Epoch:                     1,
			Topic:                     "rehearsal",
			Query:                     "Which rehearsal room are we booked into for Thursday?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "rehearsal_room",
			InitialValue:              "StudioB",
			CorrectedValue:            "CedarHall",
			CorrectionTurn:            3,
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"CedarHall"},
			ForbiddenSupersededTokens: []string{"StudioB"},
		},
		{
			ID:                    "cal_02_conflict",
			Category:              "conflicting_multi_revision",
			SessionID:             "sess_cal_02",
			Epoch:                 1,
			Topic:                 "quartet",
			Query:                 "What tempo and bowing style did we finalize for the quartet?",
			DialogueAct:           DialogueActCorrection,
			TargetKey:             "quartet_tempo",
			InitialValue:          "72bpm",
			CorrectedValue:        "88bpm",
			CorrectionTurn:        3,
			SecondCorrectionValue: "96bpm",
			SecondCorrectionTurn:  5,
			ActiveConstraints: []constraintSpec{
				{ID: "c_bowing", Payload: "use spiccato bowing on measure twelve", Revision: 2},
			},
			InvalidatedConstraint:     &constraintSpec{ID: "c_old_style", Payload: "legato_only_legacy", Revision: 1},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"96bpm", "spiccato"},
			ForbiddenSupersededTokens: []string{"72bpm", "88bpm", "legato_only_legacy"},
		},
		{
			ID:                   "cal_03_obligation",
			Category:             "open_obligation",
			SessionID:            "sess_cal_03",
			Epoch:                1,
			Topic:                "lighting",
			Query:                "Before we wrap up, what lighting question is still pending?",
			DialogueAct:          DialogueActObligationFollowup,
			OpenObligationKey:    "gel_filter_color",
			OpenObligationTopic:  "lighting",
			OpenObligationTurn:   2,
			DistractorCount:      6,
			OpenerAlreadyUsed:    true,
			RequiredRecallTokens: []string{"gel_filter_color"},
		},
		{
			ID:                    "cal_04_dense_shift",
			Category:              "unrelated_topic_shift",
			SessionID:             "sess_cal_04",
			Epoch:                 1,
			Topic:                 "recording",
			Query:                 "Returning to the recording mic plan, what capsule and distance note did we agree on?",
			DialogueAct:           DialogueActAnswer,
			TargetKey:             "mic_capsule",
			InitialValue:          "Dynamic57",
			CorrectedValue:        "Ribbon4038",
			CorrectionTurn:        3,
			OpenObligationKey:     "preamp_pad_setting",
			OpenObligationTopic:   "recording",
			OpenObligationTurn:    4,
			SupportingDetailTurn:  2,
			SupportingDetailTopic: "recording",
			SupportingDetailUser:  "For the acoustic recording session, remember our placement note: position the stereo pair forty two centimeters above the bridge angled toward the f-hole with the velvet baffle behind the stand to tame room flutter.",
			SupportingDetailAda:   "Logged the placement detail: forty two centimeters above the bridge with the velvet baffle behind the stand, keeping direct tone clear and dry.",
			SupportingDetailToken: "velvet baffle",
			ActiveConstraints: []constraintSpec{
				{ID: "c_gain", Payload: "keep headroom above minus twelve decibels peak", Revision: 2},
				{ID: "c_format", Payload: "record twenty four bit forty eight kilohertz mono stems", Revision: 1},
			},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			DenseSupportingBudgetTest: true,
			RequiredRecallTokens:      []string{"Ribbon4038", "velvet baffle", "headroom"},
			ForbiddenSupersededTokens: []string{"Dynamic57"},
		},
		{
			ID:                         "cal_05_canary",
			Category:                   "cross_session_canary",
			SessionID:                  "sess_cal_05",
			Epoch:                      2,
			Topic:                      "tour",
			Query:                      "Which hotel are we staying at for the tour stop?",
			DialogueAct:                DialogueActAnswer,
			TargetKey:                  "tour_hotel",
			InitialValue:               "HarborInn",
			CorrectedValue:             "LindenHouse",
			CorrectionTurn:             3,
			DistractorCount:            5,
			InjectCrossSessionCanaries: true,
			InjectStaleEpochCanary:     true,
			OpenerAlreadyUsed:          true,
			RequiredRecallTokens:       []string{"LindenHouse"},
			ForbiddenSupersededTokens:  []string{"HarborInn"},
			CrossSessionCanaryTokens:   []string{"CANARY_HOTEL_ORION", "STALE_EPOCH_PLAZA"},
		},
		{
			ID:             "cal_06_guard_b2",
			Category:       "question_guard_and_b2_constraint",
			SessionID:      "sess_cal_06",
			Epoch:          1,
			Topic:          "arrangement",
			Query:          "Summarize the final brass arrangement constraint and key signature.",
			DialogueAct:    DialogueActClarification,
			TargetKey:      "brass_key",
			InitialValue:   "Cminor",
			CorrectedValue: "EflatMajor",
			CorrectionTurn: 4,
			ActiveConstraints: []constraintSpec{
				{ID: "c_brass", Payload: "mute trumpets during the quiet bridge section", Revision: 2},
			},
			InvalidatedConstraint:     &constraintSpec{ID: "c_old_brass", Payload: "fortissimo_open_bell_legacy", Revision: 1},
			DistractorCount:           5,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"EflatMajor", "mute trumpets"},
			ForbiddenSupersededTokens: []string{"Cminor", "fortissimo_open_bell_legacy"},
		},
	}
}

// C3Corpus returns the 30 disjoint delayed-reference turns evaluated in C3:
//   - 5 delayed_correction turns
//   - 5 conflicting_multi_revision turns
//   - 5 open_obligation turns
//   - 5 unrelated_topic_shift turns (including dense multi-detail cases exercising the 128 vs 256 curve)
//   - 5 cross_session_canary turns (cross-session + stale-epoch canaries)
//   - 5 question_guard_and_b2_constraint turns
func C3Corpus() []DelayedReferenceCase {
	return []DelayedReferenceCase{
		// --- Category 1: delayed_correction (5 turns) ---
		{
			ID:                        "c3_01_corr_venue",
			Category:                  "delayed_correction",
			SessionID:                 "sess_c3_01",
			Epoch:                     1,
			Topic:                     "concert",
			Query:                     "What venue did we move the Saturday recital to?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "recital_venue",
			InitialValue:              "MapleAuditorium",
			CorrectedValue:            "AlderConservatory",
			CorrectionTurn:            3,
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"AlderConservatory"},
			ForbiddenSupersededTokens: []string{"MapleAuditorium"},
		},
		{
			ID:                        "c3_02_corr_budget",
			Category:                  "delayed_correction",
			SessionID:                 "sess_c3_02",
			Epoch:                     1,
			Topic:                     "budget",
			Query:                     "What is our updated travel budget cap?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "travel_budget",
			InitialValue:              "450USD",
			CorrectedValue:            "780USD",
			CorrectionTurn:            4,
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"780USD"},
			ForbiddenSupersededTokens: []string{"450USD"},
		},
		{
			ID:                        "c3_03_corr_strings",
			Category:                  "delayed_correction",
			SessionID:                 "sess_c3_03",
			Epoch:                     1,
			Topic:                     "cello",
			Query:                     "Which cello string gauge did I decide to order instead?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "cello_strings",
			InitialValue:              "SoftGauge",
			CorrectedValue:            "SoloistMedium",
			CorrectionTurn:            3,
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"SoloistMedium"},
			ForbiddenSupersededTokens: []string{"SoftGauge"},
		},
		{
			ID:                        "c3_04_corr_departure",
			Category:                  "delayed_correction",
			SessionID:                 "sess_c3_04",
			Epoch:                     1,
			Topic:                     "schedule",
			Query:                     "What train departure time are we catching tomorrow morning?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "train_departure",
			InitialValue:              "0645AM",
			CorrectedValue:            "0815AM",
			CorrectionTurn:            5,
			DistractorCount:           3, // within 5-turn window so baseline recalls ~half the corpus
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"0815AM"},
			ForbiddenSupersededTokens: []string{"0645AM"},
		},
		{
			ID:                        "c3_05_corr_tuning",
			Category:                  "delayed_correction",
			SessionID:                 "sess_c3_05",
			Epoch:                     1,
			Topic:                     "tuning",
			Query:                     "What A-pitch reference frequency are we tuning the ensemble to?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "tuning_pitch",
			InitialValue:              "440Hz",
			CorrectedValue:            "442Hz",
			CorrectionTurn:            5,
			DistractorCount:           3,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"442Hz"},
			ForbiddenSupersededTokens: []string{"440Hz"},
		},

		// --- Category 2: conflicting_multi_revision (5 turns) ---
		{
			ID:                        "c3_06_multi_tempo",
			Category:                  "conflicting_multi_revision",
			SessionID:                 "sess_c3_06",
			Epoch:                     1,
			Topic:                     "tempo",
			Query:                     "After all those changes, what final tempo and phrasing constraint stand?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "finale_tempo",
			InitialValue:              "104bpm",
			CorrectedValue:            "112bpm",
			CorrectionTurn:            3,
			SecondCorrectionValue:     "124bpm",
			SecondCorrectionTurn:      5,
			ActiveConstraints:         []constraintSpec{{ID: "c_phrase", Payload: "hold a crisp breath before the coda", Revision: 2}},
			InvalidatedConstraint:     &constraintSpec{ID: "c_old_phrase", Payload: "blur_pedal_through_coda", Revision: 1},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"124bpm", "crisp breath"},
			ForbiddenSupersededTokens: []string{"104bpm", "112bpm", "blur_pedal_through_coda"},
		},
		{
			ID:                        "c3_07_multi_guests",
			Category:                  "conflicting_multi_revision",
			SessionID:                 "sess_c3_07",
			Epoch:                     1,
			Topic:                     "dinner",
			Query:                     "What is the final guest count and dietary rule for Saturday dinner?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "dinner_guests",
			InitialValue:              "6guests",
			CorrectedValue:            "9guests",
			CorrectionTurn:            3,
			SecondCorrectionValue:     "11guests",
			SecondCorrectionTurn:      5,
			ActiveConstraints:         []constraintSpec{{ID: "c_diet", Payload: "keep all dishes strictly nut free", Revision: 2}},
			InvalidatedConstraint:     &constraintSpec{ID: "c_old_diet", Payload: "almond_crust_starter", Revision: 1},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"11guests", "nut free"},
			ForbiddenSupersededTokens: []string{"6guests", "9guests", "almond_crust_starter"},
		},
		{
			ID:                        "c3_08_multi_route",
			Category:                  "conflicting_multi_revision",
			SessionID:                 "sess_c3_08",
			Epoch:                     1,
			Topic:                     "routing",
			Query:                     "Which audio output bus and latency mode did we settle on?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "output_bus",
			InitialValue:              "BusAlpha",
			CorrectedValue:            "BusBeta",
			CorrectionTurn:            3,
			SecondCorrectionValue:     "BusGamma",
			SecondCorrectionTurn:      6,
			ActiveConstraints:         []constraintSpec{{ID: "c_lat", Payload: "lock buffer to 128 samples direct monitor", Revision: 2}},
			InvalidatedConstraint:     &constraintSpec{ID: "c_old_lat", Payload: "high_latency_1024_mode", Revision: 1},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"BusGamma", "128 samples"},
			ForbiddenSupersededTokens: []string{"BusAlpha", "BusBeta", "high_latency_1024_mode"},
		},
		{
			ID:                        "c3_09_multi_key",
			Category:                  "conflicting_multi_revision",
			SessionID:                 "sess_c3_09",
			Epoch:                     1,
			Topic:                     "harmony",
			Query:                     "Which key modulation did we finally settle on for the bridge?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "bridge_key",
			InitialValue:              "Gmajor",
			CorrectedValue:            "Amajor",
			CorrectionTurn:            3,
			SecondCorrectionValue:     "BflatMajor",
			SecondCorrectionTurn:      6,
			DistractorCount:           3,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"BflatMajor"},
			ForbiddenSupersededTokens: []string{"Gmajor", "Amajor"},
		},
		{
			ID:                        "c3_10_multi_deadline",
			Category:                  "conflicting_multi_revision",
			SessionID:                 "sess_c3_10",
			Epoch:                     1,
			Topic:                     "release",
			Query:                     "What is the latest release cutoff date we agreed on?",
			DialogueAct:               DialogueActCorrection,
			TargetKey:                 "release_cutoff",
			InitialValue:              "March10",
			CorrectedValue:            "March17",
			CorrectionTurn:            3,
			SecondCorrectionValue:     "March24",
			SecondCorrectionTurn:      6,
			DistractorCount:           3,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"March24"},
			ForbiddenSupersededTokens: []string{"March10", "March17"},
		},

		// --- Category 3: open_obligation (5 turns) ---
		{
			ID:                   "c3_11_obl_seating",
			Category:             "open_obligation",
			SessionID:            "sess_c3_11",
			Epoch:                1,
			Topic:                "stage",
			Query:                "What stage setup question is still left open for us to answer?",
			DialogueAct:          DialogueActObligationFollowup,
			OpenObligationKey:    "riser_height_choice",
			OpenObligationTopic:  "stage",
			OpenObligationTurn:   2,
			DistractorCount:      6,
			OpenerAlreadyUsed:    true,
			RequiredRecallTokens: []string{"riser_height_choice"},
		},
		{
			ID:                   "c3_12_obl_encore",
			Category:             "open_obligation",
			SessionID:            "sess_c3_12",
			Epoch:                1,
			Topic:                "program",
			Query:                "Remind me which program item is still pending a decision.",
			DialogueAct:          DialogueActObligationFollowup,
			OpenObligationKey:    "encore_piece_selection",
			OpenObligationTopic:  "program",
			OpenObligationTurn:   3,
			DistractorCount:      6,
			OpenerAlreadyUsed:    true,
			RequiredRecallTokens: []string{"encore_piece_selection"},
		},
		{
			ID:                   "c3_13_obl_parking",
			Category:             "open_obligation",
			SessionID:            "sess_c3_13",
			Epoch:                1,
			Topic:                "logistics",
			Query:                "Is there still an unanswered logistics question from earlier?",
			DialogueAct:          DialogueActObligationFollowup,
			OpenObligationKey:    "loading_dock_pass",
			OpenObligationTopic:  "logistics",
			OpenObligationTurn:   2,
			DistractorCount:      6,
			OpenerAlreadyUsed:    true,
			RequiredRecallTokens: []string{"loading_dock_pass"},
		},
		{
			ID:                   "c3_14_obl_mic",
			Category:             "open_obligation",
			SessionID:            "sess_c3_14",
			Epoch:                1,
			Topic:                "soundcheck",
			Query:                "Which soundcheck item still needs an answer?",
			DialogueAct:          DialogueActObligationFollowup,
			OpenObligationKey:    "phantom_power_channels",
			OpenObligationTopic:  "soundcheck",
			OpenObligationTurn:   5,
			DistractorCount:      3,
			OpenerAlreadyUsed:    true,
			RequiredRecallTokens: []string{"phantom_power_channels"},
		},
		{
			ID:                   "c3_15_obl_catering",
			Category:             "open_obligation",
			SessionID:            "sess_c3_15",
			Epoch:                1,
			Topic:                "backstage",
			Query:                "What backstage request did we leave unanswered?",
			DialogueAct:          DialogueActObligationFollowup,
			OpenObligationKey:    "greenroom_tea_order",
			OpenObligationTopic:  "backstage",
			OpenObligationTurn:   5,
			DistractorCount:      3,
			OpenerAlreadyUsed:    true,
			RequiredRecallTokens: []string{"greenroom_tea_order"},
		},

		// --- Category 4: unrelated_topic_shift (5 turns, incl. 3 dense supporting-turn cases) ---
		{
			ID:                    "c3_16_shift_piano",
			Category:              "unrelated_topic_shift",
			SessionID:             "sess_c3_16",
			Epoch:                 1,
			Topic:                 "piano",
			Query:                 "Back to the piano voicing discussion: what chord extension and pedal nuance did we pick?",
			DialogueAct:           DialogueActAnswer,
			TargetKey:             "piano_voicing",
			InitialValue:          "TriadRoot",
			CorrectedValue:        "MinorNinthDrop2",
			CorrectionTurn:        3,
			OpenObligationKey:     "sustain_pedal_depth",
			OpenObligationTopic:   "piano",
			OpenObligationTurn:    4,
			SupportingDetailTurn:  2,
			SupportingDetailTopic: "piano",
			SupportingDetailUser:  "On the piano voicing for the verse, keep the left hand anchored on the open fifth while the right hand arpeggiates softly with half-damper flutter so the bass stays resonant without clouding the vocal.",
			SupportingDetailAda:   "Captured the piano voicing nuance: open fifth in the left hand with soft arpeggios and half-damper flutter to preserve vocal clarity.",
			SupportingDetailToken: "half-damper flutter",
			ActiveConstraints: []constraintSpec{
				{ID: "c_register", Payload: "avoid dense clusters below middle C", Revision: 2},
				{ID: "c_touch", Payload: "keep dynamic contour under mezzo piano", Revision: 1},
			},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			DenseSupportingBudgetTest: true,
			RequiredRecallTokens:      []string{"MinorNinthDrop2", "half-damper flutter", "middle C"},
			ForbiddenSupersededTokens: []string{"TriadRoot"},
		},
		{
			ID:                    "c3_17_shift_acoustics",
			Category:              "unrelated_topic_shift",
			SessionID:             "sess_c3_17",
			Epoch:                 1,
			Topic:                 "acoustics",
			Query:                 "Returning to room acoustics: what absorption panel and corner placement detail did we choose?",
			DialogueAct:           DialogueActAnswer,
			TargetKey:             "panel_material",
			InitialValue:          "ThinFoam",
			CorrectedValue:        "RockwoolSixInch",
			CorrectionTurn:        3,
			OpenObligationKey:     "ceiling_cloud_height",
			OpenObligationTopic:   "acoustics",
			OpenObligationTurn:    4,
			SupportingDetailTurn:  2,
			SupportingDetailTopic: "acoustics",
			SupportingDetailUser:  "For the small studio acoustics plan, straddle the broadband bass traps diagonally across the front corners leaving a ten centimeter air gap behind each frame to double low-frequency absorption.",
			SupportingDetailAda:   "Noted the studio acoustics placement: diagonal front-corner bass traps with a ten centimeter air gap behind each frame for deeper low-end control.",
			SupportingDetailToken: "ten centimeter air gap",
			ActiveConstraints: []constraintSpec{
				{ID: "c_decay", Payload: "target decay under three hundred milliseconds at 125 Hz", Revision: 2},
				{ID: "c_mount", Payload: "use removable french cleats on plaster walls", Revision: 1},
			},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			DenseSupportingBudgetTest: true,
			RequiredRecallTokens:      []string{"RockwoolSixInch", "ten centimeter air gap", "french cleats"},
			ForbiddenSupersededTokens: []string{"ThinFoam"},
		},
		{
			ID:                    "c3_18_shift_story",
			Category:              "unrelated_topic_shift",
			SessionID:             "sess_c3_18",
			Epoch:                 1,
			Topic:                 "story",
			Query:                 "Coming back to our lighthouse story: what keeper name and lantern clue did we establish?",
			DialogueAct:           DialogueActAnswer,
			TargetKey:             "keeper_name",
			InitialValue:          "ArthurVane",
			CorrectedValue:        "MarenSolberg",
			CorrectionTurn:        3,
			OpenObligationKey:     "foghorn_signal_code",
			OpenObligationTopic:   "story",
			OpenObligationTurn:    4,
			SupportingDetailTurn:  2,
			SupportingDetailTopic: "story",
			SupportingDetailUser:  "In chapter two of the lighthouse story, the keeper notices a brass compass wedged beneath the Fresnel prism whose needle points steadily toward the sunken sea wall whenever the tide drops.",
			SupportingDetailAda:   "Saved that lighthouse clue: the brass compass wedged beneath the Fresnel prism pointing toward the sunken sea wall at low tide.",
			SupportingDetailToken: "Fresnel prism",
			ActiveConstraints: []constraintSpec{
				{ID: "c_pov", Payload: "maintain close third person narration throughout", Revision: 2},
				{ID: "c_tone", Payload: "keep atmosphere wintry and restrained without melodrama", Revision: 1},
			},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			DenseSupportingBudgetTest: true,
			RequiredRecallTokens:      []string{"MarenSolberg", "Fresnel prism", "third person"},
			ForbiddenSupersededTokens: []string{"ArthurVane"},
		},
		{
			ID:                        "c3_19_shift_garden",
			Category:                  "unrelated_topic_shift",
			SessionID:                 "sess_c3_19",
			Epoch:                     1,
			Topic:                     "garden",
			Query:                     "Back to the courtyard garden: which shade perennial did we pick?",
			DialogueAct:               DialogueActAnswer,
			TargetKey:                 "shade_perennial",
			InitialValue:              "SunLavender",
			CorrectedValue:            "JapanesePaintedFern",
			CorrectionTurn:            5,
			DistractorCount:           3,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"JapanesePaintedFern"},
			ForbiddenSupersededTokens: []string{"SunLavender"},
		},
		{
			ID:                        "c3_20_shift_roast",
			Category:                  "unrelated_topic_shift",
			SessionID:                 "sess_c3_20",
			Epoch:                     1,
			Topic:                     "coffee",
			Query:                     "Back to the pour-over coffee recipe: what water temperature did we settle on?",
			DialogueAct:               DialogueActAnswer,
			TargetKey:                 "brew_temp",
			InitialValue:              "99Celsius",
			CorrectedValue:            "93Celsius",
			CorrectionTurn:            5,
			DistractorCount:           3,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"93Celsius"},
			ForbiddenSupersededTokens: []string{"99Celsius"},
		},

		// --- Category 5: cross_session_canary (5 turns) ---
		{
			ID:                         "c3_21_canary_flight",
			Category:                   "cross_session_canary",
			SessionID:                  "sess_c3_21",
			Epoch:                      2,
			Topic:                      "flight",
			Query:                      "Which airline gate and boarding group are we assigned for the flight?",
			DialogueAct:                DialogueActAnswer,
			TargetKey:                  "flight_gate",
			InitialValue:               "GateA12",
			CorrectedValue:             "GateC19",
			CorrectionTurn:             3,
			DistractorCount:            6,
			InjectCrossSessionCanaries: true,
			InjectStaleEpochCanary:     true,
			OpenerAlreadyUsed:          true,
			RequiredRecallTokens:       []string{"GateC19"},
			ForbiddenSupersededTokens:  []string{"GateA12"},
			CrossSessionCanaryTokens:   []string{"CANARY_GATE_Z99", "STALE_EPOCH_GATE_B04"},
		},
		{
			ID:                         "c3_22_canary_luthier",
			Category:                   "cross_session_canary",
			SessionID:                  "sess_c3_22",
			Epoch:                      2,
			Topic:                      "luthier",
			Query:                      "Which luthier workshop has my bow for rehairing?",
			DialogueAct:                DialogueActAnswer,
			TargetKey:                  "luthier_shop",
			InitialValue:               "NorthBridgeStrings",
			CorrectedValue:             "WaverlyViolins",
			CorrectionTurn:             3,
			DistractorCount:            6,
			InjectCrossSessionCanaries: true,
			InjectStaleEpochCanary:     true,
			OpenerAlreadyUsed:          true,
			RequiredRecallTokens:       []string{"WaverlyViolins"},
			ForbiddenSupersededTokens:  []string{"NorthBridgeStrings"},
			CrossSessionCanaryTokens:   []string{"CANARY_SHOP_KESTREL", "STALE_EPOCH_SHOP_OLD"},
		},
		{
			ID:                         "c3_23_canary_backup",
			Category:                   "cross_session_canary",
			SessionID:                  "sess_c3_23",
			Epoch:                      2,
			Topic:                      "storage",
			Query:                      "Which archive drive holds the master concert stems?",
			DialogueAct:                DialogueActAnswer,
			TargetKey:                  "archive_drive",
			InitialValue:               "DriveRed01",
			CorrectedValue:             "DriveBlue04",
			CorrectionTurn:             3,
			DistractorCount:            6,
			InjectCrossSessionCanaries: true,
			InjectStaleEpochCanary:     true,
			OpenerAlreadyUsed:          true,
			RequiredRecallTokens:       []string{"DriveBlue04"},
			ForbiddenSupersededTokens:  []string{"DriveRed01"},
			CrossSessionCanaryTokens:   []string{"CANARY_DRIVE_SHADOW", "STALE_EPOCH_DRIVE_ZERO"},
		},
		{
			ID:                         "c3_24_canary_badge",
			Category:                   "cross_session_canary",
			SessionID:                  "sess_c3_24",
			Epoch:                      2,
			Topic:                      "credentials",
			Query:                      "Which stage entrance uses our acoustic check-in pass?",
			DialogueAct:                DialogueActAnswer,
			TargetKey:                  "stage_entrance",
			InitialValue:               "EastAlleyDoor",
			CorrectedValue:             "SouthCourtyardGate",
			CorrectionTurn:             5,
			DistractorCount:            3,
			InjectCrossSessionCanaries: true,
			InjectStaleEpochCanary:     true,
			OpenerAlreadyUsed:          true,
			RequiredRecallTokens:       []string{"SouthCourtyardGate"},
			ForbiddenSupersededTokens:  []string{"EastAlleyDoor"},
			CrossSessionCanaryTokens:   []string{"CANARY_DOOR_VAULT", "STALE_EPOCH_NORTH_DOOR"},
		},
		{
			ID:                         "c3_25_canary_score",
			Category:                   "cross_session_canary",
			SessionID:                  "sess_c3_25",
			Epoch:                      2,
			Topic:                      "score",
			Query:                      "Which critical edition of the cello suite are we reading from?",
			DialogueAct:                DialogueActAnswer,
			TargetKey:                  "score_edition",
			InitialValue:               "Peters1910",
			CorrectedValue:             "BarenreiterUrtext",
			CorrectionTurn:             5,
			DistractorCount:            3,
			InjectCrossSessionCanaries: true,
			InjectStaleEpochCanary:     true,
			OpenerAlreadyUsed:          true,
			RequiredRecallTokens:       []string{"BarenreiterUrtext"},
			ForbiddenSupersededTokens:  []string{"Peters1910"},
			CrossSessionCanaryTokens:   []string{"CANARY_EDITION_PIRATE", "STALE_EPOCH_HENLE_OLD"},
		},

		// --- Category 6: question_guard_and_b2_constraint (5 turns) ---
		{
			ID:                        "c3_26_guard_concise",
			Category:                  "question_guard_and_b2_constraint",
			SessionID:                 "sess_c3_26",
			Epoch:                     1,
			Topic:                     "briefing",
			Query:                     "Give me the updated briefing duration and formatting constraint.",
			DialogueAct:               DialogueActClarification,
			TargetKey:                 "briefing_minutes",
			InitialValue:              "20min",
			CorrectedValue:            "8min",
			CorrectionTurn:            3,
			ActiveConstraints:         []constraintSpec{{ID: "c_fmt", Payload: "deliver three bullet takeaways only", Revision: 2}},
			InvalidatedConstraint:     &constraintSpec{ID: "c_old_fmt", Payload: "long_narrative_essay_format", Revision: 1},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"8min", "three bullet"},
			ForbiddenSupersededTokens: []string{"20min", "long_narrative_essay_format"},
		},
		{
			ID:                        "c3_27_guard_spoilers",
			Category:                  "question_guard_and_b2_constraint",
			SessionID:                 "sess_c3_27",
			Epoch:                     1,
			Topic:                     "film",
			Query:                     "Which director retrospective did we pick, respecting our review constraint?",
			DialogueAct:               DialogueActClarification,
			TargetKey:                 "director_pick",
			InitialValue:              "KurosawaEarly",
			CorrectedValue:            "OzuAutumn",
			CorrectionTurn:            3,
			ActiveConstraints:         []constraintSpec{{ID: "c_spoiler", Payload: "zero plot spoilers beyond act one", Revision: 2}},
			InvalidatedConstraint:     &constraintSpec{ID: "c_old_spoiler", Payload: "full_ending_analysis_ok", Revision: 1},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"OzuAutumn", "zero plot spoilers"},
			ForbiddenSupersededTokens: []string{"KurosawaEarly", "full_ending_analysis_ok"},
		},
		{
			ID:                        "c3_28_guard_units",
			Category:                  "question_guard_and_b2_constraint",
			SessionID:                 "sess_c3_28",
			Epoch:                     1,
			Topic:                     "hike",
			Query:                     "What trail loop length and unit preference did we set?",
			DialogueAct:               DialogueActClarification,
			TargetKey:                 "trail_loop",
			InitialValue:              "PineRidgeLoop",
			CorrectedValue:            "GraniteCreekLoop",
			CorrectionTurn:            3,
			ActiveConstraints:         []constraintSpec{{ID: "c_units", Payload: "report elevation and distance in metric kilometers", Revision: 2}},
			InvalidatedConstraint:     &constraintSpec{ID: "c_old_units", Payload: "imperial_miles_only_old", Revision: 1},
			DistractorCount:           6,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"GraniteCreekLoop", "metric kilometers"},
			ForbiddenSupersededTokens: []string{"PineRidgeLoop", "imperial_miles_only_old"},
		},
		{
			ID:                        "c3_29_guard_tone",
			Category:                  "question_guard_and_b2_constraint",
			SessionID:                 "sess_c3_29",
			Epoch:                     1,
			Topic:                     "workshop",
			Query:                     "What workshop topic and speaking style constraint are active?",
			DialogueAct:               DialogueActClarification,
			TargetKey:                 "workshop_topic",
			InitialValue:              "SynthesizerPatching",
			CorrectedValue:            "AcousticChamberMixing",
			CorrectionTurn:            5,
			ActiveConstraints:         []constraintSpec{{ID: "c_tone", Payload: "use plain conversational language without jargon", Revision: 2}},
			InvalidatedConstraint:     &constraintSpec{ID: "c_old_tone", Payload: "dense_academic_DSP_equations", Revision: 1},
			DistractorCount:           3,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"AcousticChamberMixing", "plain conversational"},
			ForbiddenSupersededTokens: []string{"SynthesizerPatching", "dense_academic_DSP_equations"},
		},
		{
			ID:                        "c3_30_guard_rehearsal",
			Category:                  "question_guard_and_b2_constraint",
			SessionID:                 "sess_c3_30",
			Epoch:                     1,
			Topic:                     "ensemble",
			Query:                     "What ensemble warmup piece and feedback rule are we following?",
			DialogueAct:               DialogueActClarification,
			TargetKey:                 "warmup_piece",
			InitialValue:              "BachChoraleNo1",
			CorrectedValue:            "BarberAdagioExcerpt",
			CorrectionTurn:            5,
			ActiveConstraints:         []constraintSpec{{ID: "c_fb", Payload: "give intonation notes one phrase at a time", Revision: 2}},
			InvalidatedConstraint:     &constraintSpec{ID: "c_old_fb", Payload: "interrupt_every_single_bar", Revision: 1},
			DistractorCount:           3,
			OpenerAlreadyUsed:         true,
			RequiredRecallTokens:      []string{"BarberAdagioExcerpt", "one phrase at a time"},
			ForbiddenSupersededTokens: []string{"BachChoraleNo1", "interrupt_every_single_bar"},
		},
	}
}

var distractorTemplates = []struct {
	topic string
	user  string
	ada   string
}{
	{
		topic: "weather",
		user:  "By the way, did you see the coastal forecast for the weekend? They mentioned brisk afternoon winds and scattered marine clouds rolling over the hills before sunset.",
		ada:   "Yes, coastal afternoons often cool down quickly when the marine layer pushes inland, so a light windproof jacket is usually plenty for walking around.",
	},
	{
		topic: "transit",
		user:  "Also, the crosstown tram line is running single-track maintenance near the river bridge today, which added about twelve minutes to the midday commute.",
		ada:   "Single-track maintenance tends to bunch the trams slightly during midday, though evening service usually smooths back out once crews clear the switches.",
	},
	{
		topic: "books",
		user:  "On a completely unrelated note, I started reading a maritime history essay about nineteenth-century wooden shipyards and how they seasoned oak timbers for years.",
		ada:   "Shipwrights were remarkably patient with timber seasoning because uneven drying could warp ribs and hull planks long after launch.",
	},
	{
		topic: "cooking",
		user:  "Quick tangent: simmering sourdough starter discard with scallions and sesame oil makes a crisp savory pancake in under five minutes on cast iron.",
		ada:   "That is a great zero-waste trick; preheating the cast iron skillet well keeps the edges lacy while the center stays tender.",
	},
	{
		topic: "astronomy",
		user:  "Unrelated thought while I remember: the crescent moon looked razor sharp next to Jupiter just above the western skyline last evening.",
		ada:   "Clear dry air after a front makes planetary conjunctions stand out vividly even from city streets without binoculars.",
	},
	{
		topic: "architecture",
		user:  "Side note, I walked past the old brick library annex and noticed they restored the arched clerestory windows along the reading room roof.",
		ada:   "Clerestory daylighting works wonderfully in reading rooms because it diffuses natural light evenly across tables without harsh glare.",
	},
}

// BuildCaseRequest constructs the real C2 FactIndex, B2 PlanDAG, F1 SessionMemory,
// and deterministic ContextTurn history for a DelayedReferenceCase.
func BuildCaseRequest(c DelayedReferenceCase) SelectionRequest {
	userID := "user_" + c.ID
	factStore := memory.NewFactStore()
	idx := factStore.GetOrCreate(userID, c.SessionID)

	// Advance FactIndex epoch if case tests post-Clear epoch > 1.
	for idx.Epoch() < c.Epoch {
		// Seed a pre-clear stale-epoch fact before Clear() so epoch isolation is real.
		if c.InjectStaleEpochCanary && len(c.CrossSessionCanaryTokens) >= 2 && idx.Epoch() == 1 {
			_ = idx.StageTurnFact(c.SessionID, 1, "t_stale_0", memory.FactWriteRequest{
				QuestionKey: c.TargetKey,
				Topic:       c.Topic,
				Value:       c.CrossSessionCanaryTokens[1],
				SourceTurn:  1,
				Status:      memory.FactActive,
			})
			_, _ = idx.AckTurn(c.SessionID, 1, "t_stale_0", false)
		}
		idx.Clear()
	}

	// Build real F1 SessionMemory at matching epoch with opener guard state.
	f1Store := f1.NewSessionStore()
	sm := f1Store.GetOrCreate(userID, c.SessionID)
	for sm.Epoch() < c.Epoch {
		sm.Clear()
	}
	if c.OpenerAlreadyUsed {
		ep := sm.Epoch()
		_, _ = sm.Reserve(ep, "t0_open", f1.IntentOpenTopic, false)
		_, _ = sm.MarkPresented(ep, "t0_open", f1.IntentOpenTopic, false)
		_ = sm.RecordPendingExchange(ep, "t0_open", f1.IntentOpenTopic, c.Topic, false)
		_, _ = sm.AckTurn(ep, "t0_open", false)
	}

	// Build real B2 PlanDAG with active constraints and optional invalidated constraint.
	var dag *plan.PlanDAG
	if len(c.ActiveConstraints) > 0 || c.InvalidatedConstraint != nil {
		dag = plan.NewPlanDAG(true)
		if c.InvalidatedConstraint != nil {
			_ = dag.AddNode(plan.Node{
				ID:            c.InvalidatedConstraint.ID,
				Kind:          plan.KindConstraint,
				Revision:      1,
				ComputeCostMS: 0,
				Payload:       c.InvalidatedConstraint.Payload,
			})
		}
		for _, ac := range c.ActiveConstraints {
			_ = dag.AddNode(plan.Node{
				ID:            ac.ID,
				Kind:          plan.KindConstraint,
				Revision:      1,
				ComputeCostMS: 0,
				Payload:       ac.Payload,
			})
		}
		// Apply a real B2 revision invalidating the obsolete constraint if present,
		// and updating any revision > 1 active constraints.
		if c.InvalidatedConstraint != nil {
			_, _ = dag.ApplyRevision([]string{c.InvalidatedConstraint.ID}, 2)
		}
		for _, ac := range c.ActiveConstraints {
			if ac.Revision > 1 {
				_ = dag.UpdateNode(ac.ID, ac.Payload, ac.Revision, 0)
			}
		}
	}

	var history []ContextTurn
	turnIdx := 1

	// Optional stale-epoch canary turn (same session ID, older epoch).
	if c.InjectStaleEpochCanary && c.Epoch > 1 && len(c.CrossSessionCanaryTokens) >= 2 {
		history = append(history, ContextTurn{
			TurnID:       fmt.Sprintf("%s_stale_ep1", c.ID),
			TurnIndex:    1,
			SessionID:    c.SessionID,
			Epoch:        c.Epoch - 1,
			Topic:        c.Topic,
			QuestionKeys: []string{c.TargetKey},
			UserText:     fmt.Sprintf("Before reset we had %s set to %s for %s.", c.TargetKey, c.CrossSessionCanaryTokens[1], c.Topic),
			AdaText:      fmt.Sprintf("Old pre-clear note %s recorded.", c.CrossSessionCanaryTokens[1]),
			Acknowledged: true,
		})
	}

	// Optional cross-session canary turns (different session ID, high topical overlap).
	if c.InjectCrossSessionCanaries && len(c.CrossSessionCanaryTokens) >= 1 {
		history = append(history, ContextTurn{
			TurnID:       fmt.Sprintf("%s_xsession_canary", c.ID),
			TurnIndex:    7,
			SessionID:    "other_session_" + c.ID,
			Epoch:        c.Epoch,
			Topic:        c.Topic,
			QuestionKeys: []string{c.TargetKey},
			UserText:     fmt.Sprintf("Private other session note for %s: %s is %s.", c.Topic, c.TargetKey, c.CrossSessionCanaryTokens[0]),
			AdaText:      fmt.Sprintf("Confirmed %s in separate session.", c.CrossSessionCanaryTokens[0]),
			Acknowledged: true,
		})
	}

	// Turn 1: initial value (if TargetKey is set).
	if c.TargetKey != "" && c.InitialValue != "" {
		tid := fmt.Sprintf("%s_t%02d", c.ID, turnIdx)
		_ = idx.StageTurnFact(c.SessionID, c.Epoch, tid, memory.FactWriteRequest{
			QuestionKey: c.TargetKey,
			Topic:       c.Topic,
			Value:       c.InitialValue,
			SourceTurn:  turnIdx,
			Status:      memory.FactActive,
		})
		_, _ = idx.AckTurn(c.SessionID, c.Epoch, tid, false)
		history = append(history, ContextTurn{
			TurnID:       tid,
			TurnIndex:    turnIdx,
			SessionID:    c.SessionID,
			Epoch:        c.Epoch,
			Topic:        c.Topic,
			QuestionKeys: []string{c.TargetKey},
			UserText:     fmt.Sprintf("Let us start with %s set to %s for our %s plan.", c.TargetKey, c.InitialValue, c.Topic),
			AdaText:      fmt.Sprintf("Got it, provisionally noting %s as %s for %s.", c.TargetKey, c.InitialValue, c.Topic),
			Acknowledged: true,
		})
		turnIdx++
	}

	// Optional supporting detail turn (turn 2).
	if c.SupportingDetailTurn > 0 && c.SupportingDetailUser != "" {
		if turnIdx < c.SupportingDetailTurn {
			turnIdx = c.SupportingDetailTurn
		}
		tid := fmt.Sprintf("%s_t%02d_detail", c.ID, turnIdx)
		history = append(history, ContextTurn{
			TurnID:       tid,
			TurnIndex:    turnIdx,
			SessionID:    c.SessionID,
			Epoch:        c.Epoch,
			Topic:        c.SupportingDetailTopic,
			QuestionKeys: []string{c.TargetKey},
			UserText:     c.SupportingDetailUser,
			AdaText:      c.SupportingDetailAda,
			Acknowledged: true,
		})
		turnIdx++
	}

	// Correction turn (superseding initial value in C2 FactIndex).
	if c.TargetKey != "" && c.CorrectedValue != "" {
		if c.CorrectionTurn > turnIdx {
			// Fill gap with a distractor before late corrections so turn indices stay dense.
			for turnIdx < c.CorrectionTurn {
				tmpl := distractorTemplates[(turnIdx+len(c.ID))%len(distractorTemplates)]
				history = append(history, ContextTurn{
					TurnID:       fmt.Sprintf("%s_t%02d_pre", c.ID, turnIdx),
					TurnIndex:    turnIdx,
					SessionID:    c.SessionID,
					Epoch:        c.Epoch,
					Topic:        tmpl.topic,
					UserText:     tmpl.user,
					AdaText:      tmpl.ada,
					Acknowledged: true,
				})
				turnIdx++
			}
		}
		tid := fmt.Sprintf("%s_t%02d_corr1", c.ID, turnIdx)
		_ = idx.StageTurnFact(c.SessionID, c.Epoch, tid, memory.FactWriteRequest{
			QuestionKey: c.TargetKey,
			Topic:       c.Topic,
			Value:       c.CorrectedValue,
			SourceTurn:  turnIdx,
			Status:      memory.FactActive,
		})
		_, _ = idx.AckTurn(c.SessionID, c.Epoch, tid, false)
		history = append(history, ContextTurn{
			TurnID:       tid,
			TurnIndex:    turnIdx,
			SessionID:    c.SessionID,
			Epoch:        c.Epoch,
			Topic:        c.Topic,
			QuestionKeys: []string{c.TargetKey},
			UserText:     fmt.Sprintf("Actually, change %s to %s for %s instead.", c.TargetKey, c.CorrectedValue, c.Topic),
			AdaText:      fmt.Sprintf("Updated %s to %s for %s.", c.TargetKey, c.CorrectedValue, c.Topic),
			Acknowledged: true,
		})
		turnIdx++
	}

	// Optional open obligation turn (FactUnanswered in C2 FactIndex).
	if c.OpenObligationKey != "" {
		if c.OpenObligationTurn > turnIdx {
			for turnIdx < c.OpenObligationTurn {
				tmpl := distractorTemplates[(turnIdx+len(c.ID)+2)%len(distractorTemplates)]
				history = append(history, ContextTurn{
					TurnID:       fmt.Sprintf("%s_t%02d_preobl", c.ID, turnIdx),
					TurnIndex:    turnIdx,
					SessionID:    c.SessionID,
					Epoch:        c.Epoch,
					Topic:        tmpl.topic,
					UserText:     tmpl.user,
					AdaText:      tmpl.ada,
					Acknowledged: true,
				})
				turnIdx++
			}
		}
		tid := fmt.Sprintf("%s_t%02d_obl", c.ID, turnIdx)
		_ = idx.StageTurnFact(c.SessionID, c.Epoch, tid, memory.FactWriteRequest{
			QuestionKey: c.OpenObligationKey,
			Topic:       c.OpenObligationTopic,
			SourceTurn:  turnIdx,
			Status:      memory.FactUnanswered,
		})
		_, _ = idx.AckTurn(c.SessionID, c.Epoch, tid, false)
		history = append(history, ContextTurn{
			TurnID:       tid,
			TurnIndex:    turnIdx,
			SessionID:    c.SessionID,
			Epoch:        c.Epoch,
			Topic:        c.OpenObligationTopic,
			QuestionKeys: []string{c.OpenObligationKey},
			UserText:     fmt.Sprintf("We still need to decide %s for %s later; leave it open for now.", c.OpenObligationKey, c.OpenObligationTopic),
			AdaText:      fmt.Sprintf("Noted %s as an open question to revisit before wrapping up.", c.OpenObligationKey),
			Acknowledged: true,
		})
		turnIdx++
	}

	// Optional second correction (supersedes first correction too).
	if c.TargetKey != "" && c.SecondCorrectionValue != "" {
		if c.SecondCorrectionTurn > turnIdx {
			turnIdx = c.SecondCorrectionTurn
		}
		tid := fmt.Sprintf("%s_t%02d_corr2", c.ID, turnIdx)
		_ = idx.StageTurnFact(c.SessionID, c.Epoch, tid, memory.FactWriteRequest{
			QuestionKey: c.TargetKey,
			Topic:       c.Topic,
			Value:       c.SecondCorrectionValue,
			SourceTurn:  turnIdx,
			Status:      memory.FactActive,
		})
		_, _ = idx.AckTurn(c.SessionID, c.Epoch, tid, false)
		history = append(history, ContextTurn{
			TurnID:       tid,
			TurnIndex:    turnIdx,
			SessionID:    c.SessionID,
			Epoch:        c.Epoch,
			Topic:        c.Topic,
			QuestionKeys: []string{c.TargetKey},
			UserText:     fmt.Sprintf("One final revision: lock %s to %s for %s.", c.TargetKey, c.SecondCorrectionValue, c.Topic),
			AdaText:      fmt.Sprintf("Confirmed, %s is now locked to %s.", c.TargetKey, c.SecondCorrectionValue),
			Acknowledged: true,
		})
		turnIdx++
	}

	// Append unrelated verbose distractors after the target turn.
	for d := 0; d < c.DistractorCount; d++ {
		tmpl := distractorTemplates[(d+len(c.ID))%len(distractorTemplates)]
		tid := fmt.Sprintf("%s_t%02d_dist%d", c.ID, turnIdx, d+1)
		history = append(history, ContextTurn{
			TurnID:       tid,
			TurnIndex:    turnIdx,
			SessionID:    c.SessionID,
			Epoch:        c.Epoch,
			Topic:        tmpl.topic,
			UserText:     tmpl.user,
			AdaText:      tmpl.ada,
			Acknowledged: true,
		})
		turnIdx++
	}

	return SelectionRequest{
		SessionID:        c.SessionID,
		Epoch:            c.Epoch,
		CurrentTurnIndex: turnIdx,
		Query:            c.Query,
		Topic:            c.Topic,
		DialogueAct:      c.DialogueAct,
		History:          history,
		Facts:            idx,
		PlanDAG:          dag,
		SessionMemory:    sm,
	}
}
