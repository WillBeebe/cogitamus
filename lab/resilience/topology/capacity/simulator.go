package capacity

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// BlockerKind classifies why a probe failed or could not be answered on time.
type BlockerKind string

const (
	BlockerMissingFact        BlockerKind = "missing_fact"
	BlockerReplicaUnavailable BlockerKind = "replica_unavailable"
	BlockerControlUnavailable BlockerKind = "control_unavailable"
	BlockerMissingAuthority   BlockerKind = "revoked_or_missing_authority"
	BlockerOfflineResolver    BlockerKind = "offline_resolver"
	BlockerExpiredDeadline    BlockerKind = "expired_deadline"
)

func blockerStage(k BlockerKind) int {
	switch k {
	case BlockerMissingFact:
		return 1
	case BlockerReplicaUnavailable:
		return 2
	case BlockerControlUnavailable:
		return 3
	case BlockerMissingAuthority:
		return 4
	case BlockerOfflineResolver:
		return 5
	case BlockerExpiredDeadline:
		return 6
	default:
		return 99
	}
}

// Blocker records one prerequisite failure or constraint violation blocking a probe.
type Blocker struct {
	Kind     BlockerKind `json:"kind"`
	Stage    int         `json:"stage"`
	TargetID string      `json:"target_id,omitempty"`
	SubKind  string      `json:"sub_kind,omitempty"`
	Detail   string      `json:"detail"`
}

// FaultScenario specifies active vertex outages, physical dependency losses,
// communication link cuts, authority revocations, and unavailable facts.
type FaultScenario struct {
	Name                string   `json:"name"`
	OfflineVertices     []string `json:"offline_vertices,omitempty"`
	OfflineDependencies []string `json:"offline_dependencies,omitempty"`
	DownLinks           []string `json:"down_links,omitempty"`
	RevokedAuthorities  []string `json:"revoked_authorities,omitempty"`
	UnavailableFacts    []string `json:"unavailable_facts,omitempty"`
}

// PacketSpec describes one packetized evidence, replica, control-challenge, or
// authority message traversing the physical communication network.
type PacketSpec struct {
	PacketID         string          `json:"packet_id"`
	Kind             PacketKind      `json:"kind"`
	SourceNode       string          `json:"source_node"`
	DestNode         string          `json:"dest_node"`
	CreatedTick      int64           `json:"created_tick"`
	DeadlineTick     int64           `json:"deadline_tick"`
	SizeBytes        int             `json:"size_bytes"`
	FactID           string          `json:"fact_id,omitempty"`
	ReplicaID        string          `json:"replica_id,omitempty"`
	QuestionID       string          `json:"question_id,omitempty"`
	ControlRole      spec.SwitchRole `json:"control_role,omitempty"`
	SourceCapability Capability      `json:"source_capability,omitempty"`
}

// Validate checks PacketSpec identifiers, sizes, and timestamps.
func (p PacketSpec) Validate() error {
	if !spec.IsValidID(p.PacketID) {
		return fmt.Errorf("%w: invalid packet_id %q", ErrInvalidConfig, p.PacketID)
	}
	if !p.Kind.Valid() {
		return fmt.Errorf("%w: packet %q invalid kind %q", ErrInvalidConfig, p.PacketID, p.Kind)
	}
	if !spec.IsValidID(p.SourceNode) || !spec.IsValidID(p.DestNode) {
		return fmt.Errorf("%w: packet %q invalid source/dest node", ErrInvalidConfig, p.PacketID)
	}
	if p.CreatedTick < 0 || p.DeadlineTick < 0 {
		return fmt.Errorf("%w: packet %q negative tick", ErrInvalidConfig, p.PacketID)
	}
	if p.SizeBytes <= 0 {
		return fmt.Errorf("%w: packet %q size_bytes=%d must be > 0", ErrInvalidConfig, p.PacketID, p.SizeBytes)
	}
	if p.ControlRole != "" && !p.ControlRole.Valid() {
		return fmt.Errorf("%w: packet %q invalid control_role %q", ErrInvalidConfig, p.PacketID, p.ControlRole)
	}
	if p.SourceCapability != "" && !p.SourceCapability.Valid() {
		return fmt.Errorf("%w: packet %q unknown source_capability %q", ErrInvalidConfig, p.PacketID, p.SourceCapability)
	}
	return nil
}

// ProbeSpec defines one question's required evidence support sets, replica,
// control, authority, resolver, and deadline requirements for Experiment B/C.
type ProbeSpec struct {
	ProbeID               string            `json:"probe_id"`
	QuestionID            string            `json:"question_id"`
	TargetNode            string            `json:"target_node"`
	DeadlineTick          int64             `json:"deadline_tick"`
	ProcessingTicks       int64             `json:"processing_ticks,omitempty"`
	RequiredResolverScope string            `json:"required_resolver_scope,omitempty"`
	RequiredAuthorities   []string          `json:"required_authorities,omitempty"`
	RequiredControls      []spec.SwitchRole `json:"required_controls,omitempty"`
	RequiredReplicas      []string          `json:"required_replicas,omitempty"`
	AcceptableSupportSets [][]string        `json:"acceptable_support_sets,omitempty"`
	ExpectedAnswer        string            `json:"expected_answer,omitempty"`
	AnswerableIntact      bool              `json:"answerable_intact"`
	ScopePin              string            `json:"scope_pin,omitempty"`
}

// SimulationInput configures one capacity-limited packet delivery replay.
type SimulationInput struct {
	EpisodeID      string              `json:"episode_id"`
	Topology       TopologySpec        `json:"topology"`
	Faults         FaultScenario       `json:"faults"`
	Packets        []PacketSpec        `json:"packets"`
	Probes         []ProbeSpec         `json:"probes"`
	LocalSnapshots map[string][]string `json:"local_snapshots,omitempty"`
	MaxTicks       int64               `json:"max_ticks"`
}

// PacketOutcome captures delivery, drop, queueing, and deadline timing for one packet.
type PacketOutcome struct {
	PacketID             string     `json:"packet_id"`
	Kind                 PacketKind `json:"kind"`
	FactID               string     `json:"fact_id,omitempty"`
	QuestionID           string     `json:"question_id,omitempty"`
	SizeBytes            int        `json:"size_bytes"`
	CreatedTick          int64      `json:"created_tick"`
	DeadlineTick         int64      `json:"deadline_tick"`
	DeliveryTick         int64      `json:"delivery_tick"`
	MinLatencyTicks      int64      `json:"min_latency_ticks"`
	CongestionDelayTicks int64      `json:"congestion_delay_ticks"`
	Delivered            bool       `json:"delivered"`
	DeliveredOnTime      bool       `json:"delivered_on_time"`
	Dropped              bool       `json:"dropped"`
	ExpiredDeadline      bool       `json:"expired_deadline"`
	DropReason           string     `json:"drop_reason,omitempty"`
	HopPath              []string   `json:"hop_path,omitempty"`
}

