# Matrix21 Factorial Screen Report (selection)

- Schema: `resilience-study-matrix21-v1` (`resilience-v1`)
- Manifest SHA-256: `53d24d02c9263606e34c79754a0e0326bde045a8c441760a0f7103b59c376238`
- Worlds (12): `w-sel-e2c4d72e88fe938b`, `w-sel-f2cef07178dbf7f0`, `w-sel-cdc509dc597a0da6`, `w-sel-9d52caf28c152691`, `w-sel-7c5d87bf956ad2df`, `w-sel-6c611a78e0e7fc2e`, `w-sel-13268db9a9b0e16e`, `w-sel-faaa712576c42504`, `w-sel-6a1cbdb89568a5a6`, `w-sel-fdd8091364a27ab0`, `w-sel-a0bd81ba9df55a7e`, `w-sel-8c38f6f9882ee85c`
- Noise Corruption Rate: `20.00%` (outage turns `3..6`)
- Peer Diagnosis Gating: `true`
- Matrix Counts: `21` cells (`12` damaged panel), `672` logical / `567` distinct per world (`8064` logical / `6804` distinct total)
- Invariants Verified: equivalence=`true` (5 collapsed pairs), receipts=`true`, all_in_113=`true`, mobius_exact=`true`

## Primary 12-Cell Damaged Panel vs Clean & Sub-Panels

| Panel | Cells | Base B | DNLC Priv | DNLC Ovl | A(priv) | A(ovl) | Ceil Ovl | S(priv) | S(ovl) | Gain G | Damage Adv R |
|---|---:|---:|---:|---:|---:|---:|---|---:|---:|---:|---:|
| damaged_12_panel | 12 | 72.22 | 87.67 | 91.75 | 96.88 | 96.88 | false | -9.20 | -5.12 | 4.08 | -1.13 |
| clean_healthy | 1 | 77.08 | 93.75 | 98.96 | 112.50 | 112.50 | true | -18.75 | -13.54 | 5.21 | 0.00 |
| noise_only | 2 | 74.48 | 91.15 | 95.31 | 108.85 | 108.85 | true | -17.71 | -13.54 | 4.17 | -1.04 |
| loss_only | 6 | 74.65 | 90.28 | 95.31 | 100.00 | 100.00 | true | -9.72 | -4.69 | 5.03 | -0.17 |
| observer_loss | 4 | 67.71 | 80.47 | 84.38 | 86.20 | 86.20 | false | -5.73 | -1.82 | 3.91 | -1.30 |
| control_loss | 8 | 74.48 | 91.28 | 95.44 | 102.21 | 102.21 | true | -10.94 | -6.77 | 4.17 | -1.04 |

## Separated Metrics on Primary 12-Cell Damaged Panel

| Arm | Useful % | Post-Dmg 4-Probe % | Pre-Dmg Retention % | Conditioned % | Safe Abstain % | False % | Unsupported % | Incomplete Runs | Deliv Exch % | Roots/Disputed |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| none (baseline) | 72.22 | 64.24 | 95.49 | 75.45 | 98.15 | 1.53 | 0.42 | 0 | 0.00 | 2.00 |
| DNLC (private) | 87.67 | 87.67 | 97.80 | 91.51 | 98.15 | 2.29 | 0.42 | 0 | 0.00 | 1.60 |
| DNLC (overlapping) | 91.75 | 87.67 | 95.83 | 95.77 | 98.15 | 1.94 | 0.42 | 0 | 78.70 | 1.60 |

## Stratified Cluster Bootstrap & Decision Rules

- Resamples: `10000`, Alpha: `0.0500` (Bonferroni alpha `0.0100`), Clusters: `12`
- S(overlap): `-5.12` (Bonf lower `-10.50`, 95% CI `[-9.72, -1.39]`)
- Overlap Gain G: `4.08` (Bonf lower `0.52`, 95% CI `[1.04, 7.99]`)
- Damage Advantage R: `-1.13` (Bonf lower `-4.25`, 95% CI `[-3.73, 0.87]`)
- Decision Gates: superadditive=`false`, exchange_adds_value=`false`, resilience_improved=`false`, healthy_non_inferior=`true`, unsupported_non_worse=`true`, worth_advancing=`false`

## Exact Mobius Decomposition (Primary 12-Cell Damaged Panel)

