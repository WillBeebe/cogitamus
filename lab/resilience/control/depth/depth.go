// Package depth implements Pkg 02 Depth Switch D for Cogitamus resilient
// intelligence (resilience-v1).
//
// Switch D traces each Estimate attribute through SourceRefs -> spec.Observation
// -> transitive ParentIDs -> SourceRoot using spec.DerivedRoots, TransformLineage,
// and fari coordinate-frame/axis checks (fari.IsFrameCompatibleWithMain,
// fari.SplitPosition). It distinguishes ObsAvailable, ObsMissing, and ObsExpired
// and emits deterministic, bounded spec.Challenge objects alongside detailed trace
// diagnostics.
//
// This package is strictly worker-facing: it imports only the Go standard
// library, lab/resilience/spec, and lab/resilience/fari, never imports
// lab/resilience/sealed or sibling Wave 1 packages, and uses no global RNG.
package depth

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const defaultReplyWindow int64 = 300

var canonicalFieldOrder = []spec.EstimateField{
	spec.FieldObject,
	spec.FieldColor,
	spec.FieldHorizontal,
	spec.FieldVertical,
	spec.FieldAction,
}

var challengePriorityOrder = []spec.EstimateField{
	spec.FieldHorizontal,
	spec.FieldVertical,
	spec.FieldObject,
	spec.FieldColor,
	spec.FieldAction,
}

// Input configures a deterministic Depth Switch D evaluation over one Estimate
// and its available Observations.
type Input struct {
	Plan                *spec.RunPlan        `json:"plan,omitempty"`
	ControlMask         *spec.ControlMask    `json:"control_mask,omitempty"`
	ReviewMode          spec.ReviewMode      `json:"review_mode,omitempty"`
	Disabled            bool                 `json:"disabled,omitempty"`
	Pass                int                  `json:"pass,omitempty"`
	Estimate            spec.Estimate        `json:"estimate"`
	Observations        []spec.Observation   `json:"observations"`
	PeerChallenges      []spec.Challenge     `json:"peer_challenges,omitempty"`
	TargetFields        []spec.EstimateField `json:"target_fields,omitempty"`
	TargetSubject       string               `json:"target_subject,omitempty"`
	ObservationSubjects map[string]string    `json:"observation_subjects,omitempty"`
	LegacyPosition      string               `json:"legacy_position,omitempty"`
	EvaluationTime      int64                `json:"evaluation_time,omitempty"`
	RemainingRounds     *int                 `json:"remaining_rounds,omitempty"`
	ReplyDeadline       int64                `json:"reply_deadline,omitempty"`
	MaxChallenges       int                  `json:"max_challenges,omitempty"`
	DefectsOnly         bool                 `json:"defects_only,omitempty"`
}

// ObservationTrace records the lineage, status, transform, and coordinate-frame
// diagnostics for one observation visited during depth tracing.
type ObservationTrace struct {
	ID                       string                 `json:"id"`
	Present                  bool                   `json:"present"`
	EpisodeID                string                 `json:"episode_id,omitempty"`
	SourceRoot               string                 `json:"source_root,omitempty"`
	DerivedRoots             []string               `json:"derived_roots"`
	ParentIDs                []string               `json:"parent_ids"`
	MissingParents           []string               `json:"missing_parents"`
	CyclePath                []string               `json:"cycle_path"`
	TransformLineage         []string               `json:"transform_lineage"`
	ResolvedTransforms       []string               `json:"resolved_transforms"`
	CoordinateFrame          string                 `json:"coordinate_frame,omitempty"`
	Status                   spec.ObservationStatus `json:"status"`
	EffectiveStatus          spec.ObservationStatus `json:"effective_status"`
	AcquisitionTime          int64                  `json:"acquisition_time"`
	ExpiryTime               int64                  `json:"expiry_time"`
	Turn                     int                    `json:"turn"`
	Dependencies             spec.DependencyLabels  `json:"dependencies"`
	Depth                    int                    `json:"depth"`
	LineageValid             bool                   `json:"lineage_valid"`
	LineageError             string                 `json:"lineage_error,omitempty"`
	FrameCompatibleHoriz     bool                   `json:"frame_compatible_horiz"`
	FrameCompatibleVert      bool                   `json:"frame_compatible_vert"`
	FrameConsistentHoriz     bool                   `json:"frame_consistent_horiz"`
	FrameConsistentVert      bool                   `json:"frame_consistent_vert"`
	SubjectRecorded          string                 `json:"subject_recorded,omitempty"`
	SubjectMatches           bool                   `json:"subject_matches"`
	HorizFlipped             bool                   `json:"horiz_flipped"`
	VertFlipped              bool                   `json:"vert_flipped"`
	MixedHorizTransformState bool                   `json:"mixed_horiz_transform_state"`
	MixedVertTransformState  bool                   `json:"mixed_vert_transform_state"`
}

