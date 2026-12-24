# Ada 07 · Conversation research swarm results

This directory implements the complete Go + Fari 4 offline harness, protocol adapters, decision policies, and 23-branch experimental program specified in [SWARM.md](SWARM.md): two priority fixes (`F1`, `F2`), the `Ada 07` speculative turn foundation (`07-offline`, `07-pilot`, `07`), and all twenty follow-on studies across five tracks (`A1`–`A4`, `B1`–`B4`, `C1`–`C4`, `D1`–`D4`, `E1`–`E4`).

All code is pure Go + Fari 4 (compiled with `faric go`, source SHA-256 pinned in tests, Go-vs-Fari equivalence verified against the same fixture corpus). Zero Python files were added, no archived experiments or production defaults were altered, all 64 browser voice specialists are preserved, and no release or live service was modified.

## Package layout

| Package | Role | Compiled Fari 4 policy |
|---|---|---|
| [f1/](f1/) | **F1 · Ask the opener once** — bounded RAM-only Memoria opener latch, deterministic English intent matcher, streaming output guard (≤160-char holdback) | [f1/policy.fari](f1/policy.fari) |
| [f2/](f2/) | **F2 · Make the first word safe** — monotonic startup trace, decoupled capture startup, 2×20 ms first-frame handshake (AudioWorklet & ScriptProcessor), ready cue safety | [f2/policy.fari](f2/policy.fari) |
| [capture/](capture/) | **Ada 07 Capture** — pure slice trim, Blackman-windowed sinc resampler, canonical 16 kHz mono PCM16 WAV builder & exact RAM comparator, 20 ms frame-cursor detector | [capture/policy.fari](capture/policy.fari) |
| [turn/](turn/) | **Ada 07 Session & Protocol** — F1+F2 integration, isolated draft registry (1 active draft, 0 backlog, 2 s TTL, 64 KiB cap, 128 tokens), fake sequential Whisper + single-slot Qwen, HTTP/NDJSON server & relay | [turn/policy.fari](turn/policy.fari) |
| [replay/](replay/) | **Ada 07 Replay & Stats** — virtual & real-time 20 ms paced schedule (>40 ms drift flagging), 10,000-draw cluster paired bootstrap CI, gate evaluator, redacted artifact writer | — |
| [cmd/trial/](cmd/trial/) | **Trial CLI** — `offline`, `pilot`, `confirm`, `report`, `f1`, `f2`, and `study` subcommands | — |
| [testdata/manifest.json](testdata/manifest.json) | Versioned `ada07-manifest/v1` case matrix (`P1`–`P5`, `H1`–`H6` across 30 source clusters, `X1` unscored boundary diagnostics) | — |
| [listen/](listen/), [a3/](listen/a3/), [a4/](listen/a4/) | **Track A (Listening)**: A1 quiet speech, A2 pause intent, A3 adaptive endpoint, A4 barge-in | `listen/`, `a3/`, `a4/` `policy.fari` |
| [plan/](plan/), [b3/](plan/b3/), [b4/](plan/b4/) | **Track B (Planning)**: B1 first clause, B2 revision DAG, B3 two hypotheses, B4 spoken repair | `plan/`, `b3/`, `b4/` `policy.fari` |
| [memory/](memory/), [c3/](memory/c3/), [c4/](memory/c4/) | **Track C (Memoria)**: C1 question intent, C2 fact revisions, C3 context budget, C4 living glyphs | `memory/`, `c3/`, `c4/` `policy.fari` |
| [voice/](voice/), [d3/](voice/d3/), [d4/](voice/d4/) | **Track D (Voice)**: D1 prosody continuity, D2 Fari precision (`fari/wire/million.Word`), D3 silent first buffer, D4 expressive delivery | `voice/`, `d3/`, `d4/` `policy.fari` |
| [runtime/](runtime/), [e3/](runtime/e3/), [e4/](runtime/e4/) | **Track E (Runtime)**: E1 cancellation cost, E2 audio transport, E3 browser scheduling, E4 adaptive policy (integrating A3, B3, C3, D3, E3) | `runtime/`, `e3/`, `e4/` `policy.fari` |

## Experiment summary (`seed=7107`, revision `430425f`)

Every run writes a frozen `manifest.json`, scrubbed `rows.jsonl`, `summary.json`, and `report.md` under `results/<ID>/run-001/` verified through `replay.ReadArtifactDir` and `replay.ValidateRedacted`.

