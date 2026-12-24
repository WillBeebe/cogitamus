# Experiment Report: E4 (e4-seed7107)

- **Decision:** `retire`
- **Chosen arm:** `E4_BEST_FIXED` — retire online controller and keep frozen fixed policy (plan)
- **Code revision:** `430425f`
- **Model ID:** `cogitamus-e4-ucb-wave3-v1`
- **Voice hash:** `sha256:291b057ff63c0e36174e22ddb03324aeddfb95a5959c7f398372a56d0afb20ba`
- **Seed:** `7107`
- **Input provenance:** `locked_120turns_4slices_4sessions_disjoint_cal40`
- **Backend mode:** `wave3_a3_b3_c3_d3_e3_integrated`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| E4_ADAPTIVE_ONLINE | 120 | 120 | 0 | 0 | 1124.3 | 1257.7 | 922.1 | 1511.7 | 641.3 | 1.07x | 79.4% | 20.6% | 0 | 0 |
| E4_BEST_FIXED | 120 | 120 | 0 | 0 | 1100.5 | 1459.8 | 968.6 | 1473.9 | 802.5 | 1.34x | 56.7% | 43.3% | 0 | 0 |
| E4_S0 | 120 | 120 | 0 | 0 | 1178.0 | 1519.3 | 1255.3 | 1523.3 | 597.0 | 0.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| E4_ADAPTIVE_ONLINE | 675.8 | 1129.6 | 449.7 | 1406.9 | 0.0 | 0 | 0 | 1020.0 | 30396 |
| E4_BEST_FIXED | 856.1 | 1174.1 | 2080.4 | 10002.8 | 0.0 | 0 | 0 | 7956.0 | 5760 |
| E4_S0 | 667.7 | 915.2 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 1664 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 120 pairs across 40 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `84.0 ms`, 95% CI `[0.0, 86.0] ms`, mean `46.5 ms`, min `-900.4 ms`, max `295.7 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 120 pairs (40 clusters), median `84.0 ms`, 95% CI `[0.0, 86.0] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `false` (`retire`)
- **Checks:** safety=`true`, reliability=`true`, speed=`false`, tail=`true`, workload=`true`
- paired median gain 7.63% (763 bps) < 10.00% (1000 bps) minimum

## Pending Checks & Remaining Unknowns

- Pending: private_supervised_elora_trial_with_real_browser_workers
- Unknown: live_device_safari_audio_worklet_jitter_under_real_thermal_load

## Next Eligible IDs

- None

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/runtime/e4/...
```

### Rollback

```sh
Set AdaptiveController.SetLearningEnabled(false) to restore frozen best fixed policy or S0 Defer
```

## E4 Calibration (Disjoint 40-Turn Corpus)

- **Selected frozen fixed policy:** `plan` (lowest calibration median latency (1101.4 ms, mean compute 863.5 ms, 0 violations) across 40 disjoint calibration turns)

| Candidate | Median Latency (ms) | Mean Latency (ms) | Mean Compute (ms) | Safety Violations |
|---|---:|---:|---:|---:|
| asr_only | 1163.7 | 1226.2 | 690.9 | 0 |
| plan | 1101.4 | 975.3 | 863.5 | 0 |
| silent_render | 1211.9 | 1100.3 | 800.4 | 0 |

## E4 Policy Table (Context Regime -> Learned Frequencies)

| Regime | Turns | Dominant | Defer | ASROnly | Plan | SilentRender | Mean Reward | Mean Lat (ms) | Mean Compute (ms) |
|---|---:|---|---:|---:|---:|---:|---:|---:|---:|
| stable_idle | 27 | silent_render | 4% | 4% | 22% | 70% | 0.687 | 556.1 | 648.4 |
| hesitant_pause | 33 | defer | 70% | 21% | 6% | 3% | 0.314 | 1168.7 | 624.4 |
| moderate_load_long_ctx | 30 | plan | 3% | 3% | 93% | 0% | 0.464 | 737.4 | 836.9 |
| high_cpu_load | 30 | defer | 90% | 7% | 3% | 0% | 0.356 | 1165.0 | 595.9 |

## E4 Per-Slice Failure & Regression Report

| Slice | Turns | S0 p50 | Fixed p50 | Adaptive p50 | Paired Gain (ms) | Regression (ms) | <=75ms | Fixed Comp | Adapt Comp | Revocations | Failures |
|---|---:|---:|---:|---:|---:|---:|---|---:|---:|---:|---:|
| stable_short_idle | 30 | 1186.7 | 573.5 | 488.4 | +85.0 | 0.0 | true | 688.2 | 660.6 | 2 | 0 |
| hesitant_corrections | 30 | 1168.2 | 1264.9 | 1165.7 | +89.6 | 0.0 | true | 875.8 | 609.8 | 6 | 0 |
| long_context_moderate_load | 30 | 1514.9 | 615.0 | 615.5 | +0.0 | 0.5 | true | 829.4 | 836.9 | 3 | 0 |
| high_cpu_load_mixed | 30 | 1166.9 | 1438.0 | 1166.9 | +269.0 | 0.0 | true | 1031.1 | 595.9 | 3 | 0 |

## E4 Cumulative Regret & Compute Curves

```text
Turn | CumRegret | Plot (scale 0..5.46)
  10 |     0.854 | ####
  20 |     1.112 | ######
  30 |     1.510 | ########
  40 |     2.550 | #############
  50 |     3.127 | ################
  60 |     3.603 | ##################
  70 |     4.716 | ########################
  80 |     4.716 | ########################
  90 |     4.716 | ########################
 100 |     5.264 | ###########################
 110 |     5.446 | ############################
 120 |     5.461 | ############################

Turn | FixedComp(ms) | AdaptComp(ms) | Delta(ms)
  10 |        6909.4 |        6457.5 |    -451.9
  20 |       13773.4 |       12978.5 |    -794.9
  30 |       20647.0 |       19817.1 |    -829.9
  40 |       29638.5 |       26443.7 |   -3194.8
  50 |       38276.0 |       32297.9 |   -5978.0
  60 |       46920.6 |       38112.3 |   -8808.2
  70 |       55205.6 |       46622.6 |   -8583.0
  80 |       63506.9 |       54923.8 |   -8583.1
  90 |       71801.1 |       63217.9 |   -8583.3
 100 |       82130.7 |       69554.0 |  -12576.7
 110 |       92421.2 |       75337.4 |  -17083.8
 120 |      102732.9 |       81094.3 |  -21638.6
```

## E4 Private Integration Recommendation

RETIRE online adaptive learner and retain frozen best fixed policy (plan) or S0 defer under hard-coded Fari 4 endpoint, privacy, and E3 load guardrails.
