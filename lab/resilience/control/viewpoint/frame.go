// Package viewpoint implements Pkg 02 360° Viewpoint Switch C for Cogitamus
// resilient intelligence (resilience-v1).
//
// Switch C constructs rival coordinate, referent, and causal-order explanations
// using spec.Observation.CoordinateFrame, TransformLineage, and fari helpers
// (ReflectHorizontal, ReflectVertical, AlignHorizontalToMain, AlignVerticalToMain).
// It accepts reflection or order reconciliation only when explicit discriminating
// metadata and verified independent lineage exist, and fails closed on
// shared-origin echoes, missing/expired alternates, referent shifts, or
// ambiguous metadata without cross-axis leakage or fabricating sources.
//
// This package is strictly worker-facing: it imports only the Go standard
// library, lab/resilience/spec, and lab/resilience/fari, never imports
// lab/resilience/sealed or sibling control/* packages, and uses no global RNG.
package viewpoint

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// FrameDiagnostics captures coordinate-frame, TransformLineage, temporal-order,
// and physical-root verification diagnostics for one traced observation.
type FrameDiagnostics struct {
	ObservationID      string                 `json:"observation_id"`
	Present            bool                   `json:"present"`
	EpisodeID          string                 `json:"episode_id,omitempty"`
	Turn               int                    `json:"turn"`
	AcquisitionTime    int64                  `json:"acquisition_time"`
	ExpiryTime         int64                  `json:"expiry_time"`
	SourceRoot         string                 `json:"source_root,omitempty"`
	DerivedRoots       []string               `json:"derived_roots"`
	ParentIDs          []string               `json:"parent_ids"`
	TransformLineage   []string               `json:"transform_lineage"`
	ResolvedTransforms []string               `json:"resolved_transforms"`
	CoordinateFrame    fari.CoordinateFrame   `json:"coordinate_frame"`
	HorizMirrored      bool                   `json:"horiz_mirrored"`
	VertMirrored       bool                   `json:"vert_mirrored"`
	OrderReversed      bool                   `json:"order_reversed"`
	CausalTimeInverted bool                   `json:"causal_time_inverted"`
	ExplicitMirrorStep bool                   `json:"explicit_mirror_step"`
	ExplicitOrderStep  bool                   `json:"explicit_order_step"`
	FrameConsistent    bool                   `json:"frame_consistent"`
	MixedAxisConflict  bool                   `json:"mixed_axis_conflict"`
	AmbiguousMetadata  bool                   `json:"ambiguous_metadata"`
	Status             spec.ObservationStatus `json:"status"`
	EffectiveStatus    spec.ObservationStatus `json:"effective_status"`
	LineageValid       bool                   `json:"lineage_valid"`
	LineageError       string                 `json:"lineage_error,omitempty"`
}

// VerifyTransformLineage traces id through observations at evalTime and verifies
// CoordinateFrame vs TransformLineage consistency, expiry, and physical roots.
func VerifyTransformLineage(observations []spec.Observation, id string, evalTime int64) (FrameDiagnostics, error) {
	if evalTime < 0 {
		return FrameDiagnostics{}, fmt.Errorf("%w: negative evaluation_time %d", spec.ErrInvalidContract, evalTime)
	}
	obsByID, err := indexObservations(observations)
	if err != nil {
		return FrameDiagnostics{}, err
	}
	tr := newFrameTracer(observations, obsByID, evalTime, "", false)
	return tr.trace(id), nil
}

func indexObservations(observations []spec.Observation) (map[string]spec.Observation, error) {
	obsByID := make(map[string]spec.Observation, len(observations))
	for _, obs := range observations {
		if !spec.IsValidID(obs.ID) {
			return nil, fmt.Errorf("%w: invalid observation id %q", spec.ErrInvalidID, obs.ID)
		}
		if _, dup := obsByID[obs.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate observation id %q", spec.ErrInvalidContract, obs.ID)
		}
		obsByID[obs.ID] = obs
	}
	return obsByID, nil
}

const (
	visitUnvisited = 0
	visitActive    = 1
	visitDone      = 2
)

type frameTracer struct {
	observations            []spec.Observation
	obsByID                 map[string]spec.Observation
	evalTime                int64
	episodeID               string
	requireExplicitMirrors  bool
	state                   map[string]int
	diags                   map[string]FrameDiagnostics
	ancestors               map[string]map[string]struct{}
	stack                   []string
}

