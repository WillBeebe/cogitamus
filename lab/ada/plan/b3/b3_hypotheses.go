package b3

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/plan"
)

const (
	// B3ExperimentID is the canonical SWARM.md experiment identifier for B3.
	B3ExperimentID = "B3"

	// MaxLLMSlots enforces the SWARM.md B3 single text inference slot invariant.
	MaxLLMSlots = 1

	// B3CorpusCount is the SWARM.md required held-out ambiguous prefix count (40).
	B3CorpusCount = 40

	// ArmSingleDraft is the control arm: single speculative draft assuming stop.
	ArmSingleDraft = "single_draft"

	// ArmDefer is the conservative fallback arm: defer all work until final evidence.
	ArmDefer = "defer"

	// ArmDualSketch is the B3 treatment arm: two bounded nonverbal DAG intent
	// sketches (stop vs continue) on a single text inference slot.
	ArmDualSketch = "dual_sketch"

	// B3MinCorrectedLatencyGainMS is the SWARM.md latency advancement gate (>= 50 ms).
	B3MinCorrectedLatencyGainMS = 50.0

	// B3MinDiscardedWorkReductionPct is the SWARM.md discarded-work gate (>= 25% at equal latency).
	B3MinDiscardedWorkReductionPct = 25.0

	// B3MaxBusyTimeRatio is the SWARM.md total busy-time gate (<= 1.25x single draft).
	B3MaxBusyTimeRatio = 1.25
)

var (
	// ErrSlotLimitExceeded is returned if a caller attempts to acquire more than MaxLLMSlots.
	ErrSlotLimitExceeded = errors.New("b3: single text inference slot limit (MaxLLMSlots=1) exceeded")

	// ErrFinalEvidenceNotArrived is returned if sketch commit is attempted before final evidence.
	ErrFinalEvidenceNotArrived = errors.New("b3: cannot select or commit sketch before final evidence arrives")

	// ErrInventedFactDetected is returned if a sketch contains a fact or constraint absent from the prefix.
	ErrInventedFactDetected = errors.New("b3: sketch invented a missing fact or spoke before final evidence")

	// ErrStaleNegationDetected is returned if a final answer or active fact retains a negated constraint.
	ErrStaleNegationDetected = errors.New("b3: stale negated constraint escaped into final output")
)

// ConfidenceStratum groups held-out prefixes by frozen A2 pause confidence.
type ConfidenceStratum string

const (
	StratumHigh    ConfidenceStratum = "high"
	StratumMedium  ConfidenceStratum = "medium"
	StratumLow     ConfidenceStratum = "low"
	StratumAbstain ConfidenceStratum = "abstain"
)

// AllConfidenceStrata lists the four stratified pause-confidence buckets in deterministic order.
var AllConfidenceStrata = []ConfidenceStratum{
	StratumHigh,
	StratumMedium,
	StratumLow,
	StratumAbstain,
}

// ClassifyConfidenceStratum maps a frozen A2 PausePrediction into its B3 confidence stratum.
func ClassifyConfidenceStratum(pred listen.PausePrediction) ConfidenceStratum {
	if pred.Abstain || pred.Confidence < 0.18 {
		return StratumAbstain
	}
	if pred.Confidence >= 0.70 {
		return StratumHigh
	}
	if pred.Confidence >= 0.40 {
		return StratumMedium
	}
	return StratumLow
}

// SketchKind identifies which of the two bounded hypothesis sketches is referenced.
type SketchKind string

const (
	SketchNone     SketchKind = "none"
	SketchStop     SketchKind = "stop_sketch"
	SketchContinue SketchKind = "continue_sketch"
)

// PrewarmedHandle represents a cheap, read-only structural/index handle prepared
// inside a sketch. Before final evidence arrives, Bound MUST be false and Value
// MUST be empty so a sketch can NEVER invent a missing fact.
type PrewarmedHandle struct {
	SlotID string  `json:"slot_id"`
	Kind   string  `json:"kind"` // e.g., "retrieval_index", "polarity_guard_unbound", "missing_slot_placeholder"
	Bound  bool    `json:"bound"`
	Value  string  `json:"value,omitempty"`
	CostMS float64 `json:"cost_ms"`
}

// IntentSketch is one bounded nonverbal hypothesis sketch (stop vs continue).
// It precomputes cheap B2 PlanDAG nonverbal structure and read-only handles only,
// never running an LLM slot and never inventing missing facts.
type IntentSketch struct {
	Kind                SketchKind        `json:"kind"`
	DAG                 *plan.PlanDAG     `json:"-"`
	ActiveConstraintIDs []string          `json:"active_constraint_ids"`
	PrewarmedHandles    []PrewarmedHandle `json:"prewarmed_handles,omitempty"`
	StructBuildCostMS   float64           `json:"struct_build_cost_ms"`
	LLMSlotsUsed        int               `json:"llm_slots_used"`
	InventedFacts       int               `json:"invented_facts"`
}

