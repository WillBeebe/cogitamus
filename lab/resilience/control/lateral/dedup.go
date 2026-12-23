// Package lateral implements Pkg 02 Lateral Switch L for Cogitamus resilient
// intelligence (resilience-v1).
//
// Lateral Switch L compares Primary vs Alternate Estimates, enforces physical
// root and dependency deduplication via spec.DerivedRoots, fari.DistinctRoots,
// and spec.DependencyLabels, and emits bounded spec.Challenge records
// distinguishing genuine corroboration, peer contradiction, and shared-origin
// echoes. It is strictly worker-facing and never imports lab/resilience/sealed
// or sibling Wave 1 control packages.
package lateral

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// DependencyOverlap tracks shared observable spec.DependencyLabels across
// observations. Each label kind is tracked separately because distinct
// physical source roots do not establish statistical independence.
type DependencyOverlap struct {
	SharedWith           []string `json:"shared_with,omitempty"`
	Devices              []string `json:"devices,omitempty"`
	Services             []string `json:"services,omitempty"`
	ModelFamilies        []string `json:"model_families,omitempty"`
	Prompts              []string `json:"prompts,omitempty"`
	UpstreamDescriptions []string `json:"upstream_descriptions,omitempty"`
}

// HasEchoLink reports whether the overlap includes a physical or acquisition
// pipeline link that prevents independent confirmation. A shared prompt alone
// does not collapse two distinct cameras/services/model families unless paired
// with a shared model family or strict dependency mode.
func (d DependencyOverlap) HasEchoLink() bool {
	if len(d.SharedWith) > 0 || len(d.Devices) > 0 || len(d.Services) > 0 || len(d.UpstreamDescriptions) > 0 {
		return true
	}
	return len(d.ModelFamilies) > 0 && len(d.Prompts) > 0
}

// HasAny reports whether any of the six dependency label dimensions overlapped.
func (d DependencyOverlap) HasAny() bool {
	return len(d.SharedWith) > 0 ||
		len(d.Devices) > 0 ||
		len(d.Services) > 0 ||
		len(d.ModelFamilies) > 0 ||
		len(d.Prompts) > 0 ||
		len(d.UpstreamDescriptions) > 0
}

// MatchedKinds returns the sorted list of dependency label kinds that overlapped.
func (d DependencyOverlap) MatchedKinds() []string {
	var kinds []string
	if len(d.Devices) > 0 {
		kinds = append(kinds, "device")
	}
	if len(d.ModelFamilies) > 0 {
		kinds = append(kinds, "model_family")
	}
	if len(d.Prompts) > 0 {
		kinds = append(kinds, "prompt")
	}
	if len(d.Services) > 0 {
		kinds = append(kinds, "service")
	}
	if len(d.SharedWith) > 0 {
		kinds = append(kinds, "shared_with")
	}
	if len(d.UpstreamDescriptions) > 0 {
		kinds = append(kinds, "upstream_description")
	}
	return kinds
}

// RefIssue describes why a referenced observation could not supply independent
// backing.
type RefIssue struct {
	ObservationID string               `json:"observation_id"`
	ReasonCode    spec.ChallengeReason `json:"reason_code"`
	Detail        string               `json:"detail"`
}

// RootCluster represents one deduplicated equivalence class of observations
// sharing a physical SourceRoot, ParentIDs ancestor, or dependency chain.
type RootCluster struct {
	ClusterID      string            `json:"cluster_id"`
	ObservationIDs []string          `json:"observation_ids"`
	SourceRoots    []string          `json:"source_roots"`
	AncestorIDs    []string          `json:"ancestor_ids"`
	Dependencies   DependencyOverlap `json:"dependencies"`
}

// DeduplicateOptions configures physical root and dependency deduplication.
type DeduplicateOptions struct {
	// EvalTime, when > 0, marks observations with ExpiryTime <= EvalTime as stale.
	EvalTime int64
	// StrictDependencies, when true, treats sharing ModelFamily alone or Prompt
	// alone as non-independent for root clustering as well.
	StrictDependencies bool
}

