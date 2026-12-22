<p align="center">
  <img src="assets/logo.svg" width="72" height="72" alt="Cogitamus" />
</p>

<h1 align="center">Cogitamus</h1>

<p align="center">
  <em>cō·gi·tā·mus</em> (Lat. “we think”) — <strong>Four messages. Same weights. Then a fixed rule tied.</strong><br />
  Catena’s core collective cognition layer: frozen-weight signed <a href="https://fari.fyi/">Fari</a> teaching, <strong>Cogito</strong> active querying, <a href="https://fari.fyi/memoria/">Memoria</a> vote-bank handoffs, and 15 embedded <code>.f32</code> models (348 KB) powering <a href="https://nectere.fyi/">Nectere</a>.
</p>

<p align="center">
  <a href="https://cogitamus.fyi/">Website</a> ·
  <a href="https://cogitamus.fyi/engineering.html">Blueprints (4 Plates)</a> ·
  <a href="https://cogitamus.fyi/#workbench">Evidence Lab</a> ·
  <a href="docs/memoria-handoff.md">Memoria Handoff</a> ·
  <a href="lab/README.md">34 Labs</a> ·
  <a href="lab/LESSONS.md">Reusable Rules</a> ·
  <a href="site/agents.md">Agent Brief</a> ·
  <a href="LICENSE">Apache-2.0</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/stack-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/stack-light.svg" />
    <img src="assets/stack-light.svg" width="840" alt="Cogitamus header plate: The lesson press — primer paper with vermilion and cobalt cut-paper minds" />
  </picture>
</p>

> [!NOTE]
> **05 · Catena 1.0 Core Cognition** · **[Apache-2.0](LICENSE)** · Go `1.26+` + Fari 4 (stdlib-only verification via `go run ./lab/check`). Preserves negative controls explicitly: deterministic rules tied both frozen teaching (`1,152 / 1,152`) and Cogito probing (`2,048 / 2,048`); stale Memoria vote banks underperform bare students on regime shifts.

---

## Core Engineering Architecture

| Engine / Package | Technical Scope | Verified Evidence & Control |
| :--- | :--- | :--- |
| **Frozen-Weight Teaching** ([`teaching/`](teaching/), [`base/handoff/`](base/handoff/), [`lab/lessons/`](lab/lessons/)) | Two disjoint teachers send 4 Ed25519-signed Fari frames to a frozen 2,459-param listener (`0` weight updates). | `384 -> 1,152 / 1,152` (`100%`), reset `384`, swapped world `397`; fixed rule `teaching.Boundaries.Route` ties at `1,152`. |
| **Cogito Active Probing** ([`lab/patch/`](lab/patch/), [`lab/compiler/`](lab/compiler/), [`lab/async/`](lab/async/), [`lab/synthesis/`](lab/synthesis/)) | 25-param scorers choose bounded clarification & differential queries across patches, Fari's parser, Go/OTP actors, and `faridiff`. | `2,048/2,048` patches (silent `1,024`, swapped `0`); `4/4` masked Fari precedence rows in `11` queries (byte-exact); Go/OTP decimal bug on trial `7/36`; `375` words / `1,456` bigrams for `faridiff`. |
| **Memoria Vote-Bank Handoff** ([`handoff/`](handoff/), [`docs/memoria-handoff.md`](docs/memoria-handoff.md)) | Separate `cogitamus-votes-v1` SHA-256 snapshot packed into 1 signed Fari frame (`SealVoteBank`), blended at `T = 8.0` with frozen `WeightsDigest()`. | `405 -> 859 / 1,152` (`+39.41 pp`, `1.206 -> 0.837` nats); swapped room `382`; tampered envelope abstains `1,152 / 1,152` cleanly. |
| **Fari 4 Epistemic Review & Base** ([`review/`](review/), [`base/`](base/)) | Compiled Fari 4 pure policies (`ShouldConsult`, `Supported`, `Pair`, `Quarantine`, `Allocate`) plus 8-gen `base/curriculum`, 4-policy `base/metalearn`, and `base/neighborhood`. | `160` trust + `64` verifier-shift + `64` paid replay tests; Go parity verified against pinned Fari source digests. |
| **Embedded `.f32` Nectere Fleet** (`nectere/internal/cogitamus/*.f32`) | 15 pure-Go float32 models (`348 KB` total) running in-process inside Nectere: `plan.f32`, `graph.f32`, routing/taper/arbiter, and 6 context-elasticity controllers. | Millisecond local DAG generation & tapering with zero GPU, zero Python, and zero network calls. |

## Engineering Blueprints (`cogitamus.fyi/engineering.html`)

Inspect all four switchable architectural plates (**Cyanotype 1954**, **Vellum Diazo**, **Mechanics 1962**, **Slate CAD**):

| Plate | Drawing Title | Technical Focus |
| :--- | :--- | :--- |
| **`CAT-COG-001`** | Frozen-Weight Signed Lesson Press | Disjoint teachers → Ed25519 `fari/stream/v1` → frozen 2,459-param listener vs `teaching.Boundaries.Route` tie & `lab/evidence.sha256` |
| **`CAT-COG-002`** | Cogito Probing & Compiler Diff Labs | 25-param patch probe (`2,048`), masked Fari precedence repair (`11` queries), Go-vs-OTP actor bug (trial `7/36`), `faridiff` synthesis |
| **`CAT-COG-003`** | Memoria Vote-Bank Handoff & Fail-Safe | Isolated `cogitamus-votes-v1`, atomic `.publishing` swap, single-frame `SealVoteBank`, `T = 8.0` blend (`+39.41 pp`) & tamper abstention |
| **`CAT-COG-004`** | 348 KB `.f32` Fleet & Epistemic Base | 15 in-process Nectere `.f32` models (DAG, routing, 6 context-elasticity), `review/policy.fari`, and `base/curriculum` / `metalearn` |

## Verify Locally (Zero Cloud Spend)

```sh
git clone https://github.com/WillBeebe/cogitamus.git
cd cogitamus
go run -mod=readonly ./lab/check
go test -race -mod=readonly ./base/... ./handoff/... ./teaching/... ./review/... ./lab/...
go vet -mod=readonly ./base/... ./handoff/... ./teaching/... ./review/... ./lab/...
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
