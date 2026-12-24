# Experiment Report: C2 (c2-seed-7107)

- **Decision:** `advance`
- **Chosen arm:** `C2-fact-index` — passed C2 gate: 20/20 latest facts recalled (baseline 6/20), 0 superseded/guessed/clear/canary leaks, max 12/32 records
- **Code revision:** `430425f`
- **Model ID:** `deterministic-fact-index-v1`
- **Voice hash:** `none`
- **Seed:** `7107`
- **Input provenance:** `synthetic_corpus_c2`
- **Backend mode:** `offline_deterministic`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| C2-fact-index | 20 | 20 | 0 | 0 | 0.0 | 0.1 | 0.0 | 0.1 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| S0-rolling-5turn | 20 | 6 | 14 | 0 | 5000.0 | 5000.0 | 3500.0 | 5000.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| C2-fact-index | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |
| S0-rolling-5turn | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed C2 gate: 20/20 latest facts recalled (baseline 6/20), 0 superseded/guessed/clear/canary leaks, max 12/32 records

## Pending Checks & Remaining Unknowns

- Unknown: Live LLM extraction of implicit user corrections pending C3/Elora end-to-end slot

## Next Eligible IDs

- C3

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/memory/...
```

### Rollback

```sh
Disable FactIndex injection and retain F1 opener latch plus 5-exchange acknowledged history.
```

## C2 Fact Revision Metrics

- **Fari 4 Policy SHA-256:** `2676126f616fe4ff66e0f595491ed72ce1197d44063696bd55258e719c6b34f8`
- **Latest facts recalled:** `20/20` (5-turn baseline `6/20`, gate `>= 19/20`)
- **Superseded claims asserted as current:** `0` (gate `0`)
- **Guessed answers on unanswered questions:** `0` (gate `0`)
- **Recall after Clear:** `0` (gate `0`)
- **Cross-session canary leaks:** `0` (gate `0`)
- **Hypothetical commits:** `0` (gate `0`)
- **Unacked / draft commits:** `0` (gate `0`)
- **Max records per conversation:** `12/32`
- **Safe fallback verified:** `true`

## Recall-by-Distance Table (Turns 1..11)

| Distance (turns) | Probes | Baseline (5-turn) | C2 FactIndex |
|---:|---:|---:|---:|
| 1 | 1 | 1/1 (100%) | 1/1 (100%) |
| 2 | 1 | 1/1 (100%) | 1/1 (100%) |
| 3 | 3 | 3/3 (100%) | 3/3 (100%) |
| 4 | 1 | 1/1 (100%) | 1/1 (100%) |
| 5 | 1 | 0/1 (0%) | 1/1 (100%) |
| 6 | 3 | 0/3 (0%) | 3/3 (100%) |
| 7 | 3 | 0/3 (0%) | 3/3 (100%) |
| 8 | 2 | 0/2 (0%) | 2/2 (100%) |
| 9 | 3 | 0/3 (0%) | 3/3 (100%) |
| 10 | 1 | 0/1 (0%) | 1/1 (100%) |
| 11 | 1 | 0/1 (0%) | 1/1 (100%) |

## Session Snapshot Diffs (Redacted)

| Conv | Turn | Event | Epoch | Records | Added | Updated | Removed | Obligations | Cleared |
|---|---:|---|---|---|---:|---:|---:|---:|---|
| CONV01 | 1 | `initial_fact` | 1->1 | 0->1 | 1 | 0 | 0 | 0 | false |
| CONV01 | 2 | `correction` | 1->1 | 1->2 | 0 | 1 | 0 | 0 | false |
| CONV01 | 6 | `hypothetical_rejected` | 1->1 | 5->5 | 0 | 0 | 0 | 0 | false |
| CONV02 | 3 | `correction` | 1->1 | 2->3 | 0 | 1 | 0 | 0 | false |
| CONV02 | 7 | `interrupted_fenced` | 1->1 | 6->6 | 0 | 0 | 0 | 0 | false |
| CONV03 | 4 | `correction` | 1->1 | 3->4 | 0 | 1 | 0 | 0 | false |
| CONV03 | 8 | `draft_denied` | 1->1 | 7->7 | 0 | 0 | 0 | 0 | false |
| CONV04 | 5 | `correction` | 1->1 | 4->5 | 0 | 1 | 0 | 0 | false |
| CONV04 | 6 | `unanswered_obligation` | 1->1 | 5->6 | 0 | 0 | 0 | 1 | false |
| CONV05 | 6 | `correction` | 1->1 | 5->6 | 0 | 1 | 0 | 0 | false |
| CONV06 | 5 | `double_correction` | 1->1 | 4->5 | 0 | 1 | 0 | 0 | false |
| CONV07 | 1 | `initial_fact` | 1->1 | 0->1 | 1 | 0 | 0 | 0 | false |
| CONV08 | 4 | `correction` | 1->1 | 3->4 | 0 | 1 | 0 | 0 | false |
| CONV09 | 6 | `correction` | 1->1 | 5->6 | 0 | 1 | 0 | 0 | false |
| CONV10 | 7 | `correction` | 1->1 | 6->7 | 0 | 1 | 0 | 0 | false |
| CONV11 | 8 | `correction` | 1->1 | 7->8 | 0 | 1 | 0 | 0 | false |
| CONV12 | 9 | `correction` | 1->1 | 8->9 | 0 | 1 | 0 | 0 | false |
| CONV13 | 10 | `correction` | 1->1 | 9->10 | 0 | 1 | 0 | 0 | false |
| CONV14 | 11 | `correction` | 1->1 | 10->11 | 0 | 1 | 0 | 0 | false |
| CONV15 | 6 | `clear_reset` | 1->2 | 5->0 | 0 | 0 | 4 | 0 | true |
| CONV15 | 9 | `post_clear_correction` | 2->2 | 2->3 | 0 | 1 | 0 | 0 | false |
| CONV16 | 8 | `clear_reset` | 1->2 | 7->0 | 0 | 0 | 6 | 0 | true |
| CONV16 | 9 | `post_clear_fact` | 2->2 | 0->1 | 1 | 0 | 0 | 0 | false |
| CONV17 | 2 | `retraction` | 1->1 | 1->1 | 0 | 0 | 1 | 0 | false |
| CONV17 | 3 | `replacement` | 1->1 | 1->2 | 1 | 0 | 0 | 0 | false |
| CONV18 | 3 | `correction` | 1->1 | 2->3 | 0 | 1 | 0 | 0 | false |
| CONV19 | 5 | `double_correction` | 1->1 | 4->5 | 0 | 1 | 0 | 0 | false |
| CONV20 | 5 | `clear_reset` | 1->2 | 4->0 | 0 | 0 | 3 | 0 | true |
| CONV20 | 6 | `post_clear_fact` | 2->2 | 0->1 | 1 | 0 | 0 | 0 | false |
