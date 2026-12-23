package runtime

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// ScheduleKind identifies a federation pod replacement schedule.
type ScheduleKind string

const (
	ScheduleGracefulDrain           ScheduleKind = "graceful_drain"
	ScheduleRolling                 ScheduleKind = "rolling"
	ScheduleCorrelatedClusterOutage ScheduleKind = "correlated_cluster_outage"
	ScheduleVersionSkew             ScheduleKind = "version_skew"
)

// AllSchedules returns the canonical ordered list of replacement schedules.
func AllSchedules() []ScheduleKind {
	return []ScheduleKind{
		ScheduleGracefulDrain,
		ScheduleRolling,
		ScheduleCorrelatedClusterOutage,
		ScheduleVersionSkew,
	}
}

// InheritanceMode identifies how a replacement pod initializes its state.
type InheritanceMode string

const (
	ModeColdStart            InheritanceMode = "cold_start"
	ModeCleanInherited       InheritanceMode = "clean_inherited"
	ModeStaleReplicaUnfenced InheritanceMode = "stale_replica_unfenced"
	ModeStaleReplicaFenced   InheritanceMode = "stale_replica_fenced"
)

// AllInheritanceModes returns the canonical ordered list of inheritance modes.
func AllInheritanceModes() []InheritanceMode {
	return []InheritanceMode{
		ModeColdStart,
		ModeCleanInherited,
		ModeStaleReplicaUnfenced,
		ModeStaleReplicaFenced,
	}
}

// PodSpec describes a pod registered in a PodFederation.
type PodSpec struct {
	PodID         string
	Card          model.ModelCard
	SchemaVersion string
	GraphVersion  int
}

// PodFederation manages pod availability and diverse quorum selection over a
// lab/resilience/model.ModelDirectory.
type PodFederation struct {
	dir     *model.ModelDirectory
	pods    map[string]PodSpec
	ordered []string
}

// NewPodFederation constructs a PodFederation from pods, failing closed on
// invalid cards or duplicate IDs.
func NewPodFederation(pods ...PodSpec) (*PodFederation, error) {
	cards := make([]model.ModelCard, 0, len(pods))
	byID := make(map[string]PodSpec, len(pods))
	ordered := make([]string, 0, len(pods))
	for _, p := range pods {
		if !spec.IsValidID(p.PodID) {
			return nil, fmt.Errorf("%w: invalid pod id %q", ErrInvalidGraph, p.PodID)
		}
		card := p.Card.Clone()
		card.Identity.ID = p.PodID
		if card.Identity.Name == "" {
			card.Identity.Name = p.PodID
		}
		if err := card.Validate(); err != nil {
			return nil, err
		}
		if _, dup := byID[p.PodID]; dup {
			return nil, fmt.Errorf("%w: %s", model.ErrDuplicateModel, p.PodID)
		}
		p.Card = card
		cards = append(cards, card)
		byID[p.PodID] = p
		ordered = append(ordered, p.PodID)
	}
	dir, err := model.NewModelDirectory(cards...)
	if err != nil {
		return nil, err
	}
	return &PodFederation{
		dir:     dir,
		pods:    byID,
		ordered: ordered,
	}, nil
}

// DisablePod marks podID unavailable in the underlying ModelDirectory.
func (f *PodFederation) DisablePod(podID string) error {
	return f.dir.SetDisabled(podID, true)
}

// EnablePod marks podID available in the underlying ModelDirectory.
func (f *PodFederation) EnablePod(podID string) error {
	return f.dir.SetDisabled(podID, false)
}

// DisableCluster disables every pod whose FailureDomain.HostCluster matches cluster.
func (f *PodFederation) DisableCluster(cluster string) (int, error) {
	disabled := 0
	for _, id := range f.ordered {
		card, err := f.dir.Get(id)
		if err != nil {
			return disabled, err
		}
		if card.Domain.Normalize().HostCluster == cluster {
			if err := f.DisablePod(id); err != nil {
				return disabled, err
			}
			disabled++
		}
	}
	return disabled, nil
}

// SelectActiveQuorum selects quorum pairwise-diverse pods from ModelDirectory,
// wrapping diversity/availability failures with ErrQuorumLost.
func (f *PodFederation) SelectActiveQuorum(req model.ModelRequirement, quorum int) ([]model.ModelCard, error) {
	selected, err := f.dir.SelectDiverseSet(req, quorum)
	if err != nil {
		if errors.Is(err, model.ErrNoDiverseFailureDomain) || errors.Is(err, model.ErrModelNotFound) {
			return nil, fmt.Errorf("%w: %v", ErrQuorumLost, err)
		}
		return nil, err
	}
	return selected, nil
}

