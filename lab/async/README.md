# Cogito tests a conversation on Go and Erlang/OTP

Does a flash coincide with a tone? A Fari actor receives measurements from text, a still image, video and audio, then waits for a seal. A small Cogito learns which event sequences are most likely to make the compiled actors disagree. The test runs both actors and compares **every reply**, including intermediate statuses, cancellations and late events.

**A decimal pattern revealed a compiler discrepancy.** A separate compiler review first flagged how Go emitted leading zeros. We then used that spelling in an equivalent version of the conversation, with identical source on both targets. Cogito selected a failing input on trial 7 of 36. A fixed boundary heuristic tied it. The search found a failing input for a suspected mismatch. The source variation and diagnosis came from the review.

## Replay it

Use Go 1.26+, Bash, `shasum`, Erlang/OTP 27+ and a sibling checkout of Fari with the async compiler and replay command. Set `FARI_ROOT` to the absolute path of another checkout to use it instead. From the Cogitamus root run

```sh
./lab/async/verify.sh
```

For one trace, [build the runners](build.sh) in an empty temporary directory and use the saved [seven events](decimal-trace.json) as a single line of input.

```sh
out=$(mktemp -d)
./lab/async/build.sh "$out"
"$out/clean" < lab/async/decimal-trace.json
"$out/decimal/clean" < lab/async/decimal-trace.json
"$out/control" < lab/async/decimal-trace.json
```

The two unmodified compilers should give `unclear` on both forms. The deliberately altered control should give `unclear` in Go and `mismatch` on OTP. The historical [pre-fix report](decimal-before.json) preserves the opposite disagreement in the decimal version. Compare it with [the repaired replies](decimal-after.json).

## What failed

The reference image has brightness 77. The video goes from 45 to 109, a flash in the second slot. Audio magnitudes are 2000 and 1000. At an inclusive threshold of 1000 both slots count as loud. The task requires exactly one loud slot, so the verdict must be `unclear`.

The equivalent source expresses `pcm1 >= 1000` as

```fari
let tone1 = match pcm1
    01000 -> true
    _     -> pcm1 > 1000
end
```

Fari interprets the pattern as decimal 1000. The old Go emitter copied `01000` into Go, where that spelling means octal 1000, or decimal 512. Go therefore counted just the first audio block and reported `mismatch`. The OTP actor read decimal 1000. The fix emits the parsed decimal value in Go. The original conversation used the inclusive comparison directly and agreed throughout this search.

## Search and controls

[Results](results.json) count traces with at least one unequal reply. Each strategy has 36 probes of nine events each. A probe number is one-based.

| Strategy | Original pair | Decimal pair before fix | First failure | OTP-only audio control |
| --- | ---: | ---: | ---: | ---: |
| Cogito | 0 | 8 | 7 | 8 |
| Cycle through all nine settings | 0 | 2 | 28 | 2 |
| Prioritize exact thresholds in uninterrupted windows | 0 | 8 | 7 | 8 |

1. **Practice.** Change only the OTP fixture's first video comparison from `>=` to `>`. Across 216 fresh runs, 12 traces differ. [Memoria](memoria/fari-async-light-v1) stores only counts of two settings and a measured disagreement bit. Each of 18 writer packets contains 12 observations. Traces, replies, model predictions and held-out outcomes stay outside the room.
2. **Fit.** The [Cogitamus curiosity learner](../curiosity/policy.go) updates a Beta(1,1) prior for each cell. Rows give the distance to the nearest light or audio threshold (exact, one unit away, farther). Columns describe delivery (noisy, ordered, interrupted). The two highest cells each had six differences in 24 attempts, yielding a posterior mean of 7/26. The model sees neither the affected lane nor the slot number.
3. **Freeze.** [Generate](traces.go) 324 held-out candidates with 36 fresh lane interleavings, epochs and image references. [Rank](search.go) before the evaluation actors reply. The [Fari comparison](../../base/decision/prefer.fari) preserves input order on ties. Noisy windows include stale epochs, gaps, duplicates or invalid measurements. Interrupted windows receive an early seal or cancellation. The three plans overlap, covering 64 unique held-out traces in total.
4. **Test.** Run the original and the equivalent decimal pair. For a separate positive control change only OTP's second audio comparison from `>=` to `>`. Control mismatches confirm sensitivity to the altered comparator. The model and fixed boundary heuristic choose the same trials here. All eight failing Cogito traces illustrate a single issue.
5. **Reduce.** Keep the prefix through the first differing reply. Replay shorter sequences on fresh actors, deleting one earlier event at a time while preserving the triggering event and both replies. The example needs 15 extra replay trials to reach a seven-event witness with no further single deletion possible. This cost is separate from the search budget.

The [bench](bench/main.go) requires one valid reply per event from both hosts. Process errors, malformed output, missing replies and non-reproducible differences fail the run. A clean divergence prints a report with `clean.witness.trace` and exits nonzero. These probes test the supplied event order and measured features. They do not establish equivalence for all schedules, raw media decoders or timing races.

After scoring, the verifier runs a separate regression check on all 324 held-out traces. Every reply must agree across both source spellings and both backends. These extra replays never enter training or the budgeted search.

Run `go test ./lab/async/...` for the offline model, corpus, harness and reduction tests. The full verification above rebuilds and runs the actors.
