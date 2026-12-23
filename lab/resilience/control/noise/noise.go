// Package noise implements Pkg 02 Noise Switch N for Cogitamus resilient
// intelligence (resilience-v1).
//
// Noise Switch N compares adjacent temporal readings of the same tracked
// subject and role across bounded turn and millisecond spans using the compiled
// Fari 2 classifier (fari.NoiseRoute). It detects and proposes bounded
// spec.Challenge repairs for transient single-step ABA flicker
// (ReasonFlickerRepair / ReasonTransientOutlier), preserves true step
// reversals and sustained motion (ReasonSustainedChange, zero false repair on
// A->B->B), and flags incomplete, stale, duplicated, or gap-exceeded windows
// (ReasonUnreliableWindow) with deterministic output order invariant to input
// slice permutations.
//
// This package is strictly worker-facing and imports only Go stdlib,
// lab/resilience/spec, and lab/resilience/fari.
package noise

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// DefaultMaxTurnSpan pins the default maximum Turn delta (next.Turn - prev.Turn)
	// for a 3-reading temporal window, matching fari.DefaultNoiseRouteInput().MaxSpan.
	DefaultMaxTurnSpan uint64 = 2

	// DefaultMaxFlickerMs pins the default maximum EventTime span (in ticks/ms)
	// across a 3-reading window (prev -> next) for bounded ABA flicker detection.
	DefaultMaxFlickerMs uint64 = 2000

	defaultReplyOffsetMS int64 = 100
)

var (
	// ErrInvalidInput reports malformed or inconsistent observations, estimates, or challenges.
	ErrInvalidInput = errors.New("noise: invalid input")

	// ErrInvalidConfig reports invalid Noise Switch N configuration bounds or fields.
	ErrInvalidConfig = errors.New("noise: invalid config")

	// ErrBudgetExceeded reports configuration or output counts exceeding frozen spec budgets.
	ErrBudgetExceeded = fmt.Errorf("noise: %w", spec.ErrBudgetExceeded)
)

// DefaultFields returns the default spatial axes checked when Config.Fields is empty.
func DefaultFields() []spec.EstimateField {
	return []spec.EstimateField{
		spec.FieldHorizontal,
		spec.FieldVertical,
	}
}

// AllFields returns an independent copy of all five bounded spec.EstimateFields.
func AllFields() []spec.EstimateField {
	return []spec.EstimateField{
		spec.FieldObject,
		spec.FieldColor,
		spec.FieldHorizontal,
		spec.FieldVertical,
		spec.FieldAction,
	}
}

// IsFlickerReason reports whether r is one of the transient ABA flicker challenge reasons.
func IsFlickerReason(r spec.ChallengeReason) bool {
	return r == spec.ReasonFlickerRepair || r == spec.ReasonTransientOutlier
}

// Config configures bounded temporal window checking for Noise Switch N.
type Config struct {
	// MaxTurnSpan bounds next.Turn - prev.Turn (defaults to DefaultMaxTurnSpan = 2).
	MaxTurnSpan uint64

	// MaxFlickerMs bounds next.EventTime - prev.EventTime in ticks/ms when timestamps
	// are populated (defaults to DefaultMaxFlickerMs = 2000).
	MaxFlickerMs uint64

	// Fields selects which EstimateFields to check (empty defaults to populated spatial
	// fields from DefaultFields, falling back to FieldHorizontal if all default fields are unknown).
	Fields []spec.EstimateField

	// Roles selects which EstimateRoles to inspect independently (empty defaults to [spec.RolePrimary]).
	Roles []spec.EstimateRole

	// FlickerReason selects the ChallengeReason emitted for ABA flicker repairs:
	// spec.ReasonFlickerRepair (default) or spec.ReasonTransientOutlier.
	FlickerReason spec.ChallengeReason

	// MaxChallenges overrides the maximum emitted spec.Challenge count (1..MaxChallengesPerCheck).
	MaxChallenges int

	// RemainingRounds sets RemainingRounds on emitted Challenges (0..MaxChallengeRounds).
	RemainingRounds int

	// ReplyDeadline, when > 0, sets an explicit positive ReplyDeadline on emitted Challenges.
	ReplyDeadline int64
}

// DefaultConfig returns the default bounded configuration for Noise Switch N.
func DefaultConfig() Config {
	return Config{
		MaxTurnSpan:   DefaultMaxTurnSpan,
		MaxFlickerMs:  DefaultMaxFlickerMs,
		FlickerReason: spec.ReasonFlickerRepair,
		MaxChallenges: spec.DefaultBudgets().MaxChallengesPerCheck,
	}
}

