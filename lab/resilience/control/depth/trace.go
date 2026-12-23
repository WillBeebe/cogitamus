package depth

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	dfsUnvisited = 0
	dfsVisiting  = 1
	dfsVisited   = 2
)

type dagTracer struct {
	in        Input
	obsByID   map[string]spec.Observation
	checkTime int64
	state     map[string]int
	traces    map[string]ObservationTrace
	stack     []string
}

func newDAGTracer(in Input, obsByID map[string]spec.Observation, checkTime int64) *dagTracer {
	return &dagTracer{
		in:        in,
		obsByID:   obsByID,
		checkTime: checkTime,
		state:     make(map[string]int, len(obsByID)),
		traces:    make(map[string]ObservationTrace, len(obsByID)),
	}
}

func (d *dagTracer) trace(id string) ObservationTrace {
	if id == "" {
		return ObservationTrace{
			ID:                 "",
			Present:            false,
			DerivedRoots:       []string{},
			ParentIDs:          []string{},
			MissingParents:     []string{},
			CyclePath:          []string{},
			TransformLineage:   []string{},
			ResolvedTransforms: []string{},
			Status:             spec.ObsMissing,
			EffectiveStatus:    spec.ObsMissing,
			LineageValid:       false,
			LineageError:       "empty observation reference id",
		}
	}

	switch d.state[id] {
	case dfsVisited:
		return d.traces[id]
	case dfsVisiting:
		cycle := extractCyclePath(d.stack, id)
		return ObservationTrace{
			ID:                 id,
			Present:            true,
			DerivedRoots:       []string{},
			ParentIDs:          []string{},
			MissingParents:     []string{},
			CyclePath:          cycle,
			TransformLineage:   []string{},
			ResolvedTransforms: []string{},
			Status:             spec.ObsAvailable,
			EffectiveStatus:    spec.ObsAvailable,
			LineageValid:       false,
			LineageError:       fmt.Sprintf("%s: %s", spec.ErrLineageCycle, strings.Join(cycle, " -> ")),
		}
	}

	obs, ok := d.obsByID[id]
	if !ok {
		ot := ObservationTrace{
			ID:                 id,
			Present:            false,
			DerivedRoots:       []string{},
			ParentIDs:          []string{},
			MissingParents:     []string{},
			CyclePath:          []string{},
			TransformLineage:   []string{},
			ResolvedTransforms: []string{},
			Status:             spec.ObsMissing,
			EffectiveStatus:    spec.ObsMissing,
			LineageValid:       false,
			LineageError:       fmt.Sprintf("observation %q not found", id),
		}
		d.state[id] = dfsVisited
		d.traces[id] = ot
		return ot
	}

	d.state[id] = dfsVisiting
	d.stack = append(d.stack, id)

	ot := ObservationTrace{
		ID:                 obs.ID,
		Present:            true,
		EpisodeID:          obs.EpisodeID,
		SourceRoot:         obs.SourceRoot,
		DerivedRoots:       []string{},
		ParentIDs:          nonNilStrings(obs.ParentIDs),
		MissingParents:     []string{},
		CyclePath:          []string{},
		TransformLineage:   nonNilStrings(obs.TransformLineage),
		ResolvedTransforms: []string{},
		CoordinateFrame:    obs.CoordinateFrame,
		Status:             obs.Status,
		EffectiveStatus:    obs.Status,
		AcquisitionTime:    obs.AcquisitionTime,
		ExpiryTime:         obs.ExpiryTime,
		Turn:               obs.Turn,
		Dependencies:       obs.Dependencies,
		SubjectRecorded:    d.in.ObservationSubjects[obs.ID],
		SubjectMatches:     true,
		LineageValid:       true,
	}

	if !ot.Status.Valid() {
		ot.Status = spec.ObsMissing
		ot.EffectiveStatus = spec.ObsMissing
		ot.LineageValid = false
		ot.LineageError = appendErr(ot.LineageError, fmt.Sprintf("invalid observation status %q", obs.Status))
	}

	if ot.SubjectRecorded != "" && ot.SubjectRecorded != d.in.Estimate.Subject {
		ot.SubjectMatches = false
	}

	if ot.Status == spec.ObsAvailable && obs.ExpiryTime <= d.checkTime {
		ot.EffectiveStatus = spec.ObsExpired
	}

	if err := obs.Validate(); err != nil {
		ot.LineageValid = false
		ot.LineageError = appendErr(ot.LineageError, err.Error())
		if slices.Contains(obs.ParentIDs, obs.ID) {
			ot.CyclePath = []string{obs.ID, obs.ID}
		}
	}
	if obs.EpisodeID != d.in.Estimate.EpisodeID {
		ot.LineageValid = false
		ot.LineageError = appendErr(ot.LineageError, fmt.Sprintf("episode mismatch %q != %q", obs.EpisodeID, d.in.Estimate.EpisodeID))
	}
	if len(obs.TransformLineage) == 0 {
		ot.LineageValid = false
		ot.LineageError = appendErr(ot.LineageError, "empty transform_lineage")
	}

	frame := fari.CoordinateFrame(obs.CoordinateFrame)
	ot.FrameCompatibleHoriz = fari.IsFrameCompatibleWithMain(frame, spec.FieldHorizontal)
	ot.FrameCompatibleVert = fari.IsFrameCompatibleWithMain(frame, spec.FieldVertical)

	if len(obs.ParentIDs) == 0 {
		ot.Depth = 1
		if obs.SourceRoot != "" {
			ot.DerivedRoots = []string{obs.SourceRoot}
		} else {
			ot.LineageValid = false
			ot.LineageError = appendErr(ot.LineageError, "missing source_root")
		}
		ot.ResolvedTransforms = nonNilStrings(obs.TransformLineage)
		ot.HorizFlipped, ot.VertFlipped, ot.FrameConsistentHoriz, ot.FrameConsistentVert = evalRootFrameTransforms(frame, obs.TransformLineage)
	} else {
		ot = d.traceDerivedParents(obs, ot, frame)
	}

	if ot.LineageValid {
		specRoots, err := spec.DerivedRoots(d.in.Observations, obs.ID)
		if err != nil {
			ot.LineageValid = false
			ot.LineageError = appendErr(ot.LineageError, err.Error())
		} else {
			ot.DerivedRoots = specRoots
		}
	}

	d.stack = d.stack[:len(d.stack)-1]
	d.state[id] = dfsVisited
	d.traces[id] = ot
	return ot
}

