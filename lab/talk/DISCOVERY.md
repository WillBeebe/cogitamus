# Can Atlas learn the instrument?

[Watch trial 2](http://127.0.0.1:8193/#run-2) · [Edit the weights](http://127.0.0.1:8193/#workbench) · [Follow eight learners](http://127.0.0.1:8193/#lineage) · [Hear the decision](discovery-evidence/2.wav) · [Inspect the signed messages](discovery-evidence/trace.json)

In the [previous experiment](INVENTION.md), we gave Atlas the equation for a balance. Here the lab changes how the balance responds to each object and even which way it reads. A learner gets placements, known masses and one bit per placement. It sends **eleven learned coefficients** to a new planner. The planner gets just two more readings to find a key in four sealed parcels.

Across 128 simulated instruments, Atlas predicted **31,249 of 32,768** independent probe readings (95.36%) and found **3,998 of 4,096** keys (97.61%). It corrected 2,985 of 3,072 mistaken claims and preserved 1,013 of 1,024 correct ones. The old balance rule found 31.35% of keys. A planner given the exact sensor coefficients found 99.58%.

The result is empirical system identification within a supplied family of models. We gave Atlas a mass feature for each object and side, a linear threshold unit, an update rule, the legal actions and the four possible effects of adding a 6 g key. We withheld the response coefficients, offset, direction and key location. **A successful prediction does not uniquely identify the physical law.** A positive rescaling can give the same bits, and an instrument outside this model family can defeat the learner.

## One key, two very different experiments

In [trial 1](http://127.0.0.1:8193/#run-1-step-4) the empty parcels weigh 8, 13, 8 and 17 g. The loose weight is 6 g. The public report says D. After training on 32 standard placements, Atlas designs two tests and ends up agreeing with D. The key is in C.

[Trial 2](http://127.0.0.1:8193/#run-2-step-4) repeats that same physical setup with 256 calibration readings, including the original 32. Nothing about the hidden key was used to fit either model.

1. Atlas puts B and D on the left and A, C and the loose weight on the right. The model's four scores for a key in A through D are +563, −1,327, +1,391 and −697. The observed bit is 1. Only A and C predict it.
2. Atlas puts A and B on the left and C and D on the right. The loose weight stays off. The second bit is 1. Only C predicts both replies. Atlas revises the report from D to C.

The other branch is real. [Trial 3](http://127.0.0.1:8193/#run-3) gets a 0 first, so Atlas tests B against D and the loose weight. [Trial 4](http://127.0.0.1:8193/#run-4) has identical message contents but the sensor measures a decoy. [Trial 5](http://127.0.0.1:8193/#run-5) shows a genuine model error even though the instrument is connected. In the full study, **62 of the 4,027 decisions with just one predicted survivor were wrong**.

## What Atlas learns

The [simulator](../discovery/sim/sim.go) draws ten gain magnitudes from 6 through 14 and an offset from −24 through +24. Left and right have opposite signs. Half the instruments reverse them. A positive adjusted sum gives 1. Settings stay fixed through calibration and testing. A standard has four known masses from 8 through 24 g and a loose weight from 1 through 6 g. The calibration stream samples legal placements uniformly before any test load enters the instrument.

The [learner](../discovery/model.go) starts with ten independent side coefficients and a bias, all zero. Its input vector contains each mass in its selected slot, zeros elsewhere and a constant 10. Let `y` be +1 for a 1 and −1 for a 0. When `y × score ≤ 512`, the learner adds `y × input` to its own coefficients. It makes eight passes through the same samples and returns the integer average over every post-example state of the last four passes. The simulator never supplies a gradient, gain, target key or success signal.

The [planner](../discovery/plan.go) keeps the transferred weights frozen. For each of 54 placements it predicts four possible responses, one for each key location. Each response can lead to any of 53 different second placements. This gives 151,686 possible conditional experiments. It maximizes the number of distinguishable reply pairs, then favors larger margins. The [enumeration test](../discovery/model_test.go) checks the optimized search against exhaustive enumeration. Atlas produced 937 distinct plans and chose different second placements depending on the first reading on 944 of 1,024 inventories.

## Controls and failure cases

The [benchmark](discovery-results.json) uses seeds 96,001–96,128, eight public inventories per instrument and all four true key locations per inventory. The claim breaks ties if it survives. If no prediction fits, the planner abstains. The main table gives the accuracy of the final choice when the prior claim stands on abstention. The strict column counts any abstention as a miss.

| Procedure | Calibration readings | Key accuracy | Strict |
|---|---:|---:|---:|
| Zero weights | 0 | 25.00% | 9.20% |
| Previous balance equation | 0 | 31.35% | 31.35% |
| Learn only which side reads positive | 256 | 60.01% | 60.01% |
| Shuffle calibration bits | 256 | 25.78% | 21.68% |
| Learn the response but use two fixed placements | 256 | 47.49% | 46.56% |
| Learn and design | 32 | 59.59% | 58.64% |
| Learn and design | 128 | 92.90% | 92.87% |
| **Learn and design** | **256** | **97.61%** | **97.61%** |
| Exact coefficients supplied | 0 | 99.58% | 99.58% |
| Nonlinear instrument during calibration and testing | 256 | 37.26% | 37.01% |
| Correct calibration, then weigh a decoy | 256 | 25.00% | 25.00% |

Two readings on the unknown load are additional to calibration. Probe measurements are scorer-only. We kept independent random draws even when a placement repeated. A [post hoc check](../discovery/bench/novelty.go) excluded probes and selected tests that repeated the same active masses on the same sides. That left 31,062 / 32,576 correct probe bits and **3,983 / 4,079 keys (97.65%)** with both checks new.

The learned planner gained 50.12 percentage points over the same decoder with fixed tests (paired 95% interval +48.13 to +52.11). Its readings contained 1.951 of two possible bits about the key, conditional on the instrument and inventory. The disconnected control crossed each true location with all four decoy locations for 16,384 cases and zero bits of information. The nonlinear control flipped the sensor output whenever the loose weight was on either side. The decline shows the cost of the supplied linear assumption.

[Next experiment](STRUCTURE.md) repeats that exact challenge and lets Atlas search for a rule that explains the reversal. The winning rule and its weights travel together to another machine.

## What passes between models?

The [checkpoint](discovery-evidence/weights.wav) is the Fari score for trial 2. Message type 514 precedes eleven signed weights represented by adding 30,001 to each value. The weight payload is 22 bytes before the type and audio encoding. The WAV contains machine-readable data. Its signed provenance lives in the [trace](discovery-evidence/trace.json).

| Coefficient | A | B | C | D | Loose weight |
|---|---:|---:|---:|---:|---:|
| Left | −144 | −195 | −223 | −90 | −109 |
| Right | 120 | 122 | 258 | 98 | 119 |

The bias is 17. The eleven numbers encode how to predict this sensor in a shared feature order. The existing [speech models](../human/README.md), [routing listener](../lessons/model.py) and [memory reader](pointer.go) have different features and outputs. Their parameters were left intact. This study uses compatible instrument checkpoints trained from separate calibration streams. Fari carries numeric observations and parameters. There is no English text in the prediction loop and no general language model here.

**Editing can erase knowledge.** With 32 fresh calibration readings the cold model scored 59.59%. Starting with another model's 256-reading checkpoint and updating it reached 90.94%. Keeping the original checkpoint frozen did better still at 97.80%. Permuting its ten gains before updating gave 46.78%. Starting with a model trained on a reversed sensor gave 14.62%.

**Combining models requires alignment.** Averaging two independent 256-reading checkpoints from the same instrument gave 98.27%. That improved on the first model by 0.66 points (95% interval +0.24 to +1.08). The difference from the second was inconclusive (−0.02 to +0.94). Pooling both sets of examples gave 98.58%. Averaging the first checkpoint with a reversed one fell to 25.56%.

### Can knowledge accumulate?

The [eight-stage study](discovery-lineage.json) used 128 new instruments starting at seed 97,001. Each stage received 32 fresh standards. Only a Fari WAV with the preceding weights passed forward. The [simulation](../discovery/lineage/main.go) round-tripped every checkpoint through the codec in memory. Each stage faced the same 2,048 held-out decisions. Test scores never entered an update. Here and in the revision study, all abstentions count as misses.

| Learner | Keys correct | Accuracy |
|---|---:|---:|
| First 32 readings | 1,183 | 57.76% |
| Eighth, using only the latest 32 | 1,228 | 59.96% |
| Eighth, inheriting the earlier weights | 1,831 | 89.40% |
| One learner with all 256 readings together | 1,993 | 97.31% |

Inheritance gained 29.44 points over resetting at stage eight (95% interval +26.29 to +32.59). It improved on stage one on 123 instruments, tied on four and lost on one. Training once with access to the whole history still led by 7.91 points.

### Should Atlas edit its weights?

After seeing the cost of updating good weights, we ran a separate [revision test](../discovery/lineage/revision.go) with 128 fresh instruments starting at seed 98,001. Atlas received a prior checkpoint and 32 new readings. It used [four-fold cross-validation](../discovery/revise.go) to choose between keeping the model, continuing from it or starting over. Each candidate predicted eight withheld bits at a time. Ties favored keeping, then continuing. Atlas refit the chosen policy on all 32 before seeing the public kit. The relationship between instruments was hidden.

| Source of prior weights | Keep / update / reset decisions | Always keep | Always update | Always reset | Atlas chooses |
|---|---:|---:|---:|---:|---:|
| Same instrument | 107 / 21 / 0 | 97.71% | 91.65% | 57.86% | 96.58% |
| Other instrument, same polarity | 11 / 108 / 9 | 52.39% | 85.99% | 57.86% | 81.15% |
| Other instrument, opposite polarity | 1 / 3 / 124 | 8.59% | 12.16% | 57.86% | 56.69% |

The decision rule usually picked the most useful strategy for each condition. A person told which condition applied could still do better. All intervals here are descriptive, paired t intervals across 128 instrument means. Conditions reuse cases and the comparisons have no multiple-testing correction.

## Two machines and a reproducible record

Five selected illustrations use the first and fifth inventories of seed 96,009. A Linux x86-64 machine, Elora, ran the simulated instrument. An Apple silicon Mac ran the learner, a fresh planner and a public board in separate processes. The scale received the hidden load only after calibration closed and the planner had accepted the model. The board acknowledged the pick without grading it. Identities were fresh for each trial. The [protocol](discovery.go) produced **60 signed Fari frames on 20 streams**. The [audit](discovery.py) independently refits the weights in Python, reconstructs each plan, checks the messages and reruns the decisions without the score files. Local narration follows the decisions.

The two machines reproduced the benchmark, fixtures and the accumulation and revision tables byte for byte. The signed trials illustrate the protocol. The larger sets of simulated decisions are separate. There was no physical scale.

From the repository root with Go and Python, run the following commands.

```sh
go test -race -mod=readonly ./lab/discovery/... ./lab/talk
./lab/talk/run.sh discovery-fixture | diff - lab/talk/discovery-observations.json
./lab/talk/run.sh discovery-bench | diff - lab/talk/discovery-results.json
./lab/talk/run.sh discovery-lineage | diff - lab/talk/discovery-lineage.json
./lab/talk/run.sh discovery-check
./lab/talk/run.sh discovery-serve
```

[Open the replay](http://127.0.0.1:8193/) · [View HTML source](discovery.html) · [Inspect the training code](../discovery/model.go)

To run the model separately, give it only the public kit on standard input. Parcels A through D have indices 0 through 3. A placement uses +1 on the left, −1 on the right and 0 off the instrument.

```sh
printf '%s\n' '{"tare":[8,13,8,17],"weight":6,"claim":3}' |
  go run -mod=readonly ./lab/discovery/weights -load lab/talk/discovery-evidence/weights.wav
```

For a new recording, follow the [voice setup](README.md#run-locally), build the matching binary for a trusted second machine and choose a fresh output folder. Use `--host-key-alias` if necessary.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -mod=readonly -trimpath -o mind ./lab/talk
./lab/talk/run.sh discovery-demo --target user@host --remote-mind /absolute/path/to/mind --output /tmp/new-discovery
./lab/talk/run.sh discovery-audit /tmp/new-discovery/trace.json
go run -mod=readonly ./lab/discovery/weights -export 2 < /tmp/new-discovery/trace.json > /tmp/new-discovery/weights.wav
```
