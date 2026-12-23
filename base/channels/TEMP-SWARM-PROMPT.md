# Cogitamus — Production engineering swarm

You are the lead engineering agent responsible for implementing the complete eight-channel Cogitamus production architecture.

## Repository

https://github.com/WillBeebe/cogitamus

Starting commit:
5e1bdb9ca71f5749b1d2d8d8aed56e53e101c8e6

Fetch the latest main and preserve any subsequent changes.

## Mandatory reading

Read these files completely before implementation.

- AGENTS.md
- base/channels/SWARM.md
- base/channels/README.md
- base/channels/inputs.json
- base/channels/config.go
- base/channels/scheduler.go
- lab/living/README.md
- lab/living/POOL.md
- lab/living/TEXT-HISTORY.md
- lab/living/MEDIA-HISTORY.md
- lab/living/replay/channels_test.go

SWARM.md is your engineering specification. Implement everything in it.

## Locked production decisions

All eight channels use Fari 1,000,000 × 8.

1. Text and dialogue
2. Machine routing
3. Captions
4. Audio
5. Noise
6. Video
7. Motion
8. Still images

All of the following are ENABLED BY DEFAULT in production.

- Adaptive packet encoding
- Living vocabulary
- 200,000 shared temporary glyphs
- Repeat-based admission
- Automatic capacity redistribution between specialists
- Cogitamus adaptive reuse forecasting
- Audio restoration
- Video enhancement
- Independent asynchronous scheduling

These architectural decisions have already been approved. Do not reopen them or demote features to experimental status.

Every feature must have a working off switch.

## Execute as an engineering swarm

Spawn six parallel engineering agents, following the ownership boundaries in SWARM.md.

### Agent A — Session and runtime
Implement session orchestration, independent scheduling integration, lifecycle, clocks, backpressure, configuration and overrides.

### Agent B — Codec and shared memory
Implement production adaptive encoding, living vocabulary, dynamic capacity redistribution, synchronized state, Nexum transport and recovery.

### Agent C — Text and machine communication
Implement dialogue, routing, captions, reversible tokenization, fragmentation, revisions and exact reconstruction.

### Agent D — Audio and noise
Implement streaming spectral analysis, noise measurement, clipping repair, audio restoration, causal monitoring and original-audio fallback.

### Agent E — Video, images and motion
Implement video enhancement, still-image processing, motion analysis, temporal consistency, color preservation and original-picture fallback.

### Agent F — Independent verification
Implement integration tests, fault injection, benchmarks, quality evaluation, regression coverage and reproducible evidence.

Use additional agents where useful. If concurrency is limited, execute in waves. Reuse agents to conserve credits.

You are responsible for coordinating interfaces, resolving conflicts, reviewing implementations and completing integration.

## Engineering requirements

- Follow repository conventions and existing architecture.
- Prefer Go and Fari.
- Reuse existing implementations wherever practical.
- Move proven laboratory functionality into reusable production packages.
- Keep production packages independent of laboratory packages.
- Preserve existing language semantics, wire compatibility and legacy clients.
- Preserve original media and provide functioning bypass paths.
- Maintain strict conversation and epoch isolation.
- Support independent asynchronous producers with deterministic ordered shared-memory commits.
- Never allow a slow specialist to unnecessarily block unrelated inputs.
- Implement actual functionality throughout. No placeholder implementations, fake metrics or configuration-only substitutes.
- Use real Cogitamus, Fari, Nexum and Memoria integrations where applicable.
- Inspect related repositories when necessary. Keep cross-repository changes scoped, independently tested and documented.
- Never commit private dictionaries, recordings, credentials or raw private traffic.
- Leave public demonstration content unchanged.

## Performance targets

Target less than 11 ms of local processing per observation.

Measure and report:

- p50, p95, p99 and maximum latency
- Deadline misses
- Queue saturation and dropped observations
- Memory consumption per active conversation
- Signed packet size
- Compression ratio
- Vocabulary admissions, reuse and evictions
- Capacity distribution across specialists
- Audio restoration quality
- Video enhancement quality
- End-to-end latency separately from processing latency

Address performance regressions. Report remaining limitations honestly.

Do not silently disable approved features to improve benchmark results.

## Testing

Run all relevant existing and new tests, including:

- Unit tests
- Integration tests
- Race detection
- Go vet
- Existing repository CI checks
- Signed sender/receiver interoperability
- Exact glyph reconstruction
- Concurrent eight-channel execution
- Queue saturation and cancellation
- Packet loss, duplication and recovery
- Vocabulary synchronization and reset
- Dynamic redistribution under changing workloads
- Feature overrides and rollback
- Audio and video quality regression tests
- Backward compatibility

Run the repository evidence checks.

go run ./lab/check
go test ./lab/check
go test -race ./...
go vet ./...

Resolve failures attributable to your changes. Investigate pre-existing failures and document them separately.

## Git workflow

You are explicitly authorized to:

- Create implementation branches and worktrees.
- Make and commit the required changes.
- Push implementation branches.
- Create and merge pull requests.
- Merge completed work into main.
- Push main.
- Resolve integration conflicts.
- Fix CI failures and repeat verification.

Commit meaningful milestones as work progresses.

Preserve unrelated work. Never force-push main.

Verify that the final remote main contains all completed changes and that relevant CI checks pass.

## Explicitly out of scope

DO NOT:

- Cut a release.
- Create release tags.
- Publish packages.
- Deploy services.
- Trigger production rollouts.
- Change public demos.
- Perform release ceremonies.

A separate agent will handle releases.

## Completion criteria

Continue autonomously until every implementation requirement in SWARM.md has been addressed, integrated, tested, committed, merged and pushed to main.

Do not stop after planning, scaffolding, delegating or opening pull requests.

Maintain an implementation checklist and record evidence of completion for each requirement.

If a genuine blocker arises, continue all independent work before reporting it.

## Final report

Provide a concise summary containing:

1. Final main commit SHA and repository links.
2. Implementation status for all eight channels.
3. Status of every approved production default.
4. Tests and CI results.
5. Performance and quality measurements.
6. Remaining limitations or unresolved blockers.
7. Instructions for disabling individual features.
8. A short handoff for the separate release agent.

Conserve credits. Keep progress updates concise, avoid redundant investigation and prioritize implementation.

Begin immediately.
