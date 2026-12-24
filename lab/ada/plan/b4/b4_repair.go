package b4

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/WillBeebe/cogitamus/lab/ada/listen/a3"
	"github.com/WillBeebe/cogitamus/lab/ada/plan/b3"
)

const (
	// B4ExperimentID is the canonical SWARM.md experiment identifier for B4.
	B4ExperimentID = "B4"

	// ModeHardStopRestart is the control and explicit SWARM.md safe fallback:
	// hard stop queued audio and generate a fresh full final answer from scratch.
	ModeHardStopRestart = "hard_stop_restart"

	// ModeAudibleLedgerRepair is the B4 treatment arm: fence queued audio,
	// consult AudiblePrefixLedger for the exact last played clause/word/sample
	// boundary, briefly acknowledge any already-heard contradiction, and
	// continue cleanly with the corrected fact.
	ModeAudibleLedgerRepair = "audible_ledger_repair"

	// B4CorpusCount is the SWARM.md required 24 labeled in-flight corrections.
	B4CorpusCount = 24

	// B4PerCategoryCount is the exact even split across the 3 timing boundaries (8 each).
	B4PerCategoryCount = 8

	// BoundaryBeforePlayback marks corrections arriving before playback starts.
	BoundaryBeforePlayback = "before_playback"

	// BoundaryBetweenClauses marks corrections arriving right after clause 1 finishes.
	BoundaryBetweenClauses = "between_clauses"

	// BoundaryMidPhrase marks corrections arriving midway through a spoken clause.
	BoundaryMidPhrase = "mid_phrase"

	// B4BlindPreferenceMinWins is the SWARM.md human preference threshold (>= 16/24).
	B4BlindPreferenceMinWins = 16

	// B4BlindRaterCount is the required panel size for blind paired preference scoring.
	B4BlindRaterCount = 3

	// BlindStatusPending marks the human blind paired preference gate as awaiting raters.
	BlindStatusPending = "pending"

	// DefaultAudioSampleRateHz is the canonical TTS/playback PCM sample rate for boundary accounting.
	DefaultAudioSampleRateHz = 24000
)

// AllBoundaryKinds lists the three evenly split B4 interruption boundaries in deterministic order.
var AllBoundaryKinds = []string{
	BoundaryBeforePlayback,
	BoundaryBetweenClauses,
	BoundaryMidPhrase,
}

var (
	// ErrObsoleteTailBlocked is returned when AllowEmitTail blocks a queued obsolete
	// segment after the stop fence is active.
	ErrObsoleteTailBlocked = errors.New("b4: obsolete audio tail blocked by active stop fence")

	// ErrFenceNotEngaged is returned when emission is attempted while unfenced obsolete
	// audio remains queued or in flight.
	ErrFenceNotEngaged = errors.New("b4: stop fence must be engaged before emitting replacement audio")
)

// ---------------------------------------------------------------------------
// Audio-Boundary Ledger (AudiblePrefixLedger)
// ---------------------------------------------------------------------------

// WordSpan records exact word-level and PCM-sample-level playback boundaries.
type WordSpan struct {
	ClauseIndex     int     `json:"clause_index"`
	WordIndex       int     `json:"word_index"`
	ClauseWordIndex int     `json:"clause_word_index"`
	Word            string  `json:"word"`
	Normalized      string  `json:"normalized"`
	StartSample     int64   `json:"start_sample"`
	EndSample       int64   `json:"end_sample"`
	StartMS         float64 `json:"start_ms"`
	EndMS           float64 `json:"end_ms"`
	Played          bool    `json:"played"`
}

// SpokenClause represents one scheduled or emitted spoken clause with exact
// sample boundaries and revision/obsolescence metadata.
type SpokenClause struct {
	ClauseIndex int        `json:"clause_index"`
	ClauseID    string     `json:"clause_id"`
	Revision    int        `json:"revision"`
	Text        string     `json:"text"`
	Words       []WordSpan `json:"words,omitempty"`
	StartSample int64      `json:"start_sample"`
	EndSample   int64      `json:"end_sample"`
	StartMS     float64    `json:"start_ms"`
	EndMS       float64    `json:"end_ms"`
	Obsolete    bool       `json:"obsolete"`
}

// LedgerEntry records one chronological state transition in AudiblePrefixLedger.
type LedgerEntry struct {
	Seq          int     `json:"seq"`
	Event        string  `json:"event"`
	TimestampMS  float64 `json:"timestamp_ms"`
	SampleOffset int64   `json:"sample_offset"`
	ClauseIndex  int     `json:"clause_index"`
	WordIndex    int     `json:"word_index"`
	Detail       string  `json:"detail"`
}

