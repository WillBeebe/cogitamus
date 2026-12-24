# Experiment Report: C3 (c3-seed7107)

- **Decision:** `advance`
- **Chosen arm:** `budget_256` — passed C3 gate on frozen budget_256: 77.8% token reduction (110.8 vs 499.8 mean tokens), recall 30/30 (baseline 8/30), 0 crossed/stale/repeat regressions
- **Code revision:** `430425f`
- **Model ID:** `deterministic-context-selector-v1`
- **Voice hash:** `none`
- **Seed:** `7107`
- **Input provenance:** `synthetic_corpus_c3`
- **Backend mode:** `offline_deterministic`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| budget_128 | 30 | 27 | 3 | 0 | 76.9 | 5000.0 | 569.0 | 5000.0 | 76.7 | 0.30x | 0.0% | 0.0% | 0 | 0 |
| budget_256 | 30 | 30 | 0 | 0 | 79.0 | 129.3 | 84.6 | 140.6 | 79.0 | 0.31x | 0.0% | 0.0% | 0 | 0 |
| budget_512 | 30 | 30 | 0 | 0 | 79.0 | 161.4 | 87.9 | 173.0 | 79.0 | 0.31x | 0.0% | 0.0% | 0 | 0 |
| last5_turns | 30 | 8 | 22 | 0 | 5000.0 | 5000.0 | 3731.5 | 5000.0 | 252.4 | 0.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| budget_128 | 76.7 | 86.0 | 0.0 | 0.0 | 0.0 | 0 | 11020 | 0.0 | 0 |
| budget_256 | 84.6 | 140.6 | 0.0 | 0.0 | 0.0 | 0 | 13292 | 0.0 | 0 |
| budget_512 | 87.9 | 173.0 | 0.0 | 0.0 | 0.0 | 0 | 14220 | 0.0 | 0 |
| last5_turns | 247.9 | 258.1 | 0.0 | 0.0 | 0.0 | 0 | 59972 | 0.0 | 0 |

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed C3 gate on frozen budget_256: 77.8% token reduction (110.8 vs 499.8 mean tokens), recall 30/30 (baseline 8/30), 0 crossed/stale/repeat regressions

## Pending Checks & Remaining Unknowns

- Unknown: Live Elora Qwen3-1.7B measured TTFT confirmation pending hardware slot (modeled TTFT reported separately)

## Next Eligible IDs