// GroundTruthNode defines the true target label and cold-start baseline
// observability for one node in a deterministic runtime evaluation.
type GroundTruthNode struct {
	ID            string  `json:"id"`
	TrueLabel     string  `json:"true_label"`
	ColdEstimate  string  `json:"cold_estimate"`
	ColdHit       bool    `json:"cold_hit"`
	ObservationWt float64 `json:"observation_weight"`
}

// EvalResult records the outcome of evaluating one inheritance mode under a schedule.
type EvalResult struct {
	Schedule              ScheduleKind       `json:"schedule"`
	Mode                  InheritanceMode    `json:"mode"`
	ExecutionMode         spec.ExecutionMode `json:"execution_mode"`
	OriginKind            spec.OriginKind    `json:"origin_kind"`
	ActiveQuorumSize      int                `json:"active_quorum_size"`
	QuorumLost            bool               `json:"quorum_lost"`
	StaleRejections       int                `json:"stale_rejections"`
	VersionSkewRejections int                `json:"version_skew_rejections"`
	DigestMismatches      int                `json:"digest_mismatches"`
	FellBackToColdStart   bool               `json:"fell_back_to_cold_start"`
	Accuracy              float64            `json:"accuracy"`
	WarmupLatencyMs       float64            `json:"warmup_latency_ms"`
	StateDigest           string             `json:"state_digest,omitempty"`
	ErrorCode             string             `json:"error_code,omitempty"`
}

// DefaultFederation builds a 4-pod federation spanning 4 distinct providers,
// endpoints, model families, and 3 host clusters (pods A & B share cluster-alpha
// to model correlated cluster outages, while pods C & D are on independent clusters).
func DefaultFederation() (*PodFederation, error) {
	caps := []model.Capability{
		model.CapabilityText,
		model.CapabilityStructuredJSON,
		model.CapabilityDeterministicSeed,
	}
	pods := []PodSpec{
		{
			PodID:         "pod-alpha-1",
			SchemaVersion: "resilience-v1",
			GraphVersion:  3,
			Card: model.ModelCard{
				Identity:         model.ModelIdentity{ID: "pod-alpha-1", Name: "alpha-1", Version: "1.0"},
				Domain:           model.FailureDomain{Provider: "prov-a", ServiceEndpoint: "https://a1.local", ModelFamily: "fam-a", HostCluster: "cluster-alpha"},
				Capabilities:     caps,
				MaxContextTokens: 32768,
				MaxOutputTokens:  4096,
				CostPer1KTokens:  0.10,
				TypicalLatency:   40 * time.Millisecond,
				Local:            true,
			},
		},
		{
			PodID:         "pod-alpha-2",
			SchemaVersion: "resilience-v1",
			GraphVersion:  3,
			Card: model.ModelCard{
				Identity:         model.ModelIdentity{ID: "pod-alpha-2", Name: "alpha-2", Version: "1.0"},
				Domain:           model.FailureDomain{Provider: "prov-b", ServiceEndpoint: "https://b1.local", ModelFamily: "fam-b", HostCluster: "cluster-alpha"},
				Capabilities:     caps,
				MaxContextTokens: 32768,
				MaxOutputTokens:  4096,
				CostPer1KTokens:  0.12,
				TypicalLatency:   45 * time.Millisecond,
				Local:            true,
			},
		},
		{
			PodID:         "pod-beta-1",
			SchemaVersion: "resilience-v1",
			GraphVersion:  3,
			Card: model.ModelCard{
				Identity:         model.ModelIdentity{ID: "pod-beta-1", Name: "beta-1", Version: "1.0"},
				Domain:           model.FailureDomain{Provider: "prov-c", ServiceEndpoint: "https://c1.local", ModelFamily: "fam-c", HostCluster: "cluster-beta"},
				Capabilities:     caps,
				MaxContextTokens: 32768,
				MaxOutputTokens:  4096,
				CostPer1KTokens:  0.15,
				TypicalLatency:   50 * time.Millisecond,
				Local:            false,
			},
		},
		{
			PodID:         "pod-gamma-1",
			SchemaVersion: "resilience-v1",
			GraphVersion:  3,
			Card: model.ModelCard{
				Identity:         model.ModelIdentity{ID: "pod-gamma-1", Name: "gamma-1", Version: "1.0"},
				Domain:           model.FailureDomain{Provider: "prov-d", ServiceEndpoint: "https://d1.local", ModelFamily: "fam-d", HostCluster: "cluster-gamma"},
				Capabilities:     caps,
				MaxContextTokens: 32768,
				MaxOutputTokens:  4096,
				CostPer1KTokens:  0.18,
				TypicalLatency:   55 * time.Millisecond,
				Local:            false,
			},
		},
	}
	return NewPodFederation(pods...)
}

