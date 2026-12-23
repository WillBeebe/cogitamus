# Cogitamus Pkg 07: 6-Slot Topology Exhaustive 64-Subset Catalog

- Schema: `resilience-topology-slot6-v1` (`resilience-v1`)
- Slots (0..5): `P+A+D+N+L+C`
- Native link capacity: `1.00` units/link | Equal-total budget: `60.00` units | Demand/pair: `1.00`
- Total subset evaluations: `256` | BFS/DFS/Union-Find cross-validation agreed on all subsets: `true`

## 1. Intact Topology Verification (k = 0)

| Topology | Links | Degree Profile | Triangles | kappa(G) | Diam | Mean SP | Native Cap (Link/Agg) | Equal Cap (Link/Agg) | Native MinCut / Sust | Equal MinCut / Sust |
|---|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Star | 5 | [1..5] | 0 | 1 | 2 | 1.667 | 1.0 / 5.0 | 12.0 / 60.0 | 1.00 / 3.00 | 12.00 / 36.00 |
| Ring | 6 | 2-regular | 0 | 2 | 3 | 1.800 | 1.0 / 6.0 | 10.0 / 60.0 | 2.00 / 3.33 | 20.00 / 33.33 |
| Octahedron | 12 | 4-regular | 8 | 4 | 2 | 1.200 | 1.0 / 12.0 | 5.0 / 60.0 | 4.00 / 10.00 | 20.00 / 50.00 |
| Complete K_6 | 15 | 5-regular | 20 | 5 | 1 | 1.000 | 1.0 / 15.0 | 4.0 / 60.0 | 5.00 / 15.00 | 20.00 / 60.00 |

## 2. Exhaustive Loss-Count Summary (k = 0..6, Native vs Equal-Total)

| Topology | k | Subsets | Conn % | Mean Edges | Mean Tasks | Stranded | Nat Cap | Nat MeanFlow | Nat Util | Nat ServDem | Eq Cap | Eq MeanFlow | Eq Util | Eq ServDem |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Star | 0 | 1 | 100.0% | 5.00 | 10.00 | 0.000 | 5.00 | 1.00 | 5.000 | 3.00 | 60.00 | 12.00 | 0.417 | 15.00 |
| Star | 1 | 6 | 83.3% | 3.33 | 5.50 | 0.125 | 3.33 | 0.83 | 3.333 | 2.08 | 40.00 | 10.00 | 0.278 | 8.33 |
| Star | 2 | 15 | 66.7% | 2.00 | 3.33 | 0.250 | 2.00 | 0.67 | 2.000 | 1.33 | 24.00 | 8.00 | 0.167 | 4.00 |
| Star | 3 | 20 | 50.0% | 1.00 | 1.90 | 0.375 | 1.00 | 0.50 | 1.000 | 0.75 | 12.00 | 6.00 | 0.083 | 1.50 |
| Star | 4 | 15 | 33.3% | 0.33 | 0.93 | 0.500 | 0.33 | 0.33 | 0.333 | 0.33 | 4.00 | 4.00 | 0.028 | 0.33 |
| Star | 5 | 6 | 100.0% | 0.00 | 0.33 | 0.667 | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.00 | 0.000 | 0.00 |
| Star | 6 | 1 | 0.0% | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.00 | 0.000 | 0.00 |
| Ring | 0 | 1 | 100.0% | 6.00 | 10.00 | 0.000 | 6.00 | 2.00 | 4.500 | 3.33 | 60.00 | 20.00 | 0.450 | 15.00 |
| Ring | 1 | 6 | 100.0% | 4.00 | 6.00 | 0.000 | 4.00 | 1.00 | 6.000 | 1.67 | 40.00 | 10.00 | 0.600 | 10.00 |
| Ring | 2 | 15 | 40.0% | 2.40 | 2.93 | 0.316 | 2.40 | 0.67 | 2.600 | 1.60 | 24.00 | 6.67 | 0.260 | 4.00 |
| Ring | 3 | 20 | 30.0% | 1.20 | 1.65 | 0.446 | 1.20 | 0.50 | 1.200 | 1.05 | 12.00 | 5.00 | 0.120 | 1.50 |
| Ring | 4 | 15 | 40.0% | 0.40 | 0.87 | 0.533 | 0.40 | 0.40 | 0.400 | 0.40 | 4.00 | 4.00 | 0.040 | 0.40 |
| Ring | 5 | 6 | 100.0% | 0.00 | 0.33 | 0.667 | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.00 | 0.000 | 0.00 |
| Ring | 6 | 1 | 0.0% | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.00 | 0.000 | 0.00 |
| Octahedron | 0 | 1 | 100.0% | 12.00 | 10.00 | 0.000 | 12.00 | 4.00 | 1.500 | 10.00 | 60.00 | 20.00 | 0.300 | 15.00 |
| Octahedron | 1 | 6 | 100.0% | 8.00 | 6.00 | 0.000 | 8.00 | 3.00 | 1.667 | 6.00 | 40.00 | 15.00 | 0.333 | 10.00 |
| Octahedron | 2 | 15 | 100.0% | 4.80 | 3.93 | 0.067 | 4.80 | 2.13 | 1.600 | 3.80 | 24.00 | 10.67 | 0.320 | 6.00 |
| Octahedron | 3 | 20 | 100.0% | 2.40 | 2.35 | 0.200 | 2.40 | 1.40 | 1.600 | 2.10 | 12.00 | 7.00 | 0.320 | 3.00 |
| Octahedron | 4 | 15 | 80.0% | 0.80 | 1.07 | 0.422 | 0.80 | 0.80 | 0.800 | 0.80 | 4.00 | 4.00 | 0.160 | 0.80 |
| Octahedron | 5 | 6 | 100.0% | 0.00 | 0.33 | 0.667 | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.00 | 0.000 | 0.00 |
| Octahedron | 6 | 1 | 0.0% | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.00 | 0.000 | 0.00 |
| Complete K_6 | 0 | 1 | 100.0% | 15.00 | 10.00 | 0.000 | 15.00 | 5.00 | 1.000 | 15.00 | 60.00 | 20.00 | 0.250 | 15.00 |
| Complete K_6 | 1 | 6 | 100.0% | 10.00 | 6.00 | 0.000 | 10.00 | 4.00 | 1.000 | 10.00 | 40.00 | 16.00 | 0.250 | 10.00 |
| Complete K_6 | 2 | 15 | 100.0% | 6.00 | 3.93 | 0.067 | 6.00 | 3.00 | 1.000 | 6.00 | 24.00 | 12.00 | 0.250 | 6.00 |
| Complete K_6 | 3 | 20 | 100.0% | 3.00 | 2.35 | 0.200 | 3.00 | 2.00 | 1.000 | 3.00 | 12.00 | 8.00 | 0.250 | 3.00 |
| Complete K_6 | 4 | 15 | 100.0% | 1.00 | 1.13 | 0.400 | 1.00 | 1.00 | 1.000 | 1.00 | 4.00 | 4.00 | 0.250 | 1.00 |
| Complete K_6 | 5 | 6 | 100.0% | 0.00 | 0.33 | 0.667 | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.00 | 0.000 | 0.00 |
| Complete K_6 | 6 | 1 | 0.0% | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.000 | 0.00 | 0.00 | 0.00 | 0.000 | 0.00 |