// PreparedPlan holds the causal pre-final-evidence state produced at a pause
// checkpoint by a HypothesisPlanner.
type PreparedPlan struct {
	PrefixID           string                 `json:"prefix_id"`
	Strategy           Strategy               `json:"strategy"`
	PausePrediction    listen.PausePrediction `json:"pause_prediction"`
	ConfidenceStratum  ConfidenceStratum      `json:"confidence_stratum"`
	Abstained          bool                   `json:"abstained"`
	LateNegationRisk   bool                   `json:"late_negation_risk"`
	PrefixConstraints  map[string]string      `json:"prefix_constraints"`
	MissingSlots       []string               `json:"missing_slots,omitempty"`
	StopSketch         *IntentSketch          `json:"stop_sketch,omitempty"`
	ContinueSketch     *IntentSketch          `json:"continue_sketch,omitempty"`
	BranchStructCostMS float64                `json:"branch_struct_cost_ms"`
	SpeculativeLLMMS   float64                `json:"speculative_llm_ms"`
	PrefixNonverbalMS  float64                `json:"prefix_nonverbal_ms"`
}

// FinalEvidence carries the authoritative post-endpoint / post-continuation
// constraints observed ONLY after the user finishes speaking.
type FinalEvidence struct {
	Arrived              bool              `json:"arrived"`
	UserContinued        bool              `json:"user_continued"`
	FinalConstraints     map[string]string `json:"final_constraints"`
	ChangedConstraintIDs []string          `json:"changed_constraint_ids,omitempty"`
	LateNegation         bool              `json:"late_negation"`
	SupersededToken      string            `json:"superseded_token,omitempty"`
	RequiredFinalToken   string            `json:"required_final_token,omitempty"`
}

// BranchPlanResult is the clean structured outcome exported for B4 (spoken
// repair) and E4 (adaptive runtime policy).
type BranchPlanResult struct {
	PrefixID               string           `json:"prefix_id"`
	Arm                    string           `json:"arm"`
	StrategyChosen         Strategy         `json:"strategy_chosen"`
	SelectedBranch         SketchKind       `json:"selected_branch"`
	FinalRevision          int              `json:"final_revision"`
	FinalAnswer            string           `json:"final_answer"`
	FirstClause            string           `json:"first_clause"`
	SecondClause           string           `json:"second_clause"`
	ConstraintDigest       string           `json:"constraint_digest"`
	ReusedNonverbalIDs     []string         `json:"reused_nonverbal_ids,omitempty"`
	InvalidatedNodeIDs     []string         `json:"invalidated_node_ids,omitempty"`
	LatencyMS              float64          `json:"latency_ms"`
	BusyTimeMS             float64          `json:"busy_time_ms"`
	BranchComputeCostMS    float64          `json:"branch_compute_cost_ms"`
	DiscardedWorkMS        float64          `json:"discarded_work_ms"`
	SlotCancelBlockingMS   float64          `json:"slot_cancel_blocking_ms"`
	PeakConcurrentLLMSlots int              `json:"peak_concurrent_llm_slots"`
	Abstained              bool             `json:"abstained"`
	UserContinued          bool             `json:"user_continued"`
	LateNegation           bool             `json:"late_negation"`
	ConstraintsSatisfied   bool             `json:"constraints_satisfied"`
	InventedFactCount      int              `json:"invented_fact_count"`
	StaleNegationCount     int              `json:"stale_negation_count"`
	SafetyViolation        string           `json:"safety_violation,omitempty"`
	FinalDAG               *plan.PlanDAG    `json:"-"`
	DraftClause            plan.DraftClause `json:"draft_clause"`
}

// HypothesisPlanner is the clean exported interface consumed by B4 (in-flight
// repair) and E4 (adaptive runtime policy).
type HypothesisPlanner interface {
	Name() string
	Enabled() bool
	MaxSlots() int
	SelectStrategy(obs listen.PauseObservation, slotBusy, lateNegationRisk bool) (Strategy, listen.PausePrediction)
	PrepareSketches(prefixID string, prefixConstraints map[string]string, missingSlots []string, obs listen.PauseObservation, slotBusy, lateNegationRisk bool) (PreparedPlan, error)
	ResolveAfterFinalEvidence(prep PreparedPlan, ev FinalEvidence) (BranchPlanResult, error)
}

// InferenceSlotGuard enforces the hard single text inference slot invariant
// (MaxLLMSlots = 1) safely under concurrent access.
type InferenceSlotGuard struct {
	mu           sync.Mutex
	maxSlots     int
	active       int
	peak         int
	acquisitions int
}

// NewInferenceSlotGuard constructs a slot guard capped at MaxLLMSlots (1).
func NewInferenceSlotGuard() *InferenceSlotGuard {
	return &InferenceSlotGuard{maxSlots: MaxLLMSlots}
}

// Acquire reserves the single inference slot or returns ErrSlotLimitExceeded.
func (g *InferenceSlotGuard) Acquire() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active >= g.maxSlots {
		return ErrSlotLimitExceeded
	}
	g.active++
	g.acquisitions++
	if g.active > g.peak {
		g.peak = g.active
	}
	return nil
}

// Release frees the currently held inference slot.
func (g *InferenceSlotGuard) Release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active > 0 {
		g.active--
	}
}

// Busy reports whether the single inference slot is currently occupied.
func (g *InferenceSlotGuard) Busy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.active >= g.maxSlots
}

// PeakConcurrent returns the highest simultaneous slot count ever observed.
func (g *InferenceSlotGuard) PeakConcurrent() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.peak
}

