# Visual estimates for a single call

Use one zero-value Session per call on the receiving host. A recognizer
supplies a tentative Estimate. Remember projects it into four vocabulary
indices for object, color, position and action. Unknown values become
zero. Recall(0) addresses the newest view, Find retrieves the most recent
matching object, and Clear erases all eight slots. No prompt, transcript,
image, answer or arbitrary object name can be recovered from these slots.

These estimates come from a model. They can be wrong. They are separate
from the observed count bank, shared lessons and authorization decisions.
There is no synchronization between calls or durable storage. A caller
must serialize operations and decide how little context to disclose.

Run `go test -race ./scene` to check isolation, eviction and abstention.
