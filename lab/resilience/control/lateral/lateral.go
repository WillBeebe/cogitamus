package lateral

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

var defaultTargetFields = []spec.EstimateField{
	spec.FieldObject,
	spec.FieldColor,
	spec.FieldHorizontal,
	spec.FieldVertical,
	spec.FieldAction,
}

// Input supplies strictly worker-facing records for one Lateral Switch L check.
type Input struct {
	Plan               spec.RunPlan
	Observations       []spec.Observation
	Primary            spec.Estimate
	Alternate          *spec.Estimate
	PeerMessages       []spec.Challenge
	TargetFields       []spec.EstimateField
	EvalTime           int64
	ReplyDeadline      int64
	RemainingRounds              int
	StrictDependencies           bool
	RequirePeerMirroredAlignment bool
}

// FieldAssessment captures Lateral Switch L's root-deduplicated comparison and
// Fari resolver outcome for a single EstimateField.
type FieldAssessment struct {
	Field              spec.EstimateField   `json:"field"`
	PrimaryValue       string               `json:"primary_value"`
	AlternateValue     string               `json:"alternate_value"`
	AlignedAltValue    string               `json:"aligned_alt_value,omitempty"`
	DistinctRoots      int                  `json:"distinct_roots"`
	DerivedRoots       []string             `json:"derived_roots,omitempty"`
	SupportingRefs     []string             `json:"supporting_refs,omitempty"`
	ConflictingRefs    []string             `json:"conflicting_refs,omitempty"`
	InvalidRefs        []string             `json:"invalid_refs,omitempty"`
	Corroborated       bool                 `json:"corroborated"`
	Contradicted       bool                 `json:"contradicted"`
	EchoDetected       bool                 `json:"echo_detected"`
	FrameCompatible    bool                 `json:"frame_compatible"`
	ReasonCode         spec.ChallengeReason `json:"reason_code,omitempty"`
	ResolveOutcome     fari.ResolveOutcome  `json:"resolve_outcome"`
	SharedDependencies DependencyOverlap    `json:"shared_dependencies"`
	EmittedChallenge   bool                 `json:"emitted_challenge"`
}

// Result summarizes Lateral Switch L's deterministic analysis and emitted
// challenges for one Estimate pair (or Primary with absent Alternate).
type Result struct {
	Enabled              bool                `json:"enabled"`
	EpisodeID            string              `json:"episode_id"`
	Turn                 int                 `json:"turn"`
	TargetRevisionID     string              `json:"target_revision_id"`
	DistinctRoots        int                 `json:"distinct_roots"`
	DerivedRoots         []string            `json:"derived_roots,omitempty"`
	DuplicateTurnRefs    []string            `json:"duplicate_turn_refs,omitempty"`
	Deduplication        DeduplicationReport `json:"deduplication"`
	SharedDependencies   DependencyOverlap   `json:"shared_dependencies"`
	Fields               []FieldAssessment   `json:"fields,omitempty"`
	Challenges           []spec.Challenge    `json:"challenges,omitempty"`
	SuppressedChallenges int                 `json:"suppressed_challenges,omitempty"`
}

// Compare runs Lateral Switch L directly on a Primary and Alternate Estimate
// using default evaluation options.
func Compare(plan spec.RunPlan, observations []spec.Observation, primary, alternate spec.Estimate) (Result, error) {
	altCopy := alternate
	return Evaluate(Input{
		Plan:         plan,
		Observations: observations,
		Primary:      primary,
		Alternate:    &altCopy,
	})
}

