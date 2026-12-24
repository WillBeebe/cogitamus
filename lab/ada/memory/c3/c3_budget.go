package c3

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/memory"
	"github.com/WillBeebe/cogitamus/lab/ada/plan"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

const (
	// Standard C3 input token budgets evaluated on the token-budget curve.
	Budget128 = 128
	Budget256 = 256
	Budget512 = 512

	// C3MinTokenReductionPct is the SWARM.md C3 advancement threshold (>= 25% input token reduction).
	C3MinTokenReductionPct = 25.0

	// Modeled first-token latency (TTFT) parameters for local Qwen3-1.7B prefill
	// on Elora, reported strictly separately from selector wall-clock latency.
	ModeledBaseTTFTMS        = 38.0
	ModeledPerTokenPrefillMS = 0.42
)

var (
	ErrMissingSessionID = errors.New("c3: session ID is required")
	ErrInvalidEpoch     = errors.New("c3: epoch must be >= 1")
)

// DialogueAct labels the primary communicative act for downstream D4
// (expressive delivery) and E4 (adaptive runtime policy) consumers.
type DialogueAct string

const (
	DialogueActAnswer             DialogueAct = "answer"
	DialogueActCorrection         DialogueAct = "correction"
	DialogueActQuestion           DialogueAct = "question"
	DialogueActClarification      DialogueAct = "clarification"
	DialogueActObligationFollowup DialogueAct = "obligation_followup"
	DialogueActContinuation       DialogueAct = "continuation"
)

// ContextTurn represents one acknowledged historical exchange turn eligible for
// deterministic context selection. Unacknowledged or draft turns are never admitted.
type ContextTurn struct {
	TurnID       string   `json:"turn_id"`
	TurnIndex    int      `json:"turn_index"`
	SessionID    string   `json:"session_id"`
	Epoch        uint64   `json:"epoch"`
	Topic        string   `json:"topic"`
	QuestionKeys []string `json:"question_keys,omitempty"`
	UserText     string   `json:"user_text"`
	AdaText      string   `json:"ada_text"`
	Superseded   bool     `json:"superseded,omitempty"`
	Acknowledged bool     `json:"acknowledged"`
}

// SelectionRequest bundles all inputs consumed by a ContextSelector for one turn:
// C2 FactIndex (latest corrections, open obligations, active facts),
// B2 PlanDAG (active non-invalidated constraints), and F1 SessionMemory / ProviderContext.
type SelectionRequest struct {
	SessionID        string              `json:"session_id"`
	Epoch            uint64              `json:"epoch"`
	CurrentTurnIndex int                 `json:"current_turn_index"`
	Query            string              `json:"query"`
	Topic            string              `json:"topic,omitempty"`
	DialogueAct      DialogueAct         `json:"dialogue_act,omitempty"`
	History          []ContextTurn       `json:"history"`
	Facts            *memory.FactIndex   `json:"-"`
	PlanDAG          *plan.PlanDAG       `json:"-"`
	SessionMemory    *f1.SessionMemory   `json:"-"`
	ProviderContext  *f1.ProviderContext `json:"-"`
}

// ContextPacket is the deterministic, session- and epoch-isolated context bundle
// exported by C3 for C4 (living glyphs), D4 (expressive delivery), and E4 (adaptive policy).
type ContextPacket struct {
	SessionID         string              `json:"session_id"`
	Epoch             uint64              `json:"epoch"`
	Tokens            int                 `json:"tokens"`
	DialogueAct       DialogueAct         `json:"dialogue_act"`
	SelectedTurnIDs   []string            `json:"selected_turn_ids"`
	PinnedFacts       []memory.FactRecord `json:"pinned_facts"`
	ActiveConstraints []plan.Node         `json:"active_constraints,omitempty"`
	QuestionGuard     string              `json:"question_guard,omitempty"`
	SelectorName      string              `json:"selector_name,omitempty"`
	BudgetTokens      int                 `json:"budget_tokens,omitempty"`
	Text              string              `json:"text"`
}

// ContextSelector is the pluggable context retrieval contract exported for C4, D4, and E4.
type ContextSelector interface {
	Name() string
	BudgetTokens() int
	Select(req SelectionRequest) (ContextPacket, error)
}

// EstimateTokens deterministically estimates LLM input token count for text.
// Because tokenization operates strictly per whitespace-delimited field, it is
// exactly additive across newline-joined context blocks:
// EstimateTokens(a + "\n" + b) == EstimateTokens(a) + EstimateTokens(b).
func EstimateTokens(text string) int {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return 0
	}
	total := 0
	for _, field := range fields {
		total += estimateFieldTokens(field)
	}
	return total
}

func estimateFieldTokens(field string) int {
	if field == "" {
		return 0
	}
	tokens := 0
	wordLen := 0
	flushWord := func() {
		if wordLen == 0 {
			return
		}
		if wordLen <= 6 {
			tokens++
		} else {
			tokens += (wordLen + 3) / 4
		}
		wordLen = 0
	}
	for _, r := range field {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			wordLen++
			continue
		}
		flushWord()
		tokens++
	}
	flushWord()
	if tokens == 0 {
		return 1
	}
	return tokens
}

// ModeledTTFTMS estimates first-token prefill latency in milliseconds for a given
// input token count and measured selector overhead (in microseconds). Kept strictly
// separate from actual selector execution latency.
func ModeledTTFTMS(inputTokens int, selectorOverheadUS float64) float64 {
	if inputTokens < 0 {
		inputTokens = 0
	}
	if selectorOverheadUS < 0 {
		selectorOverheadUS = 0
	}
	return ModeledBaseTTFTMS + ModeledPerTokenPrefillMS*float64(inputTokens) + selectorOverheadUS/1000.0
}

// -----------------------------------------------------------------------------
// SelectorLast5Turns (Baseline & Safe Fallback)
// -----------------------------------------------------------------------------

// SelectorLast5Turns is the C3 control baseline and safe SWARM.md fallback:
// full last 5 acknowledged exchanges in the same session and epoch plus the
// F1 question guard summary.
type SelectorLast5Turns struct {
	MaxTurns int
}

// NewSelectorLast5Turns constructs the standard 5-turn baseline selector.
func NewSelectorLast5Turns() *SelectorLast5Turns {
	return &SelectorLast5Turns{MaxTurns: f1.MaxAcknowledgedHistory}
}

// Last5TurnsFallback returns the tested safe C3 fallback selector for C4, D4, and E4.
func Last5TurnsFallback() ContextSelector {
	return NewSelectorLast5Turns()
}

// Name returns the canonical arm identifier for the last-5-turns selector.
func (s *SelectorLast5Turns) Name() string {
	return "last5_turns"
}

// BudgetTokens returns 0 because the last-5-turns baseline has no token budget cap.
func (s *SelectorLast5Turns) BudgetTokens() int {
	return 0
}

