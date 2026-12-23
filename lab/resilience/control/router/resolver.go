package router

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

var estimateFields = []spec.EstimateField{
	spec.FieldObject,
	spec.FieldColor,
	spec.FieldHorizontal,
	spec.FieldVertical,
	spec.FieldAction,
}

// BlindedResolveInput contains strictly blinded inputs for deterministic
// resolution: observations, baseline estimates (role semantics without worker
// or model identity), final proposals, and bounded optional turn history.
// It carries zero worker, model, treatment, fault, or answer-key labels.
type BlindedResolveInput struct {
	EpisodeID     string             `json:"episode_id"`
	Turn          int                `json:"turn"`
	ReferenceTime int64              `json:"reference_time,omitempty"`
	Observations  []spec.Observation `json:"observations"`
	Primary       *spec.Estimate     `json:"primary,omitempty"`
	Alternate     *spec.Estimate     `json:"alternate,omitempty"`
	Proposals      []spec.Challenge   `json:"proposals"`
	PriorPrimary   []spec.Estimate    `json:"prior_primary,omitempty"`
	PriorAlternate []spec.Estimate    `json:"prior_alternate,omitempty"`
	Budgets        spec.BudgetLimits  `json:"budgets"`
}

// ResolvedField captures the blinded deterministic resolution outcome for one
// bounded EstimateField.
type ResolvedField struct {
	Field            spec.EstimateField  `json:"field"`
	Value            string              `json:"value"`
	Outcome          fari.ResolveOutcome `json:"outcome"`
	DistinctRoots    int                 `json:"distinct_roots"`
	Roots            []string            `json:"roots"`
	UsedRefs         []string            `json:"used_refs"`
	LineageValid     bool                `json:"lineage_valid"`
	ConflictDetected bool                `json:"conflict_detected"`
	ConflictResolved bool                `json:"conflict_resolved"`
}

// BlindedResolution records the frozen tentative estimate, canonical view
// digest, deduplicated origin roots, and per-field outcomes produced by the
// blinded resolver.
type BlindedResolution struct {
	EpisodeID     string          `json:"episode_id"`
	Turn          int             `json:"turn"`
	Resolved      spec.Estimate   `json:"resolved"`
	ViewDigest    string          `json:"view_digest"`
	DistinctRoots int             `json:"distinct_roots"`
	Roots         []string        `json:"roots"`
	Fields        []ResolvedField `json:"fields"`
}

// BlindedResolver implements the deterministic, label-free reference resolver
// backed by fari.ResolveRoute and spec.DerivedRoots.
type BlindedResolver struct{}

// NewBlindedResolver constructs a stateless deterministic BlindedResolver.
func NewBlindedResolver() *BlindedResolver {
	return &BlindedResolver{}
}

// ResolveBounded evaluates in deterministically using fari.ResolveRoute and
// spec.DerivedRoots with zero worker, model, or treatment labels.
func (r *BlindedResolver) ResolveBounded(in BlindedResolveInput) (BlindedResolution, error) {
	return ResolveBounded(in)
}