func newFrameTracer(
	observations []spec.Observation,
	obsByID map[string]spec.Observation,
	evalTime int64,
	episodeID string,
	requireExplicitMirrors bool,
) *frameTracer {
	return &frameTracer{
		observations:           observations,
		obsByID:                obsByID,
		evalTime:               evalTime,
		episodeID:              episodeID,
		requireExplicitMirrors: requireExplicitMirrors,
		state:                  make(map[string]int, len(obsByID)),
		diags:                  make(map[string]FrameDiagnostics, len(obsByID)),
		ancestors:              make(map[string]map[string]struct{}, len(obsByID)),
	}
}

func (t *frameTracer) trace(id string) FrameDiagnostics {
	if id == "" {
		return FrameDiagnostics{
			ObservationID:     "",
			Present:           false,
			DerivedRoots:      []string{},
			ParentIDs:         []string{},
			TransformLineage:  []string{},
			ResolvedTransforms: []string{},
			CoordinateFrame:   fari.FrameUnknown,
			AmbiguousMetadata: true,
			Status:            spec.ObsMissing,
			EffectiveStatus:   spec.ObsMissing,
			LineageValid:      false,
			LineageError:      "empty observation reference",
		}
	}

	switch t.state[id] {
	case visitDone:
		return t.diags[id]
	case visitActive:
		cycle := extractCycle(t.stack, id)
		return FrameDiagnostics{
			ObservationID:      id,
			Present:            true,
			DerivedRoots:       []string{},
			ParentIDs:          []string{},
			TransformLineage:   []string{},
			ResolvedTransforms: []string{},
			CoordinateFrame:    fari.FrameUnknown,
			AmbiguousMetadata:  true,
			Status:             spec.ObsAvailable,
			EffectiveStatus:    spec.ObsAvailable,
			LineageValid:       false,
			LineageError:       fmt.Sprintf("%s: %s", spec.ErrLineageCycle, strings.Join(cycle, " -> ")),
		}
	}

	obs, ok := t.obsByID[id]
	if !ok {
		fd := FrameDiagnostics{
			ObservationID:      id,
			Present:            false,
			DerivedRoots:       []string{},
			ParentIDs:          []string{},
			TransformLineage:   []string{},
			ResolvedTransforms: []string{},
			CoordinateFrame:    fari.FrameUnknown,
			AmbiguousMetadata:  true,
			Status:             spec.ObsMissing,
			EffectiveStatus:    spec.ObsMissing,
			LineageValid:       false,
			LineageError:       fmt.Sprintf("observation %q not found", id),
		}
		t.state[id] = visitDone
		t.diags[id] = fd
		return fd
	}

	t.state[id] = visitActive
	t.stack = append(t.stack, id)

	frame := fari.CoordinateFrame(obs.CoordinateFrame)
	if !frame.Valid() {
		frame = fari.FrameUnknown
	}
	fd := FrameDiagnostics{
		ObservationID:      obs.ID,
		Present:            true,
		EpisodeID:          obs.EpisodeID,
		Turn:               obs.Turn,
		AcquisitionTime:    obs.AcquisitionTime,
		ExpiryTime:         obs.ExpiryTime,
		SourceRoot:         obs.SourceRoot,
		DerivedRoots:       []string{},
		ParentIDs:          nonNilStrings(obs.ParentIDs),
		TransformLineage:   nonNilStrings(obs.TransformLineage),
		ResolvedTransforms: []string{},
		CoordinateFrame:    frame,
		Status:             obs.Status,
		EffectiveStatus:    obs.Status,
		LineageValid:       true,
	}

	if !fd.Status.Valid() {
		fd.Status = spec.ObsMissing
		fd.EffectiveStatus = spec.ObsMissing
		fd.LineageValid = false
		fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("invalid status %q", obs.Status))
	}
	if fd.Status == spec.ObsAvailable && (obs.ExpiryTime <= obs.AcquisitionTime || (t.evalTime > 0 && obs.ExpiryTime <= t.evalTime)) {
		fd.EffectiveStatus = spec.ObsExpired
	}
	if err := obs.Validate(); err != nil {
		fd.LineageValid = false
		fd.LineageError = appendDetail(fd.LineageError, err.Error())
	}
	if t.episodeID != "" && obs.EpisodeID != t.episodeID {
		fd.LineageValid = false
		fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("episode mismatch %q != %q", obs.EpisodeID, t.episodeID))
	}
	if len(obs.TransformLineage) == 0 {
		fd.AmbiguousMetadata = true
		fd.LineageError = appendDetail(fd.LineageError, "empty transform_lineage")
	}
	if frame == fari.FrameUnknown {
		fd.AmbiguousMetadata = true
		fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("unknown or unsupported coordinate_frame %q", obs.CoordinateFrame))
	}

	ancSet := map[string]struct{}{obs.ID: {}}
	if len(obs.ParentIDs) == 0 {
		if obs.SourceRoot != "" {
			fd.DerivedRoots = []string{obs.SourceRoot}
		} else {
			fd.LineageValid = false
			fd.LineageError = appendDetail(fd.LineageError, "missing source_root")
		}
		fd.ResolvedTransforms = nonNilStrings(obs.TransformLineage)
		st := applyTransformSteps(obs.TransformLineage, transformState{})
		fd.ExplicitMirrorStep = st.explicitMirror
		fd.ExplicitOrderStep = st.explicitOrder
		fd.OrderReversed = st.orderReversed
		if st.ambiguous {
			fd.AmbiguousMetadata = true
			fd.LineageError = appendDetail(fd.LineageError, "ambiguous transform_lineage step")
		}
		if frame == fari.FrameUnknown || len(obs.TransformLineage) == 0 || st.ambiguous {
			fd.FrameConsistent = false
			fd.AmbiguousMetadata = true
		} else if !st.explicitMirror {
			fd.HorizMirrored = frame.IsMirroredHorizontal()
			fd.VertMirrored = frame.IsMirroredVertical()
			if t.requireExplicitMirrors && (frame.IsMirroredHorizontal() || frame.IsMirroredVertical()) {
				fd.FrameConsistent = false
				fd.AmbiguousMetadata = true
				fd.LineageError = appendDetail(fd.LineageError, "mirrored coordinate_frame lacks explicit mirror step in transform_lineage")
			} else {
				fd.FrameConsistent = true
			}
		} else {
			fd.HorizMirrored = st.hFlip
			fd.VertMirrored = st.vFlip
			hOK := st.hFlip == frame.IsMirroredHorizontal()
			vOK := st.vFlip == frame.IsMirroredVertical()
			fd.FrameConsistent = hOK && vOK
			if !fd.FrameConsistent {
				fd.AmbiguousMetadata = true
				fd.MixedAxisConflict = hOK != vOK
				fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("transform_lineage (h=%v,v=%v) contradicts coordinate_frame %q", st.hFlip, st.vFlip, frame))
			}
		}
	} else {
		fd, ancSet = t.traceDerived(obs, fd, frame, ancSet)
	}

	if fd.LineageValid {
		roots, err := spec.DerivedRoots(t.observations, obs.ID)
		if err != nil {
			fd.LineageValid = false
			fd.LineageError = appendDetail(fd.LineageError, err.Error())
		} else {
			fd.DerivedRoots = roots
		}
	}

	t.stack = t.stack[:len(t.stack)-1]
	t.state[id] = visitDone
	t.diags[id] = fd
	t.ancestors[id] = ancSet
	return fd
}

