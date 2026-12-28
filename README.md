<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/stack-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/stack-light.svg" />
    <img src="assets/stack-light.svg" width="840" alt="Cogitamus. Two cut-paper heads, one red and one blue, pass a lesson between them." />
  </picture>
</h1>

<p align="center">
  <em>cō·gi·tā·mus</em> (Lat. “we think”): <strong>Four messages. Same weights. Then a fixed rule tied.</strong><br />
  Can one model teach another without changing it? Two teachers sent four signed <a href="https://fari.fyi/">Fari</a> messages to a small model whose weights never moved. It went from 384 right answers to all 1,152.
</p>

<p align="center">
  <a href="https://cogitamus.fyi/">Website</a> ·
  <a href="https://cogitamus.fyi/engineering.html">Engineering</a> ·
  <a href="https://cogitamus.fyi/engineering.html#loop">Thinking Loop</a> ·
  <a href="https://cogitamus.fyi/#workbench">Evidence Lab</a> ·
  <a href="docs/memoria-handoff.md">Memoria Handoff</a> ·
  <a href="lab/README.md">34 Labs</a> ·
  <a href="lab/LESSONS.md">Reusable Rules</a> ·
  <a href="site/agents.md">Agent Brief</a> ·
  <a href="LICENSE">Apache-2.0</a>
</p>

