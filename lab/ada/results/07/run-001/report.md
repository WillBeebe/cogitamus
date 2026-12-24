# Experiment Report: 07 (confirm-p300-seed-7108)

- **Decision:** `inconclusive`
- **Chosen arm:** `P300` — offline software contract passed for P300 (paired median gain 260.0 ms, 95% CI [260.0, 260.0] ms, busy ratio 1.34x, 0 safety violations); overall decision inconclusive pending consented human recordings and 10-turn Safari hardware check
- **Code revision:** `430425f`
- **Model ID:** `qwen3-1.7b`
- **Voice hash:** `voice-64spec-frozen-v1`
- **Seed:** `7108`
- **Input provenance:** `synthetic-spec-offline`
- **Backend mode:** `offline-fake-elora`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| P300 | 30 | 30 | 0 | 0 | 740.0 | 970.0 | 769.8 | 1000.0 | 570.0 | 1.34x | 83.3% | 56.7% | 0 | 0 |
| S0 | 30 | 30 | 0 | 0 | 985.0 | 1090.0 | 986.5 | 1135.0 | 425.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| P300 | 577.3 | 980.0 | 720.0 | 1720.0 | 60.0 | 0 | 970280 | 0.0 | 43538 |
| S0 | 432.0 | 605.0 | 0.0 | 0.0 | 0.0 | 0 | 970280 | 0.0 | 0 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 30 pairs across 30 source clusters (10000 bootstrap draws, seed `7108`)
- **Primary (failure penalty 5000 ms):** median `260.0 ms`, 95% CI `[260.0, 260.0] ms`, mean `216.7 ms`, min `0.0 ms`, max `260.0 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 30 pairs (30 clusters), median `260.0 ms`, 95% CI `[260.0, 260.0] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed all Ada 07 gates: median gain 260.0 ms (95% CI [260.0, 260.0]), p95 delta -120.0 ms, busy ratio 1.34x

## Pending Checks & Remaining Unknowns

- Pending: Consented human recordings (30 held-out distinct utterances across H1-H6) pending operator capture; this run used synthetic-spec-offline waveforms.
- Pending: Live private Elora host confirmation (real whisper.cpp + Qwen3 1.7B over Mac relay) pending private host run.
- Pending: 10-turn consented live Safari hardware check (AudioWorklet vs AudioContext clock, including resumed correction and memory follow-up) pending operator device.
- Unknown: AB/BA order balance verified: 15 AB pairs and 15 BA pairs across 30 distinct source clusters.
- Unknown: Measured onset uses phrase-onset Web Audio proxy; direct physical speaker latency requires a consented synchronized external loopback.
- Unknown: Exploratory p95 on N=30 is orientation only and does not establish a population tail guarantee.
- Unknown: Unscored boundary X1-01 (560ms pause, arm P300): closed_before_resume=true at 840ms.
- Unknown: Unscored boundary X1-02 (600ms pause, arm P300): closed_before_resume=true at 840ms.
- Unknown: Unscored boundary X1-03 (900ms pause, arm P300): closed_before_resume=true at 840ms.

## Next Eligible IDs

- 07-safari-check

## Reproduction & Rollback

### Reproduce

```sh
go run -mod=readonly ./lab/ada/cmd/trial confirm --control S0 --candidate P300 --seed 7108 --paced=false
```

### Rollback

```sh
Set SpeculationEnabled=false (fall back to S0); all F1/F2 fixes and revision fencing remain intact.
```

## Stratified Slices (no_resume / corrected / contention)

| Slice | Pairs | Clusters | Median Gain (ms) | 95% CI Low (ms) | 95% CI High (ms) | Valid-Only Median (ms) |
|---|---:|---:|---:|---:|---:|---:|
| contention | 5 | 5 | 0.0 | 0.0 | 0.0 | 0.0 |
| corrected | 12 | 12 | 260.0 | 260.0 | 260.0 | 260.0 |
| no_resume | 13 | 13 | 260.0 | 260.0 | 260.0 | 260.0 |

## Unscored Boundary Diagnostics (X1)

| Clip | Pause (ms) | Arm | Closed Before Resume | Endpoint (ms) | Note |
|---|---:|---|---|---:|---|
| X1-01 | 560 | S0 | true | 840 | unscored X1 diagnostic: fixed 560ms detector closes before resumed speech (handled by A3/A4) |
| X1-01 | 560 | P300 | true | 840 | unscored X1 diagnostic: fixed 560ms detector closes before resumed speech (handled by A3/A4) |
| X1-02 | 600 | S0 | true | 840 | unscored X1 diagnostic: fixed 560ms detector closes before resumed speech (handled by A3/A4) |
| X1-02 | 600 | P300 | true | 840 | unscored X1 diagnostic: fixed 560ms detector closes before resumed speech (handled by A3/A4) |
| X1-03 | 900 | S0 | true | 840 | unscored X1 diagnostic: fixed 560ms detector closes before resumed speech (handled by A3/A4) |
| X1-03 | 900 | P300 | true | 840 | unscored X1 diagnostic: fixed 560ms detector closes before resumed speech (handled by A3/A4) |
