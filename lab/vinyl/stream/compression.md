# How much groove detail survives compression?

This local check uses the same 600 synthetic frames as the [silent movie](README.md). Every frame already shows a rectified groove. The reader, crop and playback clock stay fixed. Encode at 50 fps with libx264, medium preset, CRF 23 and 4:2:0 pixels. For smaller sizes, resize before encoding and enlarge back to 640 × 80 on decode, using bicubic interpolation both ways.

| Path | Frames tracked | Blocks played | Correlation with direct output |
|---|---:|---:|---:|
| Direct pixels | 600 | 600 | 1.0000 |
| H.264 at 640 × 80 | 600 | 600 | 0.9711 |
| H.264 at 160 × 20 | 600 | 600 | 0.8351 |
| H.264 at 80 × 10 | 300 | 0 | 0.0000 |

The reference is the reader's audio from the uncompressed frames of `Song(23, 12)`. Pearson correlation includes all 192,000 sample pairs on their original clock. At 80 × 10 the tracker found a path in half the frames, but none passed the contrast threshold. The reader emitted silence, scored as zero by convention.

Run `bash lab/vinyl/stream/compression.sh` from the repository root with Go, Bash, GNU coreutils, awk and FFmpeg with libx264. Two runs with FFmpeg 8.0.1 matched here. Codec versions may change the numbers. This isolates encoding and resolution for one simulated clip. No physical capture or video hosting service was tested.