// FieldTrace captures per-attribute depth verification diagnostics for one
// spec.EstimateField.
type FieldTrace struct {
	Field           spec.EstimateField   `json:"field"`
	Value           string               `json:"value"`
	Unknown         bool                 `json:"unknown"`
	MarkedUnknown   bool                 `json:"marked_unknown"`
	ReasonCode      spec.ChallengeReason `json:"reason_code"`
	Supported       bool                 `json:"supported"`
	AxisValid       bool                 `json:"axis_valid"`
	FrameCompatible bool                 `json:"frame_compatible"`
	SubjectValid    bool                 `json:"subject_valid"`
	SupportingRefs  []string             `json:"supporting_refs"`
	ConflictingRefs []string             `json:"conflicting_refs"`
	MissingRefs     []string             `json:"missing_refs"`
	Roots           []string             `json:"roots"`
	TransformChain  []string             `json:"transform_chain"`
	PeerChallengeID string               `json:"peer_challenge_id,omitempty"`
	ProposedValue   string               `json:"proposed_value,omitempty"`
	Detail          string               `json:"detail,omitempty"`
}

// Result bundles the bounded spec.Challenge slice and deterministic trace
// diagnostics emitted by Evaluate.
type Result struct {
	ContractVersion     string             `json:"contract_version"`
	Check               spec.SwitchRole    `json:"check"`
	Disabled            bool               `json:"disabled"`
	RevisionID          string             `json:"revision_id"`
	EpisodeID           string             `json:"episode_id"`
	Subject             string             `json:"subject"`
	EventTime           int64              `json:"event_time"`
	EvaluationTime      int64              `json:"evaluation_time"`
	ValidLineage        bool               `json:"valid_lineage"`
	Roots               []string           `json:"roots"`
	DistinctRoots       int                `json:"distinct_roots"`
	Challenges          []spec.Challenge   `json:"challenges"`
	EmittedChallenges   int                `json:"emitted_challenges"`
	CandidateChallenges int                `json:"candidate_challenges"`
	BoundedByBudget     bool               `json:"bounded_by_budget"`
	Fields              []FieldTrace       `json:"fields"`
	Observations        []ObservationTrace `json:"observations"`
}

type evalConfig struct {
	disabled        bool
	defectsOnly     bool
	budgets         spec.BudgetLimits
	maxChallenges   int
	remainingRounds int
	replyDeadline   int64
	checkTime       int64
	fields          []spec.EstimateField
}