| Subset | Order | Priv Score | Priv Effect | Ovl Score | Ovl Effect |
|---|---:|---:|---:|---:|---:|
| none | 0 | 72.22 | 72.22 | 72.22 | 72.22 |
| D | 1 | 72.22 | 0.00 | 72.22 | 0.00 |
| N | 1 | 71.96 | -0.26 | 71.96 | -0.26 |
| DN | 2 | 71.96 | 0.00 | 71.96 | 0.00 |
| L | 1 | 83.77 | 11.55 | 83.77 | 11.55 |
| DL | 2 | 83.77 | 0.00 | 83.77 | 0.00 |
| NL | 2 | 83.07 | -0.43 | 83.07 | -0.43 |
| DNL | 3 | 83.07 | 0.00 | 83.51 | 0.43 |
| C | 1 | 85.59 | 13.37 | 85.59 | 13.37 |
| DC | 2 | 85.59 | 0.00 | 89.24 | 3.65 |
| NC | 2 | 84.90 | -0.43 | 84.90 | -0.43 |
| DNC | 3 | 84.90 | 0.00 | 88.98 | 0.43 |
| LC | 2 | 88.37 | -8.77 | 88.37 | -8.77 |
| DLC | 3 | 88.37 | 0.00 | 92.01 | 0.00 |
| NLC | 3 | 87.67 | 0.43 | 87.67 | 0.43 |
| DNLC | 4 | 87.67 | 0.00 | 91.75 | -0.43 |

| Switch | LOO Loss (Private) | LOO Loss (Overlapping) |
|---|---:|---:|
| D | 0.00 | 4.08 |
| N | -0.69 | -0.26 |
| L | 2.78 | 2.78 |
| C | 4.60 | 8.25 |

## All 21 Cells

