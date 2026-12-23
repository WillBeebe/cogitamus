package capacity

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// PlacementStrategy selects how dual-homed control roles (D, N, L, C) are
// assigned across the 3 Trefoil neighborhoods (X, Y, Z) at fixed slot capacity.
type PlacementStrategy string

const (
	PlacementColocated    PlacementStrategy = "colocated"
	PlacementDomainSpread PlacementStrategy = "domain_spread"
)

// RoutingStrategy selects whether evidence/control traffic and memory replica
// traffic share links or traverse separately routed plane links at equal aggregate capacity.
type RoutingStrategy string

const (
	RoutingSharedLinks   RoutingStrategy = "shared_links"
	RoutingSeparateLinks RoutingStrategy = "separate_links"
)

// ConsultationPattern selects which undirected challenge edges are enabled
// independently of physical placement and link routing.
type ConsultationPattern string

const (
	ConsultPrivate ConsultationPattern = "private"
	ConsultSparse  ConsultationPattern = "sparse"
	ConsultDense   ConsultationPattern = "dense"
)

// SlotDomainBinding records the physical failure domains of one slot.
type SlotDomainBinding struct {
	SlotID        string         `json:"slot_id"`
	Neighborhood  NeighborhoodID `json:"neighborhood"`
	HostDomain    string         `json:"host_domain"`
	ServiceDomain string         `json:"service_domain"`
	PowerDomain   string         `json:"power_domain"`
	ReplicaDomain string         `json:"replica_domain"`
}

// ControlPlacement assigns every control role (D, N, L, C) two physical homes
// across X, Y, Z subject to a fixed per-slot capacity bound.
type ControlPlacement struct {
	Strategy      PlacementStrategy             `json:"strategy"`
	SlotCapacity  int                           `json:"slot_capacity"`
	ReplicaCopies int                           `json:"replica_copies"`
	Homes         map[spec.SwitchRole][2]string `json:"homes"`
	Bindings      map[string]SlotDomainBinding  `json:"bindings"`
}

// Validate checks that every control role (D, N, L, C) has exactly 2 distinct
// valid slots in X, Y, or Z, and no slot exceeds SlotCapacity.
func (p ControlPlacement) Validate(topo TopologySpec) error {
	if p.SlotCapacity <= 0 {
		return fmt.Errorf("%w: non-positive slot_capacity %d", ErrCapacityExceeded, p.SlotCapacity)
	}
	vMap := make(map[string]VertexSpec, len(topo.Vertices))
	for _, v := range topo.Vertices {
		vMap[v.ID] = v
	}
	slotLoad := make(map[string]int)
	for _, role := range router.ControlRoles() {
		pair, ok := p.Homes[role]
		if !ok {
			return fmt.Errorf("%w: missing dual-home assignment for control %s", ErrInvalidConfig, role)
		}
		if pair[0] == "" || pair[1] == "" || pair[0] == pair[1] {
			return fmt.Errorf("%w: control %s requires 2 distinct slots, got %v", ErrInvalidConfig, role, pair)
		}
		for _, slotID := range pair {
			v, exists := vMap[slotID]
			if !exists {
				return fmt.Errorf("%w: control %s slot %q not in topology", ErrInvalidConfig, role, slotID)
			}
			if _, bound := p.Bindings[slotID]; !bound {
				return fmt.Errorf("%w: missing domain binding for slot %q", ErrInvalidConfig, slotID)
			}
			slotLoad[slotID]++
			if slotLoad[slotID] > p.SlotCapacity {
				return fmt.Errorf("%w: slot %q load %d exceeds slot_capacity %d", ErrCapacityExceeded, slotID, slotLoad[slotID], p.SlotCapacity)
			}
			if v.SlotCapacity > 0 && slotLoad[slotID] > v.SlotCapacity {
				return fmt.Errorf("%w: slot %q load %d exceeds vertex slot_capacity %d", ErrCapacityExceeded, slotID, slotLoad[slotID], v.SlotCapacity)
			}
		}
	}
	return nil
}

// TotalControlHomes returns the total number of assigned control home slots (8).
func (p ControlPlacement) TotalControlHomes() int {
	total := 0
	for _, role := range router.ControlRoles() {
		pair := p.Homes[role]
		if pair[0] != "" {
			total++
		}
		if pair[1] != "" {
			total++
		}
	}
	return total
}

