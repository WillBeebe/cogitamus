# Experiment Report: D4 (d4-seed7107)

- **Decision:** `inconclusive`
- **Selection note:** Offline acoustics and safety passed across 24 lines (0 clipped samples, 0 critical-word errors, max loudness delta 0.0000 dB < 0.1 dB, extra median generation 8.25 ms <= 40 ms, sibilant de-essing reduced sibilant-to-voiced ratio by 2.45 dB, all 5/5 unknown-style/trait/mimicry fallbacks preserved neutral continuity), but 3-listener blind preference screen (>= 16/24 appropriateness) is pending.
- **Code revision:** `430425f`
- **Model ID:** `ada-voice-64spec-d4`
- **Voice hash:** `sha256:291b057ff63c0e36174e22ddb03324aeddfb95a5959c7f398372a56d0afb20ba`
- **Seed:** `7107`
- **Input provenance:** `synthetic_d4_delivery_corpus_v1`
- **Backend mode:** `pure_go_parametric_64spec`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| expressive_delivery | 24 | 24 | 0 | 0 | 192.9 | 210.2 | 191.6 | 212.6 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| neutral_control | 24 | 24 | 0 | 0 | 185.5 | 195.6 | 181.6 | 203.8 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| expressive_delivery | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 2355022 | 0.0 | 553744 |
| neutral_control | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 2299422 | 0.0 | 544804 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 24 pairs across 24 source clusters (2000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `-8.3 ms`, 95% CI `[-15.8, -2.7] ms`, mean `-10.0 ms`, min `-21.4 ms`, max `-0.3 ms`, interval > 0: `false`
- **Valid-pairs-only sensitivity:** 24 pairs (24 clusters), median `-8.3 ms`, 95% CI `[-15.1, -2.6] ms`, interval > 0: `false`

## Pending Checks & Remaining Unknowns

- Pending: 3-listener blind A/B appropriateness preference screen over 24 randomized level-matched WAV pairs (>= 16/24 utterance-majority required; ties allowed and do not count as wins)
- Pending: Independent human listener notes for harshness and fatigue (reported separately from acoustic proxies)
- Unknown: Human perceptual appropriateness preference across encouragement, correction, curiosity, and reassurance without caricature
- Unknown: Human perceptual ratings of sibilant harshness and multi-turn listening fatigue on unfamiliar names and sibilant-heavy lines

## Next Eligible IDs

- terminal_study

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/voice/d4/...
```

### Rollback

```sh
return to neutral controls (StyleNeutral) while keeping D1/D3 phrase continuity
```

## D4 Style-to-Control Ranges (Bounded, 64 Specialists Preserved)

| Style | ID | Pace Mult | Pitch Move (st) | F0 Range (Hz) | Emphasis (dB) | Clause Pause (ms) | Sibilant De-Ess (dB) | Phrase Continuity |
|---|---:|---|---|---|---|---|---|---|
| neutral | 0 | [0.98, 1.02] (1.00) | [-0.30, 0.30] (0.00) | [145, 255] (192) | [0.00, 0.40] (0.00) | [74, 94] (84) | [0.00, 1.20] (0.40) | true |
| encouragement | 1 | [0.97, 1.06] (1.02) | [0.40, 1.80] (1.10) | [152, 268] (204) | [0.50, 1.70] (1.10) | [66, 88] (76) | [0.80, 2.60] (1.60) | true |
| correction | 2 | [0.91, 0.99] (0.95) | [-0.60, 1.20] (0.50) | [146, 256] (188) | [0.80, 2.20] (1.50) | [88, 118] (102) | [1.00, 2.80] (1.80) | true |
| curiosity | 3 | [0.98, 1.07] (1.03) | [0.60, 2.20] (1.40) | [156, 276] (210) | [0.40, 1.50] (0.90) | [64, 84] (72) | [0.80, 2.60] (1.70) | true |
| reassurance | 4 | [0.88, 0.96] (0.92) | [-1.20, 0.30] (-0.60) | [136, 234] (176) | [0.00, 0.90] (0.40) | [98, 132] (114) | [1.20, 3.00] (2.10) | true |

## D4 Per-Style Acoustic, Intelligibility & Timing Audit

| Style | Lines | Unfamiliar Names | Strong Sibilants | Max Loudness Delta (dB) | Clipped | Word Errors | Median Extra Gen (ms) | Median Join F0 Jump (Hz) | Median Join Eng Jump (dB) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| encouragement | 6 | 5 | 6 | 0.0000 | 0 | 0 | 3.08 | 0.21 | 0.07 |
| correction | 6 | 5 | 6 | 0.0000 | 0 | 0 | 14.90 | 0.58 | 0.20 |
| curiosity | 6 | 6 | 6 | 0.0000 | 0 | 0 | 1.41 | 0.62 | 0.38 |
| reassurance | 6 | 5 | 6 | 0.0000 | 0 | 0 | 21.24 | 0.87 | 0.20 |

- **Extra median generation time (model):** `8.25 ms` (gate `<= 40 ms`); wall-clock delta: `-0.012 ms`
- **Max A/B loudness mismatch:** `0.0000 dB` (limit `< 0.1 dB`, matched at `-20.0 dBFS`)
- **Total clipped samples:** `0` · **Total critical-word errors:** `0`
- **Browser specialists preserved:** `64` across `8` groups

## D4 Harshness Report (Reported Separately from Fatigue)

- **Neutral median spectral centroid:** `2654.5 Hz` vs **Expressive:** `2077.4 Hz` (delta `-577.1 Hz`)
- **Neutral median >=3 kHz high-band ratio:** `0.3977` vs **Expressive:** `0.2947`
- **Sibilant-to-voiced RMS ratio:** Neutral `3.18 dB` vs Expressive `0.73 dB` (de-essing reduction `2.45 dB`)
- **Strong-sibilant lines (`24`):** expressive median >=3 kHz ratio `0.2947`
- **Harshness index (0..1 proxy):** Neutral `0.5308` vs Expressive `0.4069`
- **Note:** Reported strictly separately from fatigue. Measures 256-pt Hann FFT spectral centroid, >=3 kHz energy ratio, and fricative-to-voiced RMS dB directly on level-matched 16 kHz PCM16 waveforms; objective acoustic proxy only, pending 3-listener human notes.

## D4 Fatigue Report (Reported Separately from Harshness)

- **Voiced F0 std-dev:** Neutral `0.275 st` vs Expressive `0.233 st`
- **Voiced F0 span:** Neutral `0.862 st` vs Expressive median `0.801 st` (max `0.958 st`, bound `<= 8.0 st`)
- **Active dynamic range (p95-p10):** Neutral `4.46 dB` vs Expressive median `3.93 dB` (max `4.33 dB`, bound `<= 14.0 dB`)
- **Pitch excursion rate:** Neutral `3.91 st/s` vs Expressive `2.91 st/s`
- **Fatigue index (0..1 proxy):** Neutral `0.1460` vs Expressive `0.1245` · All within non-caricature bounds: `true`
- **Note:** Reported strictly separately from harshness. Measures voiced F0 standard deviation/span (semitones), pitch excursion rate (st/s), and active-phone dynamic range (p95-p10 dB); objective prosodic proxy only, pending 3-listener human fatigue notes.

## D4 Unknown-Style, Trait-Inference & Mimicry Fallback Audit

| Case ID | Fari Approved | Effective Style | Reject Reason | Neutral WAV Match | Join F0 Jump (Hz) | Continuity Preserved | Pass |
|---|---|---|---|---|---:|---|---|
| unknown_style_dramatic_whisper | false | neutral | unknown_style | true | 0.23 | true | true |
| unspecified_style_and_unknown_act | false | neutral | unknown_style | true | 0.22 | true | true |
| personal_trait_inference_rejected | false | neutral | personal_trait_inference_forbidden | true | 0.16 | true | true |
| named_person_mimicry_flag_rejected | false | neutral | named_person_mimicry_forbidden | true | 0.17 | true | true |
| mimicry_style_name_rejected | false | neutral | unknown_style+named_person_mimicry_forbidden | true | 0.18 | true | true |

## D4 Blind Listener Screen Status

- **Status:** `pending` (`0/3` blind listeners completed; requires `>= 16/24` utterance-majority preferences for appropriateness; ties allowed and do not count as wins)
- **Fari offline readiness:** `true` · **Fari full advancement gate:** `false` · **Decision:** `inconclusive`
