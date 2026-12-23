# Per-packet glyph coding

The packet layer takes numeric IDs and returns numeric IDs. It needs no past packets or external remap table. The vocabulary layer still needs matching definitions at each end. The caller supplies each inner byte budget after subtracting the outer envelope, sequence and integrity fields. This lab accepts 22–2,048 inner bytes. A peer must agree to the experimental format before receiving dynamic packets.

## Choosing an encoder

For each prefix up to 4,095 IDs, the encoder tracks the exact bit cost of 15 layouts in one scan. It takes the longest prefix fitting the budget, then the fewest bits, then the lowest mode number on a tie. Only the winning layout is materialized. All prefix costs are nondecreasing. This is a greedy packet choice. It does not optimize boundaries over future packets or predict network capacity.

The raw 20-bit candidate guarantees that any prefix the previous fixed codec can fit also fits dynamically. This comparison holds for the same prefix and inner budget. External framing, vocabulary changes and CPU cost must be counted separately.

## Byte layout

The first two bytes contain a big-endian 4-bit mode and 12-bit nonzero count. Content follows most significant bit first, with zero padding through the last byte. An empty input produces no packet. All IDs must be in 0 through 999,999. The previous fixed count fits in 12 bits so the high four bits remain zero. Dynamic layouts are an opt-in alternative encoding of the same IDs.

| Mode | Name | Body |
| ---: | --- | --- |
| 0 | fixed8 | Original groups of eight 20-bit IDs in 20-byte Fari million.Word blocks. Pad the last block with zero IDs. |
| 1 | raw20 | Exactly 20 bits per ID. |
| 2–7 | low8 through low18 | Try widths k of 8, 10, 12, 14, 16 and 18. Below 2^k emit 0 and k bits. Otherwise emit 1 and 20 bits. |
| 8–10 | mixed12, mixed14, mixed16 | Use the prefix table below with k of 12, 14 or 16. |
| 11–13 | repeat128-12, repeat128-14, repeat128-16 | Emit 0 and a 7-bit backward distance minus one for a match. Otherwise emit 1 and the corresponding mixed literal. |
| 14 | repeat512-14 | As above, with 9 bits of distance minus one and mixed14 literals. |
| 15 | range | Send the smallest ID in 20 bits and the bit length of the maximum minus the minimum in 5 bits. All offsets from the minimum use that width. A constant packet has width zero. |

| ID range, in decision order | Mixed literal encoding |
| --- | --- |
| 0–1,023 | 00 and the low 10 bits |
| 1,024–16,383 | 01 and the low 14 bits |
| 16,384–262,143 | 10 and the low 18 bits |
| Final 2^k IDs below one million | 110 and 999,999 minus the ID in k bits |
| All other IDs | 111 and all 20 bits |

Repeat modes index earlier IDs in this packet only. A 4,096-entry scratch table tracks the most recent position in each bucket. The encoder checks ID equality on every match. A collision can lose a coding opportunity. The decoder only needs the previous output ID at the transmitted distance. It checks distance, bounds, exceptions, length and padding. This packet layer cannot detect all transmission errors, enforce stream order or verify mapping identity. Those responsibilities belong to the outer frame and session.

## Tests

Run from the repository root with Go 1.26 or later.

~~~sh
GOWORK=off GOPROXY=off go test -count=1 -v ./lab/living/packet
GOWORK=off GOPROXY=off go test -run '^$' -bench . -benchmem ./lab/living/packet
~~~

The benchmark measures one inner encode and decode on a synthetic stream. It excludes vocabulary lookup, transport, text conversion and network operations.
