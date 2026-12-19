# Can Atlas teach a nonlinear model?

[Next experiment](RECURSIVE.md) · Can Atlas use its errors to decide when to expand the model that failed on three conditions?

[Watch the handoff](http://127.0.0.1:8194/#run-2) · [Remove the rule](http://127.0.0.1:8194/#workbench) · [Try four loads](http://127.0.0.1:8194/#corners) · [Hear the rule](structure-evidence/2.wav) · [Inspect the evidence](structure-evidence/trace.json)

In the [previous study](DISCOVERY.md), one instrument reversed its answer whenever a loose weight touched the balance. Atlas could adjust eleven coefficients, but it found only **1,526 of 4,096 keys**. We repeated those exact cases. Given the ability to search for a rule, Atlas found **3,997 of 4,096**.

The stronger test was whether Atlas could discover different combinations of conditions and teach a second process how to run them. Across three nonlinear families that fit the supplied instruction set, Atlas recovered **381 of 384 planted rules** and found **11,599 of 12,288 keys (94.39%)**. A fourth family required three conditions. The search allowed only two, and key accuracy fell to **43.51%**.

This is bounded model discovery. The lab provides the possible operations, a linear comparator, a fitting procedure and a planner. The learner chooses the objects, thresholds, operator and coefficients from observations. The recipient already understands the instruction set. The lab uses simulated instruments on two physical computers.

## What the Mac taught Elora

The [learner](../structure/learn/learn.go) on an Apple silicon Mac saw 256 calibration examples. Each gave five known masses, a placement and one bit. In [trial 2](http://127.0.0.1:8194/#run-2), the winning expression reverses the weighted prediction if **exactly one** of the following conditions holds.

- B is on a pad and weighs at least 16 g.
- D is on a pad and weighs at least 12 g.

A new planner on Elora, a Linux x86-64 machine, received this [Fari model](structure-evidence/model.wav) before the board supplied the test inventory. The signed model reply contained 21 tokens. No calibration examples, answer labels, sensor identity or English instructions were in that reply.

| Tokens | Meaning |
|---|---|
| `524 1` | Instrument model, version 1 |
| `2 2 17` | Test B, minimum 16 g |
| `2 4 13` | Test D, minimum 12 g |
| `4 5` | Combine by exclusive OR, then end the expression |
| `30158 29881 30204 29884 30191 29816 30182 29910 30105 29871 30045` | Eleven coefficients, each shifted by 30,001 |

The [interpreter](../structure/model.go) uses the object numbers 1 through 5 for A, B, C, D and the loose weight. A threshold is encoded as its value plus one. A zero threshold tests presence alone. The comparator uses one coefficient per object per side and a bias feature of 10. An integer score above zero means 1. When the rule fires, the transformed score is `1 − score`, so even a score of zero changes its predicted bit.

The [independent pupil](../structure/pupil/main.go) can reconstruct both branches using only the WAV and a public inventory. Its executable has no dependency on the search package, the simulator or the signed recordings. The WAV stores the numerical payload. Its provenance is in the [signed trace](structure-evidence/trace.json).

## How the model became a test

The public claim says A. The empty parcels weigh 10, 13, 10 and 10 g. A key adds 6 g to one parcel. The loose weight is 5 g. The planner knows these constraints and can make two measurements.

1. Atlas puts B, C and the loose weight on the left and A and D on the right. The four candidate scores are +2,669, −4,606, +4,529 and −2,842. The observed bit is 0, leaving B and D.
2. Atlas puts B and the loose weight on the left and A on the right. D is off the instrument. The second bit is 1. The model predicts 0 for a key in B and 1 for a key in D. Atlas chooses **D**.

[Trial 1](http://127.0.0.1:8194/#run-1-step-4) used the same calibration data and hidden load with a linear model. It picked A. [Trial 3](http://127.0.0.1:8194/#run-3) follows the other branch of trial 2 and correctly keeps A. [Trial 4](http://127.0.0.1:8194/#run-4) exchanges identical message contents to trial 3 while the sensor measures a decoy. [Trial 5](http://127.0.0.1:8194/#run-5) shows a model error on a working sensor. The examples come from inventories six and one of composite seed 105,002. They illustrate mechanisms and failures. The benchmark includes every sampled inventory.

### A check that one linear threshold cannot pass

Keep the first placement of trial 2 fixed. Hold A and C at 10 g and the loose weight at 5 g. Change only B and D. These four simulated standards are a post-trial diagnostic. They use no further readings of the unknown load.

| B | D | Learned score before reversal | Received model | Instrument |
|---:|---:|---:|---:|---:|
| 13 g | 10 g | +3,389 | 1 | 1 |
| 13 g | 16 g | +2,843 | 0 | 0 |
| 19 g | 10 g | +4,607 | 0 | 0 |
| 19 g | 16 g | +4,061 | 1 | 1 |

The two diagonal pairs have the same midpoint. Any affine score at that midpoint equals the average of the two endpoint scores on either diagonal. It cannot be both positive and nonpositive. The transmitted model matches all four outcomes. [Explore this example](http://127.0.0.1:8194/#corners).

## Selection and evaluation

Atlas builds 242 candidates from 17 conditions. It can use no reversal, a single condition or two conditions on distinct objects combined by AND or exclusive OR. A placed parcel can be tested for presence or against 12, 16 or 20 g. The loose weight can only be tested for presence.

For each proposed rule Atlas undoes its predicted reversals on the calibration bits. It trains the [same averaged perceptron](../discovery/model.go) on the first 192 rows and predicts the remaining 64. Each error costs one point, with an additional two points per condition. Ties favor the earliest expression in enumeration order. The winner is refit on all 256. Trial 2's winning rule made six validation errors and cost ten points. The linear candidate made 27 errors. These validation scores select a model. Independent probe and key results measure its performance.

The [benchmark](../structure/bench/score.go) uses 128 simulated instruments per family. Each has 256 separate probe readings and eight public inventories crossed with all four key locations. The model is frozen before the test. The [planner](../discovery/plan.go) considers 54 first placements and 53 second placements on each branch. It maximizes distinguishable transcripts and breaks ties using prediction margins. A surviving public claim breaks a tie between keys. If no key fits, Atlas abstains and the public claim stands.

| Instrument family | First seed | Exact rule / 128 | Linear | Search | Exact model supplied |
|---|---:|---:|---:|---:|---:|
| No reversal | 103,001 | 127 | 97.58% | 97.49% | 99.63% |
| Loose weight present | 96,001 | 128 | 37.26% | 97.58% | 99.58% |
| One mass threshold | 104,001 | 127 | 42.60% | 93.68% | 99.80% |
| Two conditions | 105,001 | 126 | 34.91% | 91.92% | 99.17% |
| Three conditions | 106,001 | 0 | 33.06% | 43.51% | 99.85% |

Exact recovery compares the chosen expression with the [simulator](../structure/sim/sim.go). An independent functional check compares reversal behavior over all 54 legal placements and 256 representative mass regions. It gave the same counts. Neither check requires exact recovery of numerical gains. Strict accuracy counts abstentions as misses and is in the [complete results](structure-results.json). The search never abstained in the first four families. On the three-condition family it abstained 105 times and strict accuracy was 42.90%.

### What did the rule and the weights each contribute?

In the two-condition group, the search recovered 62 of 64 AND rules and 64 of 64 exclusive OR rules. It predicted 31,217 of 32,768 probe bits and located **3,765 of 4,096 keys**. It gained 57.01 percentage points over fitting the linear model alone (paired 95% interval +54.64 to +59.37). Intervals are descriptive t intervals across 128 instrument means. Comparisons reuse cases.

| Intervention on the two-condition task | Key accuracy |
|---|---:|
| Send the complete model | **91.92%** |
| Keep the fitted weights, remove the reversal rule | 38.26% |
| Keep the rule, permute the ten mass coefficients | 30.30% |
| Always use the previous loose-weight rule | 33.42% |
| Shuffle calibration bits before the search | 25.54% |
| Measure unrelated parcels | 25.00% |

The decoy control crosses each key with all four decoy locations. The complete model still made 275 mistakes among 3,993 cases in which it predicted just one possible key. Uniqueness under a learned model is no guarantee of truth.

### When an incomplete message is ambiguous

A [separate study](../structure/twins/main.go) trained independent learners on 128 fresh sets of three instruments starting at seed 110,001. Each set contained a linear instrument, a two-condition version with identical gains and a two-condition version with reversed gains and offset. All saw matching calibration inputs. Each learned model passed through the Fari WAV codec. We compared the resulting payloads without modifying them.

- In 124 sets, the first two models had identical weights. On 12,913 matched probe pairs where the true bits differed, the complete models got **24,750 of 25,826** readings right (95.83%).
- In 126 sets, the two nonlinear models had identical rule programs. On 32,148 disagreeing pairs the complete models got **61,196 of 64,296** readings right (95.18%).

A predictor given only the identical part and the same probe gets the same input twice. A deterministic bit prediction is correct exactly once on these disagreements. This 50% bound applies to that conditional subset. It is not a general bound on weight-only systems. [Inspect the paired counts](structure-twins.json).

## Reproduce

The five [device trials](structure.go) used four fresh processes per trial and exchanged 60 signed Fari frames across 20 streams. The Mac held the learner, the simulated instrument and the public board. The Linux planner started after training. The instrument received its test load only after the planner accepted the model. The [audit](structure.py) verifies the recordings, independently scores the candidates in Python and repeats the decisions in a local blind replay. Speech was generated from the decisions afterwards. The Mac and Elora separately produced byte-identical benchmark, paired-instrument and fixture files.

From the repository root, with Go and Python installed, run the following commands.

```sh
go test -race -mod=readonly ./lab/structure/... ./lab/discovery/... ./lab/talk
./lab/talk/run.sh structure-fixture | diff - lab/talk/structure-observations.json
./lab/talk/run.sh structure-bench | diff - lab/talk/structure-results.json
./lab/talk/run.sh structure-twins | diff - lab/talk/structure-twins.json
./lab/talk/run.sh structure-check
./lab/talk/run.sh structure-serve
```

[Open the replay](http://127.0.0.1:8194/) · [Read the HTML](structure.html) · [Inspect the program](http://127.0.0.1:8194/#checkpoint)

To reproduce the standalone handoff, verify the recording, extract trial 2 and run the pupil on the public inventory.

```sh
./lab/talk/run.sh structure-audit
go run -mod=readonly ./lab/structure/export -trial 2 < lab/talk/structure-evidence/trace.json | cmp - lab/talk/structure-evidence/model.wav
printf '%s\n' '{"tare":[10,13,10,10],"weight":5,"claim":0}' |
  go run -mod=readonly ./lab/structure/pupil lab/talk/structure-evidence/model.wav
```

For a fresh recording, follow the [voice setup](README.md#run-locally). Install a matching build on a trusted second machine and choose a new output directory. Add `--host-key-alias` when needed.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk
./lab/talk/run.sh structure-demo --target user@host --remote-mind /absolute/path/to/mind --output /tmp/new-structure
./lab/talk/run.sh structure-audit /tmp/new-structure/trace.json
go run -mod=readonly ./lab/structure/export -trial 2 < /tmp/new-structure/trace.json > /tmp/new-structure/model.wav
```
