# Reusing the Cogitamus studies

[Lab guide](README.md) · [Go teaching controls](../teaching/) · [Go review API](../review/) · [Fari 4 rules](../review/policy.fari)

Use the public packages for the decision they actually tested. The caller owns evidence provenance, permissions, cost and deployment. A positive result on a synthetic instrument gives no authority to rewrite another mind's memory. Keep final observations for evaluation, separate from fitted data and the monitor used to choose a candidate.

The table follows the lab guide in order. Each link leads to the study or recorded result. Existing domain libraries stay available under `lab/`. The conversation programs still own their dialogue state and the original speech and training workflows remain reproducible.

| Evidence | Reusable behavior and boundary |
|---|---|
| [Frozen listener](lessons/README.md) | `teaching.Boundaries.Route` reconstructs the known additive family from four verified examples. The fixed rule tied the learned listener at 1,152/1,152. Reset returned to 384. |
| [Patch choice](patch/README.md) | `teaching.Coverage` asks about the field with most supported replies, then chooses the nearest behavior. Both scorers passed 2,048 cases, zero with exchanged answers. Identical fields erase the cue. |
| [One more observation](lessons/INTERACTION.md) | A single joint answer changes only doubly activated routes. `lab/probe` verifies the exchange. A substituted answer failed all 1,800 affected cases. |
| [Spoken digits](human/README.md) | Keep the `human` digit adapter separate from routing. Reusing two clips across three lessons isolates context, with no evidence for free speech. |
| [Conversation](talk/README.md) | `teaching.NewReader` checks all 65,536 address differences before lookup. `talk/mind.go` follows current edges after a move. The trained reader scans candidates. |
| [Collective](talk/COLLECTIVE.md) | `talk/collective.go` sends a missing edge with its origin and rejects cycles. The listener can answer after disconnect in the shared 20-world vocabulary. |
| [Physical devices](talk/DEVICES.md) | Reuse the signed fact exchange and check both endpoint roots. Keep human and synthetic audio traces separate. Two devices give no fleet scaling estimate. |
| [Unfamiliar names](talk/LANGUAGE.md) | `talk/language.go` preserves literal names, uncertainty, conflicts and retractions. The typed controls bypass recognition and cover a bounded grammar. |
| [Events](talk/EVENTS.md) | `talk/events.go` distinguishes intention from possession. Confirm ambiguous identity before a handoff. The speech panel documents remaining errors. |
| [Initiative](talk/INITIATIVE.md) | `talk/initiative.go` tracks outstanding questions and relevant replies. Preserve unrelated turns and the failed recognition example alongside 72 typed trials. |
| [Curiosity](talk/CURIOSITY.md) | `curiosity` ranks expected information under a question budget. More bits can resolve fewer plans. Frozen estimates failed after witness reversal. |
| [Adaptive curiosity](talk/ADAPTIVE.md) | `curiosity/selective.go` probes suspect roles after surprising answers. Compare against a simple recent window and count the cost on stable witnesses. |
| [Trust](talk/TRUST.md) | `trust` learns by topic from verified outcomes. `review.ShouldConsult` seeks a different origin on conflict or echo. Unreported copying can still fool it. |
| [Revision](talk/REVISION.md) | `revision` propagates affected dependencies to earlier recipients. Retract stale support even if another support preserves the conclusion. |
| [Investigation](talk/INVESTIGATION.md) | `investigation` keeps a third alternative live. `review.Supported` requires a posterior of at least 0.90 and two supports against the closest rival. Abstain otherwise. |
| [Calibration](talk/CALIBRATION.md) | `calibration` estimates changing reliability from unlabeled agreement. Repaired readers can regain trust. The independence assumption matters. |
| [Shared errors](talk/SHARED.md) | `shared` estimates dependence across exposures. Re-estimation drove most of the gain. Persistent common errors can remain invisible. |
| [Intervention](talk/INTERVENTION.md) | Screen first, then confirm on fresh targets. `review.Exposed` requires eight replicated reversals and at least three quarters repeating. Either setting could be wrong. |
| [Verification](talk/VERIFICATION.md) | `verification` spends at most two checks across eight stations and learns from paid observations. Check reliability and workload affect the return. |
| [Humility](talk/HUMILITY.md) | `verification/humility.go` asks if a hypothetical dissent would make a check useful. Only genuine replies update history. Copying defeats the check. |
| [Verifier holdout](talk/VERIFIER.md) | `review.Pair` starts a paired audit after five primary agreements. `Quarantine` also requires two conflicts in the last three pairs. Keep the stricter guarded comparator for false alarms. |
| [Test invention](talk/INVENTION.md) | `invention` branches on the first weighing. Conditional designs gained 1.64 points over fixed placements. An unrelated balance cannot identify the key. |
| [Instrument discovery](talk/DISCOVERY.md) | `discovery` fits eleven coefficients and sends weights to a new planner. Measure fresh probe accuracy separately from finding the key. Reversals break this model. |
| [Nonlinear structure](talk/STRUCTURE.md) | `structure` transfers a reversal rule with the weights. The same failed panel rose from 1,526 to 3,997 keys out of 4,096. Two conditions miss higher interactions. |
| [Recursive search](talk/RECURSIVE.md) | `recursive/learn` uses `review.Unresolved` above ten misses in 64 and `Accept` for four fewer mistakes on the same panel. Adaptive screened 63.35% fewer candidates at a 0.54 point cost. |
| [Teaching uncertainty](talk/UNCERTAINTY.md) | `uncertainty` sends the accepted stage's monitor count. Review on 96 independent examples and admit only with four fewer errors on a separate 32. Replication improved from 85.58% to 91.78%. A hidden or misleading count can miss a bad lesson. |
| [Skepticism](talk/SKEPTICISM.md) | `review.Allocate` ranks uncertainty before two checks. `History.Reverse` applies only to binary inversion. On replication the policy gained 4.92 points over random purchases with memory. Changing identities invalidated the history. |
| [Adaptive forgetting](forgetting/README.md) | `forgetting.Predict` compares a learned transition model with two memory controls. `review.LikelyDisagreement` applies the Fari majority threshold to the forecast. Static beliefs did better with stable sources. |
| [Cogitamus Base](base/README.md) | Transfer a signed retention model from simulated instruments to witness questions. Hidden reversals yielded 1.782 bits per question versus 1.417 using all prior replies. A four-answer window still scored higher. |
| [Autonomous curriculum](curriculum/README.md) | `base/curriculum` transmits a probability distribution across eight generations. Planning from scratch and pooling observations came within 0.00007 Brier points on two shared panels. Unrelated sensors made inheritance costly. |
| [Learning to learn](metalearn/README.md) | `base/metalearn` weights four rules using observed readings. The [paired strategy tests](metalearn/strategy.md) gained about 0.0005 Brier points over equal weights with the same practice. Keeping all evidence performed better in stable environments. |

