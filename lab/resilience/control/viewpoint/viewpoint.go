package viewpoint

import (
	"errors"
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const defaultReplyWindow int64 = 300

var (
	// ErrInvalidInput reports malformed viewpoint inputs or unsupported configurations.
	ErrInvalidInput = errors.New("viewpoint: invalid input")

	// ErrChallengeRejected reports a SwitchThreeSixty challenge violating fail-closed invariants.
	ErrChallengeRejected = errors.New("viewpoint: challenge rejected")
)

var defaultTargetFields = []spec.EstimateField{
	spec.FieldObject,
	spec.FieldColor,
	spec.FieldHorizontal,
	spec.FieldVertical,
	spec.FieldAction,
}

// Input configures one deterministic 360° Viewpoint Switch C evaluation over
// worker-facing observations, estimates, and optional Pass-2 peer challenges.
type Input struct {
	Plan                     *spec.RunPlan        `json:"plan,omitempty"`
	ControlMask              *spec.ControlMask    `json:"control_mask,omitempty"`
	ReviewMode               spec.ReviewMode      `json:"review_mode,omitempty"`
	ChallengeEdges           []spec.ChallengeEdge `json:"challenge_edges,omitempty"`
	Disabled                 bool                 `json:"disabled,omitempty"`
	Pass                     int                  `json:"pass,omitempty"`
	EpisodeID                string               `json:"episode_id,omitempty"`
	Turn                     int                  `json:"turn,omitempty"`
	Primary                  *spec.Estimate       `json:"primary,omitempty"`
	Alternate                *spec.Estimate       `json:"alternate,omitempty"`
	PriorPrimary             []spec.Estimate      `json:"prior_primary,omitempty"`
	PriorAlternate           []spec.Estimate      `json:"prior_alternate,omitempty"`
	Observations             []spec.Observation   `json:"observations"`
	PeerChallenges           []spec.Challenge     `json:"peer_challenges,omitempty"`
	SelfChallenges           []spec.Challenge     `json:"self_challenges,omitempty"`
	TargetFields             []spec.EstimateField `json:"target_fields,omitempty"`
	TargetSubject            string               `json:"target_subject,omitempty"`
	ObservationSubjects      map[string]string    `json:"observation_subjects,omitempty"`
	EvaluationTime           int64                `json:"evaluation_time,omitempty"`
	RemainingRounds          *int                 `json:"remaining_rounds,omitempty"`
	ReplyDeadline            int64                `json:"reply_deadline,omitempty"`
	MaxChallenges            int                  `json:"max_challenges,omitempty"`
	StrictDependencies       bool                 `json:"strict_dependencies,omitempty"`
	RequireExplicitTransform bool                 `json:"require_explicit_transform,omitempty"`
	Budgets                  *spec.BudgetLimits   `json:"budgets,omitempty"`
}

// FieldAssessment records Switch C's per-field viewpoint assessment, rival
// explanation, reconciliation status, and bounded challenge summary.
type FieldAssessment struct {
	Field            spec.EstimateField   `json:"field"`
	PrimaryValue     string               `json:"primary_value"`
	AlternateValue   string               `json:"alternate_value"`
	AlignedAltValue  string               `json:"aligned_alt_value,omitempty"`
	ProposedValue    string               `json:"proposed_value,omitempty"`
	RivalValue       string               `json:"rival_value,omitempty"`
	Reconciled       bool                 `json:"reconciled"`
	FailedClosed     bool                 `json:"failed_closed"`
	CrossAxisBlocked bool                 `json:"cross_axis_blocked"`
	ReasonCode       spec.ChallengeReason `json:"reason_code,omitempty"`
	Rival            *RivalExplanation    `json:"rival,omitempty"`
	SupportingRefs   []string             `json:"supporting_refs"`
	ConflictingRefs  []string             `json:"conflicting_refs"`
	DistinctRoots    int                  `json:"distinct_roots"`
	DerivedRoots     []string             `json:"derived_roots"`
	EmittedChallenge bool                 `json:"emitted_challenge"`
}

// Result collects deterministic Switch C diagnostics, constructed rival
// explanations, and budget-bounded spec.Challenge outputs.
type Result struct {
	ContractVersion      string               `json:"contract_version"`
	Check                spec.SwitchRole      `json:"check"`
	Disabled             bool                 `json:"disabled"`
	EpisodeID            string               `json:"episode_id"`
	Turn                 int                  `json:"turn"`
	TargetRevisionID     string               `json:"target_revision_id"`
	EvaluationTime       int64                `json:"evaluation_time"`
	DistinctRoots        int                  `json:"distinct_roots"`
	DerivedRoots         []string             `json:"derived_roots"`
	IndependentLineage   bool                 `json:"independent_lineage"`
	SharedOrigin         bool                 `json:"shared_origin"`
	ReferentShifted      bool                 `json:"referent_shifted"`
	OrderReversed        bool                 `json:"order_reversed"`
	ReconciledFields     []spec.EstimateField `json:"reconciled_fields"`
	FailedClosedFields   []spec.EstimateField `json:"failed_closed_fields"`
	Fields               []FieldAssessment    `json:"fields"`
	Rivals               []RivalExplanation   `json:"rivals"`
	Observations         []FrameDiagnostics   `json:"observations"`
	Challenges           []spec.Challenge     `json:"challenges"`
	CandidateChallenges  int                  `json:"candidate_challenges"`
	SuppressedChallenges int                  `json:"suppressed_challenges"`
	BoundedByBudget      bool                 `json:"bounded_by_budget"`
}

// Compare evaluates Primary vs Alternate directly against Observations under plan.
func Compare(plan spec.RunPlan, observations []spec.Observation, primary, alternate spec.Estimate) (Result, error) {
	pCopy := primary
	aCopy := alternate
	return Evaluate(Input{
		Plan:         &plan,
		Observations: observations,
		Primary:      &pCopy,
		Alternate:    &aCopy,
	})
}

type evalConfig struct {
	disabled        bool
	episodeID       string
	turn            int
	targetRevID     string
	budgets         spec.BudgetLimits
	maxChallenges   int
	remainingRounds int
	replyDeadline   int64
	evalTime        int64
	targetFields    []spec.EstimateField
	reviewMode      spec.ReviewMode
	mask            *spec.ControlMask
	edges           []spec.ChallengeEdge
}

// Evaluate runs 360° Viewpoint Switch C over Primary/Alternate estimates and
// Observations, emitting bounded spec.Challenges and rival diagnostics.
func Evaluate(in Input) (Result, error) {
	cfg, err := resolveConfig(in)
	if err != nil {
		return Result{}, err
	}

	res := Result{
		ContractVersion:    spec.ContractVersion,
		Check:              spec.SwitchThreeSixty,
		Disabled:           cfg.disabled,
		EpisodeID:          cfg.episodeID,
		Turn:               cfg.turn,
		TargetRevisionID:   cfg.targetRevID,
		EvaluationTime:     cfg.evalTime,
		DerivedRoots:       []string{},
		ReconciledFields:   []spec.EstimateField{},
		FailedClosedFields: []spec.EstimateField{},
		Fields:             []FieldAssessment{},
		Rivals:             []RivalExplanation{},
		Observations:       []FrameDiagnostics{},
		Challenges:         []spec.Challenge{},
	}
	if cfg.disabled {
		return res, nil
	}

	obsByID, err := indexObservations(in.Observations)
	if err != nil {
		return Result{}, err
	}

	var activePrim *spec.Estimate
	if in.Primary != nil && in.Primary.Status != spec.StatusRetracted {
		activePrim = in.Primary
	}
	var activeAlt *spec.Estimate
	if in.Alternate != nil && in.Alternate.Status != spec.StatusRetracted && in.Alternate.Status != spec.StatusAbstained {
		activeAlt = in.Alternate
	}

	validPeers, peerBadRefs, err := filterAndClassifyPeers(in, cfg, obsByID, activePrim, activeAlt)
	if err != nil {
		return Result{}, err
	}

	if in.Primary == nil && in.Alternate == nil {
		return res, nil
	}

	tr := newFrameTracer(in.Observations, obsByID, cfg.evalTime, cfg.episodeID, in.RequireExplicitTransform)

	var pRefs, aRefs refAssessment
	if activePrim != nil {
		pRefs = assessEstimateRefs(tr, activePrim.SourceRefs, cfg.turn, peerBadRefs)
	}
	if activeAlt != nil {
		aRefs = assessEstimateRefs(tr, activeAlt.SourceRefs, cfg.turn, peerBadRefs)
	}

	allRootsSet := make(map[string]struct{})
	for _, r := range pRefs.roots {
		allRootsSet[r] = struct{}{}
	}
	for _, r := range aRefs.roots {
		allRootsSet[r] = struct{}{}
	}
	res.DerivedRoots = sortedSetKeys(allRootsSet)
	res.DistinctRoots = len(res.DerivedRoots)

	// Check physical/dependency independence across all known refs (including expired/broken)
	// so stale or derived copies cannot hide shared-origin echoes.
	independent := false
	sharedOrigin := false
	var sharedReason string
	if activePrim != nil && activeAlt != nil {
		pAllKnown := knownPresentRefs(tr, activePrim)
		aAllKnown := knownPresentRefs(tr, activeAlt)
		if len(pAllKnown) > 0 && len(aAllKnown) > 0 {
			independent, sharedOrigin, sharedReason = areLineagesIndependent(tr, pAllKnown, aAllKnown, in.StrictDependencies)
		} else if len(activePrim.SourceRefs) == 0 && len(aRefs.usableRefs) > 0 && aRefs.frameValid {
			// Primary abstained with empty SourceRefs while Alternate has valid lineage.
			independent = true
		}
		if len(peerBadRefs) > 0 {
			for _, id := range aAllKnown {
				if peerBadRefs[id] == spec.ReasonSharedOriginEcho {
					independent = false
					sharedOrigin = true
					sharedReason = appendDetail(sharedReason, fmt.Sprintf("peer shared_origin_echo on %q", id))
				}
			}
		}
	} else if activePrim == nil && activeAlt != nil && aRefs.frameValid {
		independent = true
	}

	res.IndependentLineage = independent
	res.SharedOrigin = sharedOrigin

	// Trace prior estimate refs too so checkObservationSubjects/order checks have full DAG info.
	for _, pr := range in.PriorPrimary {
		if pr.Status == spec.StatusRetracted {
			continue
		}
		for _, id := range pr.SourceRefs {
			tr.trace(id)
		}
	}
	for _, pr := range in.PriorAlternate {
		if pr.Status == spec.StatusRetracted {
			continue
		}
		for _, id := range pr.SourceRefs {
			tr.trace(id)
		}
	}

	refShift := detectReferentShift(in, activePrim, activeAlt, tr, pRefs, aRefs, validPeers, cfg.targetFields)
	if refShift.detected {
		res.ReferentShifted = true
	}

	orderRev := detectOrderReversal(in, activePrim, activeAlt, tr, pRefs, aRefs, independent, sharedOrigin, cfg.targetFields)
	if orderRev.detected {
		res.OrderReversed = true
	}

	var candidates []prioritizedChallenge
	targetRev := cfg.targetRevID
	if targetRev == "" && activeAlt != nil {
		targetRev = activeAlt.RevisionID
	}

	for _, field := range cfg.targetFields {
		fa, rival, cand := evaluateField(
			in,
			cfg,
			tr,
			activePrim,
			activeAlt,
			pRefs,
			aRefs,
			independent,
			sharedOrigin,
			sharedReason,
			refShift,
			orderRev,
			field,
			targetRev,
		)
		res.Fields = append(res.Fields, fa)
		if rival != nil {
			res.Rivals = append(res.Rivals, *rival)
		}
		if fa.Reconciled {
			res.ReconciledFields = append(res.ReconciledFields, field)
		}
		if fa.FailedClosed {
			res.FailedClosedFields = append(res.FailedClosedFields, field)
		}
		if cand != nil {
			candidates = append(candidates, *cand)
		}
	}

	// Collect traced observation diagnostics deterministically.
	diagIDs := make([]string, 0, len(tr.diags))
	for id := range tr.diags {
		diagIDs = append(diagIDs, id)
	}
	slices.Sort(diagIDs)
	for _, id := range diagIDs {
		res.Observations = append(res.Observations, tr.diags[id])
	}

	bounded, totalCand, suppressed, err := boundAndFinalizeChallenges(candidates, cfg)
	if err != nil {
		return Result{}, err
	}
	res.Challenges = bounded
	res.CandidateChallenges = totalCand
	res.SuppressedChallenges = suppressed
	res.BoundedByBudget = suppressed > 0

	emittedSet := make(map[spec.EstimateField]spec.ChallengeReason, len(bounded))
	for _, ch := range bounded {
		emittedSet[ch.TargetField] = ch.ReasonCode
	}
	for i := range res.Fields {
		if r, ok := emittedSet[res.Fields[i].Field]; ok && res.Fields[i].ReasonCode == r {
			res.Fields[i].EmittedChallenge = true
		}
	}

	return res, nil
}

func resolveConfig(in Input) (evalConfig, error) {
	budgets := spec.DefaultBudgets()
	if in.Plan != nil {
		if err := in.Plan.Validate(); err != nil {
			return evalConfig{}, err
		}
		budgets = in.Plan.Budgets
	}
	if in.Budgets != nil && *in.Budgets != (spec.BudgetLimits{}) {
		if err := in.Budgets.Within(spec.DefaultBudgets()); err != nil {
			return evalConfig{}, err
		}
		budgets = *in.Budgets
	}

	if in.ReviewMode != "" && !in.ReviewMode.Valid() {
		return evalConfig{}, fmt.Errorf("%w: invalid review_mode %q", spec.ErrInvalidContract, in.ReviewMode)
	}

	var mask *spec.ControlMask
	if in.ControlMask != nil {
		m := *in.ControlMask
		mask = &m
	} else if in.Plan != nil {
		m := in.Plan.ControlMask
		mask = &m
	}

	disabled := in.Disabled
	if mask != nil && !mask.ThreeSixty {
		disabled = true
	}

	reviewMode := in.ReviewMode
	if reviewMode == "" && in.Plan != nil {
		reviewMode = in.Plan.ReviewMode
	}

	edges := in.ChallengeEdges
	if len(edges) == 0 && in.Plan != nil {
		edges = in.Plan.ChallengeEdges
	}

	episodeID := in.EpisodeID
	turn := in.Turn
	var targetRevID string

	if err := validateEstimateHeader(in.Primary, spec.RolePrimary, &episodeID, &turn, budgets.MaxObservations); err != nil {
		return evalConfig{}, err
	}
	if err := validateEstimateHeader(in.Alternate, spec.RoleAlternate, &episodeID, &turn, budgets.MaxObservations); err != nil {
		return evalConfig{}, err
	}
	if in.Primary != nil && in.Alternate != nil && in.Primary.RevisionID == in.Alternate.RevisionID {
		return evalConfig{}, fmt.Errorf("%w: alternate revision_id %q matches primary", spec.ErrInvalidContract, in.Alternate.RevisionID)
	}
	if in.Primary != nil && in.Primary.Status != spec.StatusRetracted {
		targetRevID = in.Primary.RevisionID
	} else if in.Alternate != nil && in.Alternate.Status != spec.StatusRetracted && in.Alternate.Status != spec.StatusAbstained {
		targetRevID = in.Alternate.RevisionID
	}

	for _, pr := range in.PriorPrimary {
		if err := validateEstimateHeader(&pr, "", &episodeID, nil, budgets.MaxObservations); err != nil {
			return evalConfig{}, err
		}
	}
	for _, pr := range in.PriorAlternate {
		if err := validateEstimateHeader(&pr, "", &episodeID, nil, budgets.MaxObservations); err != nil {
			return evalConfig{}, err
		}
	}
	if episodeID != "" && !spec.IsValidID(episodeID) {
		return evalConfig{}, fmt.Errorf("%w: invalid episode_id %q", spec.ErrInvalidID, episodeID)
	}

	maxChallenges := budgets.MaxChallengesPerCheck
	if in.MaxChallenges < 0 {
		return evalConfig{}, fmt.Errorf("%w: negative max_challenges %d", spec.ErrBudgetExceeded, in.MaxChallenges)
	}
	if in.MaxChallenges > 0 {
		if in.MaxChallenges > budgets.MaxChallengesPerCheck {
			return evalConfig{}, fmt.Errorf("%w: max_challenges %d exceeds %d", spec.ErrBudgetExceeded, in.MaxChallenges, budgets.MaxChallengesPerCheck)
		}
		maxChallenges = in.MaxChallenges
	}

	remRounds := budgets.MaxChallengeRounds
	if reviewMode == spec.ReviewPrivate || in.Pass >= 2 {
		remRounds = 0
	}
	if in.RemainingRounds != nil {
		if *in.RemainingRounds < 0 || *in.RemainingRounds > budgets.MaxChallengeRounds {
			return evalConfig{}, fmt.Errorf("%w: remaining_rounds %d outside [0..%d]", spec.ErrBudgetExceeded, *in.RemainingRounds, budgets.MaxChallengeRounds)
		}
		remRounds = *in.RemainingRounds
	}

	if in.EvaluationTime < 0 {
		return evalConfig{}, fmt.Errorf("%w: negative evaluation_time %d", spec.ErrInvalidContract, in.EvaluationTime)
	}
	evalTime := in.EvaluationTime
	if evalTime == 0 {
		if in.Primary != nil && in.Primary.EventTime > evalTime {
			evalTime = in.Primary.EventTime
		}
		if in.Alternate != nil && in.Alternate.EventTime > evalTime {
			evalTime = in.Alternate.EventTime
		}
	}

	if in.ReplyDeadline < 0 {
		return evalConfig{}, fmt.Errorf("%w: negative reply_deadline %d", spec.ErrInvalidContract, in.ReplyDeadline)
	}
	replyDeadline := in.ReplyDeadline
	if replyDeadline == 0 {
		base := evalTime
		if base <= 0 {
			base = 1
		}
		replyDeadline = base + defaultReplyWindow
	}

	targetFields := slices.Clone(defaultTargetFields)
	if len(in.TargetFields) > 0 {
		seen := make(map[spec.EstimateField]struct{}, len(in.TargetFields))
		targetFields = make([]spec.EstimateField, 0, len(in.TargetFields))
		for _, f := range in.TargetFields {
			if !f.Valid() {
				return evalConfig{}, fmt.Errorf("%w: invalid target_field %q", spec.ErrInvalidVocab, f)
			}
			if _, dup := seen[f]; dup {
				return evalConfig{}, fmt.Errorf("%w: duplicate target_field %q", spec.ErrInvalidContract, f)
			}
			seen[f] = struct{}{}
			targetFields = append(targetFields, f)
		}
	}

	return evalConfig{
		disabled:        disabled,
		episodeID:       episodeID,
		turn:            turn,
		targetRevID:     targetRevID,
		budgets:         budgets,
		maxChallenges:   maxChallenges,
		remainingRounds: remRounds,
		replyDeadline:   replyDeadline,
		evalTime:        evalTime,
		targetFields:    targetFields,
		reviewMode:      reviewMode,
		mask:            mask,
		edges:           edges,
	}, nil
}

func validateEstimateHeader(est *spec.Estimate, wantRole spec.EstimateRole, episodeID *string, turn *int, maxTurn int) error {
	if est == nil {
		return nil
	}
	if !spec.IsValidID(est.RevisionID) || !spec.IsValidID(est.EpisodeID) || !spec.IsValidID(est.Subject) {
		return fmt.Errorf("%w: invalid estimate identifier on %q", spec.ErrInvalidID, est.RevisionID)
	}
	if est.Turn < 1 || est.Turn > maxTurn {
		return fmt.Errorf("%w: estimate %q turn %d outside [1..%d]", spec.ErrBudgetExceeded, est.RevisionID, est.Turn, maxTurn)
	}
	if est.EventTime < 0 {
		return fmt.Errorf("%w: estimate %q negative event_time", spec.ErrInvalidContract, est.RevisionID)
	}
	if !est.Role.Valid() || !est.Status.Valid() {
		return fmt.Errorf("%w: estimate %q invalid role or status", spec.ErrInvalidContract, est.RevisionID)
	}
	if wantRole != "" && est.Role != wantRole {
		return fmt.Errorf("%w: estimate %q role %q != %q", spec.ErrInvalidContract, est.RevisionID, est.Role, wantRole)
	}
	if *episodeID == "" {
		*episodeID = est.EpisodeID
	} else if est.EpisodeID != *episodeID {
		return fmt.Errorf("%w: estimate %q episode_id %q != %q", spec.ErrInvalidContract, est.RevisionID, est.EpisodeID, *episodeID)
	}
	if turn != nil {
		if *turn == 0 {
			*turn = est.Turn
		} else if est.Turn != *turn {
			return fmt.Errorf("%w: estimate %q turn %d != %d", spec.ErrInvalidContract, est.RevisionID, est.Turn, *turn)
		}
	}
	if len(est.SourceRefs) > spec.DefaultBudgets().MaxSourceRefs {
		return fmt.Errorf("%w: estimate %q source_refs exceeds %d", spec.ErrBudgetExceeded, est.RevisionID, spec.DefaultBudgets().MaxSourceRefs)
	}
	return nil
}

func filterAndClassifyPeers(
	in Input,
	cfg evalConfig,
	obsByID map[string]spec.Observation,
	activePrim, activeAlt *spec.Estimate,
) ([]spec.Challenge, map[string]spec.ChallengeReason, error) {
	badRefs := make(map[string]spec.ChallengeReason)
	if len(in.PeerChallenges) == 0 {
		return nil, badRefs, nil
	}
	if cfg.reviewMode == spec.ReviewPrivate {
		return nil, nil, fmt.Errorf("%w: private review mode cannot accept peer challenges", spec.ErrInvalidContract)
	}

	allowedSenders := make(map[spec.SwitchRole]struct{})
	hasEdgePolicy := len(cfg.edges) > 0 || cfg.reviewMode == spec.ReviewOverlapping
	if hasEdgePolicy {
		for _, edge := range cfg.edges {
			if edge.To == spec.SwitchThreeSixty && edge.From != spec.SwitchThreeSixty {
				if cfg.mask == nil || cfg.mask.Has(edge.From) {
					allowedSenders[edge.From] = struct{}{}
				}
			}
		}
	}

	var valid []spec.Challenge
	for _, pch := range in.PeerChallenges {
		if err := pch.Validate(); err != nil {
			continue
		}
		if pch.SourceCheck == spec.SwitchThreeSixty {
			continue
		}
		if cfg.episodeID != "" && pch.EpisodeID != cfg.episodeID {
			continue
		}
		if !matchesActiveRevision(pch.TargetRevisionID, activePrim, activeAlt) {
			continue
		}
		if cfg.mask != nil && !cfg.mask.Has(pch.SourceCheck) {
			continue
		}
		if hasEdgePolicy {
			if _, ok := allowedSenders[pch.SourceCheck]; !ok {
				continue
			}
		}
		valid = append(valid, pch)
	}
	slices.SortFunc(valid, compareChallenge)

	for _, pch := range valid {
		switch pch.ReasonCode {
		case spec.ReasonLineageBreak, spec.ReasonStaleReference, spec.ReasonMissingDependency,
			spec.ReasonSharedOriginEcho, spec.ReasonSubjectMismatch, spec.ReasonReferentShift:
			for _, ref := range pch.ConflictingRefs {
				if _, exists := obsByID[ref]; exists {
					badRefs[ref] = pch.ReasonCode
				}
			}
		case spec.ReasonAxisMismatch:
			for _, ref := range pch.ConflictingRefs {
				if obs, exists := obsByID[ref]; exists {
					cf := fari.CoordinateFrame(obs.CoordinateFrame)
					// Only mark non-mirrored or invalid frames compromised by peer AxisMismatch;
					// Switch C independently checks TransformLineage consistency for mirrored frames.
					if !cf.Valid() || cf == fari.FrameUnknown || (!cf.IsMirroredHorizontal() && !cf.IsMirroredVertical()) {
						badRefs[ref] = pch.ReasonCode
					}
				}
			}
		}
	}
	return valid, badRefs, nil
}