func (c Config) normalize(budgets spec.BudgetLimits) (Config, bool, error) {
	explicitFields := len(c.Fields) > 0
	out := c
	if out.MaxTurnSpan == 0 {
		out.MaxTurnSpan = DefaultMaxTurnSpan
	}
	if out.MaxFlickerMs == 0 {
		out.MaxFlickerMs = DefaultMaxFlickerMs
	}
	if !explicitFields {
		out.Fields = DefaultFields()
	} else {
		seen := make(map[spec.EstimateField]struct{}, len(out.Fields))
		dedup := make([]spec.EstimateField, 0, len(out.Fields))
		for _, f := range out.Fields {
			if !f.Valid() {
				return Config{}, false, fmt.Errorf("%w: unknown field %q", ErrInvalidConfig, f)
			}
			if _, ok := seen[f]; !ok {
				seen[f] = struct{}{}
				dedup = append(dedup, f)
			}
		}
		slices.Sort(dedup)
		out.Fields = dedup
	}
	if len(out.Roles) == 0 {
		out.Roles = []spec.EstimateRole{spec.RolePrimary}
	} else {
		seen := make(map[spec.EstimateRole]struct{}, len(out.Roles))
		dedup := make([]spec.EstimateRole, 0, len(out.Roles))
		for _, r := range out.Roles {
			if !r.Valid() {
				return Config{}, false, fmt.Errorf("%w: unknown role %q", ErrInvalidConfig, r)
			}
			if _, ok := seen[r]; !ok {
				seen[r] = struct{}{}
				dedup = append(dedup, r)
			}
		}
		slices.Sort(dedup)
		out.Roles = dedup
	}
	if out.FlickerReason == "" {
		out.FlickerReason = spec.ReasonFlickerRepair
	} else if !IsFlickerReason(out.FlickerReason) {
		return Config{}, false, fmt.Errorf("%w: invalid flicker reason %q", ErrInvalidConfig, out.FlickerReason)
	}
	if out.MaxChallenges == 0 {
		out.MaxChallenges = budgets.MaxChallengesPerCheck
	}
	if out.MaxChallenges < 0 || out.MaxChallenges > budgets.MaxChallengesPerCheck {
		return Config{}, false, fmt.Errorf("%w: max_challenges %d outside [1..%d]", ErrBudgetExceeded, out.MaxChallenges, budgets.MaxChallengesPerCheck)
	}
	if out.RemainingRounds < 0 || out.RemainingRounds > budgets.MaxChallengeRounds {
		return Config{}, false, fmt.Errorf("%w: remaining_rounds %d outside [0..%d]", ErrBudgetExceeded, out.RemainingRounds, budgets.MaxChallengeRounds)
	}
	if out.ReplyDeadline < 0 {
		return Config{}, false, fmt.Errorf("%w: negative reply_deadline %d", ErrInvalidConfig, out.ReplyDeadline)
	}
	return out, explicitFields, nil
}

// Request specifies a bounded Noise Switch N evaluation over an episode's
// worker-facing estimates and observations.
type Request struct {
	EpisodeID      string               `json:"episode_id"`
	Mask           spec.ControlMask     `json:"mask"`
	ReviewMode     spec.ReviewMode      `json:"review_mode"`
	ChallengeEdges []spec.ChallengeEdge `json:"challenge_edges"`
	Observations   []spec.Observation   `json:"observations"`
	Estimates      []spec.Estimate      `json:"estimates"`
	PeerChallenges []spec.Challenge     `json:"peer_challenges"`
	Budgets        spec.BudgetLimits    `json:"budgets"`
	Config         Config               `json:"config"`
}

// WindowInput captures a single 3-reading temporal window (Prev, Curr, Next)
// for direct bounded noise classification via CheckNoiseBounded.
type WindowInput struct {
	Prev         spec.Estimate
	HasPrev      bool
	Curr         spec.Estimate
	HasCurr      bool
	Next         spec.Estimate
	HasNext      bool
	Field        spec.EstimateField
	Observations map[string]spec.Observation
	MaxTurnSpan  uint64
	MaxFlickerMs uint64
}

// WindowCheck holds the deterministic Fari 2 classification and validated
// reference sets for one 3-reading temporal window.
type WindowCheck struct {
	Verdict         fari.NoiseVerdict    `json:"verdict"`
	RouteInput      fari.NoiseRouteInput `json:"route_input"`
	WindowSpan      uint64               `json:"window_span"`
	MaxSpan         uint64               `json:"max_span"`
	TurnSpan        uint64               `json:"turn_span"`
	TimeSpanMs      uint64               `json:"time_span_ms"`
	PrevValue       string               `json:"prev_value"`
	CurrValue       string               `json:"curr_value"`
	NextValue       string               `json:"next_value"`
	SupportingRefs  []string             `json:"supporting_refs"`
	ConflictingRefs []string             `json:"conflicting_refs"`
	PrevRefs        []string             `json:"prev_refs"`
	CurrRefs        []string             `json:"curr_refs"`
	NextRefs        []string             `json:"next_refs"`
}

// WindowAssessment records Noise Switch N's classification for one reading and
// field in an evaluated stream.
type WindowAssessment struct {
	EpisodeID        string               `json:"episode_id"`
	Subject          string               `json:"subject"`
	Role             spec.EstimateRole    `json:"role"`
	Field            spec.EstimateField   `json:"field"`
	Turn             int                  `json:"turn"`
	EventTime        int64                `json:"event_time"`
	TargetRevisionID string               `json:"target_revision_id"`
	PrevRevisionID   string               `json:"prev_revision_id,omitempty"`
	NextRevisionID   string               `json:"next_revision_id,omitempty"`
	PrevValue        string               `json:"prev_value,omitempty"`
	CurrValue        string               `json:"curr_value,omitempty"`
	NextValue        string               `json:"next_value,omitempty"`
	WindowSpan       uint64               `json:"window_span"`
	MaxSpan          uint64               `json:"max_span"`
	TurnSpan         uint64               `json:"turn_span"`
	TimeSpanMs       uint64               `json:"time_span_ms"`
	Verdict          fari.NoiseVerdict    `json:"verdict"`
	ReasonCode       spec.ChallengeReason `json:"reason_code,omitempty"`
	Repaired         bool                 `json:"repaired"`
	ProposedValue    string               `json:"proposed_value,omitempty"`
	RivalValue       string               `json:"rival_value,omitempty"`
	Preserved        bool                 `json:"preserved"`
	Unreliable       bool                 `json:"unreliable"`
	Disputed         bool                 `json:"disputed"`
	SupportingRefs   []string             `json:"supporting_refs"`
	ConflictingRefs  []string             `json:"conflicting_refs"`
}

// Result collects deterministic Noise Switch N assessments and bounded
// spec.Challenge outputs. When ControlMask.Noise is false, Active is false and
// zero challenges or assessments are emitted.
type Result struct {
	Active            bool               `json:"active"`
	EpisodeID         string             `json:"episode_id"`
	Windows           []WindowAssessment `json:"windows"`
	Challenges        []spec.Challenge   `json:"challenges"`
	FlickerRepairs    int                `json:"flicker_repairs"`
	SustainedChanges  int                `json:"sustained_changes"`
	UnreliableWindows int                `json:"unreliable_windows"`
	DisputedWindows   int                `json:"disputed_windows"`
	StableWindows     int                `json:"stable_windows"`
}

