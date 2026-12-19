# When should Atlas forget?

[Follow Teacher 3](http://127.0.0.1:8198/#round-39) · [Choose a memory span](http://127.0.0.1:8198/#workbench) · [Explore the learned model](http://127.0.0.1:8198/#dynamics) · [Listen](forgetting-evidence/3.wav) · [Signed trace](forgetting-evidence/trace.json)

A trusted teacher starts giving bad advice. Another becomes reliable again. How much of their history should still matter?

In [independent skepticism](SKEPTICISM.md), retaining all evidence helped when teachers stayed consistent and hurt after their behavior changed. Here Atlas on Elora learns a separate history for each teacher. Every strategy gets the same two checks each round, so only the treatment of those histories differs.

**The first adaptive rule beat full history and narrowly lost to a fixed four-check window in both populations.** An exploratory second model learned from the sequence of past agreements and disagreements. On two new populations with changing teachers, it beat the four-check rule. When teachers stayed stable, a model that assumed no change did better.

[Original results](forgetting-results.json) · [Replication](forgetting-holdout.json) · [Follow-up](forgetting-dynamics.json) · [Replay source](forgetting.html)

## What Elora knew

Each round, eight simulated teachers supply a new numerical Fari lesson for eight different synthetic instruments. A lesson contains an expression, eleven weights and the teacher’s count of errors on 64 monitoring readings. A teacher may receive inverted readings throughout its training and monitoring, so a low error count can be misleading. Only the teacher’s slot persists across rounds.

On the Mac, one process serves the pre-trained lessons. A separate process answers requests for measurements of known loads. On Elora, a Linux receiver decides which model outputs should be reversed. Every policy checks Teachers 1 and 2 in round 1, Teachers 3 and 4 in round 2, and so on, repeating every four rounds. This replaces the previous experiment’s learned allocation so that the evidence stays identical.

A check records a disagreement if the current model predicts the opposite of the balance. For that round, disagreement reverses the model’s output and agreement leaves it alone. On the other six lessons, the receiver reverses the output when its forecast of disagreement exceeds 50%. The receiver gets **no switch signal, key, score, hidden setting or unpurchased reading**. It commits all eight choices in one signed message. Only the explicitly informed simulation control receives change times.

The evaluator then runs the original [two-weighing planner](../discovery/plan.go) on all four possible key positions per lesson. Those measurements score each model and never feed back into memory. A deferral counts as a miss. The five spoken explanations were rendered after recording.

## Three memories, one sequence of checks

All three start with a Beta(1,2) prior, equivalent to one initial disagreement and two agreements. Given `m` disagreements in `n` checks, the next forecast is `(m+1)/(n+3)`.

- **Full history** counts all previous checks on that teacher.
- **Last four** applies the same formula only to its four most recent checks.
- **Adaptive** keeps one hypothesis for each possible length of the teacher’s current stretch of consistent behavior. At each new check, it assigns 10% prior probability to starting over and 90% to continuing. It multiplies each hypothesis by the likelihood of the reading, normalizes and combines the forecasts. We chose the 10% assumption in advance. The posterior weights depend on the evidence.

This is selective forgetting by reweighting. The signed record remains intact. The graph shows the probability that the oldest observation still belongs to the current run and the expected length of that run. A teacher’s history changes only after a check on that teacher. The [Go receiver](../forgetting/memory.go) updates incrementally. The [independent Python audit](forgetting.py) fits all possible final segments using exact rational arithmetic.

### The recorded session

All three sessions used [the same input tapes](forgetting-observations.json), 128 independent checks each, across 64 rounds. The audit verified **1,536 signed frames on six streams**, 384 purchases and 192 committed decisions. The blind replay repeated the decisions without saved outcomes. Scoring those decisions gave 1,579 of 2,048 keys with adaptive memory, 1,574 with four checks and 1,510 with full history.

| Round | What happened |
|---|---|
| [35 · T3](http://127.0.0.1:8198/#round-35) | T3’s chance of reversed training rose from 5% to 95% in round 19. Atlas still forecast only 44.38% disagreement. It scored 0/4 here. Last four correctly reversed the model for 4/4. |
| [39 · T3](http://127.0.0.1:8198/#round-39) | After another disagreement, the adaptive forecast reached 51.44%. Atlas reversed from memory and scored 4/4. Full history stayed at 38.46% and scored 0/4. |
| [41 · T7](http://127.0.0.1:8198/#round-41) | T7’s chance of inverted training fell from 95% to 5% in round 40. One agreement before the change and one after brought the adaptive forecast down to 39.10%. Accepting T7 now scored 4/4. |
| [64 · T4](http://127.0.0.1:8198/#round-64) | All 16 checks on T4 agreed. Its estimated run length was 10.90 checks. The other two teachers’ changes never cleared this record. |

The recorded schedule illustrates behavior. The fixed four-check policy slightly outperformed the original adaptive rule over the larger populations.

## Paired study

The [generator](../skepticism/bench/bank.go) uses one bank of 512 distinct four-condition instruments, their paired ordinary and inverted fits, and 128 shuffled schedules. Each schedule uses every instrument exactly once. Four teachers initially invert their training observations on 5% of lessons, two on 50% and two on 95%. Positions are shuffled. One 5% teacher becomes a 95% teacher and one 95% teacher becomes a 5% teacher, in random order, at unannounced rounds drawn from 17–24 and 33–40. Six teachers keep their original rates.

Each policy makes 262,144 scored key decisions per condition, including the six unchecked lessons each round. The [paired analysis](../skepticism/bench/forgetting.go) treats a complete schedule as one unit. Its descriptive 95% intervals condition on a fixed pool. The replication uses 512 new instruments and fresh schedules. The first signed session uses the original population’s first schedule.

| Memory rule | Original overall | Replication overall | Original changed | Original stable |
|---|---:|---:|---:|---:|
| Full history | 73.08% | 72.30% | 49.29% | 76.81% |
| Last eight | 74.88% | 74.30% | 61.78% | 76.84% |
| Fixed decay, four-check half-life | 75.62% | 74.93% | 66.37% | 76.88% |
| Last two | 75.94% | 75.11% | 77.24% | 75.53% |
| Adaptive | 76.14% | 75.46% | 71.72% | 76.67% |
| Last four | 76.32% | 75.71% | 73.35% | 76.59% |
| Reset at the true change time | 77.59% | 76.97% | 81.05% | 76.81% |

“Changed” begins at each affected teacher’s first switch. “Stable” includes all lessons on teachers who never change. Overall also includes the pre-switch lessons on affected teachers.

The adaptive rule gained 3.06 percentage points over full history (95% interval 2.80–3.32), but trailed the last four checks by 0.18 points (0.06–0.31). The replication gave gains of 3.15 and a shortfall of 0.26 points. On affected teachers, accuracy during the first eight rounds after a change was only 36.04%. It recovered to 82.78% in rounds 17–24 after the change.

[Try the controls](http://127.0.0.1:8198/#limits) with stable teachers, an all-teacher switch, a return to the old rate after 20 rounds, or a single corrupted independent check per teacher. Full history beat the adaptive rule when all teachers stayed stable, 78.62% to 78.40%, and after isolated bad checks, 77.18% to 76.58%.

## Can the receiver learn how often teachers change?

This separate, exploratory simulation followed the first result. We supplied a [three-state hidden Markov model](../forgetting/dynamics.go) and estimated its starting probabilities, transition matrix and disagreement rates with 40 iterations of Baum–Welch. The only training inputs were 1,024 sequences of 16 purchased agreement or disagreement bits, from the original 128 schedules. The training interface cannot accept teacher IDs, fault labels, switch times or key outcomes. The hidden states have no supplied labels. Their estimated disagreement rates were 7.67%, 49.88% and 92.73%.

We froze those parameters before scoring. The [test harness](../skepticism/bench/dynamics.go) starts each teacher afresh and filters only its observed prefix. A shuffled control learned from exactly the same per-teacher bits in scrambled order. A fixed-state control uses the learned starting and observation probabilities but disables transitions. All test histories arrive in chronological order. This experiment used the same two-check rotation and ran separately from the three live sessions.

| Fresh test | Full | Last four | First adaptive | Shuffled training | Fixed state | Learned transitions |
|---|---:|---:|---:|---:|---:|---:|
| Two teachers change | 72.18% | 74.97% | 74.84% | 74.93% | 72.90% | **76.13%** |
| Two change and return | 72.55% | 73.43% | 73.50% | 74.00% | 73.02% | **74.79%** |
| All stable | 77.42% | 76.78% | 77.04% | 78.27% | **78.28%** | 77.67% |
| One bad check each | 75.95% | 74.54% | 75.19% | 76.65% | **76.78%** | 75.54% |
| Unfamiliar rates, four change | 65.03% | 69.36% | 68.80% | 68.13% | 65.25% | **70.05%** |

The first four rows use a third pool of 512 instruments. On the two-change condition, learned transitions gained 1.17 percentage points over the last four checks (0.98–1.36) and 1.20 over shuffled training (1.02–1.38). Accuracy on changed teachers was 75.63% versus 73.03% for the last four. On unchanged teachers it was 75.50% versus 75.10%.

The final row uses a fourth pool with starting rates of 8%, 12%, 16%, 22%, 38%, 61%, 79% and 88%. Four independently timed changes replace the 8%, 16%, 79% and 88% rates with their complements between rounds 13 and 40. Learned transitions gained 0.69 points over the last four (0.48–0.91). On the four stable teachers they lost 0.66 points to that same rule. The learned forecasts also had a slightly worse Brier score here, 0.2281 versus 0.2255. Higher key accuracy did not guarantee better probability estimates.

These are synthetic instruments with binary reversals, recurring teacher identities and a separate source of checks. The result concerns when to discount evidence within this setup. The learner still confuses some isolated errors with genuine changes.

## Reproduce

Run from the repository root with Go and Python. Saved trials need no voice downloads.

```sh
go test -race -mod=readonly ./lab/forgetting/... ./lab/skepticism/... ./lab/talk
./lab/talk/run.sh forgetting-fixture | diff - lab/talk/forgetting-observations.json
./lab/talk/run.sh forgetting-bench | diff - lab/talk/forgetting-results.json
./lab/talk/run.sh forgetting-holdout | diff - lab/talk/forgetting-holdout.json
./lab/talk/run.sh forgetting-dynamics | diff - lab/talk/forgetting-dynamics.json
./lab/talk/run.sh forgetting-check
./lab/talk/run.sh forgetting-serve
```

[Open the narrated replay](http://127.0.0.1:8198/) · [Compare the forecasts](http://127.0.0.1:8198/#benchmarks) · [Inspect the Fari messages](http://127.0.0.1:8198/#evidence)

For fresh recordings, follow the [voice setup](README.md#run-locally), install the matching executable on a trusted Linux computer and choose a new output directory. Add `--host-key-alias` if needed.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk
./lab/talk/run.sh forgetting-demo --target user@host --remote-mind /absolute/path/to/mind --output /tmp/new-forgetting
./lab/talk/run.sh forgetting-audit /tmp/new-forgetting/trace.json
```
