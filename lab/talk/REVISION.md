# Who needs to hear a correction?

[Explore the local replay](http://127.0.0.1:8184/#step-5) · [Listen to Elora](revision-evidence/6.wav) · [Signed exchanges](revision-evidence/trace.json) · [Simulation results](revision-results.json) · [Run the lab](#reproduce)

In [case 31 of the trust lab](TRUST.md), two independent witnesses said that Grace’s cousin was Mae. Elora assigned Mae 97.2% probability. The correct name was Ivy.

We took that recorded mistake into a new situation. Grace wanted to give her cousin a spare key. Atlas told Elora the key was for Mae. Elora told Piper to send it to the red locker. Piper put it on the red route and planned a red label. Piper never heard the original claim about Grace.

**One confirmed record changed the plan in three minds.** Atlas corrected Elora and Elora corrected Piper. Neither recipient asked a follow-up question. Both corrections traveled over signed Fari streams between the Mac and Elora. The key moved to the blue route. A separate parcel still needed the red stop, so it stayed on the schedule.

## Follow the evidence

In the [HTML replay](revision.html), select any belief to inspect its supporting facts and the earlier messages behind it. The source links below play synthetic narration recorded after the decisions.

| Step | What the mind learned or sent |
|---|---|
| [1 · Atlas](revision-evidence/1.wav) | An estimate names Mae. Atlas sends Elora the intended recipient. |
| [2 · Elora](revision-evidence/2.wav) | Mae uses the red locker. Elora sends Piper the locker assignment and the red stop. |
| [3 · Piper](revision-evidence/3.wav) | The red locker requires a red route and a matching label. |
| [4 · Atlas](revision-evidence/4.wav) | A provisional record names Ivy. The authority rule leaves the original plan intact. |
| [5 · Atlas](revision-evidence/5.wav) | Confirmation supersedes Mae. Atlas sends a single update withdrawing Mae and naming Ivy. |
| [6 · Elora](revision-evidence/6.wav) | The key moves to the blue locker. Elora sends just that change. Its private parcel fact and the unchanged red stop stay out of the correction. |
| [7 · Piper](revision-evidence/7.wav) | Piper changes its route and label, keeping the separate red stop. A repeat delivery gets the original receipt without a second edit. |

Atlas and Piper ran in separate Go processes on an Apple silicon Mac. Elora ran on x86-64 Linux. A fourth process on the Mac signed three synthetic registry records. The simulator replayed the prior estimate, then supplied a provisional and a confirmed record for the same case. The identity mapping and delivery rules are in the [world file](revision-world.json). The registry never supplied a list of conclusions to remove or recipients to notify.

The relay withheld Elora’s last packet, requested the retained copy, then simulated losing Piper’s receipt. It verified that the same signed message could be delivered twice with one state change. All 14 distinct frames across three links passed verification. In a separate control the final record confirmed Mae instead. No correction went out.

## What is autonomous?

The [revision engine](../revision/revision.go) remembers each source’s current assertions, the premises of every rule, and the actual conclusions sent within each recipient’s scope. It follows dependencies forward from a changed premise, clears the affected region and derives it again from the surviving evidence. This handles simultaneous withdrawals and additions, multiple ways to prove a conclusion and local cycles that would otherwise keep one another alive. Facts outside that region stay in place.

The engine compares the settled beliefs with each recipient’s last report. A changed report generates one versioned update. An unchanged report generates nothing. The [native peer](revision.go) signs that update while processing the incoming evidence. The [relay](revision.py) transports the resulting packets and receipts. It has no command to initiate a correction. Each recipient repeats the same reasoning on its own facts.

The authority rule, finite vocabulary, conversation scopes and inference rules are programmed. The system relies on an external verified outcome to establish that the original estimate was wrong. It does not discover the ground truth on its own. Testimony flows in a fixed acyclic order between peers. The retry buffer holds one unacknowledged update per link in memory, with the relay responsible for retries. A process restart, arbitrary peer loops, competing authorities and real human dialogue are outside this test.

## A counterfactual check across 2,048 worlds

The [benchmark](../revision/bench/main.go) crosses 128 seeds (40,001–40,128), four chain lengths (2, 4, 8 and 16 rules per stage), and four interventions. Each simulated world contains three minds in a chain and a fourth observer that received unrelated information. The generator includes conjunctions, missing prerequisites, alternate proofs and cycles.

The independent reference discards all prior conclusions and repeatedly scans every rule from current premises to a fixed point, rebuilding each listener from the sender’s current permitted claims. An exact match requires all four minds to hold exactly the reference beliefs. The benchmark also checks the changed facts, the affected region, surviving support, message versions, recipients and imported assertions.

| Policy | Exact worlds | Stale beliefs kept | Valid beliefs lost | New beliefs missed |
|---|---:|---:|---:|---:|
| Update the original mind only | 1,024 | 27,298 | 0 | 8,704 |
| Also update the first listener | 1,024 | 13,601 | 0 | 4,352 |
| Delete every descendant and forward the changes | 0 | 0 | 51,786 | 0 |
| **Recheck support and propagate changes** | **2,048** | **0** | **0** | **0** |

The first two controls get the same exact-world count because independent support keeps downstream belief sets unchanged in both backup conditions. The stale-belief counts reveal the benefit of reaching the first listener. A mind can also retain a correct conclusion for an obsolete reason, which is why the benchmark checks imported claims separately.

| Intervention | Worlds | First corrections | Forwarded corrections |
|---|---:|---:|---:|
| Withdraw a premise | 512 | 512 | 512 |
| Replace a premise | 512 | 512 | 512 |
| First listener has independent support | 512 | 512 | 0 |
| Sender has independent support | 512 | 0 | 0 |

The engine withdrew 54,728 unsupported beliefs and preserved 24,272 affected beliefs that remained grounded. It removed 4,096 unsupported cycles and sent 2,560 corrections. The unrelated observer received zero. These are deterministic correctness tests in generated worlds. They do not estimate accuracy in open conversation.

## Reproduce

From the repository root, start the replay in a separate terminal. The recorded replay and checks use Go and Python without voice models or a remote device.

```sh
./lab/talk/run.sh revision-serve
```

```sh
go test -race -mod=readonly ./lab/revision/... ./lab/talk
./lab/talk/run.sh revision-text
./lab/talk/run.sh revision-bench | diff - lab/talk/revision-results.json
./lab/talk/run.sh revision-audit
./lab/talk/run.sh revision-check
```

The audit verifies the earlier trust trace and its fixture, reopens each signed exchange, and checks the sent updates and receipts. The check additionally recreates the full sequence in separate local processes, compares the recorded states and edits, verifies the audio digests and runs the unchanged-outcome control. Signatures bind the Fari messages. The narration, relay behavior and state snapshots are separately checked lab records.

To record a new physical run, use the [voice setup](README.md#run-locally) on the Mac and a trusted SSH connection to a machine with a different architecture. For Linux x86-64, build with `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk`. Install the binary in a private directory on that device, choose a fresh absolute output directory and add `--host-key-alias` when needed.

```sh
./lab/talk/run.sh revision-demo --target user@host \
  --remote-mind /absolute/path/to/mind --output /tmp/new-revision-proof
./lab/talk/run.sh revision-audit /tmp/new-revision-proof/trace.json
```
