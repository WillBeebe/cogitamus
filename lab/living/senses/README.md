# Media observations for living vocabularies

Call `Audio` and `Video` separately on each continuous source. Supply a validated Cogitamus Base model, a decoded stream and a synchronous callback. Each callback receives a new slice of eight unsigned IDs per word, in the range 0 through 999,999. Preserve the kind, order, source, frame index and timestamps separately. Abort on callback or input error and discard partial results.

## Decoding

The following examples use FFmpeg. Set INPUT to a local file. Pipe the first command's standard output to Audio and the second to Video. Confirm source color metadata before scaling. The video example assumes a correctly tagged SDR BT.709 source. Preserve aspect ratio when normalizing other inputs.

~~~sh
ffmpeg -v error -i "$INPUT" -map 0:a:0 -vn -ac 2 -ar 44100 -c:a pcm_f32le -f f32le -
ffmpeg -v error -i "$INPUT" -map 0:v:0 -an -vf "scale=1280:720:out_color_matrix=bt709:out_range=tv,format=yuv420p" -fps_mode passthrough -f rawvideo -
~~~

For exact replay pin the decoder version, filters, stream selection, source and model. The raw formats carry no identifying data or timestamps. Record their digests outside the extractor when permitted.

## Callback order and lane definitions

| Kind | Word count | Measurement |
| --- | ---: | --- |
| audio | 1 per hop | Existing spectral analyzer's 24 relative band levels, grouped into eight triples. The Base listener consumes the same word. Its nine control forecasts are separate from the emitted band IDs. |
| noise | 1 per hop | Stereo RMS, absolute peak, side RMS, first-difference RMS divided by two, second-difference RMS divided by four, sign-change fraction, fraction at absolute level ≥ 0.999 and quietest nonempty 256-frame block RMS. |
| video | 144 per frame | Sequential picture analyzer on 16 × 9 row-major tiles. Each tile describes shadows, highlights, edges, flatness, texture, isolated detail, chroma and motion. |
| motion | 1 per frame | Luma mean, twice the standard deviation, shadow and highlight fractions, mean absolute change, changed fraction, mean brightening and mean darkening. |
| still | 144 every 30 frames | The same picture analyzer starts with fresh history on frame 0 and every thirtieth frame. These snapshots share their pixels with the video and are correlated with it. |

Audio uses interleaved little-endian stereo float32 at 44,100 Hz. Each 2,048-frame centered window advances 512 frames (11.61 ms). Initial lookahead is 1,024 frames (23.22 ms) before computation. For n positive input frames expect floor(n/512)+1 hops, including a hop at exact EOF. The spectral window uses zero padding. The noise calculation uses only real frames and counts adjacent differences within each channel. Side is half the left-minus-right signal. A quiet passage, percussion or distortion can all affect the texture measurements. They provide no isolated estimate of unwanted noise.

Video uses headerless 1,280 × 720, 8-bit, limited-range BT.709 planar YUV420p. Motion samples one pixel at offset (2,2) per 4 × 4 block. Luma is clamped to code values 16–235. Shadows are below 42, highlights above 217 and changes above 12 codes in absolute magnitude. The first frame has zero temporal differences. Brightening and darkening are unsigned means over all sampled pixels. Cuts, movement and lighting can produce similar changes.

For noise and motion, clip normalized values to [0,1], multiply by 999,999 and round to the nearest ID with half values rounded up. The output describes media. A lossless replay of these IDs does not recover the original samples or pixels. Run `go test ./lab/living/senses` from the module root for checks on alignment, edge cases and fresh still history.
