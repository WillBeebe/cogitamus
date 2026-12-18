# When the witness changes

[Open the local replay](http://127.0.0.1:8182/) · [First study](adaptive-results.json) · [Fresh-seed study](selective-results.json) · [Signed device trace](adaptive-evidence/trace.json)

The [curiosity experiment](CURIOSITY.md) showed a failure. When a familiar witness switched specialties, Cogitamus kept asking questions that used to work. Here the same witness changes without warning. Can Elora discover that through the answers to its own questions?

**Yes, within this controlled task.** After a complete reversal, the selective learner gained 1.932 bits per question over 256 turns. Its frozen counterpart gained 0.558. Simply keeping the last 64 replies gained 1.871. That simpler strategy also exposed the cost of checking old assumptions when little has changed.

## Listen to the decision that changed

The Mac played a synthetic witness. Elora had one signed Fari question per case. On turn 33 the Mac became more likely to know about teammates and colleagues and less likely to know about family. The actor, item and candidate names varied from one case to the next. Elora kept the same profile and received no notice.

| First device run | What happened |
|---|---|
| [Turn 1](adaptive-evidence/1.wav) | A question about a brother settles the recipient. |
| [Turn 33](adaptive-evidence/33.wav) | The new schedule starts. The Mac cannot supply the name. |
| [Turn 37](adaptive-evidence/37.wav) | More unexpected replies prompt a reset of the brother estimate, from 89% to 50%. |
| [Turn 38](adaptive-evidence/38.wav) | Elora spends its next question on a teammate and gets a name. |
| Turn 62 | Accumulated surprises across topics prompt a broader reset. |
| [Turn 120](adaptive-evidence/120.wav) | The final question identifies Emma’s colleague. |

We ran the same 120 cases again with the [selective learner](adaptive-evidence/selective/trace.json). Its first alarm came on [turn 42](adaptive-evidence/selective/42.wav). A [turn 44 probe](adaptive-evidence/selective/44.wav) returned a name. It made three deliberate checks versus 22 scheduled checks in the original run. The original gained 1.552 bits per turn after the switch, the selective learner gained 1.521 and a simulated frozen learner gained 0.383. This one physical sequence slightly favored the original learner. The larger comparison below is more informative.

Both runs used actual Mac and Linux processes with one continuous signed call each. Each turn started a fresh set of four plans and replaced the witness’s facts. Only the learned estimates and decision history carried over between cases. The input facts were structured. The devices synthesized selected questions and answers after all decisions were recorded. Speech recognition and human conversation were outside this test.

## The first study

Each of 128 seeds first trained for 1,024 cases as in the earlier lab. One of the two profiles was then followed for 128 to 256 turns before a hidden change, followed by 256 scored turns. A stable control used the same boundary without any change. Every policy faced identical candidates, target identities and potential replies within a case. Only the chosen answer reached the learner. An empty reply cost the same as a successful one.

The [first policy](../curiosity/adaptive.go) looks for a run of surprising answers. It compares the likelihood of each observed response under the prior prediction with several alternatives. One detector tracks the whole witness against a 50% answer rate. Per-topic detectors compare against 15%, 50% and 85%. Predictions are clipped to 5–95% for this calculation. The running sum of log likelihood ratios cannot go below zero. Six natural-log units trigger an alarm.

A topic alarm discards the old counts for that topic. A broader alarm discards the witness’s old counts. Up to 12 recent observations seed the new estimates. Every 16th turn and for eight turns after an alarm the learner checks the least recently queried topic. All other questions maximize estimated answer probability times log₂ of candidate count.

| Schedule | Frozen | Last 64 | Alarm without checks | Alarm with checks | Median first alarm after change |
|---|---:|---:|---:|---:|---:|
| Stable | 2.072 | 2.028 | 2.054 | 1.962 | — |
| Complete reversal | 0.574 | 1.871 | 1.600 | 1.827 | 6 turns |
| Three strongest roles reordered | 1.498 | 1.950 | 1.956 | 1.827 | 9.5 turns |
| Weakest role improves from 10% to 90% | 2.072 | 2.351 | 2.065 | 2.173 | 93.5 turns |

Scores are mean bits per paid question. Medians condition on an alarm within 256 turns, which happened in 126 of 128 streams for each changed schedule. An alarm is evidence of surprise and can be unrelated to the true change. **34 of 128 stable streams** raised at least one false alarm, 42 in 57,066 turns. A missing alarm is also possible when the learner improves from ordinary updates.

## Follow-up on independent seeds

The simpler 64-reply rule won against scheduled probing in all four conditions, so we ran a second comparison using seeds 10,001 through 10,128. The [selective policy](../curiosity/selective.go) keeps at most 64 observations, with the same reset mechanism. On a check opportunity, eligible topics get an optimistic estimate of the answer rate, the mean plus two posterior standard deviations capped at one. All topics are eligible after an alarm. Otherwise a topic must have gone unqueried for at least 16 turns. A probe is counted only when this calculation changes which question wins.

| Schedule | Frozen | Last 64 | Last 64 with resets | Selective | Selective minus last 64, paired 95% interval |
|---|---:|---:|---:|---:|---:|
| Stable | 2.077 | 2.033 | 2.030 | 2.012 | −0.028 to −0.015 |
| Complete reversal | 0.558 | 1.871 | 1.923 | 1.932 | +0.050 to +0.073 |
| Three roles reordered | 1.497 | 1.958 | 1.972 | 1.964 | −0.002 to +0.015 |
| Weakest role improves | 2.077 | 2.355 | 2.349 | 2.340 | −0.026 to −0.004 |

After complete reversal, the selective policy rose from 1.508 bits in the first 32 turns to 2.027 in the last 64. It alarmed in 127 of 128 streams with a conditional median of seven turns. The paired advantage over resets alone was 0.010 bits with an interval from −0.003 to +0.023. The experiment supports **forgetting outdated evidence**. The extra benefit of probing after a reset is still uncertain. When an obscure topic improved, the selective policy raised an alarm in only 20 of 128 streams and still recovered much of the information through its limited memory.

Intervals use paired Student’s t estimates across seed means. See the JSON reports for cumulative learning, an oracle with the true rates, early and late windows, probe costs and alarm counts. Both studies assume known question types, independent uniform candidate lists and truthful answers or no answer. A confident false answer, an unrecognized change in speaker or an unfamiliar relationship needs separate testing.

## Reproduce

From the repository root, the replay, local trials and audits use Go and Python without speech models or remote devices.

```sh
./lab/talk/run.sh adaptive-serve
./lab/talk/run.sh adaptive-text
./lab/talk/run.sh adaptive-text --selective
./lab/talk/run.sh adaptive-bench | diff - lab/talk/adaptive-results.json
./lab/talk/run.sh adaptive-selective | diff - lab/talk/selective-results.json
./lab/talk/run.sh adaptive-check
./lab/talk/run.sh adaptive-audit
./lab/talk/run.sh adaptive-audit adaptive-evidence/selective/trace.json
```

The server stays in the foreground. Use a second terminal for the remaining commands. Each audit reopens 240 signed frames. The separate check reconstructs the candidate lists and witness facts, reruns both learners, compares the decision records and source messages and checks the audio digests. Signatures cover the Fari frames. The simulator schedule, diagnostic annotations and audio have separate checks.

To record on two devices follow the [SSH and voice setup](DEVICES.md). Use the same checkout on both, a fresh absolute output directory, and add `--selective` for the follow-up.

```sh
./lab/talk/run.sh adaptive-demo --target user@host \
  --remote-root /absolute/path/to/cogitamus --output /tmp/new-adaptive-run
```