func (t *frameTracer) traceDerived(
	obs spec.Observation,
	fd FrameDiagnostics,
	frame fari.CoordinateFrame,
	ancSet map[string]struct{},
) (FrameDiagnostics, map[string]struct{}) {
	rootSet := make(map[string]struct{})
	var mergedTransforms []string
	var baseState transformState
	hasValidParent := false
	parentAnyH, parentAllH := false, true
	parentAnyV, parentAllV := false, true
	parentAnyRev, parentAllRev := false, true

	for _, pid := range obs.ParentIDs {
		pt := t.trace(pid)
		for anc := range t.ancestors[pid] {
			ancSet[anc] = struct{}{}
		}
		if !pt.Present || pt.Status == spec.ObsMissing || pt.EffectiveStatus == spec.ObsMissing {
			fd.LineageValid = false
			fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("missing parent %q", pid))
			continue
		}
		if !pt.LineageValid {
			fd.LineageValid = false
			fd.LineageError = appendDetail(fd.LineageError, pt.LineageError)
		}
		if pt.EffectiveStatus == spec.ObsExpired && fd.EffectiveStatus == spec.ObsAvailable {
			fd.EffectiveStatus = spec.ObsExpired
		}
		if pt.AmbiguousMetadata {
			fd.AmbiguousMetadata = true
		}
		if pt.MixedAxisConflict {
			fd.MixedAxisConflict = true
		}
		if pt.OrderReversed {
			parentAnyRev = true
		} else {
			parentAllRev = false
		}
		if pt.CausalTimeInverted {
			fd.CausalTimeInverted = true
		}
		// Causal time inversion: parent acquired or turned strictly after child.
		if pt.AcquisitionTime > obs.AcquisitionTime || (pt.Turn > 0 && obs.Turn > 0 && pt.Turn > obs.Turn) {
			fd.OrderReversed = true
			fd.CausalTimeInverted = true
		}
		for _, r := range pt.DerivedRoots {
			rootSet[r] = struct{}{}
		}
		mergedTransforms = appendUniqueOrder(mergedTransforms, pt.ResolvedTransforms)

		hasValidParent = true
		if pt.ExplicitMirrorStep {
			baseState.explicitMirror = true
		}
		if pt.ExplicitOrderStep {
			baseState.explicitOrder = true
		}
		if pt.HorizMirrored {
			parentAnyH = true
		} else {
			parentAllH = false
		}
		if pt.VertMirrored {
			parentAnyV = true
		} else {
			parentAllV = false
		}
	}

	fd.DerivedRoots = sortedSetKeys(rootSet)
	fd.ResolvedTransforms = appendUniqueOrder(mergedTransforms, obs.TransformLineage)
	if obs.SourceRoot == "" {
		fd.LineageValid = false
		fd.LineageError = appendDetail(fd.LineageError, "missing source_root")
	} else if len(fd.DerivedRoots) > 0 {
		if _, ok := rootSet[obs.SourceRoot]; !ok {
			fd.LineageValid = false
			fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("%s: root %q not inherited", spec.ErrRootMismatch, obs.SourceRoot))
		}
	}

	mixedH := hasValidParent && parentAnyH != parentAllH
	mixedV := hasValidParent && parentAnyV != parentAllV
	if mixedH || mixedV {
		fd.MixedAxisConflict = true
	}
	baseState.hFlip = parentAnyH
	baseState.vFlip = parentAnyV
	baseState.mixedH = mixedH
	baseState.mixedV = mixedV
	baseState.orderReversed = fd.OrderReversed || (hasValidParent && parentAnyRev && parentAllRev)
	if hasValidParent && parentAnyRev != parentAllRev {
		fd.AmbiguousMetadata = true
	}

	st := applyTransformSteps(obs.TransformLineage, baseState)
	fd.HorizMirrored = st.hFlip
	fd.VertMirrored = st.vFlip
	fd.OrderReversed = fd.OrderReversed || st.orderReversed
	fd.ExplicitMirrorStep = st.explicitMirror
	fd.ExplicitOrderStep = st.explicitOrder

	if st.ambiguous || st.mixedH || st.mixedV || frame == fari.FrameUnknown || len(obs.TransformLineage) == 0 {
		fd.FrameConsistent = false
		fd.AmbiguousMetadata = true
		if st.mixedH || st.mixedV {
			fd.MixedAxisConflict = true
			fd.LineageError = appendDetail(fd.LineageError, "mixed parent coordinate frames without alignment")
		}
		return fd, ancSet
	}

	hOK := st.hFlip == frame.IsMirroredHorizontal()
	vOK := st.vFlip == frame.IsMirroredVertical()
	fd.FrameConsistent = hOK && vOK
	if !fd.FrameConsistent {
		fd.AmbiguousMetadata = true
		if hOK != vOK {
			fd.MixedAxisConflict = true
		}
		fd.LineageError = appendDetail(fd.LineageError, fmt.Sprintf("derived transform_lineage (h=%v,v=%v) contradicts coordinate_frame %q", st.hFlip, st.vFlip, frame))
	}
	return fd, ancSet
}

