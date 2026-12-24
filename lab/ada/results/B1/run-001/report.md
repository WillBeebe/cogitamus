# Experiment Report: B1 (b1-seed-7107)

- **Decision:** `advance`
- **Chosen arm:** `syntactic_boundary` — Fari-governed syntactic boundary splitter meets all objective corpus gates with zero safety/filler regressions
- **Code revision:** `430425f`
- **Model ID:** `frozen-token-stream`
- **Voice hash:** `sha256:fixed_voice_control_b1`
- **Seed:** `7107`
- **Input provenance:** `frozen_b1_corpus_v1`
- **Backend mode:** `deterministic_stream_replay`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| clauses_legacy_7w | 30 | 28 | 2 | 0 | 609.0 | 3197.7 | 901.2 | 5000.0 | 718.0 | 0.00x | 0.0% | 0.0% | 14 | 0 |
| punctuation_only | 30 | 25 | 5 | 0 | 430.0 | 5000.0 | 1182.6 | 5000.0 | 718.0 | 1.00x | 0.0% | 0.0% | 17 | 0 |
| syntactic_boundary | 30 | 30 | 0 | 0 | 522.5 | 693.5 | 527.1 | 815.0 | 718.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| clauses_legacy_7w | 721.7 | 819.0 | 0.0 | 0.0 | 0.0 | 0 | 2119 | 0.0 | 0 |
| punctuation_only | 721.7 | 819.0 | 0.0 | 0.0 | 0.0 | 0 | 2119 | 0.0 | 0 |
| syntactic_boundary | 721.7 | 819.0 | 0.0 | 0.0 | 0.0 | 0 | 2119 | 0.0 | 0 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 30 pairs across 30 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `92.0 ms`, 95% CI `[90.0, 138.0] ms`, mean `90.1 ms`, min `-322.0 ms`, max `270.0 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 30 pairs (30 clusters), median `92.0 ms`, 95% CI `[90.0, 138.0] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed all B1 objective corpus gates: median meaningful onset gain 92.0 ms (95% CI [90.0, 138.0]), broken_numbers=0, reversed_meanings=0, filler_starts=0, audible_gaps=0 <= control=14

## Pending Checks & Remaining Unknowns

- Pending: Blinded human reviewer verification of first meaningful word annotations across the 30 streams is pending human annotation (current results report objective deterministic corpus annotations).
- Unknown: Blinded human listening check for prosodic naturalness across clause joins pending human review.
- Unknown: Live Qwen3 token-cadence variance pending private inference slot replay.

## Next Eligible IDs

- B2

## Reproduction & Rollback

### Reproduce

```sh
GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/plan -run TestB1
```

### Rollback

```sh
Set NewB1Splitter(false) / ModeLegacy7Word (ClausesLegacy) to restore the Ada 07 seven-word first-clause cap.
```

## B1 Objective Corpus Defect Audit

| Arm | Streams | Median Onset (ms) | p95* Onset (ms) | Broken Numbers | Reversed Meanings | Filler Starts | Split Names | Unmatched Quotes | Audible Gaps |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| clauses_legacy_7w | 30 | 609.0 | 892.4 | 0 | 2 | 12 | 3 | 0 | 14 |
| punctuation_only | 30 | 387.0 | 697.7 | 5 | 5 | 12 | 3 | 0 | 17 |
| syntactic_boundary | 30 | 522.5 | 693.5 | 0 | 0 | 0 | 0 | 0 | 0 |

_Note: Blinded human reviewer verification of first meaningful word marking is pending human annotation; metrics above reflect frozen deterministic corpus annotations._