// LinkStats records per-link throughput, drops, and queue occupancy.
type LinkStats struct {
	LinkID                string    `json:"link_id"`
	Plane                 LinkPlane `json:"plane"`
	BandwidthBytesPerTick int       `json:"bandwidth_bytes_per_tick"`
	QueueCapacityBytes    int       `json:"queue_capacity_bytes"`
	DeliveredBytes        int       `json:"delivered_bytes"`
	TransmittedBytes      int       `json:"transmitted_bytes"`
	DroppedQueueBytes     int       `json:"dropped_queue_bytes"`
	MaxQueuedBytes        int       `json:"max_queued_bytes"`
	FinalQueuedBytes      int       `json:"final_queued_bytes"`
}

// ProbeDiagnostic captures per-question delivery outcome, valid ViewAnswer,
// and BOTH FirstMissingPrerequisite and AllBlockers for failed questions.
type ProbeDiagnostic struct {
	ProbeID                  string                `json:"probe_id"`
	QuestionID               string                `json:"question_id"`
	TargetNode               string                `json:"target_node"`
	Succeeded                bool                  `json:"succeeded"`
	CompletionTick           int64                 `json:"completion_tick"`
	DeadlineTick             int64                 `json:"deadline_tick"`
	MatchedSupportSet        []string              `json:"matched_support_set,omitempty"`
	FirstMissingPrerequisite *Blocker              `json:"first_missing_prerequisite,omitempty"`
	AllBlockers              []Blocker             `json:"all_blockers,omitempty"`
	AbstentionReason         spec.AbstentionReason `json:"abstention_reason,omitempty"`
	ViewAnswer               spec.ViewAnswer       `json:"view_answer"`
}

// SimulationResult aggregates network traffic counters, link metrics, and
// probe-level prerequisite diagnostics.
type SimulationResult struct {
	EpisodeID              string            `json:"episode_id"`
	TopologyName           string            `json:"topology_name"`
	FaultName              string            `json:"fault_name"`
	TopologyAnalysis       TopologyAnalysis  `json:"topology_analysis"`
	TotalPackets           int               `json:"total_packets"`
	DeliveredPackets       int               `json:"delivered_packets"`
	DeliveredOnTimePackets int               `json:"delivered_on_time_packets"`
	DroppedPackets         int               `json:"dropped_packets"`
	ExpiredDeadlinePackets int               `json:"expired_deadline_packets"`
	TotalBytes             int               `json:"total_bytes"`
	DeliveredBytes         int               `json:"delivered_bytes"`
	DeliveredOnTimeBytes   int               `json:"delivered_on_time_bytes"`
	UsableEvidenceBytes    int               `json:"usable_evidence_bytes"`
	DroppedBytes           int               `json:"dropped_bytes"`
	DroppedQueueBytes      int               `json:"dropped_queue_bytes"`
	DroppedPartitionBytes  int               `json:"dropped_partition_bytes"`
	DroppedOfflineBytes    int               `json:"dropped_offline_bytes"`
	ExpiredDeadlineBytes   int               `json:"expired_deadline_bytes"`
	MaxQueuedBytes         int               `json:"max_queued_bytes"`
	FinalQueuedBytes       int               `json:"final_queued_bytes"`
	TotalCongestionDelay   int64             `json:"total_congestion_delay_ticks"`
	MeanCongestionDelay    float64           `json:"mean_congestion_delay_ticks"`
	MaxCongestionDelay     int64             `json:"max_congestion_delay_ticks"`
	BottleneckLinkID       string            `json:"bottleneck_link_id,omitempty"`
	LinkStats              []LinkStats       `json:"link_stats"`
	PacketOutcomes         []PacketOutcome   `json:"packet_outcomes"`
	ProbeOutcomes          []ProbeDiagnostic `json:"probe_outcomes"`
	SucceededProbes        int               `json:"succeeded_probes"`
	FailedProbes           int               `json:"failed_probes"`
}

type dirLink struct {
	id         string
	linkID     string
	from       string
	to         string
	bw         int
	lat        int
	queueCap   int
	plane      LinkPlane
	queue      []*simPacket
	queuedByte int
	maxQ       int
	txBytes    int
	dropQBytes int
}

type simPacket struct {
	spec            PacketSpec
	path            []*dirLink
	hopIdx          int
	minLat          int64
	remTxBytes      int
	arrivalTick     int64
	deliveryTick    int64
	delivered       bool
	deliveredOnTime bool
	dropped         bool
	expiredDeadline bool
	dropReason      string
	dropSubKind     string
	inFlight        bool
	inQueue         bool
}