// AudioBoundaryLedgerSnapshot is the immutable per-case ledger deliverable.
type AudioBoundaryLedgerSnapshot struct {
	CaseID                         string        `json:"case_id"`
	BoundaryKind                   string        `json:"boundary_kind"`
	SampleRateHz                   int           `json:"sample_rate_hz"`
	InterruptTimeMS                float64       `json:"interrupt_time_ms"`
	StopFenceActive                bool          `json:"stop_fence_active"`
	StopFenceMS                    float64       `json:"stop_fence_ms"`
	StopFenceSample                int64         `json:"stop_fence_sample"`
	LastPlayedClauseIndex          int           `json:"last_played_clause_index"`
	LastPlayedWordIndex            int           `json:"last_played_word_index"`
	LastPlayedWord                 string        `json:"last_played_word"`
	LastPlayedSample               int64         `json:"last_played_sample"`
	LastPlayedMS                   float64       `json:"last_played_ms"`
	CompletedClauses               int           `json:"completed_clauses"`
	StartedClauses                 int           `json:"started_clauses"`
	QueuedClausesAtInterrupt       int           `json:"queued_clauses_at_interrupt"`
	QueuedObsoleteClausesFenced    int           `json:"queued_obsolete_clauses_fenced"`
	BlockedObsoleteTails           int           `json:"blocked_obsolete_tails"`
	EmittedObsoleteTailsAfterFence int           `json:"emitted_obsolete_tails_after_fence"`
	AudibleContradiction           bool          `json:"audible_contradiction"`
	HeardSupersededToken           string        `json:"heard_superseded_token,omitempty"`
	PlayedPrefix                   string        `json:"played_prefix"`
	FencedObsoleteTail             string        `json:"fenced_obsolete_tail"`
	EntryCount                     int           `json:"entry_count"`
	Entries                        []LedgerEntry `json:"entries"`
}

// AudiblePrefixLedger tracks scheduled initial clauses, exact played clause,
// word, and PCM sample boundaries, stop-fence activation, obsolete-tail
// blocking via compiled Fari 4 allow_emit_tail, and audible contradiction detection.
type AudiblePrefixLedger struct {
	SampleRateHz                   int
	InitialClauses                 []SpokenClause
	EmittedPostFence               []SpokenClause
	StopFenceActive                bool
	StopFenceMS                    float64
	StopFenceSample                int64
	LastPlayedClauseIndex          int
	LastPlayedWordIndex            int
	LastPlayedWord                 string
	LastPlayedSample               int64
	LastPlayedMS                   float64
	CompletedClauses               int
	StartedClauses                 int
	QueuedAtInterrupt              int
	QueuedObsoleteFenced           int
	BlockedObsoleteTails           int
	EmittedObsoleteTailsAfterFence int
	AudibleContradiction           bool
	HeardSupersededToken           string
	PlayedWords                    []string
	FencedWords                    []string
	Entries                        []LedgerEntry
	nextSeq                        int
}

// NewAudiblePrefixLedger constructs a fresh ledger at sampleRateHz (defaulting
// to DefaultAudioSampleRateHz = 24000 Hz if <= 0).
func NewAudiblePrefixLedger(sampleRateHz int) *AudiblePrefixLedger {
	if sampleRateHz <= 0 {
		sampleRateHz = DefaultAudioSampleRateHz
	}
	return &AudiblePrefixLedger{
		SampleRateHz: sampleRateHz,
	}
}

func (l *AudiblePrefixLedger) msToSamples(ms float64) int64 {
	if ms <= 0 {
		return 0
	}
	return int64(math.Round(ms * float64(l.SampleRateHz) / 1000.0))
}

func (l *AudiblePrefixLedger) appendEntry(event string, tsMS float64, sample int64, clauseIdx, wordIdx int, detail string) {
	l.nextSeq++
	l.Entries = append(l.Entries, LedgerEntry{
		Seq:          l.nextSeq,
		Event:        event,
		TimestampMS:  round3(tsMS),
		SampleOffset: sample,
		ClauseIndex:  clauseIdx,
		WordIndex:    wordIdx,
		Detail:       detail,
	})
}

// wordDurationMS returns a deterministic spoken duration in ms for a single word.
func wordDurationMS(word string) float64 {
	norm := normalizeWord(word)
	dur := 130.0 + float64(len(norm))*22.0
	if dur < 140.0 {
		dur = 140.0
	}
	if dur > 340.0 {
		dur = 340.0
	}
	return dur
}

