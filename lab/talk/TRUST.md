# Who should Elora trust?

[Open the local replay](http://127.0.0.1:8183/#case-27) · [Signed device trace](trust-evidence/trace.json) · [Simulation results](trust-results.json) · [Run it yourself](#reproduce)

“Who is Zoe’s colleague?” Alder said Ian. Elm also said Ian, quoting Alder. Elora counted a single observation and asked Cedar, its most reliable remaining source on colleagues. Cedar said Tara. Elora changed its answer to Tara, and the simulator confirmed it.

This is [case 27](trust-evidence/27.wav) from a physical run. Each witness had its own identity, but a different speaker can repeat the same information. The distinction matters even when every message has a valid signature.

## Five witnesses on the Mac, one learner on Elora

Five Go processes on an Apple silicon Mac spoke to a single Go process on x86-64 Linux over five separate signed Fari streams. Each case asked for one name out of three. The people, observations and relationships were synthetic. The devices exchanged structured messages. We added synthetic speech to selected exchanges after scoring.

Elora learned from two reports and a verified outcome in each of 80 calibration cases. It then answered 80 new cases without receiving their labels. It found 49 disagreements and 11 pairs with a common origin, and asked for one more report in each of those 60 cases. Its initial **52/80** became **67/80**. It corrected 19 errors and lost four correct answers.

| Listen | What happened |
|---|---|
| [1 · Independent agreement](trust-evidence/1.wav) | Alder and Elm independently named Ava. Elora stopped there. |
| [6 · Disagreement](trust-evidence/6.wav) | Cedar said Ivy and Alder said Mae. Pine had the highest rating but would repeat Cedar. Elora asked Elm and correctly switched to Mae. |
| [22 · A harmful check](trust-evidence/22.wav) | Elora changed a correct answer, Tara, to Ruth when Cedar agreed with Alder. |
| [27 · A shared source](trust-evidence/27.wav) | Two signatures, one original observation. Cedar changed the decision. |
| [31 · A confident error](trust-evidence/31.wav) | Two independent sources both said Mae. Elora gave Mae 97.2% probability. The correct name was Ivy. |

The [peer](trust.go) signs each question and reply with a case number, relationship, speaker and declared origin, using a [fixed vocabulary](trust-vocabulary.json). Each reply binds to a specific question. The [audit](trust_audit.go) reopens all 760 frames, verifies the pinned parties and stream histories, and recomputes the learned rates, choices and probabilities. The separate fixture check regenerates the simulator inputs and compares every decision against a fresh six-process run. The simulator supplies the directory of origins and the calibration outcomes. Signatures establish who spoke. They cannot establish that the attribution or answer was honest.

## What the learner actually learns

The [native model](../trust/trust.go) stores correct and total counts for each original source on each of four topics. Only a verified outcome updates those counts. A shared origin gets one update even when two witnesses quote it. The estimated probability of a correct reply is (correct + 2) / (total + 3), starting at two thirds. A name has a uniform prior. Each independent observation contributes its source’s estimated reliability to the likelihood of the stated name and half the remaining probability to each alternative. Elora normalizes these likelihoods and chooses the most probable name.

The rules for spotting different names, tracing disclosed origins and asking for one additional report are programmed. The source rankings and resulting weights come from experience. The learner sees the first two reports, then selects the highest-rated unrepresented direct source on that topic when those reports conflict or share an origin. It never sees the other potential replies. No language model or free-form speech recognition participates in this experiment.

## Can it choose a better witness?

The [paired simulation](../trust/bench/main.go) used 128 seeds, 20,001–20,128. Each included 512 calibration and 512 held-out cases. The [generator](../trust/trial/trial.go) shuffled accuracy levels of 94%, 80%, 66%, 48% and 37% among five witnesses separately for each topic and seed. Wrong names were uniformly distributed among the two alternatives. In expectation, a quarter of initial pairs shared an origin, half the cases had an additional speaker quoting an initial witness, and a quarter had no copies.

All strategies faced the same 65,536 held-out cases, including the same potential replies. The two first speakers were fixed within each case. The learned strategy and the three other rows with 42,382 checks used exactly the same opportunities. Strategies that ignore origins can count copied reports twice.

| Strategy | Extra questions | Accuracy |
|---|---:|---:|
| Take the first report | 0 | 65.26% |
| Learn by topic, stop at two | 0 | 75.56% |
| Majority vote, check on disagreement | 26,134 | 71.83% |
| Learn by speaker, ignore origins | 26,134 | 80.26% |
| Equal trust, first eligible independent source | 42,382 | 73.84% |
| One rating per source across all topics | 42,382 | 80.63% |
| Learn by topic, ask the first eligible independent source | 42,382 | 83.34% |
| **Learn by topic, ask the highest-rated independent source** | **42,382** | **89.36%** |
| Always check, even after independent agreement | 65,536 | 91.57% |

Choosing whom to ask added **6.02 percentage points** over the same learned weighting with the first eligible independent source, paired 95% interval +5.62 to +6.43 points. The unranked choice uses the lowest eligible ID. Source expertise is randomly permuted. All 42,382 checks reached fresh origins in the disclosed condition. Of 58,566 correct decisions, 10,719 were corrections, including 4,913 after repeated claims. Another 1,670 checks displaced a correct answer. Always checking gained 2.21 points at the cost of 23,154 extra questions.

We also ran the same held-out cases after shorter calibration. After 0, 32, 128 and 512 verified examples the model ranked the true specialist first on 20.0%, 52.6%, 81.3% and 97.6% of seed-topic pairs, giving fractional credit for ties. Accuracy rose from 73.84% to 89.36%. With all sources equally reliable, learned weighting scored 75.25% and equal weighting scored 75.42%. The paired interval included zero. Intervals in the results file use pointwise Student’s t estimates across paired seed means.

## What breaks trust?

Hiding copies in the test set reduced accuracy to **80.68%**. The share of all cases that ended wrong with at least 90% confidence rose from 2.19% to 6.85%. Reversing each topic’s reliability ranking after calibration dropped accuracy to **53.31%** while equal trust reached 74.07%.

### Can disagreement warn us without new labels?

We ran a [separate simulation](../trust/bench/watch.go) with fresh seeds 30,001–30,128. After calibration, a stable period of 128–256 cases preceded a hidden change or a matched control. The next 512 cases counted toward accuracy. The [monitor](../trust/watch.go) had no access to the boundary or to new answer keys. It used only the first two reports from each case, skipping declared copies.

For independent sources with reliabilities p and q, the predicted chance of agreement is pq + (1−p)(1−q)/2. The monitor accumulates the log likelihood ratio of a 50% agreement model to the old model for each observed agreement or disagreement, floored at zero. At six natural-log units it uses equal trust starting on the next case. It spends the same number of checks.

| Fresh test | Keep old ratings | Suspend on alarm | Equal trust throughout |
|---|---:|---:|---:|
| Stable | 89.30% | 88.84% | 74.36% |
| Reversed expertise | 53.56% | 70.55% | 73.96% |
| Hidden copies | 80.69% | 77.92% | 72.35% |

On reversal, 127 streams raised an alarm after the switch with a conditional median delay of 79 cases. One alarm came early. The average gain over keeping the old ratings was 16.99 points, paired 95% interval +16.54 to +17.44. Eight stable runs raised false alarms. Hidden copies also changed the pattern of agreement and made suspension harmful. The monitor can flag an unreliable prediction. Determining the cause and learning fresh rankings without trustworthy outcomes remain open questions.

## Reproduce

From the repository root, these checks require Go and Python. The replay is local. Start it in a separate terminal.

```sh
./lab/talk/run.sh trust-serve
```

```sh
go test -race -mod=readonly ./lab/trust/... ./lab/talk
./lab/talk/run.sh trust-text
./lab/talk/run.sh trust-audit
./lab/talk/run.sh trust-check
./lab/talk/run.sh trust-bench | diff - lab/talk/trust-results.json
```

To make a separate physical recording, use two machines with different architectures, a trusted SSH connection and the [local voice setup](README.md#run-locally) on the Mac. Build the learner from this checkout for the target platform. For Linux x86-64, run `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk`. Install that executable at a fresh private path on the target. The simulator and five witnesses stay on the Mac. Use an absolute, unused output path and add `--host-key-alias` if needed.

```sh
./lab/talk/run.sh trust-demo --target user@host \
  --remote-mind /absolute/path/to/mind --output /tmp/new-trust-proof
./lab/talk/run.sh trust-audit /tmp/new-trust-proof/trace.json
```
