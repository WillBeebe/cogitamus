# Cogitamus · Conversation lab

[Hear a 34-second dialogue](demo/conversation.wav) · [Follow the Fari tokens](demo/trace.json) · [Run locally](#run-locally)

Tell Cogitamus where you put something. Move its container. Ask the same question again. The microphone, speech recognition, signed messages, memory and spoken replies all run on your computer.

The [collective conversation experiment](COLLECTIVE.md) extends this lab to two independent processes. Hear one mind teach the other a missing fact, then stop the teacher and ask the listener to explain where the keys are.

[Two-device voice lab](DEVICES.md) runs the same minds on distinct machines across an SSH connection.

[Unfamiliar vocabulary and uncertainty](LANGUAGE.md) lets the devices introduce new names, propagate tentative reports and ask for clarification when reports disagree.

[Events, intentions and relationships](EVENTS.md) follows a plan through a handoff. Ask who will receive something, who has it now and how the listener knows.

[Conversational initiative](INITIATIVE.md) lets a mind ask its own questions, remember open plans and follow up across devices.

[Curiosity](CURIOSITY.md) gives Elora one or two questions for four plans and measures how much uncertainty each choice resolves.

[Adaptive curiosity](ADAPTIVE.md) follows Elora as it detects changing answer patterns, revises old beliefs and spends questions testing new ones.

[Epistemic trust](TRUST.md) gives Elora five fallible witnesses. Learn how it checks a contradiction, handles repeated information and decides when to set aside old rankings.

[Belief revision](REVISION.md) follows a mistaken assumption through three minds. Trace the evidence behind each conclusion, then watch a correction travel back through the delivery plan.

[Autonomous investigation](INVESTIGATION.md) lets Atlas investigate competing claims with three noisy tests and decide whether the evidence justifies a correction.

[Self-calibrating investigation](CALIBRATION.md) tests whether unlabeled readings can reveal a failing instrument. Run `./lab/talk/run.sh calibration-serve` from the repository root and [replay the four trials](http://127.0.0.1:8186/#run-3).

[Shared errors](SHARED.md) tests whether paired observations expose a hidden common fault. Run `./lab/talk/run.sh shared-serve` and [compare the five trials](http://127.0.0.1:8187/#run-2).

[Active experimentation](INTERVENTION.md) gives Atlas four settings to change and one follow-up experiment. Run `./lab/talk/run.sh intervention-serve` and [compare the power switch](http://127.0.0.1:8188/#run-2) with [its mirror](http://127.0.0.1:8188/#run-5).

[Independent verification](VERIFICATION.md) lets Atlas spend two checks across eight disagreements. Run `./lab/talk/run.sh verification-serve` and [follow its choices](http://127.0.0.1:8189/#run-2) or [change its experience](http://127.0.0.1:8189/#run-5).

[Intellectual humility](HUMILITY.md) revisits the run where Atlas stopped checking for 56 shifts. Run `./lab/talk/run.sh humility-serve` to [replay the failure](http://127.0.0.1:8190/) or [compare the controls](http://127.0.0.1:8190/#benchmarks).

[Verifying the verifier](VERIFIER.md) gives Atlas two paid checks and a choice of sources. Run `./lab/talk/run.sh verifier-serve` to [follow the first conflict](http://127.0.0.1:8191/#shift-35) or [compare the stricter rule](http://127.0.0.1:8191/#holdout).

[Inventing an independent test](INVENTION.md) lets Atlas design two weighings from the objects at hand. Run `./lab/talk/run.sh invention-serve` to [watch the decision](http://127.0.0.1:8192/) or [try your own design](http://127.0.0.1:8192/#workbench).

[Learning the instrument](DISCOVERY.md) removes the supplied sensor coefficients. Run `./lab/talk/run.sh discovery-serve` to [see the signed handoff](http://127.0.0.1:8193/), [edit the model](http://127.0.0.1:8193/#workbench) or [compare eight successive learners](http://127.0.0.1:8193/#lineage).

[Learning a nonlinear model](STRUCTURE.md) lets a second Atlas execute a learned rule and weights over Fari. Run `./lab/talk/run.sh structure-serve` to [watch the handoff](http://127.0.0.1:8194/), [try the four corners](http://127.0.0.1:8194/#corners) or [remove the rule](http://127.0.0.1:8194/#workbench).

[Recursive model discovery](RECURSIVE.md) follows a learner through two model revisions. Run `./lab/talk/run.sh recursive-serve` to [follow the handoff](http://127.0.0.1:8195/#run-3), [change the stopping rule](http://127.0.0.1:8195/#workbench) or [test the warning on new instruments](http://127.0.0.1:8195/#holdout).

[Teaching uncertainty](UNCERTAINTY.md) lets the receiver decide whether to investigate and revise a lesson. Run `./lab/talk/run.sh uncertainty-serve` to [compare two messages](http://127.0.0.1:8196/#run-2), [try a different threshold](http://127.0.0.1:8196/#workbench) or [reverse the teacher’s calibration](http://127.0.0.1:8196/#noise).

[Independent skepticism](SKEPTICISM.md) gives Elora two independent checks across eight recurring teachers. Run `./lab/talk/run.sh skepticism-serve` and [watch a confident error](http://127.0.0.1:8197/#round-54), [spend the checks yourself](http://127.0.0.1:8197/#workbench) or [see what happens when teachers change](http://127.0.0.1:8197/#recency).

[Adaptive forgetting](FORGETTING.md) asks how long to trust old evidence. Run `./lab/talk/run.sh forgetting-serve` to [replay a reversal](http://127.0.0.1:8198/#round-39), [choose a memory span](http://127.0.0.1:8198/#workbench) or [inspect the learned transition model](http://127.0.0.1:8198/#dynamics).

## Try a conversation

Choose **Try a conversation** to run six spoken turns with two synthetic voices. The recognizer receives a recording on every turn. The third and fifth prompts are identical WAV files. Try continuing the conversation yourself.

| Say this | What to listen for |
|---|---|
| “My keys are in the blue bag.” Then “The blue bag is in the kitchen.” | Two facts appear in memory. |
| “Where are my keys?” | The answer links your keys to the bag and the kitchen. |
| “Actually, the bag is in the office.” Then “Where are my keys?” | The keys move with the bag. |
| “How do you know?” | The previous answer is explained with the two current facts. |
| “The red bag is in my car.” Then “Where is the bag?” | It asks which bag. “The red one” answers the pending question. |
| “I put my phone on the desk.” Then “What is on my desk?” | It distinguishes on, under, beside and in. |
| “My name is Sam.” Then “My favorite color is green.” | Try “What do you remember about me?” or correct a fact. |

**Press to talk** captures one sentence. Pause for about 800 ms to send, or press again. **Start hands-free** listens again after each response. It stops on request, five seconds without speech, an error or a hidden tab. Each recording has a ten-second cap. This is turn-taking, so wait for the mic indicator before speaking. Typing is useful for separating recognition mistakes from memory mistakes.

The demo starts a fresh conversation. **Reset** removes the page history and shuts down that conversation's local process, including both Fari endpoints. “Forget my keys” removes the current location. “Forget everything” clears the working facts while earlier turns remain visible. The page keeps playable audio in memory until reset or close. The loopback service keeps no request log or user speech files. Sessions expire after 30 idle minutes and are limited to 200 turns.

## What is native to Fari

1. [Speech input](speech.py) accepts mono 16 kHz PCM16. A local Sherpa-ONNX transducer produces English text. An [English adapter](english.py) parses a bounded set of phrases and assigns conversation-local numeric identifiers. It also converts variants such as “colour” and “color” to the same topic.
2. The [Go peer](mind.go) receives only 16-bit symbols. Both directions pass through Fari's score WAV encoder and decoder and two signed Fari v1 stream replicas. The peers check the sender, sequence, payload, reference, frame ID and matching history root. The page shows the first 16 characters of the root. The signature attests to the packet. A misheard word can still be signed.
3. The peer holds up to 64 location edges and 64 attributes. It follows edges, handles focus, rejects cycles, revises facts and retains the supporting chain for an explanation. A question with competing candidates triggers a **which** frame. The answer must use **clarify** with a reference to the pending question. A new unrelated request expires that choice. A spoken query about an unknown object can prompt a choice when a known subject differs by a single speech sound. The user makes the choice.
4. [The memory reader](pointer.go) is a new 17-coefficient perceptron over signed products of query and key bits. [Training](fit.py) used matches and single-bit differences. The build embeds [frozen weights](pointer.json) and startup checks every one of the 65,536 possible bit-difference patterns. A dictionary lookup solves the same addressing problem exactly. The graph traversal, English grammar and dialogue rules are programmed. The [earlier routing listener](../lessons/README.md) remains a separate experiment.
5. The verified answer symbols select a sentence structure. The English adapter supplies the corresponding names, and local Kokoro generates a new 24 kHz waveform. No external language model chooses the answer. The English transcript and sentence renderer are still present. Direct acoustic-to-meaning learning and unrestricted dialogue remain research goals.

For example, the recorded exchange gives the keys, bag, kitchen and office IDs 100, 101, 102 and 103. The location question is always `[2,100]`. The recovered answer changes from `[102,100,101,102]` to `[102,100,101,103]`. The first number is the reply type. The remaining numbers trace the location chain.

## Evidence

In the final 78 synthetic turns the recognizer got the words exactly right on 63 after ignoring punctuation and case. **76 produced the same reply and memory contents as typed input**. One “phone” became “foam” and led to a clarification. A speaker's “car” became “cur” in a contents question and the lab failed to find the stored object. The sound-alike check currently covers subjects in location questions. It does not cover every kind of reference.

Median time from a complete clip to a synthesized answer was 966 ms on the test Mac. Measured separately, the medians were 53 ms for recognition, 0.64 ms for the signed conversation and 900 ms for speech output. Generated audio can vary between runs. These figures describe the laboratory examples only.

- [Synthetic replay](evaluation.json) compares five short conversations across three synthesized questioners against the same turns through the typed path. It compares the full rendered answer, locations and attributes. Recognition mistakes can affect later turns. Matching the typed outcome checks consistency with the parser, not general factual accuracy. The [first pass](first-pass.json) informed the spelling fixes, audio lead-in and clarification handling, so this is a development panel. The timing columns cover local recognition, the signed exchange and synthesis before playback. They exclude recording, waiting for silence, device I/O and model startup.
- [Human recording checks](human-check.json) use three public questions in isolation, with facts supplied separately. The identical recording about keys runs once before and once after a location change. The output voice is synthesized in each test. These are a few examples. No live Mac microphone, spontaneous human dialogue or noisy-room accuracy was tested.
- [Regression tests](test_talk.py) cover corrected locations, pronouns, nested relations, clarification, memory isolation, unsupported input, forgetting, speech and the local HTTP API.

## Run locally

Run these commands from `lab/talk` in a clone of Cogitamus. The terminal version uses Bash, Go 1.26+ and Python 3.9+. Go downloads the pinned public modules on first use. Type `/quit` to exit.

```sh
./run.sh check
./run.sh text
```

For voice, install [uv](https://docs.astral.sh/uv/) and run the following. Setup installs the [pinned Python dependencies](requirements.txt) in a managed Python 3.12 environment and verifies approximately 254 MiB of [model files](assets.py) against SHA-256 digests. The reference system is an Apple silicon Mac.

```sh
./run.sh setup
./run.sh
```

Open [the local conversation lab](http://127.0.0.1:8174/). Choose **Try a conversation** to play the sample without using your microphone. Set `COGITAMUS_VOICE_DIR` to use a different model cache than `~/.cache/cogitamus/voice-v1`. Set `VOICE_PYTHON` to a Python interpreter with the listed packages to skip uv. After setup, `UV_OFFLINE=1 GOPROXY=off ./run.sh` uses the local caches.

To verify the complete voice path, run these commands in a separate terminal. The demo and evaluation commands rewrite the corresponding sample files and reports. Fresh signing identities make the history roots different each time.

```sh
./run.sh test
./run.sh demo
./run.sh evaluate
python3 -B fit.py | diff - pointer.json
```

The optional human checks use ffmpeg and run when `TALK_HUMAN` points to a directory with the original MP3 files named as in [the report](human-check.json). The evaluator verifies each SHA-256. The Tatoeba recordings stay outside this repository.

The speech input uses the [English Zipformer transducer](https://huggingface.co/csukuangfj/sherpa-onnx-streaming-zipformer-en-2023-06-26/tree/672fbf1b30579d6585301139bb363f42a0ad4a24). [Kokoro-82M](https://huggingface.co/hexgrad/Kokoro-82M) generated the two demo voices, `am_michael` and `af_heart`, through [kokoro-onnx](https://github.com/thewh1teagle/kokoro-onnx).

## Human audio credits

The three questions come from Tatoeba. [CK's recording](https://tatoeba.org/en/sentences/show/659935) has [CC BY-NC-ND 3.0](https://creativecommons.org/licenses/by-nc-nd/3.0/) terms and [ManyThings attribution](http://www.manythings.org/tatoeba). The other recordings are by [Them](https://tatoeba.org/en/sentences/show/8017389) and [rul](https://tatoeba.org/en/sentences/show/3792839) under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The sentences by Eldad, OsoHombre and shekitten respectively have [CC BY 2.0 FR](https://creativecommons.org/licenses/by/2.0/fr/) terms. Original files were decoded to mono PCM in memory for local testing. The demo WAV uses generated voices throughout.
