# Eight disagreements. Which two should Atlas check?

[Replay the experiment](http://127.0.0.1:8189/#run-2) · [Listen to Atlas](verification-evidence/2.wav) · [Inspect the signed messages](verification-evidence/trace.json) · [Get the results](verification-results.json)

The [power experiment](INTERVENTION.md) left a puzzle. Two settings gave opposite, repeatable readings. A switch that helped in one world hurt in its mirror. Which setting should Atlas trust?

Here, Atlas can ask a separate reference about **two of eight stations** per shift. Each check returns one noisy bit about a calibration target. Nobody tells Atlas who should get the key or whether its last decision was correct.

## Learning from a standing start

**Atlas learned to choose better settings from the checks it bought itself.** Over 262,144 simulated disputes, it chose the more reliable setting for 85.31% of cases and got the final name right in 83.83%. The two measures differ because even the better setting makes mistakes and sometimes a faulty setting still gives a useful answer.

The [online experiment](../verification/bench/online.go) started every policy with an empty history in each of 128 worlds (seeds 91,001–91,128). Each world lasted 64 shifts of 32 disputes. From the first shift, **two checks covered everything, including learning**. Each strategy retained only its own paid reference replies for future shifts. The comparison that discards experience deliberately started fresh on every shift.

| Strategy | Checks used out of 16,384 | Cases using better setting | Correct final name | False changes |
|---|---:|---:|---:|---:|
| Busiest, discard experience | 16,384 | 74.53% | 81.28% | 9,157 |
| Random, learn from purchases | 16,384 | 78.69% | 82.26% | 7,776 |
| Most uncertain | 16,076 | 81.76% | 82.96% | 6,878 |
| Busiest, learn from purchases | 16,384 | 83.60% | 83.45% | 6,352 |
| **Expected gain** | **16,272** | **85.31%** | **83.83%** | **5,813** |

The largest improvement came from retaining experience. With the same busiest-first schedule, learning raised final accuracy from 81.28% to 83.45%. Using the expected benefit of a check to choose stations added **0.38 percentage points** over that stronger comparison (paired 95% interval +0.24 to +0.52). The gain over random selection with learning was **1.57 points** (+1.39 to +1.75). The policies had the same ceiling. Actual spending varied.

From the first eight shifts to the last eight, the share of cases on the better setting rose from **79.72% to 86.66%**. Final accuracy rose from **82.27% to 84.24%**. The [interactive chart](http://127.0.0.1:8189/#benchmarks) shows intermediate windows and comparison strategies.

### One run stopped learning

All 112 unused checks in the expected-gain strategy came from **seed 91,065**. In its first eight shifts, Atlas bought four checks in each family. The four replies within each family unanimously favored one side. Atlas inferred 91.7% confidence in that side, more than a 90% reference could overturn with one reply. Every check then looked worthless. It spent nothing for the remaining **56 shifts**, even though one family was actually a coin toss. A [regression test](../verification/bench/online_test.go) reproduces the failure.

## How a check earns its place

Each station has a family, a known number of upcoming cases and two settings. One setting is more reliable for that station. Atlas sees an anonymous target on which the settings disagree. It assumes a reference has an independent 90% chance of agreeing with the better setting on that target.

1. **Learn the odds.** Of the previous checks in this family, how often did the reference favor the alternate? With `a` such replies out of `n`, Atlas estimates the reply rate as `r = (a + 1) / (n + 2)`. It accounts for the assumed error rate using `p = (r − 0.1) / 0.8`, clipped to the unit interval. Here `p` estimates the chance that the alternate is better. With no history, it starts at 50%.
2. **Price a check.** Under the current estimate, the risk of choosing the wrong setting is `min(p, 1 − p)`. One independent check can reduce this risk to 10% if the prior is less certain. The expected number of cases moved onto the better setting is `load × max(0, min(p, 1 − p) − 0.1)`. The [scheduler](../verification/verification.go) ranks positive gains, breaks ties by station order and buys up to the allowance.
3. **Choose the settings.** A reference multiplies the odds for the supported side by nine. Atlas takes the more likely setting and keeps the original on a tie. Unchecked stations retain their prior. All eight choices are fixed before investigating any case.

This rule learns family frequencies from experience. We supplied the reliability assumption, the family categories and the decision rule. It uses a fixed ranking within a shift, with no second purchase at the same station. It values the immediate effect of a check on cases using a station. It does not price the longer-term benefit of exploration. [Tests](../verification/verification_test.go) enumerate possible purchases and replies on a small example.

## Five signed trials on two devices

Atlas and Piper ran as separate processes on an Apple silicon Mac. Elora and an independently signed reference ran as separate processes on Linux x86-64. The six processes include the simulated instrument and reports on the Mac. Speech synthesis narrated the decisions afterward. All station readings, reports and delivery plans are simulated.

Each trial uses a constructed archive of 128 past comparisons. Eight readers produce two default views and two substitute views per station. A view needs six votes. The default votes must agree, the substitutes must agree, and the two pairs must disagree. This study begins **after** a replicated reversal has been found. The device exercise follows one case at station 4. The larger simulations score every case.

| Trial | What changes | Checks in order | Station 4 and the key |
|---|---|---|---|
| [1 · No budget](http://127.0.0.1:8189/#run-1) | Historical evidence is evenly split at station 4 | None | Original, Mae, wrong |
| [2 · Two checks](http://127.0.0.1:8189/#run-2) | The reference favors the alternate | 4, 2 | Alternate, Ivy, correct |
| [3 · Mirror](http://127.0.0.1:8189/#run-3) | One reference bit changes | 4, 2 | Original, Mae, correct |
| [4 · Shared error](http://127.0.0.1:8189/#run-4) | The reference at station 4 copies the faulty original | 4, 2 | Original, Mae, wrong |
| [5 · New experience](http://127.0.0.1:8189/#run-5) | Only the historical family assignments change from trial 2 | 8, 2 | Alternate, Ivy, correct |

Station 4 has eight pending cases. In trial 2, the history gives equal odds, so buying one check is worth an estimated 3.2 cases on the better setting. Station 1 has ten cases but a 94.1% prior in favor of its original setting. Even a dissenting 90% reference would leave the original ahead. Atlas spends nothing there.

In trial 5, the same live observations and reference tape are available. The alternate at station 4 now has 94.1% prior support. Atlas moves its first check to station 8. In both successful corrections it asks about the seal and notch, revises Mae to Ivy and tells Elora. Piper moves the key and its label to blue while retaining the unrelated red parcel stop.

Trials 3 and 4 deliberately have identical visible tokens. The [scorecard](verification-scorecard.json) interprets the same reply as a truthful reference in one case and a shared error in the other. The simulated stress test below implements the copying mechanism directly. Separate signatures alone cannot establish independent errors.

### What reaches Atlas?

The [Fari protocol](verification.go) pins the instrument and reference to separate identities. The relay loads the [prepared observations](verification-observations.json) before either claim. The instrument signs its station views and caseloads. The reference signs a history of earlier comparisons and the allowance, then answers only signed requests for distinct stations within budget. The reference receives no case reports or case tapes. Atlas signs an eight-bit setting choice. The instrument then answers selected case questions from the chosen tape.

The [audit](verification.py) verifies 120 signed frames on 25 streams. A second implementation uses exact fractions and enumerates both possible replies to reconstruct each check's value. It compares the ranking, expenditure, posterior, setting choices, probe answers, downstream revisions and receipts. The local check repeats the decisions in a directory without a scorecard, generator, benchmark results or previous trace. It also checks the saved audio digests.

## Isolate the value of scheduling

The [fixed-history comparison](../verification/bench/main.go) gives the learning policies a common archive of **128 historical checks per seed**, 32 per family. Those checks are an additional cost. They remain separate from the two new checks per shift. The estimates stay frozen across eight test shifts. We use 128 seeds (90,001–90,128), 1,024 shifts and 32,768 new disputes per condition. The archive makes it possible to compare scheduling strategies with equal information and equal current spending.

| Policy | New checks per shift | Cases using better setting | Correct final name | False changes |
|---|---:|---:|---:|---:|
| Always switch | 0 | 45.39% | 74.49% | 2,245 |
| Learned odds only | 0 | 77.08% | 81.91% | 1,053 |
| Busiest, no history | 2 | 74.60% | 81.15% | 1,163 |
| Random | 2 | 80.55% | 82.76% | 918 |
| Busiest | 2 | 85.82% | 84.02% | 697 |
| Most uncertain | 2 | 86.05% | 83.99% | 710 |
| **Expected gain** | **2** | **88.88%** | **84.79%** | **584** |
| Check all eight | 8 | 92.12% | 85.49% | 474 |

Compared with random allocation, expected gain improved final accuracy by **2.03 percentage points** (paired 95% interval +1.71 to +2.35). The gains over busiest and most uncertain were **0.77** (+0.58 to +0.96) and **0.80** (+0.56 to +1.05) points. The remaining gap to eight checks was 0.70 points. At a ceiling of eight, Atlas used five checks on average and matched the all-eight decisions.

The objective matters. Counting stations equally, uncertainty alone selected the better side more often (86.16% versus 84.95%). Weighting the choices by caseload put more disputes on the better setting. Among the 584 false changes, 417 displaced a correct plan.

### How the simulations work

The [generator](../verification/bench/world.go) shuffles four hidden chances of a better alternate (5%, 30%, 50% and 95%) across family IDs in each seed. Two fresh stations per family share the family rate. Each station independently draws its better side, which stays fixed for the shift. The eight caseloads are 1, 1, 2, 2, 4, 4, 8 and 10, assigned independently of family. The public contrast is a fair bit and its opposite. A check of that contrast is separate from subsequent disputed deliveries.

On the worse setting, a shared inversion affects all readers together in 35% of later disputes. The better setting avoids this fault. Both retain the same individual errors, with nominal accuracies from 81% to 96%. The original claim, rival and third possibility have probabilities 45%, 45% and 10%. Each policy faces the same menus, targets, noise and potential responses. Each dispute gets three probes. A deferral keeps the original name and counts in final accuracy. All reported intervals use paired differences of seed means, keeping dependent shifts together.

### When experience misleads Atlas

| Deployment condition | Learned odds alone | Busiest with no history | Expected gain | Check all eight |
|---|---:|---:|---:|---:|
| Stable | 81.91% | 81.15% | 84.79% | 85.49% |
| No family signal in training or deployment | 75.48% | 80.72% | 80.89% | 84.94% |
| Reference falls to 60% reliability | 81.91% | 77.23% | 82.00% | 80.93% |
| Reference copies the original | 81.91% | 76.32% | 81.68% | 80.42% |
| Family directions reverse after training | 68.90% | 80.43% | 73.57% | 77.31% |

The expected-gain policy assumes reference reliability stays at 90%. A copied reference can reinforce the wrong side. When the family pattern reversed, a policy starting without experience beat the one using old information. Even checking all eight can fail when earlier evidence outweighs a fresh disagreement.

The [intellectual humility experiment](HUMILITY.md) returns to seed 91,065. Atlas tests whether one dissenting reply would make a confident belief worth investigating. A separate control tests the effect of forgetting older evidence.

## Reproduce

Run from the repository root. The replay needs Go and Python with the dependencies cached. It uses the recorded narration. The Mac and Linux builds produced byte-identical results for both benchmarks.

```sh
go test -race -mod=readonly ./lab/verification/... ./lab/talk
python3 -B lab/talk/verification_fixture.py | diff - lab/talk/verification-observations.json
./lab/talk/run.sh verification-bench | diff - lab/talk/verification-results.json
./lab/talk/run.sh verification-audit
./lab/talk/run.sh verification-check
./lab/talk/run.sh verification-text
./lab/talk/run.sh verification-serve
```

[Launch the replay](http://127.0.0.1:8189/#run-2) · [HTML source](verification.html) · [Fixture generator](verification_fixture.py)

For a fresh recording, follow the [voice setup](README.md#run-locally), install a matching build on a trusted second device and choose a new output directory. For Linux x86-64 use `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk`. Add `--host-key-alias` if needed.

```sh
./lab/talk/run.sh verification-demo --target user@host \
  --remote-mind /absolute/path/to/mind --output /tmp/new-verification
./lab/talk/run.sh verification-audit /tmp/new-verification/trace.json
```
