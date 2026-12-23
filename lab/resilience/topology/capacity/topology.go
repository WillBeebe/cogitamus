// Package capacity implements Cogitamus Pkg 07 Trefoil topology verification,
// dual-home control overlap across failure domains (Experiment A),
// capacity-limited packet delivery replay with multi-blocker diagnosis
// (Experiment B), capability minimal-cut discovery, and explicit supported-answer
// counterexamples (Experiment C).
//
// It depends solely on the Go standard library and existing lab/resilience
// packages, uses zero global math/rand, and keeps evaluator ground truth
// separated from worker/simulation inputs.
package capacity

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// StudySchema identifies the canonical Pkg 07 topology/capacity study schema.
	StudySchema = "resilience-topology-capacity-v1"

	// TrefoilVertices is the vertex count of the 3-neighborhood Trefoil graph.
	TrefoilVertices = 18

	// TrefoilEdges is the undirected edge count of the 3-neighborhood Trefoil graph.
	TrefoilEdges = 45

	// TrefoilDegree is the uniform vertex degree of the 18-slot Trefoil graph.
	TrefoilDegree = 5

	// TrefoilTriangles is the exact triangle count across the three octahedra.
	TrefoilTriangles = 24

	// TrefoilLossSubsetsThrough4 is C(18,1)+C(18,2)+C(18,3)+C(18,4) = 4047.
	TrefoilLossSubsetsThrough4 = 4047
)

var (
	// ErrInvalidTopology reports a malformed topology, link, vertex, or dependency specification.
	ErrInvalidTopology = errors.New("capacity: invalid topology")

	// ErrInvalidConfig reports invalid experiment, placement, or simulation parameters.
	ErrInvalidConfig = errors.New("capacity: invalid configuration")

	// ErrCapacityExceeded reports slot or link capacity invariants being violated.
	ErrCapacityExceeded = errors.New("capacity: capacity invariant exceeded")
)

// NeighborhoodID names one neighborhood in the Trefoil layout (X, Y, Z).
type NeighborhoodID string

const (
	NeighborhoodX NeighborhoodID = "X"
	NeighborhoodY NeighborhoodID = "Y"
	NeighborhoodZ NeighborhoodID = "Z"
)

var trefoilNeighborhoods = []NeighborhoodID{NeighborhoodX, NeighborhoodY, NeighborhoodZ}

// Neighborhoods returns an independent copy of the three Trefoil neighborhoods (X, Y, Z).
func Neighborhoods() []NeighborhoodID {
	return slices.Clone(trefoilNeighborhoods)
}

// Valid reports whether n is a non-empty neighborhood identifier.
func (n NeighborhoodID) Valid() bool {
	return strings.TrimSpace(string(n)) != ""
}

// Capability identifies a required architectural capability in a neighborhood or federation.
type Capability string

const (
	CapPrimaryObserver   Capability = "primary_observer"
	CapAlternateObserver Capability = "alternate_observer"
	CapControlD          Capability = "control_D"
	CapControlN          Capability = "control_N"
	CapControlL          Capability = "control_L"
	CapControlC          Capability = "control_C"
	CapResolver          Capability = "resolver"
	CapMemoryReplica     Capability = "memory_replica"
	CapAuthority         Capability = "authority"
	CapSupportedAnswer   Capability = "supported_answer"
)

var baseCapabilities = []Capability{
	CapPrimaryObserver,
	CapAlternateObserver,
	CapControlD,
	CapControlN,
	CapControlL,
	CapControlC,
	CapResolver,
	CapMemoryReplica,
	CapAuthority,
}

var allCapabilities = []Capability{
	CapPrimaryObserver,
	CapAlternateObserver,
	CapControlD,
	CapControlN,
	CapControlL,
	CapControlC,
	CapResolver,
	CapMemoryReplica,
	CapAuthority,
	CapSupportedAnswer,
}

// AllBaseCapabilities returns the nine individual capabilities in canonical order.
func AllBaseCapabilities() []Capability {
	return slices.Clone(baseCapabilities)
}

// AllCapabilities returns all nine individual capabilities plus CapSupportedAnswer.
func AllCapabilities() []Capability {
	return slices.Clone(allCapabilities)
}

// Valid reports whether c is a defined Capability token.
func (c Capability) Valid() bool {
	return slices.Contains(allCapabilities, c)
}

// RoleToCapability maps a switch role (D, N, L, C) to its Capability token.
func RoleToCapability(role spec.SwitchRole) (Capability, bool) {
	switch role {
	case spec.SwitchDepth:
		return CapControlD, true
	case spec.SwitchNoise:
		return CapControlN, true
	case spec.SwitchLateral:
		return CapControlL, true
	case spec.SwitchThreeSixty:
		return CapControlC, true
	default:
		return "", false
	}
}

// DependencyKind classifies a shared physical failure-domain dependency.
type DependencyKind string

const (
	DepDevice    DependencyKind = "device"
	DepService   DependencyKind = "service"
	DepHost      DependencyKind = "host"
	DepPower     DependencyKind = "power"
	DepClock     DependencyKind = "clock"
	DepReplica   DependencyKind = "replica"
	DepAuthority DependencyKind = "authority"
	DepNetwork   DependencyKind = "network"
)

