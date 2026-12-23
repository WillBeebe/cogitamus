# Eight streams sharing 200,000 temporary glyphs

December 22, 2026 · Local replay on an Apple M4 · Go 1.27.4 · FFmpeg 8.1

**The common pool reduced byte count, mainly because video borrowed most of it.** With the million-entry text dictionary, unrestricted sharing saved 15.94% of signed bytes relative to fixed 1M × 8. Compared with eight separate 25,000-slot tables it saved 2.75%. Of the eight sources only video sent a smaller payload than it did with its own quota. Requiring evidence of repetition protected more of the conversation and greatly reduced replacements. No method kept every packet under 11 ms in this run.

Eight positions with one million choices each give 10⁴⁸ ordered words. That is capacity. The trial measured exact reuse of patterns, without assigning a unique sentence or meaning to each word. Independent Cogitamus minds estimated phrase reuse for eight known source types. A supplied source label selected the expert. The experiment did not learn how to identify the source or combine semantic interpretations.

## What happened to the conversation?

After the first tenth of the packets, the unrestricted pool held 14,611 music dialogue entries. At 90% only 177 remained allocated to dialogue. The gated pool still had 3,087. The closing discussion rebuilt both vocabularies. These are occupancy counts, so they cannot identify which individual phrases survived.

| Packets processed | Dialogue | Routing | Video | Gated dialogue | Gated routing | Gated video |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 10% | 14,611 | 24,130 | 68,925 | 5,331 | 2,996 | 6,517 |
| 50% | 352 | 1,302 | 193,176 | 5,115 | 5,655 | 78,695 |
| 90% | 177 | 188 | 185,382 | 3,087 | 3,859 | 149,620 |
| 100% | 17,766 | 186 | 151,791 | 7,125 | 3,697 | 148,157 |

At its peak, video occupied 194,679 of 200,000 unrestricted slots. With the repeat gate its peak was 151,765. Total evictions fell from 6,010,015 to 62,342 with the gate. The gated version still sent 336,977 phrase references against 340,191 unrestricted. It occupied 172,702 slots at the end. Skipping many first sightings left some capacity unused.

## Matched comparisons

All seven profiles saw the same 12,932 windows in each run. Each window occupied one signed Nexum packet. Every sender and receiver recovered every input ID under every profile. The tables count the actual serialized signed packets and all 203 seals. One-time pool setup is reported separately in the data. Times are elapsed milliseconds, including rare stalls.

### Full million-entry text control

The earlier local dictionary encoded 360,560 UTF-8 bytes as 87,589 IDs. The original text decoded byte-for-byte in all 3,600 messages. A length field and zero padding completed each message to eight positions. Including media, the resulting replay carried 1,598,808 source IDs per profile. This run used reverse profile order. [Complete aggregate measurements](results/million.jsonl) include timing per source, every occupancy checkpoint and reuse counts.

| Profile | Payload bytes | Signed bytes | p95 ms | p99 ms | Max ms | Over 11 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Fixed 1M × 8 | 4,183,028 | 12,197,164 | 1.18 | 2.97 | 130.39 | 18 |
| Adaptive packing | 3,500,096 | 11,280,619 | 2.50 | 7.65 | 440.10 | 70 |
| Equal | 2,943,891 | 10,543,142 | 11.45 | 20.44 | 145.44 | 697 |
| Shared | 2,726,305 | 10,253,376 | 9.65 | 13.88 | 306.93 | 369 |
| Shared gated | 2,871,244 | 10,446,595 | 2.68 | 4.54 | 102.48 | 13 |
| Equal gated | 2,934,268 | 10,529,940 | 3.29 | 5.68 | 144.11 | 13 |
| Shared gated without forecasts | 2,872,634 | 10,448,472 | 3.16 | 5.90 | 104.51 | 31 |

The shared gated version saved 14.35% of signed bytes over fixed encoding and 0.79% over equal gated. Disabling its forecasts cost 1,390 payload bytes, a 0.048% difference. The corresponding signed difference was 0.018%. Most of the gain came from packing, repeated patterns and allocation. This small forecast effect is specific to the gated policy.

| Source | Windows | Packed only, bytes | Equal, bytes | Shared, bytes | Shared gated, bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| Music dialogue | 1,200 | 75,727 | 34,725 | 36,917 | 37,830 |
| Machine routing | 1,200 | 113,628 | 42,337 | 44,546 | 45,738 |
| Captions | 1,200 | 74,292 | 43,148 | 44,286 | 45,837 |
| Spectral audio | 3,446 | 116,209 | 116,061 | 116,084 | 116,165 |
| Noise indicators | 3,446 | 109,462 | 104,744 | 105,199 | 105,364 |
| Video tiles | 1,200 | 2,885,809 | 2,493,296 | 2,263,541 | 2,408,410 |
| Motion | 1,200 | 38,506 | 37,483 | 37,505 | 38,221 |
| Still frames | 40 | 86,463 | 72,097 | 78,227 | 73,679 |

These are payload bytes so that signature and seal costs do not distort source attribution. Video saved 229,755 bytes by borrowing. The other seven gave back 12,169 bytes in total. Spectral audio had almost no reusable exact phrases at this precision. No audio restoration, visual quality or information about musical history was scored here.

### Literal text with the same recordings

The public text fixture uses UTF-8 bytes with padding ID 256. It gives the same source text a much smaller active alphabet and many more positions. This run used forward profile order and 1,866,904 IDs. [Full literal results](results/literal.jsonl) are included for comparison.