## Open question

The [recency comparison](talk/skepticism-recency.json) led to [training and replay](forgetting/README.md) on simulated teachers. A fixed four-check window beat the first adaptive rule in both populations. The learned transitions improved on the four-check control under several kinds of change. The coding trial separately tests a bundle of policies. It cannot isolate a benefit from forgetting or establish a general expiration rule.

## Replay

Run these commands at the repository root. The checked-in pure Go output requires no Fari compiler for ordinary tests.

```sh
go run -mod=readonly ./lab/check
go test -race -mod=readonly ./teaching/... ./review/... ./lab/...
go vet -mod=readonly ./teaching/... ./review/... ./lab/...
```

[Teaching tests](../teaching/teaching_test.go) enumerate 432 worlds and all three joint offsets and check unsupported replies and ties. The archived patch report contains aggregate scores and a retry example, so the Go coverage tests use constructed probe masks. [Review tests](../review/review_test.go) compare generated rules with the original Go predicates. [Recorded decisions](../review/replay_test.go) cover 160 trust cases, inquiry and confirmation trials, accepted and rejected stages, withheld counts, 64 verifier shifts and 64 rounds of paid comparisons. These are decision checks only. The existing signed exchange tests separately exercise transport.

When changing the rules, install `faric`, run `go generate ./review` and inspect the source and generated diff together. The tests pin the Fari source digest. Compare full benchmarks against the archived results in [CI](../.github/workflows/check.yml) before interpreting any policy change.