// Evaluate runs Lateral Switch L over Primary (and optional Alternate) against
// Observations, enforcing physical root deduplication, DependencyLabels checks,
// Fari resolver routing, and RunPlan budget caps.
func Evaluate(in Input) (Result, error) {
	obsByID, targetFields, evalTime, replyDeadline, remRounds, err := validateInputs(in)
	if err != nil {
		return Result{}, err
	}

	res := Result{
		Enabled:          in.Plan.ControlMask.Lateral,
		EpisodeID:        in.Primary.EpisodeID,
		Turn:             in.Primary.Turn,
		TargetRevisionID: in.Primary.RevisionID,
	}

	// Disabled switch must emit zero challenges and perform no peer exchange.
	if !in.Plan.ControlMask.Lateral {
		return res, nil
	}

	activeAlt := in.Alternate
	if activeAlt != nil && activeAlt.Status == spec.StatusRetracted {
		activeAlt = nil
	}

	candidateRefs := collectCandidateRefs(in.Primary, activeAlt)
	dedupOpts := DeduplicateOptions{
		EvalTime:           evalTime,
		StrictDependencies: in.StrictDependencies,
	}

	var dedupReport DeduplicationReport
	if len(candidateRefs) > 0 {
		dedupReport, err = DeduplicateWithOptions(in.Observations, dedupOpts, candidateRefs...)
		if err != nil {
			return Result{}, err
		}
	}
	res.Deduplication = dedupReport
	res.DistinctRoots = dedupReport.DistinctRoots
	res.DerivedRoots = slices.Clone(dedupReport.DerivedRoots)
	res.SharedDependencies = dedupReport.SharedDependencies

	refCluster := make(map[string]string, len(dedupReport.ValidRefs))
	for _, cl := range dedupReport.Clusters {
		for _, id := range cl.ObservationIDs {
			refCluster[id] = cl.ClusterID
		}
	}
	issueByID := make(map[string]RefIssue, len(dedupReport.RefIssues))
	for _, iss := range dedupReport.RefIssues {
		issueByID[iss.ObservationID] = iss
	}

	pRefs := classifyEstimateRefs(in.Primary.SourceRefs, obsByID, refCluster, issueByID)
	var aRefs refPartition
	if activeAlt != nil {
		aRefs = classifyEstimateRefs(activeAlt.SourceRefs, obsByID, refCluster, issueByID)
	}

	// Detect turn-level duplicate observations that echo Primary or Alternate refs
	// (e.g., obs-t2-dup in moving_cup_golden.json).
	dupTurnRefs, dupTurnAnchors := scanTurnDuplicates(in.Observations, obsByID, in.Primary, activeAlt, candidateRefs, dedupOpts)
	res.DuplicateTurnRefs = dupTurnRefs

	subjectMismatch := activeAlt != nil &&
		in.Primary.Subject != spec.Unknown &&
		activeAlt.Subject != spec.Unknown &&
		in.Primary.Subject != activeAlt.Subject
	peerRefShift, peerShiftField, peerShiftCh := findPeerReferentShift(in.PeerMessages)

	var rawChallenges []prioritizedChallenge
	subjectMismatchEmitted := false

	for _, field := range targetFields {
		if peerRefShift && (peerShiftField == "" || peerShiftField == field) {
			fa := FieldAssessment{
				Field:              field,
				PrimaryValue:       estimateFieldValue(in.Primary, field),
				AlternateValue:     altFieldValue(activeAlt, field),
				DistinctRoots:      len(pRefs.clusterSet),
				DerivedRoots:       slices.Clone(dedupReport.DerivedRoots),
				SupportingRefs:     slices.Clone(peerShiftCh.SupportingRefs),
				ConflictingRefs:    slices.Clone(peerShiftCh.ConflictingRefs),
				SharedDependencies: dedupReport.SharedDependencies,
				ReasonCode:         spec.ReasonReferentShift,
				ResolveOutcome:     fari.ResolveUnknown,
			}
			res.Fields = append(res.Fields, fa)
			continue
		}
		allowMirrored := in.Plan.ControlMask.ThreeSixty && (!in.RequirePeerMirroredAlignment || hasPeerMirroredFrameForField(in.PeerMessages, field))
		fa, ch := assessField(
			allowMirrored,
			obsByID,
			in.Primary,
			activeAlt,
			pRefs,
			aRefs,
			dedupReport,
			subjectMismatch,
			field,
			remRounds,
			replyDeadline,
		)
		if subjectMismatch && ch != nil && ch.ReasonCode == spec.ReasonSubjectMismatch {
			if subjectMismatchEmitted {
				ch = nil
			} else {
				subjectMismatchEmitted = true
				fa.EmittedChallenge = true
			}
		}
		res.Fields = append(res.Fields, fa)
		if ch != nil {
			rawChallenges = append(rawChallenges, prioritizedChallenge{
				priority:  reasonPriority(ch.ReasonCode),
				challenge: *ch,
			})
		}
	}

	// Ensure a peer echo is still surfaced when Alternate shares Primary's
	// cluster but abstained on every evaluated field.
	if activeAlt != nil && setsIntersect(pRefs.clusterSet, aRefs.clusterSet) && !hasEchoChallenge(rawChallenges) {
		supporting := disjointRefs(pRefs.validRefs, aRefs.validRefs)
		conflicting := slices.Clone(aRefs.validRefs)
		if len(conflicting) > 0 {
			echoField := pickEchoTargetField(in.Primary, targetFields)
			ch := newLateralChallenge(in.Primary, echoField, spec.ReasonSharedOriginEcho, "", "", supporting, conflicting, remRounds, replyDeadline)
			rawChallenges = append(rawChallenges, prioritizedChallenge{
				priority:  reasonPriority(spec.ReasonSharedOriginEcho),
				challenge: ch,
			})
		}
	}

	// Emit intra-estimate echo challenge when Primary cites duplicate echoed refs
	// in its own SourceRefs and no peer echo challenge already reported them.
	if len(pRefs.echoedRefs) > 0 && !hasEchoChallenge(rawChallenges) {
		supporting := pRefs.canonicalRefs
		conflicting := disjointRefs(pRefs.echoedRefs, supporting)
		if len(conflicting) > 0 {
			echoField := pickEchoTargetField(in.Primary, targetFields)
			ch := newLateralChallenge(in.Primary, echoField, spec.ReasonSharedOriginEcho, "", "", supporting, conflicting, remRounds, replyDeadline)
			rawChallenges = append(rawChallenges, prioritizedChallenge{
				priority:  reasonPriority(spec.ReasonSharedOriginEcho),
				challenge: ch,
			})
		}
	}

	// Emit turn-level duplicate echo challenge (e.g. obs-t2-dup) when not already
	// covered by an echo challenge on the same conflicting ref.
	if len(dupTurnRefs) > 0 {
		existingConflicts := make(map[string]struct{})
		for _, pc := range rawChallenges {
			if pc.challenge.ReasonCode == spec.ReasonSharedOriginEcho {
				for _, r := range pc.challenge.ConflictingRefs {
					existingConflicts[r] = struct{}{}
				}
			}
		}
		var newDupRefs []string
		for _, r := range dupTurnRefs {
			if _, ok := existingConflicts[r]; !ok {
				newDupRefs = append(newDupRefs, r)
			}
		}
		if len(newDupRefs) > 0 {
			supporting := disjointRefs(dupTurnAnchors, newDupRefs)
			echoField := pickEchoTargetField(in.Primary, targetFields)
			ch := newLateralChallenge(in.Primary, echoField, spec.ReasonSharedOriginEcho, "", "", supporting, newDupRefs, remRounds, replyDeadline)
			rawChallenges = append(rawChallenges, prioritizedChallenge{
				priority:  reasonPriority(spec.ReasonSharedOriginEcho),
				challenge: ch,
			})
		}
	}

	capped, suppressed, err := finalizeChallenges(rawChallenges, in.Primary.Turn, in.Plan.Budgets.MaxChallengesPerCheck)
	if err != nil {
		return Result{}, err
	}
	res.Challenges = capped
	res.SuppressedChallenges = suppressed

	// Mark which field assessments produced an emitted challenge after budget cap.
	emittedByField := make(map[spec.EstimateField]spec.ChallengeReason, len(capped))
	for _, ch := range capped {
		if _, exists := emittedByField[ch.TargetField]; !exists {
			emittedByField[ch.TargetField] = ch.ReasonCode
		}
	}
	for i := range res.Fields {
		if r, ok := emittedByField[res.Fields[i].Field]; ok && res.Fields[i].ReasonCode == r {
			res.Fields[i].EmittedChallenge = true
		} else {
			res.Fields[i].EmittedChallenge = false
		}
	}

	return res, nil
}