// Evaluate traces Estimate attributes through SourceRefs -> Observation ->
// transitive ParentIDs -> SourceRoot and returns bounded spec.Challenge objects
// plus deterministic trace diagnostics.
func Evaluate(in Input) (Result, error) {
	if !spec.IsValidID(in.Estimate.RevisionID) {
		return Result{}, fmt.Errorf("%w: invalid estimate revision_id %q", spec.ErrInvalidID, in.Estimate.RevisionID)
	}
	if !spec.IsValidID(in.Estimate.EpisodeID) {
		return Result{}, fmt.Errorf("%w: invalid estimate episode_id %q", spec.ErrInvalidID, in.Estimate.EpisodeID)
	}
	if in.Plan != nil {
		if err := in.Plan.Validate(); err != nil {
			return Result{}, err
		}
	}
	if in.ReviewMode != "" && !in.ReviewMode.Valid() {
		return Result{}, fmt.Errorf("%w: invalid review_mode %q", spec.ErrInvalidContract, in.ReviewMode)
	}

	cfg, err := resolveConfig(in)
	if err != nil {
		return Result{}, err
	}

	res := Result{
		ContractVersion: spec.ContractVersion,
		Check:           spec.SwitchDepth,
		Disabled:        cfg.disabled,
		RevisionID:      in.Estimate.RevisionID,
		EpisodeID:       in.Estimate.EpisodeID,
		Subject:         in.Estimate.Subject,
		EventTime:       in.Estimate.EventTime,
		EvaluationTime:  cfg.checkTime,
		Roots:           []string{},
		Challenges:      []spec.Challenge{},
		Fields:          []FieldTrace{},
		Observations:    []ObservationTrace{},
	}
	if cfg.disabled {
		return res, nil
	}

	obsByID := make(map[string]spec.Observation, len(in.Observations))
	for _, obs := range in.Observations {
		if !spec.IsValidID(obs.ID) {
			return Result{}, fmt.Errorf("%w: invalid observation id %q", spec.ErrInvalidID, obs.ID)
		}
		if _, dup := obsByID[obs.ID]; dup {
			return Result{}, fmt.Errorf("%w: duplicate observation id %q", spec.ErrInvalidContract, obs.ID)
		}
		obsByID[obs.ID] = obs
	}

	tracer := newDAGTracer(in, obsByID, cfg.checkTime)
	estRefs := sortedUnique(in.Estimate.SourceRefs)
	for _, ref := range estRefs {
		tracer.trace(ref)
	}
	peerChals := filterPeerChallenges(in.PeerChallenges, in.Estimate.RevisionID)
	for _, pch := range peerChals {
		for _, ref := range pch.SupportingRefs {
			tracer.trace(ref)
		}
		for _, ref := range pch.ConflictingRefs {
			tracer.trace(ref)
		}
	}

	estRootSet := make(map[string]struct{})
	estLineageOK := len(estRefs) > 0
	for _, ref := range estRefs {
		ot := tracer.traces[ref]
		if !ot.Present || ot.Status == spec.ObsMissing || ot.EffectiveStatus != spec.ObsAvailable || !ot.LineageValid {
			estLineageOK = false
			continue
		}
		for _, r := range ot.DerivedRoots {
			estRootSet[r] = struct{}{}
		}
	}
	res.Roots = sortedKeys(estRootSet)
	res.DistinctRoots = len(res.Roots)
	res.ValidLineage = estLineageOK && res.DistinctRoots > 0

	fieldMap := make(map[spec.EstimateField]FieldTrace, len(cfg.fields))
	for _, field := range cfg.fields {
		ft := evaluateField(in, tracer, peerChals, field, cfg.checkTime)
		res.Fields = append(res.Fields, ft)
		fieldMap[field] = ft
	}

	visitedIDs := make([]string, 0, len(tracer.traces))
	for id := range tracer.traces {
		visitedIDs = append(visitedIDs, id)
	}
	slices.Sort(visitedIDs)
	for _, id := range visitedIDs {
		res.Observations = append(res.Observations, tracer.traces[id])
	}

	challenges, candCount, bounded, err := buildBoundedChallenges(in.Estimate, fieldMap, cfg)
	if err != nil {
		return Result{}, err
	}
	res.Challenges = challenges
	res.EmittedChallenges = len(challenges)
	res.CandidateChallenges = candCount
	res.BoundedByBudget = bounded

	return res, nil
}