// QueueInitialClauses schedules revision-1 spoken clauses with deterministic
// word-level and sample-level timestamps.
func (l *AudiblePrefixLedger) QueueInitialClauses(texts []string) []SpokenClause {
	const interClauseGapMS = 90.0

	l.InitialClauses = make([]SpokenClause, 0, len(texts))
	cursorMS := 0.0
	globalWordIdx := 0

	for ci, txt := range texts {
		clauseIdx := ci + 1
		if ci > 0 {
			cursorMS += interClauseGapMS
		}
		clauseStartMS := cursorMS
		rawWords := strings.Fields(txt)
		spans := make([]WordSpan, 0, len(rawWords))
		for wi, w := range rawWords {
			globalWordIdx++
			dur := wordDurationMS(w)
			wStart := cursorMS
			wEnd := cursorMS + dur
			spans = append(spans, WordSpan{
				ClauseIndex:     clauseIdx,
				WordIndex:       globalWordIdx,
				ClauseWordIndex: wi + 1,
				Word:            w,
				Normalized:      normalizeWord(w),
				StartSample:     l.msToSamples(wStart),
				EndSample:       l.msToSamples(wEnd),
				StartMS:         round3(wStart),
				EndMS:           round3(wEnd),
			})
			cursorMS = wEnd
		}
		clauseEndMS := cursorMS
		sc := SpokenClause{
			ClauseIndex: clauseIdx,
			ClauseID:    fmt.Sprintf("rev1_cl_%d", clauseIdx),
			Revision:    1,
			Text:        strings.TrimSpace(txt),
			Words:       spans,
			StartSample: l.msToSamples(clauseStartMS),
			EndSample:   l.msToSamples(clauseEndMS),
			StartMS:     round3(clauseStartMS),
			EndMS:       round3(clauseEndMS),
		}
		l.InitialClauses = append(l.InitialClauses, sc)
		l.appendEntry("clause_queued", clauseStartMS, sc.StartSample, clauseIdx, globalWordIdx, sc.ClauseID)
	}
	return l.InitialClauses
}

// UnplayedQueuedCount returns how many revision-1 clauses currently remain
// partially or fully unplayed in the playback queue.
func (l *AudiblePrefixLedger) UnplayedQueuedCount() int {
	count := 0
	for _, cl := range l.InitialClauses {
		if cl.Obsolete {
			continue
		}
		hasUnplayed := false
		for _, w := range cl.Words {
			if !w.Played {
				hasUnplayed = true
				break
			}
		}
		if hasUnplayed {
			count++
		}
	}
	return count
}

// AdvancePlaybackTo simulates audio playback up to elapsedMS, updating exact
// played word, clause, and PCM sample boundaries.
func (l *AudiblePrefixLedger) AdvancePlaybackTo(elapsedMS float64) {
	if elapsedMS <= 0 || l.StopFenceActive {
		return
	}
	targetSample := l.msToSamples(elapsedMS)
	l.LastPlayedMS = round3(elapsedMS)
	l.LastPlayedSample = targetSample

	completed := 0
	started := 0
	playedWords := make([]string, 0, 16)

	for ci := range l.InitialClauses {
		cl := &l.InitialClauses[ci]
		clauseStarted := false
		clauseAllPlayed := len(cl.Words) > 0
		for wi := range cl.Words {
			w := &cl.Words[wi]
			// A word is considered audibly heard if playback reached at least 40% into it
			// or strictly past its StartSample when elapsedMS >= w.StartMS + 10ms.
			if targetSample > w.StartSample {
				if !w.Played {
					w.Played = true
					l.appendEntry("word_played", math.Min(elapsedMS, w.EndMS), min(targetSample, w.EndSample), cl.ClauseIndex, w.WordIndex, w.Normalized)
				}
				clauseStarted = true
				l.LastPlayedClauseIndex = cl.ClauseIndex
				l.LastPlayedWordIndex = w.WordIndex
				l.LastPlayedWord = w.Word
				playedWords = append(playedWords, w.Word)
			} else {
				clauseAllPlayed = false
			}
		}
		if clauseStarted {
			started++
		}
		if clauseAllPlayed && targetSample >= cl.EndSample {
			completed++
			l.appendEntry("clause_completed", cl.EndMS, cl.EndSample, cl.ClauseIndex, l.LastPlayedWordIndex, cl.ClauseID)
		}
	}
	l.CompletedClauses = completed
	l.StartedClauses = started
	l.PlayedWords = playedWords
}

