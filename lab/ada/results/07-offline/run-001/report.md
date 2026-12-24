# Experiment Report: 07-offline (offline-seed-7107)

- **Decision:** `advance`
- **Selection note:** all 6 deterministic offline protocol checks passed (420 pause-sweep combinations)
- **Code revision:** `430425f86e41`
- **Model ID:** `qwen3-1.7b`
- **Voice hash:** `voice-64spec-frozen-v1`
- **Seed:** `7107`
- **Input provenance:** `synthetic-spec-offline`
- **Backend mode:** `offline-fake-elora`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ALL | 6 | 6 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ALL | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |

## Pending Checks & Remaining Unknowns

- Pending: 5x5 pilot on consented human recordings pending
- Pending: 60-turn AB/BA confirmation on 30 held-out human utterances pending
- Pending: 10-turn live Safari hardware check pending

## Next Eligible IDs

- 07-pilot

## Reproduction & Rollback

### Reproduce

```sh
go run -mod=readonly ./lab/ada/cmd/trial offline --manifest lab/ada/testdata/manifest.json --seed 7107
```

### Rollback

```sh
Set SpeculationEnabled=false (fall back to S0); all F1/F2 fixes remain intact.
```
