# Cogitamus Pkg 05 — Complete 113-Graph Offline Factorial Screen

- **Schema:** `cogitamus-resilience-screen113-v1` (`resilience-v1`)
- **Designs by Active Controls [0..4]:** `[1 4 12 32 64]` (total `113`)
- **Scheduled Conditions per World:** `21696` (`113 x 3 x 64`)
- **Selection Worlds:** `4` (`w-sel-e2c4d72e88fe938b, w-sel-f2cef07178dbf7f0, w-sel-cdc509dc597a0da6, w-sel-9d52caf28c152691`)
- **Confirmation Worlds:** `4`

## Execution & Receipt Sharing Telemetry

| Split | World ID | Scheduled | Distinct Receipts | Shared Receipts | Distinct Turns | Shared Turns | Catastrophic P+A Useful (%) | All-6 Outage Safe Abstain (%) |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| selection | w-sel-e2c4d72e88fe938b | 21696 | 16044 | 5652 | 7119 | 123057 | 50.00 | 100.00 |
| selection | w-sel-f2cef07178dbf7f0 | 21696 | 13370 | 8326 | 4972 | 125204 | 40.93 | 100.00 |
| selection | w-sel-cdc509dc597a0da6 | 21696 | 12033 | 9663 | 4520 | 125656 | 50.00 | 100.00 |
| selection | w-sel-9d52caf28c152691 | 21696 | 10696 | 11000 | 4746 | 125430 | 50.00 | 100.00 |
| replication | w-rep-7fce3ab9a52d1b23 | 21696 | 14707 | 6989 | 5424 | 124752 | 40.45 | 100.00 |
| replication | w-rep-52216bd97f720a14 | 21696 | 14707 | 6989 | 6328 | 123848 | 41.48 | 100.00 |
| replication | w-rep-7719add98c419d7d | 21696 | 14707 | 6989 | 6328 | 123848 | 41.48 | 100.00 |
| replication | w-rep-03388425874526a0 | 21696 | 9359 | 12337 | 4068 | 126108 | 40.93 | 100.00 |

## Exact Möbius Decomposition (Confirmation Full Screen)

| Endpoint | Baseline B (%) | Additive A (%) | Joint DNLC (%) | Surplus S (pp) | 4-Way m(DNLC) (pp) | Recon Valid | Max Error |
|---|---:|---:|---:|---:|---:|---|---:|
| Private (0 edges) | 28.9062 | 80.4688 | 55.5339 | -24.9349 | +0.0000 | true | 0.00e+00 |
| Full Overlap (6 edges) | 28.9062 | 80.4688 | 71.1589 | -9.3099 | -3.1250 | true | 0.00e+00 |
| Best Sparse (g-DNLC-e05) | 28.9062 | 80.4688 | 71.1589 | -9.3099 | -3.1250 | true | 0.00e+00 |

## Protocol §3 Primary Damaged 12-Cell vs Clean/Healthy

- **Clean/Healthy Overlap Gain G(clean):** `18.7500` pp
- **Damaged 12-Cell Overlap Gain G(damaged):** `17.7083` pp
- **Damage Advantage R = G(damaged) - G(clean):** `-1.0417` pp

| Endpoint | Baseline B (%) | Additive A (%) | Joint DNLC (%) | Surplus S (pp) | 4-Way m(DNLC) (pp) | Recon Valid | Max Error |
|---|---:|---:|---:|---:|---:|---|---:|
| Private (0 edges) | 33.0729 | 99.4792 | 67.4479 | -32.0312 | +0.0000 | true | 0.00e+00 |
| Full Overlap (6 edges) | 33.0729 | 99.4792 | 85.1562 | -14.3229 | -5.2083 | true | 0.00e+00 |

## Edge-Addition Value Contrasts by PriorEdgeCount (0..5)

| Prior Edges | Contrasts | Mean ΔUseful (pp) | Min Δ (pp) | Max Δ (pp) | +/0/− | Mean ΔDelivered | Mean ΔPeerBytes |
|---:|---:|---:|---:|---:|---|---:|---:|
| 0 | 24 | +2.4740 | +0.0000 | +12.5000 | 7/17/0 | +6.1224 | +3061.00 |
| 1 | 54 | +2.6042 | +0.0000 | +12.5000 | 18/36/0 | +6.1224 | +2893.56 |
| 2 | 72 | +2.6042 | +0.0000 | +12.5000 | 24/48/0 | +6.1224 | +2765.27 |
| 3 | 60 | +2.6042 | +0.0000 | +12.5000 | 20/40/0 | +6.1224 | +2674.51 |
| 4 | 30 | +2.6042 | +0.0000 | +12.5000 | 10/20/0 | +6.1224 | +2589.42 |
| 5 | 6 | +2.6042 | +0.0000 | +12.5000 | 2/4/0 | +6.1224 | +2526.19 |

### Edge-Addition Value by Pair and PriorEdgeCount

| Pair | Overall Mean Δ (pp) | k=0 | k=1 | k=2 | k=3 | k=4 | k=5 |
|---|---:|---:|---:|---:|---:|---:|---:|
| D-N | +3.0488 | +2.3438 | +3.1250 | +3.1250 | +3.1250 | +3.1250 | +3.1250 |
| D-L | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 |
| D-C | +12.5000 | +12.5000 | +12.5000 | +12.5000 | +12.5000 | +12.5000 | +12.5000 |
| N-L | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 |
| N-C | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 |
| L-C | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 | +0.0000 |

## Planned 4-Control Density Contrasts (Selection -> Confirmation, Fixed Budget)

- **Selected Sparse Competitor (on SplitSelection):** `g-DNLC-e05` (`2` edges: `D-N, D-C`, selection score `80.0781%`)
- **Fixed Budget Caps:** `MaxChallengesPerCheck=4`, `MaxPeerBytes=4096`, `MaxCalls=64` (all arms within cap: `true`)

| 4-Control Arm | Edges | Useful (%) | Conditioned (%) | Mean Delivered | Mean PeerBytes |
|---|---:|---:|---:|---:|---:|
| DNLC Private (`g-DNLC-e00`) | 0 | 55.5339 | 69.1685 | 0.0000 | 5838.24 |
| Mean of Six 1-Edge Graphs | 1 | 58.1380 | 72.4795 | 6.1224 | 8899.24 |
| Best Sparse (`g-DNLC-e05`) | 2 | 71.1589 | 89.0346 | 9.3021 | 11665.48 |
| DNLC Complete (`g-DNLC-e3f`) | 6 | 71.1589 | 89.0346 | 36.7344 | 22381.14 |

| Contrast | Estimate (pp) |
|---|---:|
| Complete − Private | +15.6250 |
| Complete − Mean(Six 1-Edge) | +13.0208 |
| Complete − Best Sparse | +0.0000 |
| Mean(Six 1-Edge) − Private | +2.6042 |
| Best Sparse − Private | +15.6250 |

## Proposed Pkg 08 Confirmation Manifest Draft

- **Distinct Arms per Trace:** `27` (`32` logical)
- **Proposed Max Paid Calls / Paired World:** `540`
- **Proposed Total Paid Call Ceiling (`4` worlds):** `2160`
