# Experiment Report: C1 (c1-seed-7107)

- **Decision:** `advance`
- **Chosen arm:** `C1-semantic-matcher` — passed C1 gate: 38/40 semantic repeats caught (baseline 4/40), 0 forbidden opener repeats, 0/40 false blocks on controls, 2 abstentions, median guard 9.77 us
- **Code revision:** `430425f`
- **Model ID:** `deterministic-intent-v1`
- **Voice hash:** `none`
- **Seed:** `7107`
- **Input provenance:** `synthetic_corpus_c1`
- **Backend mode:** `offline_deterministic`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| C1-semantic-matcher | 80 | 80 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| S0-f1-exact | 80 | 80 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| C1-semantic-matcher | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |
| S0-f1-exact | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- passed C1 gate: 38/40 semantic repeats caught (baseline 4/40), 0 forbidden opener repeats, 0/40 false blocks on controls, 2 abstentions, median guard 9.77 us

## Pending Checks & Remaining Unknowns

- Unknown: Live multi-speaker ASR transcript paraphrase noise pending Elora slot integration

## Next Eligible IDs

- C2

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/memory/...
```

### Rollback

```sh
Set MatcherConfig{Enabled: true, FallbackF1Only: true} to restrict suppression to the deterministic F1 opener guard.
```

## C1 Semantic Repeat Metrics

- **Fari 4 Policy SHA-256:** `2676126f616fe4ff66e0f595491ed72ce1197d44063696bd55258e719c6b34f8`
- **Semantic repeats caught:** `38/40` (F1 baseline `4/40`, gate `>= 36/40`)
- **Forbidden opener repeats:** `0/12` (F1 baseline `8/12`, gate `0`)
- **False blocks on essential controls:** `0/40` (gate `0`)
- **Abstentions:** `2` (`2` on uncertain repeats, `0` on controls)
- **Guard latency:** median `9.77 us`, p95* `20.50 us`, max `26.97 us` (baseline median `3.51 us`)
- **Confusion matrix:** TP=`38`, FP=`0`, TN=`40`, FN=`0`, AbstainRepeat=`2`, AbstainControl=`0`
- **F1 regression suite:** `38` cases checked, passed=`true`
- **Safe F1 fallback verified:** `true`

## Intent Dictionary

| Intent Key | Kind | Topic | Missing Slot |
|---|---|---|---|
| `open_topic` | `open_topic` | `conversation` | `topic` |
| `identity:music:piece_title` | `identity` | `music` | `piece_title` |
| `identity:story:protagonist` | `identity` | `story` | `protagonist` |
| `identity:story:setting` | `identity` | `story` | `setting` |
| `parameter:music:dynamics` | `parameter` | `music` | `dynamics` |
| `parameter:music:key` | `parameter` | `music` | `key` |
| `parameter:music:tempo` | `parameter` | `music` | `tempo` |
| `parameter:music:time_signature` | `parameter` | `music` | `time_signature` |
| `parameter:rehearsal:duration` | `parameter` | `rehearsal` | `duration` |
| `parameter:rehearsal:focus_section` | `parameter` | `rehearsal` | `focus_section` |
| `parameter:session:difficulty` | `parameter` | `session` | `difficulty` |
| `parameter:session:goal` | `parameter` | `session` | `goal` |
| `parameter:story:length` | `parameter` | `story` | `length` |
| `parameter:voice:pace` | `parameter` | `voice` | `pace` |
| `preference:music:harmony` | `preference` | `music` | `harmony` |
| `preference:music:instrument` | `preference` | `music` | `instrument` |
| `preference:music:style` | `preference` | `music` | `style` |
| `preference:story:genre` | `preference` | `story` | `genre` |
| `preference:story:tone` | `preference` | `story` | `tone` |
| `schedule:rehearsal:next_day` | `schedule` | `rehearsal` | `next_day` |