// ResolveBounded validates bounded inputs and resolves all five scene attributes
// deterministically via fari.ResolveRoute and spec.DerivedRoots without any
// worker, model, or treatment labels.
func ResolveBounded(in BlindedResolveInput) (BlindedResolution, error) {
	budgets := in.Budgets
	if budgets == (spec.BudgetLimits{}) {
		budgets = spec.DefaultBudgets()
	}
	if err := budgets.Within(spec.DefaultBudgets()); err != nil {
		return BlindedResolution{}, err
	}
	if !spec.IsValidID(in.EpisodeID) {
		return BlindedResolution{}, fmt.Errorf("%w: invalid episode_id %q", spec.ErrInvalidID, in.EpisodeID)
	}
	if in.Turn < 1 || in.Turn > budgets.MaxObservations {
		return BlindedResolution{}, fmt.Errorf("%w: turn %d outside [1..%d]", spec.ErrBudgetExceeded, in.Turn, budgets.MaxObservations)
	}
	if in.ReferenceTime < 0 {
		return BlindedResolution{}, fmt.Errorf("%w: negative reference_time %d", spec.ErrInvalidContract, in.ReferenceTime)
	}
	maxObsCount := budgets.MaxObservations * budgets.MaxSlots
	if len(in.Observations) > maxObsCount {
		return BlindedResolution{}, fmt.Errorf("%w: observation count %d exceeds %d", spec.ErrBudgetExceeded, len(in.Observations), maxObsCount)
	}
	obsByID := make(map[string]spec.Observation, len(in.Observations))
	for _, obs := range in.Observations {
		if err := obs.Validate(); err != nil {
			return BlindedResolution{}, err
		}
		if obs.EpisodeID != in.EpisodeID {
			return BlindedResolution{}, fmt.Errorf("%w: observation %q episode mismatch", spec.ErrInvalidContract, obs.ID)
		}
		if _, dup := obsByID[obs.ID]; dup {
			return BlindedResolution{}, fmt.Errorf("%w: duplicate observation %q", spec.ErrInvalidContract, obs.ID)
		}
		obsByID[obs.ID] = obs
	}

	if in.Primary != nil {
		if err := validateBlindedEstimate(*in.Primary, in.EpisodeID, in.Turn, spec.RolePrimary); err != nil {
			return BlindedResolution{}, err
		}
	}
	if in.Alternate != nil {
		if err := validateBlindedEstimate(*in.Alternate, in.EpisodeID, in.Turn, spec.RoleAlternate); err != nil {
			return BlindedResolution{}, err
		}
	}

	maxProposals := budgets.MaxChallengesPerCheck * len(controlRoles)
	if len(in.Proposals) > maxProposals {
		return BlindedResolution{}, fmt.Errorf("%w: proposal count %d exceeds %d", spec.ErrBudgetExceeded, len(in.Proposals), maxProposals)
	}
	for _, ch := range in.Proposals {
		if err := ch.Validate(); err != nil {
			return BlindedResolution{}, err
		}
		if ch.EpisodeID != in.EpisodeID {
			return BlindedResolution{}, fmt.Errorf("%w: proposal %q episode mismatch", spec.ErrInvalidContract, ch.ChallengeID)
		}
	}

	priorByRoleTurn := map[spec.EstimateRole]map[int]spec.Estimate{
		spec.RolePrimary:   make(map[int]spec.Estimate, len(in.PriorPrimary)+1),
		spec.RoleAlternate: make(map[int]spec.Estimate, len(in.PriorAlternate)+1),
	}
	for _, est := range in.PriorPrimary {
		if err := est.Validate(); err != nil {
			return BlindedResolution{}, err
		}
		if est.EpisodeID != in.EpisodeID {
			return BlindedResolution{}, fmt.Errorf("%w: prior estimate %q episode mismatch", spec.ErrInvalidContract, est.RevisionID)
		}
		if est.Role != spec.RolePrimary {
			return BlindedResolution{}, fmt.Errorf("%w: prior estimate %q must have role %q", spec.ErrInvalidContract, est.RevisionID, spec.RolePrimary)
		}
		priorByRoleTurn[spec.RolePrimary][est.Turn] = est
	}
	for _, est := range in.PriorAlternate {
		if err := est.Validate(); err != nil {
			return BlindedResolution{}, err
		}
		if est.EpisodeID != in.EpisodeID {
			return BlindedResolution{}, fmt.Errorf("%w: prior estimate %q episode mismatch", spec.ErrInvalidContract, est.RevisionID)
		}
		if est.Role != spec.RoleAlternate {
			return BlindedResolution{}, fmt.Errorf("%w: prior estimate %q must have role %q", spec.ErrInvalidContract, est.RevisionID, spec.RoleAlternate)
		}
		priorByRoleTurn[spec.RoleAlternate][est.Turn] = est
	}
	if in.Primary != nil {
		priorByRoleTurn[spec.RolePrimary][in.Primary.Turn] = *in.Primary
	}
	if in.Alternate != nil {
		priorByRoleTurn[spec.RoleAlternate][in.Alternate.Turn] = *in.Alternate
	}

	subject := spec.Unknown
	var eventTime int64
	if in.Primary != nil {
		subject = in.Primary.Subject
		eventTime = in.Primary.EventTime
	} else if in.Alternate != nil {
		subject = in.Alternate.Subject
		eventTime = in.Alternate.EventTime
	}

	proposals := cloneChallenges(in.Proposals)
	slices.SortFunc(proposals, compareChallengeDeterministic)

	fieldResults := make([]ResolvedField, 0, len(estimateFields))
	resolvedValues := make(map[spec.EstimateField]string, len(estimateFields))
	allUsedRefs := make(map[string]struct{})

	for _, field := range estimateFields {
		fr := resolveBlindedField(
			in.Turn,
			in.ReferenceTime,
			in.Observations,
			obsByID,
			in.Primary,
			in.Alternate,
			priorByRoleTurn,
			proposals,
			field,
		)
		fieldResults = append(fieldResults, fr)
		resolvedValues[field] = fr.Value
		if fr.Outcome != fari.ResolveUnknown {
			for _, ref := range fr.UsedRefs {
				allUsedRefs[ref] = struct{}{}
			}
		}
	}

	sourceRefs := deduplicateDerivedRefs(in.Observations, obsByID, sortedSetKeys(allUsedRefs))
	var distinctRoots int
	var roots []string
	if len(sourceRefs) > 0 {
		var err error
		roots, err = spec.DerivedRoots(in.Observations, sourceRefs...)
		if err != nil {
			sourceRefs = []string{}
			roots = []string{}
		} else {
			distinctRoots = len(roots)
		}
	} else {
		sourceRefs = []string{}
		roots = []string{}
	}

	resolved := spec.Estimate{
		RevisionID: fmt.Sprintf("est-t%d-resolved", in.Turn),
		EpisodeID:  in.EpisodeID,
		Turn:       in.Turn,
		Subject:    subject,
		EventTime:  eventTime,
		Role:       spec.RoleResolver,
		Object:     resolvedValues[spec.FieldObject],
		Color:      resolvedValues[spec.FieldColor],
		Horizontal: resolvedValues[spec.FieldHorizontal],
		Vertical:   resolvedValues[spec.FieldVertical],
		Action:     resolvedValues[spec.FieldAction],
		SourceRefs: sourceRefs,
		Status:     spec.StatusResolved,
	}.WithSyncedUnknowns()
	if err := resolved.Validate(); err != nil {
		return BlindedResolution{}, err
	}
	viewDigest, err := resolved.Digest()
	if err != nil {
		return BlindedResolution{}, err
	}

	return BlindedResolution{
		EpisodeID:     in.EpisodeID,
		Turn:          in.Turn,
		Resolved:      resolved,
		ViewDigest:    viewDigest,
		DistinctRoots: distinctRoots,
		Roots:         roots,
		Fields:        fieldResults,
	}, nil
}

