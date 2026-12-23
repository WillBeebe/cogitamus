// Package screen113 implements Cogitamus Pkg 05's complete offline factorial
// screen across all 113 undirected challenge graphs x 3 noise regimes x 64
// six-slot outage subsets (= 21,696 scheduled conditions per world) per
// docs/resilient-intelligence/protocol.md §2 and §4.
//
// Every distinct condition executes the real replay switch adapters and blinded
// 2-pass router (replay.NewConfiguredRouter + router.RouteEpisode +
// replay.AnswerProbes + grader.GradeEpisodeResolutions) for arbitrary partial
// challenge graphs. Canonical receipt sharing is applied strictly when
// effective blinded inputs (observations, estimates, view readings, probes,
// observer outages, per-turn effective active control masks and edges after
// offline suppression, budgets, and policy) match identically, while retaining
// all 21,696 assigned rows in the analysis.
//
// This package uses only the Go standard library and existing lab/resilience
// packages, with zero global math/rand usage and strict split separation
// between SplitSelection and SplitConfirmation/SplitReplication worlds.
package screen113