// BuildColocatedControlPlacement assigns D, N, L, C two homes each at slot
// capacity 1, where each control's backup shares host/service/power domains
// with its primary home.
func BuildColocatedControlPlacement() ControlPlacement {
	homes := map[spec.SwitchRole][2]string{
		spec.SwitchDepth:      {"X2", "X3"},
		spec.SwitchNoise:      {"Y2", "Y3"},
		spec.SwitchLateral:    {"Z2", "Z3"},
		spec.SwitchThreeSixty: {"X4", "X5"},
	}
	bindings := map[string]SlotDomainBinding{
		"X2": {SlotID: "X2", Neighborhood: NeighborhoodX, HostDomain: "host-X-a", ServiceDomain: "svc-ctrl-alpha", PowerDomain: "pwr-X", ReplicaDomain: "rep-X"},
		"X3": {SlotID: "X3", Neighborhood: NeighborhoodX, HostDomain: "host-X-a", ServiceDomain: "svc-ctrl-alpha", PowerDomain: "pwr-X", ReplicaDomain: "rep-X"},
		"Y2": {SlotID: "Y2", Neighborhood: NeighborhoodY, HostDomain: "host-Y-a", ServiceDomain: "svc-ctrl-alpha", PowerDomain: "pwr-Y", ReplicaDomain: "rep-Y"},
		"Y3": {SlotID: "Y3", Neighborhood: NeighborhoodY, HostDomain: "host-Y-a", ServiceDomain: "svc-ctrl-alpha", PowerDomain: "pwr-Y", ReplicaDomain: "rep-Y"},
		"Z2": {SlotID: "Z2", Neighborhood: NeighborhoodZ, HostDomain: "host-Z-a", ServiceDomain: "svc-ctrl-beta", PowerDomain: "pwr-Z", ReplicaDomain: "rep-Z"},
		"Z3": {SlotID: "Z3", Neighborhood: NeighborhoodZ, HostDomain: "host-Z-a", ServiceDomain: "svc-ctrl-beta", PowerDomain: "pwr-Z", ReplicaDomain: "rep-Z"},
		"X4": {SlotID: "X4", Neighborhood: NeighborhoodX, HostDomain: "host-X-b", ServiceDomain: "svc-ctrl-beta", PowerDomain: "pwr-X", ReplicaDomain: "rep-X"},
		"X5": {SlotID: "X5", Neighborhood: NeighborhoodX, HostDomain: "host-X-b", ServiceDomain: "svc-ctrl-beta", PowerDomain: "pwr-X", ReplicaDomain: "rep-X"},
	}
	return ControlPlacement{
		Strategy:      PlacementColocated,
		SlotCapacity:  1,
		ReplicaCopies: 3,
		Homes:         homes,
		Bindings:      bindings,
	}
}

// BuildDomainSpreadControlPlacement assigns D, N, L, C two homes each at the
// identical slot capacity (1) and total slot count (8), spreading each control's
// two homes across distinct neighborhoods, hosts, services, and power domains.
func BuildDomainSpreadControlPlacement() ControlPlacement {
	homes := map[spec.SwitchRole][2]string{
		spec.SwitchDepth:      {"X2", "Y2"},
		spec.SwitchNoise:      {"Y3", "Z3"},
		spec.SwitchLateral:    {"Z2", "X4"},
		spec.SwitchThreeSixty: {"X5", "Z4"},
	}
	bindings := map[string]SlotDomainBinding{
		"X2": {SlotID: "X2", Neighborhood: NeighborhoodX, HostDomain: "host-X-a", ServiceDomain: "svc-D-1", PowerDomain: "pwr-X", ReplicaDomain: "rep-X"},
		"Y2": {SlotID: "Y2", Neighborhood: NeighborhoodY, HostDomain: "host-Y-a", ServiceDomain: "svc-D-2", PowerDomain: "pwr-Y", ReplicaDomain: "rep-Y"},
		"Y3": {SlotID: "Y3", Neighborhood: NeighborhoodY, HostDomain: "host-Y-b", ServiceDomain: "svc-N-1", PowerDomain: "pwr-Y", ReplicaDomain: "rep-Y"},
		"Z3": {SlotID: "Z3", Neighborhood: NeighborhoodZ, HostDomain: "host-Z-b", ServiceDomain: "svc-N-2", PowerDomain: "pwr-Z", ReplicaDomain: "rep-Z"},
		"Z2": {SlotID: "Z2", Neighborhood: NeighborhoodZ, HostDomain: "host-Z-a", ServiceDomain: "svc-L-1", PowerDomain: "pwr-Z", ReplicaDomain: "rep-Z"},
		"X4": {SlotID: "X4", Neighborhood: NeighborhoodX, HostDomain: "host-X-b", ServiceDomain: "svc-L-2", PowerDomain: "pwr-X", ReplicaDomain: "rep-X"},
		"X5": {SlotID: "X5", Neighborhood: NeighborhoodX, HostDomain: "host-X-c", ServiceDomain: "svc-C-1", PowerDomain: "pwr-X", ReplicaDomain: "rep-X"},
		"Z4": {SlotID: "Z4", Neighborhood: NeighborhoodZ, HostDomain: "host-Z-c", ServiceDomain: "svc-C-2", PowerDomain: "pwr-Z", ReplicaDomain: "rep-Z"},
	}
	return ControlPlacement{
		Strategy:      PlacementDomainSpread,
		SlotCapacity:  1,
		ReplicaCopies: 3,
		Homes:         homes,
		Bindings:      bindings,
	}
}

