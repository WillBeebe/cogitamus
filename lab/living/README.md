# Living vocabulary experiments

The [production defaults and scheduler](../../base/channels/README.md) and [engineering handoff](../../base/channels/SWARM.md) follow these experiments. The historical results below describe the earlier replay.

**[Eight streams, one 200,000-slot pool](POOL.md)** compares seven codecs with the same eight sources. It measures where the capacity goes, what survives a topic change and when packets miss 11 ms. [Aggregate measurements](results) include both the reproducible literal text representation and a control using the earlier million-entry dictionary. Source recordings and private tokenizer weights stay outside this repository.

| Offline notes | Question |
| --- | --- |
| [Media history](MEDIA-HISTORY.md) | What improved with more spectral bins, and where did restoration and picture transfer fail? |
| [Text history](TEXT-HISTORY.md) | How did occurrence thresholds, dictionary size, cache eviction and packet sizing interact? |
| [New pool study](POOL.md) | Can eight specialists share temporary addresses and preserve every observation? |
| [Memoria training board](evidence/README.md) | How do we verify the separate seeded observations offline? |

## First experiment with synchronized text

A million addresses need not have permanent meanings. This experiment uses the first 934,464 addresses for a shared literal dictionary and lets both peers independently repurpose the last 65,536. Each new phrase contains two to eight immutable IDs. It becomes usable only after both peers have consumed the entire window. A disappearing phrase can be spelled out again. Bare temporary IDs are never durable references.

### Try it

From the repository root with Go 1.26 or newer, run the following.

~~~sh
go test -race -count=1 ./lab/living/...
go run ./lab/living/cmd/trace
~~~

The example starts with the four IDs of a short literal phrase. On the next turn the sender emits one learned ID. A deterministic sequence of unrelated observations forces eviction. The receiver then sees the original four IDs, followed by a new learned ID. All expansions must reproduce the original sequence. The demonstration works without the original training text or its learned tokenizer.

### What is being learned

In the [engine](engine), a four-way set-associative table scores phrases by recent use, saved IDs, previous hits and a Cogitamus forecast. When a phrase leaves, the mind learns one bit describing whether that entry had been reused. The five forecasts are for lengths 2, 3, 4, 6 and 8. The compiled Fari preference rule resolves eviction ties. This measures reuse, not the semantic quality of the text.

Each window takes a minimum-ID path through known phrases. Packet packing independently chooses the best fitting prefix and encoding among [15 layouts](packet), or uses the original eight 20-bit IDs per Fari word. The [Nexum harness](transport) signs and verifies JSON locally. Every window carries a consistency check. It is separate from authentication. Pin the exact profile and dictionary, keep streams isolated, respect the final seal, and reset or replay after any loss. There is no network or deployment here.

### Earlier text measurements

On a private Apple M4 replay of 546 project files, six encoders used the same 1,145 window boundaries and payload ceilings from 512 to 4,096 bytes. The combined method used 1,869,389 signed bytes versus 4,371,554 for fixed million-by-eight. Its local p95 was 5.08 ms versus 2.77 ms. All expansions were exact. Packet packing and phrase reuse supplied most of the savings. Learned eviction saved 1.03% over simple recency and 0.37% over retaining the same score without forecasts. Random ASCII sometimes grew. The unguarded sizing controller also missed a deadline during an abrupt switch to dense Unicode.

Those historical measurements used the previous private tokenizer, a Python sizing controller and Nexum v3.8.0. This Go harness uses the repository's pinned Nexum version. The private vocabulary and corpus are intentionally excluded. Tests cover the mechanisms, including malformed packets, ordering, expiration, mismatched observations and sender/receiver agreement. The observed timing excludes input buffering, cold start and network transit and does not imply a real-time guarantee.
