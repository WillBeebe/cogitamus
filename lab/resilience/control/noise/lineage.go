package noise

import (
	"errors"
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

type obsIndex struct {
	byID   map[string]spec.Observation
	usable map[string]bool
}

func indexObservations(observations []spec.Observation) (obsIndex, error) {
	idx := obsIndex{
		byID:   make(map[string]spec.Observation, len(observations)),
		usable: make(map[string]bool, len(observations)),
	}
	for _, obs := range observations {
		if !spec.IsValidID(obs.ID) || !spec.IsValidID(obs.SourceRoot) || !spec.IsValidID(obs.EpisodeID) {
			return obsIndex{}, fmt.Errorf("%w: invalid observation identifiers on %q", ErrInvalidInput, obs.ID)
		}
		if _, dup := idx.byID[obs.ID]; dup {
			return obsIndex{}, fmt.Errorf("%w: duplicate observation id %q", ErrInvalidInput, obs.ID)
		}
		if !obs.Status.Valid() {
			return obsIndex{}, fmt.Errorf("%w: invalid observation status %q", ErrInvalidInput, obs.Status)
		}
		if slices.Contains(obs.ParentIDs, obs.ID) {
			return obsIndex{}, fmt.Errorf("%w: %w", ErrInvalidInput, spec.ErrLineageCycle)
		}
		idx.byID[obs.ID] = obs
	}

	for id := range idx.byID {
		if _, err := computeAncestors(idx.byID, id); errors.Is(err, spec.ErrLineageCycle) {
			return obsIndex{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
		} else if err != nil {
			// Missing parent or root mismatch marks observation unusable rather than allowing
			// unverified derived records to anchor flicker repairs.
			idx.usable[id] = false
			continue
		}
		idx.usable[id] = true
	}
	return idx, nil
}

func computeAncestors(byID map[string]spec.Observation, startID string) (map[string]struct{}, error) {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int)
	memoRoots := make(map[string][]string)
	anc := make(map[string]struct{})

	var dfs func(id string) ([]string, error)
	dfs = func(id string) ([]string, error) {
		switch state[id] {
		case visiting:
			return nil, fmt.Errorf("%w: cycle at %q", spec.ErrLineageCycle, id)
		case visited:
			return memoRoots[id], nil
		}
		obs, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%w: missing parent %q", spec.ErrMissingRoot, id)
		}
		state[id] = visiting
		anc[id] = struct{}{}

		var roots []string
		if len(obs.ParentIDs) == 0 {
			roots = []string{obs.SourceRoot}
		} else {
			rootSet := make(map[string]struct{})
			for _, pid := range obs.ParentIDs {
				pRoots, err := dfs(pid)
				if err != nil {
					return nil, err
				}
				for _, r := range pRoots {
					rootSet[r] = struct{}{}
				}
			}
			if _, ok := rootSet[obs.SourceRoot]; !ok {
				return nil, fmt.Errorf("%w: %q root %q not inherited", spec.ErrRootMismatch, id, obs.SourceRoot)
			}
			roots = make([]string, 0, len(rootSet))
			for r := range rootSet {
				roots = append(roots, r)
			}
		}
		state[id] = visited
		memoRoots[id] = roots
		return roots, nil
	}
	if _, err := dfs(startID); err != nil {
		return nil, err
	}
	return anc, nil
}

func (idx obsIndex) isAvailableAt(id string, atTime int64) bool {
	obs, ok := idx.byID[id]
	if !ok || !idx.usable[id] {
		return false
	}
	if obs.Status != spec.ObsAvailable || obs.ExpiryTime <= obs.AcquisitionTime {
		return false
	}
	return obs.ExpiryTime > atTime
}

func checkSubjectAndFrameContinuity(in WindowInput) bool {
	if !in.HasPrev || !in.HasCurr || !in.HasNext {
		return false
	}
	if in.Prev.Subject == "" || in.Prev.Subject == spec.Unknown {
		return false
	}
	if in.Prev.Subject != in.Curr.Subject || in.Curr.Subject != in.Next.Subject {
		return false
	}
	if in.Prev.Role != in.Curr.Role || in.Curr.Role != in.Next.Role {
		return false
	}
	if len(in.Observations) == 0 {
		return true
	}
	prevFrame := resolveEstimateFrame(in.Prev, in.Observations)
	currFrame := resolveEstimateFrame(in.Curr, in.Observations)
	nextFrame := resolveEstimateFrame(in.Next, in.Observations)
	if !prevFrame.Valid() || prevFrame == fari.FrameUnknown ||
		!currFrame.Valid() || currFrame == fari.FrameUnknown ||
		!nextFrame.Valid() || nextFrame == fari.FrameUnknown {
		return false
	}
	if in.Field == spec.FieldHorizontal || in.Field == spec.FieldVertical {
		return prevFrame == currFrame && currFrame == nextFrame
	}
	return true
}

