# From a fixed text dictionary to a living vocabulary

These are historical text measurements from December 22, 2026 on an Apple M4 running arm64 macOS. They cover three different decisions. How many text patterns deserve an address? Which patterns should remain available during a conversation? How should a sender represent them within a packet?

**The clearest gain came from reusing local phrases and changing how packets encode them.** Together these reduced signed bytes by 57.24% over fixed million-by-eight in the matched replay. The learned eviction forecast contributed a further 0.37% relative to the same retention score without forecasting. The fixed encoder was faster.

## A larger alphabet needs a dictionary

The experimental reader preserved all 64 earlier spellings and round-tripped one million distinct addresses. Eight ordered positions allow 10⁴⁸ combinations. In the fixed format, every group of eight occupies 20 bytes. Each nonempty frame carries a two-byte count and at most 816 positions. Padding means even one position takes 22 bytes. Increasing capacity alone teaches neither vocabulary nor grammar.

Training used 149 project documents totaling 2,729,660 UTF-8 bytes. The first evaluation used 125 other documents totaling 451,246 bytes. It later served as a development set. Whole-file duplicates were removed, though shorter passages and boilerplate may recur.

### Learning subwords

Byte-pair encoding (BPE) starts with all 256 byte values. A merge must meet the specified training count. With a minimum of three, requested capacities from 32,768 to two million all stopped at 20,002 entries. Zero and one yielded identical dictionaries. A positive fractional count below one admits every observed candidate. A relative frequency also requires a denominator.

| Minimum merge count | Entries learned | Positions sent | Packed bytes | Peak MiB | Encode p95 ms |
| --- | --- | --- | --- | --- | --- |
| 1 | 38,040 | 111,773 | 280,982 | 57.6 | 0.212 |
| 3 | 20,002 | 116,200 | 292,068 | 43.7 | 0.209 |
| 10 | 9,884 | 125,398 | 315,150 | 34.7 | 0.212 |
| 100 | 2,323 | 169,577 | 425,614 | 27.8 | 0.225 |
| 1,000 | 551 | 254,461 | 638,032 | 26.8 | 0.245 |
| 100,000 | 256 | 451,246 | 1,130,558 | 26.6 | 0.257 |
| 1,000,000 | 256 | 451,246 | 1,130,558 | 26.6 | 0.283 |

### Learning phrases

The second experiment froze a 16,384-entry BPE base trained with a minimum of three. It counted sequences of two to seven base pieces within each document, including spaces and punctuation. The encoder chose a segmentation with the fewest positions. The threshold below applies only to these sequences. Total entries include the frozen base.

| Minimum phrase count | Total entries | File MB | Peak MiB | Load ms | Encode p95 ms | Packed bytes |
| --- | --- | --- | --- | --- | --- | --- |
| 1, capped at one million | 1,000,000 | 8.811 | 60.0 | 32.51 | 0.366 | 168,726 |
| 2 | 465,137 | 4.978 | 51.0 | 28.05 | 0.328 | 188,000 |
| 3 | 168,900 | 1.901 | 43.2 | 16.84 | 0.305 | 202,988 |
| 5 | 84,714 | 1.127 | 41.1 | 14.19 | 0.284 | 218,918 |
| 10 | 44,521 | 0.760 | 40.5 | 11.75 | 0.286 | 233,634 |
| 100 | 17,854 | 0.514 | 40.5 | 10.64 | 0.268 | 266,928 |
| 1,000 | 16,490 | 0.503 | 41.2 | 11.73 | 0.280 | 285,902 |
| 10,000 | 16,384 | 0.502 | 40.4 | 18.20 | 0.242 | 297,512 |

The most common sequence appeared 9,974 times. At a minimum of 1,000 only 106 extra phrases survived. At one million entries, 534,863 slots represented sequences seen once. These accounted for 10,483 of 66,885 positions sent. Rare entries can retain training text. Frequency thresholds alone cannot guarantee privacy.

The old 512-entry literal preview used 322,418 positions. Training and representation both changed. Half a million entries used 72,727 positions. Expanding from one to two million saved only 734 more positions, required 21 bits each and raised peak memory to 84.2 MiB. Projected bytes without framing rose from 167,241 to 173,701. The fixed 20-bit format cannot carry that wider profile.

The tables show payloads with shared dictionaries, before signing. At the measured savings rates, sending the extra 6.91 MB for the largest dictionary over the minimum-three version would take roughly 83–91 MB of input to recover. Peak memory covers the loading process, including language runtimes. A compact native index reduced the million-entry peak from 192.2 to 60.0 MiB and load time from 370.11 to 32.51 ms. The implementations agreed across 13 dictionary sizes.

## Timing and choosing among frozen profiles

The tables above used 180 sampled windows of 1,024 characters, repeated three times on a warm encoder. A separate test included packing on 50 potentially overlapping samples at each length. It excluded source buffering, loading, learning, signing and delivery.

| Characters | Encode and pack p95 ms | Calls over 11 ms |
| --- | --- | --- |
| 1,024 | 0.371 | 0 of 50 |
| 8,192 | 2.365 | 0 of 50 |
| 16,384 | 4.666 | 0 of 50 |
| 32,768 | 11.261 | 3 of 50 |
| 49,152 | 12.595 | 50 of 50 |
| 131,072 | 34.722 | 50 of 50 |

