# Experiment Report: C4 (c4-seed-7107)

- **Decision:** `advance`
- **Chosen arm:** `glyph_lru_256` — chosen arm glyph_lru_256 passed all C4 gates: 100% exact round-trip (386/386 turns), 0 cross-session/stale-epoch/Qwen leaks across 30 sessions, 48.72% repeated-topic byte savings (>= 15%), 0.96% novel literal-escape expansion (<= 5%), peak RAM 129379 B, lookup p95 70 ns (0.07 us)
- **Code revision:** `430425f`
- **Model ID:** `fari-c4-living-glyphs-v1`
- **Voice hash:** `none`
- **Seed:** `7107`
- **Input provenance:** `synthetic_corpus_c4_30sessions`
- **Backend mode:** `offline_deterministic`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| glyph_fixed_200000 | 30 | 30 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.05x | 0.0% | 0.0% | 0 | 0 |
| glyph_fixed_256 | 30 | 30 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.03x | 0.0% | 0.0% | 0 | 0 |
| glyph_fixed_4096 | 30 | 30 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.04x | 0.0% | 0.0% | 0 | 0 |
| glyph_lru_200000 | 30 | 30 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.05x | 0.0% | 0.0% | 0 | 0 |
| glyph_lru_256 | 30 | 30 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.06x | 0.0% | 0.0% | 0 | 0 |
| glyph_lru_4096 | 30 | 30 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.06x | 0.0% | 0.0% | 0 | 0 |
| literal_baseline | 30 | 30 | 0 | 0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| glyph_fixed_200000 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 285668 | 0.0 | 16095399 |
| glyph_fixed_256 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 290732 | 0.0 | 100787 |
| glyph_fixed_4096 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 285668 | 0.0 | 423079 |
| glyph_lru_200000 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 285668 | 0.0 | 159255 |
| glyph_lru_256 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 285560 | 0.0 | 129379 |
| glyph_lru_4096 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 285668 | 0.0 | 159255 |
| literal_baseline | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 543923 | 0.0 | 0 |

## Gate Evaluation

- **Passed:** `true` (`advance`)
- **Checks:** safety=`true`, reliability=`true`, speed=`true`, tail=`true`, workload=`true`
- chosen arm glyph_lru_256 passed all C4 gates: 100% exact round-trip (386/386 turns), 0 cross-session/stale-epoch/Qwen leaks across 30 sessions, 48.72% repeated-topic byte savings (>= 15%), 0.96% novel literal-escape expansion (<= 5%), peak RAM 129379 B, lookup p95 70 ns (0.07 us)

## Pending Checks & Remaining Unknowns

- Unknown: Proposed Fari/Nexum wire extension awaits live multi-node sidecar latency screen

## Next Eligible IDs

- terminal_study

## Reproduction & Rollback

### Reproduce

```sh
GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/memory/c4/...
```

### Rollback

```sh
Switch side-channel encoder to c4.NewLiteralFallbackEncoder() and call Reset() to clear per-session dictionaries.
```

## C4 Living Glyphs Comparison (30 Sessions: Repeated Topics, Saturation, Novel Inputs & Cold Decoders)

- **Fari 4 Policy SHA-256:** `317504c87c90a5b41e450bc0e8df6210e35134473d1acbf3a0185d00791c9994`
- **Chosen Arm:** `glyph_lru_256` — selected glyph_lru_256 (cap=256, lru): 48.72% repeated-topic savings, 0.96% novel expansion, 129379 B peak RAM, 70 ns lookup p95
- **Deterministic replay verified:** `true`
- **Literal fallback verified:** `true`

| Arm | Cap | Eviction | Round-Trip | Repeated Savings | Saturation Savings | Novel Expansion | Defs | Evicts | Cold Syncs | Peak RAM (B) | Lookup p95 (ns / us) | Gate |
|---|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| literal_baseline | 0 | fixed | 100.0% (386/386) | -0.27% | -0.18% | 0.96% | 0 | 0 | 0 | 0 | 0 ns (0.00 us) | false |
| glyph_fixed_256 | 256 | fixed | 100.0% (386/386) | 47.74% | 21.52% | 0.96% | 1294 | 0 | 52 | 100787 | 40 ns (0.04 us) | true |
| glyph_lru_256 | 256 | lru | 100.0% (386/386) | 48.72% | 24.75% | 0.96% | 1602 | 308 | 52 | 129379 | 70 ns (0.07 us) | true |
| glyph_fixed_4096 | 4096 | fixed | 100.0% (386/386) | 48.70% | 24.69% | 0.96% | 1602 | 0 | 52 | 423079 | 50 ns (0.05 us) | true |
| glyph_lru_4096 | 4096 | lru | 100.0% (386/386) | 48.70% | 24.69% | 0.96% | 1602 | 0 | 52 | 159255 | 70 ns (0.07 us) | true |
| glyph_fixed_200000 | 200000 | fixed | 100.0% (386/386) | 48.70% | 24.69% | 0.96% | 1602 | 0 | 52 | 16095399 | 50 ns (0.05 us) | true |
| glyph_lru_200000 | 200000 | lru | 100.0% (386/386) | 48.70% | 24.69% | 0.96% | 1602 | 0 | 52 | 159255 | 60 ns (0.06 us) | true |

## Wire Byte Breakdown (Repeated Topics vs Novel Inputs)

