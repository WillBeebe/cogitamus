# Which readers can Atlas trust?

[Replay the correction](http://127.0.0.1:8186/#run-3) · [Listen](calibration-evidence/3.wav) · [Inspect the signed trials](calibration-evidence/trace.json) · [Compare policies](calibration-results.json) · [Reproduce](#reproduce)

Three of six simulated readers became unreliable without warning. Atlas estimated which ones had changed by comparing their readings on separate targets. Nobody told it the correct value of a target, the recipient of the key, which readers were failing or when they recovered.

**During the fault, calibration improved final accuracy by 8.94 percentage points across 24,576 disputes.** After repair, Atlas took time to trust the readers again. Counting every case from startup through recovery, the advantage was **0.93 points**. A fault that hit every reader in the same way escaped detection entirely.

## One slip, four decisions

In the [previous investigation](INVESTIGATION.md), Atlas trusted the advertised accuracy of each test. Here we hold the reports and pickup slip fixed. The seal and ink point toward Mae, while the watermark, notch and time stamp favor Ivy over Mae. Each run starts with Atlas telling Elora the key is for Mae. Elora assigns the red locker and Piper prepares the route. Then a second report names Ivy.

The only change between runs is the amount of earlier calibration history available before either report arrives. Each run uses fresh processes. The [slip](calibration-observations.json) is a deliberately conflicting example. The [scorecard](calibration-scorecard.json) identifies Ivy for retrospective scoring.

| Run | Targets seen | Estimated seal / ink / fold accuracy | Three checks in order | What happened |
|---|---:|---|---|---|
| [Advertised](http://127.0.0.1:8186/#run-1) | 0 | 92 / 88 / 95% | Seal, fold, ink | Atlas backed Mae at 98.67% and kept the wrong route. |
| [Healthy](http://127.0.0.1:8186/#run-2) | 96 | 89 / 90 / 95% | Ink, watermark, seal | Mae led at 78.02%. Atlas deferred and the wrong plan stayed in force. |
| [Three impaired](http://127.0.0.1:8186/#run-3) | 192 | 51 / 66 / 51% | Watermark, notch, time stamp | Ivy reached 97.65%. Atlas corrected Elora, who told Piper to switch to blue. The parcel still needed the red stop. |
| [Restored](http://127.0.0.1:8186/#run-4) | 288 | 87 / 95 / 93% | Ink, notch, seal | The repaired readers regained trust. On the same misleading slip, Atlas again chose Mae, at 91.64%. |

The fourth run shows why we measure recovery across fresh cases. A reliable reader can still be wrong on a particular slip. These four illustrations isolate the effect of changing trust. They do not estimate how often it works.

Atlas and Piper ran in separate processes on a Mac, with Elora on Linux x86-64. The instrument and reports came from two other Mac processes. The instruments, targets and delivery are simulated. Each recording narrates the decisions afterward using local speech synthesis.

## Learning without a reference answer

On each calibration target all six channels read **one shared, unknown bit**. Every channel has its own chance of flipping that bit. Suppose we encode readings as −1 and +1. Write reader skill as `s = 2 × accuracy − 1`. With independent symmetric errors, the mean product of two readers' outputs estimates `sᵢ × sⱼ`. The unknown target cancels when multiplied by itself. If one reader repeatedly disagrees with five others that usually agree, the fit lowers that reader's rating.

The [Go tracker](../calibration/tracker.go) updates all 15 pairwise agreements over a rolling window of 96 targets. It uses the advertised ratings for the first 23 rows. From row 24 onward it fits the six skills jointly by regularized least squares. The objective is the sum of squared pair errors times the current row count, plus a common penalty of `4 × (s − 0.4)²` per reader. It starts from skill 0.5, takes 24 simultaneous half-damped updates and rounds to whole percentages between 51 and 99. These design choices assume a positive relationship to the target. Estimates are inputs to a decision rule, with sampling error of their own.

The [signed exchange](calibration.go) requests a log before the reports. Its response contains one six-bit mask per row, encoded as one plus the mask. The low bit belongs to origin 1. The seal and its photograph share a channel. The constant serial-code test has no information gain. The instrument preloads both histories and slip readings before joining. Atlas computes the ratings internally and applies them to the existing [investigation policy](../investigation/inquiry.go). A switch still requires at least 90% model probability and two distinct readings favoring the leader over its closest rival.

The [audit](calibration.py) verifies 68 signed frames across 16 streams. It recomputes the estimates from disagreement counts, checks the question rankings, probabilities, decisions and recipient updates, then repeats the trials in a directory without the scorecard, fixture generator, results or previous evidence. The only calibration input is the unlabeled log. A separate check verifies that the saved log reproduces from the [fixture generator](calibration_fixture.py). Signatures authenticate envelopes. They cannot certify that an instrument reports an accurate measurement.

## How much does it help?

The [simulation](../calibration/bench/main.go) ran 128 independent seeds from 60,001 through 60,128 per condition. Each stream contained 192 healthy cases, 192 cases under the intervention and 192 after repair. The tracker ran continuously. The [generator](../calibration/bench/world.go) shuffled the three identities and probe order and drew a hidden recipient with probabilities 45%, 45% and 10%. It precomputed all potential responses. Every policy used exactly three distinct case probes. Only selected readings reached the decision rule.

**Calibration has an extra cost.** After each dispute, six additional readings of a separate target become available for future cases. The original policy can skip those readings. The comparison matches case questions, and the shuffled control also uses the same calibration data. The benchmark assumes calibration errors transfer to the case probes.

| Phase of the three-reader fault | Cases | Advertised | Self-calibrated | Paired change in points (95% interval) |
|---|---:|---:|---:|---:|
| Before failure, last 96 | 12,288 | 82.48% | 82.31% | −0.17 (−0.66 to +0.32) |
| Fault, first 96 | 12,288 | 49.34% | 56.99% | +7.65 (+6.75 to +8.55) |
| Fault, last 96 | 12,288 | 49.53% | 59.75% | +10.22 (+9.28 to +11.17) |
| Repair, first 96 | 12,288 | 82.63% | 70.62% | −12.00 (−12.82 to −11.19) |
| Repair, last 96 | 12,288 | 81.97% | 82.45% | +0.49 (−0.10 to +1.08) |
| **Whole stream including startup** | **73,728** | **71.38%** | **72.31%** | **+0.93 (+0.62 to +1.25)** |

Final accuracy counts every unresolved case against its original plan. Intervals use paired Student’s t estimates across 128 seed means because cases within a history are dependent. The whole stream includes the first 96 startup cases per seed omitted from the phase breakdown.

In the second half of the fault, the three readers originally rated 95%, 90% and 90% actually worked 55% of the time. Mean estimates fell to 56.62%, 56.26% and 56.31%. Their share of selected questions fell from 81.44% under fixed ratings to 4.47% with calibration.

| Policy during those 12,288 cases | Final accuracy | Correct changes | False changes | Deferred |
|---|---:|---:|---:|---:|
| Advertised ratings | 49.53% | 1,501 | 1,510 | 59.16% |
| Learned ratings shuffled among readers | 52.99% | 1,187 | 292 | 76.16% |
| Learned ratings assigned to their readers | 59.75% | 1,879 | 102 | 67.71% |
| Given true marginal rates | 60.32% | 1,943 | 94 | 66.71% |

Calibration increased both the number and precision of correct changes. Of the 102 false changes, 85 displaced a correct plan. The privileged comparison receives true rates but still has to infer the recipient.

## Where agreement fails

- **Healthy readers.** Sampling noise alone changed accuracy by −0.25 points (95% interval −0.74 to +0.23) in the matched late block.
- **All six weaken to 60%.** Atlas estimated roughly 62% and deferred 98.01% of cases. False changes fell from 1,459 to 33, but final accuracy also fell from 50.39% to 45.60%. With three probes and the existing confidence threshold, even the true-rate control deferred every case.
- **Shared errors.** An extra inversion affects all readers together on 40% of targets. A flipped unknown bit has the same distribution as the original, so the simulated healthy and impaired worlds can provide byte-identical calibration logs. Actual reader accuracies drop to 56–59% while the fitted ratings remain high. Correction precision falls from 97.67% to 64.75%. An [exact test](../calibration/tracker_test.go) also shows how 25%-accurate readers can look 75% accurate under common inversion.

This demonstrates recovery when individual channels drift and other independent evidence survives. Detecting a common fault would require another source of information with different failure modes.

## Reproduce

From the repository root, run the following with Go and Python. The replay uses the checked-in clips and needs no speech model.

```sh
go test -race -mod=readonly ./lab/calibration/... ./lab/talk
python3 -B lab/talk/calibration_fixture.py | diff - lab/talk/calibration-observations.json
./lab/talk/run.sh calibration-bench | diff - lab/talk/calibration-results.json
./lab/talk/run.sh calibration-audit
./lab/talk/run.sh calibration-check
./lab/talk/run.sh calibration-text
./lab/talk/run.sh calibration-serve
```

[Open the replay](http://127.0.0.1:8186/#run-3) · [HTML source](calibration.html)

To record new two-device trials, complete the [voice setup](README.md#run-locally), build a matching peer for the second machine and use a trusted SSH connection. The example assumes Linux x86-64 and a fresh private output directory. Add `--host-key-alias` if your SSH configuration requires it.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk
# Install that build at the remote path below before recording.
./lab/talk/run.sh calibration-demo --target user@host \
  --remote-mind /absolute/path/to/mind --output /tmp/new-calibration
./lab/talk/run.sh calibration-audit /tmp/new-calibration/trace.json
```
