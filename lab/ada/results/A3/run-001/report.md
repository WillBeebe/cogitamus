# Experiment Report: A3 (a3-seed7107)

- **Decision:** `retire`
- **Chosen arm:** `A3_FIXED_560` — new false finals: 2 (must be 0)
- **Code revision:** `430425f`
- **Model ID:** `a2-locked-plus-a3-fari-v1`
- **Voice hash:** `e2-verified-prefix-tail-v1`
- **Seed:** `7107`
- **Input provenance:** `shadow_100turns_40longpauses_breaths_corrections_overlaps`
- **Backend mode:** `offline_shadow_endpoint_replay`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| A3_ADAPTIVE_SHADOW | 100 | 98 | 2 | 0 | 479.0 | 805.6 | 598.2 | 5000.0 | 290.0 | 1.00x | 97.9% | 0.0% | 0 | 0 |
| A3_FIXED_560 | 100 | 72 | 28 | 0 | 719.0 | 5000.0 | 1915.1 | 5000.0 | 290.0 | 0.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| A3_ADAPTIVE_SHADOW | 290.0 | 290.0 | 0.0 | 0.0 | 0.0 | 0 | 760236 | 0.0 | 0 |
| A3_FIXED_560 | 290.0 | 290.0 | 0.0 | 0.0 | 0.0 | 0 | 760236 | 0.0 | 0 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 45 pairs across 45 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `240.0 ms`, 95% CI `[240.0, 240.0] ms`, mean `185.3 ms`, min `-340.0 ms`, max `240.0 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 45 pairs (45 clusters), median `240.0 ms`, 95% CI `[240.0, 240.0] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `false` (`retire`)
- **Checks:** safety=`false`, reliability=`false`, speed=`true`, tail=`true`, workload=`true`
- **Action:** STOP AND ROLLBACK REQUIRED (safety invariant violated)
- new false finals: 2 (must be 0)

## Pending Checks & Remaining Unknowns

- Pending: Live supervised private trial with consenting speaker (shadow replay alone does not authorize unsupervised release): Move only to a supervised private trial
- Unknown: Live acoustic room variance and real-time ASR endpoint jitter under supervised private trial
- Unknown: Exploratory p95 on N=100 shadow turns is not a population tail guarantee

## Next Eligible IDs

- None

## Reproduction & Rollback

### Reproduce

```sh
GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/listen/a3/... -run TestRunA3
```

### Rollback

```sh
use a3.Fixed560Fallback() (or DefaultEndpointController(pred, false)) to reinstate 560 ms and retain preview-only decisions
```

## A3 Shadow-Mode Adaptive Endpoint Summary

- **Policy SHA-256:** `82437a8341de22827615ef1f4a88e8fef1188372097532b4139907a7714da98f`
- **Live rollout status:** Move only to a supervised private trial (live supervised private trial pending; shadow-mode replay only)
- **Corpus:** 100 labeled turns (45 complete, 40 long pauses 420-900 ms, 5 breaths, 5 deliberate corrections, 5 overlapping sounds), actual voiced-end labeled=true, A2 weights frozen=true
- **Accepted thresholds (ppm):** 320 ms (conf >= 840000, cont <= 80000), 400 ms (conf >= 720000, cont <= 140000), 480 ms (conf >= 600000, cont <= 200000)
- **Safety:** false finals=2 (control=28, new=2), clipped words=0 (control=0, new=0), undetected E2 audio diffs=0
- **Speed & tail:** complete-turn median gain=240.0 ms (95% CI [240.0, 240.0] ms, 10000 draws), overall p95 delta=-4194.4 ms (valid-only=50.0 ms), valid turns < 500 ms=84 (control=0)
- **E2 transport:** verified prefix/tail=97, safe full-WAV fallback=3

### Risk vs Delay Curve

| Base Conf (ppm) | False Finals | New FF | Clipped | Early Releases | <500ms Valid | Complete Med Gain (ms) | Mean Gate (ms) | Valid p95 Delta (ms) | Shadow Gate |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|:---:|
| 150000 | 10 | 10 | 4 | 94 | 80 | 240.0 | 344.6 | 52.4 | false |
| 250000 | 10 | 10 | 4 | 94 | 80 | 240.0 | 344.6 | 52.4 | false |
| 350000 | 9 | 9 | 4 | 94 | 81 | 240.0 | 344.6 | 52.1 | false |
| 450000 | 9 | 9 | 4 | 94 | 81 | 240.0 | 344.6 | 52.1 | false |
| 550000 | 3 | 3 | 0 | 94 | 87 | 240.0 | 347.8 | 50.3 | false |
| 600000 | 2 | 2 | 0 | 94 | 84 | 240.0 | 351.8 | 50.0 | false |
| 700000 | 0 | 0 | 0 | 94 | 82 | 240.0 | 358.2 | 49.4 | true |
| 800000 | 0 | 0 | 0 | 90 | 0 | 160.0 | 432.6 | 49.4 | true |
| 900000 | 0 | 0 | 0 | 82 | 0 | 80.0 | 504.6 | 49.4 | false |
| 960000 | 0 | 0 | 0 | 76 | 0 | 80.0 | 509.4 | 49.4 | false |

### Explicit Abstention Cases (Summary)

- Total explicit abstention/hold cases at accepted threshold: 54
