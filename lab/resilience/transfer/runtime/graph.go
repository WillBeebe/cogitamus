// Package runtime implements Pkg 12 runtime federation replacement schedules,
// canonical SHA-256 replay graph fencing, and constructive reverse-transfer
// tests over lab/resilience/model and lab/resilience/spec.
package runtime

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

var (
	// ErrInvalidGraph indicates a malformed or non-finite ReplayGraph.
	ErrInvalidGraph = errors.New("runtime: invalid replay graph")
	// ErrStale indicates an inherited graph failed version or canonical digest fencing.
	ErrStale = errors.New("runtime: stale replay graph")
	// ErrVersionSkew indicates an inherited graph schema version mismatches the active pod.
	ErrVersionSkew = errors.New("runtime: schema version skew")
	// ErrQuorumLost indicates the federation cannot form a diverse active quorum.
	ErrQuorumLost = errors.New("runtime: diverse federation quorum lost")
	// ErrDigestMismatch indicates a graph's declared StateDigest disagrees with its canonical digest.
	ErrDigestMismatch = errors.New("runtime: state digest mismatch")
)

// ReplayNode represents one bounded prior entry in a canonical replay graph.
type ReplayNode struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	Weight     float64 `json:"weight"`
	Confidence float64 `json:"confidence"`
	Freshness  float64 `json:"freshness"`
}

// Validate checks that n has valid identifiers and finite bounded metrics.
func (n ReplayNode) Validate() error {
	if !spec.IsValidID(n.ID) {
		return fmt.Errorf("%w: invalid node id %q", ErrInvalidGraph, n.ID)
	}
	if !spec.IsValidLabel(n.Label) {
		return fmt.Errorf("%w: invalid node label %q", ErrInvalidGraph, n.Label)
	}
	if math.IsNaN(n.Weight) || math.IsInf(n.Weight, 0) || n.Weight < 0 {
		return fmt.Errorf("%w: node %q weight must be finite and >= 0", ErrInvalidGraph, n.ID)
	}
	if math.IsNaN(n.Confidence) || math.IsInf(n.Confidence, 0) || n.Confidence < 0 || n.Confidence > 1 {
		return fmt.Errorf("%w: node %q confidence must be finite in [0,1]", ErrInvalidGraph, n.ID)
	}
	if math.IsNaN(n.Freshness) || math.IsInf(n.Freshness, 0) || n.Freshness < 0 || n.Freshness > 1 {
		return fmt.Errorf("%w: node %q freshness must be finite in [0,1]", ErrInvalidGraph, n.ID)
	}
	return nil
}

// ReplayGraph is a portable, version-fenced state snapshot transferred between pods.
// SourcePod is transport metadata and is intentionally excluded from CanonicalDigest
// so clean cross-pod handoffs preserve identical canonical state digests.
type ReplayGraph struct {
	GraphVersion  int          `json:"graph_version"`
	SchemaVersion string       `json:"schema_version"`
	Epoch         int          `json:"epoch"`
	SourcePod     string       `json:"source_pod,omitempty"`
	Nodes         []ReplayNode `json:"nodes"`
	StateDigest   string       `json:"state_digest,omitempty"`
}

// canonicalGraphPayload excludes transport SourcePod and derived StateDigest.
type canonicalGraphPayload struct {
	GraphVersion  int          `json:"graph_version"`
	SchemaVersion string       `json:"schema_version"`
	Epoch         int          `json:"epoch"`
	Nodes         []ReplayNode `json:"nodes"`
}

// Clone returns a deep copy of g.
func (g ReplayGraph) Clone() ReplayGraph {
	cp := g
	cp.Nodes = slices.Clone(g.Nodes)
	return cp
}