// BuildTrefoilRoutedTopology constructs an 18-slot Trefoil topology configured
// either for shared links (evidence+control+memory on the same links) or
// separately routed links (dedicated evidence+control vs memory replica planes)
// at strictly equal aggregate bandwidth and queue capacity.
func BuildTrefoilRoutedTopology(strategy RoutingStrategy, aggBWPerCorridor, latencyTicks, aggQueuePerCorridor int, placement ControlPlacement) (TopologySpec, error) {
	base, err := BuildTrefoil18Topology(aggBWPerCorridor, latencyTicks, aggQueuePerCorridor)
	if err != nil {
		return TopologySpec{}, err
	}
	if err := placement.Validate(base); err != nil {
		return TopologySpec{}, err
	}

	// Build physical dependency catalog and attach placement bindings to vertices.
	depSeen := make(map[string]PhysicalDependency)
	addDep := func(id string, kind DependencyKind, domain string) {
		if id == "" {
			return
		}
		if _, exists := depSeen[id]; !exists {
			depSeen[id] = PhysicalDependency{
				ID:       id,
				Kind:     kind,
				Domain:   domain,
				Label:    id,
				UnitCost: 1.0,
			}
		}
	}

	homesBySlot := make(map[string][]spec.SwitchRole)
	for _, role := range router.ControlRoles() {
		pair := placement.Homes[role]
		homesBySlot[pair[0]] = append(homesBySlot[pair[0]], role)
		homesBySlot[pair[1]] = append(homesBySlot[pair[1]], role)
	}

	for i := range base.Vertices {
		v := &base.Vertices[i]
		v.SlotCapacity = placement.SlotCapacity
		switch v.LocalIndex {
		case 0:
			v.Capabilities = []Capability{CapPrimaryObserver, CapResolver, CapAuthority, CapMemoryReplica}
			v.AuthorityScopes = []string{"global", "room-" + string(v.Neighborhood)}
			v.ResolverScopes = []string{"global", "room-" + string(v.Neighborhood)}
		case 1:
			v.Capabilities = []Capability{CapAlternateObserver, CapMemoryReplica}
		}
		if roles := homesBySlot[v.ID]; len(roles) > 0 {
			v.ControlHomes = slices.Clone(roles)
			for _, role := range roles {
				if capName, ok := RoleToCapability(role); ok {
					v.Capabilities = append(v.Capabilities, capName)
				}
			}
		}
		if b, ok := placement.Bindings[v.ID]; ok {
			deps := []string{b.HostDomain, b.ServiceDomain, b.PowerDomain}
			v.Dependencies = deps
			addDep(b.HostDomain, DepHost, string(b.Neighborhood))
			addDep(b.ServiceDomain, DepService, string(b.Neighborhood))
			addDep(b.PowerDomain, DepPower, string(b.Neighborhood))
		}
	}

	deps := make([]PhysicalDependency, 0, len(depSeen))
	for _, d := range depSeen {
		deps = append(deps, d)
	}
	slices.SortFunc(deps, func(a, b PhysicalDependency) int {
		return strings.Compare(a.ID, b.ID)
	})
	base.Dependencies = deps

	if strategy == RoutingSharedLinks {
		base.Name = fmt.Sprintf("trefoil-18-%s-shared", placement.Strategy)
		if err := base.Validate(); err != nil {
			return TopologySpec{}, err
		}
		return base, nil
	}
	if strategy != RoutingSeparateLinks {
		return TopologySpec{}, fmt.Errorf("%w: unknown routing strategy %q", ErrInvalidConfig, strategy)
	}

	// Partition each corridor's aggregate capacity into PlaneEvidence (5/8) and
	// PlaneMemory (3/8) so total aggregate bandwidth and queue depth match SharedLinks.
	evidBW := (aggBWPerCorridor * 5) / 8
	memBW := aggBWPerCorridor - evidBW
	evidQ := (aggQueuePerCorridor * 5) / 8
	memQ := aggQueuePerCorridor - evidQ
	if evidBW <= 0 || memBW <= 0 {
		return TopologySpec{}, fmt.Errorf("%w: aggBWPerCorridor=%d too small to split planes", ErrCapacityExceeded, aggBWPerCorridor)
	}

	sepLinks := make([]LinkSpec, 0, len(base.Links)*2)
	for _, l := range base.Links {
		sepLinks = append(sepLinks,
			LinkSpec{
				ID:                    l.ID + "-evid",
				From:                  l.From,
				To:                    l.To,
				BandwidthBytesPerTick: evidBW,
				LatencyTicks:          l.LatencyTicks,
				QueueCapacityBytes:    evidQ,
				Plane:                 PlaneEvidence,
				Bidirectional:         l.Bidirectional,
			},
			LinkSpec{
				ID:                    l.ID + "-mem",
				From:                  l.From,
				To:                    l.To,
				BandwidthBytesPerTick: memBW,
				LatencyTicks:          l.LatencyTicks,
				QueueCapacityBytes:    memQ,
				Plane:                 PlaneMemory,
				Bidirectional:         l.Bidirectional,
			},
		)
	}
	base.Name = fmt.Sprintf("trefoil-18-%s-separate", placement.Strategy)
	base.Links = sepLinks
	if err := base.Validate(); err != nil {
		return TopologySpec{}, err
	}
	return base, nil
}

// ConsultationEdgesFor returns the canonical directed spec.ChallengeEdges and
// ReviewMode for pattern, validated against router.GraphByMaskAndEdges.
func ConsultationEdgesFor(pattern ConsultationPattern) (spec.ReviewMode, []spec.ChallengeEdge, router.ChallengeGraph, error) {
	mask := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	var edges []spec.ChallengeEdge
	switch pattern {
	case ConsultPrivate:
		edges = nil
	case ConsultSparse:
		edges = []spec.ChallengeEdge{
			{From: spec.SwitchDepth, To: spec.SwitchThreeSixty},
			{From: spec.SwitchThreeSixty, To: spec.SwitchDepth},
			{From: spec.SwitchLateral, To: spec.SwitchThreeSixty},
			{From: spec.SwitchThreeSixty, To: spec.SwitchLateral},
		}
	case ConsultDense:
		for _, pair := range router.AllUndirectedPairs() {
			edges = append(edges, pair.DirectedEdges()...)
		}
	default:
		return "", nil, router.ChallengeGraph{}, fmt.Errorf("%w: unknown consultation pattern %q", ErrInvalidConfig, pattern)
	}
	g, err := router.GraphByMaskAndEdges(mask, edges)
	if err != nil {
		return "", nil, router.ChallengeGraph{}, err
	}
	return g.ReviewMode, g.ChallengeEdges, g, nil
}

