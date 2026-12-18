# Who asks first?

[Listen to both devices for 56 seconds](initiative-evidence/conversation.wav) · [Inspect the trace](initiative-evidence/trace.json) · [See the controlled trials](initiative-results.json)

Tell Elora, “Ben plans to give the book to his brother.” Then speak only to the Mac. Elora can ask a question, remember the unresolved plan across other turns and speak again when the Mac learns a relevant fact.

| Input from the simulated speaker | Elora’s spontaneous follow-up |
|---|---|
| To Elora · “Ben plans to give the book to his brother.” | “Who is Ben’s brother?” |
| To Mac · “Sam has the camera.” | None |
| To Mac · “Sam is Ben’s brother.” | “Has Ben given the book to Sam yet?” |
| To Mac · “I think Ben gave the book to Sam.” | “I heard Sam may have received the book. Can you confirm that handoff?” |
| To Mac · “Ben gave the book to Sam.” | “That matches Ben’s plan. Sam received the book.” |
| To Mac · Repeat the identical recording. | None |

Each addressed mind also acknowledges the report. The Mac mind then exits. The first question from the simulated speaker is “How do you know?” Elora attributes the plan to the speaker and the relationship and handoff to the Mac.

## Try the conversation

Run `./lab/talk/run.sh initiative-text` from the repository root for two independent local Go processes. Try answering a question yourself or delaying the answer.

```text
B Ben plans to give the book to his brother.
B I'm not sure.
A Sam has the camera.
B What's still open?
B Sam.
B Not yet.
A I think Ben gave the book to Sam.
B Yes, he did.
B How do you know?
```

Try changing just the relative, cancelling the plan before any handoff or giving Ben two plans with different items. A bare yes only confirms a single eligible handoff question. If several plans are in focus, name the event. Say “Reset” to clear the addressed mind. There is no permanent memory across restarts.

For speech, follow the [two-device setup](DEVICES.md) on both machines, then run this on the Mac.

```sh
./lab/talk/run.sh device-serve --initiative --port 8180 \
  --target user@host --remote-root /absolute/path/to/cogitamus
```

Open the [local console](http://127.0.0.1:8180/). The guide sends text. You can also use the microphone, review the recognized words before committing a report and replay both voices in sequence. Select the mind that asked the question to answer it directly. The plan list shows the latest states of participating minds. Turning sharing off suspends exchanges for that turn. Previously imported reports remain until cleared. Reports made while disconnected can be shared on a later connected update.

## What the test isolates

We replayed the same six statements with three settings.

| Setting | Spontaneous behavior |
|---|---|
| Original events mode | No questions or unsolicited updates |
| Initiative with the two minds isolated | The first question only |
| Initiative with signed sharing | Three questions and one conclusion |

The [text trials](initiative_trials.py) also create 72 fresh pairs of processes. Six scenarios cross six groups of names and objects in both directions. The trials check the ordinary sequence, a changed recipient, cancellation, an already known relationship, interrupted sharing and two simultaneous plans. All 312 statements occurred before any human question in their respective trials. The assertions compare every change and every expected silence. Across those trials 120 statements produced no extra follow-up. The peers rejected 1,512 modified or replayed packets in 504 signed request and reply exchanges. All 12 complete sequences preserved the listener’s explanation when the other process stopped.

The [first recording](initiative-evidence/first/conversation.wav) failed one of eleven checks. The Mac heard “Ova” for “Ava” in the unrelated sentence. [Its trace](initiative-evidence/first/trace.json) retains the error. For the second run we deliberately changed the distractor to “Sam has the camera.” Mentioning the correct person with the wrong object did not resolve the family relationship. All eleven checks passed, including exact input symbols and the duplicate waveform. Both runs used synthetic speech on a physical arm64 Mac and x86-64 Linux machine. These two scripted runs do not measure recognition of spontaneous human speech.

## How a mind decides to speak

The [Go policy](initiative.go) tracks up to six directly reported plans per mind by actor and item. It checks the object and any unresolved relationships through the existing [signed Fari exchange](event_wire.go). A temporary copy of the conversational context lets it check a plan without changing the current question just because another packet arrived. It compares the resulting status, people, time and choices to the last notice. Fresh signatures alone cannot trigger a repeat.

The [relay](initiative.py) gives each participating mind a turn to check its own memory after an accepted report or clarification. Each Go mind chooses the topics to request. The relay transports signed envelopes, renders decisions in English and plays each device’s locally synthesized audio. It sends no transcript to the other mind to decide what changed. SSH also carries the console’s speech input, output and diagnostics to and from the selected device.

The policy is deterministic and event driven. It can revisit a plan when a report arrives, including after a break in contact. It does not wake up on a clock, invent goals, learn new kinds of relationships or interpret unrestricted speech. Completed entries remain available for corrections and count toward the six slots until replaced, cancelled or reset. Time labels and pre-existing reports cannot establish when or why a handoff occurred. See the [events lab](EVENTS.md) for the underlying rule set.

## Reproduce the checks

The following commands need only Go and Python plus the repository’s Go dependencies. Run from the repository root.

```sh
./lab/talk/run.sh initiative-check | diff - lab/talk/initiative-results.json
./lab/talk/run.sh initiative-audit
./lab/talk/run.sh initiative-audit initiative-evidence/first/trace.json
(cd lab/talk/initiative-evidence && shasum -a 256 -c SHA256SUMS)
```

The audits reopen each of 48 signed frames and check the recorded histories. The text checks separately compare the expected request topics and response symbols, verify the source references and reproduce the controls. The signatures cover Fari frames. The audio and English transcript are separate evidence.

To record another run with the pinned voice assets on both devices, choose a fresh absolute output directory. Add `--first` for the original Ava sentence or `--host-key-alias` if required by your SSH setup. The command saves the trace and audio even when a strict check fails.

```sh
./lab/talk/run.sh initiative-demo --target user@host \
  --remote-root /absolute/path/to/cogitamus --output /tmp/cogitamus-initiative-run
```