type transformState struct {
	hFlip          bool
	vFlip          bool
	mixedH         bool
	mixedV         bool
	orderReversed  bool
	explicitMirror bool
	explicitOrder  bool
	ambiguous      bool
}

func applyTransformSteps(steps []string, st transformState) transformState {
	for _, raw := range steps {
		step := strings.ToLower(strings.TrimSpace(raw))
		switch step {
		case "mirror_horizontal", "flip_horizontal", "reflect_horizontal", "mirrored_horizontal":
			st.hFlip = !st.hFlip
			st.explicitMirror = true
		case "mirror_vertical", "flip_vertical", "reflect_vertical", "mirrored_vertical":
			st.vFlip = !st.vFlip
			st.explicitMirror = true
		case "rotate_180", "rotated_180", "flip_180", "invert_both":
			st.hFlip = !st.hFlip
			st.vFlip = !st.vFlip
			st.explicitMirror = true
		case "align_horizontal", "unmirror_horizontal", "rectify_horizontal":
			st.hFlip = false
			st.mixedH = false
			st.explicitMirror = true
		case "align_vertical", "unmirror_vertical", "rectify_vertical":
			st.vFlip = false
			st.mixedV = false
			st.explicitMirror = true
		case "align_to_main", "rectify":
			st.hFlip = false
			st.vFlip = false
			st.mixedH = false
			st.mixedV = false
			st.explicitMirror = true
		case "reverse_order", "reversed_order", "temporal_reverse", "reverse_sequence", "swap_order":
			st.orderReversed = !st.orderReversed
			st.explicitOrder = true
		case "restore_order", "unreverse_order", "rectify_order":
			st.orderReversed = false
			st.explicitOrder = true
		case "", "unknown", "ambiguous", "ambiguous_transform", "uncalibrated", "unverified", "unverified_flip", "mixed_frame":
			st.ambiguous = true
		}
	}
	return st
}