// DefaultGroundTruth returns a deterministic 8-node evaluation benchmark where
// cold-start local observation alone gets 5/8 (0.625) correct.
func DefaultGroundTruth() []GroundTruthNode {
	return []GroundTruthNode{
		{ID: "node-01", TrueLabel: "cup", ColdEstimate: "cup", ColdHit: true, ObservationWt: 0.45},
		{ID: "node-02", TrueLabel: "book", ColdEstimate: "book", ColdHit: true, ObservationWt: 0.45},
		{ID: "node-03", TrueLabel: "lamp", ColdEstimate: "lamp", ColdHit: true, ObservationWt: 0.45},
		{ID: "node-04", TrueLabel: "chair", ColdEstimate: "chair", ColdHit: true, ObservationWt: 0.45},
		{ID: "node-05", TrueLabel: "phone", ColdEstimate: "phone", ColdHit: true, ObservationWt: 0.45},
		{ID: "node-06", TrueLabel: "keys", ColdEstimate: "unknown", ColdHit: false, ObservationWt: 0.45},
		{ID: "node-07", TrueLabel: "mug", ColdEstimate: "unknown", ColdHit: false, ObservationWt: 0.45},
		{ID: "node-08", TrueLabel: "watch", ColdEstimate: "unknown", ColdHit: false, ObservationWt: 0.45},
	}
}

// BuildCleanGraph builds a sealed, current-version ReplayGraph whose priors
// align with truth (representing a well-warmed outgoing pod).
func BuildCleanGraph(sourcePod string, truth []GroundTruthNode) (ReplayGraph, error) {
	nodes := make([]ReplayNode, 0, len(truth))
	for _, gt := range truth {
		nodes = append(nodes, ReplayNode{
			ID:         gt.ID,
			Label:      gt.TrueLabel,
			Weight:     0.85,
			Confidence: 0.90,
			Freshness:  0.95,
		})
	}
	g := ReplayGraph{
		GraphVersion:  3,
		SchemaVersion: "resilience-v1",
		Epoch:         30,
		SourcePod:     sourcePod,
		Nodes:         nodes,
	}
	return g.Seal()
}

// BuildStaleGraph builds a sealed, outdated-version ReplayGraph (GraphVersion=1)
// whose node beliefs have drifted from current truth.
func BuildStaleGraph(sourcePod string, truth []GroundTruthNode) (ReplayGraph, error) {
	drifted := []string{"box", "pen", "door", "table", "cable", "shoe", "bag", "hat"}
	nodes := make([]ReplayNode, 0, len(truth))
	for i, gt := range truth {
		label := drifted[i%len(drifted)]
		if i < 2 {
			// Only 2 nodes still match; 6 have drifted.
			label = gt.TrueLabel
		}
		nodes = append(nodes, ReplayNode{
			ID:         gt.ID,
			Label:      label,
			Weight:     0.80,
			Confidence: 0.85,
			Freshness:  0.30,
		})
	}
	g := ReplayGraph{
		GraphVersion:  1,
		SchemaVersion: "resilience-v1",
		Epoch:         10,
		SourcePod:     sourcePod,
		Nodes:         nodes,
	}
	return g.Seal()
}

// reconstructColdStart evaluates true cold-start reconstruction using ONLY
// local observations (never ground truth). Both ModeColdStart and fenced
// ErrStale/ErrVersionSkew fallback call this exact function.
func reconstructColdStart(truth []GroundTruthNode) (accuracy float64, warmupMs float64) {
	if len(truth) == 0 {
		return 0, 0
	}
	hits := 0
	for _, gt := range truth {
		if gt.ColdEstimate == gt.TrueLabel {
			hits++
		}
	}
	return float64(hits) / float64(len(truth)), 120.0
}

