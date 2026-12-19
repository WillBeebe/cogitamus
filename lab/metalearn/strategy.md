# How much should the past count?

[See how trust changed](http://127.0.0.1:8201/#strategy) · [Follow-up plan](strategy-plan.md) · [Recorded outcomes](strategy.json) · [Learner](../../base/metalearn/bank.go)

In the [first experiment](README.md), a mind that kept all its evidence did better in stable environments. The same approach took longer to recover from a reversal. We tested whether a successor could learn how quickly to forget from the evidence alone.

**Letting the rules earn influence helped in both runs.** Compared with a fixed equal blend using the same training readings, the improvement was about 0.0005 Brier points. A policy specialized for one known environment could still do better within that environment.

## How a rule earns trust

The first mind starts with four ways of learning from the same observations. Keep all carries the entire posterior forward. Cautious and Fast replace 5% and 50% of the updated row with uniform probabilities. Uniform begins each task with no context preference. The first generation gives each strategy a quarter of the influence.

Suppose one rule puts a 70% chance on a change in the light, and another gives it a 30% chance. If both start equally trusted and the light changes, their new weights are in the ratio 7 to 3. If the light stays the same the odds go the other way. The learner scores the predictions before updating the tables. The rules all see the same two measurements. None ever sees a hidden answer.

The learner uses the weighted prior to choose one contrast and predict new outcomes. The successor receives the three learned tables and the four strategy weights in a [64-token Fari message](../../base/metalearn/bankwire.go). The learning rules and channel model are supplied. The weights are learned. This experiment used in-memory serialization at every handoff. The recorded cross-device run in the first experiment uses a smaller, 20-token message.

## Which strategies gained influence?

Here are the average weights after eight generations. The two numbers in each cell correspond to the two independent runs. Each environment had 256 independent lineages per run.

| Environment | Keep all | Cautious | Fast | Uniform |
|---|---:|---:|---:|---:|
| Persistent | 55.2% / 54.7% | 35.8% / 35.6% | 5.8% / 6.2% | 3.2% / 3.6% |
| Volatile | 12.0% / 12.3% | 22.8% / 22.7% | 38.4% / 37.1% | 26.7% / 28.0% |
| Unstructured | 6.8% / 6.7% | 11.0% / 11.3% | 35.7% / 35.4% | 46.5% / 46.6% |

In the persistent environment, each context kept its favorite. In the volatile one, the favorite had a 35% chance of being drawn again after each task. In the last environment, the active input was independent on every task. The learner received no environment label. A weight measures influence on a prediction.

## Improvement on new devices

The endpoint averages the three environments equally. Each mind received 96 practice readings, then adapted independently to 24 fresh devices with two readings each. Positive differences below favor learned weights. The 95% intervals use paired school differences within each environment. The full results include all eleven policies and losses within each environment.

| Control | Run one gain [95% interval] | Run two gain [95% interval] |
|---|---:|---:|
| Equal weights, same practice | +0.000516 [0.000219, 0.000813] | +0.000497 [0.000176, 0.000818] |
| Cautious, same practice | +0.000557 [0.000249, 0.000866] | +0.000514 [0.000201, 0.000826] |
| Equal weights, own practice | +0.000861 [0.000412, 0.001309] | +0.000338 [−0.000094, 0.000769] |
| Cautious, own practice | +0.001013 [0.000532, 0.001494] | +0.000478 [0.000013, 0.000943] |

The trained mixture scored 0.214317 and 0.213814. It beat all four single rules across the blend of environments in both runs with shared and separately chosen practice. The best single rule overall was Cautious. When the equal blend chose its own training probes, the second run was inconclusive.

Within persistent environments, Keep all scored better than the adaptive blend in both runs. Uniform did better in the unstructured environment. The menu and the balance of environments matter. This is evidence for learning a useful mix of inference rules under uncertainty. It does not show that the system could invent those rules or improve without limit.

## Reproduce

```sh
go run -mod=readonly ./lab/metalearn strategy | cmp - lab/metalearn/strategy.json
```

The [simulator](strategy.go) uses fresh schools with disjoint seeds from the first study. The [analysis plan](strategy-plan.md) was committed before running this follow-up.

## Reproduction note

The first Mac and Linux runs differed at a few rounding boundaries. A one-millionth difference in a message can change a later probe. Explicitly rounding products before addition restored byte-for-byte agreement without changing the method, seeds or study conclusions. The primary study and the matched analysis were unchanged.
