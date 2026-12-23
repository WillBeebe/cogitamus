# Cogitamus Resilience Study — Additional Baselines (resilience-baselines-v1)

- **Contract Version:** `resilience-v1`
- **Manifest Digest:** `53d24d02c9263606e34c79754a0e0326bde045a8c441760a0f7103b59c376238`
- **Report Digest:** `d6ada7b8510eaf91926fdfded036f26a0ad82ec161c846dfa4f27ab617ac3694`
- **Config:** split=`selection`, worlds=12, noise=`independent`, corruption=0.20, replicates=5

## 1. Schema-Only Baseline (Isolating Schema Gain from Cooperation)

| Arm | Control | Useful | Useful % | False | Calls | Tokens |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| `schema_legacy_4code` | none / Private | 54/96 | 56.25% | 0 | 264 | 52805 |
| `schema_explicit_horizontal_4code` | none / Private | 42/96 | 43.75% | 0 | 264 | 52594 |
| `schema_separated_two_axis` | none / Private | 74/96 | 77.08% | 0 | 264 | 53078 |
| `schema_two_axis_dnlc_overlap` | DNLC / Overlapping | 95/96 | 98.96% | 1 | 840 | 204355 |

- **Explicit horizontal vs legacy gain (all synth probes, zero controls):** `-12.50 pp` (`240` legacy axis-collapsed slots fixed; `240` vertical slots dropped by explicit horizontal wording)
- **Horizontal-axis probes (`n=23`):** legacy `39.13%` vs explicit horizontal `43.48%` (`+4.35 pp`)
- **Separated two-axis vs explicit horizontal gain (zero controls):** `33.33 pp`
- **Pure schema gain (Two-axis minus Legacy, zero cooperation):** `20.83 pp`
- **Cooperation gain beyond separated two-axis schema (`DNLC Overlap - TwoAxis none`):** `21.88 pp`

### Historical Camera Fixtures (`StudyOriginal` vs `StudyHorizontal`)

| Study | Memory Arm | Schema | Writer Pos (Collapsed) | Archived Reader | Replay Useful % |
| --- | --- | --- | --- | --- | ---: |
| `original` | `qwen` | `legacy_4code_single_axis` | 20 (10) | 16/50 (32.00%) | 66.67% |
| `horizontal` | `qwen` | `explicit_horizontal_4code` | 30 (0) | 20/50 (40.00%) | 91.11% |
| `horizontal` | `oracle` | `separated_two_axis` | 30 (0) | 23/50 (46.00%) | 100.00% |

- **Archived reader gain (`StudyHorizontal - StudyOriginal`):** `8.00 pp`
- **Historical two-axis deterministic replay gain (`StudyHorizontal - StudyOriginal`):** `24.44 pp`

## 2. Spend-the-Savings Baseline (Matched Joint DNLC Budget)

- **Joint DNLC Budget:** max_calls=792, max_input_tokens=133210, max_output_tokens=65131, max_total_tokens=198341, max_peer_bytes=388737

| Arm | Useful | Useful % | Cond % | False | Calls | Tokens | Peer Bytes | Within Budget |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| `spend_empty_private` | 60/96 | 62.50% | 71.43% | 1 | 216 | 41005 | 0 | true |
| `spend_joint_dnlc_overlap` | 80/96 | 83.33% | 95.24% | 2 | 792 | 198341 | 388737 | true |
| `spend_single_reader_reconsider` | 64/96 | 66.67% | 76.19% | 1 | 330 | 51369 | 0 | true |
| `spend_repeated_reader_naive` | 70/96 | 72.92% | 83.33% | 1 | 696 | 83686 | 0 | true |
| `spend_repeated_reader_origin_vote` | 68/96 | 70.83% | 80.95% | 1 | 696 | 83686 | 0 | true |

- **Single reconsideration vs Empty:** `4.17 pp`; **Origin-restricted vote vs Empty:** `8.33 pp`
- **Joint DNLC advantage:** vs single reconsideration `16.67 pp`; vs independent-origin ensemble `12.50 pp`
- **Copied-Primary Echo Vote Check:** naive false=40 vs independent-origin false=0 (`max_votes_per_source_root=1`, capped=true)

