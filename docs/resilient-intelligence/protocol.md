# Experimental protocol

[Overview](README.md) · [Architecture](architecture.md) · [Work packages](roadmap.md)

**Proposed preregistration, revision 1.** This is a plan. The numbers in the worked example are illustrative. Freeze a dated, versioned manifest after the pilot and before generating or opening any confirmation answers.

## 1. Start with a test that can prove us wrong

The primary question is whether **allowing different checks to challenge one another** yields a superadditive improvement in the fraction of useful answers delivered during simultaneous noise and worker loss. Use previously unseen synthetic visual histories, a frozen memory policy and a fresh reader. Evaluate architecture at fixed resources. Test acquisition quality, learning, host failover and alternate topologies separately.

A useful answer on an answerable probe must be **correct, supported by an acceptable set of available sources, and delivered by the deadline**. Score one or zero. An unsupported correct guess, abstention, malformed reply, failure or timeout scores zero. The evaluator fixes answerability from the intact world before introducing damage. Report a second diagnostic conditioned on which facts remained observable, without changing the primary denominator.

For inherently unanswerable probes measure false answers and explicit, timely abstentions separately. Silence and timeouts earn no abstention credit. For answerable probes rendered unknowable by loss, report safe abstention alongside lost service. This distinguishes honest degradation from guessing or suppressing every answer.

## 2. Compare every combination

Use the [four switch definitions](architecture.md). The empty design includes the ordinary observer pipeline, two-axis schema, fixed resolver, recall limits and the same fresh reader. Integrity, source checks, access limits and deadline enforcement are always active.

| Enabled | Masks | Count |
|---|---|---:|
| None | ∅ | 1 |
| One | D · N · L · C | 4 |
| Two | DN · DL · DC · NL · NC · LC | 6 |
| Three | DNL · DNC · DLC · NLC | 4 |
| Four | DNLC | 1 |

Cross each mask with **private** and **overlapping** review. Only the delivery of intermediate peer challenges changes. Both get a second pass, the same resolver and equal capacity. Keep a blinded record of each pre-exchange decision.

This gives 32 logical conditions per world and damage trace. Five pairs, the empty mask and four singletons, have no inter-control edge. After confirming identical requests, state, resource accounting and timing rules, a single receipt can serve each equivalent pair, giving **27 distinct executions**. If the implementation cannot establish equivalence, run all 32 and investigate any systematic placebo difference. Never treat a shared receipt as a new observation.

### Test every pattern of overlap

The two endpoints answer the primary question. To learn whether **more** overlap helps, also enumerate every undirected challenge graph among the active controls. Each eligible pair can exchange first-pass findings in both directions or stay private. Count assignments before a fault removes any endpoints. Keep the identities of D, N, L and C even when two graphs have the same shape.

| Active controls | Choices of controls | Possible pairs | Graphs per choice | Distinct designs |
|---:|---:|---:|---:|---:|
| 0 | 1 | 0 | 1 | 1 |
| 1 | 4 | 0 | 1 | 4 |
| 2 | 6 | 1 | 2 | 12 |
| 3 | 4 | 3 | 8 | 32 |
| 4 | 1 | 6 | 64 | 64 |
| Total | | | | **113** |

These **113 designs include the 27 endpoints**. In the simulator, cross them with all three noise regimes and all 64 six-slot outage subsets. This gives **21,696 scheduled conditions per world** before additional baselines. Generate the plan without pruning designs that become identical during an outage. Share work only with matching receipts and keep each assigned condition in the analysis. One-way links, additional rounds and physical topologies are separate extensions.

For each possible edge, compare the same design with and without that edge. Group these changes by the number of links already present. Does a new connection become more valuable as other checks overlap, or does it start spreading bad evidence? For a planned density contrast with all four checks, compare the complete graph against the mean of all six one-edge graphs and against a sparse competitor chosen on the selection split. Hold the total message budget fixed. Confirm the selected contrast on fresh worlds before recommending dense exchange. A win over private review alone could come from just one useful pair.

### Additional baselines

- **Schema only.** Compare the original four-code ring with explicit horizontal wording and with separate horizontal and vertical fields. Use the same richer schema in all factorial arms. Do not attribute a schema gain to cooperation.
- **Spend the savings.** Give a single reader extra reconsideration and a repeated-reader ensemble the full joint budget. Include a vote restricted to independent origins. Match model mix where possible. Name any stronger-model comparison separately.
- **Probes of the measurement.** Include empty memory, shuffled histories, copied observations under new agent IDs, known-correct memory and a deterministic reader. A perfect memory belongs only to the diagnostic condition. The deterministic reader sees the same admitted records, never the hidden answers.
- **Communication placebo.** Deliver equal-size, uninformative acknowledgment messages through the same routes. This measures serialization, queueing and extra thinking time. Compare relevant messages against field-mismatched challenges in a separate stress test.