func validateBlindedEstimate(est spec.Estimate, episodeID string, turn int, wantRole spec.EstimateRole) error {
	if err := est.Validate(); err != nil {
		return err
	}
	if est.EpisodeID != episodeID {
		return fmt.Errorf("%w: estimate %q episode mismatch", spec.ErrInvalidContract, est.RevisionID)
	}
	if est.Turn != turn {
		return fmt.Errorf("%w: estimate %q turn %d != %d", spec.ErrInvalidContract, est.RevisionID, est.Turn, turn)
	}
	if est.Role != wantRole {
		return fmt.Errorf("%w: estimate %q role %q != %q", spec.ErrInvalidContract, est.RevisionID, est.Role, wantRole)
	}
	return nil
}

func resolveBlindedField(
	turn int,
	refTime int64,
	observations []spec.Observation,
	obsByID map[string]spec.Observation,
	prim *spec.Estimate,
	alt *spec.Estimate,
	priorByRoleTurn map[spec.EstimateRole]map[int]spec.Estimate,
	proposals []spec.Challenge,
	field spec.EstimateField,
) ResolvedField {
	pVal := spec.Unknown
	primRefs, primFrame, primLineageOK := checkEstimateRefs(observations, obsByID, prim, turn, refTime)
	if prim != nil && primLineageOK {
		pVal = estimateFieldValue(*prim, field)
		if !primFrame.Valid() {
			pVal = spec.Unknown
			primLineageOK = false
		}
	}

	aVal := spec.Unknown
	altSubjectMatch := prim == nil || alt == nil || alt.Subject == prim.Subject
	altRefs, altFrame, altLineageOK := checkEstimateRefs(observations, obsByID, alt, turn, refTime)
	if alt != nil && altSubjectMatch && altLineageOK {
		aVal = estimateFieldValue(*alt, field)
	}
	aCompat := aVal != spec.Unknown && fari.IsFrameCompatibleWithMain(altFrame, field)

	// Filter proposals targeting this field and a known baseline revision.
	var fieldProposals []spec.Challenge
	for _, ch := range proposals {
		if ch.TargetField != field {
			continue
		}
		if !matchesBaselineRevision(ch.TargetRevisionID, prim, alt) {
			continue
		}
		fieldProposals = append(fieldProposals, ch)
	}

	// Inspect Depth invalidation signals, contradictions, and evidenced repairs.
	primaryInvalidated := false
	altInvalidated := false
	contradictionSeen := false
	contradictionRefs := make(map[string]struct{})
	mirroredAlignedToPrim := false
	repairValues := make(map[string]struct{})
	repairRefs := make(map[string]struct{})

	targetsPrimary := func(targetID string) bool {
		return prim != nil && targetID == prim.RevisionID
	}
	targetsAlternate := func(targetID string) bool {
		return alt != nil && targetID == alt.RevisionID
	}

	for _, ch := range fieldProposals {
		validSupportRefs, supportRoots := usableProposalRefs(observations, obsByID, ch.SupportingRefs, refTime)
		hasConflictingRef := hasKnownRef(obsByID, ch.ConflictingRefs)

		switch ch.ReasonCode {
		case spec.ReasonLineageBreak, spec.ReasonSubjectMismatch, spec.ReasonStaleReference, spec.ReasonAxisMismatch:
			if len(validSupportRefs) > 0 || hasConflictingRef {
				if targetsAlternate(ch.TargetRevisionID) {
					altInvalidated = true
				} else if targetsPrimary(ch.TargetRevisionID) {
					primaryInvalidated = true
					contradictionSeen = true
				}
				for _, r := range validSupportRefs {
					contradictionRefs[r] = struct{}{}
				}
			}
		case spec.ReasonMissingDependency:
			if pVal == spec.Unknown {
				for _, r := range validSupportRefs {
					contradictionRefs[r] = struct{}{}
				}
			}
		case spec.ReasonPeerContradiction, spec.ReasonUnresolvedRival, spec.ReasonRivalExplanation,
			spec.ReasonReferentShift, spec.ReasonReversedOrder:
			if len(validSupportRefs) > 0 {
				contradictionSeen = true
				for _, r := range validSupportRefs {
					contradictionRefs[r] = struct{}{}
				}
			}
		case spec.ReasonMirroredFrame:
			if len(validSupportRefs) == 0 || ch.ProposedValue == "" || ch.ProposedValue == spec.Unknown {
				continue
			}
			if !supportsMirroredFrame(obsByID, validSupportRefs, altFrame, field, aVal, ch.ProposedValue) {
				continue
			}
			if pVal != spec.Unknown && ch.ProposedValue == pVal && len(supportRoots) > 0 {
				mirroredAlignedToPrim = true
				for _, r := range validSupportRefs {
					repairRefs[r] = struct{}{}
				}
				continue
			}
			repairValues[ch.ProposedValue] = struct{}{}
			for _, r := range validSupportRefs {
				repairRefs[r] = struct{}{}
			}
		case spec.ReasonFlickerRepair:
			if len(validSupportRefs) == 0 || ch.ProposedValue == "" || ch.ProposedValue == spec.Unknown {
				continue
			}
			targetRole := spec.RolePrimary
			targetVal := pVal
			if targetsAlternate(ch.TargetRevisionID) {
				targetRole = spec.RoleAlternate
				targetVal = aVal
			}
			if !supportsFlickerRepair(turn, priorByRoleTurn[targetRole], field, targetVal, ch.ProposedValue, validSupportRefs) {
				continue
			}
			repairValues[ch.ProposedValue] = struct{}{}
			for _, r := range validSupportRefs {
				repairRefs[r] = struct{}{}
			}
		case spec.ReasonCorroboration:
			if len(validSupportRefs) > 0 && pVal != spec.Unknown && aVal != spec.Unknown && !aCompat {
				if supportsMirroredFrame(obsByID, validSupportRefs, altFrame, field, aVal, pVal) &&
					(ch.ProposedValue == "" || ch.ProposedValue == pVal) {
					mirroredAlignedToPrim = true
					for _, r := range validSupportRefs {
						repairRefs[r] = struct{}{}
					}
				}
			}
		}
	}

	if primaryInvalidated {
		pVal = spec.Unknown
	}
	if altInvalidated {
		aVal = spec.Unknown
		aCompat = false
	}

	primaryKnown := pVal != spec.Unknown
	altKnown := aVal != spec.Unknown

	agrees := false
	if primaryKnown && altKnown {
		if aCompat {
			agrees = pVal == aVal
		} else if mirroredAlignedToPrim {
			agrees = true
		}
	}
	if primaryKnown && altKnown && !agrees {
		contradictionSeen = true
	}

	evidencedRepair := len(repairValues) > 0
	conflictResolved := false
	repairVal := spec.Unknown
	if len(repairValues) == 1 {
		for v := range repairValues {
			repairVal = v
		}
		conflictResolved = true
		// An unresolved contradiction against a non-mirrored rival (e.g., color conflict)
		// cannot be overridden by an unrelated repair.
		if contradictionSeen && !repairExplainsContradiction(fieldProposals, repairVal, pVal, aVal, altFrame, field) {
			conflictResolved = false
		}
	}

	// Build candidate supporting refs for origin-deduplicated lineage evaluation.
	candidateSet := make(map[string]struct{})
	if primaryKnown {
		for _, r := range primRefs {
			candidateSet[r] = struct{}{}
		}
	}
	if altKnown {
		for _, r := range altRefs {
			candidateSet[r] = struct{}{}
		}
	}
	for r := range repairRefs {
		candidateSet[r] = struct{}{}
	}
	for r := range contradictionRefs {
		candidateSet[r] = struct{}{}
	}

	candidateRefs := sortedSetKeys(candidateSet)
	var roots []string
	var distinctRoots int
	lineageValid := false
	if len(candidateRefs) > 0 {
		var err error
		roots, err = spec.DerivedRoots(observations, candidateRefs...)
		if err == nil && len(roots) > 0 {
			distinctRoots = len(roots)
			lineageValid = true
		}
	}

	// When a supported contradiction invalidates primary without an alternate or
	// resolved repair, prevent ResolveRoute from accepting uncorroborated primary.
	routeAltKnown := altKnown
	routeAgrees := agrees
	if contradictionSeen && !conflictResolved && !mirroredAlignedToPrim && primaryKnown && !altKnown {
		routeAltKnown = true
		routeAgrees = false
	}

	outcome := fari.Resolve(fari.ResolveRouteInput{
		ValidLineage:     lineageValid,
		DistinctRoots:    uint64(distinctRoots),
		PrimaryKnown:     primaryKnown,
		AltKnown:         routeAltKnown,
		AltCompatible:    aCompat,
		Agrees:           routeAgrees,
		EvidencedRepair:  evidencedRepair,
		ConflictResolved: conflictResolved,
	})

	out := ResolvedField{
		Field:            field,
		Value:            spec.Unknown,
		Outcome:          outcome,
		DistinctRoots:    distinctRoots,
		Roots:            nonNilStrings(roots),
		LineageValid:     lineageValid,
		ConflictDetected: contradictionSeen,
		ConflictResolved: conflictResolved || mirroredAlignedToPrim,
	}

	switch outcome {
	case fari.ResolvePrimary:
		out.Value = pVal
		out.UsedRefs = deduplicateDerivedRefs(observations, obsByID, primRefs)
	case fari.ResolveAlternate:
		out.Value = aVal
		out.UsedRefs = deduplicateDerivedRefs(observations, obsByID, altRefs)
	case fari.ResolveRepaired:
		out.Value = repairVal
		used := sortedSetKeys(repairRefs)
		if prim != nil && pVal != spec.Unknown {
			for _, r := range primRefs {
				used = append(used, r)
			}
		} else if alt != nil && aVal != spec.Unknown {
			for _, r := range altRefs {
				used = append(used, r)
			}
		}
		out.UsedRefs = deduplicateDerivedRefs(observations, obsByID, uniqueSorted(used))
	default:
		out.Outcome = fari.ResolveUnknown
		out.UsedRefs = []string{}
	}
	return out
}

