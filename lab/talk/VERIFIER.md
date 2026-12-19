# Who checks the verifier?

[Explore the 64 shifts](http://127.0.0.1:8191/) · [Listen to Atlas](verifier-evidence/3.wav) · [Inspect both signed sessions](verifier-evidence/trace.json) · [Compare the rules](http://127.0.0.1:8191/#holdout)

When a [previous experiment](HUMILITY.md#where-it-fails) gave Atlas a verifier that repeated the original instrument’s mistakes, agreement made Atlas increasingly confident in the wrong setting. Could Atlas notice the problem, seek another opinion and recover on the same budget?

**Yes, under specific conditions.** Atlas spent a check on a third source and used disagreements to decide when to stop consulting the verifier. In 128 fresh simulations with persistent copying, this raised final delivery accuracy from **78.56% to 82.67%** compared with always consulting the verifier. The third source had independent errors. When it copied too, the test raised no alarms.

## Two checks, one question

Each shift brings eight new stations. Each has an original setting and an alternate that give opposite readings on a calibration target. One setting is better for the cases that follow. Atlas sees the original reading, instrument family and case count at each station. It has two checks **in total**. A check buys one bit from one source at one station.

The usual verifier is nominally 90% reliable. The third source is less accurate at 80%. Atlas starts with an empty history. It normally checks the two busiest stations with the usual verifier. If a shift ends with at least five consecutive verifier replies agreeing with the original, Atlas spends **both** checks on the same target next shift. It picks the station where it expects the original to be most likely wrong, breaking ties by caseload and then by position.

A conflict occurs when the original and verifier match but the third source disagrees. A verifier dissent ends the test. On a switch, Atlas sets the verifier aside for the rest of the run and sends both checks to the third source at two distinct stations. The [policy](../verification/verifier.go) fixes these rules. Atlas learns instrument-family probabilities from purchased bits. It never sees the copying schedule, private settings, unpurchased bits or answers to the later cases.

## Follow the signed exchange

We used the first seed of the initial study, 93,001. Both rules ran from empty memory on the same observations, with a separate process and fresh identity for each role. Copying began at shift 33 without an announcement.

| Shift | What Atlas observed | What happened next |
|---|---|---|
| [26–27](http://127.0.0.1:8191/#shift-26) | One conflict, followed by a verifier dissent | Atlas cleared the suspicion. |
| [34](http://127.0.0.1:8191/#shift-34) | Five consecutive matches | Atlas reserved both checks for a single station. |
| [35](http://127.0.0.1:8191/#shift-35) | Station 6 gave 1, the verifier gave 1, the third source gave 0 | Atlas sought another pair. |
| [36](http://127.0.0.1:8191/#shift-36) | The same conflict at station 7 | The first rule switched. The scorer later confirmed both shared errors. |
| [37](http://127.0.0.1:8191/#shift-37) | The first rule used the third source at stations 4 and 6 | Both replies were wrong. The third source is fallible. |
| 42 | The stricter rule had accumulated six conflicts in eight pairs since shift 35 | It switched for shift 43. |

The [interactive replay](verifier.html) follows the first rule. Expand **Reveal the simulator’s answer** to compare it with using only the verifier. The downloaded trace includes both policies. Atlas and the board ran on an Apple silicon Mac. The two checkers ran as separate Linux processes on Elora. Each shift includes a board request, two purchases and a commitment to all eight settings, each with a signed Fari reply. Across the two runs we verified **1,024 frames on six streams** and 256 purchases. The four spoken explanations were scripted from the trace and synthesized locally afterwards.

## Why we changed the first rule

The first rule switched after two conflicts among the last three pairs in the same streak. In the [initial study](verifier-results.json), seeds 93,001–93,128, it switched in all 128 persistent-copy runs, after a median of five shifts. It also switched in **67 of 128** runs where the original had genuinely improved. Of 265 paired conflicts in that condition, only four involved an actual shared error. The third source can contradict two correct sources.

We kept the first result and evaluated a stricter rule on [fresh seeds 94,001–94,128](verifier-holdout.json). Both rules used the same draws. Two runs of the first rule had already switched before shift 33, leaving 126 able to trigger after the change. The stricter rule had no early switches.

| Condition from shift 33 | First rule, new switches | Stricter rule, new switches | Stricter median delay | Verifier only | Third only | Stricter rule |
|---|---:|---:|---:|---:|---:|---:|
| Independent throughout | 0/126 | 1/128 | 1 | 83.86% | 82.99% | 83.79% |
| Verifier always copies | 126/126 | 128/128 | 8 | 78.56% | 82.99% | 82.67% |
| Verifier copies 75% of the time | 123/126 | 65/128 | 14 | 80.27% | 82.99% | 81.51% |
| Both checkers copy | 0/126 | 0/128 | — | 78.56% | 78.32% | 78.08% |
| Original improves to 95% in all families | 61/126 | 1/128 | 15 | 83.20% | 82.00% | 82.64% |

Delay counts shifts from 33 through the first switch, among runs that switched in that interval. Observation ends at 64. Accuracy covers all 131,072 second-half delivery cases per condition and policy, including early and absent switches. A deferral keeps the original recipient. The scorer uses identical potential outcomes across policies. The conditions reuse draws and their sample counts overlap.

### What the controls tell us

- **Persistent copying.** Among 904 paired probes, the two matching sources were both wrong 845 times. The third source exposed 666 of those mistakes. Of 673 total conflicts, 666 were genuine shared errors. These are targeted observations. They overrepresent stations Atlas already suspects.
- **One apparent success was also a false alarm.** Seed 94,084 produced exactly the same decision on shift 33 in the independent and copying worlds. Only 127 of 128 switches distinguished those worlds within the run. The [tests](../verification/bench/verifier_test.go) preserve that example and the false alarm on seed 94,100 after genuine improvement.
- **The gain depends on the alternative.** Under persistent copying, the stricter policy gained 4.10 percentage points over verifier only (paired 95% interval +3.80 to +4.41). Always using the third source did 0.33 points better than the stricter policy. With healthy sources the stricter policy beat third only by 0.80 points and trailed verifier only by 0.07. Always splitting the checks between the two sources on distinct stations reached 80.80% under persistent copying. Switching on a streak alone had already discarded a healthy verifier in 88 of 128 runs before shift 33.
- **The price of caution.** Waiting for stronger evidence missed 63 intermittent-copy runs by shift 64. Even without switching, testing a single target can leave a second station unchecked. After genuine improvement the stricter policy lost 0.56 points against verifier only.
- **No independent witness.** When both checkers copied the original, 3,098 paired targets were shared mistakes and there were no conflicts. The same three matching bits can arise from a correct original or a faulty original and two copies. The messages alone cannot distinguish them. Signatures authenticate senders. Independence is a separate assumption.

The [next experiment](INVENTION.md) gives Atlas a physical relation it can test in a simulation. Can two weighings expose a unanimous mistake?

## How the stricter test works

For a target chosen **before** either reply, independent checkers at the stated reliabilities produce the conflict pattern with probability 0.90 × 0.20 = 0.18 when the original is right, or 0.10 × 0.80 = 0.08 when it is wrong. Either way the conditional probability is at most 0.18. This holds even when Atlas preferentially selects suspicious targets, provided fresh checker errors remain conditionally independent.

Each new sequence of paired checks starts with a likelihood ratio of 1. Multiply by 0.75/0.18 on a conflict and 0.25/0.82 on agreement. A verifier dissent abandons the sequence. The 0.75 alternative is a design choice. On attempt number *j*, switch if the ratio reaches 20 × *j* × (*j* + 1). Under the assumed healthy model, the expected multiplier is at most one. Starting from 1 and stopping at the threshold or end of the sequence, the expected ratio is at most 1, so the crossing probability is bounded by 0.05/(*j* × (*j* + 1)). Summing over attempts bounds the probability of any false switch within a run by 5%. The bound depends on the error assumptions. Correlation or miscalibration can invalidate it.

For station decisions, each family starts at 50%. Given paid checks with nominal error probabilities *e*, estimate the alternate’s chance as (0.8 + number of dissents − sum of *e*) / (1.6 + sum of (1 − 2*e*)), clipped to 5–95%. During a test and after switching, exclude the suspect sequence of verifier matches. If suspicion clears, restore them on the next shift. Each current reply multiplies the odds for its side by nine for the verifier or four for the third source. A verifier match in a pair has no vote. When the verifier dissents, both replies count. Ties keep the original.

The [simulation](../verification/bench/verifier.go) draws hidden family rates of 5%, 30%, 50% and 95% for the alternate, randomly assigned per seed. It reuses the [delivery task](../verification/bench/world.go) with 32 disputes per shift, three downstream questions per dispute and shared probe inversion on 35% of cases using the worse setting. Every policy spends exactly 16,384 checks across 128 runs per condition. Intervals use paired differences in seed means, with 127 degrees of freedom.

## Reproduce the evidence

Run from the repository root with Go and Python. The [audit](verifier.py) reopens the signed messages, reconstructs the decisions with exact fractions and repeats the run locally without saved results, audio, scorecards or previous traces. The Mac and Linux benchmark and fixture outputs matched byte for byte.

```sh
go test -race -mod=readonly ./lab/verification/... ./lab/talk
./lab/talk/run.sh verifier-fixture | diff - lab/talk/verifier-observations.json
./lab/talk/run.sh verifier-bench | diff - lab/talk/verifier-results.json
./lab/talk/run.sh verifier-holdout | diff - lab/talk/verifier-holdout.json
./lab/talk/run.sh verifier-audit
./lab/talk/run.sh verifier-check
./lab/talk/run.sh verifier-serve
```

[Open the replay](http://127.0.0.1:8191/) · [View the raw inputs](verifier-observations.json) · [Inspect the protocol](verifier.go)

For a fresh recording, follow the [voice setup](README.md#run-locally) and place a matching executable on a trusted second machine. For Linux x86-64 build with `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk`. Use an unused output directory and add `--host-key-alias` when needed.

```sh
./lab/talk/run.sh verifier-demo --target user@host \
  --remote-mind /absolute/path/to/mind --output /tmp/new-verifier
./lab/talk/run.sh verifier-audit /tmp/new-verifier/trace.json
```
