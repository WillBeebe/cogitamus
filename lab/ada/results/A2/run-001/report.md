# Experiment Report: A2 (a2-seed7107)

- **Decision:** `advance`
- **Chosen arm:** `A2_ACOUSTICS_TX` — passed A2 holdout gates: Brier 0.0325 vs 0.2475 (-86.9%), wasted drafts 1 vs 18 (-94.4%), median useful lead 360.0 ms vs 260.0 ms (loss 0.0 ms <= 25 ms), abstain 3.3%, early playback disabled
- **Code revision:** `430425f`
- **Model ID:** `cogitamus-online-pause-v1`
- **Voice hash:** `causal-pause-features-v1`
- **Seed:** `7107`
- **Input provenance:** `disjoint_speaker_pause_60train_40holdout`
- **Backend mode:** `offline_pause_predictor`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| A2_ACOUSTICS | 40 | 40 | 0 | 0 | 200.0 | 568.0 | 370.0 | 720.0 | 300.0 | 1.00x | 91.7% | 8.3% | 0 | 0 |
| A2_ACOUSTICS_TX | 40 | 40 | 0 | 0 | 200.0 | 560.0 | 371.0 | 720.0 | 300.0 | 1.00x | 95.7% | 4.3% | 0 | 0 |
| A2_SILENCE | 40 | 40 | 0 | 0 | 300.0 | 720.0 | 489.0 | 720.0 | 300.0 | 0.00x | 55.0% | 45.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| A2_ACOUSTICS | 308.0 | 460.0 | 0.0 | 320.0 | 360.0 | 0 | 0 | 0.0 | 0 |
| A2_ACOUSTICS_TX | 304.0 | 460.0 | 0.0 | 160.0 | 360.0 | 0 | 0 | 0.0 | 0 |
| A2_SILENCE | 372.0 | 460.0 | 0.0 | 2880.0 | 260.0 | 0 | 0 | 0.0 | 0 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 40 pairs across 40 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `100.0 ms`, 95% CI `[100.0, 160.0] ms`, mean `118.0 ms`, min `-100.0 ms`, max `160.0 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 40 pairs (40 clusters), median `100.0 ms`, 95% CI `[100.0, 160.0] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed A2 holdout gates: Brier 0.0325 vs 0.2475 (-86.9%), wasted drafts 1 vs 18 (-94.4%), median useful lead 360.0 ms vs 260.0 ms (loss 0.0 ms <= 25 ms), abstain 3.3%, early playback disabled

## Next Eligible IDs

- A3, B3

## Reproduction & Rollback

### Reproduce

```sh
go test -mod=readonly -count=1 -run TestRunA2 ./lab/ada/listen/...
```

### Rollback

```sh
set AcousticsPlusTranscriptPredictor.Enabled=false and use listen.NewFixedTriggerFallback(400)
```

## A2 Holdout Predictor Comparison

- **Policy SHA-256:** `7441797eb7a595a4942060e063c4cc9dd95840a53be8d041929beac4789ec8c6`
- **Split hygiene:** train=60, holdout=40, disjoint=true, weights_frozen=true, zero_suffix_leakage=true, early_playback_disabled=true

| Arm | Brier | Brier Red. | Wasted Drafts | Wasted Red. | Med Useful Lead (ms) | Lead Loss (ms) | Abstain Rate | ECE |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| A2_SILENCE | 0.2475 | 0.0% | 18 | 0.0% | 260.0 | 0.0 | 100.0% | 0.0004 |
| A2_ACOUSTICS | 0.0334 | 86.5% | 2 | 88.9% | 360.0 | 0.0 | 0.8% | 0.0851 |
| A2_ACOUSTICS_TX | 0.0325 | 86.9% | 1 | 94.4% | 360.0 | 0.0 | 3.3% | 0.0439 |

### Calibration Table (Acoustics + Prefix Transcript)

| Bin | Count | Mean Pred | Observed Cont. Rate | Abs Error |
|---|---:|---:|---:|---:|
| [0.0,0.2) | 66 | 0.040 | 0.045 | 0.005 |
| [0.2,0.4) | 0 | 0.000 | 0.000 | 0.000 |
| [0.4,0.6) | 4 | 0.534 | 0.250 | 0.284 |
| [0.6,0.8) | 3 | 0.684 | 1.000 | 0.316 |
| [0.8,1.0] | 47 | 0.940 | 1.000 | 0.060 |
