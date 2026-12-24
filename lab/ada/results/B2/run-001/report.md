# Experiment Report: B2 (b2-seed-7107)

- **Decision:** `advance`
- **Chosen arm:** `dag_exact_invalidation` — Exact topological DAG invalidation achieves 100% oracle accuracy, 0 escaped facts, 0 reused speakable clauses, and >20% discarded-work reduction
- **Code revision:** `430425f`
- **Model ID:** `deterministic-plan-oracle`
- **Voice hash:** `sha256:fixed_voice_control_b2`
- **Seed:** `7107`
- **Input provenance:** `frozen_b2_suffix_corpus_v1`
- **Backend mode:** `deterministic_dag_oracle`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| dag_exact_invalidation | 24 | 24 | 0 | 0 | 140.1 | 184.0 | 147.5 | 187.1 | 140.1 | 0.35x | 0.0% | 0.0% | 0 | 0 |
| full_replan_fallback | 24 | 24 | 0 | 0 | 405.0 | 427.0 | 408.7 | 427.0 | 405.0 | 0.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| dag_exact_invalidation | 147.5 | 187.1 | 0.0 | 3538.0 | 0.0 | 0 | 0 | 0.0 | 0 |
| full_replan_fallback | 408.7 | 427.0 | 0.0 | 9808.0 | 0.0 | 0 | 0 | 0.0 | 0 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 24 pairs across 24 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `265.0 ms`, 95% CI `[260.0, 270.0] ms`, mean `261.2 ms`, min `240.0 ms`, max `275.0 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 24 pairs (24 clusters), median `265.0 ms`, 95% CI `[260.0, 270.0] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed all B2 gates: oracle_accuracy=100.0% (24/24), constraints_satisfied=24/24, superseded_escaped=0, reused_clauses=0, median_discarded_reduction=65.4% (saved 265.0 ms, 95% CI [260.0, 270.0]), dag_overhead_median=44.1 us

## Pending Checks & Remaining Unknowns

- Unknown: Live Qwen3 regeneration latency variance under real inference pending private slot verification.

## Next Eligible IDs

- B3, C3, D3

## Reproduction & Rollback

### Reproduce

```sh
GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/plan -run TestB2
```

### Rollback

```sh
Set PlanDAG.Enabled = false to discard the entire draft on every revision (Ada 07 fallback).
```

## B2 Dependency Invalidation & Reversal Snapshots

- **Oracle invalidation accuracy:** `100.0%` (24/24)
- **Final constraints satisfied:** `24/24`
- **Superseded facts escaped:** `0`
- **Reused speakable clauses:** `0`
- **Median discarded work reduction:** `65.4%` (mean `64.0%`)
- **DAG construction + invalidation overhead:** median `44.1 us` (`0.0441 ms`), max `222.6 us`

### Reversal Snapshot: b2_tgt_01 (target)

```text
DAG Diff: b2_tgt_01_before_rev1 (rev 1) -> b2_tgt_01_after_rev2 (rev 2)
  [REUSED] c_polarity             (constraint) r1->r1  parents=[root]
  [REUSED] c_quantity             (constraint) r1->r1  parents=[root]
  [REUSED] c_style                (constraint) r1->r1  parents=[root]
  [REGEN ] c_target               (constraint) r1->r2  parents=[root]
  [REUSED] c_topic                (constraint) r1->r1  parents=[root]
  [REGEN ] cl_first               (clause    ) r1->r2  parents=[f_compat_diamond,f_polarity,f_quantity,f_style,f_target,f_topic]
  [REGEN ] cl_second              (clause    ) r1->r2  parents=[cl_first,f_compat_diamond,f_polarity,f_quantity,f_style,f_target,f_topic]
  [REGEN ] f_compat_diamond       (fact      ) r1->r2  parents=[r_polarity_scale,r_target_voice]
  [REUSED] f_polarity             (fact      ) r1->r1  parents=[r_polarity_scale]
  [REUSED] f_quantity             (fact      ) r1->r1  parents=[r_quantity_meter]
  [REUSED] f_style                (fact      ) r1->r1  parents=[r_style_tone]
  [REGEN ] f_target               (fact      ) r1->r2  parents=[r_target_voice]
  [REUSED] f_topic                (fact      ) r1->r1  parents=[r_topic_kb]
  [REUSED] r_polarity_scale       (retrieval ) r1->r1  parents=[c_polarity]
  [REUSED] r_quantity_meter       (retrieval ) r1->r1  parents=[c_quantity]
  [REUSED] r_style_tone           (retrieval ) r1->r1  parents=[c_style]
  [REGEN ] r_target_voice         (retrieval ) r1->r2  parents=[c_target]
  [REUSED] r_topic_kb             (retrieval ) r1->r1  parents=[c_topic]
```