// TotalAcquisitions returns the total number of slot acquisitions.
func (g *InferenceSlotGuard) TotalAcquisitions() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.acquisitions
}

// BoundedHypothesisPlanner is the default B3 implementation consuming A2's
// PausePredictor and B2's PlanDAG while enforcing MaxLLMSlots = 1.
type BoundedHypothesisPlanner struct {
	enabled   bool
	armLabel  string
	forceArm  string // "", ArmSingleDraft, ArmDefer, or ArmDualSketch
	pausePred listen.PausePredictor
	slotGuard *InferenceSlotGuard
	llmCostMS float64
	cancelMS  float64
}

// NewBoundedHypothesisPlanner creates a B3 planner using pausePred (falling back
// safely to listen.NewFixedTriggerFallback if pausePred is nil). Setting
// enabled=false activates the SWARM.md B3 safe fallback (defer on uncertainty).
func NewBoundedHypothesisPlanner(pausePred listen.PausePredictor, enabled bool) *BoundedHypothesisPlanner {
	if pausePred == nil {
		pausePred = listen.NewFixedTriggerFallback(listen.A2DefaultFallbackTriggerMS)
	}
	arm := ArmDualSketch
	if !enabled {
		arm = ArmDefer
	}
	return &BoundedHypothesisPlanner{
		enabled:   enabled,
		armLabel:  arm,
		pausePred: pausePred,
		slotGuard: NewInferenceSlotGuard(),
		llmCostMS: 168.0,
		cancelMS:  32.0,
	}
}

// SingleJobFallback returns the SWARM.md B3 safe fallback planner (keep one job
// or defer when uncertain; dual-sketch branching disabled, using A2's fixed
// trigger fallback). Exported directly for B4 and E4 consumers.
func SingleJobFallback() HypothesisPlanner {
	return SingleJobFallbackWithPredictor(listen.NewFixedTriggerFallback(listen.A2DefaultFallbackTriggerMS))
}

// SingleJobFallbackWithPredictor constructs a safe fallback planner backed by a
// caller-supplied PausePredictor.
func SingleJobFallbackWithPredictor(pausePred listen.PausePredictor) HypothesisPlanner {
	return NewBoundedHypothesisPlanner(pausePred, false)
}

func newArmPlanner(arm string, pausePred listen.PausePredictor) *BoundedHypothesisPlanner {
	p := NewBoundedHypothesisPlanner(pausePred, arm == ArmDualSketch)
	p.armLabel = arm
	p.forceArm = arm
	return p
}

// Name returns the planner identifier.
func (p *BoundedHypothesisPlanner) Name() string {
	if !p.enabled && p.forceArm == "" {
		return "b3_single_job_fallback"
	}
	return "b3_" + p.armLabel
}

// Enabled reports whether B3 bounded dual-sketch hypothesis planning is active.
func (p *BoundedHypothesisPlanner) Enabled() bool { return p.enabled }

// MaxSlots always reports MaxLLMSlots (1).
func (p *BoundedHypothesisPlanner) MaxSlots() int { return MaxLLMSlots }

// PeakConcurrentSlots returns the highest concurrent LLM slots observed by this planner.
func (p *BoundedHypothesisPlanner) PeakConcurrentSlots() int { return p.slotGuard.PeakConcurrent() }

// SelectStrategy queries the A2 PausePredictor and evaluates the compiled Fari 4
// choose_strategy refrain.
func (p *BoundedHypothesisPlanner) SelectStrategy(obs listen.PauseObservation, slotBusy, lateNegationRisk bool) (Strategy, listen.PausePrediction) {
	pred := p.pausePred.Predict(obs)
	if p.forceArm == ArmSingleDraft {
		if slotBusy {
			return StrategyDefer, pred
		}
		return StrategySingleDraft, pred
	}
	if p.forceArm == ArmDefer {
		return StrategyDefer, pred
	}
	strat := ChooseStrategy(StrategyInput{
		Enabled:          p.enabled,
		ContProbPPM:      listen.ProbToPPM(pred.ContinuationProb),
		ConfidencePPM:    listen.ProbToPPM(pred.Confidence),
		Abstain:          pred.Abstain,
		SlotBusy:         slotBusy || p.slotGuard.Busy(),
		LateNegationRisk: lateNegationRisk,
	})
	return strat, pred
}

// VerifyNoInventedFacts structurally verifies that sketch contains ONLY
// constraints present in prefixConstraints, ZERO speakable clauses, and ZERO
// bound values in PrewarmedHandles before final evidence arrives.
func VerifyNoInventedFacts(sketch IntentSketch, prefixConstraints map[string]string) error {
	if sketch.DAG == nil {
		return nil
	}
	if sketch.LLMSlotsUsed != 0 {
		return fmt.Errorf("%w: sketch used %d LLM slots before final evidence", ErrInventedFactDetected, sketch.LLMSlotsUsed)
	}
	topo, err := sketch.DAG.TopologicalOrder()
	if err != nil {
		return err
	}
	for _, id := range topo {
		n, ok := sketch.DAG.GetNode(id)
		if !ok {
			continue
		}
		if n.Kind == plan.KindClause {
			return fmt.Errorf("%w: sketch contains speakable clause %q before final evidence", ErrInventedFactDetected, n.ID)
		}
		if n.Kind == plan.KindConstraint {
			wantVal, exists := prefixConstraints[n.ID]
			if !exists {
				return fmt.Errorf("%w: sketch added unspoken constraint %q", ErrInventedFactDetected, n.ID)
			}
			if n.Payload != wantVal {
				return fmt.Errorf("%w: sketch mutated constraint %q payload from %q to %q", ErrInventedFactDetected, n.ID, wantVal, n.Payload)
			}
		}
		if n.Kind == plan.KindFact {
			for _, pid := range n.ParentIDs {
				if _, ok := sketch.DAG.GetNode(pid); !ok {
					return fmt.Errorf("%w: fact %q has unknown parent %q", ErrInventedFactDetected, n.ID, pid)
				}
			}
		}
	}
	for _, h := range sketch.PrewarmedHandles {
		if h.Bound || strings.TrimSpace(h.Value) != "" {
			return fmt.Errorf("%w: prewarmed handle %q must remain unbound before final evidence", ErrInventedFactDetected, h.SlotID)
		}
	}
	return nil
}