type refAssessment struct {
	usableRefs        []string
	missingRefs       []string
	expiredRefs       []string
	brokenRefs        []string
	ambiguousRefs     []string
	knownBadRefs      []string
	roots             []string
	frame             fari.CoordinateFrame
	frameValid        bool
	explicitMetadata  bool
	explicitMirror     bool
	explicitOrder      bool
	orderReversed      bool
	causalTimeInverted bool
	mixedAxisConflict  bool
	detail             string
}

func assessEstimateRefs(
	tr *frameTracer,
	refs []string,
	turn int,
	peerBadRefs map[string]spec.ChallengeReason,
) refAssessment {
	sorted := sortedUniqueStrings(refs)
	out := refAssessment{
		frame: fari.FrameUnknown,
	}
	if len(sorted) == 0 {
		out.detail = "estimate has no source_refs"
		return out
	}

	rootSet := make(map[string]struct{})
	frames := make(map[fari.CoordinateFrame]struct{})
	allHealthy := true
	explicitMirrorSeen := false
	explicitOrderSeen := false
	orderRevSeen := false
	causalInvSeen := false

	for _, id := range sorted {
		fd := tr.trace(id)
		if !fd.Present || fd.Status == spec.ObsMissing {
			out.missingRefs = append(out.missingRefs, id)
			if fd.Present {
				out.knownBadRefs = append(out.knownBadRefs, id)
			}
			allHealthy = false
			continue
		}
		if !fd.LineageValid {
			out.brokenRefs = append(out.brokenRefs, id)
			out.knownBadRefs = append(out.knownBadRefs, id)
			out.detail = appendDetail(out.detail, fd.LineageError)
			allHealthy = false
			continue
		}
		if fd.EffectiveStatus == spec.ObsExpired || fd.Status == spec.ObsExpired {
			out.expiredRefs = append(out.expiredRefs, id)
			out.knownBadRefs = append(out.knownBadRefs, id)
			out.detail = appendDetail(out.detail, fmt.Sprintf("observation %q expired", id))
			allHealthy = false
			continue
		}
		if reason, compromised := peerBadRefs[id]; compromised {
			switch reason {
			case spec.ReasonStaleReference:
				out.expiredRefs = append(out.expiredRefs, id)
			case spec.ReasonMissingDependency:
				out.missingRefs = append(out.missingRefs, id)
			case spec.ReasonLineageBreak:
				out.brokenRefs = append(out.brokenRefs, id)
			default:
				out.ambiguousRefs = append(out.ambiguousRefs, id)
			}
			out.knownBadRefs = append(out.knownBadRefs, id)
			out.detail = appendDetail(out.detail, fmt.Sprintf("peer challenge flagged %q (%s)", id, reason))
			allHealthy = false
			continue
		}
		if fd.AmbiguousMetadata || !fd.FrameConsistent || fd.CoordinateFrame == fari.FrameUnknown {
			out.ambiguousRefs = append(out.ambiguousRefs, id)
			out.knownBadRefs = append(out.knownBadRefs, id)
			if fd.MixedAxisConflict {
				out.mixedAxisConflict = true
			}
			out.detail = appendDetail(out.detail, fd.LineageError)
			allHealthy = false
			continue
		}
		if turn > 0 && fd.Turn > turn {
			orderRevSeen = true
			causalInvSeen = true
			out.detail = appendDetail(out.detail, fmt.Sprintf("observation %q turn %d exceeds estimate turn %d", id, fd.Turn, turn))
		}
		if fd.ExplicitMirrorStep {
			explicitMirrorSeen = true
		}
		if fd.ExplicitOrderStep {
			explicitOrderSeen = true
		}
		if fd.OrderReversed {
			orderRevSeen = true
		}
		if fd.CausalTimeInverted {
			causalInvSeen = true
		}
		frames[fd.CoordinateFrame] = struct{}{}
		for _, r := range fd.DerivedRoots {
			rootSet[r] = struct{}{}
		}
		out.usableRefs = append(out.usableRefs, id)
	}

	out.roots = sortedSetKeys(rootSet)
	out.explicitMirror = explicitMirrorSeen
	out.explicitOrder = explicitOrderSeen
	out.orderReversed = orderRevSeen
	out.causalTimeInverted = causalInvSeen

	if len(frames) == 1 {
		for f := range frames {
			out.frame = f
		}
	} else if len(frames) > 1 {
		out.frame = fari.FrameUnknown
		out.mixedAxisConflict = true
		out.detail = appendDetail(out.detail, "source_refs mix incompatible coordinate frames")
		out.ambiguousRefs = sortedUniqueStrings(append(out.ambiguousRefs, out.usableRefs...))
		out.knownBadRefs = sortedUniqueStrings(append(out.knownBadRefs, out.usableRefs...))
		allHealthy = false
	}

	out.frameValid = allHealthy && len(out.usableRefs) > 0 && out.frame != fari.FrameUnknown
	out.explicitMetadata = out.frameValid
	return out
}