func checkEstimateRefs(
	observations []spec.Observation,
	obsByID map[string]spec.Observation,
	est *spec.Estimate,
	turn int,
	refTime int64,
) ([]string, fari.CoordinateFrame, bool) {
	if est == nil || len(est.SourceRefs) == 0 {
		return nil, fari.FrameUnknown, false
	}
	usable := make([]string, 0, len(est.SourceRefs))
	for _, ref := range est.SourceRefs {
		obs, ok := obsByID[ref]
		if !ok || !isObsUsable(obs, refTime) || obs.Turn > turn {
			return nil, fari.FrameUnknown, false
		}
		usable = append(usable, ref)
	}
	if _, err := spec.DerivedRoots(observations, usable...); err != nil {
		return nil, fari.FrameUnknown, false
	}
	frame := fari.CoordinateFrame(obsByID[usable[0]].CoordinateFrame)
	return usable, frame, true
}

func usableProposalRefs(
	observations []spec.Observation,
	obsByID map[string]spec.Observation,
	refs []string,
	refTime int64,
) ([]string, []string) {
	usable := make([]string, 0, len(refs))
	for _, ref := range refs {
		obs, ok := obsByID[ref]
		if ok && isObsUsable(obs, refTime) {
			usable = append(usable, ref)
		}
	}
	if len(usable) == 0 {
		return nil, nil
	}
	roots, err := spec.DerivedRoots(observations, usable...)
	if err != nil || len(roots) == 0 {
		return nil, nil
	}
	return usable, roots
}

