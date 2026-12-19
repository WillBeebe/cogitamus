# Can Atlas tell when its model falls short?

[Next experiment](UNCERTAINTY.md) · What if the teacher sends its warning and the pupil decides whether to revise the model?

[Watch the two revisions](http://127.0.0.1:8195/#run-3) · [Stop early](http://127.0.0.1:8195/#workbench) · [Compare budgets](http://127.0.0.1:8195/#budget-study) · [Hear the handoff](recursive-evidence/3.wav) · [Inspect the trace](recursive-evidence/trace.json)

In the [previous study](STRUCTURE.md), a balance that reversed its readings under three interacting conditions defeated a learner that could express only two. On those same 4,096 cases, the previous model found 1,782 keys. A new learner with its search frozen at two conditions found 2,042. **Letting the new learner expand when it made too many errors raised that to 3,863 (94.31%).**

The learner gets 256 known loads. It sees no instrument type, true coefficients, test inventory or key location. A second Atlas must run the resulting model and design two measurements. The instruments are software simulations. Five recorded handoffs used two physical computers. The larger comparisons run separately and include every sampled case.

## Watch Atlas change its mind

In [trial 03](http://127.0.0.1:8195/#run-3), a learner on an Apple silicon Mac kept missing readings. Its first proposal reversed the answer when B weighed at least 12 g on a pad and D was present. Its second proposal combined three mass checks. That helped, but it still missed 18 of 64 checks. The next proposal joined two subexpressions. In the table each letter means that parcel is on a pad at 12 g or more.

| Search | New expressions screened | Proposed reversal | Misses out of 64 | Decision |
|---|---:|---|---:|---|
| Up to two conditions | 242 | B AND presence of D | 26 | Open the next size |
| Three | 2,816 | B XOR (C XOR D) | 18 | Adopt and continue |
| Four | 26,624 | (A AND C) XOR (B XOR D) | 1 | Adopt and stop |

The Mac refit the final weights and sent **29 Fari tokens** to a fresh Linux process on Elora. The public claim was C. Elora weighed B and D against A, C and a loose weight. A reading of 1 left A and C. It then weighed A against C and the loose weight. A second 1 singled out **A**, the true location. The [workbench](http://127.0.0.1:8195/#workbench) replays all four possible locations on this same inventory. Stopping at either earlier proposal finds one key in four. The final model finds all four. Only the A case ran live in this trial.

[Trials 01 and 02](http://127.0.0.1:8195/#run-2) paired identical calibration data, masses, key and public claim. The frozen teacher stayed at 19 errors and the receiver chose D. Expanding to three conditions brought that to six and the receiver chose C correctly. [Trial 04](http://127.0.0.1:8195/#run-4) stopped after one miss with no reversal rule. [Trial 05](http://127.0.0.1:8195/#run-5-step-5) rejected both replacements. The best model missed 29 of 64 readings. **The warning stayed with the teacher.** Elora received the best available model, found one apparently consistent answer and chose C. The key was in A.

These are selected illustrations from the first inventory of seeds 106008, 112001, 103001 and 113002. The [fixture](recursive-observations.json) holds the private scale settings and test loads. Only the scale gets those settings. It receives the test masses after the learner finishes and the planner accepts the program.

## How the search works

1. The [grammar](../recursive/learn/search.go) starts with 17 conditions. Test whether each of five objects is on the balance, or whether any of the four parcels on a pad meets 12, 16 or 20 g. Join smaller expressions recursively with AND or exclusive OR. Each object appears at most once. The search orders siblings and flattens repeated operators to avoid redundant permutations.
2. Start with zero, one or two conditions. To screen a candidate, undo its proposed reversals on the first 144 readings and measure how much of that signed label vector projects onto the eleven linear features. The search caches subtree truth values, orthonormalizes the feature columns once, and uses a quantized basis for ranking. It fits the 40 highest-ranked candidates at each opened size with the [averaged perceptron](../discovery/model.go). Minimize mistakes on those 144 rows plus three times mistakes on the next 48, plus two per condition. Earlier candidates win ties.
3. Refit the stage winner on those 192 readings, then count errors on 64 reserved readings. The [controller](../recursive/learn/learn.go) tries the next size if the retained model misses **more than 10**. Replace it only if the proposal saves **at least four** mistakes. A rejection can still lead to a deeper search. At four conditions the search ends. Flag the result if the retained model is still over tolerance.
4. Refit the retained expression's eleven weights on all 256 readings. The 64 monitoring rows have influenced model selection. Independent bit probes and key trials measure generalization. A [boundary test](../recursive/learn/learn_test.go) fixes the development data, changes one monitor bit and verifies that 10 errors stop the search while 11 open another layer.

The lab supplies the operators, thresholds, stopping policy and capacity limit. Atlas chooses a program and learns coefficients. It can replace the whole expression at a larger size, so it need not preserve a mistaken subexpression. It does not rewrite its training algorithm or invent a new instruction.

## Did the learner spend its effort well?

[Full results](recursive-results.json) · [Benchmark code](../recursive/bench/study.go) · [Private instrument](../recursive/sim/sim.go)

Each row covers 128 instruments with eight inventories and four locations per inventory. The planner always gets two measurements. An abstention leaves the public claim in place. Strict accuracy treats every abstention as a miss. Independent probes use a separate stream of 256 known loads per instrument. The first three rows repeat the earlier instruments and inventories.

| Instrument | Previous study's search | New search frozen | Adaptive | All sizes | Opened 3 / 4 | Recovered switch |
|---|---:|---:|---:|---:|---:|---:|
| Linear | 97.49% | 97.56% | 97.56% | 97.56% | 0 / 0 | 123 |
| Two conditions | 91.92% | 92.41% | 92.41% | 92.41% | 0 / 0 | 128 |
| Three, parity | 43.51% | 49.85% | 94.31% | 94.63% | 127 / 1 | 126 |
| Three, mixed operators | 56.25% | 63.77% | 90.09% | 91.58% | 118 / 2 | 115 |
| Four | 37.45% | 43.12% | 92.46% | 93.90% | 126 / 123 | 123 |
| Five, beyond the limit | 28.88% | 30.40% | 51.59% | 51.59% | 128 / 128 | 0 |

A recovered switch agrees with the simulator on all 54 placements and 256 mass regions. The coefficients may differ. Adaptive search opened a larger model on 371 of 384 three- and four-condition instruments. For three-way parity, the gain over the matched frozen learner was 44.46 percentage points (descriptive paired 95% interval 42.27 to 46.64 across instruments). Measuring unrelated parcels gave 25% key accuracy in every family.

Across 24,576 keys, adaptive search scored **86.40%** (86.33% strict). Searching all sizes with the same acceptance rule scored **86.94%**. Adaptive search screened 8,353,536 expressions, 63.35% fewer than 22,795,776. This measures candidate counts. It does not estimate elapsed time or energy savings.

We shuffled the search limits across all 768 instruments 2,000 times, preserving the exact numbers of searches at each size. Accuracy averaged **75.45%** with a central permutation range of 74.61% to 76.30%. This range describes the shuffles. The first draw appears as the matched policy. The [paired comparison](../recursive/bench/score.go) evaluates all sizes once and scores each policy on its corresponding prefix. The actual device learner stops on demand.

## Fresh instruments and the warning

The [replication](recursive-holdout.json) adds 1,000,000 to each starting seed and runs the [two fitting paths separately](../recursive/bench/holdout.go) with the same settings. Across another 24,576 keys the adaptive learner found **21,032 (85.58%)** and the frozen learner found **15,199 (61.84%)**. On three-way parity alone they reached 93.24% and 47.53%.

The teacher flagged 133 of the 768 fresh instruments before any key tests. Accuracy was 50.70% on flagged cases and 92.88% on the others. All 128 five-condition instruments were flagged, accounting for almost the entire warning group. In the original benchmark, seven five-condition instruments passed the monitor despite being outside the grammar. A warning is an imperfect diagnostic. This experiment leaves open whether sending it to the receiver would improve its decisions.

## What crossed the link

The [interpreter](../recursive/model.go) reads a bounded postfix expression. Trial 03's [model WAV](recursive-evidence/model.wav) carries the following numerical payload. Signatures and stream bindings live in the [trace](recursive-evidence/trace.json).

```text
524 2
2 1 13  2 3 13  3  2 2 13  2 4 13  4  4
5
29802 30208 29881 30100 29902 30201 29775 30175 29813 30155 29963
```

The header names the model and version. Each test is a 2 followed by a one-based slot and a minimum plus one. The operators 3 and 4 combine the top two values by AND and XOR. The 5 ends the program. Each coefficient has 30,001 added to it. The learner sends no training rows, keys, stage diagnostics or English instructions in the model. Speech is generated after the trials.

The [five signed runs](recursive.go) used four fresh processes each, 20 streams, 60 signed frames and ten tests. The [audit](recursive.py) verifies the signatures and independently recomputes monitor errors for each recorded proposal, acceptance decisions, refits, model payloads, plans and outcomes. A blind rerun regenerates the proposals without saved results. Mac and Linux generated identical fixtures, benchmark and replication files.

## Reproduce

Run these commands from the repository root with Go and Python installed.

```sh
go test -race -mod=readonly ./lab/recursive/... ./lab/talk
./lab/talk/run.sh recursive-fixture | diff - lab/talk/recursive-observations.json
./lab/talk/run.sh recursive-bench | diff - lab/talk/recursive-results.json
./lab/talk/run.sh recursive-holdout | diff - lab/talk/recursive-holdout.json
./lab/talk/run.sh recursive-check
./lab/talk/run.sh recursive-serve
```

[Open the replay](http://127.0.0.1:8195/) · [Read the HTML](recursive.html) · [Inspect the error monitor](http://127.0.0.1:8195/#selection)

The [standalone pupil](../recursive/pupil/main.go) reconstructs both branches from the model WAV and this public inventory. Its build has no dependency on the learner, simulator or evidence files.

```sh
./lab/talk/run.sh recursive-audit
go run -mod=readonly ./lab/recursive/export -trial 3 < lab/talk/recursive-evidence/trace.json | cmp - lab/talk/recursive-evidence/model.wav
printf '%s\n' '{"tare":[14,9,16,17],"weight":3,"claim":2}' |
  go run -mod=readonly ./lab/recursive/pupil lab/talk/recursive-evidence/model.wav
```

To record new trials, follow the [voice setup](README.md#run-locally), install the matching build on a trusted second computer and choose a new output folder. Add `--host-key-alias` if needed.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk
./lab/talk/run.sh recursive-demo --target user@host --remote-mind /absolute/path/to/mind --output /tmp/new-recursive
./lab/talk/run.sh recursive-audit /tmp/new-recursive/trace.json
```
