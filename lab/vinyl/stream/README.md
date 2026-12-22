# Listen to silent groove video

This command reads one rectified camera frame, emits 20 ms of audio, and repeats. It keeps a single overlapping observation. Its input contains only pixel bytes. Use the [lab replay](../README.md) for delayed stylus verification and calibration.

## Try a silent movie

Run from the Cogitamus root with Go, Bash and FFmpeg. These commands work in a fresh temporary directory. The first process draws a simulated groove from the built-in twelve-second melody. The next stores the pixels as lossless FFV1 video. Check that the movie contains a single grayscale video track.

```sh
set -eo pipefail
work=$(mktemp -d)
go build -o "$work/stream" ./lab/vinyl/stream
cd "$work"
./stream -simulate |
  ffmpeg -nostdin -v error -f rawvideo -pixel_format gray -video_size 640x80 \
    -framerate 50 -i pipe:0 -map 0:v:0 -an -c:v ffv1 -pix_fmt gray silent.mkv
ffprobe -v error -show_entries stream=codec_name,width,height,pix_fmt,avg_frame_rate silent.mkv
```

To cut a different recording, substitute `./stream -simulate -wav /path/to/song.wav` above. The simulator accepts PCM16 mono or stereo at 8–96 kHz, up to 60 seconds and 32 MiB. It mixes to mono and pads a partial final block. Only simulation accepts a song.

The next process selects only the first video stream. Each predicted note appears in the report as soon as its block is processed. The optional overlay puts a white line at the measured groove center. Both output paths must be new.

```sh
ffmpeg -nostdin -v error -i silent.mkv -map 0:v:0 -an -fps_mode passthrough \
  -pix_fmt gray -f rawvideo pipe:1 |
  ./stream -video-out traced.gray -report notes.jsonl > recovered.pcm
head -n 3 notes.jsonl
ffmpeg -nostdin -v error -f rawvideo -pixel_format gray -video_size 640x80 \
  -framerate 50 -i traced.gray -f s16le -ar 16000 -ac 1 -i recovered.pcm \
  -map 0:v -map 1:a -c:v ffv1 -c:a pcm_s16le annotated.mkv
```

For live playback, pipe a calibrated frame source straight into the reader. Here FFmpeg paces the video at its original rate. Lower the listening volume before trying an unfamiliar source.

```sh
ffmpeg -nostdin -v error -re -i silent.mkv -map 0:v:0 -an -fps_mode passthrough \
  -pix_fmt gray -f rawvideo pipe:1 |
  ./stream |
  ffplay -v error -nodisp -autoexit -f s16le -ar 16000 -ch_layout mono pipe:0
```

## Camera input

Supply a stabilized, unwrapped strip of the target groove. A wide view of the platter still needs a separate tracking and rectification stage. This command assumes the following geometry.

- Deliver 640 × 80 unsigned grayscale pixels per frame, left to right then top to bottom. There is no header, stride padding, timestamp or audio channel. Capture at 50 frames per second. Preserve missing ticks with all-black frames. Raw input cannot signal a skipped timestamp.
- Arrange the groove horizontally with playback time increasing toward the right. Each view spans 40 ms. Its right half covers the same groove samples as the next view's left half. At 33⅓ rpm and a radius of 100 mm, the full width covers approximately 14 mm along the groove. Measure this again when the radius or speed changes. Scaling a whole frame to 640 × 80 does not establish these correspondences.
- Resolve a dark line about four to five rows wide against a bright background, with adjacent turns roughly 22 rows away. Stabilize the selected turn near row 40 in the center column or pass `-seed-y`. For a camera half a turn ahead, account for the inward motion of the spiral when choosing that turn. Lock focus, limit glare and use a short exposure. One tangential pixel of travel is about 63 microseconds at this scale.
- Set `-shift` between −4 and +4 samples for a known registration correction. The default is zero. The reader assumes fixed speed. It cannot recover a turn lost to drift, correct for arbitrary rotation or undo motion blur.

Standard output is signed 16-bit little-endian mono audio at 16 kHz. Each complete input frame produces exactly 320 samples. Empty streams and partial frames fail. A single covered view may retain sound from the preceding overlap. A block with no usable view becomes silence without shortening the timeline.

In each JSON line, `frame` and `startMs` index the output timeline from zero. `tracked` and `contrast` describe the current image. `played` reports whether either view provided usable evidence. `note` estimates one dominant pitch from that block, with “—” for weak or missing evidence. Standard error summarizes these counts. At the ideal half-turn geometry the first sample would reach the needle 880 ms after the frame center is captured. Camera, transport, decoding and player buffering consume some of that lead. This command does not measure a physical lead.

## Check the round trip

From the repository root run `go test -v -count=1 ./lab/vinyl/stream`. With FFmpeg installed, `TestSilentFFV1` compares the PCM bytes before and after video encoding. The built-in example produced 600 of 600 blocks, identical PCM bytes on both routes, and 20.20 dB waveform SNR against the original song with fixed timing and unity gain. This tests the simulator and lossless video path. The score for a physical record remains unknown.

The [compression test](compression.md) measures how H.264 and resizing affect this same simulated example.