// DeduplicationReport summarizes physical root and dependency deduplication
// over a set of observation references.
type DeduplicationReport struct {
	InputRefs                []string          `json:"input_refs"`
	ValidRefs                []string          `json:"valid_refs"`
	MissingRefs              []string          `json:"missing_refs,omitempty"`
	StaleRefs                []string          `json:"stale_refs,omitempty"`
	InvalidRefs              []string          `json:"invalid_refs,omitempty"`
	RefIssues                []RefIssue        `json:"ref_issues,omitempty"`
	DerivedRoots             []string          `json:"derived_roots"`
	Clusters                 []RootCluster     `json:"clusters"`
	DistinctRoots            int               `json:"distinct_roots"`
	EchoedRefs               []string          `json:"echoed_refs,omitempty"`
	DuplicateFiltered        bool              `json:"duplicate_filtered"`
	SharedDependencies       DependencyOverlap `json:"shared_dependencies"`
	StatisticallyIndependent bool              `json:"statistically_independent"`
}

type obsFeatures struct {
	id            string
	obs           spec.Observation
	roots         []string
	rootSet       map[string]struct{}
	ancestors     []string
	ancestorSet   map[string]struct{}
	sharedWith    map[string]struct{}
	devices       map[string]struct{}
	services      map[string]struct{}
	modelFamilies map[string]struct{}
	prompts       map[string]struct{}
	upstreamDescs map[string]struct{}
}

// DeduplicateObservations resolves physical roots via spec.DerivedRoots and
// clusters observations by shared SourceRoot, ParentIDs ancestors, and
// spec.DependencyLabels.
func DeduplicateObservations(observations []spec.Observation, refIDs ...string) (DeduplicationReport, error) {
	return DeduplicateWithOptions(observations, DeduplicateOptions{}, refIDs...)
}

// DeduplicateWithOptions resolves physical roots and dependency equivalence
// clusters over refIDs using opts.
func DeduplicateWithOptions(observations []spec.Observation, opts DeduplicateOptions, refIDs ...string) (DeduplicationReport, error) {
	if len(refIDs) == 0 {
		return DeduplicationReport{}, fmt.Errorf("%w: no observation references supplied", spec.ErrMissingRoot)
	}
	obsByID, err := indexObservations(observations)
	if err != nil {
		return DeduplicationReport{}, err
	}

	uniqueInput := uniqueSorted(refIDs)
	report := DeduplicationReport{
		InputRefs:    slices.Clone(refIDs),
		DerivedRoots: []string{},
		Clusters:     []RootCluster{},
	}

	var features []*obsFeatures
	derivedRootSet := make(map[string]struct{})
	for _, id := range uniqueInput {
		if id == "" {
			report.MissingRefs = append(report.MissingRefs, id)
			report.RefIssues = append(report.RefIssues, RefIssue{
				ObservationID: id,
				ReasonCode:    spec.ReasonMissingDependency,
				Detail:        "empty observation reference",
			})
			continue
		}
		obs, ok := obsByID[id]
		if !ok {
			report.MissingRefs = append(report.MissingRefs, id)
			report.RefIssues = append(report.RefIssues, RefIssue{
				ObservationID: id,
				ReasonCode:    spec.ReasonMissingDependency,
				Detail:        fmt.Sprintf("observation %q not found", id),
			})
			continue
		}
		if obs.Status == spec.ObsMissing {
			report.MissingRefs = append(report.MissingRefs, id)
			report.RefIssues = append(report.RefIssues, RefIssue{
				ObservationID: id,
				ReasonCode:    spec.ReasonMissingDependency,
				Detail:        fmt.Sprintf("observation %q has status missing", id),
			})
			continue
		}
		if obs.Status == spec.ObsExpired || (opts.EvalTime > 0 && obs.ExpiryTime <= opts.EvalTime) {
			report.StaleRefs = append(report.StaleRefs, id)
			report.RefIssues = append(report.RefIssues, RefIssue{
				ObservationID: id,
				ReasonCode:    spec.ReasonStaleReference,
				Detail:        fmt.Sprintf("observation %q expired at %d (eval_time %d)", id, obs.ExpiryTime, opts.EvalTime),
			})
			continue
		}
		roots, err := spec.DerivedRoots(observations, id)
		if err != nil {
			reason := classifyLineageError(err)
			if reason == spec.ReasonMissingDependency {
				report.MissingRefs = append(report.MissingRefs, id)
			} else {
				report.InvalidRefs = append(report.InvalidRefs, id)
			}
			report.RefIssues = append(report.RefIssues, RefIssue{
				ObservationID: id,
				ReasonCode:    reason,
				Detail:        err.Error(),
			})
			continue
		}
		feat := buildObsFeatures(obsByID, obs, roots)
		features = append(features, feat)
		report.ValidRefs = append(report.ValidRefs, id)
		for _, r := range roots {
			derivedRootSet[r] = struct{}{}
		}
	}
	report.DerivedRoots = sortedSetKeys(derivedRootSet)

	if len(features) == 0 {
		return report, nil
	}

	clusters, globalOverlap := clusterFeatures(features, opts)
	report.Clusters = clusters
	report.DistinctRoots = len(clusters)
	report.SharedDependencies = globalOverlap
	for _, c := range clusters {
		rep := pickRepresentative(obsByID, c.ObservationIDs)
		for _, id := range c.ObservationIDs {
			if id != rep {
				report.EchoedRefs = append(report.EchoedRefs, id)
			}
		}
	}
	slices.Sort(report.EchoedRefs)
	report.DuplicateFiltered = len(report.ValidRefs) > report.DistinctRoots
	report.StatisticallyIndependent = report.DistinctRoots >= 2 && !globalOverlap.HasAny()
	return report, nil
}

