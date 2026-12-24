# The Cogitamus lab

The [interactive replay](https://cogitamus.fyi/) shows what happened when two teachers sent four examples to a frozen listener. The experiments here let you check the recorded numbers, train fresh models and follow each message through its signed [Fari](https://fari.fyi/) exchange.

See [reusable lessons and their limits](LESSONS.md) for the shared Go and Fari rules, their callers and regression tests.

> [!NOTE]
> Standalone, non-core-imported labs moved to **[WillBeebe/catena-labs](https://github.com/WillBeebe/catena-labs/tree/main/cogitamus)**: `resilience` (preserving the Pkg 13 `live-cpu-llm-gate` `hold_gate` guardrails), `ada`, and `living` (living vocabulary). Core-imported packages, CI-pinned replay suites (`talk`, `base`, `curriculum`, `metalearn`), and `lab/check` evidence stay in this repository.

| Experiment | What changes | Evidence |
|---|---|---|
| [Cogitamus](lessons/README.md) | Give the listener four examples, shuffle them across worlds or clear them. | [Routing results](lessons/results.json) · [Training log](lessons/train.jsonl) |
| [Cogito](patch/README.md) | Answer one question before choosing a patch. Exchange the answers between two otherwise identical projects. | [Patch results and example](patch/results.json) |
| [Cogito and the Fari parser](compiler/README.md) | Hide four precedence rules and allow at most three parser questions per rule. | [Repairs, weights and controls](compiler/results.json) |
| [Cogito tests Go and OTP](async/README.md) | Learn which timed media traces expose different replies from two compilers. | [Search](async/results.json) · [Seven-event regression](async/decimal-trace.json) |
| [Cogito vocabulary for Fari tests](synthesis/README.md) | Fit token counts and name bigrams from public Fari examples to guide typed differential tests. | [Trainer](synthesis/model.go) · [Memoria snapshot](synthesis/memoria/fari-name-context-v1/1be31cffd0f8bed7b081a83ab12e8d9de226de1b54d26ffdb11cd2926a883733.json) · [Verify script](synthesis/verify.sh) |
| [One more observation](lessons/INTERACTION.md) | Introduce an ambiguity the four examples cannot resolve. A third source answers one fixed question. | [Follow-up results](lessons/interaction.json) |
| [Spoken digits](human/README.md) | Two human recordings enter the same frozen routing task. Switch the lessons while keeping the words fixed. | [Listen](human/demo/exchange.wav) · [Results](human/results.json) |
| [Conversation](talk/README.md) | Move the bag, repeat a spoken question and inspect the updated chain of locations. | [Listen](talk/demo/conversation.wav) · [Turn trace](talk/demo/trace.json) |
| [Tell one mind, ask another](talk/COLLECTIVE.md) | Split two facts between independent minds, exchange them through signed Fari, stop the teacher and ask the listener. | [Listen](talk/collective-demo/conversation.wav) · [20 worlds](talk/collective-results.json) |
| [Two physical minds](talk/DEVICES.md) | Route synthetic and recorded human speech on two machines while sharing verified facts over SSH. | [Synthetic conversation](talk/device-evidence/synthetic/conversation.wav) · [Human question trace](talk/device-evidence/human/trace.json) |
| [Unfamiliar names and uncertainty](talk/LANGUAGE.md) | Exchange literal new names and qualified claims, identify conflicts, clarify and retract reports. | [Listen](talk/language-evidence/device/conversation.wav) · [40 worlds](talk/language-results.json) |
| [Events, intentions and relationships](talk/EVENTS.md) | Resolve a relative, distinguish a plan from a handoff and explain the change of possession. | [Listen](talk/event-evidence/conversation.wav) · [24 worlds](talk/event-results.json) · [Speech errors](talk/event-evidence/speech-panel.json) |
| [Conversational initiative](talk/INITIATIVE.md) | Ask for missing information and follow up when another mind learns something relevant. | [Listen](talk/initiative-evidence/conversation.wav) · [72 trials](talk/initiative-results.json) |
| [Curiosity](talk/CURIOSITY.md) | Learn which question is likely to resolve the most uncertainty under a fixed budget. | [Paired results](talk/curiosity-results.json) · [Signed training replay](talk/curiosity-evidence/signed-training.json) |
| [Adaptive curiosity](talk/ADAPTIVE.md) | Test whether one paid question per turn can reveal an unexpected change in the witness. | [First study](talk/adaptive-results.json) · [Fresh seeds](talk/selective-results.json) |
| [Epistemic trust](talk/TRUST.md) | Compare contradictory reports, trace shared origins and learn which witness to ask by topic. | [Signed exchanges](talk/trust-evidence/trace.json) · [Benchmark and follow-up](talk/trust-results.json) |
| [Belief revision](talk/REVISION.md) | Trace what follows from a mistaken belief and correct the minds that heard its consequences. | [Signed exchanges](talk/revision-evidence/trace.json) · [2,048 worlds](talk/revision-results.json) |
| [Autonomous investigation](talk/INVESTIGATION.md) | Choose indirect tests without an answer key, then decide whether to correct the recipients. | [Signed trials](talk/investigation-evidence/trace.json) · [Paired simulations](talk/investigation-results.json) |
| [Self-calibrating investigation](talk/CALIBRATION.md) | Estimate reader accuracy from agreement, redirect questions and measure recovery after repair. | [Signed trials](talk/calibration-evidence/trace.json) · [Paired simulations](talk/calibration-results.json) |
| [Shared errors](talk/SHARED.md) | Compare two views of one unknown target, group readers that change together and seek other evidence. | [Signed trials](talk/shared-evidence/trace.json) · [Seven conditions](talk/shared-results.json) |
| [Active experimentation](talk/INTERVENTION.md) | Change a setting, try to repeat the effect on new targets and follow the consequences of switching. | [Signed trials](talk/intervention-evidence/trace.json) · [Six conditions](talk/intervention-results.json) |
| [Independent verification](talk/VERIFICATION.md) | Learn which observations to trust while spending at most two checks across eight stations. | [Signed trials](talk/verification-evidence/trace.json) · [Learning curves](talk/verification-results.json) |
| [Intellectual humility](talk/HUMILITY.md) | Replay a stalled investigation and test whether challenging a confident estimate helps. | [Signed trials](talk/humility-evidence/trace.json) · [Four conditions](talk/humility-results.json) |
| [Verifying the verifier](talk/VERIFIER.md) | Ask a third source about suspected shared errors with the same two checks. | [Signed runs](talk/verifier-evidence/trace.json) · [Initial study](talk/verifier-results.json) · [Fresh trials](talk/verifier-holdout.json) |
| [Inventing an independent test](talk/INVENTION.md) | Build two weighings from scratch when three witnesses share a mistake. | [Signed trials](talk/invention-evidence/trace.json) · [Four conditions](talk/invention-results.json) |
| [Learning the instrument](talk/DISCOVERY.md) | Learn an unfamiliar sensor from calibration bits. Send eleven weights to a new planner and test what accumulates. | [Signed trials](talk/discovery-evidence/trace.json) · [Model](talk/discovery-evidence/weights.wav) · [Eight stages](talk/discovery-lineage.json) |
| [Learning a nonlinear model](talk/STRUCTURE.md) | Choose a reversal rule, fit its weights and send both through Fari to another machine. | [Signed trials](talk/structure-evidence/trace.json) · [Model](talk/structure-evidence/model.wav) · [Paired instruments](talk/structure-twins.json) |
| [Recursive model discovery](talk/RECURSIVE.md) | Decide when to expand a model, test the replacement, and teach the result to a new planner. | [Signed trials](talk/recursive-evidence/trace.json) · [Model](talk/recursive-evidence/model.wav) · [Fresh instruments](talk/recursive-holdout.json) |
| [Teaching uncertainty](talk/UNCERTAINTY.md) | Send a teacher’s error count through Fari. Let the pupil check and revise its inherited model before testing. | [Signed trials](talk/uncertainty-evidence/trace.json) · [Lesson](talk/uncertainty-evidence/model.wav) · [Stress test](talk/uncertainty-stress.json) |
| [Independent skepticism](talk/SKEPTICISM.md) | Spend two independent checks on eight teachers. Learn whose model to reverse from memory and when to check again. | [Signed sessions](talk/skepticism-evidence/trace.json) · [Results](talk/skepticism-results.json) · [Forgetting](talk/skepticism-recency.json) |
| [Adaptive forgetting](forgetting/README.md) | Hold each check fixed and learn how strongly to discount earlier evidence for changing teachers. | [Original study](talk/FORGETTING.md) · [Signed sessions](talk/forgetting-evidence/trace.json) · [Replication](talk/forgetting-holdout.json) · [Learned model](talk/forgetting-dynamics.json) |
| [Cogitamus Base v0.1](base/README.md) | Transfer a lesson learned from scale readings to a fresh mind choosing questions in conversation. | [Signed lesson](base/lesson.json) · [Learning history](base/lineage.jsonl) · [Five panels](base/results.json) |
| [Autonomous curriculum](curriculum/README.md) | Can eight generations design more useful experiments with the same 96 readings? | [Analysis plan](curriculum/protocol.md) · [Signed handoffs](curriculum/handoffs.json) · [All controls](curriculum/results.json) |
| [Learning to learn](metalearn/README.md) | Can a successor choose a better test, interpret identical readings and learn when to forget? | [Study](metalearn/results.json) · [Matched readings](metalearn/matched.json) · [Strategy results](metalearn/strategy.json) |
| [Optical Listening](vinyl/README.md) | Recover a melody from silent groove images and check each block half a turn later. | [Nine conditions](vinyl/results.json) · [Retuning](vinyl/retune/results.json) · [Recall](vinyl/recall/results.json) |
| [Finding the needle](vinyl/position/README.md) | Compare learning from scratch, a full score in Memoria and continued visual tracking. | [Positions](vinyl/position/results.json) · [False matches](vinyl/position/gate.json) |
| [A record from memory](vinyl/induction/README.md) | Start with an empty graph, discover repeated sounds and let a fresh player perform the learned arrangement. | [Handoff and controls](vinyl/induction/results.json) · [Memoria graph](vinyl/induction/graph.json) |

## Lab pages

Each link in the first column opens the checked-in HTML source. Use the corresponding launcher from the repository root to serve its data and audio. The voice and live device consoles have additional setup instructions in the linked guides. The most recent replays work offline once Go dependencies are cached.

| Page source | Launcher or setup | Local address |
|---|---|---|
| [Spoken digits](human/index.html) | [Voice setup](human/README.md) and `./lab/human/run.sh` | [8173](http://127.0.0.1:8173/) |
| [Conversation](talk/index.html) | [Conversation setup](talk/README.md) and `./lab/talk/run.sh` | [8174](http://127.0.0.1:8174/) |
| [Two-device console](talk/device.html) | [Device setup and launch](talk/DEVICES.md) | [8175](http://127.0.0.1:8175/) |
| [Curiosity](talk/curiosity.html) | [Two-device question budget](talk/CURIOSITY.md) | [8181](http://127.0.0.1:8181/) |
| [Adaptive curiosity](talk/adaptive.html) | `./lab/talk/run.sh adaptive-serve` | [8182](http://127.0.0.1:8182/) |
| [Epistemic trust](talk/trust.html) | `./lab/talk/run.sh trust-serve` | [8183](http://127.0.0.1:8183/) |
| [Belief revision](talk/revision.html) | `./lab/talk/run.sh revision-serve` | [8184](http://127.0.0.1:8184/) |
| [Autonomous investigation](talk/investigation.html) | `./lab/talk/run.sh investigation-serve` | [8185](http://127.0.0.1:8185/) |
| [Self-calibrating investigation](talk/calibration.html) | `./lab/talk/run.sh calibration-serve` | [8186](http://127.0.0.1:8186/#run-3) |
| [Shared errors](talk/shared.html) | `./lab/talk/run.sh shared-serve` | [8187](http://127.0.0.1:8187/#run-2) |
| [Active experimentation](talk/intervention.html) | `./lab/talk/run.sh intervention-serve` | [8188](http://127.0.0.1:8188/#run-2) |
| [Independent verification](talk/verification.html) | `./lab/talk/run.sh verification-serve` | [8189](http://127.0.0.1:8189/#run-2) |
| [Intellectual humility](talk/humility.html) | `./lab/talk/run.sh humility-serve` | [8190](http://127.0.0.1:8190/) |
| [Verifying the verifier](talk/verifier.html) | `./lab/talk/run.sh verifier-serve` | [8191](http://127.0.0.1:8191/) |
| [Inventing an independent test](talk/invention.html) | `./lab/talk/run.sh invention-serve` | [8192](http://127.0.0.1:8192/) |
| [Learning the instrument](talk/discovery.html) | `./lab/talk/run.sh discovery-serve` | [8193](http://127.0.0.1:8193/) |
| [Learning a nonlinear model](talk/structure.html) | `./lab/talk/run.sh structure-serve` | [8194](http://127.0.0.1:8194/) |
| [Recursive model discovery](talk/recursive.html) | `./lab/talk/run.sh recursive-serve` | [8195](http://127.0.0.1:8195/) |
| [Teaching uncertainty](talk/uncertainty.html) | `./lab/talk/run.sh uncertainty-serve` | [8196](http://127.0.0.1:8196/) |
| [Independent skepticism](talk/skepticism.html) | `./lab/talk/run.sh skepticism-serve` | [8197](http://127.0.0.1:8197/) |
| [Adaptive forgetting](talk/forgetting.html) | `./lab/talk/run.sh forgetting-serve` | [8198](http://127.0.0.1:8198/) |
| [Cogitamus Base](base/index.html) | `go run ./lab/base` | [8199](http://127.0.0.1:8199/) |
| [Autonomous curriculum](curriculum/index.html) | `go run ./lab/curriculum` | [8200](http://127.0.0.1:8200/) |
| [Learning to learn](metalearn/index.html) | `go run ./lab/metalearn` | [8201](http://127.0.0.1:8201/) |
| [Optical Listening](vinyl/listen/index.html) | `go run ./lab/vinyl/listen` | [8202](http://127.0.0.1:8202/) |
| [A record from memory](vinyl/induction/study/replay.html) | [Build the interactive replay](vinyl/induction/README.md) | Open the generated `song-graph.html` locally |

The voice experiments have independent launchers and tests. Run `./lab/talk/run.sh text` from the repository root for a terminal conversation using only Python 3 and Go. The browser microphone and speech models are optional.

## Check the records

From the repository root, use Go 1.26 or later. The checker needs only the standard library.

```sh
go run ./lab/check
```

This checks the published counts across all three seeds, the frozen model fingerprints and the correct routes for the first 16 questions. It reads the stored reports. To generate the evidence again, run the training and replay below.

To check a fresh copy, pass the directory containing `lessons/` and `patch/` as an argument. The site checks all four input files against [the saved hashes](evidence.sha256). After reviewing an intentional evidence update, run `go run ./lab/check -pins` and inspect the difference before replacing the manifest. Run `go test ./lab/check` to confirm the saved hashes match.

## Reproduce the experiments

Use Bash, [Go](https://go.dev/dl/) 1.26 or later with a C compiler for the race detector, and [uv](https://docs.astral.sh/uv/). The script selects Python 3.12 and installs [PyTorch and NumPy](requirements.txt) in a uv-managed environment. First use may download tools and packages. The experiments use local CPU computation, synthetic data and disposable identities. They need no service credentials.

```sh
./lab/verify.sh
```

The script runs the Go tests and vet, trains the teachers and listeners, verifies the signed messages, then trains and evaluates the patch policies. It uses seeds 109, 263 and 587. A temporary directory holds all generated weights and reports. The script runs the same [Go checker](check/main.go) on these reports and flags any byte differences from the published files.

For an exact repeat on matching hardware, add `--exact`. This makes any difference in the four evidence files fail the run. The reference system used Apple silicon, Python 3.12.12, PyTorch 2.8.0 and NumPy 2.3.5 with one training thread. Different CPU kernels can change weight digests and some comparison scores. Once the dependencies are cached, run offline with

```sh
UV_OFFLINE=1 GOPROXY=off ./lab/verify.sh --exact
```

To run just the [signed lesson replay](wire/README.md) and [clarification](probe/main.go) tests, use

```sh
go test -race -mod=readonly ./lab/...
go vet -mod=readonly ./lab/...
```

## Interpret the evidence

The listener used temporary context to combine two familiar changes in a new setting. The patch scorer identified a useful question from an engineered cue. A deterministic rule tied each model. All three seeds shared the same test worlds. These pilots leave open whether learned policies add value when the relevant question or the underlying structure is unknown.
