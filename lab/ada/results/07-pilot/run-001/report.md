# Experiment Report: 07-pilot (pilot-seed-7107)

- **Decision:** `inconclusive`
- **Chosen arm:** `P300` — selected P300 with largest eligible median paired gain 260.0 ms (no competing arm within 25 ms band) (offline dry-run; human-clip pilot and confirmation still pending)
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
| P300 | 5 | 5 | 0 | 0 | 800.0 | 936.0 | 798.0 | 970.0 | 685.0 | 1.37x | 80.0% | 60.0% | 0 | 0 |
| P400 | 5 | 5 | 0 | 0 | 855.0 | 900.0 | 846.0 | 900.0 | 620.0 | 1.24x | 100.0% | 60.0% | 0 | 0 |
| R300 | 5 | 5 | 0 | 0 | 940.0 | 964.0 | 910.0 | 970.0 | 620.0 | 1.24x | 80.0% | 60.0% | 0 | 0 |
| R400 | 5 | 5 | 0 | 0 | 895.0 | 940.0 | 886.0 | 940.0 | 620.0 | 1.24x | 100.0% | 60.0% | 0 | 0 |
| S0 | 5 | 5 | 0 | 0 | 1015.0 | 1060.0 | 1006.0 | 1060.0 | 500.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| P300 | 639.0 | 765.0 | 120.0 | 275.0 | 60.0 | 0 | 157020 | 0.0 | 42489 |
| P400 | 569.0 | 665.0 | 240.0 | 45.0 | 45.0 | 0 | 157020 | 0.0 | 52385 |
| R300 | 584.0 | 665.0 | 120.0 | 0.0 | 0.0 | 0 | 157020 | 0.0 | 41850 |
| R400 | 560.0 | 665.0 | 240.0 | 0.0 | 0.0 | 0 | 157020 | 0.0 | 51431 |
| S0 | 488.0 | 665.0 | 0.0 | 0.0 | 0.0 | 0 | 157020 | 0.0 | 0 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 5 pairs across 5 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `260.0 ms`, 95% CI `[0.0, 260.0] ms`, mean `208.0 ms`, min `0.0 ms`, max `260.0 ms`, interval > 0: `false`
- **Valid-pairs-only sensitivity:** 5 pairs (5 clusters), median `260.0 ms`, 95% CI `[0.0, 260.0] ms`, interval > 0: `false`

## Pending Checks & Remaining Unknowns

- Pending: Consented human source clips (5 unique approved human recordings for P1-P5) pending operator capture; this pilot used synthetic-spec-offline waveforms.
- Pending: Live private Elora host pilot (real whisper.cpp + Qwen3 1.7B) pending private host run.
- Pending: 60-turn AB/BA confirmation on 30 held-out distinct human utterances pending candidate lock.
- Pending: 10-turn live Safari hardware check pending operator device.
- Unknown: Synthetic sine-tone waveforms prove protocol and timing overlap machinery only; they do not establish human speech ASR/LLM speedups.
- Unknown: Measured onset uses phrase-onset Web Audio proxy rather than synchronized external acoustic loopback.

## Next Eligible IDs

- 07-confirm

## Reproduction & Rollback

### Reproduce

```sh
go run -mod=readonly ./lab/ada/cmd/trial pilot --arms S0,R300,R400,P300,P400 --seed 7107 --paced=false
```

### Rollback

```sh
Set SpeculationEnabled=false (fall back to S0); all F1/F2 fixes remain intact.
```