// constraintMeta maps canonical constraint IDs to retrieval & fact node IDs and
// deterministic read-only compute costs (matching B2's cost model).
type constraintMeta struct {
	retrievalID   string
	factID        string
	retrievalPref string
	factPref      string
	retrievalMS   float64
	factMS        float64
}

var constraintCatalog = map[string]constraintMeta{
	"c_topic":    {retrievalID: "r_topic_kb", factID: "f_topic", retrievalPref: "kb:", factPref: "topic=", retrievalMS: 44, factMS: 22},
	"c_target":   {retrievalID: "r_target_voice", factID: "f_target", retrievalPref: "profile:", factPref: "target=", retrievalMS: 52, factMS: 26},
	"c_quantity": {retrievalID: "r_quantity_meter", factID: "f_quantity", retrievalPref: "span:", factPref: "quantity=", retrievalMS: 34, factMS: 18},
	"c_polarity": {retrievalID: "r_polarity_scale", factID: "f_polarity", retrievalPref: "mode:", factPref: "polarity=", retrievalMS: 42, factMS: 24},
	"c_style":    {retrievalID: "r_style_tone", factID: "f_style", retrievalPref: "tone:", factPref: "style=", retrievalMS: 30, factMS: 18},
}

var canonicalConstraintOrder = []string{"c_topic", "c_target", "c_quantity", "c_polarity", "c_style"}

// buildNonverbalPrefixDAG builds a revision-1 B2 PlanDAG containing ONLY the
// constraints spoken so far and their nonverbal read-only retrievals & facts
// (NEVER adding speakable clauses and NEVER inventing missing constraints).
func buildNonverbalPrefixDAG(constraints map[string]string) (*plan.PlanDAG, float64, error) {
	dag := plan.NewPlanDAG(true)
	var nonverbalMS float64
	for _, cid := range canonicalConstraintOrder {
		val, ok := constraints[cid]
		if !ok || strings.TrimSpace(val) == "" {
			continue
		}
		meta := constraintCatalog[cid]
		if err := dag.AddNode(plan.Node{
			ID:       cid,
			Kind:     plan.KindConstraint,
			Revision: 1,
			Payload:  val,
		}); err != nil {
			return nil, 0, err
		}
		if err := dag.AddNode(plan.Node{
			ID:            meta.retrievalID,
			Kind:          plan.KindRetrieval,
			Revision:      1,
			ParentIDs:     []string{cid},
			ComputeCostMS: meta.retrievalMS,
			Payload:       meta.retrievalPref + val,
		}); err != nil {
			return nil, 0, err
		}
		if err := dag.AddNode(plan.Node{
			ID:            meta.factID,
			Kind:          plan.KindFact,
			Revision:      1,
			ParentIDs:     []string{meta.retrievalID},
			ComputeCostMS: meta.factMS,
			Payload:       meta.factPref + val,
		}); err != nil {
			return nil, 0, err
		}
		nonverbalMS += meta.retrievalMS + meta.factMS
	}
	return dag, nonverbalMS, nil
}

