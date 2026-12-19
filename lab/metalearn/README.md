# Can Atlas learn how to learn?

[Try the interactive lab](http://127.0.0.1:8201/) · [Read the initial plan](protocol.md) · [Inspect the signed lessons](handoffs.json) · [Explore the second study](strategy.md)

A successor has two chances to examine a device it has never seen. Even a flawless memory of the previous device’s answers is useless. The new one has a random polarity. Can the successor inherit a way to make better use of those two chances?

**Yes, in this synthetic task family.** A learned prior helped the new mind choose a test and interpret its result. On a second set of experiments the minds learned how much influence to give four different ways of learning. The gains depend on a regularity that survives from one task to another.

```sh
go run ./lab/metalearn
```

Use Go 1.26 or newer from the repository root. Open [the replay](http://127.0.0.1:8201/), choose an input, then reveal which one Atlas actually tested. Switch to [generation five](http://127.0.0.1:8201/#task-25) to see the first successor after an unannounced change.

## The question a mind has to answer

Imagine three switches marked Memory, Witness and Challenger. The light responds to one switch, but a new device can reverse the relationship. The first reading puts all three switches high. You get to flip exactly one for the second reading. Which one would teach you the most?

The input names stand for competing signals in a simulator. They are not actual human witnesses. A context label is the only clue that carries from one problem to another. A new sign is equally likely to be positive or negative. Before the first reading every learner predicts 50% and gets a Brier score of 0.25. The [learner](../../base/metalearn/learner.go) must infer the sign and channel from the two bits. The [Fari decision rule](../../base/decision/prefer.fari) compares the expected value of the three contrasts. Atlas hedges across the possible explanations when making a forecast.

Only nine probabilities cross a generation boundary. The [20-token message](../../base/metalearn/lesson.go) carries the three possible favorites in each of three contexts. The device’s active channel and polarity remain private. The rule for updating those probabilities and the three possible tests are supplied.

## What did inheritance buy?

Each lineage has eight generations, six devices per generation and two readings per device. All policies get **96 training readings**. Each assessment separately gives a frozen learner 24 new devices and two readings each. It forecasts 16 hidden outcomes per device at interior settings it cannot probe. Each panel has 256 independent lineages and 98,304 hidden predictions per policy per checkpoint. The scorer never updates the learner. We paired errors by lineage.

| Brier score after eight generations | Stable | Replication |
|---|---:|---:|
| Atlas with one reference reading | 0.221942 | 0.223278 |
| **Atlas with two readings** | **0.206325** | **0.207875** |
| Start over each generation | 0.214326 | 0.215153 |
| Start every task with equal probabilities | 0.219150 | 0.220528 |
| Pool all contexts | 0.220203 | 0.222612 |
| Send each context the wrong lesson | 0.230428 | 0.230383 |
| Same Atlas lesson, random assessment probe | 0.209412 | 0.210507 |
| Random practice, adaptive assessment | 0.206445 | 0.208633 |
| Commit to one channel after two readings | 0.215725 | 0.216665 |
| Never discount evidence | 0.205599 | 0.206948 |

Lower is better. The eight-generation advantage over Uniform was 0.012825 [0.011549, 0.014102] in the first panel and 0.012653 [0.011397, 0.013909] in replication. All four primary contrasts cleared the stated criterion in both panels. The [complete results](results.json) include the informed reference, learning curves, accuracy, and descriptive 95% paired intervals without a multiple-comparison adjustment.

**Choice and interpretation.** The primary arms use the same reference, budget and possible responses. They can select different second readings. Letting Atlas choose the assessment probe improved its score over a random probe in both stable panels. The advantage of choosing the training probes was inconclusive in both.

We then ran an [exploratory comparison](matched.json) giving both readers exactly the same two observations. On Atlas’s probes, the lesson reduced error by 0.003650 [0.003281, 0.004019] and 0.003602 [0.003209, 0.003994]. On identical random probes the gains were 0.010149 and 0.010150. The decision to test one channel can itself convey information about the prior. The random probe removes that path.

## Where did it fail?

* **Reversal.** With the fourth lesson frozen, error rose from 0.208950 to 0.227980 as soon as the favored inputs changed. Atlas recovered to 0.212291 after four more generations. Keeping all evidence scored 0.216821. The cost of discounting old evidence is visible in the stable panels above.
* **Noisier, unfamiliar devices.** Atlas’s overall advantage over Uniform was inconclusive. With the exact same Atlas-chosen readings, the old lesson actually increased error by 0.001129.
* **No pattern.** Atlas tied Uniform within uncertainty overall and lost on the same Atlas-selected readings by 0.000924. Atlas still beat randomly probing with its own imperfect prior. A probe can help a learner check its own assumptions even when those assumptions carry no real signal. That comparison alone cannot demonstrate transfer.

The [follow-up](strategy.md) asks whether the learner can **learn how much influence each updating rule deserves**. It uses new seeds and another 1,536 independent lineages.

## Reproduce or audit

```sh
go test -race -mod=readonly ./base/... ./cmd/... ./lab/metalearn
go vet -mod=readonly ./base/... ./cmd/... ./lab/metalearn
./lab/metalearn/check.sh
node lab/metalearn/test.mjs
```

The Mac hosted the first reversal family. Eight fresh Linux processes on Elora each received the previous signed lesson or an empty start. A worker saw a context and reference, chose a probe, received only that probe’s bit and returned its forecast. The Mac verified every probe and forecast against a local implementation. Each generation signed the next lesson with a disposable identity. These signatures verify integrity, with no claim of long-term identity.

Each [Memoria room](memoria/) contains twelve measurements. Its pin binds counts, so the offline audit also reconstructs the ordered tasks from the fixed seed and checks all signed handoffs. The full panels run with the same Fari serialization in memory. The interactive page replays the preselected family, including errors. Its controls never purchase an extra observation.

For a fresh recording, point `MEMORIA` at the [native publisher](../base/README.md) and run from the repository root.

```sh
tmp="$(mktemp -d)"
go build -mod=readonly -o "$tmp/peer" ./cmd/cogitamus
go run ./lab/metalearn record "$tmp/peer" "$MEMORIA" "$tmp/pool" > "$tmp/handoffs.json"
go run ./lab/metalearn audit "$tmp/handoffs.json" "$tmp/pool"
```

A remote wrapper may replace `"$tmp/peer"` if it forwards the `apprentice` argument, standard input, standard output and EOF. Each new signing key changes the signature. The observations, weights and scores should reproduce.
