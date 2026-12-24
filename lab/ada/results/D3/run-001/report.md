# Experiment Report: D3 (d3-seed7107)

- **Decision:** `advance`
- **Chosen arm:** `silent_speculative` — Passed all D3 gates: 0 unauthorized audio/text, 0 leaked predictor updates across 40 turns + 16 stop/evict races, 100.0% exact PCM byte-parity (20/20 promoted), overall 40-turn median saving 55.1 ms (>= 40 ms; stable 20-turn median 118.6 ms, 95% CI [115.1, 120.6] ms), peak RAM 47946 B (<= 64000 B), worker overhead reported separately (median 114.2 ms).
- **Code revision:** `430425f`
- **Model ID:** `ada-voice-64spec-v1`
- **Voice hash:** `sha256:291b057ff63c0e36174e22ddb03324aeddfb95a5959c7f398372a56d0afb20ba`
- **Seed:** `7107`
- **Input provenance:** `synthetic_b2_dag_clause_corpus_v1`
- **Backend mode:** `pure_go_isolated_speculative_worker`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| normal_synthesis | 40 | 40 | 0 | 0 | 119.9 | 126.5 | 119.8 | 129.9 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| silent_speculative | 40 | 40 | 0 | 0 | 57.1 | 124.5 | 60.9 | 126.5 | 0.0 | 1.00x | 50.0% | 50.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| normal_synthesis | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 1750084 | 0.0 | 47946 |
| silent_speculative | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 1750084 | 0.0 | 47946 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 40 pairs across 40 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `55.1 ms`, 95% CI `[-0.3, 115.1] ms`, mean `58.9 ms`, min `-0.5 ms`, max `128.1 ms`, interval > 0: `false`
- **Valid-pairs-only sensitivity:** 40 pairs (40 clusters), median `55.1 ms`, 95% CI `[-0.3, 115.1] ms`, interval > 0: `false`

## Pending Checks & Remaining Unknowns

- Unknown: Real browser WebWorker + AudioWorklet scheduling jitter under concurrent capture and UI load (evaluated in E3/E4)

## Next Eligible IDs

- A4, C4, D4, E4

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/voice/d3/...
```

### Rollback

```sh
switch controller to d3.DisabledFallback() (normal final-clause synthesis only)
```

## D3 Safety, Parity & RAM Bound Summary

| Metric | Observed | Gate |
|---|---:|---:|
| Unauthorized audio emissions | 0 | 0 |
| Unauthorized visible text | 0 | 0 |
| Leaked predictor mutations | 0 | 0 |
| Promoted trials exact PCM byte-parity | 20/20 (100.0%) | 100.0% |
| Overall 40-turn median latency saving | 55.13 ms | >= 40.00 ms |
| Stable 20-turn median saving (95% CI) | 118.59 ms ([115.14, 120.63] ms) | CI low > 0 |
| Late-change 20-turn median saving | -0.40 ms | zero leaks |
| Peak silent PCM RAM per turn | 47946 B | <= 64000 B |
| Stop & eviction race audits | 16 passed / 16 | all pass |

## Worker Overhead (Reported Separately)

- **Median speculative worker render overhead (virtual model):** `114.25 ms`
- **Mean speculative worker render overhead (virtual model):** `114.46 ms`
- **Total speculative worker busy time (40 turns):** `4578.50 ms`
- **Discarded speculative worker busy time (20 late changes):** `2273.87 ms`
- **Median real Go parametric synth wall time:** `0.841 ms`
- **Voice specialists preserved:** `64`
- **Fari 4 policy SHA-256:** `dfbdabcfb8a1e996395fd1de0177fe852d24d45c70ec53a985c27f2866882295`
