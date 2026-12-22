# Memoria transport for the vinyl graph

The organizer supplies an ordered sequence of up to 4,096 unsigned 40-bit
words. The store imposes no musical categories. `Save` creates an empty
temporary pool, runs the native Memoria publisher once per word, verifies
each receipt and snapshot, and removes the pool after packaging the result.
The compact JSON bundle contains a version and an ordered list of room pins
and native snapshots. Keep the SHA-256 pin for the whole bundle separately.
That pin binds both the order and the length of the graph.

Each room uses nine cells on the Memoria board. Eight hold consecutive
five-bit levels, least significant first. The last holds the zero-based room
index modulo 32. Each cell records the results of comparing its level against
thresholds 0 through 31. Exactly as many comparisons succeed as the value of
the level. The room name also binds its full index.

Each five-byte payload costs 288 binary events, 24 writer packets and about
390 bytes of JSON. These counts encode the organizer's choices. They provide
no independent evidence about the song. The three-word native fixture uses
1,200 bytes including the bundle header. The reader caps input at 2 MiB.

`Load` needs only the bytes and the trusted pin. It checks the canonical JSON,
all nine cells and the native snapshot pins reconstructed by
`memoria.PinEvents`. This permits offline replay after the publisher and its
pool are gone. The graph reader is responsible for validating the decoded
words as a graph.

Run from the Cogitamus root. The second command publishes twice into fresh
pools and compares both results byte for byte with the offline fixture.

```sh
go test ./lab/vinyl/induction/store
MEMORIA=/path/to/memoria go test -count=1 ./lab/vinyl/induction/store
```
