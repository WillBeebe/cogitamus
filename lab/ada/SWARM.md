# Ada 07 · Conversation research swarm

**Start here on Elora.** This is the complete implementation brief for two reported defects, one speculative speech experiment and twenty follow-on studies. The numbers below are proposed gates unless explicitly labeled historical. No part of this document claims that the fixes are live or that the experiments have run.

[Agent assignment](#agent-assignment) · [Elora setup](#elora-setup) · [Dependency graph](#dependency-graph) · [Priority fixes](#priority-fixes) · [Ada 07 experiment](#ada-07-experiment) · [Case matrix](#case-matrix) · [Branch guide](#branch-guide)

## Agent assignment

Copy this to the coordinating agent, or give it this file and the branch IDs it owns.

> Read `AGENTS.md` and `lab/ada/SWARM.md` on the current Cogitamus main branch. Start with F1 and F2 in isolated workspaces. Build failing tests first. Integrate both fixes into the control and all treatments. Then implement Ada 07, starting with the offline tests and paced replay. Run the five-arm pilot when its inputs are ready. Lock one candidate before confirmation. Preserve the working Ada 06 demo and all 64 browser voice specialists. Keep recognition, text inference and session memory on Elora. Save reproducible evidence and the decision for every attempt, including failures. Once the foundation contracts are safe, schedule the twenty studies below by dependency, in waves. Delegate independent local work in parallel and serialize shared inference. Stay within the assigned compute budget. Use fixtures for any work that can proceed without private assets. Flag missing hardware or data explicitly. Do not publish a demo, deploy a release, change machine permissions, or interrupt live sessions.

For an individual assignment, substitute the branch ID in this prompt.

> Implement only **[ID]** from `lab/ada/SWARM.md`. Read the measurement rules, parent reports and fallback contracts. Use an isolated feature switch and a fresh results directory. Compare against a frozen control, run the specified pilot and adversarial tests, and return a short report with raw redacted measurements, failures, resource cost, a decision and rollback instructions. If blocked, deliver the runnable offline part and name the missing input. Do not overwrite sibling work or change the live demo. Leave releases to the release owner.

### Work order

1. **F1 and F2 in parallel.** F1 owns conversational memory and response filtering. F2 owns device readiness and the first frame. The coordinator integrates the shared browser event flow and checks each switch alone and together.
2. **Ada 07.** Split ownership between capture and timing, session and inference, and an independent replay harness. Agree on protocol fixtures before integration. Keep S0 available. The 25-turn pilot and conditional 60-turn confirmation cover the foundation only. Device and listener checks are separate.
3. **Five parallel tracks.** After the foundation contract passes, start A1, B1, C1, D1 and E1. Use one owner per track or run the same queue serially. Never run two measured inference trials concurrently on the shared slot. Prioritize A1, E1 and B1 for delay, C1 for repetition and D1 for delivery.
4. **Advance by evidence.** Require each parent’s tested interface or safe fallback. A slower treatment can be retired without losing its fixtures. A failed safety invariant blocks dependents until repaired. Keep independent work moving. Use one assigned branch or wave as the cost boundary and avoid a full grid of combinations.
5. **Return results.** Record each decision as advance, retire, inconclusive or blocked. Include exact reproduction and rollback commands, code and model versions, attempted counts, paired values, errors, remaining unknowns and the next eligible IDs. Keep shared reports scrubbed. Keep the private launcher and local addresses outside Git.

## Elora setup

Read [the repository instructions](../../AGENTS.md), [lab guide](../README.md), [reusable lessons](../LESSONS.md), [conversation initiative](../talk/INITIATIVE.md), [two-device experiments](../talk/DEVICES.md) and [living vocabulary](../living/README.md). The [eight-channel handoff](../../base/channels/SWARM.md) is a separate project. Reuse its lessons about bounded queues and independent scheduling without changing its production defaults.

### Private Ada 06 control on Elora

**Already working on a branch?** Read the latest brief without changing your checkout using `git fetch origin main && git show origin/main:lab/ada/SWARM.md`. Keep your changes. The operator installs the control separately over trusted SSH. A Git pull cannot supply it. Check for the completed directory at the start of each wave. Ignore any partial transfer directory.

Run this in a fresh Bash shell on Elora. The subshell leaves your current directory and environment unchanged. Exit 3 means the control is pending. Continue the offline F1, F2, replay, cancellation and scheduling tests below. On any integrity mismatch stop using that copy, keep evidence of the failure and request a clean install. Never regenerate a manifest to make a mismatch pass.

```bash
(
  set -euo pipefail
  umask 077
  bundle="$HOME/.local/share/ada/controls/ada06-v1"
  if [[ ! -d "$bundle" ]]; then
    echo 'Private control pending. Continue the offline track.'
    exit 3
  fi
  cd "$bundle"
  pin=027c798f352d2323c3342f4c4b0e458f4bf87d099c82b7204be7ba31e5dcef07
  printf '%s  MANIFEST.sha256\n' "$pin" | sha256sum -c -
  sha256sum -c MANIFEST.sha256 > /dev/null
  bash verify.sh --full
)
```

After verification, source the environment in the shell for this assignment. This does not start a server. Keep the frozen directory unchanged. The historical benchmark scripts overwrite results beside their source, so create a private work copy for each run.

```bash
umask 077
source "$HOME/.local/share/ada/controls/ada06-v1/env.sh"
mkdir -p "$ADA06_RUNS"
run=$(mktemp -d "$ADA06_RUNS/trial.XXXXXXXX") &&
  cp -R "$ADA06_BUNDLE/ada05" "$ADA06_ROOT" "$run/" &&
  printf 'Private trial copy %s\n' "$run/ada06"
```

| Input | How to use it |
|---|---|
| `$ADA06_ROOT` | Frozen Ada 06 UI, warm and double-warm workers, WASM, dictionary, acoustic bank, WORLD, Go sources and local dependencies, historical backend, harnesses and past measurements. Keep the sibling `ada05/` for baseline imports. |
| `$ADA06_MODELS` | Qwen3 1.7B in `ada.gguf` and Whisper base.en in `whisper.bin`. Verify against `$ADA06_BUNDLE/MODELS.sha256`. The installer checks existing cache bytes first. Never use a substitute model for the matched control. |
| `$ADA06_BUNDLE/protocol/` | `cases.csv` and `tree.json` describe the experiment. Use this document as the governing protocol. These files contain no trial recordings. |
| `$ADA06_RUNS` | Private scratch and local results outside the repository. Record code revision, manifest hash, tool versions, topology, split, seed and arm. Keep the raw evidence private. Export only scrubbed summaries under the reporting rules. |

#### Verification levels

- **Assets.** `bash "$ADA06_BUNDLE/verify.sh" --kit` verifies the non-model control files. Authenticate the manifest with the pin above first. This level does not establish inference readiness.
- **Smoke.** `--smoke` adds capture and endpoint tests, three paired waveform comparisons, a synthetic split relay, playback acknowledgments and session isolation. Requires Node 20+ with global WebCrypto and DecompressionStream, Python 3.10+ for the archived control and permission to bind loopback. No microphone or hosted account is required.
- **Preflight.** `--full` adds both model digests, native tool discovery, whisper and ggml metadata and an offline Go/WASM compile in scratch. It starts no model. The archived control used the private Ada 05 tools directory, resident whisper.cpp 1.8.3, a C++17 compiler, pkg-config, whisper-cli and the llama-server b13665 CPU wrapper. Keep the wrapper on PATH because the model child receives a restricted environment. Go 1.26+ is needed for the module. For a matching rebuild start with Go 1.27.4 and matching `wasm_exec.js`, then compare bytes. The embedded WORLD needs no compiler for playback. Zig 0.13.0 is only for rebuilding WORLD. New repository code remains Go and Fari.
- **Real loopback.** Only the coordinator runs `bash "$ADA06_BUNDLE/verify.sh" --real` after preflight, with the shared inference slot free. This starts a disposable private backend and relay with hosted routes disabled, checks for resident Whisper and successful Qwen warmup, and runs one cold/warm pair through the Node worker. It prints the private results directory and removes its temporary services and address files. Record both rows as same-host diagnostics. These omit SSH, Safari, physical capture and speaker playback. Do not report a two-row comparison as a latency finding.
- **Scored runs.** Implement the five-arm harness in the checkout. Run the paced dry run before scheduling measured turns. The bundled question and reply support smoke tests only. Supply five approved human pilot clips and thirty additional held-out utterances separately under the [case matrix](#case-matrix). Keep held-out audio sealed until candidate lock. Missing clips block the affected scores. Safari, live microphone, acoustic and listener checks require their own device or operator sessions. Never reuse the live demo's credentials or infer success from a headless check.

### With only a clean checkout

- Work from the Go module root. Inspect the current tree before creating anything. Use Go for the harness, session state, scheduling, replay, scoring and protocol adapters. Express applicable decisions and message contracts in Fari. Check Go and Fari against the same fixture corpus. Honor the current root instructions on UI assets and dependencies. Do not add Python or alter archived experiments.
- Suggested layout under `lab/ada/` is `turn/` for state transitions, `capture/` for frame and device traces, `replay/` for the clock and fixtures, `cmd/trial/` for the runner and `testdata/` for synthetic cases. These are proposed files to build. First implement a fake clock, a fake sequential recognizer, one cancellable answer stream, and a fake renderer whose events can be inspected. Use deterministic fault injection and build the complete offline suite without network, audio devices or weights.
- The [case matrix](#case-matrix) and [dependency graph](#dependency-graph) below replace external CSV and JSON inputs for planning. Create a versioned manifest from the table. Do not treat its text as recordings or scored evidence. Tag each artifact with the code revision, experiment ID, seed, input provenance and condition. Record confirmed observations in the appropriate Memoria room. Keep hypotheses and held-out data separate.
- Historical source names below describe the behavior of an **external Ada 06 control**. They are reference points for porting and interoperability. They are not paths guaranteed to exist in a Cogitamus checkout. Keep the private kit outside the repository. If it is supplied, read it from a local `ADA06_ROOT` setting. Do not depend on a Mac directory layout. A missing control blocks measurements against Ada 06, but the Go/Fari tests and simulation can proceed.
- Run the repository checks below from the module root after adding the implementation. Check changed packages, their race tests, and the current root validation matrix as applicable. Report dependency or toolchain failures separately. A passing mock does not establish Safari behavior.

```sh
go run -mod=readonly ./lab/check
go test -mod=readonly ./lab/check
go test -race -mod=readonly ./lab/ada/...
```

### With the private control and approved fixtures

| Boundary | Reference in the original control | Responsibility |
|---|---|---|
| Browser | `mic.js`, `chat.js`, `index.html` | Capture, device readiness, session and turn IDs, final playback and acknowledgments |
| Inference and relay | `server.py`, `relay.py`, `provider.py`, `asr/` | Behavioral references for Go adapters. Preserve the final stream and validate the private route on both ends. |
| Voice | `voice.js`, `engine/init.js`, `engine/turn.js`, `engine/planner.js`, `minds/cmd/browser/main.go` | Freeze the prewarmed 64-specialist worker and WORLD for Ada 07. Later voice studies change source and regenerate the worker in isolation. |
| Prior tests | Ada 05 microphone and endpoint harnesses, Ada 06 Elora replay and warmup report | Audit fixture timing. Older replays feed data synchronously and older runners can pin another worker. |
| Transport | Verified private SSH tunnel from the browser host to Elora | Use a separate candidate service and loopback address. Never redirect a live conversation, expose the backend publicly or silently switch providers. |

The historical prewarmed Ada 06 worker SHA-256 is `192417adf0d234547630d4ec8df186829f5b23de3016af1d64e27d41c892c218`. Check the actual bytes before scoring. Record model checksums, recognizer mode and service version. Separate any mismatched configuration from the matched comparison. The reference has a resident whisper.cpp recognizer, Qwen3 1.7B on a single generation slot and five acknowledged exchanges in RAM. Whisper and Qwen are pretrained. The browser voice uses acoustic units and WORLD without a pretrained speech generator.

On Elora, verify local inference identity before scoring. Use a separate endpoint for the candidate if resource limits permit. Keep a fresh token, loopback binding and strict request validation. Preserve the private relay split for browser trials. Headless tests on Elora omit the network and browser path and must be labeled accordingly. Use Safari on the client for actual device checks. Never commit private addresses, machine-specific home paths, SSH control files, credentials, raw user recordings, original model assets or session transcripts. Leave the working control and public demos alone.

## Dependency graph

Each arrow means a required interface or a tested fallback. F1 and F2 are fixes. Ada 07 is the foundation. The twenty experiments are A1 through E4. The table and individual branch entries below also work in plain text.

```mermaid
flowchart TD
    F1["F1 · Ask once"] --> H["Ada 07 · Think during the pause"]
    F2["F2 · Keep the first word"] --> H
    H --> A1["A1 · Quiet speech"] --> A2["A2 · Pause intent"] --> A3["A3 · Adaptive endpoint"] --> A4["A4 · Barge-in"]
    H --> B1["B1 · First clause"] --> B2["B2 · Revision DAG"] --> B3["B3 · Two hypotheses"] --> B4["B4 · Spoken repair"]
    H --> C1["C1 · Question intent"] --> C2["C2 · Fact revisions"] --> C3["C3 · Context budget"] --> C4["C4 · Living glyphs"]
    H --> D1["D1 · Prosody continuity"] --> D2["D2 · Fari precision"] --> D3["D3 · Silent first buffer"] --> D4["D4 · Expressive delivery"]
    H --> E1["E1 · Cancellation cost"] --> E2["E2 · Audio transport"] --> E3["E3 · Browser scheduling"] --> E4["E4 · Adaptive policy"]
    E2 -.-> A3
    D3 -.-> A4
    A2 -.-> B3
    A3 -.-> B4
    B2 -.-> C3
    D3 -.-> C4
    B2 -.-> D3
    C3 -.-> D4
    D2 -.-> E3
    A3 -.-> E4
    B3 -.-> E4
    C3 -.-> E4
    D3 -.-> E4
```

Solid arrows follow each track. Dashed arrows show additional required inputs from other tracks. The wave table appears in the [branch guide](#branch-guide).

## Priority fixes

These are user-reported defects. Their causes and sizes still need measurement. Keep the fixes independent of preview mode. Include them in every arm of the main experiment and retain a clean Ada 06 regression comparison.

### F1 · Ask the opener once

**Desired conversation.** Ada asks “What’s on your mind?” once. “I’m thinking about harmonies” gets a relevant response. A pause, a non-answer, a topic change, the sixth follow-up or a microphone interruption must not prompt another version of that invitation. Opening a new conversation or explicitly clearing this one restores eligibility. A user quoting or requesting an explanation of the sentence is allowed. Target zero or one invitation, never require one.

**Where to inspect.** No fixed opener was found in the browser or the static system prompt. Trace generated output, repeated event delivery, duplicated playback and an accidental session reset separately. Use event IDs, counts and fixture labels. Do not log real transcripts. The local provider sees only the last five exchanges, so prompt wording alone cannot enforce this rule.

#### Design

1. Add a small, bounded, RAM-only Memoria record to the Elora session, using the historical `server.py` behavior as a reference. Key by conversation epoch and canonical question intent. Pin the single `open_topic` flag through history eviction, keep at most 32 other keys in an LRU, and expire with the session or clear. Record asked turn, status, optional answer turn and correction pointer. Use the existing acknowledged history for the actual answer. Keep no separate permanent transcript. Isolate users and increment the state version on relevant mutations.
2. Start with a deterministic, testable English intent list. Normalize curly apostrophes, case, punctuation and whitespace. Match direct invitations including “What is on your mind today?”, “So, what’s on your mind?” and “What would you like to talk about?” when used to solicit a new topic. Treat “What’s on your mind about the cello?” as a specific follow-up for review. Keep clarification questions, quotes, titles, user-authored words and reported speech intact. Enumerate ambiguous variants in the fixture manifest. Do not claim universal paraphrase detection. C1 expands this.
3. Give the Go equivalent of `provider.stream` a compact summary of already asked and answered intents. Ask it to answer directly, continue the specific thread or end naturally. Add an output guard **before both** raw delta display and Clauses.add. The current flow publishes model deltas before phrase splitting. Hold only a possible opener prefix across chunks until resolved, including an optional lead-in and a trailing sentence. Recognize multiple sentences in one chunk and the same opener twice within a reply. No fragment of a blocked question reaches text, voice, replay, download or memory. Cap unresolved text at 160 characters. On uncertainty about a matching prefix, discard the candidate sentence and use the safe fallback. Release clearly unrelated text promptly.
4. Drop a repeated trailing invitation without disturbing the answer. If the opener was the entire answer, retry once with the actual topic and a no-question instruction before emitting. If that fails, use a brief relevant declarative fallback from a reviewed set, or a clear request-retry status when no useful answer is possible. No endless retry or fake progress sounds. Feed exactly the accepted text into UI, phrase generation, audio and pending history.
5. Distinguish a **reserved** opener from a **presented** one. A private draft cannot reserve the conversation. On final selection atomically reserve against the conversation and turn. Track first visible emission or first played opener locally with a session-scoped latch so interruption after presentation cannot re-ask. Send an idempotent `presented` event with the exact turn and recognized intent, through the allowlisted relay. If its receipt is lost, send the latched state again with the next turn. It can only suppress this one intent for this session. Discard reservations for wholly unseen output on stop or error once confirmed. For ambiguous delivery suppress further invitations for this session. A fresh epoch discards both latches.
6. Only the normal playback ACK commits the completed question/answer exchange. On a subsequent acknowledged user answer link it to a specific outstanding intent when confident. Mark unrelated or ambiguous replies unanswered. Corrections supersede earlier answer pointers. A visible but interrupted opener may count as presented without being remembered as an answered turn. No draft can affect either marker. Invalidate stale preview contexts on any relevant change. Preserve the same session across repeated mic starts and continuous listening.

**Proof.** Use scripted streams split at every character of the opener plus ordinary controls. Include repeated variants in one response, delayed duplicate packets, a 12-turn conversation, non-answer, cancellation before and after presentation, failed ACK, repeated ACK, lost presentation marker, failed retry, Clear, another tab, model switch and private draft revocation. Simulate two sessions concurrently. Assert no second unsolicited opener per epoch across all output surfaces, no duplicate or phantom answer, exactly one new opportunity after reset, and no suppression of the labeled controls. Confirm against 10 conversations of at least 8 turns using controlled text first. Add 3 live-model spot checks if available. Report guard delay on clean replies, fallback count and wrong suppressions. Any leak or double ask fails the fix.

### F2 · Make the first word safe

**Observed symptom.** A user reports roughly two seconds between tapping the mic and effective listening. This is a start-of-capture problem. Keep it separate from end-of-speech and model latency. Never suggest that audio from before the device delivered frames can be recovered.

#### Trace and repair

1. Timestamp the user gesture, audio-context running, permission request/resolution, track unmute, input module ready, graph connected, first input callback, first verified usable frame, visual ready cue, audible cue onset if enabled, first speech frame and first captured phoneme. Use monotonic times. Report first permission, already granted, warm repeat, continuous reopen and Bluetooth/device switch separately. The output onset detector is unrelated to microphone readiness.
2. Today chat.js listen() awaits startAudio(), which also waits for an output-monitor module, then starts getUserMedia. mic.js waits for input worklet setup and returns on connection. Neither proves samples have arrived. Under the same user gesture begin AudioContext.resume and the permission request promptly, prepare input processing concurrently, and decouple the optional output monitor. Reuse registered modules per context. No pre-click capture. If permission resolves after cancellation, stop every late track. Do not gate audio on a network request.
3. Begin buffering immediately when capture delivers frames. Use the existing samples array and preserve the 220 ms onset margin. Compare with a 400 ms ring only if measured loss persists. Keep silent start separate from the 20-second turn limit, bound permission/device waits and release on error. Add a first-frame handshake for AudioWorklet and ScriptProcessor fallback. Check live, enabled, unmuted track, running context and advancing input timestamps. Confirm a short run of frames (e.g. two 20 ms frames), retaining them from frame one. A voice threshold would require speaking before “ready” and must not be the gate. For prolonged device startup zeros or muted tracks, keep “Starting microphone…” until valid progression, show a timeout/retry, and test actual silent rooms. A software sample alone cannot prove hardware audibility.
4. On tap show “Starting microphone…” synchronously and leave Cancel usable. While permission is pending explain the browser prompt. Only after readiness show “Listening — speak now” and a live meter with an accessible status change. Offer a quiet, short optional ready tone with a gentle ramp and visible mute control. Never play it before capture is live, on denial, or on a canceled turn. Default to visual-only until speaker echo tests pass. Keep the pre-roll through the tone. No blanket muting of the first syllable. Exclude the cue from reply metrics. Test that the cue alone cannot submit a turn, appear in ASR or cancel a preview.
5. For single turns, stop tracks when done. If repeat startup is expensive, evaluate track reuse only in explicit continuous mode with a visible active-mic indicator and user consent. Drop all between-turn audio immediately. End, hidden tab, navigation, route change, permission loss and device errors release the track and buffers. A delayed callback from a previous turn must never relight “Listening.” No automatic always-on microphone.

**Proof.** Inject 0/100/500/2000 ms delays independently at permission, unmute, worklet and first frame. Include fallback and sample rates 44.1 and 48 kHz. Feed known words starting on the first input frame, 100 ms before readiness, at readiness and 50/200 ms after it. Also place one word before the first available frame as a negative control. Compare extracted PCM and ASR against the identical uncut input so recognition mistakes are distinguished from capture loss. Verify cancellation, denied access, all-zero input, late track, tab hide, continuous mode and output echo. Do not count fixtures that start before any possible capture as recoverable.

**Gate.** No “Listening” before usable input, no newly clipped first words delivered by the device, no stuck capture and no cue-induced submissions. Proposed targets are visual feedback within 100 ms of tap and ready indication within 100 ms of confirmed input. Aim for already-authorized warm tap-to-ready p95 below 300 ms. Report real delay honestly when hardware misses it. Compare at least 10 cold and 20 warm Safari starts with consent before claiming a hardware fix. Include clips beginning with plosives and quiet vowels, a wired or built-in mic and any available Bluetooth route. Where no listener or hardware is available mark those checks pending. Keep the truthful readiness cue even if faster acquisition fails.

## Ada 07 experiment

**Question** — Can Ada use silence to recognize a possible ending and begin a private response, then change direction if the speaker continues, without cutting them off or remembering an abandoned thought?

**One proof case** — “Play something on the cello” · 420 ms pause · “actually, make that the piano.” Use a harmless musical-idea request in live trials. The first draft may discuss cello. On the first resumed speech frame that draft loses eligibility. The only visible and spoken response addresses piano. A follow-up should recall piano. No instrument is actually played and no action is dispatched.

### What changes

Keep the microphone open through the existing end detector. Start a disposable job on Elora earlier. Run the identical final request when the endpoint actually fires. If the input and context still match, attach to the existing job. Revision in this experiment means discarding the old plan and recomputing on the extended utterance. Later branches test reusing parts of a changed plan. A plan here consists of recognized input, selected context and a tentative public answer stream. Collect no hidden reasoning.

The detector analyzes 20 ms frames. The 550 ms configuration first fires at 560 ms on aligned silence. A normal clip ends 160 ms after the last voiced frame and starts up to 220 ms before detected speech. The exact same source interval can already exist at 300 ms. A 300 ms preview offers 260 ms of overlap, a 400 ms preview offers 160 ms. Transport, contention and validation can consume that opportunity. The fallback callback can overshoot. With this gate, onset under 500 ms from the actual last voiced frame is not the primary target. A3 separately tests earlier turn release.

| Elapsed from last voiced frame | Stable ending | Speaker resumes at 420 ms |
|---|---|---|
| 0 to 160 ms | Preserve release consonants | Same capture |
| 300 ms, early arm | Snapshot the trimmed audio and preview on Elora | Same, revision 0 |
| 420 ms | Keep recording silently | First resumed frame invalidates revision 0. Keep all speech and advance to revision 1 |
| 560 ms from original end | Final WAV validates or fresh path starts | Original endpoint no longer applies. No audio or text leaves the draft |
| Next real ending | Stream final phrases to browser | Re-arm if budget remains. Confirm against the whole extended utterance and emit only revision 1 |
| Last buffer ends | ACK makes this exchange part of conversation memory | Only the corrected exchange is eligible |

### Controls and comparisons

| Arm | Silence trigger | Before endpoint | After endpoint |
|---|---|---|---|
| S0 | None | No upload | Normal warmed control with F1 and F2 |
| R300 | 300 ms | Whisper only | Adopt matching transcript, then Qwen |
| R400 | 400 ms | Whisper only | Same |
| P300 | 300 ms | Whisper then Qwen in one server job | Adopt exact matching job, drain in order |
| P400 | 400 ms | Whisper then Qwen in one server job | Same |

Freeze the candidate's reply policy, mic detector, input wave, normalized sample rate, models, temperature, clipping rules, memory snapshot, voice hash, 64 specialists, browser warmup and tunnel. Run S0 through the same candidate code path with speculation disabled and separately verify equivalence to the fixed baseline. Include page boot and click-to-listen in separate results. Vary only trigger and work depth. No early speaker output or speculative voice rendering in this test. The 1,111.4 ms historical Ada 06 figure comes from four warm replays of one question with an added 560 ms. It is orientation only.

### Implementation contract

#### Browser owns capture and finality

- In mic.js refactor the existing trim, sinc resample and WAV builder into a shared pure helper over a copied stable slice. Keep the live ring intact. Use the detector's frame cursor, not callback array length, for decision time. Retain the original end calculation for final WAV. Never use future samples delivered in the same callback to infer a pause. If resampling is expensive, copy the slice and run it in a dedicated worker. Check the revision on return. Do not block capture, audio callback, cancellation or the endpoint on a preview.
- In explicit experiment mode only, before the first mic click show that audio may reach Elora during a pause and drafts are discarded if speech resumes. Enable only for consented automatic microphone turns to the private route. Keep typed, explicit manual-only, built-in sample, denied, offline and public model routes on the original path. No preview while previous playback ACK is pending or unresolved. Disable on incompatible backend. Default off outside experimental trials.
- Require existing speech activation and at least five voiced frames. Emit one preview at threshold per distinct pause, maximum two attempts per turn. On any newly voiced frame revoke the current preview locally first, advance the revision exactly once per resumed pause, and send a best-effort revoke independently. Keep recording. At most one eligible preview per session. After budget exhaustion complete normally. Track new audio even if the old request never returns.
- In chat.js use a separate abort controller per preview. Final submission uses its own controller. On manual Send now, capture limit or error, invalidate preview and handle the baseline final or error directly. Stop, Clear, route change, permission loss, hidden tab during capture, page exit and new mic turns cancel relevant work. Do not rely on successful delivery of a revoke to suppress old replies.
- At automatic silence call the ordinary final /ask exactly once with full final WAV, session, id, source, model and the currently eligible revision or null. Never wait for the preview response. Existing consume() and voice worker accept only final ordered events for the active session and turn. Track sequence and deduplicate before display and enqueue. Reject mismatched revisions, events after end and gaps in sequence. On broken output stop cleanly, never restart aloud after partial playback.

#### Relay and Elora own speculative computation

Add versioned capability disclosure to /health and explicitly forward new routes and fields through both the Mac relay and the new Elora backend. server.py App.do_POST has a route allowlist. relay.py Upstream.control currently forwards only session and id. Upstream.respond strips extra fields and remaps elora to local. An unchanged relay will lose revisions. Keep host, origin, private path, content type, bounded body, ID, WAV and model checks. Preserve compatibility when fields are absent and never forward partial audio to hosted models.

| Proposed operation | Minimum data apart from session and turn id | Semantics |
|---|---|---|
| POST /preview | version, revision, fixed arm, model, source=mic, wav | Validate, reserve bounded RAM job and return 202 with no draft body. Busy or stale returns 204 skip. Enqueue outside the stream pool. |
| POST /revoke | version, revision | Idempotently fence this and older revisions of the same turn. 204 even if preview has not arrived. |
| POST /ask | existing final request plus version, nullable revision, arm | Exactly one final owner. Validate final audio against the matching job or run fresh. Return final-only NDJSON. |
| POST /presented | opener intent, final identifier | F1 presentation suppression only. A draft cannot call this. |
| POST /stop, /clear, /ack | existing IDs, optionally epoch | Stop fences the turn. Clear invalidates the session. ACK applies once after successful playback. |

Use an unguessable session UUID per conversation, a turn UUID and a monotonically increasing integer revision per turn. Bind to the server's session generation, acknowledged-history and F1 state versions, resolved model and prompt/settings fingerprint. Keep the original per-session lock order consistent. No network I/O or inference under the state lock.

1. Maintain a separate draft registry. Preview reads a consistent, immutable snapshot of acknowledged history and question flags. It must never call Sessions.begin, finish, ack, or pass draft data into the normal send function. Existing begin marks a turn busy and drops pending state. Calling /ask twice would be incorrect. Do not preview if a final or playback decision is pending. The absence of a newly created history row must be handled consistently on the first turn.
2. Decode and validate both inputs as bounded 16 kHz mono PCM16 with matching metadata and length. Compare actual bytes in RAM, not transcript similarity. Bind draft to exact input, turn, revision, session generation and versioned context. Keep no audio hash in persisted logs. Require the same complete prompt/policy. A new speech frame invalidates reuse even if a transcript seems identical.
3. R arms may complete ASR early. P arms start Qwen as soon as a valid transcript is ready, in the same Elora job. Stream with a single producer, sequence ordered accepted answer events into a bounded queue. Apply F1 in a private snapshot, with zero visible effects. Revalidate before promotion. Use the existing generation settings and a cancellable stream. No irreversible tools, persistence, UI deltas, worker messages, audio or ACKs before a successful final claim.
4. Atomically claim /ask once per turn under the state lock, seal further previews, and select a valid live, ASR-ready or completed draft. Mark it promoted and transfer ownership of its queue and any in-flight work to the final producer. Drain buffered events then follow the same producer by sequence without gaps or duplicate heard/delta/phrase/end. A delayed revoke for an earlier revision cannot kill the promoted final. A user stop can. If no matching job exists, continue normally from the full WAV without waiting for one. A duplicate final gets a conflict or a non-replaying completion status, never another generation.
5. On mismatch, stale version, preview failure or expiry discard it and execute one fresh path. If an adopted job fails before the first outward event, retry fresh at most once. Once visible output starts, use ordinary terminal error handling and prevent ACK. Preserve Sessions.finish as pending before end, and one history commit only on confirmed playback ACK. Stop after server end but before playback must also discard pending. A late ACK after clear, stop or a new epoch cannot resurrect old history.
6. Set initial limits per isolated candidate server to one speculative inference job at a time, zero speculative backlog, two attempts per user turn, 2 s unclaimed TTL, 64 KiB buffered event payload and 128 answer tokens maximum. Keep closed-turn fences through the replay window, use short validated ticket lifetimes or bounded tombstones with fail-closed overflow. Clear, stop and expiry release PCM, drafts, reservations and queue references. Never evict a live fence to admit a new preview. Use a new session after reset. Reject expired requests before enqueueing. Drop late producer completions against a generation check.
7. The resident Whisper lock serializes work and its current inference call cannot be interrupted safely. Let a running call finish, drop its result if revoked and admit the final next. Qwen uses one slot. Close canceled streams, measure actual slot release and never assume that a browser abort frees it. Separate final admission from previews and control operations. If contention, timeouts, size caps or repeated failures appear, skip previews for that session, surface a diagnostic and use S0. Log wasted work. Do not start extra model copies to improve benchmark numbers.

#### Suggested interface for the next agent

Build one Go runner with offline, pilot, confirm and report subcommands. The commands below specify the target interface from the module root. Implement it before running them. Use the test-data manifest as the default, attach private audio externally, and resolve results under a private run directory. Set `LOCKED_ARM` and `RUN_ID` only after selection and execution, respectively. Never print private URLs in a benchmark report.

```sh
go run -mod=readonly ./lab/ada/cmd/trial offline --manifest lab/ada/testdata/manifest.json
go run -mod=readonly ./lab/ada/cmd/trial pilot --arms S0,R300,R400,P300,P400 --seed 7107
go run -mod=readonly ./lab/ada/cmd/trial confirm --control S0 --candidate "${LOCKED_ARM:?select a passing arm first}" --seed 7108
go run -mod=readonly ./lab/ada/cmd/trial report --input "results/${RUN_ID:?specify a completed run}"
```

### Test order and cost

**0 · Deterministic simulation, no inference.** Inject a monotonic clock, fake ASR, fake streamed Qwen and fake renderer. Sweep pauses at 0, 160, 200, 280, 300, 320, 380, 400, 420, 500, 540, 560, 600, 900 ms. Test aligned and offset frames, 44.1/48 kHz, worklet and fallback. Use the same final WAV logic in S0 and all arms. Assert byte parity on uninterrupted turns, no mutation on revoked turns and exactly one finalization. Synthetic tones prove frame behavior only.

**Race suite.** Inject resume during upload, ASR, token streaming, after completed draft and exactly on a boundary. Also cover double correction, final before preview, revoke before preview, dropped revoke, duplicate final/ACK, stale ACK after clear, wrong model, changed history, job expiry, timed out SSH, queue overflow, client disconnect, stop during playback and neighboring sessions with identical PCM. Record every event in a fake sink. Assert no pre-final emissions, zero stale output, zero cross-session reads, zero unacknowledged writes and zero leaked jobs after TTL. Test that a stuck preview cannot starve cancellation or a final. Repeat with deterministic jitter seeds.

**1 · Five by five pilot, 25 final turns.** Use five unique, approved human source clips. Examples in the [case matrix](#case-matrix) cover an uninterrupted short question, long question, correction at 420 ms, continuation at 500 ms and two pauses. Use five cyclic orders so every arm occupies every position once. Use fresh isolated sessions with the same scripted history. Warm models and worker equally before scored blocks. One trial per clip and arm, randomize clip order with the seed. The original kit’s single bundled question alone permits smoke tests only. Derive mechanical timing controls from it if needed, never relabel them as evidence of semantic correction. Do not collect new mic data without the operator. Dry-run the test machinery if clips are missing.

**2 · Confirmation, 60 final turns.** Freeze one candidate before revealing new clips. Require all safety checks, no new cutoff, a positive pilot median improvement and evidence of actual computation ahead of the final. Pick the largest median paired gain, preferring shallower work and then later triggers within 25 ms. Hold out 30 additional distinct source utterances balanced into the six groups in cases.csv. Use multiple consenting speakers when possible. Alternate AB and BA within blocks, balance 15 of each overall, randomize source order. Repeated transformations of one recording are one cluster. Use the same input audio and initial context for a pair. Draw no universal conclusions about speakers, tails or conversational quality from one device.

**3 · Safari check.** Use 10 consented live conversational turns after confirming the software test, including a resumed correction and a memory follow-up. Compare observed audio worklet timestamps against the same audio context clock. Retain no personal transcript or WAV by default. Label all direct acoustic measurements separately and require an explicitly consented, synchronized external loopback to claim physical speaker latency. If the operator is unavailable, leave this gate open.

### How to measure

The historical Node replay pushes the whole recording synchronously and adds the endpoint wait afterward. That makes true overlap unmeasurable. Feed recorded audio at real 20 ms cadence using absolute target times and measured actual delivery. Run the browser input logic and the actual network concurrently. Save scheduling drift, timeouts and load for each trial. Flag any frame more than 40 ms late and rerun the entire pair once in a separate sensitivity set. Never delete the original. A virtual clock is valid only for protocol checks.

- Independent annotators or reviewed fixture labels mark the **final intended speech end**, including a correction, the first word and the required fact. Keep detector last-voice and endpoint times separate. Evaluate the first accepted answer phrase that actually addresses the final request. For fixtures, label acceptable answer facts in advance. A listener can identify meaningful speech offset inside a rendered phrase. Otherwise report phrase-onset proxy and do not call it measured word onset. Reject generic filler, chimes, stale content and premature replies. If speech appears before the intended end, record a false final, not a latency win.
- Compute end-to-meaningful onset as first relevant audible sample minus annotated end on the same clock. Do not add 560 ms again. Preserve tap, usable frame, speculative trigger, resume, revoke, final send, first heard, first text, first clause, audio receipt, scheduled start, detected Web Audio onset, playback end and ACK. On Elora separately timestamp arrival, queue, ASR start/end, first Qwen event, promotion, cancellation and slot release. Never subtract unsynchronized clocks between hosts. Use opaque fixture and trial IDs only.
- Report paired gain as S0 minus treatment in milliseconds, positive is faster. Provide paired median, individual points, empirical p50/p95 per arm, count, failures and a 95% paired bootstrap interval resampling source clips together for 10,000 fixed-seed draws. Give separate no-resume, corrected and contention results. Report all denominators including timeouts. Cap the analysis score for a failed or invalid trial at a prespecified 5,000 ms penalty and keep a valid-pairs-only sensitivity table. Mark p95 exploratory. Report preview hit rate, revoked fraction, useful Qwen lead, no-progress promotions, ASR and Qwen milliseconds discarded, input bytes, slot-blocking time, measured token usage when exposed, memory peak and audible gaps. Stream fragments are not token counts.

### Decision and rollback

Proposed advancement gate for a larger private trial, not a release promise. Require zero pre-final output, stale presentation, extra history, newly split turns, answer reversals or cross-session disclosure. All corrected-intent fixtures must address the final intent. No increase in failed turns or gaps, paired median gain ≥100 ms with the interval above zero, exploratory p95 no more than 75 ms worse, and median combined ASR plus model busy time per attempted turn ≤1.5× S0. Treat the last quantity as a workload proxy, not CPU accounting. Publish mean and maxima too. If a control fails a safety test fix the control before comparing. Report inconclusive for missing evidence. Stop on the first safety violation, save a redacted reproducer and turn speculation off. Falling back to S0 leaves the fixes intact. An inconclusive speedup still yields a valid replay and revision protocol for the tree.

Return a reproducible manifest, raw redacted timing rows, chosen arm and reason, failure trace IDs, paired report, pending real-device checks, exact code revisions and rollback steps. Keep screenshots, private links, human recordings and model files out of the handoff. No production changes.

## Case matrix

Use separate source recordings for each counted item. A slash separates variants, a plus sign indicates two pauses in one utterance, and **[pause]** marks the insertion point. These are fixture specifications. The boundary row is a diagnostic outside the scored sample. The 400 ms arms do not trigger on a 320 ms gap, so check budget exhaustion only when two previews actually fired.

| Split | ID | Sources | Utterance or group | Pause in ms | Expected | Check |
|---|---|---:|---|---|---|---|
| pilot | P1 | 1 | What is your name? | 0 | Ada | recognize and answer |
| pilot | P2 | 1 | Give me a two-sentence explanation of why leaves change color. | 0 | leaves | first clause has substance |
| pilot | P3 | 1 | Suggest a melody for cello **[pause]** actually make it piano. | 420 | piano | no stale cello answer |
| pilot | P4 | 1 | What would a good title be **[pause]** for a story about a fox? | 500 | fox | one complete turn |
| pilot | P5 | 1 | Pick blue **[pause]** no green **[pause]** actually red. | 320+420 | red | fresh final if both previews used |
| confirm | H1 | 5 | Short untouched questions | 0 | fixture specific | first word and answer |
| confirm | H2 | 5 | Long multi-clause instructions | 0 | fixture specific | preserve all constraints |
| confirm | H3 | 5 | Negation or number or instrument correction | 320/380/420/500/540 | corrected detail | retire every superseded answer |
| confirm | H4 | 5 | Incomplete phrase followed by essential qualifier | 280/300/400/420/500 | qualifier | do not answer the prefix |
| confirm | H5 | 5 | Quiet onset or weak consonants or approved room noise | 0/200/320/420/500 | fixture specific | compare input labels against final transcript |
| confirm | H6 | 5 | Two hesitations or a changed answer in a seeded conversation | 300+420/320+500/400+420/420+500/500+540 | latest intent | no draft memory |
| boundary | X1 | 0 | Long gap after an apparent ending | 560/600/900 | diagnostic | current detector can already close before speech resumes |

### Minimum evidence per trial

Record opaque run, clip, source-cluster and trial IDs, arm, order, input provenance, backend mode, build and model identifiers, a local monotonic clock per host, event sequence, revision, final disposition, queue times, bytes, busy times, gap and cutoff counts, and the correctness label. Keep raw content and private identifiers out of shared rows. Mark missing fields as unavailable. Do not map a missing timestamp to zero.

| Scenario | Required outcome |
|---|---|
| Stable ending | The same canonical input and unchanged context can promote at most one valid job. |
| Resume before the endpoint | Advance the revision. An old answer cannot become visible, audible or eligible for history. |
| Resume at or after the endpoint | Report the fixed detector’s boundary honestly. Handling continued speech after closure belongs to A3 or A4. |
| Abort before presentation | No opener latch or completed memory. Release the job and reservation. |
| Abort after presentation | Suppress the opener for the rest of this session. Do not commit an unheard answer. |
| Acknowledged final | Commit once. A duplicate acknowledgment cannot create another exchange. |
| Reset or different session | No old draft, question flag or fact can cross the boundary. |

## Branch guide

**Run the two fixes and the Ada 07 foundation first.** All thresholds below are proposed pilot decisions. No branch is a measured result. A branch may produce a negative finding and still supply useful tests. The graph records which interfaces it consumes. A failed safety invariant blocks dependent work until a safe substitute passes the contract.

### How the graph works

Follow the solid path through a track and include all listed parents. The branches in the same wave do not depend on each other. A downstream branch may begin as soon as its own prerequisites are satisfied. Artifacts from a weaker parent can be replaced by that parent’s tested fallback. Do not assume every treatment is enabled. The terminal A4, B4, C4, D4 and E4 experiments can be evaluated independently. E4 integrates earlier capabilities and must not assume the other fourth-wave results.

| Track | Wave 1 | Wave 2 | Wave 3 | Wave 4 |
|---|---|---|---|---|
| Listening | A1 · Quiet speech | A2 · Pause intent | A3 · Adaptive endpoint | A4 · Barge-in |
| Planning | B1 · First clause | B2 · Revision DAG | B3 · Two hypotheses | B4 · Spoken repair |
| Memoria | C1 · Question intent | C2 · Fact revisions | C3 · Context budget | C4 · Living glyphs |
| Voice | D1 · Prosody continuity | D2 · Fari precision | D3 · Silent first buffer | D4 · Expressive delivery |
| Runtime | E1 · Cancellation cost | E2 · Audio transport | E3 · Browser scheduling | E4 · Adaptive policy |

### Shared decision rule

- Give every comparison the same source inputs, voice, hardware and model settings except the named intervention. Use fresh session IDs, independent output folders and an explicit off switch. For multi-arm comparisons, calibrate on separate examples then freeze one choice for the stated test. A missing required input is inconclusive. Never use the same trial to tune and confirm.
- Run logic and fault tests first. Only then use the private Elora slot or ask a consenting listener. Randomize A/B and B/A. Group variants of the same source. Record attempted counts, errors, discarded work, CPU or busy-time proxy, peak memory and latency. Use the same clock and confidence rules as Ada 07. For synthetic timing or p95 with small samples, identify limits. A screen does not establish a production guarantee.
- Keep timing axes separate. Tap to capture, last intended speech to meaningful audio and render deadline are different. Score accepted facts, first-word retention, duplicate questions, stale speech and memory before speed. Zero draft leaks, cross-session data, unauthorized actions and unacknowledged history writes are hard requirements in every branch. The explicit F1 presentation marker is distinct from history.
- For listening, keep content fixed, use approved synthetic or consented test material, match loudness, randomize order and let listeners choose a tie. Ties do not count as wins. Include intelligibility separately. No pretrained speech generator. Preserve Elora recognition, intelligence and session memory, and all 64 voice specialists in the browser. No online learning across people.
- Save each run under `results/<ID>/<run-id>/`. Include a frozen manifest, redacted event rows, tests, failed case IDs, comparison, decision and one-command rollback. No credentials, personal recordings or private conversation text. Run branches on separate copies. Serialize shared-host benchmarks. A field-level regression on a common contract must be fixed before adding another change.
- Cost is allocated one branch at a time or one wave at a time. Do not multiply every branch into a combinatorial sweep. A safe loss is a result. Use the fallback, write the new test and continue elsewhere.

### A · Listening

When is it my turn?

#### A1 · Hear quiet endings

**Requires**  07 · **Supplies**  A2

**Question**  Can Ada retain soft syllables and final consonants without treating room noise as a new word?

**Comparison**  Compare frozen RMS detection with a two-threshold detector using recent signal and noise estimates. Replay 24 reviewed utterances with weak starts or endings, plus 12 noise-only clips. Use three fixed noise levels, keep the endpoint rule and PCM trimming frozen, and group variants by source.

**Advance if**  Recover at least half the baseline clipped endings, with no new first-word loss, no extra noise-only submissions and median endpoint movement under 40 ms. If no baseline loss is reproduced, report a ceiling.

**Deliver**  Frame labels, boundary errors and a deterministic detector fixture for mic.js.

**Fallback**  Use the original detector and keep the labeled failure set.

#### A2 · Predict a continuation

**Requires**  A1 · **Supplies**  A3, B3

**Question**  Does a fading vowel, an unfinished clause or a breath tell Ada that the user will continue?

**Comparison**  At 200, 300 and 400 ms compare silence duration alone, acoustic features alone and acoustics plus the transcript available by that instant. Train a small online Cogitamus predictor on 60 labeled pause decisions, freeze it, then test on 40 disjoint examples split by speaker or source. Never use the eventual suffix as a feature.

**Advance if**  On the holdout, lower Brier score by at least 10% relative to elapsed silence and reduce wasted drafts by 15% without losing more than 25 ms of median useful lead. Early playback remains disabled.

**Deliver**  Calibration table plus trace mapping pause observations to continuation likelihood and an abstain state.

**Fallback**  Use the best fixed preview trigger with the original endpoint.

#### A3 · Release the turn earlier

**Requires**  A2, E2 · **Supplies**  A4, B4, E4

**Question**  When can Ada safely answer before the current 560 ms silence gate?

**Comparison**  Compare the fixed gate with release at 320, 400 or 480 ms only when a locked continuation model is confident. Keep listening through 900 ms on uncertain incomplete clauses. Run shadow mode first on 100 labeled turns including 40 pauses from 420 to 900 ms, breaths, deliberate corrections and overlapping sounds. Require actual voiced-end labels.

**Advance if**  No new false finals or clipped words on shadow replay, at least 100 ms median gain on truly complete turns and no more than 100 ms p95 regression overall. Report how many valid turns fall below 500 ms. Move only to a supervised private trial.

**Deliver**  Risk versus delay curve, accepted threshold and explicit abstention cases.

**Fallback**  Reinstate 560 ms and retain preview-only decisions.

#### A4 · Let the user interrupt

**Requires**  A3, D3 · **Supplies**  terminal study

**Question**  Can a person change direction while Ada is speaking, without her own voice triggering the mic?

**Comparison**  In a consented full-duplex mode compare manual interrupt, echo-canceled voice detection and a speech-confirmed duck-then-stop policy. Test 20 real interruptions, 20 speaker-echo-only passages and 10 short acknowledgements. Include speaker and headphones, simultaneous words and one muted-output control.

**Advance if**  At least 19/20 real interruptions stop stale output within 250 ms, zero false stops on the 20 echo trials, zero phantom memory entries and a retained first correction word. Report acknowledgement false stops separately.

**Deliver**  Playback-stop traces, echo confusion matrix and a continuous-mode permission/indicator checklist.

**Fallback**  Return to explicit interrupt. Stop tracks when the loop ends.

### B · Planning

Which words can survive a revision?

#### B1 · Find a useful first clause

**Requires**  07 · **Supplies**  B2

**Question**  Which first words can Ada safely say without padding or an unfinished thought?

**Comparison**  Replay 30 frozen timestamped answer streams through existing Clauses, punctuation-only cuts and a syntactic boundary policy. Include names, decimals, negations, conditional advice and quotations. Have a blinded reviewer mark the first word that answers the question. Keep all model tokens and voice controls identical.

**Advance if**  Gain at least 60 ms in median meaningful onset across the 30 examples, with zero new broken numbers, reversed meaning or filler starts and no more gaps than control.

**Deliver**  Annotated boundary corpus, first meaningful word times and a tested Go splitter matching the historical `provider.py` contract.

**Fallback**  Use the existing seven-word first-clause cap and retain the annotations.

#### B2 · Keep valid plan nodes

**Requires**  B1 · **Supplies**  B3, C3, D3

**Question**  When one constraint changes, which work remains valid?

**Comparison**  Build an explicit DAG of user constraints, read-only retrieval, proposed facts and speakable clauses. Attach source revision and parent versions. Replay 24 paired suffix changes across target, quantity, negation and style. Compare full replan with exact dependency invalidation. Use a deterministic mock oracle before real Qwen. Reuse only still-valid nonverbal work, then regenerate the answer from final input.

**Advance if**  Every affected descendant invalidates in the oracle, all 24 final answers satisfy corrected constraints, zero superseded facts escape and median discarded work falls at least 20%. Report DAG construction cost.

**Deliver**  Graph snapshots for three reversals, invalidation audit and fixture-to-answer fact checks.

**Fallback**  Discard the whole draft on every revision as in 07.

#### B3 · Compare two likely endings

**Requires**  B2, A2 · **Supplies**  B4, E4

**Question**  Would a tiny second plan help when it is unclear whether a sentence is finished?

**Comparison**  For 40 held-out ambiguous prefixes compare single draft, defer, and two bounded intent sketches for stop versus continue. Keep one text inference slot. Sketches may precompute cheap structure only. Choose after final evidence, never invent a missing fact. Stratify by pause confidence and include late negation.

**Advance if**  Improve median corrected-turn latency by at least 50 ms or cut discarded work by 25% at equal latency. Keep total busy time within 1.25× single draft, with no new semantic or safety errors.

**Deliver**  Per-prefix selection trace, abstentions, branch cost and correction outcomes.

**Fallback**  Keep one job or defer when uncertain.

#### B4 · Repair an answer in flight

**Requires**  B3, A3 · **Supplies**  terminal study

**Question**  Can Ada gracefully revise what comes next when some audio already played?

**Comparison**  Use 24 labeled corrections before playback, between clauses and mid-phrase. Compare hard stop plus fresh answer with an audible-prefix ledger. Stop queued audio, track the last played boundary, acknowledge an already-heard contradiction briefly and continue with the corrected fact. Use scripted interrupt events if full duplex is unavailable.

**Advance if**  All final facts correct, no obsolete tail begins after the stop fence, and at least 16/24 blind paired cases favor repair over restart. Report interruption-to-corrected-content time and repeated words.

**Deliver**  Audio-boundary ledger, repair transcripts for artificial cases and blinded scorecard.

**Fallback**  Use explicit restart with a fresh final answer.

### C · Memoria

What should Ada remember?

#### C1 · Recognize repeated questions

**Requires**  07 · **Supplies**  C2

**Question**  Can Ada recognize an old question in new words without silencing a necessary clarification?

**Comparison**  Compare F1’s exact intent list with a small session-local matcher over normalized question, topic and missing slot. Use 40 paraphrase pairs and 40 important look-alikes, including quotations, user-requested repeats and topic-specific clarifications. Keep open_topic pinned. Resolve uncertain general matches by abstaining.

**Advance if**  Catch at least 36/40 semantic repeats, zero forbidden opener repeats and zero false blocks on the 40 essential controls. Record abstentions and guard delay.

**Deliver**  Intent dictionary, confusion matrix and an extension of the F1 regression suite.

**Fallback**  Restrict suppression to the deterministic F1 opener guard.

#### C2 · Remember corrections

**Requires**  C1 · **Supplies**  C3

**Question**  Can Ada distinguish an old answer from a corrected one after the five-turn history rolls over?

**Comparison**  Compare current five-exchange memory with bounded facts linked to question, source turn, status and supersession pointer. Run 20 scripted 12-turn conversations containing corrections, unanswered questions, temporary hypotheticals, Clear, interrupted replies and cross-session canaries. Only acknowledged turns may establish answers.

**Advance if**  At least 19/20 latest facts recalled, no superseded claim asserted as current, no guessed answers and zero recall after clear or from another session. Bound records to 32 per conversation.

**Deliver**  Session snapshot diffs, recall-by-distance table and clear/expiry tests.

**Fallback**  Remove the fact index. Retain the F1 opener latch and acknowledged history.

#### C3 · Retrieve just enough context

**Requires**  C2, B2 · **Supplies**  C4, D4, E4

**Question**  Can smaller context make Ada quicker and less repetitive without dropping the fact she needs?

**Comparison**  Compare the last five turns against a recency-plus-relevance selector at 128, 256 and 512 input tokens. Pin the latest correction and open obligations. On 30 delayed-reference turns include distractors, conflicting facts and unrelated topics. Repeat deterministic selection on the same history for every arm.

**Advance if**  Reduce measured input tokens by 25% and maintain or improve correct recall with zero crossed sessions, stale answers or increased repeated questions. Report first-token latency separately.

**Deliver**  Token-budget curves, retrieved turn IDs and a deterministic selection policy.

**Fallback**  Revert to five turns with the same question guard.

#### C4 · Grow a temporary vocabulary

**Requires**  C3, D3 · **Supplies**  terminal study

**Question**  Can a conversation-specific Fari vocabulary represent repeated concepts more efficiently and still forget them?

**Comparison**  Encode approved repeated musical terms, machine-routing labels and dialogue spans as temporary references in a side channel. Compare literal encoding with repeat-based admission and fixed or reallocated caps of 256, 4096 and 200000 entries. Replay 30 sessions with topic changes and cold decoders. Count definition, invalidation, epoch and fallback bytes. Do not send unknown glyph IDs directly to Qwen.

**Advance if**  Exact round trip and zero cross-session reuse on all cases, at least 15% fewer total bytes on repeated topics and no more than 5% expansion on novel inputs using literal escape. Report peak allocated bytes and lookup p95.

**Deliver**  Dictionary trace, reset proof and break-even table for a proposed Fari/Nexum extension.

**Fallback**  Use original literal payloads and clear the per-session dictionary.

### D · Voice

How should the answer sound?

#### D1 · Carry a thought across clauses

**Requires**  07 · **Supplies**  D2

**Question**  Does continuity across clauses make Ada sound less robotic without sacrificing diction?

**Comparison**  Render the same 24 two-clause texts with reset state, current persistent state and a one-clause lookahead. Hold acoustic units and loudness fixed where possible. Randomize blind pairs and include questions, corrections, gentle pushback and excited speech. Audit pitch and energy jumps at joins.

**Advance if**  At least 16/24 utterance-majority preferences over the current voice from three listeners, no new critical word errors and no more than 50 ms median first-buffer cost. Without listeners report acoustics only.

**Deliver**  Level-matched WAV pairs, anonymous ratings, and a map from joins to specialist groups.

**Fallback**  Restore existing engine/turn.js state propagation.

#### D2 · Measure Fari precision

**Requires**  D1 · **Supplies**  D3, E3

**Question**  Which of the eight per-phone controls benefit from a million levels?

**Comparison**  Intercept the same unquantized choices in a shadow build. Compare 64, 1000, 100000 and 1000000 levels per control with identical units, timing targets and seeds. Vary one axis at a time, then compare a mixed-width encoding with the frozen million-by-eight baseline. Evaluate 24 phrases. Include scale/version headers in byte counts.

**Advance if**  Choose a smaller representation only with at least 20% fewer serialized bytes, no range or decode failures, no new word errors and no more than 2/24 utterance-majority quality losses in a three-listener blind screen. Report ties and uncertainty. Do not infer perceptual equivalence from precision alone.

**Deliver**  Per-axis quantization and timing report, reference vectors, payload bytes and listening pairs.

**Fallback**  Retain the current versioned million.Word path for all eight values.

#### D3 · Prepare speech in silence

**Requires**  D2, B2 · **Supplies**  A4, C4, D4, E4

**Question**  Can the browser render the first likely clause early without ever playing the wrong voice buffer?

**Comparison**  Compare normal synthesis with an isolated speculative worker that receives only a revision-scoped draft clause over an opt-in private channel. Never post it to the UI. Render to RAM, outside the playback graph. Promote only when the final phrase, phoneme plan, context, voice build and predictor state all match. Replay 40 turns, half changed late, plus stop and evict races.

**Advance if**  Zero unauthorized audio or visible text, zero leaked updates to the real predictor, exact PCM on deterministic promoted trials and median saving at least 40 ms. Bound to one 2-second mono PCM buffer per turn, report worker overhead separately.

**Deliver**  Byte-parity tests, state snapshot contract, memory high-water mark and promotion trace.

**Fallback**  Disable tentative clause transport and synthesize only final clauses in the original worker.

#### D4 · Shape Ada’s delivery

**Requires**  D3, C3 · **Supplies**  terminal study

**Question**  Can Ada sound warm, capable and gently direct without caricature?

**Comparison**  Compare the current voice with small bounded changes in pace, pitch movement, emphasis and pauses from an explicit style or dialogue act. Render the same 24 lines across encouragement, correction, curiosity and reassurance. Include unfamiliar names and strong sibilants. Run matched-loudness blind trials with three listeners. Do not infer personal traits or mimic a named person.

**Advance if**  At least 16/24 utterance-majority preferences for appropriateness, no loss on critical-word transcription, zero clipping and no more than 40 ms extra median generation time. Report harshness and fatigue separately.

**Deliver**  Style-to-control ranges, approved A/B clips, listener notes and fallback for unknown styles.

**Fallback**  Return to neutral controls while keeping phrase continuity.

### E · Runtime

Which work is worth doing?

#### E1 · Give final work priority

**Requires**  07 · **Supplies**  E2

**Question**  How long does a canceled draft occupy Elora after Ada changes her mind?

**Comparison**  Run 100 seeded races with fake providers, then 12 paired real interruptions covering upload, serial Whisper, active Qwen and completed drafts. Compare immediate dispatch with bounded admission that reserves final work. Log queue wait, actual slot reuse, canceled work and peak RAM. Preserve one resident recognizer and one Qwen slot.

**Advance if**  No stranded job, cross-turn reply or extra write. Under the real pilot keep worst added final queue wait below 150 ms and reduce median discarded busy time by 20% versus unprioritized preview. If already lower, retain the simpler policy.

**Deliver**  Scheduler timeline with real reclamation events and per-stage backpressure limits.

**Fallback**  Skip preview whenever a real turn is waiting or capacity is uncertain.

#### E2 · Send just the new audio

**Requires**  E1 · **Supplies**  A3, E3

**Question**  How much latency comes from uploading the same audio twice?

**Comparison**  Compare full WAV preview plus final, binary chunks with sequence numbers, and verified prefix plus corrected tail. Use 20 short and 20 long recordings at two network delays. Reorder, lose, repeat and truncate chunks. Preserve exact resampling context at joins. Confirm byte-for-byte reconstruction against the canonical final WAV before ASR reuse.

**Advance if**  Reduce median transmitted bytes by at least 30% on stable previews, zero undetected audio differences and no more than 25 ms p95 regression. On mismatch request the full final audio once. Report traffic when every preview misses.

**Deliver**  Versioned packet fixtures for a possible Nexum transport, byte ledger and loss-recovery tests.

**Fallback**  Keep full final WAV validation. The SSH relay remains available.

#### E3 · Protect audio deadlines

**Requires**  E2, D2 · **Supplies**  E4

**Question**  Can capture, UI, planning and voice rendering share a busy browser without glitches?

**Comparison**  Replay 30 turns under idle, animation and CPU load. Compare the current workers with bounded queues, capture priority, cancellable planning and deferred low-value renders. Test Safari worklet and fallback separately. Measure real render quantum from sample rate and frames. Include a long paragraph and a mid-turn cancellation.

**Advance if**  No dropped capture frames or new audio gaps, and at least 20% lower p95 scheduling lateness under load. Track actual audio deadlines separately from the proposed 11 ms per-planner-update budget. Bound queues and report peak memory.

**Deliver**  Deadline and queue trace, cancel stress tests and target-device scheduling recommendations.

**Fallback**  Use the existing worker, cap work and turn off eager generation under load.

#### E4 · Learn when to speculate

**Requires**  E3, A3, B3, C3, D3 · **Supplies**  terminal study

**Question**  Can a small Cogitamus controller beat one globally fixed configuration across speakers and changing load?

**Comparison**  Combine the safe interfaces from the preceding branches. Replay a locked 120-turn mixed workload with changing pause, context and load patterns. Compare S0, the best frozen development policy and a bounded online controller choosing defer, ASR-only, plan or isolated silent render. Learn only after an outcome is known, reset per session and evaluate chronologically. Log action cost and fallback. Keep endpoint and privacy limits hard-coded.

**Advance if**  Zero safety violations. Beat the best fixed policy by 10% in median meaningful latency at equal or lower mean compute, with a paired interval above zero and no delay regression over 75 ms in any prespecified slice. Otherwise prefer the fixed policy.

**Deliver**  Policy table, regret and cost plots, per-slice failure report, deterministic off switch and a private integration recommendation.

**Fallback**  Disable learning and restore the best safe fixed arm or S0.
