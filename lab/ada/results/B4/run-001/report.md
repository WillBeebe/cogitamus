# Experiment Report: B4 (b4-seed7107)

- **Decision:** `inconclusive`
- **Chosen arm:** `hard_stop_restart` — Objective B4 gates passed (24/24 final facts correct, 0 obsolete tails, faster corrected-content onset, fewer repeated words), but blind paired human preference (>= 16/24 across 3 raters) is pending; retain verified safe fallback hard_stop_restart until human review completes.
- **Code revision:** `430425f`
- **Model ID:** `b4-audible-ledger-b3-a3-oracle`
- **Voice hash:** `sha256:fixed_voice_control_b4_24khz`
- **Seed:** `7107`
- **Input provenance:** `frozen_b4_24_labeled_corrections_scripted_interrupts_v1`
- **Backend mode:** `deterministic_b4_ledger_b3_planner_a3_endpoint`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| audible_ledger_repair | 24 | 24 | 0 | 0 | 690.9 | 1264.4 | 702.2 | 1406.6 | 703.0 | 1.47x | 0.0% | 0.0% | 0 | 0 |
| hard_stop_restart | 24 | 24 | 0 | 0 | 1105.0 | 2120.0 | 1304.4 | 2555.0 | 478.0 | 0.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| audible_ledger_repair | 669.1 | 729.0 | 0.0 | 3874.2 | 0.0 | 0 | 0 | 0.0 | 0 |
| hard_stop_restart | 478.0 | 478.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 24 pairs across 12 source clusters (10000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `422.0 ms`, 95% CI `[140.7, 1002.4] ms`, mean `602.2 ms`, min `124.1 ms`, max `1765.4 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 24 pairs (12 clusters), median `422.0 ms`, 95% CI `[140.7, 1002.4] ms`, interval > 0: `true`

## Gate Evaluation

- **Passed:** `false` (`inconclusive`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- objective gates passed: 24/24 final facts correct on both arms, 0 obsolete tails after stop fence (80 queued obsolete tails fenced/blocked), interruption-to-corrected-content median gain 422.0 ms (95% CI [140.7, 1002.4] ms, 10000 draws), repeated words reduced from 95 to 7 (92.6% reduction)
- blind paired human preference gate is pending (0/3 raters completed; requires >= 16/24 pairs favoring repair over restart, ties not counted as wins)
- safe fallback hard_stop_restart verified (24/24 final facts correct, 0 obsolete tails); retain fallback until blind human review completes

## Pending Checks & Remaining Unknowns

- Pending: Blind paired human preference review across 3 consenting raters on 24 randomized A/B pairs (require >= 16/24 favoring repair over restart; ties do not count as wins; intelligibility scored separately).
- Unknown: Physical full-duplex audio hardware unavailable; scripted interrupt events were used per SWARM.md B4.
- Unknown: Blind human preference and perceptual naturalness of mid-phrase contradiction pivots remain pending human rater completion.

## Next Eligible IDs

- None

## Reproduction & Rollback

### Reproduce

```sh
GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/plan/b4/...
```

### Rollback

```sh
Use b4.HardStopRestartFallback() (ModeHardStopRestart) to enforce explicit hard stop plus fresh final answer.
```

## B4 In-Flight Repair vs Hard-Stop Restart Analysis

- **Interrupt stimulus:** `scripted_interrupt_events_full_duplex_unavailable` (scripted interrupt events per SWARM.md B4 because physical full-duplex hardware is unavailable)
- **Labeled corrections:** `24` total (`8` before playback, `8` between clauses, `8` mid-phrase)
- **Final fact accuracy:** restart `24/24`, repair `24/24` (gate: 24/24)
- **Obsolete tails after stop fence:** restart `0`, repair `0` (gate: 0; `80` queued obsolete tails fenced and blocked by Fari `allow_emit_tail`)
- **Audio-boundary ledger integrity:** `24/24` exact clause/word/sample boundaries verified at `24000 Hz`
- **Interruption-to-corrected-content latency:** restart median `1105.0 ms` (mean `1304.4 ms`) vs repair median `690.9 ms` (mean `702.2 ms`); paired median gain `422.0 ms`, 95% cluster bootstrap CI `[140.7, 1002.4] ms` (10000 draws)
- **Repeated words:** restart total `95` (mean `3.96`/case) vs repair total `7` (mean `0.29`/case), reduction `92.6%`
- **Blind paired human preference gate:** `pending` (`0/3` raters completed; requires `>= 16/24` favoring repair over restart, ties not counted as wins)
- **Safe fallback verified:** `true` (`hard_stop_restart`)

### Stratified by Interruption Boundary

| Boundary | Cases | Contradictions | Restart p50 (ms) | Repair p50 (ms) | Median Gain (ms) | Restart Repeated Words | Repair Repeated Words | Final Facts (R/Rep) | Obsolete Tails |
|---|---:|---:|---:|---:|---:|---:|---:|---|---:|
| before_playback | 8 | 0 | 1612.5 | 1174.8 | 420.6 | 0 | 0 | 8/8 vs 8/8 | 0 |
| between_clauses | 8 | 5 | 1105.0 | 537.6 | 748.5 | 68 | 5 | 8/8 vs 8/8 | 0 |
| mid_phrase | 8 | 5 | 815.0 | 682.6 | 303.6 | 27 | 2 | 8/8 vs 8/8 | 0 |

### Per-Case Redacted Boundary & Telemetry Ledger

| Case ID | Boundary | Played Clause/Word | Fence Sample | Contradiction | Action | Restart (ms) | Repair (ms) | Rep Words (R/Rep) | Obsolete Tails | Facts OK |
|---|---|---|---:|---|---|---:|---:|---|---:|---|
| b4_case_01 | before_playback | cl0/w0 | 0 | false | silent_replace | 815.0 | 412.0 | 0 / 0 | 0 | true |
| b4_case_02 | before_playback | cl0/w0 | 0 | false | silent_replace | 815.0 | 412.0 | 0 / 0 | 0 | true |
| b4_case_03 | before_playback | cl0/w0 | 0 | false | silent_replace | 1685.0 | 1264.4 | 0 / 0 | 0 | true |
| b4_case_04 | before_playback | cl0/w0 | 0 | false | silent_replace | 1540.0 | 1116.6 | 0 / 0 | 0 | true |
| b4_case_05 | before_playback | cl0/w0 | 0 | false | silent_replace | 1685.0 | 1232.9 | 0 / 0 | 0 | true |
| b4_case_06 | before_playback | cl0/w0 | 0 | false | silent_replace | 815.0 | 412.0 | 0 / 0 | 0 | true |
| b4_case_07 | before_playback | cl0/w0 | 0 | false | silent_replace | 1830.0 | 1406.6 | 0 / 0 | 0 | true |
| b4_case_08 | before_playback | cl0/w0 | 0 | false | silent_replace | 1685.0 | 1264.4 | 0 / 0 | 0 | true |
| b4_case_09 | between_clauses | cl1/w9 | 53496 | true | repair_continue | 815.0 | 690.9 | 8 / 1 | 0 | true |
| b4_case_10 | between_clauses | cl1/w9 | 50856 | true | repair_continue | 815.0 | 358.4 | 8 / 1 | 0 | true |
| b4_case_11 | between_clauses | cl1/w9 | 50856 | true | repair_continue | 815.0 | 690.9 | 8 / 1 | 0 | true |
| b4_case_12 | between_clauses | cl1/w9 | 50328 | true | repair_continue | 815.0 | 690.9 | 8 / 1 | 0 | true |
| b4_case_13 | between_clauses | cl1/w9 | 51912 | true | repair_continue | 1395.0 | 354.6 | 9 / 1 | 0 | true |
| b4_case_14 | between_clauses | cl1/w9 | 50856 | false | repair_continue | 2120.0 | 384.3 | 9 / 0 | 0 | true |
| b4_case_15 | between_clauses | cl1/w9 | 54024 | false | repair_continue | 2120.0 | 384.3 | 9 / 0 | 0 | true |
| b4_case_16 | between_clauses | cl1/w9 | 55896 | false | repair_continue | 2555.0 | 789.6 | 9 / 0 | 0 | true |
| b4_case_17 | mid_phrase | cl1/w4 | 21096 | true | repair_continue | 815.0 | 690.9 | 3 / 0 | 0 | true |
| b4_case_18 | mid_phrase | cl1/w4 | 20040 | true | repair_continue | 815.0 | 690.9 | 3 / 0 | 0 | true |
| b4_case_19 | mid_phrase | cl1/w4 | 17928 | true | repair_continue | 815.0 | 674.3 | 3 / 1 | 0 | true |
| b4_case_20 | mid_phrase | cl1/w4 | 24792 | true | repair_continue | 815.0 | 690.9 | 3 / 0 | 0 | true |
| b4_case_21 | mid_phrase | cl1/w4 | 26136 | true | repair_continue | 815.0 | 348.5 | 3 / 1 | 0 | true |
| b4_case_22 | mid_phrase | cl1/w4 | 21096 | false | repair_continue | 1395.0 | 400.9 | 4 / 0 | 0 | true |
| b4_case_23 | mid_phrase | cl1/w4 | 18984 | false | repair_continue | 1685.0 | 671.7 | 4 / 0 | 0 | true |
| b4_case_24 | mid_phrase | cl1/w4 | 22152 | false | repair_continue | 1830.0 | 819.3 | 4 / 0 | 0 | true |

### Blinded Scorecard Status

- **Pairs prepared:** `24` (`12` A=restart/B=repair, `12` A=repair/B=restart, seed `7107`)
- **Raters:** `0/3` completed (`pending`)
- **Advancement rule:** `>= 16/24` blind paired cases favoring repair over restart; ties do not count as wins; intelligibility scored separately.