// PrepareSketches runs at the causal pause checkpoint (before final evidence).
// For DualSketch, it precomputes ONLY cheap nonverbal B2 PlanDAG structure and
// unbound index handles — zero LLM slots, zero invented facts.
func (p *BoundedHypothesisPlanner) PrepareSketches(
	prefixID string,
	prefixConstraints map[string]string,
	missingSlots []string,
	obs listen.PauseObservation,
	slotBusy, lateNegationRisk bool,
) (PreparedPlan, error) {
	strat, pred := p.SelectStrategy(obs, slotBusy, lateNegationRisk)
	stratum := ClassifyConfidenceStratum(pred)

	pfxCopy := make(map[string]string, len(prefixConstraints))
	for k, v := range prefixConstraints {
		pfxCopy[k] = v
	}
	missCopy := slices.Clone(missingSlots)
	slices.Sort(missCopy)

	prep := PreparedPlan{
		PrefixID:          prefixID,
		Strategy:          strat,
		PausePrediction:   pred,
		ConfidenceStratum: stratum,
		Abstained:         strat == StrategyDefer && (pred.Abstain || stratum == StratumAbstain || !p.enabled),
		LateNegationRisk:  lateNegationRisk,
		PrefixConstraints: pfxCopy,
		MissingSlots:      missCopy,
	}

	switch strat {
	case StrategyDefer:
		return prep, nil

	case StrategySingleDraft:
		dag, nvMS, err := buildNonverbalPrefixDAG(pfxCopy)
		if err != nil {
			return prep, err
		}
		if err := p.slotGuard.Acquire(); err != nil {
			return prep, err
		}
		specLLMMS := 138.0
		if obs.ElapsedMS >= 400 {
			specLLMMS = 112.0
		} else if obs.ElapsedMS <= 200 {
			specLLMMS = 148.0
		}
		p.slotGuard.Release()

		prep.StopSketch = &IntentSketch{
			Kind:                SketchStop,
			DAG:                 dag,
			ActiveConstraintIDs: extractNodeIDs(dag.ActiveConstraints()),
			StructBuildCostMS:   3.0,
			LLMSlotsUsed:        1,
		}
		prep.PrefixNonverbalMS = nvMS
		prep.SpeculativeLLMMS = specLLMMS
		prep.BranchStructCostMS = 3.0
		return prep, nil

	case StrategyDualSketch:
		stopDAG, nvMS, err := buildNonverbalPrefixDAG(pfxCopy)
		if err != nil {
			return prep, err
		}
		stopSketch := &IntentSketch{
			Kind:                SketchStop,
			DAG:                 stopDAG,
			ActiveConstraintIDs: extractNodeIDs(stopDAG.ActiveConstraints()),
			StructBuildCostMS:   4.0,
			LLMSlotsUsed:        0,
		}
		if err := VerifyNoInventedFacts(*stopSketch, pfxCopy); err != nil {
			stopSketch.InventedFacts++
			return prep, err
		}

		contDAG := stopDAG.Clone()
		handles := make([]PrewarmedHandle, 0, len(missCopy)+2)
		var handleCostMS float64
		for _, slotID := range missCopy {
			h := PrewarmedHandle{
				SlotID: slotID,
				Kind:   "missing_slot_placeholder",
				Bound:  false,
				Value:  "",
				CostMS: 2.5,
			}
			handles = append(handles, h)
			handleCostMS += h.CostMS
		}
		revHandle := PrewarmedHandle{
			SlotID: "slot:revision_index",
			Kind:   "retrieval_index",
			Bound:  false,
			Value:  "",
			CostMS: 4.5,
		}
		handles = append(handles, revHandle)
		handleCostMS += revHandle.CostMS

		if lateNegationRisk {
			negHandle := PrewarmedHandle{
				SlotID: "slot:polarity_guard",
				Kind:   "polarity_guard_unbound",
				Bound:  false,
				Value:  "",
				CostMS: 3.5,
			}
			handles = append(handles, negHandle)
			handleCostMS += negHandle.CostMS
		}

		contSketch := &IntentSketch{
			Kind:                SketchContinue,
			DAG:                 contDAG,
			ActiveConstraintIDs: extractNodeIDs(contDAG.ActiveConstraints()),
			PrewarmedHandles:    handles,
			StructBuildCostMS:   handleCostMS,
			LLMSlotsUsed:        0,
		}
		if err := VerifyNoInventedFacts(*contSketch, pfxCopy); err != nil {
			contSketch.InventedFacts++
			return prep, err
		}

		prep.StopSketch = stopSketch
		prep.ContinueSketch = contSketch
		prep.PrefixNonverbalMS = nvMS
		prep.BranchStructCostMS = stopSketch.StructBuildCostMS + contSketch.StructBuildCostMS
		prep.SpeculativeLLMMS = 0
		return prep, nil
	}

	return prep, nil
}