With the dictionaries frozen, all seven profiles reconstructed 454 new Go and Python files exactly. On 2,348,951 input bytes the million-entry profile used 1,584,530 bytes. BPE at minimum three used 2,180,830. Summing the median of five warm encodes per file gave 627.73 and 518.36 ms respectively.

Choosing a whole dictionary for each file imposed an exploration cost. An equal-weight score combined relative bytes and time per document. Across 100 shuffled orders of the first evaluation set, the median penalty against the best fixed choice fell from 11.45% with twelve choices to 0.64% with two. On the new code, seven choices trailed by 0.69%.

A separate Cogitamus controller saw one bit after each choice indicating whether both budgets were met. With limits of 60% of input bytes and 0.3 microseconds per input byte, it succeeded on 103 of 454 files against 109 for fixed one million. At 80% and the same time limit both reached 374. Stable traffic gave little reason to switch whole dictionaries.

## Learning within a signed stream

The next experiment kept 934,464 static entries and reused the highest 65,536 addresses for temporary phrases. Each endpoint maintained a 3 MiB table of four-way sets alongside the full frozen index. Entries held two, three, four, six or eight static positions. A phrase could first be reused in a later window. Both peers independently learned from completed windows, avoiding a separate definition list.

On eviction, Cogitamus observed whether the phrase had been used again. It forecast reuse by length class. Retention also considered recency, prior hits and positions saved. The sender separately tried fifteen packet layouts, choosing the longest prefix that fit and then the shortest representation. These layouts require agreement between peers.

The new test used 546 files totaling 3,862,471 bytes across two Go collections, Fari source and Markdown. No complete file matched the preceding 728 inputs. The initial test with four independent cold vocabulary states saved 37.63% of signed bytes across 3,773 windows of up to 1,024 characters. Its p95 was 1.24 ms and maximum 2.09 ms. Later tests reused this material.

### Matched windows and payload ceilings

One continuous state spanned four collections. All six methods received the same 1,145 windows. The payload ceiling cycled through 512, 1,024, 2,048, 4,096, 2,048 and 1,024 bytes. Additional packets within each window kept its ceiling. Execution order varied randomly. Only the combined forecast method paid for the shared sizing preview.

| Method | Signed bytes | Packets | Positions | p95 ms | Maximum ms |
| --- | --- | --- | --- | --- | --- |
| Fixed million-by-eight | 4,371,554 | 2,333 | 936,633 | 2.77 | 3.63 |
| Dynamic packets alone | 2,850,635 | 1,632 | 936,633 | 2.75 | 3.31 |
| Live phrases with fixed packing | 2,354,747 | 1,453 | 471,624 | 4.05 | 5.05 |
| Both with Cogitamus forecasts | 1,869,389 | 1,207 | 471,624 | 5.08 | 6.38 |
| Both with recency alone | 1,888,897 | 1,209 | 477,943 | 3.51 | 5.16 |
| Both with retention score excluding forecasts | 1,876,370 | 1,210 | 476,398 | 3.56 | 4.52 |

The combined encoder fit 1,083 windows into one packet. It matched 150,682 live phrases and replaced slots 2,628,108 times. The unsigned inner payload totaled 939,224 bytes. Signed totals include Nexum v3.8.0 JSON, base64, metadata and seals. The outer packet can exceed the inner ceiling. The learned policy saved 1.03% over recency alone. Turnover demonstrates short-term reuse and says little about durable meaning.

### Boundaries and failure cases

- **Abrupt changes.** Dense Unicode caused a 29.09 ms outlier with feedback alone. A guard limited the preview to 4,096 UTF-8 bytes and cut an oversized token sequence at a complete character boundary. Six repeats of the same challenge had zero misses across 1,167 windows, with a maximum of 5.59 ms rounded up.
- **Large batches.** Without the guard, 16,384-character windows exceeded 11 ms on 94 of 96 calls at a constant ceiling and all 96 at changing ceilings. The earlier encode-only limits cannot be transferred to a signed learning loop.
- **Changing packet sizes.** Changing the ceiling after every packet saved bytes but exposed methods to different ceilings on the same text. With a constant 4,096-byte ceiling both methods sent 984 packets despite different byte totals. Fewer bytes need not mean fewer packets.
- **Unpredictable input.** On 65,536 bytes of seeded random ASCII, combined coding sent 139,147 signed bytes against 137,526 with dynamic packets alone. Neither study included a general-purpose compression baseline.
- **State loss.** Both peers must agree on the starting vocabulary, profile, sequence and updates. Gaps require retransmission or coordinated reset. Temporary addresses expire. Keep unrelated conversations separate to limit disclosure through learned patterns or lengths.

The signed replay timed tokenization, encoding, packing, JSON conversion, signing, verification, decoding, both updates, exact UTF-8 checks and periodic seals. Signed segments rotated every 64 packets while vocabulary state persisted. The local sender and verifier shared a process and read-only index. These runs used Python 3.13.11, tokenizers 0.23.3 and Go 1.27.4. Cold load, input accumulation, dictionary and identity exchange, encryption, sockets, network delays, retries and application inference were outside the timer. The observed 11 ms results are local measurements with no hard deadline guarantee.
