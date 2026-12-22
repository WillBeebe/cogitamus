# Blue Jeans · Cogitamus listening room

[Open the player](https://cogitamus.fyi/blue-jeans.html) or see the [original ALT 98.7 FM performance](https://www.youtube.com/watch?v=5lB5khivbWs). The recording and performance remain subject to their respective rights. The code license applies to software.

## The playback experiment

The four five-second stereo pairs start at 21.20, 69.90, 132.40 and 180.75 seconds in the same performance. Each side came from the matched comparison WAV at −15 LUFS. The browser decodes two FLACs, starts both on one Web Audio clock, and crossfades with complementary 18 ms linear ramps. Video follows the audio clock. The full track uses the restored AAC unless the listener supplies an aligned original locally. Correlation at all four timestamps rejects unrelated takes and the restored copy. Full-length local playback uses an estimated gain match.

The offline pass used separate Cogitamus Base predictors for clipping, noise, harmonic support and within-take matches. It selected 52,112 short regions across both channels. The 4K pass uses two predictors for motion and edge strength. They set the strength of a luma-only contrast-adaptive sharpening filter before Spline36 scaling. The 674 decisions ranged from 0.0845 to 0.2778. This is a 3× enlargement of the 720p source. No independent native UHD reference exists for fidelity scoring.

To replay the upscale use Python 3, NumPy, FFmpeg with zscale, CAS and x264, and the original 720p picture with restored audio. Run `python upscale.py /path/to/Blue-Jeans-Cogitamus.mp4 /path/to/master.mp4`. The video, CSV and command list will be replaced at their output paths. The web edition uses AV1 preset 10, CRF 36, GOP 120, with the same filters and restored AAC. Both web encodes retain the 6,733 frames and 44.1 kHz audio packets. The build verifies media checksums before publishing seekable files. Version the URL if the media changes.

See the [live 4K timing test](livevideo/README.md) for the separate causal pipeline.

## Live microphone

This monitor uses two short-memory Cogitamus Base predictors. It runs locally on the browser audio thread. The song's offline restoration also uses pitch and reference matching. Those steps need more context and stay out of the live path.

## Try it

Use wired headphones, start at low volume, then click **Start mic**. Compare **Hear raw mic** with **Hear Cogitamus**. Both modes use the same 96-sample buffer and low monitor volume. Switching takes 5 ms and keeps the audio clock running. Click **Stop mic** to release capture. Hiding the page also stops it. The page makes no recording or upload.

To embed, serve `core.js`, `mic.js` and `worklet.js` together from the same secure origin. Within a script module use the following.

```js
import { mountMic } from './stream/mic.js';
const stopMic = mountMic(document.getElementById('mic'), () => player.pause());
player.addEventListener('play', stopMic);
```

## Where the delay goes

The repair reads up to 81 samples ahead. A 96-sample circular delay keeps that window available across render blocks. At 48 kHz the added delay is 2.00 ms. It is 2.18 ms at 44.1 kHz and 1.00 ms at 96 kHz. The same filter delay was measured using an impulse at all three rates. The capture buffer, browser scheduling, resampling, output buffer and converters all add device-specific latency. Browser output estimates omit the input path. A physical loopback test is still needed before drawing conclusions about how the monitor feels.

For a round-trip test, use a low-level split line signal, recording one direct channel and the wired monitor return on a second synchronized channel. Keep speakers muted. Send short pulses and cross-correlate the two recordings. Divide the lag in frames by the recorder rate, and check the median and tail over repeated pulses. A separate wiring-only recording can quantify the measuring interface's own path.

## Signal decisions

The code ports the single-source Base update from [Cogitamus](https://github.com/WillBeebe/cogitamus/blob/2dc636df71291330fb5d31d579392d403e87ecc1/base/model.go). It uses the contrast and persistence values decoded from the [lesson](https://github.com/WillBeebe/cogitamus/blob/2dc636df71291330fb5d31d579392d403e87ecc1/lab/base/lesson.json). One predictor observes short contacts near digital full scale each render block. Its forecast controls a bounded cubic peak estimate for runs of 2 to 80 samples with coherent neighboring slopes. The other observes quiet, broadband readings over windows of up to 48 samples. It controls attenuation between events. This can suppress quiet consonants or breaths and can miss distortion that has already been turned down or encoded.

## Measurements

The saved run in `results.json` used Node 24.24.0 on one AMD EPYC 9V74 host. Each test used 7,500 render blocks of 128 mono samples at 48 kHz, timed after warm-up. The budget was 2,667 μs per block. The 99th percentile was 1.84 μs for the unmodified excerpts and 3.87 μs for the deliberately overloaded copies. No block exceeded its budget in this run. Scheduler jitter and browser hardware are outside this benchmark.

The four level-matched original excerpts from the comparison file passed through unchanged after compensating for delay. They never reached the live full-scale threshold. To test a known clipping error, the same 20 seconds were multiplied by four and hard-limited to ±1. Squared error relative to the amplified input fell by 5.764 dB with Cogitamus, compared with 5.411 dB with both forecasts fixed at 0.5. The improvement attributable to these predictors in that control was 0.353 dB. An isolated synthetic noise floor fell 8.684 dB over the last half-second against 4.071 dB for the fixed controller. The noise test only measures attenuation. These figures concern artificial damage only.

## Check the code

From the folder containing the scripts, run these commands with Node 22.7+ and FFmpeg.

```sh
node bench.mjs /path/to/Blue-Jeans-Before-After.wav
node lifecycle.mjs
```

The second test uses mocked browser interfaces. Neither test includes a physical audio interface.