// areLineagesIndependent checks whether primRefs and altRefs derive from
// strictly disjoint physical roots, ancestor DAGs, devices, services,
// shared_with links, upstream descriptions, and model+prompt pipelines.
func areLineagesIndependent(
	tr *frameTracer,
	primRefs, altRefs []string,
	strictDeps bool,
) (independent bool, sharedOrigin bool, reason string) {
	if len(primRefs) == 0 || len(altRefs) == 0 {
		return false, false, "missing observation references for independence check"
	}

	pFeat := collectGroupFeatures(tr, primRefs)
	aFeat := collectGroupFeatures(tr, altRefs)

	if setsIntersect(pFeat.roots, aFeat.roots) {
		return false, true, "shared source_root between primary and alternate"
	}
	if setsIntersect(pFeat.ancestors, aFeat.ancestors) {
		return false, true, "shared observation ancestor in ParentIDs DAG"
	}
	if setsIntersect(pFeat.sharedWith, aFeat.ancestors) ||
		setsIntersect(aFeat.sharedWith, pFeat.ancestors) ||
		setsIntersect(pFeat.sharedWith, aFeat.sharedWith) {
		return false, true, "shared_with dependency link between primary and alternate"
	}
	if setsIntersect(pFeat.devices, aFeat.devices) {
		return false, true, "shared device dependency between primary and alternate"
	}
	if setsIntersect(pFeat.services, aFeat.services) {
		return false, true, "shared service dependency between primary and alternate"
	}
	if setsIntersect(pFeat.upstreamDescs, aFeat.upstreamDescs) ||
		upstreamMentionsAny(pFeat.upstreamDescs, aFeat.ancestors) ||
		upstreamMentionsAny(pFeat.upstreamDescs, aFeat.roots) ||
		upstreamMentionsAny(aFeat.upstreamDescs, pFeat.ancestors) ||
		upstreamMentionsAny(aFeat.upstreamDescs, pFeat.roots) {
		return false, true, "shared upstream_description dependency between primary and alternate"
	}
	sameModel := setsIntersect(pFeat.modelFamilies, aFeat.modelFamilies)
	samePrompt := setsIntersect(pFeat.prompts, aFeat.prompts)
	if sameModel && samePrompt {
		return false, true, "shared model_family and prompt between primary and alternate"
	}
	if strictDeps && (sameModel || samePrompt) {
		return false, true, "shared model_family or prompt under strict dependency mode"
	}
	return true, false, ""
}