// EvaluateEpisode runs Noise Switch N against a spec.RunPlan and its worker-facing records.
func EvaluateEpisode(plan spec.RunPlan, observations []spec.Observation, estimates []spec.Estimate, cfg Config) (Result, error) {
	if err := plan.Validate(); err != nil {
		return Result{}, err
	}
	return Evaluate(Request{
		Mask:           plan.ControlMask,
		ReviewMode:     plan.ReviewMode,
		ChallengeEdges: plan.ChallengeEdges,
		Observations:   observations,
		Estimates:      estimates,
		Budgets:        plan.Budgets,
		Config:         cfg,
	})
}

// Revise re-evaluates Noise Switch N in pass 2 (ReviewOverlapping) with eligible
// first-pass peer challenges. In private mode or when Noise has no active inbound
// challenge edges, Revise preserves pass-1 behavior identically.
func Revise(plan spec.RunPlan, observations []spec.Observation, estimates []spec.Estimate, peerChallenges []spec.Challenge, cfg Config) (Result, error) {
	if err := plan.Validate(); err != nil {
		return Result{}, err
	}
	return Evaluate(Request{
		Mask:           plan.ControlMask,
		ReviewMode:     plan.ReviewMode,
		ChallengeEdges: plan.ChallengeEdges,
		Observations:   observations,
		Estimates:      estimates,
		PeerChallenges: peerChallenges,
		Budgets:        plan.Budgets,
		Config:         cfg,
	})
}

// Evaluate runs Noise Switch N across adjacent temporal readings of each tracked
// subject and role, returning deterministically ordered WindowAssessments and
// budget-bounded spec.Challenges.
func Evaluate(req Request) (Result, error) {
	budgets := req.Budgets
	if budgets == (spec.BudgetLimits{}) {
		budgets = spec.DefaultBudgets()
	}
	if err := budgets.Within(spec.DefaultBudgets()); err != nil {
		return Result{}, err
	}
	cfg, explicitFields, err := req.Config.normalize(budgets)
	if err != nil {
		return Result{}, err
	}
	if req.ReviewMode != "" && !req.ReviewMode.Valid() {
		return Result{}, fmt.Errorf("%w: invalid review_mode %q", ErrInvalidInput, req.ReviewMode)
	}
	if !req.Mask.Noise {
		return Result{
			Active:     false,
			EpisodeID:  req.EpisodeID,
			Windows:    []WindowAssessment{},
			Challenges: []spec.Challenge{},
		}, nil
	}

	obsIdx, err := indexObservations(req.Observations)
	if err != nil {
		return Result{}, err
	}

	episodeID, groups, groupKeys, err := groupEstimates(req.EpisodeID, req.Estimates, cfg.Roles)
	if err != nil {
		return Result{}, err
	}

	var assessments []WindowAssessment
	var candidates []challengeCandidate

	for _, key := range groupKeys {
		series := groups[key]
		if len(series) == 0 {
			continue
		}
		fields := selectFieldsForSeries(series, cfg.Fields, explicitFields)
		w, c, err := evaluateSeries(episodeID, series, fields, obsIdx, cfg, budgets)
		if err != nil {
			return Result{}, err
		}
		assessments = append(assessments, w...)
		candidates = append(candidates, c...)
	}

	if req.ReviewMode == spec.ReviewOverlapping && len(req.PeerChallenges) > 0 {
		assessments, candidates = applyPeerChallenges(
			episodeID,
			req.Mask,
			req.ChallengeEdges,
			req.PeerChallenges,
			obsIdx,
			assessments,
			candidates,
			cfg,
			budgets,
		)
	}

	sortAssessments(assessments)
	boundedChallenges, err := finalizeChallenges(candidates, cfg.MaxChallenges)
	if err != nil {
		return Result{}, err
	}

	res := Result{
		Active:     true,
		EpisodeID:  episodeID,
		Windows:    nonNilSlice(assessments),
		Challenges: boundedChallenges,
	}
	for _, a := range res.Windows {
		switch a.Verdict {
		case fari.NoiseFlickerRepair:
			res.FlickerRepairs++
		case fari.NoiseSustainedChange:
			res.SustainedChanges++
		case fari.NoiseUnreliableWindow:
			res.UnreliableWindows++
		case fari.NoiseDisputed:
			res.DisputedWindows++
		case fari.NoiseStable:
			res.StableWindows++
		}
	}
	return res, nil
}