func validatePacketsAndProbes(packets []PacketSpec, probes []ProbeSpec) (int64, error) {
	seenPkt := make(map[string]struct{}, len(packets))
	var maxTickRef int64
	for _, p := range packets {
		if err := p.Validate(); err != nil {
			return 0, err
		}
		if _, dup := seenPkt[p.PacketID]; dup {
			return 0, fmt.Errorf("%w: duplicate packet_id %q", ErrInvalidConfig, p.PacketID)
		}
		seenPkt[p.PacketID] = struct{}{}
		if p.CreatedTick > maxTickRef {
			maxTickRef = p.CreatedTick
		}
		if p.DeadlineTick > maxTickRef {
			maxTickRef = p.DeadlineTick
		}
	}
	seenProbe := make(map[string]struct{}, len(probes))
	seenQuestion := make(map[string]struct{}, len(probes))
	for _, pr := range probes {
		if !spec.IsValidID(pr.ProbeID) || !spec.IsValidID(pr.QuestionID) || !spec.IsValidID(pr.TargetNode) {
			return 0, fmt.Errorf("%w: invalid probe identifiers on %q", ErrInvalidConfig, pr.ProbeID)
		}
		if _, dup := seenProbe[pr.ProbeID]; dup {
			return 0, fmt.Errorf("%w: duplicate probe_id %q", ErrInvalidConfig, pr.ProbeID)
		}
		seenProbe[pr.ProbeID] = struct{}{}
		if _, dup := seenQuestion[pr.QuestionID]; dup {
			return 0, fmt.Errorf("%w: duplicate question_id %q", ErrInvalidConfig, pr.QuestionID)
		}
		seenQuestion[pr.QuestionID] = struct{}{}
		if pr.ScopePin != "" {
			if !spec.IsValidID(pr.ScopePin) {
				return 0, fmt.Errorf("%w: probe %q invalid scope_pin %q", ErrInvalidConfig, pr.ProbeID, pr.ScopePin)
			}
		} else if !spec.IsValidID("node-" + pr.TargetNode) {
			return 0, fmt.Errorf("%w: probe %q derived scope_pin exceeds id bounds", ErrInvalidConfig, pr.ProbeID)
		}
		if pr.DeadlineTick < 0 {
			return 0, fmt.Errorf("%w: probe %q deadline_tick=%d must be >= 0", ErrInvalidConfig, pr.ProbeID, pr.DeadlineTick)
		}
		if pr.ProcessingTicks < 0 {
			return 0, fmt.Errorf("%w: probe %q processing_ticks=%d must be >= 0", ErrInvalidConfig, pr.ProbeID, pr.ProcessingTicks)
		}
		for _, role := range pr.RequiredControls {
			if _, valid := RoleToCapability(role); !valid {
				return 0, fmt.Errorf("%w: probe %q invalid required_control %q", ErrInvalidConfig, pr.ProbeID, role)
			}
		}
		if pr.ExpectedAnswer != "" {
			if !spec.IsValidAnswer(pr.ExpectedAnswer) {
				return 0, fmt.Errorf("%w: probe %q invalid expected_answer %q", ErrInvalidConfig, pr.ProbeID, pr.ExpectedAnswer)
			}
			if pr.AnswerableIntact && pr.ExpectedAnswer == spec.Unknown {
				return 0, fmt.Errorf("%w: probe %q answerable probe cannot expect %q", ErrInvalidConfig, pr.ProbeID, spec.Unknown)
			}
			if !pr.AnswerableIntact && pr.ExpectedAnswer != spec.Unknown {
				return 0, fmt.Errorf("%w: probe %q unanswerable probe must expect %q, got %q", ErrInvalidConfig, pr.ProbeID, spec.Unknown, pr.ExpectedAnswer)
			}
		}
		for i, set := range pr.AcceptableSupportSets {
			if len(set) == 0 {
				return 0, fmt.Errorf("%w: probe %q has empty support set at index %d", ErrInvalidConfig, pr.ProbeID, i)
			}
			seenFact := make(map[string]struct{}, len(set))
			for _, id := range set {
				if !spec.IsValidID(id) {
					return 0, fmt.Errorf("%w: probe %q has invalid fact id %q in support set %d", ErrInvalidConfig, pr.ProbeID, id, i)
				}
				if _, dup := seenFact[id]; dup {
					return 0, fmt.Errorf("%w: probe %q has duplicate fact id %q in support set %d", ErrInvalidConfig, pr.ProbeID, id, i)
				}
				seenFact[id] = struct{}{}
			}
		}
		if pr.DeadlineTick > maxTickRef {
			maxTickRef = pr.DeadlineTick
		}
	}
	return maxTickRef, nil
}

