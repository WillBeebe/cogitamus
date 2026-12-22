# Implementation roadmap

[Overview](README.md) · [Architecture](architecture.md) · [Protocol](protocol.md) · [Open graph](roadmap.svg)

**First handoff** — Assign 00 to one contract owner. Once its example and boundaries are accepted, 01, 02 and 03 can proceed independently. The first deliverable is 04, a replayable demonstration of one decision under every control mask. It should be useful even if every cooperative design loses.

**Two independent lines of evidence** — Packages 05, 08 and 10 ask whether cooperation improves answers and can be learned. Packages 07, 09 and 11 ask what service survives damage and replacement. Package 06 supplies the real host boundary to both. A negative result on one line does not cancel the other.

![Research and implementation dependencies, with exact prerequisites below](roadmap.svg)

## Dependency ledger

Every row is a work package. The third column lists all direct prerequisites. Deliver the named artifact even for a negative scientific result. Do not turn a failed integrity check into a scientific result.

| ID | Package | Requires | Proposed owner and exclusive working area | Handoff |
|---|---|---|---|---|
| 00 | Freeze the contracts | — | Integration lead · `cogitamus/lab/resilience/spec` | Pinned inputs, vocabulary, budgets, one complete episode |
| 01 | Worlds and evidence | 00 | Fixture team · `resilience/world` | Public stream, sealed truth, historical adapter |
| 02 | Controls and routing | 00 | Cognition team · `resilience/control` | Four independent switches and two exchange policies |
| 03 | Faults and scoring | 00 | Independent evaluation team · `resilience/eval` | Seeded schedules, grader, accounting and replay checks |
| 04 | First replay | 01, 02, 03 | Integration lead · `resilience/replay` | One trace, every mask, private and overlapping branches |
| 05 | Factorial screen | 04 | Measurement team · `resilience/study` | Full simulated matrix, pilot variance, costed confirmation plan |
| 06 | Coordinator bridge | 04 | Host team · `nectere/experiments/resilience` | Go host, Memoria peer, signed Fari parity and failure receipts |
| 07 | Trefoil topology | 04 | Graph team · `resilience/topology` | Exhaustive loss catalog, alternate wirings, capacity simulator |
| 08 | Fresh-reader test | 05, 06 | Model evaluation team · `resilience/visual` | Locked comparison with actual model receipts and uncertainty |
| 09 | Live isolation | 06, 07 | Runtime reliability team · `nectere/experiments/resilience/drills` | Process loss, partitions, recovery and retraction traces |
| 10 | Learn the connections | 08 | Memory team · `memoria/engine/lab/resilience` | Frozen graph revisions and comparison against fixed policies |
| 11 | Replace every part | 09 | Continuity team · `nectere/experiments/resilience/continuity` | Generation ledger, in-service replacement and rollback proof |
| 12 | Transfer and replication | 10, 11 | Independent replication team · `resilience/transfer` | Fresh worlds, new domains, unseen placements and counterexamples |
| 13 | Decide what ships | 12 | Cross-project reviewers · evidence catalog and opt-in design | Conditional recommendation, rollback contract, retained negatives |

Short paths beginning with `resilience/` are relative to `cogitamus/lab/`. All working areas are proposed. The original studies remain read-only inputs. Keep the contract version fixed across teams. If it must change, issue a new version and invalidate only the downstream artifacts that depend on it.

## Acceptance by package

### 00–04 · First replay

**00 · Freeze the contracts.** Record source revisions, file digests for local changes, model identities, schemas, split ownership, event order, time units, cost limits and the verification boundary. Resolve the v1 and v2 host split with a fixture exchange before sharing Go code. Supply a sample with a missing estimate, a valid correction, a duplicate and a late answer. An independent reviewer must be able to grade it by hand. Reject access to the answer key from any worker-facing type or input.

**01 · Worlds and evidence.** Reconstruct the historical camera records without invoking a model. Confirm 14/30 and 27/30 complete original records and the 16/50 versus 22/50 fresh-reader comparison. Preserve the horizontal and reviewer follow-ups. Then generate new two-view histories with objectively distinguishable alternatives and opaque IDs. Verify identical observable streams can coexist with different sealed keys on an ambiguous case. No worker can discover the key from an ID, filename, rendering order or branch name.

**02 · Controls and routing.** Implement the four [control contracts](architecture.md) in Go with Fari decisions where supported. Test each in isolation, wrong-way corrections, abstention, duplicated roots and stale estimates. A disabled check must send nothing. For identical inputs, prove the empty and singleton paths have identical routing, timing and accounting across the two modes. A challenge may never manufacture a source.

**03 · Faults and scoring.** Keep the evaluator independent of the policy. Supply hand-calculated fixtures for additive, synergistic and harmful outcomes, equal marginals with correlated errors, a lost required citation, a late correct answer and a missing worker. Verify that reordering branches does not change the fault schedule. Recompute the full interaction decomposition and recover the joint score exactly. Count incomplete runs.

