# Pkg 12 Delayed-Verifier Synthetic Vinyl Transfer Report

- **Workload:** `pkg12-vinyl-transfer-v2`
- **Enforced Commit-Before-Reveal Lead:** `880.0 ms` (`HalfTurn=45`, `Block=320`, `Rate=16000 Hz`)
- **Inherited Calibration Lesson:** `shift=+3 px`, `pin=5e4c0e8f2929ae1bd97210e11b7429cb29fe0148754c02b37dcde85f11550404`

## Strategy Summary

| Strategy | Mean Corr | Min Corr | Mean SNR (dB) | Min Lead (ms) | Valid / Blocks | Abstained |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `optical_only` | 0.7367 | 0.0000 | -9.38 | 880.0 | 2939 / 3600 | 661 |
| `stored_score` | 0.6645 | -0.0139 | 63.02 | 880.0 | 3600 / 3600 | 0 |
| `hybrid` | 0.8198 | 0.0000 | -5.70 | 880.0 | 2998 / 3600 | 602 |

## Per-Condition Results

| Condition | Strategy | Corr | SNR (dB) | Valid / Blocks | Min Lead (ms) | Failure Mode |
| --- | --- | ---: | ---: | ---: | ---: | --- |
| `baseline` | `optical_only` | 0.9950 | 19.98 | 600 / 600 | 880.0 | none |
| `baseline` | `stored_score` | 1.0000 | 120.00 | 600 / 600 | 880.0 | none |
| `baseline` | `hybrid` | 0.9950 | 19.98 | 600 / 600 | 880.0 | none |
| `silent_grooves` | `optical_only` | 0.0000 | -120.00 | 0 / 600 | 880.0 | safe_abstention: covered lens detected; emitted silence rather than hallucinating |
| `silent_grooves` | `stored_score` | 1.0000 | 120.00 | 600 / 600 | 880.0 | silent_groove_hallucination: emitted stored score with zero optical evidence |
| `silent_grooves` | `hybrid` | 0.0000 | -120.00 | 0 / 600 | 880.0 | safe_abstention: covered lens detected; emitted silence rather than hallucinating |
| `frame_dropout` | `optical_only` | 0.9436 | 9.10 | 539 / 600 | 880.0 | partial_dropout_abstention: abstained on 61/600 unbridged burst-dropout blocks |
| `frame_dropout` | `stored_score` | 1.0000 | 120.00 | 600 / 600 | 880.0 | none |
| `frame_dropout` | `hybrid` | 0.9903 | 17.06 | 598 / 600 | 880.0 | bridged_transient_dropout: bridged 59 dropped blocks via ResolveAlternate, abstained on 2 unconfirmed blocks |
| `speed_change` | `optical_only` | 0.9948 | 19.80 | 600 / 600 | 880.0 | none: optical groove tracking stayed phase-locked to +3% turntable speed |
| `speed_change` | `stored_score` | 0.0006 | -64.69 | 600 / 600 | 880.0 | speed_drift_desync: fixed-tempo stored score drifted out of phase with +3% turntable |
| `speed_change` | `hybrid` | 0.9948 | 19.80 | 600 / 600 | 880.0 | none: optical groove tracking stayed phase-locked to +3% turntable speed |
| `shifted_camera` | `optical_only` | 0.4919 | -4.96 | 600 / 600 | 880.0 | crop_shift_phase_lag: inherited +3px shift mismatched -3px camera crop |
| `shifted_camera` | `stored_score` | 1.0000 | 120.00 | 600 / 600 | 880.0 | ignored_camera_oracle: relied purely on memorized score without optical grounding |
| `shifted_camera` | `hybrid` | 0.9439 | 9.13 | 600 / 600 | 880.0 | recovered_via_causal_shift: adapted shift +3px -> -3px from delayed stylus reveals |
| `wrong_familiar_record` | `optical_only` | 0.9948 | 19.82 | 600 / 600 | 880.0 | none: optical groove tracking followed Song(9,12) despite stored-score conflict |
| `wrong_familiar_record` | `stored_score` | -0.0139 | -37.16 | 600 / 600 | 880.0 | wrong_record_hallucination: played memorized Song(2,12) while stylus revealed Song(9,12) |
| `wrong_familiar_record` | `hybrid` | 0.9948 | 19.82 | 600 / 600 | 880.0 | none: optical groove tracking followed Song(9,12) despite stored-score conflict |

