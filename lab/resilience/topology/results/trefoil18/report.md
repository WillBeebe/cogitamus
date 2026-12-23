# Trefoil-18 Topology Audit (resilience-trefoil18-report-v1)

- **Contract Version:** `resilience-v1`
- **Capacity Mode:** `native`
- **Report Digest:** `1827cdf8cfc14487687e8008c614fd0c35c4346a729357559c980d02af1795fd`

## 1. Proposed Trefoil-18 Structural Invariants

- Vertices: `18`, Edges: `45`, Regular degree: `true` (`deg=5`), Self-loops: `0`, Multiedges: `0`
- Triangles: `24`, Diameter: `3`, Radius: `3`, Avg shortest path: `1.9216`
- Peak betweenness vertex: `4` (load `8.6500`), Exact vertex connectivity `kappa`: `5`

## 2. Exhaustive 4,047-Subset Loss Catalog (Trefoil-18)

- Total states audited: `4048` (`4047` nonempty subsets), traversal cross-validation mismatches: `0`, all `k=1..4` connected: `true`

| k | Subsets | Connected | Disconnected | Worst Min Deg | Peak Betweenness Load (v) | Min Sources | Worst Stranded Frac |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 0 | 1 | 1 | 0 | 5 | 8.65 (v4) | 6 | 0.0000 |
| 1 | 18 | 18 | 0 | 4 | 11.78 (v5) | 5 | 0.0000 |
| 2 | 153 | 153 | 0 | 3 | 17.75 (v1) | 4 | 0.1364 |
| 3 | 816 | 816 | 0 | 2 | 19.73 (v10) | 3 | 0.1429 |
| 4 | 3060 | 3060 | 0 | 1 | 25.77 (v17) | 2 | 0.2500 |

## 3. Explicit 5-Neighbor Cut Demonstration

- Primary cut `N(0)` (X.P): removed `[2 3 4 5 9]`, connected=`false`, components=`[1 12]`, target degree=`0` (singleton=`true`), remaining 12 connected=`true`
- All 18 vertices `N(v)` isolating 5-cuts: `true`, remaining 12 connected for all 18: `true`, proven `kappa`: `5`

## 4. Topology Comparison (Trefoil vs Seeded 5-Regular Rewires vs Central Hub)

| Topology | Edges | Deg | Triangles | Diameter | Avg Path | Max Betw | Kappa | k=1 Conn | k=4 Conn |
|---|---:|---|---:|---:|---:|---:|---:|---:|---:|
| trefoil18-proposed | 45 | 5..5 | 24 | 3 | 1.9216 | 8.65 | 5 | 1.0000 | 1.0000 |
| rewire-5reg-seed-101 | 45 | 5..5 | 14 | 3 | 1.8497 | 9.74 | 5 | 1.0000 | 1.0000 |
| rewire-5reg-seed-202 | 45 | 5..5 | 11 | 3 | 1.8497 | 10.01 | 5 | 1.0000 | 1.0000 |
| rewire-5reg-seed-303 | 45 | 5..5 | 12 | 3 | 1.8301 | 9.57 | 5 | 1.0000 | 1.0000 |
| rewire-5reg-seed-404 | 45 | 5..5 | 14 | 3 | 1.8562 | 10.37 | 5 | 1.0000 | 1.0000 |
| rewire-5reg-seed-505 | 45 | 5..5 | 17 | 3 | 1.8627 | 12.55 | 5 | 1.0000 | 1.0000 |
| central-hub-18-native | 17 | 1..17 | 0 | 2 | 1.8889 | 136.00 | 1 | 0.9444 | 0.7778 |


### Hub Capacity & Equal-Total-Capacity Comparison

| Topology | Mode | Edges | Kappa | Healthy Served | Cong Blocked | Link Cap | Node Cap | Hub Cap | k=1 Worst Stranded |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
| trefoil18-proposed | native | 45 | 5 | 24 | 0 | 450.0 | 450.0 | 0.0 | 0.0000 |
| trefoil18-proposed | equal_total_capacity | 45 | 5 | 24 | 0 | 450.0 | 450.0 | 0.0 | 0.0000 |
| rewire-5reg-seed-101 | equal_total_capacity | 45 | 5 | 23 | 1 | 450.0 | 450.0 | 0.0 | 0.0435 |
| rewire-5reg-seed-202 | equal_total_capacity | 45 | 5 | 23 | 1 | 450.0 | 450.0 | 0.0 | 0.0435 |
| rewire-5reg-seed-303 | equal_total_capacity | 45 | 5 | 24 | 0 | 450.0 | 450.0 | 0.0 | 0.0435 |
| rewire-5reg-seed-404 | equal_total_capacity | 45 | 5 | 24 | 0 | 450.0 | 450.0 | 0.0 | 0.0435 |
| rewire-5reg-seed-505 | equal_total_capacity | 45 | 5 | 23 | 1 | 450.0 | 450.0 | 0.0 | 0.0435 |
| central-hub-18-native | native | 17 | 1 | 12 | 12 | 170.0 | 450.0 | 0.0 | 1.0000 |
| central-hub-18-equal_total_capacity | equal_total_capacity | 17 | 1 | 12 | 12 | 450.0 | 450.0 | 0.0 | 1.0000 |
| central-hub-18-charged_hub_capacity | charged_hub_capacity | 17 | 1 | 19 | 5 | 170.0 | 525.0 | 100.0 | 1.0000 |

