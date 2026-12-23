# Local audio and video observations

These three command modes use the same 20-byte Fari word. Each new observation defaults to one million choices in each of eight positions. There is no change to older conversations or the public players.

| Command | Standard input | Standard output |
| --- | --- | --- |
| `cogitamus spectral LESSON.json` | Headerless 44,100 Hz stereo, interleaved little-endian float32 | JSON Lines, one word and nine controls every 512 stereo samples |
| `cogitamus picture LESSON.json` | Raw 1280 × 720 planar YUV420p, 8-bit limited-range BT.709 | JSON Lines, 144 words per frame without modifying the source |
| `cogitamus picture-filter LESSON.json` | Same video frames | Raw video at the same resolution, filtered luma, unchanged chroma |

The caller supplies a trusted local Base lesson, for example lab/base/lesson.json. Each analysis record has profile, bundle, lesson_sha256, a zero-based index and base64 words. Audio also includes controls. This local JSON is unsigned. For signed exchanges use the Fari wire/spectral or wire/picture endpoints. Input and output are private and may contain sensitive data. Discard partial results if a command exits with an error.

Raw video carries no timestamps, dimensions, track IDs or color metadata. Validate the source before decoding, preserve presentation times separately and start a fresh filter on source changes. The operator must provide frames in order. For 720p material use 16 columns by 9 rows of 80-pixel tiles. Each tile describes shadows, highlights, edges, flatness, texture, isolated detail, chroma and motion. The optional filter uses a fixed tone curve from a concert experiment. Its appearance is content dependent. Use picture for measurements by default.

Spectral analysis uses an overlapping 2,048-sample window centered at hop × 512. The first output requires 1,024 future samples. A final observation centered exactly at EOF is included, with zeros for missing samples. The listener combines eight band forecasts with a ninth decision about body and air. Output contains descriptive scores. Noise removal, clipping repair, resampling, muxing and 4K scaling are separate steps.
