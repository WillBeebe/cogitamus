# Memoria Advisory Handoff for Frozen Cogitamus Planners

This document codifies the advisory boundary for teacher-to-student [Memoria](https://github.com/WillBeebe/memoria/blob/main/docs/advisory-boundary.md) vote-bank handoff in [Cogitamus](../README.md) (`github.com/WillBeebe/cogitamus/handoff`). Frozen in-process planners may read SHA-256-pinned vote banks and signed Fari teach frames to bias action selection without updating model weights, without storing call transcripts, and without acquiring execution authority.

## Memoria Advisory Invariant

> **Memoria Advisory Invariant:** Memoria outputs (forecasts, smoothed probabilities, domain/partner routing picks, curiosity probes, relay-health rankings, and teacher vote posteriors) are strictly advisory.
> 1. **Zero authority:** Memoria never grants permissions, issues or revokes Nexum `TaskLease`s, validates or overrides `WitnessReview` gates or Accords, alters signed `GoalPlan` DAGs, authorizes Comlink `dial`/`answer`/revocations, or mutates frozen model weights.
> 2. **Zero transcripts & observation separation:** Memoria accepts only bounded discrete outcomes and metadata; raw speech, transcripts, prompts, and test answers never enter snapshots, and forecasts/advice never re-enter observed outcome streams.
> 3. **Fail-safe abstention:** Unpinned, missing, stale, tampered (SHA-256 mismatch), noncanonical, or tied Memoria state must abstain without altering authoritative caller controls or baseline routing.

## Authority vs. Advisory Boundary Across Catena

| Catena Layer ([`collection.json`](https://github.com/WillBeebe/catena/blob/main/collection.json)) | Authoritative State & Gates | Memoria Advisory Scope (Subordinate) |
| :--- | :--- | :--- |
| `01 · Transport` — **Comlink** | `X25519`/`HKDF-SHA256`/`AES-256-GCM`/`Ed25519` circuits, explicit owner consent & revocations, RAM-only switch, live delivery outcomes | Metadata-only relay health routing; zero speech or ciphertext visibility |
| `02 · Agreements` — **Nexum** | `TaskLease` generation fencing, `ArtifactStore` SHA-256 handoffs, `CausalSoDGraph` witness separation, `WitnessReview`, Public/Paillier Accords | None (optional read-only metadata tags only; never alters acceptance hashes or settlements) |
| `03 · Grammar` — **Fari / faric** | `fari/stream/v1` wire framing, closed vocabularies, compiled pure rules ([`handoff/policy.fari`](../handoff/policy.fari) → [`policy_gen.go`](../handoff/internal/policy/policy_gen.go)) | Deterministic `allow_handoff`, `abstain_precision`, `accept_publish`, and `preserve_frozen_weights` predicates; zero mutable state |
| `04 · Runtime` — **Nectere** | `GoalPlan` DAG, workspace path leases, restart recovery, `ExplicitModelPin`, quota gates, peer auth | Opt-in routing, shift guards, curiosity probes, mesh partner recall, and duration/refinement annotations |
| `Research` — **Memoria** | Own SHA-256 snapshot integrity, canonical JSON decode, `TeacherVotes` posterior arithmetic ([`routing/forecast.go`](https://github.com/WillBeebe/memoria/blob/main/routing/forecast.go)) | Advisory hints for downstream consumers; SHA-256 detects alteration, never authenticates writers or ground truth |
| `Research` — **Cogitamus** | Local [`base/handoff.Seal`](../base/handoff/handoff.go)/`Open` framing, frozen-weight evaluators ([`teaching`](../teaching/teaching.go), [`review`](../review/review.go)) | Teacher-to-student vote-bank handoff (`T = 8.0`) in [`handoff/`](../handoff/blend.go) and pinned observed counts in [`base/memoria`](../base/memoria/memoria.go) |

## Vote-Bank Snapshot Schema, Visibility Point & Separation

Teacher forecasts are stored separately from observed outcome rooms so forecasts can never pollute verified observations (see [Memoria numeric handoff](https://github.com/WillBeebe/memoria/blob/main/docs/handoff.md) and [`AGENTS.md`](../AGENTS.md)):

- **Separate schema:** [`handoff/bank.go`](../handoff/bank.go) writes canonical JSON snapshots at `<room>/<sha256>.json` (`<= 4096` bytes) under `"schema":"cogitamus-votes-v1"`:
  ```json
  {"schema":"cogitamus-votes-v1","room":"<room>","previous":null,"writers":1,"counts":[27 uint32],"registry":"<64-hex>"}
  ```
  - `room` matches `^[a-z0-9][a-z0-9_-]{0,62}$`; `previous` is `null` or a 64-hex SHA-256 parent pin; `writers` is `1..1_000_000`; `counts` holds nine `(a, b) ∈ [0..2]²` cells × three actions (`A, B, C`) with each cell sum `<= 1_000_000` (`MaxCellVotes`); `registry` is the SHA-256 of the canonical sorted unique contributor ID array in `<room>/<sha256>.ids`.
  - **Cross-contamination check:** `handoff.Open` rejects observed `"tell-abc-v1-..."` rooms, and [`base/memoria.Read`](../base/memoria/memoria.go) rejects `"cogitamus-votes-v1"` vote banks.
- **Duplicate & stale rejection:** `Publish(dir, room, expected, contribs)` checks `policy.AcceptPublish` (`expected == current`, no duplicate contributor ID within the batch or historical `<base>.ids` registry, valid per-cell caps, writer cap `<= 1_000_000`). `Preview` computes the deterministic next SHA-256 without touching disk.
- **Visibility-point invariant & recovery:**
  - `Publish` acquires `<room>/.publishing`, writes and fsyncs `<version>.ids`, writes and fsyncs `<version>.json`, and **only then** atomically replaces `<room>/current` (the visibility point).
  - `<room>/current` may only ever reference a `version` whose `.json` digest equals `version` and whose `.ids` digest equals `snapshot.registry`.
  - After confirming no publisher process is live, `RecoverLock(dir, room)` clears an abandoned lock and verifies `<room>/current` against both `.json` and `.ids`: an interruption *before* the `current` swap leaves the prior base intact so retrying `Publish` succeeds deterministically; an interruption *after* the swap leaves the new `version` visible so retrying the old base fails cleanly with `ErrStaleBase` (no double-counting).
- **Pinned verification & Fari transport:** `Open(root, room, version)` **never** follows mutable `<room>/current`. It bounds reads to `4096` bytes, verifies `sha256(raw) == version`, round-trips canonical JSON (`bytes.Equal(json.Marshal(s), raw)`), and validates schema, room, and bounds. `SealVoteBank` / `OpenVoteBank` pack `(opcode, version, room, pin, 27 vote counts)` into nonzero `uint16` limbs (`<= fari.MaxTokensV1`) inside a single Ed25519-signed Fari teach frame via [`base/handoff`](../base/handoff/handoff.go), requiring exact `expectedPin` equality on open.

## Adaptive Precision, Score Blending & Fail-Safe Abstention

- **Adaptive minimum-decimal precision ([`handoff/precision.go`](../handoff/precision.go)):** `FormatPrecision(votes, Auto)` uses exact integer half-up rounding `(200 * count * scale + total) / (2 * total)` across `0..5` decimal places and selects the shortest width preserving a unique leader. Governed by `policy.AbstainPrecision`, it abstains (`Abstained: true`, `Places: -1`) when a cell is unseen (`support == 0`) or remains tied through five decimals. `FormatPrompt` accepts only 2–6 symbol `{A, B, C}` histories and rejects raw transcripts or free text (`ErrInvalidInput`).
- **Frozen student blending ([`handoff/blend.go`](../handoff/blend.go)):** Matching `memoria/handoff/votes.fari` and [`routing/forecast.go`](https://github.com/WillBeebe/memoria/blob/main/routing/forecast.go), `TeacherVotes.Posterior(logits, T)` computes:
  ```text
  weight[k] = exp((logits[k] - max(logits)) / T) * (1 + votes[k]),   P[k] = weight[k] / sum(weight)
  ```
  with `DefaultTemperature = 8.0`. `LinearFrozenStudent` freezes all parameters at construction and exposes `WeightsDigest()` so callers and tests can verify zero weight updates.
- **Unseen-context abstention & tamper fail-safe:** `Blend` and `Planner.Decide` gate every lookup through `policy.AllowHandoff` and `policy.PreserveFrozenWeights`:
  - **Unseen context (`support == 0`):** abstains (`UsedTeacher: false`, `Abstained: true`, `FallbackReason: "unseen_context"`) and returns exact bare frozen student `BareSoftmax(logits)` (`T = 1.0`) without flattening logits.
  - **Tampered or unverified snapshot/envelope:** any SHA-256 mismatch, noncanonical JSON, wrong room, bad Fari signature, or pin mismatch records `VerifyErr`, abstains (`UsedTeacher: false`, `Abstained: true`, `FallbackReason: "tampered_or_unverified"`), and falls back cleanly to the bare frozen student.

## Caller Flows (Normal Path & Error Path)

**Normal path** (verified SHA-256 snapshot or signed Fari frame):

```go
pin, err := handoff.Publish(dir, "planner-votes-r0", "", []handoff.Contribution{teacherBatch})
r, err := handoff.Open(os.DirFS(dir), "planner-votes-r0", pin) // pinned read; ignores current
env, err := r.Seal()                                           // single signed Fari teach frame
planner, err := handoff.NewPlannerFromEnvelope(student, env, pin, handoff.DefaultTemperature)
dec, err := planner.Decide(a, b) // dec.UsedTeacher == true, frozen student weights unchanged
```

**Error / abstention path** (tampered bytes, pin mismatch, or unseen context):

```go
// Tampered envelope or mismatched pin: OpenVoteBank returns ErrDigestMismatch / ErrPinMismatch.
// NewPlannerFromEnvelope records p.VerifyErr() non-fatally; Decide falls back to bare student.
planner, _ := handoff.NewPlannerFromEnvelope(student, tamperedEnv, expectedPin, handoff.DefaultTemperature)
dec, _ := planner.Decide(a, b)
// dec.UsedTeacher == false, dec.Abstained == true, dec.FallbackReason == "tampered_or_unverified",
// dec.Action and dec.Probabilities equal BareSoftmax(student.Score(a, b)).
```

## Offline Replay Evidence & Limits

[`handoff/handoff_test.go`](../handoff/handoff_test.go) runs a deterministic 32-room × 9-context × 4-draw (`1,152`-decision) offline replay with a frozen `LinearFrozenStudent`, 16 noisy teacher forecasts per room/context published into versioned SHA-256 vote banks and sealed in Fari teach frames, and zero weight updates (`WeightsDigest()` unchanged):

| Arm (`N = 1,152`, frozen student weights) | Correct | Accuracy | Mean Log Loss (nats) | Notes |
| :--- | ---: | ---: | ---: | :--- |
| Bare frozen student (`T = 1.0`) | `405` | `35.16%` | `1.206` | No room memory |
| Advisory vote-bank handoff (`T = 8.0`, verified pin) | `859` | `74.57%` | `0.837` | `+39.41 pp` lift; weights byte-identical |
| Negative control: swapped-room pin | `382` | `33.16%` | — | Proves room-pin specificity |
| Negative control: tampered Fari envelope | `405` | `35.16%` | `1.206` | `1,152/1,152` abstained; exact bare fallback |

**Operational limits:** As documented in [Memoria's numeric handoff study](https://github.com/WillBeebe/memoria/blob/main/docs/handoff.md), a stale vote bank whose underlying room law has shifted can score worse than an unassisted student. Keep vote banks isolated from observed outcomes ([`base/learn.go`](../base/learn.go), [`base/memoria/events.go`](../base/memoria/events.go)), evaluate against a no-memory baseline when environments drift, and pin digests independently of mutable directory pointers.

## Verify Locally

```sh
cd cogitamus
gofmt -l ./handoff
go vet ./handoff/...
go test -mod=readonly -race -count=1 -v ./handoff/...
go test -mod=readonly -run '^$' -bench '^BenchmarkOfflineReplay$' -benchmem ./handoff/...
go test ./lab/check
```

## Related References

- [Cogitamus README](../README.md) · [Working on Cogitamus](../AGENTS.md) · [Lab Guide](../lab/README.md) · [First Routing Trial](../lab/lessons/README.md)
- [Base Signed Handoff](../base/handoff/handoff.go) · [Base Memoria Counts](../base/memoria/memoria.go) · [Recursive Neighborhood Reader](../base/neighborhood/README.md) · [Deterministic Teaching Baselines](../teaching/teaching.go) · [Memory Reader](../teaching/reader.go) · [Review Policy](../review/review.go)
- [Memoria Advisory Boundary](https://github.com/WillBeebe/memoria/blob/main/docs/advisory-boundary.md) · [Memoria Numeric Handoff](https://github.com/WillBeebe/memoria/blob/main/docs/handoff.md) · [Catena Roadmap](https://github.com/WillBeebe/catena/blob/main/ROADMAP.md)
