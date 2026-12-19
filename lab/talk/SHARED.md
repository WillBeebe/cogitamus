# When six readers agree, how many witnesses are there?

[Watch Atlas change its questions](http://127.0.0.1:8187/#run-2) · [Listen to the correction](shared-evidence/2.wav) · [Inspect signed messages](shared-evidence/trace.json) · [Compare all policies](shared-results.json) · [Reproduce](#reproduce)

Six readers inspect the same pickup slip. If a bad scan fools all six, their agreement can look like compelling evidence. In the [self-calibration lab](CALIBRATION.md), this was a blind spot. Here we give Atlas a second exposure of each unknown calibration target. It can ask whether the readers **change together**.

**This worked when the shared disturbance could change between exposures and other evidence survived.** In 32,768 new simulated disputes with a strong shared fault, final accuracy rose from 60.68% to 69.53%. Re-estimating reliability across views accounted for nearly all of that gain. A persistent error affecting every channel remained invisible.

## Five two-device trials

Atlas first told Elora the key was for Mae. Elora told Piper to use the red locker. A second unverified report named Ivy. As before, Atlas had three checks and could revise only with at least 90% model probability and two distinct readings supporting the leader over its nearest rival. The [menu](shared-model.json) includes six readers of the slip, a photograph that duplicates the seal, a gate badge log and a dispatch scale. The latter two provide other ways to test the claims. None returns a name.

| Replay | What Atlas asked | Decision |
|---|---|---|
| [1 · Within views](http://127.0.0.1:8187/#run-1) | Seal, fold, ink | Mae at 98.92%. The original plan was wrong. |
| [2 · Across views with grouping](http://127.0.0.1:8187/#run-2) | Scale, badge, notch | Ivy at 95.40%. Atlas corrected Elora, who notified Piper. Piper switched the key route and label to blue and preserved the unrelated red stop. |
| [3 · Alternatives unavailable](http://127.0.0.1:8187/#run-3) | Scale and badge unavailable, then notch | Ivy led at 57.17%. The unresolved case kept the wrong plan. |
| [4 · Persistent fault](http://127.0.0.1:8187/#run-4) | Seal, fold, ink | No shared group was detected. Mae at 98.82% was wrong. |
| [5 · Conflicting notch](http://127.0.0.1:8187/#run-5) | Scale, badge, notch | Ivy led at 88.62%. Only one reading separated Ivy from Ella in Ivy’s favor. Atlas deferred. |

Runs 1 and 2 use **the same calibration log and exactly the same potential answers**. Only the inference policy changes. In the original exploratory slip, all six slip features favored Mae over at least one alternative and the independent records did not settle the dispute. We retained that ambiguous case as run 5. We changed the notch in the first two runs to illustrate what would justify a correction. These are hand-constructed demonstrations. The statistical comparison below uses separately generated disputes.

The seal and ink readers changed in the same direction on 62 calibration targets and in opposite directions on two. Within a view, Atlas rated them 92% and 90% accurate. Across views it estimated 57% and 60%. The scale and badge rose from 61% and 62% to 88% and 82%. Their place in the question order followed from expected information gain.

Atlas and Piper ran in separate processes on an Apple silicon Mac, with Elora on Linux x86-64. Instruments, readings, recipients and deliveries were simulated. Local speech synthesis narrated the decisions after the run.

## What information reached Atlas?

A separate process fixed the complete [tape](shared-observations.json) before the reports arrived. Atlas requested 192 pairs of eight binary readings. Each pair measures a single unknown target twice. No group IDs, true bits, fault flags, case answers or measured accuracies entered the log. Each mask is encoded as one plus its eight-bit value, low bit first. The signed protocol binds the menu and policy. Only selected case questions return a reading, including an explicit missing status.

For each pair of readers, the [detector](../shared/shared.go) counts changes in the same direction as +1, opposite changes as −1, and no change in either reader as 0. It divides the sum by 192. Scores of at least 0.09 create links, equivalent to 18 net aligned changes. Transitive links form a group. This fixed heuristic can join unrelated readers through a false link.

The [accuracy estimator](../calibration/tracker.go) uses the same regularized fit and positive-skill assumption as before. The comparison fits ratings from agreement **within** each view, pooling both views. The paired method compares reader A in the first view with reader B in the second and vice versa. The shared disturbance has to refresh independently between views for these products to estimate individual reliability. The target itself must stay fixed.

The full policy also [limits questions](../investigation/inquiry.go) to one per inferred group, including a missing reading. The device trials can stop early. The relay cannot specify the next question or the recipient of a correction. The [audit](shared.py) verifies 84 signed Fari frames on 20 streams, reconstructs links and both sets of ratings in Python, and checks each selection, probability, disclosure and receipt. It replays the decisions locally without the [scorecard](shared-scorecard.json), generator, saved results or prior traces. Signatures authenticate messages. They do not establish that a sensor is correct.

## What actually improved accuracy?

The [benchmark](../shared/bench/main.go) uses 128 seeds, 70,001 through 70,128, with 256 new disputes per seed and seven conditions. A random five of eight readers share a 35% chance of inversion on each exposure in the primary condition, followed by their usual independent errors. Which readers share the fault is independent of their advertised accuracy. The [generator](../shared/bench/world.go) varies the menu order, predictions, polarities and identities. The candidate prior remains 45%, 45%, 10%. No policy receives case feedback.

Each trained policy gets the same 3,072 binary calibration readings per seed, equivalent to 12 readings per dispute when amortized. The advertised control skips calibration. All policies spend three case checks in the primary condition. Final accuracy scores the original plan when a question remains unresolved. Intervals use paired differences of seed means, since cases sharing a history are dependent.

| Policy | Final accuracy | Correct changes | False changes | Deferred |
|---|---:|---:|---:|---:|
| Advertised ratings | 67.40% | 9,590 | 3,261 | 31.55% |
| Within-view ratings | 60.68% | 7,865 | 3,401 | 36.26% |
| Within-view ratings and group limit | 63.71% | 6,744 | 793 | 53.92% |
| Across-view ratings | 69.54% | 8,286 | 190 | 50.18% |
| Across-view ratings and group limit | 69.53% | 8,282 | 188 | 50.20% |

- The full policy gained **8.85 percentage points** against the within-view comparison (paired 95% interval +7.66 to +10.04). It recovered 7,246 cases the comparison got wrong and lost 4,347 the comparison got right.
- The detector recovered all five members and excluded all three other readers on 128 of 128 calibration panels. The fraction of questions directed outside the affected group rose from 0.75% to 95.41%.
- Among changed decisions, precision rose from 69.81% to 97.78%. Of 188 false changes, 146 displaced correct plans.
- Adding the group limit to across-view ratings changed accuracy by **−0.009 points** (95% interval −0.023 to +0.004). The ratings alone already directed 95.37% of questions outside the group. The data give no clear extra accuracy benefit from the limit here.

## When it fails

| Condition | Exact partitions out of 128 | Within-view accuracy | Full policy accuracy |
|---|---:|---:|---:|
| No additional faults | 128 | 87.96% | 88.03% |
| Independent errors with the same individual rates | 123 | 69.54% | 69.71% |
| Shared fault at 10% | 96 | 80.94% | 78.96% |
| Fault during calibration, repaired before cases | 128 | 81.46% | 70.41% |
| All eight affected, disturbance refreshes | 128 | 63.84% | 44.70% |
| All eight affected, disturbance persists | 0 | 63.84% | 63.88% |

The independent control produced five spurious links. Weaker faults reduced the value of grouping. When the equipment was repaired after calibration, the learned estimates went stale. Exact partition recovery measures the calibration period only.

When the disturbance refreshed across views but affected every reader, Atlas identified one group and stopped after one question. It deferred every case and left many incorrect plans in force. Detecting a dependency cannot create an independent witness.

When the disturbance persisted across both exposures, inverting the unknown target and every reader together left all observed bits unchanged. The [control test](../shared/bench/main_test.go) constructs identical calibration logs in healthy and faulty worlds. No method that sees only those logs can distinguish the two. Resolving that ambiguity would require an observation that escapes the common influence.

## Reproduce

Run from the repository root with Go and Python. The local replay serves the stored narration without loading a speech model.

```sh
go test -race -mod=readonly ./lab/shared/... ./lab/investigation ./lab/talk
python3 -B lab/talk/shared_fixture.py | diff - lab/talk/shared-observations.json
./lab/talk/run.sh shared-bench | diff - lab/talk/shared-results.json
./lab/talk/run.sh shared-audit
./lab/talk/run.sh shared-check
./lab/talk/run.sh shared-text
./lab/talk/run.sh shared-serve
```

[Open the replay](http://127.0.0.1:8187/#run-2) · [HTML source](shared.html)

For a new recording, follow the [voice setup](README.md#run-locally), install a matching build on a trusted second device and use a new private output directory. For Linux x86-64, build with `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk`. Add `--host-key-alias` if needed.

```sh
./lab/talk/run.sh shared-demo --target user@host \
  --remote-mind /absolute/path/to/mind --output /tmp/new-shared
./lab/talk/run.sh shared-audit /tmp/new-shared/trace.json
```