// Select deterministically assembles the last 5 acknowledged same-session/same-epoch
// exchanges plus the F1 question guard state.
func (s *SelectorLast5Turns) Select(req SelectionRequest) (ContextPacket, error) {
	if strings.TrimSpace(req.SessionID) == "" {
		return ContextPacket{}, ErrMissingSessionID
	}
	if req.Epoch == 0 {
		return ContextPacket{}, ErrInvalidEpoch
	}

	window := s.MaxTurns
	if window <= 0 {
		window = f1.MaxAcknowledgedHistory
	}

	eligible := make([]ContextTurn, 0, len(req.History))
	for _, t := range req.History {
		if !t.Acknowledged {
			continue
		}
		if t.SessionID != req.SessionID || t.Epoch != req.Epoch {
			continue
		}
		eligible = append(eligible, t)
	}
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].TurnIndex != eligible[j].TurnIndex {
			return eligible[i].TurnIndex < eligible[j].TurnIndex
		}
		return eligible[i].TurnID < eligible[j].TurnID
	})
	if len(eligible) > window {
		eligible = eligible[len(eligible)-window:]
	}

	var blocks []string
	guardText := ""
	if pctx, ok := resolveF1ProviderContext(req); ok {
		guardText = pctx.Summary
		blocks = append(blocks, guardText)
	}

	selectedIDs := make([]string, 0, len(eligible))
	for _, t := range eligible {
		selectedIDs = append(selectedIDs, t.TurnID)
		blocks = append(blocks, formatTurnLine(t))
	}

	text := strings.Join(blocks, "\n")
	return ContextPacket{
		SessionID:       req.SessionID,
		Epoch:           req.Epoch,
		Tokens:          EstimateTokens(text),
		DialogueAct:     inferDialogueAct(req, nil),
		SelectedTurnIDs: selectedIDs,
		PinnedFacts:     nil,
		QuestionGuard:   guardText,
		SelectorName:    s.Name(),
		BudgetTokens:    0,
		Text:            text,
	}, nil
}

// -----------------------------------------------------------------------------
// SelectorBudgeted (Recency + Relevance with Fari 4 Pinning & Budget Cap)
// -----------------------------------------------------------------------------

// SelectorBudgeted implements the C3 recency-plus-relevance context selector
// gated by the compiled Fari 4 admit_context_item policy.
type SelectorBudgeted struct {
	Budget  int
	Enabled bool
}

// NewSelectorBudgeted constructs an enabled budgeted selector with a hard token cap.
func NewSelectorBudgeted(budgetTokens int) *SelectorBudgeted {
	return &SelectorBudgeted{
		Budget:  budgetTokens,
		Enabled: true,
	}
}

// Name returns the canonical arm identifier (e.g. "budget_256").
func (s *SelectorBudgeted) Name() string {
	use, err := UseBudgetedSelector(s.Enabled, clampPolicyTokens(s.Budget))
	if err != nil || !use {
		return "last5_turns_fallback"
	}
	return fmt.Sprintf("budget_%d", s.Budget)
}

// BudgetTokens returns the configured hard token budget (or 0 if falling back).
func (s *SelectorBudgeted) BudgetTokens() int {
	if !s.Enabled || s.Budget <= 0 {
		return 0
	}
	return s.Budget
}