// Valid reports whether k is a supported physical dependency kind.
func (k DependencyKind) Valid() bool {
	switch k {
	case DepDevice, DepService, DepHost, DepPower, DepClock, DepReplica, DepAuthority, DepNetwork:
		return true
	default:
		return false
	}
}

// PhysicalDependency describes a physical failure-domain resource (camera,
// vision/model service, host, power domain, replica store, or authority issuer).
// Losing a dependency takes out every vertex or capability bound to it.
type PhysicalDependency struct {
	ID       string         `json:"id"`
	Kind     DependencyKind `json:"kind"`
	Domain   string         `json:"domain"`
	Label    string         `json:"label"`
	UnitCost float64        `json:"unit_cost"`
}

// Validate verifies PhysicalDependency identifiers and non-negative cost.
func (d PhysicalDependency) Validate() error {
	if !spec.IsValidID(d.ID) {
		return fmt.Errorf("%w: invalid dependency id %q", ErrInvalidTopology, d.ID)
	}
	if !d.Kind.Valid() {
		return fmt.Errorf("%w: invalid dependency kind %q on %q", ErrInvalidTopology, d.Kind, d.ID)
	}
	if math.IsNaN(d.UnitCost) || math.IsInf(d.UnitCost, 0) || d.UnitCost < 0 {
		return fmt.Errorf("%w: invalid unit cost %v on dependency %q", ErrInvalidTopology, d.UnitCost, d.ID)
	}
	return nil
}

// LinkPlane selects which packet traffic classes may traverse a link.
type LinkPlane string

const (
	PlaneShared   LinkPlane = "shared"
	PlaneEvidence LinkPlane = "evidence"
	PlaneMemory   LinkPlane = "memory"
	PlaneControl  LinkPlane = "control"
)

// Valid reports whether p is a defined link traffic plane.
func (p LinkPlane) Valid() bool {
	switch p {
	case PlaneShared, PlaneEvidence, PlaneMemory, PlaneControl:
		return true
	default:
		return false
	}
}

// PacketKind identifies the traffic class of a packet in Experiment B.
type PacketKind string

const (
	PacketEvidence         PacketKind = "evidence"
	PacketReplica          PacketKind = "replica"
	PacketControlChallenge PacketKind = "control_challenge"
	PacketAuthority        PacketKind = "authority"
)

// Valid reports whether k is a supported packet traffic class.
func (k PacketKind) Valid() bool {
	switch k {
	case PacketEvidence, PacketReplica, PacketControlChallenge, PacketAuthority:
		return true
	default:
		return false
	}
}

// Allows reports whether plane p permits packet kind k.
func (p LinkPlane) Allows(k PacketKind) bool {
	switch p {
	case PlaneShared:
		return k.Valid()
	case PlaneEvidence:
		return k == PacketEvidence || k == PacketControlChallenge || k == PacketAuthority
	case PlaneMemory:
		return k == PacketReplica
	case PlaneControl:
		return k == PacketControlChallenge
	default:
		return false
	}
}

// VertexSpec defines one physical slot vertex in a topology across all six
// orthogonal resilience layers (physical deps, comm, controls, memory, authority).
type VertexSpec struct {
	ID              string                  `json:"id"`
	Neighborhood    NeighborhoodID          `json:"neighborhood"`
	LocalIndex      int                     `json:"local_index"`
	Capabilities    []Capability            `json:"capabilities,omitempty"`
	ControlHomes    []spec.SwitchRole       `json:"control_homes,omitempty"`
	SlotCapacity    int                     `json:"slot_capacity"`
	Dependencies    []string                `json:"dependencies,omitempty"`
	CapabilityDeps  map[Capability][]string `json:"capability_deps,omitempty"`
	AuthorityScopes []string                `json:"authority_scopes,omitempty"`
	ResolverScopes  []string                `json:"resolver_scopes,omitempty"`
	LocalSnapshots  []string                `json:"local_snapshots,omitempty"`
	Offline         bool                    `json:"offline,omitempty"`
}

// Clone returns a deep copy of v.
func (v VertexSpec) Clone() VertexSpec {
	cp := v
	cp.Capabilities = slices.Clone(v.Capabilities)
	cp.ControlHomes = slices.Clone(v.ControlHomes)
	cp.Dependencies = slices.Clone(v.Dependencies)
	cp.AuthorityScopes = slices.Clone(v.AuthorityScopes)
	cp.ResolverScopes = slices.Clone(v.ResolverScopes)
	cp.LocalSnapshots = slices.Clone(v.LocalSnapshots)
	if v.CapabilityDeps != nil {
		cp.CapabilityDeps = make(map[Capability][]string, len(v.CapabilityDeps))
		for k, deps := range v.CapabilityDeps {
			cp.CapabilityDeps[k] = slices.Clone(deps)
		}
	}
	return cp
}

// HasCapability reports whether v declares capability c.
func (v VertexSpec) HasCapability(c Capability) bool {
	return slices.Contains(v.Capabilities, c)
}

