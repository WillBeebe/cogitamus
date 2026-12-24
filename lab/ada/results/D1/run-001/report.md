# Experiment Report: D1 (d1-seed7107)

- **Decision:** `inconclusive`
- **Selection note:** Acoustics improved (lookahead median F0 jump 1.51 Hz vs 25.96 Hz persistent, -94.2%; energy jump 0.30 dB vs 2.11 dB, -85.7%; zero clipping; zero critical word errors; overhead 8.4 ms <= 50 ms), but 3-listener blind preference screen (>= 16/24) is pending.
- **Code revision:** `430425f`
- **Model ID:** `ada-voice-64spec-v1`
- **Voice hash:** `sha256:291b057ff63c0e36174e22ddb03324aeddfb95a5959c7f398372a56d0afb20ba`
- **Seed:** `7107`
- **Input provenance:** `synthetic_voice_corpus_v1`
- **Backend mode:** `pure_go_parametric_synth`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| lookahead | 24 | 24 | 0 | 0 | 24.9 | 25.9 | 24.9 | 26.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| persistent | 24 | 24 | 0 | 0 | 16.5 | 17.0 | 16.5 | 17.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| reset | 24 | 24 | 0 | 0 | 15.1 | 15.6 | 15.1 | 15.6 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| lookahead | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 1000154 | 0.0 | 216274 |
| persistent | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 1003792 | 0.0 | 217204 |
| reset | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 1012924 | 0.0 | 219404 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 24 pairs across 24 source clusters (2000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `-8.4 ms`, 95% CI `[-9.0, -7.8] ms`, mean `-8.4 ms`, min `-9.0 ms`, max `-7.8 ms`, interval > 0: `false`
- **Valid-pairs-only sensitivity:** 24 pairs (24 clusters), median `-8.4 ms`, 95% CI `[-9.0, -7.8] ms`, interval > 0: `false`

## Pending Checks & Remaining Unknowns

- Pending: 3-listener blind A/B preference screen over 24 level-matched WAV pairs (>= 16/24 majority required; ties do not count as wins)
- Unknown: Human perceptual preference for one-clause lookahead vs persistent control across questions, corrections, gentle pushbacks, and excited speech

## Next Eligible IDs

- D2

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/voice/... -run TestD1
```

### Rollback

```sh
restore engine/turn.js persistent end-of-clause state propagation (ModePersistent)
```

## D1 Acoustic Join Audit

| Mode | Items | Median F0 Jump (Hz) | Median F0 Jump (st) | Median Energy Jump (dB) | Median 1st-Buf (ms) | Clipped | Word Errors | Fari Join Pass |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| reset | 24 | 40.94 | 3.44 | 5.94 | 15.1 | 0 | 0 | 0/24 |
| persistent | 24 | 25.96 | 2.09 | 2.11 | 16.5 | 0 | 0 | 0/24 |
| lookahead | 24 | 1.51 | 0.12 | 0.30 | 24.9 | 0 | 0 | 24/24 |

- **Max cross-mode loudness delta:** `0.0000 dB` (limit `< 0.1 dB`)
- **Lookahead first-buffer overhead vs persistent:** `8.4 ms` (limit `<= 50 ms`)
- **64 browser specialists mapped across 8 groups:** `0..63` preserved
- **3-listener blind preference screen:** `pending` (`0/3` listeners completed)
