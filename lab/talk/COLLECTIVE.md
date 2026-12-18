# Tell one mind, ask another

[Listen to the exchange](collective-demo/conversation.wav) · [Inspect the signed trace](collective-demo/trace.json) · [Results across 20 worlds](collective-results.json)

The [two-device experiment](DEVICES.md) runs this protocol on the Mac and a separate Linux machine, including a microphone console and real human question recording.

Tell the Mac mind that your keys are in the blue bag. Tell the phone mind the bag is in the car. Ask the phone where your keys are. Both minds are separate Go processes on the same Mac, each with a fresh Nexum signing key, private memory graph and the frozen 17-coefficient memory reader from the conversation lab.

The phone lacks a location for the keys. It generates a Fari request for the missing entity. The Mac reads its own memory and returns the edge it knows. The phone checks the signed response, remembers the edge with its origin and resolves the two-hop path. The same exchange also runs in the opposite direction. We terminate the Mac process, then ask the phone the identical question again.

| Condition | Phone's spoken answer |
|---|---|
| Separate minds | “I don’t know where your keys are yet. Where should I look?” |
| After exchange, Mac process stopped | “Your keys are in the blue bag, in the car.” |
| Why? | “Mac told me your keys are in the blue bag. I heard you say the blue bag is in the car.” |
| After forgetting imported facts | Returns to the original unknown answer. |

The audio uses synthetic English voices, speech recognition and synthesis on the Mac. All repetitions of “Where are my keys?” use the same [recording](collective-demo/question.wav).

## Experimental controls

Twenty fresh pairs of processes each receive one of two objects in one of two bags in one of five rooms or locations. The labels and shared numeric vocabulary are fixed in advance. The placements are different in every world. Both minds receive exactly one direct observation.

| Test | Result |
|---|---:|
| Complete two-hop answers with isolated memories | 0 / 20 |
| Complete answers after verified exchange, with the teacher stopped | 20 / 20 |
| Explanations with the correct original author and signed frame | 20 / 20 |
| Complete answers after deleting only imported memory | 0 / 20 |
| Unknown peer requests correctly answered with an explicit unknown | 20 / 20 |
| Modified requests, modified reports and repeated reports rejected | 60 / 60 |

Each trial also checks that the other direction can learn the second fact and that deleting imported facts preserves the recipient's own observation. These synthetic controls test the two-process protocol and memory behavior. The graph traversal and fact exchange implement explicit rules. A fixed shared vocabulary allows both instances to interpret identifiers without exchanging natural-language labels. General vocabulary grounding, live human speech, device discovery, encrypted network transport and cross-device deployment are future experiments.

## What crosses the boundary

The local adapters parse location statements and queries. Each mind keeps its own edges, sources and key. The mind chooses the missing entity from its last location query. It then signs a Fari v1 request with numeric tokens `[201, entity]`. Its peer independently opens that envelope, reads its own memory and signs a reply referring to the request. The reply carries `[202, entity, place]` or `[203, entity]` for an unknown. Both endpoints recover the outgoing symbols through Fari's score WAV codec before signing and independently verify incoming envelopes. The relay passes the signed envelope bytes over local process pipes.

The receiving mind imports at most the requested edge and records the verified sender and frame ID. Explicit local observations have precedence. Explanations use the actual edges from the last query, including their sources. The relay supplies only the public identity pins and call ID, local utterances and delivery timing. It has no memory-merge logic. The signed transcript attests to the messages sent by the pinned identities. Its signatures do not establish whether an observation is factually true.

The saved trace includes both public pins, the call ID, the signed envelopes and the independently agreed history roots. The audit reopens all four frames against the public pins with a fresh Fari stream. The trial runner separately reproduces the reasoning and counterfactuals.

## Run it locally

From the repository root, with Python 3 and Go installed:

```sh
./lab/talk/run.sh collective
./lab/talk/run.sh collective-check
./lab/talk/run.sh collective-audit
```

These commands use only Python's standard library and the existing pinned Go modules. The full spoken demonstration uses the same local models as the [conversation lab](README.md). It regenerates the synthesized WAV and signed trace, including fresh disposable keys.

```sh
./lab/talk/run.sh setup
./lab/talk/run.sh collective-demo
```
