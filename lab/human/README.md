# Cogitamus · Spoken digits

[Listen to the nine-second comparison](demo/exchange.wav) · [Inspect the tokens and the four examples](demo/trace.json) · [Try the conversation lab](../talk/README.md)

**Say “three”, pause, then say “seven”.** The same two recordings produce “Route two”, “Route one” and “Route zero” as you change the four examples available to the [frozen listener](../lessons/README.md). Its 2,459 learned parameters stay fixed. The voice interface adds a separate acoustic reader and a three-phrase speech vocabulary.

## Try it

Install [Go](https://go.dev/dl/) 1.26 or later, [uv](https://docs.astral.sh/uv/getting-started/installation/) and Bash. From the repository root, run the following commands.

```sh
cd lab/human
./run.sh
```

The first run may download Go dependencies, Python 3.12, PyTorch and NumPy. The models, two spoken inputs and three replies are included. Open [the lab](http://127.0.0.1:8173/) in a browser with audio playback. Leave the terminal open until you finish, then press Ctrl+C.

1. Choose **Try a human sample**. You will hear two recorded words followed by the computed answer. Switch to **Lesson B** and **Lesson C**. Check **Acoustic tokens** to see which numbers stay fixed.
2. To use the microphone, choose **Record both**. Say two English digits from 1 through 7 in three seconds. Leave about a third of a second between them. You can also record one digit at a time in 1.6-second windows.
3. If the lab asks for a retry, redo that digit. **Replay input** plays the two retained clips. **Replay answer** plays the human-audible reply. **Fari WAV** downloads the machine-readable route.

The server listens only on loopback. The browser asks for microphone access only on a recording action. The server processes audio in memory and writes no request log or recordings. **Clear recordings** discards the clips in the page. The sample and offline benchmark use public recordings. No microphone is needed for the sample or automated tests.

## What crosses the wire

1. **Ear.** The browser supplies mono 8 kHz PCM16. A single take is split on a pause. Short clips are centered in the same window as microphone input. An energy check rejects near-silence and stationary noise. The frontend measures 24 log-mel bands in 25 ms windows every 8 ms and resamples the complete isolated word to 32 time steps.
2. **Acoustic vocabulary.** Four groups of six bands each choose one of 16 learned prototypes. Packing four 4-bit choices yields a 16-bit token per step, or 64 payload bytes per word. The codebook has 384 floating-point values. The Go [bridge](bridge.go) calls Fari's `score.WriteTokens` and `score.ReadTokens`. Only the recovered token values reach the classifier. The vocabulary is specific to this experiment.
3. **Recognition.** The expanded reader has 28,327 parameters and 35 word categories. It passes a pair of integers to the listener only when both words are digits 1–7 with scores of at least 0.90. Scores can be overconfident. The listener gets the recognized numbers and four examples packed into two more Fari tokens. It gets no transcript, lesson ID or target label.
4. **Reply.** The listener's route crosses the codec as one token, an 8 ms stereo WAV at 32 kHz. Each route selects a fixed sequence of phonemes. Their code points also pass through the codec. By default, the lab plays a matching [pre-rendered reply](voice/). Optional local Kokoro synthesis renders the recovered phonemes into fresh 24 kHz mono speech. The browser displays the route separately.

These are lossless in-memory WAV round trips of unsigned payloads. The original teaching experiment also tested signed frames. This run does not test signing, speaker-to-microphone transmission or the intelligibility of machine tones. The listener solves a structured routing task. The separate [conversation lab](../talk/README.md) explores spoken questions, follow-ups and corrections using signed frames and a different memory reader.

## Results

### Expanded model used by the lab

We compared the original ten-digit reader with an expanded reader on the same 4,890 files from the [Speech Commands v0.02 test archive](https://www.tensorflow.org/datasets/catalog/speech_commands). We restored the spoken labels of the `_unknown_` examples from their filenames. This is a custom task. The original results motivated the second experiment, so these are exploratory comparisons on a reused test panel.

| Metric | [Original](transfer-ear.json) | [Expanded](transfer-expanded.json) |
|---|---:|---:|
| Digits correct before the score cutoff | 164 / 240 | 211 / 240 |
| In-range digits accepted | 71 / 158 | 102 / 158 |
| Correct among accepted in-range digits | 68 / 71 | 102 / 102 |
| Out-of-range digits incorrectly accepted | 1 / 82 | 0 / 82 |
| Other words incorrectly accepted | 717 / 4,242 | 16 / 4,242 |
| Background clips incorrectly accepted | 7 / 408 | 0 / 408 |

The [expanded fit](adaptation.json) uses the official validation archive as auxiliary data. We partitioned by speaker ID before fitting. Training uses 7,844 clips from 200 speakers plus 2,000 Free Spoken Digit Dataset clips from four speakers. Another 2,137 clips from 56 speakers determine the cutoff. The 239 test speaker IDs have no overlap with either Speech Commands group. We omitted the long background file from fitting. The change includes more speakers, more categories and a different cutoff. This comparison cannot isolate their individual effects.

In the [pair test](pairs.json), we paired recordings without replacement within each of two FSDD speakers absent from the expanded fit. We reused each pair in both modes.

| Input | Both digits correct before cutoff | Answered | Both digits correct among answers |
|---|---:|---:|---:|
| Two separate clips | 320 / 350 | 195 / 350 | 195 / 195 |
| Joined with 240–480 ms of silence | 316 / 350 | 193 / 350 | 193 / 193 |

The splitter found two words in 349 of 350 joined recordings. The complete system requested 157 retries, including the failed split. These are spliced words, so the result says little about natural connected speech or live room acoustics. The demo is a selected successful pair. The next useful test is a fresh panel of people speaking both numbers together, with interruptions and unrelated words.

### First experiment

The [six-fold baseline](results.json) rotates four training voices, one calibration voice and one held-out voice through the [Free Spoken Digit Dataset](https://github.com/Jakobovski/free-spoken-digit-dataset). The 16,302-parameter reader recognized 2,546 of 3,000 unique digits. The same weights on unquantized features got 2,562. Shuffling acoustic token order dropped this to 698. Of 1,050 in-range pairs, 452 passed the cutoff and 442 were exactly correct. Both recognition and willingness to answer varied by voice.

With correct numbers the frozen listener matched the rule on all 75,600 decisions across 72 contexts. The same 1,050 queries recur across contexts. Even a wrong pair can produce the right route, so we report exact digit pairs.

The [window test](windows.json) replays those six folds with padding, variable gain and simulated noise. The energy gate cut false accepts on 3,000 white-noise windows from 858 to zero. It left quiet-window recognition at 2,421 / 3,000. These controls do not establish general noise immunity.

## Reproduce

The [Go module](../../go.mod) pins [Fari](https://github.com/WillBeebe/fari/tree/41a3b86ffdc6c23629a3e46f82b2dd47eb3fe3a1/wire). The launcher uses Python 3.12 with [Torch 2.8.0 and NumPy 2.3.5](../requirements.txt). The optional auxiliary fit also uses DuckDB 1.4.3. Once the dependencies are cached, you can set `UV_OFFLINE=1 GOPROXY=off` for an offline run.

The three [checkpoints](listeners/) come from [the lesson training script](../lessons/model.py). Each holds two selectors and one listener. The voice lab uses the listener from seed 109. The benchmark uses the first selector from 263 and the second from 587. The tests verify the [file hashes](listeners/SHA256SUMS) and compare each set of tensor values against the [original training fingerprints](../lessons/train.jsonl). The shipped reader checkpoints are [ear.pt](ear.pt) for the baseline and [expanded.pt](expanded.pt) for the interactive lab.

Run these commands from `lab/human`. The tests leave the recorded results untouched. The demo and research scripts rewrite their corresponding audio or JSON files, so use a scratch copy to preserve the originals.

```sh
./run.sh test
./run.sh demo
./run.sh benchmark "$FSDD"
./run.sh transfer "$TEST"
./run.sh adapt "$FSDD" "$AUX" "$TEST"
```

The first two commands need no training data. The recorded comparison used live phoneme synthesis. The default replay uses the included replies, so the spoken waveform and the trace's `output` field can differ. The tests check the same digits, acoustic tokens across lesson sets, routes and frozen weights. For the other commands, set the variables to the following absolute paths before running. The scripts check the dataset revision and archive hashes.

| Variable | Input |
|---|---|
| `FSDD` | [FSDD checkout at 26eb9aa](https://github.com/Jakobovski/free-spoken-digit-dataset/tree/26eb9aaf76e81b692f806f9140c2d2777410d7a1) |
| `TEST` | [Speech Commands v0.02 test archive](https://storage.googleapis.com/download.tensorflow.org/data/speech_commands_test_set_v0.02.tar.gz) |
| `AUX` | [Google Speech Commands validation Parquet at 4199074](https://huggingface.co/datasets/google/speech_commands/resolve/41990749e3c681093541d210f9f2f0a889bf1975/v0.02/validation-00000-of-00001.parquet) |

### Optional fresh speech

To synthesize each reply, use the [conversation lab's Python dependencies](../talk/requirements.txt) and [voice setup](../talk/assets.py). From `lab/human`, run the following once.

```sh
uv venv --python 3.12 .venv
export VOICE_PYTHON="$PWD/.venv/bin/python"
uv pip install --python "$VOICE_PYTHON" -r ../talk/requirements.txt
../talk/run.sh setup
./run.sh
```

Setup downloads and checks the conversation models. The digit lab only reads `kokoro.onnx` and `voices.bin` from `~/.cache/cogitamus/voice-v1`. To change that folder, export `COGITAMUS_VOICE_DIR` before setup and launch. In later shells, export the same absolute path for `VOICE_PYTHON` to enable synthesis. Use `unset VOICE_PYTHON` to return to cached replies.

## Audio credits and licenses

[Jakobovski and the Free Spoken Digit Dataset contributors](https://github.com/Jakobovski/free-spoken-digit-dataset/tree/26eb9aaf76e81b692f806f9140c2d2777410d7a1) provided the unchanged Jackson recordings [three](samples/3_jackson_0.wav) and [seven](samples/7_jackson_0.wav) under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/). That license also applies to the [comparison](demo/exchange.wav), which resamples, normalizes and repeats them with pauses and synthesized replies, and to their encoded derivatives in [digit 1](demo/digit-1.fari.wav), [digit 2](demo/digit-2.fari.wav) and the [trace](demo/trace.json). These materials are exceptions to the repository's Apache 2.0 license.

[Speech Commands](https://arxiv.org/abs/1804.03209) by Pete Warden and contributors is available under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The full datasets stay outside this directory. The route voices were generated locally with [Kokoro](https://github.com/thewh1teagle/kokoro-onnx) using `af_heart`.
