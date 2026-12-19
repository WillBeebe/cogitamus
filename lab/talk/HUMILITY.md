# What would make Atlas doubt itself?

[Open the replay](http://127.0.0.1:8190/) · [Hear Atlas after two disagreements](humility-evidence/2.wav) · [Inspect the signed messages](humility-evidence/trace.json) · [Download the results](humility-results.json)

In the [previous experiment](VERIFICATION.md#one-run-stopped-learning), Atlas became so sure of its own estimates that it stopped asking questions for 56 shifts. One family of instruments was actually a coin toss.

**Atlas can identify beliefs worth checking again.** In stable conditions, challenging confident estimates while keeping all earlier replies cut the error rate among those estimates from 16.37% to 7.37%. Atlas also expressed high confidence much less often. Final delivery accuracy barely changed. When the world changed, the biggest benefit came from forgetting old evidence. When the reference itself became unreliable, forgetting made things worse.

Here, *intellectual humility* has a narrow operational meaning. Can a rule recognize that a confident prediction depends heavily on a few observations and spend a scarce check to test it?

## Return to the moment Atlas stopped

We reconstructed seed **91,065** from the original generator and the first eight shifts of the original policy. All six strategies inherit exactly the same 16 paid replies. We compare their choices on the remaining 56 shifts, covering 1,792 disputes.

- **After shift 8**, four earlier checks in family B all favored the original. Atlas estimated an 8.33% chance that the alternate was better. Under its model even a dissenting 90% reliable reference would leave the original narrowly ahead. Every family looked this certain.
- **At shift 9**, Atlas asked what a single dissent among those four earlier replies would have done. The alternate would have risen to 29.17%, making a check useful. Atlas checked stations 3 and 5, both in family B. Both real replies disagreed. Each moved its own station to 45% for the alternate. Atlas still kept the original at both stations and got both settings wrong.
- **At shift 10**, the history now contained two genuine dissents in six replies. The prior for new stations in B rose to 34.375%. Another check could now change a decision. The original policy remained at 8.33% for the rest of the run.

| Policy after shift 8 | Checks used | Correct final names | False changes |
|---|---:|---:|---:|
| Original rule | 0 | 80.75% | 65 |
| Spend spare checks on the busiest stations | 112 | 84.32% | 34 |
| Challenge with full history | 112 | 84.15% | 35 |
| Recent history alone | 112 | 84.32% | 35 |
| Challenge with recent history | 112 | 84.04% | 34 |
| Always check the two busiest | 112 | 83.20% | 43 |

**The simple fallback broke the deadlock too.** The two busiest stations happened to be in B in shift 9. This is a selected failure case. Its recovery motivated a separate comparison on fresh seeds.

## What a challenge does

Each shift offers eight stations, two settings per station and at most two independent checks. The settings give opposite, repeatable readings for an anonymous calibration target. Every station has an observed family and a known caseload. A paid reference checks the target. Only the scorer has the true setting and the answers to later disputes.

The [original estimator](../verification/verification.go) estimates the probability `p` that the alternate is better from earlier checks in that family. If `a` of `n` checks favor the alternate, it smooths the fraction to `(a+1)/(n+2)`, subtracts 0.1, divides by 0.8 and clips to [0, 1]. It assumes independent references are 90% reliable. The immediate value of a check is `caseload × max(0, min(p, 1−p) − 0.1)`, measured in expected cases on a better setting.

The [challenge rule](../verification/humility.go) acts only when that value is zero. It temporarily reverses one earlier majority reply in that family and recomputes the value. This hypothetical value can raise a station's priority. Atlas keeps the actual prior for all decisions. A real reply multiplies the odds for the side it supports by nine. A tie keeps the original. Current purchases are planned together and affect family estimates starting on the next shift.

The **recent history** rule retains the previous 16 completed shifts, including shifts with no checks. Policies other than the original fill any remaining slots with the busiest unchecked stations. Ties go to the earlier station. All comparisons except the original use exactly two checks per shift. The one-reply test and 16-shift window are fixed design choices. Atlas learns family trust from its own observations.

## What changed on fresh seeds?

We ran the [paired benchmark](../verification/bench/humility.go) from empty histories on 128 seeds (92,001–92,128). Each seed covers 64 shifts of 32 disputes. All policies get identical station assignments, underlying cases and potential replies within each condition. Each sees only its own purchased replies. The four conditions reuse matched draws, so their case counts should not be added as independent samples.

The [generator](../verification/bench/world.go) assigns each family a hidden alternate success rate of 5%, 30%, 50% or 95%, permuted per seed. The worse setting flips every probe together in 35% of disputes. Both retain private reader noise. Each dispute gets three questions. A deferred decision retains the original recipient and counts toward final accuracy. Intervals below are paired 95% intervals over the 128 seed means. Differences use the unrounded counts.

| Strategy | Stable | Sides reverse | Reference copies original | All families 50/50 |
|---|---:|---:|---:|---:|
| Original rule | 83.69% | 73.97% | 78.96% | 79.66% |
| Fill spare checks | 83.72% | 73.98% | 78.89% | 79.66% |
| Challenge with full history | 83.74% | 74.22% | 78.71% | 79.66% |
| Recent history alone | 83.52% | 81.43% | 76.98% | 79.94% |
| Challenge with recent history | 83.49% | 81.50% | 76.97% | 79.93% |
| Busiest first | 83.33% | 78.26% | 78.11% | 80.63% |

Stable and balanced columns cover all 262,144 disputes per condition. The middle columns cover the 131,072 disputes **after** the unannounced change at shift 33.

### Is Atlas less often confidently wrong?

We count a prior as confident when it assigns at least 90% to one setting **before** buying a check. Here are three ways to read the stable result, across 65,536 station decisions for each policy.

| Full-history policy | Confident estimates | Wrong among confident | Confident and wrong among all |
|---|---:|---:|---:|
| Fill spare checks | 5,834 (8.90%) | 955 (16.37%) | 1.46% |
| Challenge | 1,682 (2.57%) | 124 (7.37%) | 0.19% |

Both spent 16,384 checks. Challenging the prior reduced the share of all stations with confident errors by **1.27 percentage points** (95% interval 0.75–1.78). It also changed which stations met the confidence threshold. The conditional rates compare different subsets. The mean squared error of all prior probabilities fell slightly, from 0.1685 to 0.1675. Final accuracy changed by **+0.026 points** (−0.036 to +0.087). The evidence for an overall accuracy benefit here is inconclusive.

### Which mechanism helped after the reversal?

With a reliable reference, the combined policy rose from 77.05% in the first eight shifts after reversal to 83.36% in the final eight. Over the full second half it beat the original by **7.53 points** (+7.10 to +7.96), reducing false changes from 9,185 to 4,358.

With equal budgets, shortening history alone improved on the fill control by **7.45 points** (+7.03 to +7.88). Adding challenges on top of the shorter history shifted accuracy by just **+0.06 points** (−0.09 to +0.21). With full history, challenges added **0.24 points** over filling (+0.05 to +0.44).

### Where it fails

When the reference started copying the original measurement, the combined policy lost **1.99 points** against the original rule (−2.33 to −1.65). In the final eight shifts its confident mistakes reached 44.92% of all stations. Forgetting older independent evidence made repeated agreement especially persuasive.

The next unresolved question is whether Atlas can test the independence of its reference. It would need a source of evidence that can disagree with both a faulty original and its copy.

## Five signed trials on two machines

Atlas, Piper, the instrument and the reports ran on an Apple silicon Mac. Elora and the reference ran separately on Linux x86-64. The [instrument and reference](humility.go) used distinct signed Fari streams. The reference enforced the allowance. A check bought one bit for one station. The system generated speech locally after the decisions.

| Trial | Checks in order | What happened at station 3 |
|---|---|---|
| [1 · Stalled](http://127.0.0.1:8190/#run-1) | None | The original rule kept Mae, incorrectly. |
| [2 · Challenge](http://127.0.0.1:8190/#run-2) | 3, 5 | Two real disagreements entered the archive. Mae still won this time. |
| [3 · Next shift](http://127.0.0.1:8190/#run-3) | 3, 1 | A fresh station in B started at 34.375%. A check supported the original. Mae was correct. |
| [4 · Immediate value](http://127.0.0.1:8190/#run-4) | 3, 5 | A check changed the setting, leading Atlas to correct the recipient to Ivy. |
| [5 · Opportunity cost](http://127.0.0.1:8190/#run-5) | 1, 2 | Challenging two high-volume stations consumed the allowance. Atlas missed the correction to Ivy. |

The first three use the old simulation's actual history, station families, contrasts, caseloads and reference tapes. Trial 3 starts a new process with the two purchases reconstructed from trial 2's signed exchanges. The final pair is a constructed tradeoff with identical observations. The [fixture](humility_fixture.py) expands each binary contrast into four illustrative views from eight readers and attaches a synthetic key dispute. These demonstrations illustrate the effects on one decision and do not estimate population accuracy.

The [audit](humility.py) verifies 118 signed frames across 25 streams. It independently enumerates possible changes to the historical counts using exact fractions, reconstructs the purchases and settings, verifies the questions, corrections and downstream plans, and compares a fresh local replay without the generator, previous evidence, results or scorecard. Signatures verify the source of a reply. Shared errors can still occur between different signers.

## Reproduce

From the repository root with Go and Python, run the commands below. The Mac and Linux builds produced byte-identical benchmark JSON. Playback uses the checked-in recordings.

```sh
go test -race -mod=readonly ./lab/verification/... ./lab/talk
./lab/talk/run.sh humility-fixture | python3 -B lab/talk/humility_fixture.py | diff - lab/talk/humility-observations.json
./lab/talk/run.sh humility-bench | diff - lab/talk/humility-results.json
./lab/talk/run.sh humility-audit
./lab/talk/run.sh humility-check
./lab/talk/run.sh humility-text
./lab/talk/run.sh humility-serve
```

[Open the replay](http://127.0.0.1:8190/) · [HTML source](humility.html) · [Historical observations](humility-observations.json) · [Separate scorecard](humility-scorecard.json)

For a new device recording, follow the [voice setup](README.md#run-locally). Install a matching build on a trusted second device. For Linux x86-64 use `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk`. Choose a new output directory and add `--host-key-alias` if needed.

```sh
./lab/talk/run.sh humility-demo --target user@host \
  --remote-mind /absolute/path/to/mind --output /tmp/new-humility
./lab/talk/run.sh humility-audit /tmp/new-humility/trace.json
```