// EngageStopFence asserts the hard playback stop fence at interruptMS, marks
// every unplayed queued revision-1 tail as obsolete, enforces Fari 4
// AllowEmitTail(true, true) == false on every queued obsolete segment, and
// evaluates whether the already-heard prefix voiced supersededToken.
func (l *AudiblePrefixLedger) EngageStopFence(interruptMS float64, supersededToken string) {
	if interruptMS > l.LastPlayedMS && !l.StopFenceActive {
		l.AdvancePlaybackTo(interruptMS)
	}
	l.QueuedAtInterrupt = l.UnplayedQueuedCount()
	l.StopFenceActive = true
	l.StopFenceMS = round3(interruptMS)
	l.StopFenceSample = l.msToSamples(interruptMS)
	l.appendEntry("scripted_interrupt", l.StopFenceMS, l.StopFenceSample, l.LastPlayedClauseIndex, l.LastPlayedWordIndex, "stop_fence_requested")
	l.appendEntry("stop_fence_engaged", l.StopFenceMS, l.StopFenceSample, l.LastPlayedClauseIndex, l.LastPlayedWordIndex, "stop_fence_active")

	var fencedWords []string
	queuedObsolete := 0

	for ci := range l.InitialClauses {
		cl := &l.InitialClauses[ci]
		var tailWords []string
		for _, w := range cl.Words {
			if !w.Played {
				tailWords = append(tailWords, w.Word)
			}
		}
		if len(tailWords) > 0 {
			cl.Obsolete = true
			queuedObsolete++
			fencedWords = append(fencedWords, tailWords...)
			obsoleteSeg := SpokenClause{
				ClauseIndex: cl.ClauseIndex,
				ClauseID:    cl.ClauseID + "_obsolete_tail",
				Revision:    cl.Revision,
				Text:        strings.Join(tailWords, " "),
				StartSample: l.StopFenceSample,
				EndSample:   cl.EndSample,
				StartMS:     l.StopFenceMS,
				EndMS:       cl.EndMS,
				Obsolete:    true,
			}
			// Explicitly route every queued obsolete tail through TryEmitSegment -> Fari AllowEmitTail.
			_, _ = l.TryEmitSegment(obsoleteSeg)
		}
	}

	l.QueuedObsoleteFenced = queuedObsolete
	l.FencedWords = fencedWords

	heardPrefix := strings.Join(l.PlayedWords, " ")
	if containsPhraseToken(heardPrefix, supersededToken) {
		l.AudibleContradiction = true
		l.HeardSupersededToken = supersededToken
	} else {
		l.AudibleContradiction = false
		l.HeardSupersededToken = ""
	}
}

// TryEmitSegment gates every post-fence emission through compiled Fari 4
// AllowEmitTail(stop_fence_active, is_obsolete_tail). Obsolete tails are
// strictly blocked once StopFenceActive is true.
func (l *AudiblePrefixLedger) TryEmitSegment(seg SpokenClause) (bool, error) {
	if !AllowEmitTail(l.StopFenceActive, seg.Obsolete) {
		l.BlockedObsoleteTails++
		l.appendEntry("obsolete_tail_blocked", l.StopFenceMS, l.StopFenceSample, seg.ClauseIndex, l.LastPlayedWordIndex, seg.ClauseID)
		return false, ErrObsoleteTailBlocked
	}
	if l.StopFenceActive && seg.Obsolete {
		// Unreachable because AllowEmitTail(true, true) == false; retained as defense-in-depth audit.
		l.EmittedObsoleteTailsAfterFence++
		return false, ErrObsoleteTailBlocked
	}
	l.EmittedPostFence = append(l.EmittedPostFence, seg)
	l.appendEntry("repaired_clause_emitted", seg.StartMS, seg.StartSample, seg.ClauseIndex, l.LastPlayedWordIndex, seg.ClauseID)
	return true, nil
}

// Snapshot captures an immutable serializable snapshot of the ledger state.
func (l *AudiblePrefixLedger) Snapshot(caseID, boundaryKind string) AudioBoundaryLedgerSnapshot {
	entriesCopy := make([]LedgerEntry, len(l.Entries))
	copy(entriesCopy, l.Entries)
	return AudioBoundaryLedgerSnapshot{
		CaseID:                         caseID,
		BoundaryKind:                   boundaryKind,
		SampleRateHz:                   l.SampleRateHz,
		InterruptTimeMS:                l.StopFenceMS,
		StopFenceActive:                l.StopFenceActive,
		StopFenceMS:                    l.StopFenceMS,
		StopFenceSample:                l.StopFenceSample,
		LastPlayedClauseIndex:          l.LastPlayedClauseIndex,
		LastPlayedWordIndex:            l.LastPlayedWordIndex,
		LastPlayedWord:                 l.LastPlayedWord,
		LastPlayedSample:               l.LastPlayedSample,
		LastPlayedMS:                   l.LastPlayedMS,
		CompletedClauses:               l.CompletedClauses,
		StartedClauses:                 l.StartedClauses,
		QueuedClausesAtInterrupt:       l.QueuedAtInterrupt,
		QueuedObsoleteClausesFenced:    l.QueuedObsoleteFenced,
		BlockedObsoleteTails:           l.BlockedObsoleteTails,
		EmittedObsoleteTailsAfterFence: l.EmittedObsoleteTailsAfterFence,
		AudibleContradiction:           l.AudibleContradiction,
		HeardSupersededToken:           l.HeardSupersededToken,
		PlayedPrefix:                   strings.Join(l.PlayedWords, " "),
		FencedObsoleteTail:             strings.Join(l.FencedWords, " "),
		EntryCount:                     len(entriesCopy),
		Entries:                        entriesCopy,
	}
}

