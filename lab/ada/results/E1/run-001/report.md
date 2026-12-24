# Experiment Report: E1 (e1-seed-7107)

- **Decision:** `advance`
- **Chosen arm:** `bounded_final_priority` — worst final queue wait 35.0 ms, median discarded busy reduced 68.0%
- **Code revision:** `430425f`
- **Model ID:** `whisper-fake+qwen3-1.7b`
- **Voice hash:** `186dcc751b78b953`
- **Seed:** `7107`
- **Input provenance:** `synthetic_100races_12paired`
- **Backend mode:** `fake_whisper_qwen_1slot`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| bounded_final_priority | 112 | 112 | 0 | 0 | 334.0 | 365.0 | 317.6 | 373.0 | 411.5 | 0.65x | 5.4% | 94.6% | 0 | 0 |
| immediate_dispatch | 112 | 112 | 0 | 0 | 403.0 | 531.3 | 398.3 | 590.0 | 637.0 | 0.00x | 5.4% | 94.6% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| bounded_final_priority | 409.1 | 706.0 | 8075.0 | 5015.0 | 0.0 | 0 | 865088 | 219.0 | 884736 |
| immediate_dispatch | 650.5 | 955.0 | 15599.0 | 24531.0 | 0.0 | 0 | 865088 | 9254.0 | 999424 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 112 pairs across 29 source clusters (2000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `65.5 ms`, 95% CI `[50.0, 106.0] ms`, mean `80.7 ms`, min `0.0 ms`, max `240.0 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 112 pairs (29 clusters), median `65.5 ms`, 95% CI `[50.0, 103.6] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed deterministic E1 gates: 0 stranded/cross-turn/extra-writes, worst final queue wait 35.0 ms (< 150 ms), median discarded busy reduced 68.0% (353.0 -> 113.0 ms)

## Pending Checks & Remaining Unknowns

- Pending: Real-provider 12-pair Elora interruption check is pending live private Elora slot; current verification used deterministic FakeWhisper + FakeQwen providers.
- Unknown: Real Elora llama-server KV reclamation lag distribution under live GPU load

## Next Eligible IDs

- E2

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/runtime/... -run TestRunE1
```

### Rollback

```sh
set runtime E1 policy to PolicySkipPreviewFallback (skip preview when final waiting or capacity uncertain)
```
