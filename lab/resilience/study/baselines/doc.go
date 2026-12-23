// Package baselines implements the Cogitamus Pkg 05 Additional Baselines
// specified in docs/resilient-intelligence/protocol.md §2:
//
//   - (a) Schema-only baseline: compares legacy 4-code single-axis position
//     ring (fari.Depth=8 / historical single-axis ring) against explicit
//     horizontal wording and separated two-axis (Horizontal+Vertical) schema
//     across matched synthetic worlds and pinned historical fixtures, isolating
//     pure schema gain from cooperation.
//   - (b) Spend-the-savings baseline: gives a single reader extra
//     reconsideration passes AND a repeated-reader ensemble the full joint DNLC
//     call/token/byte budget via model.AuditedInvoker, alongside an
//     independent-origin-restricted majority vote counting each distinct
//     spec.SourceRoot at most once per claim.
//   - (c) Five measurement probes: empty_memory, shuffled_history (keyed
//     ChaCha8 turn/observation permutation), copied_observations (duplicated
//     Primary records sharing SourceRoot & ParentIDs under new agent/obs IDs),
//     perfect_memory (strictly labeled diagnostic-only known-correct memory
//     exposing reader-only ceiling/failures), and deterministic_reader (blinded
//     query reader over identical admitted records, never touching truth).
//   - (d) Communication placebo + field-mismatched stress test: delivers
//     equal-size uninformative acknowledgment messages over identical
//     ChallengeEdges with identical serialization, FIFO queueing, and peer-byte
//     budget accounting (verifying zero spurious placebo gain vs private), plus
//     a separate stress test comparing relevant vs field-mismatched challenges.
//
// Every random draw uses crypto/sha256-keyed math/rand/v2.NewChaCha8 (zero
// global math/rand), and worker/reader execution paths never receive sealed
// ground truth.
package baselines
