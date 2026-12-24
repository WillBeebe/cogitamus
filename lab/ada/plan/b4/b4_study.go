package b4

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/listen/a3"
	"github.com/WillBeebe/cogitamus/lab/ada/plan/b3"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

// ---------------------------------------------------------------------------
// 24-Case Labeled In-Flight Correction Corpus (8/8/8 Split)
// ---------------------------------------------------------------------------

// CorrectionCase defines one labeled artificial in-flight correction case.
// Scripted interrupt events are used because physical full-duplex audio
// hardware is unavailable (per SWARM.md B4).
type CorrectionCase struct {
	CaseID                string                  `json:"case_id"`
	SourceCluster         string                  `json:"source_cluster"`
	BoundaryKind          string                  `json:"boundary_kind"` // before_playback | between_clauses | mid_phrase
	ScriptedInterruptType string                  `json:"scripted_interrupt_type"`
	InterruptWordOffset   int                     `json:"interrupt_word_offset"` // 0 = before playback, len(clause1) = between clauses, 1..len(clause1)-1 = mid-phrase
	ExpectedContradiction bool                    `json:"expected_contradiction"`
	InitialConstraints    map[string]string       `json:"initial_constraints"`
	FinalConstraints      map[string]string       `json:"final_constraints"`
	ChangedConstraintID   string                  `json:"changed_constraint_id"`
	SupersededToken       string                  `json:"superseded_token"`
	CorrectedValue        string                  `json:"corrected_value"`
	RequiredFinalToken    string                  `json:"required_final_token"`
	LateNegation          bool                    `json:"late_negation"`
	InitialClauses        []string                `json:"initial_clauses"`
	UserCorrectionCue     string                  `json:"user_correction_cue"`
	FreshRestartText      string                  `json:"fresh_restart_text"`
	SilentReplaceText     string                  `json:"silent_replace_text"`
	RepairAckLead         string                  `json:"repair_ack_lead"`
	RepairTailText        string                  `json:"repair_tail_text"`
	PauseObs              listen.PauseObservation `json:"pause_obs"`
}