// CheckNoiseBounded evaluates a single 3-reading window (Prev, Curr, Next) on
// Field against MaxTurnSpan and MaxFlickerMs using fari.NoiseRoute.
func CheckNoiseBounded(in WindowInput) (WindowCheck, error) {
	if !in.Field.Valid() {
		return WindowCheck{}, fmt.Errorf("%w: invalid field %q", ErrInvalidConfig, in.Field)
	}
	maxTurnSpan := in.MaxTurnSpan
	if maxTurnSpan == 0 {
		maxTurnSpan = DefaultMaxTurnSpan
	}
	maxFlickerMs := in.MaxFlickerMs
	if maxFlickerMs == 0 {
		maxFlickerMs = DefaultMaxFlickerMs
	}

	prevVal := estimateFieldValue(in.Prev, in.Field)
	currVal := estimateFieldValue(in.Curr, in.Field)
	nextVal := estimateFieldValue(in.Next, in.Field)

	var turnSpan uint64
	if in.HasPrev && in.HasNext && in.Next.Turn > in.Prev.Turn {
		turnSpan = uint64(in.Next.Turn - in.Prev.Turn)
	}
	var timeSpan uint64
	if in.HasPrev && in.HasNext && in.Next.EventTime > in.Prev.EventTime {
		timeSpan = uint64(in.Next.EventTime - in.Prev.EventTime)
	}

	sameSubject := checkSubjectAndFrameContinuity(in)
	windowSpan, maxSpan := selectBoundedSpan(in, turnSpan, timeSpan, maxTurnSpan, maxFlickerMs)

	windowEvalTime := in.Curr.EventTime
	if in.HasNext && in.Next.EventTime > windowEvalTime {
		windowEvalTime = in.Next.EventTime
	}

	prevRefs, prevRefOK := validReadingRefs(in.Prev, in.HasPrev, windowEvalTime, in.Observations)
	currRefs, currRefOK := validReadingRefs(in.Curr, in.HasCurr, in.Curr.EventTime, in.Observations)
	nextRefs, nextRefOK := validReadingRefs(in.Next, in.HasNext, windowEvalTime, in.Observations)

	prevKnown := in.HasPrev && isReadableValue(in.Prev, prevVal) && prevRefOK
	currKnown := in.HasCurr && isReadableValue(in.Curr, currVal) && currRefOK
	nextKnown := in.HasNext && isReadableValue(in.Next, nextVal) && nextRefOK

	// Reject duplicated or copied observations across prev and next so a single
	// observation cannot manufacture corroboration for ABA flicker repair.
	if prevKnown && nextKnown && !hasIndependentTemporalEvidence(in.Observations, prevRefs, nextRefs) {
		nextKnown = false
	}

	routeIn := fari.NoiseRouteInput{
		SameSubject: sameSubject,
		WindowSpan:  windowSpan,
		MaxSpan:     maxSpan,
		PrevKnown:   prevKnown,
		CurrKnown:   currKnown,
		NextKnown:   nextKnown,
		PrevEqCurr:  prevKnown && currKnown && prevVal == currVal,
		PrevEqNext:  prevKnown && nextKnown && prevVal == nextVal,
		CurrEqNext:  currKnown && nextKnown && currVal == nextVal,
	}

	rawVerdict, err := fari.NoiseRoute(routeIn)
	if err != nil {
		return WindowCheck{}, fmt.Errorf("noise: fari.NoiseRoute failed: %w", err)
	}

	return WindowCheck{
		Verdict:    fari.NoiseVerdict(rawVerdict),
		RouteInput: routeIn,
		WindowSpan: windowSpan,
		MaxSpan:    maxSpan,
		TurnSpan:   turnSpan,
		TimeSpanMs: timeSpan,
		PrevValue:  prevVal,
		CurrValue:  currVal,
		NextValue:  nextVal,
		PrevRefs:   prevRefs,
		CurrRefs:   currRefs,
		NextRefs:   nextRefs,
	}, nil
}

// ValidateChallenge verifies that ch is a valid Noise Switch N challenge
// consistent with observations and estimates (rejecting wrong-way repairs on
// A->B->B or ungrounded/disabled challenges).
func ValidateChallenge(ch spec.Challenge, mask spec.ControlMask, observations []spec.Observation, estimates []spec.Estimate, cfg Config) error {
	if !mask.Noise {
		return fmt.Errorf("%w: Noise Switch N is disabled in ControlMask", ErrInvalidInput)
	}
	if err := ch.Validate(); err != nil {
		return err
	}
	if ch.SourceCheck != spec.SwitchNoise {
		return fmt.Errorf("%w: expected source_check %q, got %q", ErrInvalidInput, spec.SwitchNoise, ch.SourceCheck)
	}
	switch ch.ReasonCode {
	case spec.ReasonFlickerRepair, spec.ReasonTransientOutlier, spec.ReasonSustainedChange, spec.ReasonUnreliableWindow:
	default:
		return fmt.Errorf("%w: unsupported noise reason_code %q", ErrInvalidInput, ch.ReasonCode)
	}

	normCfg, _, err := cfg.normalize(spec.DefaultBudgets())
	if err != nil {
		return err
	}
	obsIdx, err := indexObservations(observations)
	if err != nil {
		return err
	}
	_, groups, _, err := groupEstimates(ch.EpisodeID, estimates, []spec.EstimateRole{spec.RolePrimary, spec.RoleAlternate, spec.RoleResolver})
	if err != nil {
		return err
	}

	foundSeries, foundIdx := findTargetInGroups(groups, ch.TargetRevisionID)
	if foundIdx < 0 {
		return fmt.Errorf("%w: target revision %q not found", ErrInvalidInput, ch.TargetRevisionID)
	}

	var prev, next spec.Estimate
	var hasPrev, hasNext bool
	curr := foundSeries[foundIdx]
	if foundIdx > 0 {
		prev = foundSeries[foundIdx-1]
		hasPrev = true
	}
	if foundIdx+1 < len(foundSeries) {
		next = foundSeries[foundIdx+1]
		hasNext = true
	}
	chk, err := CheckNoiseBounded(WindowInput{
		Prev:         prev,
		HasPrev:      hasPrev,
		Curr:         curr,
		HasCurr:      true,
		Next:         next,
		HasNext:      hasNext,
		Field:        ch.TargetField,
		Observations: obsIdx.byID,
		MaxTurnSpan:  normCfg.MaxTurnSpan,
		MaxFlickerMs: normCfg.MaxFlickerMs,
	})
	if err != nil {
		return err
	}

	if IsFlickerReason(ch.ReasonCode) {
		if chk.Verdict != fari.NoiseFlickerRepair {
			return fmt.Errorf("%w: %s challenge rejected for window verdict %q", ErrInvalidInput, ch.ReasonCode, chk.Verdict)
		}
		if ch.ProposedValue == "" || ch.ProposedValue != chk.PrevValue || ch.ProposedValue == chk.CurrValue {
			return fmt.Errorf("%w: wrong-way flicker proposed_value %q (want %q, curr %q)", ErrInvalidInput, ch.ProposedValue, chk.PrevValue, chk.CurrValue)
		}
		if len(ch.SupportingRefs) == 0 {
			return fmt.Errorf("%w: flicker repair requires supporting_refs", ErrInvalidInput)
		}
		atTime := max(curr.EventTime, next.EventTime)
		for _, ref := range ch.SupportingRefs {
			if len(obsIdx.byID) > 0 && !obsIdx.isAvailableAt(ref, atTime) {
				return fmt.Errorf("%w: supporting ref %q unavailable or expired", ErrInvalidInput, ref)
			}
		}
		return nil
	}

	if ch.ReasonCode == spec.ReasonSustainedChange {
		if chk.Verdict != fari.NoiseSustainedChange {
			return fmt.Errorf("%w: sustained_change challenge rejected for window verdict %q", ErrInvalidInput, chk.Verdict)
		}
		if ch.ProposedValue != "" && ch.ProposedValue != chk.CurrValue {
			return fmt.Errorf("%w: sustained_change must not alter curr value %q to %q", ErrInvalidInput, chk.CurrValue, ch.ProposedValue)
		}
		return nil
	}

	if chk.Verdict != fari.NoiseUnreliableWindow {
		return fmt.Errorf("%w: unreliable_window challenge rejected for window verdict %q", ErrInvalidInput, chk.Verdict)
	}
	return nil
}