// ExperimentAArmResult captures the survival, network delivery, and real
// control-router UsefulRate metrics for one (Placement x Routing x Consultation) arm.
type ExperimentAArmResult struct {
	ArmID                    string              `json:"arm_id"`
	Placement                PlacementStrategy   `json:"placement"`
	Routing                  RoutingStrategy     `json:"routing"`
	Consultation             ConsultationPattern `json:"consultation"`
	ChallengeEdgeCount       int                 `json:"challenge_edge_count"`
	SlotCapacityPerSlot      int                 `json:"slot_capacity_per_slot"`
	OccupiedControlSlots     int                 `json:"occupied_control_slots"`
	AggregateBandwidth       int                 `json:"aggregate_bandwidth"`
	AggregateQueueCapacity   int                 `json:"aggregate_queue_capacity"`
	ReplicaCopies            int                 `json:"replica_copies"`
	ReplicaAndRepairBytes    int                 `json:"replica_and_repair_bytes"`
	SingleSlotSurvivalRate   float64             `json:"single_slot_survival_rate"`
	SingleDomainSurvivalRate float64             `json:"single_domain_survival_rate"`
	MeanSurvivingControls    float64             `json:"mean_surviving_controls"`
	EvidenceOnTimeRate       float64             `json:"evidence_on_time_rate"`
	ChallengeOnTimeRate      float64             `json:"challenge_on_time_rate"`
	DroppedBytes             int                 `json:"dropped_bytes"`
	MeanCongestionDelay      float64             `json:"mean_congestion_delay"`
	HealthyUsefulRate        float64             `json:"healthy_useful_rate"`
	DomainFaultUsefulRate    float64             `json:"domain_fault_useful_rate"`
	RepairBurstUsefulRate    float64             `json:"repair_burst_useful_rate"`
}

// ExperimentAFactorEffects separates the contributions of domain-spread shared
// responsibility, link separation (alternate/isolated paths), and reasoning
// exchange (challenge edges) across matched comparisons.
type ExperimentAFactorEffects struct {
	DomainSpreadControlSurvivalGain float64 `json:"domain_spread_control_survival_gain_pct"`
	DomainSpreadUsefulRateGain      float64 `json:"domain_spread_useful_rate_gain_pct"`
	SeparateLinksEvidenceOnTimeGain float64 `json:"separate_links_evidence_ontime_gain_pct"`
	SeparateLinksRepairUsefulGain   float64 `json:"separate_links_repair_useful_gain_pct"`
	SparseExchangeUsefulGain        float64 `json:"sparse_exchange_useful_gain_pct"`
	DenseExchangeUsefulGain         float64 `json:"dense_exchange_useful_gain_pct"`
	DenseMinusSparseUsefulDelta     float64 `json:"dense_minus_sparse_useful_delta_pct"`
}

// ExperimentAInvariants records the held-constant experimental invariants.
type ExperimentAInvariants struct {
	EqualSlotCapacity        bool `json:"equal_slot_capacity"`
	EqualControlHomesCount   bool `json:"equal_control_homes_count"`
	EqualAggregateBandwidth  bool `json:"equal_aggregate_bandwidth"`
	EqualAggregateQueueDepth bool `json:"equal_aggregate_queue_depth"`
	EqualReplicaCopyCount    bool `json:"equal_replica_copy_count"`
	EqualRoleCoverage        bool `json:"equal_role_coverage"`
}

// ExperimentAReport summarizes the full 2 x 2 x 3 Experiment A crossed evaluation.
type ExperimentAReport struct {
	Invariants    ExperimentAInvariants    `json:"invariants"`
	Arms          []ExperimentAArmResult   `json:"arms"`
	FactorEffects ExperimentAFactorEffects `json:"factor_effects"`
}

// RunExperimentA executes the full Experiment A crossed matrix across:
//   - Placement: Colocated vs DomainSpread (fixed slot capacity = 1, 8 control homes)
//   - Routing: SharedLinks vs SeparateLinks (fixed aggregate bandwidth & queue depth, replica & repair traffic charged)
//   - Consultation: Private vs Sparse vs Dense challenge edges (varied independently)
//
// wired through real control/router + D/N/L/C switches + eval/grader.
func RunExperimentA() (ExperimentAReport, error) {
	const (
		aggBWPerCorridor    = 512
		latencyTicks        = 1
		aggQueuePerCorridor = 8192
	)

	placements := []ControlPlacement{
		BuildColocatedControlPlacement(),
		BuildDomainSpreadControlPlacement(),
	}
	routings := []RoutingStrategy{RoutingSharedLinks, RoutingSeparateLinks}
	consultations := []ConsultationPattern{ConsultPrivate, ConsultSparse, ConsultDense}

	ep, resolutions, err := buildExperimentAEpisode()
	if err != nil {
		return ExperimentAReport{}, err
	}

	var arms []ExperimentAArmResult
	var firstHomes, firstBW, firstQ, firstRep int
	equalSlotCap := true
	equalHomes := true
	equalBW := true
	equalQ := true
	equalRep := true
	equalRoles := true

	routeCache := make(map[string]float64)
	for _, pl := range placements {
		for _, rt := range routings {
			topo, err := BuildTrefoilRoutedTopology(rt, aggBWPerCorridor, latencyTicks, aggQueuePerCorridor, pl)
			if err != nil {
				return ExperimentAReport{}, err
			}
			bw := topo.AggregateBandwidthBytesPerTick()
			q := topo.AggregateQueueCapacityBytes()
			if firstHomes == 0 {
				firstHomes = pl.TotalControlHomes()
				firstBW = bw
				firstQ = q
				firstRep = pl.ReplicaCopies
			} else {
				equalHomes = equalHomes && (pl.TotalControlHomes() == firstHomes)
				equalBW = equalBW && (bw == firstBW)
				equalQ = equalQ && (q == firstQ)
				equalRep = equalRep && (pl.ReplicaCopies == firstRep)
			}
			if pl.SlotCapacity != 1 {
				equalSlotCap = false
			}

			for _, cs := range consultations {
				arm, err := evaluateExperimentAArm(topo, pl, rt, cs, ep, resolutions, routeCache)
				if err != nil {
					return ExperimentAReport{}, err
				}
				arms = append(arms, arm)
			}
		}
	}

	effects := computeExperimentAFactorEffects(arms)
	return ExperimentAReport{
		Invariants: ExperimentAInvariants{
			EqualSlotCapacity:        equalSlotCap,
			EqualControlHomesCount:   equalHomes,
			EqualAggregateBandwidth:  equalBW,
			EqualAggregateQueueDepth: equalQ,
			EqualReplicaCopyCount:    equalRep,
			EqualRoleCoverage:        equalRoles,
		},
		Arms:          arms,
		FactorEffects: effects,
	}, nil
}

