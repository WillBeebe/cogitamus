# Recursive neighborhood reader

This optional Cogitamus Base reader uses the shared [Memoria Go engine and Fari policy](https://github.com/WillBeebe/memoria/tree/510eec8c8a2b114a2f76bf39223594ae9f7af8dc/neighborhood). Each neighborhood predicts the behavior of its peer. Each higher level predicts the number of child reports. An isolated report can request corroboration in another district. The eight groups in a district distribute those questions across four other districts.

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