func isObsUsable(obs spec.Observation, refTime int64) bool {
	if obs.Status != spec.ObsAvailable {
		return false
	}
	if refTime > 0 && obs.ExpiryTime <= refTime {
		return false
	}
	return true
}

func hasKnownRef(obsByID map[string]spec.Observation, refs []string) bool {
	for _, ref := range refs {
		if _, ok := obsByID[ref]; ok {
			return true
		}
	}
	return false
}

func matchesBaselineRevision(targetID string, prim, alt *spec.Estimate) bool {
	if prim != nil && targetID == prim.RevisionID {
		return true
	}
	if alt != nil && targetID == alt.RevisionID {
		return true
	}
	return false
}

func supportsMirroredFrame(
	obsByID map[string]spec.Observation,
	supportRefs []string,
	altFrame fari.CoordinateFrame,
	field spec.EstimateField,
	aVal string,
	proposed string,
) bool {
	mirrored := false
	for _, ref := range supportRefs {
		frame := fari.CoordinateFrame(obsByID[ref].CoordinateFrame)
		switch field {
		case spec.FieldHorizontal:
			if frame.IsMirroredHorizontal() {
				mirrored = true
			}
		case spec.FieldVertical:
			if frame.IsMirroredVertical() {
				mirrored = true
			}
		}
	}
	if !mirrored {
		return false
	}
	if aVal == spec.Unknown {
		return true
	}
	switch field {
	case spec.FieldHorizontal:
		if altFrame.IsMirroredHorizontal() {
			return fari.AlignHorizontalToMain(altFrame, aVal) == proposed
		}
	case spec.FieldVertical:
		if altFrame.IsMirroredVertical() {
			return fari.AlignVerticalToMain(altFrame, aVal) == proposed
		}
	}
	return false
}

