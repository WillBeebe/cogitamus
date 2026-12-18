# Two physical minds

[Listen to the two-device conversation](device-evidence/synthetic/conversation.wav) · [Listen to Elora's answer to a human recording](device-evidence/human/receiver-reply.wav)

The collective experiment now runs across an Apple silicon Mac and Elora, an x86-64 Linux machine. Each runs the same frozen memory reader, a private Go mind and its own local Sherpa-ONNX recognizer and Kokoro synthesizer. Each mind generates its own signing key and stores its own observations. A private SSH channel over the existing network carries signed Fari envelopes between the processes. The lab console also carries microphone input and synthesized replies to and from the selected device.

## Reproduced on two devices

| Test | Synthetic voice | Human question |
|---|---|---|
| Elora answers before receiving the missing fact | Unknown | Unknown |
| Elora learns a signed fact from the Mac | Pass | Pass |
| Mac mind stops and Elora answers the identical recording | Keys in the blue bag, in the car | Keys in the blue bag, in the car |
| Elora explains both original sources | Pass | Pass |
| Elora forgets the imported fact | Unknown | Unknown |
| Modified or repeated packets rejected | 3 / 3 | 3 / 3 |

The [synthetic trace](device-evidence/synthetic/trace.json) and [human-question trace](device-evidence/human/trace.json) preserve the public keys, pinned call, independently verified Fari frames, source attribution and audio digests. Each trace contains four signed frames. Both devices reported the same SHA-256 of the frozen reader weights. The recorded human question was recognized on both machines and was supplied without any transcript. The original is [CK's Tatoeba recording](https://tatoeba.org/en/sentences/show/659935), used under its [CC BY-NC-ND 3.0 terms](https://creativecommons.org/licenses/by-nc-nd/3.0/) with [ManyThings attribution](http://www.manythings.org/tatoeba). Its audio is held in memory during the experiment and is excluded from the repository. The two statements and follow-up use synthetic speech.

Elora processed the complete human recording in 74 ms and the local memory query in 0.21 ms, then synthesized the answer in 681 ms for this particular run. These timings are illustrative measurements and exclude SSH transit and the earlier Fari exchange.

## Try the microphone console

Install the same checkout and voice assets on two machines that can connect through an already trusted SSH host key. Set up the pinned speech dependencies and models on both systems with `./lab/talk/run.sh setup`. For the remote device, place the six checked model files in a `models/` directory in the root of its checkout (set `COGITAMUS_VOICE_DIR` to that directory during setup).

On the Mac, run:

```sh
./lab/talk/run.sh device-serve \
  --target user@host \
  --remote-root /absolute/path/to/cogitamus
```

Use `--host-key-alias` when your known SSH key is stored under an alias. Open [the local console](http://127.0.0.1:8175/). Select the Mac or Elora before speaking. Tell each mind a different location fact, then ask either mind a location question with sharing enabled. The queried mind requests its missing edge, verifies the reply, and answers again from its own memory. You can stop either mind, clear only imported facts or restart both with fresh identities.

The browser records your voice on the device where it runs and plays the selected mind's returned speech. On Elora, speech recognition and synthesis happen on Elora itself. The console binds only to the Mac's loopback interface and opens no service port on Elora. The remote commands run as the existing SSH user. No browser microphone permission is needed for the following automated proof:

```sh
./lab/talk/run.sh device-demo \
  --target user@host \
  --remote-root /absolute/path/to/cogitamus \
  --output /absolute/path/to/new-proof-directory
```

Add `--human-question /path/to/question.mp3` to experiment with a recording of a person asking “Where are my keys?” instead of the synthesized question. This mode uses ffmpeg and saves the synthesized reply, the signed trace and digests. The original recording is not included.

Audit the saved Fari envelopes offline, with no speech models or network connection:

```sh
./lab/talk/run.sh collective-audit device-evidence/synthetic/trace.json
./lab/talk/run.sh collective-audit device-evidence/human/trace.json
```

The prior [twenty-world experiment](COLLECTIVE.md) remains a broader synthetic control for the shared-memory behavior. This hardware run exercises the same fixed vocabulary and structured location rules, with a real network hop and local speech processing on different CPU architectures.