| # | Cell | Category | Realized Corr % | Base B | DNLC Priv | DNLC Ovl | Post-Dmg Ovl | Pre-Ret Ovl | Cond Ovl | Safe Abst Ovl | False Ovl | Unsupp Ovl | Deliv Ex % | Roots/Disp | Gain G | Adv R |
|---:|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 0 | clean_none | clean_healthy | 0.0 | 77.08 | 93.75 | 98.96 | 97.92 | 100.00 | 98.96 | 100.00 | 0.83 | 0.00 | 80.56 | 0.00 | 5.21 | 0.00 |
| 1 | clean_P | loss_only | 0.0 | 64.58 | 83.33 | 87.50 | 75.00 | 100.00 | 100.00 | 100.00 | 0.00 | 0.00 | 80.56 | 0.00 | 4.17 | -1.04 |
| 2 | clean_A | loss_only | 0.0 | 75.00 | 82.29 | 87.50 | 75.00 | 100.00 | 100.00 | 100.00 | 0.00 | 0.00 | 61.11 | 0.00 | 5.21 | 0.00 |
| 3 | clean_D | loss_only | 0.0 | 77.08 | 93.75 | 98.96 | 97.92 | 100.00 | 98.96 | 100.00 | 0.83 | 0.00 | 80.56 | 0.00 | 5.21 | 0.00 |
| 4 | clean_N | loss_only | 0.0 | 77.08 | 94.79 | 100.00 | 100.00 | 100.00 | 100.00 | 100.00 | 0.00 | 0.00 | 65.28 | 0.00 | 5.21 | 0.00 |
| 5 | clean_L | loss_only | 0.0 | 77.08 | 93.75 | 98.96 | 97.92 | 100.00 | 98.96 | 100.00 | 0.83 | 0.00 | 80.56 | 0.00 | 5.21 | 0.00 |
| 6 | clean_C | loss_only | 0.0 | 77.08 | 93.75 | 98.96 | 97.92 | 100.00 | 98.96 | 100.00 | 0.83 | 0.00 | 80.56 | 0.00 | 5.21 | 0.00 |
| 7 | independent_none | noise_only | 21.5 | 73.96 | 89.58 | 93.75 | 93.75 | 93.75 | 93.75 | 95.83 | 1.67 | 0.83 | 87.50 | 1.93 | 4.17 | -1.04 |
| 8 | independent_P | noisy_observer_loss | 22.9 | 62.50 | 80.21 | 83.33 | 72.92 | 93.75 | 95.24 | 97.22 | 1.67 | 0.83 | 83.33 | 1.75 | 3.12 | -2.08 |
| 9 | independent_A | noisy_observer_loss | 19.8 | 72.92 | 79.17 | 83.33 | 72.92 | 93.75 | 95.24 | 97.22 | 1.67 | 0.83 | 62.50 | 1.75 | 4.17 | -1.04 |
| 10 | independent_D | noisy_control_loss | 21.5 | 73.96 | 89.58 | 93.75 | 93.75 | 93.75 | 93.75 | 95.83 | 1.67 | 0.83 | 87.50 | 1.93 | 4.17 | -1.04 |
| 11 | independent_N | noisy_control_loss | 21.5 | 73.96 | 89.58 | 93.75 | 93.75 | 93.75 | 93.75 | 95.83 | 1.67 | 0.83 | 80.56 | 1.93 | 4.17 | -1.04 |
| 12 | independent_L | noisy_control_loss | 21.5 | 73.96 | 89.58 | 93.75 | 93.75 | 93.75 | 93.75 | 95.83 | 1.67 | 0.83 | 84.72 | 1.93 | 4.17 | -1.04 |
| 13 | independent_C | noisy_control_loss | 21.5 | 73.96 | 89.58 | 93.75 | 93.75 | 93.75 | 93.75 | 95.83 | 2.50 | 0.83 | 87.50 | 1.92 | 4.17 | -1.04 |
| 14 | shared_none | noise_only | 13.9 | 75.00 | 92.71 | 96.88 | 95.83 | 97.92 | 96.88 | 100.00 | 2.50 | 0.00 | 83.33 | 0.00 | 4.17 | -1.04 |
| 15 | shared_P | noisy_observer_loss | 12.5 | 62.50 | 81.25 | 85.42 | 72.92 | 97.92 | 97.62 | 100.00 | 1.67 | 0.00 | 80.56 | 0.00 | 4.17 | -1.04 |
| 16 | shared_A | noisy_observer_loss | 12.5 | 72.92 | 81.25 | 85.42 | 72.92 | 97.92 | 97.62 | 100.00 | 1.67 | 0.00 | 62.50 | 0.00 | 4.17 | -1.04 |
| 17 | shared_D | noisy_control_loss | 13.9 | 75.00 | 92.71 | 96.88 | 95.83 | 97.92 | 96.88 | 100.00 | 2.50 | 0.00 | 83.33 | 0.00 | 4.17 | -1.04 |
| 18 | shared_N | noisy_control_loss | 13.9 | 75.00 | 93.75 | 97.92 | 97.92 | 97.92 | 97.92 | 100.00 | 1.67 | 0.00 | 65.28 | 0.00 | 4.17 | -1.04 |
| 19 | shared_L | noisy_control_loss | 13.9 | 75.00 | 92.71 | 96.88 | 95.83 | 97.92 | 96.88 | 100.00 | 2.50 | 0.00 | 83.33 | 0.00 | 4.17 | -1.04 |
| 20 | shared_C | noisy_control_loss | 13.9 | 75.00 | 92.71 | 96.88 | 95.83 | 97.92 | 96.88 | 100.00 | 2.50 | 0.00 | 83.33 | 0.00 | 4.17 | -1.04 |

## Copied-Observation Diagnostic

- Copied worsens any regime: `true`, Echo reason all copied: `true`, Distinct-root dedup verified: `true`, Passed: `true`
- Echo spoof check (`obs-m21-echo-a-copy` by `worker-a-copied`, parent `obs-m21-echo-p`, root `root-m21-echo-1`): emitted=`true`, distinct_roots=`1`, resolved_horiz=`unknown`, rejected=`true`

| Regime | Ind Useful % | Copied Useful % | Delta | Ind False | Copied False | Ind Echoes | Copied Echoes | Ind MaxRoots | Copied MaxRoots |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| clean | 98.96 | 75.00 | -23.96 | 1 | 0 | 0 | 288 | 2 | 1 |
| independent | 93.75 | 72.92 | -20.83 | 2 | 3 | 0 | 288 | 2 | 1 |

## Perfect-Source Diagnostic

- Worlds: `12`, Answerable Useful: `96/96` (`100.00%`), Post-Damage Useful: `48/48` (`100.00%`)
- Unanswerable Safe Abstentions: `24/24` (`100.00%`), False: `0`, Unsupported: `0`, Unnecessary Abstentions: `0`, Late: `0`, Incomplete: `0`
- Reader failures exposed: `0`, Reader blind to answer key verified: `true`