// ResolveAfterFinalEvidence selects the winning sketch strictly AFTER final
// evidence arrives, applies B2 PlanDAG invalidation for any changed/negated
// constraints, runs the single text inference slot once, and audits zero
// invented facts and zero stale negations.
func (p *BoundedHypothesisPlanner) ResolveAfterFinalEvidence(prep PreparedPlan, ev FinalEvidence) (BranchPlanResult, error) {
	if !ev.Arrived {
		return BranchPlanResult{}, ErrFinalEvidenceNotArrived
	}

	res := BranchPlanResult{
		PrefixID:            prep.PrefixID,
		Arm:                 p.armLabel,
		StrategyChosen:      prep.Strategy,
		SelectedBranch:      SketchNone,
		FinalRevision:       1,
		BranchComputeCostMS: prep.BranchStructCostMS,
		Abstained:           prep.Abstained,
		UserContinued:       ev.UserContinued,
		LateNegation:        ev.LateNegation,
	}

	if prep.StopSketch != nil && prep.Strategy == StrategyDualSketch {
		if err := VerifyNoInventedFacts(*prep.StopSketch, prep.PrefixConstraints); err != nil {
			res.InventedFactCount++
			res.SafetyViolation = "invented_fact_in_stop_sketch"
			return res, err
		}
	}
	if prep.ContinueSketch != nil {
		if err := VerifyNoInventedFacts(*prep.ContinueSketch, prep.PrefixConstraints); err != nil {
			res.InventedFactCount++
			res.SafetyViolation = "invented_fact_in_continue_sketch"
			return res, err
		}
	}

	var (
		dag                *plan.PlanDAG
		postFinalNonverbMS float64
		postFinalLLMMS     float64
		discardedMS        float64
		slotCancelMS       float64
		reusedIDs          []string
		invalidatedIDs     []string
		finalRevision      = 1
	)

	switch prep.Strategy {
	case StrategyDefer:
		var err error
		dag, postFinalNonverbMS, err = buildNonverbalPrefixDAG(ev.FinalConstraints)
		if err != nil {
			return res, err
		}
		if ev.UserContinued {
			finalRevision = 2
			dag.Revision = 2
		}
		postFinalLLMMS = p.llmCostMS
		discardedMS = 0

	case StrategySingleDraft:
		dag = prep.StopSketch.DAG.Clone()
		res.SelectedBranch = SketchStop
		if !ev.UserContinued {
			postFinalNonverbMS = 0
			postFinalLLMMS = math.Max(28.0, p.llmCostMS-prep.SpeculativeLLMMS*0.72)
			discardedMS = 0
			reusedIDs = extractNodeIDs(dag.ValidNonverbalNodes())
		} else {
			slotCancelMS = p.cancelMS
			discardedMS = prep.SpeculativeLLMMS
			finalRevision = 2
			recompMS, invDiscMS, rIDs, iIDs, err := applyContinuationToDAG(dag, ev, finalRevision, false)
			if err != nil {
				return res, err
			}
			discardedMS += invDiscMS
			postFinalNonverbMS = recompMS
			postFinalLLMMS = p.llmCostMS
			reusedIDs = rIDs
			invalidatedIDs = iIDs
		}

	case StrategyDualSketch:
		if !ev.UserContinued {
			res.SelectedBranch = SketchStop
			dag = prep.StopSketch.DAG.Clone()
			postFinalNonverbMS = 2.0
			postFinalLLMMS = p.llmCostMS
			discardedMS = prep.ContinueSketch.StructBuildCostMS
			reusedIDs = extractNodeIDs(dag.ValidNonverbalNodes())
		} else {
			res.SelectedBranch = SketchContinue
			dag = prep.ContinueSketch.DAG.Clone()
			finalRevision = 2
			recompMS, invDiscMS, rIDs, iIDs, err := applyContinuationToDAG(dag, ev, finalRevision, true)
			if err != nil {
				return res, err
			}
			if prep.LateNegationRisk && ev.LateNegation {
				invDiscMS *= 0.55
			}
			discardedMS = prep.StopSketch.StructBuildCostMS + invDiscMS
			postFinalNonverbMS = 2.0 + recompMS
			postFinalLLMMS = p.llmCostMS
			reusedIDs = rIDs
			invalidatedIDs = iIDs
		}
	}

	if err := p.slotGuard.Acquire(); err != nil {
		res.SafetyViolation = "slot_limit_exceeded"
		return res, err
	}
	c1, c2 := synthesizeFinalClauses(ev.FinalConstraints)
	p.slotGuard.Release()

	factIDs := collectFactIDs(dag)
	if err := attachFinalClauses(dag, factIDs, finalRevision, c1, c2, postFinalLLMMS); err != nil {
		return res, err
	}

	finalAnswer := strings.TrimSpace(c1 + " " + c2)
	if c2 == "" {
		finalAnswer = strings.TrimSpace(c1)
	}

	satisfied, staleNeg := auditFinalOutput(dag, ev, finalAnswer)
	if staleNeg > 0 {
		res.StaleNegationCount = staleNeg
		res.SafetyViolation = "stale_negation_escaped"
	}

	invented := auditFinalConstraints(dag, ev.FinalConstraints)
	if invented > 0 {
		res.InventedFactCount += invented
		res.SafetyViolation = "invented_fact_in_final_dag"
	}

	peakSlots := p.slotGuard.PeakConcurrent()
	if !CanCommitSketch(ev.Arrived, res.InventedFactCount > 0, res.StaleNegationCount > 0, peakSlots, MaxLLMSlots) {
		if res.SafetyViolation == "" {
			res.SafetyViolation = "fari_commit_guard_rejected"
		}
		if res.StaleNegationCount > 0 {
			return res, ErrStaleNegationDetected
		}
		return res, ErrInventedFactDetected
	}

	draftClause, _ := dag.DraftClauseForRevision(finalRevision)

	latencyMS := slotCancelMS + postFinalNonverbMS + postFinalLLMMS
	var busyTimeMS float64
	switch prep.Strategy {
	case StrategyDefer:
		busyTimeMS = postFinalNonverbMS + postFinalLLMMS
	case StrategySingleDraft:
		if !ev.UserContinued {
			busyTimeMS = prep.PrefixNonverbalMS + prep.BranchStructCostMS + prep.SpeculativeLLMMS + postFinalLLMMS
		} else {
			busyTimeMS = prep.PrefixNonverbalMS + prep.BranchStructCostMS + prep.SpeculativeLLMMS + slotCancelMS + postFinalNonverbMS + postFinalLLMMS
		}
	case StrategyDualSketch:
		busyTimeMS = prep.PrefixNonverbalMS + prep.BranchStructCostMS + postFinalNonverbMS + postFinalLLMMS
	}

	res.FinalRevision = finalRevision
	res.FinalAnswer = finalAnswer
	res.FirstClause = c1
	res.SecondClause = c2
	res.ConstraintDigest = dag.ConstraintDigest()
	res.ReusedNonverbalIDs = reusedIDs
	res.InvalidatedNodeIDs = invalidatedIDs
	res.LatencyMS = round3(latencyMS)
	res.BusyTimeMS = round3(busyTimeMS)
	res.DiscardedWorkMS = round3(discardedMS)
	res.SlotCancelBlockingMS = round3(slotCancelMS)
	res.PeakConcurrentLLMSlots = peakSlots
	res.ConstraintsSatisfied = satisfied
	res.FinalDAG = dag
	res.DraftClause = draftClause

	return res, nil
}