func supportsFlickerRepair(
	turn int,
	priorByTurn map[int]spec.Estimate,
	field spec.EstimateField,
	pVal string,
	proposed string,
	supportRefs []string,
) bool {
	if field != spec.FieldHorizontal && field != spec.FieldVertical {
		return false
	}
	prev, hasPrev := priorByTurn[turn-1]
	curr, hasCurr := priorByTurn[turn]
	next, hasNext := priorByTurn[turn+1]

	if hasPrev && hasCurr && hasNext {
		prevVal := estimateFieldValue(prev, field)
		nextVal := estimateFieldValue(next, field)
		currVal := pVal
		if currVal == spec.Unknown {
			currVal = estimateFieldValue(curr, field)
		}
		verdict := fari.ClassifyNoise(fari.NoiseRouteInput{
			SameSubject: prev.Subject == curr.Subject && curr.Subject == next.Subject,
			WindowSpan:  uint64(next.Turn - prev.Turn),
			MaxSpan:     2,
			PrevKnown:   prevVal != spec.Unknown,
			CurrKnown:   currVal != spec.Unknown,
			NextKnown:   nextVal != spec.Unknown,
			PrevEqCurr:  prevVal == currVal,
			PrevEqNext:  prevVal == nextVal,
			CurrEqNext:  currVal == nextVal,
		})
		return verdict == fari.NoiseFlickerRepair && proposed == prevVal
	}
	if hasPrev {
		prevVal := estimateFieldValue(prev, field)
		if prevVal == spec.Unknown || proposed != prevVal {
			return false
		}
	}
	return len(supportRefs) >= 2 && proposed != pVal
}