> [!NOTE]
> **[v0.1.0](https://github.com/WillBeebe/cogitamus/tree/v0.1.0)** · **Layer 05 of Catena 1.0.1** (commit `7d761d0f`) · **[Apache-2.0](LICENSE)** · Go `1.26+` + Fari 4/5 (stdlib-only verification via `go run -mod=readonly ./lab/check`). Preserves negative controls explicitly: deterministic rules tied both frozen teaching (`1,152 / 1,152`) and Cogito probing (`2,048 / 2,048`); stale Memoria vote banks underperform bare students on regime shifts. No independent security audit has been completed.

---

## The thinking loop

After every turn, [Nectere 2](https://nectere.fyi/#loop) works out what its team of agents should do next. It follows plain rules and never calls a model. Cogitamus gives it a quick second opinion about one thing: when to step aside for another team. It sees twenty-seven plain facts and none of your text. [Try the switches](https://cogitamus.fyi/#loop).

In detail: Cogitamus supplies `cogitamus-local-linear/v1` (`internal/turnloop/collective/cogitamus.go`), a frozen linear scorer over 27 bounded inputs with a 2 ms limit; any error, panic, timeout, NaN, or low confidence falls back to deterministic rules, and advice never grants authority ([details on the engineering page](https://cogitamus.fyi/engineering.html#loop)).

## Can a camera play a record before the needle gets there?

Cogito reads a simulated groove and produces sound from silent images. The stylus checks each prediction half a turn later. Compare a new melody with a complete performance recalled from Memoria. Hear what happens when the speed changes or the same passage appears twice.

[Listen locally](lab/vinyl/README.md) · [Find the needle](lab/vinyl/position/README.md) · [Inspect the controls](lab/vinyl/position/gate.md)

## Core Engineering Architecture

| Engine / Package | Technical Scope | Verified Evidence &amp; Control |
| :--- | :--- | :--- |
| **Frozen-Weight Teaching** ([`teaching/`](teaching/), [`base/handoff/`](base/handoff/), [`lab/lessons/`](lab/lessons/)) | Two disjoint teachers send 4 Ed25519-signed Fari frames to a frozen 2,459-param listener (`0` weight updates). | `384 -> 1,152 / 1,152` (`100%`), reset `384`, swapped world `397`; fixed rule `teaching.Boundaries.Route` ties at `1,152`. |
| **Cogito Active Probing** ([`lab/patch/`](lab/patch/), [`lab/compiler/`](lab/compiler/), [`lab/async/`](lab/async/), [`lab/synthesis/`](lab/synthesis/)) | 25-param scorers choose bounded clarification and differential queries across patches, Fari’s parser, Go/OTP actors, and `faridiff`. | `2,048 / 2,048` patches (silent `1,024`, swapped `0`); `4 / 4` masked Fari precedence rows in `11` queries (byte-exact); Go/OTP decimal bug on trial `7 / 36`; `375` words / `1,456` bigrams for `faridiff`. |
| **Memoria Vote-Bank Handoff** ([`handoff/`](handoff/), [`docs/memoria-handoff.md`](docs/memoria-handoff.md)) | Separate `cogitamus-votes-v1` SHA-256 snapshot packed into 1 signed Fari frame (`SealVoteBank`), blended at `T = 8.0` with frozen `WeightsDigest()`. | `405 -> 859 / 1,152` (`+39.41 pp`, `1.206 -> 0.837` nats); swapped room `382`; tampered envelope abstains `1,152 / 1,152` cleanly. |
| **Fari 4 Epistemic Review &amp; Base** ([`review/`](review/), [`base/`](base/)) | Compiled Fari 4 pure policies (`ShouldConsult`, `Supported`, `Pair`, `Quarantine`, `Allocate`) plus 8-gen `base/curriculum`, 4-policy `base/metalearn`, and `base/neighborhood`. | `160` trust + `64` verifier-shift + `64` paid replay tests; Go parity verified against pinned Fari source digests. |
| **Embedded `.f32` Fleet in Nectere 2.5.2** (`internal/cogitamus/*.f32`, `cogitamus/meaning/intent.f32`) | 17 pure-Go float32 models (`365,486` bytes total): 16 files in `internal/cogitamus` (`333,230` B) for DAG planning, task difficulty, routing/taper/arbiter, and 6 context-elasticity gates, plus `cogitamus/meaning/intent.f32` (`32,256` B). | Runs in-process in Go with zero GPU, zero Python, and zero network calls. |

## Engineering Page (`cogitamus.fyi/engineering.html`)

Inspect the drawn schematics and all 23 source-cited notes on [cogitamus.fyi/engineering.html](https://cogitamus.fyi/engineering.html):

| Section | Anchor | Technical Focus |
| :--- | :--- | :--- |
| **Frozen-Weight Lesson Press** | [`#dwg-01`](https://cogitamus.fyi/engineering.html#dwg-01) | All 1,152 answers printed, two teachers and four signed lessons, 2,459 unchanged weights, `teaching.Boundaries.Route` tie, and `lab/evidence.sha256` |
| **Cogito Asks First** | [`#cogito`](https://cogitamus.fyi/engineering.html#cogito) | Patch choice with, without and with swapped answers; masked Fari precedence repair (`11` queries); Go-vs-OTP actor bug (`7/36`); and `faridiff` vocabulary |
| **Compounding, and When It Misleads** | [`#dwg-02`](https://cogitamus.fyi/engineering.html#dwg-02) | Recursive discovery misses (`26 -> 18 -> 1` of 64) and 8-generation sensor inheritance, with the case where it hurts |
| **Lab Ledger &amp; Vote-Bank Handoff** | [`#dwg-03`](https://cogitamus.fyi/engineering.html#dwg-03) | Six lab findings, isolated `cogitamus-votes-v1`, atomic `.publishing` swap, single-frame `SealVoteBank`, `T = 8.0` blend (`+39.41 pp`), and tamper abstention |
| **Thinking Loop Evaluator** | [`#loop`](https://cogitamus.fyi/engineering.html#loop) | All frozen weights of `cogitamus-local-linear/v1`, all 27 `CollectiveFeatures` inputs by name, 2 ms limit, every deterministic fallback, and authority stop line |
| **17 Embedded `.f32` Models &amp; Base** | [`#dwg-04`](https://cogitamus.fyi/engineering.html#dwg-04) | Exact byte sizes of all 17 in-process `.f32` models (`365,486` B), `review/policy.fari`, and `base/curriculum` / `metalearn` |

## Verify Locally (Zero Cloud Spend)

```sh
git clone https://github.com/WillBeebe/cogitamus.git
cd cogitamus
go run -mod=readonly ./lab/check
go test -race -mod=readonly ./base/... ./handoff/... ./teaching/... ./review/... ./lab/...
go vet -mod=readonly ./base/... ./handoff/... ./teaching/... ./review/... ./lab/...
```

To build and test the static website locally:

```sh
go run -mod=readonly ./site/cmd/build
go test -mod=readonly -count=1 ./site/...
```

To retrain all reference weights from scratch (seeds `109`, `263`, `587`) and replay signed exchanges offline:

```sh
./lab/verify.sh
```

<details>
<summary><strong>Complete 34-Lab Catalog &amp; Reusable Boundaries (click to expand)</strong></summary>

- **Frozen Teaching &amp; Cogito:** [Frozen listener](lab/lessons/README.md) · [Hidden interactions](lab/lessons/INTERACTION.md) · [Patch pilot](lab/patch/README.md) · [Fari precedence repair](lab/compiler/README.md) · [Go vs OTP async search](lab/async/README.md) · [Synthesis for `faridiff`](lab/synthesis/README.md) · [Memoria vote-bank handoff](docs/memoria-handoff.md)
- **Spoken &amp; Two-Device Dialogue:** [Spoken digits](lab/human/README.md) · [Conversation](lab/talk/README.md) · [Collective memory](lab/talk/COLLECTIVE.md) · [Two physical minds](lab/talk/DEVICES.md) · [Open names](lab/talk/LANGUAGE.md) · [Events &amp; intention](lab/talk/EVENTS.md) · [Initiative](lab/talk/INITIATIVE.md)
- **Epistemics, Skepticism &amp; Calibration:** [Curiosity](lab/talk/CURIOSITY.md) · [Adaptive curiosity](lab/talk/ADAPTIVE.md) · [Epistemic trust](lab/talk/TRUST.md) · [Belief revision](lab/talk/REVISION.md) · [Investigation](lab/talk/INVESTIGATION.md) · [Calibration](lab/talk/CALIBRATION.md) · [Shared errors](lab/talk/SHARED.md) · [Intervention](lab/talk/INTERVENTION.md) · [Verification](lab/talk/VERIFICATION.md) · [Humility](lab/talk/HUMILITY.md) · [Verifier holdout](lab/talk/VERIFIER.md) · [Test invention](lab/talk/INVENTION.md) · [Instrument discovery](lab/talk/DISCOVERY.md) · [Nonlinear structure](lab/talk/STRUCTURE.md) · [Recursive search](lab/talk/RECURSIVE.md) · [Teaching uncertainty](lab/talk/UNCERTAINTY.md) · [Skepticism](lab/talk/SKEPTICISM.md) · [Adaptive forgetting](lab/forgetting/README.md)
- **Base v0.1 &amp; Meta-Learning:** [Cogitamus Base](lab/base/README.md) · [Autonomous curriculum](lab/curriculum/README.md) · [Learning to learn](lab/metalearn/README.md) · [Reusable lessons &amp; limits](lab/LESSONS.md)

</details>

---

## Part of the Catena Ecosystem

[Catena](https://catena.fyi/) · [Nectere](https://nectere.fyi/) · **[Cogitamus](https://cogitamus.fyi/)** · [Fari / faric](https://fari.fyi/) · [Comlink](https://comlink.fyi/) · [Nexum](https://nexum.fyi/) · [Memoria](https://fari.fyi/memoria/) · [Eventum](https://eventum.fyi/)