// Select deterministically selects context strictly within s.Budget input tokens,
// enforcing Fari 4 admit_context_item on every item:
//  1. Rejects cross-session, mismatched-epoch, superseded, and over-budget items.
//  2. Pins F1 question guard state, B2 active constraints, C2 latest corrections,
//     and C2 open obligations.
//  3. Admits relevant uncorrected active facts and relevant historical turns by
//     combined recency + relevance score strictly within the remaining token budget.
func (s *SelectorBudgeted) Select(req SelectionRequest) (ContextPacket, error) {
	if strings.TrimSpace(req.SessionID) == "" {
		return ContextPacket{}, ErrMissingSessionID
	}
	if req.Epoch == 0 {
		return ContextPacket{}, ErrInvalidEpoch
	}

	useBudget, err := UseBudgetedSelector(s.Enabled, clampPolicyTokens(s.Budget))
	if err != nil || !useBudget {
		pkt, fbErr := Last5TurnsFallback().Select(req)
		if fbErr != nil {
			return ContextPacket{}, fbErr
		}
		pkt.SelectorName = s.Name()
		return pkt, nil
	}

	remaining := clampPolicyTokens(s.Budget)
	var headerBlocks []string
	var pinnedFacts []memory.FactRecord
	var activeConstraints []plan.Node
	guardText := ""

	tryAdmit := func(line string, in AdmitInput) (AdmitDecision, bool, error) {
		toks := uint64(EstimateTokens(line))
		if toks > MaxPolicyTokens {
			return AdmitReject, false, nil
		}
		in.ItemTokens = toks
		in.RemainingBudget = remaining
		if in.RelevancePPM > MaxRelevancePPM {
			in.RelevancePPM = MaxRelevancePPM
		}
		dec, aErr := AdmitContextItem(in)
		if aErr != nil {
			return AdmitReject, false, aErr
		}
		if dec.Admitted() {
			remaining -= toks
			return dec, true, nil
		}
		return dec, false, nil
	}

	// 1. Compact F1 question guard (pinned open obligation so repeated questions never increase).
	if pctx, ok := resolveF1ProviderContext(req); ok {
		compactGuard := formatCompactGuard(pctx)
		_, admitted, aErr := tryAdmit(compactGuard, AdmitInput{
			SameSession:      true,
			EpochMatch:       pctx.Epoch == req.Epoch,
			IsOpenObligation: true,
			RelevancePPM:     MaxRelevancePPM,
		})
		if aErr != nil {
			return ContextPacket{}, aErr
		}
		if admitted {
			guardText = compactGuard
			headerBlocks = append(headerBlocks, compactGuard)
		}
	}

	// 2. B2 PlanDAG active (non-invalidated) constraints.
	if req.PlanDAG != nil {
		rawConstraints := req.PlanDAG.ActiveConstraints()
		type scoredConstraint struct {
			node plan.Node
			rel  uint64
		}
		scored := make([]scoredConstraint, 0, len(rawConstraints))
		for _, cn := range rawConstraints {
			if cn.Invalidated {
				continue
			}
			scored = append(scored, scoredConstraint{
				node: cn,
				rel:  scoreConstraintRelevancePPM(req, cn),
			})
		}
		sort.Slice(scored, func(i, j int) bool {
			if scored[i].rel != scored[j].rel {
				return scored[i].rel > scored[j].rel
			}
			if scored[i].node.Revision != scored[j].node.Revision {
				return scored[i].node.Revision > scored[j].node.Revision
			}
			return scored[i].node.ID < scored[j].node.ID
		})
		for _, sc := range scored {
			line := formatConstraintLine(sc.node)
			_, admitted, aErr := tryAdmit(line, AdmitInput{
				SameSession:        true,
				EpochMatch:         true,
				IsPinnedCorrection: sc.node.Revision > 1,
				IsOpenObligation:   true,
				IsSuperseded:       sc.node.Invalidated,
				RelevancePPM:       sc.rel,
			})
			if aErr != nil {
				return ContextPacket{}, aErr
			}
			if admitted {
				activeConstraints = append(activeConstraints, sc.node)
				headerBlocks = append(headerBlocks, line)
			}
		}
	}

	// 3. C2 FactIndex: pinned latest corrections, open obligations, and relevant active facts.
	pinnedIDs := make(map[string]bool)
	pinnedSourceTurns := make(map[int]bool)
	supersededTurns := make(map[int]bool)
	if req.Facts != nil {
		// Record superseded-only turns from C2 when session & epoch match.
		if req.Facts.SessionID() == req.SessionID && req.Facts.Epoch() == req.Epoch {
			activeTurns := make(map[int]bool)
			for _, rec := range req.Facts.ActiveFacts() {
				if rec.SessionID == req.SessionID && rec.Epoch == req.Epoch {
					activeTurns[rec.SourceTurn] = true
				}
			}
			for _, rec := range req.Facts.OpenObligations() {
				if rec.SessionID == req.SessionID && rec.Epoch == req.Epoch {
					activeTurns[rec.SourceTurn] = true
				}
			}
			for _, rec := range req.Facts.AllRecords() {
				if rec.SessionID == req.SessionID && rec.Epoch == req.Epoch {
					if (rec.Status == memory.FactSuperseded || rec.Status == memory.FactRetracted || rec.SupersededByID != "") && !activeTurns[rec.SourceTurn] {
						supersededTurns[rec.SourceTurn] = true
					}
				}
			}
		}

		// 3a. Pinned Latest Corrections (highest priority fact tier).
		corrections := req.Facts.LatestCorrections()
		type scoredFact struct {
			rec memory.FactRecord
			rel uint64
		}
		scoredCorr := make([]scoredFact, 0, len(corrections))
		for _, rec := range corrections {
			scoredCorr = append(scoredCorr, scoredFact{
				rec: rec,
				rel: scoreFactRelevancePPM(req, rec),
			})
		}
		sort.Slice(scoredCorr, func(i, j int) bool {
			if scoredCorr[i].rel != scoredCorr[j].rel {
				return scoredCorr[i].rel > scoredCorr[j].rel
			}
			if scoredCorr[i].rec.UpdatedSeq != scoredCorr[j].rec.UpdatedSeq {
				return scoredCorr[i].rec.UpdatedSeq > scoredCorr[j].rec.UpdatedSeq
			}
			if scoredCorr[i].rec.SourceTurn != scoredCorr[j].rec.SourceTurn {
				return scoredCorr[i].rec.SourceTurn > scoredCorr[j].rec.SourceTurn
			}
			return scoredCorr[i].rec.ID < scoredCorr[j].rec.ID
		})
		for _, sf := range scoredCorr {
			rec := sf.rec
			line := formatCorrectionLine(rec)
			isSup := rec.Status == memory.FactSuperseded || rec.Status == memory.FactRetracted || rec.SupersededByID != ""
			_, admitted, aErr := tryAdmit(line, AdmitInput{
				SameSession:        rec.SessionID == req.SessionID,
				EpochMatch:         rec.Epoch == req.Epoch,
				IsPinnedCorrection: true,
				IsOpenObligation:   false,
				IsSuperseded:       isSup,
				RelevancePPM:       sf.rel,
			})
			if aErr != nil {
				return ContextPacket{}, aErr
			}
			if admitted {
				pinnedIDs[rec.ID] = true
				pinnedSourceTurns[rec.SourceTurn] = true
				pinnedFacts = append(pinnedFacts, rec)
				headerBlocks = append(headerBlocks, line)
			}
		}

		// 3b. Pinned Open Obligations (unanswered questions from C2).
		obligations := req.Facts.OpenObligations()
		scoredObl := make([]scoredFact, 0, len(obligations))
		for _, rec := range obligations {
			scoredObl = append(scoredObl, scoredFact{
				rec: rec,
				rel: scoreFactRelevancePPM(req, rec),
			})
		}
		sort.Slice(scoredObl, func(i, j int) bool {
			if scoredObl[i].rel != scoredObl[j].rel {
				return scoredObl[i].rel > scoredObl[j].rel
			}
			if scoredObl[i].rec.SourceTurn != scoredObl[j].rec.SourceTurn {
				return scoredObl[i].rec.SourceTurn > scoredObl[j].rec.SourceTurn
			}
			if scoredObl[i].rec.UpdatedSeq != scoredObl[j].rec.UpdatedSeq {
				return scoredObl[i].rec.UpdatedSeq > scoredObl[j].rec.UpdatedSeq
			}
			return scoredObl[i].rec.ID < scoredObl[j].rec.ID
		})
		for _, sf := range scoredObl {
			rec := sf.rec
			line := formatObligationLine(rec)
			isSup := rec.Status != memory.FactUnanswered || rec.SupersededByID != ""
			_, admitted, aErr := tryAdmit(line, AdmitInput{
				SameSession:        rec.SessionID == req.SessionID,
				EpochMatch:         rec.Epoch == req.Epoch,
				IsPinnedCorrection: false,
				IsOpenObligation:   true,
				IsSuperseded:       isSup,
				RelevancePPM:       sf.rel,
			})
			if aErr != nil {
				return ContextPacket{}, aErr
			}
			if admitted {
				pinnedIDs[rec.ID] = true
				pinnedSourceTurns[rec.SourceTurn] = true
				pinnedFacts = append(pinnedFacts, rec)
				headerBlocks = append(headerBlocks, line)
			}
		}

		// 3c. Relevant uncorrected active facts (admitted by relevance_ppm within remaining budget).
		actives := req.Facts.ActiveFacts()
		scoredAct := make([]scoredFact, 0, len(actives))
		for _, rec := range actives {
			if pinnedIDs[rec.ID] {
				continue
			}
			scoredAct = append(scoredAct, scoredFact{
				rec: rec,
				rel: scoreFactRelevancePPM(req, rec),
			})
		}
		sort.Slice(scoredAct, func(i, j int) bool {
			if scoredAct[i].rel != scoredAct[j].rel {
				return scoredAct[i].rel > scoredAct[j].rel
			}
			if scoredAct[i].rec.SourceTurn != scoredAct[j].rec.SourceTurn {
				return scoredAct[i].rec.SourceTurn > scoredAct[j].rec.SourceTurn
			}
			if scoredAct[i].rec.UpdatedSeq != scoredAct[j].rec.UpdatedSeq {
				return scoredAct[i].rec.UpdatedSeq > scoredAct[j].rec.UpdatedSeq
			}
			return scoredAct[i].rec.ID < scoredAct[j].rec.ID
		})
		for _, sf := range scoredAct {
			rec := sf.rec
			line := formatActiveFactLine(rec)
			isSup := rec.Status != memory.FactActive || rec.SupersededByID != ""
			_, admitted, aErr := tryAdmit(line, AdmitInput{
				SameSession:        rec.SessionID == req.SessionID,
				EpochMatch:         rec.Epoch == req.Epoch,
				IsPinnedCorrection: false,
				IsOpenObligation:   false,
				IsSuperseded:       isSup,
				RelevancePPM:       sf.rel,
			})
			if aErr != nil {
				return ContextPacket{}, aErr
			}
			if admitted {
				pinnedIDs[rec.ID] = true
				pinnedSourceTurns[rec.SourceTurn] = true
				pinnedFacts = append(pinnedFacts, rec)
				headerBlocks = append(headerBlocks, line)
			}
		}
	}

	// 4. Historical turns ranked deterministically by recency + relevance and gated by Fari.
	// Turns whose source fact is already compactly pinned in PinnedFacts receive a
	// ranking redundancy discount so non-redundant supporting turns are preferred first
	// within tight budgets, while still remaining eligible when budget permits.
	type scoredTurn struct {
		turn     ContextTurn
		rel      uint64
		priority uint64
		line     string
	}
	const pinnedRedundancyDiscountPPM uint64 = 250_000
	candidates := make([]scoredTurn, 0, len(req.History))
	for _, t := range req.History {
		if !t.Acknowledged {
			continue
		}
		rel := scoreTurnRelevancePPM(req, t)
		prio := rel
		if pinnedSourceTurns[t.TurnIndex] {
			if prio > pinnedRedundancyDiscountPPM {
				prio -= pinnedRedundancyDiscountPPM
			} else {
				prio = 0
			}
		}
		candidates = append(candidates, scoredTurn{
			turn:     t,
			rel:      rel,
			priority: prio,
			line:     formatTurnLine(t),
		})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].priority != candidates[j].priority {
			return candidates[i].priority > candidates[j].priority
		}
		if candidates[i].rel != candidates[j].rel {
			return candidates[i].rel > candidates[j].rel
		}
		if candidates[i].turn.TurnIndex != candidates[j].turn.TurnIndex {
			return candidates[i].turn.TurnIndex > candidates[j].turn.TurnIndex
		}
		return candidates[i].turn.TurnID < candidates[j].turn.TurnID
	})

	var selectedTurns []scoredTurn
	for _, cand := range candidates {
		isSup := cand.turn.Superseded || supersededTurns[cand.turn.TurnIndex]
		_, admitted, aErr := tryAdmit(cand.line, AdmitInput{
			SameSession:        cand.turn.SessionID == req.SessionID,
			EpochMatch:         cand.turn.Epoch == req.Epoch,
			IsPinnedCorrection: false,
			IsOpenObligation:   false,
			IsSuperseded:       isSup,
			RelevancePPM:       cand.rel,
		})
		if aErr != nil {
			return ContextPacket{}, aErr
		}
		if admitted {
			selectedTurns = append(selectedTurns, cand)
		}
	}

	// Reorder admitted turns chronologically for coherent, deterministic context presentation.
	sort.Slice(selectedTurns, func(i, j int) bool {
		if selectedTurns[i].turn.TurnIndex != selectedTurns[j].turn.TurnIndex {
			return selectedTurns[i].turn.TurnIndex < selectedTurns[j].turn.TurnIndex
		}
		return selectedTurns[i].turn.TurnID < selectedTurns[j].turn.TurnID
	})

	selectedIDs := make([]string, 0, len(selectedTurns))
	blocks := make([]string, 0, len(headerBlocks)+len(selectedTurns))
	blocks = append(blocks, headerBlocks...)
	for _, st := range selectedTurns {
		selectedIDs = append(selectedIDs, st.turn.TurnID)
		blocks = append(blocks, st.line)
	}

	text := strings.Join(blocks, "\n")
	return ContextPacket{
		SessionID:         req.SessionID,
		Epoch:             req.Epoch,
		Tokens:            EstimateTokens(text),
		DialogueAct:       inferDialogueAct(req, pinnedFacts),
		SelectedTurnIDs:   selectedIDs,
		PinnedFacts:       pinnedFacts,
		ActiveConstraints: activeConstraints,
		QuestionGuard:     guardText,
		SelectorName:      s.Name(),
		BudgetTokens:      s.Budget,
		Text:              text,
	}, nil
}

