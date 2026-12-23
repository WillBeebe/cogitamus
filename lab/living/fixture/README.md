# Mixed observation fixtures

Call `fixture.Load(paths, 15, messages, seed)` for the first 15 seconds of each local recording, or pass no paths for a synthetic run. Each of dialogue, routing and captions contributes `messages` whole literal messages, with separate deterministic seeds. No training, packing or codec feedback enters the schedule. A window contains the kind and unmodified uint32 IDs, always a multiple of eight. A codec repurposing any ID range must preserve all original values.

| Source | Relative replay interval |
| --- | --- |
| Music and history dialogue | 0–27% and 74–100% |
| Machine routing | 14–46%, extending to 57% without media |
| Local recordings, in order | 25–75% |
| Synthetic captions | 54–87%, starting at 43% without media |

These priorities introduce overlapping subjects. They are independent of the fictional timestamps inside text messages. Captions are synthetic and do not transcribe recordings.

FFmpeg pipes 44.1 kHz stereo f32le and 1280×720 limited-range BT.709 YUV420p at 30 frames/s directly to the analyzers. Each clip starts fresh with the frozen lesson tokens in `lab/base/lesson.json`. Relative sample indices order audio and noise every 512 samples, video and motion every 1,470 samples, and a still on frame zero and every 30 frames after it. Equal timestamps preserve paired observations. This replay assumes both tracks start together. The loader retains observations in memory and writes no raw media.

Extraction and scheduling precede codec timing. There is no real-time pacing, network traffic or claim of full media reconstruction. The optional local smoke test uses the first second of a recording with both tracks.

~~~sh
LIVING_TEST_MEDIA=/path/to/local.mp4 go test -count=1 -v ./lab/living/fixture
~~~

For a dictionary control, pass the command an optional JSON file using the flag `-tokens`. Its three keys are `dialogue`, `routing` and `captions`. Each maps to an ordered array of unpadded sequences of 1 to 1,151 IDs from 0 to 999,999, one sequence per corresponding message. Check the mapping back to the exact original UTF-8 text separately. The reader prefixes the token count inside each window and pads the last word with zeros, so ID zero remains available. Media windows are unchanged. The input file, dictionary identity and codec profile must be agreed outside this test.
