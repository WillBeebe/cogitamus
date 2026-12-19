# Cogitamus

[Cogitamus](https://cogitamus.fyi/) studies how one model changes what another can do. [Cogito](https://cogitamus.fyi/#cogito) studies how a single model chooses a useful question. The site replays recorded synthetic experiments locally in your browser.

## Check the evidence

Use a fresh checkout and Go 1.26 or later. The quick check uses only the standard library.

```sh
git clone https://github.com/WillBeebe/cogitamus.git
cd cogitamus
go run ./lab/check
```

Compare [before teaching](https://cogitamus.fyi/#collective/before), [four lessons](https://cogitamus.fyi/#collective) and [reset](https://cogitamus.fyi/#collective/reset). Each of three seeds returned 384, 1,152 and 384 correct routing decisions out of the same 1,152. The listener’s 2,459 parameters stayed fixed. [Routing report](https://cogitamus.fyi/results/lessons.json)

In the [patch experiment](https://cogitamus.fyi/results/patch.json), look for the shared scorer at seeds 109, 263 and 587. Each scored 1,024 of 2,048 without a reply, all 2,048 with the right reply and zero with [swapped replies](https://cogitamus.fyi/#cogito/swapped).

Fixed rules tied both models. These pilots demonstrate information transfer and question selection in known synthetic structures. The three seeds share test cases. Count each test set once.

## Reproduce

[Follow the lab guide](https://github.com/WillBeebe/cogitamus/tree/main/lab) to train fresh models, verify signed messages and repeat the comparisons locally. The script uses Go 1.26+, a C compiler, Bash and uv. It downloads dependencies on first use. No service keys, hosted models or cloud allocation are needed.

## Related projects

[Fari](https://fari.fyi/) carries the signed examples. [Nexum](https://nexum.fyi/) supplies identities and verifiable relationships. The Fari implementation used here comes from [Nectere](https://nectere.fyi/). The lab uses in-memory conversations.

Explore the wider [Catena](https://catena.fyi/) collection ([overview](https://catena.fyi/#collection), [engineering](https://catena.fyi/engineering.html)), including [Comlink](https://comlink.fyi/) for private calls, [Fides](https://fides.fyi/) for worker records, [Fabrica](https://fabrica.fyi/) for compute reservations, [Pactum](https://pactum.fyi/) for terms, [Speculum](https://speculum.fyi/) for independent builds and [Vestigium](https://vestigium.fyi/) for tracking stale conclusions.
