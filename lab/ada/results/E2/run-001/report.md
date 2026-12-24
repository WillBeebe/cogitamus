# Experiment Report: E2 (e2-seed-7107)

- **Decision:** `advance`
- **Chosen arm:** `verified_prefix_tail` — stable median bytes reduced 56.0%, 0 undetected diffs, p95 delta -650.8 ms
- **Code revision:** `430425f`
- **Model ID:** `capture-sinc-16k-pcm16`
- **Voice hash:** `0a739f72299cb87b`
- **Seed:** `7107`
- **Input provenance:** `synthetic_20short_20long_lan15_wan80`
- **Backend mode:** `nexum_audio_transport_sim`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| full_wav | 80 | 80 | 0 | 0 | 171.2 | 892.0 | 265.0 | 1129.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| sequenced_chunks | 80 | 80 | 0 | 0 | 139.1 | 531.1 | 207.9 | 703.1 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| verified_prefix_tail | 80 | 80 | 0 | 0 | 71.5 | 241.2 | 75.6 | 329.0 | 0.0 | 1.00x | 100.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| full_wav | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 20967116 | 0.0 | 445592 |
| sequenced_chunks | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 17372844 | 0.0 | 445592 |
| verified_prefix_tail | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 9033516 | 0.0 | 445592 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 80 pairs across 20 source clusters (2000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `104.4 ms`, 95% CI `[69.1, 151.4] ms`, mean `189.3 ms`, min `11.8 ms`, max `888.6 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 80 pairs (20 clusters), median `104.4 ms`, 95% CI `[68.3, 151.7] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed E2 gates: stable median bytes reduced 56.0% (>= 30%), 0 undetected diffs, p95 delta -650.8 ms (<= 25 ms), 100%-miss overhead 1.13% with exact single full-WAV fallback (80/80)

## Pending Checks & Remaining Unknowns

- Unknown: Live SSH/WAN relay jitter distribution beyond modeled 15 ms and 80 ms delay profiles

## Next Eligible IDs

- A3, E3

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/runtime/... -run TestRunE2
```

### Rollback

```sh
call runtime.FullWAVFallback() to restore full canonical final WAV validation
```