// SimulateDelivery replays packetized evidence, replica, and control-challenge
// traffic over an explicit capacity-limited topology and diagnoses every probe's
// first missing prerequisite and full list of active blockers.
func SimulateDelivery(in SimulationInput) (SimulationResult, error) {
	if err := in.Topology.Validate(); err != nil {
		return SimulationResult{}, err
	}
	epID := in.EpisodeID
	if epID == "" {
		epID = "sim-episode-01"
	}
	if !spec.IsValidID(epID) {
		return SimulationResult{}, fmt.Errorf("%w: invalid episode_id %q", ErrInvalidConfig, epID)
	}
	if in.MaxTicks < 0 {
		return SimulationResult{}, fmt.Errorf("%w: max_ticks=%d must be >= 0", ErrInvalidConfig, in.MaxTicks)
	}

	maxTickRef, err := validatePacketsAndProbes(in.Packets, in.Probes)
	if err != nil {
		return SimulationResult{}, err
	}

	maxTicks := in.MaxTicks
	if maxTicks == 0 {
		maxTicks = max(maxTickRef+20, 64)
	}

	topoAnalysis, err := AnalyzeConnectivity(in.Topology, in.Faults.OfflineVertices, in.Faults.OfflineDependencies, in.Faults.DownLinks)
	if err != nil {
		return SimulationResult{}, err
	}

	// Build runtime state for vertices, physical dependencies, capabilities, and links.
	offV := toBoolSet(in.Faults.OfflineVertices)
	offDep := toBoolSet(in.Faults.OfflineDependencies)
	downL := toBoolSet(in.Faults.DownLinks)
	revokedAuth := toBoolSet(in.Faults.RevokedAuthorities)
	unavailFacts := toBoolSet(in.Faults.UnavailableFacts)

	vertexMap := make(map[string]VertexSpec, len(in.Topology.Vertices))
	vertexOnline := make(map[string]bool, len(in.Topology.Vertices))
	capAlive := make(map[string]map[Capability]bool, len(in.Topology.Vertices))

	for _, v := range in.Topology.Vertices {
		vertexMap[v.ID] = v
		online := !v.Offline && !offV[v.ID] && !anyInSet(v.Dependencies, offDep)
		vertexOnline[v.ID] = online
		caps := make(map[Capability]bool, len(v.Capabilities))
		if online {
			for _, c := range v.Capabilities {
				deps := v.CapabilityDeps[c]
				caps[c] = !anyInSet(deps, offDep)
			}
		}
		capAlive[v.ID] = caps
	}

	// Build directed link objects and deterministic adjacency list.
	dirLinks := make([]*dirLink, 0, len(in.Topology.Links)*2)
	adj := make(map[string][]*dirLink, len(in.Topology.Vertices))
	linkStatsMap := make(map[string]*LinkStats, len(in.Topology.Links))
	for _, l := range in.Topology.Links {
		plane := l.Plane
		if plane == "" {
			plane = PlaneShared
		}
		linkStatsMap[l.ID] = &LinkStats{
			LinkID:                l.ID,
			Plane:                 plane,
			BandwidthBytesPerTick: l.BandwidthBytesPerTick,
			QueueCapacityBytes:    l.QueueCapacityBytes,
		}
		up := !downL[l.ID] && vertexOnline[l.From] && vertexOnline[l.To]
		if !up {
			continue
		}
		fwd := &dirLink{
			id:       l.ID + ":fwd",
			linkID:   l.ID,
			from:     l.From,
			to:       l.To,
			bw:       l.BandwidthBytesPerTick,
			lat:      l.LatencyTicks,
			queueCap: l.QueueCapacityBytes,
			plane:    plane,
		}
		dirLinks = append(dirLinks, fwd)
		adj[l.From] = append(adj[l.From], fwd)
		if l.Bidirectional {
			rev := &dirLink{
				id:       l.ID + ":rev",
				linkID:   l.ID,
				from:     l.To,
				to:       l.From,
				bw:       l.BandwidthBytesPerTick,
				lat:      l.LatencyTicks,
				queueCap: l.QueueCapacityBytes,
				plane:    plane,
			}
			dirLinks = append(dirLinks, rev)
			adj[l.To] = append(adj[l.To], rev)
		}
	}
	for node := range adj {
		slices.SortFunc(adj[node], func(a, b *dirLink) int {
			if a.to != b.to {
				return strings.Compare(a.to, b.to)
			}
			return strings.Compare(a.linkID, b.linkID)
		})
	}
	slices.SortFunc(dirLinks, func(a, b *dirLink) int {
		return strings.Compare(a.id, b.id)
	})

	// Sort packets deterministically by (CreatedTick, PacketID).
	pkts := make([]*simPacket, len(in.Packets))
	for i, ps := range in.Packets {
		pkts[i] = &simPacket{
			spec:       ps,
			remTxBytes: ps.SizeBytes,
		}
	}
	slices.SortFunc(pkts, func(a, b *simPacket) int {
		if a.spec.CreatedTick != b.spec.CreatedTick {
			if a.spec.CreatedTick < b.spec.CreatedTick {
				return -1
			}
			return 1
		}
		return strings.Compare(a.spec.PacketID, b.spec.PacketID)
	})

	byCreated := make(map[int64][]*simPacket)
	for _, p := range pkts {
		byCreated[p.spec.CreatedTick] = append(byCreated[p.spec.CreatedTick], p)
	}

	var inFlight []*simPacket
	var droppedQueueBytes, droppedPartBytes, droppedOfflineBytes int
	maxTotalQueuedBytes := 0

	dropPacket := func(p *simPacket, reason, subKind string) {
		p.dropped = true
		p.inFlight = false
		p.inQueue = false
		p.dropReason = reason
		p.dropSubKind = subKind
		switch subKind {
		case "queue_overflow":
			droppedQueueBytes += p.spec.SizeBytes
		case "partitioned":
			droppedPartBytes += p.spec.SizeBytes
		default:
			droppedOfflineBytes += p.spec.SizeBytes
		}
	}

	enqueueOnLink := func(p *simPacket, dl *dirLink) bool {
		if dl.queuedByte+p.spec.SizeBytes > dl.queueCap {
			linkStatsMap[dl.linkID].DroppedQueueBytes += p.spec.SizeBytes
			dropPacket(p, fmt.Sprintf("queue overflow on link %s (%d+%d > %d)", dl.linkID, dl.queuedByte, p.spec.SizeBytes, dl.queueCap), "queue_overflow")
			return false
		}
		p.remTxBytes = p.spec.SizeBytes
		p.inQueue = true
		dl.queue = append(dl.queue, p)
		dl.queuedByte += p.spec.SizeBytes
		if dl.queuedByte > dl.maxQ {
			dl.maxQ = dl.queuedByte
		}
		if dl.queuedByte > linkStatsMap[dl.linkID].MaxQueuedBytes {
			linkStatsMap[dl.linkID].MaxQueuedBytes = dl.queuedByte
		}
		return true
	}

	deliverAtDest := func(p *simPacket, tick int64) {
		p.inFlight = false
		p.inQueue = false
		p.delivered = true
		p.deliveryTick = tick
		if p.spec.DeadlineTick > 0 && tick > p.spec.DeadlineTick {
			p.expiredDeadline = true
		} else {
			p.deliveredOnTime = true
		}
	}

	for tick := int64(0); tick <= maxTicks; tick++ {
		// Step 1: Deliver in-flight packets arriving at tick.
		var nextFlight []*simPacket
		for _, p := range inFlight {
			if p.arrivalTick > tick {
				nextFlight = append(nextFlight, p)
				continue
			}
			p.inFlight = false
			curLink := p.path[p.hopIdx]
			linkStatsMap[curLink.linkID].DeliveredBytes += p.spec.SizeBytes
			if !vertexOnline[curLink.to] {
				dropPacket(p, fmt.Sprintf("destination/hop %s offline", curLink.to), "node_offline")
				continue
			}
			if curLink.to == p.spec.DestNode {
				deliverAtDest(p, tick)
				continue
			}
			p.hopIdx++
			if p.hopIdx >= len(p.path) {
				deliverAtDest(p, tick)
				continue
			}
			nextLink := p.path[p.hopIdx]
			enqueueOnLink(p, nextLink)
		}
		inFlight = nextFlight

		// Step 2: Inject newly created packets at CreatedTick == tick.
		for _, p := range byCreated[tick] {
			if !vertexOnline[p.spec.SourceNode] {
				dropPacket(p, fmt.Sprintf("source vertex %s offline", p.spec.SourceNode), "node_offline")
				continue
			}
			if !sourceCapabilityHealthy(vertexMap[p.spec.SourceNode], capAlive[p.spec.SourceNode], p.spec, offDep) {
				dropPacket(p, fmt.Sprintf("source capability/dependency on %s offline", p.spec.SourceNode), "dependency_offline")
				continue
			}
			if !vertexOnline[p.spec.DestNode] {
				dropPacket(p, fmt.Sprintf("destination vertex %s offline", p.spec.DestNode), "node_offline")
				continue
			}
			if p.spec.SourceNode == p.spec.DestNode {
				p.minLat = 0
				deliverAtDest(p, tick)
				continue
			}
			path, minLat, ok := findShortestPlanePath(p.spec.SourceNode, p.spec.DestNode, p.spec.Kind, adj)
			if !ok {
				dropPacket(p, fmt.Sprintf("no active %s path from %s to %s", p.spec.Kind, p.spec.SourceNode, p.spec.DestNode), "partitioned")
				continue
			}
			p.path = path
			p.minLat = minLat
			p.hopIdx = 0
			enqueueOnLink(p, path[0])
		}

		// Capture peak network queue bytes across links before servicing tick bandwidth.
		peakTickQ := 0
		for _, dl := range dirLinks {
			peakTickQ += dl.queuedByte
		}
		if peakTickQ > maxTotalQueuedBytes {
			maxTotalQueuedBytes = peakTickQ
		}

		// Step 3: Service egress queues up to per-link bandwidth budget.
		for _, dl := range dirLinks {
			budget := dl.bw
			for len(dl.queue) > 0 && budget > 0 {
				head := dl.queue[0]
				send := min(budget, head.remTxBytes)
				head.remTxBytes -= send
				dl.queuedByte -= send
				dl.txBytes += send
				linkStatsMap[dl.linkID].TransmittedBytes += send
				budget -= send
				if head.remTxBytes == 0 {
					dl.queue = dl.queue[1:]
					head.inQueue = false
					head.inFlight = true
					head.arrivalTick = tick + int64(dl.lat)
					inFlight = append(inFlight, head)
				}
			}
		}
	}

	// Mark any packets still queued or in flight past MaxTicks as expired deadline.
	finalQueuedBytes := 0
	for _, dl := range dirLinks {
		finalQueuedBytes += dl.queuedByte
	}
	for _, p := range pkts {
		if !p.delivered && !p.dropped {
			if p.spec.DeadlineTick > 0 {
				p.expiredDeadline = true
			}
			dropPacket(p, fmt.Sprintf("remained queued/in-flight past max_ticks=%d", maxTicks), "expired_in_queue")
		}
	}

	// Build summary metrics, PacketOutcomes, and LinkStats.
	outcomes := make([]PacketOutcome, 0, len(pkts))
	var (
		delivPkts, delivOnTimePkts, dropPkts, expPkts int
		totalBytes, delivBytes, delivOnTimeBytes      int
		usableEvidenceBytes, expBytes                 int
		totalCongDelay, maxCongDelay                  int64
	)
	for _, p := range pkts {
		totalBytes += p.spec.SizeBytes
		var cong int64
		if p.delivered {
			delivPkts++
			delivBytes += p.spec.SizeBytes
			cong = max(0, (p.deliveryTick-p.spec.CreatedTick)-p.minLat)
			totalCongDelay += cong
			if cong > maxCongDelay {
				maxCongDelay = cong
			}
			if p.deliveredOnTime {
				delivOnTimePkts++
				delivOnTimeBytes += p.spec.SizeBytes
			}
			if p.spec.Kind == PacketEvidence && !unavailFacts[p.spec.FactID] {
				usableEvidenceBytes += p.spec.SizeBytes
			}
		}
		if p.dropped {
			dropPkts++
		}
		if p.expiredDeadline {
			expPkts++
			expBytes += p.spec.SizeBytes
		}
		hopNames := make([]string, len(p.path))
		for i, dl := range p.path {
			hopNames[i] = dl.linkID
		}
		outcomes = append(outcomes, PacketOutcome{
			PacketID:             p.spec.PacketID,
			Kind:                 p.spec.Kind,
			FactID:               p.spec.FactID,
			QuestionID:           p.spec.QuestionID,
			SizeBytes:            p.spec.SizeBytes,
			CreatedTick:          p.spec.CreatedTick,
			DeadlineTick:         p.spec.DeadlineTick,
			DeliveryTick:         p.deliveryTick,
			MinLatencyTicks:      p.minLat,
			CongestionDelayTicks: cong,
			Delivered:            p.delivered,
			DeliveredOnTime:      p.deliveredOnTime,
			Dropped:              p.dropped,
			ExpiredDeadline:      p.expiredDeadline,
			DropReason:           p.dropReason,
			HopPath:              hopNames,
		})
	}
	meanCong := 0.0
	if delivPkts > 0 {
		meanCong = float64(totalCongDelay) / float64(delivPkts)
	}

	linkStats := make([]LinkStats, 0, len(linkStatsMap))
	for _, dl := range dirLinks {
		linkStatsMap[dl.linkID].FinalQueuedBytes += dl.queuedByte
	}
	for _, ls := range linkStatsMap {
		linkStats = append(linkStats, *ls)
	}
	slices.SortFunc(linkStats, func(a, b LinkStats) int {
		return strings.Compare(a.LinkID, b.LinkID)
	})
	bottleneckLink := pickBottleneckLink(linkStats)

	// Build reachable component lookup for resolver, authority, control, and replica checks.
	compOf := make(map[string]int, len(topoAnalysis.Components))
	for idx, comp := range topoAnalysis.Components {
		for _, vID := range comp {
			compOf[vID] = idx
		}
	}

	// Diagnose all probes (recording FirstMissingPrerequisite + AllBlockers).
	probes := slices.Clone(in.Probes)
	slices.SortFunc(probes, func(a, b ProbeSpec) int {
		return strings.Compare(a.QuestionID, b.QuestionID)
	})
	probeOutcomes := make([]ProbeDiagnostic, 0, len(probes))
	succeededCount := 0
	for _, pr := range probes {
		diag := diagnoseProbe(pr, epID, in, pkts, vertexMap, vertexOnline, capAlive, compOf, revokedAuth, unavailFacts)
		if diag.Succeeded {
			succeededCount++
		}
		probeOutcomes = append(probeOutcomes, diag)
	}

	return SimulationResult{
		EpisodeID:              epID,
		TopologyName:           in.Topology.Name,
		FaultName:              in.Faults.Name,
		TopologyAnalysis:       topoAnalysis,
		TotalPackets:           len(pkts),
		DeliveredPackets:       delivPkts,
		DeliveredOnTimePackets: delivOnTimePkts,
		DroppedPackets:         dropPkts,
		ExpiredDeadlinePackets: expPkts,
		TotalBytes:             totalBytes,
		DeliveredBytes:         delivBytes,
		DeliveredOnTimeBytes:   delivOnTimeBytes,
		UsableEvidenceBytes:    usableEvidenceBytes,
		DroppedBytes:           droppedQueueBytes + droppedPartBytes + droppedOfflineBytes,
		DroppedQueueBytes:      droppedQueueBytes,
		DroppedPartitionBytes:  droppedPartBytes,
		DroppedOfflineBytes:    droppedOfflineBytes,
		ExpiredDeadlineBytes:   expBytes,
		MaxQueuedBytes:         maxTotalQueuedBytes,
		FinalQueuedBytes:       finalQueuedBytes,
		TotalCongestionDelay:   totalCongDelay,
		MeanCongestionDelay:    meanCong,
		MaxCongestionDelay:     maxCongDelay,
		BottleneckLinkID:       bottleneckLink,
		LinkStats:              linkStats,
		PacketOutcomes:         outcomes,
		ProbeOutcomes:          probeOutcomes,
		SucceededProbes:        succeededCount,
		FailedProbes:           len(probeOutcomes) - succeededCount,
	}, nil
}

