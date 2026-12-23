# Cogitamus Pkg 07 Topology & Capacity Study Report

- **Schema**: `resilience-topology-capacity-v1` (`resilience-v1`)
- **Canonical Digest**: `082307dd4548a6cc615b5fe4e9ef48137537f7aa246b92ec63537d2314ade788`

## Trefoil-18 Structural Verification

- Vertices: 18, Edges: 45, Degree: 5..5, Triangles: 24, Diameter: 3
- Exhaustive subsets through 4 losses: 4047 checked, 0 disconnected (5-vertex-connected: true)
- Explicit 5-neighbor cut on `X0`: `X2, X3, X4, X5, Y3` -> 2 components (connected: false)

## Experiment A — Dual-Home Control Overlap & Multi-Layer Routing

Invariants: equal_slot_cap=true, equal_homes=true, equal_agg_bw=true, equal_agg_queue=true, equal_replicas=true

| Arm | Placement | Routing | Consultation | Slot Surv % | Domain Surv % | Evid OnTime % | Healthy % | Domain Fault % | Repair Burst % |
|---|---|---|---|---:|---:|---:|---:|---:|---:|
| colocated_shared_links_private | colocated | shared_links | private | 100.00 | 0.00 | 0.00 | 50.00 | 33.33 | 50.00 |
| colocated_shared_links_sparse | colocated | shared_links | sparse | 100.00 | 0.00 | 0.00 | 100.00 | 55.56 | 50.00 |
| colocated_shared_links_dense | colocated | shared_links | dense | 100.00 | 0.00 | 0.00 | 100.00 | 55.56 | 50.00 |
| colocated_separate_links_private | colocated | separate_links | private | 100.00 | 0.00 | 100.00 | 50.00 | 33.33 | 50.00 |
| colocated_separate_links_sparse | colocated | separate_links | sparse | 100.00 | 0.00 | 100.00 | 100.00 | 55.56 | 100.00 |
| colocated_separate_links_dense | colocated | separate_links | dense | 100.00 | 0.00 | 100.00 | 100.00 | 55.56 | 100.00 |
| domain_spread_shared_links_private | domain_spread | shared_links | private | 100.00 | 100.00 | 0.00 | 50.00 | 50.00 | 50.00 |
| domain_spread_shared_links_sparse | domain_spread | shared_links | sparse | 100.00 | 100.00 | 0.00 | 100.00 | 100.00 | 50.00 |
| domain_spread_shared_links_dense | domain_spread | shared_links | dense | 100.00 | 100.00 | 0.00 | 100.00 | 100.00 | 50.00 |
| domain_spread_separate_links_private | domain_spread | separate_links | private | 100.00 | 100.00 | 100.00 | 50.00 | 50.00 | 50.00 |
| domain_spread_separate_links_sparse | domain_spread | separate_links | sparse | 100.00 | 100.00 | 100.00 | 100.00 | 100.00 | 100.00 |
| domain_spread_separate_links_dense | domain_spread | separate_links | dense | 100.00 | 100.00 | 100.00 | 100.00 | 100.00 | 100.00 |

Factor effects: domain_spread_control_survival_gain=+100.00%, domain_spread_useful_gain=+44.44%, separate_links_evid_gain=+100.00%, separate_links_repair_useful_gain=+50.00%, sparse_exchange_gain=+50.00%, dense_exchange_gain=+50.00%

## Experiment B — Capacity-Limited Delivery Replay & Multi-Blocker Diagnosis

| Scenario | Connected | Delivered Bytes | Dropped Bytes | Expired Pkts | Max Queue | Mean Cong Delay | Probes OK |
|---|---|---:|---:|---:|---:|---:|---:|
| connected_hub_congestion | true | 3840 | 1536 | 6 | 5376 | 12.14 | 0/2 |
| connected_trefoil_bypass | true | 5376 | 0 | 0 | 5376 | 1.22 | 2/2 |
| connected_bridge_congestion | true | 1024 | 512 | 1 | 1024 | 4.00 | 0/1 |
| simultaneous_multi_blocker | false | 512 | 512 | 1 | 512 | 0.00 | 0/1 |

Multi-blocker probe `q-multi-fail`: first_missing_prerequisite=`missing_fact`, all_blockers=`[missing_fact, revoked_or_missing_authority, offline_resolver, expired_deadline]`

## Experiment C — Capability Minimal Cuts & Counterexamples

### Vulnerable Trefoil Minimal Cuts

| Capability | Min Cut Size | Layer | Cut Units | Graph Connected |
|---|---:|---|---|---|
| primary_observer | 1 | physical_dependency | dep-shared-vision-svc | true |
| alternate_observer | 1 | physical_dependency | dep-shared-vision-svc | true |
| control_D | 2 | vertex | X2, Y2 | true |
| control_N | 2 | vertex | Y3, Z3 | true |
| control_L | 2 | vertex | X4, Z2 | true |
| control_C | 2 | vertex | X5, Z4 | true |
| resolver | 3 | vertex | X0, Y0, Z0 | true |
| memory_replica | 6 | vertex | X0, X1, Y0, Y1, Z0, Z1 | true |
| authority | 3 | vertex | X0, Y0, Z0 | true |
| supported_answer | 1 | physical_dependency | dep-shared-vision-svc | true |

### Counterexample 1 — Connected Zero-Evidence & Cross-Domain Repair Ladder

- Losing 1 dependency (`dep-shared-vision-svc`): connected=true, vertices=18/18, lost_links=0, usable_evidence_bytes=0, supported_answers=0/8

| Step | Domains | Cost | Worst 1-Dep Supported | Gain vs Base | Gain/Unit Cost | Min Cut Size |
|---|---:|---:|---:|---:|---:|---:|
| baseline_1_shared_domain | 1 | 1.00 | 0/8 | +0 | 0.00 | 1 |
| repair_2_observer_domains_P_vs_A | 2 | 2.00 | 4/8 | +4 | 4.00 | 2 |
| repair_3_neighborhood_domains_XYZ | 3 | 3.00 | 6/8 | +6 | 3.00 | 3 |

### Counterexample 2 — 2-Component Partition with Surviving Local Answers

- Partition: components=2, cut_links=[bridge-X0-Y3], local_succeeded=6/6, cross_room_safe_abstentions=4/4, cross_room_false_answers=0