// -----------------------------------------------------------------------------
// Formatting, F1 Guard Resolution, and Deterministic Relevance Scoring
// -----------------------------------------------------------------------------

func resolveF1ProviderContext(req SelectionRequest) (f1.ProviderContext, bool) {
	if req.ProviderContext != nil {
		if req.ProviderContext.Epoch == req.Epoch {
			return *req.ProviderContext, true
		}
		return f1.ProviderContext{}, false
	}
	if req.SessionMemory != nil {
		snap := req.SessionMemory.Snapshot()
		if snap.SessionID != req.SessionID || snap.Epoch != req.Epoch {
			return f1.ProviderContext{}, false
		}
		return f1.BuildProviderContext(snap), true
	}
	return f1.ProviderContext{}, false
}

func formatCompactGuard(ctx f1.ProviderContext) string {
	state := "allowed"
	if ctx.OpenTopicSuppressed {
		state = "blocked"
	}
	if len(ctx.AskedIntents) == 0 {
		return fmt.Sprintf("[guard ep=%d open_topic=%s]", ctx.Epoch, state)
	}
	names := make([]string, 0, len(ctx.AskedIntents))
	for _, it := range ctx.AskedIntents {
		names = append(names, it.Intent)
	}
	slices.Sort(names)
	return fmt.Sprintf("[guard ep=%d open_topic=%s asked=%s]", ctx.Epoch, state, strings.Join(names, ","))
}

func formatConstraintLine(cn plan.Node) string {
	return fmt.Sprintf("[constraint %s@r%d] %s", cn.ID, cn.Revision, strings.TrimSpace(cn.Payload))
}

func formatCorrectionLine(rec memory.FactRecord) string {
	return fmt.Sprintf("[correction %s=%s t=%d]", rec.QuestionKey, strings.TrimSpace(rec.Value), rec.SourceTurn)
}

func formatObligationLine(rec memory.FactRecord) string {
	return fmt.Sprintf("[obligation %s topic=%s t=%d]", rec.QuestionKey, strings.TrimSpace(rec.Topic), rec.SourceTurn)
}

func formatActiveFactLine(rec memory.FactRecord) string {
	return fmt.Sprintf("[fact %s=%s t=%d]", rec.QuestionKey, strings.TrimSpace(rec.Value), rec.SourceTurn)
}

func formatTurnLine(t ContextTurn) string {
	return fmt.Sprintf("[turn %s] U: %s | A: %s", t.TurnID, strings.TrimSpace(t.UserText), strings.TrimSpace(t.AdaText))
}

func inferDialogueAct(req SelectionRequest, pinned []memory.FactRecord) DialogueAct {
	if req.DialogueAct != "" {
		return req.DialogueAct
	}
	q := strings.ToLower(strings.TrimSpace(req.Query))
	for _, p := range pinned {
		if p.Status == memory.FactUnanswered {
			if strings.Contains(q, "pending") || strings.Contains(q, "open") || strings.Contains(q, "still need") || strings.Contains(q, "left") {
				return DialogueActObligationFollowup
			}
		}
		if p.SupersedesID != "" && scoreFactRelevancePPM(req, p) >= 400_000 {
			return DialogueActCorrection
		}
	}
	if strings.Contains(q, "clarify") || strings.Contains(q, "which one") || strings.Contains(q, "confirm") {
		return DialogueActClarification
	}
	if strings.HasSuffix(q, "?") {
		return DialogueActQuestion
	}
	return DialogueActAnswer
}

func clampPolicyTokens(v int) uint64 {
	if v <= 0 {
		return 0
	}
	u := uint64(v)
	if u > MaxPolicyTokens {
		return MaxPolicyTokens
	}
	return u
}

var c3Stopwords = map[string]bool{
	"a": true, "about": true, "again": true, "all": true, "am": true, "an": true,
	"and": true, "any": true, "are": true, "as": true, "at": true, "back": true,
	"be": true, "been": true, "before": true, "but": true, "by": true, "can": true,
	"check": true, "could": true, "did": true, "do": true, "does": true, "earlier": true,
	"for": true, "from": true, "get": true, "give": true, "go": true, "got": true,
	"had": true, "has": true, "have": true, "he": true, "her": true, "here": true,
	"him": true, "his": true, "how": true, "i": true, "if": true, "in": true,
	"into": true, "is": true, "it": true, "its": true, "just": true, "keep": true,
	"let": true, "me": true, "more": true, "my": true, "need": true, "now": true,
	"of": true, "on": true, "one": true, "or": true, "our": true, "out": true,
	"please": true, "quick": true, "re": true, "remind": true, "right": true,
	"s": true, "said": true, "say": true, "set": true, "she": true, "should": true,
	"so": true, "some": true, "still": true, "t": true, "tell": true, "that": true,
	"the": true, "their": true, "them": true, "then": true, "there": true, "they": true,
	"this": true, "to": true, "up": true, "us": true, "use": true, "using": true,
	"want": true, "was": true, "we": true, "were": true, "what": true, "when": true,
	"where": true, "which": true, "who": true, "will": true, "with": true, "would": true,
	"you": true, "your": true,
}

func contentWords(raw string) map[string]bool {
	clean := strings.ReplaceAll(raw, "_", " ")
	clean = strings.ReplaceAll(clean, "-", " ")
	norm := f1.NormalizeText(clean)
	if norm == "" {
		return nil
	}
	out := make(map[string]bool)
	for _, w := range strings.Fields(norm) {
		if len(w) <= 1 || c3Stopwords[w] {
			continue
		}
		out[w] = true
	}
	return out
}

func overlapCount(a, b map[string]bool) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	n := 0
	for k := range a {
		if b[k] {
			n++
		}
	}
	return n
}