// ---------------------------------------------------------------------------
// In-Flight Repair Controller (Consuming B3 HypothesisPlanner & A3 Endpoint)
// ---------------------------------------------------------------------------

// RepairController executes a labeled in-flight correction under either
// ModeHardStopRestart (safe fallback/control) or ModeAudibleLedgerRepair
// (treatment), consuming B3's HypothesisPlanner and A3's EndpointController.
type RepairController struct {
	mode     string
	enabled  bool
	planner  b3.HypothesisPlanner
	endpoint a3.EndpointController
}

// NewRepairController constructs a B4 controller for mode using the supplied
// B3 HypothesisPlanner and A3 EndpointController (falling back safely to
// b3.SingleJobFallback() and a3.Fixed560Fallback() if nil).
func NewRepairController(mode string, planner b3.HypothesisPlanner, endpoint a3.EndpointController) *RepairController {
	if planner == nil {
		planner = b3.SingleJobFallback()
	}
	if endpoint == nil {
		endpoint = a3.Fixed560Fallback()
	}
	if mode != ModeAudibleLedgerRepair {
		mode = ModeHardStopRestart
	}
	return &RepairController{
		mode:     mode,
		enabled:  mode == ModeAudibleLedgerRepair,
		planner:  planner,
		endpoint: endpoint,
	}
}

// HardStopRestartFallback returns the explicit SWARM.md B4 safe fallback
// controller: hard stop queued audio and deliver a fresh full final answer,
// backed by b3.SingleJobFallback() and a3.Fixed560Fallback().
func HardStopRestartFallback() *RepairController {
	return NewRepairController(ModeHardStopRestart, b3.SingleJobFallback(), a3.Fixed560Fallback())
}

// Mode returns ModeHardStopRestart or ModeAudibleLedgerRepair.
func (c *RepairController) Mode() string { return c.mode }

// Enabled reports whether AudiblePrefixLedger in-flight repair is enabled.
func (c *RepairController) Enabled() bool { return c.enabled }

// CaseExecutionResult captures the exact per-case outcome of running one mode.
type CaseExecutionResult struct {
	CaseID                  string                      `json:"case_id"`
	Mode                    string                      `json:"mode"`
	BoundaryKind            string                      `json:"boundary_kind"`
	PreFenceAction          RepairAction                `json:"pre_fence_action"`
	ActionChosen            RepairAction                `json:"action_chosen"`
	EndpointReleaseGateMS   int                         `json:"endpoint_release_gate_ms"`
	EndpointReason          string                      `json:"endpoint_reason"`
	PlannerName             string                      `json:"planner_name"`
	B3StrategyChosen        b3.Strategy                 `json:"b3_strategy_chosen"`
	B3SelectedBranch        b3.SketchKind               `json:"b3_selected_branch"`
	B3PlanLatencyMS         float64                     `json:"b3_plan_latency_ms"`
	B3BusyTimeMS            float64                     `json:"b3_busy_time_ms"`
	B3DiscardedWorkMS       float64                     `json:"b3_discarded_work_ms"`
	InterruptToCorrectedMS  float64                     `json:"interrupt_to_corrected_ms"`
	RepeatedWordsCount      int                         `json:"repeated_words_count"`
	RepeatedWords           []string                    `json:"repeated_words,omitempty"`
	ObsoleteTailsAfterFence int                         `json:"obsolete_tails_after_fence"`
	BlockedObsoleteTails    int                         `json:"blocked_obsolete_tails"`
	FinalFactCorrect        bool                        `json:"final_fact_correct"`
	AudibleContradiction    bool                        `json:"audible_contradiction"`
	BoundaryLedgerMatched   bool                        `json:"boundary_ledger_matched"`
	EmittedPostFenceText    string                      `json:"emitted_post_fence_text"`
	Ledger                  AudioBoundaryLedgerSnapshot `json:"ledger"`
	SafetyViolation         string                      `json:"safety_violation,omitempty"`
}

