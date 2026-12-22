# A record from memory

An organizer saw 600 silent, simulated groove images. It started with an
empty graph, detected 24 attacks and stored 21 distinct events. It grouped
three of them into **node 194**, a 1.5-second phrase used at both 1 and 7
seconds. The player ran after the organizer exited. It received only the
[graph](graph.json) and its independent version pin.

## Listen and verify

Run these commands from the Cogitamus root. The first plays back the
frozen graph offline. Open the resulting WAV with a local audio player.

```sh
pin=98460e0a6c762a5e9b7bdddf7c4fb64e034a85067e9644807e76299806716f82
go run ./lab/vinyl/induction/play -pin "$pin" < lab/vinyl/induction/graph.json > playback.wav
go test ./lab/vinyl/induction/...
```

With sibling Memoria and Nectere checkouts, the following commands rebuild
both publications, compare both saved files byte for byte, export the
interactive player and independently follow every edge through Nectere.
Open `song-graph.html` in the selected output directory. Use A, B and C
to compare tracks at the same instant. The two jump buttons select the
reused passage. The displayed frequencies are the graph's fitted partials.

```sh
lab/vinyl/induction/run.sh
lab/vinyl/induction/run.sh /tmp/record-replay
../memoria/cogito/run.sh --learned
```

## Where the structure came from

The [organizer](organize/main.go) has an optical reader, an acoustic
model and four graph operations. The [ear](ear/ear.go) detects energy
rises and fits damped sinusoids. The [learner](learn/learn.go) merges
similar events and reuses exact tones and mixes. It replaces repeated
pairs with a shared sequence, using the shared Fari comparison to favor
frequent pairs and early occurrences. It inferred the attacks, durations,
values, identities and links. Humans supplied the grammar, thresholds and
instrument. There are no predefined rooms for beats, notes or harmonies.

The graph stores 89 oscillators, 82 mixes, 21 timed events and 21 sequence
joins. Each 40-bit word uses one native [Memoria room](store/README.md).
The bundle takes 82,897 bytes, including all 213 snapshot receipts. The
[interpreter](graph/graph.go) rejects disconnected, invalid or oversized
graphs before rendering any sound. The two specialists run in separate
empty directories. The build checks dependency lists for score leakage.
A third, optional Nectere traversal reproduced the 24 events in 260
lookups and failed closed when a voice edge was removed.

| Signal | Waveform correlation with source |
|---|---:|
| Optical read | 0.99039 |
| Fitted events before sharing | 0.99461 |
| Fresh graph player | **0.99469** |
| Same sounds with reversed temporal joins | 0.34060 |

The [protocol](protocol.md) and [results](results.json) use the original
clock. Zero-lag correlation measures waveform similarity. Neither empty
nor damaged memory emitted a WAV header. Reversing sequence links preserved
the individual attacks and decays. The small difference between shared and
unshared fits is a single observation.

On a simulated second camera, three 600 ms excerpts located the correct
20 ms block. The [matcher](cue/cue.go) abstained on both identical passages
at 1.5 seconds. At two seconds each had a distinct ending and both located
correctly. It also rejected a different record. This linear search assumes
nominal speed. The experiment uses one synthetic, calibrated mono record
with an offline fitting pass. It does not establish physical playback or
general music transcription.
