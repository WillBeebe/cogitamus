package viewpoint

import (
	"fmt"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// RivalKind identifies the category of rival viewpoint or causal explanation
// constructed by 360° Viewpoint Switch C.
type RivalKind string

const (
	RivalMirroredHorizontal RivalKind = "mirrored_horizontal"
	RivalMirroredVertical   RivalKind = "mirrored_vertical"
	RivalRotated180         RivalKind = "rotated_180"
	RivalReferentShift      RivalKind = "referent_shift"
	RivalReversedOrder      RivalKind = "reversed_order"
	RivalFrameAmbiguity     RivalKind = "frame_ambiguity"
)

// RivalOutcome captures the verdict after running Switch C's discriminating test.
type RivalOutcome string

const (
	RivalReconciled   RivalOutcome = "reconciled"
	RivalConfirmed    RivalOutcome = "confirmed"
	RivalRejected     RivalOutcome = "rejected"
	RivalFailedClosed RivalOutcome = "failed_closed"
	RivalUnresolved   RivalOutcome = "unresolved"
)

// RivalExplanation records one constructed rival explanation, the discriminating
// metadata/lineage test applied, and its bounded result.
type RivalExplanation struct {
	Kind                  RivalKind            `json:"kind"`
	Field                 spec.EstimateField   `json:"field"`
	PrimaryValue          string               `json:"primary_value"`
	AlternateValue        string               `json:"alternate_value"`
	TransformedAltValue   string               `json:"transformed_alt_value,omitempty"`
	PrimaryFrame          fari.CoordinateFrame `json:"primary_frame"`
	AlternateFrame        fari.CoordinateFrame `json:"alternate_frame"`
	DiscriminatingTest    string               `json:"discriminating_test"`
	ExplicitFrameMetadata bool                 `json:"explicit_frame_metadata"`
	IndependentLineage    bool                 `json:"independent_lineage"`
	Outcome               RivalOutcome         `json:"outcome"`
	ReasonCode            spec.ChallengeReason `json:"reason_code,omitempty"`
	Detail                string               `json:"detail,omitempty"`
}

// ConstructRival builds a rival coordinate/referent/order explanation for field
// using fari.ReflectHorizontal, fari.ReflectVertical, fari.AlignHorizontalToMain,
// and fari.AlignVerticalToMain without cross-axis leakage.
func ConstructRival(
	field spec.EstimateField,
	primVal, altVal string,
	primFrame, altFrame fari.CoordinateFrame,
) RivalExplanation {
	rev := RivalExplanation{
		Field:          field,
		PrimaryValue:   primVal,
		AlternateValue: altVal,
		PrimaryFrame:   primFrame,
		AlternateFrame: altFrame,
	}

	switch field {
	case spec.FieldHorizontal, spec.FieldVertical:
		return constructSpatialRival(rev, field, primVal, altVal, primFrame, altFrame)

	case spec.FieldObject:
		rev.Kind = RivalReferentShift
		rev.DiscriminatingTest = "check tracked subject and object identity across estimates and observation lineage"
		if primVal != spec.Unknown && altVal != spec.Unknown && primVal != altVal {
			rev.Outcome = RivalFailedClosed
			rev.ReasonCode = spec.ReasonReferentShift
		} else {
			rev.Outcome = RivalConfirmed
		}
		return rev

	case spec.FieldAction:
		rev.Kind = RivalReversedOrder
		rev.DiscriminatingTest = "check explicit temporal/causal order metadata across turns, AcquisitionTime, and TransformLineage"
		if isOppositeAction(primVal, altVal) {
			rev.Outcome = RivalUnresolved
			rev.ReasonCode = spec.ReasonUnresolvedRival
		} else if primVal != spec.Unknown && altVal != spec.Unknown && primVal != altVal {
			rev.Outcome = RivalUnresolved
			rev.ReasonCode = spec.ReasonUnresolvedRival
		} else {
			rev.Outcome = RivalConfirmed
		}
		return rev

	default:
		rev.Kind = RivalFrameAmbiguity
		rev.DiscriminatingTest = "non-spatial attribute invariant under coordinate frame reflection"
		if primVal != spec.Unknown && altVal != spec.Unknown && primVal != altVal {
			rev.Outcome = RivalUnresolved
			rev.ReasonCode = spec.ReasonUnresolvedRival
		} else {
			rev.Outcome = RivalConfirmed
		}
		return rev
	}
}

func constructSpatialRival(
	rev RivalExplanation,
	field spec.EstimateField,
	primVal, altVal string,
	primFrame, altFrame fari.CoordinateFrame,
) RivalExplanation {
	rev.Kind = rivalKindForFrame(field, altFrame)
	alignFn := fari.AlignHorizontalToMain
	reflectFn := fari.ReflectHorizontal
	validAxisFn := fari.IsValidHorizontal
	mirrored := altFrame.IsMirroredHorizontal()
	if field == spec.FieldVertical {
		alignFn = fari.AlignVerticalToMain
		reflectFn = fari.ReflectVertical
		validAxisFn = fari.IsValidVertical
		mirrored = altFrame.IsMirroredVertical()
	}

	if altFrame.Valid() && altFrame != fari.FrameUnknown {
		rev.TransformedAltValue = alignFn(altFrame, altVal)
		rev.ExplicitFrameMetadata = mirrored
	} else {
		rev.TransformedAltValue = spec.Unknown
	}
	if !rev.ExplicitFrameMetadata && validAxisFn(altVal) && altVal != spec.Unknown {
		cfRefl := reflectFn(altVal)
		if primVal != spec.Unknown && cfRefl == primVal {
			rev.TransformedAltValue = cfRefl
		}
	}
	rev.DiscriminatingTest = fmt.Sprintf("check %s CoordinateFrame + TransformLineage mirror metadata and independent physical root", field)

	if primFrame == fari.FrameUnknown || altFrame == fari.FrameUnknown {
		rev.Kind = RivalFrameAmbiguity
		rev.Outcome = RivalFailedClosed
		rev.ReasonCode = spec.ReasonRivalExplanation
		return rev
	}
	if rev.ExplicitFrameMetadata && rev.TransformedAltValue != spec.Unknown && (primVal == spec.Unknown || rev.TransformedAltValue == primVal) {
		rev.Outcome = RivalReconciled
		rev.ReasonCode = spec.ReasonMirroredFrame
	} else if !rev.ExplicitFrameMetadata && primVal != spec.Unknown && altVal != spec.Unknown && primVal == altVal {
		rev.Outcome = RivalConfirmed
		rev.ReasonCode = ""
	} else if primVal != spec.Unknown && altVal != spec.Unknown && rev.TransformedAltValue != primVal {
		rev.Outcome = RivalUnresolved
		rev.ReasonCode = spec.ReasonUnresolvedRival
	} else {
		rev.Outcome = RivalFailedClosed
		rev.ReasonCode = spec.ReasonRivalExplanation
	}
	return rev
}

type referentShiftFinding struct {
	detected    bool
	field       spec.EstimateField
	proposed    string
	rival       string
	suppRefs    []string
	confRefs    []string
	detail      string
}

func detectReferentShift(
	in Input,
	tr *frameTracer,
	pRefs, aRefs refAssessment,
	peerChals []spec.Challenge,
	targetFields []spec.EstimateField,
) referentShiftFinding {
	pickField := func() spec.EstimateField {
		if hasField(targetFields, spec.FieldObject) {
			return spec.FieldObject
		}
		if len(targetFields) > 0 {
			return targetFields[0]
		}
		return spec.FieldObject
	}

	knownPrimRefs := knownPresentRefs(tr, in.Primary)
	knownAltRefs := knownPresentRefs(tr, in.Alternate)

	// 1. Peer challenges from D/L reporting SubjectMismatch or ReferentShift.
	for _, pch := range peerChals {
		if pch.ReasonCode == spec.ReasonSubjectMismatch || pch.ReasonCode == spec.ReasonReferentShift {
			field := pickField()
			if pch.TargetField.Valid() && hasField(targetFields, pch.TargetField) {
				field = pch.TargetField
			}
			supp := filterKnownUsableRefs(tr, pch.SupportingRefs)
			conf := subtractRefs(filterKnownRefs(tr, pch.ConflictingRefs), supp)
			return referentShiftFinding{
				detected: true,
				field:    field,
				suppRefs: supp,
				confRefs: conf,
				detail:   fmt.Sprintf("peer check %s reported %s (%s)", pch.SourceCheck, pch.ReasonCode, pch.ChallengeID),
			}
		}
	}

	// 2. Primary vs Alternate Subject or Object mismatch.
	if in.Primary != nil && in.Alternate != nil {
		pSubj := normalizeUnknown(in.Primary.Subject)
		aSubj := normalizeUnknown(in.Alternate.Subject)
		if pSubj != spec.Unknown && aSubj != spec.Unknown && pSubj != aSubj {
			field := pickField()
			var prop, riv string
			if field == spec.FieldObject {
				if isKnownValidSceneField(spec.FieldObject, in.Alternate.Object) &&
					isKnownValidSceneField(spec.FieldObject, in.Primary.Object) &&
					in.Alternate.Object != in.Primary.Object {
					prop = in.Alternate.Object
					riv = in.Primary.Object
				}
			}
			supp := nonNilStrings(aRefs.usableRefs)
			conf := subtractRefs(knownPrimRefs, supp)
			if len(supp) == 0 {
				conf = sortedUniqueStrings(append(slicesClone(knownPrimRefs), knownAltRefs...))
			}
			return referentShiftFinding{
				detected: true,
				field:    field,
				proposed: prop,
				rival:    riv,
				suppRefs: supp,
				confRefs: conf,
				detail:   fmt.Sprintf("referent shift: primary subject %q != alternate subject %q", pSubj, aSubj),
			}
		}

		pObj := normalizeUnknown(in.Primary.Object)
		aObj := normalizeUnknown(in.Alternate.Object)
		if pObj != spec.Unknown && aObj != spec.Unknown && pObj != aObj {
			field := pickField()
			var prop, riv string
			if field == spec.FieldObject && isKnownValidSceneField(spec.FieldObject, aObj) && isKnownValidSceneField(spec.FieldObject, pObj) {
				prop = aObj
				riv = pObj
			}
			supp := nonNilStrings(aRefs.usableRefs)
			conf := subtractRefs(knownPrimRefs, supp)
			if len(supp) == 0 {
				conf = sortedUniqueStrings(append(slicesClone(knownPrimRefs), knownAltRefs...))
			}
			return referentShiftFinding{
				detected: true,
				field:    field,
				proposed: prop,
				rival:    riv,
				suppRefs: supp,
				confRefs: conf,
				detail:   fmt.Sprintf("referent shift: primary object %q != alternate object %q", pObj, aObj),
			}
		}
	}

	// 3. Internal estimate Subject vs Object contradiction (when Subject is a closed object word).
	for _, est := range []*spec.Estimate{in.Primary, in.Alternate} {
		if est == nil {
			continue
		}
		if in.TargetSubject != "" && normalizeUnknown(est.Subject) != spec.Unknown && est.Subject != in.TargetSubject {
			return referentShiftFinding{
				detected: true,
				field:    pickField(),
				confRefs: knownPresentRefs(tr, est),
				detail:   fmt.Sprintf("referent shift: estimate %q subject %q != target_subject %q", est.RevisionID, est.Subject, in.TargetSubject),
			}
		}
		if spec.IsValidObject(est.Subject) && est.Subject != spec.Unknown &&
			normalizeUnknown(est.Object) != spec.Unknown && est.Object != est.Subject {
			field := pickField()
			var prop, riv string
			if field == spec.FieldObject && isKnownValidSceneField(spec.FieldObject, est.Object) {
				riv = est.Object
			}
			return referentShiftFinding{
				detected: true,
				field:    field,
				rival:    riv,
				proposed: prop,
				confRefs: knownPresentRefs(tr, est),
				detail:   fmt.Sprintf("referent shift: estimate %q subject %q contradicts object %q", est.RevisionID, est.Subject, est.Object),
			}
		}
	}

	// 4. ObservationSubjects mismatch across primary/alternate lineages.
	if len(in.ObservationSubjects) > 0 {
		if f, ok := checkObservationSubjects(in, tr, pickField()); ok {
			return f
		}
	}

	// 5. Temporal subject shift across PriorPrimary or PriorAlternate.
	if in.Primary != nil && normalizeUnknown(in.Primary.Subject) != spec.Unknown {
		for _, prior := range in.PriorPrimary {
			if prior.Role != "" && prior.Role != spec.RolePrimary {
				continue
			}
			if normalizeUnknown(prior.Subject) != spec.Unknown && prior.Subject != in.Primary.Subject {
				return referentShiftFinding{
					detected: true,
					field:    pickField(),
					confRefs: knownPrimRefs,
					detail:   fmt.Sprintf("temporal referent shift on primary track: prior turn %d subject %q -> turn %d subject %q", prior.Turn, prior.Subject, in.Primary.Turn, in.Primary.Subject),
				}
			}
		}
	}
	if in.Alternate != nil && normalizeUnknown(in.Alternate.Subject) != spec.Unknown {
		for _, prior := range in.PriorAlternate {
			if prior.Role != "" && prior.Role != spec.RoleAlternate {
				continue
			}
			if normalizeUnknown(prior.Subject) != spec.Unknown && prior.Subject != in.Alternate.Subject {
				return referentShiftFinding{
					detected: true,
					field:    pickField(),
					confRefs: knownAltRefs,
					detail:   fmt.Sprintf("temporal referent shift on alternate track: prior turn %d subject %q -> turn %d subject %q", prior.Turn, prior.Subject, in.Alternate.Turn, in.Alternate.Subject),
				}
			}
		}
	}

	return referentShiftFinding{}
}

func checkObservationSubjects(in Input, tr *frameTracer, field spec.EstimateField) (referentShiftFinding, bool) {
	primObsSubjs := make(map[string]struct{})
	if in.Primary != nil {
		for _, id := range in.Primary.SourceRefs {
			for anc := range tr.ancestors[id] {
				if s := in.ObservationSubjects[anc]; s != "" {
					primObsSubjs[s] = struct{}{}
					if normalizeUnknown(in.Primary.Subject) != spec.Unknown && s != in.Primary.Subject {
						return referentShiftFinding{
							detected: true,
							field:    field,
							confRefs: knownPresentRefs(tr, in.Primary),
							detail:   fmt.Sprintf("observation %q subject %q != primary subject %q", anc, s, in.Primary.Subject),
						}, true
					}
				}
			}
		}
	}
	altObsSubjs := make(map[string]struct{})
	if in.Alternate != nil {
		for _, id := range in.Alternate.SourceRefs {
			for anc := range tr.ancestors[id] {
				if s := in.ObservationSubjects[anc]; s != "" {
					altObsSubjs[s] = struct{}{}
					if normalizeUnknown(in.Alternate.Subject) != spec.Unknown && s != in.Alternate.Subject {
						return referentShiftFinding{
							detected: true,
							field:    field,
							confRefs: knownPresentRefs(tr, in.Alternate),
							detail:   fmt.Sprintf("observation %q subject %q != alternate subject %q", anc, s, in.Alternate.Subject),
						}, true
					}
				}
			}
		}
	}
	if len(primObsSubjs) > 1 || len(altObsSubjs) > 1 || (len(primObsSubjs) > 0 && len(altObsSubjs) > 0 && !setsIntersect(primObsSubjs, altObsSubjs)) {
		supp := knownPresentRefs(tr, in.Alternate)
		conf := subtractRefs(knownPresentRefs(tr, in.Primary), supp)
		return referentShiftFinding{
			detected: true,
			field:    field,
			suppRefs: supp,
			confRefs: conf,
			detail:   "observation_subjects conflict across tracked observations",
		}, true
	}
	return referentShiftFinding{}, false
}

type orderFinding struct {
	detected      bool
	explicitMeta  bool
	independent   bool
	sharedOrigin  bool
	field         spec.EstimateField
	reason        spec.ChallengeReason
	proposed      string
	rival         string
	suppRefs      []string
	confRefs      []string
	detail        string
}

func detectOrderReversal(
	in Input,
	tr *frameTracer,
	pRefs, aRefs refAssessment,
	independent, sharedOrigin bool,
	targetFields []spec.EstimateField,
) orderFinding {
	pickOrderField := func(preferred spec.EstimateField) spec.EstimateField {
		if preferred.Valid() && hasField(targetFields, preferred) {
			return preferred
		}
		for _, cand := range []spec.EstimateField{spec.FieldAction, spec.FieldHorizontal, spec.FieldVertical} {
			if hasField(targetFields, cand) {
				return cand
			}
		}
		if len(targetFields) > 0 {
			return targetFields[0]
		}
		return spec.FieldAction
	}

	knownPrimRefs := knownPresentRefs(tr, in.Primary)
	knownAltRefs := knownPresentRefs(tr, in.Alternate)

	// 1. Explicit TransformLineage order reversal or parent-child causal timestamp inversion.
	if pRefs.orderReversed || aRefs.orderReversed {
		if sharedOrigin || (in.Primary != nil && !pRefs.frameValid) || (in.Alternate != nil && !aRefs.frameValid) {
			conf := sortedUniqueStrings(append(slicesClone(aRefs.knownBadRefs), knownAltRefs...))
			if len(conf) == 0 {
				conf = knownPrimRefs
			}
			return orderFinding{
				detected:     true,
				explicitMeta: pRefs.explicitOrder || aRefs.explicitOrder,
				independent:  independent,
				sharedOrigin: sharedOrigin,
				field:        pickOrderField(spec.FieldAction),
				reason:       spec.ReasonRivalExplanation,
				confRefs:     conf,
				detail:       "order-reversal metadata without verified independent usable lineage; failing closed",
			}
		}

		// Verified usable refs with explicit order reversal metadata.
		field := pickOrderField(spec.FieldAction)
		var prop, riv string
		if in.Primary != nil && in.Alternate != nil {
			// Select field where Primary and Alternate exhibit temporal/directional opposition.
			if isOppositeAction(in.Primary.Action, in.Alternate.Action) && hasField(targetFields, spec.FieldAction) {
				field = spec.FieldAction
				prop, riv = pickOrderValues(field, in.Primary, in.Alternate, pRefs, aRefs)
			} else if pVal, aVal := estimateFieldValue(*in.Primary, spec.FieldHorizontal), estimateFieldValue(*in.Alternate, spec.FieldHorizontal); pVal != spec.Unknown && aVal != spec.Unknown && pVal != aVal && hasField(targetFields, spec.FieldHorizontal) {
				field = spec.FieldHorizontal
				prop, riv = pickOrderValues(field, in.Primary, in.Alternate, pRefs, aRefs)
			} else if pVal, aVal := estimateFieldValue(*in.Primary, spec.FieldVertical), estimateFieldValue(*in.Alternate, spec.FieldVertical); pVal != spec.Unknown && aVal != spec.Unknown && pVal != aVal && hasField(targetFields, spec.FieldVertical) {
				field = spec.FieldVertical
				prop, riv = pickOrderValues(field, in.Primary, in.Alternate, pRefs, aRefs)
			}
		}
		supp := nonNilStrings(aRefs.usableRefs)
		conf := subtractRefs(pRefs.usableRefs, supp)
		if len(supp) == 0 {
			supp = nonNilStrings(pRefs.usableRefs)
			conf = []string{}
		}
		return orderFinding{
			detected:     true,
			explicitMeta: true,
			independent:  independent || in.Alternate == nil,
			field:        field,
			reason:       spec.ReasonReversedOrder,
			proposed:     prop,
			rival:        riv,
			suppRefs:     supp,
			confRefs:     conf,
			detail:       "verified reversed causal/temporal order via TransformLineage or parent-child acquisition timestamps",
		}
	}

	// 2. PriorPrimary / PriorAlternate EventTime or AcquisitionTime inversion across turns.
	if in.Primary != nil {
		for _, prior := range in.PriorPrimary {
			if prior.Turn < in.Primary.Turn && (prior.EventTime > in.Primary.EventTime || maxObsAcqTime(tr, prior.SourceRefs) > minObsAcqTime(tr, in.Primary.SourceRefs)) {
				field := pickChangedField(prior, *in.Primary, targetFields)
				return orderFinding{
					detected:     true,
					explicitMeta: true,
					independent:  true,
					field:        field,
					reason:       spec.ReasonReversedOrder,
					suppRefs:     nonNilStrings(pRefs.usableRefs),
					confRefs:     subtractRefs(knownPresentRefs(tr, &prior), pRefs.usableRefs),
					detail:       fmt.Sprintf("temporal order inversion: prior turn %d precedes turn %d with later timestamp", prior.Turn, in.Primary.Turn),
				}
			}
		}
	}

	// 3. Same-turn Primary vs Alternate with shifted AcquisitionTime / obs.Turn on changing field.
	if in.Primary != nil && in.Alternate != nil && pRefs.frameValid && aRefs.frameValid {
		pMinT, pMaxT := obsTimeSpan(tr, pRefs.usableRefs)
		aMinT, aMaxT := obsTimeSpan(tr, aRefs.usableRefs)
		pObsTurn := maxObsTurn(tr, pRefs.usableRefs)
		aObsTurn := maxObsTurn(tr, aRefs.usableRefs)
		timeSkew := (pMaxT > 0 && aMaxT > 0 && pMinT != aMinT) || (pObsTurn != aObsTurn)

		// Check directional opposition on Action (raised/lowered, open/closed) or spatial trajectory across prior turns.
		oppositeAct := isOppositeAction(in.Primary.Action, in.Alternate.Action)
		trajReversed, trajField := hasTrajectoryReversal(in, pRefs, aRefs)

		if oppositeAct || trajReversed {
			targetField := pickOrderField(spec.FieldAction)
			if !oppositeAct && trajReversed {
				targetField = pickOrderField(trajField)
			}
			if sharedOrigin {
				return orderFinding{
					detected:     true,
					explicitMeta: timeSkew,
					sharedOrigin: true,
					field:        targetField,
					reason:       spec.ReasonRivalExplanation,
					confRefs:     knownAltRefs,
					detail:       "directional/order opposition on shared-origin observations; failing closed",
				}
			}
			if timeSkew && independent {
				prop, riv := pickOrderValues(targetField, in.Primary, in.Alternate, pRefs, aRefs)
				supp := nonNilStrings(aRefs.usableRefs)
				conf := subtractRefs(pRefs.usableRefs, supp)
				return orderFinding{
					detected:     true,
					explicitMeta: true,
					independent:  true,
					field:        targetField,
					reason:       spec.ReasonReversedOrder,
					proposed:     prop,
					rival:        riv,
					suppRefs:     supp,
					confRefs:     conf,
					detail:       fmt.Sprintf("asynchronous acquisition times/turns (%d vs %d) explain reversed transition", pMaxT, aMaxT),
				}
			}
			// Synchronized without explicit order metadata: fail closed as unresolved rival.
			supp := nonNilStrings(aRefs.usableRefs)
			conf := subtractRefs(pRefs.usableRefs, supp)
			prop := estimateFieldValue(*in.Alternate, targetField)
			riv := estimateFieldValue(*in.Primary, targetField)
			if targetField == spec.FieldHorizontal {
				prop = alignAxisForComparison(aRefs.frame, targetField, prop)
			} else if targetField == spec.FieldVertical {
				prop = alignAxisForComparison(aRefs.frame, targetField, prop)
			}
			if !isKnownValidSceneField(targetField, prop) || !isKnownValidSceneField(targetField, riv) || prop == riv {
				prop, riv = "", ""
			}
			return orderFinding{
				detected:     true,
				explicitMeta: false,
				independent:  independent,
				field:        targetField,
				reason:       spec.ReasonUnresolvedRival,
				proposed:     prop,
				rival:        riv,
				suppRefs:     supp,
				confRefs:     conf,
				detail:       "synchronized directional/trajectory reversal without discriminating temporal metadata; failing closed",
			}
		}
	}

	return orderFinding{}
}

func hasTrajectoryReversal(in Input, pRefs, aRefs refAssessment) (bool, spec.EstimateField) {
	if in.Primary == nil || in.Alternate == nil || len(in.PriorPrimary) == 0 || len(in.PriorAlternate) == 0 {
		return false, ""
	}
	prevP, okP := latestPriorBefore(in.PriorPrimary, in.Primary.Turn, spec.RolePrimary)
	prevA, okA := latestPriorBefore(in.PriorAlternate, in.Alternate.Turn, spec.RoleAlternate)
	if !okP || !okA {
		return false, ""
	}
	for _, f := range []spec.EstimateField{spec.FieldHorizontal, spec.FieldVertical} {
		p0 := estimateFieldValue(prevP, f)
		p1 := estimateFieldValue(*in.Primary, f)
		a0 := alignAxisForComparison(aRefs.frame, f, estimateFieldValue(prevA, f))
		a1 := alignAxisForComparison(aRefs.frame, f, estimateFieldValue(*in.Alternate, f))
		if p0 == spec.Unknown || p1 == spec.Unknown || a0 == spec.Unknown || a1 == spec.Unknown {
			continue
		}
		// Primary transitioned p0 -> p1 (p0 != p1) while aligned Alternate transitioned p1 -> p0.
		if p0 != p1 && a0 == p1 && a1 == p0 && fari.IsFrameCompatibleWithMain(pRefs.frame, f) {
			return true, f
		}
	}
	return false, ""
}

func latestPriorBefore(list []spec.Estimate, turn int, role spec.EstimateRole) (spec.Estimate, bool) {
	var best spec.Estimate
	found := false
	for _, e := range list {
		if e.Role != "" && e.Role != role {
			continue
		}
		if e.Turn >= turn {
			continue
		}
		if !found || e.Turn > best.Turn || (e.Turn == best.Turn && e.EventTime > best.EventTime) {
			best = e
			found = true
		}
	}
	return best, found
}

func pickOrderValues(
	field spec.EstimateField,
	prim, alt *spec.Estimate,
	pRefs, aRefs refAssessment,
) (proposed, rival string) {
	if prim == nil || alt == nil {
		return "", ""
	}
	pVal := estimateFieldValue(*prim, field)
	aVal := estimateFieldValue(*alt, field)
	if field == spec.FieldHorizontal || field == spec.FieldVertical {
		aVal = alignAxisForComparison(aRefs.frame, field, aVal)
		pVal = alignAxisForComparison(pRefs.frame, field, pVal)
	}
	if !isKnownValidSceneField(field, pVal) || !isKnownValidSceneField(field, aVal) || pVal == aVal {
		return "", ""
	}
	if aRefs.orderReversed && !pRefs.orderReversed {
		return pVal, aVal
	}
	return aVal, pVal
}

func pickChangedField(prev, curr spec.Estimate, targetFields []spec.EstimateField) spec.EstimateField {
	for _, f := range []spec.EstimateField{spec.FieldAction, spec.FieldHorizontal, spec.FieldVertical, spec.FieldColor, spec.FieldObject} {
		if !hasField(targetFields, f) {
			continue
		}
		if estimateFieldValue(prev, f) != estimateFieldValue(curr, f) {
			return f
		}
	}
	if len(targetFields) > 0 {
		return targetFields[0]
	}
	return spec.FieldAction
}

func isOppositeAction(a, b string) bool {
	if a == "" || b == "" || a == spec.Unknown || b == spec.Unknown {
		return false
	}
	return (a == "raised" && b == "lowered") ||
		(a == "lowered" && b == "raised") ||
		(a == "open" && b == "closed") ||
		(a == "closed" && b == "open")
}

func alignAxisForComparison(frame fari.CoordinateFrame, field spec.EstimateField, val string) string {
	if val == "" || val == spec.Unknown {
		return spec.Unknown
	}
	switch field {
	case spec.FieldHorizontal:
		if !frame.Valid() || frame == fari.FrameUnknown {
			return val
		}
		return fari.AlignHorizontalToMain(frame, val)
	case spec.FieldVertical:
		if !frame.Valid() || frame == fari.FrameUnknown {
			return val
		}
		return fari.AlignVerticalToMain(frame, val)
	default:
		return val
	}
}

func checkAxisValue(field spec.EstimateField, val string) (ok bool, crossAxis bool, detail string) {
	if val == "" || val == spec.Unknown {
		return true, false, ""
	}
	switch field {
	case spec.FieldHorizontal:
		if fari.IsValidHorizontal(val) {
			return true, false, ""
		}
		if _, v, err := fari.SplitPosition(val); err == nil && v != spec.Unknown {
			return false, true, fmt.Sprintf("cross-axis vertical token %q in horizontal field", val)
		}
		return false, true, fmt.Sprintf("invalid horizontal token %q", val)
	case spec.FieldVertical:
		if fari.IsValidVertical(val) {
			return true, false, ""
		}
		if h, _, err := fari.SplitPosition(val); err == nil && h != spec.Unknown {
			return false, true, fmt.Sprintf("cross-axis horizontal token %q in vertical field", val)
		}
		return false, true, fmt.Sprintf("invalid vertical token %q", val)
	default:
		if spec.ValidateSceneField(field, val) == nil {
			return true, false, ""
		}
		return false, false, fmt.Sprintf("invalid %s token %q", field, val)
	}
}

func knownPresentRefs(tr *frameTracer, est *spec.Estimate) []string {
	if est == nil || len(est.SourceRefs) == 0 {
		return []string{}
	}
	var out []string
	for _, id := range sortedUniqueStrings(est.SourceRefs) {
		if _, ok := tr.obsByID[id]; ok {
			out = append(out, id)
		}
	}
	return nonNilStrings(out)
}

func filterKnownRefs(tr *frameTracer, refs []string) []string {
	var out []string
	for _, id := range sortedUniqueStrings(refs) {
		if _, ok := tr.obsByID[id]; ok {
			out = append(out, id)
		}
	}
	return nonNilStrings(out)
}

func filterKnownUsableRefs(tr *frameTracer, refs []string) []string {
	var out []string
	for _, id := range sortedUniqueStrings(refs) {
		fd := tr.trace(id)
		if fd.Present && fd.Status == spec.ObsAvailable && fd.EffectiveStatus == spec.ObsAvailable && fd.LineageValid {
			out = append(out, id)
		}
	}
	return nonNilStrings(out)
}

func subtractRefs(base, exclude []string) []string {
	if len(base) == 0 {
		return []string{}
	}
	ex := make(map[string]struct{}, len(exclude))
	for _, r := range exclude {
		ex[r] = struct{}{}
	}
	var out []string
	for _, r := range sortedUniqueStrings(base) {
		if _, skip := ex[r]; !skip {
			out = append(out, r)
		}
	}
	return nonNilStrings(out)
}

func maxObsAcqTime(tr *frameTracer, refs []string) int64 {
	var best int64
	for _, id := range refs {
		if obs, ok := tr.obsByID[id]; ok && obs.AcquisitionTime > best {
			best = obs.AcquisitionTime
		}
	}
	return best
}

func minObsAcqTime(tr *frameTracer, refs []string) int64 {
	var best int64
	first := true
	for _, id := range refs {
		if obs, ok := tr.obsByID[id]; ok {
			if first || obs.AcquisitionTime < best {
				best = obs.AcquisitionTime
				first = false
			}
		}
	}
	return best
}

func obsTimeSpan(tr *frameTracer, refs []string) (minT, maxT int64) {
	first := true
	for _, id := range refs {
		if obs, ok := tr.obsByID[id]; ok {
			if first {
				minT, maxT = obs.AcquisitionTime, obs.AcquisitionTime
				first = false
			} else {
				if obs.AcquisitionTime < minT {
					minT = obs.AcquisitionTime
				}
				if obs.AcquisitionTime > maxT {
					maxT = obs.AcquisitionTime
				}
			}
		}
	}
	return minT, maxT
}

func maxObsTurn(tr *frameTracer, refs []string) int {
	best := 0
	for _, id := range refs {
		if obs, ok := tr.obsByID[id]; ok && obs.Turn > best {
			best = obs.Turn
		}
	}
	return best
}

func normalizeUnknown(v string) string {
	if strings.TrimSpace(v) == "" {
		return spec.Unknown
	}
	return v
}

func isKnownValidSceneField(field spec.EstimateField, val string) bool {
	return val != "" && val != spec.Unknown && spec.ValidateSceneField(field, val) == nil
}

func hasField(fields []spec.EstimateField, target spec.EstimateField) bool {
	for _, f := range fields {
		if f == target {
			return true
		}
	}
	return false
}

func slicesClone(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	cp := make([]string, len(in))
	copy(cp, in)
	return cp
}