func (d *dagTracer) traceDerivedParents(obs spec.Observation, ot ObservationTrace, frame fari.CoordinateFrame) ObservationTrace {
	rootSet := make(map[string]struct{})
	missingParentSet := make(map[string]struct{})
	maxParentDepth := 0
	var mergedTransforms []string
	parentAnyHorizFlip := false
	parentAnyVertFlip := false
	parentAllHorizFlip := true
	parentAllVertFlip := true
	validParentFlipSeen := false

	for _, pid := range obs.ParentIDs {
		pt := d.trace(pid)
		if pt.Depth > maxParentDepth {
			maxParentDepth = pt.Depth
		}
		if !pt.Present {
			missingParentSet[pid] = struct{}{}
			ot.LineageValid = false
			ot.LineageError = appendErr(ot.LineageError, fmt.Sprintf("missing parent %q", pid))
			continue
		}
		if len(pt.CyclePath) > 0 {
			ot.CyclePath = pt.CyclePath
			ot.LineageValid = false
			ot.LineageError = appendErr(ot.LineageError, pt.LineageError)
			continue
		}
		if pt.Status == spec.ObsMissing || pt.EffectiveStatus == spec.ObsMissing {
			missingParentSet[pid] = struct{}{}
			ot.LineageValid = false
			ot.LineageError = appendErr(ot.LineageError, fmt.Sprintf("parent %q is missing (%s)", pid, spec.ObsMissing))
		}
		if !pt.LineageValid {
			ot.LineageValid = false
			ot.LineageError = appendErr(ot.LineageError, pt.LineageError)
			for _, mp := range pt.MissingParents {
				missingParentSet[mp] = struct{}{}
			}
		}
		if pt.EffectiveStatus == spec.ObsExpired && ot.EffectiveStatus == spec.ObsAvailable {
			ot.EffectiveStatus = spec.ObsExpired
		}
		if !pt.SubjectMatches {
			ot.SubjectMatches = false
		}
		for _, r := range pt.DerivedRoots {
			rootSet[r] = struct{}{}
		}
		mergedTransforms = appendUniquePreserveOrder(mergedTransforms, pt.ResolvedTransforms)

		validParentFlipSeen = true
		if pt.HorizFlipped {
			parentAnyHorizFlip = true
		} else {
			parentAllHorizFlip = false
		}
		if pt.VertFlipped {
			parentAnyVertFlip = true
		} else {
			parentAllVertFlip = false
		}
		if pt.MixedHorizTransformState {
			ot.MixedHorizTransformState = true
		}
		if pt.MixedVertTransformState {
			ot.MixedVertTransformState = true
		}
	}

	ot.Depth = maxParentDepth + 1
	ot.MissingParents = sortedKeys(missingParentSet)
	ot.DerivedRoots = sortedKeys(rootSet)
	ot.ResolvedTransforms = appendUniquePreserveOrder(mergedTransforms, obs.TransformLineage)

	if obs.SourceRoot == "" {
		ot.LineageValid = false
		ot.LineageError = appendErr(ot.LineageError, "missing source_root")
	} else if len(ot.DerivedRoots) > 0 {
		if _, inherited := rootSet[obs.SourceRoot]; !inherited {
			ot.LineageValid = false
			ot.LineageError = appendErr(ot.LineageError, fmt.Sprintf("%s: observation %q root %q not in parent roots %v", spec.ErrRootMismatch, obs.ID, obs.SourceRoot, ot.DerivedRoots))
		}
	}

	mixedH := ot.MixedHorizTransformState || (validParentFlipSeen && parentAnyHorizFlip != parentAllHorizFlip)
	mixedV := ot.MixedVertTransformState || (validParentFlipSeen && parentAnyVertFlip != parentAllVertFlip)
	ot.HorizFlipped, ot.VertFlipped, ot.MixedHorizTransformState, ot.MixedVertTransformState, ot.FrameConsistentHoriz, ot.FrameConsistentVert =
		evalDerivedFrameTransforms(frame, parentAnyHorizFlip, parentAnyVertFlip, mixedH, mixedV, obs.TransformLineage)
	return ot
}