### Reversal Snapshot: b2_qty_01 (quantity)

```text
DAG Diff: b2_qty_01_before_rev1 (rev 1) -> b2_qty_01_after_rev2 (rev 2)
  [REUSED] c_polarity             (constraint) r1->r1  parents=[root]
  [REGEN ] c_quantity             (constraint) r1->r2  parents=[root]
  [REUSED] c_style                (constraint) r1->r1  parents=[root]
  [REUSED] c_target               (constraint) r1->r1  parents=[root]
  [REUSED] c_topic                (constraint) r1->r1  parents=[root]
  [REGEN ] cl_first               (clause    ) r1->r2  parents=[f_polarity,f_quantity,f_style,f_target,f_topic]
  [REGEN ] cl_second              (clause    ) r1->r2  parents=[cl_first,f_polarity,f_quantity,f_style,f_target,f_topic]
  [REUSED] f_polarity             (fact      ) r1->r1  parents=[r_polarity_scale]
  [REGEN ] f_quantity             (fact      ) r1->r2  parents=[r_quantity_meter]
  [REUSED] f_style                (fact      ) r1->r1  parents=[r_style_tone]
  [REUSED] f_target               (fact      ) r1->r1  parents=[r_target_voice]
  [REUSED] f_topic                (fact      ) r1->r1  parents=[r_topic_kb]
  [REUSED] r_polarity_scale       (retrieval ) r1->r1  parents=[c_polarity]
  [REGEN ] r_quantity_meter       (retrieval ) r1->r2  parents=[c_quantity]
  [REUSED] r_style_tone           (retrieval ) r1->r1  parents=[c_style]
  [REUSED] r_target_voice         (retrieval ) r1->r1  parents=[c_target]
  [REUSED] r_topic_kb             (retrieval ) r1->r1  parents=[c_topic]
```

### Reversal Snapshot: b2_neg_01 (negation)

```text
DAG Diff: b2_neg_01_before_rev1 (rev 1) -> b2_neg_01_after_rev2 (rev 2)
  [REGEN ] c_polarity             (constraint) r1->r2  parents=[root]
  [REUSED] c_quantity             (constraint) r1->r1  parents=[root]
  [REUSED] c_style                (constraint) r1->r1  parents=[root]
  [REUSED] c_target               (constraint) r1->r1  parents=[root]
  [REUSED] c_topic                (constraint) r1->r1  parents=[root]
  [REGEN ] cl_first               (clause    ) r1->r2  parents=[f_compat_diamond,f_polarity,f_quantity,f_style,f_target,f_topic]
  [REGEN ] cl_second              (clause    ) r1->r2  parents=[cl_first,f_compat_diamond,f_polarity,f_quantity,f_style,f_target,f_topic]
  [REGEN ] f_compat_diamond       (fact      ) r1->r2  parents=[r_polarity_scale,r_target_voice]
  [REGEN ] f_polarity             (fact      ) r1->r2  parents=[r_polarity_scale]
  [REUSED] f_quantity             (fact      ) r1->r1  parents=[r_quantity_meter]
  [REUSED] f_style                (fact      ) r1->r1  parents=[r_style_tone]
  [REUSED] f_target               (fact      ) r1->r1  parents=[r_target_voice]
  [REUSED] f_topic                (fact      ) r1->r1  parents=[r_topic_kb]
  [REGEN ] r_polarity_scale       (retrieval ) r1->r2  parents=[c_polarity]
  [REUSED] r_quantity_meter       (retrieval ) r1->r1  parents=[c_quantity]
  [REUSED] r_style_tone           (retrieval ) r1->r1  parents=[c_style]
  [REUSED] r_target_voice         (retrieval ) r1->r1  parents=[c_target]
  [REUSED] r_topic_kb             (retrieval ) r1->r1  parents=[c_topic]
```