type seriesKey struct {
	subject string
	role    spec.EstimateRole
}

func findTargetInGroups(groups map[seriesKey][]spec.Estimate, targetRevID string) ([]spec.Estimate, int) {
	for _, series := range groups {
		for i, e := range series {
			if e.RevisionID == targetRevID {
				return series, i
			}
		}
	}
	return nil, -1
}

func groupEstimates(reqEpisodeID string, estimates []spec.Estimate, allowedRoles []spec.EstimateRole) (string, map[seriesKey][]spec.Estimate, []seriesKey, error) {
	episodeID := reqEpisodeID
	seenRevs := make(map[string]struct{}, len(estimates))
	groups := make(map[seriesKey][]spec.Estimate)

	for _, est := range estimates {
		if !spec.IsValidID(est.RevisionID) {
			return "", nil, nil, fmt.Errorf("%w: invalid revision_id %q", ErrInvalidInput, est.RevisionID)
		}
		if _, dup := seenRevs[est.RevisionID]; dup {
			return "", nil, nil, fmt.Errorf("%w: duplicate revision_id %q", ErrInvalidInput, est.RevisionID)
		}
		seenRevs[est.RevisionID] = struct{}{}

		estEp := est.EpisodeID
		if estEp == "" {
			estEp = episodeID
		}
		if estEp == "" {
			estEp = "ep-noise"
		}
		if !spec.IsValidID(estEp) {
			return "", nil, nil, fmt.Errorf("%w: invalid episode_id %q", ErrInvalidInput, estEp)
		}
		if episodeID == "" {
			episodeID = estEp
		} else if est.EpisodeID != "" && est.EpisodeID != episodeID {
			return "", nil, nil, fmt.Errorf("%w: mixed episode_id %q vs %q", ErrInvalidInput, est.EpisodeID, episodeID)
		}
		est.EpisodeID = estEp

		if est.Turn < 1 || est.EventTime < 0 {
			return "", nil, nil, fmt.Errorf("%w: invalid turn/event_time on %q", ErrInvalidInput, est.RevisionID)
		}
		role := est.Role
		if role == "" {
			role = spec.RolePrimary
		} else if !role.Valid() {
			return "", nil, nil, fmt.Errorf("%w: invalid role %q on %q", ErrInvalidInput, est.Role, est.RevisionID)
		}
		est.Role = role

		if est.Status == spec.StatusRetracted {
			continue
		}
		if est.Status != "" && !est.Status.Valid() {
			return "", nil, nil, fmt.Errorf("%w: invalid status %q on %q", ErrInvalidInput, est.Status, est.RevisionID)
		}
		if !slices.Contains(allowedRoles, role) {
			continue
		}

		key := seriesKey{subject: est.Subject, role: role}
		groups[key] = append(groups[key], est)
	}

	keys := make([]seriesKey, 0, len(groups))
	for k, s := range groups {
		slices.SortFunc(s, compareEstimates)
		groups[k] = s
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b seriesKey) int {
		if c := cmp.Compare(a.subject, b.subject); c != 0 {
			return c
		}
		return cmp.Compare(a.role, b.role)
	})
	return episodeID, groups, keys, nil
}

func compareEstimates(a, b spec.Estimate) int {
	if c := cmp.Compare(a.Turn, b.Turn); c != 0 {
		return c
	}
	if c := cmp.Compare(a.EventTime, b.EventTime); c != 0 {
		return c
	}
	return cmp.Compare(a.RevisionID, b.RevisionID)
}

func selectFieldsForSeries(series []spec.Estimate, configured []spec.EstimateField, explicit bool) []spec.EstimateField {
	if explicit {
		return configured
	}
	var populated []spec.EstimateField
	for _, f := range configured {
		for _, est := range series {
			if v := estimateFieldValue(est, f); v != "" && v != spec.Unknown {
				populated = append(populated, f)
				break
			}
		}
	}
	if len(populated) == 0 {
		return []spec.EstimateField{spec.FieldHorizontal}
	}
	return populated
}

type challengeCandidate struct {
	priority  int
	turn      int
	eventTime int64
	subject   string
	role      spec.EstimateRole
	challenge spec.Challenge
}

