# Experiment Report: E3 (e3-seed7107)

- **Decision:** `advance`
- **Chosen arm:** `bounded_priority` — 0 dropped capture frames, 0 audio gaps, p95 lateness under load reduced 92.4% (AudioWorklet) and 95.3% (ScriptProcessor) with bounded queues and tracked peak memory
- **Code revision:** `430425f`
- **Model ID:** `browser-scheduler-e3`
- **Voice hash:** `sha256:291b057ff63c0e36174e22ddb03324aeddfb95a5959c7f398372a56d0afb20ba`
- **Seed:** `7107`
- **Input provenance:** `synthetic_30turns_3regimes_e2_d2`
- **Backend mode:** `safari_worklet_and_scriptprocessor_sim`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| bounded_priority | 60 | 60 | 0 | 0 | 1.8 | 14.3 | 5.7 | 60.7 | 186.8 | 0.56x | 0.0% | 0.0% | 0 | 0 |
| fallback_capped | 60 | 60 | 0 | 0 | 5.1 | 17.7 | 7.3 | 23.1 | 278.2 | 0.83x | 0.0% | 0.0% | 177 | 0 |
| legacy_worker | 60 | 60 | 0 | 0 | 12.0 | 137.2 | 45.5 | 432.0 | 333.6 | 0.00x | 0.0% | 0.0% | 2144 | 1083 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| bounded_priority | 229.1 | 897.8 | 0.0 | 0.0 | 0.0 | 0 | 15547489 | 0.0 | 49505 |
| fallback_capped | 323.1 | 952.9 | 0.0 | 0.0 | 0.0 | 0 | 19885745 | 0.0 | 44391 |
| legacy_worker | 380.3 | 964.3 | 0.0 | 0.0 | 0.0 | 0 | 22002163 | 0.0 | 381688 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 60 pairs across 60 source clusters (2000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `9.4 ms`, 95% CI `[7.0, 14.2] ms`, mean `39.9 ms`, min `4.0 ms`, max `418.2 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 60 pairs (60 clusters), median `9.4 ms`, 95% CI `[7.0, 14.2] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed E3 simulation gates on both Safari AudioWorklet (0 capture drops, 0 audio gaps, p95 lateness under load -92.4%, actual audio misses=0 vs 11ms planner misses=191, peak RAM=12921 B) and ScriptProcessor fallback (0 capture drops, 0 audio gaps, p95 lateness under load -95.3%, actual audio misses=0 vs 11ms planner misses=128, peak RAM=49505 B); real Safari browser device check remains pending

## Pending Checks & Remaining Unknowns

- Pending: pending: real Safari browser device verification (AudioWorklet and ScriptProcessor fallback on target macOS/iOS hardware)
- Unknown: Real macOS/iOS Safari WebKit GC pauses, compositor thread preemption, and CoreAudio hardware callback jitter require on-device browser verification

## Next Eligible IDs

- E4

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/runtime/e3/... -run TestRunE3
```

### Rollback

```sh
call e3.FallbackCappedScheduler(backend) to restore capped existing worker with eager generation off under load
```

## E3 Audio Render Quanta vs 11 ms Planner Budget

| Profile | Backend | Sample Rate (Hz) | Frames | Real Audio Quantum (ms) | 11 ms Planner Budget (ms) |
|---|---|---:|---:|---:|---:|
| safari_worklet_48k_128 | safari_audioworklet | 48000 | 128 | 2.667 | 11.0 |
| safari_worklet_44k1_128 | safari_audioworklet | 44100 | 128 | 2.902 | 11.0 |
| safari_scriptproc_48k_2048 | safari_scriptprocessor | 48000 | 2048 | 42.667 | 11.0 |
| safari_scriptproc_44k1_4096 | safari_scriptprocessor | 44100 | 4096 | 92.880 | 11.0 |

## Separate Safari Backend Comparison

| Backend | Mode | Dropped Capture | Audio Gaps | Actual Audio Misses | 11 ms Planner Misses | Load p95 Lateness (ms) | Cancel p50 (ms) | Peak RAM (bytes) |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| safari_audioworklet | legacy_worker | 1047 | 2055 | 2055 | 32 | 10.553 | 1.696 | 15417 |
| safari_audioworklet | bounded_priority | 0 | 0 | 0 | 191 | 0.797 | 0.252 | 12921 |
| safari_audioworklet | fallback_capped | 0 | 177 | 177 | 125 | 2.014 | 0.934 | 12921 |
| safari_scriptprocessor | legacy_worker | 36 | 89 | 89 | 157 | 289.056 | 46.145 | 381688 |
| safari_scriptprocessor | bounded_priority | 0 | 0 | 0 | 128 | 13.550 | 0.120 | 49505 |
| safari_scriptprocessor | fallback_capped | 0 | 0 | 0 | 147 | 17.140 | 2.896 | 44391 |