func sourceCapabilityHealthy(v VertexSpec, caps map[Capability]bool, ps PacketSpec, offDep map[string]bool) bool {
	capOK := func(c Capability) bool {
		if caps != nil {
			return caps[c]
		}
		return v.HasCapability(c) && !anyInSet(v.CapabilityDeps[c], offDep)
	}
	if ps.ControlRole != "" {
		if _, ok := RoleToCapability(ps.ControlRole); !ok {
			return false
		}
	}
	if ps.SourceCapability != "" {
		if !ps.SourceCapability.Valid() || !v.HasCapability(ps.SourceCapability) {
			return false
		}
		return capOK(ps.SourceCapability)
	}
	// If no explicit capability was named, check capability deps matching the packet kind.
	switch ps.Kind {
	case PacketEvidence:
		hasObs := v.HasCapability(CapPrimaryObserver) || v.HasCapability(CapAlternateObserver)
		if !hasObs {
			return true
		}
		return (v.HasCapability(CapPrimaryObserver) && capOK(CapPrimaryObserver)) ||
			(v.HasCapability(CapAlternateObserver) && capOK(CapAlternateObserver))
	case PacketReplica:
		if v.HasCapability(CapMemoryReplica) {
			return capOK(CapMemoryReplica)
		}
	case PacketControlChallenge:
		if ps.ControlRole != "" {
			if capName, ok := RoleToCapability(ps.ControlRole); ok && v.HasCapability(capName) {
				return capOK(capName)
			}
		}
	case PacketAuthority:
		if v.HasCapability(CapAuthority) {
			return capOK(CapAuthority)
		}
	}
	return !anyInSet(v.Dependencies, offDep)
}