func indexObservations(observations []spec.Observation) (map[string]spec.Observation, error) {
	obsByID := make(map[string]spec.Observation, len(observations))
	for _, obs := range observations {
		if !spec.IsValidID(obs.ID) {
			return nil, fmt.Errorf("%w: observation id %q", spec.ErrInvalidID, obs.ID)
		}
		if _, dup := obsByID[obs.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate observation id %q", spec.ErrInvalidContract, obs.ID)
		}
		obsByID[obs.ID] = obs
	}
	return obsByID, nil
}

func classifyLineageError(err error) spec.ChallengeReason {
	if errors.Is(err, spec.ErrMissingRoot) {
		return spec.ReasonMissingDependency
	}
	return spec.ReasonLineageBreak
}

func buildObsFeatures(obsByID map[string]spec.Observation, obs spec.Observation, roots []string) *obsFeatures {
	ancestorSet := make(map[string]struct{})
	queue := []string{obs.ID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if _, seen := ancestorSet[cur]; seen {
			continue
		}
		ancestorSet[cur] = struct{}{}
		if curObs, ok := obsByID[cur]; ok {
			for _, pid := range curObs.ParentIDs {
				if _, seen := ancestorSet[pid]; !seen {
					queue = append(queue, pid)
				}
			}
		}
	}

	sharedWith := make(map[string]struct{})
	sharedQueue := make([]string, 0)
	visitedShared := make(map[string]struct{})
	devices := make(map[string]struct{})
	services := make(map[string]struct{})
	modelFamilies := make(map[string]struct{})
	prompts := make(map[string]struct{})
	upstreamDescs := make(map[string]struct{})

	ancestors := sortedSetKeys(ancestorSet)
	for _, aid := range ancestors {
		aObs, ok := obsByID[aid]
		if !ok {
			continue
		}
		addNonEmpty(devices, aObs.Dependencies.Device)
		addNonEmpty(services, aObs.Dependencies.Service)
		addNonEmpty(modelFamilies, aObs.Dependencies.ModelFamily)
		addNonEmpty(prompts, aObs.Dependencies.Prompt)
		addNonEmpty(upstreamDescs, aObs.Dependencies.UpstreamDescription)
		for _, sw := range aObs.Dependencies.SharedWith {
			sharedWith[sw] = struct{}{}
			sharedQueue = append(sharedQueue, sw)
		}
	}

	// Follow transitive SharedWith and ParentIDs edges inside obsByID cleanly.
	for len(sharedQueue) > 0 {
		cur := sharedQueue[0]
		sharedQueue = sharedQueue[1:]
		if _, seen := visitedShared[cur]; seen {
			continue
		}
		visitedShared[cur] = struct{}{}
		target, ok := obsByID[cur]
		if !ok {
			continue
		}
		for _, pid := range target.ParentIDs {
			sharedWith[pid] = struct{}{}
			if _, seen := visitedShared[pid]; !seen {
				sharedQueue = append(sharedQueue, pid)
			}
		}
		for _, sw := range target.Dependencies.SharedWith {
			sharedWith[sw] = struct{}{}
			if _, seen := visitedShared[sw]; !seen {
				sharedQueue = append(sharedQueue, sw)
			}
		}
	}

	rootSet := make(map[string]struct{}, len(roots))
	for _, r := range roots {
		rootSet[r] = struct{}{}
	}
	return &obsFeatures{
		id:            obs.ID,
		obs:           obs,
		roots:         roots,
		rootSet:       rootSet,
		ancestors:     ancestors,
		ancestorSet:   ancestorSet,
		sharedWith:    sharedWith,
		devices:       devices,
		services:      services,
		modelFamilies: modelFamilies,
		prompts:       prompts,
		upstreamDescs: upstreamDescs,
	}
}

