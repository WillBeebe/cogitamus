// Package replay implements the end-to-end deterministic replay and
// counterfactual evaluation engine (Pkg 04) for Cogitamus resilient intelligence.
//
// It integrates the bounded contract, control, world, model, Fari, and evaluation
// layers:
//   - Real Depth (D), Noise (N), Lateral (L), and 360° Viewpoint (C) switches
//     wired into control/router.Router without mocking or control duplication.
//   - Full 32 logical / 27 distinct condition execution with empty/singleton
//     equivalence proofs (none, D, N, L, C) and strict commitment matching.
//   - Moving-cup timeline forks at first disagreement and causal withholding
//     counterfactuals that recompute all affected downstream descendants.
//   - Negative controls (copied-source echo rejection and sustained A->B->B
//     reversal preservation without false flicker suppression).
//   - Offline re-grading with model invocation strictly disabled, canonical
//     archive tamper-fail verification, synthetic worker-ID permutation
//     invariance, and AST blinding enforcement.
package replay