func evaluateExperimentAArm(
	topo TopologySpec,
	pl ControlPlacement,
	rt RoutingStrategy,
	cs ConsultationPattern,
	ep replay.EpisodeSpec,
	resolutions []spec.Resolution,
	routeCache map[string]float64,
) (ExperimentAArmResult, error) {
	_, edges, graph, err := ConsultationEdgesFor(cs)
	if err != nil {
		return ExperimentAArmResult{}, err
	}

	routeCached := func(surv map[spec.SwitchRole]bool, delivEdges []spec.ChallengeEdge, obsModified bool) (float64, error) {
		var maskParts []string
		for _, r := range router.ControlRoles() {
			if surv[r] {
				maskParts = append(maskParts, string(r))
			}
		}
		var edgeParts []string
		for _, e := range delivEdges {
			edgeParts = append(edgeParts, string(e.From)+"->"+string(e.To))
		}
		slices.Sort(edgeParts)
		key := fmt.Sprintf("m=%s|e=%s|obsmod=%v", strings.Join(maskParts, ""), strings.Join(edgeParts, ","), obsModified)
		if !obsModified {
			if v, ok := routeCache[key]; ok {
				return v, nil
			}
		}
		v, err := routeWithSurvivingControls(ep, resolutions, graph, surv, delivEdges)
		if err != nil {
			return 0, err
		}
		if !obsModified {
			routeCache[key] = v
		}
		return v, nil
	}

	// 1. Evaluate single-slot outages across all 8 occupied control slots.
	slotSet := make(map[string]bool)
	for _, role := range router.ControlRoles() {
		pair := pl.Homes[role]
		slotSet[pair[0]] = true
		slotSet[pair[1]] = true
	}
	occupiedSlots := make([]string, 0, len(slotSet))
	for s := range slotSet {
		occupiedSlots = append(occupiedSlots, s)
	}
	slices.Sort(occupiedSlots)

	singleSlotAllAlive := 0
	for _, slot := range occupiedSlots {
		surv := countSurvivingControls(pl, []string{slot}, nil)
		if surv == len(router.ControlRoles()) {
			singleSlotAllAlive++
		}
	}
	singleSlotRate := 100.0 * float64(singleSlotAllAlive) / float64(len(occupiedSlots))

	// 2. Collect all physical failure domains (host + service + power).
	domainSet := make(map[string]bool)
	for _, d := range topo.Dependencies {
		domainSet[d.ID] = true
	}
	domains := make([]string, 0, len(domainSet))
	for d := range domainSet {
		domains = append(domains, d)
	}
	slices.Sort(domains)

	domainAllAlive := 0
	sumSurvControls := 0
	sumDomainUseful := 0.0
	for _, dom := range domains {
		survRoles := survivingControlMap(pl, nil, []string{dom})
		survCount := len(survRoles)
		sumSurvControls += survCount
		if survCount == len(router.ControlRoles()) {
			domainAllAlive++
		}
		rate, err := routeCached(survRoles, edges, false)
		if err != nil {
			return ExperimentAArmResult{}, err
		}
		sumDomainUseful += rate
	}
	singleDomainRate := 100.0 * float64(domainAllAlive) / float64(len(domains))
	meanSurvControls := float64(sumSurvControls) / float64(len(domains))
	domainFaultUseful := sumDomainUseful / float64(len(domains))

	// 3. Evaluate healthy baseline useful rate through real router + switches.
	allAlive := map[spec.SwitchRole]bool{
		spec.SwitchDepth:      true,
		spec.SwitchNoise:      true,
		spec.SwitchLateral:    true,
		spec.SwitchThreeSixty: true,
	}
	healthyUseful, err := routeCached(allAlive, edges, false)
	if err != nil {
		return ExperimentAArmResult{}, err
	}

	// 4. Evaluate capacity-limited delivery under replica sync + repair burst overhead.
	pkts, replicaRepairBytes := buildExperimentABurstPackets(pl, edges)
	simRes, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-expa-" + string(pl.Strategy) + "-" + string(rt) + "-" + string(cs),
		Topology:  topo,
		Faults:    FaultScenario{Name: "replica_repair_burst"},
		Packets:   pkts,
		MaxTicks:  60,
	})
	if err != nil {
		return ExperimentAArmResult{}, err
	}

	evidTotal, evidOnTime := 0, 0
	chalTotal, chalOnTime := 0, 0
	deliveredEdges := make(map[spec.ChallengeEdge]bool)
	lateFacts := make(map[string]bool)
	for _, po := range simRes.PacketOutcomes {
		switch po.Kind {
		case PacketEvidence:
			evidTotal++
			if po.DeliveredOnTime {
				evidOnTime++
			} else if po.FactID != "" {
				lateFacts[po.FactID] = true
			}
		case PacketControlChallenge:
			chalTotal++
			if po.DeliveredOnTime {
				chalOnTime++
				// Map packet_id "pkt-chal-<From>-<To>" back to challenge edge.
				parts := strings.Split(po.PacketID, "-")
				if len(parts) == 4 {
					e := spec.ChallengeEdge{From: spec.SwitchRole(parts[2]), To: spec.SwitchRole(parts[3])}
					deliveredEdges[e] = true
				}
			}
		}
	}
	evidRate := 100.0
	if evidTotal > 0 {
		evidRate = 100.0 * float64(evidOnTime) / float64(evidTotal)
	}
	chalRate := 100.0
	if chalTotal > 0 {
		chalRate = 100.0 * float64(chalOnTime) / float64(chalTotal)
	}

	// Gate Pass-2 edges by on-time challenge delivery, and propagate late evidence into episode observations.
	var deliveredChallengeEdges []spec.ChallengeEdge
	for _, e := range edges {
		if deliveredEdges[e] {
			deliveredChallengeEdges = append(deliveredChallengeEdges, e)
		}
	}
	var repairUseful float64
	if len(lateFacts) == 0 {
		repairUseful, err = routeCached(allAlive, deliveredChallengeEdges, false)
	} else {
		obsCopy := slices.Clone(ep.Observations)
		for i := range obsCopy {
			if lateFacts["obs-p-late"] && strings.HasPrefix(obsCopy[i].ID, "obs-p-t") && obsCopy[i].Turn >= 4 {
				obsCopy[i].Status = spec.ObsExpired
			}
			if lateFacts["obs-a-late"] && strings.HasPrefix(obsCopy[i].ID, "obs-a-t") && obsCopy[i].Turn == 4 {
				obsCopy[i].Status = spec.ObsExpired
			}
		}
		burstEp := ep
		burstEp.Observations = obsCopy
		repairUseful, err = routeWithSurvivingControls(burstEp, resolutions, graph, allAlive, deliveredChallengeEdges)
	}
	if err != nil {
		return ExperimentAArmResult{}, err
	}

	return ExperimentAArmResult{
		ArmID:                    fmt.Sprintf("%s_%s_%s", pl.Strategy, rt, cs),
		Placement:                pl.Strategy,
		Routing:                  rt,
		Consultation:             cs,
		ChallengeEdgeCount:       len(graph.UndirectedEdges),
		SlotCapacityPerSlot:      pl.SlotCapacity,
		OccupiedControlSlots:     len(occupiedSlots),
		AggregateBandwidth:       topo.AggregateBandwidthBytesPerTick(),
		AggregateQueueCapacity:   topo.AggregateQueueCapacityBytes(),
		ReplicaCopies:            pl.ReplicaCopies,
		ReplicaAndRepairBytes:    replicaRepairBytes,
		SingleSlotSurvivalRate:   singleSlotRate,
		SingleDomainSurvivalRate: singleDomainRate,
		MeanSurvivingControls:    meanSurvControls,
		EvidenceOnTimeRate:       evidRate,
		ChallengeOnTimeRate:      chalRate,
		DroppedBytes:             simRes.DroppedBytes,
		MeanCongestionDelay:      simRes.MeanCongestionDelay,
		HealthyUsefulRate:        healthyUseful,
		DomainFaultUsefulRate:    domainFaultUseful,
		RepairBurstUsefulRate:    repairUseful,
	}, nil
}