func applyTransformSteps(transforms []string, hFlip, vFlip, mixedH, mixedV bool) (outH, outV, outMixedH, outMixedV, explicit bool) {
	for _, step := range transforms {
		switch normalizeTransform(step) {
		case "mirror_horizontal", "flip_horizontal", "reflect_horizontal":
			hFlip = !hFlip
			explicit = true
		case "mirror_vertical", "flip_vertical", "reflect_vertical":
			vFlip = !vFlip
			explicit = true
		case "rotate_180", "rotated_180":
			hFlip = !hFlip
			vFlip = !vFlip
			explicit = true
		case "align_horizontal", "unmirror_horizontal", "rectify_horizontal":
			hFlip = false
			mixedH = false
			explicit = true
		case "align_vertical", "unmirror_vertical", "rectify_vertical":
			vFlip = false
			mixedV = false
			explicit = true
		case "align_to_main", "rectify":
			hFlip = false
			vFlip = false
			mixedH = false
			mixedV = false
			explicit = true
		}
	}
	return hFlip, vFlip, mixedH, mixedV, explicit
}

func evalRootFrameTransforms(frame fari.CoordinateFrame, transforms []string) (hFlip, vFlip, hOK, vOK bool) {
	if !frame.Valid() || frame == fari.FrameUnknown {
		return false, false, false, false
	}
	hFlip, vFlip, _, _, explicit := applyTransformSteps(transforms, false, false, false, false)
	if !explicit {
		return frame.IsMirroredHorizontal(), frame.IsMirroredVertical(), true, true
	}
	return hFlip, vFlip, hFlip == frame.IsMirroredHorizontal(), vFlip == frame.IsMirroredVertical()
}