## 3. Build matched worlds

Generate a history with six observations, independently rendered synchronized primary and alternate views, and a fixed world coordinate frame. Store per-field truth, timestamps, object tracks, camera transforms and acceptable minimal support sets privately. Include repeated identities, both axes, direction changes, occlusions, visually similar distractors, mirrored views and missing metadata. A second rendering from a common world shares the scene. Independently generate camera errors and record any shared acquisition dependencies.

Use ten probes per history as a starting design. Two direct attributes, two temporal lookups, four joins and two inherently unsupported questions. Balance left/right, above/below, yes/no and order. Include cases where both sources are needed and cases where either is sufficient. Predeclare alternatives that are equally valid. Citations must point to the correct event and support each required operand. A repeated derivative cannot fill a second required source. Keep evaluator IDs opaque to the reader.

Split entire world families by templates, tracks, layouts and seed ranges into **development, practice, selection, confirmation and replication**. Use different scene families for replication. Keep paraphrases, views, timing repeats and counterfactual branches of one world together. The historical five camera histories and prior book panels are for development only.

### Minimum fully crossed damage matrix

| Factor | Levels | How to pair them |
|---|---|---|
| Observation noise | Clean, independent errors, shared errors | Start with a proposed 20% corruption chance per source per eligible observation. In the independent condition draw separately. In the shared condition use the same draw and coherent wrong target for both sources. Preserve each source’s marginal error distribution. |
| Worker loss | None, P, A, D, N, L or C | Remove the designated physical slot just before observation 3 through the end of observation 6. Preserve earlier records. Keep the same schedule even when that check is disabled. |
| Review | Private, overlapping | Same first-pass packets and deadlines. Only authorized cross-control content differs in pass two. |
| Control mask | All 16 | Hold the assignment from slot to role fixed within a block. Counterbalance assignments across blocks. |

For the first simulator apply corruption to the observed target or typed field **before** any affected checks. Preserve the physical truth. For the model panel use transformed pixels or sensor metadata before inference. Record realized model errors separately. A wrong typed estimate and a damaged image are different treatments. Include additional levels such as 5% and 40% only in a separately labeled dose study. Verify corruption rates and temporal patterns without showing the treatment flag to the actors.

There are 3 × 7 = **21 traces** per fully crossed world, 672 logical conditions and 567 distinct executions if the five pairs are shared for every trace. This excludes extra baselines. Run the entire matrix in the deterministic harness first. Cross all 64 six-slot loss subsets there as a separate extension. Report catastrophic loss even if there is nothing left to answer.

The primary damaged panel weights the **12 noisy, one-slot-offline cells equally**. Within each cell weight independent worlds equally, then answerable probes equally. Designate four answerable probes per world, one direct, one temporal and two joins, for which every sufficient support set requires at least one observation from positions 3–6. Use those exact probe IDs for every twin, including healthy runs. Report all probes and pre-damage retention separately. Compare against clean/healthy, noise alone and loss alone. Show all 21 cells, including losses of idle workers. This estimates the effect of deploying a design. In eight of the twelve damaged cells one control slot is offline. Also publish the four observer-loss cells with all control slots alive, and the noise-only cells with every worker alive.

### A practical live panel

For expensive providers assign each new world to one of the 12 damaged traces in balanced randomized blocks. Pair it with its healthy replay and run every mask and both routing modes within that pair. Reserve separate balanced blocks for noise-only and loss-only comparisons. This estimates the same weighted target without sending every live world through all 21 traces. Keep Qwen fixed as the primary fresh reader. Compare a fresh Luna reader and alternate observer families in a separate crossed panel using identical frozen views. Log actual provider and model versions, sampling parameters, wrapper and errors. Different names do not guarantee different failure domains.

Budget before scheduling. With the proposed ten probes, one paired live world entails **540 fresh answer requests** at 27 executions per trace before extra baselines or valid reuse. With 32 it entails 640. Count observer and control inference separately. Start with deterministic controls and synthetic or archived observer outputs. A missing counterfactual model reply must be collected fresh or marked unavailable. An archived answer to a different prompt is invalid. Reduce the number of worlds only before locking the study. If confirmation cannot be afforded, publish a pilot and its uncertainty.

## 4. Measure superadditivity and the role of overlap