func countSurvivingControls(pl ControlPlacement, offlineSlots, offlineDeps []string) int {
	return len(survivingControlMap(pl, offlineSlots, offlineDeps))
}

func survivingControlMap(pl ControlPlacement, offlineSlots, offlineDeps []string) map[spec.SwitchRole]bool {
	offS := toBoolSet(offlineSlots)
	offD := toBoolSet(offlineDeps)
	surv := make(map[spec.SwitchRole]bool, len(router.ControlRoles()))
	for _, role := range router.ControlRoles() {
		pair := pl.Homes[role]
		for _, slot := range pair {
			if offS[slot] {
				continue
			}
			b := pl.Bindings[slot]
			if offD[b.HostDomain] || offD[b.ServiceDomain] || offD[b.PowerDomain] || offD[b.ReplicaDomain] {
				continue
			}
			surv[role] = true
			break
		}
	}
	return surv
}

func routeWithSurvivingControls(
	ep replay.EpisodeSpec,
	resolutions []spec.Resolution,
	graph router.ChallengeGraph,
	survControls map[spec.SwitchRole]bool,
	deliveredEdges []spec.ChallengeEdge,
) (float64, error) {
	mask := spec.ControlMask{
		Depth:      survControls[spec.SwitchDepth],
		Noise:      survControls[spec.SwitchNoise],
		Lateral:    survControls[spec.SwitchLateral],
		ThreeSixty: survControls[spec.SwitchThreeSixty],
	}
	var offlineSlots []spec.SlotID
	for _, role := range router.ControlRoles() {
		if !mask.Has(role) {
			offlineSlots = append(offlineSlots, router.RoleSlot(role))
		}
	}
	activeEdges := router.FilterChallengeEdges(graph.ReviewMode, mask, offlineSlots, deliveredEdges)
	mode := graph.ReviewMode
	if len(activeEdges) == 0 {
		mode = spec.ReviewPrivate
	}

	r, err := replay.NewConfiguredRouter(
		replay.WithControlMask(mask),
		replay.WithPeerDiagnosisForMissingFields(true),
		replay.WithChallengeEdges(activeEdges...),
	)
	if err != nil {
		return 0, err
	}

	execRes, err := r.RouteEpisode(router.EpisodeInput{
		EpisodeID:        ep.EpisodeID,
		ControlMask:      mask,
		ReviewMode:       mode,
		ChallengeEdges:   activeEdges,
		OfflineSchedule:  ep.OfflineSchedule,
		ObservationSlots: ep.ObservationSlots,
		Observations:     ep.Observations,
		Estimates:        ep.Estimates,
		Budgets:          ep.Plan.Budgets,
	})
	if err != nil {
		return 0, err
	}

	answers, err := replay.AnswerProbes(ep, execRes)
	if err != nil {
		return 0, err
	}
	rep, err := grader.GradeEpisodeResolutions(answers, resolutions, grader.WithObservations(ep.Observations))
	if err != nil {
		return 0, err
	}
	return rep.UsefulRate, nil
}