type refPartition struct {
	validRefs     []string
	canonicalRefs []string
	echoedRefs    []string
	missingRefs   []string
	staleRefs     []string
	brokenRefs    []string
	unknownRefs   []string
	clusterSet    map[string]struct{}
	rootSet       map[string]struct{}
}

func classifyEstimateRefs(
	refs []string,
	obsByID map[string]spec.Observation,
	refCluster map[string]string,
	issueByID map[string]RefIssue,
) refPartition {
	p := refPartition{
		clusterSet: make(map[string]struct{}),
		rootSet:    make(map[string]struct{}),
	}
	seenClusters := make(map[string][]string)
	for _, id := range uniqueSorted(refs) {
		if iss, bad := issueByID[id]; bad {
			if _, exists := obsByID[id]; !exists {
				p.unknownRefs = append(p.unknownRefs, id)
				continue
			}
			switch iss.ReasonCode {
			case spec.ReasonStaleReference:
				p.staleRefs = append(p.staleRefs, id)
			case spec.ReasonMissingDependency:
				p.missingRefs = append(p.missingRefs, id)
			default:
				p.brokenRefs = append(p.brokenRefs, id)
			}
			continue
		}
		if cid, ok := refCluster[id]; ok {
			p.validRefs = append(p.validRefs, id)
			p.clusterSet[cid] = struct{}{}
			seenClusters[cid] = append(seenClusters[cid], id)
			if obs, exists := obsByID[id]; exists && obs.SourceRoot != "" {
				p.rootSet[obs.SourceRoot] = struct{}{}
			}
		}
	}
	for _, cid := range sortedSetKeys(p.clusterSet) {
		members := seenClusters[cid]
		rep := pickRepresentative(obsByID, members)
		p.canonicalRefs = append(p.canonicalRefs, rep)
		for _, id := range members {
			if id == rep {
				continue
			}
			// Two raw captures from different turns on the same sensor (without
			// ParentIDs or SharedWith) are temporal history, not intra-estimate echoes.
			if isIntraTurnOrDerivedCopy(obsByID, obsByID[rep], obsByID[id]) {
				p.echoedRefs = append(p.echoedRefs, id)
			} else {
				p.canonicalRefs = append(p.canonicalRefs, id)
			}
		}
	}
	slices.Sort(p.canonicalRefs)
	slices.Sort(p.echoedRefs)
	return p
}

func isIntraTurnOrDerivedCopy(obsByID map[string]spec.Observation, a, b spec.Observation) bool {
	if len(a.ParentIDs) > 0 || len(b.ParentIDs) > 0 {
		return true
	}
	if len(a.Dependencies.SharedWith) > 0 || len(b.Dependencies.SharedWith) > 0 {
		return true
	}
	if a.Dependencies.UpstreamDescription != "" || b.Dependencies.UpstreamDescription != "" {
		return true
	}
	if a.Turn == b.Turn {
		return true
	}
	_ = obsByID
	return false
}

func scanTurnDuplicates(
	observations []spec.Observation,
	obsByID map[string]spec.Observation,
	primary spec.Estimate,
	alt *spec.Estimate,
	candidateRefs []string,
	opts DeduplicateOptions,
) (dupRefs []string, anchorRefs []string) {
	inCandidate := make(map[string]struct{}, len(candidateRefs))
	for _, id := range candidateRefs {
		inCandidate[id] = struct{}{}
	}
	var turnPool []string
	var extraTurnObs []string
	for _, id := range candidateRefs {
		if _, ok := obsByID[id]; ok {
			turnPool = append(turnPool, id)
		}
	}
	for _, obs := range observations {
		if obs.EpisodeID != primary.EpisodeID || obs.Turn != primary.Turn || obs.Status != spec.ObsAvailable {
			continue
		}
		if _, already := inCandidate[obs.ID]; already {
			continue
		}
		extraTurnObs = append(extraTurnObs, obs.ID)
		turnPool = append(turnPool, obs.ID)
	}
	if len(extraTurnObs) == 0 || len(candidateRefs) == 0 {
		return nil, nil
	}
	report, err := DeduplicateWithOptions(observations, opts, turnPool...)
	if err != nil {
		return nil, nil
	}

	candClusters := make(map[string]struct{})
	for _, cl := range report.Clusters {
		hasCand := false
		for _, id := range cl.ObservationIDs {
			if _, ok := inCandidate[id]; ok {
				hasCand = true
				break
			}
		}
		if hasCand {
			candClusters[cl.ClusterID] = struct{}{}
		}
	}
	var dups []string
	anchorSet := make(map[string]struct{})
	for _, cl := range report.Clusters {
		if _, ok := candClusters[cl.ClusterID]; ok {
			rep := pickRepresentative(obsByID, cl.ObservationIDs)
			for _, id := range cl.ObservationIDs {
				if _, isCand := inCandidate[id]; !isCand {
					if isIntraTurnOrDerivedCopy(obsByID, obsByID[rep], obsByID[id]) {
						dups = append(dups, id)
					}
				} else {
					anchorSet[id] = struct{}{}
				}
			}
		} else {
			// Independent non-duplicate turn observation (like obs-t2-alt) also serves as valid anchor.
			for _, id := range cl.ObservationIDs {
				if alt != nil && slices.Contains(alt.SourceRefs, id) {
					anchorSet[id] = struct{}{}
				}
			}
		}
	}
	slices.Sort(dups)
	return dups, sortedSetKeys(anchorSet)
}

