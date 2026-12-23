# Media experiments before the living vocabulary

Two concert recordings supplied the earlier offline experiments. Recording A guided the design. Recording B tested transfer with the same settings. The measurements below preserve the results without distributing the recordings, decoded observations or private inputs.

**The strongest result was more precise spectral measurement.** The million-level grid cut error in the 24 measured bands by 54.6%. The picture treatment lost to plain scaling on every sampled frame of the transfer test. Neither result establishes how a listener or viewer would rank the renders.

## What learned from what

The [Base lesson](../base/README.md) came from simulated instruments. Its signed 494-byte record carries contrast 0.694810 and persistence 0.980004, two values occupying 16 bytes as float64s. Those figures exclude the program, temporary buffers and each predictor's working history. The predictors updated their histories during the recordings. The experiments trained no voice model or image generator. The band grids used arithmetic binning. Increasing the number of choices added no learned weights.

## Audio repair and high-resolution exports

Four predictors followed likely clipping, noise, harmonic support and candidate reference passages. The repair used spectral information from cleaner portions of the **same take**. Pitch estimates could come from any instrument in the mix. Cross-performance matching remains untested.

On A, the first mask selected 52,112 short channel regions covering 3.33% of channel samples. The first stereo master retained 9,910,272 sample frames at 44.1 kHz and averaged −14.0 LUFS with a −1.5 dBTP peak in the 24-bit WAV. Export precision cannot recover missing waveform detail.

| Repair on 114 deliberately clipped and AAC-encoded windows from A | Reduction in squared error |
| --- | ---: |
| Bounded cubic interpolation | 2.14 dB |
| Fixed sparse reconstruction | 3.35 dB |
| Cogitamus-guided reconstruction | 3.41 dB |

The test compensated for a measured decoder gain change before detection. Without that correction both sparse methods gained about 0.42 dB. The guided method's 0.06 dB advantage under calibration was small. These windows came from the development recording.

The 100,000 × 8 pass found usable same-take matches for 9,840 of 19,357 windows. It combined revised matching and EQ with the finer description. Its 24-bit master measured −14.0 LUFS and −1.8 dBTP. Thirteen alignment checks found zero sample offset. The 6,733-frame video started at 1280 × 720 and retained 30000/1001 fps through a separate spline enlargement to 3840 × 2160.

## Transfer exposed two dependencies

- **Noise estimation failed on B.** None of the 495 opening windows met the −39 dB cutoff. The strict renderer stopped. A separately identified fallback skipped subtraction from that missing profile. Other controls still tapered off near the end time of A while B continued. Detect quiet passages and musical boundaries from the live signal before reusing these controls.
- **Peak repair carried a cost.** After adding known hard clipping to 30 seconds of B, the original repair reduced squared error by 29.68% and caught 72.27% of clipped samples. It also changed 0.95% of unaffected samples. On the unmodified source the peak stage changed only 129 channel samples and increased true peak from +0.6 to +1.2 dBTP. A downstream headroom adjustment was necessary.

The complete 100k fallback export for B passed an offline decode of all 6,387 H.264 frames at 3840 × 2160 and 25 fps. Picture duration was 255.480 s. Stereo AAC ran for 255.773 s at 44.1 kHz. Measured loudness was −14.1 LUFS with a −1.8 dBTP peak. The later 1M render was a preview. Neither artifact is included here.

## Eight spectral positions

Each hop grouped 24 relative band energies into eight triples. The 40 × 50 × 50 grid used 17 bytes per word. The 100 × 100 × 100 grid used 20 bytes. Both measurements started from decoded stereo samples.

| Recording | Hops | Band RMSE at 100k | Band RMSE at 1M | Distinct IDs at 1M |
| --- | ---: | ---: | ---: | ---: |
| A | 19,357 | 0.3724 dB | 0.1686 dB | 56,581 |
| B | 22,031 | 0.3761 dB | 0.1711 dB | 39,405 |

Pooled RMSE fell from 0.37438 to 0.16996 dB across 993,312 band values. This compares decoded measurements with unquantized measurements. The benchmark produced no listening comparison. A later Go reader matched all 41,388 reference words across 82 signed segments.

On an Apple M4, two in-memory 1M passes timed 82,776 hops including spectral analysis, signed exchange, checks and nine controller updates. The longest took 3.264 ms. None exceeded 11 ms. Each 512-sample hop spans 11.61 ms. The centered 2,048-sample window needs 1,024 future samples, or 23.22 ms. The timer excluded capture, network, reconstruction and playback. Monitoring latency remains unmeasured.

## Picture detail and transfer

The picture analyzer divided each 720p frame into 144 tiles of 80 × 80 pixels. Twelve predictors and a coordinator tracked eight controls per tile. The optional treatment altered luma while preserving chroma. On B, the 720p and 1080p renditions shared 6,387 timestamps at 25 fps. Both test paths enlarged to 4K and then resampled to 1080p. The evaluation used every sixtieth frame and compared luma against the separately compressed 1080p rendition.

| Across 107 samples of B | Mean SSIM | Mean frame PSNR |
| --- | ---: | ---: |
| Plain spline scaling | 0.96984 | 38.75 dB |
| 100k filter then scaling | 0.94616 | 27.86 dB |
| 1M filter then scaling | 0.94616 | 27.86 dB |

The earlier filter raised mean luma by 6.97 codes. Removing the frame-average offset still left higher error on all 107 samples. The two grids tied at the reported precision. A native 4K master and a blind preference test were unavailable.

| Go picture replay with signed exchange | Median | p99 | Over 11 ms | Over source frame period |
| --- | ---: | ---: | ---: | ---: |
| A, analyze | 2.82 ms | 5.86 ms | 6 | 1 |
| B, analyze | 4.23 ms | 7.92 ms | 14 | 0 |
| A, apply filter | 10.38 ms | 16.34 ms | 2,321 | 6 |
| B, apply filter | 11.50 ms | 20.11 ms | 3,761 | 4 |

The frame periods were 33.37 ms for A and 40 ms for B. These are historical local measurements before downstream rescaling and encoding. The filter missed some native deadlines on both inputs.

## What the published paths carry

The [Go media commands](../../media/README.md) expose spectral words and controls, picture observations, and an optional same-resolution picture filter. Local JSON output is unsigned. The signed Fari picture endpoint splits 2,880 packed bytes into two ordered groups of 72 words so each fits the nibble carrier. The full signed exchange averaged about 13.5–13.6 kB per picture. This framing differs from a direct Nexum packet.

The [living media extractor](senses/README.md) measures reuse of these descriptors and separate texture and motion signals. Replaying every glyph exactly preserves the recorded observations. It does not recover the original samples or pixels. Report packet savings, signal fidelity and physical delay separately.
