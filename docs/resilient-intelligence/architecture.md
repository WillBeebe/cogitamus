# How the laboratory fits Catena

[Overview](README.md) · [Protocol](protocol.md) · [Work packages](roadmap.md)

## Design decision

Put the reusable experiment in **Cogitamus**. Put access to live workers and the two coordinators behind an opt-in **Nectere** host. **Memoria** owns scoped, versioned memory and can recommend where to look next. A separate evaluator owns ground truth and the clock for simulated worlds. An experiment should be replayable without the model service that produced it.

A **control** is a decision rule with a specific input, action and observable failure. A **Cogito** is a replaceable worker that can run one or more rules. A **neighborhood** is a set of workers with a local view, service budget and ability to answer a specified subset of questions when disconnected. Vary these independently. Switching off a rule and losing the worker that hosts it are different interventions.

## One episode

```mermaid
flowchart TB
    W["World generator"] -->|observable stream| I["Host admission and source IDs"]
    W -->|sealed key| J["Independent evaluator"]
    F["Sealed fault schedule"] -->|delay, mask or alter observations| I
    F -->|availability and link events| H["Nectere host"]
    I --> P["Primary observer"]
    I --> A["Alternate observer"]
    P --> B["Pinned estimates and evidence references"]
    A --> B
    B --> K["D · N · L · C checks"]
    K -->|one bounded exchange if enabled| K
    B --> R["Fixed resolver"]
    K -->|final proposals| R
    R --> M["Memoria coordinator · tentative view"]
    H <-->|signed Fari over Comlink| M
    Q["Question only"] --> T["Fresh reader"]
    T <-->|scoped recall| H
    T -->|seal answer and citations| J
    H -.->|receipts and resource use| J
    J -.->|verified practice only| U["Propose next graph revision"]
    U -.->|host validates between episodes| M
```

The evaluator is outside the service path. It does not answer questions, vote, select a fallback or reveal fault labels. During confirmation the practice path is closed. In a distributed run, no hidden central queue may deliver evidence across a partition. The evaluator may collect each side’s receipts after recovery.

### What stays the same across experiments

Each workload supplies a stream of observations, a type of claim, a question or prediction deadline, a definition of sufficient evidence and an independent way to settle the claim. The common host handles time, placement, grants, faults, cost and replay. The common scorer works with settled outcomes and their denominators. Adding a workload should require no new branch in the scheduler.

| Workload | Depth | Noise | Lateral | 360° | Independent check |
|---|---|---|---|---|---|
| Scene | Trace an attribute to the correct event | Separate flicker from motion | Compare two views | Test a reflected coordinate frame | Hidden scene state |
| Books | Trace each premise to its passage | Identify OCR errors and duplicates | Reach another authorized room | Test an alternate identity or edition | Held-out source passages and adjudicated answers |
| Vinyl | Trace a note to groove position and time | Check tracking jitter | Compare another optical path or the stored score | Test a rival speed, phase or record identity | Stylus signal released after commitment |
| Runtime | Trace a decision to its prerequisites | Distinguish jitter from sustained failure | Ask a separate neighborhood | Test planned downtime against unexpected loss | Independent service and recovery receipts |

Support three execution modes. **Replay** consumes recorded inputs and model receipts to reconstruct a known outcome. **Counterfactual replay** forks a sealed prefix, changes one intervention and recomputes all affected descendants. **Live trial** obtains new observations and measured service times. Keep branch-local memory and budgets. Identical cached inputs can save physical computation, but charge the original work to every logical branch and report actual expenditure separately. A branch requiring an unavailable response remains incomplete.

The key order is observe, propose, exchange, resolve, freeze, answer, seal and grade. A working view is built on the Memoria side under local host control. The Nectere side receives a read capability for the frozen result. No control receives a question from a future turn. In the vinyl workload, each committed audio block takes the place of an answer.

### Four control switches

These are working definitions for the first experiment. The **360°** switch means trying the strongest alternative interpretation, including a change of viewpoint. A physical panoramic camera would be a separate sensor treatment.

| Switch | Distinct job | Permitted output | Negative control |
|---|---|---|---|
| **D · Depth** | Follow the proposed field through record, observation and source. Check subject, axis, time and parent observations. The reader and evaluator handle joins later. | A supported value, a missing dependency or a request to check a specific reference. | An elaborate derivation still points to the wrong object. |
| **N · Noise** | Compare nearby readings of one tracked source. Estimate whether a fluctuation is transient or a sustained change using a fixed practice-calibrated rule. | Reliability flag, disputed interval or proposed repair with time bounds. | A true reversal looks like an outlier. |
| **L · Lateral** | Compare a separately produced peer estimate against the primary. Identify shared origins and conflicts across peers or rooms. | Corroboration, contradiction or an explicit echo with source IDs. | Two models interpreted the same bad frame. |
| **C · 360°** | Construct one rival explanation and test a discriminating fact, such as mirrored coordinates, a different referent or reversed causal order. | Rival, distinguishing test and its result, including unresolved. | Reflection metadata is genuinely absent. |