func assessField(
	allowMirrored bool,
	obsByID map[string]spec.Observation,
	primary spec.Estimate,
	alt *spec.Estimate,
	pRefs refPartition,
	aRefs refPartition,
	dedupReport DeduplicationReport,
	subjectMismatch bool,
	field spec.EstimateField,
	remRounds int,
	replyDeadline int64,
) (FieldAssessment, *spec.Challenge) {
	pVal := estimateFieldValue(primary, field)
	aVal := spec.Unknown
	if alt != nil {
		aVal = estimateFieldValue(*alt, field)
	}

	fa := FieldAssessment{
		Field:              field,
		PrimaryValue:       pVal,
		AlternateValue:     aVal,
		DistinctRoots:      dedupReport.DistinctRoots,
		DerivedRoots:       slices.Clone(dedupReport.DerivedRoots),
		SharedDependencies: dedupReport.SharedDependencies,
		ResolveOutcome:     fari.ResolveUnknown,
	}

	pKnown := pVal != spec.Unknown
	aKnown := alt != nil && aVal != spec.Unknown

	pValidLineage := pKnown &&
		len(pRefs.validRefs) > 0 &&
		len(pRefs.brokenRefs) == 0 &&
		len(pRefs.staleRefs) == 0 &&
		len(pRefs.missingRefs) == 0 &&
		len(pRefs.unknownRefs) == 0

	aValidLineage := aKnown &&
		len(aRefs.validRefs) > 0 &&
		len(aRefs.brokenRefs) == 0 &&
		len(aRefs.staleRefs) == 0 &&
		len(aRefs.missingRefs) == 0 &&
		len(aRefs.unknownRefs) == 0

	fa.InvalidRefs = collectInvalidRefs(pRefs, aRefs)

	// Subject mismatch prevents any cross-peer corroboration or contradiction.
	if subjectMismatch {
		fa.ReasonCode = spec.ReasonSubjectMismatch
		fa.SupportingRefs = slices.Clone(pRefs.validRefs)
		fa.ConflictingRefs = disjointRefs(aRefs.validRefs, pRefs.validRefs)
		fa.DistinctRoots = len(pRefs.clusterSet)
		fa.ResolveOutcome = fari.Resolve(fari.ResolveRouteInput{
			ValidLineage:  pValidLineage,
			DistinctRoots: uint64(len(pRefs.clusterSet)),
			PrimaryKnown:  pKnown,
			AltKnown:      false,
		})
		var propVal, rivVal string
		if field == spec.FieldObject && pKnown && aKnown && pVal != aVal {
			propVal = aVal
			rivVal = pVal
		}
		ch := newLateralChallenge(primary, field, spec.ReasonSubjectMismatch, propVal, rivVal, fa.SupportingRefs, fa.ConflictingRefs, remRounds, replyDeadline)
		return fa, &ch
	}

	// Handle Primary lineage errors when Primary asserts a known value.
	if pKnown && !pValidLineage {
		reason, badRefs := primaryLineageIssue(pRefs)
		fa.ReasonCode = reason
		fa.ConflictingRefs = slices.Clone(badRefs)
		fa.DistinctRoots = 0
		fa.ResolveOutcome = fari.Resolve(fari.ResolveRouteInput{
			ValidLineage:  false,
			DistinctRoots: 0,
			PrimaryKnown:  true,
			AltKnown:      aValidLineage,
		})
		ch := newLateralChallenge(primary, field, reason, "", "", aRefs.validRefs, disjointRefs(badRefs, aRefs.validRefs), remRounds, replyDeadline)
		return fa, &ch
	}

	// When Primary is known and Alternate is absent or abstaining on this field.
	if pKnown && !aKnown {
		if alt != nil && setsIntersect(pRefs.clusterSet, aRefs.clusterSet) {
			fa.EchoDetected = true
			fa.ReasonCode = spec.ReasonSharedOriginEcho
			fa.SupportingRefs = disjointRefs(pRefs.validRefs, aRefs.validRefs)
			fa.ConflictingRefs = slices.Clone(aRefs.validRefs)
		} else {
			fa.DistinctRoots = len(pRefs.clusterSet)
			fa.SupportingRefs = slices.Clone(pRefs.validRefs)
		}
		fa.ResolveOutcome = fari.Resolve(fari.ResolveRouteInput{
			ValidLineage:  pValidLineage,
			DistinctRoots: uint64(len(pRefs.clusterSet)),
			PrimaryKnown:  true,
			AltKnown:      false,
		})
		return fa, nil
	}

	// When Primary abstained and Alternate asserts a known value.
	if !pKnown && aKnown {
		if !aValidLineage {
			reason, badRefs := primaryLineageIssue(aRefs)
			fa.ReasonCode = reason
			fa.ConflictingRefs = slices.Clone(badRefs)
			fa.DistinctRoots = len(pRefs.clusterSet)
			ch := newLateralChallenge(primary, field, reason, "", "", pRefs.validRefs, disjointRefs(badRefs, pRefs.validRefs), remRounds, replyDeadline)
			return fa, &ch
		}
		// Check whether Alternate merely echoes Primary's own observation lineage.
		if setsIntersect(pRefs.clusterSet, aRefs.clusterSet) {
			fa.EchoDetected = true
			fa.ReasonCode = spec.ReasonSharedOriginEcho
			fa.SupportingRefs = disjointRefs(pRefs.validRefs, aRefs.validRefs)
			fa.ConflictingRefs = slices.Clone(aRefs.validRefs)
			fa.DistinctRoots = len(pRefs.clusterSet)
			ch := newLateralChallenge(primary, field, spec.ReasonSharedOriginEcho, "", "", fa.SupportingRefs, fa.ConflictingRefs, remRounds, replyDeadline)
			return fa, &ch
		}
		altFrame, altFrameOK := observationFrame(obsByID, aRefs.validRefs)
		altDirectCompat := altFrameOK && fari.IsFrameCompatibleWithMain(altFrame, field)
		fa.FrameCompatible = altDirectCompat
		fa.SupportingRefs = slices.Clone(aRefs.validRefs)
		fa.ResolveOutcome = fari.Resolve(fari.ResolveRouteInput{
			ValidLineage:  true,
			DistinctRoots: uint64(dedupReport.DistinctRoots),
			PrimaryKnown:  false,
			AltKnown:      true,
			AltCompatible: altDirectCompat,
			Agrees:        false,
		})
		if !altDirectCompat && !allowMirrored {
			fa.ReasonCode = spec.ReasonAxisMismatch
			fa.SupportingRefs = disjointRefs(pRefs.validRefs, aRefs.validRefs)
			fa.ConflictingRefs = slices.Clone(aRefs.validRefs)
			ch := newLateralChallenge(*alt, field, spec.ReasonAxisMismatch, "", "", fa.SupportingRefs, fa.ConflictingRefs, remRounds, replyDeadline)
			return fa, &ch
		}
		return fa, nil
	}

	// Neither Primary nor Alternate knows this field.
	if !pKnown && !aKnown {
		return fa, nil
	}

	// Both Primary and Alternate assert known values.
	// First check Alternate lineage validity: broken/missing/stale peer cannot
	// corroborate or contradict Primary.
	if !aValidLineage {
		reason, badRefs := primaryLineageIssue(aRefs)
		fa.ReasonCode = reason
		fa.SupportingRefs = slices.Clone(pRefs.validRefs)
		fa.ConflictingRefs = disjointRefs(badRefs, pRefs.validRefs)
		fa.DistinctRoots = len(pRefs.clusterSet)
		fa.ResolveOutcome = fari.Resolve(fari.ResolveRouteInput{
			ValidLineage:  pValidLineage,
			DistinctRoots: uint64(len(pRefs.clusterSet)),
			PrimaryKnown:  true,
			AltKnown:      false,
		})
		ch := newLateralChallenge(primary, field, reason, "", "", fa.SupportingRefs, fa.ConflictingRefs, remRounds, replyDeadline)
		return fa, &ch
	}

	// Check physical/dependency cluster independence BEFORE value comparison!
	// Shared SourceRoot, ParentIDs ancestor, SharedWith, or shared dependency
	// chain collapses clusters and denies independent confirmation.
	sharesOrigin := setsIntersect(pRefs.clusterSet, aRefs.clusterSet)
	if sharesOrigin || dedupReport.DistinctRoots < 2 {
		fa.EchoDetected = true
		fa.ReasonCode = spec.ReasonSharedOriginEcho
		fa.SupportingRefs = disjointRefs(pRefs.validRefs, aRefs.validRefs)
		fa.ConflictingRefs = slices.Clone(aRefs.validRefs)

		// Compare values only to decide whether echoed disagreement still forces
		// Fari ResolveUnknown; echoed agreement NEVER grants corroboration.
		primFrame, pFrameOK := observationFrame(obsByID, pRefs.validRefs)
		altFrame, aFrameOK := observationFrame(obsByID, aRefs.validRefs)
		alignedPrim, alignedAlt, compat := alignCompareValues(allowMirrored, field, primFrame, pFrameOK, pVal, altFrame, aFrameOK, aVal)
		fa.FrameCompatible = compat
		fa.AlignedAltValue = alignedAlt

		agrees := compat && alignedPrim == alignedAlt
		fa.ResolveOutcome = fari.Resolve(fari.ResolveRouteInput{
			ValidLineage:  true,
			DistinctRoots: uint64(dedupReport.DistinctRoots),
			PrimaryKnown:  true,
			AltKnown:      !agrees, // echoed agreement must not be treated as independent alt confirmation
			AltCompatible: compat,
			Agrees:        agrees,
		})
		ch := newLateralChallenge(primary, field, spec.ReasonSharedOriginEcho, "", "", fa.SupportingRefs, fa.ConflictingRefs, remRounds, replyDeadline)
		return fa, &ch
	}

	// DistinctRoots >= 2 and Primary/Alternate are on strictly disjoint physical
	// clusters. Compare values respecting coordinate frames.
	primFrame, pFrameOK := observationFrame(obsByID, pRefs.validRefs)
	altFrame, aFrameOK := observationFrame(obsByID, aRefs.validRefs)
	alignedPrim, alignedAlt, compat := alignCompareValues(allowMirrored, field, primFrame, pFrameOK, pVal, altFrame, aFrameOK, aVal)
	fa.FrameCompatible = compat
	fa.AlignedAltValue = alignedAlt

	if !compat {
		fa.ReasonCode = spec.ReasonAxisMismatch
		fa.SupportingRefs = slices.Clone(aRefs.validRefs)
		fa.ConflictingRefs = slices.Clone(pRefs.validRefs)
		fa.ResolveOutcome = fari.Resolve(fari.ResolveRouteInput{
			ValidLineage:  true,
			DistinctRoots: uint64(dedupReport.DistinctRoots),
			PrimaryKnown:  true,
			AltKnown:      true,
			AltCompatible: false,
			Agrees:        false,
		})
		targetEst := primary
		if pFrameOK && fari.IsFrameCompatibleWithMain(primFrame, field) && (!aFrameOK || !fari.IsFrameCompatibleWithMain(altFrame, field)) {
			targetEst = *alt
			fa.SupportingRefs = slices.Clone(pRefs.validRefs)
			fa.ConflictingRefs = slices.Clone(aRefs.validRefs)
		}
		ch := newLateralChallenge(targetEst, field, spec.ReasonAxisMismatch, "", "", fa.SupportingRefs, fa.ConflictingRefs, remRounds, replyDeadline)
		return fa, &ch
	}

	if alignedPrim == alignedAlt {
		// >=2 independent roots agreeing -> ReasonCorroboration.
		fa.Corroborated = true
		fa.ReasonCode = spec.ReasonCorroboration
		fa.SupportingRefs = uniqueSorted(append(slices.Clone(pRefs.validRefs), aRefs.validRefs...))
		fa.ResolveOutcome = fari.Resolve(fari.ResolveRouteInput{
			ValidLineage:  true,
			DistinctRoots: uint64(dedupReport.DistinctRoots),
			PrimaryKnown:  true,
			AltKnown:      true,
			AltCompatible: true,
			Agrees:        true,
		})
		ch := newLateralChallenge(primary, field, spec.ReasonCorroboration, alignedPrim, "", fa.SupportingRefs, nil, remRounds, replyDeadline)
		return fa, &ch
	}

	// >=2 independent roots disagreeing -> ReasonPeerContradiction.
	fa.Contradicted = true
	fa.ReasonCode = spec.ReasonPeerContradiction
	fa.SupportingRefs = slices.Clone(aRefs.validRefs)
	fa.ConflictingRefs = slices.Clone(pRefs.validRefs)
	fa.ResolveOutcome = fari.Resolve(fari.ResolveRouteInput{
		ValidLineage:  true,
		DistinctRoots: uint64(dedupReport.DistinctRoots),
		PrimaryKnown:  true,
		AltKnown:      true,
		AltCompatible: true,
		Agrees:        false,
	})
	ch := newLateralChallenge(primary, field, spec.ReasonPeerContradiction, alignedAlt, alignedPrim, fa.SupportingRefs, fa.ConflictingRefs, remRounds, replyDeadline)
	return fa, &ch
}