type groupFeatures struct {
	roots         map[string]struct{}
	ancestors     map[string]struct{}
	sharedWith    map[string]struct{}
	devices       map[string]struct{}
	services      map[string]struct{}
	modelFamilies map[string]struct{}
	prompts       map[string]struct{}
	upstreamDescs map[string]struct{}
}

func collectGroupFeatures(tr *frameTracer, refs []string) groupFeatures {
	gf := groupFeatures{
		roots:         make(map[string]struct{}),
		ancestors:     make(map[string]struct{}),
		sharedWith:    make(map[string]struct{}),
		devices:       make(map[string]struct{}),
		services:      make(map[string]struct{}),
		modelFamilies: make(map[string]struct{}),
		prompts:       make(map[string]struct{}),
		upstreamDescs: make(map[string]struct{}),
	}

	var sharedQueue []string
	for _, id := range refs {
		fd := tr.trace(id)
		for _, r := range fd.DerivedRoots {
			gf.roots[r] = struct{}{}
		}
		for anc := range tr.ancestors[id] {
			gf.ancestors[anc] = struct{}{}
			if obs, ok := tr.obsByID[anc]; ok {
				if obs.Dependencies.Device != "" {
					gf.devices[obs.Dependencies.Device] = struct{}{}
				}
				if obs.Dependencies.Service != "" {
					gf.services[obs.Dependencies.Service] = struct{}{}
				}
				if obs.Dependencies.ModelFamily != "" {
					gf.modelFamilies[obs.Dependencies.ModelFamily] = struct{}{}
				}
				if obs.Dependencies.Prompt != "" {
					gf.prompts[obs.Dependencies.Prompt] = struct{}{}
				}
				if obs.Dependencies.UpstreamDescription != "" {
					gf.upstreamDescs[obs.Dependencies.UpstreamDescription] = struct{}{}
				}
				for _, sw := range obs.Dependencies.SharedWith {
					gf.sharedWith[sw] = struct{}{}
					sharedQueue = append(sharedQueue, sw)
				}
			}
		}
	}

	visitedShared := make(map[string]struct{})
	for len(sharedQueue) > 0 {
		cur := sharedQueue[0]
		sharedQueue = sharedQueue[1:]
		if _, seen := visitedShared[cur]; seen {
			continue
		}
		visitedShared[cur] = struct{}{}
		obs, ok := tr.obsByID[cur]
		if !ok {
			continue
		}
		for _, pid := range obs.ParentIDs {
			gf.sharedWith[pid] = struct{}{}
			if _, seen := visitedShared[pid]; !seen {
				sharedQueue = append(sharedQueue, pid)
			}
		}
		for _, sw := range obs.Dependencies.SharedWith {
			gf.sharedWith[sw] = struct{}{}
			if _, seen := visitedShared[sw]; !seen {
				sharedQueue = append(sharedQueue, sw)
			}
		}
	}

	return gf
}

func upstreamMentionsAny(descs, ids map[string]struct{}) bool {
	if len(descs) == 0 || len(ids) == 0 {
		return false
	}
	for desc := range descs {
		for id := range ids {
			if containsIDToken(desc, id) {
				return true
			}
		}
	}
	return false
}

func containsIDToken(haystack, needle string) bool {
	if needle == "" || len(haystack) < len(needle) {
		return false
	}
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)
		leftOK := start == 0 || !isASCIIAlnum(haystack[start-1])
		rightOK := end == len(haystack) || !isASCIIAlnum(haystack[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
}

func isASCIIAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func setsIntersect(a, b map[string]struct{}) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	for k := range a {
		if _, ok := b[k]; ok {
			return true
		}
	}
	return false
}

func extractCycle(stack []string, target string) []string {
	idx := slices.Index(stack, target)
	if idx < 0 {
		return []string{target, target}
	}
	c := slices.Clone(stack[idx:])
	return append(c, target)
}

func appendUniqueOrder(base, extra []string) []string {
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

func sortedUniqueStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	m := make(map[string]struct{}, len(in))
	for _, s := range in {
		if s != "" {
			m[s] = struct{}{}
		}
	}
	return sortedSetKeys(m)
}

func sortedSetKeys(m map[string]struct{}) []string {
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

func appendDetail(existing, addition string) string {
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