// LinkSpec defines one communication link with finite bandwidth, latency, and queue depth.
type LinkSpec struct {
	ID                    string    `json:"id"`
	From                  string    `json:"from"`
	To                    string    `json:"to"`
	BandwidthBytesPerTick int       `json:"bandwidth_bytes_per_tick"`
	LatencyTicks          int       `json:"latency_ticks"`
	QueueCapacityBytes    int       `json:"queue_capacity_bytes"`
	Plane                 LinkPlane `json:"plane"`
	Bidirectional         bool      `json:"bidirectional"`
}

// TopologySpec models the physical vertices, communication links, and shared
// physical dependencies of a Cogitamus neighborhood or federation.
type TopologySpec struct {
	Name         string               `json:"name"`
	Vertices     []VertexSpec         `json:"vertices"`
	Links        []LinkSpec           `json:"links"`
	Dependencies []PhysicalDependency `json:"dependencies,omitempty"`
}

// Clone returns a deep copy of t.
func (t TopologySpec) Clone() TopologySpec {
	cp := t
	cp.Vertices = make([]VertexSpec, len(t.Vertices))
	for i, v := range t.Vertices {
		cp.Vertices[i] = v.Clone()
	}
	cp.Links = slices.Clone(t.Links)
	cp.Dependencies = slices.Clone(t.Dependencies)
	return cp
}

// Validate checks vertex uniqueness, slot capacity limits, link endpoints,
// positive bandwidth/latency, non-negative queue depth, and dependency integrity.
func (t TopologySpec) Validate() error {
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("%w: topology name must be non-empty", ErrInvalidTopology)
	}
	if len(t.Vertices) == 0 {
		return fmt.Errorf("%w: topology %q has zero vertices", ErrInvalidTopology, t.Name)
	}
	depMap := make(map[string]PhysicalDependency, len(t.Dependencies))
	for _, d := range t.Dependencies {
		if err := d.Validate(); err != nil {
			return err
		}
		if _, dup := depMap[d.ID]; dup {
			return fmt.Errorf("%w: duplicate dependency id %q", ErrInvalidTopology, d.ID)
		}
		depMap[d.ID] = d
	}

	vertexSet := make(map[string]struct{}, len(t.Vertices))
	for _, v := range t.Vertices {
		if !spec.IsValidID(v.ID) {
			return fmt.Errorf("%w: invalid vertex id %q", ErrInvalidTopology, v.ID)
		}
		if _, dup := vertexSet[v.ID]; dup {
			return fmt.Errorf("%w: duplicate vertex id %q", ErrInvalidTopology, v.ID)
		}
		if v.SlotCapacity < 0 {
			return fmt.Errorf("%w: negative slot_capacity %d on vertex %q", ErrCapacityExceeded, v.SlotCapacity, v.ID)
		}
		if v.SlotCapacity > 0 && len(v.ControlHomes) > v.SlotCapacity {
			return fmt.Errorf("%w: vertex %q hosts %d controls > slot_capacity %d", ErrCapacityExceeded, v.ID, len(v.ControlHomes), v.SlotCapacity)
		}
		for _, r := range v.ControlHomes {
			if !r.Valid() {
				return fmt.Errorf("%w: invalid control role %q on vertex %q", ErrInvalidTopology, r, v.ID)
			}
		}
		for _, depID := range v.Dependencies {
			if _, ok := depMap[depID]; !ok {
				return fmt.Errorf("%w: vertex %q references unknown dependency %q", ErrInvalidTopology, v.ID, depID)
			}
		}
		for _, deps := range v.CapabilityDeps {
			for _, depID := range deps {
				if _, ok := depMap[depID]; !ok {
					return fmt.Errorf("%w: vertex %q capability_deps references unknown dependency %q", ErrInvalidTopology, v.ID, depID)
				}
			}
		}
		vertexSet[v.ID] = struct{}{}
	}

	linkSet := make(map[string]struct{}, len(t.Links))
	for _, l := range t.Links {
		if !spec.IsValidID(l.ID) {
			return fmt.Errorf("%w: invalid link id %q", ErrInvalidTopology, l.ID)
		}
		if _, dup := linkSet[l.ID]; dup {
			return fmt.Errorf("%w: duplicate link id %q", ErrInvalidTopology, l.ID)
		}
		if l.From == l.To {
			return fmt.Errorf("%w: self-loop link %q (%s -> %s)", ErrInvalidTopology, l.ID, l.From, l.To)
		}
		if _, ok := vertexSet[l.From]; !ok {
			return fmt.Errorf("%w: link %q references unknown from vertex %q", ErrInvalidTopology, l.ID, l.From)
		}
		if _, ok := vertexSet[l.To]; !ok {
			return fmt.Errorf("%w: link %q references unknown to vertex %q", ErrInvalidTopology, l.ID, l.To)
		}
		if l.BandwidthBytesPerTick <= 0 {
			return fmt.Errorf("%w: link %q bandwidth_bytes_per_tick=%d must be > 0", ErrInvalidTopology, l.ID, l.BandwidthBytesPerTick)
		}
		if l.LatencyTicks <= 0 {
			return fmt.Errorf("%w: link %q latency_ticks=%d must be > 0", ErrInvalidTopology, l.ID, l.LatencyTicks)
		}
		if l.QueueCapacityBytes < 0 {
			return fmt.Errorf("%w: link %q queue_capacity_bytes=%d must be >= 0", ErrInvalidTopology, l.ID, l.QueueCapacityBytes)
		}
		plane := l.Plane
		if plane == "" {
			plane = PlaneShared
		}
		if !plane.Valid() {
			return fmt.Errorf("%w: link %q invalid plane %q", ErrInvalidTopology, l.ID, l.Plane)
		}
		linkSet[l.ID] = struct{}{}
	}
	return nil
}

