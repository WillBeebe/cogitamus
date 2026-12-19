# Follow-up plan · Can a mind earn trust in a learning rule?

The initial [study](protocol.md) found that keeping all evidence helped in stable worlds, while allowing some forgetting improved recovery after a reversal. This follow-up tests whether the mind can learn that tradeoff. We specify fresh seeds and controls after the first results and before evaluating the follow-up. These are new synthetic data.

## Exposure

Keep the same three contexts, two purchases per task, six tasks per generation and eight generations. Use two independent replications starting at seeds 49190000 and 50190000. Use 768 consecutive schools per replication. A school is one independent lineage. Assign one of three environments by school index modulo three for exact balance. The learner never sees its assignment, school index, test results, latent causes or rates.

* **Persistent**. The favored channel remains the same for each context.
* **Volatile**. After each task the favorite in the current context has a 35% chance to be redrawn uniformly, including the possibility of staying the same.
* **Unstructured**. The active channel is uniform and independent on every task.

Start with a random assignment as in the initial study. In the first two environments a favorite controls the answer with probability 0.85. Split the rest equally. Keep reading noise at 10% throughout. Each school has 24 fresh frozen assessment tasks drawn at the final state, eight per context. Use the same 16 private interior questions per device. No test feedback.

## Methods

Offer four ways to learn. Three follow the initial Bayesian rule with the same assumed likelihoods. They mix 0%, 5% or 50% fresh uniform mass into the current context after each observation pair. The fourth always starts uniform. This menu is supplied.

Start with equal influence for all four. Combine their priors by weight, choose a contrast using that combined belief, then reveal one bit. Each rule predicted a likelihood for the observation before seeing it. Multiply its influence by that likelihood and renormalize. All rules learn from the same two measurements. No rule can buy its own additional answer. Transfer the three nonconstant context tables and four strategy weights in 64 Fari tokens at each generation boundary. Recompute the same mixture at assessment without retaining any evaluation observation.

Compare with a frozen 25% mixture and each rule individually using the same training observations. Every policy may choose its own second reading on each assessment task. Also compare with each individual rule and the frozen mixture controlling their own training probes, under the same 96-reading budget. Report the weights by environment and per-group losses.

## Criteria

The primary comparison is mean two-reading Brier error after generation eight in the equally weighted blend of environments. Use paired differences across the independent schools, the mean of the three group means and stratified standard error. Use a conservative 95% Student critical value with 255 degrees of freedom. These are descriptive intervals with no multiple-testing correction.

For evidence that adapting the weights helps beyond hedging, require positive lower interval bounds against the frozen mixture with identical practice in both replications. For evidence of exceeding the best supplied fixed learning rule require this against every single rule in both runs, considering both common and independent practice. Keep failures, individual environments and uncertainty visible. Equal cost means observations only. The larger learner uses more computation and carries more state.