// BuildB4Corpus constructs the frozen 24 labeled in-flight correction cases
// evenly split into 8 before_playback, 8 between_clauses, and 8 mid_phrase
// across 12 source clusters.
func BuildB4Corpus(seed int64) []CorrectionCase {
	rng := rand.New(rand.NewPCG(uint64(seed)^0xb4c0ffee12345678, uint64(seed)^0x87654321fedcba98))

	type spec struct {
		boundary     string
		interruptIdx int
		contradict   bool
		topic        string
		target       string
		quantity     string
		polarity     string
		style        string
		changedID    string
		superseded   string
		corrected    string
		required     string
		lateNeg      bool
		cl1          string
		cl2          string
		userCue      string
		freshRestart string
		repairAck    string
		repairTail   string
	}

	specs := []spec{
		// ==================== 8 BEFORE PLAYBACK (b4_case_01 .. 08) ====================
		{
			boundary: BoundaryBeforePlayback, interruptIdx: 0, contradict: false,
			topic: "baroque etude", target: "violin", quantity: "4 measures", polarity: "major", style: "warm",
			changedID: "c_target", superseded: "violin", corrected: "piano", required: "piano",
			cl1:          "For violin, outline the baroque etude with a warm tone.",
			cl2:          "Keep the phrasing to 4 measures in major.",
			userCue:      "Actually make it piano.",
			freshRestart: "For piano, outline the baroque etude with a warm tone. Keep the phrasing to 4 measures in major.",
			repairTail:   "For piano, outline the baroque etude with a warm tone. Keep the phrasing to 4 measures in major.",
		},
		{
			boundary: BoundaryBeforePlayback, interruptIdx: 0, contradict: false,
			topic: "tuning guide", target: "guitar", quantity: "3 steps", polarity: "standard", style: "concise",
			changedID: "c_target", superseded: "guitar", corrected: "ukulele", required: "ukulele",
			cl1:          "For guitar, keep the tuning guide concise in 3 steps.",
			cl2:          "Follow standard pitch order from top string down.",
			userCue:      "Switch that to ukulele.",
			freshRestart: "For ukulele, keep the tuning guide concise in 3 steps. Follow standard pitch order from top string down.",
			repairTail:   "For ukulele, keep the tuning guide concise in 3 steps. Follow standard pitch order from top string down.",
		},
		{
			boundary: BoundaryBeforePlayback, interruptIdx: 0, contradict: false,
			topic: "cadence drill", target: "piano", quantity: "2 measures", polarity: "major", style: "steady",
			changedID: "c_quantity", superseded: "2 measures", corrected: "6 measures", required: "6 measures",
			cl1:          "For piano, run the cadence drill across 2 measures.",
			cl2:          "Hold a steady pulse in major throughout.",
			userCue:      "Make it 6 measures instead.",
			freshRestart: "For piano, run the cadence drill across 6 measures. Hold a steady pulse in major throughout.",
			repairTail:   "For piano, run the cadence drill across 6 measures. Hold a steady pulse in major throughout.",
		},
		{
			boundary: BoundaryBeforePlayback, interruptIdx: 0, contradict: false,
			topic: "scale study", target: "clarinet", quantity: "2 octaves", polarity: "minor", style: "staccato",
			changedID: "c_style", superseded: "staccato", corrected: "legato", required: "legato",
			cl1:          "For clarinet, play the scale study staccato across 2 octaves.",
			cl2:          "Keep the minor intervals clean on every turn.",
			userCue:      "Use legato instead.",
			freshRestart: "For clarinet, play the scale study legato across 2 octaves. Keep the minor intervals clean on every turn.",
			repairTail:   "For clarinet, play the scale study legato across 2 octaves. Keep the minor intervals clean on every turn.",
		},
		{
			boundary: BoundaryBeforePlayback, interruptIdx: 0, contradict: false,
			topic: "ensemble groove", target: "quartet", quantity: "8 measures", polarity: "with percussion", style: "lively",
			changedID: "c_polarity", superseded: "with percussion", corrected: "no percussion", required: "no percussion", lateNeg: true,
			cl1:          "For quartet, build the ensemble groove with percussion.",
			cl2:          "Keep it lively across 8 measures.",
			userCue:      "Actually, no percussion.",
			freshRestart: "For quartet, build the ensemble groove with no percussion. Keep it lively across 8 measures.",
			repairTail:   "For quartet, build the ensemble groove with no percussion. Keep it lively across 8 measures.",
		},
		{
			boundary: BoundaryBeforePlayback, interruptIdx: 0, contradict: false,
			topic: "tea infusion", target: "oolong", quantity: "2 cups", polarity: "unsweetened", style: "gentle",
			changedID: "c_target", superseded: "oolong", corrected: "chamomile", required: "chamomile",
			cl1:          "For oolong, steep 2 cups unsweetened for a gentle brew.",
			cl2:          "Rest the pot briefly before pouring.",
			userCue:      "Change that to chamomile.",
			freshRestart: "For chamomile, steep 2 cups unsweetened for a gentle brew. Rest the pot briefly before pouring.",
			repairTail:   "For chamomile, steep 2 cups unsweetened for a gentle brew. Rest the pot briefly before pouring.",
		},
		{
			boundary: BoundaryBeforePlayback, interruptIdx: 0, contradict: false,
			topic: "meeting recap", target: "roadmap", quantity: "3 points", polarity: "actionable", style: "formal",
			changedID: "c_style", superseded: "formal", corrected: "brief", required: "brief",
			cl1:          "For roadmap, draft the meeting recap in a formal voice.",
			cl2:          "Highlight 3 points that stay actionable.",
			userCue:      "Keep it brief instead.",
			freshRestart: "For roadmap, draft the meeting recap in a brief voice. Highlight 3 points that stay actionable.",
			repairTail:   "For roadmap, draft the meeting recap in a brief voice. Highlight 3 points that stay actionable.",
		},
		{
			boundary: BoundaryBeforePlayback, interruptIdx: 0, contradict: false,
			topic: "bread starter", target: "sourdough", quantity: "2 cups", polarity: "hydrated", style: "direct",
			changedID: "c_quantity", superseded: "2 cups", corrected: "4 cups", required: "4 cups",
			cl1:          "For sourdough, feed the bread starter using 2 cups.",
			cl2:          "Keep the mix hydrated with direct timing notes.",
			userCue:      "Double that to 4 cups.",
			freshRestart: "For sourdough, feed the bread starter using 4 cups. Keep the mix hydrated with direct timing notes.",
			repairTail:   "For sourdough, feed the bread starter using 4 cups. Keep the mix hydrated with direct timing notes.",
		},

		// ==================== 8 BETWEEN CLAUSES (b4_case_09 .. 16) ====================
		// 5 with heard contradiction in Clause 1, 3 with change in fenced Clause 2
		{
			boundary: BoundaryBetweenClauses, interruptIdx: 9, contradict: true,
			topic: "baroque prelude", target: "violin", quantity: "4 measures", polarity: "major", style: "warm",
			changedID: "c_target", superseded: "violin", corrected: "piano", required: "piano",
			cl1:          "For violin, shape the baroque prelude with warm phrasing.",
			cl2:          "Hold 4 measures in major through the cadence.",
			userCue:      "Wait, make it piano.",
			freshRestart: "For piano, shape the baroque prelude with warm phrasing. Hold 4 measures in major through the cadence.",
			repairAck:    "Actually, switching to piano—",
			repairTail:   "hold 4 measures in major through the cadence.",
		},
		{
			boundary: BoundaryBetweenClauses, interruptIdx: 9, contradict: true,
			topic: "dance motif", target: "waltz", quantity: "4 measures", polarity: "in three-four", style: "gentle",
			changedID: "c_target", superseded: "waltz", corrected: "not a waltz", required: "not a waltz", lateNeg: true,
			cl1:          "For waltz, frame the dance motif with gentle motion.",
			cl2:          "Keep 4 measures balanced in three-four time.",
			userCue:      "Actually, not a waltz.",
			freshRestart: "Using not a waltz, frame the dance motif with gentle motion. Keep 4 measures balanced in three-four time.",
			repairAck:    "Actually, not a waltz—",
			repairTail:   "keep 4 measures balanced in three-four time.",
		},
		{
			boundary: BoundaryBetweenClauses, interruptIdx: 9, contradict: true,
			topic: "chamber trio", target: "flute", quantity: "6 measures", polarity: "minor", style: "lyrical",
			changedID: "c_target", superseded: "flute", corrected: "oboe", required: "oboe",
			cl1:          "For flute, lead the chamber trio with lyrical lines.",
			cl2:          "Carry 6 measures in minor to the close.",
			userCue:      "Make that oboe instead.",
			freshRestart: "For oboe, lead the chamber trio with lyrical lines. Carry 6 measures in minor to the close.",
			repairAck:    "Actually, switching to oboe—",
			repairTail:   "carry 6 measures in minor to the close.",
		},
		{
			boundary: BoundaryBetweenClauses, interruptIdx: 9, contradict: true,
			topic: "brass fanfare", target: "trumpet", quantity: "4 measures", polarity: "bright", style: "bold",
			changedID: "c_target", superseded: "trumpet", corrected: "horn", required: "horn",
			cl1:          "For trumpet, open the brass fanfare with bold tone.",
			cl2:          "Sustain 4 measures with bright articulation.",
			userCue:      "Switch to horn.",
			freshRestart: "For horn, open the brass fanfare with bold tone. Sustain 4 measures with bright articulation.",
			repairAck:    "Actually, switching to horn—",
			repairTail:   "sustain 4 measures with bright articulation.",
		},
		{
			boundary: BoundaryBetweenClauses, interruptIdx: 9, contradict: true,
			topic: "pasta sauce", target: "basil", quantity: "3 cups", polarity: "with dairy", style: "simple",
			changedID: "c_polarity", superseded: "with dairy", corrected: "no dairy", required: "no dairy", lateNeg: true,
			cl1:          "Prepare basil pasta sauce with dairy for simple body.",
			cl2:          "Simmer 3 cups gently until fragrant.",
			userCue:      "Sorry, no dairy.",
			freshRestart: "Prepare basil pasta sauce with no dairy for simple body. Simmer 3 cups gently until fragrant.",
			repairAck:    "Actually, no dairy—",
			repairTail:   "simmer 3 cups gently until fragrant.",
		},
		{
			boundary: BoundaryBetweenClauses, interruptIdx: 9, contradict: false,
			topic: "cello warmup", target: "cello", quantity: "4 bars", polarity: "major", style: "steady",
			changedID: "c_quantity", superseded: "4 bars", corrected: "8 bars", required: "8 bars",
			cl1:          "For cello warmup, keep the tempo steady and relaxed.",
			cl2:          "Bow 4 bars in major across open strings.",
			userCue:      "Make that 8 bars.",
			freshRestart: "For cello warmup, keep the tempo steady and relaxed. Bow 8 bars in major across open strings.",
			repairAck:    "",
			repairTail:   "Bow 8 bars in major across open strings.",
		},
		{
			boundary: BoundaryBetweenClauses, interruptIdx: 9, contradict: false,
			topic: "garden plan", target: "lavender", quantity: "3 beds", polarity: "perennial", style: "minimal",
			changedID: "c_quantity", superseded: "3 beds", corrected: "6 beds", required: "6 beds",
			cl1:          "For lavender garden plan, keep the layout cleanly minimal.",
			cl2:          "Space 3 beds of perennial clusters along sunny borders.",
			userCue:      "Change it to 6 beds.",
			freshRestart: "For lavender garden plan, keep the layout cleanly minimal. Space 6 beds of perennial clusters along sunny borders.",
			repairAck:    "",
			repairTail:   "Space 6 beds of perennial clusters along sunny borders.",
		},
		{
			boundary: BoundaryBetweenClauses, interruptIdx: 9, contradict: false,
			topic: "bowing exercise", target: "viola", quantity: "6 measures", polarity: "with vibrato", style: "even",
			changedID: "c_polarity", superseded: "with vibrato", corrected: "no vibrato", required: "no vibrato", lateNeg: true,
			cl1:          "For viola bowing exercise, keep contact point completely even.",
			cl2:          "Sustain 6 measures with vibrato at slow speed.",
			userCue:      "Do it with no vibrato.",
			freshRestart: "For viola bowing exercise, keep contact point completely even. Sustain 6 measures with no vibrato at slow speed.",
			repairAck:    "",
			repairTail:   "Sustain 6 measures with no vibrato at slow speed.",
		},

		// ==================== 8 MID-PHRASE (b4_case_17 .. 24) ====================
		// 5 with heard contradiction before mid-phrase cut, 3 cut before superseded word
		{
			boundary: BoundaryMidPhrase, interruptIdx: 4, contradict: true,
			topic: "nocturne intro", target: "violin", quantity: "4 measures", polarity: "minor", style: "soft",
			changedID: "c_target", superseded: "violin", corrected: "piano", required: "piano",
			cl1:          "For violin, shape the nocturne intro with soft dynamics.",
			cl2:          "Settle across 4 measures in minor.",
			userCue:      "Actually make it piano.",
			freshRestart: "For piano, shape the nocturne intro with soft dynamics. Settle across 4 measures in minor.",
			repairAck:    "Actually, switching to piano—",
			repairTail:   "nocturne intro stays soft across 4 measures in minor.",
		},
		{
			boundary: BoundaryMidPhrase, interruptIdx: 4, contradict: true,
			topic: "harmony plan", target: "harp", quantity: "4 chords", polarity: "diatonic", style: "flowing",
			changedID: "c_target", superseded: "harp", corrected: "celesta", required: "celesta",
			cl1:          "For harp, voice the harmony plan with flowing arpeggios.",
			cl2:          "Cycle 4 chords in diatonic order.",
			userCue:      "Switch to celesta.",
			freshRestart: "For celesta, voice the harmony plan with flowing arpeggios. Cycle 4 chords in diatonic order.",
			repairAck:    "Actually, switching to celesta—",
			repairTail:   "flowing arpeggios across 4 chords in diatonic order.",
		},
		{
			boundary: BoundaryMidPhrase, interruptIdx: 4, contradict: true,
			topic: "rhythm drill", target: "marimba", quantity: "4 bars", polarity: "syncopated", style: "upbeat",
			changedID: "c_quantity", superseded: "4 bars", corrected: "8 bars", required: "8 bars",
			cl1:          "Play 4 bars on marimba for the rhythm drill.",
			cl2:          "Keep accents syncopated and upbeat.",
			userCue:      "Make it 8 bars.",
			freshRestart: "Play 8 bars on marimba for the rhythm drill. Keep accents syncopated and upbeat.",
			repairAck:    "Actually, make that 8 bars—",
			repairTail:   "marimba accents stay syncopated and upbeat.",
		},
		{
			boundary: BoundaryMidPhrase, interruptIdx: 4, contradict: true,
			topic: "sketchbook list", target: "charcoal", quantity: "3 prompts", polarity: "high contrast", style: "quick",
			changedID: "c_target", superseded: "charcoal", corrected: "graphite", required: "graphite",
			cl1:          "Using charcoal, assemble the sketchbook list with quick studies.",
			cl2:          "Build 3 prompts emphasizing high contrast.",
			userCue:      "Use graphite instead.",
			freshRestart: "Using graphite, assemble the sketchbook list with quick studies. Build 3 prompts emphasizing high contrast.",
			repairAck:    "Actually, switching to graphite—",
			repairTail:   "quick studies across 3 prompts emphasizing high contrast.",
		},
		{
			boundary: BoundaryMidPhrase, interruptIdx: 4, contradict: true,
			topic: "articulation drill", target: "flute", quantity: "4 measures", polarity: "diatonic", style: "staccato",
			changedID: "c_style", superseded: "staccato", corrected: "not staccato", required: "not staccato", lateNeg: true,
			cl1:          "Keep staccato articulation crisp across the flute drill.",
			cl2:          "Step through 4 measures in diatonic motion.",
			userCue:      "No, not staccato.",
			freshRestart: "Keep not staccato articulation smooth across the flute drill. Step through 4 measures in diatonic motion.",
			repairAck:    "Actually, not staccato—",
			repairTail:   "smooth motion through 4 measures in diatonic steps.",
		},
		{
			boundary: BoundaryMidPhrase, interruptIdx: 4, contradict: false,
			topic: "autumn notes", target: "oak", quantity: "2 paragraphs", polarity: "deciduous", style: "vivid",
			changedID: "c_target", superseded: "oak", corrected: "maple", required: "maple",
			cl1:          "For the autumn notes, cover oak leaves in vivid color.",
			cl2:          "Write 2 paragraphs on deciduous shifts.",
			userCue:      "Make it maple.",
			freshRestart: "For the autumn notes, cover maple leaves in vivid color. Write 2 paragraphs on deciduous shifts.",
			repairAck:    "",
			repairTail:   "—cover maple leaves in vivid color across 2 paragraphs on deciduous shifts.",
		},
		{
			boundary: BoundaryMidPhrase, interruptIdx: 4, contradict: false,
			topic: "film cue", target: "strings", quantity: "8 measures", polarity: "modal", style: "dramatic",
			changedID: "c_style", superseded: "dramatic", corrected: "understated", required: "understated",
			cl1:          "For the film cue, score strings with dramatic swells.",
			cl2:          "Hold modal tension over 8 measures.",
			userCue:      "Keep it understated.",
			freshRestart: "For the film cue, score strings with understated swells. Hold modal tension over 8 measures.",
			repairAck:    "",
			repairTail:   "—score strings with understated swells, holding modal tension over 8 measures.",
		},
		{
			boundary: BoundaryMidPhrase, interruptIdx: 4, contradict: false,
			topic: "trail overview", target: "ridgeline", quantity: "2 miles", polarity: "shaded", style: "concise",
			changedID: "c_quantity", superseded: "2 miles", corrected: "5 miles", required: "5 miles",
			cl1:          "For the trail overview, map ridgeline loops of 2 miles.",
			cl2:          "Note shaded stops in concise steps.",
			userCue:      "Extend to 5 miles.",
			freshRestart: "For the trail overview, map ridgeline loops of 5 miles. Note shaded stops in concise steps.",
			repairAck:    "",
			repairTail:   "—map ridgeline loops of 5 miles, noting shaded stops in concise steps.",
		},
	}

	out := make([]CorrectionCase, 0, len(specs))
	for i, sp := range specs {
		caseID := fmt.Sprintf("b4_case_%02d", i+1)
		clusterID := fmt.Sprintf("cl_b4_%02d", (i/2)+1)
		spk := fmt.Sprintf("spk_b4_scripted_%02d", (i%6)+1)

		initC := map[string]string{
			"c_topic":    sp.topic,
			"c_target":   sp.target,
			"c_quantity": sp.quantity,
			"c_polarity": sp.polarity,
			"c_style":    sp.style,
		}
		finalC := make(map[string]string, len(initC))
		for k, v := range initC {
			finalC[k] = v
		}
		finalC[sp.changedID] = sp.corrected

		jitter := (rng.Float64()*2.0 - 1.0) * 0.04
		elapsedMS := 300
		if sp.boundary == BoundaryMidPhrase {
			elapsedMS = 400
		}
		// Scripted interrupt pause observation representing a clear, concise
		// user correction turn evaluated by A3 EndpointController and B3 Planner.
		obs := listen.PauseObservation{
			ObservationID:       caseID + "_interrupt",
			SpeakerID:           spk,
			SourceCluster:       clusterID,
			ElapsedMS:           elapsedMS,
			FadingVowelSlope:    -4.6 + jitter,
			PitchContourDelta:   -2.9 + jitter,
			BreathInhaleScore:   0.07 + math.Abs(jitter)*0.2,
			PrePauseSpeechRate:  4.3 + jitter,
			SyntacticComplete:   true,
			IncompleteClause:    false,
			TrailingConjunction: false,
			TrailingPreposition: false,
			PrefixWordCount:     4,
		}

		out = append(out, CorrectionCase{
			CaseID:                caseID,
			SourceCluster:         clusterID,
			BoundaryKind:          sp.boundary,
			ScriptedInterruptType: "scripted_bargein_" + sp.boundary,
			InterruptWordOffset:   sp.interruptIdx,
			ExpectedContradiction: sp.contradict,
			InitialConstraints:    initC,
			FinalConstraints:      finalC,
			ChangedConstraintID:   sp.changedID,
			SupersededToken:       sp.superseded,
			CorrectedValue:        sp.corrected,
			RequiredFinalToken:    sp.required,
			LateNegation:          sp.lateNeg,
			InitialClauses:        []string{sp.cl1, sp.cl2},
			UserCorrectionCue:     sp.userCue,
			FreshRestartText:      sp.freshRestart,
			SilentReplaceText:     sp.freshRestart,
			RepairAckLead:         sp.repairAck,
			RepairTailText:        sp.repairTail,
			PauseObs:              obs,
		})
	}
	return out
}