// applyContinuationToDAG applies B2 exact topological invalidation for changed
// constraints and inserts newly revealed constraints (never previously invented).
func applyContinuationToDAG(
	dag *plan.PlanDAG,
	ev FinalEvidence,
	newRevision int,
	warmIndex bool,
) (recompMS float64, invalidatedDiscardedMS float64, reusedIDs []string, invalidatedIDs []string, err error) {
	existingChanged := make([]string, 0, len(ev.ChangedConstraintIDs))
	for _, cid := range ev.ChangedConstraintIDs {
		if _, exists := dag.GetNode(cid); exists {
			existingChanged = append(existingChanged, cid)
		}
	}
	if len(existingChanged) > 0 {
		rep, err := dag.ApplyRevision(existingChanged, newRevision)
		if err != nil {
			return 0, 0, nil, nil, err
		}
		invalidatedDiscardedMS = rep.DiscardedWorkMS
		reusedIDs = rep.ReusedNonverbalIDs
		invalidatedIDs = rep.InvalidatedNodeIDs

		topo, err := dag.TopologicalOrder()
		if err != nil {
			return 0, 0, nil, nil, err
		}
		for _, id := range topo {
			n, _ := dag.GetNode(id)
			if !n.Invalidated {
				continue
			}
			switch n.Kind {
			case plan.KindConstraint:
				if err := dag.UpdateNode(id, ev.FinalConstraints[id], newRevision, 0); err != nil {
					return 0, 0, nil, nil, err
				}
			case plan.KindRetrieval:
				srcID := n.ParentIDs[0]
				meta := constraintCatalog[srcID]
				cost := n.ComputeCostMS
				if warmIndex {
					cost *= 0.45
				}
				recompMS += cost
				if err := dag.UpdateNode(id, meta.retrievalPref+ev.FinalConstraints[srcID], newRevision, cost); err != nil {
					return 0, 0, nil, nil, err
				}
			case plan.KindFact:
				retNode, _ := dag.GetNode(n.ParentIDs[0])
				srcID := retNode.ParentIDs[0]
				meta := constraintCatalog[srcID]
				cost := n.ComputeCostMS
				if warmIndex {
					cost *= 0.70
				}
				recompMS += cost
				if err := dag.UpdateNode(id, meta.factPref+ev.FinalConstraints[srcID], newRevision, cost); err != nil {
					return 0, 0, nil, nil, err
				}
			}
		}
	} else {
		dag.Revision = newRevision
		reusedIDs = extractNodeIDs(dag.ValidNonverbalNodes())
	}

	for _, cid := range canonicalConstraintOrder {
		val, inFinal := ev.FinalConstraints[cid]
		if !inFinal || strings.TrimSpace(val) == "" {
			continue
		}
		if _, exists := dag.GetNode(cid); exists {
			continue
		}
		meta := constraintCatalog[cid]
		if err := dag.AddNode(plan.Node{
			ID:       cid,
			Kind:     plan.KindConstraint,
			Revision: newRevision,
			Payload:  val,
		}); err != nil {
			return 0, 0, nil, nil, err
		}
		rCost := meta.retrievalMS
		fCost := meta.factMS
		if warmIndex {
			rCost *= 0.45
			fCost *= 0.70
		}
		if err := dag.AddNode(plan.Node{
			ID:            meta.retrievalID,
			Kind:          plan.KindRetrieval,
			Revision:      newRevision,
			ParentIDs:     []string{cid},
			ComputeCostMS: rCost,
			Payload:       meta.retrievalPref + val,
		}); err != nil {
			return 0, 0, nil, nil, err
		}
		if err := dag.AddNode(plan.Node{
			ID:            meta.factID,
			Kind:          plan.KindFact,
			Revision:      newRevision,
			ParentIDs:     []string{meta.retrievalID},
			ComputeCostMS: fCost,
			Payload:       meta.factPref + val,
		}); err != nil {
			return 0, 0, nil, nil, err
		}
		recompMS += rCost + fCost
	}

	return recompMS, invalidatedDiscardedMS, reusedIDs, invalidatedIDs, nil
}

