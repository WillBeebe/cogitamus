# Can Atlas design its own curriculum?

Give a mind two dials, one light and twelve chances to make the light respond. Then replace the sensor and start a new mind. The only thing it inherits is a signed Fari message with the previous mind's probabilities for 24 directions of sensitivity. Can eight generations turn 96 readings into better predictions for a ninth sensor?

**Atlas chose its own tests and accumulated useful evidence. Whether inheritance made it a better experiment designer remains an open question.** On two independent sets of synthetic sensor families it beat balanced practice and starting over. A planner that chose tests without older lessons, then pooled all the evidence, finished within 0.00007 Brier points of Atlas in both sets.

[Analysis plan](protocol.md) · [Results and 96 decisions](results.json) · [Eight signed lessons](handoffs.json) · [Pinned Memoria rooms](memoria/) · [Replay source](index.html)

## Walk through the experiment

From the repository root, use Go 1.26 or later.

```sh
go run ./lab/curriculum
```

Open [the replay](http://127.0.0.1:8200/). Select a generation, then inspect any of the nine dial settings to see the expected information before the reading. Follow the distribution over directions into the next generation. In Results, compare Atlas with the **blank planner** first. Switch to **unrelated sensors** to see the cost of carrying the wrong assumption forward.

## What changed?

A lower Brier score means a better probability forecast. Scores below are for the eighth generation. Each panel has 128 families, eight new test sensors per family and sixteen interior settings per sensor, for 16,384 predictions per policy. The learner never sees those settings in practice.

| Policy | Shared | Replication | Unfamiliar | Unrelated |
|---|---:|---:|---:|---:|
| Atlas | 0.167547 | 0.162662 | 0.201255 | 0.219897 |
| Blank planner | 0.167597 | 0.162599 | 0.201309 | 0.219314 |
| Reset | 0.173091 | 0.166212 | 0.206400 | 0.213220 |
| Balanced | 0.168783 | 0.163481 | 0.201584 | 0.217697 |
| Random | 0.167911 | 0.163366 | 0.202214 | 0.215102 |
| Local | 0.167500 | 0.163000 | 0.201551 | 0.219586 |
| Another family's choices | 0.169391 | 0.164373 | 0.203277 | 0.214849 |
| No practice retained | 0.185510 | 0.178891 | 0.214834 | 0.183452 |

The [plan](protocol.md) specified a gain over Reset, Balanced and the blank planner in both shared panels. The last comparison was inconclusive. Positive differences favor Atlas. Intervals are paired across families, descriptive and unadjusted for multiple comparisons.

| Comparison at 96 readings | Shared gain and 95% interval | Replication gain and 95% interval |
|---|---:|---:|
| Reset minus Atlas | +0.005544 [0.003470, 0.007618] | +0.003550 [0.001747, 0.005353] |
| Balanced minus Atlas | +0.001236 [0.000299, 0.002173] | +0.000819 [0.000196, 0.001441] |
| Blank planner minus Atlas | +0.000050 [−0.000375, 0.000475] | −0.000063 [−0.000420, 0.000293] |

Balanced practice visits all nine settings before repeating three. Atlas also beat replaying a different family's choices in both shared panels. Its comparison with independent uniform random sampling was inconclusive. The data do not establish a twofold saving, an exponential growth law or equivalence between the two planners.

### Did Atlas even change its mind?

We added a [diagnostic](diagnostic.json) after seeing the main results. Before every decision we gave a second planner the exact same history on the current sensor and removed the inherited lesson. We asked which setting it would choose without buying that measurement. In generations two through eight, the two picks differed on **8,303 of 10,752 decisions (77.22%)** in the first panel and **8,412 (78.24%)** in replication. For example, [generation two, test two](http://127.0.0.1:8200/#g2-test-2) chose high X and middle Y. Without the lesson it would choose low X and high Y. Different experiments can yield similar predictions.

To isolate memory, the blank planner and Reset bought exactly the same observations at every step. Pooling them across generations reduced forecast error by 0.005494 [0.003525, 0.007463] and 0.003614 [0.001864, 0.005363]. With unrelated sensors pooling increased error by 0.006094 [0.001442, 0.010746]. The blank planner in this comparison follows its own trajectory. The alternative picks in the replay follow Atlas’s history.

### What travels between minds?

The [Go learner](../../base/curriculum/mind.go) knows the response model and the possible experiments. It starts with 144 combinations of direction, polarity and offset. It estimates the value of each experiment by averaging the expected reduction in uncertainty about direction over both possible answers. A [Fari comparator](../../base/decision/) selects the winner. Atlas pays one reading and updates the weights. It has to pay again to repeat the same measurement.

The [lesson](../../base/curriculum/lesson.go) takes 50 Fari tokens. Two identify the format and version. The remaining 48 encode 24 integer probabilities in millionths. Each worker discards the previous sensor's polarity and offset. A direction rounded to zero cannot recover through subsequent multiplication. With independent directions, retaining nothing scored 0.183452 versus 0.219897 for Atlas. This is a cost of assuming a permanent shared direction in a changing world.

The budget covers observations. The simulation precomputes possible outcomes and reveals only the chosen bit. Every checkpoint separately gets the same four corner readings for each test sensor to calibrate its local properties. The scorer keeps all 128 test outcomes per family private. No assessment reaches training. Computation is unrestricted. All instruments are simulated.

## Reproduce the study

```sh
go test -race -mod=readonly ./base/... ./cmd/... ./lab/curriculum
./lab/curriculum/check.sh
node lab/curriculum/test.mjs
```

The shell check regenerates all four panels, verifies every recorded signature and pinned room, then starts eight new workers. The JavaScript test independently reconstructs the 864 possible information gains in the replay. The first family in the shared panel was selected in advance.

For the recorded run a Mac operated the simulator and launched eight fresh Linux processes on Elora. Each process requested its settings over standard input and output. The Mac checked each choice and forecast before returning a bit. Each worker checked its online update against the Memoria counts and signed a lesson with a disposable identity. The Mac published the verified readings to eight separate Memoria rooms and checked the lessons against the pinned counts. The signatures attest to message integrity. They do not establish machine identity. The larger simulation uses the same counting and Fari encoding in memory without signing every simulated transfer. The full benchmark reproduced byte for byte on both machines.

To record a new run locally, set `MEMORIA` to the [native publisher](../base/README.md) executable and use a new pool. Fresh signatures will differ.

```sh
tmp="$(mktemp -d)"
go build -mod=readonly -o "$tmp/peer" ./cmd/cogitamus
go run ./lab/curriculum record "$tmp/peer" "$MEMORIA" "$tmp/pool" > "$tmp/handoffs.json"
go run ./lab/curriculum audit "$tmp/handoffs.json" "$tmp/pool"
```

A remote launcher can replace `"$tmp/peer"` if it passes the `practice` argument and relays standard input, output and EOF. The [worker](../../cmd/cogitamus/curriculum.go) receives one JSON line containing the preceding lesson or null, then exchanges twelve proposed settings and twelve single-bit replies. Its only final output is the signed lesson.