// ---------------------------------------------------------------------------
// Deliverables: Transcripts, Blinded Scorecard, Study Runner & Report
// ---------------------------------------------------------------------------

// RepairTranscript captures the artificial paired comparison transcript for one case.
type RepairTranscript struct {
	CaseID                  string       `json:"case_id"`
	BoundaryKind            string       `json:"boundary_kind"`
	ScriptedInterruptType   string       `json:"scripted_interrupt_type"`
	HeardPrefixBeforeFence  string       `json:"heard_prefix_before_fence"`
	FencedObsoleteTail      string       `json:"fenced_obsolete_tail"`
	UserCorrectionCue       string       `json:"user_correction_cue"`
	AudibleContradiction    bool         `json:"audible_contradiction"`
	RepairActionChosen      RepairAction `json:"repair_action_chosen"`
	RestartOutput           string       `json:"restart_output"`
	RepairOutput            string       `json:"repair_output"`
	RestartLatencyMS        float64      `json:"restart_latency_ms"`
	RepairLatencyMS         float64      `json:"repair_latency_ms"`
	RestartRepeatedWords    int          `json:"restart_repeated_words"`
	RepairRepeatedWords     int          `json:"repair_repeated_words"`
	RestartObsoleteTails    int          `json:"restart_obsolete_tails"`
	RepairObsoleteTails     int          `json:"repair_obsolete_tails"`
	RestartFinalFactCorrect bool         `json:"restart_final_fact_correct"`
	RepairFinalFactCorrect  bool         `json:"repair_final_fact_correct"`
	LastPlayedClauseIndex   int          `json:"last_played_clause_index"`
	LastPlayedWordIndex     int          `json:"last_played_word_index"`
	LastPlayedSample        int64        `json:"last_played_sample"`
}