func findShortestPlanePath(src, dst string, kind PacketKind, adj map[string][]*dirLink) ([]*dirLink, int64, bool) {
	type qNode struct {
		node string
		dist int64
	}
	dist := map[string]int64{src: 0}
	prev := make(map[string]*dirLink)
	visited := make(map[string]bool)

	queue := []qNode{{node: src, dist: 0}}
	for len(queue) > 0 {
		// Deterministic min-extract by (dist, nodeID).
		bestIdx := 0
		for i := 1; i < len(queue); i++ {
			if queue[i].dist < queue[bestIdx].dist || (queue[i].dist == queue[bestIdx].dist && queue[i].node < queue[bestIdx].node) {
				bestIdx = i
			}
		}
		cur := queue[bestIdx]
		queue[bestIdx] = queue[len(queue)-1]
		queue = queue[:len(queue)-1]

		if visited[cur.node] {
			continue
		}
		visited[cur.node] = true
		if cur.node == dst {
			break
		}
		for _, dl := range adj[cur.node] {
			if !dl.plane.Allows(kind) {
				continue
			}
			nd := cur.dist + int64(dl.lat)
			old, seen := dist[dl.to]
			if !seen || nd < old || (nd == old && prev[dl.to] != nil && dl.linkID < prev[dl.to].linkID) {
				dist[dl.to] = nd
				prev[dl.to] = dl
				queue = append(queue, qNode{node: dl.to, dist: nd})
			}
		}
	}

	if _, ok := dist[dst]; !ok {
		return nil, 0, false
	}
	var rev []*dirLink
	cur := dst
	for cur != src {
		dl := prev[cur]
		if dl == nil {
			return nil, 0, false
		}
		rev = append(rev, dl)
		cur = dl.from
	}
	slices.Reverse(rev)
	return rev, dist[dst], true
}