Treat time as part of every receipt. A separate longitudinal study varies learning, forgetting and replacement. It does not silently add a fifth switch to this factorial.

### What actually overlaps

Use six stable slots per neighborhood in the first panel. **P** and **A** produce primary and alternate estimates independently before any conversation. **D, N, L, C** each occupy a different slot. The host, resolver, reader and two coordinators have separate logical identities. Record which share a process. Their outages are explicit later treatments. Rotate roles across equivalent physical slots between paired blocks. Retain failed and inactive slots in the roster. Use identity-preserving placements within a matched comparison.

- **Common input.** The two observers see their assigned views. Every mask has the same observations, basic coordinate schema, allowed evidence, typed baseline and resolver. Primary and alternate results remain available to the baseline when present. The lateral switch changes how they are compared. It never unlocks a camera.
- **First pass.** Each active check sees its fixed view and submits one private finding before seeing peers. Keep receipt hashes so this pass can be shared across counterfactual branches only when the full inputs are identical.
- **Second pass.** In private mode each check reviews its own work. In overlap mode it receives eligible first-pass challenges in a deterministic order and may revise once. Reserve identical input capacity and work limits. A check can point to an already authorized source, never convey a hidden room, a new grant or a free extra observation. One generation of messages prevents recursive voting.
- **Resolution.** Always run the same blinded resolver on baseline estimates and final proposals. Remove worker names and treatment labels. Keep source IDs, transformations, role semantics and dissent. Check source reachability, subject, time, expiry and type. Count each origin once per claim. For the first deterministic reference, keep a valid primary value absent a supported contradiction, use an unambiguous alternate for a missing field, accept an evidenced correction only when it resolves the conflict under the frozen rule, otherwise preserve unknown. Freeze tie handling and conflict tests on practice. A more capable resolver is a separate experiment.
- **Fresh use.** Issue an independent request with the question and a fixed recall capability. The reader sees no frames, prior conversation, worker identities, answer key or examiner corrections. Count the retrieved evidence and final context. Grade answer, citations and timing separately. Run a deterministic query over the same records as a diagnostic for reader limitations.

For example, D independently flags “horizontal coordinate missing,” L points to an alternate observation and C identifies the coordinate transform. In pass two D can use both peer findings to check the proposed repair. No third message round is available. A mirror of the original frame can test a transformation, but it still has one physical origin. Withhold each implicated message in a new, fully recomputed branch. An unchanged answer weakens that explanation.

## Keep the graphs separate

| Graph | Nodes and edges | Intervention |
|---|---|---|
| Physical dependency | Process, host, model service, camera, clock, replica, power or network domain | Take out one shared dependency and every placement relying on it. |
| Communication | Reachable links, latency, bandwidth, queues and partitions | Cut a bridge, congest a hub, add a protected bypass. |
| Consultation | Which control can send a challenge to which other control, on which claim and round | Private, sparse, dense or selectively activated exchange. |
| Memory | Scopes, rooms, indices, replicas, version pins and permitted retrieval links | Lose a room, relocate it, restore an older view or freeze learning. |
| Evidence | Claims, parent receipts, original sources and transformations, directed forward in time | Retract one observation and identify exactly which answers need review. |
| Authority | Existing grants, leases, generation boundaries and independent review requirements | Remove authority and check that remaining paths cannot recreate it. |

Record a placement mapping between graphs. A consultation edge requires an available physical path **and** an allowed disclosure. Two routes that depend on the same model service can fail together. A connected component may lack a required fact, a live resolver, time to respond or permission to publish. For each question report the first missing prerequisite and all additional blockers. Leave the signed task plan unchanged.

### Trefoil as a testable topology

Start with the six physical slots labeled 0–5. Form one octahedron by connecting every pair except (0,1), (2,3), (4,5). Each vertex has four neighbors. This gives 12 undirected links and eight triangles. The initial factorial uses reliable logical delivery with fixed delays. Run physical routing as a separate comparison so link length cannot explain a control effect.

For the eighteen-slot candidate use three copies X, Y and Z. For each i in {0,1,2} connect X[i] to Y[i+3], Y[i] to Z[i+3] and Z[i] to X[i+3]. Every vertex gains one external link. This is **one proposed wiring** consistent with the Trefoil counts of 18 vertices and 45 links. The source description does not specify a unique wiring. Test its survival claims from scratch.