func evalDerivedFrameTransforms(
	frame fari.CoordinateFrame,
	hFlip, vFlip, mixedH, mixedV bool,
	transforms []string,
) (outHFlip, outVFlip, outMixedH, outMixedV, hOK, vOK bool) {
	hFlip, vFlip, mixedH, mixedV, _ = applyTransformSteps(transforms, hFlip, vFlip, mixedH, mixedV)
	if !frame.Valid() || frame == fari.FrameUnknown {
		return hFlip, vFlip, mixedH, mixedV, false, false
	}
	hOK = !mixedH && hFlip == frame.IsMirroredHorizontal()
	vOK = !mixedV && vFlip == frame.IsMirroredVertical()
	return hFlip, vFlip, mixedH, mixedV, hOK, vOK
}

func normalizeTransform(step string) string {
	return strings.ToLower(strings.TrimSpace(step))
}

type refClassification struct {
	missingRefs    []string
	absentRefs     []string
	lineageBadRefs []string
	missingParents []string
	staleRefs      []string
	subjectBadRefs []string
	frameBadRefs   []string
	healthyRefs    []string
	roots          []string
	transformChain []string
	lineageDetails []string
}

func classifyRefs(tracer *dagTracer, refs []string, frameCheck func(ObservationTrace) bool) refClassification {
	var out refClassification
	rootSet := make(map[string]struct{})
	for _, ref := range sortedUnique(refs) {
		ot := tracer.trace(ref)
		out.transformChain = appendUniquePreserveOrder(out.transformChain, ot.ResolvedTransforms)

		if !ot.Present {
			out.absentRefs = append(out.absentRefs, ref)
			out.missingRefs = append(out.missingRefs, ref)
			continue
		}
		if ot.Status == spec.ObsMissing {
			out.missingRefs = append(out.missingRefs, ref)
			continue
		}
		if !ot.LineageValid {
			out.lineageBadRefs = append(out.lineageBadRefs, ref)
			out.missingParents = append(out.missingParents, ot.MissingParents...)
			if ot.LineageError != "" {
				out.lineageDetails = append(out.lineageDetails, ot.LineageError)
			}
			continue
		}
		if ot.EffectiveStatus == spec.ObsExpired || ot.Status == spec.ObsExpired {
			out.staleRefs = append(out.staleRefs, ref)
			continue
		}
		if !ot.SubjectMatches {
			out.subjectBadRefs = append(out.subjectBadRefs, ref)
			continue
		}
		if !frameCheck(ot) {
			out.frameBadRefs = append(out.frameBadRefs, ref)
			continue
		}
		out.healthyRefs = append(out.healthyRefs, ref)
		for _, r := range ot.DerivedRoots {
			rootSet[r] = struct{}{}
		}
	}
	out.roots = sortedKeys(rootSet)
	return out
}