## 3. Diagnostic Witnesses

| Topology | Witness | Mask | k | Offline | Surviving | Comps | Conn | Singletons | Max Roots | Tasks |
|---|---|---:|---:|---|---|---:|---|---|---:|---:|
| Star | min_vertex_cut_witness | 1 | 1 | P | A+D+N+L+C | 5 | false | A+D+N+L+C | 1 | 1 |
| Star | vertex_0_neighbors_removed | 62 | 5 | A+D+N+L+C | P | 1 | true | P | 1 | 1 |
| Star | connected_zero_usable_evidence | 31 | 5 | P+A+D+N+L | C | 1 | true | C | 0 | 0 |
| Star | partitioned_local_service_succeeds | 1 | 1 | P | A+D+N+L+C | 5 | false | A+D+N+L+C | 1 | 1 |
| Star | empty_survivor_set | 63 | 6 | P+A+D+N+L+C | - | 0 | false | - | 0 | 0 |
| Ring | min_vertex_cut_witness | 5 | 2 | P+D | A+N+L+C | 2 | false | A | 1 | 1 |
| Ring | vertex_0_neighbors_removed | 34 | 2 | A+C | P+D+N+L | 2 | false | P | 1 | 1 |
| Ring | connected_zero_usable_evidence | 3 | 2 | P+A | D+N+L+C | 1 | true | - | 0 | 0 |
| Ring | partitioned_local_service_succeeds | 5 | 2 | P+D | A+N+L+C | 2 | false | A | 1 | 1 |
| Ring | empty_survivor_set | 63 | 6 | P+A+D+N+L+C | - | 0 | false | - | 0 | 0 |
| Octahedron | min_vertex_cut_witness | 15 | 4 | P+A+D+N | L+C | 2 | false | L+C | 0 | 0 |
| Octahedron | vertex_0_neighbors_removed | 60 | 4 | D+N+L+C | P+A | 2 | false | P+A | 1 | 2 |
| Octahedron | connected_zero_usable_evidence | 3 | 2 | P+A | D+N+L+C | 1 | true | - | 0 | 0 |
| Octahedron | partitioned_local_service_succeeds | 60 | 4 | D+N+L+C | P+A | 2 | false | P+A | 1 | 2 |
| Octahedron | empty_survivor_set | 63 | 6 | P+A+D+N+L+C | - | 0 | false | - | 0 | 0 |
| Complete K_6 | min_vertex_cut_witness | 62 | 5 | A+D+N+L+C | P | 1 | true | P | 1 | 1 |
| Complete K_6 | vertex_0_neighbors_removed | 62 | 5 | A+D+N+L+C | P | 1 | true | P | 1 | 1 |
| Complete K_6 | connected_zero_usable_evidence | 3 | 2 | P+A | D+N+L+C | 1 | true | - | 0 | 0 |
| Complete K_6 | empty_survivor_set | 63 | 6 | P+A+D+N+L+C | - | 0 | false | - | 0 | 0 |