// AggregateBandwidthBytesPerTick returns the sum of BandwidthBytesPerTick across all links.
func (t TopologySpec) AggregateBandwidthBytesPerTick() int {
	total := 0
	for _, l := range t.Links {
		total += l.BandwidthBytesPerTick
	}
	return total
}

// AggregateQueueCapacityBytes returns the sum of QueueCapacityBytes across all links.
func (t TopologySpec) AggregateQueueCapacityBytes() int {
	total := 0
	for _, l := range t.Links {
		total += l.QueueCapacityBytes
	}
	return total
}

type edgePairIdx struct{ a, b int }

// BuildSixSlotTopology builds one of the 6-slot reference topologies ("star",
// "ring", "octahedron", "complete") per architecture.md. When totalCapacity > 0,
// link bandwidths are normalized so every topology has equal total link capacity.
func BuildSixSlotTopology(kind string, totalCapacity int) (TopologySpec, error) {
	var pairs []edgePairIdx
	switch kind {
	case "star":
		for i := 1; i < 6; i++ {
			pairs = append(pairs, edgePairIdx{0, i})
		}
	case "ring":
		for i := range 6 {
			pairs = append(pairs, edgePairIdx{i, (i + 1) % 6})
		}
	case "octahedron":
		pairs = octahedronPairs()
	case "complete":
		for i := range 6 {
			for j := i + 1; j < 6; j++ {
				pairs = append(pairs, edgePairIdx{i, j})
			}
		}
	default:
		return TopologySpec{}, fmt.Errorf("%w: unknown 6-slot topology kind %q", ErrInvalidTopology, kind)
	}

	if totalCapacity < 0 {
		return TopologySpec{}, fmt.Errorf("%w: totalCapacity=%d must be >= 0", ErrInvalidConfig, totalCapacity)
	}
	bwPerLink := 256
	if totalCapacity > 0 {
		if totalCapacity < len(pairs) {
			return TopologySpec{}, fmt.Errorf("%w: totalCapacity %d < edge count %d", ErrCapacityExceeded, totalCapacity, len(pairs))
		}
		bwPerLink = totalCapacity / len(pairs)
	}

	vertices := make([]VertexSpec, 6)
	for i := range 6 {
		vertices[i] = VertexSpec{
			ID:           fmt.Sprintf("S%d", i),
			Neighborhood: NeighborhoodX,
			LocalIndex:   i,
			SlotCapacity: 1,
		}
	}
	links := make([]LinkSpec, 0, len(pairs))
	rem := 0
	if totalCapacity > 0 {
		rem = totalCapacity % len(pairs)
	}
	for idx, p := range pairs {
		bw := bwPerLink
		if idx < rem {
			bw++
		}
		links = append(links, LinkSpec{
			ID:                    fmt.Sprintf("e-%s-%d-%d", kind, p.a, p.b),
			From:                  vertices[p.a].ID,
			To:                    vertices[p.b].ID,
			BandwidthBytesPerTick: bw,
			LatencyTicks:          1,
			QueueCapacityBytes:    2048,
			Plane:                 PlaneShared,
			Bidirectional:         true,
		})
	}
	topo := TopologySpec{
		Name:     "six-slot-" + kind,
		Vertices: vertices,
		Links:    links,
	}
	if err := topo.Validate(); err != nil {
		return TopologySpec{}, err
	}
	return topo, nil
}

func octahedronPairs() []edgePairIdx {
	var pairs []edgePairIdx
	for i := range 6 {
		for j := i + 1; j < 6; j++ {
			if (i == 0 && j == 1) || (i == 2 && j == 3) || (i == 4 && j == 5) {
				continue
			}
			pairs = append(pairs, edgePairIdx{i, j})
		}
	}
	return pairs
}