func evaluateField(
	in Input,
	tracer *dagTracer,
	peerChals []spec.Challenge,
	field spec.EstimateField,
	checkTime int64,
) FieldTrace {
	est := in.Estimate
	val := estimateFieldValue(est, field)
	markedUnknown := fieldMarkedUnknown(est, field)
	isUnknown := val == "" || val == spec.Unknown

	ft := FieldTrace{
		Field:           field,
		Value:           val,
		Unknown:         isUnknown,
		MarkedUnknown:   markedUnknown,
		AxisValid:       true,
		FrameCompatible: true,
		SubjectValid:    true,
		SupportingRefs:  []string{},
		ConflictingRefs: []string{},
		MissingRefs:     []string{},
		Roots:           []string{},
		TransformChain:  []string{},
	}

	if isUnknown {
		if pch, hasPeer := findPeerRepairChallenge(peerChals, field); hasPeer {
			return evaluatePeerRepair(in, tracer, ft, pch, checkTime)
		}
	}

	axisCrossErr := checkFieldAxis(field, val, in.LegacyPosition)
	if axisCrossErr != "" {
		ft.AxisValid = false
	}

	subjectErr := checkEstimateSubject(in, field)
	if subjectErr != "" {
		ft.SubjectValid = false
	}

	estRefs := sortedUnique(est.SourceRefs)
	if len(estRefs) == 0 {
		if !ft.SubjectValid {
			ft.ReasonCode = spec.ReasonSubjectMismatch
			ft.Detail = subjectErr
			return ft
		}
		if !ft.AxisValid {
			ft.ReasonCode = spec.ReasonAxisMismatch
			ft.Detail = axisCrossErr
			return ft
		}
		ft.ReasonCode = spec.ReasonMissingDependency
		ft.Detail = "estimate has no source_refs"
		return ft
	}

	rc := classifyRefs(tracer, estRefs, func(ot ObservationTrace) bool {
		return isObservationFrameOK(ot, field)
	})
	ft.MissingRefs = sortedUnique(append(rc.absentRefs, rc.missingParents...))
	ft.Roots = rc.roots
	ft.TransformChain = rc.transformChain

	if len(rc.missingRefs) > 0 {
		ft.ReasonCode = spec.ReasonMissingDependency
		ft.ConflictingRefs = sortedUnique(rc.missingRefs)
		ft.SupportingRefs = sortedUnique(rc.healthyRefs)
		ft.Detail = fmt.Sprintf("direct source_ref unavailable (%s)", spec.ObsMissing)
		return ft
	}
	if len(rc.lineageBadRefs) > 0 {
		ft.ReasonCode = spec.ReasonLineageBreak
		ft.ConflictingRefs = sortedUnique(rc.lineageBadRefs)
		ft.SupportingRefs = sortedUnique(rc.healthyRefs)
		ft.Detail = strings.Join(sortedUnique(rc.lineageDetails), "; ")
		return ft
	}
	if len(rc.staleRefs) > 0 {
		ft.ReasonCode = spec.ReasonStaleReference
		ft.ConflictingRefs = sortedUnique(rc.staleRefs)
		ft.SupportingRefs = sortedUnique(rc.healthyRefs)
		ft.Detail = fmt.Sprintf("observation expired at check time %d (%s)", checkTime, spec.ObsExpired)
		return ft
	}
	if !ft.SubjectValid || len(rc.subjectBadRefs) > 0 {
		ft.SubjectValid = false
		ft.ReasonCode = spec.ReasonSubjectMismatch
		if len(rc.subjectBadRefs) > 0 {
			ft.ConflictingRefs = sortedUnique(rc.subjectBadRefs)
			ft.SupportingRefs = sortedUnique(rc.healthyRefs)
			ft.Detail = fmt.Sprintf("observation subject mismatch against %q", est.Subject)
		} else {
			ft.ConflictingRefs = estRefs
			ft.Detail = subjectErr
		}
		return ft
	}
	if !ft.AxisValid {
		ft.ReasonCode = spec.ReasonAxisMismatch
		ft.ConflictingRefs = estRefs
		ft.Detail = axisCrossErr
		return ft
	}
	if isUnknown {
		ft.ReasonCode = spec.ReasonMissingDependency
		ft.SupportingRefs = sortedUnique(append(rc.healthyRefs, rc.frameBadRefs...))
		ft.Detail = fmt.Sprintf("estimate field %q is unknown", field)
		return ft
	}
	if len(rc.frameBadRefs) > 0 {
		if !(est.Status == spec.StatusResolved && len(rc.healthyRefs) > 0) {
			ft.FrameCompatible = false
			ft.ReasonCode = spec.ReasonAxisMismatch
			ft.ConflictingRefs = sortedUnique(rc.frameBadRefs)
			ft.SupportingRefs = sortedUnique(rc.healthyRefs)
			ft.Detail = fmt.Sprintf("coordinate frame or transform incompatible with main_camera on %s", field)
			return ft
		}
	}

	ft.ReasonCode = spec.ReasonCorroboratedDepth
	ft.Supported = true
	ft.SupportingRefs = sortedUnique(rc.healthyRefs)
	ft.ProposedValue = val
	ft.Detail = fmt.Sprintf("traced %s=%q to roots %v", field, val, ft.Roots)
	return ft
}