func resolveConfig(in Input) (evalConfig, error) {
	budgets := spec.DefaultBudgets()
	if in.Plan != nil {
		budgets = in.Plan.Budgets
	}

	disabled := in.Disabled
	if in.ControlMask != nil && !in.ControlMask.Depth {
		disabled = true
	} else if in.Plan != nil && !in.Plan.ControlMask.Depth {
		disabled = true
	}

	maxChallenges := budgets.MaxChallengesPerCheck
	if in.MaxChallenges < 0 {
		return evalConfig{}, fmt.Errorf("%w: negative max_challenges %d", spec.ErrBudgetExceeded, in.MaxChallenges)
	}
	if in.MaxChallenges > 0 {
		if in.MaxChallenges > budgets.MaxChallengesPerCheck {
			return evalConfig{}, fmt.Errorf("%w: max_challenges %d exceeds budget %d", spec.ErrBudgetExceeded, in.MaxChallenges, budgets.MaxChallengesPerCheck)
		}
		maxChallenges = in.MaxChallenges
	}

	reviewMode := in.ReviewMode
	if reviewMode == "" && in.Plan != nil {
		reviewMode = in.Plan.ReviewMode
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

	replyDeadline := in.ReplyDeadline
	if replyDeadline < 0 {
		return evalConfig{}, fmt.Errorf("%w: negative reply_deadline %d", spec.ErrInvalidContract, replyDeadline)
	}
	if replyDeadline == 0 {
		baseTime := in.Estimate.EventTime
		if baseTime < 0 {
			baseTime = 0
		}
		replyDeadline = baseTime + defaultReplyWindow
	}

	checkTime := in.EvaluationTime
	if in.Estimate.EventTime > checkTime {
		checkTime = in.Estimate.EventTime
	}

	fields := canonicalFieldOrder
	if len(in.TargetFields) > 0 {
		seen := make(map[spec.EstimateField]struct{}, len(in.TargetFields))
		fields = make([]spec.EstimateField, 0, len(in.TargetFields))
		for _, f := range in.TargetFields {
			if !f.Valid() {
				return evalConfig{}, fmt.Errorf("%w: invalid target_field %q", spec.ErrInvalidVocab, f)
			}
			if _, dup := seen[f]; dup {
				continue
			}
			seen[f] = struct{}{}
			fields = append(fields, f)
		}
	}

	return evalConfig{
		disabled:        disabled,
		defectsOnly:     in.DefectsOnly,
		budgets:         budgets,
		maxChallenges:   maxChallenges,
		remainingRounds: remRounds,
		replyDeadline:   replyDeadline,
		checkTime:       checkTime,
		fields:          fields,
	}, nil
}

func filterPeerChallenges(chals []spec.Challenge, revisionID string) []spec.Challenge {
	var out []spec.Challenge
	for _, ch := range chals {
		if ch.TargetRevisionID == revisionID && ch.ProposedValue != "" && ch.ProposedValue != spec.Unknown {
			out = append(out, ch)
		}
	}
	slices.SortFunc(out, func(a, b spec.Challenge) int {
		return strings.Compare(a.ChallengeID, b.ChallengeID)
	})
	return out
}

func buildBoundedChallenges(
	est spec.Estimate,
	fieldMap map[spec.EstimateField]FieldTrace,
	cfg evalConfig,
) (challenges []spec.Challenge, candidateCount int, bounded bool, err error) {
	var defects []FieldTrace
	var corroborated []FieldTrace

	for _, field := range challengePriorityOrder {
		ft, ok := fieldMap[field]
		if !ok {
			continue
		}
		if ft.ReasonCode == spec.ReasonCorroboratedDepth {
			if !cfg.defectsOnly {
				corroborated = append(corroborated, ft)
			}
		} else {
			defects = append(defects, ft)
		}
	}

	slices.SortStableFunc(defects, func(a, b FieldTrace) int {
		ra, rb := reasonSeverityRank(a.ReasonCode), reasonSeverityRank(b.ReasonCode)
		if ra != rb {
			return ra - rb
		}
		return fieldPriorityIndex(a.Field) - fieldPriorityIndex(b.Field)
	})

	ordered := make([]FieldTrace, 0, len(defects)+len(corroborated))
	ordered = append(ordered, defects...)
	ordered = append(ordered, corroborated...)

	candidateCount = len(ordered)
	limit := min(cfg.maxChallenges, len(ordered))
	bounded = candidateCount > limit

	challenges = make([]spec.Challenge, 0, limit)
	for _, ft := range ordered[:limit] {
		ch := makeChallenge(est, ft, cfg)
		if err := ch.Validate(); err != nil {
			return nil, 0, false, fmt.Errorf("depth: generated invalid challenge for %s: %w", ft.Field, err)
		}
		challenges = append(challenges, ch)
	}
	return challenges, candidateCount, bounded, nil
}

func makeChallenge(est spec.Estimate, ft FieldTrace, cfg evalConfig) spec.Challenge {
	maxRefs := cfg.budgets.MaxSourceRefs
	support := boundValidRefs(ft.SupportingRefs, nil, maxRefs)
	conflict := boundValidRefs(ft.ConflictingRefs, support, maxRefs)

	ch := spec.Challenge{
		ChallengeID:      makeChallengeID(est.RevisionID, ft.Field, ft.ReasonCode),
		EpisodeID:        est.EpisodeID,
		SourceCheck:      spec.SwitchDepth,
		TargetRevisionID: est.RevisionID,
		TargetField:      ft.Field,
		ReasonCode:       ft.ReasonCode,
		SupportingRefs:   support,
		ConflictingRefs:  conflict,
		RemainingRounds:  cfg.remainingRounds,
		ReplyDeadline:    cfg.replyDeadline,
	}

	if ft.ReasonCode == spec.ReasonCorroboratedDepth {
		if ft.ProposedValue != "" && ft.ProposedValue != spec.Unknown && spec.ValidateSceneField(ft.Field, ft.ProposedValue) == nil {
			ch.ProposedValue = ft.ProposedValue
		}
	} else {
		if ft.Value != "" && ft.Value != spec.Unknown && spec.ValidateSceneField(ft.Field, ft.Value) == nil {
			ch.RivalValue = ft.Value
		}
	}
	return ch
}

func makeChallengeID(revisionID string, field spec.EstimateField, reason spec.ChallengeReason) string {
	cand := fmt.Sprintf("chal-d-%s-%s-%s", revisionID, field, reason)
	if len(cand) <= spec.MaxIDLen && spec.IsValidID(cand) {
		return cand
	}
	digest := spec.SHA256Hex([]byte(cand))[:16]
	prefix := revisionID
	if len(prefix) > 32 {
		prefix = prefix[:32]
	}
	id := fmt.Sprintf("chal-d-%s-%s-%s", prefix, field, digest)
	if len(id) > spec.MaxIDLen {
		return id[:spec.MaxIDLen]
	}
	return id
}

func reasonSeverityRank(r spec.ChallengeReason) int {
	switch r {
	case spec.ReasonLineageBreak:
		return 0
	case spec.ReasonMissingDependency:
		return 1
	case spec.ReasonStaleReference:
		return 2
	case spec.ReasonSubjectMismatch:
		return 3
	case spec.ReasonAxisMismatch:
		return 4
	case spec.ReasonCorroboratedDepth:
		return 5
	default:
		return 6
	}
}

func fieldPriorityIndex(f spec.EstimateField) int {
	for i, pf := range challengePriorityOrder {
		if pf == f {
			return i
		}
	}
	return len(challengePriorityOrder)
}

func estimateFieldValue(e spec.Estimate, field spec.EstimateField) string {
	switch field {
	case spec.FieldObject:
		return e.Object
	case spec.FieldColor:
		return e.Color
	case spec.FieldHorizontal:
		return e.Horizontal
	case spec.FieldVertical:
		return e.Vertical
	case spec.FieldAction:
		return e.Action
	default:
		return spec.Unknown
	}
}

func fieldMarkedUnknown(e spec.Estimate, field spec.EstimateField) bool {
	switch field {
	case spec.FieldObject:
		return e.Unknowns.Object
	case spec.FieldColor:
		return e.Unknowns.Color
	case spec.FieldHorizontal:
		return e.Unknowns.Horizontal
	case spec.FieldVertical:
		return e.Unknowns.Vertical
	case spec.FieldAction:
		return e.Unknowns.Action
	default:
		return true
	}
}

func boundValidRefs(refs, exclude []string, maxRefs int) []string {
	if maxRefs <= 0 || len(refs) == 0 {
		return []string{}
	}
	exSet := make(map[string]struct{}, len(exclude))
	for _, id := range exclude {
		exSet[id] = struct{}{}
	}
	seen := make(map[string]struct{}, len(refs))
	out := make([]string, 0, min(len(refs), maxRefs))
	for _, id := range sortedUnique(refs) {
		if !spec.IsValidID(id) {
			continue
		}
		if _, skip := exSet[id]; skip {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) >= maxRefs {
			break
		}
	}
	return out
}

func sortedUnique(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	set := make(map[string]struct{}, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		set[s] = struct{}{}
	}
	return sortedKeys(set)
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func nonNilStrings(s []string) []string {
	if len(s) == 0 {
		return []string{}
	}
	return slices.Clone(s)
}

func appendUniquePreserveOrder(base, extra []string) []string {
	out := make([]string, 0, len(base)+len(extra))
	seen := make(map[string]struct{}, len(base)+len(extra))
	for _, s := range base {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range extra {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
