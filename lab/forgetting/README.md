# Adaptive forgetting from paid observations

[Lab guide](../README.md) · [Replication](../talk/forgetting-holdout.json) · [Frozen model and test panels](../talk/forgetting-dynamics.json) · [Original study](https://github.com/WillBeebe/cogitamus/blob/27a62edb73bed3eca4bf7ab7ec8d52874d553171/lab/talk/FORGETTING.md)

## What transfers

Give [`Predict`](frozen.go) one teacher's independently observed disagreement bits, oldest first. True means an independent measurement contradicted the lesson. Keep a separate sequence per source and room. Never insert hidden outcomes, forecasts, unresolved attempts or unpurchased measurements. Prediction is stateless and leaves the archive intact.

The [learned filter](dynamics.go) estimates the probability of the next disagreement. Its three hidden states have no supplied labels. Forty Baum–Welch iterations fit only 1,024 sequences of 16 checks each. The eight-decimal parameters froze before testing. `Frozen()` returns a fresh copy of the model. [Two controls](memory.go) track the most recent four checks and a mixture over run lengths with a fixed 10% restart chance. Beyond 16 checks, `Predict` uses a sliding window. This extension has separate evaluation requirements.

`Check` suggests an optional independent review. The [Fari rule](../../review/policy.fari) compares complementary probabilities in millionths through [`review.LikelyDisagreement`](../../review/checks.go). Ties and cold starts leave the recommendation off. Only the synthetic binary instrument task reverses a lesson, with a purchased reading overriding history.

The public Nectere implementation at `github.com/WillBeebe/nectere/cogitamus/forgetting` has the same `Predict` fields, an independent Go filter and a Fari 4 decision. Tests in both repositories check the same forecast digest for all 131,071 histories from zero to sixteen observations. The coding trial uses feedback on prior first submissions. Its bundled result measures the combined intervention. The teacher forecast has no established calibration for code repairs.

## Limits

In the [replication](../talk/forgetting-holdout.json), the first adaptive rule scored 75.46% against 75.71% for the last four. On a fresh panel where two teachers changed, the learned transitions scored 76.13% against 74.97% for four checks. When all teachers stayed stable, the stationary control scored 78.28% against 77.67% for learned transitions. On unfamiliar rates the learned model's higher accuracy came with a worse Brier score than the four-check policy. These synthetic populations shared a fixed two-check rotation per round.

## Reproduce locally

From the Cogitamus root with Go dependencies cached, compare the [original benchmark logic](../skepticism/bench/dynamics.go) against saved panels. The learned comparison regenerates the training tapes, fits the transitions and scores fresh schedules.

```sh
go test -mod=readonly ./lab/forgetting ./lab/skepticism/... ./review/...
go run -mod=readonly ./lab/skepticism/bench -forgetting -holdout | cmp - lab/talk/forgetting-holdout.json
go run -mod=readonly ./lab/skepticism/bench -forgetting -dynamics | cmp - lab/talk/forgetting-dynamics.json
```

The [first panel and individual session](https://github.com/WillBeebe/cogitamus/blob/27a62edb73bed3eca4bf7ab7ec8d52874d553171/lab/talk/forgetting-results.json) remain in the original archive. Run `go run -mod=readonly ./lab/skepticism/bench -forgetting` for that simulation.