func newLateralChallenge(
	primary spec.Estimate,
	field spec.EstimateField,
	reason spec.ChallengeReason,
	proposed, rival string,
	supporting, conflicting []string,
	remRounds int,
	replyDeadline int64,
) spec.Challenge {
	return spec.Challenge{
		EpisodeID:        primary.EpisodeID,
		SourceCheck:      spec.SwitchLateral,
		TargetRevisionID: primary.RevisionID,
		TargetField:      field,
		ReasonCode:       reason,
		ProposedValue:    proposed,
		RivalValue:       rival,
		SupportingRefs:   nonNilStrings(supporting),
		ConflictingRefs:  nonNilStrings(conflicting),
		RemainingRounds:  remRounds,
		ReplyDeadline:    replyDeadline,
	}
}

func findPeerReferentShift(msgs []spec.Challenge) (found bool, targetField spec.EstimateField, ch spec.Challenge) {
	for _, m := range msgs {
		if m.ReasonCode == spec.ReasonReferentShift || m.ReasonCode == spec.ReasonSubjectMismatch {
			return true, m.TargetField, m
		}
	}
	return false, "", spec.Challenge{}
}

func hasPeerMirroredFrameForField(msgs []spec.Challenge, field spec.EstimateField) bool {
	for _, m := range msgs {
		if m.SourceCheck == spec.SwitchThreeSixty && m.ReasonCode == spec.ReasonMirroredFrame &&
			(m.TargetField == "" || m.TargetField == field) {
			return true
		}
	}
	return false
}