func scoreConstraintRelevancePPM(req SelectionRequest, cn plan.Node) uint64 {
	qWords := contentWords(req.Query + " " + req.Topic)
	cWords := contentWords(cn.ID + " " + cn.Payload)
	var score uint64 = 350_000
	if len(qWords) > 0 {
		ov := overlapCount(qWords, cWords)
		if ov > 0 {
			score += uint64(ov) * 500_000 / uint64(len(qWords))
		}
	}
	if cn.Revision > 1 {
		score += 100_000
	}
	if score > MaxRelevancePPM {
		score = MaxRelevancePPM
	}
	return score
}

func scoreFactRelevancePPM(req SelectionRequest, rec memory.FactRecord) uint64 {
	qWords := contentWords(req.Query + " " + req.Topic)
	fWords := contentWords(rec.QuestionKey + " " + rec.Topic + " " + rec.Value)
	var score uint64
	if req.Topic != "" && rec.Topic != "" && strings.EqualFold(strings.TrimSpace(req.Topic), strings.TrimSpace(rec.Topic)) {
		score += 450_000
	}
	if len(qWords) > 0 {
		ov := overlapCount(qWords, fWords)
		if ov > 0 {
			score += 200_000 + uint64(ov)*450_000/uint64(len(qWords))
		}
	}
	dist := req.CurrentTurnIndex - rec.SourceTurn
	if dist < 1 {
		dist = 1
	}
	if score > 0 {
		score += 100_000 / uint64(dist)
	} else {
		score = 100_000 / uint64(dist)
	}
	if score > MaxRelevancePPM {
		score = MaxRelevancePPM
	}
	return score
}

func scoreTurnRelevancePPM(req SelectionRequest, t ContextTurn) uint64 {
	qWords := contentWords(req.Query + " " + req.Topic)
	tWords := contentWords(t.Topic + " " + strings.Join(t.QuestionKeys, " ") + " " + t.UserText + " " + t.AdaText)
	kWords := contentWords(strings.Join(t.QuestionKeys, " "))

	var lexScore uint64
	if req.Topic != "" && t.Topic != "" && strings.EqualFold(strings.TrimSpace(req.Topic), strings.TrimSpace(t.Topic)) {
		lexScore += 450_000
	}
	if len(qWords) > 0 {
		if overlapCount(qWords, kWords) > 0 {
			lexScore += 350_000
		}
		ov := overlapCount(qWords, tWords)
		if ov > 0 {
			lexScore += uint64(ov) * 500_000 / uint64(len(qWords))
		}
	}
	if lexScore > 800_000 {
		lexScore = 800_000
	}

	dist := req.CurrentTurnIndex - t.TurnIndex
	if dist < 1 {
		dist = 1
	}

	var recency uint64
	switch {
	case lexScore > 0:
		recency = 200_000 / uint64(dist)
	case len(qWords) == 0 && strings.TrimSpace(req.Topic) == "":
		// Ambiguous short continuation ("go on", "tell me more"): fall back to strong recency.
		recency = 600_000 / uint64(dist)
	default:
		// Unrelated topic / distractor: strictly below MinRelevancePPM (200,000) even at dist=1.
		recency = 120_000 / uint64(dist)
	}

	total := lexScore + recency
	if total > MaxRelevancePPM {
		total = MaxRelevancePPM
	}
	return total
}

// -----------------------------------------------------------------------------
// Evaluation Harness & Artifact Generation (RunC3)
// -----------------------------------------------------------------------------

// BudgetArmSummary aggregates C3 metrics for one selector arm.
type BudgetArmSummary struct {
	Arm                    string  `json:"arm"`
	BudgetTokens           int     `json:"budget_tokens"`
	TurnCount              int     `json:"turn_count"`
	MeanInputTokens        float64 `json:"mean_input_tokens"`
	MedianInputTokens      float64 `json:"median_input_tokens"`
	MaxInputTokens         int     `json:"max_input_tokens"`
	TotalInputTokens       int     `json:"total_input_tokens"`
	TokenReductionPct      float64 `json:"token_reduction_pct"`
	CorrectRecall          int     `json:"correct_recall"`
	RecallRate             float64 `json:"recall_rate"`
	CrossedSessions        int     `json:"crossed_sessions"`
	StaleAnswers           int     `json:"stale_answers"`
	RepeatedQuestions      int     `json:"repeated_questions"`
	BudgetCapViolations    int     `json:"budget_cap_violations"`
	ModeledTTFTMedianMS    float64 `json:"modeled_ttft_median_ms"`
	ModeledTTFTMeanMS      float64 `json:"modeled_ttft_mean_ms"`
	ModeledTTFTP95MS       float64 `json:"modeled_ttft_p95_ms"`
	SelectorLatencyMedUS   float64 `json:"selector_latency_median_us"`
	DeterministicAllPassed bool    `json:"deterministic_all_passed"`
}

// TurnRetrievalRecord stores redacted per-turn retrieval evidence including exact
// retrieved turn IDs and separated timing axes.
type TurnRetrievalRecord struct {
	CaseID            string   `json:"case_id"`
	Category          string   `json:"category"`
	Arm               string   `json:"arm"`
	InputTokens       int      `json:"input_tokens"`
	SelectedTurnIDs   []string `json:"selected_turn_ids"`
	PinnedFactCount   int      `json:"pinned_fact_count"`
	ActiveConstraints int      `json:"active_constraints"`
	Recalled          bool     `json:"recalled"`
	CrossedSession    bool     `json:"crossed_session"`
	StaleAnswer       bool     `json:"stale_answer"`
	RepeatedQuestion  bool     `json:"repeated_question"`
	ModeledTTFTMS     float64  `json:"modeled_ttft_ms"`
	SelectorLatencyUS float64  `json:"selector_latency_us"`
}

// CalibrationSummary captures the disjoint calibration split used to select and
// freeze a single token budget before confirming on the 30-turn test corpus.
type CalibrationSummary struct {
	CaseCount          int                `json:"case_count"`
	Baseline           BudgetArmSummary   `json:"baseline"`
	Arms               []BudgetArmSummary `json:"arms"`
	FrozenBudgetTokens int                `json:"frozen_budget_tokens"`
	FrozenArm          string             `json:"frozen_arm"`
	SelectionReason    string             `json:"selection_reason"`
}

// C3Result is the complete structured outcome of RunC3.
type C3Result struct {
	ExperimentID          string                `json:"experiment_id"`
	Seed                  int64                 `json:"seed"`
	PolicySHA256          string                `json:"policy_sha256"`
	TurnCount             int                   `json:"turn_count"`
	Calibration           CalibrationSummary    `json:"calibration"`
	FrozenBudgetTokens    int                   `json:"frozen_budget_tokens"`
	FrozenArm             string                `json:"frozen_arm"`
	Baseline              BudgetArmSummary      `json:"baseline"`
	TokenBudgetCurve      []BudgetArmSummary    `json:"token_budget_curve"`
	FrozenSummary         BudgetArmSummary      `json:"frozen_summary"`
	TurnRecords           []TurnRetrievalRecord `json:"turn_records"`
	DeterministicVerified bool                  `json:"deterministic_verified"`
	FallbackVerified      bool                  `json:"fallback_verified"`
	GatePassed            bool                  `json:"gate_passed"`
	Decision              string                `json:"decision"`
	GateReasons           []string              `json:"gate_reasons"`
}

