# Experiment Report: F1 (f1-seed-7107)

- **Decision:** `inconclusive`
- **Chosen arm:** `F1-enabled` — offline F1 contract passed (19/19 scenarios, 253 char-split checks, 0 double-asks vs 20 control, 0 leaks, 0 wrong suppressions, holdback median 4.1 us); live-model spot checks pending
- **Code revision:** `430425f`
- **Model ID:** `qwen3-1.7b`
- **Voice hash:** `voice-64spec-frozen-v1`
- **Seed:** `7107`
- **Input provenance:** `synthetic-spec-offline`
- **Backend mode:** `offline-fake-elora`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| F1-enabled | 10 | 10 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| S0-control-disabled | 10 | 10 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| F1-enabled | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |
| S0-control-disabled | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |

## Pending Checks & Remaining Unknowns

- Pending: 3 live-model spot checks pending live inference slot
- Pending: Browser and Safari end-to-end relay delivery pending coordinator integration
- Pending: Broader paraphrase coverage beyond deterministic English matcher deferred to C1
- Unknown: F1 policy source sha256: 70e9756b67f2f07b45e4346b9669fe865bb42d7f059ed61e3f0c91bb5c69e5fe

## Next Eligible IDs

- 07, C1

## Reproduction & Rollback

### Reproduce

```sh
go run -mod=readonly ./lab/ada/cmd/trial f1 --seed 7107 --out lab/ada/results/F1/run-001
```

### Rollback

```sh
Set GuardConfig{Enabled: false} to disable F1 filtering while preserving S0 baseline; revert lab/ada/f1 if needed.
```