func diagnoseProbe(
	pr ProbeSpec,
	episodeID string,
	in SimulationInput,
	pkts []*simPacket,
	vertexMap map[string]VertexSpec,
	vertexOnline map[string]bool,
	capAlive map[string]map[Capability]bool,
	compOf map[string]int,
	revokedAuth map[string]bool,
	unavailFacts map[string]bool,
) ProbeDiagnostic {
	targetComp, targetOnline := compOf[pr.TargetNode]
	if !vertexOnline[pr.TargetNode] {
		targetOnline = false
	}

	// Collect facts available at pr.TargetNode with their earliest arrival tick.
	factArrival := make(map[string]int64)
	factOnTimeArrival := make(map[string]int64)
	if targetOnline {
		for _, f := range in.LocalSnapshots[pr.TargetNode] {
			if !unavailFacts[f] {
				factArrival[f] = 0
				factOnTimeArrival[f] = 0
			}
		}
	}
	// Map delivered and failed packets by factID and questionID.
	factFailReasons := make(map[string]string)
	factExpired := make(map[string]bool)
	questionExpired := false
	replicaArrival := make(map[string]int64)
	replicaOnTime := make(map[string]bool)

	for _, p := range pkts {
		if p.spec.QuestionID == pr.QuestionID && p.expiredDeadline {
			questionExpired = true
		}
		if p.spec.Kind == PacketEvidence && p.spec.FactID != "" && p.spec.DestNode == pr.TargetNode {
			if p.delivered && !unavailFacts[p.spec.FactID] {
				if prev, ok := factArrival[p.spec.FactID]; !ok || p.deliveryTick < prev {
					factArrival[p.spec.FactID] = p.deliveryTick
				}
				if !p.expiredDeadline {
					if prev, ok := factOnTimeArrival[p.spec.FactID]; !ok || p.deliveryTick < prev {
						factOnTimeArrival[p.spec.FactID] = p.deliveryTick
					}
				} else {
					factExpired[p.spec.FactID] = true
				}
			} else if p.dropped {
				factFailReasons[p.spec.FactID] = p.dropSubKind + ": " + p.dropReason
				if p.expiredDeadline {
					factExpired[p.spec.FactID] = true
				}
			} else if unavailFacts[p.spec.FactID] {
				factFailReasons[p.spec.FactID] = "unavailable_fact"
			}
		}
		if p.spec.Kind == PacketReplica && p.spec.ReplicaID != "" && p.spec.DestNode == pr.TargetNode && p.delivered {
			if prev, ok := replicaArrival[p.spec.ReplicaID]; !ok || p.deliveryTick < prev {
				replicaArrival[p.spec.ReplicaID] = p.deliveryTick
			}
			if !p.expiredDeadline {
				replicaOnTime[p.spec.ReplicaID] = true
			}
		}
	}

	var blockers []Blocker
	addBlocker := func(kind BlockerKind, targetID, subKind, detail string) {
		blockers = append(blockers, Blocker{
			Kind:     kind,
			Stage:    blockerStage(kind),
			TargetID: targetID,
			SubKind:  subKind,
			Detail:   detail,
		})
	}

	// 1. Evaluate AcceptableSupportSets (preferring on-time packets, distinguishing missing facts vs late arrival).
	var (
		matchedSet     []string
		completionTick int64
		hasCompleteSet bool
		anyFactExpired bool
	)
	if !pr.AnswerableIntact || len(pr.AcceptableSupportSets) == 0 {
		addBlocker(BlockerMissingFact, pr.QuestionID, "not_observed", "no acceptable support set exists for unanswerable/unobserved probe")
	} else {
		evalSupportSets := func(arrivals map[string]int64) ([]string, int64, bool) {
			var bestSet []string
			bestTime := int64(-1)
			found := false
			for _, set := range pr.AcceptableSupportSets {
				if len(set) == 0 {
					continue
				}
				setOK := true
				maxT := int64(0)
				for _, f := range set {
					t, ok := arrivals[f]
					if !ok || unavailFacts[f] {
						setOK = false
						break
					}
					if t > maxT {
						maxT = t
					}
				}
				if setOK && (!found || maxT < bestTime) {
					found = true
					bestTime = maxT
					bestSet = slices.Clone(set)
				}
			}
			return bestSet, bestTime, found
		}

		var bestTime int64
		matchedSet, bestTime, hasCompleteSet = evalSupportSets(factOnTimeArrival)
		if !hasCompleteSet {
			matchedSet, bestTime, hasCompleteSet = evalSupportSets(factArrival)
			if hasCompleteSet {
				anyFactExpired = true
			}
		}

		if !hasCompleteSet {
			missingDetails := make([]string, 0)
			missingSub := "not_observed"
			missingTarget := pr.QuestionID
			if len(pr.AcceptableSupportSets[0]) > 0 {
				missingTarget = pr.AcceptableSupportSets[0][0]
				for _, f := range pr.AcceptableSupportSets[0] {
					if _, ok := factArrival[f]; !ok {
						missingTarget = f
						if r, hasR := factFailReasons[f]; hasR {
							missingDetails = append(missingDetails, fmt.Sprintf("%s (%s)", f, r))
							if strings.Contains(r, "partitioned") {
								missingSub = "partitioned"
							} else if strings.Contains(r, "queue_overflow") {
								missingSub = "queue_overflow"
							} else if strings.Contains(r, "dependency_offline") {
								missingSub = "dependency_offline"
							}
						} else {
							missingDetails = append(missingDetails, fmt.Sprintf("%s (unavailable)", f))
						}
						if factExpired[f] {
							anyFactExpired = true
						}
					}
				}
			}
			if len(missingDetails) == 0 {
				missingDetails = append(missingDetails, "empty support set")
			}
			addBlocker(BlockerMissingFact, missingTarget, missingSub, "missing required facts: "+strings.Join(missingDetails, "; "))
		} else {
			completionTick = bestTime + pr.ProcessingTicks
			if pr.DeadlineTick <= 0 || completionTick > pr.DeadlineTick {
				anyFactExpired = true
			}
		}
	}

	// 2. Check required replicas if specified (local CapMemoryReplica snapshot takes precedence over PacketReplica).
	for _, repID := range pr.RequiredReplicas {
		var (
			t  int64
			ok bool
		)
		if targetOnline {
			// Check if any vertex in target's component hosts CapMemoryReplica + this snapshot.
			for vID, v := range vertexMap {
				if !vertexOnline[vID] || compOf[vID] != targetComp || !capAlive[vID][CapMemoryReplica] {
					continue
				}
				if slices.Contains(v.LocalSnapshots, repID) {
					ok = true
					t = 0
					replicaOnTime[repID] = true
					break
				}
			}
		}
		if !ok {
			t, ok = replicaArrival[repID]
		}
		if !ok {
			addBlocker(BlockerReplicaUnavailable, repID, "replica_missing", fmt.Sprintf("required replica %q unavailable in component", repID))
		} else if pr.DeadlineTick <= 0 || !replicaOnTime[repID] || t > pr.DeadlineTick {
			anyFactExpired = true
		}
	}

	// 3. Check required control roles if specified.
	for _, role := range pr.RequiredControls {
		capName, valid := RoleToCapability(role)
		if !valid {
			addBlocker(BlockerControlUnavailable, string(role), "invalid_control", fmt.Sprintf("invalid required control %q", role))
			continue
		}
		if !hasReachableCapability(vertexMap, vertexOnline, capAlive, compOf, targetOnline, targetComp, capName) {
			addBlocker(BlockerControlUnavailable, string(role), "control_offline", fmt.Sprintf("required control %s unavailable/unreachable", role))
		}
	}

	// 4. Check required authorities (revoked or unreachable — remaining paths cannot recreate authority).
	for _, authID := range pr.RequiredAuthorities {
		if revokedAuth[authID] {
			addBlocker(BlockerMissingAuthority, authID, "revoked", fmt.Sprintf("authority %q revoked", authID))
			continue
		}
		if !hasReachableAuthority(vertexMap, vertexOnline, capAlive, compOf, targetOnline, targetComp, authID) {
			addBlocker(BlockerMissingAuthority, authID, "unreachable", fmt.Sprintf("authority %q missing or unreachable in component", authID))
		}
	}

	// 5. Check live reachable resolver.
	if !hasReachableResolver(vertexMap, vertexOnline, capAlive, compOf, targetOnline, targetComp, pr.RequiredResolverScope) {
		scope := pr.RequiredResolverScope
		if scope == "" {
			scope = "any"
		}
		addBlocker(BlockerOfflineResolver, scope, "no_live_resolver", fmt.Sprintf("no live reachable resolver for scope %q", scope))
	}

	// 6. Check deadline expiration (explicit or caused by congestion/queue overflow).
	if pr.DeadlineTick <= 0 || anyFactExpired || questionExpired || (hasCompleteSet && completionTick > pr.DeadlineTick) {
		detail := fmt.Sprintf("completion tick %d exceeded deadline %d", completionTick, pr.DeadlineTick)
		if !hasCompleteSet && questionExpired {
			detail = fmt.Sprintf("probe packet exceeded deadline %d before delivery", pr.DeadlineTick)
		}
		addBlocker(BlockerExpiredDeadline, pr.QuestionID, "deadline_exceeded", detail)
	}

	slices.SortStableFunc(blockers, func(a, b Blocker) int {
		if a.Stage != b.Stage {
			return a.Stage - b.Stage
		}
		if a.Kind != b.Kind {
			return strings.Compare(string(a.Kind), string(b.Kind))
		}
		return strings.Compare(a.TargetID, b.TargetID)
	})
	blockers = deduplicateBlockers(blockers)

	scopePin := pr.ScopePin
	if scopePin == "" {
		scopePin = fmt.Sprintf("node-%s", pr.TargetNode)
	}
	deadline := max(pr.DeadlineTick, 1)

	if len(blockers) == 0 {
		ansVal := pr.ExpectedAnswer
		if ansVal == "" {
			ansVal = "yes"
		}
		cites := slices.Clone(matchedSet)
		if len(cites) > spec.DefaultBudgets().MaxCitations {
			cites = cites[:spec.DefaultBudgets().MaxCitations]
		}
		authEvid := slices.Clone(matchedSet)
		if len(authEvid) > spec.DefaultBudgets().MaxEvidenceIDs {
			authEvid = authEvid[:spec.DefaultBudgets().MaxEvidenceIDs]
		}
		if authEvid == nil {
			authEvid = []string{}
		}
		if cites == nil {
			cites = []string{}
		}
		viewDig, _ := spec.CanonicalDigest(struct {
			QuestionID string   `json:"question_id"`
			Citations  []string `json:"citations"`
		}{QuestionID: pr.QuestionID, Citations: cites})
		va := spec.ViewAnswer{
			QuestionID:            pr.QuestionID,
			EpisodeID:             episodeID,
			ScopePin:              scopePin,
			ViewDigest:            viewDig,
			AuthorizedEvidenceIDs: authEvid,
			Answer:                ansVal,
			Citations:             cites,
			RetrievedBytes:        len(authEvid) * 64,
			CompletionTime:        completionTick,
			Deadline:              deadline,
		}
		return ProbeDiagnostic{
			ProbeID:           pr.ProbeID,
			QuestionID:        pr.QuestionID,
			TargetNode:        pr.TargetNode,
			Succeeded:         true,
			CompletionTick:    completionTick,
			DeadlineTick:      deadline,
			MatchedSupportSet: cites,
			ViewAnswer:        va,
		}
	}

	first := blockers[0]
	abstReason := blockerToAbstentionReason(first.Kind, len(matchedSet) > 0)
	ansStr := spec.Unknown
	if abstReason.IsFailureOrTimeout() {
		ansStr = ""
	}
	viewDig, _ := spec.CanonicalDigest(struct {
		QuestionID string                `json:"question_id"`
		Reason     spec.AbstentionReason `json:"reason"`
	}{QuestionID: pr.QuestionID, Reason: abstReason})
	compTime := completionTick
	if compTime == 0 && first.Kind == BlockerExpiredDeadline {
		compTime = deadline + 1
	}
	va := spec.ViewAnswer{
		QuestionID:            pr.QuestionID,
		EpisodeID:             episodeID,
		ScopePin:              scopePin,
		ViewDigest:            viewDig,
		AuthorizedEvidenceIDs: []string{},
		Answer:                ansStr,
		AbstentionReason:      abstReason,
		Citations:             []string{},
		RetrievedBytes:        0,
		CompletionTime:        compTime,
		Deadline:              deadline,
	}

	return ProbeDiagnostic{
		ProbeID:                  pr.ProbeID,
		QuestionID:               pr.QuestionID,
		TargetNode:               pr.TargetNode,
		Succeeded:                false,
		CompletionTick:           compTime,
		DeadlineTick:             deadline,
		FirstMissingPrerequisite: &first,
		AllBlockers:              blockers,
		AbstentionReason:         abstReason,
		ViewAnswer:               va,
	}
}

