# Can Atlas invent a test?

[Watch Atlas find the key](http://127.0.0.1:8192/) · [Try your own first weighing](http://127.0.0.1:8192/#workbench) · [Hear Atlas](invention-evidence/2.wav) · [Inspect the signed trials](invention-evidence/trace.json)

Three witnesses say the key is in parcel A. One key adds six grams to one of four sealed parcels. Atlas knows the empty masses, has one loose weight and can use a simulated balance twice. The balance reports a single bit each time. **Can Atlas design an experiment that tells it something the witnesses cannot?**

With the balance connected to the right parcels, Atlas corrected **9,158 of 9,216 unanimous errors** and retained **3,064 of 3,072 correct reports**. Its two readings supplied an average **1.985 bits** about a location with two bits of uncertainty. Asking copies again supplied zero. Connecting the same balance to unrelated parcels also supplied zero, even though the readings varied and often left just one plausible answer.

In the [previous study](VERIFIER.md), a third source could only help when it had independent information. Here the new evidence comes from the effect of an action on the world. We supplied a model of mass, a placement rule and a two-check budget. Atlas constructed a conditional experiment from those primitives. The result demonstrates test design within a known model. Learning the physics and establishing that the instrument really measures the intended object remain open problems.

**Next experiment.** [Can Atlas learn the instrument?](DISCOVERY.md) replaces the supplied balance equation with a trainable response model, then hands eleven learned weights to a fresh planner.

## The surprising part of the replay

[Trial 1](http://127.0.0.1:8192/#run-1) and [trial 2](http://127.0.0.1:8192/#run-2) have the same reports, physical state and two replies, **right then left**. What changed was the experiment Atlas performed. The first plan leaves A and C tied. The second isolates D.

| Object | A | B | C | D | Loose weight |
|---|---:|---:|---:|---:|---:|
| Known mass | 14 g | 8 g | 16 g | 17 g | 2 g |

The scale adds a fixed offset of −2, 0 or +2 grams to the left side. Atlas knows these possibilities. It receives **left** only if the adjusted left side is strictly heavier. A tie returns **right**. Four possible key locations and three offsets give 12 possible states.

1. **Atlas weighs A + C against B + D + the loose weight.** Before adding the key, the sides weigh 30 g and 27 g. The key on the left gives a 9 g advantage. The key on the right gives a 3 g disadvantage. Neither can be reversed by the allowed offsets. The reply is right, leaving B or D.
2. **Atlas weighs A against B + the loose weight.** If the key is in B, the comparison is 14 g against 16 g. Even the largest positive offset gives a tie, which reads right. If it is in D, the comparison is 14 g against 10 g and every offset reads left. The reply is left. **The key must be in D under the model.**

Had the first reply been left, Atlas would have weighed C against D plus the loose weight to distinguish A from C. [Trial 3](http://127.0.0.1:8192/#run-3) follows precisely that path. The board has the same empty masses and every witness still says A. This time they are right.

## What was invented?

The [planner](../invention/invention.go) assigns every parcel and the loose weight to the left pan, right pan or table. Both pans must hold the same nonzero number of parcels. This gives 54 legal placements. Each first reading can be followed by any of the other 53 placements, giving **151,686 possible two-step plans**. Atlas predicts the readings of each placement in all 12 states before spending a check.

For each first placement it finds the best follow-up separately for each possible reply. Because the first reply partitions the states, the two branches can be optimized independently. We [checked this shortcut](../invention/invention_test.go) against exhaustive enumeration of complete plans on three inventories. The planner scores each final group by the number of states supporting its most likely key location. It maximizes the sum across groups, then favors more cases with a unique location, then fewer indistinguishable pairs of states with different keys. A fixed enumeration order breaks remaining ties.

The same offset must explain both observed bits. Atlas chooses the location with the most remaining states. It uses testimony only to resolve a tie among leaders, then alphabetical order. If nothing fits, it defers and the scorer retains the original report. The planner has no input for the true key, actual offset, channel condition or whether testimony is right. The three reports are fixed initial evidence. Every policy spends exactly two further checks.

## What worked across fresh inventories?

The [benchmark](../invention/bench/main.go) samples eight inventories apiece on 128 seeds (95,001–95,128). Each has four empty masses independently drawn from 8–18 g, one weight from 1–6 g and a uniform unanimous claim. The policy designs its test once per inventory. We then run every key location at every offset without feedback. This pairs correct and erroneous consensus under identical public inputs. The working condition contains 1,024 inventories and 12,288 trials. The wrong-consensus subset alone cannot establish success because a strategy that always rejects testimony would get a head start.

| Two-check strategy on a working balance | Corrected when wrong | Retained when right | Overall | New information |
|---|---:|---:|---:|---:|
| Ask copies again | 0.00% | 100.00% | 25.00% | 0.000 bits |
| Fixed AB vs CD, then AC vs BD | 59.09% | 86.59% | 65.97% | 1.153 bits |
| Adapt the second placement without a loose weight | 95.95% | 98.08% | 96.48% | 1.905 bits |
| Optimize both placements in advance, no branching | 97.54% | 98.70% | 97.83% | 1.943 bits |
| Design both branches with the loose weight | **99.37%** | **99.74%** | **99.46%** | **1.985 bits** |

The strongest fixed comparison can use the loose weight and change its plan with the inventory. Branching on the first measurement added **1.64 percentage points** of overall accuracy over that control (paired 95% interval +1.32 to +1.95, computed from unrounded differences of 128 seed means). Most of the gain over the simple fixed test already came from planning around the available masses.

Atlas produced 269 distinct plans. In 828 of 1,024 inventories it prescribed a different second placement for the two first replies. It could solve all 12 states on 992 inventories, compared with 913 for the best fixed pair. In the remaining 32 inventories some ambiguity was unavoidable with these actions and this model. All 66 mistakes on a working balance occurred in ambiguous states.

## When convincing evidence is wrong

| Balance condition | Overall accuracy | Information about the real key | Sole remaining parcel wrong / all sole choices |
|---|---:|---:|---:|
| Working | 99.46% | 1.985 bits | 0 / 12,126 |
| Independent 10% chance of a flipped bit per use | 80.53% | 1.044 bits | 2,327 / 12,147 |
| Connected to decoy parcels | 25.00% | 0 bits | 36,378 / 48,504 |
| Stuck on right | 25.00% | 0 bits | 9,126 / 12,168 |

The [decoy trial](http://127.0.0.1:8192/#run-4) produces exactly the same signed message **contents** as the honest trial, including both placement requests, both readings and the final choice. The real key is in D. The scale weighs a different set with a key in A. No decision rule receiving only those messages can distinguish these two cases. The [final trial](http://127.0.0.1:8192/#run-5) shows a different failure. The scale works, yet B, C and D all fit. D has the most support and Atlas misses B.

Information means the mutual information between the real key location and the observed pair of bits, conditional on the public inventory and claim. We compute the joint distribution separately for each inventory, then average across inventories. The actual second placement depends on the first received bit. The scorer integrates all four possible error patterns with their exact probabilities for information and uses matched sampled flips for noisy accuracy. The decoy control crosses each state with all four decoy locations, yielding 49,152 trials per policy. The other conditions each have 12,288. They share inputs and should not be added as independent samples.

These results depend on the rate of mistaken testimony. Reweighting the noisy results to a population where witnesses are right 90% of the time gives 80.19% for the unchanged planner and 90% for keeping the report. This is a sensitivity calculation. The planner was designed for four equally likely locations and assumes the readings are reliable. A useful next test is whether it can recognize when to distrust its own measurement model.

## Signed device evidence

The five examples were selected to illustrate different outcomes from inventories seven and six of seed 95,001, with offset +2 g. The benchmark includes every sampled inventory. Atlas, three witnesses and the board ran as separate processes on an Apple silicon Mac. A [simulated scale](invention.go) on Elora, a Linux x86-64 machine, received gross masses, loose weight, offset and flip settings. It computed the effect of each signed placement on demand and rejected a third use. No physical parcels were weighed.

The two machines exchanged **70 signed Fari messages across 25 streams**. Each trial starts with fresh identities. The board supplies the public inventory, three witnesses report the same claim, the scale answers two tests, and the board acknowledges the chosen parcel without grading it. The [audit](invention.py) verifies every envelope, independently reconstructs the design and choices in Python and compares a fresh local run with the recordings. The blind run has no benchmark, generator, answer labels, audio or earlier trace in its directory. The four parcel masses are private to the scale during an exchange. The [saved simulator inputs](invention-observations.json) include them for reproducibility. Speech was synthesized locally from the decisions afterwards.

## Reproduce

The Mac and Linux builds generated identical [benchmark results](invention-results.json) and device inputs. Run from the repository root with Go and Python.

```sh
go test -race -mod=readonly ./lab/invention/... ./lab/talk
./lab/talk/run.sh invention-fixture | diff - lab/talk/invention-observations.json
./lab/talk/run.sh invention-bench | diff - lab/talk/invention-results.json
./lab/talk/run.sh invention-audit
./lab/talk/run.sh invention-check
./lab/talk/run.sh invention-serve
```

[Open the replay](http://127.0.0.1:8192/) · [Compare the results](http://127.0.0.1:8192/#benchmarks) · [View HTML source](invention.html)

For a new recording, follow the [voice setup](README.md#run-locally), install a matching build on a trusted second machine and choose a fresh output directory. Use `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o mind ./lab/talk` for Linux x86-64. Add `--host-key-alias` if needed.

```sh
./lab/talk/run.sh invention-demo --target user@host \
  --remote-mind /absolute/path/to/mind --output /tmp/new-invention
./lab/talk/run.sh invention-audit /tmp/new-invention/trace.json
```
