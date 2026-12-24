# Experiment Report: A1 (a1-seed7107)

- **Decision:** `advance`
- **Chosen arm:** `A1_ADAPT` — passed A1 gates: recovered 45/45 clipped endings (100.0%), 0 new first-word loss, 0 extra noise submissions, median endpoint movement 20.0 ms (< 40 ms)
- **Code revision:** `430425f`
- **Model ID:** `listen-a1-dsp-v1`
- **Voice hash:** `synthetic-envelope-v1`
- **Seed:** `7107`
- **Input provenance:** `synthetic_envelope_24speech_12noise_3snr`
- **Backend mode:** `offline_dsp`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| A1_ADAPT | 108 | 108 | 0 | 0 | 560.0 | 560.0 | 373.3 | 560.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| A1_S0 | 108 | 108 | 0 | 0 | 520.0 | 560.0 | 359.4 | 560.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 45 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| A1_ADAPT | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 4644480 | 0.0 | 0 |
| A1_S0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 4644480 | 0.0 | 0 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 72 pairs across 24 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `20.0 ms`, 95% CI `[0.0, 40.0] ms`, mean `20.8 ms`, min `0.0 ms`, max `60.0 ms`, interval > 0: `false`
- **Valid-pairs-only sensitivity:** 72 pairs (24 clusters), median `20.0 ms`, 95% CI `[0.0, 40.0] ms`, interval > 0: `false`

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed A1 gates: recovered 45/45 clipped endings (100.0%), 0 new first-word loss, 0 extra noise submissions, median endpoint movement 20.0 ms (< 40 ms)

## Next Eligible IDs

- A2

## Reproduction & Rollback

### Reproduce

```sh
go test -mod=readonly -count=1 -run TestRunA1 ./lab/ada/listen/...
```

### Rollback

```sh
set AdaptiveConfig.Enabled=false or call listen.FallbackDetector(cfg)
```

## A1 Quiet-Speech Measurements

- **Policy SHA-256:** `7441797eb7a595a4942060e063c4cc9dd95840a53be8d041929beac4789ec8c6`
- **Corpus:** 24 utterances + 12 noise-only clips across 3 noise levels (36 clusters)
- **Baseline clipped endings:** 45
- **Adaptive clipped endings:** 0 (recovered 45 -> 100.0%)
- **First-word loss:** baseline=27, adaptive=9, new=0
- **Noise-only false submissions:** baseline=0, adaptive=0, extra=0
- **Endpoint movement:** median=20.0 ms, p95=40.0 ms (gate < 40.0 ms)
- **mic.js fixture cases:** 44
