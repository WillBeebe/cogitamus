# Can Atlas learn how to learn?

This plan fixes the design and comparisons before computing scores. It builds on the [curriculum study](../curriculum/README.md), where inherited knowledge changed many choices but the resulting advantage over a blank planner was unclear.

## The test

A lineage sees 48 independent synthetic problems. Each successor gets six problems and exactly 12 readings. Eight generations cost **96 training readings**. A task has a visible context A, B or C. A new device follows one of three inputs, called Memory, Witness and Challenger. The names denote abstract channels. The first might be an old prediction, the second a new claim and the third a competing explanation. No facts or source histories carry over.

Each device draws a fresh fair polarity. Any individual input has chance accuracy across new devices before a measurement. A transferable skill is to infer *which input to test and how strongly to weight the resulting evidence* on a new device. There is no benefit to remembering a particular task’s polarity. Atlas supplies probabilities, never sees an answer key and gets no feedback about scores.

The probability of a light is 0.5 + (0.5 − noise) × polarity × x[active channel]. First set all three inputs to +1. Then choose one to set to −1 and leave the other two alone. Each reading uses independent noise. Only the selected second answer is returned. Another generation inherits just nine probabilities through Fari. Private task predictions, polarity, actions, observations, hidden channels and evaluation results stay out of that lesson.

## A small, explicit learning rule

Each context has a distribution over which channel tends to matter. Start uniform. Atlas assumes that the favored channel drives 80% of devices in that context, with 10% each for the other two, and assumes noise of 10%. The learner receives neither the favored channel nor a constraint linking contexts.

A reference and probe disagree with probability 0.82 if the probed channel is active and 0.18 otherwise. Select the experiment maximizing the expected information about the active channel. Equivalently choose the predicted disagreement probability closest to one half. Compare in millionths with the Fari comparator, retaining the first channel on exact ties. A reference alone gives no information about channel identity.

Infer a signed coefficient for each of the three channels by averaging across channel and polarity given the measured bits. For the next task, update only this context’s favorite probabilities by the likelihood of the agreement or disagreement, then mix in 5% uniform mass so stale assumptions can lose influence. At generation boundaries encode each row in millionths. The method learns a prior that shapes an inference rule and an experiment choice. The rule, hypothesis space, learning rate and probe menu are supplied.

## Independent worlds

Use 256 independent lineages per panel and consecutive seeds from the given start. Each has a random permutation assigning a different favorite to each context. Shuffle two occurrences of each context per generation. All policies face the same tasks and the same potential readings at identical settings.

| Panel | First seed | Conditions |
|---|---:|---|
| Stable | 34190000 | 80/10/10, 10% noise, fixed assignment |
| Replication | 35190000 | Same design, new families and tests |
| Reversal | 36190000 | All favorites rotate one position after generation four without warning |
| Shift | 37190000 | 60/30/10 in cyclic order from the favorite, 15% noise |
| Null | 38190000 | Independent uniform active channel on every task |

The interactive replay uses the first reversal lineage regardless of performance. The signed device check covers this one lineage. Memoria records the two purchased bits per task with the task context and chosen probe. The content pins bind counts. The ordered trace is necessary to reconstruct online learning.

## Evaluation

Freeze every lineage before assessment. Evaluate each checkpoint, including the untrained start, on 24 fresh tasks per lineage (eight per context) with zero, one and two readings. Use separate random streams from practice. Share the test set across checkpoints and policies within each regime. For reversal, assess through generation four under the old regime. Also score that unchanged fourth lesson just after the switch, then use the new regime for generations five to eight. No test updates survive to other tasks. Each assessment costs 48 extra adaptation readings per lineage with the one-reading measurement reused. The scorer privately observes 16 binary responses per task at fresh input triples. Draw each component independently from −0.9, −0.3, 0.3 and 0.9. Practice cannot query those settings.

| Policy | Difference from Atlas |
|---|---|
| Reset | Start every generation uniform, still learn from its six tasks |
| Uniform | Never carry evidence between tasks, infer the current task from the same readings |
| Pooled | Share one row across contexts |
| Random probe | Keep the exact Atlas lesson, choose a uniformly random assessment probe |
| Random practice | Random probes only during training, adaptive probes during evaluation |
| Shuffled | Cycle the rows of the same Atlas lesson at assessment |
| Hard | Same lesson and choices, commit to the most likely active channel after two readings, retain uncertainty about its polarity |
| Sticky | Learn without mixing in new uniform mass |
| Informed | Supply the true favorite at assessment, still infer the active channel and polarity with the assumed model. In the null panel use uniform weights. This is a reference, outside the competition. |

## What counts as signal?

Report the Brier score, mean squared probability error, at every checkpoint. Lower is better. Accuracy uses a threshold of one half. The unobserved baseline always predicts one half with Brier score 0.25. The primary endpoint is generation eight after two readings. Report comparator error minus Atlas error with two-sided paired 95% Student intervals over **256 independent lineages**, never over individual measurements. Positive favors Atlas. Intervals are descriptive without multiplicity correction.

1. Require positive lower bounds against Uniform, Reset, Pooled and Shuffled in **both** stable panels to claim transferable improvement in learning from two fresh measurements. No advantage is possible before the first bit under this design.
2. Separately require a positive lower bound against Random probe in both panels for a benefit from using the lesson to choose a new experiment. Random practice tests whether adaptive training itself helps. Keep these claims separate.
3. Compare with Hard for the value of hedging and Sticky for the cost and benefit of discounting older evidence. Inspect recovery after reversal, the shifted model and losses in the null panel. These are secondary tests.

Keep all comparisons and losses. The results cannot establish open-ended self-improvement, general intelligence, exponential scaling, or that this model discovers the learning algorithm from scratch.
