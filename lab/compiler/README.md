# Can Cogito recover a missing piece of its compiler?

Hide four rows of Fari's own precedence table. Give a student three yes-or-no questions per row. For example, does the parser read `a + b * c` as `a + (b * c)`? The student can propose a number from 1 through 6 or abstain. Its only edit is to fill a marked hole.

**Three freshly trained scorers each recovered all four rows in 11 questions. A handwritten rule tied them.** The result demonstrates bounded repair from observed compiler behavior. The search procedure and the choice of input feature did much of the work.

## Reproduce it

Use Bash, Go 1.26 and a sibling checkout of Fari containing the `wire/internal/selfhost` driver and parsing policy. Set `FARI_ROOT` to the Fari repository root to override the sibling location. From the Cogitamus root run

```sh
./lab/compiler/verify.sh
```

The script runs the teacher in Fari's Go module, regenerates the training gate, retrains on CPU and checks the [recorded results](results.json). It masks a temporary copy of the real policy, requires all three proposals to agree, and compares both restored Fari and generated Go with the originals byte for byte. It runs the parser tests and the two-stage compiler rebuild. Neither checkout is patched. The original lab evidence and Go module pins stay unchanged.

For an offline replay from the saved parser measurements, run `go test -count=1 ./lab/compiler/...` in Cogitamus. The full check above also detects changes to the teacher or compiler.

## Who learns what

1. [The teacher](testdata/teacher.go) parses all 256 ordered pairs of 16 infix operators. It records one bit for the shape of each syntax tree. Some probes would fail type checking. Only parsing is under study.
2. Training uses 144 pairs formed from 12 known operators. All pairs involving `prefer`, `contains`, `-` or `percent_of` stay out. The [pinned Memoria room](memoria/fari-infix-v1) records coarse bands of the known levels and observed grouping bits only. It contains no probes of the hidden rows, proposed answers, forecasts or grades. Training uses the exact levels and observed bits from the practice split.
3. [The scorer](model.go) is a Go adaptation of the [patch pilot](../patch/pilot.py). We train its 25 parameters from scratch for 400 full-batch updates with seeds 109, 263 and 587. Its single input is right level minus left level. The eight hidden units use tanh. Inference uses frozen weights rounded to millionths. The scorer sees neither operator names nor source. Although level 3 is absent from practice, every possible difference already occurs.
4. [Search](infer.go) uses the scorer to predict the teacher's answer under each remaining hypothesis. It picks the question with the largest smaller partition, asks the teacher for that one recorded bit, and removes inconsistent levels. [Fari](policy.fari) decides when to ask, propose or abstain. Each row starts with six candidates and a fresh budget. Search receives no grades.
5. [The harness](bench/main.go) separates repair from scoring. Only the grader knows the four expected levels. The patcher can fill four named holes with one digit each. The compiler and the original artifacts judge the result independently of the model.

## Results and controls

| Procedure | Correct rows / 4 | Abstentions | Questions / 12 |
| --- | ---: | ---: | ---: |
| Trained scorer, each seed | 4 | 0 | 11 |
| Fari rule `right_level > left_level`, same search | 4 | 0 | 11 |
| Same rule, first available split | 0 | 4 | 12 |
| Zero weights | 0 | 4 | 0 |
| Reverse every answer, seed 109 | 0 | 0 | 9 |

For example, the teacher grouped `a prefer b == c` on the right. That puts `prefer` below level 4. It also grouped both `a or b prefer c` and `a and b prefer c` on the right, putting `prefer` above levels 1 and 2. Only level 3 remains.

The proposals were `prefer → 3`, `contains → 4`, `- → 5` and `percent_of → 6`. With the grammar's fixed associativity these levels explain all 101 unasked pairs involving a hidden operator. Those pairs check the same four repairs. All three seeds share one teacher and one split. [Isolation tests](bench/main_test.go) change unasked answers and check that the acquired evidence and proposals stay fixed.

This task assumes the candidate levels, operator inventory and a working reference parser. Matching a teacher can also reproduce a teacher's bug. Keep the checked precedence table in the compiler. A stronger next task would give Cogito a fixed test budget and ask it to find a distinguishing trace for two asynchronous implementations. Hold out entire protocols, compare against deterministic coverage and charge for every executed trace. Require a reproducible failing test and an independent oracle before accepting a repair.
