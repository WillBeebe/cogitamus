# Half a turn ahead

## Question

Can a fresh reader reconstruct a different melody from only the pixels of a silent movie? Does a small calibration from past stylus checks improve waveform agreement? This test concerns one unwrapped mono groove, with the groove identity, nominal geometry, camera scale and speed supplied.

## Timing

Use a 33⅓ rpm turntable. The center of the camera is half a turn upstream of the stylus. Each 640 × 80 strip spans 40 ms along the groove. At 50 frames per second, each new view overlaps the last by 320 samples. Predict the first 320 samples of each view. Under this ideal clock a block starts at the stylus 44 ticks after the frame and ends at tick 45. Commit before revealing any completed block at that tick. Charge missed blocks as 320 zeros. Never shift completed outputs to maximize the score. Report simulated time separately from CPU and capture latency.

## Practice

Cut the first 120 blocks of Song(17, 3) for calibration. Use camera seed 71 and a fixed, undisclosed three-pixel registration error. Commit the zero-offset read. When the block has finished at the stylus, test all nine offsets from −4 to +4 pixels against that block. Use only differences between matched samples. Award one vote to the smallest squared error, breaking ties in favor of the first candidate. Discard unreadable and silent observations. Publish just the winning offset counts in a practice-only Memoria room. Select the most frequent offset, then freeze it. A reader on a new recording starts with neither song nor overlap state.

## Evaluation

Use all 600 blocks of Song(2, 12) with camera seed 141. Compare the calibrated reader with a zero-offset reader and a calibrated reader using only the current image. Cover the lens for all frames and substitute Song(9, 12) under the same camera with the original reference unchanged. Use the identical reference in every arm. For transfer change the noise seed, lighting, groove width and camera tilt. Try both the same alignment and a new −3 pixel alignment with the inherited and zero corrections. No fitting during evaluation.

The primary endpoint is the Pearson correlation of the two full waveforms on their original clock. Higher is better. Also report the centered scale-invariant signal-to-noise ratio in dB, the number of blocks emitted and the minimum lead to block start. The SNR is a transform of the same correlation and is capped at ±120 dB. A zero-energy waveform scores zero correlation. Note names are estimates for listening only. A high score under covered or unrelated images would undermine attribution to the groove. The study covers one target performance and does not estimate population effects.

The simulated stylus plays the original cutting signal. It is a delayed, separate input to the verifier, with the same underlying source as the camera. It is not an independent physical recording. The generator omits stereo geometry, the RIAA curve, lens aberration, motion blur, compression and needle dynamics. The test establishes neither real-world intelligibility nor general camera calibration.
