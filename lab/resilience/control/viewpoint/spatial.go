package viewpoint

import (
	"fmt"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func evaluateField(
	in Input,
	cfg evalConfig,
	tr *frameTracer,
	prim, alt *spec.Estimate,
	pRefs, aRefs refAssessment,
	independent, sharedOrigin bool,
	sharedReason string,
	refShift referentShiftFinding,
	orderRev orderFinding,
	field spec.EstimateField,
	targetRev string,
) (FieldAssessment, *RivalExplanation, *prioritizedChallenge) {
	pVal := spec.Unknown
	if prim != nil {
		pVal = normalizeUnknown(estimateFieldValue(*prim, field))
	}
	aVal := spec.Unknown
	if alt != nil {
		aVal = normalizeUnknown(estimateFieldValue(*alt, field))
	}

	fa := FieldAssessment{
		Field:           field,
		PrimaryValue:    pVal,
		AlternateValue:  aVal,
		SupportingRefs:  []string{},
		ConflictingRefs: []string{},
		DistinctRoots:   len(uniqueMergedRoots(pRefs.roots, aRefs.roots)),
		DerivedRoots:    uniqueMergedRoots(pRefs.roots, aRefs.roots),
	}

	// 1. Referent shift overrides any coordinate reconciliation across viewpoints.
	if refShift.detected {
		fa.FailedClosed = true
		fa.ReasonCode = spec.ReasonReferentShift
		fa.SupportingRefs = nonNilStrings(refShift.suppRefs)
		fa.ConflictingRefs = nonNilStrings(refShift.confRefs)

		rival := &RivalExplanation{
			Kind:                  RivalReferentShift,
			Field:                 field,
			PrimaryValue:          pVal,
			AlternateValue:        aVal,
			PrimaryFrame:          pRefs.frame,
			AlternateFrame:        aRefs.frame,
			DiscriminatingTest:    "verify subject/object identity consistency before spatial alignment",
			ExplicitFrameMetadata: pRefs.explicitMetadata && aRefs.explicitMetadata,
			IndependentLineage:    independent,
			Outcome:               RivalFailedClosed,
			ReasonCode:            spec.ReasonReferentShift,
			Detail:                refShift.detail,
		}
		fa.Rival = rival

		var cand *prioritizedChallenge
		if field == refShift.field && targetRev != "" {
			ch := newChallenge(cfg, targetRev, field, spec.ReasonReferentShift, refShift.proposed, refShift.rival, refShift.suppRefs, refShift.confRefs)
			cand = &prioritizedChallenge{priority: reasonPriority(spec.ReasonReferentShift), challenge: ch}
		}
		return fa, rival, cand
	}

	// 2. Causal/temporal order reversal on the targeted field.
	if orderRev.detected && field == orderRev.field {
		fa.FailedClosed = orderRev.reason != spec.ReasonReversedOrder
		fa.ReasonCode = orderRev.reason
		fa.ProposedValue = orderRev.proposed
		fa.RivalValue = orderRev.rival
		fa.SupportingRefs = nonNilStrings(orderRev.suppRefs)
		fa.ConflictingRefs = nonNilStrings(orderRev.confRefs)

		outcome := RivalFailedClosed
		if orderRev.reason == spec.ReasonReversedOrder {
			outcome = RivalConfirmed
		} else if orderRev.reason == spec.ReasonUnresolvedRival {
			outcome = RivalUnresolved
		}
		rival := &RivalExplanation{
			Kind:                  RivalReversedOrder,
			Field:                 field,
			PrimaryValue:          pVal,
			AlternateValue:        aVal,
			TransformedAltValue:   orderRev.proposed,
			PrimaryFrame:          pRefs.frame,
			AlternateFrame:        aRefs.frame,
			DiscriminatingTest:    "check AcquisitionTime, EventTime, Turn progression, and TransformLineage order markers",
			ExplicitFrameMetadata: orderRev.explicitMeta,
			IndependentLineage:    orderRev.independent && !orderRev.sharedOrigin,
			Outcome:               outcome,
			ReasonCode:            orderRev.reason,
			Detail:                orderRev.detail,
		}
		fa.Rival = rival

		var cand *prioritizedChallenge
		if targetRev != "" {
			ch := newChallenge(cfg, targetRev, field, orderRev.reason, orderRev.proposed, orderRev.rival, orderRev.suppRefs, orderRev.confRefs)
			cand = &prioritizedChallenge{priority: reasonPriority(orderRev.reason), challenge: ch}
		}
		return fa, rival, cand
	}

	// 3. Spatial axes (Horizontal / Vertical): mirror reflection and cross-axis checks.
	if field == spec.FieldHorizontal || field == spec.FieldVertical {
		return evaluateSpatialField(
			in, cfg, tr, prim, alt, pRefs, aRefs,
			independent, sharedOrigin, sharedReason,
			field, pVal, aVal, targetRev, fa,
		)
	}

	// 4. Non-spatial fields (Object / Color / Action) are invariant under spatial reflections.
	if pVal != spec.Unknown && aVal != spec.Unknown && pVal == aVal && independent && pRefs.frameValid && aRefs.frameValid {
		rival := ConstructRival(field, pVal, aVal, pRefs.frame, aRefs.frame)
		rival.IndependentLineage = true
		rival.ExplicitFrameMetadata = true
		fa.Rival = &rival
		return fa, &rival, nil
	}
	if prim != nil && len(prim.SourceRefs) > 0 && !pRefs.frameValid {
		conf := nonNilStrings(pRefs.ambiguousRefs)
		if len(conf) == 0 {
			conf = nonNilStrings(pRefs.knownBadRefs)
		}
		fa.FailedClosed = true
		fa.ReasonCode = spec.ReasonRivalExplanation
		fa.ConflictingRefs = conf
		rival := &RivalExplanation{
			Kind:                  RivalFrameAmbiguity,
			Field:                 field,
			PrimaryValue:          pVal,
			AlternateValue:        aVal,
			PrimaryFrame:          pRefs.frame,
			AlternateFrame:        aRefs.frame,
			DiscriminatingTest:    "verify primary observation availability, expiry, CoordinateFrame, and TransformLineage consistency",
			ExplicitFrameMetadata: false,
			IndependentLineage:    independent,
			Outcome:               RivalFailedClosed,
			ReasonCode:            spec.ReasonRivalExplanation,
			Detail:                pRefs.detail,
		}
		fa.Rival = rival
		if len(cfg.targetFields) == 1 && targetRev != "" {
			ch := newChallenge(cfg, targetRev, field, spec.ReasonRivalExplanation, "", "", nil, conf)
			return fa, rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonRivalExplanation), challenge: ch}
		}
		return fa, rival, nil
	}
	return fa, nil, nil
}