// evaluateWithGraph combines an inherited ReplayGraph with local observations.
// When a graph node has strong prior weight * confidence exceeding local
// observation weight, the inherited label dominates; otherwise local cold
// observation is used.
func evaluateWithGraph(g ReplayGraph, truth []GroundTruthNode) (accuracy float64, warmupMs float64) {
	if len(truth) == 0 {
		return 0, 0
	}
	byID := make(map[string]ReplayNode, len(g.Nodes))
	for _, n := range g.Nodes {
		byID[n.ID] = n
	}
	hits := 0
	for _, gt := range truth {
		pred := gt.ColdEstimate
		if node, ok := byID[gt.ID]; ok {
			priorScore := node.Weight * node.Confidence
			if priorScore >= gt.ObservationWt {
				pred = node.Label
			}
		}
		if pred == gt.TrueLabel {
			hits++
		}
	}
	return float64(hits) / float64(len(truth)), 28.0
}

// RunSchedule executes one (ScheduleKind, InheritanceMode) experiment over a
// fresh PodFederation and ModelDirectory.
func RunSchedule(schedule ScheduleKind, mode InheritanceMode) (EvalResult, error) {
	fed, err := DefaultFederation()
	if err != nil {
		return EvalResult{}, err
	}
	truth := DefaultGroundTruth()
	cleanGraph, err := BuildCleanGraph("pod-alpha-1", truth)
	if err != nil {
		return EvalResult{}, err
	}
	staleGraph, err := BuildStaleGraph("pod-alpha-1", truth)
	if err != nil {
		return EvalResult{}, err
	}

	req := model.ModelRequirement{
		Capabilities:       []model.Capability{model.CapabilityText, model.CapabilityStructuredJSON},
		RequireJSON:        true,
		RequireSeedSupport: true,
	}

	expectedVersion := cleanGraph.GraphVersion
	expectedSchema := cleanGraph.SchemaVersion
	expectedDigest := cleanGraph.StateDigest
	quorumNeeded := 3

	// Apply federation replacement schedule mutations to ModelDirectory.
	switch schedule {
	case ScheduleGracefulDrain:
		// Outgoing pod-alpha-1 drains cleanly after handing off to pod-beta-1;
		// 3 diverse pods remain (pod-alpha-2, pod-beta-1, pod-gamma-1).
		if err := fed.DisablePod("pod-alpha-1"); err != nil {
			return EvalResult{}, err
		}
	case ScheduleRolling:
		// Rolling replacement of cluster-alpha pods one at a time: disable pod-alpha-1,
		// verify 3-cluster quorum, re-enable pod-alpha-1, then disable pod-alpha-2 so
		// 3 diverse pods (alpha, beta, gamma) remain active at every step.
		if err := fed.DisablePod("pod-alpha-1"); err != nil {
			return EvalResult{}, err
		}
		if _, err := fed.SelectActiveQuorum(req, quorumNeeded); err != nil {
			return EvalResult{}, err
		}
		if err := fed.EnablePod("pod-alpha-1"); err != nil {
			return EvalResult{}, err
		}
		if err := fed.DisablePod("pod-alpha-2"); err != nil {
			return EvalResult{}, err
		}
	case ScheduleCorrelatedClusterOutage:
		// Entire cluster-alpha fails simultaneously (pod-alpha-1 & pod-alpha-2),
		// leaving only 2 pods (cluster-beta, cluster-gamma) < quorum 3 -> ErrQuorumLost.
		if _, err := fed.DisableCluster("cluster-alpha"); err != nil {
			return EvalResult{}, err
		}
	case ScheduleVersionSkew:
		// Replacement pod upgraded to resilience-v2 while outgoing pod emits resilience-v1.
		if err := fed.DisablePod("pod-alpha-1"); err != nil {
			return EvalResult{}, err
		}
		expectedSchema = "resilience-v2"
	default:
		return EvalResult{}, fmt.Errorf("%w: unknown schedule %q", ErrInvalidGraph, schedule)
	}

	res := EvalResult{
		Schedule:      schedule,
		Mode:          mode,
		ExecutionMode: spec.ModeCounterfactualReplay,
		OriginKind:    spec.OriginDeterministic,
	}

	quorum, qErr := fed.SelectActiveQuorum(req, quorumNeeded)
	if qErr != nil {
		if errors.Is(qErr, ErrQuorumLost) {
			res.QuorumLost = true
			res.ErrorCode = "quorum_lost"
			// When quorum is lost, fall back to local cold-start degraded mode.
			acc, lat := reconstructColdStart(truth)
			res.Accuracy = acc
			res.WarmupLatencyMs = lat + 35.0
			res.FellBackToColdStart = true
			return res, nil
		}
		return EvalResult{}, qErr
	}
	res.ActiveQuorumSize = len(quorum)

	switch mode {
	case ModeColdStart:
		acc, lat := reconstructColdStart(truth)
		res.Accuracy = acc
		res.WarmupLatencyMs = lat
	case ModeCleanInherited:
		// Simulate cross-pod handoff: SourcePod changes to outgoing pod,
		// canonical digest excludes SourcePod so FenceCheck succeeds with 0 stale rejections.
		handoff := cleanGraph.Clone()
		handoff.SourcePod = "pod-alpha-1-handoff"
		if err := FenceCheck(handoff, expectedVersion, expectedSchema, expectedDigest); err != nil {
			if errors.Is(err, ErrVersionSkew) {
				res.VersionSkewRejections++
				res.ErrorCode = "version_skew"
			} else if errors.Is(err, ErrStale) {
				res.StaleRejections++
				res.ErrorCode = "stale"
			} else if errors.Is(err, ErrDigestMismatch) {
				res.DigestMismatches++
				res.ErrorCode = "digest_mismatch"
			} else {
				return EvalResult{}, err
			}
			// Fenced rejection falls back to true cold-start reconstruction.
			acc, lat := reconstructColdStart(truth)
			res.Accuracy = acc
			res.WarmupLatencyMs = lat + 6.0
			res.FellBackToColdStart = true
			return res, nil
		}
		acc, lat := evaluateWithGraph(handoff, truth)
		res.Accuracy = acc
		res.WarmupLatencyMs = lat
		res.StateDigest = handoff.StateDigest
	case ModeStaleReplicaUnfenced:
		// Unfenced: skips FenceCheck and applies stale replica directly.
		acc, lat := evaluateWithGraph(staleGraph, truth)
		res.Accuracy = acc
		res.WarmupLatencyMs = lat
		res.StateDigest = staleGraph.StateDigest
	case ModeStaleReplicaFenced:
		// Fenced: runs FenceCheck, rejects stale/skewed replica, and falls back
		// to true cold-start reconstruction (never ground truth).
		if err := FenceCheck(staleGraph, expectedVersion, expectedSchema, expectedDigest); err != nil {
			if errors.Is(err, ErrVersionSkew) {
				res.VersionSkewRejections++
				res.ErrorCode = "version_skew"
			} else if errors.Is(err, ErrStale) {
				res.StaleRejections++
				res.ErrorCode = "stale"
			} else if errors.Is(err, ErrDigestMismatch) {
				res.DigestMismatches++
				res.ErrorCode = "digest_mismatch"
			} else {
				return EvalResult{}, err
			}
			acc, lat := reconstructColdStart(truth)
			res.Accuracy = acc
			res.WarmupLatencyMs = lat + 6.0
			res.FellBackToColdStart = true
			return res, nil
		}
		acc, lat := evaluateWithGraph(staleGraph, truth)
		res.Accuracy = acc
		res.WarmupLatencyMs = lat
		res.StateDigest = staleGraph.StateDigest
	default:
		return EvalResult{}, fmt.Errorf("%w: unknown inheritance mode %q", ErrInvalidGraph, mode)
	}

	if math.IsNaN(res.Accuracy) || math.IsInf(res.Accuracy, 0) {
		return EvalResult{}, fmt.Errorf("%w: non-finite accuracy", ErrInvalidGraph)
	}
	return res, nil
}

// RunScheduleMatrix runs every ScheduleKind across every InheritanceMode in
// deterministic order.
func RunScheduleMatrix() ([]EvalResult, error) {
	schedules := AllSchedules()
	modes := AllInheritanceModes()
	out := make([]EvalResult, 0, len(schedules)*len(modes))
	for _, s := range schedules {
		for _, m := range modes {
			r, err := RunSchedule(s, m)
			if err != nil {
				return nil, err
			}
			out = append(out, r)
		}
	}
	return slices.Clone(out), nil
}