| Scale | Comparisons | What must stay fixed |
|---|---|---|
| 6 | Star, ring, octahedron, complete graph | Report native cost and a separate equal-total-link-capacity condition. These have different degrees. |
| 18 | Three octahedra, several seeded connected degree-five rewires, and a central hub design | Match 18 nodes and 45 links for rewires. Record degree, cut size, shortest paths, triangles, bandwidth, queue limits and placement. Charge hub capacity. |
| Multiple layers | Same links for evidence and memory versus separately routed links, then independent versus shared physical dependencies | Hold aggregate capacity, copy count, role coverage and failure traces fixed. Charge replica traffic and repair. |

Enumerate all 64 offline subsets on six slots. For 18, enumerate all 4,047 nonempty subsets through four losses plus the healthy case. Record components, minimum surviving degree, bottlenecks, reachable distinct sources and serviceable tasks. A singleton has degree zero. An empty survivor set provides no service. Separately remove a whole neighborhood, a shared provider and both coordinators. Use capacity-limited replay for actual delivery. A connectivity check alone cannot establish survival.

A second topology experiment varies **overlap of responsibilities**. Give every control two homes across neighborhoods, subject to the same slot capacities. Compare co-located backups with placements spread across failure domains. Hold communication rules fixed. Run a third experiment varying challenge edges alone. This separates shared responsibility, alternate paths and exchange of reasoning.

For each required capability, find the smallest failure set that makes it unavailable. Repeat for **a supported answer by the deadline**. One layout might withstand four vertex losses yet lose every trustworthy answer with one camera failure. Publish that counterexample alongside connectivity. Repeat after moving the shared dependency to see which repair buys the most supported answers per unit of cost.

## Contracts to design before implementation

These are logical records, with provisional names. Use bounded Go types and Fari vocabularies where supported. Establish the exact encodings and limits in work package 00.

| Record | Minimum fields and ownership |
|---|---|
| Run plan | Host pins world split, artifact digests, graph versions, placement, masks, seeds, permitted principals, policy and model versions, limits and exact scoring rule. Separate evaluator-only key and fault manifest. |
| Observation | Host assigns an opaque ID, source root, acquisition time, episode, coordinate frame, transformation lineage and expiry. Keep known dependencies distinct from hidden simulated causes. |
| Estimate | Subject, event time, object, color, horizontal and vertical axes, action, per-field unknowns, source references and tentative status. Immutable revision. No free-form explanation in a memory count. |
| Challenge or proposal | Target revision and field, reason code, proposed value or rival, supporting and conflicting references, remaining round, reply deadline. No self-declared permission or independent-origin count. |
| View and answer | Scope and version pins, question ID, authorized evidence IDs returned, final value or abstention reason, actual citations, completion time. |
| Receipt | Trial, branch, event and parent IDs, actor, slot, generation, sequence, logical and observed times, status, cost, policy digest and commitment to the input and output. |
| Resolution | Evaluator-only expected value, acceptable support sets and fault truth. A **different** record contains only validated practice outcomes eligible for learning. |

A transformed observation inherits its root. A derived claim carries the union of its parents’ roots. A cycle, missing parent or unverifiable origin cannot add independent backing. Track shared devices, upstream descriptions, prompts, model families and services as separate dependency labels. Distinct origins do not establish statistical independence. A hidden common cause is revealed to the evaluator only.

Keep four storage classes apart. The experiment archive holds authorized synthetic fixtures and replay receipts. The transient scene view holds tentative estimates. The scoped source catalog holds separately authorized source material. The observed-outcome bank holds bounded, independently verified practice counts only. Retain negative findings with their scope and limitations in the evidence catalog. Never feed scored evaluation cases, forecasts or private transcripts into the bank.

## How Catena changes

Paths below start at the workspace root. Proposed packages belong in the lab until a result justifies reuse.

| Component | Reuse | Proposed change and boundary |
|---|---|---|
| Cogitamus | `cogitamus/review`, `lab/LESSONS.md`, `base/neighborhood`, `lab/vinyl` | Add an opt-in Go lab under `cogitamus/lab/resilience` with reusable contracts, fixtures, graph adapters, control policies, scorer and offline replay. Reuse consultation and echo checks. The existing neighborhood reader expects 1,024 counts and complete windows. Use it as a separate workload. |
| Memoria | `memoria/engine`, `engine/adaptive`, `engine/bridge`, `pulse` | Use immutable views, exact grants, stale-version rejection and portable subsets. Keep one publication per scope. Borrow ticket, timeout and one-hop wake patterns from Pulse. A wake carries no vote. Keep the Memoria module independent of Nectere. |
| Nectere | `nectere/internal/coordinator/memoria.go`, `cogitamus/memread`, `experiments/consilium`, `runtime` | Add an opt-in host under `nectere/experiments/resilience`. Bind identities and budgets before I/O. Own attempt IDs, cancellation, durable receipts and deduplication. Keep access to Nectere internals on this side. |
| Fari and Comlink | Signed read-only `nectere/memoria/recall/v1` and Consilium’s separate boards | Leave recall intact. Propose a distinct versioned, opt-in Fari conversation for control offers, challenges, replies and acknowledgments over Comlink. Bind principals, session, generation, sequence, parent, expiry and limits. Reject unsupported versions and wrong references. No remote write capability. |
| Nexum and host | Existing leases, plan integrity and separation of witnesses | Validate authority outside the experiment. A helpful Cogito cannot confer a grant or replace a required reviewer. An offline approval path remains unavailable. |
| Vestigium and Eventum | Evidence dependencies and local durable workflow recovery | Later, compare the lab’s retraction queue with Vestigium. Use Eventum for restartable local work if required. Neither supplies an independent source of truth or automatic multi-writer failover. |