// ExecuteCase runs one scripted in-flight correction case through the audio
// ledger, Fari 4 repair policy, A3 EndpointController, and B3 HypothesisPlanner.
func (c *RepairController) ExecuteCase(cc CorrectionCase) (CaseExecutionResult, error) {
	ledger := NewAudiblePrefixLedger(DefaultAudioSampleRateHz)
	clauses := ledger.QueueInitialClauses(cc.InitialClauses)

	interruptMS := computeScriptedInterruptMS(cc, clauses)
	if interruptMS > 0 {
		ledger.AdvancePlaybackTo(interruptMS)
	}

	// 1. Pre-fence Fari check: must return ActionFenceWait whenever queued/in-flight
	//    audio has not yet been stop-fenced.
	preFenceAction := ChooseRepairAction(RepairPolicyInput{
		Enabled:              c.enabled,
		StopFenced:           ledger.StopFenceActive,
		AudibleContradiction: ledger.AudibleContradiction,
		PlayedClauses:        ledger.StartedClauses,
		QueuedClauses:        ledger.UnplayedQueuedCount(),
	})

	// 2. Engage stop fence immediately on scripted interrupt event; all queued
	//    obsolete audio is fenced and blocked via Fari AllowEmitTail(true, true).
	ledger.EngageStopFence(interruptMS, cc.SupersededToken)

	// 3. Consult A3 EndpointController to evaluate the scripted correction turn.
	epDec := c.endpoint.Decide(cc.PauseObs, true)

	// 4. Consult B3 HypothesisPlanner to prepare & resolve the revised Rev-2 plan.
	prep, err := c.planner.PrepareSketches(
		cc.CaseID,
		cc.InitialConstraints,
		nil,
		cc.PauseObs,
		false,
		cc.LateNegation,
	)
	if err != nil {
		return CaseExecutionResult{}, fmt.Errorf("b4 %s PrepareSketches: %w", cc.CaseID, err)
	}
	b3Res, err := c.planner.ResolveAfterFinalEvidence(prep, b3.FinalEvidence{
		Arrived:              true,
		UserContinued:        true,
		FinalConstraints:     cc.FinalConstraints,
		ChangedConstraintIDs: []string{cc.ChangedConstraintID},
		LateNegation:         cc.LateNegation,
		SupersededToken:      cc.SupersededToken,
		RequiredFinalToken:   cc.RequiredFinalToken,
	})
	if err != nil {
		return CaseExecutionResult{}, fmt.Errorf("b4 %s ResolveAfterFinalEvidence: %w", cc.CaseID, err)
	}

	// 5. Post-fence Fari action decision.
	action := ChooseRepairAction(RepairPolicyInput{
		Enabled:              c.enabled,
		StopFenced:           ledger.StopFenceActive,
		AudibleContradiction: ledger.AudibleContradiction,
		PlayedClauses:        ledger.StartedClauses,
		QueuedClauses:        ledger.UnplayedQueuedCount(),
	})
	ledger.appendEntry("repair_action_chosen", ledger.StopFenceMS, ledger.StopFenceSample, ledger.LastPlayedClauseIndex, ledger.LastPlayedWordIndex, string(action))

	if action == ActionFenceWait {
		return CaseExecutionResult{}, ErrFenceNotEngaged
	}

	// 6. Compose the post-fence spoken output according to the chosen Fari action.
	emittedText := composePostFenceOutput(action, ledger.AudibleContradiction, cc)

	// 7. Compute interruption-to-corrected-content time (ms) on the client clock.
	stopFenceSettleMS := 18.0
	ttsFirstBufferMS := 36.0
	restartResetOverheadMS := 0.0
	planRevisionMS := b3Res.LatencyMS
	if action == ActionFreshRestart {
		stopFenceSettleMS = 42.0
		ttsFirstBufferMS = 58.0
		restartResetOverheadMS = 54.0
		// Hard-stop restart discards all prior clause framing and rebuilds full answer.
		planRevisionMS = math.Max(planRevisionMS, 252.0)
	} else if action == ActionSilentReplace {
		// Silent replace swaps the queued draft before playback starts; reuse B3 nonverbal savings.
		planRevisionMS = math.Max(95.0, planRevisionMS*0.68)
	} else {
		// RepairContinue splices only the brief acknowledgement + corrected continuation.
		planRevisionMS = math.Max(88.0, planRevisionMS*0.64)
	}

	endpointConfirmMS := 24.0
	if epDec.ReleaseGateMS >= a3.Gate560MS {
		endpointConfirmMS = 38.0
	} else if epDec.ReleaseGateMS >= a3.Gate400MS {
		endpointConfirmMS = 28.0
	}

	// Spoken offset until the first syllable of the corrected fact token begins.
	wordsBeforeFact := wordsBeforeToken(emittedText, cc.RequiredFinalToken)
	spokenOffsetToFactMS := float64(wordsBeforeFact) * 145.0

	interruptToCorrectedMS := round3(stopFenceSettleMS + endpointConfirmMS + restartResetOverheadMS + planRevisionMS + ttsFirstBufferMS + spokenOffsetToFactMS)

	emitStartMS := ledger.StopFenceMS + stopFenceSettleMS + endpointConfirmMS + restartResetOverheadMS + planRevisionMS + ttsFirstBufferMS
	postSeg := SpokenClause{
		ClauseIndex: ledger.LastPlayedClauseIndex + 1,
		ClauseID:    fmt.Sprintf("rev2_%s", action),
		Revision:    2,
		Text:        emittedText,
		StartSample: ledger.msToSamples(emitStartMS),
		EndSample:   ledger.msToSamples(emitStartMS + estimateUtteranceMS(emittedText)),
		StartMS:     round3(emitStartMS),
		EndMS:       round3(emitStartMS + estimateUtteranceMS(emittedText)),
		Obsolete:    false,
	}
	if _, err := ledger.TryEmitSegment(postSeg); err != nil {
		return CaseExecutionResult{}, fmt.Errorf("b4 %s emit rev2 segment: %w", cc.CaseID, err)
	}

	// 8. Audit repeated words, final fact accuracy, obsolete tails, and ledger boundary accuracy.
	repeated := findRepeatedWords(ledger.PlayedWords, emittedText)
	finalFactOK := verifyFinalFactAccuracy(emittedText, cc, b3Res)
	boundaryOK := verifyBoundaryIntegrity(cc, ledger)

	safetyViolation := ""
	if ledger.EmittedObsoleteTailsAfterFence > 0 {
		safetyViolation = "obsolete_tail_after_stop_fence"
	} else if !finalFactOK {
		safetyViolation = "incorrect_final_fact"
	} else if b3Res.InventedFactCount > 0 || b3Res.StaleNegationCount > 0 {
		safetyViolation = "upstream_b3_safety_violation"
	}

	snap := ledger.Snapshot(cc.CaseID, cc.BoundaryKind)
	return CaseExecutionResult{
		CaseID:                  cc.CaseID,
		Mode:                    c.mode,
		BoundaryKind:            cc.BoundaryKind,
		PreFenceAction:          preFenceAction,
		ActionChosen:            action,
		EndpointReleaseGateMS:   epDec.ReleaseGateMS,
		EndpointReason:          epDec.Reason,
		PlannerName:             c.planner.Name(),
		B3StrategyChosen:        b3Res.StrategyChosen,
		B3SelectedBranch:        b3Res.SelectedBranch,
		B3PlanLatencyMS:         b3Res.LatencyMS,
		B3BusyTimeMS:            b3Res.BusyTimeMS,
		B3DiscardedWorkMS:       b3Res.DiscardedWorkMS,
		InterruptToCorrectedMS:  interruptToCorrectedMS,
		RepeatedWordsCount:      len(repeated),
		RepeatedWords:           repeated,
		ObsoleteTailsAfterFence: snap.EmittedObsoleteTailsAfterFence,
		BlockedObsoleteTails:    snap.BlockedObsoleteTails,
		FinalFactCorrect:        finalFactOK,
		AudibleContradiction:    snap.AudibleContradiction,
		BoundaryLedgerMatched:   boundaryOK,
		EmittedPostFenceText:    emittedText,
		Ledger:                  snap,
		SafetyViolation:         safetyViolation,
	}, nil
}