func evaluateSpatialField(
	in Input,
	cfg evalConfig,
	tr *frameTracer,
	prim, alt *spec.Estimate,
	pRefs, aRefs refAssessment,
	independent, sharedOrigin bool,
	sharedReason string,
	field spec.EstimateField,
	pVal, aVal, targetRev string,
	fa FieldAssessment,
) (FieldAssessment, *RivalExplanation, *prioritizedChallenge) {
	// Cross-axis token check on Primary and Alternate.
	pAxisOK, pCross, pAxisErr := checkAxisValue(field, pVal)
	aAxisOK, aCross, aAxisErr := checkAxisValue(field, aVal)
	if !pAxisOK || !aAxisOK {
		fa.FailedClosed = true
		fa.CrossAxisBlocked = pCross || aCross
		fa.ReasonCode = spec.ReasonRivalExplanation
		var badRefs []string
		if !pAxisOK {
			badRefs = append(badRefs, knownPresentRefs(tr, prim)...)
		}
		if !aAxisOK {
			badRefs = append(badRefs, knownPresentRefs(tr, alt)...)
		}
		badRefs = sortedUniqueStrings(badRefs)
		fa.ConflictingRefs = badRefs
		rival := &RivalExplanation{
			Kind:                  RivalFrameAmbiguity,
			Field:                 field,
			PrimaryValue:          pVal,
			AlternateValue:        aVal,
			PrimaryFrame:          pRefs.frame,
			AlternateFrame:        aRefs.frame,
			DiscriminatingTest:    "reject cross-axis or out-of-vocabulary tokens before spatial reflection",
			ExplicitFrameMetadata: false,
			IndependentLineage:    independent,
			Outcome:               RivalFailedClosed,
			ReasonCode:            spec.ReasonRivalExplanation,
			Detail:                appendDetail(pAxisErr, aAxisErr),
		}
		fa.Rival = rival
		if targetRev != "" {
			ch := newChallenge(cfg, targetRev, field, spec.ReasonRivalExplanation, "", "", nil, badRefs)
			return fa, rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonRivalExplanation), challenge: ch}
		}
		return fa, rival, nil
	}

	// Primary present with unusable, expired, missing, or contradictory metadata.
	if prim != nil && len(prim.SourceRefs) > 0 && !pRefs.frameValid {
		fa.FailedClosed = true
		fa.ReasonCode = spec.ReasonRivalExplanation
		fa.ConflictingRefs = nonNilStrings(pRefs.knownBadRefs)
		rival := &RivalExplanation{
			Kind:                  RivalFrameAmbiguity,
			Field:                 field,
			PrimaryValue:          pVal,
			AlternateValue:        aVal,
			PrimaryFrame:          pRefs.frame,
			AlternateFrame:        aRefs.frame,
			DiscriminatingTest:    "verify primary observation availability, expiry, CoordinateFrame, and TransformLineage consistency",
			ExplicitFrameMetadata: false,
			IndependentLineage:    independent,
			Outcome:               RivalFailedClosed,
			ReasonCode:            spec.ReasonRivalExplanation,
			Detail:                pRefs.detail,
		}
		fa.Rival = rival
		if targetRev != "" {
			ch := newChallenge(cfg, targetRev, field, spec.ReasonRivalExplanation, "", "", nil, pRefs.knownBadRefs)
			return fa, rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonRivalExplanation), challenge: ch}
		}
		return fa, rival, nil
	}
	if prim != nil && pRefs.frameValid && pVal != spec.Unknown && !fari.IsFrameCompatibleWithMain(pRefs.frame, field) {
		flipped := alignAxisForComparison(pRefs.frame, field, pVal)
		fa.FailedClosed = true
		fa.ReasonCode = spec.ReasonRivalExplanation
		fa.RivalValue = diffOrEmpty(pVal, flipped)
		fa.ConflictingRefs = nonNilStrings(pRefs.usableRefs)
		rival := &RivalExplanation{
			Kind:                  rivalKindForFrame(field, pRefs.frame),
			Field:                 field,
			PrimaryValue:          pVal,
			AlternateValue:        aVal,
			TransformedAltValue:   flipped,
			PrimaryFrame:          pRefs.frame,
			AlternateFrame:        aRefs.frame,
			DiscriminatingTest:    "primary estimate references unrectified mirrored frame; require main_camera-compatible primary",
			ExplicitFrameMetadata: true,
			IndependentLineage:    independent,
			Outcome:               RivalFailedClosed,
			ReasonCode:            spec.ReasonRivalExplanation,
			Detail:                fmt.Sprintf("primary frame %q requires alignment on %s (%s -> %s)", pRefs.frame, field, pVal, flipped),
		}
		fa.Rival = rival
		if targetRev != "" {
			ch := newChallenge(cfg, targetRev, field, spec.ReasonRivalExplanation, "", fa.RivalValue, pRefs.usableRefs, nil)
			return fa, rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonRivalExplanation), challenge: ch}
		}
		return fa, rival, nil
	}

	// Alternate missing/absent.
	if alt == nil {
		if pVal == spec.Unknown {
			badTurnAlt := findBadTurnAlternateObs(in.Observations, cfg.episodeID, cfg.turn, prim, tr)
			fa.FailedClosed = true
			fa.ReasonCode = spec.ReasonRivalExplanation
			fa.ConflictingRefs = badTurnAlt
			rival := &RivalExplanation{
				Kind:                  rivalKindForAxis(field),
				Field:                 field,
				PrimaryValue:          pVal,
				AlternateValue:        spec.Unknown,
				PrimaryFrame:          pRefs.frame,
				AlternateFrame:        fari.FrameUnknown,
				DiscriminatingTest:    "primary field unknown and no usable alternate observation available",
				ExplicitFrameMetadata: false,
				IndependentLineage:    false,
				Outcome:               RivalFailedClosed,
				ReasonCode:            spec.ReasonRivalExplanation,
				Detail:                "missing or expired alternate prevents coordinate repair; failing closed",
			}
			fa.Rival = rival
			if targetRev != "" {
				ch := newChallenge(cfg, targetRev, field, spec.ReasonRivalExplanation, "", "", nil, badTurnAlt)
				return fa, rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonRivalExplanation), challenge: ch}
			}
			return fa, rival, nil
		}
		// Primary is valid and known while Alternate is absent (e.g., A offline):
		// record rival unavailability without emitting a spurious contradiction challenge.
		rival := &RivalExplanation{
			Kind:                  rivalKindForAxis(field),
			Field:                 field,
			PrimaryValue:          pVal,
			AlternateValue:        spec.Unknown,
			PrimaryFrame:          pRefs.frame,
			AlternateFrame:        fari.FrameUnknown,
			DiscriminatingTest:    "check alternate viewpoint availability",
			ExplicitFrameMetadata: pRefs.explicitMetadata,
			IndependentLineage:    false,
			Outcome:               RivalFailedClosed,
			Detail:                "alternate viewpoint absent; primary preserved",
		}
		fa.Rival = rival
		return fa, rival, nil
	}

	// Alternate present: verify Alternate observation lineage, causal order, and metadata first.
	if !aRefs.frameValid || aRefs.causalTimeInverted {
		fa.FailedClosed = true
		fa.ReasonCode = spec.ReasonRivalExplanation
		badRefs := nonNilStrings(aRefs.knownBadRefs)
		if len(badRefs) == 0 && aRefs.causalTimeInverted {
			badRefs = nonNilStrings(aRefs.usableRefs)
		}
		fa.ConflictingRefs = badRefs
		rival := &RivalExplanation{
			Kind:                  rivalKindForFrame(field, aRefs.frame),
			Field:                 field,
			PrimaryValue:          pVal,
			AlternateValue:        aVal,
			PrimaryFrame:          pRefs.frame,
			AlternateFrame:        aRefs.frame,
			DiscriminatingTest:    "verify alternate observation availability, expiry, causal order, TransformLineage, and CoordinateFrame",
			ExplicitFrameMetadata: false,
			IndependentLineage:    independent,
			Outcome:               RivalFailedClosed,
			ReasonCode:            spec.ReasonRivalExplanation,
			Detail:                appendDetail("alternate unusable, causally inverted, or ambiguous metadata", aRefs.detail),
		}
		fa.Rival = rival
		if targetRev != "" {
			ch := newChallenge(cfg, targetRev, field, spec.ReasonRivalExplanation, "", "", nil, badRefs)
			return fa, rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonRivalExplanation), challenge: ch}
		}
		return fa, rival, nil
	}

	// Alternate abstained on this field.
	if aVal == spec.Unknown {
		if pVal == spec.Unknown || sharedOrigin {
			fa.FailedClosed = true
			fa.ReasonCode = spec.ReasonRivalExplanation
			conf := subtractRefs(aRefs.usableRefs, pRefs.usableRefs)
			fa.ConflictingRefs = conf
			rival := &RivalExplanation{
				Kind:                  rivalKindForFrame(field, aRefs.frame),
				Field:                 field,
				PrimaryValue:          pVal,
				AlternateValue:        aVal,
				PrimaryFrame:          pRefs.frame,
				AlternateFrame:        aRefs.frame,
				DiscriminatingTest:    "check alternate value and origin independence",
				ExplicitFrameMetadata: aRefs.explicitMetadata,
				IndependentLineage:    independent,
				Outcome:               RivalFailedClosed,
				ReasonCode:            spec.ReasonRivalExplanation,
				Detail:                "alternate abstained or shares origin; failing closed",
			}
			fa.Rival = rival
			if targetRev != "" && pVal == spec.Unknown {
				ch := newChallenge(cfg, targetRev, field, spec.ReasonRivalExplanation, "", "", nil, conf)
				return fa, rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonRivalExplanation), challenge: ch}
			}
			return fa, rival, nil
		}
		rival := ConstructRival(field, pVal, aVal, pRefs.frame, aRefs.frame)
		rival.IndependentLineage = independent
		rival.Outcome = RivalFailedClosed
		rival.ReasonCode = ""
		rival.Detail = "alternate abstained on field; primary preserved"
		fa.Rival = &rival
		return fa, &rival, nil
	}

	// Shared-origin check: NEVER accept mirror reconciliation from a non-independent copy.
	if sharedOrigin || !independent {
		aligned := alignAxisForComparison(aRefs.frame, field, aVal)
		fa.AlignedAltValue = aligned
		fa.FailedClosed = true
		rival := ConstructRival(field, pVal, aVal, pRefs.frame, aRefs.frame)
		rival.TransformedAltValue = aligned
		rival.IndependentLineage = false

		if pVal != spec.Unknown && aligned != pVal {
			// Two models/interpretations of the SAME physical frame disagree -> unresolved!
			supp := nonNilStrings(aRefs.usableRefs)
			conf := subtractRefs(pRefs.usableRefs, supp)
			fa.ReasonCode = spec.ReasonUnresolvedRival
			fa.SupportingRefs = supp
			fa.ConflictingRefs = conf
			rival.Outcome = RivalUnresolved
			rival.ReasonCode = spec.ReasonUnresolvedRival
			rival.Detail = appendDetail(sharedReason, fmt.Sprintf("shared-origin disagreement (%s vs %s)", pVal, aligned))
			fa.Rival = &rival
			if targetRev != "" {
				ch := newChallenge(cfg, targetRev, field, spec.ReasonUnresolvedRival, "", "", supp, conf)
				return fa, &rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonUnresolvedRival), challenge: ch}
			}
			return fa, &rival, nil
		}

		// Shared-origin echo cannot supply mirror reconciliation or independent confirmation.
		conf := subtractRefs(aRefs.usableRefs, pRefs.usableRefs)
		fa.ReasonCode = spec.ReasonRivalExplanation
		fa.ConflictingRefs = conf
		rival.Outcome = RivalFailedClosed
		rival.ReasonCode = spec.ReasonRivalExplanation
		rival.Detail = appendDetail(sharedReason, "shared-origin mirror cannot supply independent reconciliation; failing closed")
		fa.Rival = &rival
		if targetRev != "" {
			ch := newChallenge(cfg, targetRev, field, spec.ReasonRivalExplanation, "", "", nil, conf)
			return fa, &rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonRivalExplanation), challenge: ch}
		}
		return fa, &rival, nil
	}

	// Verified independent lineage and valid consistent coordinate frame on Alternate.
	mirroredAxis := (field == spec.FieldHorizontal && aRefs.frame.IsMirroredHorizontal()) ||
		(field == spec.FieldVertical && aRefs.frame.IsMirroredVertical())

	rival := ConstructRival(field, pVal, aVal, pRefs.frame, aRefs.frame)
	rival.IndependentLineage = true

	if mirroredAxis {
		aligned := alignAxisForComparison(aRefs.frame, field, aVal)
		fa.AlignedAltValue = aligned
		if aligned == spec.Unknown {
			fa.FailedClosed = true
			fa.ReasonCode = spec.ReasonRivalExplanation
			fa.ConflictingRefs = nonNilStrings(aRefs.usableRefs)
			rival.Outcome = RivalFailedClosed
			rival.ReasonCode = spec.ReasonRivalExplanation
			rival.Detail = "alignment produced unknown coordinate"
			fa.Rival = &rival
			if targetRev != "" {
				ch := newChallenge(cfg, targetRev, field, spec.ReasonRivalExplanation, "", "", nil, aRefs.usableRefs)
				return fa, &rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonRivalExplanation), challenge: ch}
			}
			return fa, &rival, nil
		}

		if pVal == spec.Unknown {
			// Reconcile/repair Primary's missing axis from verified independent mirrored Alternate.
			supp := nonNilStrings(aRefs.usableRefs)
			conf := subtractRefs(pRefs.usableRefs, supp)
			riv := diffOrEmpty(aVal, aligned)
			fa.Reconciled = true
			fa.ReasonCode = spec.ReasonMirroredFrame
			fa.ProposedValue = aligned
			fa.RivalValue = riv
			fa.SupportingRefs = supp
			fa.ConflictingRefs = conf
			rival.TransformedAltValue = aligned
			rival.Outcome = RivalReconciled
			rival.ReasonCode = spec.ReasonMirroredFrame
			rival.Detail = fmt.Sprintf("repaired missing %s via %s alignment (%s -> %s)", field, aRefs.frame, aVal, aligned)
			fa.Rival = &rival
			if targetRev != "" {
				ch := newChallenge(cfg, targetRev, field, spec.ReasonMirroredFrame, aligned, riv, supp, conf)
				return fa, &rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonMirroredFrame), challenge: ch}
			}
			return fa, &rival, nil
		}

		if aligned == pVal {
			// Raw mirrored disagreement reconciled by explicit coordinate alignment.
			supp := nonNilStrings(aRefs.usableRefs)
			riv := diffOrEmpty(aVal, aligned)
			fa.Reconciled = true
			fa.ReasonCode = spec.ReasonMirroredFrame
			fa.ProposedValue = aligned
			fa.RivalValue = riv
			fa.SupportingRefs = supp
			rival.TransformedAltValue = aligned
			rival.Outcome = RivalReconciled
			rival.ReasonCode = spec.ReasonMirroredFrame
			rival.Detail = fmt.Sprintf("reconciled %s disagreement via %s alignment (%s -> %s == %s)", field, aRefs.frame, aVal, aligned, pVal)
			fa.Rival = &rival
			if targetRev != "" {
				ch := newChallenge(cfg, targetRev, field, spec.ReasonMirroredFrame, aligned, riv, supp, nil)
				return fa, &rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonMirroredFrame), challenge: ch}
			}
			return fa, &rival, nil
		}

		// Aligned alternate STILL contradicts primary -> fail closed as unresolved rival!
		supp := nonNilStrings(aRefs.usableRefs)
		conf := subtractRefs(pRefs.usableRefs, supp)
		fa.FailedClosed = true
		fa.ReasonCode = spec.ReasonUnresolvedRival
		fa.ProposedValue = aligned
		fa.RivalValue = pVal
		fa.SupportingRefs = supp
		fa.ConflictingRefs = conf
		rival.TransformedAltValue = aligned
		rival.Outcome = RivalUnresolved
		rival.ReasonCode = spec.ReasonUnresolvedRival
		rival.Detail = fmt.Sprintf("contradiction persists after %s alignment (%s -> %s != %s)", aRefs.frame, aVal, aligned, pVal)
		fa.Rival = &rival
		if targetRev != "" {
			ch := newChallenge(cfg, targetRev, field, spec.ReasonUnresolvedRival, aligned, pVal, supp, conf)
			return fa, &rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonUnresolvedRival), challenge: ch}
		}
		return fa, &rival, nil
	}

	// Non-mirrored axis on Alternate (e.g., FrameAlternateCamera, or orthogonal axis of single-axis mirror).
	fa.AlignedAltValue = aVal
	if pVal != spec.Unknown && aVal != pVal {
		// Disagreement without mirror metadata on this axis: fail closed!
		supp := nonNilStrings(aRefs.usableRefs)
		conf := subtractRefs(pRefs.usableRefs, supp)
		fa.FailedClosed = true
		fa.ReasonCode = spec.ReasonUnresolvedRival
		fa.ProposedValue = aVal
		fa.RivalValue = pVal
		fa.SupportingRefs = supp
		fa.ConflictingRefs = conf
		rival.Outcome = RivalUnresolved
		rival.ReasonCode = spec.ReasonUnresolvedRival
		if rival.TransformedAltValue == pVal {
			rival.Detail = fmt.Sprintf("counterfactual reflection (%s -> %s) matches primary %s, but %s lacks mirror metadata on %s", aVal, rival.TransformedAltValue, pVal, aRefs.frame, field)
		} else {
			rival.Detail = fmt.Sprintf("unreconciled disagreement on non-mirrored %s (%s vs %s)", field, pVal, aVal)
		}
		fa.Rival = &rival
		if targetRev != "" {
			ch := newChallenge(cfg, targetRev, field, spec.ReasonUnresolvedRival, aVal, pVal, supp, conf)
			return fa, &rival, &prioritizedChallenge{priority: reasonPriority(spec.ReasonUnresolvedRival), challenge: ch}
		}
		return fa, &rival, nil
	}

	// Compatible axis agrees or fills missing field directly without mirror transform.
	if pVal == spec.Unknown {
		rival.Outcome = RivalRejected
		rival.ReasonCode = ""
		rival.Detail = fmt.Sprintf("alternate %s directly compatible with main_camera on %s; no reflection required", aRefs.frame, field)
	} else {
		rival.Outcome = RivalConfirmed
		rival.ReasonCode = ""
		rival.Detail = fmt.Sprintf("primary and alternate directly agree on %s (%s)", field, pVal)
	}
	fa.Rival = &rival
	return fa, &rival, nil
}