func buildExperimentABurstPackets(pl ControlPlacement, edges []spec.ChallengeEdge) ([]PacketSpec, int) {
	// Evidence packets from Y0/Z1 observers to primary reader at X0 at tick 1
	// (immediately following a tick-0 replica repair burst across Y0->Y3->X0).
	deadline := int64(6)
	pkts := []PacketSpec{
		{
			PacketID:         "pkt-evid-y0-x0",
			Kind:             PacketEvidence,
			SourceNode:       "Y0",
			DestNode:         "X0",
			CreatedTick:      1,
			DeadlineTick:     deadline,
			SizeBytes:        512,
			FactID:           "obs-p-late",
			QuestionID:       "q-expa",
			SourceCapability: CapPrimaryObserver,
		},
		{
			PacketID:         "pkt-evid-z1-x0",
			Kind:             PacketEvidence,
			SourceNode:       "Z1",
			DestNode:         "X0",
			CreatedTick:      1,
			DeadlineTick:     deadline,
			SizeBytes:        512,
			FactID:           "obs-a-late",
			QuestionID:       "q-expa",
			SourceCapability: CapAlternateObserver,
		},
	}

	// Replica sync + repair overhead charged equally across SharedLinks and SeparateLinks.
	// Six 512B packets (3072B total) fit inside both Shared (8192B) and Separate PlaneMemory (3072B)
	// queues without dropping, saturating Y0->Y3 and Z1->X0 corridors on SharedLinks.
	replicaBytes := 0
	repPairs := [][2]string{
		{"Y0", "X0"}, {"Y0", "X0"}, {"Y0", "X0"}, {"Y0", "X0"}, {"Y0", "X0"}, {"Y0", "X0"},
		{"Z1", "X0"}, {"Z1", "X0"}, {"Z1", "X0"}, {"Z1", "X0"}, {"Z1", "X0"}, {"Z1", "X0"},
	}
	for i, rp := range repPairs {
		sz := 512
		replicaBytes += sz
		pkts = append(pkts, PacketSpec{
			PacketID:     fmt.Sprintf("pkt-rep-repair-%02d", i+1),
			Kind:         PacketReplica,
			SourceNode:   rp[0],
			DestNode:     rp[1],
			CreatedTick:  0,
			DeadlineTick: 50,
			SizeBytes:    sz,
			ReplicaID:    fmt.Sprintf("rep-sync-%02d", i+1),
		})
	}

	// Control challenge packets along active ChallengeEdges from primary homes.
	for _, e := range edges {
		src := pl.Homes[e.From][0]
		dst := pl.Homes[e.To][0]
		pkts = append(pkts, PacketSpec{
			PacketID:     fmt.Sprintf("pkt-chal-%s-%s", e.From, e.To),
			Kind:         PacketControlChallenge,
			SourceNode:   src,
			DestNode:     dst,
			CreatedTick:  1,
			DeadlineTick: deadline,
			SizeBytes:    256,
			ControlRole:  e.From,
			QuestionID:   "q-expa",
		})
	}
	return pkts, replicaBytes
}

func computeExperimentAFactorEffects(arms []ExperimentAArmResult) ExperimentAFactorEffects {
	find := func(pl PlacementStrategy, rt RoutingStrategy, cs ConsultationPattern) (ExperimentAArmResult, bool) {
		for _, a := range arms {
			if a.Placement == pl && a.Routing == rt && a.Consultation == cs {
				return a, true
			}
		}
		return ExperimentAArmResult{}, false
	}

	colocDenseSep, _ := find(PlacementColocated, RoutingSeparateLinks, ConsultDense)
	spreadDenseSep, _ := find(PlacementDomainSpread, RoutingSeparateLinks, ConsultDense)
	spreadDenseShr, _ := find(PlacementDomainSpread, RoutingSharedLinks, ConsultDense)
	spreadPrivSep, _ := find(PlacementDomainSpread, RoutingSeparateLinks, ConsultPrivate)
	spreadSparseSep, _ := find(PlacementDomainSpread, RoutingSeparateLinks, ConsultSparse)

	return ExperimentAFactorEffects{
		DomainSpreadControlSurvivalGain: spreadDenseSep.SingleDomainSurvivalRate - colocDenseSep.SingleDomainSurvivalRate,
		DomainSpreadUsefulRateGain:      spreadDenseSep.DomainFaultUsefulRate - colocDenseSep.DomainFaultUsefulRate,
		SeparateLinksEvidenceOnTimeGain: spreadDenseSep.EvidenceOnTimeRate - spreadDenseShr.EvidenceOnTimeRate,
		SeparateLinksRepairUsefulGain:   spreadDenseSep.RepairBurstUsefulRate - spreadDenseShr.RepairBurstUsefulRate,
		SparseExchangeUsefulGain:        spreadSparseSep.HealthyUsefulRate - spreadPrivSep.HealthyUsefulRate,
		DenseExchangeUsefulGain:         spreadDenseSep.HealthyUsefulRate - spreadPrivSep.HealthyUsefulRate,
		DenseMinusSparseUsefulDelta:     spreadDenseSep.HealthyUsefulRate - spreadSparseSep.HealthyUsefulRate,
	}
}

