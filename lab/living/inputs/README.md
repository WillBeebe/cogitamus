# Synthetic text fixtures

`Messages(kind, seed, count)` generates a reproducible UTF-8 conversation, a machine routing log or timed captions. Use `dialogue`, `routing` or `captions` for the kind. Messages omit terminal newlines. The same seed gives the same prefix regardless of the requested length.

Runs of 9–23 messages share recording topics and then change. Numbered turns, sequence IDs and cue timestamps distinguish messages. These authored fixtures intentionally reuse vocabulary and sentence patterns. Score them separately from natural text. They can test whether a learner tracks a changing subject, but they cannot establish general performance.

`Literal(s)` returns one ID per UTF-8 byte with trailing ID 256 padding to complete an eight-position word. The empty string yields no IDs. Use `DecodeLiteral(ids)` on one complete message at a time. It validates padding, byte range and UTF-8. This representation has no learned tokenizer. It still needs a separate bit width and message framing for transport.
