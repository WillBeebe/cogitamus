# When should the reader trust a match?

In the [original study](results.json) the camera matched the wrong record at 380 ms. We lowered the maximum mean loss for the first visual lock from 0.12 to 0.05 after seeing that error. The stricter rule rejected that clip and preserved the exact decision times on the five known clips. The [original experiment](protocol.md) still uses 0.12.

## Fresh trials

Both rules found all 16 new starting positions and speeds exactly. The tighter limit prevented two false matches on unfamiliar songs, at a cost of 100, 200 and 140 ms on three of the known starts. The other 13 decisions occurred at the same times.

| Mean loss limit | Correct locks on known starts | Misses | Median time | False locks on unseen songs | Correct rejections |
|---|---:|---:|---:|---:|---:|
| 0.12 | 16/16 | 0 | 40 ms | 2/16 | 14/16 |
| 0.05 | 16/16 | 0 | 110 ms | 0/16 | 16/16 |

For each index *i* from 0 through 15, start at block `11+23*i`, cycle through rates 312, 320 and 328 samples per block and set camera noise seed `930+i`. Pair the enrolled song with `Song(9301+i, 12)` under that same setup. Each clip lasts four seconds. The two searches share every optical reading and keep separate candidate sets. Neither receives stylus feedback. Both retain the original cumulative pruning margin of 0.05. Only the mean loss required for acceptance changes.

Score the first decision. A correct lock requires the enrolled song and exact position and speed at that frame. Every other lock is false. No decision within four seconds counts as a miss on the enrolled song and a rejection on an unfamiliar one. [Decision times](gate.json) use the simulated camera clock starting at frame zero. A null time indicates no lock. The two false locks on new songs occurred at 80 and 60 ms on zero-based rows 7 and 13.

These clips share one enrolled performance and one synthetic instrument family for the unfamiliar songs. No false locks in this small set leaves open what happens with similar recordings or real video. The study tests only the initial choice, leaving later tracking and playback quality unscored.

## Replay

From the Cogitamus root, run

```sh
go test ./lab/vinyl/position -run TestGate
go run ./lab/vinyl/position/gatecmd | cmp - lab/vinyl/position/gate.json
```