func evaluateSeries(
	episodeID string,
	series []spec.Estimate,
	fields []spec.EstimateField,
	obsIdx obsIndex,
	cfg Config,
	budgets spec.BudgetLimits,
) ([]WindowAssessment, []challengeCandidate, error) {
	var assessments []WindowAssessment
	var candidates []challengeCandidate

	if len(series) < 3 {
		curr := series[len(series)-1]
		var prev spec.Estimate
		hasPrev := false
		if len(series) == 2 {
			prev = series[0]
			hasPrev = true
		}
		for _, field := range fields {
			chk, err := CheckNoiseBounded(WindowInput{
				Prev:         prev,
				HasPrev:      hasPrev,
				Curr:         curr,
				HasCurr:      true,
				Field:        field,
				Observations: obsIdx.byID,
				MaxTurnSpan:  cfg.MaxTurnSpan,
				MaxFlickerMs: cfg.MaxFlickerMs,
			})
			if err != nil {
				return nil, nil, err
			}
			confRefs := collectKnownRefs(obsIdx.byID, budgets.MaxSourceRefs, prev.SourceRefs, curr.SourceRefs)
			assessments = append(assessments, buildAssessment(episodeID, curr, prev, spec.Estimate{}, hasPrev, false, field, chk, spec.ReasonUnreliableWindow, "", "", nil, confRefs))

			ch, err := buildChallenge(episodeID, curr, spec.Estimate{}, false, field, spec.ReasonUnreliableWindow, "", "", nil, confRefs, cfg)
			if err != nil {
				return nil, nil, err
			}
			candidates = append(candidates, challengeCandidate{
				priority:  3,
				turn:      curr.Turn,
				eventTime: curr.EventTime,
				subject:   curr.Subject,
				role:      curr.Role,
				challenge: ch,
			})
		}
		return assessments, candidates, nil
	}

	repairedByField := make(map[spec.EstimateField]string, len(fields))
	for i := range series {
		curr := series[i]
		hasPrev := i > 0
		hasNext := i+1 < len(series)
		var prev, next spec.Estimate
		if hasPrev {
			prev = series[i-1]
		}
		if hasNext {
			next = series[i+1]
		}

		nextRepaired := make(map[spec.EstimateField]string, len(fields))
		for _, field := range fields {
			effectivePrev := prev
			if repVal, ok := repairedByField[field]; ok && hasPrev {
				// Propagate an immediately preceding single-step ABA flicker repair so
				// the following reading (B->A->A) is not misclassified as a sustained change.
				setEstimateField(&effectivePrev, field, repVal)
			}
			chk, err := CheckNoiseBounded(WindowInput{
				Prev:         effectivePrev,
				HasPrev:      hasPrev,
				Curr:         curr,
				HasCurr:      true,
				Next:         next,
				HasNext:      hasNext,
				Field:        field,
				Observations: obsIdx.byID,
				MaxTurnSpan:  cfg.MaxTurnSpan,
				MaxFlickerMs: cfg.MaxFlickerMs,
			})
			if err != nil {
				return nil, nil, err
			}

			isBoundary := !hasPrev || !hasNext
			var reason spec.ChallengeReason
			var proposed, rival string
			var suppRefs, confRefs []string
			emitChallenge := false
			priority := 2

			switch chk.Verdict {
			case fari.NoiseFlickerRepair:
				reason = cfg.FlickerReason
				proposed = chk.PrevValue
				rival = chk.CurrValue
				suppRefs = mergeUniqueRefs(budgets.MaxSourceRefs, chk.PrevRefs, chk.NextRefs)
				confRefs = subtractRefs(budgets.MaxSourceRefs, chk.CurrRefs, suppRefs)
				emitChallenge = len(suppRefs) > 0
				priority = 0
				if emitChallenge {
					nextRepaired[field] = proposed
				} else {
					chk.Verdict = fari.NoiseUnreliableWindow
					reason = spec.ReasonUnreliableWindow
					proposed = ""
					rival = ""
					confRefs = collectKnownRefs(obsIdx.byID, budgets.MaxSourceRefs, prev.SourceRefs, curr.SourceRefs, next.SourceRefs)
					emitChallenge = true
					priority = 2
				}
			case fari.NoiseSustainedChange:
				reason = spec.ReasonSustainedChange
				suppRefs = mergeUniqueRefs(budgets.MaxSourceRefs, chk.CurrRefs, chk.NextRefs)
				confRefs = []string{}
				emitChallenge = true
				priority = 1
			case fari.NoiseUnreliableWindow:
				reason = spec.ReasonUnreliableWindow
				suppRefs = []string{}
				confRefs = collectKnownRefs(obsIdx.byID, budgets.MaxSourceRefs, prev.SourceRefs, curr.SourceRefs, next.SourceRefs)
				emitChallenge = !isBoundary
				priority = 2
			case fari.NoiseStable, fari.NoiseDisputed:
				suppRefs = []string{}
				confRefs = []string{}
			}

			assessments = append(assessments, buildAssessment(episodeID, curr, effectivePrev, next, hasPrev, hasNext, field, chk, reason, proposed, rival, suppRefs, confRefs))

			if emitChallenge {
				ch, err := buildChallenge(episodeID, curr, next, hasNext, field, reason, proposed, rival, suppRefs, confRefs, cfg)
				if err != nil {
					return nil, nil, err
				}
				candidates = append(candidates, challengeCandidate{
					priority:  priority,
					turn:      curr.Turn,
					eventTime: curr.EventTime,
					subject:   curr.Subject,
					role:      curr.Role,
					challenge: ch,
				})
			}
		}
		repairedByField = nextRepaired
	}

	return assessments, candidates, nil
}

func buildAssessment(
	episodeID string,
	curr, prev, next spec.Estimate,
	hasPrev, hasNext bool,
	field spec.EstimateField,
	chk WindowCheck,
	reason spec.ChallengeReason,
	proposed, rival string,
	suppRefs, confRefs []string,
) WindowAssessment {
	a := WindowAssessment{
		EpisodeID:        episodeID,
		Subject:          curr.Subject,
		Role:             curr.Role,
		Field:            field,
		Turn:             curr.Turn,
		EventTime:        curr.EventTime,
		TargetRevisionID: curr.RevisionID,
		PrevValue:        chk.PrevValue,
		CurrValue:        chk.CurrValue,
		NextValue:        chk.NextValue,
		WindowSpan:       chk.WindowSpan,
		MaxSpan:          chk.MaxSpan,
		TurnSpan:         chk.TurnSpan,
		TimeSpanMs:       chk.TimeSpanMs,
		Verdict:          chk.Verdict,
		ReasonCode:       reason,
		Repaired:         chk.Verdict == fari.NoiseFlickerRepair,
		ProposedValue:    proposed,
		RivalValue:       rival,
		Preserved:        chk.Verdict == fari.NoiseSustainedChange || chk.Verdict == fari.NoiseStable || chk.Verdict == fari.NoiseDisputed,
		Unreliable:       chk.Verdict == fari.NoiseUnreliableWindow,
		Disputed:         chk.Verdict == fari.NoiseDisputed,
		SupportingRefs:   nonNilSlice(suppRefs),
		ConflictingRefs:  nonNilSlice(confRefs),
	}
	if hasPrev {
		a.PrevRevisionID = prev.RevisionID
	}
	if hasNext {
		a.NextRevisionID = next.RevisionID
	}
	return a
}