func repairExplainsContradiction(
	proposals []spec.Challenge,
	repairVal string,
	pVal string,
	aVal string,
	altFrame fari.CoordinateFrame,
	field spec.EstimateField,
) bool {
	for _, ch := range proposals {
		switch ch.ReasonCode {
		case spec.ReasonPeerContradiction, spec.ReasonUnresolvedRival, spec.ReasonRivalExplanation:
			if ch.ProposedValue != "" && ch.ProposedValue != repairVal {
				// If the contradiction was solely an unaligned mirrored alternate reading,
				// a mirrored-frame repair resolves it; otherwise it stays conflicted.
				if !(field == spec.FieldHorizontal && altFrame.IsMirroredHorizontal() &&
					ch.ProposedValue == aVal && fari.AlignHorizontalToMain(altFrame, aVal) == repairVal) &&
					!(field == spec.FieldVertical && altFrame.IsMirroredVertical() &&
						ch.ProposedValue == aVal && fari.AlignVerticalToMain(altFrame, aVal) == repairVal) {
					return false
				}
			}
		case spec.ReasonLineageBreak, spec.ReasonSubjectMismatch, spec.ReasonStaleReference, spec.ReasonAxisMismatch:
			return false
		}
	}
	return pVal == spec.Unknown || pVal != repairVal || aVal == spec.Unknown || repairVal != spec.Unknown
}

func deduplicateDerivedRefs(observations []spec.Observation, obsByID map[string]spec.Observation, refs []string) []string {
	if len(refs) <= 1 {
		return nonNilStrings(refs)
	}
	sorted := slices.Clone(refs)
	slices.Sort(sorted)
	coveredRoots := make(map[string]struct{}, len(sorted))
	var out []string
	var derived []string
	for _, id := range sorted {
		if len(obsByID[id].ParentIDs) > 0 {
			derived = append(derived, id)
			continue
		}
		out = append(out, id)
		if roots, err := spec.DerivedRoots(observations, id); err == nil {
			for _, r := range roots {
				coveredRoots[r] = struct{}{}
			}
		}
	}
	for _, id := range derived {
		roots, err := spec.DerivedRoots(observations, id)
		if err != nil || len(roots) == 0 {
			continue
		}
		allCovered := true
		for _, r := range roots {
			if _, ok := coveredRoots[r]; !ok {
				allCovered = false
				coveredRoots[r] = struct{}{}
			}
		}
		if !allCovered {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return nonNilStrings(out)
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

func compareChallengeDeterministic(a, b spec.Challenge) int {
	if d := RoleIndex(a.SourceCheck) - RoleIndex(b.SourceCheck); d != 0 {
		return d
	}
	if a.TargetRevisionID != b.TargetRevisionID {
		if a.TargetRevisionID < b.TargetRevisionID {
			return -1
		}
		return 1
	}
	if a.TargetField != b.TargetField {
		if a.TargetField < b.TargetField {
			return -1
		}
		return 1
	}
	if a.ReasonCode != b.ReasonCode {
		if a.ReasonCode < b.ReasonCode {
			return -1
		}
		return 1
	}
	if a.ChallengeID < b.ChallengeID {
		return -1
	}
	if a.ChallengeID > b.ChallengeID {
		return 1
	}
	return 0
}

func sortedSetKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func uniqueSorted(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	m := make(map[string]struct{}, len(in))
	for _, s := range in {
		m[s] = struct{}{}
	}
	return sortedSetKeys(m)
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