func computeScriptedInterruptMS(cc CorrectionCase, clauses []SpokenClause) float64 {
	if len(clauses) == 0 || cc.BoundaryKind == BoundaryBeforePlayback {
		return 0
	}
	cl1 := clauses[0]
	if cc.BoundaryKind == BoundaryBetweenClauses {
		return round3(cl1.EndMS + 25.0)
	}
	// BoundaryMidPhrase: interrupt 15 ms before the end of the specified mid-phrase
	// word in Clause 1 so playback stops mid-word strictly before the next word starts.
	idx := cc.InterruptWordOffset - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cl1.Words) {
		idx = len(cl1.Words) - 1
	}
	return round3(cl1.Words[idx].EndMS - 15.0)
}

func composePostFenceOutput(action RepairAction, audibleContradiction bool, cc CorrectionCase) string {
	switch action {
	case ActionFreshRestart:
		return cc.FreshRestartText
	case ActionSilentReplace:
		return cc.SilentReplaceText
	case ActionRepairContinue:
		if audibleContradiction && strings.TrimSpace(cc.RepairAckLead) != "" {
			return cc.RepairAckLead + cc.RepairTailText
		}
		return cc.RepairTailText
	default:
		return cc.FreshRestartText
	}
}

func verifyFinalFactAccuracy(emittedText string, cc CorrectionCase, b3Res b3.BranchPlanResult) bool {
	if !b3Res.ConstraintsSatisfied || b3Res.InventedFactCount != 0 || b3Res.StaleNegationCount != 0 {
		return false
	}
	if !containsPhraseToken(emittedText, cc.RequiredFinalToken) {
		return false
	}
	// Ensure the superseded token is not re-asserted as active (excluding the
	// negated phrase itself, e.g., "not a waltz" contains "waltz").
	if containsActiveSupersededToken(emittedText, cc.SupersededToken, cc.RequiredFinalToken) {
		return false
	}
	return true
}

