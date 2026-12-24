# Experiment Report: B3 (b3-seed-7107)

- **Decision:** `advance`
- **Chosen arm:** `dual_sketch` — Bounded dual nonverbal sketches on 1 LLM slot beat single draft on corrected turns and cut discarded work within 1.25x busy budget with 0 semantic/safety errors
- **Code revision:** `430425f`
- **Model ID:** `deterministic-b3-hypothesis-oracle`
- **Voice hash:** `sha256:fixed_voice_control_b3`
- **Seed:** `7107`
- **Input provenance:** `frozen_b3_ambiguous_prefix_corpus_v1`
- **Backend mode:** `deterministic_b2_dag_a2_pause_oracle`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| defer | 40 | 40 | 0 | 0 | 478.0 | 478.0 | 468.1 | 478.0 | 478.0 | 0.69x | 0.0% | 0.0% | 0 | 0 |
| dual_sketch | 40 | 40 | 0 | 0 | 205.7 | 478.0 | 223.6 | 478.0 | 503.9 | 0.72x | 100.0% | 0.0% | 0 | 0 |
| single_draft | 40 | 40 | 0 | 0 | 252.0 | 326.0 | 206.6 | 326.0 | 695.0 | 0.00x | 35.0% | 65.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| defer | 468.1 | 478.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |
| dual_sketch | 496.3 | 533.6 | 0.0 | 1308.1 | 0.0 | 0 | 0 | 0.0 | 0 |
| single_draft | 630.7 | 739.0 | 0.0 | 5028.0 | 0.0 | 0 | 0 | 832.0 | 0 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 26 pairs across 14 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `60.3 ms`, 95% CI `[60.3, 76.0] ms`, mean `35.2 ms`, min `-230.0 ms`, max `88.3 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 26 pairs (14 clusters), median `60.3 ms`, 95% CI `[60.3, 76.0] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed all B3 gates: corrected-turn median gain 60.3 ms (95% CI [60.3, 76.0]), discarded work cut 74.0%, total busy ratio 0.79x (<= 1.25x), 0 invented facts, 0 stale negations, peak LLM slots=1

## Pending Checks & Remaining Unknowns

- Unknown: Live Qwen3 token-generation timing variance under real Elora slot load pending private-slot confirmation.

## Next Eligible IDs

- B4, E4

## Reproduction & Rollback

### Reproduce

```sh
GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/plan/b3/...
```

### Rollback

```sh
Use b3.SingleJobFallback() to disable dual-sketch branching and revert to single-job/defer.
```

## B3 Two-Hypothesis Sketch Analysis

- **Held-out prefixes:** `40` (`26` corrected, `10` late negation)
- **Single LLM slot invariant:** `max=1`, `peak_observed=1`
- **Abstentions:** A2=`7`, B3 explicit defer=`5`
- **Corrected-turn latency gain (SingleDraft minus DualSketch):** median `60.3 ms`, 95% cluster bootstrap CI `[60.3, 76.0] ms` (10000 draws)
- **Discarded work reduction vs SingleDraft:** `74.0%`
- **Busy time ratio vs SingleDraft:** total `0.787x`, median `0.725x` (gate `<= 1.25x`)
- **Branch structural compute cost:** median `11.0 ms`, mean `8.5 ms`, max `12.0 ms`
- **Correction & safety outcomes:** corrected satisfied `26/26`, late negations satisfied `10/10`, invented facts `0`, stale negations `0`

### Stratified by A2 Pause Confidence

| Stratum | Prefixes | Corrected | Late Neg | DualSketch | SingleDraft | Defer | Abstentions | Corr Med Gain (ms) | Discard Cut (%) | Mean Branch Cost (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| high | 10 | 6 | 2 | 6 | 4 | 0 | 0 | 76.0 | 69.7% | 8.0 |
| medium | 12 | 8 | 4 | 12 | 0 | 0 | 0 | 60.3 | 74.2% | 10.5 |
| low | 11 | 8 | 3 | 11 | 0 | 0 | 0 | 60.3 | 68.5% | 10.1 |
| abstain | 7 | 4 | 1 | 2 | 0 | 5 | 5 | -202.0 | 91.6% | 3.1 |

