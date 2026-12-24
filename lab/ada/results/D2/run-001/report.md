# Experiment Report: D2 (d2-seed7107)

- **Decision:** `inconclusive`
- **Selection note:** Offline quantization verified (mixed-width saves 45.1% serialized bytes including 8-byte headers: 4584 vs 8352 bytes; 0 range errors, 0 decode errors, 0 word errors; mean acoustic SNR 33.2 dB), but 3-listener blind screen (<= 2/24 losses) is pending; do not infer perceptual equivalence from precision alone. Retain versioned million.Word fallback until listeners confirm.
- **Code revision:** `430425f`
- **Model ID:** `ada-voice-64spec-v1`
- **Voice hash:** `sha256:291b057ff63c0e36174e22ddb03324aeddfb95a5959c7f398372a56d0afb20ba`
- **Seed:** `7107`
- **Input provenance:** `synthetic_voice_corpus_v1`
- **Backend mode:** `pure_go_fari_codec_shadow`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| million_word_baseline | 24 | 24 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| mixed_width | 24 | 24 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| million_word_baseline | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 8352 | 0.0 | 1392 |
| mixed_width | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 4584 | 0.0 | 764 |

## Paired Comparison (S0 minus Treatment)

- **Pairs / Clusters:** 24 pairs across 24 source clusters (2000 bootstrap draws, seed `7107`)
- **Primary (failure penalty 5000 ms):** median `157.0 ms`, 95% CI `[157.0, 157.0] ms`, mean `157.0 ms`, min `157.0 ms`, max `157.0 ms`, interval > 0: `true`
- **Valid-pairs-only sensitivity:** 24 pairs (24 clusters), median `157.0 ms`, 95% CI `[157.0, 157.0] ms`, interval > 0: `true`

## Pending Checks & Remaining Unknowns

- Pending: 3-listener blind quality screen over 24 phrases (<= 2/24 utterance-majority losses required; ties reported separately)
- Unknown: Perceptual equivalence of mixed-width quantization vs frozen 1,000,000 x 8 million.Word baseline under human listening

## Next Eligible IDs

- D3, E3

## Reproduction & Rollback

### Reproduce

```sh
go test -race -mod=readonly -count=1 -v ./lab/ada/voice/... -run TestD2
```

### Rollback

```sh
use voice.MillionWordFallback() (versioned 1,000,000 x 8 million.Word path)
```

## D2 Profile Comparison (Headers Included)

| Profile | Phrases | Phones | Header/Phrase | Serialized Bytes | Savings (%) | Enc (ns/ph) | Dec (ns/ph) | Range Err | Decode Err | Word Err |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| million_word_baseline | 24 | 408 | 8 B | 8352 | 0.00% | 116.2 | 87.0 | 0 | 0 | 0 |
| mixed_width | 24 | 408 | 8 B | 4584 | 45.11% | 212.4 | 133.0 | 0 | 0 | 0 |

## D2 Per-Axis Quantization Sweep (One Axis at a Time)

| Axis | Unit | Levels | Bits | MAE | Max Error | SNR (dB) | Bytes | Savings (%) |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| F0Hz | Hz | 64 | 6 | 1.67153 | 3.16266 | 41.1 | 7656 | 8.33% |
| F0Hz | Hz | 1000 | 10 | 0.10265 | 0.19997 | 65.2 | 7848 | 6.03% |
| F0Hz | Hz | 100000 | 17 | 0.00105 | 0.00198 | 105.1 | 8208 | 1.72% |
| F0Hz | Hz | 1000000 | 20 | 0.00010 | 0.00020 | 125.5 | 8352 | 0.00% |
| F0Slope | st/s | 64 | 6 | 0.32975 | 0.63492 | 24.9 | 7656 | 8.33% |
| F0Slope | st/s | 1000 | 10 | 0.02342 | 0.04004 | 48.1 | 7848 | 6.03% |
| F0Slope | st/s | 100000 | 17 | 0.00024 | 0.00040 | 87.8 | 8208 | 1.72% |
| F0Slope | st/s | 1000000 | 20 | 0.00002 | 0.00004 | 107.6 | 8352 | 0.00% |
| DurationMS | ms | 64 | 6 | 1.57825 | 3.16450 | 32.7 | 7656 | 8.33% |
| DurationMS | ms | 1000 | 10 | 0.10168 | 0.20013 | 56.6 | 7848 | 6.03% |
| DurationMS | ms | 100000 | 17 | 0.00099 | 0.00200 | 96.7 | 8208 | 1.72% |
| DurationMS | ms | 1000000 | 20 | 0.00010 | 0.00020 | 116.8 | 8352 | 0.00% |
| EnergyDB | dB | 64 | 6 | 0.20227 | 0.38095 | 30.0 | 7656 | 8.33% |
| EnergyDB | dB | 1000 | 10 | 0.01290 | 0.02402 | 53.9 | 7848 | 6.03% |
| EnergyDB | dB | 100000 | 17 | 0.00013 | 0.00024 | 93.8 | 8208 | 1.72% |
| EnergyDB | dB | 1000000 | 20 | 0.00001 | 0.00002 | 114.2 | 8352 | 0.00% |
| SpectralTilt | dB/oct | 64 | 6 | 0.09677 | 0.18838 | 35.7 | 7656 | 8.33% |
| SpectralTilt | dB/oct | 1000 | 10 | 0.00605 | 0.01138 | 60.3 | 7848 | 6.03% |
| SpectralTilt | dB/oct | 100000 | 17 | 0.00005 | 0.00011 | 101.4 | 8208 | 1.72% |
| SpectralTilt | dB/oct | 1000000 | 20 | 0.00001 | 0.00001 | 121.6 | 8352 | 0.00% |
| Breathiness | ratio | 64 | 6 | 0.00367 | 0.00758 | 32.0 | 7656 | 8.33% |
| Breathiness | ratio | 1000 | 10 | 0.00021 | 0.00050 | 57.5 | 7848 | 6.03% |
| Breathiness | ratio | 100000 | 17 | 0.00000 | 0.00000 | 100.0 | 8208 | 1.72% |
| Breathiness | ratio | 1000000 | 20 | 0.00000 | 0.00000 | 120.0 | 8352 | 0.00% |
| VibratoDepth | st | 64 | 6 | 0.00594 | 0.00857 | 26.0 | 7656 | 8.33% |
| VibratoDepth | st | 1000 | 10 | 0.00039 | 0.00072 | 49.5 | 7848 | 6.03% |
| VibratoDepth | st | 100000 | 17 | 0.00000 | 0.00001 | 89.5 | 8208 | 1.72% |
| VibratoDepth | st | 1000000 | 20 | 0.00000 | 0.00000 | 109.5 | 8352 | 0.00% |
| JoinBlend | ratio | 64 | 6 | 0.00450 | 0.00714 | 39.5 | 7656 | 8.33% |
| JoinBlend | ratio | 1000 | 10 | 0.00021 | 0.00049 | 66.0 | 7848 | 6.03% |
| JoinBlend | ratio | 100000 | 17 | 0.00000 | 0.00000 | 106.7 | 8208 | 1.72% |
| JoinBlend | ratio | 1000000 | 20 | 0.00000 | 0.00000 | 126.7 | 8352 | 0.00% |

- **Reference vectors digest:** `bbe66d07a098c465018f3c2e56f1b7334f1f8f2f9209097449dd3efa5e251cee` (5 canonical vectors)
- **3-listener blind quality screen:** `pending` (`0/3` listeners completed)
