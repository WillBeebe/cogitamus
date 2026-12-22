# A whole performance in Memoria

Six bars in F major take 12 seconds at 120 bpm. Each beat specifies the foreground pitch, a lower harmony, the brightness of a plucked voice and its dynamics. The 24 beats use 12 bits each, or 288 bits of musical information before the overhead of the rooms. A shared instrument and clock turn those values into 192,000 mono samples at 16 kHz.

The [composer](original.go) supplies the complete performance to a native Memoria publisher before the optical experiment. The [reader](score.go) needs only the [pinned room snapshots](memoria/pins.json) and the same instrument. It reads the corresponding room for each beat and checks all 24 before playback. A missing or inconsistent room fails the load. No seed, PCM or waveform file enters recall.

## Encoding

Each field has eight possible levels. Its high bit selects one of two Memoria addresses reserved for that field. Three binary observations at that address compare the remaining level with thresholds 1, 2 and 3. The count of positive answers gives the low two bits. For example, a value of six selects the upper address and crosses two thresholds. Four fields fill one twelve-event packet. These comparisons encode the composer's choices and provide no independent evidence about the quality of a performance.

The shared renderer uses the F major scale starting on F4, with the harmony an octave lower. Timbre changes the overtone mix and vibrato depth. Dynamics affect amplitude and vibrato rate. Each attack starts from rest and each release tapers to zero. The same three beats occupy seconds [1, 2.5) and [7, 8.5). Both neighboring beats differ, and all other beats are distinct. This makes an ambiguous excerpt available by design.

## Verification

From the Cogitamus root, run the saved replay and the exhaustive test of all 4,096 event values.

```sh
go test ./lab/vinyl/position/score/...
```

With a sibling Memoria checkout, rebuild the native publisher and compare a fresh enrollment.

```sh
work=$(mktemp -d)
go -C ../memoria build -o "$work/memoria" ./cmd/memoria
go run ./lab/vinyl/position/score/enroll "$work/memoria" "$work/pool" > "$work/pins.json"
cmp "$work/pins.json" lab/vinyl/position/score/memoria/pins.json
MEMORIA="$work/memoria" go test -count=1 -race ./lab/vinyl/position/score/...
```

The replay compares every floating-point sample with a direct render in the same process. This exact agreement depends on the shared instrument and the symbolic source. It establishes no lossless encoding for arbitrary recordings.
