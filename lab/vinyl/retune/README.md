# Can the reader recover when the camera moves?

The [first study](../protocol.md) found that a calibration learned on one crop could hurt on another. Here the camera moves six seconds into a new synthetic performance. Can the stylus help the reader recover without a signal that anything changed?

The reader using the latest 15 verified votes recovered in **1.08 seconds**. It needed 2.44 seconds with 151 votes. Keeping the original correction for the whole song did worse after the move than leaving the camera uncorrected.

| Correction | Correlation before | Correlation after | Recovery time |
|---|---:|---:|---:|
| Fixed lesson (+3 px) | 0.995 | 0.403 | Never |
| Fixed zero | 0.821 | 0.826 | Never |
| Latest 15 votes | 0.995 | 0.885 | 1.08 s |
| Latest 151 votes | 0.995 | 0.711 | 2.44 s |

Each correlation compares the two continuous waveforms for a complete six-second half. The second half includes every error during recovery. The longer memory recovered the right shift but its errors while adapting left it behind the zero correction for that half. All four readers emitted all 600 blocks with 880 ms of simulated lead. [Full scores](results.json) include coverage, minimum lead and scale-invariant signal-to-noise ratio.

## Replay

Run from the Cogitamus root with Go 1.26 or later.

```sh
go run ./lab/vinyl/retune
go test -race ./lab/vinyl/retune
```

The command verifies the pinned [Memoria practice room](../memoria/optical-offset-v1) offline and writes JSON to standard output. The replay test compares the saved scores, allowing for floating-point rounding. A second test holds the pixels constant and changes only the reference to check exactly when a new majority can affect a prediction.

## What the reader sees

1. Cut `Song(46, 12)` and render one silent movie with camera seed 482. Start with a +3 pixel crop error. At frame 300 of 600 switch to −3 pixels and change lighting, groove width and tilt. The reader keeps its previous view, so the first affected block blends the two crops. Every policy uses the same [optical reading](../stream.go).
2. Freeze each prediction at tick *i*. Playback begins at *i* + 44 ticks. The full reference block arrives at *i* + 45, after that tick’s predictions have been committed. One tick is 20 ms. Score the prediction at its original position. No correction can change a committed block.
3. Use the [shared calibration rule](../study.go) on that completed check. The shift with the smallest sum of squared errors across the nine candidates from −4 to +4 pixels gets one vote. Skip missing readings and silent checks.
4. The two [adaptive policies](../alignment.go) begin with the inherited shift and empty vote windows. Choose the most frequent shift among the latest 15 or 151 accepted votes. Keep the incumbent if tied for first, otherwise take the smallest winning shift. Only the evaluator knows when the camera moved and which shift is correct. No feedback enters the pinned room.

Recovery time runs from the camera move to the first of ten consecutive valid commits using the new correct shift. This diagnostic requires hindsight. It measures alignment on the camera clock, and excludes wall-clock processing latency. The first changed block takes 900 ms to reach the verifier in full. The short window needed another 180 ms before the first sustained correction.

This is online adaptation on a single synthetic song. The reference uses the same cutting signal as the image generator, and both clocks are exact. The experiment tests one abrupt displacement within the available search range. It leaves open whether shorter memory would be too sensitive to noisy checks, or whether real stylus distortion and drift would make the votes unreliable.