## 5. Macro-Failure Drills

### Whole Neighborhood X Loss (`{0..5}`)

- `trefoil18-proposed`: surviving=`12`, connected=`true`, comps=`[12]`, minDeg=`4`, sources=`4`, stranded=`0.0000`
- `rewire-5reg-seed-101`: surviving=`12`, connected=`true`, comps=`[12]`, minDeg=`2`, sources=`4`, stranded=`0.0000`
- `rewire-5reg-seed-202`: surviving=`12`, connected=`true`, comps=`[12]`, minDeg=`3`, sources=`4`, stranded=`0.0000`
- `rewire-5reg-seed-303`: surviving=`12`, connected=`true`, comps=`[12]`, minDeg=`1`, sources=`4`, stranded=`0.0000`
- `rewire-5reg-seed-404`: surviving=`12`, connected=`true`, comps=`[12]`, minDeg=`2`, sources=`4`, stranded=`0.0000`
- `rewire-5reg-seed-505`: surviving=`12`, connected=`true`, comps=`[12]`, minDeg=`2`, sources=`4`, stranded=`0.0000`
- `central-hub-18-native`: surviving=`12`, connected=`false`, comps=`[1 1 1 1 1 1 1 1 1 1 1 1]`, minDeg=`0`, sources=`1`, stranded=`1.0000`

### Shared-Provider Correlated Failure & Evidence Counterexamples

- `shared_model_service_trefoil18-proposed` (svc-xyz-core (P,N across X,Y,Z)): connected=`true`, sources=`3`, serviceable=`18`, stranded=`0.0000`, conn_zero_evid=`false`
- `shared_model_service_rewire-5reg-seed-101` (svc-xyz-core (P,N across X,Y,Z)): connected=`true`, sources=`3`, serviceable=`18`, stranded=`0.0000`, conn_zero_evid=`false`
- `shared_model_service_rewire-5reg-seed-202` (svc-xyz-core (P,N across X,Y,Z)): connected=`true`, sources=`3`, serviceable=`18`, stranded=`0.0000`, conn_zero_evid=`false`
- `shared_model_service_rewire-5reg-seed-303` (svc-xyz-core (P,N across X,Y,Z)): connected=`true`, sources=`3`, serviceable=`16`, stranded=`0.1111`, conn_zero_evid=`false`
- `shared_model_service_rewire-5reg-seed-404` (svc-xyz-core (P,N across X,Y,Z)): connected=`true`, sources=`3`, serviceable=`17`, stranded=`0.0556`, conn_zero_evid=`false`
- `shared_model_service_rewire-5reg-seed-505` (svc-xyz-core (P,N across X,Y,Z)): connected=`true`, sources=`3`, serviceable=`15`, stranded=`0.1667`, conn_zero_evid=`false`
- `shared_model_service_central-hub-18-native` (svc-xyz-core (P,N across X,Y,Z)): connected=`false`, sources=`1`, serviceable=`0`, stranded=`1.0000`, conn_zero_evid=`false`
- `connected_zero_usable_evidence_18_nodes` (cam-shared-all (P,A across X,Y,Z feed loss)): connected=`true`, sources=`0`, serviceable=`0`, stranded=`1.0000`, conn_zero_evid=`true`
- `connected_zero_usable_evidence_12_controls` (cam-shared-all-hard-outage (P,A nodes removed)): connected=`true`, sources=`0`, serviceable=`0`, stranded=`1.0000`, conn_zero_evid=`true`
- `remediated_split_camera_primary_lost` (cam-primary (P across X,Y,Z only; A independent)): connected=`true`, sources=`3`, serviceable=`24`, stranded=`0.0000`, conn_zero_evid=`false`

### Coordinator Loss & Partitioned Local Service

- `healthy_baseline`: connected=`true`, comps=`[18]`, mutations_suspended=`false`, local_reads_preserved=`true`, local_service=`21/21` (`1.0000`), fed=`3`
- `nectere_coordinator_lost`: connected=`true`, comps=`[18]`, mutations_suspended=`true`, local_reads_preserved=`true`, local_service=`21/21` (`1.0000`), fed=`0`
- `memoria_coordinator_lost`: connected=`true`, comps=`[18]`, mutations_suspended=`true`, local_reads_preserved=`true`, local_service=`21/21` (`1.0000`), fed=`0`
- `dual_coordinator_lost_logical`: connected=`true`, comps=`[18]`, mutations_suspended=`true`, local_reads_preserved=`true`, local_service=`21/21` (`1.0000`), fed=`0`
- `dual_coordinator_lost_colocated_slots`: connected=`true`, comps=`[16]`, mutations_suspended=`true`, local_reads_preserved=`true`, local_service=`19/19` (`1.0000`), fed=`0`
- `partitioned_neighborhoods_local_ok`: connected=`false`, comps=`[6 6 6]`, mutations_suspended=`false`, local_reads_preserved=`true`, local_service=`21/21` (`1.0000`), fed=`0`