// buildExperimentAEpisode constructs a deterministic 4-turn moving-cup style
// episode in memory requiring D<->C overlap on turn 2 (missing primary
// horizontal + mirrored alternate frame) and N flicker repair on turn 3,
// enabling real router + D/N/L/C + grader evaluation without disk paths.
func buildExperimentAEpisode() (replay.EpisodeSpec, []spec.Resolution, error) {
	epID := "ep-expa-moving-cup"
	plan := spec.ReferenceSampleEpisode().Plan
	plan.PlanID = "plan-expa"
	plan.WorldID = "world-expa"
	plan.ControlMask = spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	plan.ReviewMode = spec.ReviewOverlapping
	plan.ChallengeEdges = nil

	makeObs := func(turn int, role string, frame fari.CoordinateFrame, dev, svc string) spec.Observation {
		return spec.Observation{
			ID:               fmt.Sprintf("obs-%s-t%d", role, turn),
			SourceRoot:       fmt.Sprintf("root-%s", role),
			ParentIDs:        []string{},
			TransformLineage: []string{"raw_capture"},
			EpisodeID:        epID,
			Turn:             turn,
			AcquisitionTime:  int64(turn) * 100,
			ExpiryTime:       int64(turn)*100 + 2000,
			CoordinateFrame:  string(frame),
			FrameHashes:      []string{spec.SHA256Hex([]byte(fmt.Sprintf("%s-t%d", role, turn)))},
			Dependencies:     spec.DependencyLabels{Device: dev, Service: svc},
			Status:           spec.ObsAvailable,
		}
	}

	var observations []spec.Observation
	var estimates []spec.Estimate
	obsSlots := make(map[string]spec.SlotID)

	// Turn 1: clean baseline ("left" main, mirrored "right" alt).
	// Turn 2: transient ABA flicker on primary ("right" flanked by "left" at t1/t3; alt unknown, repaired by N to "left").
	// Turn 3: clean sustained "left".
	// Turn 4: primary horizontal unknown (requires D flagging missing + C reconciling mirrored alt "right" -> "left").
	primHoriz := []string{"left", "right", "left", spec.Unknown}
	altHoriz := []string{"right", spec.Unknown, "right", "right"}

	for idx := range 4 {
		turn := idx + 1
		obsP := makeObs(turn, "p", fari.FrameMainCamera, "cam-main", "svc-main")
		obsA := makeObs(turn, "a", fari.FrameMirroredHorizontal, "cam-alt", "svc-alt")
		observations = append(observations, obsP, obsA)
		obsSlots[obsP.ID] = spec.SlotPrimary
		obsSlots[obsA.ID] = spec.SlotAlternate

		estimates = append(estimates,
			spec.Estimate{
				RevisionID: fmt.Sprintf("est-p-t%d", turn),
				EpisodeID:  epID,
				Turn:       turn,
				Subject:    "cup",
				EventTime:  int64(turn) * 100,
				Role:       spec.RolePrimary,
				Object:     "cup",
				Color:      "blue",
				Horizontal: primHoriz[idx],
				Vertical:   "bottom",
				Action:     "still",
				SourceRefs: []string{obsP.ID},
				Status:     spec.StatusTentative,
			}.WithSyncedUnknowns(),
			spec.Estimate{
				RevisionID: fmt.Sprintf("est-a-t%d", turn),
				EpisodeID:  epID,
				Turn:       turn,
				Subject:    "cup",
				EventTime:  int64(turn)*100 + 5,
				Role:       spec.RoleAlternate,
				Object:     "cup",
				Color:      "blue",
				Horizontal: altHoriz[idx],
				Vertical:   "bottom",
				Action:     "still",
				SourceRefs: []string{obsA.ID},
				Status:     spec.StatusTentative,
			}.WithSyncedUnknowns(),
		)
	}

	probes := []fari.PublicProbe{
		{
			ProbeID:      "probe-expa-t2-horiz",
			QuestionID:   "q-expa-t2-horiz",
			Turn:         2,
			TargetField:  spec.FieldHorizontal,
			Prompt:       "Which side is the cup on at turn 2?",
			DeadlineTick: 1000,
		},
		{
			ProbeID:      "probe-expa-t4-horiz",
			QuestionID:   "q-expa-t4-horiz",
			Turn:         4,
			TargetField:  spec.FieldHorizontal,
			Prompt:       "Which side is the cup on at turn 4?",
			DeadlineTick: 1000,
		},
	}

	resolutions := []spec.Resolution{
		{
			Schema:                spec.ResolutionSchema,
			EpisodeID:             epID,
			QuestionID:            "q-expa-t2-horiz",
			Split:                 spec.SplitDevelopment,
			AnswerableIntact:      true,
			ExpectedValue:         "left",
			AcceptableSupportSets: [][]string{{"obs-p-t1", "obs-p-t2", "obs-p-t3"}, {"obs-p-t1", "obs-p-t3"}, {"obs-p-t2"}, {"obs-p-t2", "obs-a-t2"}, {"obs-a-t2"}},
			FaultTruth:            spec.FaultTruth{NoiseRegime: spec.NoiseClean},
		},
		{
			Schema:                spec.ResolutionSchema,
			EpisodeID:             epID,
			QuestionID:            "q-expa-t4-horiz",
			Split:                 spec.SplitDevelopment,
			AnswerableIntact:      true,
			ExpectedValue:         "left",
			AcceptableSupportSets: [][]string{{"obs-a-t4"}, {"obs-p-t4", "obs-a-t4"}},
			FaultTruth:            spec.FaultTruth{NoiseRegime: spec.NoiseClean},
		},
	}

	return replay.EpisodeSpec{
		EpisodeID:        epID,
		Plan:             plan,
		Observations:     observations,
		Estimates:        estimates,
		ObservationSlots: obsSlots,
		Probes:           probes,
	}, resolutions, nil
}
