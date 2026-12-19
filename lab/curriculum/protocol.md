# Can Atlas choose its own experiments?

This is the analysis plan for the first curriculum study. We fixed the controls, budgets, seeds and comparisons before computing the scores.

## What would count as learning across generations?

One generation gets a new synthetic sensor with two dials and a light. It can set the dials, read the light and use that answer to choose another experiment. After exactly twelve readings it must hand off what it learned and stop. Eight generations cost **96 readings per lineage**. The next sensor has a fresh polarity and offset. Sensors from the same family normally share a direction of sensitivity.

A better eighth generation alone would be consistent with simply collecting more evidence. We will distinguish three effects.

1. **Accumulation.** Does the eighth inheriting generation predict unseen sensors better than a learner retaining just one generation of practice?
2. **Choice.** Does allowing the learner to design the experiments improve on balanced practice at the same cost?
3. **Guidance from older generations.** Does knowing what earlier generations learned help a successor design better experiments, even when both systems consolidate all 96 outcomes? Compare Atlas with a planner that starts each generation blank while its teacher still pools the full evidence.

The third comparison is the main test. Require positive paired gains against all three controls on both the original and replication panels to claim that inherited knowledge improved the curriculum. Gains over a fresh start alone support accumulation. No pattern in eight checkpoints will establish an exponential law.

## The learner and environment

At each step the learner can set each dial to −1, 0 or +1. Repeats count at full price. A sensor lights with probability

    q = f + (1 − 2f) sigmoid(s × (polarity × (x cos θ + y sin θ) + offset))

The supplied model has 24 possible directions spaced 7.5° apart on a half turn, equiprobable polarities ±1 and offsets −0.45, 0 and 0.45. It assumes s = 5 and f = 0.05. Each new mind initializes local variables afresh. It learns from the purchased bits alone. The carried state is a Fari distribution over directions, rounded to millionths after each generation. Memoria records the twelve observations in a separate room per instrument in the recorded run. Neither evaluations nor expected outcomes enter the rooms.

Atlas selects the dial pair with the greatest expected reduction in uncertainty about the shared direction, averaging over both possible replies. Break ties by expected information about the entire instrument and then by grid order. Compare information to the nearest microbit. There is no free trial of any candidate. We supply the model class, objective and allowed actions. The realized sequence of settings depends on the mind's own measurements.

## Comparisons

| Policy | Within each generation | At the handoff |
|---|---|---|
| Atlas | Maximize information about direction with the inherited prior | Carry direction probabilities |
| Blank planner | Plan with a uniform starting prior on every instrument | Consolidate all generations with the inherited prior |
| Reset | Same choices as the blank planner | Score the latest generation alone |
| Balanced | Random permutation of all nine settings then three distinct random settings | Carry direction probabilities |
| Random | Twelve independent uniform settings | Carry direction probabilities |
| Local | Maximize information about all parameters of the current instrument | Carry direction probabilities |
| Yoked | Replay the twelve settings Atlas picked for a neighboring independent family, observing only this family's responses | Carry direction probabilities |
| Cold | Discard all practice | Score the supplied uniform prior |

For the yoked control, pair adjacent families in both directions. The donor schedule is an offline control with no access to the recipient's hidden sensor. Its design cost is excluded. All comparison policies receive the same twelve opportunities, including the discarded baseline. The budget is physical readings, with no claim of equal computation. The assessment set and the number of assessments are identical across policies.

## Evaluation

Each independent family has eight fresh test units. Give each unit the same four corner readings to identify its local polarity and offset. Predict actual binary responses on the 16 combinations of −0.75, −0.25, 0.25 and 0.75. These interior settings are unavailable during practice. Every checkpoint from generation zero through eight faces the same measurements, without any return channel to training. Each checkpoint evaluation costs 32 separate calibration readings per family, plus 128 scorer-only outcomes. In each family, share random draws between policies for identical experiments at the same step.

Primary score is mean squared probability error (Brier score, lower is better). Also report accuracy at a threshold of 0.5, equal weighting of generations 1–8, and the exploratory comparison of Atlas after four generations against balanced practice after eight. Report differences as comparator minus Atlas for Brier score.

| Panel | First seed | Families | Conditions |
|---|---:|---:|---|
| Shared | 23170000 | 128 | Independent training families drawn from the model |
| Replication | 24170000 | 128 | Fresh training families and tests, same mechanism |
| Shift | 25170000 | 128 | Directions halfway between model bins, continuous offsets from −0.7 to 0.7, s = 4, f = 0.10 |
| Unrelated | 26170000 | 128 | Every practice and test sensor draws its direction independently |

Use consecutive seeds within each panel. Compute descriptive 95% paired Student intervals from the 128 family differences, with 127 degrees of freedom. For the yoked comparison average within each adjacent pair first and use 63 degrees of freedom. These intervals do not correct for multiple comparisons. Keep all results, including losses. The first shared family supplies the interactive replay. No example selection by performance.
