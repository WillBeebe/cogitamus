# Can knowing the entire performance locate the needle?

Use a new 12-second song. The two memory readers receive only the complete performance reconstructed from the checked Memoria rooms. The evaluator checks exact equality to the original before the first trial. A separate generator cuts each four-second excerpt at a hidden position and speed, adds a three-pixel crop error, and renders the second camera profile. All arms see the same pixels. Score every sample including the search interval. Freeze each output before releasing any completed stylus check.

## Three readers

1. **Learn from scratch.** Start at zero registration correction. Learn the optical crop from the latest 15 delayed stylus votes. Without a song map there is no absolute track address to return.
2. **Full memory.** Find a unique starting position, playback rate and camera registration from incoming optical measurements. Once located, let the clock run at the chosen rate.
3. **Full memory plus video.** Start with the same search. On every further frame compare the predicted position and nearby positions at each possible speed with the current image-derived waveform. Update only the cursor and speed. Leave the enrolled music untouched.

Both memory readers use the same learning optical fallback during acquisition. A fourth timing diagnostic searches the same catalog from clean stylus samples only when each complete reference block arrives.

The unknown start is on a 20 ms grid. The three candidate clock rates are 312, 320 and 328 original samples per 320-sample block. Resample by linear interpolation. Use the normalized squared waveform error at every fourth sample of the block. Search all nine crop corrections from −4 to +4 and retain ambiguous candidates within 0.05 cumulative error of the leader. Require mean error at most 0.12 and a unique position and rate. Decide only after two or more observations. The tracking arm uses the fitted crop, the expected position and neighbors ±8 and ±16 samples. Reject an implausible local match above 0.12 and use the optical fallback. No reference check enters search or tracking. Timing assumes one 20 ms sampling tick per observation. The simulator warps the source prior to cutting and keeps the delayed verification clock fixed. This isolates playback-rate tracking from physical platter geometry.

## Tests

Use camera noise seeds 731–736 in order. Try 3.14 seconds at nominal speed, 4.32 at +2.5%, 1.00 and 7.00 at nominal speed (identical first 1.5 seconds), 2.74 with a change from nominal to −2.5% after two seconds and 3.14 with a different song under the camera. The wrong song uses Song(29, 12). Reserve the true position, speed and original audio for measurement. Report first decision times, exact position and speed, sample-identical blocks, correlation of the entire output and correlation after two seconds. No decision on the wrong song counts as correct rejection. Never count an ambiguous repeat as a unique position.