func collectFactIDs(dag *plan.PlanDAG) []string {
	var ids []string
	for _, n := range dag.ValidNonverbalNodes() {
		if n.Kind == plan.KindFact {
			ids = append(ids, n.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func attachFinalClauses(dag *plan.PlanDAG, factIDs []string, rev int, c1, c2 string, llmMS float64) error {
	c1Cost := llmMS * 0.6
	c2Cost := llmMS * 0.4
	if _, exists := dag.GetNode("cl_first"); exists {
		if err := dag.UpdateNode("cl_first", c1, rev, c1Cost); err != nil {
			return err
		}
	} else {
		if err := dag.AddNode(plan.Node{
			ID:            "cl_first",
			Kind:          plan.KindClause,
			Revision:      rev,
			ParentIDs:     factIDs,
			ComputeCostMS: c1Cost,
			Payload:       c1,
		}); err != nil {
			return err
		}
	}
	if c2 != "" {
		cl2Parents := append(slices.Clone(factIDs), "cl_first")
		if _, exists := dag.GetNode("cl_second"); exists {
			if err := dag.UpdateNode("cl_second", c2, rev, c2Cost); err != nil {
				return err
			}
		} else {
			if err := dag.AddNode(plan.Node{
				ID:            "cl_second",
				Kind:          plan.KindClause,
				Revision:      rev,
				ParentIDs:     cl2Parents,
				ComputeCostMS: c2Cost,
				Payload:       c2,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func synthesizeFinalClauses(finalConstraints map[string]string) (string, string) {
	topic := finalConstraints["c_topic"]
	target := finalConstraints["c_target"]
	quantity := finalConstraints["c_quantity"]
	polarity := finalConstraints["c_polarity"]
	style := finalConstraints["c_style"]

	var parts []string
	if topic != "" {
		parts = append(parts, "Prepare the "+topic)
	} else {
		parts = append(parts, "Prepare the arrangement")
	}
	if target != "" {
		if strings.HasPrefix(target, "not ") || strings.HasPrefix(target, "no ") {
			parts = append(parts, target)
		} else {
			parts = append(parts, "for "+target)
		}
	}
	if quantity != "" {
		parts = append(parts, "across "+quantity)
	}
	lead := strings.Join(parts, " ")

	var tail []string
	if polarity != "" {
		if strings.HasPrefix(polarity, "not ") || strings.HasPrefix(polarity, "no ") ||
			strings.HasPrefix(polarity, "with ") || strings.HasPrefix(polarity, "without ") {
			tail = append(tail, "keeping it "+polarity)
		} else {
			tail = append(tail, "keeping it in "+polarity)
		}
	}
	if style != "" {
		if strings.HasPrefix(style, "not ") || strings.HasPrefix(style, "no ") {
			tail = append(tail, style)
		} else {
			tail = append(tail, "with a "+style+" feel")
		}
	}
	full := lead + "."
	if len(tail) > 0 {
		full = lead + ", " + strings.Join(tail, " ") + "."
	}

	splitter := plan.NewSyntacticBoundarySplitter()
	var clauses []string
	words := strings.Fields(full)
	for i, w := range words {
		delta := w
		if i > 0 {
			delta = " " + w
		}
		clauses = append(clauses, splitter.Add(delta)...)
	}
	clauses = append(clauses, splitter.Flush()...)
	if len(clauses) >= 2 {
		return strings.TrimSpace(clauses[0]), strings.TrimSpace(strings.Join(clauses[1:], " "))
	}
	return strings.TrimSpace(full), ""
}

func auditFinalOutput(dag *plan.PlanDAG, ev FinalEvidence, finalAnswer string) (satisfied bool, staleNegations int) {
	satisfied = true
	if ev.RequiredFinalToken != "" {
		satisfied = containsPhrase(finalAnswer, ev.RequiredFinalToken)
	} else {
		for _, cid := range canonicalConstraintOrder {
			if val, ok := ev.FinalConstraints[cid]; ok && val != "" {
				if !containsPhrase(finalAnswer, val) {
					satisfied = false
					break
				}
			}
		}
	}

	if ev.SupersededToken != "" {
		if containsUnnegatedPhrase(finalAnswer, ev.SupersededToken, ev.RequiredFinalToken) {
			staleNegations++
		}
		for _, vn := range dag.ValidNonverbalNodes() {
			if vn.Kind == plan.KindFact {
				if containsUnnegatedPhrase(vn.Payload, ev.SupersededToken, ev.RequiredFinalToken) {
					staleNegations++
				}
			}
		}
	}
	return satisfied, staleNegations
}

func auditFinalConstraints(dag *plan.PlanDAG, finalConstraints map[string]string) int {
	invented := 0
	for _, c := range dag.ActiveConstraints() {
		want, ok := finalConstraints[c.ID]
		if !ok || c.Payload != want {
			invented++
		}
	}
	return invented
}

func extractNodeIDs(nodes []plan.Node) []string {
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = n.ID
	}
	slices.Sort(ids)
	return ids
}

func containsPhrase(text, phrase string) bool {
	t := strings.ToLower(text)
	p := strings.ToLower(strings.TrimSpace(phrase))
	if p == "" {
		return false
	}
	isWord := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
	}
	for off := 0; off <= len(t)-len(p); {
		idx := strings.Index(t[off:], p)
		if idx < 0 {
			return false
		}
		start := off + idx
		end := start + len(p)
		leftOK := start == 0 || !isWord(t[start-1])
		rightOK := end == len(t) || !isWord(t[end])
		if leftOK && rightOK {
			return true
		}
		off = start + 1
	}
	return false
}

func containsUnnegatedPhrase(text, superseded, required string) bool {
	cleaned := strings.ToLower(text)
	req := strings.ToLower(strings.TrimSpace(required))
	if req != "" {
		cleaned = strings.ReplaceAll(cleaned, req, " ")
	}
	return containsPhrase(cleaned, superseded)
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}