// BuildTrefoil18Topology builds the 18-slot Trefoil topology from architecture.md:
// three 6-vertex octahedra X, Y, Z plus 9 cross-neighborhood bridge links
// X[i]-Y[i+3], Y[i]-Z[i+3], Z[i]-X[i+3] for i in {0, 1, 2}.
// This yields 18 vertices, 45 undirected links, uniform degree 5, and 24 triangles.
func BuildTrefoil18Topology(bwPerLink, latencyTicks, queueCapBytes int) (TopologySpec, error) {
	if bwPerLink <= 0 || latencyTicks <= 0 || queueCapBytes < 0 {
		return TopologySpec{}, fmt.Errorf("%w: invalid trefoil link params bw=%d lat=%d q=%d", ErrInvalidConfig, bwPerLink, latencyTicks, queueCapBytes)
	}

	vertices := make([]VertexSpec, 0, TrefoilVertices)
	for _, n := range trefoilNeighborhoods {
		for i := range 6 {
			vertices = append(vertices, VertexSpec{
				ID:           fmt.Sprintf("%s%d", n, i),
				Neighborhood: n,
				LocalIndex:   i,
				SlotCapacity: 1,
			})
		}
	}

	links := make([]LinkSpec, 0, TrefoilEdges)
	oct := octahedronPairs()
	for _, n := range trefoilNeighborhoods {
		for _, p := range oct {
			u := fmt.Sprintf("%s%d", n, p.a)
			v := fmt.Sprintf("%s%d", n, p.b)
			links = append(links, LinkSpec{
				ID:                    fmt.Sprintf("e-%s-%s", u, v),
				From:                  u,
				To:                    v,
				BandwidthBytesPerTick: bwPerLink,
				LatencyTicks:          latencyTicks,
				QueueCapacityBytes:    queueCapBytes,
				Plane:                 PlaneShared,
				Bidirectional:         true,
			})
		}
	}

	for i := range 3 {
		bridges := [][2]string{
			{fmt.Sprintf("X%d", i), fmt.Sprintf("Y%d", i+3)},
			{fmt.Sprintf("Y%d", i), fmt.Sprintf("Z%d", i+3)},
			{fmt.Sprintf("Z%d", i), fmt.Sprintf("X%d", i+3)},
		}
		for _, b := range bridges {
			links = append(links, LinkSpec{
				ID:                    fmt.Sprintf("bridge-%s-%s", b[0], b[1]),
				From:                  b[0],
				To:                    b[1],
				BandwidthBytesPerTick: bwPerLink,
				LatencyTicks:          latencyTicks,
				QueueCapacityBytes:    queueCapBytes,
				Plane:                 PlaneShared,
				Bidirectional:         true,
			})
		}
	}

	topo := TopologySpec{
		Name:     "trefoil-18",
		Vertices: vertices,
		Links:    links,
	}
	if err := topo.Validate(); err != nil {
		return TopologySpec{}, err
	}
	return topo, nil
}

// BuildHubBottleneck18Topology constructs a connected 18-vertex central-hub
// topology (hub vertex X0 connecting rooms X, Y, Z) at matching vertex count
// where cross-room traffic shares constrained hub ingress/egress links.
func BuildHubBottleneck18Topology(hubBW, localBW, latencyTicks, queueCapBytes int) (TopologySpec, error) {
	if hubBW <= 0 || localBW <= 0 || latencyTicks <= 0 || queueCapBytes < 0 {
		return TopologySpec{}, fmt.Errorf("%w: invalid hub link params", ErrInvalidConfig)
	}
	vertices := make([]VertexSpec, 0, TrefoilVertices)
	for _, n := range trefoilNeighborhoods {
		for i := range 6 {
			vertices = append(vertices, VertexSpec{
				ID:           fmt.Sprintf("%s%d", n, i),
				Neighborhood: n,
				LocalIndex:   i,
				SlotCapacity: 1,
			})
		}
	}

	var links []LinkSpec
	// Connect each neighborhood internally around its local root (X0, Y0, Z0),
	// and connect Y0 and Z0 solely through central hub X0.
	for _, n := range trefoilNeighborhoods {
		for i := 1; i < 6; i++ {
			u := fmt.Sprintf("%s0", n)
			v := fmt.Sprintf("%s%d", n, i)
			bw := localBW
			if n == NeighborhoodX {
				bw = hubBW
			}
			links = append(links, LinkSpec{
				ID:                    fmt.Sprintf("hub-spoke-%s-%s", u, v),
				From:                  u,
				To:                    v,
				BandwidthBytesPerTick: bw,
				LatencyTicks:          latencyTicks,
				QueueCapacityBytes:    queueCapBytes,
				Plane:                 PlaneShared,
				Bidirectional:         true,
			})
		}
		// Add local ring among 1..5 for local connectivity without bypassing hub for cross-room traffic.
		for i := 1; i < 5; i++ {
			u := fmt.Sprintf("%s%d", n, i)
			v := fmt.Sprintf("%s%d", n, i+1)
			links = append(links, LinkSpec{
				ID:                    fmt.Sprintf("ring-%s-%s", u, v),
				From:                  u,
				To:                    v,
				BandwidthBytesPerTick: localBW,
				LatencyTicks:          latencyTicks,
				QueueCapacityBytes:    queueCapBytes,
				Plane:                 PlaneShared,
				Bidirectional:         true,
			})
		}
	}

	// Single hub bridge links from Y0 -> X0 and Z0 -> X0.
	for _, remote := range []string{"Y0", "Z0"} {
		links = append(links, LinkSpec{
			ID:                    fmt.Sprintf("hub-uplink-%s-X0", remote),
			From:                  remote,
			To:                    "X0",
			BandwidthBytesPerTick: hubBW,
			LatencyTicks:          latencyTicks,
			QueueCapacityBytes:    queueCapBytes,
			Plane:                 PlaneShared,
			Bidirectional:         true,
		})
	}

	topo := TopologySpec{
		Name:     "central-hub-18",
		Vertices: vertices,
		Links:    links,
	}
	if err := topo.Validate(); err != nil {
		return TopologySpec{}, err
	}
	return topo, nil
}

