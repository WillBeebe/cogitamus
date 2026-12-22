# Resilient intelligence in Catena

**Trefoil research program · Design for implementation · Revision 1**

Could a fresh Cogito answer a question accurately after the original observers have disappeared, the coordinator has changed and several surviving records share the same mistake?

The proposed laboratory lets us replay the **same world under different organizations of intelligence**. We change who can challenge whom, which observations they share, where memory lives and which parts go offline. The world, question, resources and standard of proof stay fixed. The most valuable result would be a map of **where cooperation helps, where it amplifies error and which connections we can remove**.

This is a design and handoff. No new experiment has run. All thresholds, budgets and layouts below are proposals.

| Start here | Use it for |
|---|---|
| [Dependency graph](roadmap.svg) and [work packages](roadmap.md) | Assign work in parallel, see prerequisites and know what each team must demonstrate. |
| [Architecture](architecture.md) | Decide what belongs in Cogitamus, Memoria, Nectere and the independent evaluator. Trace a failure through the system. |
| [Experimental protocol](protocol.md) | Compare all 16 combinations and all 113 ways to select and connect the controls. Isolate the effect of overlap and measure recovery. |

## The first demonstration

Two synchronized cameras see a moving cup. The main view suggests **bottom**. The second view is mirrored. A fresh Cogito later gets just the question, “Which side did the cup finish on, in the main camera’s coordinates?” For this demonstration, take the primary observer offline just after both estimates are pinned. The four checks work concurrently on those records. They cannot ask the observer to look again.

1. The depth check traces the proposed position back to the last relevant observation. The horizontal field is missing.
2. A lateral check compares the independently recorded positions and flags a possible conflict.
3. The 360° check considers what would reverse a position. The other camera uses a different frame of reference.
4. The noise check compares nearby readings of the same tracked cup and flags a transient misidentification. It preserves genuine motion.
5. The four first-pass findings are exchanged once. Each check can revise its assessment of the **same claim**. A fixed resolver produces a tentative record, preserving the sources and any disagreement. A fresh reader must answer and cite the evidence before the deadline.

Replay it with the second camera replaced by a copy of the first, with the reflection metadata missing, and with the cup actually changing direction. Sometimes the right outcome is “unknown.” The main study also tests failures before evidence arrives. This example illustrates a possible mechanism. Neither the correct side nor a benefit from all four checks is assumed. The scored panel also includes ordinary cases, misleading corrections and cases a single check can solve.

The memorable demonstration is a **fork at the first disagreement**. Show the identical evidence on two timelines. On one, each control finishes privately. On the other, a challenge reaches a neighbor before either commits. Reveal the answer key only after both timelines close. Point to the earliest message that changed the result. Replay with that message withheld to test the explanation.

## Three separate claims

| Claim | Decisive comparison |
|---|---|
| The whole exceeds the sum of its parts. | Does the joint gain over a common baseline exceed the sum of the four individual gains on the same damaged cases? |
| Overlap caused part of that gain. | Do the same four checks do better when they can exchange intermediate evidence than when they work privately, at the same resource limits? |
| The organization is resilient. | Does it lose less useful service under damage, recover sooner and avoid spreading false claims while keeping healthy performance? |

A system can pass any one of these tests and fail the others. A smaller design that performs equally well at lower cost is a discovery worth keeping.

## Why begin here

| Earlier Catena observation | Consequence for this design |
|---|---|
| In the camera study, clarifying the horizontal axis raised Qwen’s complete records from **14 to 24 of 30**. Text-only Luna review raised the original **14 to 17**, while fresh Qwen recall stayed at **16 of 50**. | Keep a simple schema fix as a strong control. Measure what a new reader can do. Repeating a description cannot create a second camera. |
| Across new paired notes, fixed and learned links both found **14 of 20** pairs, versus **3** with flat retrieval. Neither produced a fully cited two-note answer. | Score retrieval, synthesis and support separately. A learned graph must face a good fixed graph. |
| The [neighborhood study](../../base/neighborhood/README.md) recorded **5,965** detections with a solo strategy versus **5,891** with a council, out of **12,800** simulated incidents. | More deliberation can hurt. Include a simpler competitor allowed to spend the same budget. |
| The local optical listening study recovered a simulated waveform at **0.995** correlation with calibration. Moving the camera made the inherited correction harmful. | Include changes in the environment, stale lessons and an independent verifier that arrives later. |

The camera, retrieval and vinyl studies are development evidence. Their paths in the original Catena workspace are `.main-20261222/nectere/cmd/nectere-live/transfer-study.md`, `memoria/engine/lab/adapt/README.md` and `cogitamus/lab/vinyl/README.md`. This plan does not bundle those studies. For a fresh checkout, package 00 should inventory the available archives before assigning historical replay.

## What the platform should eventually show

- **One claim.** Inspect every source, transformation, challenge, abstention and correction. Distinguish an independent witness from another interpreter of the same observation.
- **One neighborhood.** Silence a Cogito, restrict a link or isolate the neighborhood. See what can still be established locally, what must wait and what was lost.
- **A federation.** Split three neighborhoods, let each continue with its existing grants, reconnect them and inspect competing recollections. Measure the spread and withdrawal of a wrong fact.
- **A lifetime.** Replace every Cogito, both coordinators and the storage replicas in turn. Then ask a newly started reader about events from before, during and after the replacements. Test whether obsolete beliefs disappear as reliably as true ones survive.

The design principle from Trefoil is recursive. **Each part should be useful on its own, able to help a neighbor, and able to say exactly what it can no longer establish when isolated.** The same contract should work for one Cogito, an entire Memoria neighborhood and a federation of Nectere runtimes.

![Dependency graph of the fourteen work packages, with each prerequisite listed in the roadmap](roadmap.svg)
