# Can Atlas expose a persistent shared error?

[Listen to Atlas](intervention-evidence/2.wav) · [Inspect the signed exchanges](intervention-evidence/trace.json) · [Compare the six conditions](intervention-results.json) · [Run the replay](#reproduce)

Should Mae or Ivy get the key? A second look at the same evidence can reproduce the same mistake. In the [previous experiment](SHARED.md#when-it-fails), a persistent error could fool every reader on both observations.

This time Atlas can change how the readers work. It tests four controls, picks one to investigate and tries a second setting on fresh targets. **Atlas can find which control changes the readings. Deciding which setting to trust takes an additional assumption.** The last trial shows exactly where that assumption fails.

## Five signed trials

Atlas and Piper ran in separate processes on an Apple silicon Mac. Elora ran on Linux x86-64. A local process simulated the instrument. The switches, targets, disputed reports and delivery plans are synthetic. Local speech synthesis narrated the decisions afterward.

| Replay | What Atlas observed | Decision | Scored afterward |
|---|---|---|---|
| [1 · Repeat](http://127.0.0.1:8188/#run-1) | Unchanged settings produced no strong reversals | Keep Mae | Wrong |
| [2 · Power](http://127.0.0.1:8188/#run-2) | Power led with 7 reversals. On new targets, 13 of 13 repeated | Switch to Power A, choose Ivy | Correct |
| [3 · Clock](http://127.0.0.1:8188/#run-3) | Clock led with 9 reversals. On new targets, 0 of 30 repeated | Keep the defaults and Mae | Correct |
| [4 · Locked](http://127.0.0.1:8188/#run-4) | No control changed the consensus reliably | Keep the defaults and Mae | Wrong |
| [5 · Mirror](http://127.0.0.1:8188/#run-5) | Every token matched trial 2, including the case answers | Switch to Power A, choose Ivy | Wrong |

The first two trials use the same [instrument bank](intervention-observations.json) and spend 3,200 calibration readings each. Repetition leaves Atlas confident in Mae (98.67%). After changing the power, Atlas asks about the round seal and the corner notch. It assigns Ivy 98.44% and corrects Elora. Piper changes the key route and label to blue and keeps the red stop for an unrelated parcel. Those percentages are outputs of the inference model, which can be very confident even when its assumptions fail.

These five cases are constructed demonstrations. Trial 5 deliberately reuses trial 2's bank with a different [reference answer](intervention-scorecard.json). Identities and signatures change, but all visible token sequences agree. This shows why the evidence alone cannot settle the choice. The benchmark below generates new cases and actually reverses the effect of switching.

## What Atlas controls

The [instrument](intervention.go) loads every potential response before hearing either claim. The [relay](investigation.py) passes signed questions and replies between processes. Only the instrument receives the whole bank from the relay. Atlas receives anonymous binary readings, with no true bits, control assignments, fault flags or outcomes. A mask holds eight bits, low bit first, plus one. The signed Fari protocol binds the menu and policy.

1. **Screen.** Atlas requests two default views and one view at setting A for each of illumination, clock, power and readout on 24 targets. The passive trial requests six unchanged views instead. A vote requires at least six of eight readers. A strong reversal requires two strong, matching default votes and a strong opposite vote at A.
2. **Confirm.** Atlas requests one panel for the control with the most reversals, breaking ties by menu order even at zero. It gets 64 fresh targets with two default views and two settings, A and B. A switch requires at least eight reversals reproduced in both settings and replication of at least 75% of strong A reversals. In trial 2, 51 targets had stable defaults, 13 reversed at A and all 13 reversed at B.
3. **Apply.** Atlas signs a request to use the confirmed control at A or retain the defaults. The passive control always repeats and stays at default. The instrument acknowledges that choice before either claim arrives. It serves only the requested case readings, with one question per origin. A seal and its photo count once.

The [selection rule](../intervention/intervention.go) is deterministic. The thresholds are engineering choices. The policy assumes targets remain fixed and both substitutes can escape the same default disturbance. It has no independent evidence that a substitute is safer. The [case investigator](../investigation/inquiry.go) uses advertised reader accuracies, up to three questions, a 90% decision threshold and support from at least two origins.

The [audit](intervention.py) verifies 104 signed frames over 20 streams. It reconstructs votes, requests, applied settings, case probabilities, decisions and downstream revisions. A fresh local run reproduces decisions in a directory without the scorecard, generator, saved results or traces. The check also compares narration digests. A signature establishes who sent each reading. It cannot establish the truth of that reading.

## A paired test on new cases

The [generator](../intervention/bench/world.go) draws 128 calibration histories (seeds 80,001–80,128) and 256 fresh disputes per history, **32,768 cases per condition**. Each history assigns the responsive control at random. On 35% of targets, a shared inversion persists across all default exposures and all eight readers. Changing the responsive control bypasses it. The same mechanism acts across all probes in a dispute. Private reader errors remain, with nominal accuracies from 81% to 96%.

The [benchmark](../intervention/bench/main.go) varies candidate identities, test order, predictions and polarity. The original, rival and third possibility have probabilities 45%, 45% and 10%. All policies face matched cases and private errors, spend three case questions and receive no feedback. A deferral leaves the original plan in place and counts in final accuracy. Calibration is paid once per history.

| Policy | Calibration readings | Final accuracy with a bypass | Correct changes | False changes |
|---|---:|---:|---:|---:|
| Keep defaults | 0 | 63.67% | 8,989 | 3,904 |
| Previous paired detector, 192 unchanged pairs | 3,072 | 63.90% | 9,112 | 4,026 |
| Always switch the first control | 0 | 70.88% | 10,494 | 2,767 |
| Screen, always validate the first control | 3,200 | 70.88% | 10,494 | 2,767 |
| Switch the screen winner immediately | 1,152 | 87.59% | 13,943 | 121 |
| Choose and confirm | 3,200 | 87.59% | 13,943 | 121 |

Atlas chose and confirmed the responsive control in **128 of 128** histories. Validating the first control found it in 39. The gain was **16.71 percentage points** over that equal-budget comparison (paired 95% interval +14.72 to +18.69) and **23.91 points** over keeping defaults (+23.42 to +24.41). Intervals use paired differences of the 128 seed means because disputes share calibration histories.

Against defaults, Atlas rescued 7,857 cases and lost 21. Of its 121 false changes, 78 displaced a correct plan. It deferred 21.4% of cases. Screening alone matched the full policy here. The second setting earns its cost only in some conditions.

## What breaks the rule?

| Condition | Defaults | Fixed validation | Screen only | Choose and confirm | Confirmed switches |
|---|---:|---:|---:|---:|---:|
| Bypass available | 63.67% | 70.88% | 87.59% | 87.59% | 128/128 |
| No shared fault | 87.59% | 87.59% | 87.59% | 87.59% | 0/128 |
| Fault locked across all settings | 63.67% | 63.67% | 63.67% | 63.67% | 0/128 |
| Weak fault at 10% | 80.80% | 81.04% | 86.92% | 81.62% | 17/128 |
| Bypass plus a decoy | 63.67% | 70.88% | 60.82% | 68.40% | 26/128 |
| Mirror | 87.59% | 80.38% | 63.67% | 63.67% | 128/128 |

- **Weak fault.** Atlas ranked the right control first 117 times. The confirmation threshold rejected 100 of those. Requiring replication was costly.
- **Decoy.** Another control introduces an independent 45% inversion at A alone. Confirmation prevented all 102 harmful switches made by screening alone. With one follow-up, Atlas could not try the runner-up. Fixed validation did better here. The illustrative clock trial contains just the decoy.
- **Locked.** The healthy and locked worlds yield identical calibration readings by construction. There is no useful action in the menu that exposes this fault.
- **Mirror.** In the paired world both alternative settings introduce the inversion. The hidden calibration target is relabeled whenever necessary to preserve every observed bit, including the changed views. Each fresh dispute keeps its truth and swaps the default and responsive tapes. The [matched-world tests](../intervention/bench/main_test.go) check the coupling. Atlas switched in every history and lost the entire gain.

The next experiment should give Atlas an independent reference with a small cost. Can it recognize when the direction is ambiguous, spend a limited check to resolve it and withhold a correction when the check is inconclusive?

## Reproduce

Run from the repository root. Go and Python suffice for the saved replay. The Mac and Linux builds produced byte-identical benchmark JSON.

```sh
go test -race -mod=readonly ./lab/intervention/... ./lab/investigation ./lab/talk
python3 -B lab/talk/intervention_fixture.py | diff - lab/talk/intervention-observations.json
./lab/talk/run.sh intervention-bench | diff - lab/talk/intervention-results.json
./lab/talk/run.sh intervention-audit
./lab/talk/run.sh intervention-check
./lab/talk/run.sh intervention-text
./lab/talk/run.sh intervention-serve
```

[Open the replay](http://127.0.0.1:8188/#run-2) · [HTML source](intervention.html) · [Device fixture generator](intervention_fixture.py)

To make a new recording, follow the [voice setup](README.md#run-locally), install a matching build on a trusted second device and choose a fresh output directory. For Linux x86-64, build with `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk`. Add `--host-key-alias` if needed.

```sh
./lab/talk/run.sh intervention-demo --target user@host \
  --remote-mind /absolute/path/to/mind --output /tmp/new-intervention
./lab/talk/run.sh intervention-audit /tmp/new-intervention/trace.json
```