func blockerToAbstentionReason(kind BlockerKind, hasFact bool) spec.AbstentionReason {
	switch kind {
	case BlockerMissingFact, BlockerReplicaUnavailable:
		return fari.DecideAbstain(fari.AbstainRouteInput{
			InScope:    true,
			Observed:   false,
			Sufficient: false,
		})
	case BlockerMissingAuthority:
		return fari.DecideAbstain(fari.AbstainRouteInput{
			InScope:    false,
			Observed:   hasFact,
			Sufficient: false,
		})
	case BlockerOfflineResolver, BlockerControlUnavailable:
		return spec.AbstainUnavailable
	case BlockerExpiredDeadline:
		return spec.AbstainTimeout
	default:
		return spec.AbstainInsufficientEvidence
	}
}

func deduplicateBlockers(in []Blocker) []Blocker {
	if len(in) <= 1 {
		return in
	}
	seen := make(map[string]bool, len(in))
	out := make([]Blocker, 0, len(in))
	for _, b := range in {
		key := string(b.Kind) + ":" + b.TargetID
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, b)
	}
	return out
}

func hasReachableCapability(
	vertexMap map[string]VertexSpec,
	vertexOnline map[string]bool,
	capAlive map[string]map[Capability]bool,
	compOf map[string]int,
	targetOnline bool,
	targetComp int,
	capName Capability,
) bool {
	if !targetOnline {
		return false
	}
	for vID, v := range vertexMap {
		if !vertexOnline[vID] || compOf[vID] != targetComp {
			continue
		}
		if v.HasCapability(capName) && capAlive[vID][capName] {
			return true
		}
	}
	return false
}

func resolverMatchesScope(v VertexSpec, scope string) bool {
	if !v.HasCapability(CapResolver) {
		return false
	}
	return scope == "" || len(v.ResolverScopes) == 0 || slices.Contains(v.ResolverScopes, scope) || slices.Contains(v.ResolverScopes, "global")
}

func hasReachableResolver(
	vertexMap map[string]VertexSpec,
	vertexOnline map[string]bool,
	capAlive map[string]map[Capability]bool,
	compOf map[string]int,
	targetOnline bool,
	targetComp int,
	scope string,
) bool {
	if !targetOnline {
		return false
	}
	for vID, v := range vertexMap {
		if !vertexOnline[vID] || compOf[vID] != targetComp {
			continue
		}
		if !capAlive[vID][CapResolver] || !resolverMatchesScope(v, scope) {
			continue
		}
		return true
	}
	return false
}

func hasReachableAuthority(
	vertexMap map[string]VertexSpec,
	vertexOnline map[string]bool,
	capAlive map[string]map[Capability]bool,
	compOf map[string]int,
	targetOnline bool,
	targetComp int,
	authID string,
) bool {
	if !targetOnline {
		return false
	}
	for vID, v := range vertexMap {
		if !vertexOnline[vID] || compOf[vID] != targetComp {
			continue
		}
		if !v.HasCapability(CapAuthority) || !capAlive[vID][CapAuthority] {
			continue
		}
		if slices.Contains(v.AuthorityScopes, authID) || slices.Contains(v.AuthorityScopes, "global") {
			return true
		}
	}
	return false
}

func pickBottleneckLink(stats []LinkStats) string {
	var best string
	bestDrop, bestMaxQ, bestTx := -1, -1, -1
	for _, s := range stats {
		if s.DroppedQueueBytes > bestDrop ||
			(s.DroppedQueueBytes == bestDrop && s.MaxQueuedBytes > bestMaxQ) ||
			(s.DroppedQueueBytes == bestDrop && s.MaxQueuedBytes == bestMaxQ && s.TransmittedBytes > bestTx) {
			bestDrop = s.DroppedQueueBytes
			bestMaxQ = s.MaxQueuedBytes
			bestTx = s.TransmittedBytes
			best = s.LinkID
		}
	}
	return best
}

func toBoolSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		if item != "" {
			out[item] = true
		}
	}
	return out
}

func anyInSet(items []string, set map[string]bool) bool {
	for _, item := range items {
		if set[item] {
			return true
		}
	}
	return false
}