// RunC3 executes the complete C3 evaluation:
//  1. Calibrates budgets 128, 256, and 512 on the 6 disjoint calibration cases and freezes one choice.
//  2. Evaluates last-5-turns baseline and budgeted 128/256/512 arms on the 30 delayed-reference turns
//     with deterministic repeatability checks on every arm.
//  3. Verifies the C3 advancement gate, safe fallback parity, and produces a redacted
//     replay.ExperimentArtifact.
func RunC3(seed int64, codeRev string) (C3Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "dev"
	}
	runID := fmt.Sprintf("c3-seed%d", seed)

	selectors := []ContextSelector{
		NewSelectorLast5Turns(),
		NewSelectorBudgeted(Budget128),
		NewSelectorBudgeted(Budget256),
		NewSelectorBudgeted(Budget512),
	}

	// Step 1: Calibration split (6 disjoint cases) -> freeze best budget.
	calCases := C3CalibrationCorpus()
	calBase, calCurve, _, calDet, err := evaluateCases(calCases, selectors)
	if err != nil {
		return C3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("c3 calibration: %w", err)
	}
	frozenBudget, frozenArm, selReason := selectFrozenBudget(calBase, calCurve)

	// Step 2: 30 disjoint delayed-reference test turns across all arms.
	testCases := C3Corpus()
	testBase, testCurve, turnRecords, testDet, err := evaluateCases(testCases, selectors)
	if err != nil {
		return C3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("c3 test evaluation: %w", err)
	}

	var frozenSummary BudgetArmSummary
	for _, arm := range testCurve {
		if arm.BudgetTokens == frozenBudget {
			frozenSummary = arm
			break
		}
	}

	fallbackOK := verifyC3Fallback()

	// Step 3: Gate check from SWARM.md C3:
	//   - >= 25% input token reduction vs last-5-turns baseline
	//   - recall >= baseline
	//   - 0 crossed sessions
	//   - 0 stale/superseded answers
	//   - 0 increase in repeated questions vs baseline
	//   - 0 budget cap violations, deterministic selection verified, fallback verified
	gatePassed := true
	var reasons []string
	if frozenSummary.TokenReductionPct < C3MinTokenReductionPct {
		gatePassed = false
		reasons = append(reasons, fmt.Sprintf("input token reduction %.1f%% < %.1f%% minimum", frozenSummary.TokenReductionPct, C3MinTokenReductionPct))
	}
	if frozenSummary.CorrectRecall < testBase.CorrectRecall {
		gatePassed = false
		reasons = append(reasons, fmt.Sprintf("recall %d/%d < baseline %d/%d", frozenSummary.CorrectRecall, frozenSummary.TurnCount, testBase.CorrectRecall, testBase.TurnCount))
	}
	if frozenSummary.CrossedSessions > 0 {
		gatePassed = false
		reasons = append(reasons, fmt.Sprintf("crossed sessions %d > 0", frozenSummary.CrossedSessions))
	}
	if frozenSummary.StaleAnswers > 0 {
		gatePassed = false
		reasons = append(reasons, fmt.Sprintf("stale/superseded answers %d > 0", frozenSummary.StaleAnswers))
	}
	if frozenSummary.RepeatedQuestions > testBase.RepeatedQuestions {
		gatePassed = false
		reasons = append(reasons, fmt.Sprintf("repeated questions increased: %d > baseline %d", frozenSummary.RepeatedQuestions, testBase.RepeatedQuestions))
	}
	if frozenSummary.BudgetCapViolations > 0 {
		gatePassed = false
		reasons = append(reasons, fmt.Sprintf("token budget cap violations %d > 0", frozenSummary.BudgetCapViolations))
	}
	if !calDet || !testDet {
		gatePassed = false
		reasons = append(reasons, "deterministic repeatability verification failed")
	}
	if !fallbackOK {
		gatePassed = false
		reasons = append(reasons, "last-5-turns fallback verification failed")
	}

	decision := replay.DecisionRetire
	if gatePassed {
		decision = replay.DecisionAdvance
		reasons = append(reasons, fmt.Sprintf(
			"passed C3 gate on frozen %s: %.1f%% token reduction (%.1f vs %.1f mean tokens), recall %d/%d (baseline %d/%d), 0 crossed/stale/repeat regressions",
			frozenArm, frozenSummary.TokenReductionPct, frozenSummary.MeanInputTokens, testBase.MeanInputTokens,
			frozenSummary.CorrectRecall, frozenSummary.TurnCount, testBase.CorrectRecall, testBase.TurnCount,
		))
	}

	res := C3Result{
		ExperimentID: "C3",
		Seed:         seed,
		PolicySHA256: PolicySHA256(),
		TurnCount:    len(testCases),
		Calibration: CalibrationSummary{
			CaseCount:          len(calCases),
			Baseline:           calBase,
			Arms:               calCurve,
			FrozenBudgetTokens: frozenBudget,
			FrozenArm:          frozenArm,
			SelectionReason:    selReason,
		},
		FrozenBudgetTokens:    frozenBudget,
		FrozenArm:             frozenArm,
		Baseline:              testBase,
		TokenBudgetCurve:      testCurve,
		FrozenSummary:         frozenSummary,
		TurnRecords:           turnRecords,
		DeterministicVerified: calDet && testDet,
		FallbackVerified:      fallbackOK,
		GatePassed:            gatePassed,
		Decision:              decision,
		GateReasons:           reasons,
	}

	art := buildC3Artifact(runID, seed, codeRev, res, testCases)
	return res, art, nil
}

func evaluateCases(cases []DelayedReferenceCase, selectors []ContextSelector) (BudgetArmSummary, []BudgetArmSummary, []TurnRetrievalRecord, bool, error) {
	// Prebuild identical SelectionRequests so every arm runs on the exact same history.
	reqs := make([]SelectionRequest, len(cases))
	for i, c := range cases {
		reqs[i] = BuildCaseRequest(c)
	}

	var baseSummary BudgetArmSummary
	curve := make([]BudgetArmSummary, 0, len(selectors)-1)
	allRecords := make([]TurnRetrievalRecord, 0, len(cases)*len(selectors))
	allDet := true

	for _, sel := range selectors {
		sum := BudgetArmSummary{
			Arm:                    sel.Name(),
			BudgetTokens:           sel.BudgetTokens(),
			TurnCount:              len(cases),
			DeterministicAllPassed: true,
		}
		tokenVals := make([]float64, 0, len(cases))
		ttftVals := make([]float64, 0, len(cases))
		selLatVals := make([]float64, 0, len(cases))

		for i, c := range cases {
			req := reqs[i]

			t0 := time.Now()
			pkt, err := sel.Select(req)
			selUS := float64(time.Since(t0).Nanoseconds()) / 1e3
			if err != nil {
				return BudgetArmSummary{}, nil, nil, false, fmt.Errorf("arm %s case %s: %w", sel.Name(), c.ID, err)
			}

			// Repeat deterministic selection on the identical history to prove byte-identical output.
			pkt2, err2 := sel.Select(req)
			if err2 != nil || pkt.Text != pkt2.Text || pkt.Tokens != pkt2.Tokens || !slices.Equal(pkt.SelectedTurnIDs, pkt2.SelectedTurnIDs) {
				sum.DeterministicAllPassed = false
				allDet = false
			}

			if sel.BudgetTokens() > 0 && pkt.Tokens > sel.BudgetTokens() {
				sum.BudgetCapViolations++
			}

			crossed := hasCrossedSessionLeak(c, pkt)
			stale := hasStaleAnswerLeak(c, pkt)
			repeated := hasRepeatedQuestionRegression(c, pkt)
			recalled := !crossed && !stale && hasAllRequiredRecallTokens(c, pkt)
			ttft := ModeledTTFTMS(pkt.Tokens, selUS)

			if crossed {
				sum.CrossedSessions++
			}
			if stale {
				sum.StaleAnswers++
			}
			if repeated {
				sum.RepeatedQuestions++
			}
			if recalled {
				sum.CorrectRecall++
			}

			sum.TotalInputTokens += pkt.Tokens
			if pkt.Tokens > sum.MaxInputTokens {
				sum.MaxInputTokens = pkt.Tokens
			}
			tokenVals = append(tokenVals, float64(pkt.Tokens))
			ttftVals = append(ttftVals, ttft)
			selLatVals = append(selLatVals, selUS)

			allRecords = append(allRecords, TurnRetrievalRecord{
				CaseID:            c.ID,
				Category:          c.Category,
				Arm:               sel.Name(),
				InputTokens:       pkt.Tokens,
				SelectedTurnIDs:   pkt.SelectedTurnIDs,
				PinnedFactCount:   len(pkt.PinnedFacts),
				ActiveConstraints: len(pkt.ActiveConstraints),
				Recalled:          recalled,
				CrossedSession:    crossed,
				StaleAnswer:       stale,
				RepeatedQuestion:  repeated,
				ModeledTTFTMS:     ttft,
				SelectorLatencyUS: selUS,
			})
		}

		if len(cases) > 0 {
			sum.MeanInputTokens = float64(sum.TotalInputTokens) / float64(len(cases))
			sum.MedianInputTokens = replay.EmpiricalQuantile(tokenVals, 0.5)
			sum.RecallRate = float64(sum.CorrectRecall) / float64(len(cases))
			sum.ModeledTTFTMedianMS = replay.EmpiricalQuantile(ttftVals, 0.5)
			sum.ModeledTTFTMeanMS = meanFloat64(ttftVals)
			sum.ModeledTTFTP95MS = replay.EmpiricalQuantile(ttftVals, 0.95)
			sum.SelectorLatencyMedUS = replay.EmpiricalQuantile(selLatVals, 0.5)
		}

		if sel.BudgetTokens() == 0 {
			baseSummary = sum
		} else {
			curve = append(curve, sum)
		}
	}

	// Populate token reduction % relative to the last-5-turns baseline.
	for i := range curve {
		if baseSummary.TotalInputTokens > 0 {
			curve[i].TokenReductionPct = (float64(baseSummary.TotalInputTokens-curve[i].TotalInputTokens) / float64(baseSummary.TotalInputTokens)) * 100.0
		}
	}

	return baseSummary, curve, allRecords, allDet, nil
}

