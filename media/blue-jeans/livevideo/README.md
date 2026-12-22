# Live 4K timing experiment

Could one machine turn a 720p feed into an H.264 2160p stream in real time? For an eight-second section of this recording, the answer was yes on our test CPU. This is a benchmark of the processing stage. It does not measure glass-to-glass latency.

## What ran

The test replayed 240 frames at 29.97 fps beginning 68 seconds into the restored 720p MP4. Two Cogitamus Base predictors observe motion and edge strength every tenth frame, reusing the lesson in `../../../lab/base/lesson.json`. Their forecasts damp the strength of a bounded, four-neighbor luma sharpening filter. The detail pass only reads the current and previous observations. It uses a faster sharpening filter than the offline master.

FFmpeg scaled each frame to 3840 × 2160 and encoded H.264 with x264 ultrafast, CRF 23, sliced threads, no B-frames and zero rate-control or synchronization lookahead. The program waited for each packet checksum before submitting a subsequent raw frame. That handshake confirms the encoder did not require future frames. A file decoder can buffer compressed input independently. The stream was measured and discarded.

## Results

The AMD EPYC 9V74 host exposed nine CPU threads. Results exclude ten warm-up frames per run. Packet timing starts when a decoded raw frame is available for processing and ends when Python receives its encoded checksum. Throughput includes raw input reads. The paced test uses the original cadence and compares completion times to 33.367 ms deadlines.

| Run | Frames per second | Median | 95th percentile | Maximum | Over budget |
| --- | ---: | ---: | ---: | ---: | ---: |
| Spline36 at source cadence | 29.99 | 13.76 ms | 17.80 ms | 26.96 ms | 0 of 230 |
| Spline36 at capacity | 60.86 | 14.72 ms | 18.16 ms | 60.14 ms | 1 of 230 |
| Bilinear at capacity | 71.60 | 12.83 ms | 16.67 ms | 36.83 ms | 1 of 230 |

During the paced run all 230 measured frames finished by the next scheduled frame. Process startup and the initial file seek took about 247 ms to first packet. Spline36 averaged 18.0 Mb/s before transport overhead. The maximum times under saturation show occasional scheduling spikes. A longer stream, a different host or concurrent processing could exceed the frame budget.

Camera acquisition, transport, playback decoding, display delay, the microphone path and audio synchronization were outside this test. The three JSON files preserve the measurements.

## Reproduce

Use Python 3 with NumPy, FFmpeg and ffprobe. The FFmpeg build needs libx264 and zscale. Use the lesson in the same repository. From this folder, run the following commands.

```sh
export OPENBLAS_NUM_THREADS=1
python stream.py /path/to/Blue-Jeans-Cogitamus.mp4 --filter spline36
python stream.py /path/to/Blue-Jeans-Cogitamus.mp4 --filter spline36 --paced
python stream.py /path/to/Blue-Jeans-Cogitamus.mp4
```

The input check expects 1280 × 720 YUV420P at 30000/1001 fps. Increase `--frames` or vary `--start` to sample other sections.