// BuildTwoRoomBridgeTopology builds two 6-slot octahedra (X0..X5 and Y0..Y5)
// joined by a single bridge link X0 <-> Y3 (useful for both Experiment B bridge
// congestion and Experiment C Counterexample 2 partitioning).
func BuildTwoRoomBridgeTopology(localBW, bridgeBW, latencyTicks, queueCapBytes int) (TopologySpec, error) {
	if localBW <= 0 || bridgeBW <= 0 || latencyTicks <= 0 || queueCapBytes < 0 {
		return TopologySpec{}, fmt.Errorf("%w: invalid two-room bridge params", ErrInvalidConfig)
	}
	var vertices []VertexSpec
	for _, n := range []NeighborhoodID{NeighborhoodX, NeighborhoodY} {
		for i := range 6 {
			vertices = append(vertices, VertexSpec{
				ID:           fmt.Sprintf("%s%d", n, i),
				Neighborhood: n,
				LocalIndex:   i,
				SlotCapacity: 1,
			})
		}
	}
	var links []LinkSpec
	oct := octahedronPairs()
	for _, n := range []NeighborhoodID{NeighborhoodX, NeighborhoodY} {
		for _, p := range oct {
			u := fmt.Sprintf("%s%d", n, p.a)
			v := fmt.Sprintf("%s%d", n, p.b)
			links = append(links, LinkSpec{
				ID:                    fmt.Sprintf("e-%s-%s", u, v),
				From:                  u,
				To:                    v,
				BandwidthBytesPerTick: localBW,
				LatencyTicks:          latencyTicks,
				QueueCapacityBytes:    queueCapBytes,
				Plane:                 PlaneShared,
				Bidirectional:         true,
			})
		}
	}
	links = append(links, LinkSpec{
		ID:                    "bridge-X0-Y3",
		From:                  "X0",
		To:                    "Y3",
		BandwidthBytesPerTick: bridgeBW,
		LatencyTicks:          latencyTicks,
		QueueCapacityBytes:    queueCapBytes,
		Plane:                 PlaneShared,
		Bidirectional:         true,
	})
	topo := TopologySpec{
		Name:     "two-room-bridge",
		Vertices: vertices,
		Links:    links,
	}
	if err := topo.Validate(); err != nil {
		return TopologySpec{}, err
	}
	return topo, nil
}

// TopologyAnalysis holds independent BFS/DFS structural metrics for a topology
// under a specified set of offline vertices, offline dependencies, and down links.
type TopologyAnalysis struct {
	TopologyName           string     `json:"topology_name"`
	VertexCount            int        `json:"vertex_count"`
	SurvivingVertices      int        `json:"surviving_vertices"`
	LinkCount              int        `json:"link_count"`
	PhysicalCorridorCount  int        `json:"physical_corridor_count"`
	SurvivingLinks         int        `json:"surviving_links"`
	LostLinks              int        `json:"lost_links"`
	Connected              bool       `json:"connected"`
	ComponentCount         int        `json:"component_count"`
	Components             [][]string `json:"components"`
	MinSurvivingDegree     int        `json:"min_surviving_degree"`
	MaxSurvivingDegree     int        `json:"max_surviving_degree"`
	MeanSurvivingDegree    float64    `json:"mean_surviving_degree"`
	BusiestSurvivingVertex string     `json:"busiest_surviving_vertex"`
	BusiestSurvivingDegree int        `json:"busiest_surviving_degree"`
	TriangleCount          int        `json:"triangle_count"`
	Diameter               int        `json:"diameter"`
	MeanShortestPath       float64    `json:"mean_shortest_path"`
	AggregateBandwidth     int        `json:"aggregate_bandwidth"`
}