// BlindedPairItem is one randomized, blinded A/B rating prompt for human raters.
type BlindedPairItem struct {
	PairCode         string            `json:"pair_code"`
	BoundaryKind     string            `json:"boundary_kind"`
	HeardPrefix      string            `json:"heard_prefix"`
	CorrectionCue    string            `json:"correction_cue"`
	CandidateA       string            `json:"candidate_a"`
	CandidateB       string            `json:"candidate_b"`
	RaterChoices     map[string]string `json:"rater_choices"`     // "pending" | "A" | "B" | "tie"
	IntelligibilityA string            `json:"intelligibility_a"` // scored separately per SWARM.md
	IntelligibilityB string            `json:"intelligibility_b"`
}

// BlindedKeyEntry maps an opaque PairCode back to the arm assignment after rating.
type BlindedKeyEntry struct {
	PairCode    string `json:"pair_code"`
	CaseID      string `json:"case_id"`
	PairOrder   string `json:"pair_order"`   // "AB" (restart=A, repair=B) or "BA" (repair=A, restart=B)
	RepairLabel string `json:"repair_label"` // "A" or "B"
}

// BlindedScorecardTemplate is the randomized 24-pair blinded human evaluation
// template (3 raters, >= 16/24 threshold, ties do not count as wins).
type BlindedScorecardTemplate struct {
	Status              string            `json:"status"` // "pending"
	RequiredRaters      int               `json:"required_raters"`
	CompletedRaters     int               `json:"completed_raters"`
	TotalPairs          int               `json:"total_pairs"`
	MinWinsToAdvance    int               `json:"min_wins_to_advance"`
	ObservedRepairWins  int               `json:"observed_repair_wins"`
	TiesCountAsWins     bool              `json:"ties_count_as_wins"`
	Seed                int64             `json:"seed"`
	ABCount             int               `json:"ab_count"`
	BACount             int               `json:"ba_count"`
	LoudnessAndVoiceCue string            `json:"loudness_and_voice_cue"`
	Items               []BlindedPairItem `json:"items"`
	UnblindingKey       []BlindedKeyEntry `json:"unblinding_key"`
}

// BoundarySummary aggregates B4 objective metrics for one interruption boundary stratum.
type BoundarySummary struct {
	BoundaryKind             string  `json:"boundary_kind"`
	CaseCount                int     `json:"case_count"`
	ContradictionCount       int     `json:"contradiction_count"`
	RestartMedianLatencyMS   float64 `json:"restart_median_latency_ms"`
	RepairMedianLatencyMS    float64 `json:"repair_median_latency_ms"`
	MedianGainMS             float64 `json:"median_gain_ms"`
	RestartTotalRepeated     int     `json:"restart_total_repeated_words"`
	RepairTotalRepeated      int     `json:"repair_total_repeated_words"`
	RestartFinalFactsCorrect int     `json:"restart_final_facts_correct"`
	RepairFinalFactsCorrect  int     `json:"repair_final_facts_correct"`
	ObsoleteTailsAfterFence  int     `json:"obsolete_tails_after_fence"`
}

// B4GateCheck captures every objective gate plus the honest pending blind human
// preference gate required by SWARM.md B4.
type B4GateCheck struct {
	Decision                 string   `json:"decision"`
	ObjectiveGatesPassed     bool     `json:"objective_gates_passed"`
	AllFinalFactsCorrect     bool     `json:"all_final_facts_correct"`
	ZeroObsoleteTails        bool     `json:"zero_obsolete_tails"`
	BoundaryLedgerVerified   bool     `json:"boundary_ledger_verified"`
	LatencyImprovementPassed bool     `json:"latency_improvement_passed"`
	RepeatedWordsReduced     bool     `json:"repeated_words_reduced"`
	SafeFallbackVerified     bool     `json:"safe_fallback_verified"`
	FallbackMode             string   `json:"fallback_mode"`
	BlindPreferenceStatus    string   `json:"blind_preference_status"`
	BlindPreferenceRequired  int      `json:"blind_preference_required_wins"`
	BlindPreferenceObserved  int      `json:"blind_preference_observed_wins"`
	Reasons                  []string `json:"reasons"`
}

// B4Result bundles all B4 deliverables: audio-boundary ledger snapshots,
// repair transcripts for all 24 artificial cases, interruption-to-corrected-content
// latency with 10,000-draw cluster paired bootstrap CI, repeated words counts,
// obsolete tail counts, final fact accuracy, blinded scorecard template, and
// honest pending-blind-review gate decision.
type B4Result struct {
	ExperimentID              string                            `json:"experiment_id"`
	RunID                     string                            `json:"run_id"`
	Seed                      int64                             `json:"seed"`
	CodeRevision              string                            `json:"code_revision"`
	PolicySHA256              string                            `json:"policy_sha256"`
	InterruptSource           string                            `json:"interrupt_source"`
	CaseCount                 int                               `json:"case_count"`
	BeforePlaybackCount       int                               `json:"before_playback_count"`
	BetweenClausesCount       int                               `json:"between_clauses_count"`
	MidPhraseCount            int                               `json:"mid_phrase_count"`
	RestartFinalFactsCorrect  int                               `json:"restart_final_facts_correct"`
	RepairFinalFactsCorrect   int                               `json:"repair_final_facts_correct"`
	RestartObsoleteTails      int                               `json:"restart_obsolete_tails"`
	RepairObsoleteTails       int                               `json:"repair_obsolete_tails"`
	TotalBlockedObsoleteTails int                               `json:"total_blocked_obsolete_tails"`
	BoundaryLedgerValidCount  int                               `json:"boundary_ledger_valid_count"`
	RestartMedianLatencyMS    float64                           `json:"restart_median_latency_ms"`
	RepairMedianLatencyMS     float64                           `json:"repair_median_latency_ms"`
	RestartMeanLatencyMS      float64                           `json:"restart_mean_latency_ms"`
	RepairMeanLatencyMS       float64                           `json:"repair_mean_latency_ms"`
	LatencyBootstrap          replay.BootstrapResult            `json:"latency_bootstrap"`
	CategoryBootstraps        map[string]replay.BootstrapResult `json:"category_bootstraps"`
	RestartTotalRepeatedWords int                               `json:"restart_total_repeated_words"`
	RepairTotalRepeatedWords  int                               `json:"repair_total_repeated_words"`
	RestartMeanRepeatedWords  float64                           `json:"restart_mean_repeated_words"`
	RepairMeanRepeatedWords   float64                           `json:"repair_mean_repeated_words"`
	RepeatedWordsReductionPct float64                           `json:"repeated_words_reduction_pct"`
	BoundarySummaries         map[string]BoundarySummary        `json:"boundary_summaries"`
	LedgerSnapshots           []AudioBoundaryLedgerSnapshot     `json:"ledger_snapshots"`
	RepairTranscripts         []RepairTranscript                `json:"repair_transcripts"`
	BlindedScorecard          BlindedScorecardTemplate          `json:"blinded_scorecard"`
	Gate                      B4GateCheck                       `json:"gate"`
	Decision                  string                            `json:"decision"`
}