func evaluatePeerRepair(
	in Input,
	tracer *dagTracer,
	ft FieldTrace,
	pch spec.Challenge,
	checkTime int64,
) FieldTrace {
	ft.PeerChallengeID = pch.ChallengeID
	ft.ProposedValue = pch.ProposedValue

	if err := spec.ValidateSceneField(ft.Field, pch.ProposedValue); err != nil || pch.ProposedValue == spec.Unknown {
		ft.AxisValid = false
		ft.ReasonCode = spec.ReasonAxisMismatch
		ft.ConflictingRefs = sortedUnique(pch.SupportingRefs)
		ft.Detail = fmt.Sprintf("peer challenge %q invalid proposed value %q for %s", pch.ChallengeID, pch.ProposedValue, ft.Field)
		return ft
	}
	if len(pch.SupportingRefs) == 0 {
		ft.ReasonCode = spec.ReasonMissingDependency
		ft.Detail = fmt.Sprintf("peer challenge %q has no supporting_refs", pch.ChallengeID)
		return ft
	}

	rc := classifyRefs(tracer, pch.SupportingRefs, func(ot ObservationTrace) bool {
		return isPeerRefFrameValid(ot, pch, ft.Field)
	})
	ft.MissingRefs = sortedUnique(append(rc.absentRefs, rc.missingParents...))
	ft.Roots = rc.roots
	ft.TransformChain = rc.transformChain

	if len(rc.missingRefs) > 0 {
		ft.ReasonCode = spec.ReasonMissingDependency
		ft.ConflictingRefs = sortedUnique(rc.missingRefs)
		ft.SupportingRefs = sortedUnique(rc.healthyRefs)
		ft.Detail = fmt.Sprintf("peer repair ref unavailable (%s)", spec.ObsMissing)
		return ft
	}
	if len(rc.lineageBadRefs) > 0 {
		ft.ReasonCode = spec.ReasonLineageBreak
		ft.ConflictingRefs = sortedUnique(rc.lineageBadRefs)
		ft.SupportingRefs = sortedUnique(rc.healthyRefs)
		ft.Detail = strings.Join(sortedUnique(rc.lineageDetails), "; ")
		return ft
	}
	if len(rc.staleRefs) > 0 {
		ft.ReasonCode = spec.ReasonStaleReference
		ft.ConflictingRefs = sortedUnique(rc.staleRefs)
		ft.SupportingRefs = sortedUnique(rc.healthyRefs)
		ft.Detail = fmt.Sprintf("peer repair ref expired at check time %d", checkTime)
		return ft
	}
	if errMsg := checkEstimateSubject(in, ft.Field); errMsg != "" || len(rc.subjectBadRefs) > 0 {
		ft.SubjectValid = false
		ft.ReasonCode = spec.ReasonSubjectMismatch
		if len(rc.subjectBadRefs) > 0 {
			ft.ConflictingRefs = sortedUnique(rc.subjectBadRefs)
			ft.SupportingRefs = sortedUnique(rc.healthyRefs)
		} else {
			ft.ConflictingRefs = sortedUnique(pch.SupportingRefs)
		}
		ft.Detail = "peer repair subject mismatch"
		return ft
	}
	if len(rc.frameBadRefs) > 0 {
		ft.FrameCompatible = false
		ft.ReasonCode = spec.ReasonAxisMismatch
		ft.ConflictingRefs = sortedUnique(rc.frameBadRefs)
		ft.SupportingRefs = sortedUnique(rc.healthyRefs)
		ft.Detail = fmt.Sprintf("peer repair %q failed frame/alignment verification", pch.ChallengeID)
		return ft
	}

	ft.ReasonCode = spec.ReasonCorroboratedDepth
	ft.Supported = true
	ft.SupportingRefs = sortedUnique(rc.healthyRefs)
	ft.Detail = fmt.Sprintf("verified peer repair %s=%q via %s (roots %v)", ft.Field, pch.ProposedValue, pch.ChallengeID, ft.Roots)
	return ft
}

func isPeerRefFrameValid(ot ObservationTrace, pch spec.Challenge, field spec.EstimateField) bool {
	frame := fari.CoordinateFrame(ot.CoordinateFrame)
	if !frame.Valid() || frame == fari.FrameUnknown {
		return false
	}
	if pch.SourceCheck == spec.SwitchThreeSixty && pch.ReasonCode == spec.ReasonMirroredFrame {
		switch field {
		case spec.FieldHorizontal:
			if !frame.IsMirroredHorizontal() || !ot.FrameConsistentHoriz {
				return false
			}
			if pch.RivalValue != "" {
				return fari.AlignHorizontalToMain(frame, pch.RivalValue) == pch.ProposedValue
			}
			return true
		case spec.FieldVertical:
			if !frame.IsMirroredVertical() || !ot.FrameConsistentVert {
				return false
			}
			if pch.RivalValue != "" {
				return fari.AlignVerticalToMain(frame, pch.RivalValue) == pch.ProposedValue
			}
			return true
		}
	}
	return isObservationFrameOK(ot, field)
}