| ID | Branch | Decision | Key measured result (`run-001`) | Pending external checks / rollback |
|---|---|---|---|---|
| **F1** | [Ask the opener once](results/F1/run-001/report.md) | `inconclusive` (offline pass) | 19/19 proof scenarios, 253 char-split leak checks, 0 double-asks vs 20 control, 0 leaks, 0 wrong suppressions, holdback p50 `4.1 µs` | 3 live-model spot checks & Safari relay pending. Rollback: `GuardConfig{Enabled: false}` |
| **F2** | [Keep the first word](results/F2/run-001/report.md) | `inconclusive` (offline pass) | 0 premature Listening vs 64 baseline, 0 recoverable first-word loss vs 28 baseline, warm p95 `76.0 ms` (<300 ms), 0 leaked tracks | 10 cold / 20 warm Safari starts & real mic/Bluetooth pending. Rollback: `ModeBaselineAda06` |
| **07-offline** | [Ada 07 deterministic sweep](results/07-offline/run-001/report.md) | `advance` | 6/6 protocol checks across 420 pause-sweep cases (`0..900 ms`, 44.1/48 kHz, Worklet+ScriptProcessor), cello→piano 420 ms proof, exact WAV parity, 0 leaked jobs | Human-clip pilot/confirm & Safari pending |
| **07-pilot** | [Ada 07 5×5 Latin pilot](results/07-pilot/run-001/report.md) | `inconclusive` (dry-run) | Locked candidate `P300` (+260.0 ms median paired gain vs `S0`, busy `1.37×`, 0 safety violations) across 25 turns (`P1`–`P5` × 5 arms) | 5 unique consented human recordings & live Elora run pending |
| **07** | [Ada 07 60-turn confirm](results/07/run-001/report.md) | `inconclusive` (dry-run) | `P300` vs `S0` (15 AB + 15 BA, 30 clusters + `X1` boundary): median gain `+260.0 ms`, 95% CI `[260.0, 260.0] ms`, busy `1.34×` (≤1.5×), 0 safety violations; software gate passed | 30 held-out consented human clips, live Elora run & 10-turn Safari check pending. Rollback: disable speculation (`S0`) |
| **A1** | [Quiet speech](results/A1/run-001/report.md) | `advance` | Recovered 45/45 baseline clipped endings (`100.0%`), 0 new first-word loss, 0 extra noise-only submissions, median endpoint shift `20.0 ms` (<40 ms) | Rollback: `listen.FallbackDetector(cfg)` |
| **A2** | [Pause intent](results/A2/run-001/report.md) | `advance` | Disjoint 60/40 holdout with frozen weights: Brier `0.0325` vs `0.2475` (`−86.9%`), wasted drafts `1` vs `18` (`−94.4%`), useful lead loss `0.0 ms`, abstain `3.3%` | Rollback: `listen.NewFixedTriggerFallback(400)` |
| **A3** | [Adaptive endpoint](results/A3/run-001/report.md) | `retire` | On locked `600,000 ppm` threshold at seed `7107`, 2 new false finals violated the 0-false-final safety gate (curve shows `700,000 ppm` achieves 0 false finals with `+240.0 ms` gain and `+49.4 ms` valid p95 delta). Honestly retired without post-hoc threshold tuning | Supervised private trial pending. Rollback: `a3.Fixed560Fallback()` (560 ms) |
| **A4** | [Barge-in](results/A4/run-001/report.md) | `advance` (offline) | `duck_then_stop`: 20/20 real interruptions stopped ≤250 ms (p50 `128.2 ms`, max `152.0 ms`, gain `+526.0 ms` vs manual), 0/20 echo false stops, 0 phantom memory, 20/20 first correction word retained, 1/10 short-ack false stops | Physical speaker + headphone acoustic test pending. Rollback: `a4.ManualInterruptFallback` |
| **B1** | [First clause](results/B1/run-001/report.md) | `advance` (objective) | Syntactic boundary splitter: `+92.0 ms` paired median onset gain (95% CI `[90.0, 138.0] ms`), 0 broken numbers, 0 reversed meanings, 0 filler starts, 0 gaps across 30 streams | Blinded human reviewer check of annotations pending. Rollback: `plan.NewClausesLegacy()` (7-word cap) |
| **B2** | [Revision DAG](results/B2/run-001/report.md) | `advance` | 24/24 (`100%`) oracle invalidation accuracy, 24/24 constraints satisfied, 0 escaped superseded facts, 0 reused clauses, `−65.4%` discarded work, 3 reversal snapshots | Rollback: `plan.NewPlanDAG(false)` (full draft discard) |
| **B3** | [Two hypotheses](results/B3/run-001/report.md) | `advance` | Bounded dual nonverbal sketches on 1 LLM slot across 40 prefixes: `+60.3 ms` corrected-turn median gain, `−72.9%` discarded work, `0.795×` busy ratio, 0 invented facts, 10/10 late negations | Rollback: `b3.SingleJobFallback()` |
| **B4** | [Spoken repair](results/B4/run-001/report.md) | `inconclusive` (listeners pending) | 24/24 final facts correct, 0 obsolete tails after stop fence (80 actively blocked by Fari), `+422.0 ms` paired median gain, `−92.6%` repeated words | 3-rater blind paired preference (≥16/24) pending. Rollback: `b4.HardStopRestartFallback()` |
| **C1** | [Question intent](results/C1/run-001/report.md) | `advance` | 38/40 semantic repeats caught (vs 4/40 F1 exact baseline), 0 forbidden opener repeats, 0/40 false blocks on controls, 2 conservative abstentions, guard p50 `9.77 µs` | Rollback: `memory.FallbackMatcherConfig()` (F1 exact guard) |
| **C2** | [Fact revisions](results/C2/run-001/report.md) | `advance` | 20/20 latest facts recalled across 12-turn conversations (vs 6/20 5-turn baseline), 0 superseded/guessed/Clear/canary leaks, peak 12/32 records | Rollback: remove fact index, keep F1 latch & 5-turn history |
| **C3** | [Context budget](results/C3/run-001/report.md) | `advance` | Frozen `budget_256` (from disjoint calibration): `−77.8%` mean input tokens (`110.8` vs `499.8`), 30/30 recall (vs 8/30 baseline), 0 crossed/stale/repeat regressions | Rollback: `c3.Last5TurnsFallback()` |
| **C4** | [Living glyphs](results/C4/run-001/report.md) | `advance` | `glyph_lru_256` across 30 sessions (386 turns): 100% exact round-trip, 0 cross-session/stale-epoch/Qwen leaks, `−48.72%` repeated-topic wire bytes, `+0.96%` novel literal-escape expansion, lookup p95 `70 ns` | Rollback: `c4.NewLiteralFallbackEncoder` |
| **D1** | [Prosody continuity](results/D1/run-001/report.md) | `inconclusive` (listeners pending) | Lookahead vs persistent across 24 two-clause pairs: median F0 jump `−94.2%`, energy jump `−85.7%`, 0 clipping, `0.00 dB` loudness delta, `+8.4 ms` overhead, all 64 specialists preserved | 3-listener blind preference (≥16/24) pending. Rollback: `voice.ModePersistent` |
| **D2** | [Fari precision](results/D2/run-001/report.md) | `inconclusive` (listeners pending) | Mixed-width vs `fari/wire/million.Word` (with 8 B headers): `−45.1%` serialized bytes (`4584` vs `8352 B`), 0 range/decode/word errors, mean SNR `33.2 dB` | 3-listener blind screen (≤2/24 losses) pending. Rollback: `voice.MillionWordFallback()` |
| **D3** | [Silent first buffer](results/D3/run-001/report.md) | `advance` | 40 turns + 16 stop/evict races: 0 unauthorized audio/text, 0 leaked predictor mutations, 100% (20/20) byte-for-byte PCM parity, `+55.1 ms` overall / `+118.6 ms` stable median saving, peak `47,946 B` (≤64,000 B cap) | Rollback: `d3.DisabledFallback()` |
| **D4** | [Expressive delivery](results/D4/run-001/report.md) | `inconclusive` (listeners pending) | 24 lines (unfamiliar names & strong sibilants): 0 clipping, 0 critical-word errors, `0.00 dB` loudness match, `+8.25 ms` extra gen time (≤40 ms), separate harshness (`−2.45 dB` sibilant headroom) & fatigue audits, 5/5 unknown/mimicry fallbacks verified | 3-listener blind preference (≥16/24) & human harshness/fatigue notes pending. Rollback: `d4.StyleNeutral` |
| **E1** | [Cancellation cost](results/E1/run-001/report.md) | `advance` (offline) | 100 seeded races + 12 interruptions: worst final queue wait `35.0 ms` (<150 ms), discarded busy `−68.0%`, 0 stranded/cross-turn/extra writes | Live 12-pair real-provider Elora check pending. Rollback: skip preview whenever final waits |
| **E2** | [Audio transport](results/E2/run-001/report.md) | `advance` | `verified_prefix_tail` across 40 clips × 2 delays + faults: `−56.0%` stable median bytes, 0 undetected canonical WAV differences (exact sinc join state), `−650.8 ms` p95 delta, `+1.1%` 100%-miss overhead with exact single full-WAV fallback | Rollback: `runtime.FullWAVFallback()` |
| **E3** | [Browser scheduling](results/E3/run-001/report.md) | `advance` (offline) | Separate Safari AudioWorklet (`2.667/2.902 ms`) & ScriptProcessor (`42.667/92.880 ms`) runs: 0 dropped capture frames, 0 audio gaps, load p95 lateness `−92.4%` (Worklet) & `−95.3%` (ScriptProcessor), actual audio deadlines tracked separately from 11 ms planner budget | Real Safari browser timing check pending. Rollback: `e3.FallbackCappedScheduler` |
| **E4** | [Adaptive policy](results/E4/run-001/report.md) | `retire` | Integrates `A3`, `B3`, `C3`, `D3`, `E3` (zero Wave-4 imports) on locked 120-turn chronological workload: 0 safety violations, `−21.1%` mean compute, `0.5 ms` max slice regression (≤75 ms), positive 95% CI, but paired median gain `+7.63%` (`+84.0 ms`) fell below the strict `≥10%` gate | Private supervised Elora trial pending. Rollback: `SetLearningEnabled(false)` (retains frozen `plan` policy or `S0`) |

