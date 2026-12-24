# Pkg 12 Independent Replication on Unseen Scene Families (`g-DNLC-e05`)

- **ExecutionMode**: `deterministic-reader`
- **RunPhase**: `pilot`
- **ContractVersion**: `resilience-v1`
- **Frozen Design**: `g-DNLC-e05` (`77cb8dcb6ea30e758a8b369726dbf047e3ee98b2a5b20cf8c381e4976fdfaca8`)
- **Worlds Evaluated**: `24` paired unseen worlds across `3` disjoint families (`3` damaged cells/world)
- **Report Digest**: `7855961acd3c76af3ee8aed741b68af41f00599e2a17609df63e2f9d3511a7a4`

> No live-CPU or external LLM inference claims are made; all probe readings and routing decisions run under the blinded `deterministic-reader` `pilot` protocol.

## 1. Unseen Scene Families (Disjoint from `dev/prc/sel/cnf/rep`)

| Family | Stratum | Seed Range | Worlds | Clean Priv | Clean Frozen | Dmg None | Dmg LC Priv | Dmg DNLC Priv | Dmg Frozen | Dmg Full | Frozen Gain vs Priv | Unclamped Unsupported / Trials |
|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| `fam-scn-orchard` | `unseen-orchard` | `0x6000..0x6fff` | 8 | 92.19 | 96.88 | 64.58 | 86.98 | 84.90 | 87.50 | 87.50 | +2.60 | 0 / 320 |
| `fam-scn-transit` | `unseen-transit` | `0x7000..0x7fff` | 8 | 89.06 | 95.31 | 72.40 | 83.33 | 79.69 | 85.42 | 86.46 | +5.73 | 0 / 320 |
| `fam-scn-studio` | `unseen-studio` | `0x8000..0x8fff` | 8 | 89.06 | 96.88 | 64.58 | 83.33 | 80.73 | 88.02 | 88.02 | +7.29 | 0 / 320 |

## 2. Bootstrap & Rare-Failure Bounds Summary (10,000 Resamples, Alpha 0.05, FamilySize 5)

- **Frozen Damaged Rate (`frozen_damaged_rate`)**: `86.98`
- **Frozen Gain vs Private (`frozen_gain_vs_private`)**: `+5.21` (95% Bonferroni lower `2.95`)
- **Frozen Gain vs Best Private (`frozen_gain_vs_best_private`, LC)**: `+2.43` (95% Bonferroni lower `-0.35`)
- **Frozen Gain vs None (`frozen_gain_vs_none`)**: `+19.79` (95% Bonferroni lower `11.98`)
- **Healthy Service Drop (`healthy_service_drop`, DNLC priv - frozen)**: `-6.25` (95% Bonferroni upper `-3.12`, `healthy_non_inferior=true`)
- **Healthy Drop vs Best Private (`healthy_drop_vs_best_private`, LC priv - frozen)**: `-2.60` (95% Bonferroni upper `1.04`)
- **Unsupported Rate Rise (`unsupported_rate_rise`)**: `+0.00` (95% Bonferroni upper `0.00`, `unsupported_non_worse=true`)
- **Full Minus Frozen (`full_minus_frozen`)**: `+0.35`
- **Decision Gates**: `frozen_beats_private_damaged=true`, `frozen_beats_none_damaged=true`, `healthy_non_inferior=true`, `unsupported_non_worse=true`, `rare_failure_gate_pass=true`, `logical_collapse_27_verified=true`
- **27-Condition Logical Collapse Verified**: `true`
- **Frozen Unclamped Unsupported Failures**: `0 / 960` (Clopper-Pearson cluster upper `0.1173`, conservative upper `0.1919`)
- **Full Unclamped Unsupported Failures**: `0 / 960`

## 3. Model Placements via `ModelDirectory`

| Placement | Diverse Pair OK | Outage Cluster | Surviving Models | Digests Recomputed | Private Mean | Frozen Mean | Frozen Gain vs Private |
|---|---|---|---:|---|---:|---:|---:|
| `diverse_cross_cluster` | true | `cluster-edge-a` (T>=3) | 1 | true (96 modified) | 76.04 | 79.17 | +3.12 |
| `colocated_single_source` | false | `cluster-single-01` (T>=3) | 0 | true (192 modified) | 33.33 | 33.33 | +0.00 |

## 4. Counterexamples Where `g-DNLC-e05` Gains Vanish or Invert

| Counterexample | Verified | Private | Frozen (`g-DNLC-e05`) | Full | Frozen Gain | Full - Frozen | False Answers (Priv / Frozen / Full) |
|---|---|---:|---:|---:|---:|---:|---|
| `cx_l_to_c_depth_offline` | true | 87.50 | 87.50 | 100.00 | +0.00 | +12.50 | 0 / 0 / 0 |
| `cx_common_source_outage` | true | 37.50 | 37.50 | 37.50 | +0.00 | +0.00 | 0 / 0 / 0 |
| `cx_correlated_systematic_bias` | true | 87.50 | 87.50 | 87.50 | +0.00 | +0.00 | 0 / 1 / 1 |
| `cx_ambiguous_reflection` | true | 75.00 | 75.00 | 75.00 | +0.00 | +0.00 | 0 / 0 / 0 |

## 5. Caller Interface Sketch (Normal & Error Paths)

- **Normal path**: Caller builds an unseen world (`ValidateSceneWorldPair == nil`, `Plan.Validate() == nil`, non-empty `TransformLineage`), adapts via `EpisodeFromSceneWorld`, executes `replay.NewConfiguredRouter(WithControlMask, WithChallengeEdges, WithPeerDiagnosisForMissingFields(true))` -> `replay.AnswerProbes` -> `grader.GradeEpisodeResolutions`, and feeds un-clamped `rep.UnsupportedAnswerCount` into `stats.FailureCluster{Trials, Failures}` -> `stats.ComputeRareFailureBounds` returning valid metrics with `err == nil`.
- **Error path**: The existing interfaces fail closed via standard Go errors without extra wrappers — e.g. `ModelDirectory.SelectDiversePair` returns `model.ErrNoDiverseFailureDomain` on colocated placements (and `model.ErrModelNotFound` after single-source cluster outage), while `ValidateSceneWorldPair` / `stats.ComputeRareFailureBounds` reject invalid plans, missing `TransformLineage`, or clamped/out-of-bounds `Failures > Trials` with `stats.ErrInvalidBoundInput`.