// AnalyzeConnectivity computes connected components, surviving degree bounds,
// triangle counts, shortest-path stats, and aggregate capacity via an independent
// deterministic BFS traversal over topo after applying offlineVertices,
// offlineDeps (vertex-level), and downLinks.
func AnalyzeConnectivity(topo TopologySpec, offlineVertices, offlineDeps, downLinks []string) (TopologyAnalysis, error) {
	if err := topo.Validate(); err != nil {
		return TopologyAnalysis{}, err
	}

	offV := make(map[string]bool, len(offlineVertices))
	for _, id := range offlineVertices {
		offV[id] = true
	}
	offD := make(map[string]bool, len(offlineDeps))
	for _, d := range offlineDeps {
		offD[d] = true
	}
	downL := make(map[string]bool, len(downLinks))
	for _, l := range downLinks {
		downL[l] = true
	}

	survivingIDs := make([]string, 0, len(topo.Vertices))
	alive := make(map[string]bool, len(topo.Vertices))
	for _, v := range topo.Vertices {
		if v.Offline || offV[v.ID] {
			continue
		}
		depDown := false
		for _, dep := range v.Dependencies {
			if offD[dep] {
				depDown = true
				break
			}
		}
		if depDown {
			continue
		}
		alive[v.ID] = true
		survivingIDs = append(survivingIDs, v.ID)
	}
	slices.Sort(survivingIDs)

	type edgePair struct{ u, v string }
	allCorridors := make(map[edgePair]struct{})
	survCorridors := make(map[edgePair]struct{})
	adj := make(map[string]map[string]bool, len(survivingIDs))
	for _, id := range survivingIDs {
		adj[id] = make(map[string]bool)
	}

	survivingLinks := 0
	aggBW := 0
	for _, l := range topo.Links {
		a, b := l.From, l.To
		if a > b {
			a, b = b, a
		}
		allCorridors[edgePair{a, b}] = struct{}{}
		if downL[l.ID] || !alive[l.From] || !alive[l.To] {
			continue
		}
		survivingLinks++
		aggBW += l.BandwidthBytesPerTick
		survCorridors[edgePair{a, b}] = struct{}{}
		adj[l.From][l.To] = true
		if l.Bidirectional {
			adj[l.To][l.From] = true
		} else {
			// Connectivity in undirected survival view treats bidirectional neighbor adjacency;
			// directed path constraints are enforced by the packet simulator.
			adj[l.To][l.From] = true
		}
	}

	// Deterministic BFS connected components.
	visited := make(map[string]bool, len(survivingIDs))
	var components [][]string
	for _, start := range survivingIDs {
		if visited[start] {
			continue
		}
		var comp []string
		queue := []string{start}
		visited[start] = true
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			comp = append(comp, cur)
			nbrs := make([]string, 0, len(adj[cur]))
			for nb := range adj[cur] {
				nbrs = append(nbrs, nb)
			}
			slices.Sort(nbrs)
			for _, nb := range nbrs {
				if !visited[nb] {
					visited[nb] = true
					queue = append(queue, nb)
				}
			}
		}
		slices.Sort(comp)
		components = append(components, comp)
	}

	minDeg, maxDeg := 0, 0
	sumDeg := 0
	busiest := ""
	if len(survivingIDs) > 0 {
		minDeg = len(survivingIDs)
		for _, id := range survivingIDs {
			deg := len(adj[id])
			sumDeg += deg
			if deg < minDeg {
				minDeg = deg
			}
			if deg > maxDeg || (deg == maxDeg && (busiest == "" || id < busiest)) {
				maxDeg = deg
				busiest = id
			}
		}
	}
	meanDeg := 0.0
	if len(survivingIDs) > 0 {
		meanDeg = float64(sumDeg) / float64(len(survivingIDs))
	}

	// Count unique triangles in surviving simple undirected graph.
	triangles := 0
	for i := 0; i < len(survivingIDs); i++ {
		u := survivingIDs[i]
		for j := i + 1; j < len(survivingIDs); j++ {
			v := survivingIDs[j]
			if !adj[u][v] {
				continue
			}
			for k := j + 1; k < len(survivingIDs); k++ {
				w := survivingIDs[k]
				if adj[u][w] && adj[v][w] {
					triangles++
				}
			}
		}
	}

	// Compute shortest paths within reachable pairs.
	diameter := 0
	totalDist := 0
	pairCount := 0
	for i, src := range survivingIDs {
		dist := bfsDistances(src, adj)
		for j := i + 1; j < len(survivingIDs); j++ {
			if d, ok := dist[survivingIDs[j]]; ok {
				totalDist += d
				pairCount++
				if d > diameter {
					diameter = d
				}
			}
		}
	}
	meanPath := 0.0
	if pairCount > 0 {
		meanPath = float64(totalDist) / float64(pairCount)
	}

	return TopologyAnalysis{
		TopologyName:           topo.Name,
		VertexCount:            len(topo.Vertices),
		SurvivingVertices:      len(survivingIDs),
		LinkCount:              len(topo.Links),
		PhysicalCorridorCount:  len(allCorridors),
		SurvivingLinks:         survivingLinks,
		LostLinks:              len(topo.Links) - survivingLinks,
		Connected:              len(survivingIDs) > 0 && len(components) == 1,
		ComponentCount:         len(components),
		Components:             components,
		MinSurvivingDegree:     minDeg,
		MaxSurvivingDegree:     maxDeg,
		MeanSurvivingDegree:    meanDeg,
		BusiestSurvivingVertex: busiest,
		BusiestSurvivingDegree: maxDeg,
		TriangleCount:          triangles,
		Diameter:               diameter,
		MeanShortestPath:       meanPath,
		AggregateBandwidth:     aggBW,
	}, nil
}

func bfsDistances(src string, adj map[string]map[string]bool) map[string]int {
	dist := map[string]int{src: 0}
	queue := []string{src}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		d := dist[cur]
		for nb := range adj[cur] {
			if _, seen := dist[nb]; !seen {
				dist[nb] = d + 1
				queue = append(queue, nb)
			}
		}
	}
	return dist
}

// TrefoilVerification summarizes exhaustive structural verification of the 18-slot Trefoil.
type TrefoilVerification struct {
	VertexCount              int      `json:"vertex_count"`
	EdgeCount                int      `json:"edge_count"`
	MinDegree                int      `json:"min_degree"`
	MaxDegree                int      `json:"max_degree"`
	TriangleCount            int      `json:"triangle_count"`
	Diameter                 int      `json:"diameter"`
	HealthyConnected         bool     `json:"healthy_connected"`
	SubsetsCheckedThrough4   int      `json:"subsets_checked_through_4"`
	DisconnectedThrough4     int      `json:"disconnected_through_4"`
	MinSurvivingDegThrough4  int      `json:"min_surviving_degree_through_4"`
	VerifiedFiveConnected    bool     `json:"verified_five_connected"`
	IsolatedTargetVertex     string   `json:"isolated_target_vertex"`
	FiveNeighborCut          []string `json:"five_neighbor_cut"`
	FiveNeighborCutComps     int      `json:"five_neighbor_cut_components"`
	FiveNeighborCutConnected bool     `json:"five_neighbor_cut_connected"`
}