**Integration constraint.** The camera branch under `.main-20261222` has the eight-entry `memoria/scene` ring and visual study. The sibling root checkouts have `memoria/engine` and Nectere’s coordinator adapter. Cogitamus currently references Nectere v1, while the root host uses `/v2`. Start with exported fixture data and a separate host process. Record both base revisions and digests of uncommitted inputs. Verify a temporary integration module against the intended paths before attempting a shared build. Keep the old ring’s abstention, eviction, four codes and eight slots as a replay baseline. A richer schema is a new study arm.

## Isolation, repair and replacement

1. **Local operation.** Each neighborhood has a bounded authorized snapshot, a minimal local resolver, a deadline and an explicit service list. Test one surviving worker answering a local fact, conflicting claims that require abstention and a cross-room query it can no longer support.
2. **Outage.** Stop dispatching to the failed slot. Expire in-flight work and charge the attempt. Suppress late results. Schedule unrelated tasks independently at the host. `engine.Run` cancels siblings on error and discards its batch. Keep that atomic behavior for proposals that must succeed together.
3. **Coordinator loss.** Isolate the Nectere scheduler and the Memoria publisher separately. Allow preauthorized reads from still-valid local pins. Suspend shared mutation when the current writer cannot be established. A replacement host must obtain valid authority, fence the previous generation and recover the remaining budget before resuming.
4. **Partition and reunion.** Give each side its existing view. Retain local proposals with parent pins. Recheck scope, generation, expiry, lineage and duplicate effects after reconnection. Rebase disjoint proposals against the current view. Preserve conflicting values for fresh review. Retract affected descendants, even if another valid source preserves an answer.
5. **Replacement.** Grant a fresh process the smallest compatible snapshot, run shadow questions, drain the old owner, move the lease under host control and reject the old owner’s delayed replies. Roll back to the last valid pin under a new generation if checks fail. Repeat until every original worker, coordinator and replica has left. Track retained facts, necessary forgetting, unavailable time and unresolved dissent throughout.

## Can the graph discover its own organization?

After the fixed comparisons, let the Memoria coordinator propose one reversible change per practice wave. Give it specialists for evidence quality, routing and retention. Give a fresh Nectere reader the resulting view without the specialists’ conversation. The reader should benefit from the organization itself.

1. **Diagnose a miss.** Distinguish a fact never observed, an incorrect field, a missed retrieval, a failed join and a late answer. Use independently settled practice outcomes. Sample successes too, so a policy cannot improve one query by silently breaking others.
2. **Propose a small change.** Add, delete or redirect a retrieval edge, separate two frequently confused subjects, invite a different check on disagreement, or change when a stale link expires. Keep grants, model versions and cost limits fixed. Compare changing memory alone, consultation alone and both together from the same parent.
3. **Test a competing explanation.** Compare the proposed edit with doing nothing and with an equal-cost random legal edit. Replay a reserved practice panel with the prior version and candidate. Include a fault the proposer has never seen. A new connection has to justify its traffic and any extra exposure to common errors.
4. **Keep or withdraw.** The host validates a candidate on fresh selection cases, records its reason and publishes one new scoped version or keeps the parent. Limit reuse of selection cases and reserve untouched final worlds. Detect oscillation by tracking repeated reversals of the same edge. Permit rollback without erasing the audit trail.
5. **Test inheritance.** Replace the organizer and the reader. Compare the inherited graph with the same raw facts and a fresh graph, a fixed expert graph and the previous revision. Compare equal context first, then reduce the recall allowance until each approach falls below the same supported-answer target.

Measure the smallest group of workers, edges and evidence bytes that keeps service within the chosen margin of the best validated design. The most interesting outcome may be a neighborhood that knows **when to work alone, when to ask for help and when to isolate itself**.

See [the handoff](../memoria-handoff.md) for the existing advisory boundary. The research harness may simulate loss of the authority path. It must never weaken that path to make an outage look successful.