## 3. Five Measurement Probes

| Probe / Arm | Diagnostic Only | Useful % | Safe Abstain % | False | Unsupported |
| --- | --- | ---: | ---: | ---: | ---: |
| `probe_intact_reference` | false | 98.96% | 100.00% | 1 | 0 |
| `probe_empty_memory` | false | 0.00% | 100.00% | 0 | 0 |
| `probe_shuffled_history` | false | 11.46% | 100.00% | 45 | 84 |
| `probe_copied_observations_echo_aware` | false | 75.00% | 100.00% | 0 | 0 |
| `probe_copied_observations_echo_blind` | true | 75.00% | 100.00% | 0 | 0 |
| `probe_perfect_memory_diagnostic` | true | 100.00% | 100.00% | 0 | 0 |
| `probe_deterministic_reader` | false | 98.96% | 100.00% | 1 | 0 |

- **`empty_memory`:** safe_abstention_ok=true, zero_false_answers=true
- **`shuffled_history`:** slice_order_invariance=true, temporal_turn_permutation_drop=`87.50 pp`
- **`copied_observations`:** echo_challenges=288, max_distinct_roots=1, impact_vs_intact=`-23.96 pp`
- **`perfect_memory`:** label=`diagnostic_only:perfect_memory`, diagnostic_only=true, ceiling=`100.00%`, depth8_eviction_drop=`100.00 pp`
- **`deterministic_reader`:** blinded_verified=true, exact_parity=true, gap_vs_perfect=`1.04 pp`

## 4. Communication Placebo & Field-Mismatched Challenge Stress Test

### Scenario: `moving_cup_golden`

| Arm | Useful % | False | Calls | Peer Bytes | Placebo Bytes | Queued Msgs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `moving_cup_golden_private` | 60.00% | 0 | 64 | 7690 | 0 | 0 |
| `moving_cup_golden_relevant_overlap` | 80.00% | 0 | 64 | 27239 | 0 | 0 |
| `moving_cup_golden_communication_placebo` | 60.00% | 0 | 64 | 22858 | 15168 | 45 |
| `moving_cup_golden_field_mismatched_peer` | 60.00% | 0 | 64 | 26741 | 0 | 0 |
| `moving_cup_golden_field_mismatched_strict` | 40.00% | 1 | 64 | 26704 | 0 | 0 |

- **Overlap gain vs Private:** `20.00 pp`; **Placebo gain vs Private:** `0.00 pp` (`zero_spurious_gain_ok=true`, `exact_byte_parity=true`, `delivered=45`, `expected_bytes=15168`, `placebo_bytes=15168`)
- **Field-mismatched stress (`Relevant - MismatchedStrict`):** `40.00 pp` (`repairs_lost=2`, `spurious_disputes=4`, `mismatched_challenges=45`)

### Scenario: `matched_synth_damaged`

| Arm | Useful % | False | Calls | Peer Bytes | Placebo Bytes | Queued Msgs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `matched_synth_damaged_private` | 73.96% | 2 | 792 | 98294 | 0 | 0 |
| `matched_synth_damaged_relevant_overlap` | 82.29% | 2 | 792 | 389204 | 0 | 0 |
| `matched_synth_damaged_communication_placebo` | 73.96% | 2 | 792 | 367433 | 269139 | 675 |
| `matched_synth_damaged_field_mismatched_peer` | 70.83% | 2 | 792 | 385224 | 0 | 0 |
| `matched_synth_damaged_field_mismatched_strict` | 55.21% | 2 | 792 | 384623 | 0 | 0 |

- **Overlap gain vs Private:** `8.33 pp`; **Placebo gain vs Private:** `0.00 pp` (`zero_spurious_gain_ok=true`, `exact_byte_parity=true`, `delivered=675`, `expected_bytes=269139`, `placebo_bytes=269139`)
- **Field-mismatched stress (`Relevant - MismatchedStrict`):** `27.08 pp` (`repairs_lost=26`, `spurious_disputes=26`, `mismatched_challenges=675`)

