# Can one mind teach another when to doubt a model?

[Replay the handoff](http://127.0.0.1:8196/#run-2) · [Change the review policy](http://127.0.0.1:8196/#workbench) · [Compare equal budgets](http://127.0.0.1:8196/#budget-study) · [Listen to Elora](uncertainty-evidence/2.wav) · [Signed trace](uncertainty-evidence/trace.json)

In the last [recursive discovery trial](RECURSIVE.md), Atlas flagged a model after it missed 29 of 64 checks. The warning stayed on the Mac. A fresh planner on Elora received the model, tested it twice and chose C. The key was in A.

We repeated that failure, then changed **one token** in the teaching payload. Elora saw the warning, asked for its own examples, revised the rule and all eleven weights, and chose A correctly. A second key location defeated the very same revision.

Across 768 simulated instruments the reporting policy found **22,587 of 24,576 keys (91.91%)**, up from 21,234 (86.40%) when the count was hidden. The [replication](uncertainty-holdout.json) reached 91.78% versus 85.58%. The clearest benefit was deciding where to spend independent checks. Starting the new fit from the inherited weights showed no consistent advantage over starting from zero.

## The handoff

The [teacher](../uncertainty/lesson.go) runs the existing adaptive search on the same 256 known loads. It reports the monitoring misses for the last **accepted** rule. That count comes from 64 calibration readings after fitting on 192, before the final weight refit on all 256. It measures past mistakes during model selection. It is neither a probability that the final model is wrong nor a guarantee about any particular key.

| Part of the signed Fari response | Trial 01 | Trial 02 |
|---|---|---|
| Lesson opcode and version | 526 1 | 526 1 |
| Report | 1 (withheld) | 31 (29 misses) |
| Rest of the payload | Original 21 tokens | Identical 21 tokens |
| Receiver requests independent standards | No | Yes, 128 |
| Receiver's final pick | C, incorrect | A, correct |

The [24-token lesson](uncertainty-evidence/model.wav) reserves 1 for missing and 2 through 66 for zero through 64 misses. The original [version 2 model](RECURSIVE.md) follows unchanged. Signatures and stream bindings live in the trace. The messages contain no English, teacher examples, sensor identity, validation instructions or hidden load. All five recorded handoffs use the same receiver executable on Linux. The teacher, simulated instrument and public board run in separate processes on the Mac.

### What the receiver did

1. The receiver decodes the lesson. More than ten misses trigger a request for **128 fresh standards** directly from the instrument over a separate signed Fari link. The missing-count control retains the inherited model. The receiver knows neither the teacher's examples nor its search history.
2. The [pupil](../uncertainty/review.go) trains on the first 96 standards. It screens a supplied grammar of mass and presence tests joined with AND and exclusive OR. It can combine five distinct objects. The teacher can combine four. The pupil tries its inherited rule plus the top 40 expressions in each size band (up to two, three, four and five). The [screen](../recursive/learn/search.go) uses the projection of corrected labels onto linear features. Every fit starts from the original eleven weights. Each training mistake costs two points and each condition costs one. Lowest cost wins, with the inherited program first on ties.
3. It compares the proposed and received models on **32 reserved standards**. It adopts only if the proposal makes at least four fewer errors. The last 32 never enter fitting. Once the review ends, the model is frozen. Only then does Elora receive the public inventory and the scale receive the unknown load.
4. The planner chooses two measurements. Only the first reading determines which follow-up to perform. Every policy gets this same two-measurement budget. A review is additional calibration work paid once per instrument, before any of its inventories.

In [trial 02](http://127.0.0.1:8196/#run-2-step-2) validation misses fell from 16 to 5. The teacher's reversal rule required A at 16 g or more and a loose weight on the balance. The pupil found a different rule. Reverse when an odd number of these conditions hold on the pads — A, B or C at 16 g or more, D at 20 g or more, and presence of the loose weight. The pupil changed all eleven coefficients.

Both live plans observed 0 and 0 on **different placements**. The revision left A and B after the first test, then A alone. In the [interactive workbench](http://127.0.0.1:8196/#workbench), trying the four possible key locations on the same inventory changes accuracy from 0/4 to 3/4. The live trials used the following selected examples from the first inventory of each seed.

| Trial | Instrument and location | What it tests |
|---|---|---|
| [01](http://127.0.0.1:8196/#run-1) | 113002, A | Hidden count reproduces the prior failure |
| [02](http://127.0.0.1:8196/#run-2) | 113002, A | Reporting 29 misses enables a successful revision |
| [03](http://127.0.0.1:8196/#run-3) | 103001, A | One miss, no review, correct answer |
| [04](http://127.0.0.1:8196/#run-4) | 113006, A | Six misses fall to three. A gain of three fails the four-error requirement |
| [05](http://127.0.0.1:8196/#run-5-step-5) | 113002, B | Same message, standards, revision and plan as 02. The pupil chooses C incorrectly |

## What did the count buy?

[Results](uncertainty-results.json) · [Second population](uncertainty-holdout.json) · [Evaluation code](../uncertainty/bench/study.go)

Each simulation uses the previous study's six families with 128 instruments each. Every instrument gets eight inventories with all four locations and 256 independent bit probes. Teacher, probe and pupil calibration streams use the base seed, seed + 200,000 and seed + 400,000 respectively. The replication shifts base seeds by 1,000,000. Each teaching message round-trips through the numerical Fari codec. The two computers independently reproduced both reports byte for byte. The five live trials are separate from these pooled results.

| Receiver policy | Original | Replication |
|---|---:|---:|
| Count hidden, no reviews | 86.40% | 85.58% |
| Same reviews assigned at random, mean of 2,000 shuffles | 87.36% | 86.76% |
| Report count, review above ten, require four fewer misses | **91.91%** | **91.78%** |
| Review every instrument with the same validation rule | 92.47% | 92.45% |
| Report count, fit from zero with the same validation rule | 92.00% | 91.75% |
| Report count, accept every proposed revision | 92.74% | 92.76% |
| Measure unrelated parcels | 25.00% | 25.00% |

The public claim stands on deferral. Strict scoring counts every deferral as a miss and gives 91.89% and 91.76% for the reporting policy. Relative to no review, the paired improvements were 5.51 and 6.21 percentage points (descriptive 95% intervals 4.40–6.61 and 5.00–7.41). Each pair keeps all 32 trials for a given instrument together.

- **Review allocation.** The pupil reviewed 122 of 768 instruments in the original set and 133 in the replication. Among those reviewed, key accuracy rose from 51.08% to 85.73% and from 50.70% to 86.54%. Random reassignment keeps the number of extra readings fixed at 15,616 or 17,024. The simulations precompute always-review outcomes to score counterfactuals. The live planner requests only the readings it uses.
- **How much information to send.** With [only 64 reviews](http://127.0.0.1:8196/#priority), prioritizing the highest counts reached 89.91% and 89.53% overall. Sampling among binary warnings reached 89.29% and 88.57%. Sampling among all instruments reached 86.91% and 86.15%. These are exact expectations over uniform tie breaking and selection, evaluated on each fixed population.
- **What improved.** Of 101 accepted revisions in the first set, all improved both key and probe scores for that instrument. On the second set all 110 improved probe scores, but only 109 improved key scores. Every accepted revision changed both the program and the weight vector. Better aggregate scores can still include individual mistakes.
- **What did not help consistently.** Starting from zero also removes the inherited program's guaranteed place on the shortlist. With the same veto, the inherited start's difference was −0.09 points (−0.38 to +0.20) and +0.03 points (−0.27 to +0.34). Both can fall back to the original model. The four-error veto blocked some useful changes. Accepting every proposal on a warning scored higher here. Extending automatic replacement to unwarned instruments hurt key accuracy on 302 of 646 in the original set.

## When the teacher is confidently wrong

[Equal-capacity stress test](http://127.0.0.1:8196/#noise) · [Data](uncertainty-stress.json) · [Generator](../uncertainty/bench/stress.go)

Five-condition instruments account for 121 of 122 original warnings and 128 of 133 in the replication. To separate model capacity from evidence quality, a further test fixes **both minds at four conditions** and reuses the same 128 new four-condition instruments for every row. Only the teacher's 256 calibration bits, including its monitor, are corrupted. The pupil can request clean readings. The 10%, 20% and 30% rates use nested random flips. Each row includes 4,096 key decisions.

| Teacher readings | Reviews | Hidden count | Shared count | Review all |
|---|---:|---:|---:|---:|
| Clean | 1 | 92.48% | 92.48% | 94.21% |
| 10% random flips | 85 | 87.04% | 89.94% | 89.92% |
| 20% random flips | 127 | 68.53% | 86.69% | 86.69% |
| 30% random flips | 128 | 32.69% | 88.06% | 88.06% |
| Every bit inverted | 1 | 0.90% | **1.49%** | 67.07% |

With every bit reversed, the teacher can predict its own wrong readings consistently. It raises just one warning. Independent review helps if it happens, but reliance on the report prevents almost all reviews. The experiment leaves open how a pupil should audit apparently reliable teachers under a limited budget.

[Independent skepticism](SKEPTICISM.md) takes up this failure. Elora learns from a limited number of independent readings over repeated encounters with eight teachers.

## Reproduce

From the repository root with Go and Python installed, run the commands below. The [audit](uncertainty.py) checks 66 signed frames across 20 streams, reproduces the teacher's count and weights, independently refits the proposals, checks validation, and reconstructs the measurements, decisions and narration. A blind run repeats the search without saved results.

```sh
go test -race -mod=readonly ./lab/uncertainty/... ./lab/recursive/... ./lab/talk
./lab/talk/run.sh uncertainty-fixture | diff - lab/talk/uncertainty-observations.json
./lab/talk/run.sh uncertainty-bench | diff - lab/talk/uncertainty-results.json
./lab/talk/run.sh uncertainty-holdout | diff - lab/talk/uncertainty-holdout.json
./lab/talk/run.sh uncertainty-stress | diff - lab/talk/uncertainty-stress.json
./lab/talk/run.sh uncertainty-check
./lab/talk/run.sh uncertainty-serve
```

[Open the replay](http://127.0.0.1:8196/) · [Read the HTML](uncertainty.html) · [Inspect the lesson](http://127.0.0.1:8196/#checkpoint)

The [standalone pupil](../uncertainty/pupil/main.go) reproduces the update from the two numerical messages. It needs no simulator, private sensor settings, teacher examples, inventory or key. The WAV payloads carry no signatures. Verify the trace before extracting them.

```sh
proof=lab/talk/uncertainty-evidence
./lab/talk/run.sh uncertainty-audit
go run -mod=readonly ./lab/uncertainty/export -trial 2 < "$proof/trace.json" | cmp - "$proof/model.wav"
work=$(mktemp -d)
go run -mod=readonly ./lab/uncertainty/export -trial 2 -standards < "$proof/trace.json" > "$work/standards.wav"
go run -mod=readonly ./lab/uncertainty/pupil "$proof/model.wav" "$work/standards.wav"
```

For fresh two-device trials, follow the [voice setup](README.md#run-locally), install the matching build on a trusted second computer and choose a new output directory. Add `--host-key-alias` if needed.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk
./lab/talk/run.sh uncertainty-demo --target user@host --remote-mind /absolute/path/to/mind --output /tmp/new-uncertainty
./lab/talk/run.sh uncertainty-audit /tmp/new-uncertainty/trace.json
```