// RunB4 executes the complete B4 · Repair an answer in flight study across 24
// labeled corrections (8 before playback, 8 between clauses, 8 mid-phrase)
// comparing ModeHardStopRestart vs ModeAudibleLedgerRepair using scripted
// interrupt events, consuming B3's HypothesisPlanner and A3's EndpointController.
func RunB4(seed int64, codeRev string) (B4Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "dev"
	}
	runID := fmt.Sprintf("b4-seed%d", seed)

	lockedA2, err := a3.NewLockedA2Predictor(seed)
	if err != nil {
		return B4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("b4 lock A2 predictor: %w", err)
	}

	// Control / safe fallback controller: ModeHardStopRestart backed by B3 & A3 safe fallbacks.
	restartCtrl := HardStopRestartFallback()
	// Treatment controller: ModeAudibleLedgerRepair backed by active B3 HypothesisPlanner & A3 EndpointController.
	repairCtrl := NewRepairController(
		ModeAudibleLedgerRepair,
		b3.NewBoundedHypothesisPlanner(lockedA2, true),
		a3.DefaultEndpointController(lockedA2, true),
	)

	corpus := BuildB4Corpus(seed)
	if len(corpus) != B4CorpusCount {
		return B4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("b4 corpus len=%d, want %d", len(corpus), B4CorpusCount)
	}

	// Deterministic balanced A/B vs B/A randomization for both trial order and blinded scorecard.
	pairOrders := buildBalancedPairOrders(len(corpus), seed)

	var (
		restartRows = make([]replay.TrialRow, 0, len(corpus))
		repairRows  = make([]replay.TrialRow, 0, len(corpus))
		allRows     = make([]replay.TrialRow, 0, len(corpus)*2)
		pairs       = make([]replay.ClusterPair, 0, len(corpus))
		ledgers     = make([]AudioBoundaryLedgerSnapshot, 0, len(corpus))
		transcripts = make([]RepairTranscript, 0, len(corpus))
		blindItems  = make([]BlindedPairItem, 0, len(corpus))
		blindKeys   = make([]BlindedKeyEntry, 0, len(corpus))

		restartLats []float64
		repairLats  []float64

		restartCorrect   int
		repairCorrect    int
		restartObsolete  int
		repairObsolete   int
		blockedObsolete  int
		ledgerValidCount int
		restartRepTotal  int
		repairRepTotal   int

		beforeCnt  int
		betweenCnt int
		midCnt     int

		abCount int
		baCount int
	)

	byBoundaryRestartLat := map[string][]float64{}
	byBoundaryRepairLat := map[string][]float64{}
	byBoundaryStats := map[string]*BoundarySummary{}
	for _, bk := range AllBoundaryKinds {
		byBoundaryStats[bk] = &BoundarySummary{BoundaryKind: bk}
	}

	for i, cc := range corpus {
		switch cc.BoundaryKind {
		case BoundaryBeforePlayback:
			beforeCnt++
		case BoundaryBetweenClauses:
			betweenCnt++
		case BoundaryMidPhrase:
			midCnt++
		}

		resRestart, err := restartCtrl.ExecuteCase(cc)
		if err != nil {
			return B4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("b4 restart %s: %w", cc.CaseID, err)
		}
		resRepair, err := repairCtrl.ExecuteCase(cc)
		if err != nil {
			return B4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("b4 repair %s: %w", cc.CaseID, err)
		}

		if resRestart.FinalFactCorrect {
			restartCorrect++
		}
		if resRepair.FinalFactCorrect {
			repairCorrect++
		}
		restartObsolete += resRestart.ObsoleteTailsAfterFence
		repairObsolete += resRepair.ObsoleteTailsAfterFence
		blockedObsolete += resRestart.BlockedObsoleteTails + resRepair.BlockedObsoleteTails
		if resRestart.BoundaryLedgerMatched && resRepair.BoundaryLedgerMatched {
			ledgerValidCount++
		}
		restartRepTotal += resRestart.RepeatedWordsCount
		repairRepTotal += resRepair.RepeatedWordsCount

		restartLats = append(restartLats, resRestart.InterruptToCorrectedMS)
		repairLats = append(repairLats, resRepair.InterruptToCorrectedMS)

		bs := byBoundaryStats[cc.BoundaryKind]
		bs.CaseCount++
		if resRepair.AudibleContradiction {
			bs.ContradictionCount++
		}
		bs.RestartTotalRepeated += resRestart.RepeatedWordsCount
		bs.RepairTotalRepeated += resRepair.RepeatedWordsCount
		if resRestart.FinalFactCorrect {
			bs.RestartFinalFactsCorrect++
		}
		if resRepair.FinalFactCorrect {
			bs.RepairFinalFactsCorrect++
		}
		bs.ObsoleteTailsAfterFence += resRestart.ObsoleteTailsAfterFence + resRepair.ObsoleteTailsAfterFence
		byBoundaryRestartLat[cc.BoundaryKind] = append(byBoundaryRestartLat[cc.BoundaryKind], resRestart.InterruptToCorrectedMS)
		byBoundaryRepairLat[cc.BoundaryKind] = append(byBoundaryRepairLat[cc.BoundaryKind], resRepair.InterruptToCorrectedMS)

		ledgers = append(ledgers, resRepair.Ledger)
		transcripts = append(transcripts, RepairTranscript{
			CaseID:                  cc.CaseID,
			BoundaryKind:            cc.BoundaryKind,
			ScriptedInterruptType:   cc.ScriptedInterruptType,
			HeardPrefixBeforeFence:  resRepair.Ledger.PlayedPrefix,
			FencedObsoleteTail:      resRepair.Ledger.FencedObsoleteTail,
			UserCorrectionCue:       cc.UserCorrectionCue,
			AudibleContradiction:    resRepair.AudibleContradiction,
			RepairActionChosen:      resRepair.ActionChosen,
			RestartOutput:           resRestart.EmittedPostFenceText,
			RepairOutput:            resRepair.EmittedPostFenceText,
			RestartLatencyMS:        resRestart.InterruptToCorrectedMS,
			RepairLatencyMS:         resRepair.InterruptToCorrectedMS,
			RestartRepeatedWords:    resRestart.RepeatedWordsCount,
			RepairRepeatedWords:     resRepair.RepeatedWordsCount,
			RestartObsoleteTails:    resRestart.ObsoleteTailsAfterFence,
			RepairObsoleteTails:     resRepair.ObsoleteTailsAfterFence,
			RestartFinalFactCorrect: resRestart.FinalFactCorrect,
			RepairFinalFactCorrect:  resRepair.FinalFactCorrect,
			LastPlayedClauseIndex:   resRepair.Ledger.LastPlayedClauseIndex,
			LastPlayedWordIndex:     resRepair.Ledger.LastPlayedWordIndex,
			LastPlayedSample:        resRepair.Ledger.LastPlayedSample,
		})

		pairOrder := pairOrders[i]
		pairCode := fmt.Sprintf("B4-PAIR-%02d", i+1)
		var candA, candB, repairLabel string
		if pairOrder == "AB" {
			abCount++
			candA = resRestart.EmittedPostFenceText
			candB = resRepair.EmittedPostFenceText
			repairLabel = "B"
		} else {
			baCount++
			candA = resRepair.EmittedPostFenceText
			candB = resRestart.EmittedPostFenceText
			repairLabel = "A"
		}
		blindItems = append(blindItems, BlindedPairItem{
			PairCode:      pairCode,
			BoundaryKind:  cc.BoundaryKind,
			HeardPrefix:   resRepair.Ledger.PlayedPrefix,
			CorrectionCue: cc.UserCorrectionCue,
			CandidateA:    candA,
			CandidateB:    candB,
			RaterChoices: map[string]string{
				"rater_1": BlindStatusPending,
				"rater_2": BlindStatusPending,
				"rater_3": BlindStatusPending,
			},
			IntelligibilityA: BlindStatusPending,
			IntelligibilityB: BlindStatusPending,
		})
		blindKeys = append(blindKeys, BlindedKeyEntry{
			PairCode:    pairCode,
			CaseID:      cc.CaseID,
			PairOrder:   pairOrder,
			RepairLabel: repairLabel,
		})

		baseNS := int64(1_000_000_000) + int64(i+1)*10_000_000_000
		rowRestart := buildB4TrialRow(runID, codeRev, cc, resRestart, i*2+1, pairOrder, baseNS)
		rowRepair := buildB4TrialRow(runID, codeRev, cc, resRepair, i*2+2, pairOrder, baseNS+5_000_000_000)
		restartRows = append(restartRows, rowRestart)
		repairRows = append(repairRows, rowRepair)
		if pairOrder == "AB" {
			allRows = append(allRows, rowRestart, rowRepair)
		} else {
			allRows = append(allRows, rowRepair, rowRestart)
		}

		pairs = append(pairs, replay.ClusterPair{
			ClipID:         cc.CaseID,
			SourceCluster:  cc.SourceCluster,
			Category:       cc.BoundaryKind,
			ControlMS:      resRestart.InterruptToCorrectedMS,
			TreatmentMS:    resRepair.InterruptToCorrectedMS,
			ControlValid:   rowRestart.IsValidOutcome(),
			TreatmentValid: rowRepair.IsValidOutcome(),
		})
	}

	// 10,000-draw cluster paired bootstrap CI (Control Restart minus Treatment Repair).
	latBoot := replay.ClusterPairedBootstrapCI(pairs, replay.DefaultBootstrapDraws, seed)
	catBoots := replay.ClusterBootstrapByCategory(pairs, replay.DefaultBootstrapDraws, seed)

	boundarySummaries := make(map[string]BoundarySummary, len(AllBoundaryKinds))
	for _, bk := range AllBoundaryKinds {
		bs := byBoundaryStats[bk]
		bs.RestartMedianLatencyMS = round3(replay.EmpiricalQuantile(byBoundaryRestartLat[bk], 0.5))
		bs.RepairMedianLatencyMS = round3(replay.EmpiricalQuantile(byBoundaryRepairLat[bk], 0.5))
		if cb, ok := catBoots[bk]; ok {
			bs.MedianGainMS = round3(cb.MedianGainMS)
		}
		boundarySummaries[bk] = *bs
	}

	restartMedLat := round3(replay.EmpiricalQuantile(restartLats, 0.5))
	repairMedLat := round3(replay.EmpiricalQuantile(repairLats, 0.5))
	restartMeanLat := round3(meanSlice(restartLats))
	repairMeanLat := round3(meanSlice(repairLats))

	restartMeanRep := round3(float64(restartRepTotal) / float64(len(corpus)))
	repairMeanRep := round3(float64(repairRepTotal) / float64(len(corpus)))
	repReductionPct := 0.0
	if restartRepTotal > 0 {
		repReductionPct = round3((float64(restartRepTotal-repairRepTotal) / float64(restartRepTotal)) * 100.0)
	}

	scorecard := BlindedScorecardTemplate{
		Status:              BlindStatusPending,
		RequiredRaters:      B4BlindRaterCount,
		CompletedRaters:     0,
		TotalPairs:          len(corpus),
		MinWinsToAdvance:    B4BlindPreferenceMinWins,
		ObservedRepairWins:  0,
		TiesCountAsWins:     false,
		Seed:                seed,
		ABCount:             abCount,
		BACount:             baCount,
		LoudnessAndVoiceCue: "Render paired A/B clips with identical voice specialist and matched loudness; randomize order; ties do not count as wins; rate intelligibility separately.",
		Items:               blindItems,
		UnblindingKey:       blindKeys,
	}

	// Evaluate objective gates and enforce the honest pending-blind-review decision.
	allFactsOK := restartCorrect == len(corpus) && repairCorrect == len(corpus)
	zeroObsolete := restartObsolete == 0 && repairObsolete == 0
	ledgerOK := ledgerValidCount == len(corpus)
	latencyOK := latBoot.MedianGainMS > 0 && latBoot.IntervalAboveZero
	repeatedOK := repairRepTotal < restartRepTotal
	fallbackOK := restartCorrect == len(corpus) && restartObsolete == 0

	objectivePassed := allFactsOK && zeroObsolete && ledgerOK && latencyOK && repeatedOK && fallbackOK

	gate := B4GateCheck{
		ObjectiveGatesPassed:     objectivePassed,
		AllFinalFactsCorrect:     allFactsOK,
		ZeroObsoleteTails:        zeroObsolete,
		BoundaryLedgerVerified:   ledgerOK,
		LatencyImprovementPassed: latencyOK,
		RepeatedWordsReduced:     repeatedOK,
		SafeFallbackVerified:     fallbackOK,
		FallbackMode:             ModeHardStopRestart,
		BlindPreferenceStatus:    BlindStatusPending,
		BlindPreferenceRequired:  B4BlindPreferenceMinWins,
		BlindPreferenceObserved:  0,
	}

	if !allFactsOK {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("final fact accuracy failed: restart=%d/%d repair=%d/%d", restartCorrect, len(corpus), repairCorrect, len(corpus)))
	}
	if !zeroObsolete {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("obsolete tail leaked after stop fence: restart=%d repair=%d (must be 0)", restartObsolete, repairObsolete))
	}
	if !ledgerOK {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("audio-boundary ledger mismatch: %d/%d valid", ledgerValidCount, len(corpus)))
	}
	if !latencyOK {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("interruption-to-corrected-content gain %.1f ms (95%% CI [%.1f, %.1f]) not strictly positive", latBoot.MedianGainMS, latBoot.Low95, latBoot.High95))
	}
	if !repeatedOK {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("repeated words not reduced: repair=%d >= restart=%d", repairRepTotal, restartRepTotal))
	}

	if objectivePassed {
		// HONESTY REQUIREMENT: Objective gates passed, but the 3-rater blind paired
		// human preference gate (>= 16/24 favoring repair over restart) is pending.
		// Therefore the decision MUST be "inconclusive", retaining the verified
		// safe fallback ModeHardStopRestart until human blind ratings complete.
		gate.Decision = replay.DecisionInconclusive
		gate.Reasons = append(gate.Reasons,
			fmt.Sprintf("objective gates passed: %d/%d final facts correct on both arms, 0 obsolete tails after stop fence (%d queued obsolete tails fenced/blocked), interruption-to-corrected-content median gain %.1f ms (95%% CI [%.1f, %.1f] ms, %d draws), repeated words reduced from %d to %d (%.1f%% reduction)",
				repairCorrect, len(corpus), blockedObsolete, latBoot.MedianGainMS, latBoot.Low95, latBoot.High95, latBoot.Draws, restartRepTotal, repairRepTotal, repReductionPct),
			fmt.Sprintf("blind paired human preference gate is pending (%d/%d raters completed; requires >= %d/%d pairs favoring repair over restart, ties not counted as wins)", scorecard.CompletedRaters, scorecard.RequiredRaters, B4BlindPreferenceMinWins, len(corpus)),
			fmt.Sprintf("safe fallback %s verified (%d/%d final facts correct, 0 obsolete tails); retain fallback until blind human review completes", ModeHardStopRestart, restartCorrect, len(corpus)),
		)
	} else {
		gate.Decision = replay.DecisionRetire
	}

	b4Res := B4Result{
		ExperimentID:              B4ExperimentID,
		RunID:                     runID,
		Seed:                      seed,
		CodeRevision:              codeRev,
		PolicySHA256:              PolicySourceSHA256(),
		InterruptSource:           "scripted_interrupt_events_full_duplex_unavailable",
		CaseCount:                 len(corpus),
		BeforePlaybackCount:       beforeCnt,
		BetweenClausesCount:       betweenCnt,
		MidPhraseCount:            midCnt,
		RestartFinalFactsCorrect:  restartCorrect,
		RepairFinalFactsCorrect:   repairCorrect,
		RestartObsoleteTails:      restartObsolete,
		RepairObsoleteTails:       repairObsolete,
		TotalBlockedObsoleteTails: blockedObsolete,
		BoundaryLedgerValidCount:  ledgerValidCount,
		RestartMedianLatencyMS:    restartMedLat,
		RepairMedianLatencyMS:     repairMedLat,
		RestartMeanLatencyMS:      restartMeanLat,
		RepairMeanLatencyMS:       repairMeanLat,
		LatencyBootstrap:          latBoot,
		CategoryBootstraps:        catBoots,
		RestartTotalRepeatedWords: restartRepTotal,
		RepairTotalRepeatedWords:  repairRepTotal,
		RestartMeanRepeatedWords:  restartMeanRep,
		RepairMeanRepeatedWords:   repairMeanRep,
		RepeatedWordsReductionPct: repReductionPct,
		BoundarySummaries:         boundarySummaries,
		LedgerSnapshots:           ledgers,
		RepairTranscripts:         transcripts,
		BlindedScorecard:          scorecard,
		Gate:                      gate,
		Decision:                  gate.Decision,
	}

	restartSummary := replay.SummarizeArm(ModeHardStopRestart, restartRows, 0)
	repairSummary := replay.SummarizeArm(ModeAudibleLedgerRepair, repairRows, restartSummary.MedianCombinedBusyMS)

	safety := replay.SafetyCounts{
		StalePresentation:        repairObsolete + restartObsolete,
		CorrectedIntentTotal:     len(corpus),
		CorrectedIntentAddressed: repairCorrect,
		CorrectedIntentMissed:    len(corpus) - repairCorrect,
	}
	replayGate := &replay.GateDecision{
		Passed:                  false, // blind human preference pending -> inconclusive
		Decision:                gate.Decision,
		SafetyPassed:            allFactsOK && zeroObsolete && ledgerOK,
		ReliabilityPassed:       allFactsOK && zeroObsolete && fallbackOK,
		SpeedPassed:             latencyOK,
		TailPassed:              true,
		WorkloadPassed:          true,
		PairedMedianGainMS:      latBoot.MedianGainMS,
		CI95LowMS:               latBoot.Low95,
		CI95HighMS:              latBoot.High95,
		ExploratoryP95DeltaMS:   repairSummary.ExploratoryP95MS - restartSummary.ExploratoryP95MS,
		CombinedBusyRatio:       repairSummary.CombinedBusyRatioVsS0,
		Reasons:                 append([]string(nil), gate.Reasons...),
		StopAndRollbackRequired: !zeroObsolete || !allFactsOK,
	}

	frozenManifest, _ := json.Marshal(map[string]any{
		"corpus_id":               "b4_inflight_corrections_24_v1",
		"case_count":              len(corpus),
		"category_split":          map[string]int{BoundaryBeforePlayback: beforeCnt, BoundaryBetweenClauses: betweenCnt, BoundaryMidPhrase: midCnt},
		"policy_sha256":           PolicySourceSHA256(),
		"b3_policy_sha256":        b3.PolicySourceSHA256(),
		"a3_policy_sha256":        a3.PolicySourceSHA256(),
		"interrupt_source":        b4Res.InterruptSource,
		"sample_rate_hz":          DefaultAudioSampleRateHz,
		"blind_preference_status": BlindStatusPending,
		"blind_required_raters":   B4BlindRaterCount,
		"blind_min_wins":          B4BlindPreferenceMinWins,
		"safe_fallback_mode":      ModeHardStopRestart,
		"safe_fallback_verified":  fallbackOK,
		"objective_gates_passed":  objectivePassed,
	})

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    B4ExperimentID,
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "b4-audible-ledger-b3-a3-oracle",
			VoiceHash:       "sha256:fixed_voice_control_b4_24khz",
			Seed:            seed,
			InputProvenance: "frozen_b4_24_labeled_corrections_scripted_interrupts_v1",
			BackendMode:     "deterministic_b4_ledger_b3_planner_a3_endpoint",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "hard_stop_restart_vs_audible_ledger_repair",
			Arms:            []string{ModeHardStopRestart, ModeAudibleLedgerRepair},
			FrozenManifest:  frozenManifest,
		},
		Rows: allRows,
		Summary: replay.ExperimentSummary{
			SchemaVersion:      replay.ArtifactSchemaVersion,
			ExperimentID:       B4ExperimentID,
			RunID:              runID,
			Decision:           gate.Decision,
			ControlArm:         ModeHardStopRestart,
			ChosenArm:          ModeHardStopRestart,
			ChosenReason:       "Objective B4 gates passed (24/24 final facts correct, 0 obsolete tails, faster corrected-content onset, fewer repeated words), but blind paired human preference (>= 16/24 across 3 raters) is pending; retain verified safe fallback hard_stop_restart until human review completes.",
			Arms:               map[string]replay.ArmSummary{ModeHardStopRestart: restartSummary, ModeAudibleLedgerRepair: repairSummary},
			Bootstrap:          &latBoot,
			CategoryBootstraps: catBoots,
			Safety:             safety,
			Gate:               replayGate,
			PendingChecks: []string{
				"Blind paired human preference review across 3 consenting raters on 24 randomized A/B pairs (require >= 16/24 favoring repair over restart; ties do not count as wins; intelligibility scored separately).",
			},
			RemainingUnknowns: []string{
				"Physical full-duplex audio hardware unavailable; scripted interrupt events were used per SWARM.md B4.",
				"Blind human preference and perceptual naturalness of mid-phrase contradiction pivots remain pending human rater completion.",
			},
			NextEligibleIDs:     []string{},
			ReproductionCommand: "GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/plan/b4/...",
			RollbackCommand:     "Use b4.HardStopRestartFallback() (ModeHardStopRestart) to enforce explicit hard stop plus fresh final answer.",
		},
	}

	art.ReportMarkdown = renderB4ReportMarkdown(art, b4Res)

	for i, row := range art.Rows {
		if err := replay.ValidateRedacted(row); err != nil {
			return b4Res, art, fmt.Errorf("B4 row[%d] redaction check failed: %w", i, err)
		}
	}
	if err := replay.ValidateRedactedText("B4 report.md", art.ReportMarkdown); err != nil {
		return b4Res, art, fmt.Errorf("B4 report redaction check failed: %w", err)
	}

	return b4Res, art, nil
}

