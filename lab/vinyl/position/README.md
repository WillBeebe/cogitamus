# Where are we in the song?

Give two readers the same 12-second performance from 24 pinned [Memoria rooms](score/memoria). Start a silent four-second movie at an unknown point. Can the readers locate the music from the groove, and when should they stop trusting the position they found?

The camera located all five excerpts of the known performance. Three needed only two exposures. The other two began with the same 1.5 seconds of music at different positions. Both searches waited for the first distinguishing block. **The original search also matched a different record by mistake.** The [stricter acceptance test](gate.md) explores that failure on fresh clips.

## What the three readers play

- **Learn** reconstructs audio from groove pixels. It begins without a song map, so it cannot report an absolute song position. The latest 15 completed stylus checks teach it a small correction to the camera crop.
- **Full memory** plays the same optical reconstruction while searching. Once the camera finds a unique position and speed, it plays the corresponding samples from memory at that fixed rate.
- **Memory + video** continues checking nearby positions and rates against every new optical reading. If none fits, it falls back to the optical reconstruction.

The [results](results.json) below use waveform correlation over all four seconds, including the search. The two lock columns give the first decision times in milliseconds for a visual search and a separate search using delayed, clean stylus samples. An asterisk marks a false match.

| Trial | Clip | Camera (ms) | Stylus (ms) | Learn | Full memory | Memory + video |
|---:|---|---:|---:|---:|---:|---:|
| 0 | Steady | 20 | 920 | 0.943 | 0.999 | 0.999 |
| 1 | Fast | 20 | 920 | 0.944 | 0.999 | 0.999 |
| 2 | Repeat A | 1,500 | 2,400 | 0.932 | 0.940 | 0.940 |
| 3 | Repeat B | 1,500 | 2,400 | 0.934 | 0.942 | 0.941 |
| 4 | Speed change | 20 | 920 | 0.952 | 0.507 | 0.999 |
| 5 | Wrong record | 380\* | 1,140\* | 0.967 | 0.199 | 0.967 |

The strongest contrast came after the speed changed at two seconds. Over the second half, the fixed clock scored **0.0015** and continued visual tracking scored **0.9996**. On the wrong record, the fixed clock played 181 blocks from the wrong song. The tracking reader played one wrong block, then returned to the optical signal.

## Listen and replay

From the Cogitamus root with Go 1.26 or later, run the study and export the four versions of the speed-change clip. Set `-trial 5` to hear the wrong-record control. The files are 16 kHz mono PCM16 WAV.

```sh
go test ./lab/vinyl/position/...
go run ./lab/vinyl/position/cmd
go run ./lab/vinyl/position/cmd -trial 4 -arm 0 > learn.wav
go run ./lab/vinyl/position/cmd -trial 4 -arm 1 > memory.wav
go run ./lab/vinyl/position/cmd -trial 4 -arm 2 > tracking.wav
go run ./lab/vinyl/position/cmd -trial 4 -arm 3 > reference.wav
```

## Reading the clock

The first frame arrives at time zero. **20 ms means the second exposure.** Each prediction is committed 880 ms before its simulated playback starts. The corresponding complete stylus block arrives 900 ms after the image. Stylus checks can improve future optical calibration. Neither visual position search nor tracking receives those samples.

All times refer to a simulated clock and exclude capture and processing latency. The [protocol](protocol.md) varies speed by resampling the source before cutting the synthetic groove. Platter RPM and the delay stay fixed. The search considers one enrolled performance, a 20 ms start grid, three rates and nine crop corrections. A sample-perfect block from memory demonstrates successful recall. Real-camera recovery, variable RPM and recognition among many records remain open.