func clusterFeatures(features []*obsFeatures, opts DeduplicateOptions) ([]RootCluster, DependencyOverlap) {
	n := len(features)
	parent := make([]int, n)
	for i := range n {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	unite := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			if ra < rb {
				parent[rb] = ra
			} else {
				parent[ra] = rb
			}
		}
	}

	globalAcc := newOverlapAccum()
	pairOverlaps := make([][]DependencyOverlap, n)
	for i := range n {
		pairOverlaps[i] = make([]DependencyOverlap, n)
	}

	for i := range n {
		for j := i + 1; j < n; j++ {
			fi, fj := features[i], features[j]
			ov := computePairOverlap(fi, fj)
			pairOverlaps[i][j] = ov
			globalAcc.add(ov)

			shareRoot := setsIntersect(fi.rootSet, fj.rootSet)
			shareAncestor := setsIntersect(fi.ancestorSet, fj.ancestorSet)
			merge := shareRoot || shareAncestor || ov.HasEchoLink()
			if !merge && opts.StrictDependencies && (len(ov.ModelFamilies) > 0 || len(ov.Prompts) > 0) {
				merge = true
			}
			if merge {
				unite(i, j)
			}
		}
	}

	groupIndices := make(map[int][]int)
	var groupRoots []int
	for i := range n {
		r := find(i)
		if _, seen := groupIndices[r]; !seen {
			groupRoots = append(groupRoots, r)
		}
		groupIndices[r] = append(groupIndices[r], i)
	}
	slices.Sort(groupRoots)

	clusters := make([]RootCluster, 0, len(groupRoots))
	for idx, r := range groupRoots {
		members := groupIndices[r]
		obsIDs := make([]string, 0, len(members))
		rootSet := make(map[string]struct{})
		ancSet := make(map[string]struct{})
		cAcc := newOverlapAccum()

		for _, mi := range members {
			f := features[mi]
			obsIDs = append(obsIDs, f.id)
			for k := range f.rootSet {
				rootSet[k] = struct{}{}
			}
			for k := range f.ancestorSet {
				ancSet[k] = struct{}{}
			}
		}
		for a := 0; a < len(members); a++ {
			for b := a + 1; b < len(members); b++ {
				i, j := members[a], members[b]
				if i > j {
					i, j = j, i
				}
				cAcc.add(pairOverlaps[i][j])
			}
		}
		slices.Sort(obsIDs)
		clusters = append(clusters, RootCluster{
			ClusterID:      fmt.Sprintf("cluster-%d", idx+1),
			ObservationIDs: obsIDs,
			SourceRoots:    sortedSetKeys(rootSet),
			AncestorIDs:    sortedSetKeys(ancSet),
			Dependencies:   cAcc.build(),
		})
	}
	return clusters, globalAcc.build()
}

func computePairOverlap(a, b *obsFeatures) DependencyOverlap {
	var acc overlapAccum
	acc = newOverlapAccum()

	for id := range a.sharedWith {
		if _, ok := b.ancestorSet[id]; ok {
			acc.sharedWith[id] = struct{}{}
		}
		if _, ok := b.sharedWith[id]; ok {
			acc.sharedWith[id] = struct{}{}
		}
	}
	for id := range b.sharedWith {
		if _, ok := a.ancestorSet[id]; ok {
			acc.sharedWith[id] = struct{}{}
		}
	}

	addIntersecting(acc.devices, a.devices, b.devices)
	addIntersecting(acc.services, a.services, b.services)
	addIntersecting(acc.modelFamilies, a.modelFamilies, b.modelFamilies)
	addIntersecting(acc.prompts, a.prompts, b.prompts)
	addIntersecting(acc.upstreamDescs, a.upstreamDescs, b.upstreamDescs)

	// Detect explicit upstream_description provenance references (e.g. "copied-from-obs-t2-main").
	checkUpstreamMentions(acc.upstreamDescs, a.upstreamDescs, b)
	checkUpstreamMentions(acc.upstreamDescs, b.upstreamDescs, a)

	return acc.build()
}