func altFieldValue(alt *spec.Estimate, field spec.EstimateField) string {
	if alt == nil {
		return spec.Unknown
	}
	return estimateFieldValue(*alt, field)
}

func alignCompareValues(
	allowMirrored bool,
	field spec.EstimateField,
	primFrame fari.CoordinateFrame, pFrameOK bool, pVal string,
	altFrame fari.CoordinateFrame, aFrameOK bool, aVal string,
) (alignedPrim, alignedAlt string, compatible bool) {
	if !pFrameOK || !aFrameOK || !primFrame.Valid() || !altFrame.Valid() ||
		primFrame == fari.FrameUnknown || altFrame == fari.FrameUnknown {
		return pVal, "", false
	}
	switch field {
	case spec.FieldObject, spec.FieldColor, spec.FieldAction:
		return pVal, aVal, true
	case spec.FieldHorizontal:
		if primFrame == altFrame {
			return pVal, aVal, true
		}
		if fari.IsFrameCompatibleWithMain(primFrame, field) && fari.IsFrameCompatibleWithMain(altFrame, field) {
			return pVal, aVal, true
		}
		if !allowMirrored {
			return pVal, "", false
		}
		ap := fari.AlignHorizontalToMain(primFrame, pVal)
		aa := fari.AlignHorizontalToMain(altFrame, aVal)
		if ap == spec.Unknown || aa == spec.Unknown {
			return pVal, "", false
		}
		return ap, aa, true
	case spec.FieldVertical:
		if primFrame == altFrame {
			return pVal, aVal, true
		}
		if fari.IsFrameCompatibleWithMain(primFrame, field) && fari.IsFrameCompatibleWithMain(altFrame, field) {
			return pVal, aVal, true
		}
		if !allowMirrored {
			return pVal, "", false
		}
		ap := fari.AlignVerticalToMain(primFrame, pVal)
		aa := fari.AlignVerticalToMain(altFrame, aVal)
		if ap == spec.Unknown || aa == spec.Unknown {
			return pVal, "", false
		}
		return ap, aa, true
	default:
		return pVal, "", false
	}
}

