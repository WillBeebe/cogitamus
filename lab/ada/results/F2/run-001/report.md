# Experiment Report: F2 (f2-seed-7107)

- **Decision:** `inconclusive`
- **Chosen arm:** `f2` — offline F2 contract passed (0 premature listening vs 64 baseline, 0 recoverable first-word loss vs 28 baseline, warm p95 76.0 ms < 300 ms, 0 leaked tracks); real Safari and microphone checks pending
- **Code revision:** `430425f`
- **Model ID:** `qwen3-1.7b`
- **Voice hash:** `voice-64spec-frozen-v1`
- **Seed:** `7107`
- **Input provenance:** `synthetic-spec-offline`
- **Backend mode:** `offline-fake-elora`
- **Clock mode:** `virtual`

## Arm Summary

| Arm | Attempted | Valid | Failed | Timeouts | p50 (ms) | p95* (ms) | Mean (ms) | Max (ms) | Busy Med (ms) | Busy vs S0 | Preview Hit | Revoked | Gaps | Cutoffs |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| baseline_ada06 | 64 | 64 | 0 | 0 | 145.0 | 2142.8 | 466.2 | 2145.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |
| f2 | 64 | 64 | 0 | 0 | 337.5 | 2040.0 | 691.2 | 2040.0 | 0.0 | 1.00x | 0.0% | 0.0% | 0 | 0 |

_*p95 is exploratory on small N._

## Resource & Workload Proxy Cost

| Arm | Busy Mean (ms) | Busy Max (ms) | Discarded ASR (ms) | Discarded LLM (ms) | Useful Qwen Lead (ms) | No-Progress Promos | Input Bytes | Slot-Blocking (ms) | Peak RAM (bytes) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| baseline_ada06 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |
| f2 | 0.0 | 0.0 | 0.0 | 0.0 | 0.0 | 0 | 0 | 0.0 | 0 |

## Pending Checks & Remaining Unknowns

- Pending: safari_cold_starts (0/10 pending): Requires consented real Safari cold starts on client device; simulation cannot prove Safari driver behavior.
- Pending: safari_warm_starts (0/20 pending): Requires consented real Safari warm repeat starts to verify warm tap-to-ready p95 < 300 ms.
- Pending: builtin_or_wired_microphone_plosives_and_quiet_vowels (0/1 pending): Requires real built-in or wired microphone clips beginning with plosives and quiet vowels.
- Pending: bluetooth_route_switch (0/1 pending): Requires physical Bluetooth route switch check; report real hardware delay honestly if above target.
- Unknown: Pre-roll recommendation: keep_220ms_default (220ms loss=0, 400ms loss=0).
- Unknown: Negative control (before first available frame) recoverable=false.

## Next Eligible IDs

- 07, A1

## Reproduction & Rollback

### Reproduce

```sh
go run -mod=readonly ./lab/ada/cmd/trial f2 --seed 7107 --out lab/ada/results/F2/run-001
```

### Rollback

```sh
Set capture feature flag f2_capture_enabled=false to restore the baseline startup path while keeping truthful readiness gating if desired. Ensure optional ready tone remains disabled (ready_tone_enabled=false) until live speaker echo validation completes. On rollback, invoke HandleLifecycle(EventEnd) on active sessions to stop every MediaStreamTrack and clear pre-roll buffers. Re-run: go test -race -mod=readonly ./lab/ada/f2/...
```
