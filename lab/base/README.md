# Cogitamus Base v0.1

[Open the replay](http://127.0.0.1:8199/) · [Try a forecast](http://127.0.0.1:8199/#transfer) · [Compare the controls](http://127.0.0.1:8199/#results) · [View the signed lesson](lesson.json)

A teacher starts making mistakes on a simulated scale. Can a fresh mind use what it learned about that change to ask better questions of a witness?

With one question per turn, the instrument-trained mind gathered **1.782 bits per question** across 256 conversations with a hidden reversal. A fresh learner using all prior replies gathered 1.417. A fixed prior, selective curiosity and a four-answer window all scored higher than Base. Changing how quickly a mind discounts old experience helped in changing conversations and hurt when a witness stayed consistent.

## Run locally

From the repository root, use Go 1.26 or later.

```sh
go run ./lab/base
```

[View the page](http://127.0.0.1:8199/) with the server running. To verify the saved experiment, use the following commands.

```sh
go test -mod=readonly ./base/... ./cmd/... ./lab/curiosity/... ./lab/skepticism/...
./lab/base/check.sh
node lab/base/test.mjs
```

The Go replay reads the pinned Memoria snapshots directly. Node checks the interactive page. Fresh publication additionally uses the native Memoria CLI.

## What actually transferred?

The [source](../skepticism/bench/base.go) contains simulated instruments. The [target](../curiosity/bench/base.go) contains structured questions about people. We supplied the mapping between the tasks. Each has recurring sources, a budget and a binary outcome. The learner estimates how strongly the recent observations of one source predict its next outcome.

| Setting | Source being tracked | Observed bit | Action |
|---|---|---|---|
| Instrument | Teacher slot | Model disagreed with a known load | Decide which two teachers to check and which unchecked models to reverse |
| Conversation | Relationship topic | Witness supplied a name | Ask one of four questions |

A [signed Fari lesson](lesson.json) contains seven tokens. They encode the opcode, format version, time unit and two learned values. No examples, identities, target answers or English strings cross in that lesson. The fresh receiver starts with even odds on every topic. Both sides already implement the same two-state model and the two task adapters.

- **Contrast, 0.694810.** High and low states have success probabilities of 84.7405% and 15.2595%.
- **Persistence, 0.980004.** This is a correlation across four turns. Elapsed time reduces the influence of evidence even when no new observation arrives. The four-turn clock is a modeling assumption connecting the tasks.

The [Go learner](../../base/model.go) estimates both numbers from a [Memoria room](memoria/cogitamus-scale-v1/). Each history has 16 observations and contributes 14 overlapping triples. In the Memoria alphabet, A is agreement and B is disagreement. The room holds 10,752 observed triples after 12,288 training checks. We never join the last bit of one teacher to the first bit of another.

Recode each bit as −1 or +1. Let C1 be the mean product of adjacent bits in those triples, weighting both adjacent pairs equally. C2 is the mean product of the endpoints. In the symmetric model, the expected product at lag k is contrast squared times persistence to the power k. We estimate persistence as C2/C1 and contrast as the square root of C1 divided by persistence, with the division inside the square root. Clamp persistence to one and contrast below one. Nonpositive correlations yield an uninformative forecast. The approximation cannot represent every kind of source.

At inference the receiver updates a belief per source. With persistence exactly one, signed counts preserve the log odds through long streaks. The [Fari choice rule](../../base/decision/prefer.fari) selects the larger expected payoff, breaking ties by time since the previous check. A [second rule](../../base/decision/reverse.fari) reverses unchecked teachers above 50% disagreement. The pinned Fari compiler produces the checked-in Go routes. Tests recompile both rules and verify parity.

## Keep learning

The following commands create a fresh working room. Set `MEMORIA` to a native [Memoria](https://github.com/WillBeebe/memoria) executable that supports `publish` with the tell-abc-v1 schema. The experiment used the local Go implementation. The saved room snapshots and offline verification work without that external executable.

```sh
work="$(mktemp -d)"
go build -o "$work/cogitamus" ./cmd/cogitamus
"$work/cogitamus" train -pool "$work/rooms" -memoria "$MEMORIA" \
  -lessons "$work/lessons" < lab/base/source.jsonl > "$work/history.jsonl"
cmp "$work/history.jsonl" lab/base/lineage.jsonl
```

The trainer processes complete JSON objects as they arrive. The [input log](source.jsonl) begins with one development block, followed by training blocks. A block has a stage of `dev` or `train` and a `tapes` array of sixteen-character binary strings. Training blocks contain multiples of six histories so that all contributions hold exactly twelve triples. Use a separate pool for a new population. This room is only for the scale task sampled at four-round intervals.

For a continuing run, feed the log over standard input and append new, independently measured training blocks. Each block publishes an immutable Memoria snapshot. The trainer compares the proposal against the incumbent by Brier score on the reserved scale set. A strict decrease after rounding to six decimals promotes the proposal. A rejected proposal leaves the observations in the next fit. The log records the cumulative pin, parent, candidate, selected model and controls. Promoted lessons are saved under the snapshot pin. The first block also saves the initial policy if it is retained.

Restart with the same log from the beginning and the same pool. Matching snapshots are verified and reused. The native publisher refuses an append to a stale parent. Preserve the original log to reconstruct validation and controls. The trainer trusts the producer to submit genuinely new observations and to keep test outcomes out of the stream. A publication is limited by Memoria's writer capacity. No background service or automatic collection of user conversations is enabled.

### Ask a question with a fresh mind

```sh
go run ./cmd/cogitamus ask -adapt lab/base/lesson.json <<'EOF'
[{"actor":"Ari","role":"brother","names":["Sam","Jo"]},{"actor":"Kim","role":"colleague","names":["Mia","Ravi"]}]
false
[{"actor":"Ari","role":"brother","names":["Sam","Jo"]},{"actor":"Kim","role":"colleague","names":["Mia","Ravi"]}]
true
EOF
```

The CLI accepts an array of options and returns one question with its predicted chance of a usable reply. Send one Boolean for that question before submitting the next menu. Omit `-adapt` for the original transfer policy. Pass `-` for the lesson to send the envelope first on standard input. The learner retains the session's history in memory. The optional adaptive weights never enter the instrument bank.

## Evidence for transfer

Eight generations each add 12 schedules of eight teachers, with two purchases per round for 64 rounds. [Training](source.jsonl) reuses a 512-instrument pool across schedules. A separate pool supplies 96 development histories. Selection uses only development forecasts. Generations 1, 2, 5, 6 and 7 were promoted. Generation 8 raised the Brier score from 0.195766 to 0.196362. The deployed policy remained generation 7.

The [five conversation panels](results.json) each contain 256 independent 128-turn synthetic scripts. Every reader receives the same four questions, with sets of two, three, six and eight candidates shuffled across topics. Identities, potential answers and draws are fixed before selection. Only the chosen answer is observed. Identifying one of n equally likely names earns log₂(n) bits. An unknown answer earns zero. Each turn has fresh facts. Only the witness's knowledge rates carry over.

| Bits per question | Switch | Repeat | Stable | Fair coin | Reordered |
|---|---:|---:|---:|---:|---:|
| Base | 1.782 | 1.781 | 1.921 | 1.260 | 1.820 |
| Cold lifetime counts | 1.417 | 1.422 | 1.984 | 1.404 | 1.770 |
| Shuffled instrument training | 1.321 | 1.327 | 1.941 | 1.290 | 1.652 |
| Selective curiosity | 1.814 | 1.821 | 1.961 | 1.404 | 1.872 |
| Last four | 1.805 | 1.813 | 1.942 | 1.302 | 1.860 |
| Fixed contrast 0.8 and persistence 0.9 | 1.821 | 1.826 | 1.893 | 1.249 | 1.844 |

When the witness switched after 64 turns, Base gained **0.365 bits per question** over cold counts (paired 95% interval 0.344–0.386). The repeat used fresh scripts with the same frozen model and gained 0.359 (0.339–0.378). The first 16 questions slightly favored cold counts. After the change, Base earned 1.664 bits per question versus 0.887. On stable witnesses it lost 0.062 bits over all turns. A correct name from a two-person list counts less than a correct name from eight. The number of names found and information gained can rank policies differently.

Shuffling each source history preserves the number of agreements and disagreements. It breaks their order before training, with the same development and selection procedure. The observed gain of 0.462 bits over this control in the first panel is evidence that order mattered. The final selected model also beat a fit on only the last block by 0.035 bits. Its difference from a fit on all eight blocks was inconclusive. The larger jump between generations 4 and 5 coincides with learning a persistence below one. [The generation curve](lineage.jsonl) gives no evidence of an exponential growth law.

**Device check.** A Mac sent the signed lesson to a fresh Linux receiver on Elora. On each turn it supplied public options, waited for the choice, then sent one Boolean. [All 128 choices and probabilities](device.jsonl) matched the Mac. Only the initial lesson is signed. Subsequent messages are structured JSON over the process connection. The packet records public identities and verifies internal consistency. Independently pin the lesson or author before accepting external recordings. The [witness runner](../curiosity/bench/base_witness.go) takes a local executable or a wrapper forwarding `ask -` to the remote receiver. The two machines independently reproduced the full conversation and follow-up reports byte for byte.

## When should a mind rely on the lesson?

The [exploratory follow-up](adaptation.json) uses three fresh sets of 256 conversations. Each witness receives one question per turn. In the changing panel a single reversal occurs after 32 to 95 turns. The [adaptive option](../../base/adapt.go) starts with equal weights on the inherited forecast, local lifetime counts and a fair coin. It updates their weights from the likelihood of the one observed answer. After turn t it redistributes 1/(t+1) of the weight equally, so a model can recover.

| Fresh panel | Plain Base | Adaptive Base | Adaptive fixed prior | Final mean weight on inheritance |
|---|---:|---:|---:|---:|
| Unannounced reversal | 1.787 | 1.817 | 1.846 | 70.1% |
| Stable | 1.919 | 1.980 | 1.973 | 23.6% |
| Unpredictable | 1.249 | 1.451 | 1.450 | 4.7% |

All three panels improved over plain Base. A hand-set prior still beat learned transfer under reversal. Adaptive Base and the earlier selective policy were close in that panel (difference −0.003 bits, interval −0.017 to +0.012). The weight is the model's allocation of predictive influence. It does not measure the probability of a real change.

## What stayed useful on scales?

The [retention study](retention.json) tested a third bank of 512 fresh instruments with 64 schedules per setting. Active Base devotes one of every four purchases to rotating revisits. It spends the rest on teachers whose forecast is closest to 50%. Its key accuracy reached 78.85% against 76.61% for the earlier active skepticism policy when two teachers changed. With stable teachers it scored 80.44% against 81.93%. With an isolated corrupted reading it scored 80.07% against 81.62%. Active policies may encounter fewer corrupted observations than the rotation policies.

Each interval pairs complete scripts or schedules. They describe variation conditional on these instrument banks and this training history. No adjustment was made for the many comparisons. The scale and witness are both simulated. The transferable skill concerns the timing of binary feedback. The study does not establish general language understanding, real-world reliability or autonomous discovery of the mapping between tasks.
