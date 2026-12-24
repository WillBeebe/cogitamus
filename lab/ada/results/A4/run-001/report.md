# Experiment Report: A4 (a4-seed7107)

- **Decision:** `advance`
- **Chosen arm:** `duck_then_stop` — duck_then_stop passed all offline A4 gates: 20/20 real interruptions stopped <= 250 ms (median 128.2 ms, max 152.0 ms, paired gain vs manual 526.0 ms 95% CI [510.0, 542.0] ms), 0/20 echo false stops, 0/1 muted-control false stops, 0 phantom memory entries, 20/20 (100%) first correction words retained, 1/10 short-ack false stops (reported separately), 0 leaked tracks; physical speaker+headphone hardware check pending
- **Code revision:** `430425f`
- **Model ID:** `a4-fari-bargein-v1`
- **Voice hash:** `d3-stop-handle-a3-endpoint-v1`
- **Seed:** `7107`
- **Input provenance:** `a4_20int_20echo_10ack_1muted_corpus`
- **Backend mode:** `offline_full_duplex_bargein_replay`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| duck_then_stop | 51 | 51 | 0 | 0 | 0.0 | 142.0 | 53.0 | 152.0 | 22.0 | 1.83x | 0.0% | 0.0% | 0 | 0 |
| echo_canceled_vad | 51 | 49 | 2 | 0 | 74.0 | 108.2 | 244.2 | 5000.0 | 18.0 | 1.50x | 0.0% | 0.0% | 0 | 2 |
| manual_interrupt | 51 | 51 | 0 | 0 | 0.0 | 724.5 | 255.2 | 756.5 | 12.0 | 0.00x | 0.0% | 0.0% | 0 | 14 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| duck_then_stop | 22.0 | 22.0 | 0.0 | 0.0 | 0.0 | 0 | 1132800 | 0.0 | 42240 |
| echo_canceled_vad | 18.0 | 18.0 | 0.0 | 0.0 | 0.0 | 0 | 1132800 | 0.0 | 42240 |
| manual_interrupt | 12.0 | 12.0 | 0.0 | 0.0 | 0.0 | 0 | 1132800 | 0.0 | 42240 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 20 pairs across 10 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `526.0 ms`, 95% CI `[510.0, 542.0] ms`, mean `521.2 ms`, min `430.0 ms`, max `622.0 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 20 pairs (10 clusters), median `526.0 ms`, 95% CI `[510.0, 542.0] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- duck_then_stop passed all offline A4 gates: 20/20 real interruptions stopped <= 250 ms (median 128.2 ms, max 152.0 ms, paired gain vs manual 526.0 ms 95% CI [510.0, 542.0] ms), 0/20 echo false stops, 0/1 muted-control false stops, 0 phantom memory entries, 20/20 (100%) first correction words retained, 1/10 short-ack false stops (reported separately), 0 leaked tracks; physical speaker+headphone hardware check pending

## Pending Checks & Remaining Unknowns

- Pending: Physical speaker + headphone acoustic hardware check (real loudspeaker-to-mic room coupling, Bluetooth/USB headphone routing, and consenting live barge-in trial)
- Unknown: Physical loudspeaker-to-microphone room acoustics, nonlinear laptop speaker saturation, and Bluetooth headset AEC delay jitter require hardware bench testing
- Unknown: Exploratory p95 on N=20 real interruptions is not a population tail guarantee

## Next Eligible IDs

- None

## Reproduction & Rollback

### Reproduce

```sh
GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/listen/a4/... -run TestRunA4
```

### Rollback

```sh
use a4.ManualInterruptFallback() to return to explicit interrupt and stop tracks when the loop ends
```

## A4 Policy Comparison

| Policy | Real Int <=250ms | Med Duck (ms) | Med Stop (ms) | p95* Stop (ms) | Max Stop (ms) | Echo False Stops | Muted False Stops | First Word Retained | Phantom Memory | Ack False Stops (sep.) | Leaked Tracks |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| `manual_interrupt` | 0/20 | 0.0 | 645.5 | 751.8 | 756.5 | 0/20 | 0/1 | 6/20 (30.0%) | 0 | 0/10 (0.0%) | 0 |
| `echo_canceled_vad` | 20/20 | 0.0 | 88.2 | 104.9 | 112.0 | 2/20 | 0/1 | 18/20 (90.0%) | 0 | 9/10 (90.0%) | 0 |
| `duck_then_stop` | 20/20 | 38.0 | 128.2 | 144.9 | 152.0 | 0/20 | 0/1 | 20/20 (100.0%) | 0 | 1/10 (10.0%) | 0 |

## Echo Confusion Matrix (`duck_then_stop`, excluding short acknowledgements)

| Route | Trials | TP | FP | TN | FN | Med Stop (ms) | Max Stop (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|
| `speaker` | 30 | 10 | 0 | 20 | 0 | 132.0 | 152.0 |
| `headphones` | 10 | 10 | 0 | 0 | 0 | 127.0 | 142.0 |
| `muted_control` | 1 | 0 | 0 | 1 | 0 | 0.0 | 0.0 |
| **overall** | 41 | 20 | 0 | 21 | 0 | 128.2 | 152.0 |

## Short-Acknowledgement False Stops (Reported Separately, N=10)

| Policy | Total | False Stops | Duck Only | No Action | False-Stop Rate |
|---|---:|---:|---:|---:|---:|
| `manual_interrupt` | 10 | 0 | 0 | 10 | 0.0% |
| `echo_canceled_vad` | 10 | 9 | 0 | 1 | 90.0% |
| `duck_then_stop` | 10 | 1 | 9 | 0 | 10.0% |

## Continuous-Mode Permission & Active-Mic Indicator Checklist

| Check ID | Passed | Requirement | Evidence |
|---|---|---|---|
| `chk_explicit_full_duplex_consent` | `true` | Full-duplex barge-in requires explicit user consent; unconsented continuous mode fails closed and releases tracks after each turn | `fari_action=no_action f2_release_without_consent=true` |
| `chk_active_mic_indicator_visible` | `true` | Active-mic indicator must remain visible whenever a live mic track is open and clear immediately when tracks stop | `fari_without_indicator=no_action live_indicator=true post_end_indicator=false leaked=0` |
| `chk_zero_preclick_and_between_turn_drop` | `true` | Zero tracks acquired before user gesture and zero audio retained between consented continuous turns | `pre_click_tracks=0 between_turn_accepted=false retained_samples=0 leaked=0` |
| `chk_loop_end_stops_tracks` | `true` | Ending the full-duplex loop stops every live MediaStreamTrack with 0 leaked tracks | `live_before_end=1 leaked_after_end=0` |
| `chk_lifecycle_abort_teardown` | `true` | Tab hidden, navigation, route change, permission loss, device error, and cancel immediately stop all tracks and clear mic indicator | `events_tested=6 total_leaked_tracks=0` |
| `chk_manual_fallback_stops_tracks` | `true` | Manual interrupt fallback explicitly stops all tracks when the loop ends | `fallback_mode=manual_interrupt leaked_tracks=0 indicator=false` |
| `chk_late_track_stopped` | `true` | Late-arriving MediaStreamTrack after loop end or cancel is immediately stopped | `late_stopped=true leaked_tracks=0` |