| Arm | Scope | Literal Baseline (B) | Epoch Header (B) | Definition (B) | Invalidation (B) | Literal Escape (B) | Reference (B) | Total Wire (B) |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| literal_baseline | repeated | 527405 | 700 | 0 | 0 | 528105 | 0 | 528805 |
| literal_baseline | novel | 14974 | 72 | 0 | 0 | 15046 | 0 | 15118 |
| glyph_fixed_256 | repeated | 527405 | 804 | 62437 | 655 | 198921 | 12797 | 275614 |
| glyph_fixed_256 | novel | 14974 | 72 | 0 | 0 | 15046 | 0 | 15118 |
| glyph_lru_256 | repeated | 527405 | 804 | 77181 | 1351 | 177253 | 13853 | 270442 |
| glyph_lru_256 | novel | 14974 | 72 | 0 | 0 | 15046 | 0 | 15118 |
| glyph_fixed_4096 | repeated | 527405 | 804 | 77569 | 815 | 177253 | 14109 | 270550 |
| glyph_fixed_4096 | novel | 14974 | 72 | 0 | 0 | 15046 | 0 | 15118 |
| glyph_lru_4096 | repeated | 527405 | 804 | 77569 | 815 | 177253 | 14109 | 270550 |
| glyph_lru_4096 | novel | 14974 | 72 | 0 | 0 | 15046 | 0 | 15118 |
| glyph_fixed_200000 | repeated | 527405 | 804 | 77569 | 815 | 177253 | 14109 | 270550 |
| glyph_fixed_200000 | novel | 14974 | 72 | 0 | 0 | 15046 | 0 | 15118 |
| glyph_lru_200000 | repeated | 527405 | 804 | 77569 | 815 | 177253 | 14109 | 270550 |
| glyph_lru_200000 | novel | 14974 | 72 | 0 | 0 | 15046 | 0 | 15118 |

## Reset & Isolation Proof (All 30 Sessions + Canary Probes)

- **Sessions tested / reset:** `30 / 30` (`all_cleared_on_reset=true`)
- **Cross-session canary probes / reuses:** `88 / 0`
- **Stale-epoch probes / reuses:** `30 / 0`
- **Closed-channel probes / reuses:** `30 / 0`
- **Qwen literal-only probes / glyph leaks:** `386 / 0`

## Break-Even Table (Proposed Fari / Nexum Side-Channel Extension)

| ID Width Tier | Span (B) | Ref (B) | Def Overhead (B) | Epoch (B) | Evict INV (B) | Break-Even Occurrences | Net Savings @ 5 Occ (B) | Net Savings @ 10 Occ (B) | Savings @ 10 Occ |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| short_1B_1_63 | 8 | 1 | 4 | 2 | 2 | 4 | 13 | 48 | 60.0% |
| short_1B_1_63 | 12 | 1 | 4 | 2 | 2 | 3 | 25 | 80 | 66.7% |
| short_1B_1_63 | 16 | 1 | 4 | 2 | 2 | 3 | 37 | 112 | 70.0% |
| short_1B_1_63 | 24 | 1 | 4 | 2 | 2 | 3 | 61 | 176 | 73.3% |
| short_1B_1_63 | 32 | 1 | 4 | 2 | 2 | 3 | 85 | 240 | 75.0% |
| short_1B_1_63 | 48 | 1 | 4 | 2 | 2 | 3 | 133 | 368 | 76.7% |
| short_1B_1_63 | 64 | 1 | 4 | 2 | 2 | 3 | 181 | 496 | 77.5% |
| med_2B_64_8191 | 8 | 2 | 5 | 2 | 3 | 4 | 8 | 38 | 47.5% |
| med_2B_64_8191 | 12 | 2 | 5 | 2 | 3 | 4 | 20 | 70 | 58.3% |
| med_2B_64_8191 | 16 | 2 | 5 | 2 | 3 | 3 | 32 | 102 | 63.7% |
| med_2B_64_8191 | 24 | 2 | 5 | 2 | 3 | 3 | 56 | 166 | 69.2% |
| med_2B_64_8191 | 32 | 2 | 5 | 2 | 3 | 3 | 80 | 230 | 71.9% |
| med_2B_64_8191 | 48 | 2 | 5 | 2 | 3 | 3 | 128 | 358 | 74.6% |
| med_2B_64_8191 | 64 | 2 | 5 | 2 | 3 | 3 | 176 | 486 | 75.9% |
| long_4B_8192_200000 | 8 | 4 | 6 | 2 | 4 | 6 | -1 | 19 | 23.8% |
| long_4B_8192_200000 | 12 | 4 | 6 | 2 | 4 | 4 | 11 | 51 | 42.5% |
| long_4B_8192_200000 | 16 | 4 | 6 | 2 | 4 | 4 | 23 | 83 | 51.9% |
| long_4B_8192_200000 | 24 | 4 | 6 | 2 | 4 | 3 | 47 | 147 | 61.3% |
| long_4B_8192_200000 | 32 | 4 | 6 | 2 | 4 | 3 | 71 | 211 | 65.9% |
| long_4B_8192_200000 | 48 | 4 | 6 | 2 | 4 | 3 | 119 | 339 | 70.6% |
| long_4B_8192_200000 | 64 | 4 | 6 | 2 | 4 | 3 | 167 | 467 | 73.0% |