**04 · First replay.** Fork the same moving-cup episode at the first disagreement. Show the private and overlapping timelines, first changed message, memory revisions, reader answers and late key reveal. Include one copied-source case and one true reversal. Verify all 32 logical conditions, replay with a candidate message withheld, and regenerate grades from saved inputs with model access disabled. A changed archive must fail verification. Synthetic or scripted responses must be labeled as such.

### 05–09 · Two lines of evidence

**05 · Factorial screen.** Run the [21-trace matrix](protocol.md), then the complete offline screen of 113 control designs × 3 noise regimes × 64 loss subsets per world. Check whether copied observations worsen outcomes and whether a perfect source still exposes reader failures. Compare private, full and sparse exchange. Verify that each graph can be reproduced from a mask and the list of active challenge edges. Produce per-world paired rows, uncertainty estimates, a lower-cost alternative and a proposed upper bound on paid calls for 08. Draft the confirmation manifest. A simulator tuned to reward exchange is an invalid test of intelligence.

**06 · Coordinator bridge.** Use a dedicated Nectere host and a separate Memoria process. Demonstrate equal logical outcomes for an in-process reference, two local processes and a disconnected replay. Check scope rejection, unauthorized forwarding, shared budget exhaustion, expiry, wrong generation, lost acknowledgment and replay after restart. Keep signed recall compatible. Add control conversations under a separate version only when required. The production daemon, default planner, ordinary recall and existing memory publications must remain unchanged.

**07 · Trefoil topology.** Recompute the proposed wiring from its edge list. Check counts, degree and triangles. Validate connectivity against an independent traversal for every loss set. Report a minimal cut or a verified lower bound, stranded service and busiest surviving vertex. If all losses through four pass on the degree-five graph, explicitly remove one vertex’s five neighbors to demonstrate a cut. Include a connected graph with zero usable evidence and a partition where local questions still succeed. Compare distinct physical failure domains at equal nominal capacity.

**08 · Fresh-reader test.** Use a separate live pilot to check variance, latency, provider drift and cost. Freeze the powered sample size, request ceiling and confirmation manifest before switching to new synthetic worlds, blinded model calls and no held-out feedback. Freeze the reader while varying who supplies evidence, then freeze evidence while varying readers. Publish all masks and contrasts, including timeouts, unsupported answers, paired wins and losses, cost and common-source failures. An independent scorer must reproduce the figures without provider access. If underpowered, label the result a pilot.

**09 · Live isolation.** Use isolated lab workers with the same logical IDs as 07. Reproduce a representative subset of healthy, random, targeted and shared failures on actual processes. Remove each coordinator independently, then partition them. Compare simulated and observed timing, locally answerable requests, blocked publications and delayed corrections. Show recovery without a duplicate effect or an expanded grant. Document correlated dependencies that one host cannot test.

### 10–13 · Learning, continuity and transfer

**10 · Learn the connections.** Ask Memoria to propose room links and which expert to consult from independently resolved practice misses. Separate the two choices in matched ablations. Pin every wave and test fresh readers with empty, preloaded and updated memory. Compare with fixed links, flat search and the best simpler policy from 08. Include rare events and changed conditions. A graph that reorganizes without improving service earns no learning claim.

**11 · Replace every part.** Demonstrate continued reads, controlled suspension of writes, stale-owner rejection and rollback during replacement of all original workers, coordinators and replicas. Record every generation until the original population reaches zero. Ask about earlier events with fresh principals and original access limits. Verify that a withdrawn fact stays withdrawn. Report unavailability even when recovery is correct.

**12 · Transfer and replication.** Have a separate evaluator recreate the primary result on new scene families with the original design frozen. Repeat with a different model placement, multi-room books and delayed-verifier vinyl. Evaluate the current fixed and learned options under the same replacement schedules. Test the reverse transfer as well. Publish where the benefit vanishes or reverses. If neither option beats the incumbent, keep the incumbent.

**13 · Decide what ships.** For each environment recommend the least expensive design that meets the locked quality, safety and recovery criteria. Specify activation conditions, failure fallback and rollback pins. Retain scoped positive and negative findings under Memoria’s evidence policy. A production proposal requires an opt-in shadow comparison and separate review before any default changes. A verified research harness alone is a valid deliverable.

## Handoff checklist

Each team returns its contract version, input and output digests, reproduction procedure, resource ledger, acceptance checks, one failure trace, unresolved limits and downstream dependencies. Report checks as passed, failed or untested. Distinguish synthetic simulation, archived inference, new model calls and physical process faults in every artifact.

The first four work packages after 00 require no paid inference, camera capture, microphone access, remote calls, weight updates or production changes. For later work, keep Go and Fari as the implementation languages, run package tests and race checks, verify generated policy parity, and replay the relevant historical evidence. Use existing cross-repository checks only after confirming which module paths and fixtures they resolve.