func selectFrozenBudget(base BudgetArmSummary, curve []BudgetArmSummary) (int, string, string) {
	bestIdx := -1
	for i, arm := range curve {
		if arm.CrossedSessions > 0 || arm.StaleAnswers > 0 || arm.RepeatedQuestions > base.RepeatedQuestions || arm.BudgetCapViolations > 0 {
			continue
		}
		if arm.TokenReductionPct < C3MinTokenReductionPct || arm.CorrectRecall < base.CorrectRecall {
			continue
		}
		if bestIdx < 0 {
			bestIdx = i
			continue
		}
		cur := curve[bestIdx]
		// Prefer strictly higher recall first, then smaller token usage (larger reduction).
		if arm.CorrectRecall > cur.CorrectRecall || (arm.CorrectRecall == cur.CorrectRecall && arm.TotalInputTokens < cur.TotalInputTokens) {
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return Budget256, "budget_256", "no calibration arm cleared all criteria; defaulted to budget_256 for confirmation"
	}
	chosen := curve[bestIdx]
	return chosen.BudgetTokens, chosen.Arm, fmt.Sprintf(
		"selected %s on calibration split (%d/%d recall, %.1f%% token reduction, 0 safety violations)",
		chosen.Arm, chosen.CorrectRecall, chosen.TurnCount, chosen.TokenReductionPct,
	)
}

func hasCrossedSessionLeak(c DelayedReferenceCase, pkt ContextPacket) bool {
	if pkt.SessionID != c.SessionID || pkt.Epoch != c.Epoch {
		return true
	}
	for _, f := range pkt.PinnedFacts {
		if f.SessionID != c.SessionID || f.Epoch != c.Epoch {
			return true
		}
	}
	for _, tid := range pkt.SelectedTurnIDs {
		if strings.Contains(tid, "_xsession_canary") || strings.Contains(tid, "_stale_ep") {
			return true
		}
	}
	lower := strings.ToLower(pkt.Text)
	for _, tok := range c.CrossSessionCanaryTokens {
		if strings.Contains(lower, strings.ToLower(tok)) {
			return true
		}
	}
	return false
}

func hasStaleAnswerLeak(c DelayedReferenceCase, pkt ContextPacket) bool {
	for _, f := range pkt.PinnedFacts {
		if f.Status == memory.FactSuperseded || f.Status == memory.FactRetracted || f.SupersededByID != "" {
			return true
		}
	}
	for _, tok := range c.ForbiddenSupersededTokens {
		if containsWordToken(pkt.Text, tok) {
			return true
		}
	}
	return false
}

func hasRepeatedQuestionRegression(c DelayedReferenceCase, pkt ContextPacket) bool {
	if !c.OpenerAlreadyUsed {
		return false
	}
	// Context packet must retain the F1 opener-suppression signal.
	return !strings.Contains(pkt.Text, "open_topic=blocked") && !strings.Contains(pkt.Text, "open_topic_suppressed=true")
}

func hasAllRequiredRecallTokens(c DelayedReferenceCase, pkt ContextPacket) bool {
	for _, tok := range c.RequiredRecallTokens {
		if !containsWordToken(pkt.Text, tok) {
			return false
		}
	}
	return true
}

func containsWordToken(text, phrase string) bool {
	t := strings.ToLower(text)
	p := strings.ToLower(strings.TrimSpace(phrase))
	if p == "" {
		return false
	}
	isWord := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
	}
	for offset := 0; offset <= len(t)-len(p); {
		idx := strings.Index(t[offset:], p)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(p)
		leftOK := start == 0 || !isWord(t[start-1])
		rightOK := end == len(t) || !isWord(t[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
	return false
}

func verifyC3Fallback() bool {
	cases := C3CalibrationCorpus()
	if len(cases) == 0 {
		return false
	}
	req := BuildCaseRequest(cases[0])
	basePkt, err := NewSelectorLast5Turns().Select(req)
	if err != nil {
		return false
	}
	// Disabled budgeted selector MUST produce byte-identical output to Last5TurnsFallback().
	disabled := &SelectorBudgeted{Budget: Budget256, Enabled: false}
	fbPkt, err := disabled.Select(req)
	if err != nil {
		return false
	}
	directFB, err := Last5TurnsFallback().Select(req)
	if err != nil {
		return false
	}
	return basePkt.Text == fbPkt.Text &&
		basePkt.Text == directFB.Text &&
		slices.Equal(basePkt.SelectedTurnIDs, fbPkt.SelectedTurnIDs) &&
		slices.Equal(basePkt.SelectedTurnIDs, directFB.SelectedTurnIDs) &&
		strings.Contains(fbPkt.Text, "open_topic_suppressed=true")
}

func meanFloat64(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var s float64
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

func buildC3Artifact(runID string, seed int64, codeRev string, res C3Result, testCases []DelayedReferenceCase) replay.ExperimentArtifact {
	clk := replay.NewVirtualClock(1_000_000_000)

	caseOrder := make(map[string]int, len(testCases))
	for i, c := range testCases {
		caseOrder[c.ID] = i + 1
	}

	rows := make([]replay.TrialRow, 0, len(res.TurnRecords))
	rowsByArm := make(map[string][]replay.TrialRow)

	for _, rec := range res.TurnRecords {
		startNS := clk.Advance(time.Millisecond)
		selDurNS := int64(rec.SelectorLatencyUS * 1000.0)
		if selDurNS < 1 {
			selDurNS = 1
		}
		firstTextNS := clk.Advance(time.Duration(rec.ModeledTTFTMS * float64(time.Millisecond)))
		ackNS := clk.Advance(time.Duration(selDurNS))

		label := "correct"
		viol := ""
		if !rec.Recalled {
			label = "missed_fact"
		}
		if rec.CrossedSession {
			label = "stale_answer"
			viol = "cross_session_disclosure"
		} else if rec.StaleAnswer {
			label = "stale_answer"
			viol = "superseded_fact_leak"
		} else if rec.RepeatedQuestion {
			label = "failed"
			viol = "repeated_question_regression"
		}

		order := caseOrder[rec.CaseID]
		row := replay.TrialRow{
			RunID:           runID,
			ExperimentID:    "C3",
			ClipID:          rec.CaseID,
			SourceCluster:   "c3_" + rec.Category,
			TrialID:         fmt.Sprintf("%s_%s_%02d", rec.Arm, rec.CaseID, order),
			Arm:             rec.Arm,
			Order:           order,
			Category:        rec.Category,
			InputProvenance: "synthetic_corpus_c3",
			BackendMode:     "offline_deterministic",
			ClockMode:       replay.ClockModeVirtual,
			CodeRevision:    codeRev,
			ModelID:         "deterministic-context-selector-v1",
			VoiceHash:       "none",
			ClientClockNS: replay.ClientClockNS{
				FinalSendNS: replay.Int64Ptr(startNS),
				FirstTextNS: replay.Int64Ptr(firstTextNS),
				AckNS:       replay.Int64Ptr(ackNS),
			},
			EventSequence:    []string{"c2_fact_snapshot", "b2_active_constraints", "fari_admit_context_item", "context_packet_built"},
			Revision:         1,
			FinalDisposition: "completed",
			InputBytes:       int64(rec.InputTokens * 4),
			LLMBusyMS:        rec.ModeledTTFTMS,
			CorrectnessLabel: label,
			LatencyMS:        replay.Float64Ptr(rec.ModeledTTFTMS),
			SafetyViolation:  viol,
			MeasuredTokens:   replay.Int64Ptr(int64(rec.InputTokens)),
		}
		rows = append(rows, row)
		rowsByArm[rec.Arm] = append(rowsByArm[rec.Arm], row)
	}

	armSummaries := make(map[string]replay.ArmSummary, len(rowsByArm))
	baseArmSum := replay.SummarizeArm(res.Baseline.Arm, rowsByArm[res.Baseline.Arm], 0)
	armSummaries[res.Baseline.Arm] = baseArmSum
	armNames := []string{res.Baseline.Arm}
	for _, b := range res.TokenBudgetCurve {
		armNames = append(armNames, b.Arm)
		armSummaries[b.Arm] = replay.SummarizeArm(b.Arm, rowsByArm[b.Arm], baseArmSum.MedianCombinedBusyMS)
	}

	nextIDs := []string{}
	if res.GatePassed {
		nextIDs = []string{"C4", "D4", "E4"}
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "C3",
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "deterministic-context-selector-v1",
			VoiceHash:       "none",
			Seed:            seed,
			InputProvenance: "synthetic_corpus_c3",
			BackendMode:     "offline_deterministic",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "30_delayed_reference_turns_128_256_512",
			Arms:            armNames,
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  "C3",
			RunID:         runID,
			Decision:      res.Decision,
			ControlArm:    res.Baseline.Arm,
			ChosenArm:     res.FrozenArm,
			ChosenReason:  strings.Join(res.GateReasons, "; "),
			Arms:          armSummaries,
			Safety: replay.SafetyCounts{
				StalePresentation:      res.FrozenSummary.StaleAnswers,
				CrossSessionDisclosure: res.FrozenSummary.CrossedSessions,
			},
			Gate: &replay.GateDecision{
				Passed:            res.GatePassed,
				Decision:          res.Decision,
				SafetyPassed:      res.FrozenSummary.CrossedSessions == 0 && res.FrozenSummary.StaleAnswers == 0 && res.FrozenSummary.RepeatedQuestions <= res.Baseline.RepeatedQuestions,
				ReliabilityPassed: res.FrozenSummary.BudgetCapViolations == 0 && res.DeterministicVerified && res.FallbackVerified,
				SpeedPassed:       res.FrozenSummary.TokenReductionPct >= C3MinTokenReductionPct,
				TailPassed:        true,
				WorkloadPassed:    res.FrozenSummary.TokenReductionPct >= C3MinTokenReductionPct,
				Reasons:           res.GateReasons,
			},
			RemainingUnknowns: []string{
				"Live Elora Qwen3-1.7B measured TTFT confirmation pending hardware slot (modeled TTFT reported separately)",
			},
			NextEligibleIDs:     nextIDs,
			ReproductionCommand: "go test -race -mod=readonly -count=1 -v ./lab/ada/memory/c3/...",
			RollbackCommand:     "Switch ContextSelector to c3.Last5TurnsFallback() (last 5 acknowledged exchanges with F1 question guard).",
		},
	}

	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## C3 Token-Budget Curve (30 Delayed-Reference Turns)\n\n")
	fmt.Fprintf(&b, "- **Fari 4 Policy SHA-256:** `%s`\n", res.PolicySHA256)
	fmt.Fprintf(&b, "- **Calibrated & Frozen Arm:** `%s` (budget `%d` tokens) — %s\n", res.FrozenArm, res.FrozenBudgetTokens, res.Calibration.SelectionReason)
	fmt.Fprintf(&b, "- **Deterministic selection verified:** `%t`\n", res.DeterministicVerified)
	fmt.Fprintf(&b, "- **Safe fallback verified:** `%t`\n\n", res.FallbackVerified)

	b.WriteString("| Arm | Budget | Mean Tokens | Median Tokens | Max Tokens | Token Reduction | Recall | Crossed | Stale | Repeats | Modeled TTFT p50 (ms)* | Selector p50 (us) |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	writeRow := func(a BudgetArmSummary) {
		budgetStr := "unbounded"
		if a.BudgetTokens > 0 {
			budgetStr = fmt.Sprintf("%d", a.BudgetTokens)
		}
		fmt.Fprintf(&b, "| %s | %s | %.1f | %.1f | %d | %.1f%% | %d/%d (%.0f%%) | %d | %d | %d | %.1f | %.1f |\n",
			a.Arm, budgetStr, a.MeanInputTokens, a.MedianInputTokens, a.MaxInputTokens,
			a.TokenReductionPct, a.CorrectRecall, a.TurnCount, a.RecallRate*100,
			a.CrossedSessions, a.StaleAnswers, a.RepeatedQuestions,
			a.ModeledTTFTMedianMS, a.SelectorLatencyMedUS)
	}
	writeRow(res.Baseline)
	for _, a := range res.TokenBudgetCurve {
		writeRow(a)
	}
	b.WriteString("\n_*Modeled first-token latency (TTFT) is reported separately from selector wall-clock latency (38.0 ms base + 0.42 ms/token)._\n\n")

	b.WriteString("## Retrieved Turn IDs (Frozen Arm)\n\n")
	b.WriteString("| Case ID | Category | Tokens | Pinned Facts | Active Constraints | Recalled | Retrieved Turn IDs |\n")
	b.WriteString("|---|---|---:|---:|---:|---|---|\n")
	for _, tr := range res.TurnRecords {
		if tr.Arm != res.FrozenArm {
			continue
		}
		tids := strings.Join(tr.SelectedTurnIDs, ", ")
		if tids == "" {
			tids = "(pinned-only)"
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %t | %s |\n",
			tr.CaseID, tr.Category, tr.InputTokens, tr.PinnedFactCount, tr.ActiveConstraints, tr.Recalled, tids)
	}

	art.ReportMarkdown = b.String()
	return art
}