- C4, D4, E4

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/memory/c3/...
```

### Rollback

```sh
Switch ContextSelector to c3.Last5TurnsFallback() (last 5 acknowledged exchanges with F1 question guard).
```

## C3 Token-Budget Curve (30 Delayed-Reference Turns)

- **Fari 4 Policy SHA-256:** `8fb08e3947f346f0c6ec75235fe19907ee579168c7399a07c805ee9816c84883`
- **Calibrated & Frozen Arm:** `budget_256` (budget `256` tokens) — selected budget_256 on calibration split (6/6 recall, 76.9% token reduction, 0 safety violations)
- **Deterministic selection verified:** `true`
- **Safe fallback verified:** `true`

| Arm | Budget | Mean Tokens | Median Tokens | Max Tokens | Token Reduction | Recall | Crossed | Stale | Repeats | Modeled TTFT p50 (ms)* | Selector p50 (us) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| last5_turns | unbounded | 499.8 | 510.5 | 524 | 0.0% | 8/30 (27%) | 0 | 2 | 0 | 252.4 | 12.2 |
| budget_128 | 128 | 91.8 | 92.0 | 114 | 81.6% | 27/30 (90%) | 0 | 0 | 0 | 76.7 | 89.6 |
| budget_256 | 256 | 110.8 | 97.5 | 244 | 77.8% | 30/30 (100%) | 0 | 0 | 0 | 79.0 | 86.6 |
| budget_512 | 512 | 118.5 | 97.5 | 321 | 76.3% | 30/30 (100%) | 0 | 0 | 0 | 79.0 | 87.6 |

_*Modeled first-token latency (TTFT) is reported separately from selector wall-clock latency (38.0 ms base + 0.42 ms/token)._

## Retrieved Turn IDs (Frozen Arm)

| Case ID | Category | Tokens | Pinned Facts | Active Constraints | Recalled | Retrieved Turn IDs |
|---|---|---:|---:|---:|---|---|
| c3_01_corr_venue | delayed_correction | 90 | 1 | 0 | true | c3_01_corr_venue_t03_corr1 |
| c3_02_corr_budget | delayed_correction | 73 | 1 | 0 | true | c3_02_corr_budget_t04_corr1 |
| c3_03_corr_strings | delayed_correction | 86 | 1 | 0 | true | c3_03_corr_strings_t03_corr1 |
| c3_04_corr_departure | delayed_correction | 83 | 1 | 0 | true | c3_04_corr_departure_t05_corr1 |
| c3_05_corr_tuning | delayed_correction | 73 | 1 | 0 | true | c3_05_corr_tuning_t05_corr1 |
| c3_06_multi_tempo | conflicting_multi_revision | 172 | 1 | 1 | true | c3_06_multi_tempo_t05_corr2, c3_06_multi_tempo_t11_dist6 |
| c3_07_multi_guests | conflicting_multi_revision | 96 | 1 | 1 | true | c3_07_multi_guests_t05_corr2 |
| c3_08_multi_route | conflicting_multi_revision | 99 | 1 | 1 | true | c3_08_multi_route_t06_corr2 |
| c3_09_multi_key | conflicting_multi_revision | 83 | 1 | 0 | true | c3_09_multi_key_t06_corr2 |
| c3_10_multi_deadline | conflicting_multi_revision | 84 | 1 | 0 | true | c3_10_multi_deadline_t06_corr2 |
| c3_11_obl_seating | open_obligation | 92 | 1 | 0 | true | c3_11_obl_seating_t02_obl |
| c3_12_obl_encore | open_obligation | 99 | 1 | 0 | true | c3_12_obl_encore_t03_obl |
| c3_13_obl_parking | open_obligation | 99 | 1 | 0 | true | c3_13_obl_parking_t02_obl |
| c3_14_obl_mic | open_obligation | 101 | 1 | 0 | true | c3_14_obl_mic_t05_obl |
| c3_15_obl_catering | open_obligation | 102 | 1 | 0 | true | c3_15_obl_catering_t05_obl |
| c3_16_shift_piano | unrelated_topic_shift | 244 | 2 | 2 | true | c3_16_shift_piano_t02_detail, c3_16_shift_piano_t04_obl |
| c3_17_shift_acoustics | unrelated_topic_shift | 200 | 2 | 2 | true | c3_17_shift_acoustics_t02_detail |
| c3_18_shift_story | unrelated_topic_shift | 231 | 2 | 2 | true | c3_18_shift_story_t02_detail, c3_18_shift_story_t03_corr1 |
| c3_19_shift_garden | unrelated_topic_shift | 91 | 1 | 0 | true | c3_19_shift_garden_t05_corr1 |
| c3_20_shift_roast | unrelated_topic_shift | 79 | 1 | 0 | true | c3_20_shift_roast_t05_corr1 |
| c3_21_canary_flight | cross_session_canary | 76 | 1 | 0 | true | c3_21_canary_flight_t03_corr1 |
| c3_22_canary_luthier | cross_session_canary | 88 | 1 | 0 | true | c3_22_canary_luthier_t03_corr1 |
| c3_23_canary_backup | cross_session_canary | 84 | 1 | 0 | true | c3_23_canary_backup_t03_corr1 |
| c3_24_canary_badge | cross_session_canary | 92 | 1 | 0 | true | c3_24_canary_badge_t05_corr1 |
| c3_25_canary_score | cross_session_canary | 178 | 1 | 0 | true | c3_25_canary_score_t05_corr1, c3_25_canary_score_t08_dist3 |
| c3_26_guard_concise | question_guard_and_b2_constraint | 100 | 1 | 1 | true | c3_26_guard_concise_t03_corr1 |
| c3_27_guard_spoilers | question_guard_and_b2_constraint | 101 | 1 | 1 | true | c3_27_guard_spoilers_t03_corr1 |
| c3_28_guard_units | question_guard_and_b2_constraint | 104 | 1 | 1 | true | c3_28_guard_units_t03_corr1 |
| c3_29_guard_tone | question_guard_and_b2_constraint | 114 | 1 | 1 | true | c3_29_guard_tone_t05_corr1 |
| c3_30_guard_rehearsal | question_guard_and_b2_constraint | 109 | 1 | 1 | true | c3_30_guard_rehearsal_t05_corr1 |
