# Cogitamus

[Cogitamus](https://cogitamus.fyi/) studies how one model changes what another can do without updating weights. [Cogito](https://cogitamus.fyi/#cogito) studies how a single model chooses a useful question. The site replays recorded synthetic experiments locally in your browser. See the [engineering page](https://cogitamus.fyi/engineering.html) for full drawings and source citations.

## Check the evidence

Use a fresh checkout and Go 1.27 or later. The quick check uses only the standard library.

```sh
git clone https://github.com/WillBeebe/cogitamus.git
cd cogitamus
go run -mod=readonly ./lab/check
```

Compare [before teaching](https://cogitamus.fyi/#collective/before), [four lessons](https://cogitamus.fyi/#collective), and [reset](https://cogitamus.fyi/#collective/reset). Each of three seeds returned 384, 1,152, and 384 correct routing decisions out of the same 1,152. The listener's 2,459 parameters stayed fixed. [Routing report](https://cogitamus.fyi/results/lessons.json)

In the [patch experiment](https://cogitamus.fyi/results/patch.json), look for the shared scorer at seeds 109, 263, and 587. Each scored 1,024 of 2,048 without a reply, all 2,048 with the right reply, and zero with [swapped replies](https://cogitamus.fyi/#cogito/swapped).

Fixed rules tied both models. These pilots demonstrate information transfer and question selection in known synthetic structures. The three seeds share test cases; count each test set once.

## The thinking loop and embedded models

In [Nectere 2](https://nectere.fyi/#loop), a thinking loop (`TurnLoop`) runs after every model turn and on five non-turn triggers without calling an external model. Cogitamus supplies `cogitamus-local-linear/v1` (`internal/turnloop/collective/cogitamus.go`), a frozen linear evaluator over 27 bounded inputs inside a 2 ms timeout. It suggests yielding or tapering when sigmoid reaches 0.55; any error, panic, timeout, NaN, or low confidence falls back to deterministic rules. Advice never grants authority. Nectere checks the live lease and the scope again before each action, and the owner epoch and fence too when an action starts a worker. See [Cogitamus in the thinking loop](https://cogitamus.fyi/engineering.html#loop).

Nectere 2.5.2 embeds 17 `.f32` Cogitamus models totalling 365,486 bytes: 16 files in `internal/cogitamus` (333,230 bytes) plus `cogitamus/meaning/intent.f32` (32,256 bytes). The newest Cogitamus tag is v0.1.0. Catena 1.0.1 pins the earlier commit `7d761d0f`.

## Reproduce

[Follow the lab guide](https://github.com/WillBeebe/cogitamus/tree/main/lab) to train fresh models, verify signed messages, and repeat the comparisons locally. The script uses Go 1.27+, a C compiler, Bash, and uv. No service keys, hosted models, or cloud allocation are needed.

## Related projects

[Fari](https://fari.fyi/) carries the signed examples (`fari/wire/stream`) and compiles pure policies. [Nexum](https://nexum.fyi/) supplies identities and verifiable leases. [Nectere](https://nectere.fyi/) embeds the runtime thinking loop and models. [Memoria](https://fari.fyi/memoria/) stores advisory count snapshots, and [Eventum](https://eventum.fyi/) provides durable orchestration.

Explore the wider [Catena](https://catena.fyi/) collection ([overview](https://catena.fyi/#collection), [engineering](https://catena.fyi/engineering.html)), including [Comlink](https://comlink.fyi/) for private calls, [Fides](https://fides.fyi/) for worker records, [Fabrica](https://fabrica.fyi/) for compute reservations, [Speculum](https://speculum.fyi/) for independent builds and workspace checkpoints, and [Vestigium](https://vestigium.fyi/) for tracking stale conclusions.
