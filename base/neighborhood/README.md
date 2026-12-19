# Recursive neighborhood reader

This optional Cogitamus Base reader uses the shared [Memoria Go engine and Fari policy](https://github.com/WillBeebe/memoria/tree/dd96db84655a56b60fb07844bbfc9f000d085b25/neighborhood). Each neighborhood predicts the behavior of its peer. Each higher level predicts the number of child reports. An isolated report can request corroboration in another district. The eight groups in a district distribute those questions across four other districts.

## Try the pinned room

From the Cogitamus repository root with Go 1.26 or later, run the tests and three constructed examples. The module dependency contains the learned room. The example verifies its digest before evaluation.

```sh
go test -race ./base/neighborhood/...
go run -mod=readonly ./base/neighborhood/example "$(go list -m -f '{{.Dir}}' github.com/WillBeebe/memoria)/neighborhood/results/room.json"
```

The first window reproduces observer 22’s schedule check about neighborhood 23. The next has one isolated slowdown. The third sends 64 scattered slowdowns through the same reader in reverse address order. Only the third window wakes the root. These are integration checks. See the [paired evaluation](https://fari.fyi/memoria/neighborhood.html) for held-out outcomes.

## Use in an event loop

Load the model with Memoria’s `neighborhood.Load` and pass it to `New`. Give each ordered stream a separate reader. Serialize calls. `Begin` opens a positive, increasing tick. `Offer` collects 1,024 late-node counts between 0 and 16 in any order. Identical duplicates have no effect. A disagreement invalidates the entire window. `Resolve` can be retried when missing reports arrive. Use `Abandon` to drop a partial or disputed tick explicitly.

The [receipt rules](receipt.fari) also check whether a schedule reply is current and refers to the correct subject. A missing reply cannot explain a surprise. `Result.Root()` recommends investigation. The caller controls any action. Forwarding decisions, missing windows and evaluation data never update the room.

The thresholds were learned on a synthetic landscape. A legitimate schedule can mask an unrelated failure. Measure false alarms and misses on the target workload before using this policy for operations. No live mesh behavior changes on installation.

## Learn and reuse distant contacts

[Compare the strategies](https://fari.fyi/memoria/partners.html) or run the optional second example. It reads two separate snapshots. The first supplies the calibration. The second contains group-specific practice counts after 10,000 windows. In this constructed case group 0 starts by asking group 42. After two negative replies it selects group 72. No file is updated.

```sh
root=$(go list -m -f '{{.Dir}}' github.com/WillBeebe/memoria)
go run ./base/neighborhood/example "$root/neighborhood/results/room.json" "$root/neighborhood/partners/results/seed0.json"
```

For adaptive routing, create a [partners.Reader](https://github.com/WillBeebe/memoria/tree/dd96db84655a56b60fb07844bbfc9f000d085b25/neighborhood/partners) with `partners.New` or `partners.Load` and pass it to `NewAdaptive` with the same model. Keep exclusive ownership on one event loop. Choose `partners.Bounded` to try familiar contacts in a short pass, `partners.Periodic` for regular retries or `partners.Never` to explore without an archive. The bounded strategy led on overall new detections in the follow-up. Periodic retries reconnected faster on both returns.

Use `Begin` and `Offer` as above. Finish each complete window exactly once. Use `Resolve` for predictions and all held-out evaluations. Only `Practice` updates contact evidence and it requires an adaptive reader. The caller must supply resolved practice observations. Save the memory between windows, keep its digest separately and pass the same strategy to `Load` on restart. Resume with increasing ticks after the saved practice window. The default `New` still uses fixed four-district routing.

## Let each group set the retry interval

Pass a reader created with `partners.Responsive` to `NewAdaptive` to let failed passes and verified reappearances change the local retry interval. Use `memory.Preference(group)` to inspect score and search counts. An inactive group spends nothing. The optional `partners.ResponsiveCouncil` also lets a second specialist challenge the first archive choice. Both use the same one-question budget and the same event loop. Reopen saved rooms with the original strategy.

In the [paired follow-up](https://github.com/WillBeebe/memoria/blob/3cef88b488bcf5f33f4fba8182510cbd6d1489ed/neighborhood/partners/balance.md) responsive solo detected 5,965 of 12,800 simulated incidents. Adding the specialist detected 5,891 and fixed spacing detected 5,864. The gain came from the shuffled regions. Fixed spacing did better in the repeating regions. Use the single learner first for similar workloads, then measure both modes against local traffic. The [Nectere experiment](https://github.com/WillBeebe/nectere/tree/main/experiments/consilium) runs the specialists in two local swarms. This package can evaluate the same rules directly.

## Invite a second strategist only when useful

With the same `NewAdaptive` API, choose `partners.CachedCouncil` to retain the responsive council order with at most one consultation per pass. The optional `partners.LearnedCouncil` scores the first reply, while `partners.ConfirmedCouncil` waits for the recommended peer to earn full confidence or lose the contact. Resume delayed rooms with the same mode. Before a search, `mem.Advice(group)` returns the pending decision and a copy of its history. No consultation is needed when `Consult` is false. In this package, advice is computed locally. Only a complete practice window charges the evidence counters.

In [the held-out study](https://github.com/WillBeebe/memoria/tree/41869147be37b64b36902f53be72e510305538f0/neighborhood/partners/results), caching preserved every route of the always-consult strategy. The learned rules spent fewer consultations but neither consistently beat both endpoints. The [runtime exercise](https://github.com/WillBeebe/nectere/tree/main/experiments/consilium) measures actual conversations separately.