## Pending hardware, human-clip, and listener gates

This repository run establishes the full Go + Fari 4 offline software, protocol, fault-injection, acoustic, and replay contracts. The following external gates remain explicitly **pending** until consented hardware, human clips, and listeners are available:

1. **Consented human audio recordings (`07-pilot`, `07`)**: 5 unique pilot recordings (`P1`–`P5`) and 30 held-out confirmation recordings (`H1`–`H6`) supplied externally via `--audio-dir`.
2. **Live Elora inference slot (`F1`, `07`, `E1`, `E4`)**: 3 live-model F1 spot checks, live whisper.cpp + Qwen3 1.7B confirmation over the private Mac relay, and 12 paired real-provider E1 interruptions.
3. **Safari & microphone hardware (`F2`, `07`, `A3`, `A4`, `E3`)**: 10 cold + 20 warm Safari mic starts, wired/built-in/Bluetooth plosives and quiet vowels, 10-turn live Safari AudioWorklet vs AudioContext check, supervised private A3 trial, and physical speaker + headphone A4 echo/barge-in trials.
4. **Three-listener blind audio panels (`B4`, `D1`, `D2`, `D4`)**: matched-loudness randomized A/B listening trials with ties allowed (and not counted as wins), plus blinded first-meaningful-word annotation audit (`B1`).

## Reproduce & verify

Run from the Go module root:

```sh
go run -mod=readonly ./lab/check
go test -mod=readonly ./lab/check
go vet -mod=readonly ./lab/ada/...
go test -race -mod=readonly -count=1 ./lab/ada/...
```

Run the Ada 07 CLI commands specified in [SWARM.md](SWARM.md):

```sh
go run -mod=readonly ./lab/ada/cmd/trial offline --manifest lab/ada/testdata/manifest.json
go run -mod=readonly ./lab/ada/cmd/trial pilot --arms S0,R300,R400,P300,P400 --seed 7107
go run -mod=readonly ./lab/ada/cmd/trial confirm --control S0 --candidate P300 --seed 7108 --out lab/ada/results/07/run-001
go run -mod=readonly ./lab/ada/cmd/trial report --input lab/ada/results/07/run-001
go run -mod=readonly ./lab/ada/cmd/trial study --id ALL --seed 7107 --rev 430425f --out lab/ada/results --run-id run-001
```
