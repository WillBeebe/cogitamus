# Memoria evidence for the living vocabulary study

The room `living-pool-v1` records aggregate counters for the designated training fixture. Each observation has two inputs from 0 through 2 and one measured binary outcome. Each group of twelve observations contributes one writer packet. A complete batch is required. Keep forecasts, held-out examples and validation results outside this room.

`Save(exe, pool, events)` creates an initial snapshot in a fresh local room through the [Cogitamus board API](../../../base/memoria/events.go) and the native Memoria publisher. It checks the receipt, rereads the saved board, and verifies all counts against the supplied observations. Use a trusted executable and a fresh working pool. A second publication to an existing room fails.

`Verify(pool, pin, events)` uses the Go board reader offline. The only on-disk input it needs is `<pool>/living-pool-v1/<pin>.json`. It recomputes the expected initial pin for the supplied counts and checks the immutable snapshot. Keep the writer registry and mutable current pointer in the private working pool. The pin binds aggregate counts, which are invariant under event reordering. The caller remains responsible for the event definitions, training split and provenance.

## Reproduce the publisher check

Run the following from the Cogitamus repository root. The first command checks a twelve-event synthetic protocol fixture. The fixture does not contribute to the study. The optional native test needs a sibling [Memoria checkout](https://github.com/WillBeebe/memoria) containing `cmd/memoria`. The tested native publisher was revision `34139b8bc2d1`, with the same `shared.fari` schema as the reader.

~~~sh
go test -count=1 ./lab/living/evidence
work="$(mktemp -d)"
go -C ../memoria build -trimpath -o "$work/memoria" ./cmd/memoria
MEMORIA="$work/memoria" go test -count=1 -race -v ./lab/living/evidence
~~~

The native test publishes in a temporary directory and checks for an exact match with the saved fixture pin. The tests also reject missing or damaged evidence, incomplete contributions and accidentally repeated publication.

## Pinned observations

[Training](training.go) starts separate pools for dialogue, routing and captions, using seeds 121, 122 and 123. Each source supplies 36 messages. The source is X, the twelve-turn block is Y and the measured bit records whether the shared gated codec beat direct adaptive packing in payload bytes on that message. Both decoders must agree with the original. The first blocks recorded 8, 11 and 10 wins respectively. The second and third each recorded 12 per source, giving 101 of 108 wins overall. These observations check encoding on a small repetitive fixture. They do not establish that forecasting is responsible for the wins.

The [initial board](snapshots/living-pool-v1/fd1cdf8e448b461fe15889eaa726ab337aba2ad5c7aa662a3c00c2bc969d9273.json) was published locally by the native CLI. Tests regenerate the observations and verify the pin without a writer. Recreate it from the repository root with the executable built above.

~~~sh
go test -count=1 -run TestTrainingSnapshot ./lab/living/evidence
MEMORIA="$work/memoria" go run ./lab/living/cmd/board "$work/pool"
~~~

Evaluation starts with empty tables and separate seeds. Neither replay consumes this board. No held-out evaluation windows, predicted outcomes, or media enter this room.