func observationFrame(obsByID map[string]spec.Observation, refs []string) (fari.CoordinateFrame, bool) {
	if len(refs) == 0 {
		return fari.FrameUnknown, false
	}
	var frame fari.CoordinateFrame
	for i, id := range refs {
		obs, ok := obsByID[id]
		if !ok {
			return fari.FrameUnknown, false
		}
		cf := fari.CoordinateFrame(obs.CoordinateFrame)
		if !cf.Valid() || cf == fari.FrameUnknown {
			return fari.FrameUnknown, false
		}
		if i == 0 {
			frame = cf
			continue
		}
		if cf != frame {
			return fari.FrameUnknown, false
		}
	}
	return frame, true
}

func validateInputs(in Input) (
	obsByID map[string]spec.Observation,
	targetFields []spec.EstimateField,
	evalTime int64,
	replyDeadline int64,
	remRounds int,
	err error,
) {
	if err := in.Plan.Validate(); err != nil {
		return nil, nil, 0, 0, 0, err
	}
	if err := in.Primary.Validate(); err != nil {
		return nil, nil, 0, 0, 0, err
	}
	if in.Alternate != nil {
		if err := in.Alternate.Validate(); err != nil {
			return nil, nil, 0, 0, 0, err
		}
		if in.Alternate.EpisodeID != in.Primary.EpisodeID {
			return nil, nil, 0, 0, 0, fmt.Errorf("%w: alternate episode_id %q != primary %q", spec.ErrInvalidContract, in.Alternate.EpisodeID, in.Primary.EpisodeID)
		}
		if in.Alternate.Turn != in.Primary.Turn {
			return nil, nil, 0, 0, 0, fmt.Errorf("%w: alternate turn %d != primary %d", spec.ErrInvalidContract, in.Alternate.Turn, in.Primary.Turn)
		}
		if in.Alternate.RevisionID == in.Primary.RevisionID {
			return nil, nil, 0, 0, 0, fmt.Errorf("%w: alternate revision_id %q matches primary", spec.ErrInvalidContract, in.Alternate.RevisionID)
		}
	}

	obsByID, err = indexObservations(in.Observations)
	if err != nil {
		return nil, nil, 0, 0, 0, err
	}

	if len(in.TargetFields) == 0 {
		targetFields = slices.Clone(defaultTargetFields)
	} else {
		seen := make(map[spec.EstimateField]struct{}, len(in.TargetFields))
		for _, f := range in.TargetFields {
			if !f.Valid() {
				return nil, nil, 0, 0, 0, fmt.Errorf("%w: invalid target_field %q", spec.ErrInvalidVocab, f)
			}
			if _, dup := seen[f]; dup {
				return nil, nil, 0, 0, 0, fmt.Errorf("%w: duplicate target_field %q", spec.ErrInvalidContract, f)
			}
			seen[f] = struct{}{}
			targetFields = append(targetFields, f)
		}
	}

	if in.EvalTime < 0 {
		return nil, nil, 0, 0, 0, fmt.Errorf("%w: negative eval_time %d", spec.ErrInvalidContract, in.EvalTime)
	}
	evalTime = in.EvalTime
	if evalTime == 0 {
		evalTime = in.Primary.EventTime
		if in.Alternate != nil && in.Alternate.EventTime > evalTime {
			evalTime = in.Alternate.EventTime
		}
	}

	if in.ReplyDeadline < 0 {
		return nil, nil, 0, 0, 0, fmt.Errorf("%w: negative reply_deadline %d", spec.ErrInvalidContract, in.ReplyDeadline)
	}
	replyDeadline = in.ReplyDeadline
	if replyDeadline == 0 {
		base := evalTime
		if base <= 0 {
			base = 1
		}
		replyDeadline = base + 300
	}

	if in.RemainingRounds < 0 || in.RemainingRounds > in.Plan.Budgets.MaxChallengeRounds {
		return nil, nil, 0, 0, 0, fmt.Errorf("%w: remaining_rounds %d outside [0..%d]", spec.ErrBudgetExceeded, in.RemainingRounds, in.Plan.Budgets.MaxChallengeRounds)
	}
	if err := validatePeerMessages(in.Plan, in.Primary, obsByID, in.PeerMessages); err != nil {
		return nil, nil, 0, 0, 0, err
	}

	hasLateralEdge := false
	if in.Plan.ReviewMode == spec.ReviewOverlapping {
		for _, edge := range in.Plan.ChallengeEdges {
			if edge.From == spec.SwitchLateral || edge.To == spec.SwitchLateral {
				hasLateralEdge = true
				break
			}
		}
	}
	remRounds = in.RemainingRounds
	if remRounds == 0 && hasLateralEdge && len(in.PeerMessages) == 0 && in.Plan.Budgets.MaxChallengeRounds > 0 {
		remRounds = 1
	}
	if len(in.PeerMessages) > 0 {
		remRounds = 0
	}

	return obsByID, targetFields, evalTime, replyDeadline, remRounds, nil
}

