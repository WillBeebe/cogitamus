# Can Memoria finish a familiar melody?

Two simulated records each play a different three-second phrase. After enrollment, a new camera sees only the opening 1.5 seconds. The listener identifies each familiar record and abstains on a third. It can then play the rest from the [pinned rooms](memoria/pins.json). The [optical experiment](../protocol.md) runs separately and never reads this catalog.

## Listen and check

From the Cogitamus root, run the following commands. Playback loads the pins and room counts alone. The study command generates fresh optical cues and evaluates the recalled notes.

```sh
go run ./lab/vinyl/recall/cmd -play a > /tmp/remembered-a.wav
go run ./lab/vinyl/recall/cmd -play b > /tmp/remembered-b.wav
go run ./lab/vinyl/recall/cmd
go test ./lab/vinyl/recall/...
```

| Last four eighth notes | Written MIDI pitches | Played from memory | Exact | Forced other record |
|---|---|---|---:|---:|
| A | 76, 71, 67, 67 | 64, 71, 67, 67 | 3/4 | 0/4 |
| B | 68, 66, 64, 64 | 56, 66, 64, 64 | 3/4 | 0/4 |

The [replay](results.json) matches all eight reference **detector** readings. Checking the written score exposes two octave errors. In each case the detector drops a sustained note by twelve semitones. The bank preserves both mistakes. A single pitch per slot loses accompaniment, timbre and dynamics. These three probes use a known start, speed and beat grid. They establish little about recognition of unfamiliar performances or clips starting mid-song.

## What the rooms contain

Two scans of each phrase use separate noise draws. Each slot takes a majority of five pitch estimates from 40 ms windows. An independent pass over the cutting audio must agree before publication. Disagreement rejects the whole transcription. The original score stays with the evaluator.

Each 375 ms slot has a separate Memoria room. Six addresses measure the six bits of the detected MIDI pitch minus 36, least significant bit first. The two scans supply one twelve-event packet. These are repeated measurements of the detector's output. The twelve bits have no interpretation as twelve independent votes. A reader checks the snapshot pin, requires matching observations at every bit and renders the resulting pitches with a simple two-harmonic voice. The repository retains the 16 immutable snapshots and their pins. No audio file or generation seed is required for playback.

For recognition, the camera renders only the first four slots, even on adjacent turns. A changed camera profile and fresh noise produce the cue. Exactly one stored prefix must match all four pitches. Ambiguous and unknown cues receive no continuation. Only after selection does the evaluator compare the rendered suffix with the written notes and the detector reading of the original sound. During enrollment the listener already observed the whole phrase. This measures recall of familiar music.

## Republish locally

With a sibling Memoria checkout, run the following commands from Cogitamus. Use a fresh pool for each run.

```sh
work=$(mktemp -d)
go -C ../memoria build -o "$work/memoria" ./cmd/memoria
mkdir "$work/pool"
go run ./lab/vinyl/recall/cmd -publish "$work/memoria" -pool "$work/pool" > "$work/pool/pins.json"
cmp "$work/pool/pins.json" lab/vinyl/recall/memoria/pins.json
go run ./lab/vinyl/recall/cmd -pool "$work/pool" | cmp - lab/vinyl/recall/results.json
MEMORIA="$work/memoria" go test -count=1 -race ./lab/vinyl/recall/...
```

The [four-sample test](recall_test.go) also stores exactly eight PCM16 bytes with the native publisher when `MEMORIA` is set. It counts each byte's crossings of thresholds 1 through 255. This encoding takes 2,040 measurements and 170 writer packets for 0.25 ms at 16 kHz. Extending that specific encoding to a three-second phrase would take 12,000 rooms. The playable study uses eight pitch rooms per phrase.