func buildChallenge(
	episodeID string,
	curr, next spec.Estimate,
	hasNext bool,
	field spec.EstimateField,
	reason spec.ChallengeReason,
	proposed, rival string,
	suppRefs, confRefs []string,
	cfg Config,
) (spec.Challenge, error) {
	if proposed != "" {
		if err := spec.ValidateSceneField(field, proposed); err != nil {
			return spec.Challenge{}, err
		}
	}
	if rival != "" {
		if err := spec.ValidateSceneField(field, rival); err != nil {
			return spec.Challenge{}, err
		}
	}
	deadline := cfg.ReplyDeadline
	if deadline <= 0 {
		base := curr.EventTime
		if hasNext && next.EventTime > base {
			base = next.EventTime
		}
		deadline = base + defaultReplyOffsetMS
		if deadline <= 0 {
			deadline = defaultReplyOffsetMS
		}
	}

	ch := spec.Challenge{
		ChallengeID:      makeChallengeID(episodeID, curr.RevisionID, field, reason),
		EpisodeID:        episodeID,
		SourceCheck:      spec.SwitchNoise,
		TargetRevisionID: curr.RevisionID,
		TargetField:      field,
		ReasonCode:       reason,
		ProposedValue:    proposed,
		RivalValue:       rival,
		SupportingRefs:   nonNilSlice(suppRefs),
		ConflictingRefs:  nonNilSlice(confRefs),
		RemainingRounds:  cfg.RemainingRounds,
		ReplyDeadline:    deadline,
	}
	if err := ch.Validate(); err != nil {
		return spec.Challenge{}, err
	}
	return ch, nil
}

func makeChallengeID(episodeID, targetRevID string, field spec.EstimateField, reason spec.ChallengeReason) string {
	id := fmt.Sprintf("chal-n-%s-%s-%s", targetRevID, field, reason)
	if len(id) <= spec.MaxIDLen && spec.IsValidID(id) {
		return id
	}
	sum := spec.SHA256Hex([]byte(episodeID + "\x00" + targetRevID + "\x00" + string(field) + "\x00" + string(reason)))
	return "chal-n-" + sum[:24]
}

func applyPeerChallenges(
	episodeID string,
	mask spec.ControlMask,
	edges []spec.ChallengeEdge,
	peers []spec.Challenge,
	obsIdx obsIndex,
	assessments []WindowAssessment,
	candidates []challengeCandidate,
	cfg Config,
	budgets spec.BudgetLimits,
) ([]WindowAssessment, []challengeCandidate) {
	allowedSenders := make(map[spec.SwitchRole]struct{})
	for _, edge := range edges {
		if edge.To == spec.SwitchNoise && edge.From != spec.SwitchNoise && mask.Has(edge.From) {
			allowedSenders[edge.From] = struct{}{}
		}
	}
	if len(allowedSenders) == 0 {
		return assessments, candidates
	}

	sortedPeers := slices.Clone(peers)
	slices.SortFunc(sortedPeers, func(a, b spec.Challenge) int {
		return cmp.Compare(a.ChallengeID, b.ChallengeID)
	})

	compromisedRevs := make(map[string]struct{})
	compromisedRefs := make(map[string]struct{})
	for _, pch := range sortedPeers {
		if pch.EpisodeID != episodeID || pch.Validate() != nil {
			continue
		}
		if _, ok := allowedSenders[pch.SourceCheck]; !ok {
			continue
		}
		switch pch.ReasonCode {
		case spec.ReasonMissingDependency,
			spec.ReasonLineageBreak,
			spec.ReasonSubjectMismatch,
			spec.ReasonStaleReference,
			spec.ReasonSharedOriginEcho,
			spec.ReasonReferentShift:
			compromisedRevs[pch.TargetRevisionID] = struct{}{}
			for _, ref := range pch.ConflictingRefs {
				compromisedRefs[ref] = struct{}{}
			}
		}
	}
	if len(compromisedRevs) == 0 && len(compromisedRefs) == 0 {
		return assessments, candidates
	}

	downgraded := make(map[string]struct{})
	for i := range assessments {
		a := &assessments[i]
		if a.Verdict != fari.NoiseFlickerRepair && a.Verdict != fari.NoiseSustainedChange {
			continue
		}
		if !isAssessmentCompromised(*a, compromisedRevs, compromisedRefs) {
			continue
		}
		a.Verdict = fari.NoiseUnreliableWindow
		a.ReasonCode = spec.ReasonUnreliableWindow
		a.Repaired = false
		a.ProposedValue = ""
		a.RivalValue = ""
		a.Preserved = false
		a.Unreliable = true
		conf := collectKnownRefs(obsIdx.byID, budgets.MaxSourceRefs, a.SupportingRefs, a.ConflictingRefs)
		a.SupportingRefs = []string{}
		a.ConflictingRefs = conf
		downgraded[a.TargetRevisionID+"\x00"+string(a.Field)] = struct{}{}
	}

	for i := range candidates {
		c := &candidates[i]
		key := c.challenge.TargetRevisionID + "\x00" + string(c.challenge.TargetField)
		if _, ok := downgraded[key]; !ok {
			continue
		}
		conf := collectKnownRefs(obsIdx.byID, budgets.MaxSourceRefs, c.challenge.SupportingRefs, c.challenge.ConflictingRefs)
		c.priority = 2
		c.challenge.ReasonCode = spec.ReasonUnreliableWindow
		c.challenge.ProposedValue = ""
		c.challenge.RivalValue = ""
		c.challenge.SupportingRefs = []string{}
		c.challenge.ConflictingRefs = conf
		c.challenge.ChallengeID = makeChallengeID(episodeID, c.challenge.TargetRevisionID, c.challenge.TargetField, spec.ReasonUnreliableWindow)
		c.challenge.RemainingRounds = 0
	}

	if cfg.RemainingRounds > 0 {
		for i := range candidates {
			candidates[i].challenge.RemainingRounds = 0
		}
	}

	return assessments, candidates
}