Let Y(r,S) be the weighted percentage of useful answers with routing r and switch set S. Use percentage **points** for all differences. B is the empty-mask score. Each individual gain is Y(r,i) − B.

```text
Additive prediction A(r) = B + sum over i of [Y(r,i) − B]
Surplus             S(r) = Y(r,DNLC) − A(r)
Overlap gain           G = Y(overlap,DNLC) − Y(private,DNLC)
Damage advantage       R = G(damaged) − G(clean and healthy)
```

Where the empty and singleton paths are identical, the difference between the two surpluses equals G. If they differ, compute the two predictions with their own baselines and report the discrepancy. A positive G alone says nothing about superadditivity. A positive S can arise from harmful singletons. Compare against a strong simpler alternative too.

**Example only.** A baseline of 40% and singleton scores of 42%, 43%, 44% and 41% predict 50%. Suppose the joint private system gets 56% and the overlapping system 58%. The surplus is **8 points**. The contribution identified by allowing exchange is **2 points**. If the healthy difference is also 2 points, the damage advantage is zero. That would show no extra protection from the exchange under damage.

Decompose the full table so the result is actionable. For each nonempty subset T compute its increment as Y(T) minus the sum of the increments of every proper subset, with the empty increment equal to B. For DN this is Y(DN) − Y(D) − Y(N) + B. The six pair, four triple and one four-way increments sum to the joint surplus. The four-way increment alone measures the interaction left after all lower orders have been removed. Report leave-one-out losses and each interaction in both routing modes. Report the actual rate of delivered exchanges and distinct source roots per disputed field. Show when one pair accounts for most of the benefit.

Do not clamp the additive prediction at 100%. If it exceeds 100%, this scale cannot show a positive surplus there. Report the ceiling. Use pilot data to select a meaningful difficulty range before confirmation. Report relative error reduction as secondary only. Never switch the primary scale after seeing the results.

### Fairness and uncertainty

- **Pairing.** Index randomness by world, source, slot, event, logical time and draw purpose. Never consume a global random stream in execution order. Freeze initial memory and reset caches and context between conditions. Randomize live order within blocks and log service drift. Pin the same question timing and evidence cutoffs.
- **Resources.** Fix limits for calls, model mix, input/output tokens, evidence reads, peer bytes, time, concurrency and memory. In the factorial, unused capacity remains idle. Charge failures, observer acquisition, retries, replicas and restoration. Never silently retry. Report actual work and a separate equal-spend comparison. Distinguish simulated ticks from wall time and fixed-work from fixed-time results.
- **Precision.** Estimate the simulation and provider panels separately. Use a disjoint live pilot with independent worlds before locking any model panel. Estimate variation of the *paired world-level contrasts*, including correlations between masks and heterogeneous fault strata. Simulate candidate sample sizes by resampling whole world blocks against declared target effects. Choose a size giving at least 90% joint power at a stated alternative above the margins. Lock sample size, exclusions, missing-data handling, seeds and budget. Never stop on significance.
- **Inference.** Resample independent world families within assigned strata, carrying every paired arm, clean reference, probe and repeat together. Recompute the weighted contrasts on each of at least 10,000 resamples. Use simultaneous one-sided 95% bounds across the preregistered decision family, for example Bonferroni-adjusted paired bounds. Report unadjusted two-sided intervals for exploration. Use conservative cluster-level bounds for rare or zero failures instead of treating an all-zero bootstrap as proof of zero risk.
- **Selection.** Select the strongest proper subset, private alternative and equal-budget simple competitor on the selection split. Freeze them before testing. Publish all remaining contrasts with multiplicity-adjusted intervals or mark them exploratory. A claim of superiority to *every* subset requires all those comparisons with simultaneous bounds.

### Proposed decision rules

These are initial engineering targets. Finalize margins, the cost envelope and service deadline from the use case and pilot **before** opening confirmation. The worked example above would not pass the strict overlap margin.

| Permitted statement | Required evidence on fresh worlds |
|---|---|
| Superadditive under the specified damage mix | Lower bound on S(overlap) exceeds **+3 points**, and joint performance beats the baseline. |
| Exchange adds useful value | Lower bound on G exceeds **+2 points** and the joint arm beats the frozen simpler competitors at the same budget. |
| Exchange specifically improves resilience | Lower bound on R exceeds **0**, joint damaged service is better, and the cumulative positive service deficit is lower than the private control on a separate disruption-and-repair stream. |
| Worth advancing | All relevant claims replicate on an independent panel. Healthy useful service drops by at most **1 point** and unsupported-answer rate rises by at most **1 point** versus the frozen incumbent, using simultaneous bounds. Meet the locked cost, tail latency and recovery limits. |
| Unsafe or invalid run | Any unauthorized read, cross-arm leakage, stale publication, duplicate committed effect, hidden answer exposure or altered authority stops promotion. Preserve the trace and reproduce the failure. |

