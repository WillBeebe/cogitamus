# Unfamiliar vocabulary and uncertain information

[Listen to the two-device conversation](language-evidence/device/conversation.wav) · [Signed turn trace](language-evidence/device/trace.json) · [Forty-world controls](language-results.json)

The Mac hears that a brass compass *might* be in a velvet pouch. Elora hears that the pouch is in a garden shed. Elora asks the Mac for the unfamiliar object and preserves the uncertainty as it combines both facts. When a new report gives the compass a different location, Elora identifies the conflict, asks which location is correct, and explains where each report came from. A later changed report reopens the disagreement. After a clarification and the Mac process stopping, Elora can answer “Where is it?” and “Is it really in the kitchen cupboard?”

The system still uses a bounded English parser and explicit location reasoning. In this experiment the memory table uses exact names directly, independently of the earlier learned 17-coefficient reader. The same signed Fari stream and score WAV codec carry the claims. This allows an unknown name to cross the two minds without a prearranged entity dictionary.

## Typed controls

Forty new process pairs each encounter a different object, pouch and location. The labels are composed from eight adjectives and five nouns, with numbered locations. No per-entity vocabulary is installed in the native peer.

| Trial | Result |
|---|---:|
| Unknown before peer teaching | 40 / 40 |
| Uncertainty preserved through the chain | 40 / 40 |
| Conflicts surfaced and user clarification resolved them | 40 / 40 |
| Changed peer report reopened the earlier conflict | 40 / 40 |
| Peer retraction withdrawn from the recipient | 40 / 40 |
| Complete local answer after the teacher exited | 40 / 40 |
| Modified request, modified report and replay rejected | 120 / 120 |

Additional focused tests cover an ambiguous short name, a cyclic location graph, a spelled invented name, an explicit choice between two sound-alike names (with a test pronunciation function), memory clearing, an unsupported negative claim and a contained-location question.

## What crosses Fari

The protocol binds a new grammar digest to the pinned public identities. A literal name is a length followed by 1–48 lowercase ASCII characters encoded as 16-bit symbols. For example, a previously unknown name can be introduced in a request without exchanging an ID table. The signed response carries the requested name, one location name and one of two explicit report types: possible or reported as definite. A separate reply conveys that the peer has no report. The actual speaker's certainty is recorded as a categorical qualifier; this is not a calibrated probability of truth.

The recipient retains one local and one imported report per subject, with the verified remote frame ID. If two claims disagree on a location, it asks the user to select a location. That clarification dismisses the specific contradictory report content. A change in the report reopens the issue. A retraction removes the relevant report. An uncertain link remains uncertain in the resulting chain, and a circular chain triggers a request for correction. Source explanations use the actual claims that supported the last answer.

## Speech boundary

The hardware dialogue uses synthetic English voices on the Mac and x86-64 Elora. The first attempted dialogue failed at the speech boundary: “hall cabinet” was recognized as “whole cabinet” and “ask the other mind” as “asked the other mind.” The recorded successful dialogue uses “kitchen cupboard” and handles both forms of the request phrase. This is an exploratory selected dialogue.

In a separate twelve-name panel using Elora's local speech recognizer, exact symbols matched in five of six unfamiliar ordinary phrases and one of six invented names. All twelve queries ended at unknown or a request to repeat. The full panel is in the signed dialogue report. Saying a truly unfamiliar name remains a difficult acoustic problem.

The first [spoken radio-alphabet experiment](language-evidence/spelling-first/trace.json) got zero of six invented names exactly because the recognizer misheard at least one codeword in each spelling. The strict parser requested a retry on every case. A new constrained decoder compares sequences of recognized words to the standard codeword spellings. When exact parsing fails it proposes the lowest-cost spellings, and the speaker must confirm a candidate before the mind adopts it.

The [confirmed-spelling experiment](language-evidence/spelling-confirmed/trace.json) recovered all six original names after explicit spoken confirmation. This is a retest of the development panel. In the [audible Zorvex demonstration](language-evidence/spelling-confirmed/conversation.wav), the Mac learns an invented name and its location from the confirmed spelling, Elora obtains the literal name through Fari, and the Mac stops running. Elora answers the confirmed spelling question and explains both sources. Ordinary pronunciation of Zorvex was still misrecognized as “zorves.” The spelling repair does not silently reinterpret an uncertain name.

The [held-out name run](language-evidence/spelling-holdout/trace.json) keeps the decoder fixed and adds six fresh invented names. Three of the six spellings were exact without repair, and two more were recovered after confirmation, for five of six. All six development names again recovered. The remaining held-out name, Marnak, requested a retry. The same run demonstrates that the recipient can suggest Zorvex when the recognizer hears “zorves.” A subsequent one-word selection, “first,” was misrecognized as “versed,” and the mind requested repetition. The console's explicit text and choice controls provide a fallback when a short confirmation is misheard.

## Try it

```sh
./lab/talk/run.sh language-text
./lab/talk/run.sh language-check
./lab/talk/run.sh language-audit
```

The text path needs Go and Python's standard library. To speak to two actual devices, install this checkout and the checked speech models on both, then use the same SSH setup described in [the device lab](DEVICES.md):

```sh
./lab/talk/run.sh device-serve --language --port 8178 \
  --target user@host \
  --remote-root /absolute/path/to/cogitamus
```

Open [the language console](http://127.0.0.1:8178/). Try the following with the two minds:

* “I think the brass compass is in the velvet pouch.”
* “The velvet pouch is in the garden shed.”
* “Where is the brass compass?”
* “Are you sure?”
* “The brass compass is in the kitchen cupboard.”
* When asked which is correct, say “The velvet pouch.”
* “Ask the other mind about the brass compass.”

If a name is unfamiliar, say “the thing spelled zulu oscar romeo victor echo x-ray.” The console also has a text entry for exact spelling. The answer is still synthesized on the queried device. The new language mode binds to loopback and uses the existing authenticated SSH connection to the other machine.

Use `language-demo` or `language-spell-demo` in place of `device-serve --language --port 8178` with `--output /absolute/path/to/new-proof-directory` to reproduce the automated audio experiments. They create fresh disposable identities and save the signed report.
Add `--holdout` to the spelling experiment to include the six additional invented names.