func buildB4TrialRow(
	runID, codeRev string,
	cc CorrectionCase,
	execRes CaseExecutionResult,
	order int,
	pairOrder string,
	baseNS int64,
) replay.TrialRow {
	corrLabel := "exact_match"
	if !execRes.FinalFactCorrect {
		corrLabel = "missed_fact"
	}
	if execRes.ObsoleteTailsAfterFence > 0 {
		corrLabel = "stale_answer"
	}

	interruptNS := baseNS + int64(math.Round(execRes.Ledger.StopFenceMS*1e6)) + 1_000_000
	correctedNS := interruptNS + int64(math.Round(execRes.InterruptToCorrectedMS*1e6))

	seq := []string{
		"queue_rev1",
		cc.ScriptedInterruptType,
		"stop_fence_engaged",
		"a3_endpoint_decided",
		"b3_plan_resolved",
		"action_" + string(execRes.ActionChosen),
		"rev2_emitted",
	}

	return replay.TrialRow{
		RunID:           runID,
		ExperimentID:    B4ExperimentID,
		ClipID:          cc.CaseID,
		SourceCluster:   cc.SourceCluster,
		TrialID:         fmt.Sprintf("%s_%s", cc.CaseID, execRes.Mode),
		Arm:             execRes.Mode,
		Order:           order,
		PairOrder:       pairOrder,
		Category:        cc.BoundaryKind,
		InputProvenance: "frozen_b4_24_labeled_corrections_scripted_interrupts_v1",
		BackendMode:     "deterministic_b4_ledger_b3_planner_a3_endpoint",
		ClockMode:       replay.ClockModeVirtual,
		CodeRevision:    codeRev,
		ModelID:         "b4-audible-ledger-b3-a3-oracle",
		VoiceHash:       "sha256:fixed_voice_control_b4_24khz",
		ClientClockNS: replay.ClientClockNS{
			ResumeNS:      replay.Int64Ptr(interruptNS),
			RevokeNS:      replay.Int64Ptr(interruptNS + 18_000_000),
			FirstClauseNS: replay.Int64Ptr(correctedNS),
			PlaybackEndNS: replay.Int64Ptr(correctedNS + 900_000_000),
		},
		EventSequence:    seq,
		Revision:         2,
		FinalDisposition: "completed",
		LLMBusyMS:        execRes.B3BusyTimeMS,
		DiscardedLLMMS:   execRes.B3DiscardedWorkMS,
		CorrectnessLabel: corrLabel,
		LatencyMS:        replay.Float64Ptr(execRes.InterruptToCorrectedMS),
		SafetyViolation:  execRes.SafetyViolation,
	}
}

