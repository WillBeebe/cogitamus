# Did Ben follow through?

[Listen to the 65-second exchange](event-evidence/conversation.wav) · [Read the trace](event-evidence/trace.json) · [Replay the question](event-evidence/question.wav)

A Mac hears that Sam is Ben’s brother and that Ben has a book. Elora hears that Ben plans to give the book to his brother tomorrow. Neither mind alone can name the intended recipient. Elora asks for information about the book and then about Ben’s brother. It answers “Sam is supposed to get the book tomorrow.”

The same recording of “Who has it now?” gets three answers.

| When Elora hears the question | Answer |
|---|---|
| After hearing about the plan | Ben has the book. |
| After the Mac learns that Ben gave it to Sam | Sam has the book. |
| After the Mac mind exits | Sam has the book. |

Asked whether Ben followed through, Elora says “The handoff to Sam matches the plan, but I don’t know when it happened.” The report gives no date. Elora can still explain where each premise came from after the Mac exits.

## Try it with two minds

From the repository root, run `./lab/talk/run.sh events-text` for two independent processes on one computer. Use A and B to choose the listener.

```text
A Maya is Leo's sister.
A Leo has the camera.
B Leo plans to give the camera to his sister tomorrow.
B Who is going to get the camera?
B Does Maya have it yet?
A Leo gave the camera to Maya.
B Who has it now?
B Did Leo follow through?
B How do you know?
A Maya handed the camera to Kim.
B Who has it now?
B And before that?
```

Try changing a single detail. Say “Leo cancelled the plan” to B before any handoff. Ask who has the camera. Start again and leave out the first line. When B asks who Leo’s sister is, answer “Her name is Maya.” If two people fit the same role, say “the second one” or give the name. Say “I think” before a report to see how uncertainty changes the reply.

If you say “I’m not sure,” the mind leaves the question open. Try “I think it’s Maya.” The other mind can now answer tentatively. A definite report of the same relationship from the same speaker upgrades the answer.

## Speak across two devices

Follow the [two-device setup](DEVICES.md) on both machines. Start the console with the remote checkout and existing trusted SSH host.

```sh
./lab/talk/run.sh device-serve --events --port 8179 \
  --target user@host --remote-root /absolute/path/to/cogitamus
```

Open the [local console](http://127.0.0.1:8179/). The nine guided lines send text and play spoken replies. You can also select either mind and speak or type. By default, the microphone asks you to review recognized updates before sending them to memory. Edit the transcript, confirm it or discard it. Questions go through immediately. Turn off review to hear the unassisted system. A recording goes to the selected device for recognition. Peer exchanges carry signed Fari symbols. No microphone recording is saved by the console.

The scripted run uses synthetic speech without review. Use a new absolute output directory for each run. Add `--host-key-alias` if your SSH configuration needs one.

```sh
./lab/talk/run.sh events-demo --target user@host \
  --remote-root /absolute/path/to/cogitamus --output /tmp/ben-and-sam
./lab/talk/run.sh events-panel
```

To try the harder case add `--actor Leo --person Maya --role sister --item camera`. Add `--confirm-identity` to simulate the speaker saying yes if asked whether two readings refer to one person. The command saves its evidence and exits unsuccessfully if any strict check fails. Recognition can vary between runs.

## What we measured

| Experiment | Observation |
|---|---|
| [24 controlled text scenarios](event-results.json) | Six groups of people and roles crossed with four objects. Both minds lacked the complete answer alone. All 24 resolved it after sharing, switched the predicted recipient when only the relationship changed and preserved the holder through cancellation. |
| Transport controls | The peers rejected 144 modified or repeated packets. Clearing imported facts removed the answer and its prior explanation. |
| [Ben and Sam](event-evidence/trace.json) | The chosen clear-name example passed all eight checks on a physical arm64 Mac and an x86-64 Linux host. All 12 synthetic inputs produced the intended symbols. |
| [First Maya run](event-evidence/first/trace.json) · [Audio](event-evidence/first/conversation.wav) | The recognizer produced “Myer” in a relationship and “Maia” in the handoff. The original implementation treated them as different recipients. Four of eight checks passed. |
| [Clarification run](event-evidence/clarified/trace.json) · [Audio](event-evidence/clarified/conversation.wav) | After adding an identity question, a scripted spoken confirmation restored the plan match. Five of eight checks passed. Three of 13 inputs still had the wrong name. The two Maya recordings document earlier iterations before the final time qualification. |
| [Separate speech panel](event-evidence/speech-panel.json) | Eighteen phrases, two synthetic voices. Exact operation, certainty and all name, object, role and time fields matched on 23 of 36 recordings. The typed equivalents matched on 17 of 18 phrases. Eight spoken misses prompted a retry. Three would write different fields without review, including “Alva” for “Ava” and “note book” for “notebook” twice. |

The panel includes four inputs per voice where declining to interpret the utterance is the expected behavior. The guided example was selected after speech pilots. These are small scripted tests. No spontaneous human speech was scored in this experiment.

## What each mind does

The [English adapter](event_english.py) maps a bounded set of phrases to a numeric operation, a certainty flag and five literal fields. Names are one word, with a limited ASCII alphabet. Objects can have several words. The [Go mind](events.go) holds the reports and dialogue context. It tracks intentions separately from possession, resolves a role, follows a single chain of transfers and asks for a missing name. A conflicting branch or cycle prevents a definite holder answer. Confirming two names applies only to the specific handoff in that mind. The engine uses explicit rules. No language model chooses the answer.

The [wire adapter](event_wire.go) asks for an item or a person's role. Each signed response replaces that peer's previous reports about that topic. Peers send only their own direct reports, up to 12 per topic. An empty reply withdraws a previous claim. The listener checks sender, scope and request identity. It retains the source of each report. The signatures establish the source of a message. They cannot establish whether a speaker was right or whether a name was heard correctly.

Time words are labels. A plan match concerns giver, recipient and item. A date disagreement prevents a match and missing dates leave timing unverified. The lab cannot reliably order repeated handoffs between the same people, establish that an event caused a later one or infer a motive beyond a stated intention. Relationships are explicit and directional. This mode is separate from the location and spelling labs.

## Recheck the evidence

These commands need Go and Python, with no speech models or remote device. The first command reruns the text scenarios and checks that the recorded question occurs three times in each track. The audits independently reopen all 48 signed frames and verify the saved histories. Timing, transcripts, human identity and replies are outside the signed envelopes.

```sh
./lab/talk/run.sh events-check | diff - lab/talk/event-results.json
./lab/talk/run.sh events-audit
./lab/talk/run.sh events-audit event-evidence/first/trace.json
./lab/talk/run.sh events-audit event-evidence/clarified/trace.json
```
