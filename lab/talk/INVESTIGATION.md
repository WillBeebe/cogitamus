# Who gets the spare key?

[Open the interactive replay](http://127.0.0.1:8185/#run-1-check-2) · [HTML source](investigation.html) · [Signed device trials](investigation-evidence/trace.json) · [Simulation results](investigation-results.json) · [Reproduce](#reproduce)

Atlas told Elora to give the key to Mae. Elora chose the red locker and told Piper, who planned the route and label. Then a second report named Ivy. In the [revision experiment](REVISION.md), a trusted registry supplied the correct name. Here the registry never settles the question.

**Atlas has three checks of an anonymous pickup slip.** It knows which features to expect for each candidate, how often each test succeeds and how often a reading is wrong. It must choose what to measure, decide how much to trust the result and work out whether to correct its earlier message.

## Four signed trials

Atlas and Piper ran in separate processes on an Apple silicon Mac. Elora ran on Linux x86-64. Two other Mac processes presented the conflicting reports and served readings. These four controlled demonstrations use the same reports, initial plans, hypotheses, reliability assumptions and budget. Only the [simulated readings](investigation-observations.json) vary. The clips narrate recorded decisions using locally synthesized speech.

| Listen | Checks in order | Decision and consequence |
|---|---|---|
| [A · Correct](investigation-evidence/1.wav) | Round seal, notched corner | Ivy reached 98.44%. Atlas corrected Elora. Elora changed the locker and notified Piper, who switched the key to the blue route. |
| [B · Retain](investigation-evidence/2.wav) | No round seal, no double fold, blue ink | Mae reached 98.67%. The challenge produced no correction. |
| [C · Defer](investigation-evidence/3.wav) | Round seal, no notch, ink unreadable | Ivy led with 58.44%. Atlas ran out of checks and left the old plan in force. The later scorecard shows that the plan was wrong. |
| [D · Neither report](investigation-evidence/4.wav) | No round seal, double fold, no blue ink | Ella reached 94.98%. Elora had no locker for Ella. It withdrew the old assignment and Piper removed the red key route and label. The parcel still justified a red stop. |

Compare [A](http://127.0.0.1:8185/#run-1) and [D](http://127.0.0.1:8185/#run-4). A round seal made the corner notch the most informative next test. Without a round seal, the fold became more useful. The replay lets you inspect the two possible answers to every candidate question before revealing the simulator’s answer.

## Where the answer key stops

The [public model](investigation-model.json) specifies three possible names and eight tests. The [investigator](investigation.go) never reads a scorecard, a trial identifier or a table of unrequested results. The instrument loads all readings before the first report and rejects attempts to change them. A selected question and its signed response carry a test ID, an observation origin and a reading of yes, no or unavailable. The seal photo shares an origin with the seal itself. The instrument refuses a second request for the same origin. Each call has its own pinned identities.

The first report triggers the original disclosure. The second triggers the investigation. The signed registry path rejects a confirmed name, even from the original signer. Only the investigator chooses questions. The final observation can cause Atlas to revise its own premise and emit a correction through the existing [recipient ledger](../revision/revision.go). Elora independently decides what changed for Piper. The relay has no command to set the conclusion or supply a correction list.

The four traces contain **62 distinct signed Fari frames on 16 streams**. The [audit](investigation.py) reopens each frame, checks the sender, response link, origin and permitted disclosure, and independently recalculates expected information and candidate weights using integer likelihoods. The check also runs fresh peers in a temporary directory containing no scorecard or previous traces. It compares choices, states and audio digests. A separate [scorecard](investigation-scorecard.json) is loaded for the retrospective view. Signatures authenticate messages, while the fixture files and local replay check the rest of the demonstration.

## How the choice works

The [Go policy](../investigation/inquiry.go) starts with probabilities of 45% for each reported name and 10% for the remaining possibility. For each test it computes expected information gain in bits, weighted by the probability of getting a reading. A feature shared by all three candidates provides no information even when the test is reliable. It asks the highest-scoring unused question. Ties go to the first candidate test in the menu.

After a reading, the policy multiplies each candidate’s weight by the stated accuracy if its prediction matched or by the error rate otherwise, then normalizes. Missing readings spend a check without changing the weights. The policy stops when the leading name has at least 90% probability and at least two distinct observations favor it over the runner-up, or when it runs out of informative checks. A tie for second place requires support against both runners-up. An unresolved decision preserves the earlier plan under review. It does not count as confirmation.

In A, the first reading put Ivy at 90.4%. One source was insufficient, so Atlas asked again. In C the same second question changed its mind in the other direction. A missing third reading left the uncertainty unresolved.

## Does adapting the questions help?

The [paired simulation](../investigation/bench/main.go) generated 256 cases for each of 128 seeds, 50,001 through 50,128. The [generator](../investigation/bench/world.go) permuted names and tests, sampled the true name according to the starting probabilities, and fixed all potential readings before each policy ran. Each menu contained nine informative sources, one uninformative source and two copies. Stated accuracies ranged from 72% to 95%, availability from 80% to 100%. The investigator received only its selected readings. A separate scorer compared the resulting name with the hidden name after the decision. These cases exercise the decision policy in memory. The four signed trials exercise actual downstream delivery.

| Strategy, up to three checks | Final accuracy | Deferred | Correct changes | False changes |
|---|---:|---:|---:|---:|
| Keep the original | 44.99% | — | 0 | 0 |
| Always accept the challenge | 45.00% | — | 14,745 | 18,023 |
| First available informative test | 58.25% | 72.06% | 4,510 | 222 |
| Rank tests once at the start | 61.49% | 66.46% | 5,486 | 116 |
| Adapt but count copies as independent | 74.35% | 41.06% | 9,924 | 465 |
| **Adapt and track origins** | **74.18%** | **43.39%** | **9,718** | **245** |

The active policy used 92,565 checks for 32,768 cases. Of 9,963 changes, 97.54% were correct. Of 245 false changes, 155 displaced a correct name. Of 14,219 deferrals, 8,095 left a wrong name in force. Final accuracy includes those unresolved errors. Counting copies twice produced similar overall accuracy and almost twice as many false changes.

**Equal spending.** We disabled early stopping and gave both policies exactly three readings per case. Updating the question ranking reached 73.93% accuracy versus 61.24% for ranking once. The paired difference was +12.70 percentage points, with a 95% interval of +12.32 to +13.07 across seed means. The sequence of tests differed on 68.16% of cases. All intervals use paired Student’s t estimates over the 128 seeds.

**Failure modes.** When the two reported candidates always predicted the same readings, Atlas deferred in 92.24% of cases. Only the third possibility could be distinguished. When errors were correlated across nominally independent tests, correction precision fell to 92.43%. When informative tests actually worked only 60% of the time, precision fell to 54.25% and final accuracy to 49.51%.

This is a bounded, rule-based investigation. It chooses tests and updates beliefs without a supplied answer. The possible identities, predictions, priors and error model are provided. It cannot invent an unlisted hypothesis or establish that a sensor is honest. No live human speech, language model or real delivery was involved.

## Reproduce

Run from the repository root with Go and Python. Start the replay in a separate terminal.

```sh
./lab/talk/run.sh investigation-serve
```

```sh
go test -race -mod=readonly ./lab/investigation/... ./lab/talk
./lab/talk/run.sh investigation-text
./lab/talk/run.sh investigation-bench | diff - lab/talk/investigation-results.json
./lab/talk/run.sh investigation-audit
./lab/talk/run.sh investigation-check
```

To record new physical trials, follow the [voice setup](README.md#run-locally) on the Mac. Use an existing trusted SSH connection and install a matching build on the second machine. For Linux x86-64 use `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk`. Choose a fresh private output directory and add `--host-key-alias` when needed.

```sh
./lab/talk/run.sh investigation-demo --target user@host \
  --remote-mind /absolute/path/to/mind --output /tmp/new-investigation
./lab/talk/run.sh investigation-audit /tmp/new-investigation/trace.json
```