func resolveEstimateFrame(est spec.Estimate, obsByID map[string]spec.Observation) fari.CoordinateFrame {
	frame := fari.FrameUnknown
	for _, ref := range est.SourceRefs {
		obs, ok := obsByID[ref]
		if !ok {
			continue
		}
		cf := fari.CoordinateFrame(obs.CoordinateFrame)
		if !cf.Valid() || cf == fari.FrameUnknown {
			return fari.FrameUnknown
		}
		if frame == fari.FrameUnknown {
			frame = cf
		} else if frame != cf {
			return fari.FrameUnknown
		}
	}
	return frame
}

func validReadingRefs(est spec.Estimate, present bool, atTime int64, obsByID map[string]spec.Observation) ([]string, bool) {
	if !present || len(est.SourceRefs) == 0 {
		return nil, false
	}
	sorted := slices.Clone(est.SourceRefs)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)

	if len(obsByID) == 0 {
		return sorted, true
	}

	var valid []string
	for _, ref := range sorted {
		obs, ok := obsByID[ref]
		if !ok || obs.Status != spec.ObsAvailable || obs.ExpiryTime <= obs.AcquisitionTime || obs.ExpiryTime <= atTime {
			continue
		}
		if _, err := computeAncestors(obsByID, ref); err != nil {
			continue
		}
		valid = append(valid, ref)
	}
	return valid, len(valid) > 0
}

func hasIndependentTemporalEvidence(obsByID map[string]spec.Observation, prevRefs, nextRefs []string) bool {
	if len(prevRefs) == 0 || len(nextRefs) == 0 {
		return false
	}
	if len(obsByID) == 0 {
		for _, a := range prevRefs {
			for _, b := range nextRefs {
				if a != b {
					return true
				}
			}
		}
		return false
	}
	ancMemo := make(map[string]map[string]struct{}, len(prevRefs)+len(nextRefs))
	getAnc := func(id string) (map[string]struct{}, bool) {
		if m, ok := ancMemo[id]; ok {
			return m, m != nil
		}
		m, err := computeAncestors(obsByID, id)
		if err != nil {
			ancMemo[id] = nil
			return nil, false
		}
		ancMemo[id] = m
		return m, true
	}
	for _, a := range prevRefs {
		ancA, okA := getAnc(a)
		if !okA {
			continue
		}
		obsA := obsByID[a]
		for _, b := range nextRefs {
			if a == b {
				continue
			}
			obsB := obsByID[b]
			if slices.Contains(obsA.Dependencies.SharedWith, b) || slices.Contains(obsB.Dependencies.SharedWith, a) {
				continue
			}
			ancB, okB := getAnc(b)
			if !okB {
				continue
			}
			if !mapsIntersect(ancA, ancB) {
				return true
			}
		}
	}
	return false
}

func mapsIntersect(a, b map[string]struct{}) bool {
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

func mergeUniqueRefs(limit int, sets ...[]string) []string {
	m := make(map[string]struct{})
	for _, set := range sets {
		for _, r := range set {
			if spec.IsValidID(r) {
				m[r] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(m))
	for r := range m {
		out = append(out, r)
	}
	slices.Sort(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func subtractRefs(limit int, base, exclude []string) []string {
	if len(base) == 0 {
		return []string{}
	}
	ex := make(map[string]struct{}, len(exclude))
	for _, r := range exclude {
		ex[r] = struct{}{}
	}
	out := make([]string, 0, len(base))
	for _, r := range base {
		if _, skip := ex[r]; !skip && spec.IsValidID(r) {
			out = append(out, r)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func collectKnownRefs(obsByID map[string]spec.Observation, limit int, sets ...[]string) []string {
	m := make(map[string]struct{})
	for _, set := range sets {
		for _, r := range set {
			if !spec.IsValidID(r) {
				continue
			}
			if len(obsByID) > 0 {
				if _, ok := obsByID[r]; !ok {
					continue
				}
			}
			m[r] = struct{}{}
		}
	}
	out := make([]string, 0, len(m))
	for r := range m {
		out = append(out, r)
	}
	slices.Sort(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