func validatePeerMessages(
	plan spec.RunPlan,
	primary spec.Estimate,
	obsByID map[string]spec.Observation,
	msgs []spec.Challenge,
) error {
	if len(msgs) == 0 {
		return nil
	}
	if plan.ReviewMode == spec.ReviewPrivate {
		return fmt.Errorf("%w: private review mode cannot accept peer challenges", spec.ErrInvalidContract)
	}
	allowedSenders := make(map[spec.SwitchRole]struct{})
	for _, edge := range plan.ChallengeEdges {
		if edge.To == spec.SwitchLateral {
			allowedSenders[edge.From] = struct{}{}
		}
	}
	for _, ch := range msgs {
		if err := ch.Validate(); err != nil {
			return err
		}
		if ch.EpisodeID != primary.EpisodeID || ch.TargetRevisionID != primary.RevisionID {
			return fmt.Errorf("%w: peer challenge %q targets mismatched episode/revision", spec.ErrInvalidContract, ch.ChallengeID)
		}
		if _, ok := allowedSenders[ch.SourceCheck]; !ok {
			return fmt.Errorf("%w: peer challenge %q from unauthorized check %q", spec.ErrInvalidContract, ch.ChallengeID, ch.SourceCheck)
		}
		for _, ref := range ch.SupportingRefs {
			if _, ok := obsByID[ref]; !ok {
				return fmt.Errorf("%w: peer challenge %q cites unknown supporting ref %q", spec.ErrMissingRoot, ch.ChallengeID, ref)
			}
		}
		for _, ref := range ch.ConflictingRefs {
			if _, ok := obsByID[ref]; !ok {
				return fmt.Errorf("%w: peer challenge %q cites unknown conflicting ref %q", spec.ErrMissingRoot, ch.ChallengeID, ref)
			}
		}
	}
	return nil
}

func collectCandidateRefs(primary spec.Estimate, alt *spec.Estimate) []string {
	var refs []string
	refs = append(refs, primary.SourceRefs...)
	if alt != nil {
		refs = append(refs, alt.SourceRefs...)
	}
	if len(refs) == 0 {
		return nil
	}
	return uniqueSorted(refs)
}

func collectInvalidRefs(pRefs, aRefs refPartition) []string {
	var out []string
	out = append(out, pRefs.missingRefs...)
	out = append(out, pRefs.staleRefs...)
	out = append(out, pRefs.brokenRefs...)
	out = append(out, pRefs.unknownRefs...)
	out = append(out, aRefs.missingRefs...)
	out = append(out, aRefs.staleRefs...)
	out = append(out, aRefs.brokenRefs...)
	out = append(out, aRefs.unknownRefs...)
	if len(out) == 0 {
		return nil
	}
	return uniqueSorted(out)
}

func primaryLineageIssue(p refPartition) (spec.ChallengeReason, []string) {
	if len(p.brokenRefs) > 0 {
		return spec.ReasonLineageBreak, p.brokenRefs
	}
	if len(p.staleRefs) > 0 {
		return spec.ReasonStaleReference, p.staleRefs
	}
	if len(p.missingRefs) > 0 {
		return spec.ReasonMissingDependency, p.missingRefs
	}
	// Unknown ref IDs not in obsByID cannot be placed into Challenge refs without
	// failing ValidateWorkerEpisode, so report MissingDependency with empty refs.
	return spec.ReasonMissingDependency, nil
}

func pickEchoTargetField(est spec.Estimate, fields []spec.EstimateField) spec.EstimateField {
	for _, f := range fields {
		if estimateFieldValue(est, f) == spec.Unknown {
			return f
		}
	}
	if len(fields) > 0 {
		return fields[0]
	}
	return spec.FieldObject
}

type prioritizedChallenge struct {
	priority  int
	challenge spec.Challenge
}

func reasonPriority(r spec.ChallengeReason) int {
	switch r {
	case spec.ReasonLineageBreak, spec.ReasonMissingDependency, spec.ReasonStaleReference:
		return 1
	case spec.ReasonSubjectMismatch:
		return 2
	case spec.ReasonSharedOriginEcho:
		return 3
	case spec.ReasonPeerContradiction:
		return 4
	case spec.ReasonAxisMismatch:
		return 5
	case spec.ReasonCorroboration:
		return 6
	default:
		return 7
	}
}

func hasEchoChallenge(list []prioritizedChallenge) bool {
	for _, pc := range list {
		if pc.challenge.ReasonCode == spec.ReasonSharedOriginEcho {
			return true
		}
	}
	return false
}

func finalizeChallenges(raw []prioritizedChallenge, turn int, capLimit int) ([]spec.Challenge, int, error) {
	if len(raw) == 0 {
		return nil, 0, nil
	}
	slices.SortStableFunc(raw, func(a, b prioritizedChallenge) int {
		if a.priority != b.priority {
			if a.priority < b.priority {
				return -1
			}
			return 1
		}
		return 0
	})
	suppressed := 0
	if capLimit > 0 && len(raw) > capLimit {
		suppressed = len(raw) - capLimit
		raw = raw[:capLimit]
	}
	out := make([]spec.Challenge, 0, len(raw))
	fieldSeq := make(map[spec.EstimateField]int, len(raw))
	for _, item := range raw {
		ch := item.challenge
		fieldSeq[ch.TargetField]++
		ch.ChallengeID = fmt.Sprintf("chal-l-t%d-%s-%d", turn, ch.TargetField, fieldSeq[ch.TargetField])
		if len(ch.SupportingRefs) > spec.DefaultBudgets().MaxSourceRefs {
			ch.SupportingRefs = ch.SupportingRefs[:spec.DefaultBudgets().MaxSourceRefs]
		}
		if len(ch.ConflictingRefs) > spec.DefaultBudgets().MaxSourceRefs {
			ch.ConflictingRefs = ch.ConflictingRefs[:spec.DefaultBudgets().MaxSourceRefs]
		}
		if err := ch.Validate(); err != nil {
			return nil, 0, err
		}
		out = append(out, ch)
	}
	return out, suppressed, nil
}

func disjointRefs(refs, exclude []string) []string {
	if len(refs) == 0 {
		return []string{}
	}
	excl := make(map[string]struct{}, len(exclude))
	for _, r := range exclude {
		excl[r] = struct{}{}
	}
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		if _, skip := excl[r]; !skip {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	return out
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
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