// Validate checks all graph fields, node invariants, and StateDigest format.
func (g ReplayGraph) Validate() error {
	if g.GraphVersion < 1 {
		return fmt.Errorf("%w: graph_version must be >= 1, got %d", ErrInvalidGraph, g.GraphVersion)
	}
	if !spec.IsValidLabel(strings.TrimSpace(g.SchemaVersion)) {
		return fmt.Errorf("%w: invalid schema_version %q", ErrInvalidGraph, g.SchemaVersion)
	}
	if g.Epoch < 0 {
		return fmt.Errorf("%w: epoch must be >= 0, got %d", ErrInvalidGraph, g.Epoch)
	}
	if len(g.Nodes) == 0 {
		return fmt.Errorf("%w: nodes must be non-empty", ErrInvalidGraph)
	}
	seen := make(map[string]struct{}, len(g.Nodes))
	for _, node := range g.Nodes {
		if err := node.Validate(); err != nil {
			return err
		}
		if _, dup := seen[node.ID]; dup {
			return fmt.Errorf("%w: duplicate node id %q", ErrInvalidGraph, node.ID)
		}
		seen[node.ID] = struct{}{}
	}
	if strings.TrimSpace(g.StateDigest) != "" {
		if _, err := model.NormalizeSHA256(g.StateDigest); err != nil {
			return fmt.Errorf("%w: invalid state_digest: %v", ErrInvalidGraph, err)
		}
	}
	return nil
}

// CanonicalDigest computes the deterministic SHA-256 digest of g excluding
// transport metadata (SourcePod) and derived StateDigest.
func (g ReplayGraph) CanonicalDigest() (string, error) {
	if err := g.Validate(); err != nil {
		return "", err
	}
	nodes := slices.Clone(g.Nodes)
	slices.SortFunc(nodes, func(a, b ReplayNode) int {
		return cmp.Compare(a.ID, b.ID)
	})
	payload := canonicalGraphPayload{
		GraphVersion:  g.GraphVersion,
		SchemaVersion: strings.TrimSpace(g.SchemaVersion),
		Epoch:         g.Epoch,
		Nodes:         nodes,
	}
	return spec.CanonicalDigest(payload)
}

// Seal validates g, sorts its nodes deterministically, and populates StateDigest.
func (g ReplayGraph) Seal() (ReplayGraph, error) {
	digest, err := g.CanonicalDigest()
	if err != nil {
		return ReplayGraph{}, err
	}
	out := g.Clone()
	out.SchemaVersion = strings.TrimSpace(out.SchemaVersion)
	slices.SortFunc(out.Nodes, func(a, b ReplayNode) int {
		return cmp.Compare(a.ID, b.ID)
	})
	out.StateDigest = digest
	return out, nil
}

// FenceCheck verifies that incoming satisfies schema, version, and canonical
// SHA-256 state digest fencing against the active federation expectations.
func FenceCheck(incoming ReplayGraph, expectedVersion int, expectedSchema string, expectedDigest string) error {
	if err := incoming.Validate(); err != nil {
		return err
	}
	wantSchema := strings.TrimSpace(expectedSchema)
	if !spec.IsValidLabel(wantSchema) {
		return fmt.Errorf("%w: invalid expected schema %q", ErrInvalidGraph, expectedSchema)
	}
	if strings.TrimSpace(incoming.SchemaVersion) != wantSchema {
		return fmt.Errorf("%w: got %q want %q", ErrVersionSkew, incoming.SchemaVersion, wantSchema)
	}
	if incoming.GraphVersion < expectedVersion {
		return fmt.Errorf("%w: graph_version %d < expected %d", ErrStale, incoming.GraphVersion, expectedVersion)
	}
	computed, err := incoming.CanonicalDigest()
	if err != nil {
		return err
	}
	computedNorm, err := model.NormalizeSHA256(computed)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidGraph, err)
	}
	if strings.TrimSpace(incoming.StateDigest) != "" {
		declared, err := model.NormalizeSHA256(incoming.StateDigest)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidGraph, err)
		}
		if declared != computedNorm {
			return fmt.Errorf("%w: declared %s != computed %s", ErrDigestMismatch, declared, computedNorm)
		}
	}
	if strings.TrimSpace(expectedDigest) != "" {
		wantDigest, err := model.NormalizeSHA256(expectedDigest)
		if err != nil {
			return fmt.Errorf("%w: invalid expected digest: %v", ErrInvalidGraph, err)
		}
		if computedNorm != wantDigest {
			return fmt.Errorf("%w: canonical digest %s != expected %s", ErrStale, computedNorm, wantDigest)
		}
	}
	return nil
}
