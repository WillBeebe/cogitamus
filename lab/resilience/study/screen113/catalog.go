package screen113

import (
	"crypto/sha256"
	"fmt"
	"math/rand/v2"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

var expectedCountsByOrder = [5]int{1, 4, 12, 32, 64}

// BuildCatalog enumerates all 113 undirected challenge graphs via
// stats.Enumerate113Graphs(), verifies order counts [1,4,12,32,64]=113,
// verifies exact stats.ReproduceGraph(g.Mask, g.ChallengeEdges) round-tripping
// (including deterministically shuffled edge order), and indexes endpoints and
// 246 edge-addition contrasts.
func BuildCatalog() (Catalog, error) {
	graphs := stats.Enumerate113Graphs()
	if len(graphs) != NumDesigns {
		return Catalog{}, fmt.Errorf("%w: got %d graphs, want %d", ErrCatalogMismatch, len(graphs), NumDesigns)
	}
	counts := stats.GraphCountsByOrder(graphs)
	if counts != expectedCountsByOrder {
		return Catalog{}, fmt.Errorf("%w: counts by order %v != %v", ErrCatalogMismatch, counts, expectedCountsByOrder)
	}

	shuffleSeed := sha256.Sum256([]byte("cogitamus/resilience/study/screen113/catalog-shuffle-v1"))
	rng := rand.New(rand.NewChaCha8(shuffleSeed))

	cat := Catalog{
		Graphs:           graphs,
		CountsByOrder:    counts,
		EdgeAdditions:    stats.EnumerateEdgeAdditions(),
		DesignIndexByID:  make(map[string]int, len(graphs)),
		DesignIndexByKey: make(map[uint16]int, len(graphs)),
		Private4Index:    -1,
		Complete4Index:   -1,
	}
	for i := range cat.PrivateEndpoints {
		cat.PrivateEndpoints[i] = -1
		cat.OverlapEndpoints[i] = -1
	}

	for i, g := range graphs {
		if _, dup := cat.DesignIndexByID[g.DesignID]; dup {
			return Catalog{}, fmt.Errorf("%w: duplicate DesignID %q", ErrCatalogMismatch, g.DesignID)
		}
		key := designKey(g.Mask, g.EdgeBitmask)
		if _, dup := cat.DesignIndexByKey[key]; dup {
			return Catalog{}, fmt.Errorf("%w: duplicate (mask, edgeBitmask) %#x", ErrCatalogMismatch, key)
		}

		// Verify canonical reproduction.
		repro, err := stats.ReproduceGraph(g.Mask, g.ChallengeEdges)
		if err != nil {
			return Catalog{}, fmt.Errorf("%w: ReproduceGraph(%s): %v", ErrCatalogMismatch, g.DesignID, err)
		}
		if repro.DesignID != g.DesignID || repro.CanonicalDigest != g.CanonicalDigest ||
			repro.EdgeBitmask != g.EdgeBitmask || !slices.Equal(repro.ChallengeEdges, g.ChallengeEdges) {
			return Catalog{}, fmt.Errorf("%w: ReproduceGraph(%s) mismatch: got (%s,%s) want (%s,%s)",
				ErrCatalogMismatch, g.DesignID, repro.DesignID, repro.CanonicalDigest, g.DesignID, g.CanonicalDigest)
		}

		// Verify edge-order invariance via deterministic ChaCha8 shuffle.
		if len(g.ChallengeEdges) > 1 {
			shuffled := slices.Clone(g.ChallengeEdges)
			rng.Shuffle(len(shuffled), func(a, b int) {
				shuffled[a], shuffled[b] = shuffled[b], shuffled[a]
			})
			reproShuf, err := stats.ReproduceGraph(g.Mask, shuffled)
			if err != nil {
				return Catalog{}, fmt.Errorf("%w: shuffled ReproduceGraph(%s): %v", ErrCatalogMismatch, g.DesignID, err)
			}
			if reproShuf.DesignID != g.DesignID || reproShuf.CanonicalDigest != g.CanonicalDigest {
				return Catalog{}, fmt.Errorf("%w: shuffled edge order changed digest/ID for %s", ErrCatalogMismatch, g.DesignID)
			}
		}

		cat.DesignIndexByID[g.DesignID] = i
		cat.DesignIndexByKey[key] = i

		mIdx := stats.MaskIndex(g.Mask)
		if g.IsPrivateEndpoint {
			cat.PrivateEndpoints[mIdx] = i
		}
		if g.IsOverlapEndpoint {
			cat.OverlapEndpoints[mIdx] = i
		}
		if g.ActiveCount == 4 {
			cat.All4ControlIndices = append(cat.All4ControlIndices, i)
			switch g.EdgeCount {
			case 0:
				cat.Private4Index = i
			case 1:
				cat.OneEdge4Indices = append(cat.OneEdge4Indices, i)
			case 6:
				cat.Complete4Index = i
			}
			if g.EdgeCount >= 1 && g.EdgeCount <= 5 {
				cat.Sparse4Indices = append(cat.Sparse4Indices, i)
			}
		}
	}

	if cat.Private4Index < 0 || cat.Complete4Index < 0 ||
		len(cat.OneEdge4Indices) != NumEdgePairs || len(cat.Sparse4Indices) != 62 ||
		len(cat.All4ControlIndices) != 64 {
		return Catalog{}, fmt.Errorf("%w: unexpected 4-control counts (all=%d one=%d sparse=%d priv=%d comp=%d)",
			ErrCatalogMismatch, len(cat.All4ControlIndices), len(cat.OneEdge4Indices), len(cat.Sparse4Indices),
			cat.Private4Index, cat.Complete4Index)
	}
	for mIdx := range stats.MaskCount {
		if cat.PrivateEndpoints[mIdx] < 0 {
			return Catalog{}, fmt.Errorf("%w: missing private endpoint for mask index %d", ErrCatalogMismatch, mIdx)
		}
		if mIdx != 0 && mIdx != 1 && mIdx != 2 && mIdx != 4 && mIdx != 8 && cat.OverlapEndpoints[mIdx] < 0 {
			return Catalog{}, fmt.Errorf("%w: missing overlap endpoint for mask index %d", ErrCatalogMismatch, mIdx)
		}
		// For empty/singleton masks, IsOverlapEndpoint is false in stats, so map overlap endpoint to private 0-edge graph.
		if cat.OverlapEndpoints[mIdx] < 0 {
			cat.OverlapEndpoints[mIdx] = cat.PrivateEndpoints[mIdx]
		}
	}

	return cat, nil
}

func designKey(mask spec.ControlMask, edgeBitmask uint8) uint16 {
	return (uint16(stats.MaskIndex(mask)) << 8) | uint16(edgeBitmask)
}

// InducedDesignIndex returns the index in cat.Graphs of the subgraph induced by
// keeping only edges in base4EdgeBitmask whose both endpoints lie in subMask.
func (c Catalog) InducedDesignIndex(base4EdgeBitmask uint8, subMask spec.ControlMask) (int, error) {
	var eligible uint8
	for _, pairIdx := range stats.EligiblePairIndices(subMask) {
		eligible |= 1 << pairIdx
	}
	inducedBits := base4EdgeBitmask & eligible
	idx, ok := c.DesignIndexByKey[designKey(subMask, inducedBits)]
	if !ok {
		return -1, fmt.Errorf("%w: missing induced design for mask=%s edgeBitmask=0x%02x",
			ErrCatalogMismatch, subMask.MaskCode(), inducedBits)
	}
	return idx, nil
}
