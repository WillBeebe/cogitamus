# Optical Listening

Can a camera hear the next note before the needle reaches it? In this simulation, a reader recovered a new melody from silent groove images **880 ms ahead of playback**. The recovered waveform had **0.995 correlation** with the delayed reference.

## Listen

From the Cogitamus root with Go 1.26 or later, run

```sh
go run ./lab/vinyl/listen
```

Open the [local replay](http://127.0.0.1:8202/) and press Play. With headphones, choose **Split L/R** to hear the camera on the left and the stylus on the right. Try **Covered lens** to hear the camera fall silent while the record continues.

Export a standalone HTML replay or cut a simulated record from a local PCM16 WAV of 1–60 seconds. Combine `-wav` and `-export` to save your own take. The HTML embeds both the reference and the recovered audio.

```sh
go run ./lab/vinyl/listen -export > optical.html
go run ./lab/vinyl/listen -wav /path/to/song.wav
```

## Half a turn ahead

At 33⅓ rpm, a point on the groove takes 900 ms to travel from the camera center to the stylus. Each frame spans 40 ms of music. The [reader](stream.go) predicts the first 20 ms, so playback starts 880 ms after capture. The [verifier](verify.go) holds each prediction fixed until the corresponding block has played in full.

The reader traces one groove, combines overlapping views and converts lateral motion into mono sound. A [Fari rule](accept.fari) rejects weak images. On a separate practice song, all 120 completed checks favored a three-pixel alignment correction. A fresh reader receives only the [Memoria vote counts](memoria/optical-offset-v1). The correction stays fixed throughout evaluation.

| Simulated condition | Blocks played | Waveform correlation |
|---|---:|---:|
| Calibrated | 600/600 | 0.995 |
| No correction | 600/600 | 0.854 |
| Calibrated, one view | 600/600 | 0.993 |
| Covered lens | 0/600 | 0.000 |
| Wrong record | 600/600 | −0.014 |
| Second camera, calibrated | 600/600 | 0.993 |
| Second camera, no correction | 600/600 | 0.852 |
| Moved camera, inherited correction | 600/600 | 0.492 |
| Moved camera, no correction | 600/600 | 0.852 |

The [protocol](protocol.md) scores all twelve seconds on the original clock, counting misses as silence. The [results](results.json) show that changing the crop made the learned correction harmful. [Retuning](retune/README.md) tests whether delayed checks can restore alignment. A separate [recall study](recall/README.md) tests whether a familiar opening can cue a stored melody.

## What if Cogito already knows the song?

[Finding the needle](position/README.md) compares learning optical alignment from scratch, locating a passage once from a complete [score in Memoria](position/score/README.md) and continuing to watch for speed changes. Use **Memory test** in the replay to hear all three on the same excerpt. The [recognition follow-up](position/gate.md) reports both false matches and the time cost of waiting for more evidence.

The Memoria router can reproduce the same 24 rooms with fields arriving out of order. In a sibling checkout, run `../memoria/cogito/run.sh` from Cogitamus to compare the proposed counts with the pinned score.

## Can it start with an empty graph?

In [A record from memory](induction/README.md), the organizer discovers repeated sounds from the video. A second process plays the resulting graph with no score or video input. Try the shared phrase at 1 and 7 seconds.

## Try a video stream

The [stream command](stream/README.md) takes silent 640 × 80 grayscale strips at 50 fps and emits 16 kHz mono PCM. The optional trace and note report run independently. Each queues up to two items before a slow writer can stall the reader. The [compression test](stream/compression.md) measures how resizing and H.264 affect recovery.

The camera assumes a stabilized, unwrapped view with known speed and groove position. The simulated stylus uses the original cutting signal. Actual turntable footage, stereo geometry, record equalization, stylus distortion and physical lead time remain untested. Pitch labels estimate one dominant note per block.

## Reproduce the study

The tests check the practice pin, generated Fari policy and saved scores. `-bench` reruns all nine conditions. The separate Go benchmark took about 93–98 µs per frame on an AMD Ryzen 7 5700X using one repeated in-memory image. It excludes capture, video decoding and playback.

On different CPU architectures, the last digits of correlation and SNR
can vary. Use [the study test](study_test.go) for a comparison with
numeric tolerances. The `cmp` command checks for identical bytes.

```sh
go test -count=1 ./lab/vinyl/...
go run ./lab/vinyl/listen -bench | cmp - lab/vinyl/results.json
go test -run '^$' -bench '^BenchmarkReader$' -benchmem ./lab/vinyl
```

To republish practice locally with a sibling Memoria checkout, use a fresh pool. The command reads the new snapshot back and verifies its pin before scoring.

```sh
work=$(mktemp -d)
go -C ../memoria build -o "$work/memoria" ./cmd/memoria
mkdir "$work/pool"
go run ./lab/vinyl/listen -publish "$work/memoria" -pool "$work/pool" -bench |
  cmp - lab/vinyl/results.json
```
