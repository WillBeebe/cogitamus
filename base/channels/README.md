# Eight production channels

**Decision locked on December 22, 2026.** [inputs.json](inputs.json) defines the defaults for the new production path. All eight sources, adaptive packing, living vocabulary, shared capacity, automatic redistribution, audio restoration, video enhancement and independent scheduling are enabled. No second opt-in is required. [SWARM.md](SWARM.md) assigns the integration work.

**What runs today.** This package embeds the decision, resolves feature overrides and runs eight independent analysis workers with one ordered commit callback. The [signed integration test](https://github.com/WillBeebe/catena-labs/blob/main/cogitamus/living/replay/channels_test.go) connects the scheduler to the lab codec and Nexum with synthetic observations. The existing CLI provides spectral and picture analysis and a separate picture filter. Applications still need the source adapters, shared production codec, edit processors and playback integration. Importing this package has no startup effects. There is no deployment in this change.

## One word format for all eight sources

A Fari word has eight ordered positions. Each holds one ID from 0 through 999,999. The fixed representation takes 20 bytes. Adaptive packing can encode the same values in fewer bytes. Every source retains the full 10⁴⁸ possible ordered words. A word can describe a tile or a group of tokens. This count says nothing about the number of learned meanings.

| ID | Source | Unit | Production behavior | Queue |
| ---: | --- | --- | --- | ---: |
| 0 | Dialogue | UTF-8 message window | Lossless literal text with tokenizer and length pinned | 16 |
| 1 | Routing | Machine event window | Preserve original bytes, priority, model and context fields | 16 |
| 2 | Captions | Timed revision window | Preserve cue identity, timing and finality | 16 |
| 3 | Audio | One word per 512 stereo frames at 44.1 kHz | Eight triples of relative band levels, restoration on | 4 |
| 4 | Noise | One word per audio hop | Level, peak, stereo side, differences, changes, near-rail activity and quiet level | 4 |
| 5 | Video | 144 tile words per 720p frame | Analyze luma, texture, color and motion, enhancement on | 2 |
| 6 | Motion | One word per frame | Temporal change and luma statistics | 2 |
| 7 | Still | 144 tile words per image | Fresh picture state for each independent image | 2 |

The source IDs match the existing [pool](https://github.com/WillBeebe/catena-labs/blob/main/cogitamus/living/engine/pool.go). Queue depths count waiting inputs. A worker can also hold work in progress and a result can be staged for the writer. Depths and the two-deadline burst limit are initial engineering choices. They bound backlog without claiming an optimal latency. The eight experts can borrow memory from one another. The alphabet, timestamps and source histories remain separate. The earlier Fari source syntax and legacy peers retain their existing meanings.

## Scheduling contract

Create one scheduler per conversation, direction and epoch. Call [Start](scheduler.go) with eight analyzers and one commit callback. Submit monotone sequence numbers per source. The sequence can start at zero. PTS is a presentation offset. Deadline is an optional local absolute time, derived by the host from its playout clock. Never transmit a local monotonic clock as remote wall time.

1. Submit copies a bounded input and returns immediately on queue saturation. Submit outside real-time capture callbacks. Source order is the order of accepted submissions for that source. The host owns sequence allocation, retry, gap accounting and capture buffers.
2. Each worker runs one analyzer at a time, independently of all other sources. Keep persistent history inside its analyzer. Return a nonempty multiple of eight IDs with the specified word count. Return errors explicitly. Results carry the original sequence and PTS. They omit source bytes.
3. The writer selects the earliest deadline among ready heads for up to two selections, then takes a rotating turn. No barrier waits for absent inputs. A continuously ready head gets a turn within 24 selections if callbacks return. This bounds selection count only. The writer cannot preempt a blocked callback.
4. Only the writer can assign the shared stream order, offer a phrase, or advance shared state. A result failure or expiry arrives at the callback with an error and no IDs. Record the disposition and skip the observation. An error **returned by the callback** aborts the epoch. Retain original playback separately.
5. Close stops intake and drains accepted frames. Wait returns the terminal result. Cancel the parent to abort. Callbacks must honor cancellation. Never call Wait inside a callback.

The planning goal is 11 ms of local processing per observation. The existing 2,048-sample centered spectral window needs 1,024 future samples, or 23.22 ms, before processing. An independent scheduler cannot eliminate this lookahead. Use a causal audio path for low-delay monitoring and measure actual capture-to-output latency separately.

## Shared memory and reversibility

The default matches lab profile 4. Each direction of a conversation has one pool of **200,000 slots total** with eight owners. The repeat gate uses 16,384 fingerprints per source and admits one hash class in 64 immediately for exploration. Exact sequence matching protects decoding. The gate can admit on a fingerprint collision. Phrases refer only to raw IDs. The eight adaptive minds learn from their own evictions. Capacity moves as entries are replaced. Neither raw text nor temporary meanings carry over into another conversation.

The earlier [matched replay](https://github.com/WillBeebe/catena-labs/blob/main/cogitamus/living/POOL.md) with the full text tokenizer saved 14.35% in signed bytes versus fixed packing. The shared repeat gate missed 11 ms on 13 of 12,932 observations and video peaked at 151,765 slots. These results predate this scheduler. Reconstruction quality and microphone latency were outside the measurement. The [transfer study](https://github.com/WillBeebe/catena-labs/blob/main/cogitamus/living/MEDIA-HISTORY.md) found worse picture scores on all 107 sampled frames and a missing audio noise estimate. Keep the original available for immediate bypass.

Use Production().Target.Disable with a mask of switches to turn off. The host must expose the mask and the effective settings. An empty mask enables every default. The helper computes the selection. The integrating host applies it.

| Off switch | Effective behavior | Boundary |
| --- | --- | --- |
| Audio restoration or video enhancement | Use the corresponding original stream. Continue measurements. | Next safe sample block or frame |
| Shared memory or redistribution | Eight private 25,000-slot partitions with the repeat gate, lab profile 5 | New negotiated epoch |
| Living vocabulary | Direct adaptive packing, lab profile 1 | New negotiated epoch |
| Adaptive packing | Direct fixed words with no temporary IDs, lab profile 0 | New negotiated epoch |
| Independent scheduling | Drain then use ordered serial analysis in the host | Session handoff |

Discarding a live vocabulary unilaterally would change what the receiver hears or reads. At a wire change, seal or retire the old epoch, agree on the next profile, and rebuild both endpoints from empty state. Preserve legacy readers when negotiation is unavailable. Do not publish weights, recordings, raw traffic or bare temporary IDs.

## Verification

~~~sh
go test -race -count=3 ./base/channels ./lab/living/replay
go vet ./base/channels ./lab/living/replay
go test ./lab/check
go run ./lab/check
~~~