func isObservationFrameOK(ot ObservationTrace, field spec.EstimateField) bool {
	frame := fari.CoordinateFrame(ot.CoordinateFrame)
	if !fari.IsFrameCompatibleWithMain(frame, field) {
		return false
	}
	switch field {
	case spec.FieldHorizontal:
		return ot.FrameConsistentHoriz
	case spec.FieldVertical:
		return ot.FrameConsistentVert
	default:
		return true
	}
}

func checkFieldAxis(field spec.EstimateField, val, legacyPos string) string {
	var posH, posV string
	if legacyPos != "" {
		h, v, err := fari.SplitPosition(legacyPos)
		if err != nil {
			if field == spec.FieldHorizontal || field == spec.FieldVertical {
				return fmt.Sprintf("invalid legacy position %q: %v", legacyPos, err)
			}
		} else {
			posH, posV = h, v
		}
	}

	switch field {
	case spec.FieldHorizontal:
		if val != "" && val != spec.Unknown {
			if !fari.IsValidHorizontal(val) {
				if _, v, err := fari.SplitPosition(val); err == nil && v != spec.Unknown {
					return fmt.Sprintf("cross-axis vertical token %q in horizontal field", val)
				}
				return fmt.Sprintf("invalid horizontal token %q", val)
			}
			if posH != "" && posH != spec.Unknown && val != posH {
				return fmt.Sprintf("horizontal %q contradicts legacy position %q", val, legacyPos)
			}
		}
	case spec.FieldVertical:
		if val != "" && val != spec.Unknown {
			if !fari.IsValidVertical(val) {
				if h, _, err := fari.SplitPosition(val); err == nil && h != spec.Unknown {
					return fmt.Sprintf("cross-axis horizontal token %q in vertical field", val)
				}
				return fmt.Sprintf("invalid vertical token %q", val)
			}
			if posV != "" && posV != spec.Unknown && val != posV {
				return fmt.Sprintf("vertical %q contradicts legacy position %q", val, legacyPos)
			}
		}
	}
	return ""
}

func checkEstimateSubject(in Input, field spec.EstimateField) string {
	est := in.Estimate
	if est.Subject == "" || est.Subject == spec.Unknown {
		return "estimate subject is unknown"
	}
	if in.TargetSubject != "" && est.Subject != in.TargetSubject {
		return fmt.Sprintf("estimate subject %q != target subject %q", est.Subject, in.TargetSubject)
	}
	if field == spec.FieldObject && spec.IsValidObject(est.Subject) &&
		est.Object != "" && est.Object != spec.Unknown && est.Object != est.Subject {
		return fmt.Sprintf("estimate object %q contradicts subject %q", est.Object, est.Subject)
	}
	return ""
}

func findPeerRepairChallenge(chals []spec.Challenge, field spec.EstimateField) (spec.Challenge, bool) {
	var best spec.Challenge
	found := false
	for _, ch := range chals {
		if ch.TargetField != field {
			continue
		}
		if !found || (best.SourceCheck != spec.SwitchThreeSixty && ch.SourceCheck == spec.SwitchThreeSixty) {
			best = ch
			found = true
		}
	}
	return best, found
}

func extractCyclePath(stack []string, target string) []string {
	idx := slices.Index(stack, target)
	if idx < 0 {
		return []string{target, target}
	}
	cycle := slices.Clone(stack[idx:])
	cycle = append(cycle, target)
	return cycle
}

func appendErr(existing, addition string) string {
	if addition == "" {
		return existing
	}
	if existing == "" {
		return addition
	}
	if strings.Contains(existing, addition) {
		return existing
	}
	return existing + "; " + addition
}