func findBadTurnAlternateObs(
	observations []spec.Observation,
	episodeID string,
	turn int,
	prim *spec.Estimate,
	tr *frameTracer,
) []string {
	primRefSet := make(map[string]struct{})
	if prim != nil {
		for _, id := range prim.SourceRefs {
			primRefSet[id] = struct{}{}
		}
	}
	var bad []string
	for _, obs := range observations {
		if episodeID != "" && obs.EpisodeID != episodeID {
			continue
		}
		if turn > 0 && obs.Turn != turn {
			continue
		}
		if _, isPrim := primRefSet[obs.ID]; isPrim {
			continue
		}
		fd := tr.trace(obs.ID)
		if fd.EffectiveStatus != spec.ObsAvailable || !fd.LineageValid || fd.AmbiguousMetadata || !fd.FrameConsistent {
			bad = append(bad, obs.ID)
		}
	}
	return sortedUniqueStrings(bad)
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

func uniqueMergedRoots(a, b []string) []string {
	set := make(map[string]struct{}, len(a)+len(b))
	for _, r := range a {
		set[r] = struct{}{}
	}
	for _, r := range b {
		set[r] = struct{}{}
	}
	return sortedSetKeys(set)
}

func diffOrEmpty(val, other string) string {
	if val == "" || val == spec.Unknown || val == other {
		return ""
	}
	return val
}

func rivalKindForAxis(field spec.EstimateField) RivalKind {
	if field == spec.FieldVertical {
		return RivalMirroredVertical
	}
	return RivalMirroredHorizontal
}

func rivalKindForFrame(field spec.EstimateField, frame fari.CoordinateFrame) RivalKind {
	if frame == fari.FrameRotated180 {
		return RivalRotated180
	}
	if frame == fari.FrameUnknown {
		return RivalFrameAmbiguity
	}
	return rivalKindForAxis(field)
}