func isAssessmentCompromised(a WindowAssessment, revSet, refSet map[string]struct{}) bool {
	if _, ok := revSet[a.TargetRevisionID]; ok {
		return true
	}
	if a.PrevRevisionID != "" {
		if _, ok := revSet[a.PrevRevisionID]; ok {
			return true
		}
	}
	if a.NextRevisionID != "" {
		if _, ok := revSet[a.NextRevisionID]; ok {
			return true
		}
	}
	for _, ref := range a.SupportingRefs {
		if _, ok := refSet[ref]; ok {
			return true
		}
	}
	return false
}

func selectBoundedSpan(in WindowInput, turnSpan, timeSpan, maxTurnSpan, maxFlickerMs uint64) (windowSpan, maxSpan uint64) {
	if !in.HasPrev || !in.HasCurr || !in.HasNext {
		return 0, maxFlickerMs
	}
	if !isStrictlyTemporalOrder(in.Prev, in.Curr, in.Next) {
		return 0, maxFlickerMs
	}
	if in.Prev.Turn != in.Next.Turn && turnSpan > maxTurnSpan {
		return turnSpan, maxTurnSpan
	}
	if in.Prev.EventTime > 0 || in.Curr.EventTime > 0 || in.Next.EventTime > 0 {
		if in.Next.EventTime <= in.Prev.EventTime {
			return 0, maxFlickerMs
		}
		return timeSpan, maxFlickerMs
	}
	return turnSpan, maxTurnSpan
}

func isStrictlyTemporalOrder(prev, curr, next spec.Estimate) bool {
	if prev.Turn > curr.Turn || curr.Turn > next.Turn {
		return false
	}
	hasTimes := prev.EventTime > 0 || curr.EventTime > 0 || next.EventTime > 0
	if hasTimes && (prev.EventTime > curr.EventTime || curr.EventTime > next.EventTime) {
		return false
	}
	step1 := prev.Turn < curr.Turn || (hasTimes && prev.EventTime < curr.EventTime)
	step2 := curr.Turn < next.Turn || (hasTimes && curr.EventTime < next.EventTime)
	return step1 && step2
}

func isReadableValue(est spec.Estimate, val string) bool {
	if val == "" || val == spec.Unknown {
		return false
	}
	return est.Status != spec.StatusRetracted && est.Status != spec.StatusAbstained
}

func setEstimateField(est *spec.Estimate, field spec.EstimateField, val string) {
	switch field {
	case spec.FieldObject:
		est.Object = val
	case spec.FieldColor:
		est.Color = val
	case spec.FieldHorizontal:
		est.Horizontal = val
	case spec.FieldVertical:
		est.Vertical = val
	case spec.FieldAction:
		est.Action = val
	}
}

func estimateFieldValue(est spec.Estimate, field spec.EstimateField) string {
	var v string
	switch field {
	case spec.FieldObject:
		v = est.Object
	case spec.FieldColor:
		v = est.Color
	case spec.FieldHorizontal:
		v = est.Horizontal
	case spec.FieldVertical:
		v = est.Vertical
	case spec.FieldAction:
		v = est.Action
	default:
		return spec.Unknown
	}
	if v == "" {
		return spec.Unknown
	}
	return v
}

func sortAssessments(assessments []WindowAssessment) {
	slices.SortFunc(assessments, func(a, b WindowAssessment) int {
		for _, c := range []int{
			cmp.Compare(a.EpisodeID, b.EpisodeID),
			cmp.Compare(a.Turn, b.Turn),
			cmp.Compare(a.EventTime, b.EventTime),
			cmp.Compare(a.Subject, b.Subject),
			cmp.Compare(a.Role, b.Role),
			cmp.Compare(a.Field, b.Field),
		} {
			if c != 0 {
				return c
			}
		}
		return cmp.Compare(a.TargetRevisionID, b.TargetRevisionID)
	})
}

func finalizeChallenges(candidates []challengeCandidate, maxChallenges int) ([]spec.Challenge, error) {
	if len(candidates) == 0 {
		return []spec.Challenge{}, nil
	}
	slices.SortFunc(candidates, func(a, b challengeCandidate) int {
		if c := cmp.Compare(a.priority, b.priority); c != 0 {
			return c
		}
		return compareCandidatesChrono(a, b)
	})
	if len(candidates) > maxChallenges {
		candidates = candidates[:maxChallenges]
	}
	slices.SortFunc(candidates, compareCandidatesChrono)
	out := make([]spec.Challenge, len(candidates))
	for i, c := range candidates {
		if err := c.challenge.Validate(); err != nil {
			return nil, err
		}
		out[i] = c.challenge
	}
	return out, nil
}

func compareCandidatesChrono(a, b challengeCandidate) int {
	for _, c := range []int{
		cmp.Compare(a.challenge.EpisodeID, b.challenge.EpisodeID),
		cmp.Compare(a.turn, b.turn),
		cmp.Compare(a.eventTime, b.eventTime),
		cmp.Compare(a.subject, b.subject),
		cmp.Compare(a.role, b.role),
		cmp.Compare(a.challenge.TargetField, b.challenge.TargetField),
		cmp.Compare(a.challenge.TargetRevisionID, b.challenge.TargetRevisionID),
		cmp.Compare(a.challenge.ReasonCode, b.challenge.ReasonCode),
	} {
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(a.challenge.ChallengeID, b.challenge.ChallengeID)
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