// VerifyTrefoilExhaustive recomputes the 18-slot Trefoil from its edge list,
// verifies vertex/link/degree/triangle counts, runs independent BFS connectivity
// across all 4,047 nonempty subsets of up to 4 vertex losses (plus healthy), and
// explicitly removes X0's 5 neighbors to demonstrate a vertex cut of size 5.
func VerifyTrefoilExhaustive() (TrefoilVerification, error) {
	topo, err := BuildTrefoil18Topology(512, 1, 2048)
	if err != nil {
		return TrefoilVerification{}, err
	}
	healthy, err := AnalyzeConnectivity(topo, nil, nil, nil)
	if err != nil {
		return TrefoilVerification{}, err
	}

	// Build fast bitmask adjacency on sorted vertex IDs [0..17] for 4,047-subset BFS.
	ids := make([]string, len(topo.Vertices))
	idxByID := make(map[string]int, len(topo.Vertices))
	for i, v := range topo.Vertices {
		ids[i] = v.ID
	}
	sort.Strings(ids)
	for i, id := range ids {
		idxByID[id] = i
	}
	var adj [TrefoilVertices]uint32
	for _, l := range topo.Links {
		u := idxByID[l.From]
		v := idxByID[l.To]
		adj[u] |= uint32(1) << v
		adj[v] |= uint32(1) << u
	}

	allMask := uint32((1 << TrefoilVertices) - 1)
	checked := 0
	disconnected := 0
	minDeg := TrefoilDegree

	checkMask := func(offMask uint32) {
		checked++
		aliveMask := allMask &^ offMask
		start := -1
		aliveCount := 0
		for v := range TrefoilVertices {
			if aliveMask&(uint32(1)<<v) == 0 {
				continue
			}
			aliveCount++
			if start == -1 {
				start = v
			}
			deg := popcount32(adj[v] & aliveMask)
			if deg < minDeg {
				minDeg = deg
			}
		}
		if aliveCount == 0 {
			disconnected++
			return
		}
		visited := uint32(1) << start
		frontier := visited
		for frontier != 0 {
			var next uint32
			for v := range TrefoilVertices {
				if frontier&(uint32(1)<<v) != 0 {
					next |= adj[v] & aliveMask
				}
			}
			next &^= visited
			visited |= next
			frontier = next
		}
		if visited != aliveMask {
			disconnected++
		}
	}

	for a := 0; a < TrefoilVertices; a++ {
		ma := uint32(1) << a
		checkMask(ma)
		for b := a + 1; b < TrefoilVertices; b++ {
			mb := ma | (uint32(1) << b)
			checkMask(mb)
			for c := b + 1; c < TrefoilVertices; c++ {
				mc := mb | (uint32(1) << c)
				checkMask(mc)
				for d := c + 1; d < TrefoilVertices; d++ {
					checkMask(mc | (uint32(1) << d))
				}
			}
		}
	}

	// Explicitly remove X0's 5 neighbors to demonstrate a vertex cut of size 5.
	target := "X0"
	x0Idx := idxByID[target]
	var fiveNeighbors []string
	for v := range TrefoilVertices {
		if adj[x0Idx]&(uint32(1)<<v) != 0 {
			fiveNeighbors = append(fiveNeighbors, ids[v])
		}
	}
	slices.Sort(fiveNeighbors)
	cutAnalysis, err := AnalyzeConnectivity(topo, fiveNeighbors, nil, nil)
	if err != nil {
		return TrefoilVerification{}, err
	}

	return TrefoilVerification{
		VertexCount:              healthy.VertexCount,
		EdgeCount:                healthy.LinkCount,
		MinDegree:                healthy.MinSurvivingDegree,
		MaxDegree:                healthy.MaxSurvivingDegree,
		TriangleCount:            healthy.TriangleCount,
		Diameter:                 healthy.Diameter,
		HealthyConnected:         healthy.Connected,
		SubsetsCheckedThrough4:   checked,
		DisconnectedThrough4:     disconnected,
		MinSurvivingDegThrough4:  minDeg,
		VerifiedFiveConnected:    healthy.Connected && checked == TrefoilLossSubsetsThrough4 && disconnected == 0 && !cutAnalysis.Connected && len(fiveNeighbors) == 5,
		IsolatedTargetVertex:     target,
		FiveNeighborCut:          fiveNeighbors,
		FiveNeighborCutComps:     cutAnalysis.ComponentCount,
		FiveNeighborCutConnected: cutAnalysis.Connected,
	}, nil
}

func popcount32(x uint32) int {
	c := 0
	for x != 0 {
		x &= x - 1
		c++
	}
	return c
}

// cloneCapabilityDeps returns a cloned map of capability dependencies.
func cloneCapabilityDeps(m map[Capability][]string) map[Capability][]string {
	if m == nil {
		return nil
	}
	out := make(map[Capability][]string, len(m))
	for k, v := range m {
		out[k] = slices.Clone(v)
	}
	return out
}