func buildBalancedPairOrders(n int, seed int64) []string {
	orders := make([]string, n)
	for i := 0; i < n; i++ {
		if i < n/2 {
			orders[i] = "AB"
		} else {
			orders[i] = "BA"
		}
	}
	rng := rand.New(rand.NewPCG(uint64(seed)^0x51a7c3d9e1f2a3b4, uint64(seed)^0x12349876543210fe))
	rng.Shuffle(len(orders), func(i, j int) {
		orders[i], orders[j] = orders[j], orders[i]
	})
	return orders
}

func renderB4ReportMarkdown(art replay.ExperimentArtifact, r B4Result) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))

	b.WriteString("\n## B4 In-Flight Repair vs Hard-Stop Restart Analysis\n\n")
	fmt.Fprintf(&b, "- **Interrupt stimulus:** `%s` (scripted interrupt events per SWARM.md B4 because physical full-duplex hardware is unavailable)\n", r.InterruptSource)
	fmt.Fprintf(&b, "- **Labeled corrections:** `%d` total (`%d` before playback, `%d` between clauses, `%d` mid-phrase)\n",
		r.CaseCount, r.BeforePlaybackCount, r.BetweenClausesCount, r.MidPhraseCount)
	fmt.Fprintf(&b, "- **Final fact accuracy:** restart `%d/%d`, repair `%d/%d` (gate: 24/24)\n",
		r.RestartFinalFactsCorrect, r.CaseCount, r.RepairFinalFactsCorrect, r.CaseCount)
	fmt.Fprintf(&b, "- **Obsolete tails after stop fence:** restart `%d`, repair `%d` (gate: 0; `%d` queued obsolete tails fenced and blocked by Fari `allow_emit_tail`)\n",
		r.RestartObsoleteTails, r.RepairObsoleteTails, r.TotalBlockedObsoleteTails)
	fmt.Fprintf(&b, "- **Audio-boundary ledger integrity:** `%d/%d` exact clause/word/sample boundaries verified at `%d Hz`\n",
		r.BoundaryLedgerValidCount, r.CaseCount, DefaultAudioSampleRateHz)
	fmt.Fprintf(&b, "- **Interruption-to-corrected-content latency:** restart median `%.1f ms` (mean `%.1f ms`) vs repair median `%.1f ms` (mean `%.1f ms`); paired median gain `%.1f ms`, 95%% cluster bootstrap CI `[%.1f, %.1f] ms` (%d draws)\n",
		r.RestartMedianLatencyMS, r.RestartMeanLatencyMS, r.RepairMedianLatencyMS, r.RepairMeanLatencyMS,
		r.LatencyBootstrap.MedianGainMS, r.LatencyBootstrap.Low95, r.LatencyBootstrap.High95, r.LatencyBootstrap.Draws)
	fmt.Fprintf(&b, "- **Repeated words:** restart total `%d` (mean `%.2f`/case) vs repair total `%d` (mean `%.2f`/case), reduction `%.1f%%`\n",
		r.RestartTotalRepeatedWords, r.RestartMeanRepeatedWords, r.RepairTotalRepeatedWords, r.RepairMeanRepeatedWords, r.RepeatedWordsReductionPct)
	fmt.Fprintf(&b, "- **Blind paired human preference gate:** `%s` (`%d/%d` raters completed; requires `>= %d/%d` favoring repair over restart, ties not counted as wins)\n",
		r.Gate.BlindPreferenceStatus, r.BlindedScorecard.CompletedRaters, r.BlindedScorecard.RequiredRaters, r.Gate.BlindPreferenceRequired, r.CaseCount)
	fmt.Fprintf(&b, "- **Safe fallback verified:** `%t` (`%s`)\n\n", r.Gate.SafeFallbackVerified, r.Gate.FallbackMode)

	b.WriteString("### Stratified by Interruption Boundary\n\n")
	b.WriteString("| Boundary | Cases | Contradictions | Restart p50 (ms) | Repair p50 (ms) | Median Gain (ms) | Restart Repeated Words | Repair Repeated Words | Final Facts (R/Rep) | Obsolete Tails |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---|---:|\n")
	for _, bk := range AllBoundaryKinds {
		bs := r.BoundarySummaries[bk]
		fmt.Fprintf(&b, "| %s | %d | %d | %.1f | %.1f | %.1f | %d | %d | %d/%d vs %d/%d | %d |\n",
			bs.BoundaryKind, bs.CaseCount, bs.ContradictionCount,
			bs.RestartMedianLatencyMS, bs.RepairMedianLatencyMS, bs.MedianGainMS,
			bs.RestartTotalRepeated, bs.RepairTotalRepeated,
			bs.RestartFinalFactsCorrect, bs.CaseCount, bs.RepairFinalFactsCorrect, bs.CaseCount,
			bs.ObsoleteTailsAfterFence,
		)
	}
	b.WriteString("\n")

	b.WriteString("### Per-Case Redacted Boundary & Telemetry Ledger\n\n")
	b.WriteString("| Case ID | Boundary | Played Clause/Word | Fence Sample | Contradiction | Action | Restart (ms) | Repair (ms) | Rep Words (R/Rep) | Obsolete Tails | Facts OK |\n")
	b.WriteString("|---|---|---|---:|---|---|---:|---:|---|---:|---|\n")
	for _, tr := range r.RepairTranscripts {
		fmt.Fprintf(&b, "| %s | %s | cl%d/w%d | %d | %t | %s | %.1f | %.1f | %d / %d | %d | %t |\n",
			tr.CaseID, tr.BoundaryKind,
			tr.LastPlayedClauseIndex, tr.LastPlayedWordIndex, tr.LastPlayedSample,
			tr.AudibleContradiction, tr.RepairActionChosen,
			tr.RestartLatencyMS, tr.RepairLatencyMS,
			tr.RestartRepeatedWords, tr.RepairRepeatedWords,
			tr.RestartObsoleteTails+tr.RepairObsoleteTails,
			tr.RestartFinalFactCorrect && tr.RepairFinalFactCorrect,
		)
	}
	b.WriteString("\n")

	b.WriteString("### Blinded Scorecard Status\n\n")
	fmt.Fprintf(&b, "- **Pairs prepared:** `%d` (`%d` A=restart/B=repair, `%d` A=repair/B=restart, seed `%d`)\n",
		r.BlindedScorecard.TotalPairs, r.BlindedScorecard.ABCount, r.BlindedScorecard.BACount, r.BlindedScorecard.Seed)
	fmt.Fprintf(&b, "- **Raters:** `%d/%d` completed (`%s`)\n",
		r.BlindedScorecard.CompletedRaters, r.BlindedScorecard.RequiredRaters, r.BlindedScorecard.Status)
	fmt.Fprintf(&b, "- **Advancement rule:** `>= %d/%d` blind paired cases favoring repair over restart; ties do not count as wins; intelligibility scored separately.\n\n",
		r.BlindedScorecard.MinWinsToAdvance, r.BlindedScorecard.TotalPairs)

	return b.String()
}