A wide interval means inconclusive. A positive surplus with no overlap gain supports complementarity only. A negative gain under common noise suggests correlated amplification. Preserve that result even when the pooled average passes. Do not recommend overlap for a deployment regime in which the corresponding safety gate fails.

## 5. Stress the architecture over time

Use matched event streams with a healthy prefix, a timed disruption, restoration and a second independent disruption. Keep issuing probes during repair. Run clean and damaged twins for each policy. The host applies failures only to isolated lab processes or simulated slots.

| Disruption | What it separates | Record |
|---|---|---|
| One dead worker, one silent worker, crash during reply, slow survivor | Fail-fast behavior, timeout cost and late replies | Useful outputs, expired work, queue depth and attempt charges |
| Neighbor pair, shared model service, shared sensor, whole host | Independent loss versus common dependencies | Surviving roots, reachable capacity and confidently wrong agreement |
| Congested bridge, one-way partition, duplicate or reordered delivery | Connectivity versus usable and current evidence | Queued bytes, staleness, duplicate rejection and service by component |
| Memoria coordinator, Nectere coordinator, both, then stale owner returns | Availability versus write authority | Local reads, blocked writes, generations and duplicate effects |
| Plausible false observation, late correction, outdated replica | Propagation and removal of wrong beliefs | Unique affected claims and readers, time to withdrawal, unaffected answers lost |
| Split, practice independently, reunite, replace every original part | Continuity, conflicting versions and genuine transfer | Retained supported facts, retracted beliefs, remaining backlog and cold-reader score |

Measure **lost service** as the cumulative difference in useful answers between healthy and damaged twins over the fixed horizon. For the separate continuity comparison, divide the stream into the same 20-probe windows for every arm. Sum the positive part of each window’s deficit so later wins cannot hide an outage. Report detection delay, worst-window service, recovery fraction and time to sustained recovery. Proposed definition for long streams is three consecutive non-overlapping windows of 20 answerable probes within five points of the healthy twin, with no stale or unauthorized effects. Start the recovery clock at restoration. Record unrecovered cases as right-censored at the fixed horizon, alongside the fraction never restored. Split the clock into detection, takeover, catch-up and validated return. Never calculate recovery solely among successes.

## 6. Find the limits and transfer the result

1. **How much overlap?** Use the 64 four-control graphs from the complete screen. Compare patterns with the same edge count, degree profile where possible, and shared message budget. Rotate roles. Compare a deliberate invitation after disagreement against always-on and private checks. Measure the first point where additional links spread error or exhaust time.
2. **Can Memoria learn it?** Compare flat search, fixed links, adaptive links and a practice-trained policy selecting whom to consult. Independently vary empty, preloaded frozen and preloaded plus practice memory. After each wave, pin the graph and ask fresh readers new questions. Track graph changes, lookup cost and performance on previously mastered tasks. Measure a learned policy against the best frozen alternative on new worlds. Separate learning during practice from recovery without learning during confirmation.
3. **Books and rooms.** Start with short independent source pairs and ambiguous names. Test direct recall, two-room joins, missing premises, contradictory editions and retractions. Scale from 1 to 1,000 to 10,000 books with fixed reader context. Measure bytes, indexing work, candidate visits, latency, answer and citations separately. A fast exact address does not establish constant-time discovery.
4. **Vinyl.** Use silent synthetic grooves, dropout, speed change, shifted camera and a wrong familiar record. Compare optical-only, stored score and hybrid tracking. Commit each predicted block before the simulated stylus reveals it. Measure lead time, on-time blocks, whole-stream fidelity including silence and time to reacquire. Define a task-specific binary success threshold before applying the same contrasts. Report audio quality separately.
5. **Federation and replacement.** Use the [Trefoil layouts](architecture.md) and matched alternatives. Transfer a frozen policy to new model families and a new physical placement. Repeat after every original worker is replaced. Include a cold start without the inherited graph and a replica carrying stale memory. Distinguish survival of useful knowledge from persistence of the same error.

Publish a separate result per workload and provider mix. Retain wins, harms, ties, inconclusive cases and failed runs. The intended end product is a conditional recommendation about **which controls, which connections and which fault environments** justify the expense.