func checkUpstreamMentions(dst map[string]struct{}, descs map[string]struct{}, other *obsFeatures) {
	for desc := range descs {
		matched := false
		for anc := range other.ancestorSet {
			if containsIDMention(desc, anc) {
				matched = true
				break
			}
		}
		if !matched {
			for root := range other.rootSet {
				if containsIDMention(desc, root) {
					matched = true
					break
				}
			}
		}
		if matched {
			dst[desc] = struct{}{}
		}
	}
}

// containsIDMention checks whether id appears inside desc bounded by non-alnum
// delimiters so short IDs (e.g. "obs-1") never match longer IDs (e.g. "obs-10").
func containsIDMention(desc, id string) bool {
	if desc == "" || id == "" {
		return false
	}
	start := 0
	for start <= len(desc)-len(id) {
		idx := strings.Index(desc[start:], id)
		if idx < 0 {
			return false
		}
		pos := start + idx
		leftOK := pos == 0 || !isASCIIAlnum(desc[pos-1])
		end := pos + len(id)
		rightOK := end == len(desc) || !isASCIIAlnum(desc[end])
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
	return false
}

func isASCIIAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func pickRepresentative(obsByID map[string]spec.Observation, ids []string) string {
	best := ids[0]
	bestObs := obsByID[best]
	for _, id := range ids[1:] {
		cand := obsByID[id]
		bestRaw := len(bestObs.ParentIDs) == 0
		candRaw := len(cand.ParentIDs) == 0
		if candRaw != bestRaw {
			if candRaw {
				best = id
				bestObs = cand
			}
			continue
		}
		if cand.AcquisitionTime != bestObs.AcquisitionTime {
			if cand.AcquisitionTime < bestObs.AcquisitionTime {
				best = id
				bestObs = cand
			}
			continue
		}
		if id < best {
			best = id
			bestObs = cand
		}
	}
	return best
}

type overlapAccum struct {
	sharedWith    map[string]struct{}
	devices       map[string]struct{}
	services      map[string]struct{}
	modelFamilies map[string]struct{}
	prompts       map[string]struct{}
	upstreamDescs map[string]struct{}
}

func newOverlapAccum() overlapAccum {
	return overlapAccum{
		sharedWith:    make(map[string]struct{}),
		devices:       make(map[string]struct{}),
		services:      make(map[string]struct{}),
		modelFamilies: make(map[string]struct{}),
		prompts:       make(map[string]struct{}),
		upstreamDescs: make(map[string]struct{}),
	}
}

func (a *overlapAccum) add(ov DependencyOverlap) {
	for _, v := range ov.SharedWith {
		a.sharedWith[v] = struct{}{}
	}
	for _, v := range ov.Devices {
		a.devices[v] = struct{}{}
	}
	for _, v := range ov.Services {
		a.services[v] = struct{}{}
	}
	for _, v := range ov.ModelFamilies {
		a.modelFamilies[v] = struct{}{}
	}
	for _, v := range ov.Prompts {
		a.prompts[v] = struct{}{}
	}
	for _, v := range ov.UpstreamDescriptions {
		a.upstreamDescs[v] = struct{}{}
	}
}

func (a overlapAccum) build() DependencyOverlap {
	return DependencyOverlap{
		SharedWith:           sortedSetKeys(a.sharedWith),
		Devices:              sortedSetKeys(a.devices),
		Services:             sortedSetKeys(a.services),
		ModelFamilies:        sortedSetKeys(a.modelFamilies),
		Prompts:              sortedSetKeys(a.prompts),
		UpstreamDescriptions: sortedSetKeys(a.upstreamDescs),
	}
}

func addNonEmpty(dst map[string]struct{}, v string) {
	if v != "" {
		dst[v] = struct{}{}
	}
}

func addIntersecting(dst, a, b map[string]struct{}) {
	for k := range a {
		if _, ok := b[k]; ok {
			dst[k] = struct{}{}
		}
	}
}

func setsIntersect(a, b map[string]struct{}) bool {
	for k := range a {
		if _, ok := b[k]; ok {
			return true
		}
	}
	return false
}

func sortedSetKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func uniqueSorted(in []string) []string {
	m := make(map[string]struct{}, len(in))
	for _, v := range in {
		m[v] = struct{}{}
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
