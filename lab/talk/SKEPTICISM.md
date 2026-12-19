# Which teachers should Atlas question?

[Replay a confident error](http://127.0.0.1:8197/#round-54) · [Spend two checks](http://127.0.0.1:8197/#workbench) · [Listen to Elora](skepticism-evidence/2.wav) · [Inspect the signed sessions](skepticism-evidence/trace.json)

In [teaching uncertainty](UNCERTAINTY.md), a teacher could learn to predict its own reversed readings and report almost no errors. This study gives the pupil two independent readings for eight new models every round. Can it learn which teachers deserve another look?

In round 54, Teacher 3 reported **one miss in 64**. Atlas on Elora remembered that 18 of its 44 independent checks on this teacher had disagreed. On that record it would have accepted the model, but it was uncertain enough to spend a check. The new reading contradicted the model. Reversing its predictions changed the score from **0/4 to 4/4** possible key locations.

[Original study](skepticism-results.json) · [Fresh replication](skepticism-holdout.json) · [Shorter memory](skepticism-recency.json) · [Interactive replay source](skepticism.html)

## What crossed the two machines

The live trial used two machines and eight simulated teaching channels. On the Mac, one process held the [eight pre-trained lessons per round](skepticism-observations.json) and another held the independent balance readings. A fresh Atlas process on Elora, running Linux, made all decisions in each session. Each channel sent a model for a different simulated instrument each round. Only its position on the board persisted. The balance and fault process are synthetic.

1. A [board message](skepticism.go) delivers eight numerical Fari lessons. Each contains an expression, eleven weights and the teacher’s error count from 64 monitoring readings before its final refit.
2. The [receiver](../skepticism/policy.go) selects two different teachers before either reply arrives. The independent balance returns **one** measurement of a known load per purchase. Atlas observes whether the prediction and the reading disagree.
3. Atlas commits eight decisions in one signed mask. For a checked model it reverses the output exactly when that reading disagreed. For an unchecked model it uses its earlier evidence. Reversal changes the predicted bit on every placement for this lesson. We supplied this repair operation and the ranking rule. Atlas estimates the disagreement rates from experience.
4. The evaluator scores the frozen decisions on the four possible key locations. It runs the [two-weighing planner](../discovery/plan.go) with each corrected model. Deferral counts as wrong. The learner gets no key, instrument settings, hidden rates, scores or unused readings. Those two weighings per key are separate from the two independent checks per round.

The two sessions used the **same** 512 lessons and bought **128 checks each**. Atlas found 1,645 of 2,048 keys. Choosing the two largest reported error counts found 1,591. The [audit](skepticism.py) verified 1,024 signed frames on four streams and reconstructed the rankings and masks from paid readings. A fresh run without the saved decisions reproduced all of them. The key scores come from applying those decisions to the simulator. The five spoken explanations were rendered after the sessions.

| Round | What to inspect |
|---|---|
| [5](http://127.0.0.1:8197/#round-5) | A scheduled visit caught Teacher 3 reporting zero misses while inverted. This check came from the rotation. |
| [6](http://127.0.0.1:8197/#round-6) | After four disagreements in five checks, Atlas reversed Teacher 2 from memory while spending both checks elsewhere. Its score rose from 0 to 3 out of 4. |
| [54](http://127.0.0.1:8197/#round-54) | Both purchases came from learned rankings. Checking Teacher 3 helped, but Atlas missed an inversion on Teacher 4. |
| [64](http://127.0.0.1:8197/#round-64) | Atlas checked Teachers 2 and 3 and reversed Teachers 6 and 7 from memory. All four decisions helped. |

## Learning to spend the budget

Atlas begins with one assumed disagreement and two agreements per teacher. After `m` disagreements in `n` paid checks, the estimated probability of disagreement is `p = (m + 1) / (n + 3)`. Without a check it reverses if `p > 0.5`. It ranks teachers by `min(p, 1 − p)`, the estimated chance of being wrong about orientation. Ties favor fewer visits, then the lower index. Every other round the first check follows a rotating schedule so every teacher gets at least four visits. A consistently inverted teacher can be handled from memory. A teacher that switches unpredictably remains worth checking.

In the [original population](skepticism-results.json), the two least predictable teachers received 39.14% of the checks in rounds 1–16 and 76.93% in rounds 49–64. In the [replication](skepticism-holdout.json) those shares were 39.16% and 76.90%. Random selection would allocate 25% in expectation.

### Key accuracy under stable teacher rates

| Strategy | Checks per round | Original | Replication |
|---|---:|---:|---:|
| Accept every lesson | 0 | 56.61% | 57.05% |
| Random checks, reset memory every round | 2 | 64.71% | 64.67% |
| Learned purchases, correct only checked lessons | 2 | 67.12% | 67.08% |
| Highest historical disagreement with rotation | 2 | 75.84% | 75.76% |
| Highest teacher-reported errors | 2 | 76.45% | 77.22% |
| Random checks with memory | 2 | 77.63% | 77.55% |
| Round robin with memory | 2 | 78.12% | 78.02% |
| **Learned uncertainty with rotation** | **2** | **82.56%** | **82.47%** |
| Learned uncertainty without rotation | 2 | 82.76% | 82.49% |
| Check every lesson | 8 | 88.69% | 87.41% |

**Where did the gain come from?** Relative to random checks with the same memory, learned allocation gained 4.94 percentage points in the original population (descriptive 95% interval 4.55–5.32) and 4.92 in the replication (4.48–5.36). The checked-only control shows the value of using memory on the remaining six lessons. Rotation gave no clear advantage over pure uncertainty ranking under stable rates.

**What if the teacher reported a perfect record?** In the original study, 933 inverted lessons reported zero errors in 64 checks. Atlas checked 291 of them and achieved 73.53% key accuracy across all 933. Random checks with memory reached 66.56%, and accepting every lesson found none of those keys. In the replication, 1,082 inverted lessons reported zero errors. The corresponding scores were 77.31%, 66.31% and 1.32%. These retrospective subsets use the evaluator’s fault flags. Atlas never receives those flags.

### Design and independence

The [generator](../skepticism/bench/bank.go) fits two models per instrument with the previous four-condition search. Each uses the same 256 readings, ordinary or entirely inverted, including the monitor. The independent check uses a fresh seed and a distinct input. The evaluator scores both orientations using one fresh inventory. It never pays for an unselected sample on behalf of the learner.

Each population has 512 distinct instruments. Each of 128 schedules shuffles them without replacement over 64 rounds. Four randomly assigned teachers invert all calibration bits on 5% of their lessons in expectation, two on 50% and two on 95%. Each policy sees the same schedule. Every lesson can be tested at all four key locations, giving **262,144 scored decisions per policy per condition**. Instruments repeat across schedules. The [paired intervals](../skepticism/bench/report.go) treat the whole schedule as the unit, conditional on its fixed pool. The replication uses a disjoint pool and fresh schedules. Both computers regenerated the input fixture and all three reports byte for byte.

## Where skepticism fails

- **Changing identity.** Reassigning rates every round removed the predictive value of past checks. Atlas reached 63.57%, below the 64.61% of random checks with memory reset.
- **Noisy checks.** Corrupting each independent check with 10% probability reduced accuracy to 78.99%. Random checks with memory reached 74.42%.
- **No deliberate inversions.** Trusting the models yielded 91.94%. Atlas fell to 91.10%. One ordinary prediction error could prompt an unnecessary reversal. In the original stable setting, reversals helped 19,998 lessons and hurt 1,584.
- **Sudden change.** When every teacher’s rate changed after round 32 without notice, accuracy fell from 83.69% in the preceding 16 rounds to 44.58% in the next 16. It recovered to 58.17% in the final quarter.

### Would forgetting help?

After observing the switch failure, we ran an [exploratory comparison](skepticism-recency.json) on a third, disjoint pool. The [short-memory learner](../skepticism/bench/recency.go) keeps only its four most recent paid checks per teacher for both ranking and reversal. Neither policy knows when a switch occurs.

| Third population | Full history | Last four checks |
|---|---:|---:|
| Stable rates, all rounds | 82.63% | 79.82% |
| Rates switch at round 33, all rounds | 65.75% | 74.03% |
| Rates switch at round 33, final 16 | 58.12% | 76.32% |

The open question is how to decide when old evidence should expire. The learner still assumes a specific kind of fault, a binary reversal, and access to a separate reference. These findings concern a bounded synthetic task.

[Adaptive forgetting](FORGETTING.md) tests that question by keeping the checks identical and changing how strongly each teacher’s past influences the next decision.

## Reproduce

From the repository root, run the following commands with Go and Python installed. Replaying the saved evidence needs no speech downloads.

```sh
go test -race -mod=readonly ./lab/skepticism/... ./lab/talk
./lab/talk/run.sh skepticism-fixture | diff - lab/talk/skepticism-observations.json
./lab/talk/run.sh skepticism-bench | diff - lab/talk/skepticism-results.json
./lab/talk/run.sh skepticism-holdout | diff - lab/talk/skepticism-holdout.json
./lab/talk/run.sh skepticism-recency | diff - lab/talk/skepticism-recency.json
./lab/talk/run.sh skepticism-check
./lab/talk/run.sh skepticism-serve
```

[Open the replay](http://127.0.0.1:8197/) · [Compare the controls](http://127.0.0.1:8197/#benchmarks) · [Test a shorter memory](http://127.0.0.1:8197/#recency)

To record a fresh session, follow the [voice setup](README.md#run-locally), install the matching receiver on a trusted Linux computer, and choose a new output directory. Use `--host-key-alias` if needed.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk
./lab/talk/run.sh skepticism-demo --target user@host --remote-mind /absolute/path/to/mind --output /tmp/new-skepticism
./lab/talk/run.sh skepticism-audit /tmp/new-skepticism/trace.json
```