| Profile | Payload bytes | Signed bytes | p95 ms | p99 ms | Max ms | Over 11 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Fixed 1M × 8 | 4,853,268 | 13,092,074 | 0.43 | 0.83 | 8.01 | 0 |
| Adaptive packing | 3,671,052 | 11,508,118 | 0.55 | 0.63 | 1.41 | 0 |
| Equal | 2,991,100 | 10,606,266 | 4.56 | 6.45 | 43.36 | 3 |
| Shared | 2,790,385 | 10,336,951 | 6.69 | 9.04 | 170.50 | 35 |
| Shared gated | 2,935,166 | 10,530,587 | 2.58 | 5.69 | 178.23 | 53 |
| Equal gated | 2,983,475 | 10,595,386 | 2.36 | 3.57 | 56.97 | 13 |
| Shared gated without forecasts | 2,936,764 | 10,532,745 | 2.30 | 3.19 | 69.88 | 5 |

Unrestricted sharing saved 21.04% of signed bytes over the fixed control and 2.54% over equal allocations. Video peaked at 193,398 slots. Here the shared gate reduced p95 but missed the deadline more often than unrestricted sharing. The legacy text-only experiment used different window sizes and a different carrier. Its larger savings cannot be extrapolated to media.

## Mechanics

1. The [fixture](fixture/README.md) mixes three seeded text streams with five [media measurements](senses/README.md). Dialogue changes topics and returns after a gap. Routing messages carry source, destination, track, timing and events such as retries and handoffs. Model selection and explicit priority are future tests. Captions are synthetic. Media comes from the first 20 seconds each of two prior performances. A used the first 960 × 540 picture and first audio track of a local comparison copy, re-encoded to H.264 CRF 12 and stereo AAC. B used the earlier 1080p AV1 and Opus reference. B had been used for picture evaluation in the earlier study. Here it supplies observations. Stills reuse frames from the videos. Noise measurements are indicators, with music present.
2. The [pool](engine/pool.go) can hold 200,000 entries in 50,000 sets of four. Equal mode gives each expert 6,250 sets. Shared mode hashes each source and phrase across all sets. There are no cross-source references. Each candidate contains 2, 3, 4, 6 or 8 consecutive raw IDs within the current window. A phrase is usable from the following window. An entry is 48 bytes on arm64. Entries and owners require 9.8 MB per endpoint. The gate adds 524,288 bytes. These figures exclude the dictionary, models, transport, working memory and Go runtime.
3. Each expert uses the frozen Base lesson and learns from its own evictions. The observation is one bit indicating whether the retired entry actually appeared as a transmitted reference. Reuse forecasts by length, saved positions, prior hits and age set priority. The compiled Fari rule resolves comparisons. The no-forecast control uses a fixed 0.5 forecast with the other factors unchanged. The optional gate uses 16,384 recent fingerprints per source. It admits on a repeat, with one hash class in 64 admitted immediately for exploration. Collisions affect admission. All lookups compare the full sequence before use.
4. The [wire](poolwire/poolwire.go) carries all 1,000,000 IDs directly. In phrase mode only, IDs 800,000 through 999,999 reference temporary slots. ID 799,999 followed by an offset represents higher literals including itself. A shortest-ID segmentation supplies one candidate. The sender compares its actual packed bytes with direct adaptive packing and uses phrases only for a strict win. The ten-byte header carries version, domain, mode, profile, sequence and rolling state. Two-byte lengths precede each block. The signed payload ceiling is 4,096 bytes. The profile and tokenizer must be agreed in advance.
5. The [replay](replay/replay.go) uses independent sender and receiver pools in one process. It signs, serializes, opens, decodes and updates both ends, checks each expansion against the source and compares state tags and final counters. Transcripts rotate every 64 packets. Vocabularies persist across rotations within the replay. After a gap, reset or replay before reusing temporary references. The tag checks consistency. Authentication comes from the signed transport. Use isolated state per conversation.

## Replay from the repository root

~~~sh
go test -race -count=1 ./lab/living/...
go run ./lab/living/cmd/pool > text.jsonl
go run ./lab/living/cmd/pool -seconds 20 -messages 1200 -seed 7291 A.mp4 B.mp4 > mixed.jsonl
go run ./lab/living/cmd/pool -reverse -tokens tokens.json A.mp4 B.mp4 > control.jsonl
~~~

The first replay needs no media. For the others, use two local clips with picture and sound, and FFmpeg on PATH. The final command also needs [externally tokenized text](fixture/README.md). The original private dictionary pin is `f918664af9ca85220528777c32b089d1dabe0aba6f85d0300322e2a19f640915`. The recordings and learned dictionary are excluded, so different inputs will give different measurements. The two saved reports contain aggregates only. The separate [Memoria board](evidence/README.md) uses three disjoint seeds and never ingests evaluation observations.

## Decision and limits

Use sharing to study bandwidth. Try a small protected quota for dialogue and routing with a shared remainder before promoting a default. Measure actual phrase survival and time to recover after a topic returns. Compare against ordinary compression, make arrival rates independent of packet count and rerun with multiple seeds and randomized interleaving.

There was one timed replay per configuration on a shared machine under changing load. The measurements include per-segment key creation, JSON, signing, verification and seals. They exclude input collection, feature extraction, tokenization, network transit, pool construction, media rendering and playback. Timing varies substantially even for the fixed control. The audio front end alone needs 23.22 ms of lookahead. These runs establish neither a hard 11 ms deadline nor a real-time microphone path. The experiment leaves public demos and production defaults unchanged.