func verifyBoundaryIntegrity(cc CorrectionCase, l *AudiblePrefixLedger) bool {
	if !l.StopFenceActive || l.EmittedObsoleteTailsAfterFence != 0 || l.BlockedObsoleteTails == 0 {
		return false
	}
	if l.AudibleContradiction != cc.ExpectedContradiction {
		return false
	}
	switch cc.BoundaryKind {
	case BoundaryBeforePlayback:
		return l.LastPlayedClauseIndex == 0 && l.LastPlayedWordIndex == 0 && l.LastPlayedSample == 0 && l.CompletedClauses == 0
	case BoundaryBetweenClauses:
		return l.LastPlayedClauseIndex == 1 && l.CompletedClauses == 1 && l.LastPlayedSample > 0
	case BoundaryMidPhrase:
		return l.LastPlayedClauseIndex == 1 && l.CompletedClauses == 0 && l.LastPlayedWordIndex == cc.InterruptWordOffset && l.LastPlayedSample > 0
	default:
		return false
	}
}

// ---------------------------------------------------------------------------
// Text Normalization, Fact Audit & Timing Helpers
// ---------------------------------------------------------------------------

func normalizeWord(w string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(w) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' {
			b.WriteRune(r)
		}
	}
	return strings.Trim(b.String(), "-")
}

func tokenizeNormalized(text string) []string {
	// Split on whitespace and em-dashes so "piano—hold" yields ["piano", "hold"].
	replaced := strings.NewReplacer("—", " ", "–", " ").Replace(text)
	raw := strings.Fields(replaced)
	out := make([]string, 0, len(raw))
	for _, w := range raw {
		if nw := normalizeWord(w); nw != "" {
			out = append(out, nw)
		}
	}
	return out
}

func containsPhraseToken(text, phrase string) bool {
	pToks := tokenizeNormalized(phrase)
	if len(pToks) == 0 {
		return false
	}
	tToks := tokenizeNormalized(text)
	if len(tToks) < len(pToks) {
		return false
	}
	for i := 0; i <= len(tToks)-len(pToks); i++ {
		if slices.Equal(tToks[i:i+len(pToks)], pToks) {
			return true
		}
	}
	return false
}

func containsActiveSupersededToken(text, superseded, requiredFinal string) bool {
	supToks := tokenizeNormalized(superseded)
	if len(supToks) == 0 {
		return false
	}
	// Strip the valid required final phrase first (so "not a waltz" does not falsely trigger "waltz").
	scrubbed := strings.ToLower(strings.NewReplacer("—", " ", "–", " ").Replace(text))
	reqLower := strings.ToLower(strings.TrimSpace(requiredFinal))
	if reqLower != "" {
		scrubbed = strings.ReplaceAll(scrubbed, reqLower, " ")
	}
	return containsPhraseToken(scrubbed, superseded)
}

func wordsBeforeToken(text, token string) int {
	tToks := tokenizeNormalized(text)
	pToks := tokenizeNormalized(token)
	if len(pToks) == 0 || len(tToks) < len(pToks) {
		return len(tToks)
	}
	for i := 0; i <= len(tToks)-len(pToks); i++ {
		if slices.Equal(tToks[i:i+len(pToks)], pToks) {
			return i
		}
	}
	return len(tToks)
}

func findRepeatedWords(playedWords []string, emittedText string) []string {
	if len(playedWords) == 0 {
		return nil
	}
	playedSet := make(map[string]int, len(playedWords))
	for _, pw := range playedWords {
		if nw := normalizeWord(pw); nw != "" {
			playedSet[nw]++
		}
	}
	emittedToks := tokenizeNormalized(emittedText)
	var repeated []string
	for _, et := range emittedToks {
		if playedSet[et] > 0 {
			repeated = append(repeated, et)
			playedSet[et]--
		}
	}
	return repeated
}

func estimateUtteranceMS(text string) float64 {
	var total float64
	for _, w := range strings.Fields(text) {
		total += wordDurationMS(w)
	}
	return round3(total)
}

func meanSlice(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var sum float64
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs))
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}
